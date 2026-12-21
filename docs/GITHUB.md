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

The standard-library `internal/github` package currently implements signed delivery verification and bounded payload reading (`X-Hub-Signature-256` HMAC-SHA256, required event and delivery headers, JSON object payload, 10 MiB default cap), a `net/http` handler that calls a `DeliveryStore` and acknowledges only after `Record` succeeds (202 accepted, 200 duplicate, 401/400/413 for rejected requests, 503 when persistence fails), a durable `FileStore` that atomically writes one private JSON file per delivery, deduplicates by delivery ID across restarts, and lists stored deliveries in deterministic order with explicit errors on corrupt entries, normalized pull request and installation event parsers with lifecycle predicates (`ShouldAutoReview`, `ShouldCancelWork`), and delivery planning (`PlanDelivery`) that classifies each verified delivery into `review`, `ignore`, or `cancel`. `diffotter webhook serve` runs the ingress locally with `DIFFOTTER_GITHUB_WEBHOOK_SECRET`, binding `127.0.0.1:8787` by default and shutting down gracefully. `diffotter worker (--store <dir> | --dsn <dsn>)` reads stored deliveries (file store or Postgres) and classifies each one, with no GitHub API calls; `webhook serve` accepts the same `--store`/`--dsn` choice and acknowledges only after the delivery row is persisted. GitHub App onboarding and the review inbox remain unimplemented.

## Publishing behavior

Use one concise summary listing actionable issues, important skipped scope, and coverage with a deep link. Include a small and configurable number of inline comments. Link to evidence before offering a remediation. Failures with no findings, approved suppressions, and successful clean reviews have different explanations.

Checks and comments are scoped to the reviewed SHA. Validate line ranges on the correct side using the provider's current API. Keep snapshot and policy revision in the display and export. Reconcile an ambiguous provider timeout using stable identifiers before retry. If GitHub accepts an old-head write during a race, retain the original commit link and record it as superseded. Preserve human threads. [GitHub review comments](https://docs.github.com/en/rest/pulls/comments), [Check runs](https://docs.github.com/en/rest/checks/runs)

A manual rerun, pause, or resume is one action on an eligible repo. Later, add GitHub comment commands with actor authorization, predictable replies and no self-triggering. Prior findings carry forward only when evidence maps to the new revision. Open discussion status remains visible when an anchor has become obsolete.

## Pilot acceptance

1. A maintainer can install on a chosen sandbox repo, understand permissions, and verify one successful shadow review from a fresh setup.
2. Captured fixtures cover deduplication, partial fetches, draft transitions, fork access, blocked installs, force-pushes, API rate limits, timeouts and permission withdrawal.
3. For each published inline item, the path, side, line range and commit point to its evidence. Retries avoid duplicate effects. A stale result never presents itself as a verdict on a newer SHA.
4. Disable publishing and optional gate configuration per repository without losing evidence. Keep Mira as sole publisher until the pilot gate. Confirm a rollback during a real shadow-to-active pilot switch. [Roadmap](ROADMAP.md), [Operations plan](OPERATIONS.md)
