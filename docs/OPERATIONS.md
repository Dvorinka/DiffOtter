# Deployment and operations

## Source checkout

Use the Go version in [go.mod](../go.mod), Git, and `just` with `golangci-lint` for the standard gate. Run `mkdir -p "$HOME/.cache/gotmp"` once before using the recipes. Keep this directory outside the Git checkout: Go test cases that exercise non-repository behavior use it. PostgreSQL and `psql` are needed only for the DB workflow. The synthetic webhook replay also uses Python 3.

```sh
just check
just build
bin/diffotter version --format json
bin/diffotter doctor --format json
```

Local review defaults to offline. `doctor --online` sends a connection probe without an HTTP request or credentials. Capture leaves the checkout and index intact. For a surprising result, inspect selector, base/head and patch digest, then state, verdict, coverage and reasons, then evidence anchors. See [CLI](CLI.md) for outputs and return codes.

## Postgres schema and test databases

Set `DIFFOTTER_DSN` to a disposable database's libpq connection string for local rehearsal. Pass `--dsn` explicitly in shared runbooks: service commands and operator setup can resolve the environment or config file, but inspection commands such as `snapshots` and `installations` require the flag. Keep passwords in an operator-managed credential mechanism such as a private password file: process arguments and environment can be inspected on the host.

On a fresh disposable database, use the embedded migrator. The first call applies 10 migrations at v1.0.0; the second applies zero. Do not pass a full migration file to `psql -f`: it contains both Up and Down sections.

```sh
(
  set -eu
  : "${DIFFOTTER_DSN:?set a disposable Postgres DSN}"
  bin/diffotter migrate --dsn "$DIFFOTTER_DSN"
  bin/diffotter migrate --dsn "$DIFFOTTER_DSN"
  bin/diffotter doctor --dsn "$DIFFOTTER_DSN" --format json
)
```

The current schema has 12 base tables plus the migration ledger. [Migration 0009](../internal/store/migrations/0009_pr_metadata_and_indexes.sql) adds PR metadata and indexes; [0010](../internal/store/migrations/0010_issue_context.sql) adds bounded issue context. The migrator can baseline supported legacy schemas; take a backup and verify on a disposable copy before relying on this. `api serve`, `webhook serve` and `worker` support `--auto-migrate`.

For retention hygiene and scoped data removal:
- `diffotter retention prune --dsn "$DIFFOTTER_DSN" --older-than 30d` (or `POST /v1/admin/retention/prune`) runs in dry-run mode by default; pass `--apply` (or `apply: true`) to remove old terminal deliveries and clear patch bytes on superseded/canceled snapshots while preserving metadata, findings, and audit history.
- `diffotter retention export --repo owner/repo --dsn "$DIFFOTTER_DSN"` (or `GET /v1/repos/{owner}/{repo}/export`) outputs a workspace-scoped JSON audit bundle excluding secrets, raw patches, and webhook bodies.
- `diffotter retention delete-repo --repo owner/repo --confirm owner/repo --dsn "$DIFFOTTER_DSN"` (or `DELETE /v1/repos/{owner}/{repo}/data`) deletes snapshots (cascading runs, findings, notes, reviews, intents) and repo-scoped learned rules while retaining the repository row.

Rehearse backup/restore parity on disposable databases with `bash scripts/backup_restore_drill.sh` (or `just backup-drill`), and generate a CycloneDX 1.5 dependency SBOM with `just sbom`.

Optional API and publication guards:
- `DIFFOTTER_API_TOKEN`: enables bearer authentication on the API except `/v1/health`, `/v1/readyz`, and `/v1/meta`. Metrics require the token when configured. The web UI keeps it in `sessionStorage`. This is a trusted instance-operator credential, not a per-user or per-workspace token. Restrict API/UI access to operators until [R05-06](COMPLETION.md#r05-06-team-access-and-actor-identity) passes.
- `DIFFOTTER_PUBLISH_ENABLED`: defaults to `false` (shadow mode). Live publishing (`POST /v1/runs/{runId}/publish`) requires both this global opt-in and per-repository opt-in (`repositories.publish_enabled = TRUE` via `PATCH /v1/repos/{owner}/{repo}`), matching write scopes, and a complete matched snapshot.
- `DIFFOTTER_PROVIDER_INPUT_COST_PER_1M` / `DIFFOTTER_PROVIDER_OUTPUT_COST_PER_1M`: optional pricing inputs for worker token cost calculation; omitted values keep `costKnown: false`.

## Readiness, metrics, logging, and security headers (v1.0.0)

- **Readiness and health probes:** both `diffotter api serve` and `diffotter webhook serve` expose `GET /v1/health` (liveness) and `GET /v1/readyz` (readiness). In Postgres mode readiness returns `200` only when the DB responds and no migrations are pending, and `503` otherwise without echoing raw database errors. The webhook response does not include migration counts; inspect those via the API, metrics or `doctor`. Docker Compose and the image `HEALTHCHECK` probe `/v1/readyz`.
- **Prometheus metrics:** `GET /v1/metrics` emits Prometheus text exposition (`diffotter_info`, `diffotter_http_requests_total`, `diffotter_migrations_applied`, `diffotter_migrations_pending`, `diffotter_deliveries`, `diffotter_installations_total`, `diffotter_repositories_total`). Protect it with `DIFFOTTER_API_TOKEN` in production:

```yaml
scrape_configs:
  - job_name: diffotter
    metrics_path: /v1/metrics
    authorization:
      type: Bearer
      credentials_file: /run/secrets/diffotter_api_token
    static_configs:
      - targets: ["diffotter-api:8080"]
```

- **Structured request logging:** pass `--log-format text|json|off` (default `text`) to `diffotter api serve`. Logs record HTTP method, path only (never query strings, headers, tokens, or bodies), status code, bytes written, and duration in milliseconds.
- **HTTP security headers:** all API and webhook responses carry `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Permissions-Policy: camera=(), microphone=(), geolocation=()`, and a strict `Content-Security-Policy` with `script-src 'self'` (the dark-mode bootstrap runs from `/theme-init.js` rather than an inline script).
- **Large-PR benchmarks:** run `just bench` (`go test -bench=. -benchtime=200ms ./internal/patch ./internal/engine`) to verify parser and engine throughput on 100-file diffs.

## Upgrade and rollback runbook

1. **Record and back up:** keep the current image digest, config revision, migration count, and a fresh protected `pg_dump`. The fixture drill tests restore mechanics, not the deployment's backup. Verify the actual backup on an isolated DB before upgrade.
2. **Pause all writes to GitHub:** set `DIFFOTTER_PUBLISH_ENABLED=false` on the API and worker, set worker auto-publish to `off`, apply the config, and stop/drain the worker as needed. `off` alone does not disable manual publish. Confirm the instance is in shadow posture before continuing.
3. **Upgrade:** pin all three services to the same approved digest on your deployment's Compose configuration; the checked-in Compose uses local build contexts. Pull that digest and recreate the services. `--auto-migrate` applies pending migrations before serving.
4. **Verify:** check both listeners' `/v1/readyz` (`200`, expected version and zero pending migrations), protected API metrics, `diffotter doctor --dsn "$DIFFOTTER_DSN" --format json`, drained test delivery, and an exact-head run. Keep writes off.
5. **Roll back:** stop worker processing and keep both write controls off. Restore the previous digest and compare migration compatibility before using the newer DB. If incompatible, recover the verified backup to a separate DB and obtain approval before switching; record the recovery point and any post-backup writes needing reconciliation.
6. **After a publishing rehearsal:** disable the per-repo gate, verify no new DiffOtter objects, remove any DiffOtter required-check dependency before handing control back to the authorized previous publisher, and keep prior audit records and human discussions. Review unknown/pending provider outcomes before resuming.

## Embedded Review Desk UI and Docker Compose

The compiled binary embeds the production React 19 Review Desk (`internal/webui/dist`) built from `web/`:

```sh
just web-build && just build
bin/diffotter ui --demo --listen 127.0.0.1:8080   # labeled sample data (all 9 inbox states)
bin/diffotter ui --local --listen 127.0.0.1:8080  # live local Git checkout capture
bin/diffotter api serve --dsn "$DIFFOTTER_DSN" --listen 127.0.0.1:8080
```

For local Compose, create an environment file from [the template](../.env.example) without overwriting an existing one. Set `POSTGRES_PASSWORD` and `DIFFOTTER_API_TOKEN`. The checked-in port mappings publish to host interfaces; bind them to loopback or restrict them with a proxy/firewall. Run `docker compose up --build` for Postgres and the API. For approved shadow work, configure the webhook secret, then use `docker compose --profile shadow up --build` to also run ingress and the continuous worker. API, webhook and worker share the private `/data` config volume and use `--auto-migrate`. Route only the webhook endpoint through the public HTTPS ingress; keep the operator API private.

The [release workflow](../.github/workflows/release.yml) publishes a multi-arch GHCR image. Pin the intended revision by digest and disable unattended `latest` upgrades. For v1.0.0 use `ghcr.io/dvorinka/diffotter:v1.0.0` or its verified digest in [Handoff](HANDOFF.md#current-verification); the signed-suffix build took over the mutable latest channel. See [release verification](../CONTRIBUTING.md#release-distribution).

Provider fallback and publishing environment (worker service in `docker-compose.yml` passes these through):

- `DIFFOTTER_PROVIDER_FALLBACK_MODELS`: ordered comma-separated fallback models tried after the primary fails. `DIFFOTTER_PROVIDER_FALLBACK_URL` can override the endpoint. If the fallback endpoint differs, the primary key is not inherited; configure a separate fallback key if needed.
- `DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP=true`: allow plain HTTP to private/LAN provider IPs (loopback always allowed; public plain HTTP, hostnames, link-local/cloud-metadata, unspecified, and multicast hosts rejected). Endpoint values are operator configuration, never user input - enable only for private addresses you operate (for example a LAN model proxy).
- `DIFFOTTER_PUBLISH_ENABLED=true` plus `DIFFOTTER_AUTO_PUBLISH_MODE=advisory_check|review_comment|both`: opt-in worker auto-publish after completed runs, still gated per-repo. Default `off` (shadow).

### Start a disposable Postgres without root

The test suites need a real server. This starts a private one on a Unix socket, with no network listener. Run the export and tests in the same shell.

```sh
PG_BIN=$(ls -d /usr/lib/postgresql/*/bin | tail -1)
mkdir -p "$HOME/.cache/gotmp"
PG_DIR=$(mktemp -d "$HOME/.cache/dopg.XXXXXX")   # data: on disk, because /tmp can be a small RAM disk
PG_SOCK=$(mktemp -d /tmp/dopg.XXXXXX)            # socket only: the path must stay under about 100 bytes
"$PG_BIN/initdb" -A trust -U diffotter --no-locale -D "$PG_DIR/db" >/dev/null
"$PG_BIN/pg_ctl" -D "$PG_DIR/db" -l "$PG_DIR/log" \
  -o "-k $PG_SOCK -p 15450 -c listen_addresses='' -c fsync=off" -w start
export DIFFOTTER_TEST_DSN="host=$PG_SOCK port=15450 user=diffotter dbname=postgres sslmode=disable"
just test-db
"$PG_BIN/pg_ctl" -D "$PG_DIR/db" -m fast -w stop
rm -rf "$PG_DIR" "$PG_SOCK"
```

If `initdb` fails, stop and read its error: every later test failure is only a consequence. `fsync=off` is only safe because the data is disposable. Without local Postgres binaries, run `postgres:17-alpine` in Docker with a loopback port and set the DSN to match.

### Integration tests

The DB integration suites in `internal/cli/postgres_test.go` and `internal/store/postgres/postgres_test.go` take their control DSN from `DIFFOTTER_TEST_DSN`, falling back to the local development default at `127.0.0.1:5434` (role `diffotter`). Every test creates its own database (`diffotter_test_*`), applies all migration Up sections, and drops the database at cleanup, so tests never share rows and the batch worker never reprocesses another test's deliveries. The control role needs `CREATEDB`. When `DIFFOTTER_TEST_DSN` is set explicitly, an unreachable database fails the test instead of skipping; without it, an unreachable default skips. CI provides a Postgres service and sets `DIFFOTTER_TEST_DSN`, so DB suites run there instead of skipping. On the original development workstation, `pg_lsclusters` identifies `18/alt` at port 5434 for the default. Check before starting any cluster or applying a migration.

```sh
pg_isready -h 127.0.0.1 -p 5434
go test ./internal/cli ./internal/store/postgres -count=1 -v
# or against any disposable instance:
DIFFOTTER_TEST_DSN="host=127.0.0.1 port=5432 user=postgres password=postgres dbname=postgres sslmode=disable" \
  go test ./internal/cli ./internal/store/postgres -count=1 -v
```

Look for DB test names and `PASS` (not `SKIP`), especially `TestPostgresWebhookAcksAfterPersistence`, `TestWorkerPostgresFetchesPatchAndDetectsStale`, `TestWorkerPostgresLiveStateDraftClosedAndReopen`, `TestWorkerPostgresUninstallCancelsPendingAndStaleReplayDoesNotReactivate`, `TestWorkerPostgresDuplicateHeadAndStaleHeadDoNotDuplicateRuns`, `TestMigrationsEmptySchemaAndUpgrade`, `TestStoreRecordDeliveryConcurrentDuplicate`, `TestStoreDurableClaimConcurrent`, `TestStoreDurableRetryAndDead`, `TestStoreDurableStaleClaimReclaim` and `TestStoreCompleteRunReplacesFindings`. A skipped DB test supplies no DB evidence. Use a disposable database for replay; never point a fixture worker at a database with a real queue.

## Run a shadow smoke without GitHub or a model

This replay uses a disposable, migrated DB. It authenticates a synthetic delivery, verifies deduplication, and shows the offline incomplete/pending state through the CLI. In both terminals, set `DIFFOTTER_CONFIG` to the same unused path in your scratch directory so ambient operator config cannot enable network egress.

In one terminal, in the project root, set `DIFFOTTER_DSN` as above and run:

```sh
DIFFOTTER_GITHUB_WEBHOOK_SECRET=diffotter-local-fixture \
  bin/diffotter webhook serve --dsn "$DIFFOTTER_DSN" --addr 127.0.0.1:8787
```

In a second terminal with the same DB setting, send an installation event to authorize the fixture repository, then a PR event and its duplicate:

```sh
python3 - <<'PY'
import hashlib
import hmac
import json
import urllib.request
from uuid import uuid4

def send(event, payload, expected_statuses):
    body = json.dumps(payload).encode()
    signature = hmac.new(b"diffotter-local-fixture", body, hashlib.sha256).hexdigest()
    req = urllib.request.Request("http://127.0.0.1:8787/v1/hooks/github", body, {
        "Content-Type": "application/json",
        "X-GitHub-Event": event,
        "X-GitHub-Delivery": str(uuid4()),
        "X-Hub-Signature-256": f"sha256={signature}",
    })
    for expected in expected_statuses:
        with urllib.request.urlopen(req, timeout=5) as response:
            print(response.status, response.read().decode().strip())
            assert response.status == expected

repo = {"id": 123, "full_name": "fixture/sandbox"}
send("installation", {
    "action": "created",
    "installation": {
        "id": 99, "account": {"login": "fixture", "type": "Organization"},
        "repository_selection": "selected",
        "permissions": {"metadata": "read", "contents": "read", "pull_requests": "read"},
    },
    "repository_selection": "selected", "repositories": [repo],
}, (202,))
send("pull_request", {
    "action": "opened",
    "installation": {"id": 99},
    "repository": repo,
    "pull_request": {
        "number": 42, "state": "open", "draft": False, "merged": False,
        "base": {"ref": "main", "sha": "1" * 40},
        "head": {"ref": "fixture", "sha": "2" * 40},
    },
}, (202, 200))
PY

env -u DIFFOTTER_GITHUB_APP_ID -u DIFFOTTER_GITHUB_TOKEN -u DIFFOTTER_PROVIDER_MODEL \
  bin/diffotter worker --dsn "$DIFFOTTER_DSN"
bin/diffotter snapshots --dsn "$DIFFOTTER_DSN"
bin/diffotter installations --dsn "$DIFFOTTER_DSN"
```

Expect two delivery records, not three; one installation and one PR event. The worker prints an `action=review` line with snapshot/run IDs. Snapshot inspection shows `complete=false latest=true run=pending` with a reason, and installation 99 shows the fixture repository. On a fresh DB, the second worker pass processes zero deliveries and leaves the snapshot/run IDs unchanged. Stop the listener with Ctrl-C.

For a file-mode smoke, create a private temporary directory with `mktemp -d` and replace `--dsn "$DIFFOTTER_DSN"` with `--store "$delivery_dir"` in the listener and worker commands. File mode classifies deliveries only. Use the same signed replay and expect the worker line without snapshot/run IDs.

## Egress and operator configuration

| Process | Inputs | Runtime behavior |
| --- | --- | --- |
| Ingress | `DIFFOTTER_GITHUB_WEBHOOK_SECRET`, `--store` or `--dsn`, optional listener address and cap | Defaults to loopback HTTP. Use a separately managed HTTPS ingress for real deliveries. Stores signed payloads with source-sensitive metadata |
| Worker GitHub access | `DIFFOTTER_GITHUB_APP_ID` and `DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE` or `DIFFOTTER_GITHUB_APP_PRIVATE_KEY`. Static `DIFFOTTER_GITHUB_TOKEN` is a fallback when App ID is unset. `DIFFOTTER_GITHUB_API_URL` is an operator-controlled override | App exchanges tokens and worker reads PR state/files. Keep the override trusted. For no GitHub egress, unset App ID and static token |
| Optional model | Local `review --model`, or Postgres `worker --model` / `DIFFOTTER_PROVIDER_MODEL`. Endpoint is `--provider-url` or `DIFFOTTER_PROVIDER_URL`. Optional key is `DIFFOTTER_PROVIDER_API_KEY` | Sends snapshot identifiers and patch to the selected endpoint. Review logs the request scope before use. Worker logs intent at startup. The key stays out of normal output. Unset the worker model environment variable for deterministic-only operation |
| Inspection | `snapshots --dsn`, `installations --dsn` | Reads local stored data. Treat output as potentially private because findings can reference source and installation metadata |

File mode replays historical deliveries without lease coordination. Postgres mode claims pending or expired deliveries in bounded batches, records attempts and supports `--watch`. Until [R02-04c](COMPLETION.md#r02-04c-worker-claim-ownership) closes, use a single worker per instance and do not assume crash/lease recovery is safe under parallel processing. Until [R02-04d](COMPLETION.md#r02-04d-lost-delivery-outcomes) closes, a delivery can be `done` without a review after a GitHub outage or when it arrives before its installation event. Check for old `pending` runs, and recover with an authorized `/diffotter rerun` comment; GitHub redelivery is deduplicated and will not help. For a live trial, follow [GitHub configuration](GITHUB.md#manual-sandbox-setup) and record evidence in [Evaluation](EVALUATION.md#pilot-harness-workflow).

## Troubleshooting

| Symptom | Inspect | Recovery |
| --- | --- | --- |
| Webhook 401/400/413 | Raw signed bytes, configured secret, required headers, JSON object shape, cap | Correct configuration or delivery and retry the authorized event |
| Webhook 503 | DB connection and migrations, storage permission or disk space | Repair the target store before retrying. Confirm 202 on first successful receipt, or 200 if already recorded |
| Review missing or incomplete | Worker plan, installation and repo access, PR state, head and base, snapshot reasons | Start with the affected replay on isolated data. Flag a fetch/coverage problem even if the worker exits 0 |
| New event appears historical or stale | Stored order, worker decision, live base/head and state | Compare exact revisions and keep historic evidence attached to its original SHA |
| Optional provider errors or spends unexpectedly | Opt-in model settings, endpoint, timeout, patch size, authorization and usage | Stop model-enabled passes, then use an authorized route or deterministic-only workflow |
| Upgrade or access regression | Database revision, code SHA, App installation scope and pending work | Pause the worker, revoke affected access when authorized, and validate backup restoration in isolation before restoring service |

## Pilot operations

Keep evidence for acknowledgement errors, deduplication, queue times, incomplete runs, rate and budget limits, and outdated-head drops using run and delivery IDs. Keep source, prompts, secrets and raw provider data out of default logs and traces. Attach restoration evidence and the observed soak window to [R10-01](COMPLETION.md#r10-01-two-week-shadow-soak). Readiness is a point-in-time database check, not a worker or cohort health claim.
