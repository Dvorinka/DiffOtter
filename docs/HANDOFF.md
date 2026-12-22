# DiffOtter implementation handoff

This is the checkout's continuation checkpoint. The [roadmap](ROADMAP.md) owns milestone state and work order. The [project map](PROJECT_MAP.md) owns code navigation. Read [AGENTS.md](../AGENTS.md) before resuming.

## Current state

- Branch `feat/setup-cli` (v0.9.0 ready for PR on top of `0b31a7e`, ahead of `main` `1afa2bc`); 100% Apache-2.0, never paid.
- **v0.9.0 hardening, config unification, and team workflows (this pass):**
  - **Operator config store & shared provider chain:** `internal/configstore` adds `APIToken`/`APIBaseURL`, `RedactDSN`, `SecretStatus`/`ClearSecrets`/`MergeUpdate` (preserves stored secrets on blank or `***` updates unless cleared), strict env-over-file `ResolveEnv`, `LoadEffective`, and `Validate` (SSRF guards on `githubApiBaseUrl` and `apiBaseUrl`). `engine.BuildProviderChain` unifies provider-chain construction and cross-host key separation across CLI and HTTP setup verification. Wired across `setup`, `api`, `worker`, `webhook`, `migrate`, `snapshots`, `installations`, `status`, `doctor`, `retention`, and opt-in `--model` paths on `review`/`eval` (offline by default).
  - **New CLI commands & flags:** `diffotter completion bash|zsh|fish`, `diffotter review --pr <url|owner/repo#n>` (with `--api-url`, `--workspace`, `--rerun`, `-q`/`--quiet`), `diffotter retention export --repo owner/repo`, and `diffotter retention delete-repo --repo owner/repo --confirm owner/repo`.
  - **Migration `0010`, linked issue context, and batch Postgres queries:** `0010_issue_context.sql` adds `snapshots.issue_context JSONB` (exact 12 base tables retained). `internal/github` adds `ExtractLinkedIssueNumbers` and `FetchIssue` (capped at 3 issues, gated on `issues: read|write`, skips PR responses). `internal/engine/provider.go` emits an untrusted `<<<LINKED_ISSUES ... LINKED_ISSUES>>>` block. Added `ListLatestRunsBySnapshots`, `ListFindingsByRuns`, `ListFileReviewsBySnapshots`, `ListInstallationStatsBatch`, `GetWorkspaceDigestStats`, and `DeleteRepositoryData` to eliminate N+1 waterfalls.
  - **28 native offline analyzers + remediation:** added Postgres URL credential detection in `builtin.secret.extended` plus 6 new checks (`builtin.go.tls-min-version`, `builtin.go.exec-shell-concat`, `builtin.js.sql-template`, `builtin.rust.sql-format`, `builtin.k8s.privileged-container`, `builtin.gha.write-all-perms`) and matching `web/src/lib/remediation.ts` entries.
  - **HTTP API & OpenAPI 3.0.3 v0.9.0:** aligned version to `0.9.0`, guarded live `ServerMeta`/`github` reads with `metaMu`, hardened `GET/POST /v1/setup` (redaction + `*Set` flags + safe basename + LFI/SSRF guards + secret preservation/clear + thread-safe hot-reload) and `POST /v1/setup/verify`, added `GET /v1/repos/{owner}/{repo}/export`, `DELETE /v1/repos/{owner}/{repo}/data`, and `POST /v1/admin/retention/prune`. Regenerated `web/src/api/schema.d.ts` and replaced hand-typed setup types in `web/src/api/client.ts`.
  - **Riverbed web UI polish:** updated `SetupPage.tsx` (generated types, open-weight placeholders, `"Stored safely"` badges + Clear toggles, client-side `.pem` picker, API token/URL fields, **Data hygiene and retention** panel), `InstallationsPage.tsx` (`Open Setup` CTA + per-repo `Export JSON`), `InboxPage.tsx` / `AppShell.tsx` (empty-state `Open Setup` + disabled `No repositories` option), `ReviewDeskPage.tsx` (linked issues `#108`, provider/tokens/cost in `Run` tab, `autoPublishMode` in Publish preview), `syntax.ts` (`rust`/`toml`), and `DiffViewer.tsx` (prev/next match navigation with `Enter`/`Shift+Enter`).
  - **Ops & supply chain:** `Dockerfile` creates `/data` owned by `diffotter:diffotter` (`ARG VERSION=0.9.0`), `docker-compose.yml` shares `diffotter_config:/data` across `api`/`webhook`/`worker`, `.github/workflows/release.yml` adds SLSA build provenance (`actions/attest-build-provenance@4d101475d8b20a2381f78447822ac1eab6504dd8`), `justfile` adds `test-db`/`qa-browser`/`qa-local`/`backup-drill`, and `web/scripts/qa_browser.sh` isolates `DIFFOTTER_CONFIG` and covers Setup, linked issues, and diff search navigation.
- **Measured verification (2026-12-22, v0.9.0):**
  - `just web-gen && just web-lint && just build-all && diff -rq web/dist internal/webui/dist` -> PASS (0 TS errors, 0 oxlint errors/warnings, main chunk `425.64 kB`, `SetupPage` lazy chunk `19.36 kB`, `web/dist` and `internal/webui/dist` identical).
  - `gofmt -w cmd internal` formatted 4 files (`memstore.go`, `platform_test.go`, `types.go`, `retention.go`); `go vet ./...`, `golangci-lint run ./...` (0 issues), `govulncheck ./...` (0 vulns), `gitleaks detect --no-git --config .gitleaks.toml` (4.72 MB scanned, 0 leaks), `actionlint` (PASS), `just sbom` (37 components, version `0.9.0`), and `git diff --check` (PASS).
  - `DIFFOTTER_TEST_DSN="host=127.0.0.1 port=5434 user=diffotter password=diffotter dbname=diffotter sslmode=disable" go test -race -count=1 ./...` -> PASS across all packages (zero failures, zero races; `internal/store/postgres` 258.1s, `internal/cli` 291.9s, `internal/api` 6.8s, `internal/engine` 4.1s, `internal/github` 12.5s). Dropped 4 orphaned `diffotter_test_*` DBs from an earlier canceled test run; verified 0 remain.
  - `bash scripts/backup_restore_drill.sh` -> PASS (13 tables verified, `diffotter_schema_migrations: 10`, exact row parity).
  - `bash web/scripts/qa_browser.sh && bash web/scripts/qa_local_mode.sh` -> PASS (0 console errors, 0 horizontal overflow across 1440/1280/390 light and dark; `desk_linked_issues: true`, `desk_diff_search: "1 of 1"`, `desk_diff_search_nav: OK`, `setup_proprietary_placeholders: false`, `setup_verify: OK`, `local_recapture: OK`). Visually inspected `setup-desktop-light`, `setup-desktop-dark`, `setup-mobile-light`, and `desk-unified-desktop-light`.
  - Built binary CLI smokes (`version --format json`, `completion bash|zsh|fish`, `setup --format json` with temp config, `review --pr octo/payments-api#42` + `--quiet` against loopback demo) -> PASS (`0.9.0`).
  - `docker build -t diffotter:local-check .` + `--demo` container smoke -> PASS (35.4 MB image, `/v1/health` returned `{"status":"ok","version":"0.9.0"}`, `/` HTML verified).
  - Minor visual note: on `setup-desktop-light.png` / `setup-desktop-dark.png`, the `CloudCog` icon in the AI provider panel header wraps beneath the long hint text (zero overflow).
  - Not pushed, PR not opened, no commit or tag created yet (awaiting user authorization). Physical-phone verification and live GitHub App sandbox soak remain deferred as external gates.

## Previous checkpoint (v0.8.0)

## Latest completed slices (Turns 3, 4, 5 & 6; v0.7.0 baseline below)

1. **Shared renderers, `diffotter init`, and standalone APIs v0.6.0:**
   - Extracted `internal/review/render.go` (`RenderText`, `RenderMarkdown`, `RenderSARIF`, `CleanText`, exported `SARIFSchemaURL`/`SARIFLog`); `internal/cli/review_output.go` and `internal/cli/sarif.go` delegate to `internal/review`.
   - Added `diffotter init` (`internal/cli/init.go`, `init_test.go`) to create and validate starter `.diffotter.json` v1 files.
   - Added `POST /v1/review/patch`, `GET /v1/runs/{runId}/export?format=sarif|markdown|json`, mode-switching `POST /v1/local/refresh`, and `ServerMeta` local checkout metadata (`LocalMode`, `LocalBaseRef`, `RepoName`).
   - Fixed real Postgres workspace lookup bug discovered in full-stack E2E smoke: `internal/api/server.go` (`resolveWorkspace` via optional `workspaceLister`) and `internal/api/workspace_handlers.go` now resolve workspace names like `"shadow"` to generated Postgres IDs (`ws_...`) while keeping cross-workspace 403 isolation fail-closed. Added `TestResolveWorkspaceNameToID` in `internal/api/server_test.go`.
2. **Riverbed web UI across every view (2026-12-22), replacing the daylight/obsidian styling:**
   - Design language: `.claude/skills/riverbed-design/SKILL.md`. Tokens live in `web/src/index.css`, prototype in `docs/design/riverbed.html`.
   - New shared pieces: `web/src/components/Current.tsx` (file ribbon and mini ribbon), `web/src/lib/verdict.ts` (`describeRun`, `laneOf`), `web/src/components/Page.tsx`.
   - All seven pages, the shell, palette, shortcuts, peek, publish preview, empty, denied, pending, incomplete, failed and historical states are redesigned. No API or schema change.
   - Removed: Recharts, `EffortBadge`, inbox KPI tiles and charts, `Change Stack`/`Folders` toggle, walkthrough file table, per-file minimap, `ui/badge.tsx`, `ui/card.tsx`.
   - Phone layout: `#dock` and tab bar in `AppShell.tsx`, `RiverBank` in `Current.tsx`, `Deck.tsx`, bottom sheets in `ui/dialog.tsx`, `lib/useNarrow.ts`. Deep links are parsed in `App.tsx` (`parseHash`).
   - Earlier UI versions are kept in the git-ignored `.cache/ui-backup/` (`before-riverbed`, `riverbed-1`), since `web/` is not committed yet.
   - Kept from earlier turns: `SelectField`, remediation patterns (`web/src/lib/remediation.ts`), Change Flow diagram, hash routing, `web/scripts/qa_local_mode.sh`.
3. **Standalone open-source maturity & documentation:**
   - Added `SECURITY.md`, `CODE_OF_CONDUCT.md`, `CHANGELOG.md`, `.gitleaks.toml` (narrow synthetic-vector allowlist), `.github/ISSUE_TEMPLATE/{bug_report,feature_request}.yml`, `.github/PULL_REQUEST_TEMPLATE.md`, and tag-triggered cross-platform `.github/workflows/release.yml`.
   - Added `pnpm --dir web run lint` to `.github/workflows/ci.yml` and fixed stale Postgres CI sentence in `CONTRIBUTING.md`.
   - Curated 4 screenshots under `docs/screenshots/` (`inbox-overview-light.png`, `review-desk-light.png`, `review-desk-dark.png`, `patch-workbench-light.png`) and rewrote `README.md` with light/dark `<picture>` logo and screenshots, 30-second quickstart, 16-analyzer table, SARIF 2.1.0 CI snippet, and Docker Compose self-hosting.
4. **Instance setup with no env vars (2026-12-22, `feat/setup-cli`):**
   - `internal/configstore` package + `internal/cli/setup.go` interactive prompts with `--write-config`/`--config`/`DIFFOTTER_CONFIG`; `internal/cli/api.go` passes `api.WithConfigPath(configstore.DefaultPath())`.
   - API `GET/POST /v1/setup` and `POST /v1/setup/verify` in `internal/api/handlers.go` + routes in `server.go`; `SetupConfig`/`SetupVerifyResponse` types and `getSetup`/`putSetup`/`verifySetup` in `web/src/api/client.ts`.
   - `web/src/pages/SetupPage.tsx` (Riverbed, lazy `#/setup` via `AppShell` `RouteKey`/`NAV`/`MORE` and `App.tsx` lazy route) covering provider, fallback models, GitHub App, DSN, publish toggle/mode, a summary panel, and a verify checklist (ok/warn/fail); shared `Label` added to `web/src/components/ui/primitives.tsx`.

## Measured verification (2026-12-22, v0.7.0 release alignment)

- Version aligned to `0.7.0` across `internal/cli/version.go`, `internal/api/server.go`, `internal/api/handlers.go`, `internal/api/workspace_test.go`, `api/openapi.yaml`, `Dockerfile`, and `.github/workflows/release.yml` (injecting `Version` and `BuildSHA` via `-ldflags`).

- `just web-gen && just web-lint && just build-all` -> PASS (OpenAPI v0.7.0 -> `schema.d.ts`, 0 TS errors, 0 oxlint errors/warnings, main chunk 413.41 kB, `web/dist` and `internal/webui/dist` identical).
- `gofmt`, `go vet ./...`, `golangci-lint run ./...` -> PASS (0 issues).
- `DIFFOTTER_TEST_DSN="host=127.0.0.1 port=5434 ..." go test -race -count=1 ./...` -> PASS (all test packages pass, 0 skips, 0 failures, 0 leftover `diffotter_test_*` DBs).
- `govulncheck ./...` -> PASS (no vulnerabilities found); `gitleaks detect --no-git --config .gitleaks.toml` -> PASS (4.25 MB scanned, no leaks); `actionlint` -> PASS.
- `just sbom` -> PASS (36 components written to `.cache/diffotter-sbom.cdx.json`).
- `bash scripts/backup_restore_drill.sh` (Postgres 5434) -> PASS (13 tables verified, exact row count parity).
- Full Postgres E2E stack smoke (disposable DB on 5434): `migrate` idempotence (9 applied, then 0), `doctor --dsn` (`ok`, 9 migrations), signed `installation` + `pull_request` + `issue_comment` (`/diffotter review`) webhooks (202), `worker --watch` draining 3 deliveries and exiting 0 on SIGTERM, PR metadata persisted, API auth (`401` unauth, `403` cross-workspace, `200` with `Content-Encoding: gzip` + `ribbon`), redacted `GET /v1/deliveries`, shadow `POST /v1/runs/{id}/publish` fail-closed (`409`), `?format=prompt` (`# DiffOtter Remediation Brief`), approved `learned_rules` suppression on rerun (`active=1`, `suppressed=1` via `?suppressed=true`), and `retention prune --older-than 30d` dry-run + `--apply` (0s rejected with exit 2). Temp DB dropped.
- `bash web/scripts/qa_browser.sh` -> PASS (0 console errors, 0 horizontal overflow across 1440/1280/390 light and dark; covers PR #42 title, `prompt` export, `inline-copy-prompt-`, diff search, shadow-disabled publish buttons, `preset-py-cors` 5 findings, `workbench-copy-prompt`, Installations deliveries + manifest toggle, `deck_decide_and_undo`, and `deck_fast_flick`).
- `bash web/scripts/qa_local_mode.sh` -> PASS (`local_staged_findings: 3`, `local_recapture: OK`, 0 console errors).
- Live T3 `preview_*` walkthrough: Sign-in flow on auth-gated port 18894 (invalid token alert, valid token login, Sign out back to Sign-in); open demo walkthrough across Inbox, Installations, Review Desk (1280x800 and 390x844), Policy (Python/CORS present), Digest, Workbench (4 presets + prompt button), and Pilot (0 overflow). Found and fixed 4s polling tearing down the hero river animation (`silent = false` in `App.tsx`, `InboxPage.tsx`, `ReviewDeskPage.tsx`); confirmed `anims: 0` across a 5s wait crossing the poll interval. Refreshed `docs/screenshots/{inbox-overview-light,review-desk-light,review-desk-dark,patch-workbench-light}.png`.
- `docker build -t diffotter:local-check .` + `--demo` smoke -> PASS (35.0 MB image, `/v1/health` 200, `/` HTML verified).

Not tried on a physical phone. Database integration tests skip themselves when `DIFFOTTER_TEST_DSN` is unset and the default 5434 cluster is unreachable; on this run Postgres 5434 was active and zero tests skipped.

Note on `GOTMPDIR`: Go 1.27 puts `t.TempDir()` under `GOTMPDIR`. Always point `GOTMPDIR` outside the repo (`$HOME/.cache/gotmp`).

## External blockers and next actions

- **Live GitHub App sandbox pilot (R02-06):** requires approved sandbox installation and secured App/webhook credentials.
- **Paired Mira comparison and local/open-weight model runs (R03-01 / R03-02):** DiffOtter is permanently free and open source (never paid); paired live runs use only deterministic checks or local/self-hosted open-weight models (e.g., Ollama, vLLM, llama.cpp) plus authorized paired inputs.
- **Live publishing switchover (R04-02):** gated behind sandbox/pilot promotion; Mira remains sole live publisher.
- **Release hardening (R10-01 / R10-02):** SBOM generator, backup/restore drill, and GHCR image publishing are done (v0.8.0); signed tag releases and two-week pilot run remain open. Physical-phone verification remains open (device held by another thread at last attempt).
