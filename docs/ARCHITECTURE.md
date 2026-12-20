# Architecture and interfaces

## First implementation boundary

Build a Go CLI and shared review model around standard Git patches. The first milestone produces validated snapshots and portable results before introducing a persistent service. Specify staged, working-tree, and branch modes, including what happens if a file changes during capture. Future UI and GitHub integrations consume the same model. See [CLI specification](CLI.md) and [GitHub integration spec](GITHUB.md).

## Proposed integrated deployment

```text
GitHub App -> Go ingress -> Postgres deliveries and jobs -> Go review worker
                                |                              |
CLI / review desk -> Gin API -> snapshots, findings, notes <- provider or engine adapter
                                |
                 publish outbox -> GitHub adapter
```

Ship a Go/Gin modular monolith with the worker runnable as a separate process of the same binary. Use PostgreSQL, goose migrations, and sqlc or explicit pgx where justified. Begin with a Postgres transactional queue and locked job claims. Add DragonflyDB for ephemeral caching only after measuring a need. React 19, Vite, strict TypeScript, Tailwind v4, and shadcn components where they fit. Docker Compose with persistent volumes is the first supported self-host deployment. OpenAPI drives the TS client and public API docs. Ship the CLI from the same repo, depend on the shared Go review contract.

The GitHub App installation grants repository integration. Browser login is a separate identity and session boundary. Use short-lived Go-native cookie sessions for the single binary, then assess an auth edge if required. Repository ACL checks use the user and installation/repo identity, never just display names. Model provider configuration comes from the operator. Test runs can use a provider stub solely in integration fixtures.

## Persistent data model

| Record | Identity and invariant |
| --- | --- |
| Workspace and membership | Workspace UUID plus provider user ID and role. Account identity stays scoped to the workspace |
| Installation and repository | Forge origin, installation ID and immutable provider repository ID. Repositories cannot be reattached by name alone |
| Delivery | Forge installation plus delivery ID. Dedupe same delivery and track handler outcome. Retention for payload content is shorter than diagnostics |
| Snapshot | Repository ID, ephemeral worktree or PR identity, base and head commits, patch digest and completeness. Content and processing scope are immutable |
| Run | Snapshot, effective policy revision, engine/provider versions, mode, state, usage and skip reasons. Explicit re-run is a new attempt attached to the same snapshot |
| Finding | Stable run-local identifier, severity, type, evidence anchors, disposition and optional comparator lineage. Cross-run matching records confidence and never silently replaces evidence |
| File review and note | User, repository, snapshot, path identity and revision. Immutable anchor plus optional resolution mapping after a new revision |
| Publish intent and outcome | Snapshot and destination, durable deterministic intent identifier, actor, lifecycle, external references, and a reconciliation status |
| Policy and audit event | Versioned effective rules with source references. User/platform actions logged with bounded redaction and actor identity |

## GitHub end-to-end sequence

1. Install the App on explicit repositories. Begin with read permissions for contents and pull requests and required metadata. Check-run writes and pull-request writes are enabled with separate product controls and exact permissions when needed. Names and permissions are documented per feature. [GitHub App best practices](https://docs.github.com/en/apps/creating-github-apps/about-creating-github-apps/best-practices-for-creating-a-github-app)
2. Receive signed delivery, limit body size, verify using the GitHub-documented signature validation and a standard library, persist idempotently and return promptly. Defer API calls to workers. Record legitimate redelivery and forbidden installation actions distinctly. [Webhook best practices](https://docs.github.com/en/webhooks/using-webhooks/best-practices-for-using-webhooks), [Signature validation](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries)
3. Handle opened, reopened, ready-for-review, synchronize, closed, and installation/repository change events. Verify current PR state with the forge, then enqueue or cancel work for the immutable commit pair. Resolve updated refs explicitly when a head changes or a branch is force-pushed.
4. Fetch patches and context within scope using short-lived, repository-scoped credentials. Read-only and shadow modes emit no product-side PR comments. Respect forks and missing contents access. Recognize paginated responses and incomplete diffs.
5. Build a review result. Keep review execution state, policy conclusion, and publication as distinct states. Retry only transient stages and respect backoff, budgets, cancellation, and provider limits.
6. Publisher rechecks current revision and authorization before a write, and supplies the intended commit to the GitHub API where supported. Put a stable marker on the posted review summary and reconcile a timed out request before retrying. Persist a check Run ID. Inline comments use validated side and line coordinates. If evidence cannot be mapped, publish it in a clearly identified summary or keep it private according to policy. [GitHub review API](https://docs.github.com/en/rest/pulls/reviews), [Review comments API](https://docs.github.com/en/rest/pulls/comments), [Check runs API](https://docs.github.com/en/rest/checks/runs)
7. Report a stale result as superseded. GitHub and DiffOtter are separate systems, so a new push may race a write after the last preflight. Tie all published content to its original commit, avoid claiming it applies to the latest head, and reconcile in the next event. Tests must cover ambiguous remote success, post-fetch head changes, and removal of repo access.
8. Keep publishing reversible per repository. Unsupported access, absent provider config, an expired snapshot, and a failed delivery receive their own UI states. Merge and approval stay human-controlled in the stable baseline.

## Review engine and evidence

- Build the minimal context bundle from the diff and relevant files at the specified snapshot. Start with path filters, ownership, imports, selected rules, and optionally trusted issue metadata. Add language-specific or retrieval indexes only after eval indicates a gap.
- Use deterministic checks and verified analyzer output where helpful, and bring findings into one typed schema. If a third-party scanner or sandbox is introduced, run it read-only with explicit allowlists and bounded execution. Treat repository content and model text as untrusted input.
- Enforce size, depth, time, output count and provider budget. Validate structured responses, evidence anchors and policy applicability in code. Attach file identity, line side, range, and snapshot ID to each finding.
- Block unintended external file fetches or arbitrary command execution by models and repository-controlled config. Keep analysis and publication permissions in separate capabilities. User-approved agent handoff carries typed evidence and the snapshot, with human review of any modification.
- Deduplicate findings across passes and map prior dispositions conservatively. Only labeled human feedback can propose learnings. Promotion, scope changes, opt-out, and deletion are auditable.
- The first Mira adapter spike runs a pinned review command through an isolated operator-controlled process with no forge write credentials. Parse its documented JSON through a fixture-tested adapter. Compare quality and runtime before making it the default or porting any behavior.

## Proposed review result

```json
{
  "schemaVersion": 1,
  "runId": "run_example",
  "snapshot": {"source": "git", "base": "base-commit", "head": "head-commit"},
  "state": "completed",
  "verdict": "needs_attention",
  "coverage": {"filesSeen": 6, "filesAnalyzed": 6, "skipped": []},
  "policyRevision": "policy_example",
  "findings": [{
    "id": "finding_example",
    "severity": "warning",
    "category": "correctness",
    "message": "An entry remains readable at its exact expiry time.",
    "evidence": [{"path":"internal/cache/store.go","side":"new","startLine":14,"endLine":14}]
  }],
  "publication": {"state":"not_requested"}
}
```

Stable result fields carry explicit unavailable/incomplete states. Persist timestamps and usage on the run. CLI and Markdown can hide verbose metadata through their human rendering. Machine formats preserve it. Define schema using OpenAPI and fixtures before changing live consumers.

## Planned API and CLI

| Interface | Contract |
| --- | --- |
| `POST /v1/hooks/github` | HMAC-verified GitHub ingress, bounded body, asynchronous processing |
| `GET /v1/repos/{repo}/pulls` | Paginated authorized queue with explicit filter and freshness |
| `GET /v1/snapshots/{snapshot}` | Immutable scope and coverage metadata, file and diff access via paginated subresources |
| `POST /v1/runs` | Idempotent request for a snapshot under policy, returns accepted run and background state |
| `GET /v1/runs/{run}` | Authoritative run state and references to results and publication |
| `POST /v1/runs/{run}/publish` | Explicit confirmed action, current-head and role checks, outbox dedupe |
| `PATCH /v1/findings/{finding}` | Human disposition with version precondition and audit record |
| `diffotter review` | Select `--staged`, `--working-tree`, `--base <ref>`, or `--pr <url>`. Show snapshot, review status, results, policy and actual provider access |
| `diffotter review --format json --fail-on warning` | stdout preserves parsable schema, diagnostics go to stderr. Codes 0 complete below threshold, 1 threshold reached, 2 invalid input/config, 3 incomplete or failed review. Existing `diff` exit behavior remains independent |
| `diffotter status`, `doctor`, `config validate` | Explain provider reachability, selected repo scopes, effective config sources and missing prerequisites |

Use an explicit configuration hierarchy for eligible review keys: operator guardrails, workspace policy, repository policy and path override, then command options that the guardrails permit. Display the effective source for each changed value. Execution settings and secret references remain operator-owned. Backward incompatibilities require a schema revision or deprecation window.
