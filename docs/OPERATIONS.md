# Deployment and operations

## Local workflow requirements

Provide published binaries and source-build instructions once the CLI exists. The local snapshot workflow works without an account. Document which commands stay offline, which connect only to a chosen server, and which transmit review context to a configured provider. Normal review commands preserve the checkout and index. Machine-readable output exposes empty, partial, and incompatible snapshots, including unsupported Git patch types.

Provide a reproducible synthetic patch and debug checklist for first-time users. Use path scopes to keep oversized changes reviewable and identify skipped files explicitly in all export formats.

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
