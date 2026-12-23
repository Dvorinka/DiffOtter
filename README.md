# DiffOtter

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/diffotter-logo-dark.svg">
  <img src="assets/diffotter-logo.svg" alt="DiffOtter" width="320">
</picture>

DiffOtter is an open-source, self-hostable code review tool for local Git changes, offline patch triage, and read-only GitHub shadow reviews. One Go binary ships the CLI, deterministic and AST analyzers, policy validator, webhook ingress, continuous worker, HTTP API (OpenAPI 3.0.3 v1.0.0), and an embedded React 19 Review Desk web UI.

- **100% open source, never paid:** Apache-2.0 licensed, self-hosted and local-first, with zero paid tiers, zero hosted lock-in, and zero paid API requirements (optional local/self-hosted open-weight models via Ollama, vLLM, or llama.cpp over OpenAI-compatible HTTP).
- **Offline by default:** zero outbound source egress unless you explicitly opt in to a local/self-hosted OpenAI-compatible endpoint or GitHub App credentials.
- **Evidence-linked findings:** every finding is anchored to exact visible lines on the captured commit pair; incomplete captures never read as clean approval.
- **Shadow-mode safe:** GitHub publishing is disabled by default (`repositories.publish_enabled = false`) and fails closed so Mira remains the sole live publisher during shadow evaluation.

**Project status:** [v1.0.0](https://github.com/Dvorinka/DiffOtter/releases/tag/v1.0.0) is published. Local review and self-hosted shadow mode are available. The [roadmap](docs/ROADMAP.md#remaining-execution-order) tracks release-channel hardening, live sandbox acceptance, team authorization, and publishing promotion. Pin the explicit release rather than GitHub or GHCR `latest`. The current browser token is for a trusted instance operator, not independent team members.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/review-desk-dark.png">
  <img src="docs/screenshots/review-desk-light.png" alt="DiffOtter Review Desk showing the whole change as one ribbon of files with findings marked on it, above a syntax-highlighted diff with a finding stitched under its line" width="100%">
</picture>

## Interface overview

| Review Inbox | Offline Patch Workbench |
| --- | --- |
| ![DiffOtter Review Inbox grouped by who acts next: needs you, waiting on the machine, settled](docs/screenshots/inbox-overview-light.png) | ![DiffOtter Patch Workbench analyzing a Go AST preset offline with its findings marked on the file ribbon](docs/screenshots/patch-workbench-light.png) |

| Guided Instance Setup | Review Desk on a phone |
| --- | --- |
| ![DiffOtter Setup page configuring provider chain, GitHub App, Postgres DSN, retention hygiene, and live verification](docs/screenshots/setup-light.png) | ![The Review Desk on a phone: reading a file, deciding a finding by swiping its card, and the files as a river](docs/screenshots/review-desk-phone.png) |

## Quickstart (30 seconds)

Requires Go (see [go.mod](go.mod)) and Git. Build from source:

```sh
go build -o bin/diffotter ./cmd/diffotter
bin/diffotter init                           # generate & validate .diffotter.json (standard or strict preset)
bin/diffotter config validate
bin/diffotter review --staged --format text   # offline deterministic + Go AST + file-aware checks
bin/diffotter review --staged --format prompt # remediation brief with repository text marked as untrusted
bin/diffotter review --base main --format sarif > diffotter.sarif
```

Launch the embedded web UI directly from the single binary (no separate Node server needed at runtime):

```sh
bin/diffotter ui --local --listen 127.0.0.1:8080  # review your working tree, staged changes, or merge-base live
bin/diffotter ui --demo --listen 127.0.0.1:8080   # explore all 9 inbox states with synthetic sample data
bin/diffotter migrate --dsn "$DIFFOTTER_DSN"    # apply embedded Postgres migrations (0001..0010)
bin/diffotter api serve --dsn "$DIFFOTTER_DSN"  # Postgres-backed API and Review Desk (add --auto-migrate if desired)
bin/diffotter worker --dsn "$DIFFOTTER_DSN" --watch --poll-interval 2s
bin/diffotter retention prune --dsn "$DIFFOTTER_DSN" --older-than 30d # dry-run default; add --apply to delete
bin/diffotter retention export --repo owner/repo --dsn "$DIFFOTTER_DSN" # scoped JSON audit bundle
bin/diffotter completion bash                   # bash, zsh, or fish shell completions
bin/diffotter review --pr owner/repo#42         # submit/view PR review via configured API
```

Key UI capabilities:
- **Review Inbox:** snapshots grouped by who acts next with PR titles, authors, branches, and GitHub links, each with its outcome written as a sentence, mini-ribbons loaded from `/pulls` without an N*3 waterfall, silent 4s polling on pending runs, a quick peek (`Space`), Card / Compact rows, keyboard triage (`j`/`k`/`Enter`/`r`), and a `/` or `Cmd+K` jump palette.
- **Review Desk:** the current, a ribbon with one segment per file sized by lines changed, filled as you read and hatched where nothing was checked, with every finding marked in place. Per-file continuity highlights unchanged prior-reviewed files (`Carry over unchanged`) and changed files. Unified and split diffs with syntax and intraline highlighting, in-file search (with Split-view match highlights and prev/next navigation), a large-file render guard for huge diffs, collapse-all hunks (multi-hunk files), findings stitched under their line with `Accept` / `Dismiss` / `Resolve` and `Copy fix prompt`, a deck that shows one finding at a time (swipe or arrow keys, with undo), a phone layout built for one thumb, links to a file or finding, focus mode, an interactive change flow diagram, notes, a 4-gate Publish preview sheet, and authenticated SARIF / Markdown / JSON / Agent prompt downloads.
- **Patch Workbench:** stateless offline playground (`POST /v1/review/patch`) with 4 curated presets (`Go service`, `CI and Docker`, `Web and SQL`, `Python and CORS`), `.patch`/`.diff` upload, optional inline policy JSON, live Change Flow map, and Markdown/SARIF/JSON/Agent prompt downloads.
- **Digest, Installations, Policy, Setup & Pilot Lab:** workspace rollup of runs and decisions, GitHub App permission health, per-repo publish opt-in toggles, per-repo typed-confirmation data deletion, redacted recent webhook deliveries, a copyable least-privilege GitHub App manifest, strict v1 policy validator + hierarchy waterfall + opt-in learned rules, guided Setup with live verification and retention pruning, an in-browser paired ledger comparator backed by `internal/pilot`, and a Riverbed Sign-in screen when `DIFFOTTER_API_TOKEN` is set.
- **Production hardening (v1.0.0):** unauthenticated `/v1/readyz` readiness probes on both API and webhook listeners (checking Postgres and pending migrations), auth-gated Prometheus `/v1/metrics`, `--log-format text|json|off` structured path-only request logging, and strict HTTP security headers including `script-src 'self'` CSP with external `/theme-init.js`.

## Native offline analyzers (28 checks)

All 28 built-in checks execute locally inside the Go binary with zero network egress and zero model spend:

| Scope | Checks covered |
| --- | --- |
| `line` | Merge conflict markers, core secret literals & PEM keys, extended package/VCS tokens & non-loopback HTTP/Postgres URL passwords, TLS verification bypass (`InsecureSkipVerify`, `rejectUnauthorized: false`, `verify=False`), React `dangerouslySetInnerHTML`, world-writable permissions (`0777`), debug leftovers |
| `go-ast` | `defer` inside loops, SQL string concatenation / `fmt.Sprintf`, `http.Client{}` / `http.ListenAndServe` without timeout, empty `if err != nil {}` branches, `context.Background()`/`TODO()` inside request handlers, `time.After()` inside loops, unchecked `rows.Err()` after `rows.Next()`, weak TLS `MinVersion` (`SSL30`/`TLS10`/`TLS11`), `exec.Command` shell concatenation (Go stdlib `go/parser` + `go/ast`) |
| `workflow` | Unpinned GitHub Actions `uses:` references, PR/issue/comment expression injection in `run:` blocks, `permissions: write-all` |
| Dockerfile | `:latest` base images, `USER root`, piped remote script execution (`curl|sh`) |
| `k8s` | `privileged: true` and `allowPrivilegeEscalation: true` in non-workflow YAML manifests |
| `sql` | Destructive up-only migration statements (`DROP TABLE`, `TRUNCATE`, unfiltered `DELETE`), ignoring `-- +goose Down` |
| `js-ts` | `eval()`, `new Function()`, raw `innerHTML` assignment, shell `exec` template interpolation, SQL template literal interpolation |
| `rust` | `format!` SQL query interpolation (excluding `*_test.rs`) |
| `python` | `subprocess` with `shell=True`, unsafe `yaml.load()`, `pickle.load()`/`loads()`, bare `except:` blocks |
| `http` | Wildcard CORS `Access-Control-Allow-Origin: *` combined with credentials enabled |

## GitHub Actions CI & SARIF 2.1.0

```yaml
- name: Run DiffOtter review
  id: diffotter
  env:
    BASE_REF: ${{ github.base_ref }}
  run: |
    status=0
    ./diffotter review --base "origin/$BASE_REF" --format sarif > diffotter.sarif || status=$?
    if [ -s diffotter.sarif ]; then
      echo "sarif=true" >> "$GITHUB_OUTPUT"
    fi
    exit "$status"

- name: Upload SARIF report
  if: ${{ !cancelled() && steps.diffotter.outputs.sarif == 'true' }}
  uses: github/codeql-action/upload-sarif@v3
  with:
    sarif_file: diffotter.sarif
```

Use the snippet in a pull-request workflow after fetching the base ref. `diffotter review` exits `0` below threshold, `1` when active findings meet or exceed `--fail-on`, `2` on invalid input/policy, and `3` on incomplete capture or provider failure.

## Self-hosting with Docker Compose

Containerized artifacts live in [Dockerfile](Dockerfile), [docker-compose.yml](docker-compose.yml), and [.env.example](.env.example). Create an environment file from the template, without replacing an existing one. Set a private `POSTGRES_PASSWORD` and `DIFFOTTER_API_TOKEN`, and restrict access to the API's published port before starting:

```sh
docker compose up --build
```

The default stack serves Postgres 17 plus the API and embedded Review Desk. Use `docker compose --profile shadow up --build` for configured webhook ingress and a continuous worker. See [Operations](docs/OPERATIONS.md#embedded-review-desk-ui-and-docker-compose) for TLS, settings and digest pins, and [Contributing](CONTRIBUTING.md#release-distribution) for archive and provenance verification.

## Documentation & community

| Document | Purpose |
| --- | --- |
| [Project map](docs/PROJECT_MAP.md) | Package layout, data flows, and test ownership |
| [CLI reference](docs/CLI.md) | Commands, flags, policy v1 contract, and exit codes |
| [Architecture](docs/ARCHITECTURE.md) | Result schema, anchoring, and shadow-mode boundaries |
| [Operations](docs/OPERATIONS.md) | Postgres setup, migrations, integration tests, and troubleshooting |
| [GitHub integration](docs/GITHUB.md) | Webhook lifecycle, permissions, and gated publishing |
| [Roadmap](docs/ROADMAP.md), [Handoff](docs/HANDOFF.md) & [Completion brief](docs/COMPLETION.md) | What shipped, remaining gates, and implementation instructions |
| [Evaluation](docs/EVALUATION.md) & [Competitors](docs/COMPETITORS.md) | Offline eval manifests, pilot harness, and benchmarks |
| [Contributing](CONTRIBUTING.md) & [Code of Conduct](CODE_OF_CONDUCT.md) | Development workflow, checks, and community standards |
| [Security Policy](SECURITY.md) & [Changelog](CHANGELOG.md) | Private reporting, zero-egress boundaries, and release notes |
| [Brand kit](assets/README.md) & [Naming](docs/NAMING.md) | Approved DiffOtter artwork, icons, and usage rules |

DiffOtter is published under the [Apache License 2.0](LICENSE).
