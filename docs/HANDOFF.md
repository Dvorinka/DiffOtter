# DiffOtter implementation handoff

This is the checkout's continuation checkpoint. The [roadmap](ROADMAP.md) owns milestone state and work order. The [project map](PROJECT_MAP.md) owns code navigation. Read [AGENTS.md](../AGENTS.md) before resuming.

## Current state

- Branch `main` (synced with `origin/main`, PR #5 merged, `v1.0.0` tagged `3855c17` and released with both `build-and-release` and `publish-container` green); 100% Apache-2.0, never paid.
- **v1.0.0 stable release readiness, observability, security, UX polish, and physical-phone verification:**
  - **Observability & probes:** added `internal/api/metrics.go` (zero-dep atomic HTTP counters + auth-gated Prometheus exposition at `GET /v1/metrics`), `GET /v1/readyz` checking Postgres connectivity and `PendingMigrations == 0` without echoing raw DB errors (503 `not_ready`), and `GET /v1/health` + `GET /v1/readyz` + `api.WithSecurityHeaders` on `diffotter webhook serve`. Added `diffotter api serve --log-format text|json|off` (`internal/api/logging.go`, path-only, never logs query strings/headers/tokens/bodies; invalid value exits 2).
  - **Strict CSP & HTTP security headers:** added `internal/api/security.go` (`X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Permissions-Policy`, `Content-Security-Policy` with `script-src 'self'` and zero `'unsafe-inline'` scripts). Replaced inline dark-mode bootstrap in `web/index.html` with external `web/public/theme-init.js`.
  - **UX & accessibility completion:** fixed `PanelHead` (`items-start`, `min-w-0 flex-1`) and `SetupPage` icon wrapping (`shrink-0`), fixed missing `id="setup-auto-publish"` on `SelectField` in `SetupPage.tsx` (caught by automated WCAG 2.2 AA check), added per-repo `"Delete data"` typed-confirmation dialog in `InstallationsPage.tsx`, wired `onRepositoryDataDeleted` in `App.tsx`, and added Split-view search highlights (`data-search-match`) + large-file render guard (`1500` line threshold, `400` line preview) in `DiffViewer.tsx`.
  - **OpenAPI, Compose & version alignment (`1.0.0`):** updated `api/openapi.yaml` (`info.version: 1.0.0`, `/v1/readyz`, `/v1/metrics`, `ReadyResponse`), regenerated `web/src/api/schema.d.ts`, aligned version across CLI, API, `web/package.json`, `scripts/generate_sbom.py`, `Dockerfile` (healthcheck `/v1/readyz`), `docker-compose.yml` (API and webhook `/v1/readyz` healthchecks), and `justfile` (added `bench`).
  - **Large-PR benchmarks & test isolation:** added `internal/patch/bench_test.go` (`BenchmarkParseLargePatch`) and `internal/engine/bench_test.go` (`BenchmarkEngineRunLargePR`, `TestEngineRunLargePRDeterminismAndCoverage`). Hardened `TestServeWebhookLifecycle` in `internal/cli/webhook_test.go` (`DisableKeepAlives: true`, drain `/other` body, `15s` shutdown wait exceeding `webhook.go`'s `10s` timeout) after observing load-induced keep-alive shutdown timeouts.
- **Measured verification (2026-12-22, v1.0.0):**
  - `just web-gen && just web-lint && just build-all && diff -rq web/dist internal/webui/dist && test -f internal/webui/dist/theme-init.js` -> PASS (0 TS errors, 0 oxlint errors/warnings, main chunk `427.22 kB`, `SetupPage` lazy chunk `19.43 kB`, `web/dist` and `internal/webui/dist` identical).
  - Static & security checks: `gofmt -l cmd internal` empty, `go vet ./...`, `golangci-lint run ./...` (0 issues), `govulncheck ./...` (0 vulnerabilities), `gitleaks detect --no-git --config .gitleaks.toml` (4.79 MB scanned, 0 leaks), `actionlint` (PASS), `just sbom` (37 components, version `1.0.0`), `git diff --check` (PASS).
  - Go `-race` suite against disposable Postgres 17 (`postgres:17-alpine`, loopback `127.0.0.1:15439`): all 14 tested packages PASS with zero races and zero leftover `diffotter_test_*` DBs (initial full run passed 13/14 packages with `TestServeWebhookLifecycle` timing out under load; after test-client hardening, `TestServeWebhookLifecycle` passed 10/10 in `2.694s` and full `internal/cli` passed in `330.588s`; `internal/store/postgres` `406.536s`, `internal/api` `6.081s`, `internal/engine` `9.447s`, `internal/github` `188.642s`, `internal/snapshot` `192.059s`).
  - `bash scripts/backup_restore_drill.sh` (Postgres 17 on `15439`) -> PASS (`13 tables verified`, `diffotter_schema_migrations:10`, exact row parity). Disposable container removed.
  - Large-PR benchmarks (`go test -bench=. -benchtime=200ms -run='^$' ./internal/patch ./internal/engine`): `BenchmarkParseLargePatch-16` `3179603 ns/op` (`75.39 MB/s`), `BenchmarkEngineRunLargePR-16` `154217625 ns/op` (`2.34 MB/s`).
  - Built-binary CLI smokes: `version --format json` -> `{"version":"1.0.0","resultSchemaVersions":[1]}`; `api serve --demo --log-format invalid` -> exit `2`.
  - `bash web/scripts/qa_browser.sh && bash web/scripts/qa_local_mode.sh` -> PASS (`readyz_metrics_csp: OK`, `export_endpoints: OK (sarif, markdown, json, prompt)`, `a11y[inbox|desk|installations|setup]: OK h1=1 btns=ok fields=ok`, `keyboard_tab_focus: "BUTTON"`, `repo_delete_guard: empty_disabled=true wrong_disabled=true`, `prefers_reduced_motion: true`, zero overflow across `1440x900`, `1280x800`, `390x844`, and `320x640`, `local_recapture: OK`, zero console errors). Visually inspected `setup-desktop-light.png` and `setup-mobile-light.png` (panel icons inline top-right, zero wrap). Refreshed curated `docs/screenshots/{inbox-overview-light,review-desk-light,review-desk-dark,patch-workbench-light,setup-light}.png`.
  - Physical Android phone verification (`RZCT709LYGD`, Samsung SM-A336B, Android 16.0, Brave Browser `com.brave.browser`, driven via T3 `device_open` + bound `agent-device` + `adb reverse tcp:18897 tcp:18897`): PASS across dark-mode Inbox, PR #42 Review Desk (river ribbon, continuity banner, intraline diff, stitched warning, one-thumb bottom dock), and `#/setup` (crisp layout, zero clipping). Demo server daemon, `.cache/phone-demo.*`, and `adb reverse` cleaned up.
  - `docker build -t diffotter:local-check .` + `--demo` container smoke -> PASS (`35387482` bytes / 35.4 MB; `/v1/health` `1.0.0`, `/v1/readyz` `ready`, `/v1/metrics` `diffotter_info`, `/theme-init.js` `200`, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, strict `script-src 'self'` CSP verified).
  - Live Proxmox CT 920 (`diffotter`) upgraded from `ghcr.io/dvorinka/diffotter:v0.8.0` to `ghcr.io/dvorinka/diffotter:v1.0.0` (compose file `/opt/diffotter/docker-compose.yml` re-pinned, images pulled, api/webhook/worker recreated); `/v1/readyz` (`{"status":"ready","version":"1.0.0","appliedMigrations":10}`), `/v1/health` (`1.0.0`), and `/v1/metrics` (version `1.0.0`, `diffotter_migrations_applied 10`, `diffotter_migrations_pending 0`) all verified.
  - External gates still open (not code-complete locally): live two-week team pilot soak (R02-06/R10-01), paired Mira comparison on local/open-weight setups (R03-01/R03-02), and repo-by-repo live publishing promotion (R04-02).

## Previous checkpoint (v0.9.0)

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
  - Pushed, tagged `v0.9.0`, released with both `build-and-release` and `publish-container` green. Physical-phone verification and live GitHub App sandbox soak remain deferred as external gates.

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

## External gates remaining (require operator authorization/credentials)

All code-local work for v1.0.0 is complete and verified. The following gates cannot proceed without external resources:

| Gate | ID | What's needed | Why it's blocked |
|---|---|---|---|
| Live GitHub App sandbox pilot | R02-06 / R10-01 | Approved sandbox installation + secured GitHub App ID, private key, webhook secret | Sandbox install and credentials are operator-controlled; zero live GitHub writes have been performed. GitHub App cannot be created via CLI — requires web UI. |
| Local/open-weight provider verification | R03-01 | Self-hosted open-weight model endpoint (Ollama, vLLM, or llama.cpp) on `localhost` or private LAN | Ollama CLI installed but `llama-server` binary missing (root required). User excluded local AI, Proxmox, and cliproxy from this session. Provider chain already verified with mock OpenAI-compatible server (state completed, 1 finding, usage tracked). |
| Paired Mira comparison | R03-02 | Mira walkthrough output from local/open-weight runs | User excluded Proxmox and cliproxy from this session. Mira on CT 907 unreachable without those. |
| Repo-by-repo publishing promotion | R04-02 | Live GitHub.com soak, repo-by-repo promotion, rollback proof | Sandbox repo `Dvorinka/diffotter-sandbox` created and populated. Diffotter tested locally against it (clean verdict). Publish-preview flow not yet tested live — needs GitHub App credentials (R02-06) first. |
| Two-week team pilot soak | R10-01 | Live operator soak period | External timeline; depends on R02-06 sandbox. |
| Release hardening (signed tag) | R10-02 | Signed annotated tag, GHCR publish, SLSA attestation artifacts | GPG key generated (`C8F88216B55B73DFDF18FEF41422E0A47FD07510`, DiffOtter Release Signing <release@diffotter.dev>). Signed tag `v1.0.0-signed` created on `aa37043` and pushed to `origin`. Unsigned `v1.0.0` (`3855c17`) remains the release tag. |

### Immediate next step (choose one)

- **"Provide GitHub App credentials"** → App ID, private key PEM, and webhook secret from GitHub web UI; I'll install it on `Dvorinka/diffotter-sandbox` and execute the `diffotter <verb> <repo> <branch>` flow
- **"Begin repo-by-repo promotion"** → Point me at additional target repos (owner/name); I'll execute export/delete/gate-toggle flows with loopback fakes against `Dvorinka/diffotter-sandbox`
- **"Nothing — wait on external"** → Hold until GitHub App credentials are available; R03-01/R03-02 excluded by user request (no local AI, no Proxmox, no cliproxy)

Already completed this session:
- **R10-02:** GPG key generated; signed tag `v1.0.0-signed` on `aa37043` pushed to `origin`
- **R04-02:** Sandbox repo `Dvorinka/diffotter-sandbox` created, populated, and diffotter tested locally (clean verdict, no AI)
- **Local verification:** `gofmt`, `go vet`, `golangci-lint` (0 issues), `go test ./...` (all 16 packages pass), diffotter binary builds and runs offline

No emojis.
