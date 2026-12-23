# Changelog

All notable changes to DiffOtter are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html) for its stable CLI outputs and API contracts.

## [Unreleased]

### Documentation

- Reconciled the stable release and shadow rollout status, documented current deployment boundaries, and added ordered implementation and acceptance briefs for all remaining 1.0, 1.x and 2.x work.
- Documented five confirmed worker and publisher defects in v1.0.0 with failing tests in `docs/REPRODUCTIONS.md`, and operator workarounds until they are fixed.

## [1.0.0] - 2026-12-22

### Added

- Operational readiness and observability: `GET /v1/readyz` (checking Postgres connectivity and pending migrations; returns 503 `not_ready` without echoing raw DB errors) on both the API server and `webhook serve` (plus `GET /v1/health` on `webhook serve`), and auth-gated Prometheus exposition at `GET /v1/metrics` (`diffotter_info`, `diffotter_http_requests_total`, `diffotter_migrations_{applied,pending}`, `diffotter_deliveries`, `diffotter_installations_total`, `diffotter_repositories_total`).
- Structured HTTP request logging: `api.WithRequestLogger` and `diffotter api serve --log-format text|json|off` (default `text`), recording method, path only (never query strings, headers, tokens, or bodies), status, bytes, and duration.
- Strict HTTP security headers (`api.WithSecurityHeaders`): `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Permissions-Policy`, and `Content-Security-Policy` with `script-src 'self'` (zero `'unsafe-inline'` scripts). Replaced inline dark-mode bootstrap script in `web/index.html` with external `web/public/theme-init.js`.
- Per-repository data deletion UI in `InstallationsPage.tsx`: `"Delete data"` button and typed-confirmation Riverbed dialog requiring exact `owner/repo` match before invoking `DELETE /v1/repos/{owner}/{repo}/data`.
- Large-PR performance guards and benchmarks: Split-view search match highlights (`data-search-match`) and large-file render guard (`1500` line threshold, `400` line preview with expand button) in `DiffViewer.tsx`; `BenchmarkParseLargePatch` (`internal/patch/bench_test.go`), `BenchmarkEngineRunLargePR` and `TestEngineRunLargePRDeterminismAndCoverage` (`internal/engine/bench_test.go`), and `just bench`.
- Expanded browser QA (`web/scripts/qa_browser.sh`): live assertions for `/v1/readyz`, `/v1/metrics`, `/theme-init.js`, and CSP/security headers, Delete data confirmation dialog guard, accessibility smoke checks (`<main>`, single `<h1>`, labeled buttons/fields, keyboard `Tab` focus), `prefers-reduced-motion: reduce` emulation, and `320x640` reflow checks. These checks do not establish WCAG conformance.

### Changed

- Version aligned to `1.0.0` across CLI, API, OpenAPI 3.0.3 (`info.version: 1.0.0`, `/v1/readyz`, `/v1/metrics`, `ReadyResponse`), generated `web/src/api/schema.d.ts`, `web/package.json`, `scripts/generate_sbom.py`, `Dockerfile` (healthcheck switched to `/v1/readyz`), `docker-compose.yml` (API and webhook healthchecks enabled on `/v1/readyz`), and `justfile`.
- Fixed `PanelHead` layout (`items-start`, `min-w-0 flex-1`) and added `shrink-0` on `SetupPage` panel header icons so icons no longer wrap beneath long descriptions.

## [0.9.0] - 2026-12-22

### Added

- Hardened shared operator configuration (`internal/configstore`): `apiToken`/`apiBaseUrl` fields, `RedactDSN` masking libpq and postgres URL passwords, `SecretStatus`/`ClearSecrets`/`MergeUpdate` (preserving secrets on blank or redacted updates unless explicitly cleared), strict env-over-file `ResolveEnv`, `LoadEffective`, and `Validate` with SSRF endpoint guards. Wired across `setup`, `api`, `worker`, `webhook`, `migrate`, `snapshots`, `installations`, `status`, `doctor`, `retention`, and opt-in `--model` paths on `review`/`eval` (offline by default).
- Shared provider chain builder (`engine.BuildProviderChain`) reused by CLI and HTTP API setup verification, enforcing the cross-host key separation rule.
- New CLI commands and flags: `diffotter completion bash|zsh|fish`, `diffotter review --pr <url|owner/repo#n>` (with `--api-url`, `--workspace`, `--rerun`, `-q`/`--quiet`), `diffotter retention export --repo owner/repo`, and `diffotter retention delete-repo --repo owner/repo --confirm owner/repo`.
- Migration `0010_issue_context.sql` adding `snapshots.issue_context` (preserving the exact 12 base tables), bounded same-repo GitHub issue extraction (`ExtractLinkedIssueNumbers`, `Client.FetchIssue`), untrusted `<<<LINKED_ISSUES ... LINKED_ISSUES>>>` provider prompt block, and API/UI linked-issue display on the Review Desk.
- Batch/aggregate Postgres queries eliminating N+1 waterfalls across pulls listing, installation stats, and workspace digest (`ListLatestRunsBySnapshots`, `ListFindingsByRuns`, `ListFileReviewsBySnapshots`, `ListInstallationStatsBatch`, `GetWorkspaceDigestStats`, `DeleteRepositoryData`).
- 6 additional native offline analyzers (28 built-in checks total) plus Postgres URL credential detection in `builtin.secret.extended` and remediation guidance in `web/src/lib/remediation.ts`: `builtin.go.tls-min-version`, `builtin.go.exec-shell-concat`, `builtin.js.sql-template`, `builtin.rust.sql-format`, `builtin.k8s.privileged-container`, and `builtin.gha.write-all-perms`.
- HTTP API and OpenAPI 3.0.3 v0.9.0 completion: full schemas for `GET/POST /v1/setup` (LFI guard, SSRF guard, secret preservation/clear, safe config basename, thread-safe live server hot-reload), `POST /v1/setup/verify`, `GET /v1/repos/{owner}/{repo}/export`, `DELETE /v1/repos/{owner}/{repo}/data`, and `POST /v1/admin/retention/prune`.
- Riverbed web UI polish: generated OpenAPI setup types, open-weight placeholders, `"Stored safely"` badges with explicit Clear toggles, client-side `.pem` file picker, API token/URL fields, **Data hygiene and retention** panel in Setup, `"Open Setup"` CTAs in empty Inbox/Installations states, per-repo `"Export JSON"` button, linked-issue badges and token/cost telemetry on Review Desk, Rust/TOML diff syntax highlighting, and match prev/next navigation in `DiffViewer`.
- Ops and supply-chain hardening: shared `diffotter_config:/data` volume across Compose services (`DIFFOTTER_CONFIG=/data/.diffotter.config.json`), SLSA build provenance attestation (`actions/attest-build-provenance@4d101475d8b20a2381f78447822ac1eab6504dd8`) in `.github/workflows/release.yml`, `just` recipes (`test-db`, `qa-browser`, `qa-local`, `backup-drill`), and expanded browser QA checks for Setup, linked issues, and diff search navigation.

### Changed

- Version aligned to `0.9.0` across CLI, API, OpenAPI, web package, SBOM script, Dockerfile, and justfile.

## [0.8.0] - 2026-12-22

### Added

- Ordered provider fallback chain (`FallbackProvider`, `diffotter review/worker/eval --fallback-model`, `DIFFOTTER_PROVIDER_FALLBACK_MODELS`, `DIFFOTTER_PROVIDER_FALLBACK_URL`, `DIFFOTTER_PROVIDER_FALLBACK_API_KEY`): primary-model failure tries each fallback in order, preserving the winning provider usage. Local/self-hosted open-weight endpoints only; never paid.
- Private-LAN provider HTTP (`--allow-private-http`, `DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP=true`): plain HTTP accepted for RFC1918/private IPs (for example a LAN-hosted proxy) in addition to loopback; public plain HTTP still rejected, redirects never followed. `doctor` reports private-HTTP and fallback configuration without secrets.
- Opt-in worker auto-publishing (`worker --publish-enabled --auto-publish-mode advisory_check|review_comment|both`, `DIFFOTTER_AUTO_PUBLISH_MODE`, default `off`): after a completed run on a complete snapshot, the worker reconciles the advisory check run and/or pull-request review through the existing 4-gate publisher and records a `publish_intents` row per external write. Shadow mode remains the default; Mira remains sole publisher until repo-by-repo promotion.
- `diffotter eval --model` provider runs: eval cases can invoke the provider chain, and pilot ledger rows record provider usage, token counts, exec time, and an explicit zero-paid-spend basis (numeric token counts survive redaction in exports).
- GHCR container publishing in `.github/workflows/release.yml` (`publish-container` job): multi-arch `ghcr.io/dvorinka/diffotter:<tag>` and `:latest` images with OCI labels including Watchtower opt-in, pushed on release tags for self-hosted watchtower updates.
- Display preferences in the Riverbed UI (`web/src/lib/prefs.ts`, header popover in `AppShell.tsx`): theme, diff layout, line wrap, code size, and density persisted in `localStorage`, applied via CSS variables and `data-density`, and shared across components; the Review Desk and DiffViewer read the same preference store. Phones still always render unified diffs.
- `ServerMeta.autoPublishMode` and `ServerMeta.fallbackModels` on the postgres API (OpenAPI v0.8.0).

### Changed

- Version aligned to `0.8.0` across CLI, API, OpenAPI, Dockerfile, web package, and release workflow.


## [0.7.0] - 2026-12-22

### Added

- Embedded schema migrations (`internal/store/migrations/embed.go`, `internal/store/postgres/migrate.go`) with migration `0009_pr_metadata_and_indexes.sql` adding PR metadata columns (`pr_title`, `pr_author`, `pr_url`, `base_ref`, `head_ref`) and 7 B-tree indexes while keeping the exact 12 base tables. Added `diffotter migrate --dsn`, `--auto-migrate` on `api serve`, `webhook serve`, and `worker`, `diffotter retention prune --dsn [--older-than 30d] [--apply]` (dry-run default), and `diffotter doctor --dsn` DB/migration/queue checks.
- Continuous worker mode (`diffotter worker --watch --poll-interval`), authorized PR `issue_comment` commands (`/diffotter review|rerun` and `@diffotter review|rerun`, bot/outsider-safe), PR metadata persistence, approved `learned_rules` applied on API reruns and worker runs, bounded 3-attempt retries on `github.Client` and `OpenAIProvider`, and optional `DIFFOTTER_PROVIDER_{INPUT,OUTPUT}_COST_PER_1M` cost accounting.
- 6 additional deterministic analyzers (22 built-in checks total): `builtin.go.context-background`, `builtin.go.time-after-loop`, `builtin.go.unchecked-rows-err`, `builtin.py.security` (`shell=True`, unsafe `yaml.load`, `pickle.load`/`loads`), `builtin.py.bare-except`, and `builtin.http.cors-wildcard-creds`.
- Agent remediation handoff brief (`review.RenderAgentPrompt`) across `diffotter review --format prompt`, `GET /v1/runs/{runId}/export?format=prompt`, Workbench export, and inline `Copy fix prompt` buttons in `DiffViewer.tsx`.
- HTTP API v0.7.0 upgrades: gzip compression (`WithGzip`), constant-time bearer token comparison, `ServerMeta.authRequired` and `publishGloballyEnabled`, `RevisionRibbon` on `/pulls` pages (eliminating Inbox N*3 waterfall), per-file `DiffFile.contentDigest` cross-revision continuity, redacted `GET /v1/deliveries`, `PATCH /v1/repos/{owner}/{repo}`, and 4-gate `POST /v1/runs/{runId}/publish` (409 fail-closed in shadow mode).
- Riverbed web UI v0.7.0 polish: Sign-in screen on `401`/`authRequired` with sessionStorage bearer tokens and Sign out, authenticated Blob downloads, PR title/author/branch/GitHub links, memoized `DiffViewer` with in-file search and collapse-all hunks toggle (multi-hunk files), `Same` prior-reviewed indicator with `Carry over unchanged` action, `All read and decided` completion banner, 4th Workbench preset (`Python and CORS`), Installations recent deliveries panel with state filter and copyable least-privilege GitHub App manifest, and 4-gate Publish preview sheet.
- Operations and supply-chain additions: continuous `worker` service under `--profile shadow` in `docker-compose.yml`, CycloneDX 1.5 SBOM generation (`scripts/generate_sbom.py`, `just sbom`, and `.github/workflows/release.yml`), and `scripts/backup_restore_drill.sh` verifying `pg_dump`/restore table and row parity.
- Shared review renderer package (`internal/review/render.go`) unifying text, Markdown, SARIF 2.1.0, and agent prompt rendering across the CLI and HTTP API.
- `diffotter init` CLI command to generate and validate starter `.diffotter.json` v1 policy files (`--preset standard|strict`, `--fail-on`, `--output`, `--force`).
- Standalone HTTP API v0.6.0 endpoints:
  - `POST /v1/review/patch` for stateless offline patch analysis returning result JSON, walkthrough/risk summary, rendered Markdown, SARIF 2.1.0, and structured diff.
  - `GET /v1/runs/{runId}/export?format=sarif|markdown|json` with workspace authorization and attachment headers.
  - `POST /v1/local/refresh` mode/baseRef switching (`working_tree`, `staged`, `base`) and `ServerMeta` local checkout metadata.
- Patch Workbench UI (`web/src/pages/WorkbenchPage.tsx`) with 3 curated preset cards, `.patch`/`.diff` upload, optional inline policy JSON, walkthrough/risk summary, live `Change Flow Map` and `Markdown Report` tabs, category filter pills, jumpable findings, and Markdown/SARIF/JSON exports.
- Decide deck: one finding at a time with its code, by swipe, button or arrow keys, with undo. Opens with `t` or from the desk header.
- Links that open a patch on a file or finding (`#/desk/<snapshotId>?file=<path>` or `?finding=<id>`), with a Copy link button in Details.
- The first inbox item shows its full ribbon, and any file or finding on it opens the desk at that spot.
- Dropping a patch file anywhere on the Workbench checks it. Unknown addresses get a page that says so.
- Riverbed interface across all seven views and both themes: a file ribbon on the desk and workbench with a mini version in the inbox, inbox lanes by who acts next, outcomes written as sentences, findings stitched under their line, interactive `ChangeFlowDiagram.tsx`, inline `Accept`/`Dismiss`/`Resolve`, Card/Compact inbox rows, and a searchable list of built-in checks. The language is documented in `.claude/skills/riverbed-design/SKILL.md`.
- Real Postgres workspace name-to-ID resolution in `internal/api` (`resolveWorkspace` + `TestResolveWorkspaceNameToID`) fixing `/v1/installations`, `/v1/repos`, and `/v1/workspace/digest` when queried by workspace name (e.g. `?workspace=shadow`).
- Local Git checkout browser E2E test script (`web/scripts/qa_local_mode.sh`).
- Curated UI screenshots in `docs/screenshots/` (`inbox-overview-light.png`, `review-desk-light.png`, `review-desk-dark.png`, `patch-workbench-light.png`).
- Intraline word/character change highlighting (`web/src/lib/intraline.ts`) across Unified and Split diff views, line wrap toggle, copy path action, collapsible hunks, and finding count jump button.
- Collapsible folder-grouped file tree, filename filter, hide-reviewed toggle, and run export controls on Review Desk.
- Hash-based routing (`#/inbox`, `#/desk/<snapshotId>`, `#/workbench`, `#/digest`, `#/installations`, `#/policy`, `#/pilot`), `--local` scope switcher in the shell header, enriched `Cmd+K` palette.
- Open-source community and release artifacts: `SECURITY.md`, `CODE_OF_CONDUCT.md`, `CHANGELOG.md`, `.gitleaks.toml`, issue and PR templates, and tag-triggered cross-platform `.github/workflows/release.yml`.
- Turn 2 foundations: Go stdlib AST checks (`internal/engine/ast_go.go`), file-aware analyzers (`internal/engine/patch_analyzers.go`), deterministic walkthrough/risk summaries (`internal/engine/summary.go`), migration `0008_team_workflows.sql`, policy hierarchy resolver, shared `internal/pilot` package, Workspace Digest page, live Pilot Lab comparator, syntax highlighting, Vite chunk splitting, and `.dockerignore`.

### Changed

- The Review Desk has its own phone layout: a bottom dock with the next step, sheets for files, findings and details, swiping between files, and a ribbon you can drag a finger along. Other pages get a bottom tab bar.
- Accepted findings turn ink on the ribbon instead of staying amber, and the Guide tab no longer asks for a decision that was already made.
- `internal/cli/review_output.go` and `internal/cli/sarif.go` now delegate directly to `internal/review` renderers.
- `.github/workflows/ci.yml` runs `pnpm --dir web run lint` alongside OpenAPI schema verification, typecheck, and build.
- Marking a file read on the Review Desk moves to the next unread file, and focus mode also hides both side rails.
- `web/scripts/qa_browser.sh` waits on state instead of fixed delays where a loaded machine made it fail.
- Rewrote `README.md` with light/dark artwork, curated UI screenshots, and standalone quickstart documentation.

### Removed

- Recharts (396 kB chunk), the inbox KPI tiles, run-state chart and coverage donut, the desk `Change Stack` / `Folders` toggle and walkthrough file table, the effort badge, and the per-file finding minimap, all replaced by the ribbon, lanes and sentences.

### Fixed

- Background 4-second pending-run polling in `InboxPage` and `ReviewDeskPage` now refreshes silently without toggling `loading=true`, preventing the hero river from unmounting and re-animating every 4 seconds.
- Split view now has scroll targets for old-side findings.
- A failed run no longer reads as "Nothing changed", and a snapshot without files no longer shows a risk score.

## [0.2.0] - 2026-12-21

### Added

- Embedded React 19 Review Desk web UI (`internal/webui`, `web/`) with Inbox, Review Desk, Installations, Policy & Rules, and Pilot Lab views.
- Postgres-backed API server (`diffotter api serve`), webhook ingestion, worker lifecycle handling, and gated shadow-mode GitHub publisher contracts.
- OpenAI-compatible provider adapter with explicit opt-in egress and token usage tracking.
- Containerized self-hosting artifacts (`Dockerfile`, `docker-compose.yml`, `.env.example`).

## [0.1.0] - 2026-12-20

### Added

- Go CLI (`diffotter diff`, `diffotter review`, `diffotter config`, `diffotter doctor`, `diffotter eval`).
- Exact Git patch capture (unstaged, staged, base merge-base) with deterministic rule analyzers, policy v1 suppressions, and SARIF 2.1.0 output.
- Offline-by-default execution contract and Apache License 2.0 foundation.
