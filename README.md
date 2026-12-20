# DiffOtter

DiffOtter is a proposed open-source code review project. Its first goal is to make the daily GitHub review workflow easier to scan and act on, with a local CLI that understands the same snapshots, findings, and rules.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/diffotter-logo-dark.svg">
  <img src="assets/diffotter-logo.svg" alt="" width="360">
</picture>

The current build is a local Go CLI for coherent Git snapshots, versioned review results, deterministic review checks, an optional explicit OpenAI-compatible review provider, repository policy with explainable suppressions, and SARIF output, plus a standard-library GitHub webhook ingress primitive and `webhook serve` command (signature verification, bounded handler, and durable file-backed delivery store). The GitHub App integration, worker, and publishing are not implemented yet.

## Project documents

| Document | What it covers |
| --- | --- |
| [Project name](docs/NAMING.md) | Selected name, CLI spelling, and initial collision checks |
| [Logo kit](assets/README.md) | Light and dark logos, monochrome artwork, favicons, and app icons. [Download ZIP](assets/diffotter-logo-kit.zip) |
| [Product requirements](docs/PRODUCT.md) | Daily workflows, priorities, and measurable ease-of-use requirements |
| [Competitive research](docs/COMPETITORS.md) | Mira, Kodus, CodeRabbit, Greptile, Qodo, Macroscope, and adjacent alternatives |
| [Roadmap](docs/ROADMAP.md) | Implementation sequence, milestones, estimates, dependencies, and exit gates |
| [Architecture](docs/ARCHITECTURE.md) | Data boundaries, review pipeline, result format, and proposed API |
| [GitHub integration spec](docs/GITHUB.md) | Setup, permissions, lifecycle events, publishing, and failure handling |
| [CLI specification](docs/CLI.md) | Command behavior, review scopes, output, and acceptance tests |
| [Evaluation plan](docs/EVALUATION.md) | Quality, usability, latency, cost, and migration benchmarks |
| [Deployment and operations plan](docs/OPERATIONS.md) | Self-hosting, privacy, failure recovery, and upgrades |
| [Contribution and release plan](CONTRIBUTING.md) | Proposed open-source license, provenance, community process, and releases |

## Local workflow

Requires Go 1.27+ and Git. Build and run from a checkout:

```sh
go build -o bin/diffotter ./cmd/diffotter
just check                     # format, vet, lint, tests, build

bin/diffotter diff                 # unstaged tracked changes
bin/diffotter diff --staged        # index against HEAD, including staged new files
bin/diffotter diff --base main     # committed HEAD against its merge base with main
bin/diffotter review               # offline deterministic review of unstaged changes
bin/diffotter review --staged --format json --fail-on warning
bin/diffotter review --base main --format markdown
bin/diffotter review --format sarif  # SARIF 2.1.0 for CI code scanning
bin/diffotter config validate      # validate .diffotter.json and show effective settings
bin/diffotter doctor               # local Git, policy, and provider diagnostics (offline)
bin/diffotter eval --manifest eval.json  # run an offline evaluation manifest
DIFFOTTER_GITHUB_WEBHOOK_SECRET=change-me bin/diffotter webhook serve --store .diffotter-deliveries
bin/diffotter worker --store .diffotter-deliveries
bin/diffotter version              # binary and supported result schema versions
bin/diffotter version --format json
```

- `diff` writes only the unified diff to stdout, including when redirected to a file. Diagnostics go to stderr.
- Exit codes: 0 success (including an empty diff), 2 invalid input or environment, 1 Git failure or an incomplete capture.
- Captures are read-only: optional locks, external diff drivers, and textconv are disabled. If the checkout or refs change during capture, the command emits no patch, explains the incomplete snapshot on stderr, and exits 1.
- `--staged` and `--base` are mutually exclusive. `--base` validates the ref locally and reports a fetch example when it is missing. Path filters follow `--`, for example `diffotter diff -- internal/cli`.
- `review` runs offline by default. It reports added merge-conflict markers, private-key blocks, and high-confidence provider/cloud token literals as `error` findings anchored to exact new-side lines. The default selector is unstaged tracked changes; `--staged` includes staged new files and `--base` uses merge-base semantics. `--format text|json|markdown|sarif` selects output and `--fail-on info|warning|error` controls the CI threshold. `sarif` emits SARIF 2.1.0 with one rule per finding category, validated locations, stable partial fingerprints, and `executionSuccessful: false` plus tool notifications when the result is not completed.
- Review exit codes: 0 completed below threshold, 1 completed with the threshold reached, 2 invalid input or configuration, 3 incomplete or failed review (including an incomplete capture or output failure). Incomplete, failed, and superseded states always use verdict `unknown` with explicit reasons so they cannot read as approval.
- A provider is opt-in only. Passing `--model` enables an OpenAI-compatible chat completions request to `--provider-url` or `DIFFOTTER_PROVIDER_URL`; `DIFFOTTER_PROVIDER_API_KEY` is sent as a bearer token when set and is never printed. Plain HTTP is accepted only on loopback hosts, redirects are rejected, and stderr prints the endpoint, model, attachment state, and patch size before the request. Per-run provider budgets are configurable: `--provider-timeout` (default 60s), `--max-patch-bytes` (default 128 KiB), and `--max-findings` (default 50). The response is capped at 2 MiB. Unsupported provider findings fail the run; unanchored evidence or exceeding a budget makes the result incomplete with explicit reasons.
- Policy is an optional JSON file named `.diffotter.json`, discovered from the working directory up to the repository root or passed with `--config <path>`. It accepts `schemaVersion` (must be 1), `failOn` (`none`, `info`, `warning`, or `error`), and `suppressions` (`category`, optional `path` pattern, required `reason`). Unknown keys are rejected. Suppressed findings move to `suppressed` with the matching reason, no longer affect the verdict or `--fail-on` exit code, and stay visible in every output format. A policy file changes the effective policy revision and run ID. `diffotter config validate` validates the file, lists unrecognized or disallowed keys, and prints the effective `failOn` with its source.
- The supported result schema is version 1 (`internal/review`), with completed and incomplete fixtures in `internal/review/testdata`. Validation rules, the local engine, and the Mira adapter evidence-loss boundary are in [Architecture](docs/ARCHITECTURE.md#implemented-result-contract).
- `diffotter doctor` checks local Git, worktree, policy, and provider configuration with text or JSON output, never prints the provider API key, and stays offline unless `--online` is passed; `--online` only dials the configured provider host without sending a request or credentials. Exit 0 means no failed checks, 1 means a failed check, 2 means invalid input.
- `diffotter eval --manifest <path>` runs an offline JSON manifest of pinned local Git cases (working-tree, staged, or base scope) through the deterministic engine and compares state, verdict, and expected findings. It reports matched, missed, unexpected, and errored cases explicitly with text or JSON output. Exit 0 means all cases passed, 1 means a case failed or errored, 2 means invalid input, manifest, or policy.
- `diffotter webhook serve --store <dir>` runs a local GitHub webhook ingress on `POST /v1/hooks/github` with `DIFFOTTER_GITHUB_WEBHOOK_SECRET` required. It verifies `X-Hub-Signature-256`, bounds the body (default 10 MiB), and records each delivery durably as a private file keyed by delivery ID before acknowledging (202 accepted, 200 duplicate). It makes no GitHub API calls or writes.
- `diffotter worker --store <dir>` reads stored deliveries from `--store` and classifies each into a review, ignore, or cancel action using the pull_request and installation lifecycle predicates, printing one line per delivery plus a summary. No GitHub API calls are made.
- `diffotter worker --store <dir>` reads stored deliveries from `--store` and classifies each into a review, ignore, or cancel action using the pull_request and installation lifecycle predicates, printing one line per delivery plus a summary. No GitHub API calls are made. Exit 0 clean shutdown, 1 listen or serve failure, 2 invalid input or configuration.

Limitations: untracked files are excluded, binary files appear only as `Binary files ... differ` and are marked skipped in snapshot metadata and review coverage, and submodule contents are not diffed. `--base` requires the merge base to be available locally, so shallow clones may need a fetch. Renames use Git's default similarity detection; heavily modified moves may appear as a delete plus an add. Deterministic checks are high-confidence line heuristics, not a full secret scanner. The provider protocol is a single non-streaming chat completion with a strict JSON response and no tools or retrieval. No full patch size cap or sparse-checkout handling exists yet for `diff`; review provider input is capped, but deterministic review and capture remain bounded only by available memory. Webhook ingress verifies and stores deliveries; `diffotter worker --store <dir>` consumes them and classifies each into a review, ignore, or cancel action. No GitHub App, API client, or publishing integration exists yet. See the [CLI specification](docs/CLI.md#local-implementation) for flags and behavior and the [roadmap](docs/ROADMAP.md) for what comes next.

## License

DiffOtter is published under the [Apache License 2.0](LICENSE).
