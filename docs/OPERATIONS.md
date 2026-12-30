# Deployment and operations

## Source checkout

Use the Go version in [go.mod](../go.mod), Git, and `just` with `golangci-lint` for the standard gate. Run `mkdir -p "$HOME/.cache/gotmp"` once before using the recipes. Keep this directory outside the Git checkout: Go test cases that exercise non-repository behavior use it. PostgreSQL and `psql` are needed only for the DB workflow. The synthetic webhook replay also uses Python 3.

```sh
just check
just build
bin/diffotter version --format json
bin/diffotter doctor --format json
```

Local review defaults to offline. `doctor --online` sends a connection probe without an HTTP request or credentials. Capture leaves the checkout and index intact. For a surprising result, inspect selector, base/head and patch digest, then state, verdict, coverage and reasons, then evidence anchors. See [CLI](cli.md) for outputs and return codes.

## Postgres schema and test databases

Set `DIFFOTTER_DSN` to a disposable database's libpq connection string for local rehearsal. Pass `--dsn` explicitly in shared runbooks: service commands and operator setup can resolve the environment or config file, but inspection commands such as `snapshots` and `installations` require the flag. Keep passwords in an operator-managed credential mechanism such as a private password file: process arguments and environment can be inspected on the host.

On a fresh disposable database, use the embedded migrator. The first call applies 36 migrations; the second applies zero. Do not pass a full migration file to `psql -f`: it contains both Up and Down sections.

```sh
(
  set -eu
  : "${DIFFOTTER_DSN:?set a disposable Postgres DSN}"
  bin/diffotter migrate --dsn "$DIFFOTTER_DSN"
  bin/diffotter migrate --dsn "$DIFFOTTER_DSN"
  bin/diffotter doctor --dsn "$DIFFOTTER_DSN" --format json
)
```

The current schema has 32 application tables plus the migration ledger, 33 tables in total (migrations `0001` through `0036`, including [0034](../internal/store/migrations/0034_snapshot_skipped_files.sql) `snapshots.skipped_files`, [0035](../internal/store/migrations/0035_providers_usage_budgets.sql) `providers`/`provider_models`/`provider_routing`/`provider_calls`/`budgets`/`budget_reservations`, and [0036](../internal/store/migrations/0036_finding_lifecycle_and_rules.sql) `runtime_settings`/`custom_rules`/`rule_stats` plus finding fingerprint and repo-notice columns).

## Runtime settings registry and managed ENV sync (R51)

Every non-bootstrap operator setting is defined once in `internal/settings/registry.go` (45 typed fields across server, review, providers, budget, publishing, and integrations). Precedence is **persisted override > environment variable > built-in default**; bootstrap-only fields (`configPath`, `dsn`, `apiToken`) remain read-only over API, CLI, and MCP.

- Set `DIFFOTTER_ENV_FILE` (default: `<config-dir>/operator.env`) to keep a managed mode-`0600` ENV projection synchronized automatically via flock, fsync, and atomic rename. Comments and unmanaged keys are preserved verbatim.
- Inspect and reconcile from any surface:
  - UI: **Settings -> This server** (shows `override`, `environment`, `default`, `bootstrap_only`, `restart required`, and ENV sync state).
  - CLI: `diffotter settings <list|get|set|unset|sync|diff|schema|studio>` (secrets require `--value-stdin`; positional secrets exit 2).
  - MCP: `diffotter_settings_list`, `diffotter_settings_get`, `diffotter_settings_propose_set`, `diffotter_settings_apply` (`confirm: true`), `diffotter_settings_sync` (`confirm: true`), and resource `diffotter://settings/schema`.
- Multi-provider, budget, stats, and stack CLI commands:
  - `diffotter providers <list|add|test|order|remove|models>` (keys via `--api-key-stdin`).
  - `diffotter budget <show|set> --monthly <usd> --per-pr <usd> --warn-percent <n> --action <free_or_local|deterministic_only|warn_only>`.
  - `diffotter stats [--demo | --api-url <url>] [--format text|json]` (completion health, spend/tokens, open/fixed findings, noisy rule alerts).
  - `diffotter stack [--base <ref>] [--format text|json]` (local Git branch stack detection).

## Existing migration notes (0009-0033)

The earlier schema added 23 application tables plus the migration ledger, 24 tables in total. [Migration 0009](../internal/store/migrations/0009_pr_metadata_and_indexes.sql) adds PR metadata and indexes; [0010](../internal/store/migrations/0010_issue_context.sql) adds bounded issue context; [0011](../internal/store/migrations/0011_delivery_retry.sql) adds `deliveries.next_attempt_at` for bounded retry backoff; [0012](../internal/store/migrations/0012_publish_claims.sql) adds publication claims (`idempotency_key` with a partial unique index, `attempts`, `claim_expires_at`, `last_error`) and the `unknown` publish state; [0013](../internal/store/migrations/0013_principals.sql) adds `principals` and `memberships`; [0014](../internal/store/migrations/0014_actor_ids.sql) adds nullable `actor_id` columns to `finding_audits`, `file_reviews`, `review_notes`, `publish_intents` and `learned_rules`; [0015](../internal/store/migrations/0015_forge_columns.sql) adds `forge` columns (default `github`) to installations, repositories and deliveries with forge-scoped uniqueness for installation IDs, provider repository IDs and delivery IDs; [0016](../internal/store/migrations/0016_oidc_principals.sql) adds exact OIDC issuer/subject links to principals; [0017](../internal/store/migrations/0017_scim_provisioning.sql) adds SCIM external ID, display name and update metadata to principals plus durable `scim_groups` and `scim_group_members` tables; [0018](../internal/store/migrations/0018_audit_events.sql) adds the append-only `audit_events` table with no foreign keys, so repository, workspace or principal deletion never cascades into audit history; [0019](../internal/store/migrations/0019_workspace_retention.sql) adds the nullable `workspaces.retention_days` column (bounded 1..3650) for per-workspace retention; [0020](../internal/store/migrations/0020_finding_suggestions.sql) adds the `findings.suggestions` JSONB column (NOT NULL DEFAULT '[]', bounded array check) for opt-in deterministic fix suggestions; [0021](../internal/store/migrations/0021_command_replies.sql) adds the `command_replies` table (no foreign keys) recording deterministic PR command replies with their outcome, state, exact reply body, idempotency key and claim fencing for gated idempotent comment replies. [0022](../internal/store/migrations/0022_run_unanchored.sql) adds `runs.unanchored_results` (JSONB array, bound check) storing external SARIF results that could not be anchored to visible changed lines (with explicit reasons) so exports never silently drop them. [0023](../internal/store/migrations/0023_run_docstrings.sql) adds `runs.docstring_suggestions` (JSONB array, bound check) storing opt-in Go docstring suggestions for human review only. [0024](../internal/store/migrations/0024_run_prereview.sql) adds `snapshots.pr_body` (bounded PR description captured for deterministic pre-merge check reruns), `runs.merge_risk` (nullable JSONB object, bound check) storing the deterministic Level 1-5 merge-risk rating, `runs.premerge_checks` (JSONB array, bound check) storing evaluated configured pre-merge check results, and the `premerge_check_ignores` table (run_id, check_id, actor, nullable actor_id, bounded reason, created_at; primary key (run_id, check_id)) recording durable human check ignores with the verified actor. [0025](../internal/store/migrations/0025_run_finishing_touches.sql) adds `runs.finishing_touches` (JSONB array NOT NULL DEFAULT '[]', bounded array/char_length check) storing opt-in named finishing-touch recipe results (deterministic reviewable patches or supervised agent prompts) for human approval only; recipes are never applied automatically. [0026](../internal/store/migrations/0026_webhook_outbox.sql) adds the `webhook_outbox` table (id, destination_id, destination_url, event_type, bounded `payload` JSONB with a 256 KiB check, `payload_sha256`, unique `dedupe_key`, state pending/delivered/dead, attempts fencing, claim lease, `next_attempt_at` backoff, bounded redacted `last_error`, created/delivered timestamps) backing the opt-in signed outbound webhook outbox (R30-17). [0027](../internal/store/migrations/0027_policy_overrides.sql) adds the `policy_overrides` table (workspace_id, nullable repository_id, bounded `policy` JSONB object with a 64 KiB check, updated_by, nullable actor_id, updated_at; partial unique indexes for the workspace scope and the (workspace, repository) scope) backing the persistent scoped review policy overrides managed by the R30-18 review settings studio. [0028](../internal/store/migrations/0028_queue_saved_views.sql) adds the `queue_saved_views` table (id, workspace_id, name bounded 1..80 chars, bounded `filters` JSONB object with an 8 KiB check, created_by, nullable actor_id, created_at; unique index on (workspace_id, name) and a (workspace_id, created_at) index) backing the workspace triage queue saved filter views (R30-19). [0029](../internal/store/migrations/0029_delivery_claim_indexes.sql) adds partial indexes `deliveries_pending_due_idx (created_at, id) WHERE work_state = 'pending'` and `deliveries_claimed_expiry_idx (claimed_at, id) WHERE work_state = 'claimed'` backing the single-statement atomic claim CTE plus `snapshots_repo_pr_created_idx (repository_id, pull_request_number, created_at, id)` backing PR-scoped snapshot metadata lookup (R40-01). [0030](../internal/store/migrations/0030_finding_support.sql) adds nullable bounded JSONB columns `findings.support` (advisory-only finding assessment) and `runs.support_summary` (aggregate supporting decision model summary and usage/cost), both 8 KiB checked; both columns stay null for deterministic-only runs. [0031](../internal/store/migrations/0031_fix_pr_intents.sql) extends the `publish_intents.mode` check constraint with `fix_pr` for durable automatic fix pull request intents. [0032](../internal/store/migrations/0032_agent_tokens.sql) adds `principals.description`, `principals.last_client` and `principals.last_connected_at` for scoped agent token descriptions and Connect-page last-connected timestamps using `ADD COLUMN IF NOT EXISTS` so partially present schemas finish idempotently without data loss; the baseline predicate requires all three columns and existing rows receive blank `description`/`last_client` defaults and a null `last_connected_at` (no new tables). [0033](../internal/store/migrations/0033_review_looks.sql) adds `review_looks` for saved review looks. The three 0029 indexes build with `CREATE INDEX CONCURRENTLY` outside a migration transaction so populated databases keep accepting writes while they build; a failed concurrent build leaves an invalid index that the migrator drops before retrying. The migrator can baseline supported legacy schemas; take a backup and verify on a disposable copy before relying on this. `api serve`, `webhook serve` and `worker` support `--auto-migrate`.

For retention hygiene and scoped data removal:
- `diffotter retention prune --dsn "$DIFFOTTER_DSN" [--older-than 30d] [--apply]` is the local Postgres-only command; `diffotter workspace retention prune [--older-than 30d] --dry-run|--yes` calls the remote `POST /v1/admin/retention/prune` route on the configured server and requires either an explicit preview (`--dry-run`, `apply: false`) or destructive confirmation (`--yes`, `apply: true`), never silently pruning. The API also supports `apply: true` directly to remove old terminal deliveries and clear patch bytes on superseded/canceled snapshots while preserving metadata, findings, and audit history. Cutoff precedence: an explicit `--older-than` (any positive duration, including sub-day values) overrides every workspace retention setting with one global window; when omitted, each workspace's `retention_days` applies to its snapshots and the 30-day global default is the fallback. Deliveries are instance-scoped (no workspace foreign key), so they always use the global window: the explicit value when given, otherwise the 30-day default. The report states its `retentionMode` (`explicit` or `per-workspace`) and lists the effective cutoff of each workspace with its own setting.
- `diffotter retention set --dsn "$DIFFOTTER_DSN" --workspace <id|name> --days <n|off>` (or `PUT /v1/workspace/retention?workspace=<id|name>` with `{"retentionDays": n|null}`) sets or clears a workspace's retention window (1..3650 days; `off`/null restores the inherited global default). `diffotter retention show --dsn "$DIFFOTTER_DSN" --workspace <id|name>` (or `GET /v1/workspace/retention?workspace=<id|name>`) reports the setting, its effective days and its source (`workspace` or `global-default`). Both API routes are operate-capability routes scoped to workspace membership; changes are recorded in the audit log as `settings.workspace.retention`.
- `diffotter retention export --repo owner/repo --dsn "$DIFFOTTER_DSN"` (or `GET /v1/repos/{owner}/{repo}/export`) outputs a workspace-scoped JSON audit bundle excluding secrets, raw patches, and webhook bodies.
- `diffotter retention delete-repo --repo owner/repo --confirm owner/repo --dsn "$DIFFOTTER_DSN"` (or `DELETE /v1/repos/{owner}/{repo}/data`) deletes snapshots (cascading runs, findings, notes, reviews, intents) and repo-scoped learned rules while retaining the repository row. Audit events for the repository are preserved with their target identifiers intact.

### Audit log

Migration `0018` adds an append-only `audit_events` table recording sign-in (OIDC success/failure and logout), access denials (CSRF, capability, workspace/repository scope, SCIM credential rejection), settings/policy/setup/SCIM mutations, retention prune/export/delete-repo, data exports (findings, handoff, repository, usage, audit), repository data deletion, and publish preview/intent outcomes. Each event carries occurred_at, nullable workspace and principal IDs plus a principal name snapshot, action, target type/id, outcome (`allow`, `deny`, `success`, `failure`), a detail JSONB object capped at 4096 characters, and an optional request ID. Detail keys are allowlisted, sensitive or source-like values are replaced with `[redacted]`, and values are capped at 256 characters. No secrets, tokens, cookies, source or patch text, request bodies, DSNs or raw errors are recorded.

Operator surfaces, both instance-operator only (team principals receive 403):

- `GET /v1/audit-events` with filters `workspace`, `principal`, `action`, `outcome`, `targetType`, `targetId`, `from`, `to`, `before`, `limit` (default 100, maximum 100 per API list page).
- `GET /v1/audit-events/export?format=json` (default and maximum 5000 events).
- `diffotter audit list --dsn "$DIFFOTTER_DSN" [--format text|json]` and `diffotter audit export --dsn "$DIFFOTTER_DSN"` with the same filters (CLI maximum 5000).

Lists are newest first with descending keyset pagination: when `truncated` is true, pass the returned `nextBefore` cursor as `before` to fetch older history. Exports are bounded at 5000 events and report explicit truncation metadata rather than silently dropping history.

Audit appends are best-effort with a 2-second bound: an append failure never changes the primary response, and raw append errors are not logged. Retention prune and repository data deletion do not remove audit events. Append-only is enforced at the application level only (there is no UPDATE or DELETE API); database superusers can still alter or delete rows directly, so protect direct database access. MemStore audit history is volatile and intended for demo, local and test use.

Rehearse backup/restore parity on disposable databases with `bash scripts/backup_restore_drill.sh` (or `just backup-drill`), and generate a CycloneDX 1.5 dependency SBOM with `just sbom`.

Optional API and publication guards:
- `DIFFOTTER_API_TOKEN`: enables bearer authentication on the API except `/v1/health`, `/v1/readyz`, and `/v1/meta`. Metrics require the token when configured. The web UI keeps it in `sessionStorage`. This is a trusted instance-operator credential with full access.
- **Team mode (`DIFFOTTER_TEAM_MODE=true`):** opt-in per-user authorization for Postgres-backed deployments. Startup refuses demo/local storage or a missing operator token. The operator token remains the `operator` principal; named principals authenticate with opaque `dot_` bearer tokens (shown once, stored only as SHA-256 digests) created with `diffotter principal create <name> --dsn "$DIFFOTTER_DSN"`. Grants use `diffotter principal grant <name> --workspace <id|name> [--repo owner/repo] --capability read|review|operate`; `operate` includes `review`, which includes `read`. Lists show only permitted rows and out-of-scope objects return `404` rather than `403`; digest and learned rules require workspace-wide membership; metrics, installations, deliveries, retention and setup remain operator-only. Revoked tokens return `401` on the next request, and `diffotter principal revoke <name>` (or scoped `--workspace --capability [--repo]`) invalidates access. Verified request actors replace any supplied `actor`, `author`, `reviewedBy` or `proposedBy` with the principal name; API responses expose `verified` on audits, file reviews, notes, publish intents and learned rules, and old unverified history stays labeled unverified. `GET /v1/me` returns the caller's name and highest capability. Keep tokens out of command logs and shared files.
- **Single sign-on (OIDC):** with team mode enabled, set `DIFFOTTER_OIDC_ISSUER`, `DIFFOTTER_OIDC_CLIENT_ID`, and the explicit public callback URL `DIFFOTTER_OIDC_REDIRECT_URL` (plus optional `DIFFOTTER_OIDC_CLIENT_SECRET`, `DIFFOTTER_OIDC_SESSION_TTL_SECONDS`, `DIFFOTTER_OIDC_SESSION_SECRET`) to enable OpenID Connect sign-in. The redirect URL is required and is never derived from request headers, so Host/X-Forwarded-* spoofing cannot change the OAuth callback. The issuer must be HTTPS except on loopback; link-local and cloud metadata hosts are rejected. Link each principal to their identity with `diffotter principal link <name> --oidc-issuer <issuer> --oidc-subject <subject> --dsn "$DIFFOTTER_DSN"` (never by email). Users sign in via `GET /v1/auth/oidc/login` (or the "Sign in with single sign-on" link on the landing page); the callback sets an HttpOnly SameSite=Lax session cookie and a double-submit CSRF cookie. Cookie-authenticated unsafe methods require the `X-CSRF-Token` header matching the CSRF cookie; bearer token automation is unaffected. `POST /v1/auth/oidc/logout` clears the session (CSRF-protected) and the Review Desk calls it on sign-out. Revocation takes effect on the next request. `GET /v1/meta` reports `oidcEnabled` and `oidcLoginUrl`. Without `DIFFOTTER_OIDC_SESSION_SECRET`, sessions use an ephemeral key and do not survive restart (a warning is printed).
- `DIFFOTTER_PUBLISH_ENABLED`: defaults to `false` (shadow mode). Live publishing (`POST /v1/runs/{runId}/publish`) requires both this global opt-in and per-repository opt-in (`repositories.publish_enabled = TRUE` via `PATCH /v1/repos/{owner}/{repo}`), matching write scopes, and a complete matched snapshot.
- `DIFFOTTER_PROVIDER_INPUT_COST_PER_1M` / `DIFFOTTER_PROVIDER_OUTPUT_COST_PER_1M`: optional pricing inputs for worker token cost calculation; omitted values keep `costKnown: false`.
- Worker `--policy <path>` cross-repository context (R11-08, off by default): a policy `context.repositories` section naming up to 3 related repositories in the same workspace and installation makes the worker fetch their explicitly listed files read-only for provider runs (64 KiB per file, 256 KiB per run). Files reach the provider prompt only, labeled untrusted, and are recorded in run coverage (`coverage.relatedFiles`) with bytes and digest or a skip reason; raw source is never persisted. A named repository outside the reviewed repository's workspace and installation scope, inactive, or behind missing recorded permissions is refused with zero fetch, and any skipped file flips a provider run to `incomplete`/`unknown` with the reason. Without a configured provider nothing is fetched. See [CLI](cli.md#cross-repository-context-opt-in-worker-provider-runs) for the policy schema.
- Worker `--sarif-in <path>` (R30-04, off by default): reads one bounded external SARIF 2.1.0 file (4 MiB, 500 results) at startup and merges anchored external findings into Postgres worker runs using the deterministic dedup/anchoring rules; malformed input exits 2 at startup. Results that cannot be anchored are stored in `runs.unanchored_results` and shown in API/export output with explicit reasons. DiffOtter never executes tools named in the SARIF file, and `--sarif-in` is rejected without `--dsn` and on `review --pr`. See [CLI](cli.md#external-sarif-ingestion).
- Worker completion and partial ingestion (R41-15): provider requests keep strict per-request caps and deterministically batch large complete text diffs by file/hunk with exact original line mapping, global 24-request/4 MiB budgets, sequential fallback/cancellation handling, stable dedup/sort and honest aggregate usage; skipped/binary paths are excluded and any skipped/oversized chunk, failed batch, incomplete reason or cancellation makes the result non-completed, never clean. Partial GitHub patches recover missing text through bounded contents reads at the exact reviewed base/head SHAs, classify binary/rename/generated/too-large/unavailable/unknown explicitly, preserve available local evidence in `coverage.skipped`/run reasons, and never downgrade a complete snapshot. Completion/cleanup run under separate bounded contexts; expired pending runs are finalized failed/unknown (older than 30 minutes, conditional, `run.finalize` audit), and incomplete/failed runs get a head-specific readiness reason plus a neutral `advisory_check` status only when global/repo publishing opt-in and `advisory_check`/`both` auto-publish mode are enabled (normal complete-run publish gate unchanged). No new migration, default egress, paid path or MCP change; publishing remains off by default.

### SCIM 2.0 provisioning

SCIM is opt-in and requires `DIFFOTTER_TEAM_MODE=true`, Postgres selected with `--dsn`, and a separate `DIFFOTTER_SCIM_TOKEN`. Startup refuses the configuration when team mode or Postgres is missing, when the token is shorter than 32 or longer than 512 bytes, when it contains whitespace or control characters, or when it equals `DIFFOTTER_API_TOKEN`. The token is env-only: it is intentionally excluded from operator config JSON, the setup API and generated browser types, and configstore redaction masks it internally. Use a unique high-entropy value and send it only as `Authorization: Bearer <token>` over HTTPS. Operator tokens, principal tokens and OIDC sessions are not accepted on SCIM routes. The SCIM token is rejected on every normal API route, including public metadata routes.

The base URL is `https://<diffotter-host>/scim/v2`. Write requests require `Content-Type: application/scim+json`; responses and errors use the same media type. Request bodies are capped at 256 KiB. Text fields are bounded, list pages default to 50 and allow at most 100 resources, groups allow at most 500 members, and PATCH allows at most 100 operations.

| Resource | Operations |
| --- | --- |
| Discovery | `GET /scim/v2/ServiceProviderConfig`, `GET /scim/v2/Schemas`, `GET /scim/v2/ResourceTypes` |
| Users | `GET\|POST /scim/v2/Users`; `GET\|PUT\|PATCH\|DELETE /scim/v2/Users/{id}` |
| Groups | `GET\|POST /scim/v2/Groups`; `GET\|PUT\|PATCH\|DELETE /scim/v2/Groups/{id}` |

User `userName` maps to the existing principal name, while `displayName` and `externalId` map to additive principal metadata. Email attributes are ignored and are never used for identity mapping. A SCIM-created principal receives only a random inaccessible credential hash; DiffOtter does not issue a usable bearer token for that principal. SCIM `externalId` is provisioning metadata and does not by itself create an OIDC link. To enable browser sign-in, link the principal to the exact issuer and subject with `diffotter principal link <name> --oidc-issuer <issuer> --oidc-subject <subject> --dsn "$DIFFOTTER_DSN"`; email is never a fallback.

`active=false` sets principal revocation, and `active=true` clears it. User DELETE is deliberately delete-as-deactivate, preserving the principal and historical actor references; it returns 204 and subsequent GET shows `active=false`. Reactivation is supported through PATCH or PUT. PUT without `active` defaults to true, and PATCH `remove` on `active` also restores the default true value. Revocation and reactivation affect existing principal bearer tokens and OIDC session cookies on the next request. User PATCH supports `add`, `replace` and `remove` for `active`, `userName`, `displayName` and `externalId`, except that `userName` cannot be removed.

User list filters support exact `userName eq "value"` and `externalId eq "value"`. Group list filters support `displayName eq "value"` and `externalId eq "value"`. Matching is case-sensitive. `startIndex` is 1-based. Lists read current stored state; there is no watch stream, change log, bulk endpoint or sort support, and unsupported filter operators return a SCIM `invalidFilter` error.

Groups assign access only through the explicit extension below. `displayName` is a label, not an authorization rule. `workspace` accepts an exact workspace ID or name. Optional `repository` accepts a repository ID or `owner/name` inside that workspace. `capability` must be `read`, `review` or `operate`, with the same inheritance as direct memberships. There is no instance-operator capability, and instance-only routes continue to reject every SCIM-provisioned principal.

```json
{
  "schemas": [
    "urn:ietf:params:scim:schemas:core:2.0:Group",
    "urn:ietf:params:scim:schemas:extension:diffotter:2.0:Group"
  ],
  "displayName": "Application reviewers",
  "externalId": "idp-group-123",
  "urn:ietf:params:scim:schemas:extension:diffotter:2.0:Group": {
    "workspace": "shadow",
    "repository": "octo/application",
    "capability": "review"
  },
  "members": [
    {"value": "pr_01JEXAMPLE"}
  ]
}
```

Omit `repository` for a workspace-wide grant. Group responses return the stored workspace and repository IDs in the extension. Group PATCH supports member `add`, `replace` and `remove`, including `members[value eq "<principal-id>"]` for one member, plus `displayName`, `externalId` and extension mapping changes. Direct memberships managed by `diffotter principal grant|revoke` remain separate. Authentication resolves direct and group-derived effective memberships on every request, so member addition, removal, replacement and group deletion apply on the next request without changing tokens or sessions. Group create and replace/PATCH commit attributes and members atomically, and user metadata/active updates commit in one store operation. Group DELETE removes the group and its derived access; it does not delete principals or direct memberships.

Errors use the SCIM Error schema with a string `status` and optional `scimType`. Common responses are 400 for invalid values, filters or PATCH operations, 401 for missing or wrong SCIM credentials, 404 for unknown resources, 409 for duplicate identities, 413 for oversized bodies and 415 for a wrong content type. Internal store details and credentials are not echoed. SCIM is intentionally documented here rather than added to the normal OpenAPI contract, so no web generation or browser contract change is required. Loopback tests cover the protocol and revocation behavior; no live IdP is required or contacted.

## Readiness, metrics, logging, and security headers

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
- **Usage and cost export:** `GET /v1/workspace/usage?from=&to=&format=json|csv` (workspace-wide read membership in team mode) and `diffotter usage --dsn <dsn> [--workspace <id|name>] [--from <rfc3339|date>] [--to <rfc3339|date>] [--format json|csv]` sum recorded run usage by repository, provider and UTC day over an inclusive window (default: the last 30 UTC days). Unknown usage or cost is reported in explicit unknown columns and never counted as zero known usage or cost. The CSV export neutralises formula injection in text cells with a single-quote prefix, so it is safe to open in spreadsheet programs. See [CLI](cli.md#usage-export) for exact bounds and default semantics.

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

Local mode notes (R40): pass `--state-file <path>` (or `DIFFOTTER_LOCAL_STATE_FILE`) to persist human review state (mode 0600, symlink refused); write failures are surfaced as a redacted `localStatePersistError` in loopback `/v1/meta` and beside the Review Desk progress line instead of failing silently. Pass `--state-file-quarantine` to move a corrupt state file to `<path>.bak` and start fresh. The local Review Desk has an opt-in `Auto-refresh` toggle (off by default, persisted in browser storage); when enabled the API subscribes to a debounced local checkout watcher via `GET /v1/events/stream?workspace=local&watch=1`, recaptures changed working tree/index state, and pushes `local.checkout.changed`/`snapshot.captured` events without reloading the page. When the active capture scope has no changed files the desk offers one-click switches to Staged or Base. `diffotter hook install|uninstall|status` manages marker-delimited offline pre-commit/pre-push hooks; foreign hooks are refused unless `--force`.

For local Compose, create an environment file from [the template](../.env.example) without overwriting an existing one. Set `POSTGRES_PASSWORD` and `DIFFOTTER_API_TOKEN`. The checked-in port mappings publish to host interfaces; bind them to loopback or restrict them with a proxy/firewall. Run `docker compose up --build` for Postgres and the API. For approved shadow work, configure the webhook secret, then use `docker compose --profile shadow up --build` to also run ingress and the continuous worker. API, webhook and worker share the private `/data` config volume and use `--auto-migrate`. Route only the webhook endpoint through the public HTTPS ingress; keep the operator API private.

The [release workflow](../.github/workflows/release.yml) publishes a multi-arch GHCR image. Pin the intended revision by digest and disable unattended `latest` upgrades. The v3.2.0 deployment manifests reference `ghcr.io/dvorinka/diffotter:v3.2.0`; pin its verified digest in [Handoff](HANDOFF.md#current-verification). See [release verification](../CONTRIBUTING.md#release-distribution).

Provider fallback and publishing environment (worker service in `docker-compose.yml` passes these through):

- Operator ENV/config provider setup visibility and usage: `Settings -> AI providers` (`GET /v1/providers`) shows the effective `DIFFOTTER_PROVIDER_URL`/`_MODEL`/`_API_KEY`/`_FALLBACK_MODELS`/`_ROUTES` chain as an `Operator ENV / config` card (redacted; keys are never returned) while no managed registry providers are enabled; `GET /v1/meta` exposes the same redacted active summary for the Overview connection rail. `POST /v1/providers` with `{"importLegacy":true}` imports that chain into the managed registry, preserving fallback model/route order, sealed keys and a default fallback rule. Managed registry rows take precedence over operator ENV once any managed provider is enabled.
- Operator ENV/provider-chain calls are recorded in `provider_calls` like managed-registry calls (attempt order, model, latency, outcome/error code, tokens and cost; free-only zero-price calls use `cost_source=free_only`), so Usage/Spend records real traffic even when providers were never imported. Historical `provider_calls` rows can be backfilled once from existing `runs.usage` when upgrading an instance that ran the legacy chain before this change; new runs record automatically.
- `DIFFOTTER_PROVIDER_FALLBACK_MODELS`: ordered comma-separated fallback models tried after the primary fails. `DIFFOTTER_PROVIDER_FALLBACK_URL` can override the endpoint. If the fallback endpoint differs, the primary key is not inherited; configure a separate fallback key if needed.
- `DIFFOTTER_AUTO_FIX_PR=true` (default true; `--auto-fix-pr=false` disables): when global publishing and repository opt-in are enabled and a completed review contains deterministic suggestions (auto-fix enables deterministic suggestion generation for that run even when the repository policy did not opt in), the worker opens a fix pull request (`diffotter/fix-pr<prNumber>-<run suffix>`) against the reviewed branch. It runs independently of `DIFFOTTER_AUTO_PUBLISH_MODE` (off still files fix PRs when the gates allow), applies all non-conflicting suggestions per file atomically from the common reviewed head so adjacent/overlapping context windows do not drop later fixes, and lists stale or conflicting suggestions under `## Conflicts` in the PR body. A durable `publish_intents` row (`mode=fix_pr`, migration `0031`, idempotency key run/head/mode) is claimed before the GitHub write and finished as published/failed/superseded/unknown, so retries and concurrent workers reconcile an existing branch/PR instead of duplicating. Branch names are restricted to safe diffotter namespaced refs, live head/ref/file paths are validated before writes, and 409/422 branch/content/PR races are re-read and reconciled. Requires GitHub App `contents: write` and `pull_requests: write`; missing permission or fix-PR failures are reported on the delivery line (`fix_pr_skip=...` / `fix_pr_err=...`) and never mark the review failed. Repositories without publish opt-in keep default-off shadow behavior. Fix PRs are never merged or approved.
- `DIFFOTTER_PROVIDER_FREE_ONLY=true` and `DIFFOTTER_PROVIDER_ROUTES` (strict JSON array, up to 256 nodes): `providerFreeOnly` locks requests to the exact `https://openrouter.ai/api/v1/chat/completions` endpoint and `:free` model ids, sends zero-price `max_price` provider policy on every call and omits `data_collection` so the operator's OpenRouter account privacy settings govern free endpoints, and rejects any supporting decision model; `providerRoutes` builds an ordered DFS fallback tree (`id`, `parentId`, `model`, optional `endpoint`, optional `credential`) whose root is the implicit `primary` node from `DIFFOTTER_PROVIDER_URL`/`_MODEL`. Blank endpoint inherits the parent endpoint; blank credential inherits only while the resolved endpoint keeps the credential owner's origin (otherwise it drops to `none`, and explicit cross-origin key use is rejected). When the tree is present it overrides `DIFFOTTER_PROVIDER_FALLBACK_MODELS`. `DIFFOTTER_PROVIDER_ROUTE_TIMEOUT` (or worker `--provider-route-timeout`, config `providerRouteTimeoutSeconds`; duration or whole seconds 1..3600) bounds each complete route attempt including its internal retries and inherits `--provider-timeout` when unset; a route that fails is deprioritized behind healthy routes for a bounded in-memory two-minute cooldown per worker.
- `DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP=true`: allow plain HTTP to private/LAN provider IPs (loopback always allowed; public plain HTTP, hostnames, link-local/cloud-metadata, unspecified, and multicast hosts rejected). Endpoint values are operator configuration, never user input - enable only for private addresses you operate (for example a LAN model proxy).
- Optional supporting decision model (advisory only; unset means zero network calls): `DIFFOTTER_SUPPORT_PROVIDER=jev` expands to model `typesafe/jev-1.14` and endpoint `https://openrouter.ai/api/v1/decisions` when unset; `DIFFOTTER_SUPPORT_URL`, `DIFFOTTER_SUPPORT_MODEL`, and `DIFFOTTER_SUPPORT_API_KEY` configure a custom Decisions-compatible endpoint or OpenRouter with your own key (the support key wins; the primary provider key is reused only when the support endpoint has the same scheme://host as the provider endpoint). `DIFFOTTER_SUPPORT_ALLOW_PRIVATE_HTTP=true` permits plain HTTP support endpoints on private LAN IPs, `DIFFOTTER_SUPPORT_ZDR=true|false` overrides the strict ZDR default (OpenRouter defaults to strict ZDR routing with `provider.only=["typesafe/zdr"]`, `data_collection="deny"`, `zdr=true`, `allow_fallbacks=false`), and `DIFFOTTER_SUPPORT_PROVIDER_ONLY` (comma-separated) fails closed with zero HTTP requests when it omits `typesafe`/`typesafe/zdr` for a TypeSafe or OpenRouter request. Supporting assessments never suppress findings, change severity, or change verdicts; deterministic-only review remains unchanged when unset.
- `DIFFOTTER_PUBLISH_ENABLED=true` plus `DIFFOTTER_AUTO_PUBLISH_MODE=advisory_check|review_comment|both`: opt-in worker auto-publish after completed runs, still gated per-repo. Default `off` (shadow).

Published review bodies and automatic fix PR bodies include a dashboard link only when operator `apiBaseUrl` is configured, and the line is labeled `sign-in required` (unsafe, credentialed, query-bearing or non-http(s) URLs are omitted). Dashboard links are never derived from request headers. Public read-only dashboard/share pages and a per-user public/private link preference are not implemented: the API and OIDC/session routes stay protected, admin and team-scope authorization remains required, and tokens, diffs of private repositories and admin settings are never exposed publicly.

Optional review hero artwork is disabled by default. The Review look page offers the images in the public DiffOtter repository as a one-click address; using it means GitHub loads them from `raw.githubusercontent.com`, while DiffOtter itself still requests nothing. To enable it on a self-hosted instance, publish the contents of `assets/review/` (the six `review-hero-*.png` files and the charts folder) at a public HTTPS static path you control (loopback HTTP is allowed for local previews), then set `output.appearance.heroImageBaseUrl` in an operator-managed policy or workspace override. The [review charts](GITHUB.md#optional-charts) use the same base URL; set `output.appearance.charts` to `false` to publish the hero alone. The renderer appends only those fixed filenames and emits one theme-aware `<picture>` at 360px width for the clean, attention or incomplete state; there is no per-PR data, token, query string, tracking pixel, external badge, or DiffOtter-side network fetch. Leave the field unset to keep text-only output; with images disabled the review body remains complete and intentional. See [assets/README.md](../assets/README.md#enable-the-hero-on-a-self-hosted-instance) and [GitHub review presentation](GITHUB.md#review-presentation-and-preview-contract).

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

## PR comment commands and reply inspection

Authorized PR comments (author association OWNER, MEMBER or COLLABORATOR; bots and edited comments ignored) support `/diffotter review`, `/diffotter rerun`, `/diffotter explain <finding-id>`, `/diffotter why <finding-id>`, `/diffotter summarize` and `/diffotter help`, plus `@diffotter` variants. A command must start a plain-text line outside fenced code blocks; finding IDs are bounded to 1-64 lowercase alphanumeric, underscore or dash characters, and comment bodies over 64 KiB carry no command. Comment text is never executed or interpolated into prompts or tools. See [PR commands and help](PR_COMMANDS.md) for the user guide, examples, reply gating and troubleshooting.

`explain`, `why` and `summarize` answer deterministically from the stored run, snapshot, policy revision and finding evidence for the exact current live head SHA of that repository and pull request, with no provider call. If no completed run exists for the exact current head (including when the stored head is stale) or the finding ID is unknown, the reply is a bounded refusal that reveals no old head or finding data.

Reply delivery follows the same publication gates as reviews: global opt-in (`--publish-enabled` / `DIFFOTTER_PUBLISH_ENABLED`), repository opt-in, and issues or pull_requests write permission. Publishing stays off by default. When any gate is closed, or the forge adapter does not implement comment replies, the worker writes nothing externally and records a `previewed` row in `command_replies` (migration 0021) holding the exact reply body that would have been posted, the deterministic outcome (`answered`, `finding_not_found`, `no_completed_run`, `stale_head`) and a `skipped: <reason>` note, plus a `command.reply` audit event. Inspect them with SQL, for example:

```sh
psql "$DIFFOTTER_DSN" -c "SELECT command, outcome, state, left(reply_body, 120) AS preview, last_error FROM command_replies ORDER BY created_at DESC LIMIT 20;"
```

When every gate is open, exactly one comment is posted per command, fenced by a durable claim keyed by forge, comment ID, head, command and finding ID; redelivered comments and ambiguous write outcomes reconcile on the embedded marker instead of duplicating. The worker outcome line reports `reply=<outcome>:<state>` and never includes comment or reply text.

## External dependencies and offline requirements

This is the complete list of things outside DiffOtter's own source tree. Only Postgres is required, and only for server, worker, webhook, team and audit-backed deployments; default local review, `ui --local`, `ui --demo`, the Patch Workbench and `mcp serve --local` need no database, no Node runtime and no network.

| Dependency | Required or optional | Data leaving the machine | What happens when it is down | How to turn it off or replace it |
| --- | --- | --- | --- | --- |
| PostgreSQL 17+ (or 16+, tested on 17/18) | Required for `api serve`, `webhook serve`, `worker` with `--dsn`, team mode, OIDC sessions, SCIM, durable audit and outbox. Optional for local workflows | Database protocol traffic to the configured DSN; generated IDs, snapshots, runs, findings, notes, audit rows. No data leaves the host when Postgres is local/loopback | `readyz` returns 503, API reads/writes and webhook persistence fail closed, worker passes log an error and retry; no silent clean review | Run local mode (`diffotter review`, `ui --local`, `mcp serve --local`, optional `--state-file` JSON persistence) with no DSN; Postgres is the only supported server store (SQLite/MySQL are not supported) |
| Go toolchain (version in `go.mod`), `just`, `golangci-lint` | Required only to build or run repository checks; not needed by the shipped binary | Build cache and module downloads only when you run `go build`/`go test`; no runtime traffic | Build/check commands fail locally; the released binary or an existing checkout build is unaffected | Use a prebuilt release archive with the checksum-verified offline installer, or build from a vendored module cache; no runtime replacement needed |
| Node.js 22+ and pnpm 10 | Required only to rebuild the embedded React UI from `web/`; not needed at runtime | npm registry requests during `pnpm install` only when building from source | `just web-check`/`web-build` fails; the binary's embedded `internal/webui/dist` still serves | Use the committed `internal/webui/dist` assets or release archives; no Node runtime is embedded or called |
| Browser (modern Chrome/Firefox/Safari with ES2020 and SSE) | Optional, only for the embedded Review Desk UI | Browser talks to the DiffOtter API over loopback or your HTTPS reverse proxy; no CDN/font/script origins are loaded | CLI/API still work; the UI cannot render | Use CLI/API/MCP instead, or serve the embedded UI locally; CSP allows self-hosted assets only |
| Docker / Podman / Compose or Kubernetes | Optional deployment tooling; not required to run the binary | Image pulls from your registry/mirror; container logs stay local | Containers fail to start or restart; the binary still runs directly on the host | Run the single binary directly or use systemd; replace container images with the release binary |
| PostgreSQL container image (`postgres:17-alpine` in Compose/CI) | Optional, only for Compose/Kubernetes/CI convenience | Container image pull from your configured registry | Compose/Kubernetes database service unavailable; use any external PostgreSQL 17+ via DSN | Point `DIFFOTTER_DSN` at an existing Postgres or use local mode without a database |
| GitHub Actions runner + actions (checkout, setup-go, setup-node, pnpm, golangci-lint, attest-build-provenance, docker build/push/login/qemu) | Optional CI/release automation in `.github/workflows/`; not required at runtime | Repository source and build artifacts to GitHub Actions and GHCR when CI/release runs | CI checks and automated releases do not run; local `just check`, `just web-check`, `just test-db` remain available | Run the `just` gates locally or use another CI runner; runtime is unaffected |
| One forge API (GitHub/GHES, GitLab, Forgejo, Bitbucket Cloud or Azure DevOps) | Optional read-only enrichment; disabled unless a token/App or URL is configured | Read-only PR/MR state, changed files, diffs and bounded issue metadata; publishing writes only with both explicit publish gates and write scopes open | Worker keeps deliveries retryable/dead-lettered and runs incomplete/unknown (never clean); `doctor --online`/setup verification reports the connection failure | Unset the forge token/App/URL environment variables and config fields; use local Git capture (`diff`, `review`, `ui --local`, `mcp serve --local`) instead |
| One LLM/provider endpoint (OpenAI-compatible chat completions; operator-configured local/self-hosted Ollama, vLLM or llama.cpp, proxy, OpenRouter, or any compatible endpoint with your own credentials) | Optional model review; never required for deterministic offline review | Snapshot identifiers, the bounded patch, optional issue context and explicitly opted-in related-repository files are sent to the configured endpoint; API keys go only to that endpoint (never to a different scheme://host fallback). Exact provider-reported USD cost such as OpenRouter `usage.cost` is recorded when present, otherwise cost stays explicitly unknown unless operator rates are configured. Self-hosted endpoints keep data in-house | Provider runs fail/incomplete with explicit unknown reasons; deterministic analyzers and fix suggestions still work | Leave provider URL/key/model unset, or use `--local-command` (operator-owned process on this machine, credentials stripped, no network) instead; deterministic engine is always available |
| Optional supporting decision model (OpenRouter Jev `typesafe/jev-1.14` or any Decisions-compatible endpoint) | Optional advisory-only finding assessment; unset means zero calls. Configure with `--support-model`/`DIFFOTTER_SUPPORT_*` or the Setup panel | Bounded active finding fields and visible diff excerpts only (max 24 findings, batches of 6, path <=256 B, category <=128 B, message <=500 B, snippet <=1200 B; prompt markers defused and control characters stripped); API key goes only to the configured support endpoint; OpenRouter defaults to strict ZDR routing | Assessments become explicit `abstained`/`skipped`/`unavailable` support records and a visible summary; the deterministic review, findings, severity and verdict are unchanged and the run still completes | Leave support provider/URL/model/key unset; remove the `support` block from config; deterministic review and every other feature work unchanged |
| OIDC identity provider (any OIDC-compliant issuer) | Optional; only for browser SSO in team mode with Postgres | Browser authorization redirect, discovery/JWKS fetch, authorization-code and refresh/token exchange with the configured issuer | New browser sign-ins fail closed; bearer-token automation and existing non-expired sessions continue until expiry/revocation | Leave `DIFFOTTER_OIDC_*` unset and use operator/principal bearer tokens; OIDC is never required for local mode |
| Parcelot scanner API or file | Optional external scan import; unset means zero network calls | Bounded GET pages to the pinned self-hosted HTTPS API with optional Bearer token sent only there; a configured local file makes no network call | Worker marks each run explicitly incomplete/unknown with the fetch/normalize reason; never silently clean | Unset `DIFFOTTER_PARCELOT_URL`/token and use `--sarif-in` with a local bounded SARIF file or built-in analyzers; `DIFFOTTER_PARCELOT_FILE` avoids network entirely |
| Outbound webhook receiver(s) (up to 4 HTTPS destinations) | Optional signed event delivery; unset means zero enqueue and zero calls | HMAC-SHA256-signed deterministic bounded JSON facts (review summary, findings, SARIF facts, handoff facts) POSTed to configured HTTPS URLs; secrets never logged | Delivery retries with backoff, then dead-letters; stored runs and UI are unaffected; inspect/requeue with `diffotter outbox` | Remove `DIFFOTTER_OUTBOX_DESTINATIONS`/`outboxDestinations`; replace with polling the API or exporting JSON/Markdown/SARIF locally |
| Operator-hosted public static asset directory (optional review hero artwork) | Optional; only when `output.appearance.heroImageBaseUrl` is set for GitHub review presentation | GitHub's renderer fetches one of the six fixed public PNGs (`review-hero-*.png`) and a few fixed chart SVGs when displaying a comment; the file names show coarse values such as the risk level or coverage percent; no per-PR data, tokens, query strings, or tracking parameters are in the URLs. DiffOtter itself makes no outbound request | Comments still render as complete text-first GFM without the hero image; policies and previews still work | Leave `output.appearance.heroImageBaseUrl` unset (default), or serve the files from your own HTTPS static directory or internal reverse proxy; the URLs accept HTTPS or loopback HTTP and are validated without credentials, query, fragment, or dot segments |
| Public reverse proxy / TLS terminator (nginx, Caddy, cloud LB) | Optional; needed only to expose the API/webhook/UI beyond loopback | TLS and HTTP traffic you choose to proxy; DiffOtter itself makes no egress for it | External clients cannot reach the service; loopback CLI/UI still work | Run locally on 127.0.0.1 or provide your own proxy; no hosted service required |

Third-party runtime APIs are never required: the default installation makes zero outbound connections, and every optional path above is disabled until an operator configures it explicitly. See [the egress inventory](#egress-inventory), `diffotter doctor --offline`, and [Verifying zero egress in CI](#verifying-zero-egress-in-ci).

## Egress and operator configuration

Adding a new forge or provider adapter follows the [community adapter guide](ADAPTERS.md): adapters compile into the single binary behind the forge/provider boundary, need the configuration fields and redaction rules listed there, and stay "source complete, not live-verified" until an operator approves a live run.

| Process | Inputs | Runtime behavior |
| --- | --- | --- |
| Ingress | `DIFFOTTER_GITHUB_WEBHOOK_SECRET`, `--store` or `--dsn`, optional listener address and cap | Defaults to loopback HTTP. Use a separately managed HTTPS ingress for real deliveries. Stores signed payloads with source-sensitive metadata |
| Worker GitHub access | `DIFFOTTER_GITHUB_APP_ID` and `DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE` or `DIFFOTTER_GITHUB_APP_PRIVATE_KEY`. Static `DIFFOTTER_GITHUB_TOKEN` is a fallback when App ID is unset. `DIFFOTTER_GITHUB_API_URL` is an operator-controlled override | App exchanges tokens and worker reads PR state/files. Keep the override trusted. For no GitHub egress, unset App ID and static token. The override accepts GitHub Enterprise Server base URLs with a path such as `https://ghes.example.com/api/v3`; every request keeps the base path, sends `X-GitHub-Api-Version: 2022-11-28`, and follows pagination and server-host links. Validation rejects link-local, cloud-metadata and unspecified/multicast addresses and requires HTTPS except on loopback (plain HTTP is also allowed to private IPs only for the DiffOtter API base URL, never for the GitHub API base URL) |
| Worker GitLab access | `DIFFOTTER_GITLAB_TOKEN` (read-only API token), optional `DIFFOTTER_GITLAB_API_URL` (default `https://gitlab.com/api/v4`; self-managed path prefixes supported; HTTPS required except loopback; metadata hosts rejected). Ingress uses `DIFFOTTER_GITLAB_WEBHOOK_SECRET` | GitLab API v4 read-only MR/issue/diff fetches; auto-registers projects seen in verified merge request webhooks. Publishing stays off; no GitLab writes are implemented. For no GitLab egress, unset token and URL |
| Worker Forgejo access | `DIFFOTTER_FORGEJO_TOKEN` (read-only API token), `DIFFOTTER_FORGEJO_API_URL` (self-managed, always required for API access; `/api/v1` path; HTTPS required except loopback; metadata hosts rejected). Ingress uses `DIFFOTTER_FORGEJO_WEBHOOK_SECRET` | Forgejo API v1 read-only PR/issue/diff fetches; auto-registers repositories seen in verified pull request webhooks. Publishing stays off; no Forgejo writes are implemented. For no Forgejo egress, unset token and URL |
| Worker Bitbucket Cloud access | `DIFFOTTER_BITBUCKET_TOKEN` (read-only Bearer token), optional `DIFFOTTER_BITBUCKET_API_URL` (default `https://api.bitbucket.org/2.0`; HTTPS required except loopback; metadata hosts rejected). Ingress uses `DIFFOTTER_BITBUCKET_WEBHOOK_SECRET` | Bitbucket Cloud REST API v2 read-only PR/issue/diffstat/diff fetches; auto-registers repositories seen in verified pull request webhooks. Publishing stays off; no Bitbucket writes are implemented. Bitbucket Data Center is out of scope. For no Bitbucket egress, unset token and URL |
| Worker Azure DevOps access | `DIFFOTTER_AZUREDEVOPS_TOKEN` (read-only Personal Access Token sent as HTTP Basic) and `DIFFOTTER_AZUREDEVOPS_API_URL` (organization or collection root, e.g. `https://dev.azure.com/org`; HTTPS required except loopback; metadata hosts rejected). Ingress uses `DIFFOTTER_AZUREDEVOPS_WEBHOOK_SECRET` (Basic and/or HMAC) | Azure DevOps REST API 7.1 read-only pull request, changed-file, item, and work item fetches; auto-registers repositories seen in verified pull request webhooks. Publishing stays off; no Azure DevOps writes are implemented. For no Azure DevOps egress, unset token and URL |
| Optional model | Local `review --model`, or Postgres `worker --model` / `DIFFOTTER_PROVIDER_MODEL`. Endpoint is `--provider-url` or `DIFFOTTER_PROVIDER_URL` (local/self-hosted open-weight server, proxy, OpenRouter, or any operator-chosen OpenAI-compatible endpoint). Optional key is `DIFFOTTER_PROVIDER_API_KEY` or `DIFFOTTER_PROVIDER_API_KEY_FILE` (bounded 16 KiB read, re-read per request for rotating projected tokens; direct env wins) | Sends snapshot identifiers and patch to the selected endpoint. Review logs the request scope before use. Worker logs intent at startup. The key stays out of normal output and is never sent to a different scheme://host fallback. Unset the worker model environment variable for deterministic-only operation |
| Optional supporting decision model | `--support-model` / `DIFFOTTER_SUPPORT_PROVIDER` / `DIFFOTTER_SUPPORT_MODEL` / `DIFFOTTER_SUPPORT_URL` / `DIFFOTTER_SUPPORT_API_KEY` (or `DIFFOTTER_SUPPORT_API_KEY_FILE`), plus `DIFFOTTER_SUPPORT_ALLOW_PRIVATE_HTTP`, `DIFFOTTER_SUPPORT_ZDR`, `DIFFOTTER_SUPPORT_PROVIDER_ONLY`; also configurable in Setup and `diffotter setup --interactive` | Advisory-only bounded finding verification; sends only finding fields and a visible diff excerpt (never the full patch, issue bodies or related-repo context). OpenRouter defaults to strict ZDR routing; provider allowlist omissions fail closed before any HTTP request; redirects refused; 1 MiB response cap; refusals never cached; errors categorical and redacted. Supports exact OpenRouter `usage.cost` in run usage. Never suppresses findings or changes severity/verdict. For no egress, leave all support settings unset |
| OIDC single sign-on | `DIFFOTTER_OIDC_ISSUER`, `DIFFOTTER_OIDC_CLIENT_ID`, `DIFFOTTER_OIDC_REDIRECT_URL` (required explicit public callback URL), optional `DIFFOTTER_OIDC_CLIENT_SECRET`, `DIFFOTTER_OIDC_SESSION_TTL_SECONDS`, `DIFFOTTER_OIDC_SESSION_SECRET`. Requires `DIFFOTTER_TEAM_MODE=true` with Postgres | Browser redirects to the configured issuer for authorization code flow with PKCE S256 using the configured redirect URL (never request Host headers). Discovery, JWKS fetch, and token exchange call the issuer URL. Issuer and redirect URL must be HTTPS except loopback; literal link-local and cloud metadata hosts are rejected. Link principals with `diffotter principal link <name> --oidc-issuer <issuer> --oidc-subject <subject>`. For no OIDC egress, leave issuer, client ID and redirect URL unset |
| SCIM provisioning | `DIFFOTTER_SCIM_TOKEN`, team mode and Postgres | Inbound identity-provider HTTPS requests only. SCIM makes no outbound connections and is disabled when the token is unset |
| Inspection | `snapshots --dsn`, `installations --dsn` | Reads local stored data. Treat output as potentially private because findings can reference source and installation metadata |

File mode replays historical deliveries without lease coordination. Postgres mode claims one pending or expired due delivery at a time under a fenced attempt counter with a 15-minute lease, applies 13-minute processing bounds, backs off retries by one minute then five minutes, and stops after three attempts (`dead`); multiple workers may share one instance. A PR event that arrives before its installation retries with that backoff; repository scope deferrals are final `done` outcomes. GitHub fetch failures keep the incomplete snapshot and pending run visible and retry, with the last attempt marking the run `failed` and the delivery `dead`; patch-unavailable and oversized-patch failures finish the run `incomplete` and the delivery `done`. Requeue a dead delivery with `diffotter deliveries retry <delivery-id> --dsn "$DIFFOTTER_DSN"`, which is refused in any other state. For a live trial, follow [GitHub configuration](GITHUB.md#manual-sandbox-setup) and record evidence in [Evaluation](EVALUATION.md#pilot-harness-workflow).

## Air-gap operation, egress audit and residency

### Egress inventory

Every outbound connection the binary can make, its enabling switch, and its default. **Unset or disabled is the default for every row**; deterministic local review (`diff`, `review` without `--model`/`--support-model`, `eval`, `ui --local`, `ui --demo`, the Patch Workbench) has zero egress.

| Outbound connection | Enabled by (all optional, default unset/off) | What leaves the host |
| --- | --- | --- |
| Model provider (OpenAI-compatible chat completions) | `review --model` / `worker --model` / `DIFFOTTER_PROVIDER_MODEL` with `--provider-url` / `DIFFOTTER_PROVIDER_URL`; optional `DIFFOTTER_PROVIDER_API_KEY` | Snapshot identifiers and the bounded patch to the configured endpoint |
| Supporting decision model (advisory only) | `review --support-model` / `worker --support-model` or `DIFFOTTER_SUPPORT_PROVIDER` / `DIFFOTTER_SUPPORT_MODEL` / `DIFFOTTER_SUPPORT_URL` / `DIFFOTTER_SUPPORT_API_KEY` (worker also honors configured support fields from the operator config file); optional support allowlist/ZDR/private-HTTP settings | Bounded active finding fields (path, side, line range, severity, category, message <=500 B) and the visible hunk excerpt around the anchor (<=1200 B), max 24 findings in batches of 6; never the full patch, issue bodies or related-repository context. API key goes only to the configured support endpoint; OpenRouter defaults to strict ZDR routing and refuses redirects |
| Provider fallback chain and route tree | `DIFFOTTER_PROVIDER_FALLBACK_MODELS` / `_FALLBACK_URL` / `_FALLBACK_API_KEY` (or `_FALLBACK_API_KEY_FILE`), or `DIFFOTTER_PROVIDER_ROUTES` (ordered DFS tree, up to 256 routes) with optional `DIFFOTTER_PROVIDER_FREE_ONLY` and `DIFFOTTER_PROVIDER_ROUTE_TIMEOUT` | Same bounded review payload to each provider attempt in tree order; a key is sent only to its owner origin. Free-only mode sends `max_price` zero without overriding account data policy and routes only to the exact OpenRouter chat completions endpoint with `:free` models. Each route attempt (including internal retries) is bounded by the route timeout, and recently failing routes are deprioritized for a two-minute in-memory cooldown |
| GitHub / GHES API (read-only worker fetch, App token exchange, setup verification, gated publishing) | `DIFFOTTER_GITHUB_APP_ID` + `DIFFOTTER_GITHUB_APP_PRIVATE_KEY(_FILE)`, or static `DIFFOTTER_GITHUB_TOKEN`; `DIFFOTTER_GITHUB_API_URL` overrides the base (default `https://api.github.com`, GHES path prefixes supported) | PR state, files, diffs, issue context; token exchange; publish writes only when both publish gates are open |
| GitLab API v4 (read-only) | `DIFFOTTER_GITLAB_TOKEN`, optional `DIFFOTTER_GITLAB_API_URL` (default `https://gitlab.com/api/v4`) | MR state, diffs, issue context |
| Forgejo API v1 (read-only) | `DIFFOTTER_FORGEJO_TOKEN` + `DIFFOTTER_FORGEJO_API_URL` (self-managed, always required for API access) | PR state, files, diffs |
| Bitbucket Cloud API v2 (read-only) | `DIFFOTTER_BITBUCKET_TOKEN`, optional `DIFFOTTER_BITBUCKET_API_URL` (default `https://api.bitbucket.org/2.0`) | PR state, diffstat, diffs |
| Azure DevOps REST API 7.1 (read-only) | `DIFFOTTER_AZUREDEVOPS_TOKEN` + `DIFFOTTER_AZUREDEVOPS_API_URL` (organization or collection root) | PR state, changed files, file versions, diffs, work item context |
| Cross-repository context fetch (R11-08) | Policy `context.repositories` opt-in AND a configured provider; resolves only inside the reviewed repository's workspace and installation | Explicitly listed files (64 KiB each, 256 KiB per run) from the same forge API as above |
| OIDC single sign-on | `DIFFOTTER_OIDC_ISSUER` + `DIFFOTTER_OIDC_CLIENT_ID` (team mode) | Discovery document, JWKS, and authorization-code token exchange with the issuer |
| Publishing writes | `DIFFOTTER_PUBLISH_ENABLED=true` AND per-repository `publish_enabled` AND matching write scopes; worker auto-publish additionally needs `DIFFOTTER_AUTO_PUBLISH_MODE` | Review bodies, comments and check runs to the forge |
| `doctor --online` reachability probe | Explicit `--online` flag only | A TCP dial / TLS handshake to the configured provider host; no HTTP request, headers or credentials |
| `diffotter setup` remote verification | Explicit `setup` invocation (interactive or verify mode) | Read-only GitHub API calls (app, installation) and provider configuration checks |
| CLI calls to a remote DiffOtter API | `DIFFOTTER_API_URL` / `--api-url` pointing at a non-loopback host (used by `status`, `review --pr`) | Review requests to that API |
| Postgres connection | `DIFFOTTER_DSN` / `--dsn` pointing at a non-loopback host | SQL traffic to that database |
| Parcelot / HEXU scan import (R30-17) | `DIFFOTTER_PARCELOT_URL` + `DIFFOTTER_PARCELOT_PROJECT` (pinned self-hosted HTTPS API, optional `DIFFOTTER_PARCELOT_TOKEN` sent only to that URL) or `DIFFOTTER_PARCELOT_FILE` (local export file, no network); used by `worker` review runs and `diffotter tools parcelot fetch` | Bounded GET page requests to the pinned Parcelot API only; the token goes only to that URL and is never logged; the file source makes no network call |
| Signed outbound webhook outbox (R30-17) | `DIFFOTTER_OUTBOX_DESTINATIONS` (JSON array, at most 4 destinations) or `outboxDestinations` in the operator config file; drained by `worker` passes and `diffotter outbox drain` | HMAC-SHA256-signed bounded JSON payloads (review summary, findings, SARIF facts, handoff facts) POSTed to each configured destination URL; redirects refused; HTTPS required except loopback; metadata/link-local hosts rejected |

Inbound-only surfaces make no outbound connections: webhook ingress (GitHub/GitLab/Forgejo/Bitbucket/Azure DevOps secrets verify signatures or Basic auth locally), SCIM provisioning (`DIFFOTTER_SCIM_TOKEN` authenticates inbound IdP calls), the loopback API/UI listeners, and loopback or Unix-socket Postgres. Local loopback API, UI and database traffic never leaves the host.

The offline audit command is `diffotter doctor --offline` (in `--offline` mode, a non-loopback Postgres DSN fails immediately without opening a network connection). The running API exposes the same non-secret posture flags at `GET /v1/system/sovereignty` and renders them in the Setup and Settings Studio pages (`SovereigntyPanel`).

There is no runtime "kill switch" that blocks egress after configuration: the guarantee is that every egress path requires explicit operator opt-in, and `doctor --offline` audits that opt-in state. Operators who need a hard network guarantee should enforce it with host firewalling or a network namespace; do not treat any DiffOtter setting as a substitute.

The shared egress URL policy (`configstore.ValidateEndpointURL`) rejects literal link-local, unspecified, multicast and known cloud-metadata addresses/hostnames, requires HTTPS except loopback, and rejects URL credentials/query/fragment parts. It does not perform DNS resolution, so an operator-configured hostname that resolves to `169.254.169.254` or another metadata/link-local address is not blocked by this validation; configure only endpoints you trust and enforce DNS/host firewall policy at the network layer.

### Auditing offline posture with `doctor --offline`

`diffotter doctor --offline` adds an `egress` check that fails (exit 1, `healthy=false`) when any egress above is configured: provider endpoint, key or fallback chain; supporting decision model provider/URL/model/key/private-HTTP/ZDR/allowlist; GitHub App credentials, static token or API URL override; GitLab/Forgejo/Bitbucket/Azure DevOps tokens or API URL overrides; OIDC issuer or client; publishing or auto-publish enabled; the Parcelot bridge URL or token; outbox webhook destinations; a non-loopback database DSN; or a non-loopback API base URL. Findings name fields only, never values. It exits 0 only when no egress is configured. `--online` and `--offline` are mutually exclusive (exit 2); default doctor behavior is unchanged. Webhook secrets and the SCIM token are inbound-only and are deliberately not flagged. `doctor` also reports an offline `support-model` check that validates the optional support endpoint policy without sending a request.

```sh
bin/diffotter doctor --offline            # exit 0: zero egress configured
bin/diffotter doctor --offline --format json
```

### Verifying zero egress in CI

`just test-airgap` (or `go test ./internal/cli -run TestAirgap -count=1 -v`) runs [TestAirgapCaptureReviewAPIAndUIWithEgressGuard](../internal/cli/airgap_test.go): it installs a guard transport that fails any non-loopback HTTP request, proves the guard fires with a negative control, then runs capture (`diff`), deterministic review, `doctor --offline`, the local API (`/v1/health`, `/v1/readyz`, `/v1/meta`, `/v1/system/sovereignty`) and the embedded UI over both demo and no-Postgres `--local` stores on loopback, asserting zero blocked attempts. It needs no database and no network. This is a test-process guard, not a host firewall; combine it with `doctor --offline` and host network policy for a hard guarantee.

### Offline install with checksums

[scripts/offline_install.sh](../scripts/offline_install.sh) installs a prebuilt archive with no network access:

```sh
# On a connected machine: download the release archive and its SHA256SUMS,
# transfer both to the air-gapped host by approved media, then:
bash scripts/offline_install.sh \
  --archive diffotter_3.2.0_linux_amd64.tar.gz \
  --checksums SHA256SUMS \
  --prefix /usr/local
```

The script fails closed: it requires a checksum entry matching the archive basename, verifies the SHA-256 digest before extracting anything, rejects archive members with absolute paths or `..` components, installs exactly one `diffotter` binary to `<prefix>/bin/diffotter` with mode 0755, and runs a smoke `version` check. `--dry-run` verifies and prints the plan without writing; `--help` prints usage. Exit codes: 0 installed/verified, 1 verification or install failure (nothing installed), 2 invalid input. Verify the checksum file itself through your approved channel (signed release, internal mirror) before trusting it. Run the synthetic-archive test suite with `just offline-install-test` ([scripts/offline_install_test.sh](../scripts/offline_install_test.sh): happy path, mismatch, tamper, missing entry, traversal and absolute-path rejection, dry-run, usage errors).

### Residency statement

**The operator chooses the host.** DiffOtter is self-hosted software: you decide which machine, network, region and jurisdiction it runs in, and all data stays on infrastructure you control unless you explicitly configure an outbound integration from the inventory above. DiffOtter makes **no compliance or certification claim** (SOC 2, ISO 27001, HIPAA, FedRAMP or any other): no audit, attestation or certification has been performed, and nothing in this repository should be read as one. Statements here describe only tested behavior: the egress inventory above, the `doctor --offline` audit, the air-gap CI test, and the checksum-verified offline installer.

## Parcelot bridge and signed outbox runbook (R30-17)

Both integrations are opt-in and unset by default: no configuration means zero enqueues, zero network calls and zero behavior change.

**Parcelot scan import.** Set `DIFFOTTER_PARCELOT_URL` (pinned self-hosted HTTPS API base, HTTPS required except loopback; metadata, link-local and credentials-in-URL hosts are rejected) with `DIFFOTTER_PARCELOT_PROJECT`, and optionally `DIFFOTTER_PARCELOT_TOKEN` (sent only to that URL as a Bearer header, never logged), or set `DIFFOTTER_PARCELOT_FILE` to a local export file (no network; mutually exclusive with the URL). The worker then fetches and normalizes the bounded export (schemaVersion 1) into SARIF before each review and merges it through the existing `--sarif-in` ingestion path, so findings flow into runs and the security posture dashboard with categories `sarif:parcelot:<rule>` and dependency entries under `dependency:<name>` rules. A configured but unreachable or invalid source marks each run explicitly `incomplete`/`unknown` with the reason - never silently clean. Preview or export the normalized SARIF with `diffotter tools parcelot fetch [--format sarif|json] [--output <path>]`; it never auto-ingests.

**Signed outbound webhook outbox.** Configure at most 4 destinations via `DIFFOTTER_OUTBOX_DESTINATIONS` (JSON array) or `outboxDestinations` in the operator config file, each `{"id": "...", "url": "https://...", "events": ["review_summary", "findings", "sarif", "handoff"], "secret": "..."}`. URLs must pass the shared egress policy (HTTPS except loopback; metadata/link-local/credentials rejected); secrets are never logged, echoed or returned unredacted. Completed runs enqueue one durable item per subscribed destination/event in `webhook_outbox` (migration 0026) with a unique dedupe key, so retried passes never duplicate deliveries. Worker passes drain due items (bounded at 20 per pass); operators can inspect with `diffotter outbox list --dsn "$DIFFOTTER_DSN"`, deliver on demand with `diffotter outbox drain --dsn "$DIFFOTTER_DSN"`, and requeue a dead-lettered item with `diffotter outbox retry <item-id> --dsn "$DIFFOTTER_DSN"`. Every delivery is HMAC-SHA256-signed over the exact payload bytes (`X-DiffOtter-Signature: sha256=<hex>` plus event/delivery/timestamp headers); receivers verify with the shared secret. Retries back off 1m/5m/15m/30m up to 5 attempts and then dead-letter; definite 4xx refusals dead-letter immediately; redirects are refused; items whose destination was removed or whose URL fails the egress policy dead-letter with an explicit reason. Payloads are deterministic bounded JSON (256 KiB cap) built from stored run/snapshot/finding facts only. The outbox is separate from publishing: it never posts GitHub comments or reviews and does not enable any publishing gate. `doctor --offline` flags configured Parcelot and outbox egress (field names only).

## Scale benchmark (R20-05)

`just scale-bench` (or `bash scripts/scale_bench.sh`) measures worker queue throughput across 1, 2 and 4 concurrent workers. It seeds 1,000 synthetic `pull_request.opened` deliveries into a disposable PostgreSQL 18 database (Unix socket, `fsync=off`, no network listener) and runs 1, 2 and 4 `diffotter worker --watch` processes concurrently against the same queue. Each delivery deterministically produces an incomplete snapshot and a pending run in shadow mode: no forge API client and no model provider are configured.

The harness captures, per worker count:

- **Throughput**: deliveries/second and total wall time.
- **Latency**: per-delivery p50/p95/p99 from `created_at` to first observed terminal (`done`/`dead`) state, polled at 25ms via `scripts/scale_bench_seeder.go watch`.
- **Database load**: pg_stat_database counter deltas (transactions, tuples inserted/updated/fetched, blocks read/hit), active connection count, lock count, deadlocks and conflicts.
- **Memory**: aggregate VmRSS of all worker processes, sampled every 100ms.

Output is machine-readable JSON plus a summary table. Use `--keep --output-dir <dir>` to retain per-run evidence (worker logs, transition logs, RSS samples, dbstats snapshots). Set `DIFFOTTER_BENCH_DSN` to run against an existing Postgres server instead of starting a disposable one; the script creates and drops per-run databases.

### Measured results (2026-12-25, final after R40-01 atomic claim CTE and partial indexes)

Host: 16 CPU, Linux 7.0.0, Go 1.27.5, PostgreSQL 18.7, disposable instance on Unix socket with `fsync=off`. Full JSON: [docs/bench/r40-01-scale-bench-results.json](bench/r40-01-scale-bench-results.json). Claim plan: [docs/bench/r40-01-claim-plan.txt](bench/r40-01-claim-plan.txt).

| Workers | Deliveries/s | Wall (s) | p50 (s) | p95 (s) | p99 (s) | Max aggregate RSS | Deadlocks |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | 1,169.76 | 0.855 | 0.503 | 0.840 | 0.887 | 22.3 MiB | 0 |
| 2 | 2,175.60 | 0.460 | 0.318 | 0.473 | 0.496 | 43.8 MiB | 0 |
| 4 | 2,798.89 | 0.357 | 0.250 | 0.349 | 0.370 | 87.4 MiB | 0 |

All 1,000 deliveries reached `done` at every worker count; zero deadlocks, zero rollbacks, zero failed deliveries. R40-01 replaces the multi-statement claim loop with one atomic CTE whose pending and expired-claim branches are separately index-ordered (`deliveries_pending_due_idx` and `deliveries_claimed_expiry_idx`) and merged with `UNION ALL`; `EXPLAIN (ANALYZE, BUFFERS)` shows an `Index Scan using deliveries_pending_due_idx` with one row fetched instead of a `BitmapOr` scan and sort of every pending row. It also adds `snapshots_repo_pr_created_idx (repository_id, pull_request_number, created_at, id)` so `ListSnapshotsMetaByPullRequest` uses an `Index Scan using snapshots_repo_pr_created_idx` (6 shared buffers, 0.06 ms) instead of filtering every repository snapshot. Relative to the R20-05 baseline (`233.35 / 653.74 / 497.99 del/s`), final throughput is higher at every worker count, `tupFetchedDelta` fell from ~1.02M to ~`18K` (~55x lower; `18,678 / 17,446 / 18,636`) and `blksHitDelta` fell from `248K / 679K / 736K` to `96K / 95K / 97K`. No correctness-limiting bottleneck was found.

### Measured baseline (2026-12-24)

Host: 16 CPU, Linux 7.0.0, Go 1.27.5, PostgreSQL 18.7, disposable instance on Unix socket with `fsync=off`. Full JSON: [docs/bench/r20-05-scale-bench-results.json](bench/r20-05-scale-bench-results.json).

| Workers | Deliveries/s | Wall (s) | p50 (s) | p95 (s) | p99 (s) | Max aggregate RSS | Deadlocks |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | 233.35 | 4.285 | 2.555 | 4.137 | 4.290 | 21.7 MiB | 0 |
| 2 | 653.74 | 1.530 | 0.660 | 1.465 | 1.542 | 42.1 MiB | 0 |
| 4 | 497.99 | 2.008 | 0.562 | 1.250 | 1.358 | 83.4 MiB | 0 |

All 1,000 deliveries reached `done` at every worker count; zero deadlocks, zero rollbacks, zero failed deliveries.

**Baseline findings (2026-12-24, since improved by later performance slices and R40-01).**

- **2 workers nearly triple throughput over 1 worker** (233 to 654 del/s). The Postgres claim query (`FOR UPDATE SKIP LOCKED`, one delivery per claim) scales cleanly to 2 concurrent workers.
- **4 workers showed diminishing returns** (498 del/s, slower than 2). The claim query and the per-delivery snapshot listing contended at higher concurrency. `blksHit` delta rose from 248K (1 worker) to 736K (4 workers), indicating buffer-cache pressure.
- **O(n²) snapshot listing**: `applyReview` originally called `ListSnapshotsMeta(repositoryID)` for every delivery, which returned all existing snapshots for the repository. Over 1,000 deliveries this fetched ~1M tuples. Later slices added PR-scoped `ListSnapshotsMetaByPullRequest` and R40-01 made the claim branches index-ordered; the current results are above.
- **Memory scales linearly**: ~21 MiB per worker aggregate RSS. The 512Mi container limit in the Kubernetes manifests leaves substantial headroom.

## Kubernetes deployment (R20-05)

Plain YAML manifests live in [deploy/k8s/](../deploy/k8s/). No kustomize, no Helm: `kubectl apply -f` is the only tooling required. See [deploy/k8s/README.md](../deploy/k8s/README.md) for the full install/upgrade/rollback runbook.

| File | Purpose |
| --- | --- |
| [namespace.yaml](../deploy/k8s/namespace.yaml) | The `diffotter` namespace |
| [configmap.yaml](../deploy/k8s/configmap.yaml) | Non-secret configuration (Postgres host/port/user/dbname, publishing off, team mode off) |
| [secrets.example.yaml](../deploy/k8s/secrets.example.yaml) | Template for the `diffotter-secrets` Secret; do not apply as-is |
| [migrate-job.yaml](../deploy/k8s/migrate-job.yaml) | Kubernetes Job applying embedded Postgres migrations |
| [api.yaml](../deploy/k8s/api.yaml) | API Deployment + Service (port 8080, probes on `/v1/health` and `/v1/readyz`) |
| [webhook.yaml](../deploy/k8s/webhook.yaml) | Webhook ingress Deployment + Service (port 8787, same probes) |
| [worker.yaml](../deploy/k8s/worker.yaml) | Worker Deployment (no Service; exec liveness probe on PID 1) |

All containers run as UID 10001 (non-root) with `allowPrivilegeEscalation: false`, `readOnlyRootFilesystem: true`, all capabilities dropped, and `seccompProfile: RuntimeDefault`. Secrets are referenced via `secretKeyRef` from an external `diffotter-secrets` Secret; no secret values appear in the manifests. The DSN is assembled at runtime from ConfigMap values plus the secret password using Kubernetes `$(VAR)` expansion, so the password never appears in command arguments.

**Tested scope.** `just k8s-test` (`scripts/k8s_kind_test.sh`) builds the real Docker image from the repository `Dockerfile`, loads it into a temporary kind cluster (kind v0.33.0, kubectl v1.38.0), deploys in-cluster Postgres 17 (test-only, not part of the manifests), applies the manifests, runs the migration Job, verifies all three deployments become Ready and both probe endpoints return 200, performs an upgrade (image tag change via `kubectl set image`), then rolls back with `kubectl rollout undo` and verifies pods Ready again. The cluster and port-forwards are cleaned up afterward.

**This is local kind evidence, not managed production cluster proof.** Live external services (managed Postgres, cloud load balancers, external secret managers) remain out of scope. Do not claim Kubernetes support beyond these tested manifests.

**Resource guidance** (from the benchmark above):

| Component | CPU request | CPU limit | Memory request | Memory limit |
| --- | --- | --- | --- | --- |
| API | 100m | 1 | 128Mi | 512Mi |
| Webhook | 50m | 500m | 64Mi | 256Mi |
| Worker | 100m | 1 | 128Mi | 512Mi |
| Migrate Job | 50m | 500m | 64Mi | 256Mi |

Start with 1 worker replica. Scale to 2 when queue depth justifies it; the benchmark measured 2,176 del/s at 2 workers and 2,799 del/s at 4 workers (1.29x, 87.4 MiB aggregate RSS, 0 deadlocks) after R40-01, but contention and write durability vary with hardware and database tuning, so measure before scaling past 2.

## Troubleshooting

| Symptom | Inspect | Recovery |
| --- | --- | --- |
| Webhook 401/400/413 | Raw signed bytes, configured secret, required headers, JSON object shape, cap | Correct configuration or delivery and retry the authorized event |
| Webhook 503 | DB connection and migrations, storage permission or disk space | Repair the target store before retrying. Confirm 202 on first successful receipt, or 200 if already recorded |
| Review missing or incomplete | Worker plan, installation and repo access, PR state, head and base, snapshot reasons | Start with the affected replay on isolated data. Flag a fetch/coverage problem even if the worker exits 0 |
| Delivery `dead` or retrying after an outage | `GET /v1/deliveries`, `diffotter installations --dsn`, delivery `last_error`, latest run state and incomplete reasons | Fix the cause (installation event, scope, GitHub reachability), then `diffotter deliveries retry <delivery-id> --dsn "$DIFFOTTER_DSN"` to requeue a `dead` delivery; the command refuses any other state |
| New event appears historical or stale | Stored order, worker decision, live base/head and state | Compare exact revisions and keep historic evidence attached to its original SHA |
| Optional provider errors or spends unexpectedly | Opt-in model settings, endpoint, timeout, patch size, authorization and usage | Stop model-enabled passes, then use an authorized route or deterministic-only workflow |
| SCIM 401, 409, 413 or 415 | Separate SCIM token, team mode and Postgres startup, duplicate userName/externalId, 256 KiB body cap and `application/scim+json` | Correct the credential or request and retry. Do not reuse the operator token or put the SCIM token in normal API calls |
| Upgrade or access regression | Database revision, code SHA, App installation scope and pending work | Pause the worker, revoke affected access when authorized, and validate backup restoration in isolation before restoring service |

## Pilot operations

Keep evidence for acknowledgement errors, deduplication, queue times, incomplete runs, rate and budget limits, and outdated-head drops using run and delivery IDs. Keep source, prompts, secrets and raw provider data out of default logs and traces. Attach restoration evidence and the observed soak window to [R10-01](COMPLETION.md#r10-01-two-week-shadow-soak). Readiness is a point-in-time database check, not a worker or cohort health claim.
