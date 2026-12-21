# Deployment and operations

## Local workflow

`diff`, local `review` modes, `config validate`, `doctor`, `webhook serve`, and `version` work from a source checkout without an account. `diff` and deterministic `review` stay offline. Only `review --model <name>` and `worker --dsn --model <name>` with a configured endpoint or `DIFFOTTER_PROVIDER_URL` transmit review context, and an egress notice goes to stderr before the request (per review) or at worker startup (per worker pass). The endpoint, model, API-key attachment state, and patch size are shown; the API key from `DIFFOTTER_PROVIDER_API_KEY` is never printed, logged, or included in the run ID. Policy files are read only from local disk, are size-capped, and reject unknown keys. `doctor` is offline by default; `--online` only dials the provider host and sends no HTTP request or credentials. `webhook serve` listens on `127.0.0.1:8787` by default, requires `DIFFOTTER_GITHUB_WEBHOOK_SECRET`, verifies signed deliveries, and stores them durably without making any outbound requests or GitHub writes. `worker --dsn` is likewise offline unless GitHub API credentials are configured (`DIFFOTTER_GITHUB_TOKEN`, or `DIFFOTTER_GITHUB_APP_ID` with `DIFFOTTER_GITHUB_APP_PRIVATE_KEY`/`_FILE`): with credentials it makes only read-only GitHub API calls (recheck pull request state, fetch its bounded patch, mint installation tokens for App auth) and credential values are never printed. No telemetry or update checks exist.

Review captures and commands preserve the checkout and index. Machine-readable output exposes empty, partial, failed, and incompatible snapshots, and exits 2 for invalid input/configuration or 3 for incomplete/failed review. Provider input is bounded by default to 128 KiB of valid UTF-8 patch text, provider responses to 2 MiB, and accepted provider findings by default to 50; per-run `--max-patch-bytes`, `--max-findings`, and a default 60-second `--provider-timeout` are configurable. Oversized or non-UTF-8 provider input does not leave the machine and produces an incomplete result; provider outages and malformed responses fail closed with verdict `unknown`.

Debug checklist for a surprising local result:

1. Confirm the scope in the result's `snapshot.mode`, `base`, and `head`; untracked files are excluded unless staged.
2. Check `state`, `verdict`, `coverage`, and `incompleteReasons` before reading findings. Incomplete and failed runs are not approvals.
3. Use `--format json` for exact anchors and `--fail-on` only after choosing which severity gates CI.
4. For provider runs, verify stderr shows the intended endpoint and model. Clear `DIFFOTTER_PROVIDER_URL` when offline behavior is required; an endpoint alone never enables egress.
5. If a provider finding is dropped, the result is incomplete and names the count and paths. Re-run against a stable checkout rather than treating dropped evidence as clean.

Use path scopes to keep oversized changes reviewable and identify skipped files explicitly in every export format. A published binary distribution and release runbook remain future work.

## Planned self-host procedures

| Phase | Operator procedure | Evidence |
| --- | --- | --- |
| Provision | Launch the pinned public Compose release with Postgres persistence. Configure public HTTPS, app URL, strict origin, owner access, secrets and retention. Use one test repository | Health/readiness endpoints work. DB migrations recorded. Service advertises exact version |
| Connect | Declare app permissions, add webhook secret and App key, install on allowed repos, verify one delivery and handle remove/reinstall | Workspace lists selected repository identity and a verified delivery |
| Shadow | Keep publishing disabled. Select provider and budget. Run a synthetic or approved test PR. Inspect patch completeness, provider costs, and diagnostic logs | Visible result and matching SHA. GitHub has no review publication |
| Publish | On one pilot repo, activate optional write permission and enable preview/publish. Test re-run, denied cases, outbox reconciliation, and sequence on a new commit | Check and comment outcomes match run IDs. Drafts and superseded jobs surface correctly |
| Back up | Back up Postgres, configured content storage, and a separately encrypted secret store on a schedule. Verify recovery into isolated environment | Restore identifies counts, current config revision, and known run history. Credentials remain scoped |
| Upgrade | Read notes and migration status, snapshot state, drain or pause publishing, deploy candidate, verify a pinned smoke PR, then restore policy | Health, migrated schema/read/write, queue drain and backout tested |
| Offboard | Revoke installation and external provider access, stop queued jobs, export scoped data, delete configured source and retention records | Removal and deletion audit result. Retries cannot reacquire stale access |

### Service signals

Track ingress acknowledgement, delivery deduplication, queue wait, provider timeouts and throttling, budget throttling, incomplete snapshots, publish retries, reconciliation lag, and outdated-head drops. Correlate by run and delivery IDs. Keep code, prompts, access tokens and unredacted model data out of default logs and traces. Make source retention, model egress and feedback opt-in visible in configuration.

### First-response runbook

| Symptom | First action | Containment and recovery |
| --- | --- | --- |
| PR never appears | Check installation and repo access, delivery result, and worker queue | Reconcile only the affected PR and retry original delivery if safe |
| Run stalled | Inspect queue ownership, lease and provider limits | Cancel timed out lease, retry transient step within budget, record incomplete coverage if needed |
| Duplicated or stale publication | Pause repo publishing and compare external IDs, publish intents and event order | Reconcile existing effects and post corrections only with authorized policy. Verify idempotency before enabling |
| Provider outage or unexpected spend | Pause affected provider route or workspace runs, inspect scope and quota | Fail incomplete with a diagnostic. Restore the authorized route once health and budget recover |
| App secret exposed or permission changed | Revoke/rotate scoped credential, stop publication and inspect audit records | Restore from the correct secret store, verify scopes and events, reauthorize affected repo only |
| Upgrade regression | Pause publishing and jobs, assess backward migration compatibility | Redeploy prior image for backward-compatible migrations. Restore validated backup if the migration cannot be safely reversed, documenting data recovery window |

Before stable release, stage an independent deployment, simulated database restore, permission-revocation test, rollback, and real usage-budget pause. Define deployment-specific SLOs and retention settings with operators. Validate backup/purge coverage for uploads, jobs, notes and logs.
