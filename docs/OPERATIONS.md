# Deployment and operations

## Source checkout

Use the Go version in [go.mod](../go.mod), Git, and `just` with `golangci-lint` for the standard gate. PostgreSQL and `psql` are needed only for the DB workflow. The synthetic webhook replay below also uses Python 3.

```sh
just --list
just check
just build
bin/diffotter version --format json
bin/diffotter doctor --format json
```

Local review defaults to offline. `doctor --online` sends a connection probe without an HTTP request or credentials. Capture leaves the checkout and index intact. For a surprising result, inspect selector, base/head and patch digest, then state, verdict, coverage and reasons, then evidence anchors. See [CLI](CLI.md) for outputs and return codes.

## Postgres schema and test databases

Set shell variable `DIFFOTTER_DSN` to an isolated database's libpq connection string. The application takes this value through `--dsn`. It does not read `DIFFOTTER_DSN` automatically. Keep passwords in an operator-managed credential mechanism such as a private password file, because command arguments can be inspected on the host.

On an **empty disposable database**, apply the Up sections of all migrations in filename order. This example applies them in a single transaction using `psql`. Plain `psql -f` on a full migration would execute both directions. The example creates no goose migration records. For tracked environments use an operator-controlled goose workflow, and inspect its revision ledger before running any migration.

```sh
(
  set -eu
  : "${DIFFOTTER_DSN:?set a disposable Postgres DSN}"
  schema_sql=$(mktemp)
  trap 'rm -f "$schema_sql"' EXIT
  for migration in internal/store/migrations/*.sql; do
    awk '/^-- [+]goose Up$/{up=1; next} /^-- [+]goose Down$/{exit} up' "$migration"
  done > "$schema_sql"
  psql -X -v ON_ERROR_STOP=1 --single-transaction -d "$DIFFOTTER_DSN" -f "$schema_sql"
  psql -X -v ON_ERROR_STOP=1 -d "$DIFFOTTER_DSN" -c '\dt'
)
```

The current base schema has 12 tables and reaches `0010_issue_context.sql`, which adds bounded `issue_context JSONB` to `snapshots` on top of `0009_pr_metadata_and_indexes.sql` (PR metadata columns and 7 B-tree indexes). Migrations are embedded via `internal/store/migrations/embed.go` and applied idempotently with `diffotter migrate --dsn "$DIFFOTTER_DSN"` (creating `diffotter_schema_migrations` and auto-baselining pre-migrated raw-SQL schemas) or by passing `--auto-migrate` to `api serve`, `webhook serve`, or `worker`. Verify database health and migration count with `diffotter doctor --dsn "$DIFFOTTER_DSN" --format json`.

For retention hygiene and scoped data removal:
- `diffotter retention prune --dsn "$DIFFOTTER_DSN" --older-than 30d` (or `POST /v1/admin/retention/prune`) runs in dry-run mode by default; pass `--apply` (or `apply: true`) to remove old terminal deliveries and clear patch bytes on superseded/canceled snapshots while preserving metadata, findings, and audit history.
- `diffotter retention export --repo owner/repo --dsn "$DIFFOTTER_DSN"` (or `GET /v1/repos/{owner}/{repo}/export`) outputs a workspace-scoped JSON audit bundle excluding secrets, raw patches, and webhook bodies.
- `diffotter retention delete-repo --repo owner/repo --confirm owner/repo --dsn "$DIFFOTTER_DSN"` (or `DELETE /v1/repos/{owner}/{repo}/data`) deletes snapshots (cascading runs, findings, notes, reviews, intents) and repo-scoped learned rules while retaining the repository row.

Rehearse backup/restore parity on disposable databases with `bash scripts/backup_restore_drill.sh` (or `just backup-drill`), and generate a CycloneDX 1.5 dependency SBOM with `just sbom`.

Optional API and publication guards:
- `DIFFOTTER_API_TOKEN`: enables constant-time bearer authentication on `/v1/*` (except `/v1/health`, `/v1/readyz`, and `/v1/meta`). Note that `/v1/metrics` requires the bearer token whenever `DIFFOTTER_API_TOKEN` is set. The embedded web UI shows a Riverbed Sign-in screen on `401` and stores the token in `sessionStorage` only.
- `DIFFOTTER_PUBLISH_ENABLED`: defaults to `false` (shadow mode). Live publishing (`POST /v1/runs/{runId}/publish`) requires both this global opt-in and per-repository opt-in (`repositories.publish_enabled = TRUE` via `PATCH /v1/repos/{owner}/{repo}`), matching write scopes, and a complete matched snapshot.
- `DIFFOTTER_PROVIDER_INPUT_COST_PER_1M` / `DIFFOTTER_PROVIDER_OUTPUT_COST_PER_1M`: optional pricing inputs for worker token cost calculation; omitted values keep `costKnown: false`.

## Readiness, metrics, logging, and security headers (v1.0.0)

- **Readiness and health probes:** both `diffotter api serve` and `diffotter webhook serve` expose `GET /v1/health` (liveness) and `GET /v1/readyz` (readiness). In Postgres mode `/v1/readyz` returns HTTP `200 {"status":"ready",...}` only when the database responds and `PendingMigrations == 0`, and HTTP `503 {"status":"not_ready",...}` otherwise without echoing raw database errors. Docker Compose and the image `HEALTHCHECK` probe `/v1/readyz`.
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

1. **Back up first:** capture `pg_dump` (or verify restore parity via `bash scripts/backup_restore_drill.sh`) and save the current image tag (`ghcr.io/dvorinka/diffotter:<prev-tag>`).
2. **Pause publishing (if enabled):** keep `DIFFOTTER_PUBLISH_ENABLED=false` or switch `DIFFOTTER_AUTO_PUBLISH_MODE=off` before upgrading if you need a zero-write window.
3. **Upgrade:** pin the new release tag in `docker-compose.yml` (avoid unpinned `:latest` in production), pull, and restart. `--auto-migrate` applies pending embedded migrations idempotently before serving traffic.
4. **Verify:** check `GET /v1/readyz` (`200`, `"status":"ready"`, expected `"version"`), `GET /v1/metrics`, and `diffotter doctor --dsn "$DIFFOTTER_DSN" --format json`.
5. **Rollback:** stop the worker, re-pin the previous container image tag, restore the pre-upgrade database backup if a future migration dropped columns (migrations `0001..0010` are strictly additive), and confirm `/v1/readyz` returns `200`. If live publishing had been enabled, disable DiffOtter publishing per repo and restore the prior publisher.

## Embedded Review Desk UI and Docker Compose

The compiled binary embeds the production React 19 Review Desk (`internal/webui/dist`) built from `web/`:

```sh
just web-build && just build
bin/diffotter ui --demo --listen 127.0.0.1:8080   # labeled sample data (all 9 inbox states)
bin/diffotter ui --local --listen 127.0.0.1:8080  # live local Git checkout capture
bin/diffotter api serve --dsn "$DIFFOTTER_DSN" --listen 127.0.0.1:8080
```

For containerized deployment, copy `.env.example` to `.env`, set `POSTGRES_PASSWORD`, and run `docker compose up --build` (add `--profile shadow` to run webhook ingress and the continuous `worker --watch` service alongside Postgres and the API, all with `--auto-migrate` and sharing the `diffotter_config:/data` volume via `DIFFOTTER_CONFIG=/data/.diffotter.config.json`).

Release tags also publish a multi-arch container image to GHCR (`ghcr.io/dvorinka/diffotter:<version>` and `:latest`, OCI-labelled with Watchtower opt-in) from the `publish-container` job in `.github/workflows/release.yml`, so a self-hosted Watchtower can pull updates without a local build. Pin a version tag in production; `:latest` follows the newest release.

Provider fallback and publishing environment (worker service in `docker-compose.yml` passes these through):

- `DIFFOTTER_PROVIDER_FALLBACK_MODELS`: ordered comma-separated fallback models tried after the primary fails. `DIFFOTTER_PROVIDER_FALLBACK_URL` / `DIFFOTTER_PROVIDER_FALLBACK_API_KEY` optionally override the fallback endpoint/key (defaults: primary endpoint/key).
- `DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP=true`: allow plain HTTP to private/LAN provider IPs (loopback always allowed; public plain HTTP, hostnames, link-local/cloud-metadata, unspecified, and multicast hosts rejected). Endpoint values are operator configuration, never user input - enable only for private addresses you operate (for example a LAN model proxy).
- `DIFFOTTER_PUBLISH_ENABLED=true` plus `DIFFOTTER_AUTO_PUBLISH_MODE=advisory_check|review_comment|both`: opt-in worker auto-publish after completed runs, still gated per-repo. Default `off` (shadow).

### Integration tests

The DB integration suites in `internal/cli/postgres_test.go` and `internal/store/postgres/postgres_test.go` take their control DSN from `DIFFOTTER_TEST_DSN`, falling back to the local development default at `127.0.0.1:5434` (role `diffotter`). Every test creates its own database (`diffotter_test_*`), applies all migration Up sections, and drops the database at cleanup, so tests never share rows and the batch worker never reprocesses another test's deliveries. The control role needs `CREATEDB`. When `DIFFOTTER_TEST_DSN` is set explicitly, an unreachable database fails the test instead of skipping; without it, an unreachable default skips. CI provides a Postgres service and sets `DIFFOTTER_TEST_DSN`, so DB suites run there instead of skipping. On the original development workstation, `pg_lsclusters` identifies `18/alt` at port 5434 for the default. Check before starting any cluster or applying a migration.

```sh
pg_isready -h 127.0.0.1 -p 5434
go test ./internal/cli ./internal/store/postgres -count=1 -v
# or against any disposable instance:
DIFFOTTER_TEST_DSN="host=127.0.0.1 port=5432 user=postgres password=postgres dbname=postgres sslmode=disable" \
  go test ./internal/cli ./internal/store/postgres -count=1 -v
```

Look for DB test names and `PASS` (not `SKIP`), especially `TestPostgresWebhookAcksAfterPersistence`, `TestWorkerPostgresFetchesPatchAndDetectsStale`, `TestWorkerPostgresLiveStateDraftClosedAndReopen`, `TestWorkerPostgresUninstallCancelsPendingAndStaleReplayDoesNotReactivate`, `TestWorkerPostgresDuplicateHeadAndStaleHeadDoNotDuplicateRuns`, `TestMigrationsEmptySchemaAndUpgrade`, `TestStoreRecordDeliveryConcurrentDuplicate`, `TestStoreDurableClaimConcurrent`, `TestStoreDurableRetryAndDead`, `TestStoreDurableStaleClaimReclaim` and `TestStoreCompleteRunReplacesFindings`. A skipped DB test supplies no DB evidence. Use a fresh or disposable database for operator replay; never the long-lived development database, whose historical deliveries every worker pass reprocesses.

## Run a shadow smoke without GitHub or a model

This replay uses a disposable, migrated DB. It authenticates a synthetic delivery, verifies deduplication, and shows the offline incomplete/pending state through the CLI.

In one terminal, in the project root, set `DIFFOTTER_DSN` as above and run:

```sh
DIFFOTTER_GITHUB_WEBHOOK_SECRET=diffotter-local-fixture \
  bin/diffotter webhook serve --dsn "$DIFFOTTER_DSN" --addr 127.0.0.1:8787
```

In a second terminal with the same DB setting, send a new, then duplicate, signed synthetic delivery:

```sh
python3 - <<'PY'
import hashlib
import hmac
import json
import urllib.request
from uuid import uuid4

body = json.dumps({
    "action": "opened",
    "installation": {"id": 99},
    "repository": {"id": 123, "full_name": "fixture/sandbox"},
    "pull_request": {
        "number": 42, "state": "open", "draft": False, "merged": False,
        "base": {"ref": "main", "sha": "1" * 40},
        "head": {"ref": "fixture", "sha": "2" * 40},
    },
}).encode()
signature = hmac.new(b"diffotter-local-fixture", body, hashlib.sha256).hexdigest()
req = urllib.request.Request("http://127.0.0.1:8787/v1/hooks/github", body, {
    "Content-Type": "application/json",
    "X-GitHub-Event": "pull_request",
    "X-GitHub-Delivery": str(uuid4()),
    "X-Hub-Signature-256": f"sha256={signature}",
})
for expected in (202, 200):
    with urllib.request.urlopen(req, timeout=5) as response:
        print(response.status, response.read().decode().strip())
        assert response.status == expected
PY

env -u DIFFOTTER_GITHUB_APP_ID -u DIFFOTTER_GITHUB_TOKEN -u DIFFOTTER_PROVIDER_MODEL \
  bin/diffotter worker --dsn "$DIFFOTTER_DSN"
bin/diffotter snapshots --dsn "$DIFFOTTER_DSN"
bin/diffotter installations --dsn "$DIFFOTTER_DSN"
```

Expect one delivery record for the generated ID, an `action=review` worker line with snapshot/run IDs, `complete=false latest=true run=pending` with a reason, and installation 99 in the stored summary. Repeat the worker invocation to compare snapshot/run IDs. Stop the listener with Ctrl-C. Repeat this recipe on a fresh DB when exact aggregate counts matter.

For a file-mode smoke, create a private temporary directory with `mktemp -d` and replace `--dsn "$DIFFOTTER_DSN"` with `--store "$delivery_dir"` in the listener and worker commands. File mode classifies deliveries only. Use the same signed replay and expect the worker line without snapshot/run IDs.

## Egress and operator configuration

| Process | Inputs | Runtime behavior |
| --- | --- | --- |
| Ingress | `DIFFOTTER_GITHUB_WEBHOOK_SECRET`, `--store` or `--dsn`, optional listener address and cap | Defaults to loopback HTTP. Use a separately managed HTTPS ingress for real deliveries. Stores signed payloads with source-sensitive metadata |
| Worker GitHub access | `DIFFOTTER_GITHUB_APP_ID` and `DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE` or `DIFFOTTER_GITHUB_APP_PRIVATE_KEY`. Static `DIFFOTTER_GITHUB_TOKEN` is a fallback when App ID is unset. `DIFFOTTER_GITHUB_API_URL` is an operator-controlled override | App exchanges tokens and worker reads PR state/files. Keep the override trusted. For no GitHub egress, unset App ID and static token |
| Optional model | Local `review --model`, or Postgres `worker --model` / `DIFFOTTER_PROVIDER_MODEL`. Endpoint is `--provider-url` or `DIFFOTTER_PROVIDER_URL`. Optional key is `DIFFOTTER_PROVIDER_API_KEY` | Sends snapshot identifiers and patch to the selected endpoint. Review logs the request scope before use. Worker logs intent at startup. The key stays out of normal output. Unset the worker model environment variable for deterministic-only operation |
| Inspection | `snapshots --dsn`, `installations --dsn` | Reads local stored data. Treat output as potentially private because findings can reference source and installation metadata |

A worker pass walks historical deliveries and has no lease coordination. Run one worker at a time against prototype data and supervise each pass. For an approved live trial, follow [GitHub configuration](GITHUB.md#manual-sandbox-setup) and record the scoped evidence in [Evaluation](EVALUATION.md#pilot-harness-workflow).

## Troubleshooting

| Symptom | Inspect | Recovery |
| --- | --- | --- |
| Webhook 401/400/413 | Raw signed bytes, configured secret, required headers, JSON object shape, cap | Correct configuration or delivery and retry the authorized event |
| Webhook 503 | DB connection and migrations, storage permission or disk space | Repair the target store before retrying. Confirm 202 on first successful receipt, or 200 if already recorded |
| Review missing or incomplete | Worker plan, installation and repo access, PR state, head and base, snapshot reasons | Start with the affected replay on isolated data. Flag a fetch/coverage problem even if the worker exits 0 |
| New event appears historical or stale | Stored order, worker decision, live base/head and state | Compare exact revisions and keep historic evidence attached to its original SHA |
| Optional provider errors or spends unexpectedly | Opt-in model settings, endpoint, timeout, patch size, authorization and usage | Stop model-enabled passes, then use an authorized route or deterministic-only workflow |
| Upgrade or access regression | Database revision, code SHA, App installation scope and pending work | Pause the worker, revoke affected access when authorized, and validate backup restoration in isolation before restoring service |

## Planned deployment and recovery

R02 uses source-built commands and a manually prepared database. Later supported deployment needs pinned Compose, TLS/origin and authenticated readiness, recorded migrations, job supervision, health metrics, source retention, permission revocation, and scoped backups. Publication adds a separate pause, outbox reconciliation and rollback. Rehearse restore and upgrade using an isolated copy before claiming support. Track acknowledgement errors, deduplication, queue times, incomplete runs, rate and budget limits, and outdated-head drops using run and delivery IDs. Keep source, prompts, secrets and raw provider data out of default logs and traces. [Release gates](ROADMAP.md#milestones-and-promotion-gates)
