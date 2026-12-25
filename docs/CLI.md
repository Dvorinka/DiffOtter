# CLI specification

Local Git review and shadow inspection use the same binary. Use `diffotter help` to enumerate commands and the examples below for their contracts. [Build and setup](OPERATIONS.md) · [Project map](PROJECT_MAP.md)

## Commands and scopes

| Command | Behavior |
| --- | --- |
| `diffotter diff` | Write a unified diff of unstaged tracked changes to stdout. Return success with empty stdout when there are no changes |
| `diffotter diff --staged` | Read the index against HEAD, including staged new files. Handle the unborn branch explicitly |
| `diffotter diff --base main` | Compare committed HEAD to its merge base with the validated local ref. State what is included and how to fetch a missing base ref |
| `diffotter review --working-tree` | Review tracked unstaged changes. A change detected during capture makes the snapshot incomplete |
| `diffotter review --staged` | Read the index consistently and use the indexed version of changed files for evidence |
| `diffotter review --base main` | Read committed source at HEAD and use the same merge-base semantics as `diff` |
| `diffotter review --pr <url\|owner/repo#n>` | Submit or fetch a PR review through a configured DiffOtter API (`--api-url`, `--workspace`, `--rerun`, `--format text\|json\|markdown\|sarif\|prompt`, `--fail-on`, `-q`/`--quiet`). Publishing remains a separate authorized operation |
| `diffotter status <run-id> (--dsn <dsn> \| --api-url <url>)` | Inspect one run's state, verdict, policy source, usage, coverage, and findings from Postgres or a running API (`--format text\|json`) |
| `diffotter handoff export --run <run-id> --dsn <dsn> [--output <path>] [--format json]` | Bundle only accepted findings, exact base/head SHAs, repository identity, snapshot/run/policy identity, evidence anchors, and the remediation brief into a deterministic checksummed JSON file for a human-supervised coding agent. Refuses non-completed runs, incomplete snapshots, missing exact head, and runs with no accepted findings |
| `diffotter handoff verify <file> [--head <sha> \| --repo <path> \| --dsn <dsn>] [--format text\|json]` | Validate a handoff bundle's format and SHA-256 integrity digest, then refuse it when the head has moved, the bundle is stale, tampered, malformed, or names a different repository. Current-head precedence: `--head`, then `--repo` (local git HEAD), then `--dsn` (latest complete stored snapshot). Fails closed when no current head source exists. DiffOtter never runs an agent or applies a patch |
| `diffotter impact --base <ref> [--head <ref>] [--repo <path>] [--format text\|json]` | Report deterministic, read-only change impact between two local Git refs: changed Go packages with status and their direct/transitive dependents from `go list`, changed OpenAPI operations, changed migrations with sequence gap/duplicate checks, and every other changed file explicitly grouped as not analysed. The worktree and index are never modified |
| `diffotter release-notes --from <tag> --to <tag> [--repo <path>] [--dsn <dsn>] [--format text\|markdown\|json]` | Write deterministic release notes for a tag range: commits grouped by conventional-commit category (no author identities or per-developer ranking), migrations linked to the commits that touched them, and, with `--dsn`, open findings whose snapshot head commit is in range |
| `diffotter migrate --dsn <dsn>` | Apply embedded Postgres migrations (`0001..0019`) using the `diffotter_schema_migrations` ledger, auto-baselining pre-migrated raw-SQL schemas. Idempotent |
| `diffotter audit list --dsn <dsn> [--workspace <id\|name>] [--principal <id\|name>] [--action <action>] [--outcome allow\|deny\|success\|failure] [--target-type <type>] [--target-id <id>] [--from <rfc3339\|date>] [--to <rfc3339\|date>] [--before <cursor>] [--limit <n>] [--format text\|json]` | List append-only audit events newest first for the instance operator. Default limit 100, maximum 5000; JSON output includes `nextBefore` and `truncated` when more history exists |
| `diffotter audit export --dsn <dsn> [same filters] [--limit <n>] [--output <path>]` | Export audit events as JSON (default limit 5000, maximum 5000) with explicit truncation metadata; paginate with `--before` for older history. Records an `export.audit` event. Exit 0 exported, 1 store failure, 2 invalid input; DSN errors are redacted |
| `diffotter retention prune --dsn <dsn> [--older-than 30d] [--apply] [--format text\|json]` | Report or prune old terminal deliveries and superseded/canceled patch bytes while preserving metadata, findings, and audit history. Dry-run by default. Cutoff precedence: an explicit `--older-than` (any positive duration) overrides every workspace retention setting with one global window; when omitted, each workspace's `retention_days` applies to its snapshots with the 30-day global default as fallback, and instance-scoped deliveries always use the global window. The report states `retentionMode` (`explicit` or `per-workspace`) |
| `diffotter retention set --dsn <dsn> --workspace <id\|name> --days <n\|off> [--format text\|json]` | Set (1..3650 days) or clear (`off`) a workspace's retention window; recorded in the audit log as `settings.workspace.retention`. Unknown workspaces and out-of-range days exit 2 |
| `diffotter retention show --dsn <dsn> --workspace <id\|name> [--format text\|json]` | Show a workspace's retention setting, effective days, and source (`workspace` or `global-default`) |
| `diffotter retention export --repo owner/repo --dsn <dsn>` | Emit a scoped JSON audit bundle for one repository (snapshots metadata, runs, findings, notes, file reviews, publish intents, learned rules; no secrets or raw patch/webhook payloads) |
| `diffotter retention delete-repo --repo owner/repo --confirm owner/repo --dsn <dsn>` | Delete stored snapshots (cascading runs, findings, notes, reviews, intents) and repo-scoped learned rules for one repository while keeping the repository row |
| `diffotter completion (bash\|zsh\|fish)` | Print shell completion script to stdout |
| `diffotter api serve (--dsn <dsn> \| --demo \| --local) [--auto-migrate] [--log-format text\|json\|off]` | Serve the API and embedded Review Desk with readiness, protected metrics when configured, and graceful shutdown. The operator token has full access; opt-in `DIFFOTTER_TEAM_MODE=true` (requires Postgres + operator token) resolves named `dot_` principal tokens to scoped read/review/operate memberships and exposes `GET /v1/me` |
| `diffotter principal create <name> --dsn <dsn>` | Create a named team principal and print its opaque `dot_` token once; only the SHA-256 digest is stored |
| `diffotter principal grant <name\|id> --workspace <id\|name> --capability read\|review\|operate [--repo owner/repo] --dsn <dsn>` | Grant a workspace-wide or repository-scoped capability; `operate` includes `review`, which includes `read` |
| `diffotter principal list [--format text\|json] --dsn <dsn>` | List principals with active/revoked state and their memberships |
| `diffotter principal revoke <name\|id> --dsn <dsn>` | Revoke a principal immediately; with `--workspace --capability [--repo]` remove matching memberships instead |
| `diffotter ui [--demo \| --local \| --dsn <dsn>]` | Convenience alias for `api serve` defaulting to `--local` capture of the current Git checkout. In `--local` mode the Review Desk shows an "Open in editor" action per file (VS Code, JetBrains or a custom URL template chosen in display preferences), built from the checkout root that `GET /v1/meta` reports as `localRoot` only to loopback callers; demo and Postgres modes never expose it |
| `diffotter pilot (pair \| compare \| annotate)` | Group, compare, and annotate JSONL evaluation ledgers produced by `diffotter eval --ledger` |
| `diffotter doctor [--dsn <dsn>] [--online] [--offline]` | Identify missing Git/provider configuration and connectivity issues, with opt-in online checks, an `--offline` egress audit that fails when any outbound connection is configured, redacted diagnostics, and Postgres migration/queue health when `--dsn` is provided |
| `diffotter setup [--dsn <dsn>] [--github-installation-id <id>] [--interactive] [--write-config] [--config <path>] [--format text\|json]` | Configure or verify a self-hosted instance end to end. With `--interactive` it prompts for the provider + fallback chain, GitHub App credentials, DSN and publishing and writes them to `.diffotter.config.json` (mode 0600) with `--write-config`; `--config` or `DIFFOTTER_CONFIG` selects the path. Without `--interactive` it verifies the resolved config: provider + fallback wiring, GitHub App JWT and installation token exchange (live), database migrations, publishing posture. The GitHub API base URL accepts GitHub Enterprise Server URLs with a path such as `https://ghes.example.com/api/v3` (HTTPS required except on loopback; link-local and cloud-metadata addresses are rejected). Secrets never printed. Exit 0 no failures, 1 a check failed, 2 invalid input |
| `diffotter eval --manifest <path>` | Run an offline evaluation manifest of pinned local Git cases and report matched, missed, unexpected, and errored cases |
| `diffotter webhook serve [--auto-migrate]` | Run webhook ingress on `POST /v1/hooks/github` (HMAC-SHA256), `/v1/hooks/gitlab` (`X-Gitlab-Token`), `/v1/hooks/forgejo` (HMAC-SHA256), `/v1/hooks/bitbucket` (HMAC-SHA256) and `/v1/hooks/azuredevops` (Basic auth and/or HMAC-SHA256), verifying credentials and recording deliveries durably before acknowledgement. Configure the matching `DIFFOTTER_*_WEBHOOK_SECRET`; no forge API calls or writes |
| `diffotter worker (--store <dir> \| --dsn <dsn>) [--watch] [--poll-interval <d>] [--auto-migrate]` | Classify stored deliveries (`pull_request`, `issue_comment`, `installation`, `installation_repositories`, `repository`). Postgres mode persists reviews and repo lifecycle state, dispatches authorized reruns, and supports continuous polling. No GitHub writes by default; keep opt-in auto-publish disabled until the [publication gates](COMPLETION.md#r04-02b-approved-publishing-and-rollback) pass |
| `diffotter snapshots --dsn <dsn>` | List snapshots stored by `worker --dsn` with completeness, incomplete reasons, latest run state, and latest-vs-historical marking per pull request. Read-only |
| `diffotter usage --dsn <dsn> [--workspace <id\|name>] [--from <rfc3339\|date>] [--to <rfc3339\|date>] [--format json\|csv]` | Export recorded run usage and cost summed by repository, provider and UTC day over an inclusive window, as deterministic JSON or formula-neutralised CSV. Read-only |
| `diffotter installations --dsn <dsn>` | List GitHub App installations registered in the shadow workspace with repositories, selection, delivery event counts, last event, and snapshot/run counts. Read-only |
| `diffotter deliveries retry <delivery-id> --dsn <dsn>` | Move one `dead` delivery back to `pending` with attempts reset; refuse any other delivery state. Accepts `--config <path>` as a DSN fallback |
| `diffotter init [--output <path>] [--preset standard\|strict] [--profile quiet\|chill\|assertive] [--fail-on <sev>] [--min-severity <sev>] [--force]` | Create and validate a starter v1 `.diffotter.json` policy file (`standard` sets `failOn: warning`, `strict` sets `failOn: info`; `--profile` writes profile defaults unless an explicit preset/fail-on/min-severity overrides them). Refuses overwrite without `--force` |
| `diffotter config validate` | Validate policy, report effective precedence with sources, and explain unrecognized or disallowed keys. Implemented for `.diffotter.json` or `--config <path>` with text and JSON reports |
| `diffotter config suggest [--repo <path>] [--format text\|json] [--apply --confirm\|--yes]` | Preview deterministic policy suggestions from read-only repository inspection (profile heuristic, path instructions, docstrings opt-in, guideline detections with refusals). Nothing is written unless `--apply` is combined with `--confirm`/`--yes`; without confirmation the command exits 2. Apply validates the merged policy and writes `.diffotter.json` atomically; existing explicit settings always win, and a policy that already matches is a refused no-op. `--repo` defaults to the containing Git work tree |
| `diffotter config explain [--repo <path>] [--format text\|json]` | Show policy layer precedence (built-in defaults, then repository `.diffotter.json`) and the effective profile/failOn/minSeverity with per-setting sources and effective suppressions with provenance. Exits 2 when the repository policy is invalid |
| `diffotter version` | Report the binary version and supported result schema versions |
| `diffotter verify suggest [--repo <path>] [--format text\|json] [--output <path>] [--snapshot <id> [--dsn <dsn>]]` | Inspect the local repository layout deterministically (bounded reads, no network, no execution) and emit suggested scenario scaffolds with explicit command allowlist entries and reasons (Justfile recipes, Make targets, go.mod, package.json scripts, pytest/cargo, existing QA scripts). Never executes anything; never writes unless `--output` is passed. With `--snapshot`, derives hints from stored snapshot changed files |
| `diffotter verify run --scenario <id> --config <path> [--repo <path>] [--format text\|json] [--output <path>] [--allow-network] [--expect-head <sha>] [--base <ref>] [--snapshot <id> [--dsn <dsn>]]` | Execute ONLY the named configured scenario from an explicit strict-JSON config (schemaVersion 1, <=64 KiB, unknown keys rejected, never auto-loaded from repository policy). Argv is passed directly to exec (no shell); executable must be in `allowedExecutables`. Bounded timeout (default 60s, max 300s), per-stream output caps (default 64 KiB, max 1 MiB) with truncated flags, secret redaction, and deterministic evidence tied to exact base/head SHAs. HEAD is re-checked after the run; a moved HEAD marks evidence stale and never passes. `network: true` requires `--allow-network`. Exit 0 pass, 1 fail/timeout/stale/error, 2 invalid input/config |

Setup writes a single operator config file (`.diffotter.config.json`, mode 0600, gitignored) that both the CLI and the web Review Desk use; no environment variables are required. The Review Desk exposes the same form at `#/setup` (Setup in the sidebar or More menu), where saving and re-verifying provider, GitHub App, database and publishing happens in one place. `diffotter api serve` and `diffotter setup` share that file, and neither prints secrets.

Require mutually exclusive selectors. Default `review` to the unstaged tracked scope and print it in interactive output. Document limitations for submodules, binaries, untracked files, shallow clones, renames, initial commits, sparse working trees, and detached HEAD. Start with tracked files and explicit staged additions. Add untracked files only by explicit inclusion. Resolve and print the effective scope for every run. Take commits and paths as arguments to Git, with no shell interpolation.

## Local implementation

`diffotter review` also supports `--mira` (`--mira-command`, `--mira-timeout`) to run the read-only local Mira adapter (mutually exclusive with `--model`), stripping GitHub/forge credentials from the child environment.

- `diff` captures unstaged tracked changes; `--staged` captures the index against HEAD, including staged new files on an unborn branch; `--base <ref>` captures committed HEAD against its merge base with the locally resolved ref. `--staged` and `--base` are mutually exclusive. Path filters follow `--` and are passed to Git as pathspec arguments without a shell.
- The snapshot model records source, mode, repository root, base and head commits, a SHA-256 patch digest, completeness, incomplete reasons, and per-file status and line counts. Working tree and staged snapshots on an unborn branch use the empty tree `4b825dc642cb6eb9a060e54bf8d69288fbee4904` as base and leave head empty.
- Patch output uses fixed Git flags (`--no-color --no-ext-diff --no-textconv --no-relative --full-index --unified=3 --submodule=short --ignore-submodules=none --find-renames --diff-algorithm=myers`) so user diff configuration does not change bytes. Captures run with `--no-optional-locks` and `GIT_OPTIONAL_LOCKS=0`. The index and working tree are never modified.
- `diff` buffers the patch, re-reads it after collecting file metadata, then re-resolves HEAD and, for `--base`, the base ref and merge base. Any change marks the snapshot incomplete; `diff` prints the reasons to stderr, emits nothing on stdout, and exits 1.
- Exit codes for `diff`: 0 success (empty stdout and stderr when clean), 2 invalid input or environment (bad flags, conflicting selectors, empty or missing base ref, unborn HEAD with `--base`, unrelated histories, not a Git work tree), 1 Git failure or incomplete capture. Missing base refs report a `git fetch` example on stderr. `--base` covers commits up to HEAD only; uncommitted changes are excluded.
- `version` prints the binary version and supported result schema version. `--format json` emits `{"version":"...","resultSchemaVersions":[1]}`. Set the version at build time with `-ldflags "-X github.com/Dvorinka/DiffOtter/internal/cli.Version=<version>"`.
- Help is available through `diffotter help`, `diffotter help diff`, `diffotter help review`, and each command's `--help`. Unknown commands, flags, and extra `version` arguments exit 2.

### Local review

`diffotter review [--working-tree | --staged | --base <ref>] [options] [-- <path>...]` captures the same coherent, read-only snapshot as `diff` and writes one schema version 1 result to stdout. With no selector it reviews tracked unstaged changes and reports `working_tree` in the result.

- The three selectors are mutually exclusive. `--working-tree` selects the default scope explicitly and rejects `=false`; `--base` requires a non-empty local ref and uses merge-base semantics; missing refs fail with exit 2 and a fetch hint. Path filters follow `--` and are passed to Git without a shell. Untracked files are excluded unless staged.
- The local engine always runs deterministic checks over added lines in the parsed patch (28 built-in analyzers registered in `engine.BuiltinAnalyzers()` across line regex, Go stdlib AST, GitHub Actions workflows, Dockerfiles, Kubernetes YAML, SQL up migrations, JS/TS injection sinks, Rust SQL `format!`, Python security/bare-except, and HTTP CORS wildcard+credentials). Findings use deterministic `local_` IDs and evidence on the new side anchored strictly to exact added lines visible in parsed hunks. Provider token usage (`prompt_tokens`, `completion_tokens`, `total_tokens`) is captured into `result.Usage` and persisted when reported; omitted usage stays explicitly unknown (`usageKnown: false`).
- Coverage counts every snapshot file as seen and as analyzed unless the snapshot marks it binary or skipped. Binary or skipped files appear in `coverage.skipped` with their snapshot reason. An incomplete capture skips all checks and provider calls, marks every captured file skipped with reason `snapshot_incomplete`, sets `state: incomplete` and `verdict: unknown`, and records the capture reasons.
- A completed run with no `warning` or `error` findings has verdict `clean`; an `info` finding alone stays `clean`. Any `warning` or `error` finding yields verdict `needs_attention`. Non-completed results always have verdict `unknown` and non-empty `incompleteReasons`.
- Run IDs are deterministic `run_` plus 16 hex characters derived from the policy revision, per-run provider budgets (`--max-patch-bytes`, `--max-findings`), snapshot identity (source, mode, base, head, unborn flag, patch digest), and provider identity. The provider identity hashes the provider type, model name, and endpoint, never the API key. Identical inputs and budgets produce the same run ID.
- Findings are deduplicated and sorted by severity (`error`, `warning`, `info`), then first evidence path, side, start line, end line, and finding ID. The built-in policy revision is `local-review-v1`; with a policy file it becomes `local-review-v1+policy_<16 hex>` derived from the policy content.

### Review provider and output

By default review is offline and silent on stderr. An explicit OpenAI-compatible provider is enabled only when `--model <name>` is non-empty:

| Option or variable | Behavior |
| --- | --- |
| `--model <name>` | Opt in to a local review provider request with this model name. `--model=` is invalid |
| `--mira` | Run the local Mira review adapter instead of an OpenAI-compatible provider. Mutually exclusive with `--model`. `--mira` requires `--dsn` in worker mode |
| `--mira-command <cmd>` | Mira review command (default: `mira review`) |
| `--mira-timeout <duration>` | Mira command timeout, default `60s`. Must be positive |
| `--provider-url <url>` | Full chat completions endpoint. Falls back to `DIFFOTTER_PROVIDER_URL`. An endpoint flag without `--model` is invalid; an ambient env endpoint alone does not enable a provider |
| `--fallback-model <list>` / `DIFFOTTER_PROVIDER_FALLBACK_MODELS` | Ordered fallback chain tried after the primary model fails (comma-separated). `--fallback-provider-url` / `DIFFOTTER_PROVIDER_FALLBACK_URL` overrides the fallback endpoint; `DIFFOTTER_PROVIDER_FALLBACK_API_KEY` overrides its key. When the fallback endpoint differs from the primary, a distinct fallback key is required - the primary key is never sent to a different endpoint |
| `--allow-private-http` / `DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP=true` | Allow plain HTTP to RFC1918/private-LAN provider IPs (for example a self-hosted CT 905 proxy). Loopback HTTP always allowed; public plain HTTP, hostnames, link-local/cloud-metadata, unspecified, and multicast hosts still rejected. Endpoint values are operator-supplied configuration, never user input - enable only for private addresses you operate |
| `DIFFOTTER_PROVIDER_API_KEY` | Optional bearer token. Sent only as `Authorization: Bearer ...`; never printed, stored in the result, or included in the run ID |
| `--provider-timeout <duration>` | Request timeout, default `60s`. Must be positive |
| `--max-patch-bytes <n>` | Per-run provider patch input budget in bytes, default `131072` (128 KiB). Must be positive. Applies to the UTF-8 patch check and the pre-send egress notice |
| `--max-findings <n>` | Per-run accepted provider finding budget, default `50`. Must be positive. Findings over the budget are ignored and the result becomes `incomplete` |
| `--sarif-in <path>` | Opt in to bounded external SARIF 2.1.0 ingestion (read-only; no tools run). Anchored results merge with built-in/provider findings under deterministic dedup (normalized message + sorted anchors, stricter severity wins); unanchored results are reported in the `unanchored` array with explicit reasons. Rejected with `--pr`; exits 2 on malformed/oversized input |

Provider requests are bounded and explicit:

- The endpoint must be a full URL with a host, without userinfo, query, fragment, or opaque parts. It must use `https`, or `http` only when the host is `localhost`, a loopback IP, or - with `--allow-private-http` - a private (RFC1918) IP. Redirects are never followed. The request is a `POST` with `Content-Type: application/json`, a single non-streaming chat completion (`temperature: 0`, `stream: false`), a fixed system prompt that treats patch content as untrusted repository data, and a user message containing snapshot identifiers and the unified patch between explicit markers.
- Before sending, stderr receives one notice naming the endpoint, model, whether an API key is attached, and the patch byte count. Request bodies, response bodies, and the API key are never written to stderr.
- Provider input is capped at `--max-patch-bytes` (default 128 KiB) of UTF-8 patch text. If the snapshot patch exceeds the budget or is not valid UTF-8, no request is made; deterministic findings are retained and the result becomes `incomplete` with a reason naming the limit.
- Responses are capped at 2 MiB. The response envelope must be JSON with at least one choice and a message `content` that is a single JSON object (optionally wrapped in a plain or `json` code fence) with a non-null `findings` array. Unsupported severity, missing category or message, malformed JSON, a missing or null findings field, an HTTP error status, a network error, a timeout, or an oversized response fails the run: `state: failed`, `verdict: unknown`, an explicit reason that does not echo the response body, and exit 3. Provider failure never reads as approval.
- Accepted severities are `info`, `warning`, and `error`. At most `--max-findings` (default 50) provider findings are accepted; additional findings are ignored and the result becomes `incomplete` with a limit reason. Candidates with no evidence or with any anchor that cannot be resolved are dropped; if any candidate is dropped, the result becomes `incomplete` with the dropped count and affected paths. Duplicate candidates and deterministic duplicates are deduplicated. Accepted provider findings receive deterministic `provider_` IDs.
- An evidence anchor is accepted only when the path exists on the named side in the captured snapshot, the file is neither skipped nor binary, and `startLine..endLine` lies wholly inside a visible hunk range on that side. New-side paths exclude deleted files; old-side paths exclude added files and use the old path for renames. Anchors are validated by DiffOtter, not trusted from the provider. Provider findings do not change coverage counts.

Output and exit codes for `review`:

- `--format text` (default), `json`, `markdown`, `sarif`, or `prompt`. `text` prints the run ID, state, verdict, snapshot identity, patch digest, policy revision, publication state, coverage and skipped files, findings with exact anchors, any suppressed findings with their reason, and any reasons. `markdown` renders the same information with escaped text. `prompt` emits a prompt-injection-safe remediation brief (`# DiffOtter Remediation Brief`) with quoted code context and instructions treating repository text as untrusted data. `json` emits the validated schema version 1 result with two-space indentation and a trailing newline. `sarif` emits a SARIF 2.1.0 log with a single run: the tool driver is `DiffOtter` with the binary version, one rule per finding category (first-finding order, level set to the highest severity in that category), one result per finding (`ruleId` = category, level `error`/`warning`/`note` for `error`/`warning`/`info`, message text, one physical location per evidence anchor with a percent-encoded relative URI, `startLine`/`endLine`, and `properties.diffotterSide` = `new` or `old`), and a partial fingerprint `diffotterFinding/v1` holding the finding ID. Suppressed findings are emitted as results with `suppressions` (`kind: "external"`, `justification` = reason). A non-completed result sets `invocations[0].executionSuccessful` to false and lists each reason as an `error` tool execution notification; findings already anchored are still emitted. Only the selected format is written to stdout.
- Every review result also carries the additive deterministic `changeStack` (R30-12): ordered review layers grouping every changed file exactly once (data, api, ui, runtime, tests, docs/config/assets) with per-layer walkthrough summaries and per-file status/counts/markers, plus bounded impact analysis (changed Go symbols from new-side hunks, changed OpenAPI operations, migrations, config/security paths, dependency blast radius, and direct dependents). Local reviews with a repository root analyse direct dependents with a bounded lexical scan (default caps 5000 files / 8 MiB); stored or remote snapshots report direct dependents `not_analysed` with an explicit reason. Text, Markdown and prompt output render a bounded change stack section; JSON output carries the full structured `changeStack`. Unsupported languages and unparseable hunks are reported explicitly, never guessed.
- `--fail-on none` (default, or the policy `failOn` when no flag is given), `info`, `warning`, or `error`. Exit 0 means the run completed below the threshold, including clean runs and completed runs with findings below `--fail-on`. Exit 1 means the run completed and at least one active finding meets or exceeds the threshold. Non-completed results always exit 3 regardless of threshold. Exit 2 means invalid flags, invalid policy or provider configuration, conflicting selectors, missing/invalid base ref, or another input/environment error from snapshot capture. Exit 3 also covers incomplete captures, failed providers, incomplete results, and stdout write failures.
- Review always produces a result for capture or provider failures that occur after argument and provider configuration validation, except when snapshot capture itself fails (which exits 2 for input errors or 3 for Git failures). With `--format json`, stdout stays parsable schema version 1 in those cases.

Local limitations:

| Area | Behavior |
| --- | --- |
| Untracked files | Excluded from every mode. Stage new files and use `--staged` to include them |
| Binary files | Patch contains `Binary files ... differ`. Snapshot metadata marks the file skipped with reason `binary`; review reports it in `coverage.skipped` and never accepts evidence on it |
| Submodules | Submodule working trees are not traversed. The diff reports gitlink pointer changes and dirty markers from Git |
| Renames and copies | Git rename detection is enabled at the default threshold; a heavily modified move may appear as a delete plus an add |
| Initial commit and unborn HEAD | `diff` and `diff --staged` compare against the empty tree. `--base` rejects an unborn HEAD with exit 2 |
| Missing base and shallow clones | `--base` validates only local refs and fails with a fetch hint when the ref or merge base is absent. Fetch enough history for the merge base |
| Detached HEAD | Supported. Snapshot head and base are commit IDs; branch names are not recorded |
| Sparse working trees | No special handling; scope is whatever Git compares in the current checkout |
| Subdirectory | Running from a subdirectory still covers the whole checkout. Path filters are interpreted by Git relative to the current directory; snapshot paths and patch paths stay repository-relative |
| Large patches | Buffered in memory with no configurable cap for `diff` or deterministic review; provider input is capped by `--max-patch-bytes` (default 128 KiB). Mid-capture edits mark the snapshot incomplete |
| CRLF and encodings | Bytes and CRLF line endings are preserved; Git attributes still apply to line-ending normalization |

### Policy file and suppressions

`review` loads an optional JSON policy file. `--config <path>` uses exactly that file; otherwise `.diffotter.json` is discovered from the working directory upward to the repository root and the first file found is used. A missing default policy is not an error; an explicit `--config` path that is missing, unreadable, oversized (over 64 KiB), malformed, or invalid exits 2 before any capture or provider request.

```json
{
  "schemaVersion": 1,
  "failOn": "warning",
  "suppressions": [
    {"category": "secret", "path": "docs/*.md", "reason": "fixture example"}
  ]
}
```

- Only `schemaVersion`, `profile`, `failOn`, `minSeverity`, `suppressions`, and the additive opt-in `context`, `suggestions`, `docstrings` and `output` keys are accepted. Unknown keys (including execution settings or secrets such as `apiKey` or `providerUrl`) are rejected with an explanation. `schemaVersion` must be `1`. `profile` is optional and must be `quiet`, `chill`, or `assertive`; `failOn` is optional and must be `none`, `info`, `warning`, or `error`; `minSeverity` is optional and must be `info`, `warning`, or `error`.
- **Review profiles:** `quiet` defaults to `failOn: error` and `minSeverity: error`; `chill` to `warning`/`warning`; `assertive` to `info`/`info`. An explicit `failOn` or `minSeverity` in the same layer overrides the profile default, and higher-precedence layers override lower ones (a layer that sets only `failOn` inherits a lower layer's profile `minSeverity`). Findings below the effective `minSeverity` move to `suppressed` with an explicit reason (`below <profile> profile minimum severity (<severity>)`), so they remain visible and never affect the verdict or exit code. With no profile selected, existing policy precedence and output are unchanged.
- **Per-setting sources:** `diffotter config validate` reports the effective profile, failOn and minSeverity with sources (`default`, `policy`, or `profile`); `POST /v1/policy/explain` reports `profileSource`/`failOnSource`/`minSeveritySource` plus per-layer values (`scope:source` for explicit settings, `scope:source:profile.<name>` for profile defaults). `POST /v1/policy/validate` returns `profile`, `profileSource`, `failOnSource`, `minSeverity` and `minSeveritySource` alongside the existing validation facts.
- Each suppression requires a non-empty `category` and `reason`. `path` is optional; when present it is a repository-relative `path.Match` pattern (`*`, `?`, `[...]`; `*` does not cross `/`) and must not be absolute or contain a `..` segment. An omitted `path` matches every path.
- A finding is suppressed by the first suppression whose `category` matches and whose `path` matches the finding's first evidence path. Suppressed findings move from `findings` to the additive result field `suppressed`, each entry holding the original finding and the matching `reason`. They no longer affect the verdict, coverage, or the `--fail-on` exit code, and their IDs remain unique across both lists.
- `--fail-on` defaults to the policy `failOn` when the flag is omitted, and to `none` without a policy. An explicit `--fail-on` always overrides the policy.
- `text`, `markdown`, and `sarif` output all show suppressed findings with their reason. In SARIF they remain results with a `suppressions` entry (`kind: "external"`, `justification` = reason).

### Fix suggestions (opt-in)

A policy may add an additive `suggestions` section to attach deterministic, line-anchored fix suggestions to supported findings:

```json
{
  "schemaVersion": 1,
  "suggestions": {"enabled": true}
}
```

- Off by default: an absent `suggestions` section means no suggestions are generated and existing policy files are unchanged.
- Supported rules: debug-leftover (delete a `debugger;` / `pdb.set_trace()` / `breakpoint()` added line), TLS bypass (flip `InsecureSkipVerify: true` to `false`, `rejectUnauthorized: false` to `true`, `verify=False` to `verify=True`, preserving formatting), and Python bare `except:` to `except Exception:` when the line is an exact added-line match.
- Each suggestion is a single unified diff hunk with `---`/`+++` headers and up to 3 context lines per side, anchored to one new-side added line inside a visible hunk of the captured patch. Validation rejects path mismatches, old-side or out-of-range anchors, multi-hunk or header-injected diffs, absolute or parent-traversal paths, oversized diffs, and embedded secrets.
- Suggestions appear in `text`, `json`, `markdown`, and `prompt` outputs when present. Prompt output wraps suggestion diffs as untrusted code snippets. The Review Desk shows them in finding details with a Copy action.
- DiffOtter never applies, commits, or pushes suggestions. A human copies the diff and applies it manually (for example with `git apply`).

### Docstring suggestions (opt-in)

A policy may add an additive `docstrings` section to generate deterministic, reviewable Go docstring suggestions for changed functions:

```json
{
  "schemaVersion": 1,
  "docstrings": {"enabled": true}
}
```

- Off by default: an absent or `enabled: false` section produces no docstring suggestions and leaves findings, verdict and existing outputs unchanged.
- Supported language: Go only (other languages are not analysed; Go test files and `init` functions are skipped). Changed top-level functions/methods whose declaration is visible in a new-side hunk and have no visible doc comment receive a deterministic `// <Name> documents the function with signature: <signature>.` template derived from the parsed signature.
- Each suggestion (`result.docstrings`) carries title, summary, path, side (`new`), line anchor, symbol, language, signature evidence, docstring text and a single unified diff hunk inserting the comment immediately above the declaration. Suggestions are path/line/symbol sorted, deduplicated and bounded at 20; validation rejects unsafe paths, invisible anchors, multi-hunk/malformed diffs, oversized content and credential material.
- Suggestions appear in JSON, text, Markdown and `--format prompt` output (and API `/v1/review/patch` results; stored worker runs keep them in `runs.docstring_suggestions`, migration 0023, restored in run exports). Prompt output labels them as suggestions for human approval only.
- DiffOtter never edits files, applies the diff, commits or pushes; a human reviews and applies any change manually.

### Review output customization (opt-in)

The additive `output` policy section customizes published/preview PR review bodies and inline comments. An absent `output` section leaves the default output byte-for-byte unchanged.

```json
{
  "schemaVersion": 1,
  "output": {
    "sections": {"walkthrough": true, "finishingTouches": false},
    "tone": "concise and direct",
    "language": "en-US",
    "formattingNotes": "Prefer bullet lists; no emoji.",
    "prMessageTemplate": "Review for {{repo}} PR #{{pull_number}} ({{finding_count}} findings).",
    "inlineCommentTemplate": "[{{severity}}] {{category}} at {{path}}:{{line}} - {{message}}",
    "pathInstructions": [{"pattern": "internal/*/*.go", "instruction": "Check error handling."}]
  }
}
```

- **Section toggles:** `summary`, `walkthrough`, `mergeRisk`, `preMergeChecks`, `coverage`, `findings`, `suggestions`, `finishingTouches` (omitted toggles default true when `output` is configured). `preMergeChecks` renders evaluated configured check results; `finishingTouches` renders stored named recipe results when the run has them (persisted via migration 0025) and an explicit placeholder line otherwise; disabling `findings` also omits inline comments.
- **Guidance:** `tone` (max 240 bytes), `language` (letters/digits/`-`/`_`, max 32), `formattingNotes` (max 800) render in a Review guidance block; executable markup is rejected.
- **Templates:** `prMessageTemplate` (max 2000 bytes) accepts only `{{repo}}`, `{{pull_number}}`, `{{base_sha}}`, `{{head_sha}}`, `{{state}}`, `{{verdict}}`, `{{risk_level}}`, `{{risk_score}}`, `{{policy_revision}}`, `{{finding_count}}`, `{{inline_count}}`. `inlineCommentTemplate` (max 1000 bytes) accepts only `{{severity}}`, `{{category}}`, `{{message}}`, `{{path}}`, `{{line}}`, `{{side}}`, `{{finding_id}}`, `{{suggestion_count}}`. Unknown placeholders, unbalanced braces, oversized templates and executable markup are rejected; values are Markdown-escaped and HTML comment openers neutralized against marker forgery. Templates are never executed.
- **Path instructions:** up to 20 repository-relative `path.Match` globs with bounded instructions; an instruction appears in the PR body only when changed files match its pattern (pattern is standard `path.Match`: `*` does not cross `/`).
- **Hierarchy and preview:** output configuration merges by policy hierarchy (highest-precedence layer that sets `output` wins) and `diffotter config validate` reports its effective settings. `POST /v1/runs/{runId}/publish-preview` and `POST /v1/runs/{runId}/publish` accept optional `policyJson` whose `output` section customizes the exact body/comments; invalid policy returns 400. The Review Desk preview sheet includes an optional output policy JSON field and shows the exact rendered markdown.

### External SARIF ingestion

`diffotter review --sarif-in <path>` and `diffotter worker --dsn <dsn> --sarif-in <path>` opt in to external SARIF 2.1.0 results. The file is read as untrusted data and bounded (4 MiB input, 500 results, 64 runs, UTF-8, version `2.1.0`, no trailing data); DiffOtter never executes or invokes tools named in it.

- **Normalization and categories:** results use tool and rule identifiers in the category `sarif:<tool>:<rule>` (sanitized and bounded); levels map `error`/`warning`/`note`/`none` to DiffOtter `error`/`warning`/`info` with rule `defaultConfiguration.level` fallback and `warning` default; messages are whitespace-collapsed and bounded at 2000 bytes (falling back to the rule description).
- **Anchoring:** each result's physical location URI must normalize to a repository-relative path (no URLs, absolute paths, traversal, backslashes or control chars); line regions anchor only inside visible hunk ranges on the new side, or the old side for deleted files and rename sources, clamping spans to the visible range. Multi-location results inspect up to 8 locations.
- **Dedup/merge:** external findings merge with built-in and provider findings under the deterministic key of normalized message plus sorted anchor set; duplicate results keep one finding and upgrade its severity to the strictest reported. Policy suppressions apply afterwards.
- **Unanchored reporting:** results that cannot be anchored are never dropped or fabricated onto a line. They appear in the additive `unanchored` array (tool, rule, severity, message, path/lines and reason such as `path_not_in_diff`, `lines_not_visible`, `missing_location`, `unsupported_location_uri`, `absolute_path`, `unsafe_path`, `file_not_analyzed`, `invalid_region` or `missing_line`) in text/Markdown/JSON/prompt/SARIF output, the API `Run` and migration `0022` (`runs.unanchored_results`). In SARIF output they omit locations and carry `diffotterUnanchoredReason` properties.
- **Exit codes:** malformed, oversized or unsupported-version input exits 2 before capture (or at worker startup); `--sarif-in` is rejected with `--pr`, an empty path, or worker mode without `--dsn`.

### Cross-repository context (opt-in, worker provider runs)

A worker policy (`--policy <path>`) may add an additive `context` section naming up to 3 related repositories in the same workspace and installation, each with 1 to 8 exact repository-relative file paths:

```json
{
  "schemaVersion": 1,
  "context": {
    "repositories": [
      {"repository": "octo/shared-lib", "files": ["README.md", "docs/usage.md"]}
    ]
  }
}
```

- Off by default: a policy without `context` makes zero related-repository requests and produces identical runs. Files are exact paths, not glob patterns, so fetching never lists or indexes repository contents; validation rejects more than 3 repositories, duplicate repositories or files, absolute paths, `..`/`.`/empty segments, backslashes, control characters, glob metacharacters, and names over 512 bytes.
- When a review provider is configured (`--model`/`--mira`), the worker resolves each named repository strictly inside the reviewed repository's workspace and installation. A repository in another workspace, another installation, inactive, or behind missing recorded permissions is refused with zero fetch. Because GitLab, Forgejo and Bitbucket derive installation identity per project or repository, same-installation related repositories exist in practice only for GitHub App installations.
- Fetched files are bounded (64 KiB per file, 256 KiB per run, 60 s batch timeout) and reach only the provider prompt, wrapped in explicit `<<<RELATED_CONTEXT` delimiters labeled untrusted data, never instructions. Raw source is never persisted.
- Run coverage records every requested file in the additive `coverage.relatedFiles` array: `fetched` with byte count and SHA-256 digest, or `skipped` with a reason (`repository_not_in_workspace_scope`, `repository_in_another_installation`, `repository_not_active`, `installation_not_active`, `permission_missing`, `file_too_large`, `file_not_found`, `fetch_failed`, `byte_budget_exhausted`). Any skipped file in a provider run appends an incomplete reason and flips the run to `incomplete`/`unknown`, so a bounded failure never reads as clean. Without a provider nothing is fetched; requested files are recorded skipped `provider_not_configured` and the deterministic run stays completed. The worker outcome line shows `related=<fetched>/<requested>`.

### Config validation

`diffotter config validate [--config <path>] [--format text|json]` loads the policy the same way `review` does (but without a Git capture), validates it, and writes a report to stdout. Text reports the source path or `none (built-in defaults)`, status, policy revision, effective `failOn` with its source (`policy` or `default`), suppressions, the `context` section when present, and any errors. JSON emits `valid`, `source`, `policyRevision`, `failOn`, `failOnSource`, `suppressions`, `context` (when present), and `errors` (always an array). Exit 0 means valid (including no policy file); exit 2 means invalid policy, missing explicit file, not inside a Git work tree without `--config`, or invalid input. Unrecognized or disallowed keys and every other validation problem are listed under `errors`.

### Doctor

`diffotter doctor [--dsn <dsn>] [--online] [--offline] [--config <path>] [--format text|json]` runs local diagnostics and writes a report to stdout. Offline by default. Checks are `git` (presence and version), `worktree` (repository root), `policy` (loads the same policy as `review`; invalid policy is a failed check with every problem listed), `provider` (whether `DIFFOTTER_PROVIDER_URL` is set and valid, with `DIFFOTTER_PROVIDER_API_KEY` reported only as attached or not attached; the key value is never printed), and `database` (when `--dsn` is provided: connectivity, applied migration count, and pending/claimed/dead delivery counts). Text output is one `[ok|warn|fail] name: detail` line per check followed by `result: healthy` or `result: problems found`. JSON emits `healthy`, `policyRevision`, and `checks` with `name`, `status`, and `detail`.

`--online` adds an `online` check that dials the configured provider host (TLS handshake for HTTPS, plain TCP otherwise) with a 5 second timeout. It sends no HTTP request, headers, or credentials; success reports `reachable at <host>:<port> (no request sent)`. Without a valid configured provider it records a `warn` check instead of dialing.

`--offline` adds an `egress` check that audits the effective configuration (file plus environment) for any configured outbound connection: provider endpoint, API key or fallback chain; GitHub App credentials, static token or API URL override; GitLab/Forgejo/Bitbucket tokens or API URL overrides; OIDC issuer or client; publishing or auto-publish enabled; a non-loopback database DSN (loopback hosts and Unix sockets are local); or a non-loopback API base URL. The check fails (exit 1, `healthy=false`) listing each configured source by field name only, never values, and exits 0 only when zero egress is configured. Webhook secrets and the SCIM token are inbound-only and deliberately not flagged. `--online` and `--offline` are mutually exclusive (exit 2). See [Operations](OPERATIONS.md#air-gap-operation-egress-audit-and-residency) for the full egress inventory.

Exit 0 means no check failed (warnings allowed); exit 1 means at least one check failed; exit 2 means invalid input.

### Offline evaluation

`diffotter eval --manifest <path> [--config <path>] [--format text|json] [--model <name> --provider-url <url> --fallback-model <list> --allow-private-http]` runs the local deterministic engine and, with `--model`, the explicit provider chain (usage and token counts are recorded per case in the pilot ledger with zero paid spend for local/self-hosted open-weight endpoints) using a JSON manifest and compares each case with its expected result. The manifest is capped at 1 MiB, rejects unknown keys and trailing data, and requires `schemaVersion: 1` and at least one case:

```json
{
  "schemaVersion": 1,
  "name": "local-smoke",
  "cases": [
    {
      "id": "conflict",
      "repo": "fixtures/conflict",
      "mode": "base",
      "base": "main",
      "paths": ["src"],
      "expect": {
        "state": "completed",
        "verdict": "needs_attention",
        "findings": [
          {"severity": "error", "category": "merge-conflict", "path": "src/a.txt", "side": "new", "startLine": 2}
        ]
      }
    }
  ]
}
```

- `id` is required and unique; `repo` is required and resolved relative to the manifest directory (or used as-is when absolute). `mode` is `working-tree` (default), `staged`, or `base`; `base` is required only for `base` mode. `paths` optionally restricts the snapshot scope.
- `expect.state` defaults to `completed` and accepts `completed`, `incomplete`, or `failed`. `expect.verdict` is checked only when present (`clean`, `needs_attention`, or `unknown`). Each expected finding requires `severity`, `category`, `path`, and `startLine` (>= 1); `side` defaults to `new` (`new` or `old`), `endLine` defaults to `startLine`, and `message` optionally requires an exact message match. Findings match when severity, category, optional message, and one evidence anchor agree; expected findings are matched one-to-one against active findings.
- Without `--config`, a `.diffotter.json` at the case repository root is discovered and applied. An explicit `--config` policy replaces discovery for every case. Policy validation failures are input errors.
- Pin the checkout and any referenced base separately for repeatability. Each case uses the Git capture rules from `review`; the default engine is offline and deterministic. `--model` opts into a provider. `--engine` only labels ledger rows. Pass `--build` for the tested revision and `--ledger`/`--export` to persist a JSONL ledger or a redacted JSON bundle. See [the runnable ledger smoke](EVALUATION.md#synthetic-ledger-smoke).
- Cases report `pass`, `fail` (state/verdict mismatch, missing expected finding, or unexpected active finding), or `error` (capture or policy failure). Differences list explicit state, verdict, missing, and unexpected messages.
- Text output prints the manifest name, case and finding totals, each case status with differences, and `result: passed` or `result: failed`. JSON emits `schemaVersion`, `name`, `ok`, `summary` (`cases`, `passed`, `failed`, `errors`, `matched`, `missed`, `unexpected`), and `cases` with `id`, `status`, `runId`, `state`, `verdict`, `matched`, `missed`, `unexpected`, and `differences`. Exit 0 means every case passed; exit 1 means at least one case failed or errored; exit 2 means invalid input, manifest, or policy.

### Webhook ingress

`diffotter webhook serve (--store <dir> | --dsn <dsn>) [--addr 127.0.0.1:8787] [--max-bytes 10485760]` runs a local HTTP ingress for signed GitHub webhook deliveries. Exactly one of `--store` and `--dsn` is required; with `--dsn` deliveries are recorded in Postgres (schema applied beforehand) and the DSN is never printed. `DIFFOTTER_GITHUB_WEBHOOK_SECRET` is required and is never accepted as a flag or printed. No GitHub API calls are made, no outbound requests are sent, and no checks or comments are written.

- Routes are `POST /v1/hooks/github` (HMAC-SHA256), `/v1/hooks/gitlab` (`X-Gitlab-Token`), `/v1/hooks/forgejo`, `/v1/hooks/bitbucket` and `/v1/hooks/azuredevops` for signed/authenticated webhook ingress plus `GET /v1/health` and `GET /v1/readyz` (checking Postgres connectivity and pending migrations, or `--store` directory availability) for probes. Other paths return 404 and other methods on `/v1/hooks/github` return 405 with `Allow: POST`. All responses include `api.WithSecurityHeaders`.
- Requests require `X-GitHub-Event`, `X-GitHub-Delivery`, and `X-Hub-Signature-256` (`sha256=<hex>` HMAC-SHA256 over the raw body). `Content-Type` must be `application/json` when present; a missing content type is accepted. The body is capped at `--max-bytes` (default 10 MiB) and must be a JSON object without trailing data.
- Deliveries are recorded durably before acknowledgement: in `--store` as one private JSON file per delivery, keyed by the SHA-256 of the delivery ID, or in Postgres with `--dsn` as one row per delivery ID (the row is the pending processing intent). A new delivery returns `202 {"status":"accepted","deliveryId":"..."}`; a repeated delivery ID returns `200 {"status":"duplicate","deliveryId":"..."}` without a second record, including after a restart.
- Rejections return JSON `{"error":...}` with `Cache-Control: no-store`: `401 unauthorized` for missing, malformed, or invalid signatures, `400 invalid_request` for invalid headers, content type, or payload, `413 payload_too_large` for oversized bodies, `503 delivery_not_recorded` when the store fails, and `500 internal_error` for missing server configuration. Nothing is acknowledged when recording fails. Responses never echo the secret, request body, or store error.
- The startup line goes to stderr and shows the listener, store directory or `postgres`, and body cap. Shutdown diagnostics go to stderr. SIGINT and SIGTERM trigger a graceful shutdown. Exit 0 means a clean shutdown, 1 a listen or serve failure, 2 invalid input or configuration.

### Webhook worker

`diffotter worker (--store <dir> | --dsn <dsn>) [--watch] [--poll-interval <d>] [--auto-migrate]` runs one batch over stored deliveries, or polls continuously until `SIGINT`/`SIGTERM` when `--watch` is set. It prints a line per successfully planned/applied delivery and a summary. Make one store choice.

| Mode or input | Behavior |
| --- | --- |
| `--store <dir>` | Classify each stored file. Sort by delivery ID and ignore temporary files |
| `--dsn <dsn>` | Read deliveries in storage time order. Review creates or reuses snapshot/run by repo, PR and base/head, persists PR metadata (`pr_title`, `pr_author`, `pr_url`, `base_ref`, `head_ref`), and applies approved `learned_rules`. Authorized non-bot `issue_comment` commands (`/diffotter review\|rerun\|explain <finding-id>\|why <finding-id>\|summarize` or `@diffotter` variants) trigger reruns on open PRs; explain/why/summarize answer deterministically from the stored review for the exact current head and post replies only through the publication gates, recording a local preview in `command_replies` when the gates are closed. New snapshots supersede older pending runs. Installation create/modify/unsuspend/delete/suspend reconcile repos and cancel pending runs |
| `--watch` / `--poll-interval` | Keep claiming and draining deliveries continuously on `--poll-interval` (default `2s`) until `SIGINT`/`SIGTERM` |
| `--auto-migrate` | Apply embedded Postgres migrations (`0001..0022`) before starting |
| GitHub credential environment | With a configured App or token, Postgres mode rechecks live head and open/draft state. A mismatch emits `stale=true`, and closed/draft emits `current=<state>`. See [configuration](OPERATIONS.md#egress-and-operator-configuration) |
| `--max-patch-bytes <n>` | GitHub patch fetch cap, default 10 MiB. The engine's default provider input budget is separate, 128 KiB |
| `--model <name>` / `DIFFOTTER_PROVIDER_MODEL` | Requires `--dsn`. Enables the optional model on fetched patches. Default engine is deterministic |
| `--policy <path>` | Requires `--dsn`. Loads a policy file for worker runs and records its source and revision on each run. An additive `context.repositories` section opts into bounded cross-repository context for provider runs (see Cross-repository context) |
| `--sarif-in <path>` | Requires `--dsn`. Ingests bounded external SARIF 2.1.0 results (read-only; no tools run) for worker review runs and persists unanchored results with reasons (see External SARIF ingestion) |
| `--provider-url <url>`, `--provider-timeout <duration>` | Full endpoint or `DIFFOTTER_PROVIDER_URL`, default 60s timeout. Optional bearer key comes from `DIFFOTTER_PROVIDER_API_KEY` |
| `--fallback-model <list>`, `--fallback-provider-url <url>`, `--allow-private-http` | Ordered fallback provider chain and private-LAN HTTP (see Review provider). Env: `DIFFOTTER_PROVIDER_FALLBACK_MODELS`, `DIFFOTTER_PROVIDER_FALLBACK_URL`, `DIFFOTTER_PROVIDER_FALLBACK_API_KEY`, `DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP` |
| `--publish-enabled`, `--auto-publish-mode <off\|advisory_check\|review_comment\|both>` | Opt-in auto-publish after a completed run (requires global and per-repo enablement, current head and App permission). Default `off`, also configurable via `DIFFOTTER_AUTO_PUBLISH_MODE`. Looks up a reconciliation marker and records successful outcomes; `publish_err=` can appear even if delivery processing succeeds. Crash/concurrent recovery is [open](COMPLETION.md#r04-02a-durable-publication) |

The worker prints `action=review|ignore|cancel` and `reason`, with applicable snapshot/run IDs, cancellation count or repo count. With Postgres, a PR event that arrives before its installation is retried with backoff and goes `dead` after three attempts with the missing-installation reason; repository scope deferrals (not selected, inactive, or missing permission) are final `done` outcomes and are never retried. With GitHub credentials, `ErrPullChanged` remains a `stale=true` skip, while other fetch failures keep the incomplete snapshot and pending run visible, retry with the same backoff, and on the last attempt mark the run `failed`/`unknown` with the reason and the delivery `dead`. `ErrPatchUnavailable` and `ErrPatchTooLarge` finish the run as `incomplete`/`unknown` with the reason and mark the delivery `done`. Without credentials, the incomplete snapshot, pending run, and `done` behavior used by the shadow smoke is unchanged. A nonempty complete patch goes through the engine and prints `outcome=<state>/<verdict>`, plus `related=<fetched>/<requested>` when the policy opts into cross-repository context. A successful fetch after a failed snapshot starts a fresh run once the snapshot is complete; terminal runs are not executed again, although the worker can still recheck and fetch. Requeue a `dead` delivery with `diffotter deliveries retry <delivery-id> --dsn <dsn>`. Current implementation limitations are in [GitHub](GITHUB.md#current-shadow-implementation).

Exit 0 means the pass had no planning or apply errors. Fetch failure or an engine failure recorded as state can still yield exit 0. Exit 1 means delivery listing, planning or apply failed. Per-delivery failures are reported on stderr and the rest of the batch continues. Exit 2 means invalid input or setup, including opening the store.

### Snapshots

`diffotter snapshots --dsn <dsn>` lists snapshots stored by `worker --dsn` in the `shadow` workspace, one line per snapshot followed by a summary (`processed <n> snapshots`). Each line shows the repository, pull request number, short head SHA, completeness, latest run state (`pending`, `superseded`, `canceled`, `incomplete`, `failed`, `completed`, or `none`), latest run finding count, incomplete reasons when present, and whether the snapshot is the newest stored revision for its pull request (`latest=true`) or historical (`latest=false`), followed by the latest run's findings indented underneath with severity, category, first evidence anchor, suppression flag, and message. Exit 0 means listed, 1 means a store read failed, 2 means invalid input or configuration.

### Installations

`diffotter installations --dsn <dsn>` lists installations registered in the `shadow` workspace, one line per installation followed by a summary (`processed <n> installations`). Each line shows the repository count and names, repository selection, permission health (`metadata`, `contents`, `pull_requests`), stored delivery event count with the last event/action/time seen for that installation, snapshot count, and latest-run counts split into pending and terminal. Exit codes match `snapshots`.

### Usage export

`diffotter usage --dsn <dsn> [--workspace <id|name>] [--from <rfc3339|date>] [--to <rfc3339|date>] [--format json|csv]` exports recorded run usage and cost read directly from Postgres, summed by repository, provider and UTC day over an inclusive window. Rows are sorted by day, then repository, then provider, so repeated exports of unchanged data are byte-identical. Each row carries run counts plus input/output token and cost sums, and unknown values stay in their own columns: `unknownUsageRuns` and `unknownCostRuns` count runs whose provider did not report usage or cost, and those runs are never added to the known token or cost sums (an all-unknown group shows zero known runs plus its unknown count, not zero usage). Runs with no usage record at all group under the `(unknown)` provider label; runs without a provider but with a basis (for example `deterministic-local`) group under that basis. `totals` sums every row.

`--from` and `--to` each accept an RFC3339 timestamp or a `YYYY-MM-DD` date and are inclusive. A date-only `--from` means 00:00:00Z that day; a date-only `--to` means 23:59:59.999999999Z that day, so the whole UTC day is included. When `--to` is omitted it defaults to the end of the current UTC day; when `--from` is omitted it defaults to 00:00:00Z on the UTC day 29 days before the `--to` day (a 30-day window). Invalid or reversed ranges exit 2. `--workspace` selects one workspace by id or name (unknown names exit 1); when omitted, all workspaces are aggregated and the export is labeled `"(all workspaces)"`.

`--format` defaults to `json` (the same wire form as `GET /v1/workspace/usage`). `csv` writes a header row, one row per group, and a final `TOTAL` row, using CRLF line endings; every text cell that starts with `=`, `+`, `-`, `@`, a tab or a carriage return is prefixed with a single quote so spreadsheet programs cannot execute formulas from exported repository or provider names. Exit 0 means exported, 1 means a store read failed, 2 means invalid input or configuration. Database errors are redacted before printing.

### Audit log

`diffotter audit list --dsn <dsn>` and `diffotter audit export --dsn <dsn>` read the append-only `audit_events` table (migration `0018`) directly from Postgres for the instance operator. Both accept `--workspace <id|name>`, `--principal <id|name>`, `--action <action>`, `--outcome allow|deny|success|failure`, `--target-type <type>`, `--target-id <id>`, `--from <rfc3339|date>`, `--to <rfc3339|date>`, `--before <cursor>` and `--limit <n>`. Ranges are inclusive; date-only bounds cover the whole UTC day, matching `diffotter usage`.

`list` defaults to `--format text` (one line per event) and supports `--format json`; its default limit is 100 and its maximum is 5000. `export` writes JSON (stdout, or `--output <path>` with mode 0600), defaults to 5000 events and is capped at 5000. Both return events newest first and include `count`, `limit`, `truncated` and, when more history exists, `nextBefore`; pass that cursor as `--before` to page to older events. A successful `export` records an `export.audit` event. Exit 0 means listed/exported, 1 means a store read failed, 2 means invalid input or configuration. Database errors are redacted before printing; audit detail never contains secrets, tokens, cookies, source/patch text, request bodies, DSNs or raw errors. The same data is available to the instance operator through `GET /v1/audit-events` and `GET /v1/audit-events/export?format=json`; team principals receive 403. Retention prune and repository data deletion preserve audit events. Append-only is application-level only: database superusers can still alter rows.

### Supervised handoff

`diffotter handoff export --run <run-id> --dsn <dsn> [--output <path>] [--format json]` bundles only the human-accepted findings of one completed run into a deterministic JSON file for a human-supervised coding agent. The bundle (schemaVersion 1) carries the exact base/head SHAs, repository identity (forge, owner, name, fullName), snapshot identity (ID, PR number, mode, patch digest, completeness), run identity (ID, policy revision, policy source, state, verdict), evidence anchors for each accepted finding, and the remediation brief rendered by `review.RenderAgentPrompt` over only the accepted findings. Findings are sorted by severity (error, warning, info), then first evidence path, then finding ID, so repeated exports of unchanged data are byte-identical. A SHA-256 integrity digest (`sha256:<hex>`) over the canonical payload (all fields except the digest itself) detects tampering. The bundle is bounded at 256 KiB and 100 accepted findings.

The export refuses runs that are not `completed`, snapshots that are incomplete or lack an exact head SHA, and runs with no accepted findings, so an incomplete or non-current review never silently exports a clean-looking handoff. `--output` defaults to stdout; when a path is given the file is written with mode 0600. The same bundle is available from the API as `GET /v1/runs/{runId}/export?format=handoff` under the existing run export workspace/team scope. Exit 0 means exported, 1 means refused (no accepted findings, non-completed run, incomplete snapshot, missing head, store read failed), 2 means invalid input or configuration.

`diffotter handoff verify <file> [--head <sha> | --repo <path> | --dsn <dsn>] [--format text|json]` validates a bundle's format (schemaVersion, required fields, no unknown fields) and SHA-256 integrity digest, then compares the bundle's pinned head against a current head source. Current-head precedence (first match wins): `--head <sha>` (explicit expected current head), `--repo <path>` (local git checkout; HEAD is resolved read-only via `git rev-parse HEAD` and the origin remote URL is parsed for a repository identity check), `--dsn <dsn>` (the latest complete stored snapshot head for the bundle's repository in Postgres, falling back to the operator config DSN). When no current head source can be established the verification fails closed with `no_current_head` rather than claiming freshness. The result is `verified` (head matches), `stale` (head has moved), `repository_mismatch` (bundle names a different repository), `invalid` (malformed or tampered bundle), or `no_current_head`. Exit 0 means verified fresh, 1 means refused (stale, tampered, invalid, repository mismatch, or no current head), 2 means invalid input or configuration. `--format json` emits a structured `VerifyResult`; the default `text` prints one `key: value` line per field.

DiffOtter never runs an agent and never applies a patch. The bundle is data for a human-supervised coding agent; the integrity digest is SHA-256 over the JSON payload (not a keyed HMAC), so it detects accidental tampering and corruption but assumes the bundle file travels over a trusted channel.

### Change impact

`diffotter impact --base <ref> [--head <ref>] [--repo <path>] [--format text|json]` reports the deterministic change impact between two local Git refs. It is read-only: every Git command is a read (`rev-parse`, `diff`, `show`, `ls-tree`, `archive`) run with `GIT_OPTIONAL_LOCKS=0`, and the worktree and index are never modified. `--base` is required, `--head` defaults to `HEAD`, `--repo` defaults to the current directory. Invalid refs, a non-Git directory or bad flags exit 2; a Git or tooling failure exits 1; a produced report exits 0 even when a sub-analysis is unavailable, because unavailability is marked in the report rather than hidden.

The report (JSON `schemaVersion` 1, no timestamps, every list sorted, so repeated runs over unchanged refs are byte-identical) contains:

- **Go packages.** Changed Go source files are mapped to package import paths by running `go list -e -json ./...` on a temporary `git archive` extraction of the ref, with `GOPROXY=off`, `GOTOOLCHAIN=local` and `GOFLAGS=-mod=mod` so the analysis never touches the network or the worktree. Each changed package shows added/modified/deleted status (a package resolved only in the base graph is `deleted` with `graphRef: base`), its changed files with per-file status including renames, and its direct and transitive dependents from the same import graph (test imports included, changed packages excluded, capped at 500 with a `dependentsTruncated` flag). Nested modules, `vendor`, `testdata` and dot/underscore directories are not listed by `go list`; files there are reported in `unresolved` with a reason, never guessed. When the go toolchain is missing or `go list` fails, the section status is `go_unavailable` or `go_list_failed` with the reason and every changed Go file is listed unresolved. With no changed Go files the status is `no_go_files_changed`.
- **API operations.** When `api/openapi.yaml` changed, the operation sets at base and head are compared with a line-based parser for the `paths` section (stdlib only, no new dependency): added, removed and changed `method + path` operations, sorted by path then method. Operations are compared by normalised YAML block text (blank lines, full-line comments and trailing whitespace ignored); semantic equivalence is not computed, so any remaining textual difference is reported as changed. A document missing at a ref reports `missing_at_base`/`missing_at_head`, and an unparseable document reports `unparseable_at_base`/`unparseable_at_head`, each with an explicit reason, rather than an empty success. When the file did not change the status is `not_changed`.
- **Migrations.** Changed files under `internal/store/migrations/` are listed with name, status and numeric order prefix (renames carry the old name), sorted by order then name. The full migration sequence at head is checked for gaps (missing numbers, listed up to 100) and duplicate order numbers; `sequenceOk` is false when either exists.
- **Not analysed.** Every other changed file is grouped by extension (files without an extension group under `(none)`) with count and sorted paths (capped at 100 per group with a `truncated` flag), so unsupported languages such as TypeScript, Markdown or CSS are reported explicitly, never silently omitted. A rename across analysis domains (for example a Go file renamed to Markdown) counts as a deletion of the old path plus an addition of the new one.

Exit codes: 0 report produced, 1 a Git or tooling operation failed, 2 invalid input (bad flags, missing or invalid `--base`, unresolvable ref, not a Git work tree, unsupported format).

### Release notes

`diffotter release-notes --from <tag> --to <tag> [--repo <path>] [--dsn <dsn>] [--format text|markdown|json]` writes deterministic release notes for the commit range between two local tags. Both tags must resolve to commits and `--from` must be an ancestor of `--to` (otherwise exit 2). The output (JSON `schemaVersion` 1, no generation timestamps, sorted lists) is byte-identical across repeated runs over unchanged tags.

- **Changes.** Commits in `from..to` are grouped into `features`, `fixes`, `performance`, `docs`, `tests`, `refactors/chores` and `other` by conventional commit prefix when present (`feat`, `fix`, `perf`, `docs`, `test`, `refactor`/`chore`/`style`/`build`/`ci`, with optional scope and `!` marker), otherwise `other`. Categories appear in that fixed order (empty categories omitted); commits inside a category are ordered chronologically then by hash, each linked to its full and short hash and subject. Author identities are never read and no per-developer ranking or aggregation is produced.
- **Migrations.** Migration files under `internal/store/migrations/` touched in the range are listed by numeric order then name, each linked to the commit (hash, subject) and status (added/modified/deleted/renamed) that touched it.
- **Open findings.** With `--dsn` (or a DSN in the operator config), findings stored in Postgres whose snapshot head commit is in the range are included. Open findings are defined exactly as stored findings whose disposition is neither `dismissed` nor `resolved` (untriaged, `open` or `accepted`); dismissed and resolved findings are excluded. Each entry carries finding ID, severity, category, message (truncated to 280 runes), first evidence path only, repository, snapshot head commit and run ID; at most 200 findings are listed with a `truncated` flag, sorted by repository, head, severity, category, ID. No source text or secrets are emitted. Without a DSN the section is explicitly `included: false` with a reason. A configured DSN that fails to read exits 1 rather than degrading silently.

Exit codes: 0 notes written, 1 a Git or store operation failed, 2 invalid input (bad flags, missing `--from`/`--to`, unknown tag, `--from` not an ancestor of `--to`, not a Git work tree, unsupported format).

### Deliveries

`diffotter deliveries retry <delivery-id> --dsn <dsn>` moves one `dead` delivery to `pending`, resets its attempt counter to zero, and clears its claim, retry time, and last error so the next worker pass claims it as attempt one. It refuses any other state (`pending`, `claimed`, or `done`) and reports a missing delivery. Success prints `delivery <id> state=pending attempts=0`. Exit 0 means requeued, 1 means not found, not dead, or a store failure, and 2 means invalid input or configuration.

### Merge risk and pre-merge checks

`diffotter checks rerun --run <run-id> [--policy <path>] [--dsn <dsn>] [--format text|json]` recomputes the deterministic merge-risk rating (Level 1 Minimal to Level 5 Critical with reasons) and the configured pre-merge checks for one stored run from stored snapshot and run facts. `--policy` optionally supplies a `.diffotter.json` policy file whose `preMergeChecks` section configures the recomputed checks; when absent no checks are configured. It never publishes, merges or executes anything, and records a `checks.rerun` audit event.

`diffotter checks ignore --run <run-id> --check <check-id> --reason <text> [--dsn <dsn>] [--format text|json]` records a durable ignore for one stored check result. `--reason` is required and bounded (1..2000 bytes); the check must exist in the stored results. The actor is the CLI operator (never a flag value), one ignore per run/check is upserted, a `checks.ignore` audit event is recorded, and the ignored check keeps its original status - it is never converted to pass.

Both subcommands accept `--config <path>` as a DSN fallback, write machine-readable JSON to stdout with `--format json`, and use exit codes 0 ok, 1 store or output failure, 2 invalid input or configuration. Every `diffotter review` output format (text, JSON, Markdown, prompt) also renders the additive `mergeRisk` rating and any configured `preMergeChecks` results when present; results without them render exactly as before.

### Local verification scenarios

`diffotter verify suggest [--repo <path>] [--format text|json] [--output <path>] [--snapshot <id> [--dsn <dsn>]]` inspects the local repository layout deterministically (bounded reads up to 64 KiB per file, no network, no execution) and emits suggested scenario scaffolds with explicit command allowlist entries and reasons. It detects task-runner recipe files (just/Make), Go modules (suggesting `go test`, `go vet`, `go build`), JavaScript package manifests (suggesting npm scripts), Python project markers (suggesting pytest), Rust manifests (suggesting cargo commands), and existing QA scripts under well-known script directories. It never executes anything and never writes unless `--output` is passed; stdout preview is clearly labeled as requiring human approval. With `--snapshot <id> [--dsn <dsn>]`, it derives hints from the stored snapshot's changed files (detected languages); stale, missing, or incomplete snapshots are reported as errors, never clean.

`diffotter verify run --scenario <id> --config <path> [--repo <path>] [--format text|json] [--output <path>] [--allow-network] [--expect-head <sha>] [--base <ref>] [--snapshot <id> [--dsn <dsn>]]` executes ONLY the named configured scenario. The config file is strict JSON (schemaVersion 1, <=64 KiB, unknown keys rejected) passed explicitly via `--config` and never auto-loaded from repository policy, so pull requests cannot inject commands. The schema has top-level `allowedExecutables` (explicit allowlist; each scenario `argv[0]` must match an entry exactly; default empty = deny all) and `scenarios[]` with `id` (`^[a-z0-9][a-z0-9_-]{0,63}$`, unique), `title`, `argv` (<=32 args, each <=2048 bytes, passed directly to exec with no shell interpretation), `cwd` (repository-relative; absolute paths, `..` traversal, and symlink escapes are rejected), `timeoutSeconds` (default 60, max 300), `maxOutputBytes` (default 65536, max 1048576), and `network` (default false; true requires explicit `--allow-network` or is refused with a clear error).

Base and head Git SHAs are resolved deterministically before running: head is `git rev-parse HEAD`; base is the explicit `--base` ref, else the stored snapshot base when `--snapshot` is provided, else `git merge-base HEAD HEAD~1` (falling back to head for single-commit repositories). If `--expect-head` or a stored snapshot head does not match the current checkout, the run is refused with a stale-head error (exit 1) and no clean evidence is written. HEAD is re-checked after the run; if it moved during execution the evidence is marked `staleHead` and the status is never pass.

The scenario runs via `exec.CommandContext` with argv passed directly (no shell), a bounded timeout (the process is killed on timeout, with a bounded pipe-drain wait for grandchild processes), and per-stream stdout/stderr capture capped at `maxOutputBytes` with explicit `stdoutTruncated`/`stderrTruncated` flags. Captured output and evidence are redacted for secret-like patterns (Authorization/Bearer tokens, AWS keys, GitHub tokens, API keys, JWT-like tokens, password/secret assignments, PEM private key blocks) and sensitive environment variable values (DIFFOTTER_*, *_TOKEN, *_KEY, *_SECRET, etc.). The child inherits the operator environment; DiffOtter itself performs no network calls.

Evidence JSON (schemaVersion 1) is tied to exact base/head, scenario id/title, argv, cwd, status (pass|fail|timeout|error|incomplete), exitCode, signal, timedOut, truncated flags, redacted bounded stdout/stderr, output SHA-256 digests, staleHead, reasons, and optional snapshotId. It contains no wall-clock fields, so repeated identical runs over unchanged base/head with identical command output produce byte-identical evidence. Exit codes: 0 pass, 1 scenario fail/timeout/stale/error, 2 invalid input or config. Incomplete or failed setup is always explicit, never clean. Evidence is written to `--output` only on explicit request; stdout carries the text or JSON rendering.

Review result validation, parser behavior, and machine-output invariants are in [Architecture](ARCHITECTURE.md#implemented-result-contract). The local review engine and provider boundary are also documented there.

## Output compatibility and future requirements

- Support a compact terminal summary, JSON, Markdown, and SARIF for CI. Local review text, Markdown, and SARIF output list snapshot, coverage, findings, exact anchors, and reasons; duration, cost, and color are later additions. Keep a plain text mode.
- Send only the requested format to stdout. Progress, diagnostics, and update information go to stderr. Respect noninteractive pipes, script-friendly timeouts, terminal cancellation, and an explicit quiet flag.
- Return a result even when a review is incomplete, including why, what was skipped, and which attempts exhausted budget. Downstream scripts can distinguish an empty result from a failed or partial one.
- Use one machine result schema across local and server modes, with a stable schema version and documented additive keys. Local `review` implements codes 0 complete below threshold, 1 complete with configured threshold reached, 2 invalid input/config, 3 incomplete or failed. `diff` uses normal success/failure codes independent of a review threshold.
- Scope all egress. Offline `diff` and local deterministic review work without an account. Show, before first model use, the selected provider and what source it receives. Allow opt-in patch/finding limits, request timeouts, and a local or self-hosted open-weight inference endpoint (never paid cloud requirements). Avoid ambient provider choice in CI.

## Acceptance checks

Test unstaged, staged, branch, rename, CRLF, deleted line, binary, empty, unborn, missing base, large patch, and unsupported cases. On canceled process and concurrent edits, assert that the index and checkout are unchanged, the snapshot is coherent or marked incomplete, and output is intelligible. In headless mode, verify exact JSON on stdout and error status on provider outage. Compare line anchors and policy results with the server on the same fixtures.

Pilot distribution starts with checksummed binaries for target operating systems, `--help`, an honest one-command quickstart, and CI examples. TUI, editor hooks, and agent plugins come after CLI semantics stabilize. [Roadmap](ROADMAP.md), [Evaluation](EVALUATION.md)
