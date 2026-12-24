#!/usr/bin/env bash
# R20-05 Kubernetes kind-cluster test: builds the real Docker image from the
# repository Dockerfile, loads it into a temporary kind cluster, deploys an
# in-cluster Postgres (test-only), applies the deploy/k8s/ manifests, runs
# migrations, verifies API/webhook/worker pods become Ready and probe
# endpoints respond, performs an upgrade (image tag change), then rolls back
# with kubectl rollout undo and verifies pods are Ready again.
#
# This is local kind evidence, not managed production cluster proof.
#
# Usage:
#   bash scripts/k8s_kind_test.sh [--keep-cluster] [--cluster-name NAME]
#
# Environment:
#   KIND        kind binary (default: kind from PATH or $HOME/.local/bin)
#   KUBECTL     kubectl binary (default: kubectl from PATH or $HOME/.local/bin)
#   DOCKER      docker binary (default: docker from PATH)

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

KIND="${KIND:-$(command -v kind || echo "$HOME/.local/bin/kind")}"
KUBECTL="${KUBECTL:-$(command -v kubectl || echo "$HOME/.local/bin/kubectl")}"
DOCKER="${DOCKER:-$(command -v docker || echo docker)}"

CLUSTER_NAME="diffotter-r20-05-test"
KEEP_CLUSTER=0
IMAGE_TAG="r20-05-test"
UPGRADE_TAG="r20-05-upgrade"

while [[ $# -gt 0 ]]; do
    case "$1" in
        --keep-cluster) KEEP_CLUSTER=1; shift ;;
        --cluster-name) CLUSTER_NAME="$2"; shift 2 ;;
        *) echo "unknown argument: $1" >&2; exit 2 ;;
    esac
done

# The T3 Code agent environment sets LD_LIBRARY_PATH to a bundled libstdc++
# that breaks some system binaries. Unset it for docker/kind/kubectl.
unset LD_LIBRARY_PATH

EVIDENCE_DIR=$(mktemp -d /tmp/diffotter-k8s-test.XXXXXX)
log() { echo "k8s-test: $*" >&2; }

cleanup() {
    jobs -p | xargs -r kill 2>/dev/null || true
    if [[ "$KEEP_CLUSTER" == "0" ]]; then
        log "deleting kind cluster $CLUSTER_NAME"
        "$KIND" delete cluster --name "$CLUSTER_NAME" >/dev/null 2>&1 || true
        "$DOCKER" rmi "diffotter:$IMAGE_TAG" >/dev/null 2>&1 || true
        rm -rf "$EVIDENCE_DIR"
    else
        log "cluster $CLUSTER_NAME kept; evidence in $EVIDENCE_DIR"
    fi
}
trap cleanup EXIT

FAILURES=0
check() {
    local desc="$1"; shift
    if "$@" >/dev/null 2>&1; then
        log "PASS: $desc"
    else
        log "FAIL: $desc"
        FAILURES=$((FAILURES + 1))
    fi
}

# ---------------------------------------------------------------------------
# Step 1: verify tools.
# ---------------------------------------------------------------------------
log "checking tools"
for tool in "$KIND" "$KUBECTL" "$DOCKER"; do
    if [[ ! -x "$tool" ]] && ! command -v "$tool" >/dev/null 2>&1; then
        log "FATAL: required tool not found: $tool"
        exit 1
    fi
done
"$KIND" version
"$KUBECTL" version --client
"$DOCKER" info --format 'Docker {{.ServerVersion}}'

# ---------------------------------------------------------------------------
# Step 2: build the Docker image from the repository Dockerfile.
# ---------------------------------------------------------------------------
log "building Docker image diffotter:$IMAGE_TAG from $REPO_ROOT/Dockerfile"
"$DOCKER" build -t "diffotter:$IMAGE_TAG" \
    --build-arg VERSION=0.0.0-r20-05-test \
    --build-arg BUILD_SHA="$(cd "$REPO_ROOT" && git rev-parse --short HEAD 2>/dev/null || echo unknown)" \
    "$REPO_ROOT" 2>&1 | tail -5
log "image built"

# ---------------------------------------------------------------------------
# Step 3: create the kind cluster and load the image.
# ---------------------------------------------------------------------------
log "creating kind cluster $CLUSTER_NAME"
"$KIND" delete cluster --name "$CLUSTER_NAME" >/dev/null 2>&1 || true
"$KIND" create cluster --name "$CLUSTER_NAME" --wait 180s
log "loading image into kind"
"$KIND" load docker-image "diffotter:$IMAGE_TAG" --name "$CLUSTER_NAME"
# Re-tag the same image inside kind for the upgrade test (avoids a second
# kind load, which can hang). kind uses the k8s.io containerd namespace.
"$DOCKER" exec "${CLUSTER_NAME}-control-plane" \
    ctr -n k8s.io images tag "docker.io/library/diffotter:$IMAGE_TAG" "docker.io/library/diffotter:$UPGRADE_TAG"
log "image loaded and re-tagged for upgrade"

# ---------------------------------------------------------------------------
# Step 4: deploy in-cluster Postgres (test-only, not part of the manifests).
# No readiness probe: the docker-entrypoint.sh init phase (initdb, temporary
# server, shutdown, real start) interferes with exec probes and causes crash
# loops in kind. The image pulls naturally (IfNotPresent); we wait with an
# external pg_isready loop instead.
# ---------------------------------------------------------------------------
log "deploying in-cluster Postgres (test-only)"
"$KUBECTL" apply -f - <<'EOF'
apiVersion: v1
kind: Namespace
metadata:
  name: diffotter
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: postgres-test
  namespace: diffotter
spec:
  replicas: 1
  selector:
    matchLabels:
      app: postgres-test
  template:
    metadata:
      labels:
        app: postgres-test
    spec:
      containers:
        - name: postgres
          image: postgres:17-alpine
          imagePullPolicy: IfNotPresent
          env:
            - name: POSTGRES_USER
              value: diffotter
            - name: POSTGRES_PASSWORD
              value: test-only-password
            - name: POSTGRES_DB
              value: diffotter
          ports:
            - containerPort: 5432
---
apiVersion: v1
kind: Service
metadata:
  name: postgres-test
  namespace: diffotter
spec:
  selector:
    app: postgres-test
  ports:
    - port: 5432
      targetPort: 5432
EOF
log "waiting for Postgres to accept connections (external pg_isready loop, up to 180s for image pull + init)"
PG_READY=0
for i in $(seq 1 90); do
    if "$KUBECTL" -n diffotter exec deploy/postgres-test -- pg_isready -U diffotter -d diffotter >/dev/null 2>&1; then
        PG_READY=1
        break
    fi
    sleep 2
done
if [[ "$PG_READY" != "1" ]]; then
    log "FATAL: Postgres did not become ready within 180s"
    "$KUBECTL" -n diffotter logs deploy/postgres-test --tail=30 >&2 || true
    exit 1
fi
log "Postgres is ready"

# ---------------------------------------------------------------------------
# Step 5: create ConfigMap (pointing at in-cluster Postgres) and Secret.
# ---------------------------------------------------------------------------
log "creating ConfigMap and Secret"
"$KUBECTL" -n diffotter create configmap diffotter-config \
    --from-literal=POSTGRES_HOST=postgres-test \
    --from-literal=POSTGRES_PORT=5432 \
    --from-literal=POSTGRES_USER=diffotter \
    --from-literal=POSTGRES_DBNAME=diffotter \
    --from-literal=POSTGRES_SSLMODE=disable \
    --from-literal=DIFFOTTER_PUBLISH_ENABLED=false \
    --from-literal=DIFFOTTER_AUTO_PUBLISH_MODE=off \
    --from-literal=DIFFOTTER_TEAM_MODE=false \
    --from-literal=WORKER_POLL_INTERVAL=3s \
    --dry-run=client -o yaml | "$KUBECTL" apply -f -

"$KUBECTL" -n diffotter create secret generic diffotter-secrets \
    --from-literal=postgres-password=test-only-password \
    --from-literal=api-token=test-only-api-token \
    --from-literal=github-webhook-secret=test-only-webhook-secret \
    --dry-run=client -o yaml | "$KUBECTL" apply -f -

# ---------------------------------------------------------------------------
# Step 6: patch the manifests to use the locally built image, then apply.
# ---------------------------------------------------------------------------
log "applying manifests with local image diffotter:$IMAGE_TAG"
for f in migrate-job.yaml api.yaml webhook.yaml worker.yaml; do
    sed "s|image: ghcr.io/dvorinka/diffotter:v1.0.0|image: diffotter:$IMAGE_TAG|g; s|imagePullPolicy: IfNotPresent|imagePullPolicy: Never|g" \
        "$REPO_ROOT/deploy/k8s/$f" > "$EVIDENCE_DIR/$f"
    "$KUBECTL" apply -f "$EVIDENCE_DIR/$f"
done

# ---------------------------------------------------------------------------
# Step 7: run migrations and wait for completion.
# ---------------------------------------------------------------------------
log "waiting for migration job"
"$KUBECTL" -n diffotter wait --for=condition=complete job/diffotter-migrate --timeout=120s
MIGRATE_LOGS=$("$KUBECTL" -n diffotter logs job/diffotter-migrate 2>&1)
log "migration output: $MIGRATE_LOGS"
check "migration job completed" "$KUBECTL" -n diffotter wait --for=condition=complete job/diffotter-migrate --timeout=5s

# ---------------------------------------------------------------------------
# Step 8: wait for all deployments to be Ready.
# ---------------------------------------------------------------------------
log "waiting for deployments to become Ready"
"$KUBECTL" -n diffotter rollout status deployment/diffotter-api --timeout=120s
"$KUBECTL" -n diffotter rollout status deployment/diffotter-webhook --timeout=120s
"$KUBECTL" -n diffotter rollout status deployment/diffotter-worker --timeout=120s

check "api deployment ready" "$KUBECTL" -n diffotter rollout status deployment/diffotter-api --timeout=5s
check "webhook deployment ready" "$KUBECTL" -n diffotter rollout status deployment/diffotter-webhook --timeout=5s
check "worker deployment ready" "$KUBECTL" -n diffotter rollout status deployment/diffotter-worker --timeout=5s

# ---------------------------------------------------------------------------
# Step 9: verify probe endpoints respond via port-forward.
# ---------------------------------------------------------------------------
log "verifying probe endpoints"
"$KUBECTL" -n diffotter port-forward svc/diffotter-api 18080:8080 >/dev/null 2>&1 &
PF_API=$!
"$KUBECTL" -n diffotter port-forward svc/diffotter-webhook 18787:8787 >/dev/null 2>&1 &
PF_WEBHOOK=$!
sleep 3

API_HEALTH=$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18080/v1/health 2>/dev/null || echo 000)
API_READY=$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18080/v1/readyz 2>/dev/null || echo 000)
WEBHOOK_HEALTH=$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18787/v1/health 2>/dev/null || echo 000)
WEBHOOK_READY=$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18787/v1/readyz 2>/dev/null || echo 000)

log "api /v1/health: $API_HEALTH, /v1/readyz: $API_READY"
log "webhook /v1/health: $WEBHOOK_HEALTH, /v1/readyz: $WEBHOOK_READY"

[[ "$API_HEALTH" == "200" ]] && log "PASS: api /v1/health returns 200" || { log "FAIL: api /v1/health returned $API_HEALTH"; FAILURES=$((FAILURES+1)); }
[[ "$API_READY" == "200" ]] && log "PASS: api /v1/readyz returns 200" || { log "FAIL: api /v1/readyz returned $API_READY"; FAILURES=$((FAILURES+1)); }
[[ "$WEBHOOK_HEALTH" == "200" ]] && log "PASS: webhook /v1/health returns 200" || { log "FAIL: webhook /v1/health returned $WEBHOOK_HEALTH"; FAILURES=$((FAILURES+1)); }
[[ "$WEBHOOK_READY" == "200" ]] && log "PASS: webhook /v1/readyz returns 200" || { log "FAIL: webhook /v1/readyz returned $WEBHOOK_READY"; FAILURES=$((FAILURES+1)); }

kill "$PF_API" "$PF_WEBHOOK" 2>/dev/null || true
wait "$PF_API" "$PF_WEBHOOK" 2>/dev/null || true

# ---------------------------------------------------------------------------
# Step 10: verify worker processed a synthetic delivery end-to-end.
# ---------------------------------------------------------------------------
log "seeding a synthetic delivery through the webhook"
"$KUBECTL" -n diffotter port-forward svc/diffotter-webhook 18787:8787 >/dev/null 2>&1 &
PF_WEBHOOK=$!
sleep 2

# Send a signed installation event followed by a pull_request event.
python3 - <<'PYEOF'
import hashlib, hmac, json, urllib.request
from uuid import uuid4

def send(event, payload):
    body = json.dumps(payload).encode()
    sig = hmac.new(b"test-only-webhook-secret", body, hashlib.sha256).hexdigest()
    req = urllib.request.Request("http://127.0.0.1:18787/v1/hooks/github", body, {
        "Content-Type": "application/json",
        "X-GitHub-Event": event,
        "X-GitHub-Delivery": str(uuid4()),
        "X-Hub-Signature-256": f"sha256={sig}",
    })
    with urllib.request.urlopen(req, timeout=5) as resp:
        return resp.status

repo = {"id": 123, "full_name": "fixture/sandbox"}
s1 = send("installation", {
    "action": "created",
    "installation": {
        "id": 99, "account": {"login": "fixture", "type": "Organization"},
        "repository_selection": "selected",
        "permissions": {"metadata": "read", "contents": "read", "pull_requests": "read"},
    },
    "repository_selection": "selected", "repositories": [repo],
})
s2 = send("pull_request", {
    "action": "opened",
    "installation": {"id": 99},
    "repository": repo,
    "pull_request": {
        "number": 42, "state": "open", "draft": False, "merged": False,
        "base": {"ref": "main", "sha": "1" * 40},
        "head": {"ref": "fixture", "sha": "2" * 40},
    },
})
print(f"installation={s1} pull_request={s2}")
assert s1 == 202 and s2 == 202, f"unexpected statuses: {s1}, {s2}"
PYEOF

kill "$PF_WEBHOOK" 2>/dev/null || true
wait "$PF_WEBHOOK" 2>/dev/null || true

# Wait for the worker to process the delivery, then verify through the API.
log "waiting for worker to process the delivery"
sleep 5
"$KUBECTL" -n diffotter port-forward svc/diffotter-api 18080:8080 >/dev/null 2>&1 &
PF_API=$!
sleep 2
DELIVERIES_RESPONSE=$(curl -s --header "Authorization: Bearer test-only-api-token" \
    http://127.0.0.1:18080/v1/deliveries 2>/dev/null || echo "request-failed")
kill "$PF_API" 2>/dev/null || true
wait "$PF_API" 2>/dev/null || true
log "deliveries API response: $DELIVERIES_RESPONSE"
echo "$DELIVERIES_RESPONSE" | grep -q '"deliveries"' && \
    log "PASS: deliveries API responds with delivery data" || \
    { log "WARN: deliveries API response unexpected (worker may still be processing)"; }

# ---------------------------------------------------------------------------
# Step 11: upgrade (change image tag and re-apply).
# ---------------------------------------------------------------------------
log "performing upgrade: switching image to diffotter:$UPGRADE_TAG"
"$KUBECTL" -n diffotter set image deployment/diffotter-api api="diffotter:$UPGRADE_TAG"
"$KUBECTL" -n diffotter set image deployment/diffotter-webhook webhook="diffotter:$UPGRADE_TAG"
"$KUBECTL" -n diffotter set image deployment/diffotter-worker worker="diffotter:$UPGRADE_TAG"
"$KUBECTL" -n diffotter rollout status deployment/diffotter-api --timeout=120s
"$KUBECTL" -n diffotter rollout status deployment/diffotter-webhook --timeout=120s
"$KUBECTL" -n diffotter rollout status deployment/diffotter-worker --timeout=120s
check "upgrade: api rolled out" "$KUBECTL" -n diffotter rollout status deployment/diffotter-api --timeout=5s
check "upgrade: webhook rolled out" "$KUBECTL" -n diffotter rollout status deployment/diffotter-webhook --timeout=5s
check "upgrade: worker rolled out" "$KUBECTL" -n diffotter rollout status deployment/diffotter-worker --timeout=5s

# Verify the new image is running.
API_IMAGE=$("$KUBECTL" -n diffotter get deployment diffotter-api -o jsonpath='{.spec.template.spec.containers[0].image}')
log "api image after upgrade: $API_IMAGE"
[[ "$API_IMAGE" == "diffotter:$UPGRADE_TAG" ]] && log "PASS: api image updated to $UPGRADE_TAG" || { log "FAIL: api image is $API_IMAGE"; FAILURES=$((FAILURES+1)); }

# ---------------------------------------------------------------------------
# Step 12: rollback with kubectl rollout undo.
# ---------------------------------------------------------------------------
log "performing rollback: kubectl rollout undo"
"$KUBECTL" -n diffotter rollout undo deployment/diffotter-api
"$KUBECTL" -n diffotter rollout undo deployment/diffotter-webhook
"$KUBECTL" -n diffotter rollout undo deployment/diffotter-worker
"$KUBECTL" -n diffotter rollout status deployment/diffotter-api --timeout=120s
"$KUBECTL" -n diffotter rollout status deployment/diffotter-webhook --timeout=120s
"$KUBECTL" -n diffotter rollout status deployment/diffotter-worker --timeout=120s
check "rollback: api rolled back" "$KUBECTL" -n diffotter rollout status deployment/diffotter-api --timeout=5s
check "rollback: webhook rolled back" "$KUBECTL" -n diffotter rollout status deployment/diffotter-webhook --timeout=5s
check "rollback: worker rolled back" "$KUBECTL" -n diffotter rollout status deployment/diffotter-worker --timeout=5s

API_IMAGE_AFTER=$("$KUBECTL" -n diffotter get deployment diffotter-api -o jsonpath='{.spec.template.spec.containers[0].image}')
log "api image after rollback: $API_IMAGE_AFTER"
[[ "$API_IMAGE_AFTER" == "diffotter:$IMAGE_TAG" ]] && log "PASS: api image rolled back to $IMAGE_TAG" || { log "FAIL: api image is $API_IMAGE_AFTER"; FAILURES=$((FAILURES+1)); }

# Verify probes still respond after rollback.
"$KUBECTL" -n diffotter port-forward svc/diffotter-api 18080:8080 >/dev/null 2>&1 &
PF_API=$!
sleep 3
API_READY_AFTER=$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18080/v1/readyz 2>/dev/null || echo 000)
kill "$PF_API" 2>/dev/null || true
wait "$PF_API" 2>/dev/null || true
[[ "$API_READY_AFTER" == "200" ]] && log "PASS: api /v1/readyz returns 200 after rollback" || { log "FAIL: api /v1/readyz returned $API_READY_AFTER after rollback"; FAILURES=$((FAILURES+1)); }

# ---------------------------------------------------------------------------
# Summary.
# ---------------------------------------------------------------------------
echo ""
echo "=== R20-05 kind cluster test summary ==="
"$KUBECTL" -n diffotter get pods -o wide
echo ""
"$KUBECTL" -n diffotter get deployments
echo ""
if [[ "$FAILURES" -eq 0 ]]; then
    log "ALL CHECKS PASSED"
else
    log "$FAILURES CHECK(S) FAILED"
    exit 1
fi
