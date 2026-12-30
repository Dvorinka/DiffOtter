<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/diffotter-logo-dark.svg">
    <img src="assets/diffotter-logo.svg" alt="DiffOtter" width="320">
  </picture>

  <p><strong>The open-source, self-hosted CodeRabbit alternative.</strong></p>

  <p>One Go binary ships the CLI, 44 offline deterministic and AST analyzers, multi-forge shadow webhooks, Postgres team/SSO/SCIM/audit storage, OpenAPI 3.0.3 API, and an embedded React 19 Riverbed Review Desk.</p>

  <p>
    <a href="LICENSE"><img src="assets/badges/license-apache-2.0.svg" alt="Apache-2.0 License"></a>
    <a href="go.mod"><img src="assets/badges/go-single-binary.svg" alt="Single Go Binary"></a>
    <a href="api/openapi.yaml"><img src="assets/badges/openapi-3.0.3.svg" alt="OpenAPI 3.0.3"></a>
    <a href="docs/OPERATIONS.md#air-gap-operation-egress-audit-and-residency"><img src="assets/badges/egress-zero-by-default.svg" alt="Zero egress by default"></a>
    <a href="docs/GITHUB.md"><img src="assets/badges/mode-shadow-safe.svg" alt="Shadow safe by default"></a>
  </p>
</div>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/showcase-hero-dark.png">
  <img src="docs/screenshots/showcase-hero-light.png" alt="DiffOtter Riverbed Review Desk with file ribbon, stitched line-anchored evidence, and mobile Decide swipe deck" width="100%">
</picture>

---

## Why DiffOtter

- **100% open source, permanently free:** Apache-2.0 licensed, self-hosted, and local-first. Zero paid tiers, zero per-seat SaaS lock-in, and zero required cloud APIs. Optional primary model review works with any operator-configured OpenAI-compatible endpoint, including local or self-hosted open-weight servers (Ollama, vLLM, llama.cpp), a self-hosted proxy, or OpenRouter with your own credentials. An optional advisory-only supporting decision model can use OpenRouter Jev/TypeSafe (`typesafe/jev-1.14`) or any Decisions-compatible endpoint; its assessments never suppress findings, change severity, or change verdicts. Automated tests and CI stay 100% offline/loopback with synthetic fixtures.
- **Zero outbound egress by default:** Local capture, review, Patch Workbench, and `ui --local`/`--demo` make zero external requests. Every outbound integration (forge APIs, model endpoints, the supporting decision model, OIDC, publishing) is opt-in, unset by default, and audited by `diffotter doctor --offline` and `GET /v1/system/sovereignty` (`SovereigntyPanel` in Setup and Settings Studio).
- **Evidence-linked, fail-closed reviews:** Every finding is anchored to exact visible lines on the captured base/head commit pair. Truncated, collapsed, oversized, or stale captures never render as clean approval.
- **Shadow-mode safe:** Publishing is disabled globally and per repository by default (`repositories.publish_enabled = false`). Previewing renders through the exact same deterministic body builder (`publish.BuildReviewBody`) as live publication: conclusion-first and worst-first with one callout for risk and coverage gaps, code excerpts and exact-commit links on findings, one-click fixes a person commits, native change-map drilldown, and an optional operator-hosted hero illustration that falls back to complete text-only output when images are off.

**Project status:** [v3.2.0](https://github.com/Dvorinka/DiffOtter/releases/tag/v3.2.0) is the current stable release line (see GitHub Releases for Linux/macOS amd64+arm64 and Windows amd64 archives, checksums, CycloneDX SBOM, provenance, and multi-arch GHCR images). Current source completes R10-04, R02-04c, R02-04d, R04-02a, R05-06, R04-01a, 1.x (`R11-01`..`R11-10`), 2.x (`R20-01`..`R20-06`), `R30-01`..`R30-21`, `R40-01`..`R40-08`, `R41-01`..`R41-16` and `R42-01`..`R42-08` on fixtures, disposable Postgres and automated browser QA. Live forge-account runs, independent accessibility cohort review, and shadow soak remain explicit external gates in the [roadmap](docs/ROADMAP.md#external-gates).

## Open-source CodeRabbit alternative

DiffOtter brings a CodeRabbit-class review loop to infrastructure you control, while keeping shipped behavior distinct from the roadmap and external live gates. It is an original Apache-2.0 implementation, not a fork of CodeRabbit or any other review product; no copied application code, prompts or proprietary assets are included.

| Review loop capability | Status in source |
| --- | --- |
| Line-anchored inline findings | **Shipped:** exact visible old/new lines on the captured base/head pair; incomplete captures never read clean |
| Deterministic fix suggestions | **Shipped (R30-01/R40-03/R41-13):** opt-in (`suggestions.enabled`) validated unified diff hunks for 14 deterministic rules across debug leftovers, TLS bypass, Python exceptions/safety, world-writable permissions, Kubernetes settings, GitHub Actions permissions/target checkout, unsafe YAML/postMessage/weak hashes, weak TLS versions, SQL DROP IF EXISTS, and requests timeouts; human-applied only or applied atomically by opt-in automatic fix PRs; persisted in migration 0020 |
| PR summary and walkthrough | **Shipped (R30-02/R41-14):** shared `publish.BuildReviewBody` renders byte-identical preview and live review bodies and inline comments: human conclusion and reviewed short SHA, one state-colored callout for risk, coverage and test gaps, worst-first findings with IDs, safe pinned source links and code excerpts, exact-match one-click suggestion blocks, change map with native details drilldown, escaped bounded balanced markup, one final marker, and optional state-aware hero artwork, brand charts and scorecard, plus a collapsed JSON agent view, via operator-hosted `output.appearance.heroImageBaseUrl` |
| PR comment commands | **Shipped (R30-03):** authorized `/diffotter` and `@diffotter` commands (`review`, `rerun`, `explain`, `summarize`, `why`, `help`); query replies answer deterministically from stored evidence for the exact current head, and `/diffotter help` returns the command guide. See [PR commands and help](docs/PR_COMMANDS.md); fuzz-tested bounded parser and migration 0021 reply tracking |
| Review profiles | **Shipped (R30-05):** opt-in `quiet`/`chill`/`assertive` profiles with `failOn`/`minSeverity` thresholds, explicit overrides, per-setting sources in `config validate` and `/v1/policy/explain`, Policy UI, and `init --profile`; no profile leaves existing policy precedence unchanged |
| Output customization | **Shipped (R30-09/R41-14/R50-19):** a [Review look](docs/GITHUB.md#review-looks) page with six ready looks, own saved looks and a live preview; opt-in policy `output` section toggles, tone/language/formatting guidance, validated PR/inline placeholder templates, path-glob instructions and `appearance` options for hero artwork, code excerpts, one-click suggestions, charts, label frames and the JSON agent view; exact custom preview API/UI, default output unchanged when unconfigured |
| External SARIF ingestion | **Shipped (R30-04):** opt-in `--sarif-in` on `review` and `worker`, bounded SARIF 2.1.0 parser, deterministic dedup and line anchoring, explicit unanchored reasons persisted in migration 0022; DiffOtter never executes tools named in SARIF |
| Digest trends | **Shipped (R30-06):** bounded `from`/`to` workspace digest range filter, daily run/finding/disposition/coverage/skipped trends shared by Postgres and fallback, accessible Digest UI chart/table, empty states, no per-person rankings |
| Docstring suggestions | **Shipped (R30-07):** opt-in Go AST deterministic docstring templates as validated insertion diff hunks in JSON/text/Markdown/prompt/export output, persisted in migration 0023; human approval only, no file edits/commits |
| Built-in static analysis | **Shipped:** 44 offline deterministic, Go AST, workflow, Dockerfile, Kubernetes, SQL, JS/TS, Rust, Python, and HTTP checks; 14 deterministic fix-suggestion rules; 32-case synthetic quality corpus; SARIF 2.1.0 export and CI threshold exits |
| Multi-forge shadow coverage | **Shipped (fixture-proven):** GitHub and GitHub Enterprise Server (`/api/v3`), GitLab (gitlab.com and self-managed), Forgejo, Bitbucket Cloud, and Azure DevOps Repositories behind `internal/forge`. Live account checks remain external |
| Policy, learnings, and issue context | **Shipped:** strict v1 policy, hierarchy waterfall, presets, dispositions, opt-in learned rules, bounded same-repo issue context, and opt-in cross-repo context (R11-08) |
| Team access, SSO, SCIM, and audit | **Shipped:** opt-in team mode with scoped `read`/`review`/`operate` principals, OIDC PKCE S256 SSO (R20-01), isolated SCIM 2.0 provisioning (R20-02), and append-only operator audit log (R20-03) |
| Cost, handoff, impact, and air-gap | **Shipped:** local editor links (R11-06), usage/cost JSON & formula-neutralised CSV export (R11-07), tamper-evident supervised handoff bundles (R11-09), `diffotter impact` & `release-notes` (R20-06), `doctor --offline`, offline installer, and per-workspace retention (R20-04) |
| Scale and Kubernetes | **Shipped (local kind & bench):** 1/2/4-worker 1,000-delivery benchmark and plain `deploy/k8s/` manifests verified on local kind (R20-05) |
| Auto-customization and effective config | **Shipped (R30-10):** bounded read-only repo inspection suggests profile/path instructions/docstrings and guideline detections with digests/refusals; `config suggest\|explain`, loopback-only suggestion preview/apply with confirmation and audit, Policy Suggestions tab |
| Merge risk and pre-merge checks | **Shipped (R30-11):** deterministic Level 1-5 merge risk with reasons; 8 configurable off/warning/error check kinds over stored facts only; migration 0024 persistence; rerun/ignore with verified actor audit; incomplete never low or clean |
| Change stack and impact | **Shipped (R30-12):** ordered review layers grouping every changed file once, bounded Go/OpenAPI/migration/config/security/blast-radius impact, honest not_analysed states, keyboard Change stack navigator and Explain Change panel |
| Security posture dashboard | **Shipped (R30-13):** workspace/repository severity distribution, scan coverage and unscanned state, top rules/files, aging buckets, SBOM/dependency status, accessible chart/table fallback and explicit empty state; no per-person ranking |
| Local verification scenarios | **Shipped (R30-14):** opt-in strict config with executable allowlist, direct argv (no shell), timeout/output caps, redaction, base/head recheck and deterministic evidence via `diffotter verify suggest\|run`; network off by default |
| Finishing-touch recipes | **Shipped (R30-15):** opt-in named recipes emit reviewable patches or supervised prompts persisted in migration 0025, included in exports/handoff/custom body and Review Desk copy/download; no apply/exec/commit path |
| Grounded review Q&A | **Shipped (R30-16):** `POST /v1/runs/{runId}/ask` and Ask drawer answer strictly from stored facts with citations, explicit refusals, stale-head no-leak pins, zero mutations and bounded questions/history |
| Parcelot bridge and signed outbox | **Shipped (R30-17):** opt-in bounded Parcelot SARIF/dependency import (pinned HTTPS or file) and HMAC-signed outbound webhook outbox in migration 0026 with backoff/dead-letter; unset means zero egress |
| Review Settings Studio | **Shipped (R30-18):** per-setting effective values/sources, scoped policy overrides in migration 0027, retention, redacted connected tools, exact shared-renderer preview, validation and audit; existing Policy/Setup pages remain |
| Triage and risk queue | **Shipped (R30-19):** bounded deterministic read-only queue ranked by merge risk, checks, coverage, stale head and age with weighted why-rank reasons, filters and saved views in migration 0028; no per-person ranking or auto-merge |
| Task-shaped CLI, MCP and Connect surface (R42) | **Shipped:** `diffotter login`/profiles with token from env or stdin only, `--json` noun/verb commands covering 77 non-excluded API operations (95 route operations total with 18 documented exclusions enforced in CI by [API_COVERAGE.md](docs/API_COVERAGE.md)), `events watch`/`runs watch` streaming, `--yes`/`--dry-run` guards, `mcp install <claude\|codex\|cursor\|opencode\|vscode>` sanitized entry-only preview-and-merge (old config/secrets never printed), and a task-shaped 28-tool MCP server over stdio and authenticated Streamable HTTP `POST /v1/mcp` (legacy six tool names kept as aliases, annotations, resources, prompts, pagination/continuation, untrusted-data markers). Scoped agent tokens default read-only with opt-in `review`/`operate`, workspace isolation, audit identity on writes, and a Connect page for token creation, config snippets and last-connected timestamps. MCP `tools/call` returns the negotiated `CallToolResult` contract (text JSON plus `structuredContent` on `2025-06-18`), protocol and tool errors are distinguished, and single-workspace workspace-wide tokens default to that workspace while multi-workspace or repository-only tokens require explicit selection. Generated [cli.md](docs/cli.md), [mcp.md](docs/mcp.md) and [llms.txt](llms.txt). See [docs/mcp.md](docs/mcp.md) |
| Local-first workflows and streaming (R40) | **Shipped:** marker-delimited idempotent `diffotter hook install\|uninstall\|status` offline pre-commit/pre-push hooks (foreign hooks refused unless `--force`); corrupt local state `.bak` quarantine and redacted persistence errors; stdlib workspace-scoped SSE `GET /v1/events/stream` with exponential-backoff fallback and opt-in local checkout auto-refresh (Postgres LISTEN/NOTIFY bridges worker events); atomic single-query Postgres delivery claim CTE + partial claim indexes + PR-scoped snapshot metadata index (migration 0029) |
| Deeper offline review (R40) | **Shipped:** 44 native analyzers, 14 deterministic fix-suggestion rules verified with `git apply --check`, 32-case synthetic quality corpus, Riverbed batch triage with audit, policy-diff Workbench comparison, clean-tree Staged/Base switcher, hunk keyboard navigation and clustered RiverBank marks |
| Review continuity and hardening (R41) | **Shipped:** bounded snapshot-to-snapshot "since last look" comparison API and Review Desk panel (file/line deltas plus new and gone findings, explicit unavailable states); keyboard `w` "Why this finding" evidence card; redirect-refusing forge/App/setup/API clients; prompt-marker defusal for hostile diffs; concurrent migration 0029 indexes; large-file line-bounded Review Desk previews (400-line preview, 5k-line first file 1,676 -> 525 ms); buffered worker notifications (11 -> 7 SQL statements per delivery); resource-split API types/handlers; complete external dependency inventory with no-Postgres local zero-egress proof |
| Supporting decision model (optional, advisory only; R41-10) | **Shipped:** `/v1/decisions` client in [internal/jev](internal/jev) for OpenRouter Jev (`typesafe/jev-1.14`) or custom Decisions-compatible endpoints; prompt-injection-defused bounded finding excerpts, batch size 6, max 24 findings, 1 MiB response cap, redirect refusal, strict ZDR default on OpenRouter, provider allowlist fail-closed before any HTTP call, host-isolated key reuse, TTL cache that never caches refusals, guaranteed categorical redacted errors; exact OpenRouter `usage.cost` USD persisted to run usage; migration 0030 `findings.support` / `runs.support_summary`; API/OpenAPI/TS, Setup panel, Review Desk advisory badges and details, doctor/setup/completions/env/docker-compose coverage. Assessments never suppress findings, change severity, or change verdicts; deterministic review and publishing defaults are unchanged |
| Automatic fix pull requests (R41-12/R41-13) | **Shipped:** when global and repository publishing opt-in are enabled, DiffOtter applies non-conflicting deterministic suggestions per file atomically from one common base and opens a pull request against the original branch (`autoFixPr`, default on; `DIFFOTTER_AUTO_FIX_PR=true`), independently of auto-publish mode. Retries/concurrent workers reconcile through a durable `publish_intents` row with migration 0031 `fix_pr` mode; branch names are restricted to valid diffotter namespaced refs, pre-write validation checks live head/ref/file paths, and fix-PR failures never fail the review. Conflicts are named honestly in the PR body (`## Conflicts`); GitHub App Contents: write and Pull requests: write are required; never merges or approves |
| Free-only provider routing tree (R41-11/R41-13) | **Shipped:** operator-defined DFS fallback tree (`providerRoutes`, up to 256 routes) with endpoint and credential-origin inheritance, `providerFreeOnly` lock that permits only `https://openrouter.ai/api/v1/chat/completions` and `:free` model ids, sends zero-price `max_price` on every request without overriding OpenRouter account data-collection policy, and rejects supporting-model overrides; interactive Setup route-tree editor with ordered fallback simulation; Setup API/OpenAPI/TS, CLI/worker/doctor/config env (`DIFFOTTER_PROVIDER_FREE_ONLY`, `DIFFOTTER_PROVIDER_ROUTES`, `DIFFOTTER_PROVIDER_ROUTE_TIMEOUT`), replay-safe repository membership sync that keeps the operator's publish opt-in, and R41-13 in-memory route cooldown plus bounded per-route attempt timeout (`--provider-route-timeout` / `providerRouteTimeoutSeconds`) so failing or stalled free routes are deprioritized without consuming the full fallback budget |
| Post-rollout hardening (R41-13) | **Shipped:** atomic multi-suggestion fix PR apply with honest conflict reporting, durable/idempotent `fix_pr` publish intents (migration 0031), auto-fix independent of auto-publish mode and never failing the review, hardened unified-diff parser/applier (CRLF, empty context, sole-line deletion, bounds, path safety, exact anchoring) and GitHub fix-PR race/permission/ref validation, 44 analyzers and 14 deterministic suggestions, free-route circuit breaker with configurable per-route timeout, and sign-in-required dashboard links only when `apiBaseUrl` is configured; no public share pages or per-user public/private link preference are implemented, and API/OIDC auth remains required |
| Review quality corpus and calibration | **Shipped (R30-21):** offline embedded synthetic corpus (32 cases) and deterministic `diffotter quality report --gate` with 12 regression gates, explicit denominators, honest token-cost unknown and separate measured latency; synthetic fixture evidence, not a live quality claim |

Auto-merge, automatic approvals, a generic cloud coding runtime, hosted billing, and individual developer rankings remain outside scope.

## Product showcase

All eighteen showcase visuals are embedded below as light/dark pairs and kept in [docs/screenshots/](docs/screenshots/). Every image is rendered offline from live local `bin/diffotter api serve --demo` captures with the repository-owned Riverbed showcase pipeline; no external image service or vendor asset is used.

| Showcase | Light | Dark | What it demonstrates |
| --- | --- | --- | --- |
| Hero | [showcase-hero-light.png](docs/screenshots/showcase-hero-light.png) | [showcase-hero-dark.png](docs/screenshots/showcase-hero-dark.png) | Review Desk overview, file ribbon, stitched line-anchored evidence and mobile Decide preview |
| Inbox + Workbench | [showcase-inbox-workbench-light.png](docs/screenshots/showcase-inbox-workbench-light.png) | [showcase-inbox-workbench-dark.png](docs/screenshots/showcase-inbox-workbench-dark.png) | Action-lane Review Inbox beside the offline Patch Workbench running deterministic and Go AST checks |
| Desk deep dive | [showcase-desk-deepdive-light.png](docs/screenshots/showcase-desk-deepdive-light.png) | [showcase-desk-deepdive-dark.png](docs/screenshots/showcase-desk-deepdive-dark.png) | Split diff with intraline emphasis, hunk controls, search and the exact-markdown publish preview sheet |
| Mobile desk | [showcase-mobile-decide-light.png](docs/screenshots/showcase-mobile-decide-light.png) | [showcase-mobile-decide-dark.png](docs/screenshots/showcase-mobile-decide-dark.png) | Phone dock, drag-along river lens, RiverBank file sheet and accessible Decide card deck |
| Landing + Setup | [showcase-landing-setup-light.png](docs/screenshots/showcase-landing-setup-light.png) | [showcase-landing-setup-dark.png](docs/screenshots/showcase-landing-setup-dark.png) | Protected workspace entry, interactive product preview and guided self-hosted Setup |
| Architecture | [showcase-architecture-light.png](docs/screenshots/showcase-architecture-light.png) | [showcase-architecture-dark.png](docs/screenshots/showcase-architecture-dark.png) | Evidence pipeline from untrusted inputs through deterministic core, Postgres and gated outputs |
| Queue + Posture | [showcase-queue-posture-light.png](docs/screenshots/showcase-queue-posture-light.png) | [showcase-queue-posture-dark.png](docs/screenshots/showcase-queue-posture-dark.png) | Triage and risk queue with why-rank reasons beside the security posture dashboard |
| Studio + Q&A | [showcase-studio-ask-light.png](docs/screenshots/showcase-studio-ask-light.png) | [showcase-studio-ask-dark.png](docs/screenshots/showcase-studio-ask-dark.png) | Review Settings Studio sources, overrides and preview beside grounded Q&A citations |
| Stack + Merge risk | [showcase-stack-risk-light.png](docs/screenshots/showcase-stack-risk-light.png) | [showcase-stack-risk-dark.png](docs/screenshots/showcase-stack-risk-dark.png) | Change stack navigator and impact beside explained merge risk and pre-merge checks |

### Triage inbox and offline patch workbench

The Review Inbox groups snapshots by who acts next (`Needs you`, `Waiting on the machine`, `Settled`) so incomplete and failed runs never hide as clean. The Patch Workbench runs all 44 deterministic and Go AST checks, including live default-vs-custom policy comparison on any pasted or dropped `.diff`/`.patch` file with zero network egress.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/showcase-inbox-workbench-dark.png">
  <img src="docs/screenshots/showcase-inbox-workbench-light.png" alt="DiffOtter Review Inbox grouped by action lane alongside the offline Patch Workbench analyzing a Go service preset" width="100%">
</picture>

### Split diffs, change flow, and exact-markdown preview

Inspect side-by-side hunks with intraline emphasis, collapse-all hunks, search match navigation, and large-file render guards. Open the 4-gate Publish Preview Sheet to inspect the exact unmodified markdown that a live publication would post.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/showcase-desk-deepdive-dark.png">
  <img src="docs/screenshots/showcase-desk-deepdive-light.png" alt="DiffOtter split diff view paired with the 4-gate exact-markdown publish preview sheet" width="100%">
</picture>

### Mobile-native Review Desk and Decide deck

Below desktop width, DiffOtter switches to a bottom action dock, drag-along river lens, vertical RiverBank file sheet, and swipeable Decide cards with instant undo. Every swipe has an accessible button equivalent and passes 320 px reflow checks.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/showcase-mobile-decide-dark.png">
  <img src="docs/screenshots/showcase-mobile-decide-light.png" alt="DiffOtter mobile Review Desk showing the river lens, Decide swipe deck, and RiverBank file sheet" width="100%">
</picture>

### Protected workspace landing and guided setup

When bearer auth or OIDC SSO is enabled, the entry screen presents an interactive Inbox / Review Desk / Proof preview alongside sign-in. Guided Setup configures an OpenAI-compatible primary provider (Ollama, vLLM, llama.cpp, a self-hosted proxy, or OpenRouter with your own credentials), an optional advisory-only supporting decision model (OpenRouter Jev `typesafe/jev-1.14` or a custom Decisions-compatible endpoint), forge credentials, Postgres DSN, live verification, and retention hygiene through one secret-preserving config file.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/showcase-landing-setup-dark.png">
  <img src="docs/screenshots/showcase-landing-setup-light.png" alt="DiffOtter protected workspace landing page paired with the guided instance setup page" width="100%">
</picture>

### System architecture and trust boundaries

Local Git captures and multi-forge webhooks enter the same deterministic review engine, anchored evidence contract, and Postgres store (`0001..0033`), with publishing gated off by default and no runtime plugin loading.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/showcase-architecture-dark.png">
  <img src="docs/screenshots/showcase-architecture-light.png" alt="DiffOtter single-binary architecture diagram showing untrusted inputs, deterministic core, Postgres store, and evidence-linked outputs" width="100%">
</picture>

### Triage queue and security posture

The deterministic Triage Queue ranks pull requests by merge risk, failing or unknown pre-merge checks, incomplete coverage, stale head and age with weighted why-this-rank reasons, filters and saved views; it never auto-merges, approves or assigns, and authors never influence ordering. The Security Posture dashboard aggregates active findings, disposition states, scan coverage and unscanned state, top rules/files, aging buckets, and dependency/SBOM inputs with an accessible chart plus table fallback and no per-person ranking.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/showcase-queue-posture-dark.png">
  <img src="docs/screenshots/showcase-queue-posture-light.png" alt="DiffOtter Triage and Risk Queue beside the Security Posture dashboard in light theme" width="100%">
</picture>

### Review Settings Studio and grounded Q&A

Settings Studio shows effective review settings with per-setting sources, scoped workspace/repository overrides with validation and audit, retention, redacted connected-tool status, and an exact preview rendered by the same deterministic body builder as publication. The grounded Q&A drawer answers bounded questions strictly from the stored review of the exact head SHA, with clickable line/finding citations and explicit refusals for unknown or stale inputs.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/showcase-studio-ask-dark.png">
  <img src="docs/screenshots/showcase-studio-ask-light.png" alt="DiffOtter Review Settings Studio beside the grounded review Q&A ask drawer in light theme" width="100%">
</picture>

### Change stack, merge risk and pre-merge checks

The Change stack navigator groups every changed file exactly once into ordered review layers with bounded impact analysis and honest not_analysed states. Merge risk explains its Level 1-5 rating with deterministic reasons, and configurable pre-merge checks support rerun and audited human ignores without executing commands.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/showcase-stack-risk-dark.png">
  <img src="docs/screenshots/showcase-stack-risk-light.png" alt="DiffOtter Change stack navigator beside merge risk and pre-merge checks in light theme" width="100%">
</picture>

## Quickstart (30 seconds)

Install the release CLI (Linux/macOS, checksum-verified, no root required):

```sh
curl -fsSL https://raw.githubusercontent.com/Dvorinka/DiffOtter/main/scripts/install-cli.sh | sh
diffotter --version
```

Or start the self-hosted app with Docker Compose (PostgreSQL, API and embedded Review Desk; add `-- --with-webhook` to include the shadow webhook and worker):

```sh
curl -fsSL https://raw.githubusercontent.com/Dvorinka/DiffOtter/main/scripts/install-app.sh | bash
```

Both scripts accept `--dry-run` and `--help`; `scripts/install-app.sh` writes generated secrets to `.env` and prints the local URL. Offline hosts can use `scripts/offline_install.sh`.

Requires Go (see [go.mod](go.mod)) and Git. Build from source:

```sh
go build -o bin/diffotter ./cmd/diffotter
bin/diffotter init                           # generate & validate .diffotter.json (standard or strict preset)
bin/diffotter config validate
bin/diffotter review --staged --format text   # offline deterministic + Go AST + file-aware checks
bin/diffotter review --staged --format prompt # remediation brief with repository text marked untrusted
bin/diffotter review --base main --format sarif > diffotter.sarif
```

Launch the embedded Review Desk directly from the single binary (no separate Node server required at runtime):

```sh
bin/diffotter ui --local --listen 127.0.0.1:8080                                   # review working tree, staged diff, or merge-base live
bin/diffotter ui --local --state-file ~/.local/state/diffotter/state.json          # zero-Postgres local state persistence across restarts
bin/diffotter ui --demo --listen 127.0.0.1:8080                                    # explore all 9 inbox states with synthetic sample data
```

Self-hosted Postgres, multi-forge worker, team mode, and operations commands:

```sh
bin/diffotter migrate --dsn "$DIFFOTTER_DSN"                          # apply embedded migrations (0001..0032)
bin/diffotter api serve --dsn "$DIFFOTTER_DSN"                        # API + embedded Review Desk (--auto-migrate optional)
bin/diffotter webhook serve --dsn "$DIFFOTTER_DSN"                    # signed ingress for GitHub, GitLab, Forgejo, Bitbucket, Azure DevOps
bin/diffotter worker --dsn "$DIFFOTTER_DSN" --watch --poll-interval 2s
bin/diffotter deliveries retry <delivery-id> --dsn "$DIFFOTTER_DSN"   # requeue a dead delivery
bin/diffotter doctor --offline                                        # fail if any outbound egress is configured
bin/diffotter usage --dsn "$DIFFOTTER_DSN" --format csv               # usage/cost export with explicit unknown columns
bin/diffotter config suggest --format json                           # read-only auto-config suggestions (preview; --apply --confirm writes)
bin/diffotter verify suggest --format json                           # opt-in verification scenario scaffolds (never executes)
bin/diffotter quality report --gate                                 # offline synthetic corpus calibration gates
bin/diffotter mcp serve --demo                                       # task-shaped stdio MCP server (read-only unless --allow-write)
bin/diffotter mcp serve --local --state-file ~/.local/state/diffotter/state.json
bin/diffotter mcp install claude --dry-run                          # preview only the redacted DiffOtter entry; drop --dry-run to write safely
bin/diffotter hook install                                           # marker-delimited offline pre-commit/pre-push hooks
bin/diffotter handoff export --run <run-id> --dsn "$DIFFOTTER_DSN"    # tamper-evident bundle of accepted findings
bin/diffotter handoff verify bundle.json --repo .                     # fail closed if head moved or bundle tampered
bin/diffotter impact --base origin/main --format json                 # Go package graph, OpenAPI, and migration impact
bin/diffotter release-notes --from v1.0.0 --to HEAD --format markdown # conventional categories + linked migrations
bin/diffotter retention set --workspace shadow --days 14 --dsn "$DIFFOTTER_DSN"
bin/diffotter retention prune --dsn "$DIFFOTTER_DSN" --older-than 30d # dry-run default; add --apply to delete
bin/diffotter audit list --dsn "$DIFFOTTER_DSN"                       # operator-only append-only audit events (0018)
bin/diffotter principal create alice --dsn "$DIFFOTTER_DSN"           # opt-in team mode principal (token shown once)
bin/diffotter principal grant alice --workspace shadow --capability review --dsn "$DIFFOTTER_DSN"
bin/diffotter principal link alice --oidc-issuer "$ISSUER" --oidc-subject "$SUB" --dsn "$DIFFOTTER_DSN"
bin/diffotter completion bash                                         # bash, zsh, or fish shell completions
```

Primary provider and optional supporting decision model (both opt-in; unset means zero egress):

```sh
# Any operator-configured OpenAI-compatible endpoint (Ollama, vLLM, llama.cpp, proxy, or OpenRouter)
bin/diffotter review --model qwen2.5-coder:32b --provider-url http://127.0.0.1:11434/v1/chat/completions
# Optional advisory supporting decision model: shorthand jev expands to typesafe/jev-1.14 + OpenRouter Decisions
bin/diffotter review --support-model jev
# Or a custom Decisions-compatible endpoint and model
bin/diffotter review --support-model typesafe/jev-1.14 --support-url https://openrouter.ai/api/v1/decisions
```

Supporting assessments are advisory only: they never suppress findings, change severity, or change the verdict. OpenRouter requests default to strict ZDR routing, respect `DIFFOTTER_SUPPORT_PROVIDER_ONLY`, refuse redirects, send only bounded finding excerpts with prompt markers defused, and record exact provider-reported USD cost (`usage.cost`) when present. See [CLI](docs/cli.md#review-provider-and-output) and [Operations](docs/OPERATIONS.md#egress-inventory) for the full contract.

## Native offline analyzers (44 checks)

All 44 built-in checks execute locally inside the Go binary with zero network egress and zero model spend:

| Scope | Checks covered |
| --- | --- |
| `line` | Merge conflict markers, core secret literals and PEM keys, extended package/VCS tokens and non-loopback HTTP/Postgres URL passwords, hardcoded JWT/session/signing secrets, TLS verification bypass (`InsecureSkipVerify`, `rejectUnauthorized: false`, `verify=False`), React `dangerouslySetInnerHTML`, world-writable permissions (`0777`), debug leftovers |
| `go-ast` | `defer` inside loops, SQL string concatenation / `fmt.Sprintf`, `http.Client{}` / `http.ListenAndServe` without timeout, `http.DefaultClient` and package-level `http.Get`/`Post`/`Head`, template.HTML/JS conversions, deferred Close on write paths, empty `if err != nil {}` branches, `context.Background()`/`TODO()` inside request handlers, `time.After()` inside loops, unchecked `rows.Err()` after `rows.Next()`, weak TLS `MinVersion` (`SSL30`/`TLS10`/`TLS11`), `exec.Command` shell concatenation (Go stdlib `go/parser` + `go/ast`) |
| `workflow` | Unpinned GitHub Actions `uses:` references, PR/issue/comment expression injection in `run:` blocks, `permissions: write-all`, `pull_request_target` checkout of untrusted PR head code |
| Dockerfile | `:latest` base images, `USER root`, piped remote script execution (`curl|sh`), literal secret ARG/ENV values, remote `ADD http(s)` fetches |
| `k8s` | `privileged: true`, `allowPrivilegeEscalation: true`, host namespaces (`hostNetwork`/`hostPID`/`hostIPC`), and `hostPath` volumes in non-workflow YAML manifests |
| `sql` | Destructive up-only migration statements (`DROP TABLE`, `TRUNCATE`, unfiltered `DELETE`) and `ADD COLUMN NOT NULL` without `DEFAULT`, ignoring `-- +goose Down` |
| `js-ts` | `eval()`, `new Function()`, raw `innerHTML` assignment, shell `exec` template interpolation, SQL template literal interpolation, wildcard `postMessage` target origin, weak `md5`/`sha1` hashing |
| `rust` | `format!` SQL query interpolation and shell `Command::new("sh"/"bash")` calls (excluding `*_test.rs`) |
| `python` | `subprocess` with `shell=True`, unsafe `yaml.load()`, `pickle.load()`/`loads()`, `eval()`/`exec()`, archive `extractall()`, bare `except:` blocks, single-line `requests` HTTP calls without an explicit timeout |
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

`diffotter review` exits `0` below threshold, `1` when active findings meet or exceed `--fail-on`, `2` on invalid input/policy, and `3` on incomplete capture or provider failure.

## Self-hosting: Docker Compose, Kubernetes, and air-gap

- **Docker Compose:** copy [.env.example](.env.example) to your local env file, set a private `POSTGRES_PASSWORD` and `DIFFOTTER_API_TOKEN`, restrict API port exposure, and run `docker compose up --build` (add `--profile shadow` for webhook ingress and `worker --watch`).
- **Kubernetes:** plain manifests live in [deploy/k8s/](deploy/k8s/) (namespace, ConfigMap, external Secret references, migration Job, API/webhook/worker Deployments and Services with probes, resource limits, and non-root securityContext). Verified for install, upgrade, and rollback on local `kind` (`just k8s-test`); not yet validated on a managed production cluster. See [deploy/k8s/README.md](deploy/k8s/README.md).
- **Air-gap and offline install:** verify zero configured egress with `bin/diffotter doctor --offline`, verify runtime isolation with `just test-airgap`, and install prebuilt archives without network using checksum validation:

```sh
bash scripts/offline_install.sh --archive diffotter_3.2.0_linux_amd64.tar.gz --checksums SHA256SUMS --prefix /usr/local
```

**Residency:** the operator chooses the host. DiffOtter makes no compliance or certification claim (SOC 2, ISO 27001, HIPAA, FedRAMP). See [Operations](docs/OPERATIONS.md#air-gap-operation-egress-audit-and-residency) for the complete outbound-connection inventory and per-connection opt-in switches.

## Regenerating showcase graphics

All showcase visuals in `docs/screenshots/` are rendered offline from live headless captures of `bin/diffotter api serve --demo` using Riverbed HTML/CSS/SVG templates in [scripts/showcase/](scripts/showcase/) with zero external npm dependencies:

```sh
just build-all
bash scripts/render_showcase.sh
```

## Documentation & community

| Document | Purpose |
| --- | --- |
| [Project map](docs/PROJECT_MAP.md) | Package layout, data flows, and test ownership |
| [CLI reference](docs/cli.md) | Generated command surface, profiles/login, remote noun/verb commands, policy v1 contract, and exit codes |
| [API coverage map](docs/API_COVERAGE.md) | Generated decision table for every HTTP operation (CLI, MCP or explicit exclusion) enforced by CI |
| [llms.txt](llms.txt) | Concise machine-readable project summary for agents |
| [Architecture](docs/ARCHITECTURE.md) | Result schema, anchoring, trust boundaries, and shadow safety |
| [Operations](docs/OPERATIONS.md) | Postgres setup, migrations (`0001..0033`), OIDC/SCIM/audit, air-gap, and Kubernetes |
| [MCP server](docs/mcp.md) | Task-shaped stdio and Streamable HTTP MCP catalog, resources, prompts, scoped tokens, bounds and client setup |
| [Multi-forge integration](docs/GITHUB.md) | GitHub, GHES, GitLab, Forgejo, Bitbucket, and Azure DevOps webhooks, permissions, and gated publishing |
| [PR commands and help](docs/PR_COMMANDS.md) | How to talk to DiffOtter in pull requests: commands, permissions, reply gating, troubleshooting, and dashboard Q&A |
| [Adapter guide](docs/ADAPTERS.md) | How to add a compiled forge or provider adapter (`internal/exampleadapter`) |
| [Roadmap](docs/ROADMAP.md), [Handoff](docs/HANDOFF.md), [Completion](docs/COMPLETION.md) | Ordered execution queue, current status, and acceptance briefs |
| [Evaluation](docs/EVALUATION.md) & [Competitors](docs/COMPETITORS.md) | Offline eval manifests, pilot harness, and CodeRabbit parity inventory |
| [Contributing](CONTRIBUTING.md) & [Code of Conduct](CODE_OF_CONDUCT.md) | Development workflow, verification gates, and community standards |
| [Security Policy](SECURITY.md) & [Changelog](CHANGELOG.md) | Private reporting, security boundaries, and release history |
| [Brand kit](assets/README.md) & [Naming](docs/NAMING.md) | Approved DiffOtter artwork, icons, and usage rules |
| [Design system](docs/DESIGN.md) | Riverbed interface language, tokens, typography, components, motion, copy and responsive rules |

DiffOtter is published under the [Apache License 2.0](LICENSE).
