# DiffOtter on Kubernetes

Plain YAML manifests for running DiffOtter on Kubernetes. No kustomize, no
Helm, no operators: `kubectl apply -f` is the only tooling required.

**Tested scope:** these manifests were validated on a local `kind` cluster
(kind v0.33.0, kubectl v1.38.0) with the Docker image built from the
repository `Dockerfile`. This is local kind evidence, not managed production
cluster proof. Live external services (managed Postgres, cloud load
balancers, external secret managers) remain out of scope. See
[OPERATIONS.md](../../docs/OPERATIONS.md) for the full runbook and
[docs/bench/r20-05-scale-bench-results.json](../../docs/bench/r20-05-scale-bench-results.json)
for the measured scale benchmark.

## Files

| File | Purpose |
| --- | --- |
| `namespace.yaml` | The `diffotter` namespace |
| `configmap.yaml` | Non-secret configuration (Postgres host/port/user/dbname, publishing off, team mode off) |
| `secrets.example.yaml` | Template for the `diffotter-secrets` Secret. Do not apply as-is |
| `migrate-job.yaml` | Kubernetes Job that applies embedded Postgres migrations |
| `api.yaml` | API server Deployment + Service (port 8080) |
| `webhook.yaml` | Webhook ingress Deployment + Service (port 8787) |
| `worker.yaml` | Worker Deployment (no Service; polls the Postgres queue) |

## Prerequisites

1. A Postgres database reachable from the cluster. The manifests reference
   `POSTGRES_HOST` in the ConfigMap; point it at your external Postgres or
   an in-cluster instance.
2. The `diffotter-secrets` Secret created out-of-band (see below).
3. A container image. The manifests default to
   `ghcr.io/dvorinka/diffotter:v2.0.0`. For local testing, build from the
   repository `Dockerfile` and load into your cluster.

## Install

```sh
# 1. Create the namespace and non-secret config.
kubectl apply -f namespace.yaml
kubectl apply -f configmap.yaml

# 2. Edit configmap.yaml to point POSTGRES_HOST at your Postgres, then
#    create the Secret with your real values (never commit them):
kubectl -n diffotter create secret generic diffotter-secrets \
  --from-literal=postgres-password='<your-postgres-password>' \
  --from-literal=api-token="$(openssl rand -base64 32)" \
  --from-literal=github-webhook-secret='<your-webhook-secret>'

# 3. Run migrations.
kubectl apply -f migrate-job.yaml
kubectl -n diffotter wait --for=condition=complete job/diffotter-migrate --timeout=120s

# 4. Start the services.
kubectl apply -f api.yaml
kubectl apply -f webhook.yaml
kubectl apply -f worker.yaml

# 5. Verify.
kubectl -n diffotter get pods
kubectl -n diffotter port-forward svc/diffotter-api 8080:8080 &
curl http://127.0.0.1:8080/v1/health
curl http://127.0.0.1:8080/v1/readyz
kill %1
```

## Upgrade

```sh
# 1. Update the image tag in api.yaml, webhook.yaml, worker.yaml and
#    migrate-job.yaml (or use kubectl set image).
kubectl -n diffotter set image deployment/diffotter-api api=ghcr.io/dvorinka/diffotter:v1.1.0
kubectl -n diffotter set image deployment/diffotter-webhook webhook=ghcr.io/dvorinka/diffotter:v1.1.0
kubectl -n diffotter set image deployment/diffotter-worker worker=ghcr.io/dvorinka/diffotter:v1.1.0

# 2. Run migrations for the new version.
kubectl -n diffotter delete job diffotter-migrate --ignore-not-found
kubectl apply -f migrate-job.yaml
kubectl -n diffotter wait --for=condition=complete job/diffotter-migrate --timeout=120s

# 3. Watch the rollout.
kubectl -n diffotter rollout status deployment/diffotter-api
kubectl -n diffotter rollout status deployment/diffotter-webhook
kubectl -n diffotter rollout status deployment/diffotter-worker
```

## Rollback

```sh
# Kubernetes keeps the previous ReplicaSet; undo returns to it.
kubectl -n diffotter rollout undo deployment/diffotter-api
kubectl -n diffotter rollout undo deployment/diffotter-webhook
kubectl -n diffotter rollout undo deployment/diffotter-worker
kubectl -n diffotter rollout status deployment/diffotter-api
```

If the new version applied migrations that the old version cannot read,
restore the pre-upgrade Postgres backup to a separate database and point
the ConfigMap at it before rolling back. See the
[upgrade and rollback runbook](../../docs/OPERATIONS.md#upgrade-and-rollback-runbook).

## Security posture

- All containers run as UID 10001 (non-root), with `allowPrivilegeEscalation: false`,
  `readOnlyRootFilesystem: true`, all capabilities dropped, and
  `seccompProfile: RuntimeDefault`.
- Secrets are referenced via `secretKeyRef` from the `diffotter-secrets`
  Secret. No secret values appear in these manifests.
- Publishing is off by default (`DIFFOTTER_PUBLISH_ENABLED=false`,
  `DIFFOTTER_AUTO_PUBLISH_MODE=off`). No model provider is configured.
- The API and webhook expose `/v1/health` and `/v1/readyz` for probes.
  These are public routes by design; all other API routes require the
  operator token or team-mode principal.

## Resource guidance

Default requests/limits are sized from the R20-05 benchmark on a 16-CPU
host with disposable PostgreSQL 18:

| Component | CPU request | CPU limit | Memory request | Memory limit |
| --- | --- | --- | --- | --- |
| API | 100m | 1 | 128Mi | 512Mi |
| Webhook | 50m | 500m | 64Mi | 256Mi |
| Worker | 100m | 1 | 128Mi | 512Mi |
| Migrate Job | 50m | 500m | 64Mi | 256Mi |

The benchmark measured ~22 MiB RSS per worker processing 1,000 synthetic
deliveries. The 512Mi worker limit leaves headroom for larger patches and
provider responses. Scale worker replicas based on measured queue depth;
the benchmark showed 2 workers nearly triple throughput over 1 worker, with
diminishing returns at 4 workers from Postgres claim-query contention.
