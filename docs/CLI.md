# CLI specification

The CLI should be useful from an ordinary checkout before a GitHub App is installed. Commands below are proposed interfaces. The first release is scoped to `diff`, a versioned snapshot, and a fixture-backed review result. Publish model-backed review commands once the engine and output contract pass their gates.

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

## User-facing and machine output

- Support a compact terminal summary, JSON, Markdown, and later SARIF for CI. Human output lists snapshot, coverage, highest-severity findings and exact anchors, duration, and optional cost. Keep a plain text mode and treat color as optional.
- Send only the requested format to stdout. Progress, diagnostics, and update information go to stderr. Respect noninteractive pipes, script-friendly timeouts, terminal cancellation, and an explicit quiet flag.
- Return a result even when a review is incomplete, including why, what was skipped, and which attempts exhausted budget. Downstream scripts can distinguish an empty result from a failed or partial one.
- Use one machine result schema across local and server modes, with a stable schema version and documented additive keys. `review` proposes codes 0 complete below threshold, 1 complete with configured threshold reached, 2 invalid input/config, 3 incomplete or failed. `diff` uses normal success/failure codes independent of a review threshold.
- Scope all egress. Offline `diff` and local deterministic review work without an account. Show, before first model use, the selected provider and what source it receives. Allow opt-in billing limits, request timeouts, and a local inference endpoint. Avoid ambient provider choice in CI.

## Acceptance checks

Test unstaged, staged, branch, rename, CRLF, deleted line, binary, empty, unborn, missing base, large patch, and unsupported cases. On canceled process and concurrent edits, assert that the index and checkout are unchanged, the snapshot is coherent or marked incomplete, and output is intelligible. In headless mode, verify exact JSON on stdout and error status on provider outage. Compare line anchors and policy results with the server on the same fixtures.

Pilot distribution starts with checksummed binaries for target operating systems, `--help`, an honest one-command quickstart, and CI examples. TUI, editor hooks, and agent plugins come after CLI semantics stabilize. [Roadmap](ROADMAP.md), [Evaluation](EVALUATION.md)
