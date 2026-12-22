# DiffOtter implementation handoff

This is the checkout's continuation checkpoint. The [roadmap](ROADMAP.md) owns milestone state and work order. The [project map](PROJECT_MAP.md) owns code navigation. Read [AGENTS.md](../AGENTS.md) before resuming.

## Current state

- Branch `feat/setup-cli`, building on the open-source `v0.8.0` cutover/polish work (`feat/v0.8-cutover-and-polish`); 100% Apache-2.0, never paid.
- **v0.8.0 cutover capabilities (this pass):**
  - **Provider fallback chain:** `engine.FallbackProvider` tries ordered providers and preserves the winning usage; `buildOpenAIProvider` in `internal/cli/review.go` wires `--fallback-model` (comma-separated, `DIFFOTTER_PROVIDER_FALLBACK_MODELS`/`_MODEL`), `--fallback-provider-url` (`DIFFOTTER_PROVIDER_FALLBACK_URL`), and `DIFFOTTER_PROVIDER_FALLBACK_API_KEY` across `review`, `worker`, and `eval`. Local/self-hosted open-weight endpoints only.
  - **Private-LAN HTTP:** `--allow-private-http` / `DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP=true` allows plain HTTP to RFC1918 IPs in addition to loopback; public plain HTTP still rejected. `doctor` reports it.
  - **Opt-in worker auto-publish:** `worker --publish-enabled --auto-publish-mode advisory_check|review_comment|both` (env `DIFFOTTER_PUBLISH_ENABLED`, `DIFFOTTER_AUTO_PUBLISH_MODE`, default `off`) publishes after completed runs on complete snapshots only when the repo also opted in, through the existing 4-gate `github` publisher; each write records a `publish_intents` row (`Actor=worker`), failures print `publish_err=` and never fail the delivery. API `ServerMeta` exposes `autoPublishMode`/`fallbackModels` (OpenAPI v0.8.0).
  - **Eval provider runs:** `diffotter eval --model/--provider-url/--fallback-model/--allow-private-http` runs cases through the provider chain; pilot ledger rows record provider usage, token counts, and a zero-paid-spend basis, and the export redactor preserves numeric `tokenIn`/`tokenOut` while redacting secrets.
  - **GHCR publishing:** `release.yml` `publish-container` job pushes multi-arch `ghcr.io/dvorinka/diffotter:<tag>` + `:latest` with OCI/Watchtower labels on release tags.
  - **Riverbed display preferences:** `web/src/lib/prefs.ts` persists theme/diff-layout/wrap/code-size/density in `localStorage`, applies CSS variables + `data-density`, and is shared by `AppShell` (header popover), `ReviewDeskPage` (diff mode), and `DiffViewer` (wrap + code size classes). Phones still force unified diff. Covered by the `display_prefs_popover` step in `qa_browser.sh`.
  - **Config surface:** `.env.example` and `docker-compose.yml` pass through fallback, private-HTTP, publish, and auto-publish variables to the `api` and `worker` services.
  - **Operator config file (no env vars):** `internal/configstore` (`configstore.go`) reads/writes `.diffotter.config.json` (mode 0600, gitignored) with `DIFFOTTER_CONFIG`/`--config` path override. `diffotter setup --interactive --write-config` prompts for provider + fallback chain, GitHub App (ID, private key PEM-or-path, webhook secret, installation ID, API base URL), DSN and publishing, then writes the file; `diffotter setup` verifies the resolved config (provider/fallback incl. cross-endpoint key rule, GitHub JWT + installation token + repo read, Postgres migration currency, publish posture). `internal/cli/api.go` passes `api.WithConfigPath(configstore.DefaultPath())` so `diffotter api serve`/`ui` read and write the same file the CLI writes, and the Review Desk `#/setup` page (`web/src/pages/SetupPage.tsx`, wired via `AppShell` `setup` route + `App.tsx` lazy route) saves and re-verifies the same fields.
- **Measured verification (2026-12-22, v0.8.0):** `just web-gen && just web-lint && just build-all` PASS (0 TS/oxlint errors, main chunk 418.33 kB, dist in sync); `gofmt -l` clean, `go vet` PASS, `golangci-lint` 0 issues, `actionlint` PASS; `DIFFOTTER_TEST_DSN="host=127.0.0.1 port=5434 user=diffotter password=diffotter dbname=diffotter" go test -race -count=1 ./...` PASS (all packages, Postgres 5434, 0 failures); `govulncheck` no vulnerabilities; `gitleaks detect --no-git` 4.40 MB scanned, no leaks; `just sbom` PASS (37 components, version 0.8.0); `bash web/scripts/qa_browser.sh` PASS (0 console errors/overflow incl. `display_prefs_popover: OK`); `bash web/scripts/qa_local_mode.sh` PASS (`local_recapture: OK`); `docker build -t diffotter:local-check .` + `--demo` container smoke PASS (35.1 MB, `/v1/health` 200 version 0.8.0); `git diff --check` OK. Physical-phone check deferred: `RZCT709LYGD` (SM-A336B) was held by another T3 thread session (`DEVICE_IN_USE`), so no device was driven; 390px layout remains covered by `qa_browser.sh`. Prior paired pilot eval artifacts under `.cache/pilot-eval/` (deterministic + provider-ledger runs via the local proxy chain) were produced in the earlier session and are git-ignored. This session (2026-12-22, `feat/setup-cli`): `go build ./...`, `go vet ./...`, `go test ./...` (all packages incl. `internal/configstore`), `golangci-lint run ./...` 0 issues, web `tsc --noEmit` + `oxlint` clean, and `vite build` PASS with a lazy `SetupPage-*.js` chunk; `go test ./internal/cli/ -run TestSetup -v` PASS.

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
