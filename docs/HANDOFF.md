# DiffOtter implementation handoff

This is the checkout's continuation checkpoint. The [roadmap](ROADMAP.md) owns milestone state and work order. The [project map](PROJECT_MAP.md) owns code navigation. Read [AGENTS.md](../AGENTS.md) before resuming.

## Current state

- Branch `feat/local-foundation`, preparing open-source `v0.7.0` release (100% Apache-2.0, never paid).
- **Latest baseline (2026-12-22, v0.7.0 platform pass):**
  - **Embedded migrations & Postgres performance:** `0009_pr_metadata_and_indexes.sql` adds PR metadata columns (`pr_title`, `pr_author`, `pr_url`, `base_ref`, `head_ref`) and 7 indexes (keeps exact 12 base tables). `internal/store/migrations/embed.go` and `internal/store/postgres/migrate.go` add `diffotter migrate`, `--auto-migrate`, `diffotter retention prune`, `doctor --dsn`, connection pooling, and `ListSnapshotsMeta` (zero BYTEA patch reads during stats/digest/listing).
  - **GitHub & worker depth:** `issue_comment` `/diffotter review|rerun` (bot/outsider-safe), PR metadata persistence, bounded retries on `github.Client` and `OpenAIProvider`, continuous `worker --watch`, approved `learned_rules` applied to reruns and worker runs, and optional `DIFFOTTER_PROVIDER_{INPUT,OUTPUT}_COST_PER_1M` accounting.
  - **Engine & Agent handoff:** 22 native analyzers (added Go AST `context.Background`, `time.After`, `rows.Err`, Python `shell=True`/`yaml.load`/`pickle`/`bare-except`, and CORS wildcard+credentials) plus `review.RenderAgentPrompt` (`--format prompt`, `?format=prompt`, Workbench export, inline `Copy fix prompt`).
  - **API v0.7.0 & Riverbed UI:** gzip compression (`WithGzip`), constant-time token compare, `ServerMeta.authRequired`/`publishGloballyEnabled`, `RevisionRibbon` (eliminates Inbox N*3 waterfall), per-file `DiffFile.contentDigest` continuity with `Same` badge and `Carry over unchanged` action, `All read and decided` completion banner, `GET /v1/deliveries` (redacted), `PATCH /v1/repos/{owner}/{repo}`, gated `POST /v1/runs/{runId}/publish` (409 fail-closed in shadow mode). Riverbed UI adds Sign-in screen on 401, Blob authenticated downloads, memoized DiffViewer with in-file search and collapse-all hunks (multi-hunk files), PR metadata + external GitHub links, silent 4s pending-run polling (no hero river re-animation), deliveries panel, and copyable GitHub App manifest.
  - **Ops:** `docker-compose.yml` adds continuous `worker` profile and `--auto-migrate`; `scripts/generate_sbom.py` (`just sbom` and `release.yml`) produces CycloneDX 1.5 SBOM; `scripts/backup_restore_drill.sh` verifies full `pg_dump`/restore parity.

## Latest completed slices (Turns 3, 4 & 5)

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
- **Release hardening (R10-01 / R10-02):** SBOM generator and local backup/restore drill are done; signed tag releases and two-week pilot run remain open.
