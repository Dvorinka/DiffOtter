# Architecture and interfaces

## Implemented architecture

The [project map](PROJECT_MAP.md) traces the current local, shadow, and Review Desk workflows to each package. One Go binary dispatches commands through `internal/cli`. Local Git captures and fetched GitHub patches converge on `engine.Run`, which emits a validated schema v1 result. The binary serves signed GitHub ingress at `POST /v1/hooks/github` with `/v1/health` and `/v1/readyz` probes (`diffotter webhook serve`), the OpenAPI 3.0.3 v1.0.0 HTTP API with readiness, auth-gated Prometheus metrics, path-only request logging, strict CSP/security headers, gzip compression, and constant-time bearer auth (`internal/api/`), an embedded React 19 Riverbed Review Desk UI (`internal/webui/`), and a 4-gate shadow-default GitHub publisher adapter (`internal/github/publish.go`).

### Current Postgres model

| Table | What exists |
| --- | --- |
| `workspaces` | ID, name and creation time. The worker looks up the name `shadow` before creating a workspace |
| `installations` | GitHub App installation ID, account login/type, selection, permissions JSONB, access state, and reconciliation timestamps |
| `repositories` | Workspace FK, unique installation/provider repo pair, name, selection, access state, and `publish_enabled` (default `FALSE`) |
| `deliveries` | Event, unique delivery ID, raw body, storage time, durable `work_state`, attempt count, claim lease, and last error |
| `snapshots` | Repository FK, PR number, PR metadata (`pr_title`, `pr_author`, `pr_url`, `base_ref`, `head_ref`), bounded same-repo `issue_context` JSONB, mode, base/head, patch digest, optional patch bytes, completeness, and snapshot reasons |
| `runs` | Snapshot FK, policy revision, policy source, usage JSONB, run state, verdict, coverage, incomplete reasons, and timestamps (`pending`, `canceled`, `superseded`, `incomplete`, `failed`, `completed`) |
| `findings` | Run FK, severity, category, message, evidence JSONB, suppression flag/reason, disposition, and optimistic-lock version |
| `finding_audits` | Immutable history of disposition changes per finding |
| `file_reviews` | Per-snapshot human reviewed state and per-file `content_digest` for cross-revision continuity |
| `review_notes` | Anchored inline reviewer notes tied to exact path, side, and line |
| `publish_intents` | Dry-run previews and reconciled publish outcomes (`external_id`, `external_url`, `reconciled`) |
| `learned_rules` | Workspace/repository opt-in suppression rules proposed from dismissed findings and applied on approval |

Embedded migrations [0001](../internal/store/migrations/0001_initial.sql) through [0010](../internal/store/migrations/0010_issue_context.sql) define these 12 base tables plus 7 B-tree indexes on hot paths and `snapshots.issue_context`. `diffotter migrate --dsn` (or `--auto-migrate` on `api serve`, `webhook serve`, and `worker`) applies them via [the migrator](../internal/store/postgres/migrate.go) and records state in `diffotter_schema_migrations`. `CompleteRun` writes state, coverage, reasons and findings in one transaction. Claims have a five-minute stale window; a reported failure on attempt three goes dead. Expired claims can be reclaimed, but updates do not yet enforce claim ownership. See [R02-04c](COMPLETION.md#r02-04c-worker-claim-ownership) and [the worker](../internal/cli/worker.go).

## Integrated deployment

```text
GitHub App -> Go ingress -> Postgres deliveries -> Go review worker -> GitHub reads
                                |                       |
CLI / Review Desk -> Go API -> snapshots, runs, findings, and notes
                                |
                 publish previews / outcomes -> gated GitHub adapter
```

The CLI, `net/http` API, webhook and worker are commands of one binary. Postgres is accessed via `database/sql` and pgx's stdlib driver. SQL migrations are embedded and applied by the binary. The transactional delivery row doubles as queue intent; no separate broker or cache is required. The embedded Review Desk is React 19, Vite, TypeScript and Tailwind v4. [OpenAPI](../api/openapi.yaml) drives generated browser types; [Compose](../docker-compose.yml) defines the first self-hosted stack.

The GitHub App grants forge access, not browser identity. The operator bearer is instance-wide. Workspace selection limits the query, but is not a membership grant and current actor labels are not verified identities. [R05-06](COMPLETION.md#r05-06-team-access-and-actor-identity) defines true team authorization. Provider access is independent and operator-configured; integration tests use loopback fakes.

## Future data invariants

The following are target invariants, not additional tables already present. The current schema is described in [Current Postgres model](#current-postgres-model).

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

Ingress, read-only processing and preview are implemented. Treat the publishing stages as conditional until the [promotion gates](COMPLETION.md#r04-02b-approved-publishing-and-rollback) pass.

1. Install the App on explicit repositories. Begin with read permissions for contents and pull requests and required metadata. Check-run writes and pull-request writes are enabled with separate product controls and exact permissions when needed. Names and permissions are documented per feature. [GitHub App best practices](https://docs.github.com/en/apps/creating-github-apps/about-creating-github-apps/best-practices-for-creating-a-github-app)
2. Receive signed delivery, limit body size, verify using the GitHub-documented signature validation and a standard library, persist idempotently and return promptly. Defer API calls to workers. Record legitimate redelivery and forbidden installation actions distinctly. [Webhook best practices](https://docs.github.com/en/webhooks/using-webhooks/best-practices-for-using-webhooks), [Signature validation](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries)
3. Handle opened, reopened, ready-for-review, synchronize, closed, and installation/repository change events. Verify current PR state with the forge, then enqueue or cancel work for the immutable commit pair. Resolve updated refs explicitly when a head changes or a branch is force-pushed.
4. Fetch patches and context within scope using short-lived, repository-scoped credentials. Read-only and shadow modes emit no product-side PR comments. Respect forks and missing contents access. Recognize paginated responses and incomplete diffs.
5. Build a review result. Keep review execution state, policy conclusion, and publication as distinct states. Retry only transient stages and respect backoff, budgets, cancellation, and provider limits.
6. Publisher rechecks current revision and authorization before a write, and supplies the intended commit to the GitHub API where supported. Put a stable marker on the posted review summary and reconcile a timed out request before retrying. Persist a check Run ID. Inline comments use validated side and line coordinates. If evidence cannot be mapped, publish it in a clearly identified summary or keep it private according to policy. [GitHub review API](https://docs.github.com/en/rest/pulls/reviews), [Review comments API](https://docs.github.com/en/rest/pulls/comments), [Check runs API](https://docs.github.com/en/rest/checks/runs)
7. Report a stale result as superseded. GitHub and DiffOtter are separate systems, so a new push may race a write after the last preflight. Tie all published content to its original commit, avoid claiming it applies to the latest head, and reconcile in the next event. Tests must cover ambiguous remote success, post-fetch head changes, and removal of repo access.
8. Keep publishing reversible per repository. Unsupported access, absent provider config, an expired snapshot, and a failed delivery receive their own UI states. Merge and approval stay human-controlled in the stable baseline.

## Review engine direction

- Build the minimal context bundle from the diff and relevant files at the specified snapshot. Start with path filters, ownership, imports, selected rules, and optionally trusted issue metadata. Add language-specific or retrieval indexes only after eval indicates a gap.
- Use deterministic checks and verified analyzer output where helpful, and bring findings into one typed schema. If a third-party scanner or sandbox is introduced, run it read-only with explicit allowlists and bounded execution. Treat repository content and model text as untrusted input.
- Enforce size, depth, time, output count and provider budget. Validate structured responses, evidence anchors and policy applicability in code. Attach file identity, line side, range, and snapshot ID to each finding.
- Block unintended external file fetches or arbitrary command execution by models and repository-controlled config. Keep analysis and publication permissions in separate capabilities. User-approved agent handoff carries typed evidence and the snapshot, with human review of any modification.
- Deduplicate findings across passes and map prior dispositions conservatively. Only labeled human feedback can propose learnings. Promotion, scope changes, opt-out, and deletion are auditable.
- The first Mira adapter spike runs a pinned review command through an isolated operator-controlled process with no forge write credentials. Parse its documented JSON through a fixture-tested adapter. Compare quality and runtime before making it the default or porting any behavior.

## Review result contract

The schema shown below is implemented as version 1 in `internal/review`.

```json
{
  "schemaVersion": 1,
  "runId": "run_example",
  "snapshot": {
    "source": "git",
    "mode": "base",
    "base": "base-commit",
    "head": "head-commit",
    "patchDigest": "sha256:example"
  },
  "state": "completed",
  "verdict": "needs_attention",
  "coverage": {
    "filesSeen": 2,
    "filesAnalyzed": 1,
    "skipped": [
      {"path": "assets/logo.png", "reason": "binary"}
    ]
  },
  "policyRevision": "policy_example",
  "findings": [{
    "id": "finding_example",
    "severity": "warning",
    "category": "correctness",
    "message": "An entry remains readable at its exact expiry time.",
    "evidence": [{"path": "internal/cache/store.go", "side": "new", "startLine": 14, "endLine": 14}]
  }],
  "publication": {"state": "not_requested"}
}
```

Stable result fields carry explicit unavailable/incomplete states. Persist timestamps and usage on the run. CLI and Markdown can hide verbose metadata through their human rendering. Machine formats preserve it. Define schema using OpenAPI and fixtures before changing live consumers. `snapshot.mode` and `snapshot.patchDigest` are additive keys within schema 1; consumers should ignore unknown keys and require a schema revision for incompatible changes.

### Implemented result contract

`internal/review` validates and encodes schema version 1. Fixtures live in `internal/review/testdata/result.example.json` (completed) and `internal/review/testdata/result.incomplete.json` (incomplete). Validation enforces:

- `schemaVersion` is 1; `runId`, snapshot `source`/`base`/`head`, and `policyRevision` are non-empty; snapshot `mode`, when present, is `working_tree`, `staged`, or `base`. Snapshot `head` may be empty only when the additive `snapshot.unborn` flag is true; `unborn: true` requires an empty `head`.
- `state` is `completed`, `incomplete`, `failed`, or `superseded`. A `completed` result has verdict `clean` or `needs_attention` and no `incompleteReasons`. Every other state requires verdict `unknown` and at least one non-empty reason, so a failure or partial run never reads as approval.
- `coverage.filesSeen` and `coverage.filesAnalyzed` are non-negative, `filesAnalyzed` never exceeds `filesSeen`, and skipped paths are unique with a non-empty reason. A `completed` result must account for every seen file: `filesAnalyzed + len(skipped) == filesSeen`. Non-completed results may leave files unaccounted but cannot over-account.
- Finding IDs are unique. Each finding has a supported severity (`info`, `warning`, `error`), category, message, and at least one evidence anchor with a path, side (`old` or `new`), 1-based `startLine`, and `endLine` not before `startLine`.
- A `completed` result with any `warning` or `error` finding must have verdict `needs_attention`; `needs_attention` requires at least one such finding.
- `publication.state` is `not_requested`, `pending`, `published`, `failed`, or `partial`, and remains independent of run state and verdict.
- The additive `suppressed` array holds findings withheld by policy: each entry has a valid `finding` (same rules as `findings`) and a non-empty `reason`. IDs are unique across `findings` and `suppressed`. Suppressed findings do not count toward the verdict rules.
- `EncodeJSON` validates before writing, emits deterministic two-space indented JSON with a trailing newline, disables HTML escaping, and normalizes `findings` and `coverage.skipped` to `[]` instead of `null`.

### Implemented local review engine

`internal/patch` parses the captured unified diff into per-file old and new paths, added new-side lines, and visible hunk line ranges. It handles CRLF lines, `\ No newline at end of file` markers, added/deleted/renamed/binary entries, Git C-style quoted paths, and the trailing tab Git adds to `---`/`+++` header paths containing spaces, without trusting headers that occur as added content.

`internal/engine` runs deterministic checks plus an optional explicit provider and always builds a validated schema version 1 result:

- Deterministic checks run 28 built-in offline analyzers registered in `engine.BuiltinAnalyzers()` across line rules (merge conflicts, core/extended secrets incl. Postgres URL credentials, TLS bypass, `dangerouslySetInnerHTML`, `0777`, debug leftovers), Go stdlib AST checks (`defer` in loop, SQL concat, `http.Client`/`ListenAndServe` without timeout, empty `if err != nil {}`, `context.Background`/`TODO`, `time.After` in loop, unchecked `rows.Err`, weak TLS `MinVersion`, `exec.Command` shell concat), GitHub Actions workflows (`unpinned-action`, `script-injection`, `write-all`), Dockerfiles, Kubernetes YAML (`privileged`/`allowPrivilegeEscalation`), SQL up-migrations, JS/TS injection sinks (incl. SQL template literals), Rust SQL `format!`, Python (`shell=True`, unsafe `yaml.load`, `pickle`, bare `except`), and HTTP CORS wildcard+credentials. They emit deterministic `local_` IDs and exact new-side line anchors. `review.RenderAgentPrompt` emits prompt-injection-safe remediation briefs (`--format prompt` / `?format=prompt`).
- Evidence anchoring is code-validated. On the new side, the path must name a non-deleted snapshot file; on the old side it must name a non-added snapshot file, using the old path for renames. The file must not be skipped or binary, and the inclusive start/end range must lie wholly inside a visible parsed hunk on that side. Range validation is against the hunks actually shown, not whole-file lengths.
- Coverage counts every snapshot file as seen, and every file not marked binary or skipped as analyzed. Binary and skipped files carry their snapshot reason. A snapshot marked incomplete skips deterministic checks and provider calls, records the capture reasons, marks all captured files skipped as `snapshot_incomplete`, and returns `incomplete` with verdict `unknown`.
- Provider input requires valid UTF-8 and is capped by `--max-patch-bytes` (default 128 KiB), enforced before any request. The only implemented provider is an explicit OpenAI-compatible chat completions client. It accepts HTTPS endpoints, or plain HTTP only on loopback hosts; rejects userinfo, query, fragment, opaque URLs, and redirects; caps responses at 2 MiB; applies a configurable timeout (default 60 seconds); and sends `DIFFOTTER_PROVIDER_API_KEY` only as a bearer header. Local review enables the provider with `--model`. The Postgres worker additionally accepts `DIFFOTTER_PROVIDER_MODEL`.
- A provider response is a single non-streaming chat completion whose message content is one JSON object containing a `findings` array. The system prompt treats patch content as untrusted repository data. Provider findings are validated in code: unsupported severities or missing category/message fail the run; findings without resolvable evidence are dropped, and the run becomes `incomplete` with the dropped count and paths; accepted findings over the per-run `--max-findings` budget (default 50) are ignored, making the run `incomplete`; duplicates are removed. Accepted provider findings get deterministic `provider_` IDs and are merged with deterministic findings. Provider findings do not change coverage.
- Transport, HTTP status, timeout, malformed response, and structural finding errors produce `failed` with verdict `unknown` and a bounded reason that never echoes the response body. Completed runs with only `info` findings are `clean`; any `warning` or `error` makes the result `needs_attention`. The built-in policy revision is `local-review-v1`; with a policy file it becomes `local-review-v1+policy_<16 hex>`, hashing the validated policy content. Run IDs are derived deterministically from policy revision, snapshot identity, and provider identity, excluding credentials.
- `internal/policy` loads and validates `.diffotter.json` (or an explicit `--config` path): `schemaVersion: 1`, optional `failOn`, and ordered `suppressions` with required `category` and `reason` plus an optional repository-relative `path.Match` pattern. Unknown keys are rejected so execution settings and secrets stay operator-owned. After deterministic and provider findings are merged and sorted, the engine moves findings matched by the first applicable suppression into `suppressed` with that reason, before the verdict and threshold are computed. `diffotter config validate` reports validity, source path, effective policy revision, effective `failOn` with its source, suppressions, and every validation problem.
- `internal/cli` renders a completed or non-completed result as SARIF 2.1.0 for CI: one rule per category, one result per finding with its validated anchors as physical locations (relative percent-encoded URI, line region, and a `diffotterSide` property), a stable `diffotterFinding/v1` partial fingerprint, and an unsuccessful invocation with tool notifications for any non-completed state. Suppressed findings are emitted with SARIF `suppressions` carrying the policy reason.
- `diffotter doctor` reports local Git, worktree, policy, and provider configuration as checks (`git`, `worktree`, `policy`, `provider`), never prints the provider API key, and stays offline by default. `--online` adds a dial-only reachability check (TLS handshake for HTTPS, plain TCP otherwise, 5 second timeout) that sends no HTTP request or credentials. Invalid policy fails the `policy` check with every validation problem; exit 0 means no failed check, 1 means a failed check, 2 means invalid input.
- `diffotter eval` runs a strict JSON manifest (schema version 1, capped at 1 MiB, unknown keys rejected) of pinned local Git cases. Each case captures a real snapshot in `working-tree`, `staged`, or `base` scope, applies an explicit `--config` policy or discovers `.diffotter.json` at the case repository root, and runs the deterministic engine offline. Expected findings match one-to-one on severity, category, optional exact message, and one anchor (`side` defaults to `new`, `endLine` to `startLine`). Cases report `pass`, `fail`, or `error` with explicit state, verdict, missing, and unexpected differences; text and JSON reports keep partial failures visible. Exit 0 all passed, 1 any failed or errored case, 2 invalid input, manifest, or policy. Provider comparison and human adjudication remain process work, not part of the command.

### Implemented GitHub ingress primitive

`internal/github` provides the standard-library webhook ingress checks without any GitHub API calls. `VerifySignature` validates `X-Hub-Signature-256` (`sha256=<hex>`) against the raw body with constant-time HMAC-SHA256 comparison; errors never echo the secret or body. `ReadDelivery` requires a non-empty secret, a valid `X-GitHub-Event` (up to 64 token characters), a valid `X-GitHub-Delivery` (up to 128 token characters), and a `sha256=` signature. It accepts `application/json` with optional parameters or a missing `Content-Type`, rejects other content types, caps the body at 10 MiB by default, verifies the signature over the raw bytes, and requires the payload to be a JSON object with no trailing data.

`Handler` adapts `ReadDelivery` to `net/http` with a `DeliveryStore` interface whose `Record(ctx, delivery)` must persist the delivery and enqueue its processing intent idempotently by delivery ID. It answers `POST` only: `202` with `{"status":"accepted","deliveryId":...}` after a new delivery is recorded, `200` with `status: "duplicate"` for a redelivery, `401` for missing or invalid signatures, `400` for invalid headers, content type, or payload, `413` for oversized bodies, `503` when the store fails (never acknowledged as success), and `500` for missing configuration. Responses are JSON with `Cache-Control: no-store` and never echo the secret, payload, or store error.

`FileStore` implements `DeliveryStore` without external dependencies: one JSON file per delivery, named by the SHA-256 of the delivery ID and written with private permissions. `Record` validates the delivery shape, writes and fsyncs a temporary file, links it into place so concurrent or repeated records produce one accepted delivery, and fsyncs the directory before returning. Existing files make later records return `duplicate=true`, including after a restart. A delivery file represents both the stored delivery and its processing intent. File-mode worker reads it for classification. `List` returns stored deliveries sorted by delivery ID, ignores leftover temporary files, and fails explicitly on malformed, misplaced, or unexpected entries rather than silently skipping work.

`diffotter webhook serve` selects the file store or Postgres. The Postgres adapter records receipt once through `RecordDelivery`. Worker egress is separate from the listener. File mode classifies only. Postgres mode creates or reuses the repository, snapshot and run, can fetch bounded patches with configured GitHub access, and persists results from the deterministic engine and optional provider. A newer stored snapshot supersedes older pending runs for the same PR, and uninstall/suspend handling cancels pending runs for the repositories in the event. [CLI worker contract](CLI.md#webhook-worker) · [GitHub limitations](GITHUB.md#current-shadow-implementation)

`ParsePullRequestEvent`, `ParseIssueCommentEvent`, and `ParseInstallationEvent` normalize verified payloads into bounded structs while ignoring unrelated fields, since events are triggers to fetch authoritative state. Pull request parsing requires an action token, installation ID, repository ID and `owner/name`, PR number, `open`/`closed` state, and base/head refs and lowercase 40- or 64-character hex SHAs. `ShouldAutoReview` accepts only `opened`, `reopened`, `ready_for_review`, or `synchronize` for open, non-draft PRs; `issue_comment` dispatches authorized non-bot `/diffotter review|rerun` and `@diffotter review|rerun` commands on open PRs; `ShouldCancelWork` marks `deleted` or `suspend` installation events. Installation parsing validates `repository_selection` (`all` or `selected`), repository entries, unique repository IDs, and a 5000-repository cap. Invalid payloads return `ErrInvalidEventPayload` without echoing the body. The GitHub client, continuous `worker --watch`, OpenAPI v1.0.0 API, and embedded Riverbed Review Desk UI are implemented.

### Mira adapter translation and evidence loss

The Mira adapter is implemented in `internal/mira`. It is a translation boundary, not a publisher. It runs a pinned review command through an isolated operator-controlled process with no forge write credentials and maps its JSON into schema version 1 through fixture-tested rules. Adapter runs emit `publication.state: "not_requested"`; only a separately authorized publisher changes it. A non-completed mapping always carries `verdict: "unknown"` and an `incompleteReasons` entry.

- Severity and category mappings are pinned in adapter fixtures. Unrecognized severities or malformed provider fields fail translation as an error returned from `Review` rather than guessing a severity.
- An evidence anchor is accepted only when its path resolves in the captured snapshot, its side is known, and its line range lies within a visible changed hunk on that side. Anchors are validated against the captured snapshot and patch, not trusted from the provider. Snapshot identity comes from DiffOtter's capture, never from provider output.
- Files the provider reports as unreviewed or excluded surface as `provider_skipped: <path> (<reason>)` incomplete reasons. The adapter cannot merge provider coverage into snapshot coverage; the engine computes coverage from the snapshot.
- Findings without resolvable evidence cannot become schema 1 findings, because every finding requires at least one exact anchor. The adapter does not drop them silently. Translation errors (unrecognized severity, missing category/message, unrecognized side, `start_line < 1`) are returned from `Review`; the engine maps them to `state: "failed"`.
- Provider-specific IDs and confidence values are adapter metadata; they do not replace DiffOtter's ID or severity in schema 1.

The local `diffotter review --mira` command and `diffotter worker --mira` flag wire the adapter into the CLI and Postgres worker. `--mira` is mutually exclusive with `--model`.

## API and CLI contracts

| Interface | Contract |
| --- | --- |
| `POST /v1/hooks/github` (implemented) | HMAC-verified GitHub ingress and bounded durable receipt. Worker processing is separate |
| `GET /v1/repos/{owner}/{repo}/pulls` | Paginated PR revisions for a repository |
| `GET /v1/snapshots/{snapshotId}` | Snapshot identity; `/diff` returns the stored patch and per-file information |
| `POST /v1/snapshots/{snapshotId}/runs` | Rerun the specified snapshot under current eligible policy |
| `GET /v1/runs/{runId}` | Stored run state, verdict, coverage and usage |
| `POST /v1/runs/{runId}/publish-preview` and `/publish` | Preview records a dry-run intent. Live publish checks opt-ins, matching head, and GitHub write scope. Durable publication ownership and per-user roles are open |
| `PATCH /v1/findings/{findingId}` | Human disposition with version precondition and audit record |
| `diffotter review` | Select `--staged`, `--working-tree`, `--base <ref>`, or `--pr <owner/repo#number>`. Show snapshot, review status, results, policy and provider access |
| `diffotter review --format json --fail-on warning` | stdout preserves parsable schema, diagnostics go to stderr. Codes 0 complete below threshold, 1 threshold reached, 2 invalid input/config, 3 incomplete or failed review. Existing `diff` exit behavior remains independent |
| `diffotter status`, `doctor`, `config validate` | Explain provider reachability, selected repo scopes, effective config sources and missing prerequisites |

Use an explicit configuration hierarchy for eligible review keys: operator guardrails, workspace policy, repository policy and path override, then command options that the guardrails permit. Display the effective source for each changed value. Execution settings and secret references remain operator-owned. Backward incompatibilities require a schema revision or deprecation window.
