# DiffOtter project map

DiffOtter has one Go binary with a local review workflow, a read-only GitHub shadow workflow, an OpenAPI 3.0.3 v1.0.0 HTTP API, and an embedded React 19 Riverbed Review Desk web UI. This map covers the `v1.0.0` release checkout. See [Roadmap](ROADMAP.md) for remaining live gates and [Handoff](HANDOFF.md) for the current checkpoint.

## Entry points and data flow

```mermaid
flowchart LR
    C["cmd/diffotter → cli.Run"]
    G["Local Git → snapshot.Capture"]
    E["engine.Run → review.Result v1"]
    O["Text / JSON / Markdown / SARIF"]
    H["Signed GitHub delivery → webhook serve"]
    D["Private files or Postgres deliveries"]
    W["worker → PlanDelivery"]
    F["GitHub PR metadata and files"]
    P["Postgres snapshots, runs, findings"]
    S["snapshots / installations"]
    C --> G --> E --> O
    H --> D --> W
    W -->|"optional read-only access"| F
    F -->|"patch and file metadata"| E
    W -->|"Postgres mode"| P
    E -->|"worker records state and findings"| P --> S
```

- **Local path.** `diff`, `review`, and `eval` use Git to capture a coherent snapshot. `diff` writes raw bytes. `review` validates policy, captures the patch, runs the engine, and renders a result. `eval` compares deterministic results against pinned manifest expectations. `doctor`, `config validate`, and `version` report environment, policy, and compatibility.
- **Ingress path.** `webhook serve` authenticates and bounds the raw body before recording it. The delivery ID deduplicates persistence. The file or DB row is the current processing intent. The handler makes no forge or provider requests.
- **Shadow execution.** File mode classifies deliveries only. Postgres mode applies lifecycle decisions and can fetch a patch via configured GitHub access. It adapts the patch to an engine snapshot and stores findings and run state. Optional model execution uses the same provider client as local review with separate worker configuration.
- **Shadow inspection & Review Desk.** `snapshots` and `installations` provide operator CLI views over the database, while `diffotter api serve` (or `diffotter ui`) serves the OpenAPI v1.0.0 API (`/v1/readyz`, `/v1/metrics`, `--log-format`, strict CSP/security headers) and embedded Riverbed Review Desk UI with workspace scoping, Sign-in on `DIFFOTTER_API_TOKEN`, redacted deliveries, Setup UI, retention pruning, scoped repo exports/deletes, and shadow-safe publish previews.

## Source and test ownership

| Area | Start here | Verification and interfaces |
| --- | --- | --- |
| Binary and dispatch | [main.go](../cmd/diffotter/main.go), [cli.go](../internal/cli/cli.go), [completion.go](../internal/cli/completion.go), [init.go](../internal/cli/init.go), [migrate.go](../internal/cli/migrate.go), [retention.go](../internal/cli/retention.go), [review_pr.go](../internal/cli/review_pr.go), [setup.go](../internal/cli/setup.go), [version.go](../internal/cli/version.go), [status.go](../internal/cli/status.go), [api.go](../internal/cli/api.go) | [CLI tests](../internal/cli/cli_test.go), [completion tests](../internal/cli/completion_test.go), [init tests](../internal/cli/init_test.go), [review PR tests](../internal/cli/review_pr_test.go), [setup tests](../internal/cli/setup_test.go), [status tests](../internal/cli/status_test.go). Command help, stdout/stderr, exit codes, schema versions, `completion`, `init`, `migrate`, `retention prune\|export\|delete-repo`, `review --pr`, `setup`, `api serve`, `ui`, `status` |
| Git capture and raw diff | [snapshot.go](../internal/snapshot/snapshot.go), [diff.go](../internal/cli/diff.go) | [Snapshot tests](../internal/snapshot/snapshot_test.go). Selectors, stability, merge-base, unborn and detached HEAD, path filters, binary files and checkout integrity |
| Patch parser | [parse.go](../internal/patch/parse.go) | [Parser tests](../internal/patch/parse_test.go), [fuzz test](../internal/patch/parse_fuzz_test.go), [benchmark](../internal/patch/bench_test.go). File identity, changed lines, visible hunk spans, structured `HunkLine` rows, `BinaryPath`, quotes, rename and CRLF |
| Analysis and anchoring | [run.go](../internal/engine/run.go), [deterministic.go](../internal/engine/deterministic.go), [analyzers.go](../internal/engine/analyzers.go), [ast_go.go](../internal/engine/ast_go.go), [patch_analyzers.go](../internal/engine/patch_analyzers.go), [summary.go](../internal/engine/summary.go) | [Engine tests](../internal/engine/engine_test.go), [analyzer tests](../internal/engine/analyzers_test.go), [new analyzer tests](../internal/engine/new_analyzers_test.go), [summary tests](../internal/engine/summary_test.go), [large-PR benchmark](../internal/engine/bench_test.go). Declarative `BuiltinAnalyzers()` registry (28 checks across line, `go-ast`, `workflow`, `dockerfile`, `k8s`, `sql`, `js-ts`, `rust`, `python`, `http`), deterministic walkthrough & risk summary, coverage, state, deterministic IDs, candidate anchors, policy and budget |
| Mira adapter | [mira.go](../internal/mira/mira.go) | [Mira tests](../internal/mira/mira_test.go). Read-only quote-safe command runner, timeout enforcement, forge credential stripping, `ErrEmptyPatch`, schema translation |
| Review Desk Web UI | [web/](../web/), [Current.tsx](../web/src/components/Current.tsx) (file ribbon), [Deck.tsx](../web/src/components/Deck.tsx) (one finding at a time), [verdict.ts](../web/src/lib/verdict.ts) (outcome sentences and inbox lanes), [Page.tsx](../web/src/components/Page.tsx) (page heads, segmented control, bars, empty states), [DiffViewer.tsx](../web/src/components/DiffViewer.tsx), [ChangeFlowDiagram.tsx](../web/src/components/ChangeFlowDiagram.tsx), [pages/](../web/src/pages/), [index.css](../web/src/index.css) (tokens), [webui.go](../internal/webui/webui.go) | [qa_browser.sh](../web/scripts/qa_browser.sh), [qa_local_mode.sh](../web/scripts/qa_local_mode.sh). React 19 + Vite + strict TS + Tailwind v4 + generated `web/src/api/schema.d.ts`, embedded into `bin/diffotter`. The design language is [Riverbed](../.claude/skills/riverbed-design/SKILL.md). Seven hash-routed views: Inbox, Review Desk, Workbench, Digest, Installations, Policy, Pilot lab |
| Containers, OSS & CI | [Dockerfile](../Dockerfile), [docker-compose.yml](../docker-compose.yml), [.env.example](../.env.example), [.gitleaks.toml](../.gitleaks.toml), [ci.yml](../.github/workflows/ci.yml), [release.yml](../.github/workflows/release.yml), [generate_sbom.py](../scripts/generate_sbom.py), [backup_restore_drill.sh](../scripts/backup_restore_drill.sh), [SECURITY.md](../SECURITY.md), [CHANGELOG.md](../CHANGELOG.md), [CODE_OF_CONDUCT.md](../CODE_OF_CONDUCT.md), [justfile](../justfile) | Multi-stage CGO-free image (35.0 MB), Postgres 17 Compose stack with `shadow` webhook + `worker --watch` profile, CycloneDX 1.5 SBOM (`just sbom`), backup/restore parity drill, Go + Web CI and tag-triggered release workflow |
| Provider access | [provider.go](../internal/engine/provider.go), [review.go](../internal/cli/review.go), [worker.go](../internal/cli/worker.go) | [Provider tests](../internal/engine/provider_test.go) and [CLI review tests](../internal/cli/review_test.go). Wire format, input and response limits, timeout, headers, redirects and failure states |
| Review schema and rendering | [result.go](../internal/review/result.go), [render.go](../internal/review/render.go), [fixtures](../internal/review/testdata), [review_output.go](../internal/cli/review_output.go), [sarif.go](../internal/cli/sarif.go) | [Contract tests](../internal/review/result_test.go) and CLI review tests. Shared text, Markdown, SARIF 2.1.0, and `RenderAgentPrompt` (`--format prompt`) renderers used by both CLI and API |
| Policy and diagnostics | [policy.go](../internal/policy/policy.go), [hierarchy.go](../internal/policy/hierarchy.go), [config.go](../internal/cli/config.go), [doctor.go](../internal/cli/doctor.go) | [Policy tests](../internal/policy/policy_test.go), [hierarchy tests](../internal/policy/hierarchy_test.go), [fuzz test](../internal/policy/policy_fuzz_test.go), [CLI policy tests](../internal/cli/policy_test.go), [doctor tests](../internal/cli/doctor_test.go) |
| Offline evaluation | [eval.go](../internal/cli/eval.go), [eval tests](../internal/cli/eval_test.go) | Strict manifest v1, pinned Git metadata, one-to-one findings match, explicit pass/fail/error; non-serialized per-case evidence (coverage, policy revision, incomplete reasons, matched actuals, timings, error) feeds the pilot ledger/export |
| Pilot harness | [internal/pilot](../internal/pilot/compare.go), [pilot.go](../internal/cli/pilot.go), [pilot_compare.go](../internal/cli/pilot_compare.go), [pilot tests](../internal/cli/pilot_test.go) | Shared Go comparator (`internal/pilot`) reused by both `diffotter pilot compare` and `POST /v1/pilot/compare`. Versioned JSONL ledger, redacted export, pairing, input pinning, evidence-loss, label coverage, and cost-basis comparability |
| Webhook trust and durability | [webhook.go](../internal/github/webhook.go), [handler.go](../internal/github/handler.go), [file store](../internal/github/store.go), [CLI listener](../internal/cli/webhook.go), [Postgres adapter](../internal/cli/delivery_store.go) | GitHub package tests, [listener tests](../internal/cli/webhook_test.go), [CLI Postgres tests](../internal/cli/postgres_test.go) |
| Lifecycle planning | [event.go](../internal/github/event.go), [plan.go](../internal/github/plan.go), [worker.go](../internal/cli/worker.go) | [Event tests](../internal/github/event_test.go), [planner tests](../internal/github/plan_test.go), [command tests](../internal/github/commands_test.go), [fuzz test](../internal/github/event_fuzz_test.go), [worker tests](../internal/cli/worker_test.go). Covers `pull_request` (canceling pending runs on `closed`/`converted_to_draft`), `issue_comment` (`/diffotter review\|rerun` and `@diffotter review\|rerun`), `installation`, `installation_repositories`, and `repository` (`renamed`/`deleted`) |
| Forge access, publishing & worker | [GitHub client](../internal/github/client.go), [App token source](../internal/github/app.go), [publish.go](../internal/github/publish.go), [worker_store.go](../internal/cli/worker_store.go), [worker](../internal/cli/worker.go) | [GitHub client tests](../internal/github/client_test.go), [publish tests](../internal/github/publish_test.go) with loopback fakes. Gated publishing adapter (`ErrPublishDisabled`, `ErrMissingWritePermission`, `ErrHeadSuperseded`, idempotent `PublishMarker` reconciliation), disabled by default in shadow mode |
| Persistence | [store model/interface](../internal/store/model.go), [Postgres implementation](../internal/store/postgres/postgres.go), [Embedded migrations](../internal/store/migrations/embed.go), [Migrator](../internal/store/postgres/migrate.go) | [Model tests](../internal/store/model_test.go), [DB tests](../internal/store/postgres/postgres_test.go), [migrate tests](../internal/store/postgres/migrate_test.go), and [durable tests](../internal/store/postgres/durable_test.go). Migrations `0001..0010` (12 tables + PR metadata + `issue_context` + 7 indexes), batch/aggregate queries, `diffotter migrate`/`--auto-migrate`, `retention prune\|export\|delete-repo`, `doctor --dsn`, `ListSnapshotsMeta` |
| Read & workspace API | [OpenAPI spec](../api/openapi.yaml), [API types](../internal/api/types.go), [server.go](../internal/api/server.go), [handlers.go](../internal/api/handlers.go), [workspace_handlers.go](../internal/api/workspace_handlers.go), [metrics.go](../internal/api/metrics.go), [security.go](../internal/api/security.go), [logging.go](../internal/api/logging.go), [compress.go](../internal/api/compress.go), [memstore.go](../internal/api/memstore.go) | [API tests](../internal/api/types_test.go), [acceptance tests](../internal/api/acceptance_test.go), [server tests](../internal/api/server_test.go), [workspace tests](../internal/api/workspace_test.go), [platform tests](../internal/api/platform_test.go). OpenAPI 3.0.3 v1.0.0, `/v1/readyz`, `/v1/metrics`, strict CSP/security headers, path-only request logger, gzip compression, constant-time bearer auth, `RevisionRibbon`, per-file `contentDigest`, `GET/POST /v1/setup`, `POST /v1/setup/verify`, `GET /v1/repos/{owner}/{repo}/export`, `DELETE /v1/repos/{owner}/{repo}/data`, `POST /v1/admin/retention/prune`, `GET /v1/deliveries`, `PATCH /v1/repos/{owner}/{repo}`, gated `POST /v1/runs/{runId}/publish`, `?format=prompt` |
| Shadow inspection | [snapshots.go](../internal/cli/snapshots.go), [installations.go](../internal/cli/installations.go) | CLI Postgres tests. Stored snapshot order, finding rendering and recorded installation activity |
| Tooling and CI | [go.mod](../go.mod), [go.sum](../go.sum), [justfile](../justfile), [lint config](../.golangci.yml), [CI](../.github/workflows/ci.yml), [workspace hooks](../.superset/config.json) | Go version pinned in `go.mod`. CI adds race testing and vulnerability checking. Workspace setup currently runs `go mod tidy`, which can change dependency files |
| Brand and distribution | [Asset kit](../assets/README.md), [name](NAMING.md), [license](../LICENSE), [contribution guide](../CONTRIBUTING.md) | Source build and logo artifacts. Distribution, containers and signed releases have roadmap gates |

The package dependencies can be refreshed from the compiler metadata.

```sh
go list ./...
go list -f '{{.ImportPath}} {{join .Imports " "}}' ./...
go test -list . ./...
```

## Contracts to carry across a change

| Boundary | Invariant |
| --- | --- |
| Git → snapshot | Capture selectors are mutually exclusive. Validate the commit/ref and recheck capture stability. Untracked files are excluded unless staged. Incomplete capture cannot produce a clean review |
| Patch → finding | Every finding refers to an actual old/new-side range inside the visible patch. The engine needs `snapshot.Files` as well as parsed hunks. Preserve rename identity, deletion/addition side rules, skipped files and coverage |
| Result → consumer | Review schema v1 and its fixtures are the machine contract. Execution state, policy verdict and publication are distinct. Completed may be clean or needs-attention. Non-completed always reports unknown with reasons. Persistent `pending` and `canceled` states are store workflow states |
| Webhook → worker | Authenticity and bounded parsing precede persistence and 202. Duplicate receipt succeeds with the original identity. Accepted means recorded. Retry and revocation tests must separately prove processing safety |
| Forge → immutable review input | A complete patch must belong to the exact base/head pair and account for usable files. The client normalizes hunk-only GitHub patches with synthesized file headers and re-checks the pair after the last page; the worker also preflights base/head and treats draft, closed, changed or missing patches as no-snapshot outcomes with reasons. Delivery retries are bounded by attempt count and claim lease, and HTTP requests default to a 30-second timeout. Live-installation validation remains in the pilot gate |
| Operator → egress | GitHub read access and model egress are independent. Model API keys, App keys, webhook secret and database credentials stay outside repository policy and exports |
| Store → history | Keep snapshot identity, run state, verdict and findings attached to the original commits. Newest stored snapshot is local history. Live freshness and authorization require their own checks |

## Documentation ownership

| Question | Authority |
| --- | --- |
| What ships next and how do we know it is done? | [Roadmap](ROADMAP.md) |
| Where does a new session begin? | [Agent instructions](../AGENTS.md), then [handoff](HANDOFF.md) |
| Who uses it and which interactions matter? | [Product](PRODUCT.md) |
| How do I invoke the binary and interpret output? | [CLI](CLI.md) |
| How do types, evidence and persistence fit together? | [Architecture](ARCHITECTURE.md) |
| Which GitHub permissions, events and lifecycle changes matter? | [GitHub](GITHUB.md) |
| How do I set up, run, migrate or diagnose it? | [Operations](OPERATIONS.md) |
| What is the reproducible quality bar? | [Evaluation](EVALUATION.md) |
| What informs competitor comparison and branding? | [Competitive research](COMPETITORS.md), [name](NAMING.md), [assets](../assets/README.md) |
