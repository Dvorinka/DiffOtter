# GitHub integration specification

Use a GitHub App for repository access and a separately scoped browser identity for signed-in review actions. Prefer a GitHub-native path from each result to the exact code. A distinct external tool should improve the workflow while leaving the underlying PR usable.

## Adoption and permissions

| Mode | What the operator enables | GitHub effects |
| --- | --- | --- |
| Shadow | An installation on selected repos, readable PR metadata and contents, and signed event delivery | Review results are kept in DiffOtter. No check-run or comment writes |
| Checks | Checks write and a repository setting, initially advisory | A check on the specific reviewed commit reports completion and links to run evidence |
| Publish review | Pull requests write, repository opt-in, and individual or policy authorization | A batched review with validated inline items and a concise summary |
| Policy gate | Proven reliability, documented override and repository configuration | A deliberately configured required check. Default rollout remains advisory |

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
| Authorize reads | App JWT exchange via standard-library signing and per-installation token reuse. Static token fallback for local experiments. GitHub API override is operator-controlled. Bounded 3-attempt retry on transient 429/5xx responses with `Retry-After` | Verify live rate-limit headers against a real installation |
| Fetch and review | Worker compares live base/head to payload, skips closed/draft PRs, persists PR title/author/branches/URL and bounded same-repo linked issue context (`issues: read\|write`, capped at 3 issues via `FetchIssue`), applies approved `learned_rules`, and fetches PR files in pages of 100 under its byte cap. The client normalizes GitHub's hunk-only `patch` fields into a unified diff using the reported filename, status and `previous_filename` (additions and removals get a `/dev/null` side; renames/copies carry both paths), then re-checks base/head/open/draft after the last page and fails closed on any change. Continuous mode runs via `worker --watch` | The endpoint caps its total result at 3,000 files. Validate live response shapes against a real installation (R02-06). [List pull request files](https://docs.github.com/en/rest/pulls/pulls#list-pull-requests-files) |
| Inspect & gate | `GET /v1/deliveries` exposes redacted webhook delivery status (never raw payload bodies) in the Installations UI alongside a copyable least-privilege GitHub App manifest and per-repo publish toggle (`PATCH /v1/repos/{owner}/{repo}`). `POST /v1/runs/{runId}/publish` enforces all 4 gates (`DIFFOTTER_PUBLISH_ENABLED`, `repositories.publish_enabled`, App write scopes, complete matched snapshot) and fails closed with `409` in shadow mode. The worker additionally supports opt-in auto-publish (`--publish-enabled --auto-publish-mode advisory_check\|review_comment\|both`, default `off`) after completed runs on opted-in repos, recording a publish intent per external write | Live publish remains disabled until R02-06/R04-02 pilot promotion; auto-publish code is loopback-tested only |

The worker is a batch pass over stored deliveries. Receipt dedupe, execution retries, freshness, and permission revocation have distinct acceptance tests. See [CLI](CLI.md#webhook-worker), [Operations](OPERATIONS.md), and the [0.2 execution queue](ROADMAP.md#02-execution-queue).

## Register the GitHub App (self-hosted)

DiffOtter does not host accounts: each self-hosted instance runs under the operator's own GitHub App. Registration is a one-time manual flow on github.com; DiffOtter never sees your GitHub password.

1. Deploy DiffOtter first (binary, Docker Compose, or `ghcr.io/dvorinka/diffotter`) reachable at an HTTPS URL, with Postgres migrated (`--auto-migrate`). The webhook ingress serves `POST /v1/hooks/github` and the UI serves the manifest on the Installations page.
2. Open the Installations page, expand **GitHub App setup and manifest**, and copy the manifest (least-privilege reads: metadata, contents, pull requests, and issues - GitHub requires Issues read before it accepts the `issue_comment` event). Its webhook URL already points at the origin serving the UI. On github.com go to Settings - Developer settings - GitHub Apps - New GitHub App, paste the manifest values where GitHub asks, and set a webhook secret (generate one locally, for example `openssl rand -hex 32`).
3. Upload the logo: GitHub's manifest format has no logo field, so after creation open the App settings and upload `assets/diffotter-mark.png` (512x512, from the repo logo kit) as the App logo.
4. Copy the credentials GitHub shows into the server environment only: App ID and private key (`DIFFOTTER_GITHUB_APP_ID`, `DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE` or `DIFFOTTER_GITHUB_APP_PRIVATE_KEY`), webhook secret (`DIFFOTTER_GITHUB_WEBHOOK_SECRET`), and optionally `DIFFOTTER_API_TOKEN` for the UI/API. Never commit these.
5. Install the App on one sandbox repository (selected repositories, not all). Open a test PR; the Installations page deliveries panel should show the `pull_request` delivery, and the worker should create a snapshot/run in shadow mode (no GitHub writes).
6. Promotion is per-repo and reversible: set `DIFFOTTER_PUBLISH_ENABLED=true`, opt the repo in (`PATCH /v1/repos/{owner}/{repo}` or the UI toggle), add `checks:write` / `pull_requests:write` to the App, and set `DIFFOTTER_AUTO_PUBLISH_MODE` (`advisory_check`, `review_comment`, or `both`). Roll back by reversing those steps; Mira remains publisher until a repo is promoted.

## Manual sandbox setup

Start with the [local synthetic replay](OPERATIONS.md#run-a-shadow-smoke-without-github-or-a-model). For an approved live trial:

1. Register a GitHub App on a controlled account and set its webhook URL to the HTTPS ingress for `/v1/hooks/github`. Configure a dedicated secret. Give Pull requests read and required Metadata access, and subscribe to pull request deliveries. Request Contents read only when a planned capture path requires it. Keep write scopes disabled. [GitHub App permissions](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/choosing-permissions-for-a-github-app) · [Pull request API permissions](https://docs.github.com/en/rest/pulls/pulls#list-pull-requests-files)
2. Install on only the authorized sandbox repository. Configure the listener secret and worker App ID/key through the local secret mechanism in [Operations](OPERATIONS.md#egress-and-operator-configuration). [Install your GitHub App](https://docs.github.com/en/apps/using-github-apps/installing-your-own-github-app)
3. Open an approved synthetic PR and inspect GitHub delivery status, then run one Postgres worker pass and inspect snapshots and installations. Compare the exact reviewed commits and coverage to the PR. Record incomplete or failed cases with reasons.
4. Redeliver and replay the same event, then test a new head and removed access as allowed by the pilot. Record actual behavior against the roadmap gates. Leave Mira as the repository's publisher.

## Planned publishing behavior

Use one concise summary listing actionable issues, important skipped scope, and coverage with a deep link. Include a small and configurable number of inline comments. Link to evidence before offering a remediation. Failures with no findings, approved suppressions, and successful clean reviews have different explanations.

Checks and comments are scoped to the reviewed SHA. Validate line ranges on the correct side using the provider's current API. Keep snapshot and policy revision in the display and export. Reconcile an ambiguous provider timeout using stable identifiers before retry. If GitHub accepts an old-head write during a race, retain the original commit link and record it as superseded. Preserve human threads. [GitHub review comments](https://docs.github.com/en/rest/pulls/comments), [Check runs](https://docs.github.com/en/rest/checks/runs)

A manual rerun, pause, or resume is one action on an eligible repo. Later, add GitHub comment commands with actor authorization, predictable replies and no self-triggering. Prior findings carry forward only when evidence maps to the new revision. Open discussion status remains visible when an anchor has become obsolete.

## Pilot and publication acceptance

1. A maintainer can install on a chosen sandbox repo, understand permissions, and verify one successful shadow review from a fresh setup.
2. Captured fixtures cover deduplication, partial fetches, draft transitions, fork access, blocked installs, force-pushes, API rate limits, timeouts and permission withdrawal.
3. For each published inline item, the path, side, line range and commit point to its evidence. Retries avoid duplicate effects. A stale result never presents itself as a verdict on a newer SHA.
4. Disable publishing and optional gate configuration per repository without losing evidence. Keep Mira as sole publisher until the pilot gate. Confirm a rollback during a real shadow-to-active pilot switch. [Roadmap](ROADMAP.md), [Operations plan](OPERATIONS.md)
