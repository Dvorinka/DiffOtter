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
4. Update the two places in `internal/store/postgres/migrate_test.go` that name `internal/store/migrations/0010_issue_context.sql` as the last migration.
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
- Back off with a nullable `next_attempt_at TIMESTAMPTZ` column in the next migration (expected `0011_delivery_retry.sql`): 1 minute after the first failure, 5 minutes after the second.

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

**Closes:** both reproductions pass, plus `just test-db`, the documented shadow smoke and `just check`. Update [CLI](CLI.md#webhook-worker), the [Operations](OPERATIONS.md) troubleshooting table and the [architecture](ARCHITECTURE.md).

## R04-02a Durable publication

**Problem.** `handlePublishRun` in [workspace_handlers.go](../internal/api/workspace_handlers.go) and `autoPublish` in [worker_store.go](../internal/cli/worker_store.go) each build the body, write to GitHub, and only then insert a `publish_intents` row. An interruption loses the record, and two callers can both write. `ListPullReviews` and `ListCheckRuns` in [publish.go](../internal/github/publish.go) read only the first 100 items, so a marker on page two is missed and the review is posted twice ([reproduced](REPRODUCTIONS.md#publisher-pagination)).

**Decisions.**

- One coordinator in a new `internal/publish` package, used by the API and the worker. It owns body building, the intent and the GitHub call.
- The claim key is `run ID + head SHA + mode`. Store it in a new nullable `idempotency_key` with a unique index where it is not null. Do not add a unique index on the existing columns: upgraded databases can already hold repeated published rows, and the migration would fail. Previews and old rows keep a null key.
- States: `pending` (claimed, before the write), `published`, `failed` (definite refusal, safe to retry), `superseded` (head moved, never retried) and new `unknown` (timeout, connection loss or 5xx after a write was attempted). Extend the `state` check constraint in the migration.
- A `pending` row has a 2-minute claim expiry. Expired `pending` and `unknown` rows recover only by looking for the marker on GitHub before any write.

1. Copy the pagination test and confirm it fails. Make both list calls page until a page has fewer than 100 items, as `FetchPullPatch` does.
2. Add the migration (expected `0012_publish_claims.sql`): `idempotency_key`, `attempts`, `claim_expires_at`, `last_error` and the new state.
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
- **R05-06b Principals.** Add the migration (expected `0013_principals.sql`: `principals`, `memberships`), store methods and `diffotter principal create|grant|list|revoke --dsn`. Resolve the token to a principal in the wrapper and carry it in the request context. Apply scope in `authorizeSnapshot`, `authorizeRun`, `authorizeFinding`, the repository handlers and every list. Test two workspaces, two repositories in one workspace, each capability, and revocation on the next request.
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

## R03-01/R03-02 Optional provider and paired Mira evaluation

**Deferred by the operator.** The provider path and comparison are fixture-tested. The last direction excluded live local AI, Proxmox and CLIProxy. Do not repair those systems. If approved, use a free, self-hosted open-weight model, validate `setup`, record usage and failures, and pair results with Mira on the same input through the [evaluation commands](EVALUATION.md#pilot-harness-workflow). Report unmatched and evidence-loss cases too.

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

## Definition of finished

The agent's work is finished when every row marked Ready or Queued in the [roadmap](ROADMAP.md#remaining-execution-order) is Done with evidence, `just check`, `just test-db`, `just web-check`, `just qa-browser`, `just qa-local` and `just backup-drill` pass on one checkout with no skips, and the only open rows are External with their missing operator action listed. Report that state plainly. Do not call the product fully promoted while an external gate is open.
