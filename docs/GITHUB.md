# GitHub integration specification

Use a GitHub App for repository access. The current browser sign-in uses a trusted instance-operator token; per-user browser identity and repo membership are [R05-06](COMPLETION.md#r05-06-team-access-and-actor-identity), not a capability granted by App installation. Prefer a GitHub-native path from each result to the exact code.

## Adoption and permissions

| Mode | What the operator enables | GitHub effects |
| --- | --- | --- |
| Shadow | An installation on selected repos, readable PR metadata and contents, and signed event delivery | Review results are kept in DiffOtter. No check-run or comment writes |
| Checks | Checks write and a repository setting, initially advisory | A check on the specific reviewed commit reports completion and links to run evidence |
| Publish review | Pull requests write, repository opt-in, and individual or policy authorization | A batched review with validated inline items and a concise summary |
| Policy gate | Separate future decision after reliability, documented override and explicit permission | No required check in the first rollout |

Start with GitHub.com and repository selection. Test missing write scopes, org approval pending, fork PR content access, suspended or removed apps, repo rename and transfer, and scope reduction. For GitHub Enterprise Server, explicitly document tested versions, instance URL, app configuration, and network requirements after GitHub.com stability. [GitHub App permissions](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/choosing-permissions-for-a-github-app), [App best practices](https://docs.github.com/en/apps/creating-github-apps/about-creating-github-apps/best-practices-for-creating-a-github-app)

## Event and result lifecycle

| Trigger | Required behavior |
| --- | --- |
| Install or repo added | Resolve provider identity and repository scope. Show last delivery and setup check |
| Open, reopen, ready for review | Verify live PR state and policy. Capture base/head and create a review run if applicable |
| Push, force-push, or base change | Record new snapshot. Supersede stale work. Describe changed coverage since the prior review |
| Draft or closed | Stop automatic reviews according to policy and keep prior history available |
| Explicit rerun | Check actor and repository policy, use the current authorized snapshot, and correlate the new run to its reason |
| Installation removed or repository lost | Cancel pending jobs, stop publishing and prevent retries from reacquiring lost access. Follow retention policy |
| Retry or redelivery | Dedupe same delivery. Avoid processing equivalent work twice. Reconcile any previous write outcome before issuing another provider request |

Treat the event as a trigger to fetch the current authoritative state. Store delivery and queue intent durably before acknowledging. Run jobs with bounded retries and backoff. Keep immutable review inputs. Track job completion, coverage, verdict and GitHub delivery as different facts. [Webhook delivery best practices](https://docs.github.com/en/webhooks/using-webhooks/best-practices-for-using-webhooks)

## Current shadow implementation

| Stage | Implemented behavior | Boundary to finish |
| --- | --- | --- |
| Ingress | HMAC over the raw body, 10 MiB default cap, durable recording before 202 or 200 duplicate. Store failure returns 503. Default loopback listener with graceful shutdown | Managed HTTPS and operational health go through the deployment gate |
| Plan | `opened`, `reopened`, `ready_for_review`, and `synchronize` review open non-draft PRs. `issue_comment` (`created`) dispatches authorized non-bot `/diffotter review\|rerun` and `@diffotter review\|rerun` commands on open PRs. Installation `created` registers listed repositories. `deleted` and `suspend` cancel pending runs for repositories listed in the delivery. `installation_repositories` and `repository` events reconcile additions, removals, renames, and deletes | Live-installation validation of edge transitions remains in the pilot gate |
| Authorize reads | App JWT exchange via standard-library signing and per-installation token reuse. Static token fallback for local experiments. GitHub API override is operator-controlled. Bounded 3-attempt retry on transient 429/5xx responses with `Retry-After`. When that is exhausted the delivery is still recorded as done | Retry the delivery ([R02-04d](COMPLETION.md#r02-04d-lost-delivery-outcomes)). Verify live rate-limit headers against a real installation |
| Fetch and review | Worker compares live base/head to payload, skips closed/draft PRs, persists PR title/author/branches/URL and bounded same-repo linked issue context (`issues: read\|write`, capped at 3 issues via `FetchIssue`), applies approved `learned_rules`, and fetches PR files in pages of 100 under its byte cap. The client normalizes GitHub's hunk-only `patch` fields into a unified diff using the reported filename, status and `previous_filename` (additions and removals get a `/dev/null` side; renames/copies carry both paths), then re-checks base/head/open/draft after the last page and fails closed on any change. Continuous mode runs via `worker --watch` | The endpoint caps its total result at 3,000 files. Validate live response shapes against a real installation (R02-06). [List pull request files](https://docs.github.com/en/rest/pulls/pulls#list-pull-requests-files) |
| Inspect & gate | `GET /v1/deliveries` exposes redacted webhook delivery status (never raw payload bodies) in the Installations UI alongside a copyable least-privilege GitHub App manifest and per-repo publish toggle (`PATCH /v1/repos/{owner}/{repo}`). `POST /v1/runs/{runId}/publish` enforces all 4 gates (`DIFFOTTER_PUBLISH_ENABLED`, `repositories.publish_enabled`, App write scopes, complete matched snapshot) and fails closed with `409` in shadow mode. The worker additionally supports opt-in auto-publish (`--publish-enabled --auto-publish-mode advisory_check\|review_comment\|both`, default `off`) after completed runs on opted-in repos, recording a publish intent per external write | Live publish remains disabled until R02-06/R04-02 pilot promotion; auto-publish code is loopback-tested only |

Use one Postgres worker per shadow instance pending the [claim ownership work](COMPLETION.md#r02-04c-worker-claim-ownership). Receipt dedupe, execution retries, freshness, and permission revocation have distinct acceptance tests. See [CLI](CLI.md#webhook-worker), [Operations](OPERATIONS.md), and the [remaining queue](ROADMAP.md#remaining-execution-order).

## Register the GitHub App (self-hosted)

DiffOtter does not host accounts: each self-hosted instance runs under the operator's own GitHub App. Registration is a one-time manual flow on github.com; DiffOtter never sees your GitHub password.

1. Deploy DiffOtter first (binary, Docker Compose, or `ghcr.io/dvorinka/diffotter`) reachable at an HTTPS URL, with Postgres migrated (`--auto-migrate`). The webhook ingress serves `POST /v1/hooks/github` and the UI serves the manifest on the Installations page.
2. Open the Installations page and expand **GitHub App setup and manifest**. GitHub.com exposes registration under Settings - Developer settings - GitHub Apps - New GitHub App. Use the manifest as a permissions/events reference, and set the webhook URL to the actual ingress origin. The manifest defaults to the UI origin; do not assume it routes to the webhook listener.
3. Upload the logo: GitHub's manifest format has no logo field, so after creation open the App settings and upload `assets/diffotter-mark.png` (512x512, from the repo logo kit) as the App logo.
4. Copy the credentials GitHub shows into the server environment only: App ID and private key (`DIFFOTTER_GITHUB_APP_ID`, `DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE` or `DIFFOTTER_GITHUB_APP_PRIVATE_KEY`), webhook secret (`DIFFOTTER_GITHUB_WEBHOOK_SECRET`), and optionally `DIFFOTTER_API_TOKEN` for the UI/API. Never commit these.
5. Run the sandbox workflow below. Do not enable write scopes or configure auto-publish during installation or shadow. Promotion is a separate, gated operator action.

## Manual sandbox setup

Start with the [local synthetic replay](OPERATIONS.md#run-a-shadow-smoke-without-github-or-a-model). For an approved live trial:

1. Use a controlled account and the approved HTTPS ingress for `/v1/hooks/github`. Use Metadata and Pull requests read, Contents read for the full shadow/setup path, and Issues read only if testing issue context or `/diffotter review` and its `issue_comment` event. Subscribe to Pull request and Repository events for lifecycle cases, and verify installation lifecycle deliveries. Keep write scopes disabled. [GitHub App permissions](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/choosing-permissions-for-a-github-app)
2. Install on only the authorized synthetic sandbox repo. Configure the App ID, key and webhook secret through [Operations](OPERATIONS.md#egress-and-operator-configuration). Leave model egress, `DIFFOTTER_PUBLISH_ENABLED` and worker auto-publish off. Use `bin/diffotter setup --github-installation-id "$INSTALLATION_ID" --dsn "$DIFFOTTER_DSN" --format json` on the configured instance; check the App, installation and database results, not merely the exit code. Keep the App credentials and API token outside the evidence.
3. Open an approved synthetic PR. In GitHub's Recent Deliveries and DiffOtter's Installations page, correlate the delivery ID and `202`. Run `bin/diffotter worker --dsn "$DIFFOTTER_DSN"` once if `--watch` is not running. Inspect `bin/diffotter installations --dsn "$DIFFOTTER_DSN"` and `bin/diffotter snapshots --dsn "$DIFFOTTER_DSN"`; in the Inbox/API verify the full base/head, digest, completed deterministic state and coverage. Readiness alone is not a run.
4. Redeliver the same event; expect `200 duplicate` and no additional run. Push a new approved head and verify distinct current/historical revisions. Exercise draft/ready and close/reopen, then scope removal last. Record expected vs observed delivery, snapshot and run states for each case. Verify no DiffOtter checks or reviews exist. Any case not exercised stays open under [R02-06](COMPLETION.md#r02-06-live-read-only-sandbox).

## Publishing behavior

The shipped adapter supports preview and gated writes with marker lookup. It does not yet prove one durable publication across interruption or concurrent entry points. Keep publishing off until [R04-02a](COMPLETION.md#r04-02a-durable-publication) and the [promotion gates](COMPLETION.md#r04-02b-approved-publishing-and-rollback) pass.

Use one concise summary listing actionable issues, important skipped scope, and coverage with a deep link. Include a small and configurable number of inline comments. Link to evidence before offering a remediation. Failures with no findings, approved suppressions, and successful clean reviews have different explanations.

Checks and comments are scoped to the reviewed SHA. Validate line ranges on the correct side using the provider's current API. Keep snapshot and policy revision in the display and export. Reconcile an ambiguous provider timeout using stable identifiers before retry. If GitHub accepts an old-head write during a race, retain the original commit link and record it as superseded. Preserve human threads. [GitHub review comments](https://docs.github.com/en/rest/pulls/comments), [Check runs](https://docs.github.com/en/rest/checks/runs)

Authorized `/diffotter review` and `/diffotter rerun` PR comment commands already trigger reruns; this does not enable posting replies in shadow. Prior findings should carry forward only when evidence maps to the new revision. Open discussion status should remain visible when an anchor becomes obsolete.

## Pilot and publication acceptance

1. A maintainer can install on a chosen sandbox repo, understand permissions, and verify one successful shadow review from a fresh setup.
2. Captured fixtures cover deduplication, partial fetches, draft transitions, fork access, blocked installs, force-pushes, API rate limits, timeouts and permission withdrawal.
3. For each published inline item, the path, side, line range and commit point to its evidence. Retries avoid duplicate effects. A stale result never presents itself as a verdict on a newer SHA.
4. Disable publishing and optional gate configuration per repository without losing evidence. Keep Mira as sole publisher until the pilot gate. Confirm a rollback during a real shadow-to-active pilot switch. [Roadmap](ROADMAP.md), [Operations plan](OPERATIONS.md)
