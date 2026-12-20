# CLI specification

The CLI should be useful from an ordinary checkout before a GitHub App is installed. `diff` and `version` are implemented for the 0.1 local foundation; the other commands below remain proposed. The first release is scoped to `diff`, a versioned snapshot, and a fixture-backed review result. Publish model-backed review commands once the engine and output contract pass their gates.

## Commands and scopes

| Command | Behavior |
| --- | --- |
| `diffotter diff` | Write a unified diff of unstaged tracked changes to stdout. Return success with empty stdout when there are no changes |
| `diffotter diff --staged` | Read the index against HEAD, including staged new files. Handle the unborn branch explicitly |
| `diffotter diff --base main` | Compare committed HEAD to its merge base with the validated local ref. State what is included and how to fetch a missing base ref |
| `diffotter review --working-tree` | Review a bounded, coherent capture of the working-tree changes and matching source context. Mark the result stale if the files change before review finishes |
| `diffotter review --staged` | Read the index consistently and use the indexed version of changed files for evidence |
| `diffotter review --base main` | Read committed source at HEAD and use the same merge-base semantics as `diff` |
| `diffotter review --pr URL` | Submit a review of a scoped repository via the configured DiffOtter instance, returning base/head and run ID. Publishing is a separate authorized operation |
| `diffotter status RUN_ID` | Read run state and delivery diagnostics from the configured instance |
| `diffotter doctor` | Identify missing Git/provider configuration and connectivity issues, with opt-in online checks and redacted diagnostics |
| `diffotter config validate` | Validate policy, report effective precedence with sources, and explain unrecognized or disallowed keys |
| `diffotter version` | Report the binary version and supported result schema versions |

Require mutually exclusive selectors. Default `review` to the unstaged tracked scope and print it in interactive output. Document limitations for submodules, binaries, untracked files, shallow clones, renames, initial commits, sparse working trees, and detached HEAD. Start with tracked files and explicit staged additions. Add untracked files only by explicit inclusion. Resolve and print the effective scope for every run. Take commits and paths as arguments to Git, with no shell interpolation.

## Local 0.1 implementation

`diffotter diff` and `diffotter version` are implemented. `review`, `status`, `doctor`, and `config validate` remain proposed.

- `diff` captures unstaged tracked changes; `--staged` captures the index against HEAD, including staged new files on an unborn branch; `--base <ref>` captures committed HEAD against its merge base with the locally resolved ref. `--staged` and `--base` are mutually exclusive. Path filters follow `--` and are passed to Git as pathspec arguments without a shell.
- The snapshot model records source, mode, repository root, base and head commits, a SHA-256 patch digest, completeness, incomplete reasons, and per-file status and line counts. Working tree and staged snapshots on an unborn branch use the empty tree `4b825dc642cb6eb9a060e54bf8d69288fbee4904` as base and leave head empty.
- Patch output uses fixed Git flags (`--no-color --no-ext-diff --no-textconv --no-relative --full-index --unified=3 --submodule=short --ignore-submodules=none --find-renames --diff-algorithm=myers`) so user diff configuration does not change bytes. Captures run with `--no-optional-locks` and `GIT_OPTIONAL_LOCKS=0`. The index and working tree are never modified.
- `diff` buffers the patch, re-reads it after collecting file metadata, then re-resolves HEAD and, for `--base`, the base ref and merge base. Any change marks the snapshot incomplete; `diff` prints the reasons to stderr, emits nothing on stdout, and exits 1.
- Exit codes for `diff`: 0 success (empty stdout and stderr when clean), 2 invalid input or environment (bad flags, conflicting selectors, empty or missing base ref, unborn HEAD with `--base`, unrelated histories, not a Git work tree), 1 Git failure or incomplete capture. Missing base refs report a `git fetch` example on stderr. `--base` covers commits up to HEAD only; uncommitted changes are excluded.
- `version` prints the binary version and supported result schema version. `--format json` emits `{"version":"...","resultSchemaVersions":[1]}`. Set the version at build time with `-ldflags "-X github.com/Dvorinka/DiffOtter/internal/cli.Version=<version>"`.
- Help is available through `diffotter help`, `diffotter help diff`, and `diffotter diff --help`. Unknown commands, flags, and extra `version` arguments exit 2.

Limitations for 0.1:

| Area | Behavior |
| --- | --- |
| Untracked files | Excluded from every mode. Stage new files and use `--staged` to include them |
| Binary files | Patch contains `Binary files ... differ`. Snapshot metadata marks the file skipped with reason `binary` |
| Submodules | Submodule working trees are not traversed. The diff reports gitlink pointer changes and dirty markers from Git |
| Renames and copies | Git rename detection is enabled at the default threshold; a heavily modified move may appear as a delete plus an add |
| Initial commit and unborn HEAD | `diff` and `diff --staged` compare against the empty tree. `--base` rejects an unborn HEAD with exit 2 |
| Missing base and shallow clones | `--base` validates only local refs and fails with a fetch hint when the ref or merge base is absent. Fetch enough history for the merge base |
| Detached HEAD | Supported. Snapshot head and base are commit IDs; branch names are not recorded |
| Sparse working trees | No special handling; scope is whatever Git compares in the current checkout |
| Subdirectory | Running from a subdirectory still covers the whole checkout. Path filters are interpreted by Git relative to the current directory; snapshot paths and patch paths stay repository-relative |
| Large patches | Buffered in memory with no configurable cap yet. Mid-capture edits mark the snapshot incomplete |
| CRLF and encodings | Bytes and CRLF line endings are preserved; Git attributes still apply to line-ending normalization |

Review result validation and machine-output invariants are in [Architecture](ARCHITECTURE.md#implemented-result-contract).

## User-facing and machine output

- Support a compact terminal summary, JSON, Markdown, and later SARIF for CI. Human output lists snapshot, coverage, highest-severity findings and exact anchors, duration, and optional cost. Keep a plain text mode and treat color as optional.
- Send only the requested format to stdout. Progress, diagnostics, and update information go to stderr. Respect noninteractive pipes, script-friendly timeouts, terminal cancellation, and an explicit quiet flag.
- Return a result even when a review is incomplete, including why, what was skipped, and which attempts exhausted budget. Downstream scripts can distinguish an empty result from a failed or partial one.
- Use one machine result schema across local and server modes, with a stable schema version and documented additive keys. `review` proposes codes 0 complete below threshold, 1 complete with configured threshold reached, 2 invalid input/config, 3 incomplete or failed. `diff` uses normal success/failure codes independent of a review threshold.
- Scope all egress. Offline `diff` and local deterministic review work without an account. Show, before first model use, the selected provider and what source it receives. Allow opt-in billing limits, request timeouts, and a local inference endpoint. Avoid ambient provider choice in CI.

## Acceptance checks

Test unstaged, staged, branch, rename, CRLF, deleted line, binary, empty, unborn, missing base, large patch, and unsupported cases. On canceled process and concurrent edits, assert that the index and checkout are unchanged, the snapshot is coherent or marked incomplete, and output is intelligible. In headless mode, verify exact JSON on stdout and error status on provider outage. Compare line anchors and policy results with the server on the same fixtures.

Pilot distribution starts with checksummed binaries for target operating systems, `--help`, an honest one-command quickstart, and CI examples. TUI, editor hooks, and agent plugins come after CLI semantics stabilize. [Roadmap](ROADMAP.md), [Evaluation](EVALUATION.md)
