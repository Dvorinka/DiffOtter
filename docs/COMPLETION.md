# DiffOtter completion brief

Work the [roadmap queue](ROADMAP.md#remaining-execution-order) in order. Each slice below states the problem, the decisions already made, the steps, and the proof that closes it. These are instructions, not claims that the change exists. Decisions are settled: follow them. If the code makes one impossible, record why in the [handoff](HANDOFF.md) and take the smallest alternative that keeps the acceptance checks.

## Working contract

Repeat this loop for every slice.

1. **Orient.** Read [AGENTS](../AGENTS.md), [Handoff](HANDOFF.md), then only the brief for the first eligible ID. Run `git status --short --branch`. Preserve changes you did not make.
2. **Reproduce.** Write or copy a failing test at the normal entry point. Run it and read the failure. If it passes already, the slice may be partly done: check the code before changing it.
3. **Change.** Make one complete, scoped change. Use the existing Go binary, Postgres store, OpenAPI contract and Riverbed UI. Add no runtime, queue service, paid service or model dependency.
4. **Verify.** Run the checks named in the brief, then `just check`. Use an explicit disposable `DIFFOTTER_TEST_DSN` for DB work and look for `SKIP` in the output. A skipped, missing or edited-to-pass test is a failure.
5. **Record.** Update the docs named in the brief, `CHANGELOG.md` under Unreleased, the roadmap state and the [handoff record](HANDOFF.md#slice-record-template). When you create a planned file, remove its entry from `.docsync.yml`. Then `docsync check` must report zero findings.
6. **Continue** with the next eligible ID without waiting. Do not stop because an external item is blocked.

**Blocked means** the brief needs a credential, a live account, a person or elapsed time. Record what is missing under the handoff's operator actions and move on. A hard test, a failing build or an unclear function is not blocked: debug it.

**Never do these to close an item:** delete or weaken a test, mark a live gate passed from a fixture, invent dates, users or measurements, retag or delete a release, enable publishing, call a paid API, print a secret, or commit and push without the user's authorization.

### Adding a migration

1. Create the next free number in `internal/store/migrations/` with `-- +goose Up` and `-- +goose Down`. Files are embedded automatically.
2. Keep it additive. The migrator splits statements on `;`, so do not put a semicolon inside a string, comment or function body.
3. Add the file to the `present` map in `baselineExistingSchema` in `internal/store/postgres/migrate.go`.
4. Add the migration's presence check to the `present` map in `baselineExistingSchema` and update the two places in `internal/store/postgres/migrate_test.go` that name the previous migration as the last one.
5. Update the column list, scan function and insert in `internal/store/postgres/postgres.go`, and the struct in `internal/store/model.go`.
6. Update migration and table counts in [Operations](OPERATIONS.md). Run `just test-db` and `just backup-drill`.

### Changing the HTTP contract

1. Edit `api/openapi.yaml` first, then `internal/api/types.go` and the handler.
2. Run `just web-gen` and update `web/src/api/client.ts`. Do not hand-edit `web/src/api/schema.d.ts`.
3. Run `just web-lint`, `just build-all`, `diff -qr web/dist internal/webui/dist` and `just qa-browser`.
4. The API runs on two stores: Postgres and `internal/api/memstore.go` (demo, local). A new `WorkspaceStore` method needs both.

### Changing the version

Only for an authorized release. Update all of `internal/cli/version.go`, the default in `internal/api/server.go`, `api/openapi.yaml`, the `VERSION` argument in `Dockerfile`, `web/package.json`, the `sbom` recipe in `justfile`, the health check in `web/scripts/qa_browser.sh`, and `CHANGELOG.md`. Search with `rg -nF '<old version>'` afterwards.

## R10-04 Release channel correctness

**Problem.** [release.yml](../.github/workflows/release.yml) triggers on `v*.*.*`, uses the tag suffix as the version and gives every build GHCR `latest`. The signing-only tag `v1.0.0-signed` therefore became a second GitHub release and took over both default channels.

**Decisions.** A stable tag matches `^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`. Anything else fails before any publishing job. `latest` moves only when the tag is the highest stable tag, so a later patch to an old line does not take it over. Future releases sign the stable tag itself with `git tag -s`; there is no separate signing tag.

1. Add `scripts/release_tag.sh <tag>`. It reads existing tags on stdin, exits 1 with a message on stderr for a non-stable tag, and otherwise prints `version=X.Y.Z` and `latest=true|false`.
2. Add `scripts/release_tag_test.sh` and a `release-check` recipe in the [justfile](../justfile). Cover `v1.0.1` (stable), `v1.0.0-signed`, `v1.1.0-rc.1`, `v1.0`, `v01.0.0`, `1.0.0` and `v1.0.0.1` (all rejected), and `v1.0.1` when `v1.1.0` exists (`latest=false`).
3. In the workflow, narrow the trigger to `v[0-9]+.[0-9]+.[0-9]+`. Add a `gate` job that checks out with `fetch-depth: 0`, runs the script and exposes both outputs. Make `build-and-release` and `publish-container` need it. Replace every `${TAG#v}` with the gate's version. Pass `--latest=<value>` to `gh release create`. Add the `:latest` image tag only when the value is true.
4. Before the `gh release create` step, run the built Linux amd64 binary with `version --format json` and fail if it differs from the gate's version.
5. Update [release verification](../CONTRIBUTING.md#release-distribution). Keep the archive attestation separate from the image digest: the workflow does not attest the image.

**Closes the code slice:** `just release-check`, `actionlint` and `just check` pass, and no publishing job can run without the gate.

**External check (R10-04x):** after an authorized patch release, verify the signed tag, archive checksum, provenance, binary and API versions, GitHub latest and the GHCR digest. Never rewrite historical tags to pass it.

## R02-04c Worker claim ownership

**Problem.** `runWorkerPass` in [worker.go](../internal/cli/worker.go) claims 100 deliveries with a 5-minute lease, then processes them one at a time. `MarkDeliveryDone` and `MarkDeliveryFailed` in [postgres.go](../internal/store/postgres/postgres.go) update by ID alone. Three consequences are established:

- A worker whose lease expired can finish a claim another worker now owns ([reproduced](REPRODUCTIONS.md#store-claims)).
- A delivery that crashes the process is reclaimed forever, because the 3-attempt limit applies only to reported failures ([reproduced](REPRODUCTIONS.md#store-claims)).
- A failed delivery returns to `pending` with no delay, and watch mode loops at once while work exists, so one short outage can use all three attempts at once (from reading the loop).

**Decisions.**

- `attempts` is the fencing token. Every claim increments it, so `(id, attempts)` identifies one claim. No token column is needed.
- Claim one delivery at a time. Bound each with a 4-minute context, below the 5-minute lease. Do not build lease renewal.
- Back off with a nullable `next_attempt_at TIMESTAMPTZ` column in the next migration (expected [0011_delivery_retry.sql](../internal/store/migrations/0011_delivery_retry.sql)): 1 minute after the first failure, 5 minutes after the second.

1. Copy the two store tests from [Reproductions](REPRODUCTIONS.md#store-claims) and confirm both fail.
2. Add the migration and `NextAttemptAt` on `store.Delivery`.
3. Change `ClaimDeliveries` to take `maxAttempts`. In the same transaction, first set expired claims with `attempts >= maxAttempts` to `dead` with `last_error='claim expired after repeated interruption'`. Then claim rows that are pending and due, or expired and under the limit.
4. Change `MarkDeliveryDone` and `MarkDeliveryFailed` to take the claim's attempt number, and `MarkDeliveryFailed` to take a retry delay. Add `work_state='claimed' AND attempts=<claim>` to both `WHERE` clauses. Return a new `store.ErrClaimLost` when no row matches.
5. In `runWorkerPass`, loop: claim one, process it, stop when none is due or after 100. Keep the output contract: one line per delivery and a single summary with totals for the pass. `processDeliveries` is shared with file mode, which has no claims.
6. Write the final state with `context.WithoutCancel` plus a 10-second timeout, so a shutdown or processing timeout still records the outcome. On `ErrClaimLost`, log the delivery ID, count it as failed and write nothing else.
7. Update existing calls in `internal/store/postgres/durable_test.go`. Pass a zero delay where a test expects an immediate retry.
8. Add worker tests in `internal/cli/durable_worker_test.go`: two worker passes at once over 20 deliveries finish each exactly once; an expired claim recovers after restart; a permanently failing delivery ends `dead` after three attempts and does not block a later one.

**Closes:** both reproductions pass, plus `just test-db`, `just backup-drill` and `just check`. `CompleteRun` already refuses a run that is not pending; do not remove that guard. Then remove the single-worker warnings in [Operations](OPERATIONS.md) and [GitHub](GITHUB.md#current-shadow-implementation).

## R02-04d Lost delivery outcomes

**Problem.** Some deliveries are recorded `done` although no review happened. GitHub redelivery reuses the delivery ID and is deduplicated, so nothing retries them.

- A GitHub outage leaves an incomplete snapshot and a permanently `pending` run ([reproduced](REPRODUCTIONS.md#worker-outcomes)).
- A pull request event processed before its installation event is dropped ([reproduced](REPRODUCTIONS.md#worker-outcomes)).
- `reviewTarget` in [worker_store.go](../internal/cli/worker_store.go) returns `"", false` for a database error, which `applyReview` treats as a normal deferral. `applyCommand` handles the same errors correctly: copy its pattern. Established by reading the code; write the failing test first.
- No command requeues a `dead` delivery.

**Decisions.**

| Situation | Outcome |
| --- | --- |
| Database error while resolving the target | Return the error; the delivery retries |
| No installation row exists | Retry with backoff, then `dead` with a clear reason |
| Installation known, repository not selected, inactive or missing permission | `done` as today. This is a scope decision; never retry it |
| GitHub client configured and fetching fails, except `ErrPullChanged` | Keep the incomplete snapshot and pending run visible, return the error, retry |
| Last attempt of a failed fetch | Delivery `dead`; run `failed` with verdict `unknown` and the reason |
| `ErrPatchUnavailable` or `ErrPatchTooLarge` | Retrying cannot help: finish the run as `incomplete` with the reason, delivery `done` |
| No GitHub client configured | Unchanged: incomplete snapshot, pending run, `done`. The [shadow smoke](OPERATIONS.md#run-a-shadow-smoke-without-github-or-a-model) depends on it |

1. Copy the two worker tests from [Reproductions](REPRODUCTIONS.md#worker-outcomes) and confirm both fail.
2. Make `reviewTarget` return an error and separate "installation unknown" from "repository out of scope".
3. Implement the table. `applyReview` needs the attempt number to recognise the last attempt.
4. Let `ensureRun` create a new run when the latest run is `failed` or `incomplete` and the snapshot is now complete. Otherwise a later successful fetch would never be reviewed.
5. Add `diffotter deliveries retry <delivery-id> --dsn <dsn>`. It moves one `dead` delivery to `pending`, resets attempts, and refuses any other state. Register it in the dispatch and help in `internal/cli/cli.go` and in `internal/cli/completion.go`.
6. Test recovery: a 503 followed by a healthy response gives one snapshot and one completed run. A pull request event followed by its installation gives one completed run. Removed scope still gives none. Existing `deferred=` tests in `internal/cli/durable_worker_test.go` must pass unchanged.

**Closes:** both reproductions pass, plus `just test-db`, the documented shadow smoke and `just check`. Update [CLI](cli.md#webhook-worker), the [Operations](OPERATIONS.md) troubleshooting table and the [architecture](ARCHITECTURE.md).

## R04-02a Durable publication

**Problem.** `handlePublishRun` in [workspace_handlers.go](../internal/api/workspace_handlers.go) and `autoPublish` in [worker_store.go](../internal/cli/worker_store.go) each build the body, write to GitHub, and only then insert a `publish_intents` row. An interruption loses the record, and two callers can both write. `ListPullReviews` and `ListCheckRuns` in [publish.go](../internal/github/publish.go) read only the first 100 items, so a marker on page two is missed and the review is posted twice ([reproduced](REPRODUCTIONS.md#publisher-pagination)).

**Decisions.**

- One coordinator in a new `internal/publish` package, used by the API and the worker. It owns body building, the intent and the GitHub call.
- The claim key is `run ID + head SHA + mode`. Store it in a new nullable `idempotency_key` with a unique index where it is not null. Do not add a unique index on the existing columns: upgraded databases can already hold repeated published rows, and the migration would fail. Previews and old rows keep a null key.
- States: `pending` (claimed, before the write), `published`, `failed` (definite refusal, safe to retry), `superseded` (head moved, never retried) and new `unknown` (timeout, connection loss or 5xx after a write was attempted). Extend the `state` check constraint in the migration.
- A `pending` row has a 2-minute claim expiry. Expired `pending` and `unknown` rows recover only by looking for the marker on GitHub before any write.

1. Copy the pagination test and confirm it fails. Make both list calls page until a page has fewer than 100 items, as `FetchPullPatch` does.
2. Add the migration (expected [0012_publish_claims.sql](../internal/store/migrations/0012_publish_claims.sql)): `idempotency_key`, `attempts`, `claim_expires_at`, `last_error` and the new state.
3. Add `ClaimPublishIntent` and `FinishPublishIntent` to the store interface, Postgres and `MemStore`. Fence `Finish` on the attempt number as in R02-04c.
4. Write the coordinator: check gates, claim, re-check head and permission, reconcile, finish. If another caller holds the claim, return its intent instead of writing. If it is already published, return the stored result.
5. Replace both call sites. Keep `409` for closed gates. Return `202` with the intent for `pending` or `unknown`, and show both states on the Review Desk with text, not colour alone.
6. Test with Postgres and a loopback GitHub that counts writes: two concurrent callers; success followed by a failed record and a restart; a 502 after GitHub accepted the write; missing scope; stale head; each gate off.

**Closes:** each scenario leaves at most one GitHub object and a recoverable intent, gates off means zero requests, and `just test-db`, `just qa-browser` and `just check` pass. No live write belongs to this slice.

## R05-06 Team access and actor identity

**Problem.** `authRequired` in [server.go](../internal/api/server.go) checks one instance token. The workspace comes from the query string and an empty value means everything. Audit names come from the request body; the web client always sends `reviewer`. The worker places every repository in one `shadow` workspace, so workspace membership alone cannot separate teams.

**Decisions.**

- Team mode is opt-in with `DIFFOTTER_TEAM_MODE=true` and requires Postgres and an operator token. Refuse to start otherwise. Demo, local and single-operator modes do not change.
- The operator token stays a full-access principal named `operator`.
- Principals are named people with an opaque token: 32 random bytes, base64url, prefix `dot_`, shown once and stored as a SHA-256 digest. No passwords, sessions or SSO here.
- A membership grants one capability on a workspace, or on one repository in it. `operate` includes `review`, which includes `read`.
- An out-of-scope object returns `404`, not `403`, in team mode. Lists contain only permitted rows. Digest and learned rules need workspace-wide membership.
- The verified name replaces any `actor`, `author`, `reviewedBy` or `proposedBy` in the request. Old records are never relabelled as verified.

Route capabilities. Every route in `internal/api/server.go` is listed; a new one must be added here.

| Capability | Routes |
| --- | --- |
| Public | `GET /v1/health`, `/v1/readyz`, `/v1/meta` |
| read | `GET /v1/repos`, `/v1/repos/{owner}/{repo}`, its `/pulls` and `/pulls/{pullNumber}`; `GET` on snapshots, `diff`, `summary`, `runs`, `file-reviews`, `notes`; `GET` on runs, `findings`, `export`, `publish-intents`; `GET` on findings and `audits`; `GET /v1/policy/analyzers`, `/v1/policy/learnings`, `/v1/workspace/digest`; `POST /v1/policy/validate`, `/v1/policy/explain`, `/v1/pilot/compare` |
| review | `POST /v1/snapshots/{id}/runs`, `PUT .../file-reviews`, `POST .../notes`, `PATCH /v1/notes/{id}`, `PATCH /v1/findings/{id}`, `POST /v1/policy/learnings`, `POST /v1/runs/{id}/publish-preview`, `POST /v1/review/patch` |
| operate | `GET /v1/metrics`, all `/v1/installations`, `GET /v1/deliveries`, `PATCH /v1/repos/{owner}/{repo}`, its `/export` and `DELETE .../data`, `PATCH /v1/policy/learnings/{id}`, `POST /v1/runs/{id}/publish`, `POST /v1/local/refresh`, `POST /v1/admin/retention/prune`, all `/v1/setup` |

Instance-wide operate routes (metrics, deliveries, installations, retention, setup) accept only the operator token, because they are not limited to one workspace.

Deliver four slices in order. Each leaves the product working.

- **R05-06a Route policy.** Replace the 48 `HandleFunc` lines with a table of pattern, capability and handler, and enforce it in one wrapper. Test every entry: no token gives `401`, each capability gets exactly its routes. A route without a capability must fail the test. No visible behaviour change yet.
- **R05-06b Principals.** Add the migration (expected [0013_principals.sql](../internal/store/migrations/0013_principals.sql): `principals`, `memberships`), store methods and `diffotter principal create|grant|list|revoke --dsn`. Resolve the token to a principal in the wrapper and carry it in the request context. Apply scope in `authorizeSnapshot`, `authorizeRun`, `authorizeFinding`, the repository handlers and every list. Test two workspaces, two repositories in one workspace, each capability, and revocation on the next request.
- **R05-06c Verified actors.** Add nullable `actor_id` columns to `finding_audits`, `file_reviews`, `review_notes`, `publish_intents` and `learned_rules`. Set them from the context only. Expose a `verified` flag in the API. File-review progress stays shared per snapshot; the reviewer is whoever set it last.
- **R05-06d Interface.** Return the caller's name and capability from a new `GET /v1/me`. Show the name in the shell, hide pages and actions the caller cannot use, stop calling `listInstallations` in `web/src/App.tsx` for non-operators, label unverified history, and handle `401` after revocation by returning to sign-in. Add signed-in, read-only and revoked flows to `web/scripts/qa_browser.sh`.

**Closes:** all four slices pass `just test-db`, `just qa-browser` and `just check`, principals survive an API restart, and [Security](../SECURITY.md), Operations and Setup help describe team mode. Do not enrol a team before this.

## R04-01 Team usability and accessibility

**R04-01a Local acceptance (ready).** The browser scripts exercise the demo but do not prove conformance, and `web/scripts/qa_browser.sh` skips the hunk-collapse check because no demo file has two hunks.

1. Give one demo file in `NewDemoStore` ([memstore.go](../internal/api/memstore.go)) a second hunk. Update dependent digests and line anchors. Make the collapse check fail instead of skip.
2. Run an automated WCAG 2.2 AA scan on all eight views in light and dark at 1440, 390 and 320 px. Use a pinned dev-only copy of `axe-core` (MPL-2.0); do not ship it in the binary. Fail on serious and critical results.
3. Walk these by keyboard only: sign in, open a pull request, move between findings, read the evidence, set a disposition, add a note, close a sheet and get focus back, export. Fix every trap, missing focus ring and unnamed control.
4. Check 200% zoom, reduced motion, contrast in both themes, and that each error state names a next action.
5. Record findings and fixes in the handoff. Call this an automated scan and keyboard review, not an audit.

**R04-01b People (external).** Needs R05-06 and R02-06. An independent person performs the screen-reader review. Five to eight authorized reviewers complete the [product tasks](PRODUCT.md#review-inbox-workflow) with their own credentials. Record setup success, first useful action, errors, mobile issues and feedback, without private source. Close when the [evaluation gates](EVALUATION.md#measurements-and-proposed-gates) are met and no primary action is blocked.

## R02-06 Live read-only sandbox

**External: needs the operator.** Rehearse with the synthetic replay, then follow [GitHub sandbox setup](GITHUB.md#manual-sandbox-setup) on a build that contains R02-04c and R02-04d. The private repository `Dvorinka/diffotter-sandbox` exists; confirm with the operator that it is the intended one. The operator creates the App in GitHub's web interface, provides HTTPS ingress, and places the key, webhook secret and API token in managed files. Never request secrets in chat or commit them.

**Closes** with a passing `setup` check, a recorded delivery, exact base and head, a completed deterministic run and a working Inbox link. Record duplicate delivery, new head, draft and ready, close and reopen, and scope removal separately, using the [evidence format](EVALUATION.md#pilot-harness-workflow). Old history stays historical, removed scope stops new work, and no DiffOtter check or comment exists.

## R10-01 Two-week shadow soak

**External: needs elapsed time and real users.** Start after the roadmap prerequisites. Deploy a pinned build to one approved team with publishing and auto-publish off. Record start and end dates, delivery-to-result latency, queue health, incomplete reasons, evidence integrity and incidents. Sample daily, and keep missing days and outages in the record.

**Closes** after 14 days of actual use with no unexplained lost delivery or false success, latency within the [agreed threshold](EVALUATION.md#measurements-and-proposed-gates), and one recovery exercise. A quiet deployment without users, a readiness probe or backdated entries do not count.

## R04-02b Approved publishing and rollback

**External: needs explicit write approval.** Follow [publishing behavior](GITHUB.md#publishing-behavior) and [rollback](OPERATIONS.md#upgrade-and-rollback-runbook). If R03-02 is still deferred, publishing stays blocked unless the operator approves an equivalent benchmark with the same quality bar.

Rehearse on the sandbox with manual advisory checks and auto-publish off. Record the preview, one approved write, a safe retry, old-head rejection and rollback. Then switch one approved repository with a named previous publisher and an agreed window. Required checks, inline reviews and auto-publish each need their own approval.

## R03-01/R03-02 Optional provider and paired baseline evaluation

**Deferred by the operator.** The provider path and comparison are fixture-tested. The last direction excluded live local AI, Proxmox and CLIProxy. Do not repair those systems. If approved, use a free, self-hosted open-weight model, validate `setup`, record usage and failures, and pair results with an independently produced baseline ledger on the same input through the [evaluation commands](EVALUATION.md#pilot-harness-workflow). Report unmatched and evidence-loss cases too.

## 1.x Broader adoption

Start after items 1 to 6 of the queue. These were demand-gated; the operator asked on 2026-12-23 for the whole roadmap to be built. Fixture work may close the source slice. A forge is called **supported** only after a live run on an approved account; until then the docs say "source complete, not live-verified". Before coding against an external API, read its current official documentation and link the page in the code or docs. The endpoint names below are starting points.

### R11-01 Forge boundary

No behaviour change. The worker and API use `internal/github` directly. Define the smallest interface the worker needs in a new `internal/forge` package: plan a delivery, fetch a pull request, fetch its patch, fetch a linked issue, and publish a check or review. Move shared event and plan types there and let `internal/github` implement it. Add a `forge` column with default `github` to installations, repositories and deliveries, and include it in the uniqueness rules for delivery and provider IDs so two forges cannot collide. **Closes** when all existing tests pass with only import changes and an upgraded database keeps its rows.

### R11-02 GitHub Enterprise Server

`DIFFOTTER_GITHUB_API_URL` already overrides the API base. Add tests for a base with a path (`https://host/api/v3`), pagination, token exchange and links that use the server's host. State the tested API version. Reject link-local and metadata addresses, and require HTTPS except on loopback.

### R11-03 GitLab

Shadow first. Add `internal/gitlab` behind the boundary: `POST /v1/hooks/gitlab`, constant-time check of the webhook token, merge request events, merge request and paginated diff endpoints, and `diff_refs` for exact base and head. Treat collapsed or too-large diffs as incomplete, never clean. Support self-managed URLs. Then port the lifecycle, outage, duplicate, stale-head and removed-access tests. Publishing goes through the R04-02a coordinator and stays off.

### R11-04 Forgejo

Repeat R11-03 with Forgejo's HMAC-signed webhooks and pull request API. Reuse GitHub parsing only where recorded synthetic payloads show the shape is the same.

### R11-05 Bitbucket Cloud

Repeat R11-03 with Bitbucket's signed webhooks, pull request and diff endpoints. Data Center is out of scope until requested.

### R11-06 Editor links

Add "Open in editor" to the Review Desk for `--local` mode only, with VS Code, JetBrains and custom URL templates in display preferences. Build links from the checkout root and a repository-relative path, encode them, and reject paths that leave the root. No extension.

### R11-07 Cost export

Add `GET /v1/workspace/usage?from=&to=&format=json|csv` and `diffotter usage`, summing recorded run usage by repository, provider and day. Keep unknown usage in its own column; never count it as zero. Neutralise CSV formula injection. Capability: `read` with workspace-wide membership.

### R11-08 Cross-repository context

Let policy name up to three related repositories in the same workspace and installation. Fetch only bounded files the caller could already read, label them untrusted, and record what was used in run coverage. Off by default. Prove that a repository in another workspace is refused. Build no search index.

### R11-09 Supervised handoff

Add an export that bundles accepted findings, exact head, evidence and the existing remediation brief for a coding agent, plus `diffotter handoff verify <file>` to refuse it when the head has moved. DiffOtter does not run an agent or apply a patch.

### R11-10 Community adapters

Document how to add a forge or provider: the interface, required tests, redaction rules and a small example that compiles in CI. No plugin loading at runtime.

## 2.x Scale, security, and insight

Start after 1.x source slices. Everything stays self-hosted and Apache-2.0.

### R20-01 Single sign-on

Needs R05-06. Add OpenID Connect authorization code flow with PKCE for one configured issuer, mapped to existing principals by issuer and subject, never by email alone. Validate signature, issuer, audience, expiry, nonce and state with a maintained Go library. Use an HttpOnly, Secure, SameSite cookie, CSRF protection on writes, logout and expiry. Test with a loopback issuer, including a wrong audience, replayed state and a revoked principal. Tokens keep working for automation.

### R20-02 Provisioning

Needs R20-01. Add the SCIM 2.0 Users and Groups operations an identity provider needs to create, update, deactivate and assign membership, behind a separate credential. Deactivation must revoke access on the next request. SCIM never grants instance operator.

### R20-03 Audit log

Add an append-only `audit_events` table for sign-in, access, settings, retention, export, deletion and publishing, with principal, action, target and outcome. No secrets, source or tokens. Add an operator view and JSON export. Deleting a repository's data keeps the event but not the content. Database superusers can still alter rows; say so.

### R20-04 Residency and air gap

Document every outbound connection and its switch. Add `diffotter doctor --offline`, which fails if any egress is configured, and a test that runs capture, review, API and UI with outbound network blocked. Provide an offline install path with checksums. Let operators set retention per workspace. Residency means the operator chooses the host; claim no certification.

### R20-05 Scale and Kubernetes

Needs R02-04c. Measure before changing: 1, 2 and 4 workers over 1,000 synthetic deliveries, with throughput, p95 latency, database load and memory. Fix only the measured limit. Then add plain manifests for the API, webhook and workers with probes, resource limits, a non-root user and external secrets, and test install, upgrade and rollback in a local `kind` cluster. State the tested size.

### R20-06 Change impact and release intelligence

Add `diffotter impact --base <ref>`, listing changed Go packages, their dependents from `go list`, changed API operations and migrations. Add `diffotter release-notes --from <tag> --to <tag>`, grouping merged changes, open findings and migrations, each linked to its commit. Deterministic output only; unsupported languages are reported as not analysed. No ranking of individual developers.

## 3.x CodeRabbit parity track

Post-2.x slices toward the open-source, self-hosted CodeRabbit alternative. Keep every slice local/free: no paid services, no hosted lock-in, no auto-merge or auto-push without explicit human action.

### R30-01 Committable fix suggestions

Add opt-in, deterministic, line-anchored fix suggestions for supported findings. A suggestion is a unified diff hunk that applies only inside the visible changed-line range of the captured base/head pair, presented for a human to copy or apply manually. No runtime agent execution and no automatic commit or push. Expose suggestions in text/JSON/Markdown/prompt outputs, API result/export, and Review Desk finding details with copy action. Verify sample suggestions with `git apply --check` on a fixture base and reject any suggestion whose path/range leaves the visible hunk. Tests cover deterministic output, hidden/out-of-range rejection and absence of any apply-to-repo path.

### R30-02 Published PR summary and walkthrough

Include the existing deterministic change-flow summary, per-file walkthrough, coverage, risk summary and test gaps in the published review body before findings. Preview sheet shows the exact markdown. Keep all publication gates and the R04-02a coordinator unchanged, publishing off by default. Loopback publisher tests assert one marker and one comment with summary/walkthrough plus inline findings; incomplete runs never publish a clean-looking summary.

### R30-03 PR comment command surface

Extend authorized PR comment commands with `/diffotter explain <finding-id>`, `/diffotter summarize` and `/diffotter why <finding-id>` answering strictly from the stored run, snapshot, policy and finding evidence for the exact reviewed head SHA. Comment bodies are untrusted input: validation, bounded IDs, fuzz tests, no prompt/tool execution from comment text, and no mutation beyond an idempotent reply. Keep `review` and `rerun` working; document examples; loopback tests include unknown IDs, stale SHA and unauthorized senders. Publishing stays off.

### R30-04 External SARIF ingestion

Add opt-in `--sarif-in <path>` (CLI and worker/review integration) to ingest external SARIF 2.1.0 results, merge them with built-in findings under a deterministic dedup/normalization rule, anchor matching locations to visible diff lines, and report unmatched locations as explicitly unanchored with a reason. Cap input size/result count, fuzz parser input, keep tool identifiers in categories/sources, and document that DiffOtter never executes tools from SARIF. Tests cover common SARIF producers, malformed input, duplicate collapse and unanchored reporting.

### R30-05 Review profiles

Add named opt-in review profiles Quiet, Chill and Assertive (CodeRabbit-compatible names and semantics mapped to DiffOtter severity/comment thresholds) layered on top of the existing policy hierarchy. `diffotter init --profile`, `config validate`, `policy explain` and API/UI policy surfaces show the effective profile and per-setting source. Existing `.diffotter.json`, built-in, repository and workspace policy precedence remain unchanged when no profile is selected. Tests cover profile inheritance, explicit overrides, unknown profile rejection, threshold behavior and explain output.

### R30-06 Digest analytics trends

Extend workspace digest with a bounded time-range filter (`from`/`to`) and trend aggregates over runs, findings, dispositions, coverage and skipped files, rendered in the Digest UI with accessible charts/tables and empty states. Never expose individual developer rankings. Add Postgres aggregate queries/indexes only if measured necessary, DB tests for filtering and equality, API schema updates and browser QA for desktop/mobile light/dark.

### R30-07 Docstring generation

Add opt-in, reviewable docstring suggestions for changed functions in supported languages, defaulting to deterministic templates/evidence and exposing them through export/prompt output for human approval only. No automatic file edits or commits. Tests cover Go AST fixtures, opt-in boundaries and unchanged default behavior when disabled.

### R30-08 Azure DevOps shadow adapter

Repeat the forge adapter pattern for Azure DevOps Repositories pull requests: HMAC/basic webhook verification, `POST /v1/hooks/azuredevops`, pull request state/diff fetch with exact base/head verification, auto-registration, store `forge='azuredevops'`, publishing disabled, fixture-only tests ported from earlier adapters, and documentation recording tested API version and external live verification gate. Reuse shared forge types and keep existing forges unchanged.

### R30-09 Review output customization

Add opt-in customizable PR review output: section toggles (summary, walkthrough, merge risk, pre-merge checks, coverage, findings, suggestions, finishing touches), tone instructions, optional deterministic language/formatting notes, custom PR message/comment templates, and path instructions/guidelines read from `.diffotter.json` or existing policy hierarchy. Defaults are unchanged when unconfigured. Validate templates (bounded length, known placeholders only, no script execution), show an exact preview API/UI, and keep secrets/source bounds. Tests cover every section toggle, template rendering with stored facts, invalid/unknown placeholder rejection, path glob instructions and unchanged default output.

### R30-10 Auto-customization and effective config

Add deterministic repository inspection that suggests a Quiet/Chill/Assertive profile, path instructions, guideline files (for example AGENTS.md, CLAUDE.md, docs), language/test/CI conventions and selected checks from observed repository layout; never silently modify config or enable provider egress. Provide CLI/API/UI suggestion preview with per-setting source/explanation and explicit apply confirmation, plus effective-config explain showing policy layer and profile precedence. Tests cover fixture repositories, no-op defaults, merge/override behavior and refusal of malformed or oversized guideline files.

### R30-11 Merge risk and pre-merge checks

Add deterministic merge-risk rating (Level 1 Minimal to Level 5 Critical) with reasons derived from changed paths, size, tests, migrations, security-sensitive files and run coverage, plus configurable pre-merge checks (PR title/description template, linked issue, tests updated, changelog/docs, migration/security checks and bounded custom checks) with off/warning/error modes. Persist results in run/snapshot output, expose through API/CLI/exports, show in PR summary and Review Desk, and support safe rerun/ignore-check commands with verified actor audit. Incomplete runs never report low risk or clean checks. Tests cover scoring boundaries, each check/mode, ignore authorization/audit and incomplete-run behavior.

### R30-12 Change stack and impact view

Group changed files into deterministic review layers (for example data/model, API/interface, UI, tests/docs/config) with per-layer walkthrough and a change-stack navigator in Review Desk, plus an "Explain Change" action grounded in stored snapshot facts. Add bounded impact analysis from the captured diff: changed Go/API symbols and direct dependents where local analysis is available, migrations, config/security-relevant paths and dependency/security blast-radius summary. Unsupported languages are reported as not analysed. No fixtures or fake diagrams. Tests cover grouping, deterministic ordering, API/export schema and browser accessibility.

### R30-13 Codebase security posture dashboard

Add workspace/repository security posture aggregates from deterministic checks, SARIF ingestion (R30-04), and dependency/SBOM inputs (Parcelot bridge when configured): severity distribution, scan coverage/unscanned state, top rules/files, aging findings and clean/failed/incomplete distinction, with a dashboard view and accessible table fallback. Never fabricate severity counts or present unscanned as healthy; never rank individual developers. Tests cover aggregation equality across API/store/UI, empty/partial states, time-range filters (coordinate with R30-06) and browser accessibility.

### R30-14 Local verification scenarios

Add opt-in verification scenarios derived from stored diff/run facts (for example configured commands or existing local QA scripts) and a `diffotter verify` command that runs only explicitly configured, bounded local commands with timeouts, size caps, redaction and pass/fail evidence tied to exact base/head. No generic agent runtime, no automatic edits/commits/pushes, no network by default. Generate scenarios/scaffolds for human approval; incomplete or failed setup is reported, never clean. Tests cover command allowlisting, timeout/output caps, secret redaction, stale-head refusal and deterministic evidence export.

### R30-15 Finishing-touch recipes

Add named, opt-in finishing-touch recipes layered on R30-01 suggestions/docstrings/handoff: deterministic reviewable patches or supervised agent prompts for tasks such as import/format cleanup, docstring/test scaffolding and changelog entries, configured with bounded instructions and run only on explicit human request. There is no apply-to-repo, commit, push or agent execution path in DiffOtter. Recipes appear in exports/prompt and Review Desk with copy/download; tests cover determinism, path/range guards, disabled defaults and absence of write/apply operations.

### R30-16 Grounded review Q&A and explain UI

Add a Review Desk Explain Change drawer/ask panel answering strictly from stored run, snapshot, policy, findings and evidence for the exact reviewed SHA, with citations to files/lines and "not enough evidence" refusal. Provider use is optional and explicitly configured; local deterministic answers work offline. No prompt/tool execution from stored comment text, bounded question size/history, no mutations. Tests cover grounded answers, unknown IDs, stale SHA, refusals and browser accessibility.

### R30-17 Parcelot and signed tool bridge

Add opt-in tool integrations: (1) Parcelot/HEXU adapter to import configured project scan findings/SARIF and dependency context from a pinned local/self-hosted Parcelot HTTPS API or exported file into R30-04 ingestion and R30-13 posture, with token/URL validation, pagination/caps, no default egress; (2) signed outbound webhook outbox for review summaries/findings/SARIF/handoff to configured destinations with HMAC signature, retries/dead-letter, bounded payloads, redaction and SSRF-safe URL policy. No paid services, no runtime dependency, publishing gates unchanged. Fixture/loopback tests cover auth/signature verification, retries, malformed/oversized payloads, unreachable/disabled state and no-secret logging.

### R30-18 Review settings studio

Add an operator UI for managing review behavior and messages: profile selection, tone/sections/templates, path instructions, pre-merge checks, repository policy overrides, retention and connected-tool settings, with effective-value/source explanation, validation, exact preview and audit events. Team mode enforces existing capability/scope rules; no secrets are rendered back. Existing setup/policy pages remain usable. API/OpenAPI first, generated client, browser QA desktop/mobile light/dark and axe checks; tests cover authorization, validation, preview and audit.

### R30-19 Triage and risk queue

Add a bounded workspace PR/review queue ranked by deterministic risk and review readiness (merge risk, failing/unknown pre-merge checks, incomplete coverage, age, stale head), with filters/saved views (risk/state/repository/author-association), explicit "why this rank" explanations, and keyboard-accessible Review Desk/Inbox navigation. Never auto-merge, auto-approve, auto-assign or rank individual developers. API/store/UI tests cover ordering, ties, filtering, empty/error states and no per-person ranking.

### R30-20 Local MCP review server

Add an opt-in local stdio MCP server exposing bounded read-only tools for listing reviews/findings, fetching a finding with evidence, effective policy/configuration, handoff bundles and review summaries for an exact reviewed SHA, plus an opt-in write-proposal tool only if explicitly approved (default off). Use JSON-RPC stdio, strict schemas/limits, no secrets or raw source beyond existing scoped APIs, no network by default and redacted errors. Provide configuration docs for MCP clients (T3 Code/Claude/Codex) and loopback unit tests; no paid services or auto-apply/agent execution.

### R30-21 Review quality corpus and calibration

Build an offline, synthetic, sanitized evaluation corpus and calibration gate for review quality. Use public CodeRabbit/T3 Code observed patterns only as research motivation (severity categories such as functional correctness, data integrity, stability/availability, security and performance; labels such as Quick win/Low value; effort/summary sections), never copy proprietary prompts, private code or raw user data. Add fixtures covering clean diffs, typical bugs, large/noisy diffs, generated/test/docs files and duplicate/regression cases; measure precision/false positives, duplicate suppression, severity/category labeling, citation accuracy, no-actionable rate, latency, token cost where known, and incomplete/uncertain reporting. Provide a deterministic CLI/eval profile or JSON report and regression gates for low-noise behavior and evidence accuracy. Improve deterministic checks and provider prompt/evidence formatting only where measured gaps exist; unsupported languages are reported as not analysed. Tests cover corpus loading/validation, deterministic outputs, calibration report and refusal to turn missing evidence into clean results.

## 4.x Sovereignty, deep craft and scale track

Post-v2.0.0 hardening and craft roadmap derived from the deep source audit on `56b4a7a` (uncommitted working tree). Every slice stays 100% Apache-2.0 free/open source, zero paid services, zero default outbound egress, shadow mode publishing off by default, and preserves version `2.0.0` unless an authorized release is requested.

### R40-01 Atomic delivery claim CTE and partial indexes

**Problem.** `ClaimDeliveries` in [postgres.go](../internal/store/postgres/postgres.go) runs inside an explicit transaction with separate `UPDATE` (expire), `SELECT ... FOR UPDATE SKIP LOCKED`, and per-row `UPDATE` statements. Migration `0009` indexes `(work_state, created_at)` without a partial index matching due pending/expired-claim predicates, and `scripts/scale_bench.sh` still fetched ~1.01M tuples across 1,000 deliveries (verify exact `EXPLAIN ANALYZE` contributor between claim scan and worker lookups).

**Work.**
1. Capture `EXPLAIN (ANALYZE, BUFFERS)` for `ClaimDeliveries` and hot worker queries on 1,000 seeded deliveries before changing code.
2. Add the next additive migration (0029) with targeted partial indexes for claimable pending/claimed rows (and any measured missing hot-path index). Update baseline, migrate tests, backup drill, and migration/table counts per [Adding a migration](#adding-a-migration).
3. Replace the multi-statement claim loop with a single atomic CTE (`UPDATE deliveries ... WHERE id IN (SELECT id ... FOR UPDATE SKIP LOCKED LIMIT $1) RETURNING ...`), preserving exact fencing semantics (`attempts` increment, `maxAttempts` expiry to `dead`, `ErrClaimLost`, zero deadlocks).
4. Check `scripts/scale_bench_seeder.go` and consider an optional multi-revision PR distribution mode (keeping the default 1,000-delivery mode comparable to baseline).

**Closes:** `just test-db` (`-race`, 0 skips), `just backup-drill` (29 migrations), `scripts/scale_bench.sh --count 1000 --workers "1 2 4"` showing measured improvement in throughput/latency or `tupFetchedDelta`/`blksHitDelta` with 0 deadlocks, and `just check`.

### R40-02 Local MCP, hardened local state and Git hooks

**Problem.** `diffotter mcp serve` requires `--dsn` or `--demo` (cannot inspect the user's real local checkout via `--local` and `--state-file`), `persistLocalStateLocked` silently ignores marshal/atomic-write errors (`return`), and DiffOtter has no first-class `git` pre-commit / pre-push hook manager for instant local adoption.

**Work.**
1. Extend `diffotter mcp serve` with `--local` (plus `--state-file`, `--staged`, `--base`, `--policy`) reusing the local capture/state loader; preserve read-only bounds, exact-SHA guards, redacted errors, and `--allow-write-proposals` default off. Update bash/zsh/fish completions and [mcp.md](mcp.md).
2. Surface local state persistence failures honestly in [local_state.go](../internal/api/local_state.go) and [memstore.go](../internal/api/memstore.go) (bounded redacted warning/error + `lastPersistError` or `Store` error propagation, corrupt-file `.bak` quarantine option rather than silent overwrite).
3. Add `diffotter hook install|uninstall|status` managing an idempotent, marker-delimited `pre-commit` / `pre-push` hook running offline `diffotter review` (refusing to overwrite foreign hooks without explicit marker/confirmation, preserving executable mode and clean removal).
4. Add unit/CLI tests for local MCP stdio, corrupt/unwritable state file behavior, and hook install/reinstall/foreign-hook refusal/uninstall.

**Closes:** `just check`, live `mcp serve --local --state-file` smoke check, hook fixture tests, and updated `docs/cli.md` / `docs/mcp.md`.

### R40-03 Deeper offline analyzers, fix suggestions and quality corpus

**Problem.** Native analysis covers 28 checks, but only 3 rules have deterministic `git apply --check` fix suggestions in [suggest.go](../internal/suggest/suggest.go), and the embedded synthetic quality corpus holds 16 cases (narrow regression signal).

**Work.**
1. Expand `BuiltinAnalyzers()` from 28 to 38+ high-signal, low-false-positive offline checks across Go, TS/JS, Python, SQL, Dockerfile, GitHub Actions, Kubernetes, and Rust (for example: Go `filepath.Join` traversal sink, unchecked `defer f.Close()` on write paths, hardcoded JWT/session secrets, `http.DefaultClient` misuse, Python `eval`/`exec` or `tarfile.extractall`, SQL string-formatted migrations, K8s `hostNetwork`/`hostPID`, GHA `pull_request_target` checkout of PR head, TS `dangerouslySetInnerHTML`/prototype pollution guards). Every analyzer uses literal substring pre-filters before regexes so benchmarks stay fast.
2. Expand [suggest.go](../internal/suggest/suggest.go) from 3 to 10+ deterministic line-anchored fix suggestions, all verified with `git apply --check` on temp Git fixtures and covered by the existing no-apply source scan.
3. Expand the embedded quality corpus (`internal/quality/testdata/`) from 16 to 30+ synthetic sanitized cases covering every new analyzer, tricky false-positive traps (comments, tests, placeholders, reversible SQL down blocks), and multi-language noise.
4. Keep `diffotter quality report --gate` passing 100% of gates with zero false positives and zero regressions on `BenchmarkEngineRunLargePR-16`.

**Closes:** `just check`, `diffotter quality report --gate`, `just bench`, and updated analyzer counts in `SovereigntyReport`, `README.md`, and `web/src/pages/LandingPage.tsx`.

### R40-04 Live SSE event stream and local auto-refresh

**Problem.** [InboxPage.tsx](../web/src/pages/InboxPage.tsx) and [ReviewDeskPage.tsx](../web/src/pages/ReviewDeskPage.tsx) poll with `setInterval(..., 4000)` while runs are pending, and local mode requires manually clicking "Capture again" after editing files.

**Work.**
1. Add a stdlib-only, bounded, workspace-scoped Server-Sent Events endpoint `GET /v1/events/stream` (OpenAPI-first, existing capability/team authorization, heartbeat keepalive, connection cap, backpressure drop, clean disconnect handling, zero new runtime deps).
2. Publish typed invalidation events (snapshot captured, run updated, finding disposition updated, local checkout changed) from Postgres/MemStore mutation hooks with zero secrets or raw source inside event payloads.
3. Replace 4s blind polling in Inbox and Review Desk with `EventSource` subscription + clean exponential backoff fallback when disconnected or tab-hidden.
4. Add opt-in lightweight local checkout polling/debounce in `--local` mode (or manual toggle in the local UI bar) that detects working-tree/index digest changes and emits a calm refresh event without breaking editor state.

**Closes:** API SSE auth/scope/disconnect/race tests, `just web-check`, `just check`, and Playwright/live local refresh verification.

### R40-05 Monolith decomposition and codebase hygiene

**Problem.** Core files have grown into large monoliths that slow reading, reviews, and focused testing: `internal/api/workspace_handlers.go` (2,965 lines), `internal/store/postgres/postgres.go` (2,902 lines), `internal/api/memstore.go` (2,425 lines), `internal/cli/worker_store.go` (2,104 lines), `web/src/pages/ReviewDeskPage.tsx` (2,600 lines), and `web/src/components/DiffViewer.tsx` (1,198 lines).

**Work.**
1. Run `desloppify` scan to capture concrete hotspots and dead code before splitting.
2. Decompose each monolith strictly along natural domain boundaries into cohesive, single-responsibility sibling files/hooks/components with **zero behavior or schema change** (for example: Review Desk file tree, findings pane, header/progress, publish sheet; DiffViewer unified/split/inline-finding/search modules; Postgres deliveries/snapshots/runs/findings/reviews; `workspace_handlers` by route family; `memstore` by domain).
3. Remove unused exports, dead helpers, and unnecessary indirection surfaced by `desloppify` and `golangci-lint`/`oxlint`.
4. Keep every public symbol, route contract, `data-testid`, and test passing intact.

**Closes:** No monolith listed above exceeds ~800 lines unless justified, `just check`, `just web-check`, `diff -qr web/dist internal/webui/dist`, `just test-db` (0 skips), and improved `desloppify` score.

### R40-06 Riverbed diff, mobile clustering and Workbench craft

**Problem.** Audit markers and UX inspection show concrete Riverbed craft upgrades left on the table: `RiverBank` mobile patches can overlap when findings cluster on one file (`web/src/components/Current.tsx` ponytail note), hunk-to-hunk keyboard jumps are missing, local mode shows no crisp clean-tree Staged/Base nudge, Workbench cannot compare two policies side-by-side on the same patch, and Review Desk findings lack batch triage.

**Work.**
1. Cluster nearby `RiverBank` mobile patch marks just like the desktop `Current` ribbon (removing the ponytail overlap note).
2. Add `}` / `{` hunk navigation and `g g` / `G` file top/bottom shortcuts in `DiffViewer` (documented in the shortcuts dialog).
3. Add a calm clean-tree switcher in local mode when the active capture scope is empty (offering one-click switch to `Staged` or `Base`).
4. Add Workbench live policy-diff comparison (evaluate current patch against default vs custom policy JSON and show exact finding delta, suppressed count, and `analysisMs` delta).
5. Add Review Desk batch triage controls for open findings within the active file/filter (accept/dismiss/resolve with explicit confirmation and audit records, disabled when `!canReview`).
6. Keep strict Riverbed grammar (flat `.panel` cards, amber only for human attention, sentence case, WCAG 2.2 AA contrast, zero overflow at 1440/390/320).

**Closes:** `just web-check`, dist parity, `web/scripts/qa_browser.sh`, `web/scripts/qa_local_mode.sh`, and visual inspection of updated light/dark screenshots.

### R40-07 Post-v2.0.0 and R40 browser QA coverage lock-in

**Problem.** Several newer surfaces (Sovereignty panel, `--state-file` local persistence UI indicator, Review Desk category filter, mark-folder-read, Jump-to actions, 5th Workbench preset + `analysisMs`, SSE live updates, local clean-tree switcher, Workbench policy delta, batch triage, `RiverBank` clustering) are verified ad hoc rather than permanently asserted in [qa_browser.sh](../web/scripts/qa_browser.sh) and [qa_local_mode.sh](../web/scripts/qa_local_mode.sh).

**Work.**
1. Extend `web/scripts/qa_browser.sh` to assert every post-v2.0.0 and R40 demo surface (sovereignty panel + copy command + zero leaked secrets/URLs, category filter, mark-folder-read, reading-pace strip, Jump-to actions, 5th Workbench preset + latency readout, policy-diff comparison, batch triage, hunk keyboard nav, SSE live update fallback).
2. Extend `web/scripts/qa_local_mode.sh` to exercise `--state-file` persistence across server restart through the real UI (`local-state-saved` badge + persisted reviewed file), local clean-tree Staged/Base switcher, and local auto-refresh.
3. Expand the `axe-core` scan matrix to cover every new state/dialog across 1440px, 390px, and 320px in both light and dark themes with zero serious/critical violations and zero console errors.

**Closes:** `env -u LD_LIBRARY_PATH bash web/scripts/qa_browser.sh` and `web/scripts/qa_local_mode.sh` exit 0 with full assertions and 0 console errors.

### R40-08 Cross-model adversarial audit and full verification gate

**Problem.** Large parallel changes require an independent cross-model review and one unified end-to-end verification pass on the final tree before closing the track.

**Work.**
1. Run an independent cross-model adversarial review via Mistral 5 Flash (`mistral-5-0-flash`, `thinking: max`) auditing security (SSRF, symlink/path traversal, env scrubbing, XSS/CSP, auth/team scope, secret redaction, SSE isolation), concurrency/races, Postgres claim fencing, deterministic output stability, and Riverbed accessibility. Fix every confirmed blocker/should finding and re-verify.
2. Run the complete verification matrix on the final working tree: `just web-check`, `diff -qr web/dist internal/webui/dist`, `just build-all`, `just check`, `just bench`, disposable Postgres `just test-db` (`-race`, 0 skips), `just backup-drill`, `scripts/scale_bench.sh --count 1000 --workers "1 2 4"`, `govulncheck ./...`, `actionlint`, `gitleaks`, `just test-airgap`, `just offline-install-test`, `just release-check`, `just sbom`, `diffotter quality report --gate`, `web/scripts/qa_browser.sh`, `web/scripts/qa_local_mode.sh`, `desloppify`, `git diff --check`, and `docsync check` (0 findings).
3. Sync `docs/ROADMAP.md` (`R40-01`..`R40-08` -> `Done`), `docs/HANDOFF.md`, `docs/cli.md`, `docs/OPERATIONS.md`, `docs/PROJECT_MAP.md`, `CHANGELOG.md` (`Unreleased`), and `README.md`. Leave version `2.0.0`, tags, and git commit/push untouched pending explicit user authorization.

**Closes:** all matrix checks exit 0 with 0 skips and 0 unresolved security/correctness findings.

### R41-01 Land R40 safely and audit its release hygiene

**Problem.** The R40 work existed only as uncommitted changes; deleted build assets, migration 0029 index locking, the gitleaks allowlist change and an older superseded branch need evidence before relying on them.

**Work.**
1. Commit the R40 work in logical groups, push a feature branch and open a PR; do not discard files that were not understood.
2. Prove each deleted file is a replaced hashed bundle (unreferenced by [index.html](../internal/webui/dist/index.html) and represented by a new asset) or real dead code.
3. Check migration [0029](../internal/store/migrations/0029_delivery_claim_indexes.sql) on a populated database, measure whether index creation blocks writes, and report the result honestly.
4. Confirm the `.gitleaks.toml` change allowlists only exact synthetic fixture values in the fixture paths, and run `gitleaks` on the tree.
5. Compare `feat/mira-native-local-command` (`dd70730`) read-only with merged PR #7 and report anything still missing.

**Closes:** branch committed and pushed, PR opened, evidence recorded in [HANDOFF.md](HANDOFF.md), `just check` and `gitleaks` pass.

### R41-02 Correctness and hygiene audit

**Problem.** TODO/FIXME markers, environment-gated skipped tests and the `desloppify` objective/strict score gap need real review rather than blanket suppression.

**Work.**
1. Classify every TODO/FIXME hit and every skipped test; fix real leftovers and justify fixture/environment-gated ones with the command that exercises them.
2. Run `desloppify` and inspect the findings behind the score gap; fix real dead code, duplication and structural issues instead of chasing the number.
3. Remove any dead code or fake/sample data shown as real found by the audit.

**Closes:** every marker and skip has an explicit reason or fix, real desloppify findings are resolved, `just check` and `just test-db` pass with zero unexercised skips.

### R41-03 Forge and webhook adapter hardening

**Problem.** GitHub, GitLab, Bitbucket, Azure DevOps and Forgejo webhook/forge adapters handle untrusted input; signature checks, replay, redirects to private addresses and token redaction need adversarial tests.

**Work.**
1. Add/extend tests for every adapter proving constant-time signature or token verification, replay behavior, bounded bodies, redirect refusal/private-address refusal for outbound requests and token redaction in logs, errors and exports.
2. Fix any adapter that follows redirects, leaks credentials across hosts, accepts stale/duplicate deliveries incorrectly or emits token material.

**Closes:** adapter test matrix passes for all five forges and no token or private-host leak path remains.

### R41-04 Prompt-injection boundary

**Problem.** Diff and related-context text reaches an optional LLM provider; a hostile diff must not change policy, leak configuration or trigger publishing.

**Work.**
1. Add adversarial fixtures (instructions in code comments, filenames, issue context and related-repo files) proving the provider path keeps data delimited and untrusted, cannot alter policy or publishing gates, and never includes secrets in prompts.
2. Add deterministic regression tests for the rendering/sanitizing boundary and document the guarantee.

**Closes:** hostile-diff tests pass; no config leak, policy change or automatic publish is reachable through model output.

### R41-05 Performance: engine, large PR desk and queue workers

**Problem.** The engine runs at ~20 MB/s while the parser alone reaches ~660 MB/s; a 5k+ line PR should open quickly and scroll smoothly; 4 queue workers only give ~2.4x of one.

**Work.**
1. Capture baseline profiles/measurements on the default branch before changing each path.
2. Profile the engine run loop and remove the measured overhead; target 50% lower time per operation on the same workload (report the real number if it misses).
3. Measure Review Desk first-file time, scroll smoothness and memory on a large generated PR; add virtualisation/bounded rendering if missing, with before/after numbers.
4. Measure 1/2/4-worker throughput with `scripts/scale_bench.sh` and remove the measured contention; report the scaling curve.

**Closes:** before/after measurements for all three paths, `just bench`, `just web-check`, and a scale run showing the real scaling result.

### R41-06 Keyboard-first Review Desk triage and evidence

**Problem.** Review Desk is the product: triage order, keyboard flow and "why was this finding raised" with its evidence should be one key away.

**Work.**
1. Review the existing shortcuts and finding details; add a direct keyboard path to open the selected finding's why/evidence and keep focus/escape behavior correct.
2. Make the order of work explicit in the desk header/panes and verify desktop and phone layouts.

**Closes:** keyboard and screen-reader QA assertions in [qa_browser.sh](../web/scripts/qa_browser.sh), visual inspection at 1440/390 light/dark, no axe serious/critical findings.

### R41-07 "What changed since I last looked" between pushes

**Problem.** Reviewers cannot see what changed between two pushes of the same PR using stored snapshots.

**Work.**
1. Add an API/store comparison from an earlier snapshot to the latest for one repository and PR, bounded and deterministic, with explicit unavailable/incomplete states and tests.
2. Surface it in the Review Desk with a clear label, evidence anchors and keyboard access.

**Closes:** API and UI tests, browser QA, OpenAPI/TS sync and docs.

### R41-08 Split remaining large files where touched

**Problem.** `internal/api/types.go` (1,752 lines) and `internal/api/handlers.go` (1,474 lines) remain large monoliths.

**Work.** Split by resource only where already working in those files, preserving every exported symbol, route and schema contract. Keep the change behavior-neutral.

**Closes:** `just check`, `just web-check`, API tests unchanged and no new file unreasonably large.

### R41-09 External dependencies and zero-egress proof

**Problem.** Operators need one accurate page listing every external dependency, and the default install must need nothing beyond its database with zero egress.

**Work.**
1. Maintain one accurate page with required/optional status, data leaving the machine, failure behavior and how to disable/replace each dependency, including local-command provider staying in-house and Postgres only required for server mode.
2. Add a test proving the default installation makes zero outbound calls with no optional provider/forge/scanner configured.

**Closes:** docs sync passes, the zero-egress test runs in CI, and the external dependency page matches the code.

### R41-10 Optional supporting decision model (OpenRouter Jev / Decisions-compatible, advisory only)

**Problem.** Operators may want a second opinion on deterministic findings from an OpenRouter Jev (`typesafe/jev-1.14`) or self-hosted Decisions-compatible endpoint, but it must remain strictly optional, local-first, fail-closed, redacted, and incapable of hiding findings or changing verdicts. DiffOtter also needs accurate provider posture wording: the product stays 100% free and open source with zero default egress, while a self-hosted operator may explicitly configure their own credentials for Ollama, vLLM, llama.cpp, OpenRouter, or another OpenAI-compatible/Decisions-compatible endpoint.

**Work.**
1. Harden `engine.NewOpenAICompatible` URL validation to reject cloud metadata hostnames/IPs, link-local, unspecified and multicast hosts on both schemes (consistent with `configstore.ValidateEndpointURL`), parse optional `usage.cost` from chat responses, add additive default-absent `costUsd`/`costKnown` to review usage, and let the worker persist exact provider cost without rate env vars. Validate provider/fallback/support URLs in `configstore.Validate`.
2. Add `internal/jev` (stdlib only): validated endpoint, redirect refusal, default strict ZDR routing on OpenRouter, provider allowlist fail-closed with zero HTTP requests, host-isolated key fallback in CLI wiring, bounded timeout/retries/response size, thread-safe TTL cache never caching refusals, dual usage field decoding, explicit `0.0` vs omitted confidence handling, fail-closed abstention reasons, redacted categorical errors, bounded untrusted finding excerpts with prompt marker defusal and control stripping, max 24 findings in batches of 6, and the `engine.SupportVerifier` implementation.
3. Add additive `FindingSupport`/`SupportSummary` review contracts, engine advisory boundary (never suppresses findings, changes severity/verdict/state, or fails a completed run; zero calls on clean PRs; Run ID only changes when configured), renderer annotations that keep nil-support output byte-identical (SARIF additive properties only), migration [0030](../internal/store/migrations/0030_finding_support.sql) (`findings.support`, `runs.support_summary`), `store.SupportStore.UpdateRunSupport` on Postgres and MemStore, API/export/OpenAPI/TS exposure, and a synthetic demo seed.
4. Wire configstore fields and env (`DIFFOTTER_SUPPORT_*`), CLI `--support-model/--support-url/--support-timeout/--support-max-findings/--support-allow-private-http` on review and worker, doctor `support-model`/egress checks, setup verification and interactive prompts, shell completions, `.env.example` and Compose pass-through.
5. Add Setup quick-fill presets and the "Supporting decision model (optional)" panel (URL/model/key/ZDR/allowlist/private HTTP, advisory-only note, summary row), Review Desk advisory support block inside "Why this finding", inline finding pill, details `Support` row, and browser QA assertions/screenshots across desktop/phone light/dark including zero overflow and axe-core checks.
6. Keep all tests offline/loopback with synthetic fixtures; add live eval only behind the `jeveval` build tag and explicit operator env key. Update provider posture and documentation across AGENTS/README/ADAPTERS/EVALUATION/OPERATIONS/CLI/PROJECT_MAP/ARCHITECTURE/CHANGELOG/HANDOFF.

**Closes:** full Go/web/Postgres/backup/air-gap/quality/gitleaks/docsync/browser QA gate passes with zero skips; supporting assessments are provably advisory in unit, engine, API, Postgres and browser tests; unset support configuration makes zero network calls; version and publishing defaults stay unchanged.

### R41-11 Free-only provider routing tree

**Problem.** Free OpenRouter models fail and change often, and operators need a safe ordered routing tree that cannot silently spend paid credits or leak credentials across endpoints.

**Work.**
1. Add validated `providerRoutes` (up to 256 nodes, DFS order, endpoint and credential-origin inheritance) and `providerFreeOnly` (exact OpenRouter chat completions endpoint, `:free` models only, zero `max_price` without overriding OpenRouter account privacy, supporting model disabled). Wire Setup API/OpenAPI/TS, Setup route editor, CLI/worker/doctor/env (`DIFFOTTER_PROVIDER_FREE_ONLY`, `DIFFOTTER_PROVIDER_ROUTES`) and replay-safe repository membership sync that preserves publish opt-in.
2. Add tests for route order, credential isolation, free-only validation/request policy, Setup UI tree simulation and publish opt-in preservation.

**Closes:** `just check`, `just web-check`, browser QA on Setup route editor, and docs sync.

### R41-12 Automatic fix pull requests

**Problem.** Deterministic suggestions were human-applied only, while reviewers wanted opt-in automatic fix PRs gated by the same publishing controls.

**Work.**
1. Add `internal/fixpr` diff applier/body builder and optional `forge.FixPullForge` implemented by GitHub (`FetchFileAtRef`, `CreateFixPull` on deterministic `diffotter/fix-pr<N>-<run>` branches against the original head ref).
2. Wire `autoFixPr` (default true when publishing is enabled; `--auto-fix-pr`, `DIFFOTTER_AUTO_FIX_PR`) with Setup API/OpenAPI/TS toggle, global/repo opt-in plus Contents/Pull requests write checks, and never merge/approve. Fix PR body links the original PR and optional sign-in-required dashboard URL only when `apiBaseUrl` is set.
3. Add loopback and Postgres worker tests for creation, idempotent replay, and permission/stale skips.

**Closes:** `just check`, focused Postgres fix-PR tests and docs sync.

### R41-13 Post-rollout hardening: auto-fix durability, suggestions and route resilience

**Problem.** Automatic fix PRs dropped a second suggestion when context windows overlapped, only ran when auto-publish was non-off, and lacked durable intent records; deterministic suggestions covered only 11 rules; free model routes could repeatedly burn the full provider timeout; and dashboard links, fix-PR parsing/GitHub races and Setup copy needed hardening.

**Work.**
1. Apply independent suggestions per file atomically from one common base, preserving adjacent/overlapping context edits, skipping stale/malformed/path-mismatched/conflicting suggestions and reporting conflicts under `## Conflicts` in the fix PR body with tests.
2. Run auto-fix independently of auto-publish mode when global + repo publishing opt-in and Contents/Pull requests write allow; claim/finish a durable `publish_intents` row (`mode=fix_pr`, migration 0031) keyed by run/head/mode so retries/concurrent workers reconcile; fix-PR failures are delivery notes and never fail the review; shadow repos without publish opt-in keep default-off suggestions/gating.
3. Expand deterministic coverage to 44 analyzers and 14 suggestion rules (add Python single-line `requests` timeout analyzer/fix, K8s host namespace false, GHA `pull_request_target` base SHA ref; keep secrets and non-deterministic cases suggestion-free) with `git apply --check` and analyzer trap tests.
4. Add bounded in-memory route health cooldown (two minutes after failure; healthy routes first, all failures still reported) and configurable per-route total attempt timeout (`--provider-route-timeout`, `DIFFOTTER_PROVIDER_ROUTE_TIMEOUT`, `providerRouteTimeoutSeconds`); keep free-only `max_price` zero and omit `data_collection`; add tree precedence/health/timeout tests.
5. Keep dashboard links gated on configured `apiBaseUrl` and labeled `sign-in required` in review and fix PR bodies; document that public read-only share pages and per-user public/private link preferences are not implemented and API/OIDC auth remains required.
6. Harden `fixpr.ParseDiff`/`Apply` (CRLF, empty context lines, omitted hunk counts, sole-line deletion, size/line bounds, safe path and exact-anchor checks) and GitHub `CreateFixPull` (safe diffotter namespaced refs, head SHA/ref/file validation before writes, live head-ref match, 403 permission mapping, 409/422 branch/content/PR race reconciliation); bound/redact worker errors and neutralize untrusted text in fix PR bodies; add negative/race tests.

**Closes:** `just check`, `just test-db` (`-race`, 0 skips), `just backup-drill` (31 migrations), `just web-check`/`just web-lint`/`just web-build` with dist parity, `docsync check` 0 findings, and new fixed/negative/race tests passing.

### R41-15 Review ingestion and completion reliability

**Problem.** A 6-hour production sample on CT 920 (37 runs) had 16 provider input-limit failures (one 644,901-byte patch against the 131,072-byte cap), 11 missing GitHub patch cases where one unavailable file discarded every available file, 2 all-route provider failures, 2 dead deliveries whose complete run hit the context deadline and stayed pending, and 1 leftover pending run. Old clean PR reviews could also outlive a new incomplete head. Raising limits was not acceptable.

**Work.**
1. Add deterministic file/hunk-aware provider batching in `internal/engine` (`buildProviderBatches`, raw patch splitting) with exact original hunk line numbers/paths, per-request UTF-8 and `--max-patch-bytes` caps, global request (24) and byte (4 MiB) budgets, sequential bounded concurrency, cancellation checks before each batch, fallback-chain/cooldown/retry scoping per batch, stable aggregate ordering, signature deduplication, aggregate usage/cost accounting, and explicit skipped-path/reason/budget reasons. Excluded snapshot skipped/binary paths, never fetch new source, keep deterministic local analysis for eligible changes and mark any partial batch coverage or failure `incomplete`/`unknown` or `failed`/`unknown`, never clean.
2. Add `forge.PartialPatchForge` / `FetchPullPatchDetailed` on GitHub: a missing `patch` no longer discards other files; bounded contents-API recovery at the exact reviewed base/head SHAs distinguishes binary, pure rename (verified at exact SHAs), generated markers, too-large, unavailable and unknown without filename guessing; recovery has per-file/fixed request/byte budgets; final base/head/open/draft recheck fails closed with `ErrPullChanged`. Worker stores partial snapshots explicitly incomplete with parseable missing-path/reason metadata, runs local analysis over available files with complete `coverage.skipped` entries, preserves existing complete snapshots from downgrade, and keeps auto-publish/auto-fix/handoff/manual publish barred.
3. Add head-specific informational status for incomplete/failed runs only when global + repository publish opt-in and `advisory_check`/`both` auto-publish mode are enabled: `publish.Coordinator.PublishStatus` uses the existing check-run mechanism/permission gate, durable `advisory_check` publish intent/idempotency, neutral conclusion, explicit head SHA, stored reasons and "does not approve/clean" wording, never posts reviews or fix PRs. Stored runs also carry an explicit head-specific readiness/rerun reason. The existing complete-run publication gate remains closed (tested).
4. Bound finalization separately (`workerFinalizeTimeout` 45s, `context.WithoutCancel`) for run completion/support/usage/outbox/status so an expired provider deadline cannot leave pending runs; terminal provider failures/status checks publish head status and deliveries finish instead of dying. Add `PendingRunCleanupStore.FinalizeStalePendingRuns` conditional `state='pending'` cleanup older than 30 minutes with bounded audit `run.finalize`, preserving superseded/canceled runs and exactly-once records.
5. Add offline/loopback/scratch-Postgres regression gates for mixed files, oversized text, partial batch failure, cancellation, stale head, timeout, redelivery, no false clean, request/byte budgets, prohibited paths, fallback chains and stale cleanup, and update docs/handoff/roadmap.

**Closes:** `just check`, focused loopback/scratch Postgres regression tests (0 skips), `git diff --check`, `docsync check` 0 findings; no default egress, no paid path, no migration, no web UI/MCP changes, publishing remains off by default.


### R50-01 Typed settings registry and precedence contract

**Problem.** `internal/configstore/configstore.go` resolves effective values as
ENV over file (`ResolveEnv`), so an ENV variable silently wins over the Setup
UI. Two-way setup needs one typed registry and persisted settings to outrank
ENV, with ENV remaining a fallback/seed.

**Work.**
1. Add a typed registry for every configstore field: key, type, default, ENV
   variable, scope, secret flag, validation, hot/restart behavior and
   bootstrap-only flag. Keep bootstrap values (`DIFFOTTER_CONFIG`, `DSN`, initial
   API token fallback) ENV-only and read-only in settings surfaces.
2. Change effective resolution to persisted `Config` setting > ENV > default;
   rename/document the resolver (`LoadEffective`/`ResolveEffective`) and update
   `internal/api/handlers_setup.go`, CLI setup/worker/doctor, and every call site. Keep
   secrets redacted and zero-egress behavior unchanged when unset.
3. Add a `GET /v1/settings/schema` (or include registry metadata in
   `/v1/setup`) returning groups/types/defaults/env hints/restart flags without
   secret values.

**Closes:** unit tests cover precedence (file over env, env fallback, unset,
secret redaction, invalid values, restart vs hot); `docsync check` and existing
setup tests pass.

### R50-02 Atomic managed ENV writeback and sync

**Problem.** Setup writes the config file only; a deployment that injects ENV
or restarts from the ENV file can drift from persisted settings. Operators asked that
app/CLI/MCP settings update the ENV entries.

**Work.**
1. Add `DIFFOTTER_ENV_FILE` managed projection writer (default
   `/data/operator.env` or the deployment path): per-file lock, temp file mode
   `0600`, fsync/rename, bounded backups, symlink refusal, comment/order and
   unmanaged-key preservation, secret values written only to the managed file.
2. On persisted settings write, update matching ENV entry and return explicit
   `envSync` status; on startup reconcile persisted overrides into the file and
   detect manual drift. Failed writes report `pending`/`error` and never claim
   success.
3. Add `POST /v1/settings/sync` plus `diff` preview to compute drift without
   writing.

**Closes:** tests cover atomic writeback, comments/unknown keys, permissions,
symlink, concurrent writers, read-only path, drift repair and backup retention.

### R50-03 Schema-driven settings API and UI

**Problem.** `/v1/setup` and `web/src/pages/SetupPage.tsx` cover the main operator fields but
not the complete settings surface, source labels, reset/sync actions or runtime
state.

**Work.**
1. Add general settings GET/PATCH/unset/sync/preview routes sharing the
   registry, audit, capability checks, CSRF and secret redaction with existing
   `/v1/setup`; keep `/v1/setup` compatible as a compatibility facade.
2. Make `web/src/pages/SetupPage.tsx` (and Settings navigation) schema-driven:
   source badges (`App override`, `Environment`, `Default`), write-only secrets,
   reset/apply preview, sync state, restart markers, and zero-overflow
   accessible fields at 1440/390 light/dark.
3. Update OpenAPI/TS generation, docs and browser QA assertions.

**Closes:** API/UI tests and browser QA prove a fresh operator configures
provider/forge/GitHub/OIDC/publishing values without direct file or env edits.

### R50-04 CLI and MCP settings parity

**Problem.** `diffotter setup` and `diffotter config` exist, but there is no
complete registry-driven settings noun and MCP exposes no settings tools.

**Work.**
1. Add `diffotter settings list|get|set|unset|sync|diff|schema` with `--json`,
   `--dry-run`, `--yes`, secrets via prompt/stdin, source/restart/envSync
   output, and stable exit codes.
2. Add MCP read/preview/confirm-write settings tools and a schema resource with
   same scopes/redaction/audit as REST; read-only tokens cannot write.
3. Generate `docs/cli.md`/`docs/mcp.md` entries and completion scripts.

**Closes:** CLI/MCP parity tests prove same state/audit as REST and no secrets
leak; help/usage tests pass.

### R50-05 End-to-end settings proof and ENV-only cleanup

**Problem.** The contract only counts when a fresh install can be configured
through every surface, survives restart and drift, and docs stop telling
operators to hand-edit env.

**Work.**
1. Add E2E starting with bootstrap-only config that configures providers,
   support model, GitHub App, publishing and OIDC through UI, CLI, and MCP;
   verifies managed ENV writeback, restart persistence, manual ENV drift and
   sync repair, unset fallback, and secret redaction.
2. Update Setup/Operations/README/CONTRIBUTING docs to use app/CLI/MCP settings;
   list only bootstrap and deployment-location values as ENV-only.

**Closes:** `just check`, `just web-check`, `docsync check`, backup drill and
new E2E pass; the settings contract acceptance matrix is green.

## Definition of finished

The agent's work is finished when every row marked Ready or Queued in the [roadmap](ROADMAP.md#remaining-execution-order) is Done with evidence, `just check`, `just test-db`, `just web-check`, `just qa-browser`, `just qa-local` and `just backup-drill` pass on one checkout with no skips, and the only open rows are External with their missing operator action listed. Report that state plainly. Do not call the product fully promoted while an external gate is open.

## Phase 2 agent surface track

### R42-01 Generated API coverage map and CI check

**Problem.** The HTTP API, CLI and MCP surfaces drifted; a new operation could be added with no human or agent path.

**Work.**
1. Keep one checked-in decision registry mapping every route-table operation to a CLI command, an MCP tool or an explicit design exclusion with reason.
2. Generate `docs/API_COVERAGE.md` from the registry and fail `go test` (and therefore CI) when a route has no decision, an openapi operation is missing, or the generated table is stale.

**Closes:** `go test ./internal/api ./internal/coverage -run TestAPICoverageMap`, generated table matches checkout, unmapped-route negative test.

### R42-02 Human-grade CLI parity, login, profiles, streaming and JSON

**Problem.** CLI commands were ad hoc, without server profiles, token-from-stdin login, consistent JSON flags, streaming waits or full parity with non-excluded API operations.

**Work.**
1. Add `login`/`logout`/`whoami` and multi-server profiles with token read from environment or stdin (never a CLI argument), profile resolution for remote commands, and shell completion updates.
2. Add noun/verb remote commands covering every non-excluded API operation with stable JSON shape (`--json` everywhere), meaningful exit codes, actionable errors and non-interactive defaults.
3. Add destructive `--yes` guards, meaningful `--dry-run` previews, streaming `events watch` and `runs watch`, and `doctor` checks for profiles, completion and MCP client installs.

**Closes:** CLI parity tests for coverage map, login/profile/redaction/stdin tests, `--json` contract tests, `--yes`/`--dry-run` tests, completion and doctor tests.

### R42-03 Task-shaped MCP stdio and Streamable HTTP

**Problem.** The MCP server exposed six ad hoc read tools over stdio only and could not be reached over the authenticated HTTP server.

**Work.**
1. Organize a task-shaped catalog (20-35 tools) across reviews, findings/triage, policy, workspace/queue, setup/connect and exports with read-only/destructive annotations, strict schemas with enums and examples, bounded pagination/continuation and UI links; keep all six legacy `diffotter_*` names as aliases.
2. Serve the same catalog over stdio (`diffotter mcp serve`) and authenticated Streamable HTTP `POST /v1/mcp` using the API auth/workspace path; add resources for diffs/walkthroughs/handoffs/docs and workflow prompts.
3. Mark untrusted input text clearly and never return secrets.

**Closes:** catalog tests, stdio and HTTP protocol tests, legacy alias tests, resource/prompt tests, pagination/truncation tests, tool-list size baseline vs after.

### R42-04 Scoped agent tokens, workspace isolation, audit and Connect API

**Problem.** Agent access had no scoped token lifecycle, last-connected tracking, audit identity or Connect UI.

**Work.**
1. Add migration `0032` agent-token metadata (`description`, `last_connected_at`, `last_client`) and Connect API routes to list/create/revoke scoped principals defaulting to read with opt-in `review`/`operate`, plus last-connected recording on `/v1/mcp`.
2. Enforce token capabilities and workspace isolation on the API, both MCP transports and CLI; record every agent write in the audit log with token identity; risky actions return preview and require explicit confirm.
3. Add Connect UI token creation, one-time token display, client config snippets and agent connection table.

**Closes:** Go/Postgres/MemStore tests proving read token cannot write and cross-workspace access fails via CLI and both MCP transports; audit identity tests; OpenAPI/TS; Connect UI browser tests.

### R42-05 MCP install clients and generated CLI/MCP docs

**Problem.** Connecting clients required hand-editing configs and docs were manual.

**Work.**
1. Add `diffotter mcp install <claude|codex|cursor|opencode|vscode>` that previews the diff, merges into existing config without losing other servers, writes atomically and supports `--dry-run` and HTTP transport.
2. Generate `docs/cli.md`, `docs/mcp.md` and `llms.txt` from command/tool metadata with a freshness test; update README quick start and roadmap.

**Closes:** install tests for all five clients incl. merge/invalid/idempotent/redaction, docs freshness test, docsync and README commands verified.

### R42-06 Visual QA, dist parity and real E2E surface tests

**Problem.** Setup route editor and Connect UI lacked 1440/390 light/dark visual evidence, and the full review-triage-export job was not proven through real clients.

**Work.**
1. Run headless browser visual/axe QA at 1440px and 390px in light and dark for Setup route-tree editor and Connect UI; fix overflow/contrast/focus issues and inspect screenshots.
2. Rebuild embedded assets and prove `diff -qr web/dist internal/webui/dist` clean.
3. Keep automated tests driving a real local API server with scratch Postgres and a local git fixture through review, triage and export using ONLY stdio MCP, ONLY Streamable HTTP MCP and ONLY the CLI.

**Closes:** browser QA artifacts/assertions, dist parity, E2E tests passing with `DIFFOTTER_TEST_DSN` (0 skips) and measured after metrics.

### R42-07 Phase 3 review corrections

**Problem.** Independent #11 review found raw `tools/call` payloads violating MCP `CallToolResult`, workspace/capability checks bypassing each other for agent and legacy tools, audit workspace loss, ambiguous scoped-token defaults, Connect tab/revocation focus gaps, an invalid remote retention coverage mapping, a stale Connect install command, brittle doctor profile tests, missing route-tree persistence/reduced-motion QA, incomplete migration 0032 baseline/partial-schema handling, and human OIDC/SCIM principals leaking into Connect agent list/revoke.

**Work.**
1. Make `tools/call` return the negotiated `CallToolResult` contract on stdio and HTTP with text content, `structuredContent` on `2025-06-18`, protocol-vs-tool errors, `_meta`/`MCP-Protocol-Version` compatibility and bounded responses, while REST `POST /v1/reviews` keeps its original body/status and E2E/API tests validate the wire contract independently.
2. Enforce configured workspace restrictions and capability callbacks together; scope agent list/revoke authorization and filtering to actual memberships, deny out-of-scope multi-membership global revokes, exclude human OIDC/SCIM principals, and propagate resolved resource workspaces into audits.
3. Default scoped tokens to a single uniquely authorized workspace only for workspace-wide grants; keep multi-workspace/repository-only grants explicit; work from copied Connect config for queue/learned rules/policy overrides and document selection.
4. Fix Connect tab accessibility (roving tabindex, arrows, Home/End, labelled panel), revocation safe focus/Escape/cancel/focus restoration, and a working endpoint/env-stdin install command with no secrets.
5. Add `diffotter workspace retention prune --dry-run|--yes` for the real remote route with fake-server tests and strengthen CLI path/flag validation in docsgen.
6. Harden migration 0032 with idempotent `ADD COLUMN IF NOT EXISTS`, `last_client` baseline predicate and partial-schema/default tests; isolate doctor profiles and assert named checks; extend QA for nested route-tree save/reload, simulation progression, keyboard and reduced motion; refresh generated/manual/embedded docs and HANDOFF.

**Closes:** focused Go/API/CLI/docsgen tests, scratch PostgreSQL migration and E2E tests, Go and web gates, headless QA, `docsync`, generated/embedded asset parity and green PR #11 CI on the final head.
