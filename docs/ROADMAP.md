# Roadmap

**v2.0.0 is published as the signed stable release (2026-12-25; Release workflow `51737831333`) after finalizing the local workflow and self-hostable shadow stack on source fixtures; v1.0.0 is the prior baseline.** Release availability, live readiness, and permission to publish reviews are separate. The queue below is authoritative for remaining work. The [handoff](HANDOFF.md) records the baseline and the [completion brief](COMPLETION.md) gives every open item a testable finish line.

## Remaining execution order

Take the first row that is **Ready**, or **Queued** with every dependency Done. **External** rows need the operator, other people or elapsed time: skip them, do not wait. Do not reimplement shipped features.

| Order | ID | State | Depends on | Result |
| --- | --- | --- | --- | --- |
| 1 | [R10-04](COMPLETION.md#r10-04-release-channel-correctness) | Done | - | Only stable tags publish; `latest` cannot move to a signing or prerelease tag |
| 2 | [R02-04c](COMPLETION.md#r02-04c-worker-claim-ownership) | Done | - | Fenced claims, bounded crash retries and backoff |
| 3 | [R02-04d](COMPLETION.md#r02-04d-lost-delivery-outcomes) | Done | R02-04c | Outages and early PR events retry; dead deliveries can be requeued |
| 4 | [R04-02a](COMPLETION.md#r04-02a-durable-publication) | Done | R02-04c | Durable publication claims, paginated marker reconciliation and recovery |
| 5 | [R05-06a-d](COMPLETION.md#r05-06-team-access-and-actor-identity) | Done | - | Route policy, named principals, verified audit actors, interface |
| 6 | [R04-01a](COMPLETION.md#r04-01-team-usability-and-accessibility) | Done | - | Multi-hunk browser check, axe-core scan matrix and keyboard/focus fixes |
| 7 | [R11-01](COMPLETION.md#r11-01-forge-boundary) | Done | 1-6 | Forge interface, shared types and forge-scoped schema |
| 8 | [R11-02](COMPLETION.md#r11-02-github-enterprise-server) | Done | R11-01 | GitHub Enterprise Server |
| 9 | [R11-03](COMPLETION.md#r11-03-gitlab) | Done | R11-01 | GitLab shadow adapter |
| 10 | [R11-04](COMPLETION.md#r11-04-forgejo) | Done | R11-03 | Forgejo shadow adapter |
| 11 | [R11-05](COMPLETION.md#r11-05-bitbucket-cloud) | Done | R11-03 | Bitbucket Cloud shadow adapter |
| 12 | [R11-06](COMPLETION.md#r11-06-editor-links) | Done | 1-6 | Editor links in local mode |
| 13 | [R11-07](COMPLETION.md#r11-07-cost-export) | Done | R05-06 | Usage and cost export |
| 14 | [R11-08](COMPLETION.md#r11-08-cross-repository-context) | Done | R05-06 | Bounded cross-repository context |
| 15 | [R11-09](COMPLETION.md#r11-09-supervised-handoff) | Done | 1-6 | Verified handoff bundle for coding agents |
| 16 | [R11-10](COMPLETION.md#r11-10-community-adapters) | Done | R11-03 | Adapter guide with a compiled example |
| 17 | [R20-01](COMPLETION.md#r20-01-single-sign-on) | Done | R05-06 | OpenID Connect sign-in |
| 18 | [R20-02](COMPLETION.md#r20-02-provisioning) | Done | R20-01 | SCIM provisioning |
| 19 | [R20-03](COMPLETION.md#r20-03-audit-log) | Done | R05-06 | Append-only audit events |
| 20 | [R20-04](COMPLETION.md#r20-04-residency-and-air-gap) | Done | 1-6 | Verified offline operation |
| 21 | [R20-05](COMPLETION.md#r20-05-scale-and-kubernetes) | Done | R02-04c | Measured scale and Kubernetes manifests |
| 22 | [R20-06](COMPLETION.md#r20-06-change-impact-and-release-intelligence) | Done | 1-6 | Change impact and release notes |
| 23 | [R30-01](COMPLETION.md#r30-01-committable-fix-suggestions) | Done | 1-6 | Deterministic human-applied suggestions anchored to visible lines |
| 24 | [R30-02](COMPLETION.md#r30-02-published-pr-summary-and-walkthrough) | Done | R04-02a | Summary and walkthrough in the gated review body |
| 25 | [R30-03](COMPLETION.md#r30-03-pr-comment-command-surface) | Done | R05-02 | Explain/summarize/why from stored evidence |
| 26 | [R30-04](COMPLETION.md#r30-04-external-sarif-ingestion) | Done | 1-6 | Opt-in SARIF 2.1.0 ingestion with dedup and anchors |
| 27 | [R30-05](COMPLETION.md#r30-05-review-profiles) | Done | R05-01 | Named opt-in profiles layered on policy hierarchy |
| 28 | [R30-06](COMPLETION.md#r30-06-digest-analytics-trends) | Done | R05-06 | Time-range workspace trend aggregates and UI, no per-person ranking |
| 29 | [R30-07](COMPLETION.md#r30-07-docstring-generation) | Done | 1-6 | Opt-in reviewable docstring suggestions, human-applied only |
| 30 | [R30-08](COMPLETION.md#r30-08-azure-devops-shadow-adapter) | Done | R11-05 | Fixture-proven Azure DevOps shadow adapter |
| 31 | [R30-09](COMPLETION.md#r30-09-review-output-customization) | Done | R30-05 | Quiet/Chill/Assertive profiles, tone, sections and PR message templates |
| 32 | [R30-10](COMPLETION.md#r30-10-auto-customization-and-effective-config) | Done | R30-09 | Detected guideline/profile suggestions and source-attributed config preview |
| 33 | [R30-11](COMPLETION.md#r30-11-merge-risk-and-pre-merge-checks) | Done | R30-05 | Deterministic risk score and configurable warning/error checks |
| 34 | [R30-12](COMPLETION.md#r30-12-change-stack-and-impact-view) | Done | R30-02 | Layered walkthrough, dependency impact and security blast radius |
| 35 | [R30-13](COMPLETION.md#r30-13-codebase-security-posture-dashboard) | Done | R30-06 | Severity and coverage posture with dependency/SARIF inputs, no person ranking |
| 36 | [R30-14](COMPLETION.md#r30-14-local-verification-scenarios) | Done | R30-12 | Opt-in configured command scenarios with bounded evidence, human-run only |
| 37 | [R30-15](COMPLETION.md#r30-15-finishing-touch-recipes) | Done | R30-01 | Named reviewable recipes and supervised handoff bundles only |
| 38 | [R30-16](COMPLETION.md#r30-16-grounded-review-qanda-and-explain-ui) | Done | R30-03 | Stored-evidence ask/explain in Review Desk with line citations |
| 39 | [R30-17](COMPLETION.md#r30-17-parcelot-and-signed-tool-bridge) | Done | R30-04 | Parcelot SARIF/scan import and signed outbound webhooks, opt-in |
| 40 | [R30-18](COMPLETION.md#r30-18-review-settings-studio) | Done | R30-09 | Operator UI for profiles, messages, checks, tools and previews with audit |
| 41 | [R30-19](COMPLETION.md#r30-19-triage-and-risk-queue) | Done | R30-11 | Workspace queue ranked by deterministic risk with saved filters, no auto-merge |
| 42 | [R30-20](COMPLETION.md#r30-20-local-mcp-review-server) | Done | R30-16 | Read-only stdio MCP tools for reviews, findings and handoff bundles |
| 43 | [R30-21](COMPLETION.md#r30-21-review-quality-corpus-and-calibration) | Done | R30-05 | Sanitized eval corpus, severity/value calibration and low-noise regression gates |
| 44 | [R40-01](COMPLETION.md#r40-01-atomic-delivery-claim-cte-and-partial-indexes) | Done | - | Single-query Postgres claim CTE + partial indexes (migration 0029), slashing worker tuple fetches and lock hold time |
| 45 | [R40-02](COMPLETION.md#r40-02-local-mcp-hardened-local-state-and-git-hooks) | Done | - | Local-first MCP (`mcp serve --local [--state-file]`), local state persistence error surfacing/backup, and idempotent `diffotter hook` manager |
| 46 | [R40-03](COMPLETION.md#r40-03-deeper-offline-analyzers-fix-suggestions-and-quality-corpus) | Done | - | Expanded offline multi-language analyzers (28 -> 38+), expanded deterministic fix suggestions (3 -> 10+ `git apply --check` rules), and 30+ case quality corpus |
| 47 | [R40-04](COMPLETION.md#r40-04-live-sse-event-stream-and-local-auto-refresh) | Done | R40-02 | Workspace-scoped stdlib SSE (`GET /v1/events/stream`) replacing 4s polling in Inbox/Review Desk + local checkout watch/auto-refresh |
| 48 | [R40-05](COMPLETION.md#r40-05-monolith-decomposition-and-codebase-hygiene) | Done | R40-01, R40-02, R40-04 | Modular decomposition of Go/React monoliths (`ReviewDeskPage`, `DiffViewer`, `workspace_handlers`, `postgres`, `memstore`) + `desloppify` cleanup |
| 49 | [R40-06](COMPLETION.md#r40-06-riverbed-diff-mobile-clustering-and-workbench-craft) | Done | R40-03, R40-05 | Riverbed diff & Workbench craft: `RiverBank` mobile patch clustering, hunk keyboard nav (`}`/`{`), clean-tree Staged/Base switcher, Workbench live policy-diff comparison, batch triage |
| 50 | [R40-07](COMPLETION.md#r40-07-post-v200-and-r40-browser-qa-coverage-lock-in) | Done | R40-04, R40-06 | Browser QA & E2E coverage lock-in across all post-v2.0.0 and R40 UI/API surfaces (1440/390/320 light/dark, full `axe-core` matrix) |
| 51 | [R40-08](COMPLETION.md#r40-08-cross-model-adversarial-audit-and-full-verification-gate) | Done | R40-01..R40-07 | Cross-model adversarial security, performance & release-readiness audit with full verification suite and 0 blockers |
| 52 | [R41-01](COMPLETION.md#r41-01-land-r40-safely-and-audit-its-release-hygiene) | Done | - | R40 committed in logical groups, pushed and PR #8 opened; 13 deleted dist assets proven replaced, migration 0029 moved to concurrent builds (write blocked 10.36s -> 1.17s), gitleaks allowlist exact synthetic only, old `dd70730` proven superseded by PR #7 |
| 53 | [R41-02](COMPLETION.md#r41-02-correctness-and-hygiene-audit) | Done | - | 17 TODO/FIXME all synthetic detector/example/docs; environment-gated skips justified and DB suites pass with DSN; desloppify gap driver identified as unassessed subjective dimensions + ignored `.cache`, not code; real structural findings split and dead code reviewed |
| 54 | [R41-03](COMPLETION.md#r41-03-forge-and-webhook-adapter-hardening) | Done | - | All five forge clients, App token, setup verification and CLI API clients refuse redirects with per-adapter tests; signature/replay/redaction matrix passes |
| 55 | [R41-04](COMPLETION.md#r41-04-prompt-injection-boundary) | Done | - | Prompt markers defused in untrusted diff/issue/related content; hostile-diff tests prove no marker injection, config sentinel leak, policy change or publication trigger |
| 56 | [R41-05](COMPLETION.md#r41-05-performance-engine-large-pr-desk-and-queue-workers) | Done | - | Engine 25.75 -> 8.04 ms/op (-68.8%, default branch 170.39 ms); 5k-line single-file desk 1.68s/64.6MB/4 long frames -> 0.52s/9.0MB/0 long frames (25-file PR 0.52s/8.1MB/61fps); worker SQL statements 11 -> 7 per delivery (xact 11095 -> 7200), 0 deadlocks; host-cgroup CPU limits scaling (1w/2w/4w 1099/2073/2539 del/s) |
| 57 | [R41-06](COMPLETION.md#r41-06-keyboard-first-review-desk-triage-and-evidence) | Done | - | `w` focuses a Why this finding section with anchored location, explanation, remediation guidance and suggestion count; browser QA keyboard assertion added |
| 58 | [R41-07](COMPLETION.md#r41-07-what-changed-since-i-last-looked-between-pushes) | Done | - | `GET /v1/snapshots/{snapshotId}/since-last-look` bounded file/finding delta plus Review Desk panel, OpenAPI/TS types, tests and browser QA assertions |
| 59 | [R41-08](COMPLETION.md#r41-08-split-remaining-large-files-where-touched) | Done | - | [types.go](../internal/api/types.go) split into 4 files (163/684/507/465) and [handlers.go](../internal/api/handlers.go) into 5 (82/247/302/468/383), contracts unchanged, route table test green |
| 60 | [R41-09](COMPLETION.md#r41-09-external-dependencies-and-zero-egress-proof) | Done | - | Operations external dependencies table lists required/optional, data, failure and replacement for every dependency; air-gap test covers demo and no-Postgres local API/UI/sovereignty with zero egress |
| 61 | [R41-10](COMPLETION.md#r41-10-optional-supporting-decision-model-openrouter-jev--decisions-compatible-advisory-only) | Done | - | Optional advisory supporting decision model (`internal/jev` OpenRouter Jev `typesafe/jev-1.14` or custom Decisions-compatible endpoint) with strict ZDR/allowlist/host isolation/bounds/redaction, exact provider `usage.cost` USD, migration 0030 `findings.support`/`runs.support_summary`, API/OpenAPI/TS, Setup and Review Desk advisory UI, doctor/setup/completions/env/Compose wiring, offline tests and browser QA; never suppresses findings, changes severity, or changes verdicts; zero egress when unset |
| 62 | [R41-11](COMPLETION.md#r41-11-free-only-provider-routing-tree) | Done | - | Free-only OpenRouter provider routing tree (`providerRoutes`, `providerFreeOnly`) with credential-origin inheritance, zero `max_price` without overriding account data policy, Setup tree editor/API/TS, CLI/worker/doctor/env wiring and replay-safe publish-opt-in preservation |
| 63 | [R41-12](COMPLETION.md#r41-12-automatic-fix-pull-requests) | Done | R41-11 | Automatic fix pull requests (`autoFixPr`, default on when publishing is enabled): deterministic suggestions applied on a `diffotter/fix-pr*` branch, idempotent PR against the original branch, publish-gate/permission checks, original PR and optional sign-in-required dashboard link, never merged or approved |
| 64 | [R41-13](COMPLETION.md#r41-13-post-rollout-hardening-auto-fix-durability-suggestions-and-route-resilience) | Done | R41-12 | Atomic multi-suggestion fix application with honest conflict reporting, durable `fix_pr` publish intents (migration 0031), auto-fix independent of auto-publish mode and never failing the review, hardened diff parser/GitHub fix-PR races, 44 analyzers and 14 deterministic suggestions, free-route cooldown and per-route timeout, sign-in-required dashboard link guard; no public share pages |
| 65 | [R41-14](#r41-14-github-review-presentation) | Done | - | GitHub PR presentation: conclusion-first concise review body and inline comments, one risk explanation, prominent partial/incomplete/skipped coverage, responsibility-grouped change map with native details drilldown, actionable evidence/links/commands, approved light/dark hero artwork via operator-controlled public static URL, goldens, synthetic gallery and preview integration contract |

### R41-14 GitHub review presentation

Owned slice: `internal/publish` review body and inline formatting, goldens/tests, appearance-only output configuration, approved static artwork under `assets/review/`, local gallery and documentation. Worker, engine, GitHub fetch, and shared web preview UI are untouched. Stacked on `feat/diffotter-post-rollout`.

- [x] Start with a human conclusion and reviewed short SHA; distinguish no actionable findings from approval and accepted/resolved findings from open ones; stale/incomplete runs never read clean or assessed, and produce no inline comments.
- [x] One risk explanation from stored merge-risk reasons or deterministic summary signals, never two competing risk lines; incomplete reads "not assessed".
- [x] Prominent unavailable/partial/skipped coverage and test-gap callouts; clean full coverage stays compact; never green on partial data.
- [x] Compact change map grouped by responsibility with factual per-layer counts, test/migration/sensitive/binary signals, and filenames; bounded native GFM tables plus accessible `details` drilldown for full scope, skipped files, checks, and further findings; no repeated subsystem/file totals or invented dependency arrows.
- [x] Findings sort worst-first and inline comments follow the same order; shared Findings intro states the `/diffotter explain <id>` flow and advisory boundary once; each finding keeps its ID, stored evidence, safe source links pinned to exact reviewed head/base commit and line (GitHub only, valid commit/path), concise finding-specific next action, stored deterministic suggestions in safe collapsed code blocks; larger sets drill into native details as compact rows with IDs/anchors/counts; no invented fixes, approvals, test results or model claims.
- [x] Escape untrusted Markdown/HTML/links/mentions/table delimiters/comments; deterministic bounds (60000 body bytes, 50 inline comments, 4000 inline body bytes), balanced markup under truncation, exact final reconciliation marker, safe sign-in-required dashboard link, custom template/toggle parity and byte-identical preview/live output.
- [x] Ship original hero vector sources and optimized 720x160 light/dark PNGs using the approved mark and amber diff motif, usable at 360px; opt-in `output.appearance.heroImageBaseUrl` accepts only a bounded operator-controlled public static URL (fixed filenames, no per-PR data, tokens, query, tracking, external badges, or default egress); invalid/unsafe values fail closed to intentional text-first GFM.
- [x] Regression tests and goldens for clean, actionable, partial, large, hostile formatting, suppression/decided findings, stale/incomplete, truncation balance, mobile readability, image on/off, dashboard safety and preview parity; local rendered light/dark synthetic gallery with all four examples and images on/off; documentation for self-hosting the assets and preview UI integration contract.

- [x] Restyle follow-up (2026-12-26): findings before the change map, one state-colored native alert, linked finding headings, text bars for risk, coverage and size with open findings by severity in the change table, a collapsed JSON agent view (`output.appearance.agentView`), optional brand charts for risk, coverage, change size and severity plus a scorecard of round number charts from static pieces (`output.appearance.charts`), code excerpts for the three worst errors, exact-match one-click suggestion blocks, clean/attention/incomplete hero scenes in a theme-aware `<picture>`, and a single GitHub-like preview page. These replace the per-finding evidence/next-action lines and the two theme-fragment images described above.

Exit criteria: focused publish/policy/API/CLI parity tests pass without skips where runnable, `just check` passes, gallery screenshots inspected at 1440 and 390 light/dark, docs freshness clean. Verification evidence is recorded in the handoff. The Review Desk preview in PR #12 (`4c8c6df`) now renders the hero/chart pictures, inline chart marks/scorecard/current images and bundled local assets; only merged-branch QA and live GitHub remain.

### External gates

An agent cannot close these alone. The operator actions are the shortest path to unblocking them.

| ID | Operator action | Also needs |
| --- | --- | --- |
| [R10-04x](COMPLETION.md#r10-04-release-channel-correctness) | Approve future signed patch releases as needed; the signed `v2.0.0` stable release is published and is GitHub's latest release (verified 2026-12-25) | R10-04 |
| [R02-06](COMPLETION.md#r02-06-live-read-only-sandbox) | Create the App on the sandbox repository, provide HTTPS ingress and place secrets in managed files | R02-04c, R02-04d |
| [R04-01b](COMPLETION.md#r04-01-team-usability-and-accessibility) | Arrange an independent accessibility reviewer and 5-8 reviewers | R05-06, R02-06, R04-01a |
| [R10-01](COMPLETION.md#r10-01-two-week-shadow-soak) | Name one team and a 14-day window | R10-04x, R02-06, R05-06 |
| [R04-02b](COMPLETION.md#r04-02b-approved-publishing-and-rollback) | Give explicit write approval for one repository | R04-02a, R04-01b, R10-01, [quality gates](EVALUATION.md#measurements-and-proposed-gates) |
| [R03-01/R03-02](COMPLETION.md#r03-01r03-02-optional-provider-and-paired-baseline-evaluation) | Lift the exclusion on local AI/model evaluation, or approve another benchmark | - |
| Forge live checks | Provide a free test account per forge before calling it supported | R11-02 to R11-05 |

Required checks and rollout to more repositories are separate decisions. To close a milestone, record every in-scope gate as passed with evidence, or as deferred with its limit on the release claim.

## Milestones and promotion gates

| Release | State | Deliverables and gate |
| --- | --- | --- |
| **0.1 Local foundation** | Implemented in source | Stable staged, working-tree and merge-base capture, diff export, review schema v1, deterministic checks and CLI diagnostics. Fresh checkout builds. Machine output distinguishes invalid input, clean review and incomplete capture. Fixture provenance and distribution evidence remain release tasks |
| **0.2 GitHub shadow** | Shipped; live sandbox open | Durable ingress, current-commit capture and a read-only inbox are in source. Fresh selected-repo install, revocation, redelivery and scope evidence are still required. Publishing stays disabled by default until explicit operator opt-in |
| **0.3 Review engine alpha** | Shipped core; live comparison deferred | Offline engine, policy/budget, ledger, comparison and optional adapters ship. No live model quality claim without exact-input pairing and adjudication |
| **0.4 Author and reviewer beta** | Shipped core; promotion open | Keyboard triage, diff navigation, dispositions, preview and gated publisher ship. Unique live effects, team usability, measured review quality and rollback still need evidence |
| **0.5 Team workflows** | Shipped tools; isolation open | Policy, learned rules, digests, revision history, exports and retention ship. Shared-token sign-in is not per-user authorization |
| **1.0 Stable GitHub release** | Published; field validation open | `v1.0.0` archives and image exist. Readiness, metrics, logging, security headers and recovery tooling ship. Stable release channel correctness, independent accessibility audit and two-week shadow soak are still open |
| **2.0.0 Platform and parity release** | Published; live field gates open | Signed `v2.0.0` tag, five platform archives, checksums, CycloneDX SBOM, provenance, multi-arch GHCR `v2.0.0`/`latest`, and all R11/R20/R30 source slices on fixtures, disposable Postgres and loopback; external live forge, accessibility cohort, shadow soak and live publishing gates remain External |
| **1.x Broader adoption** | Source complete on fixtures; live forge gates open | R11-01 forge boundary, R11-02 GitHub Enterprise Server, R11-03 GitLab, R11-04 Forgejo, R11-05 Bitbucket Cloud shadow adapters, R11-06 local-mode editor links, R11-07 usage and cost export, R11-08 bounded cross-repository context, R11-09 supervised handoff bundles and R11-10 community adapter guide with a compiled example are done on fixtures. Each forge needs a live run before it is called supported |
| **2.x Scale, security, and insight** | Source complete on fixtures; live scale gates open | R20-01 single sign-on, R20-02 SCIM provisioning, R20-03 append-only audit log, R20-04 residency and air gap (egress inventory, `doctor --offline`, air-gap CI guard test, checksum-verified offline installer, per-workspace retention, residency statement), R20-05 scale and Kubernetes (measured 1/2/4-worker benchmark over 1,000 synthetic deliveries, plain YAML manifests under `deploy/k8s/`, kind-cluster install/upgrade/rollback test) and R20-06 change impact and release intelligence (`diffotter impact`, `diffotter release-notes`) are done on loopback, disposable Postgres and local kind evidence. Operator-validated size, incident and upgrade evidence is still required for scale claims |
| **3.x CodeRabbit parity** | Source complete on fixtures; release gates open | R30-01 committable fix suggestions (opt-in deterministic line-anchored diff hunks for debug-leftover, TLS bypass and Python bare except, migration 0020, all outputs and Review Desk copy) and R30-02 published PR summary and walkthrough (shared deterministic review body renderer for preview and publish, byte-identical preview, bounded escaped output, one marker, incomplete never clean) are done. R30-03 PR comment commands (`/diffotter explain|why|summarize` plus `review|rerun`, bounded parser/fuzz tests, gated idempotent replies, migration 0021) is done. R30-04 external SARIF ingestion (`--sarif-in`, bounded parser/merger, explicit unanchored reporting, migration 0022, no tool execution) is done. R30-05 review profiles (Quiet/Chill/Assertive with failOn/minSeverity thresholds and sources) is done. R30-06 digest analytics trends (bounded range filter, daily aggregates, accessible chart/table, no person ranking) is done. R30-07 docstring generation (opt-in Go AST templates, unified insertion hunks, migration 0023, human-applied only) is done. R30-08 Azure DevOps shadow adapter (Basic/HMAC webhook verification, REST API v7.1 reads, exact base/head, deterministic diffs, publishing disabled) is done. R30-09 review output customization (opt-in section toggles, tone/language guidance, validated templates, path globs, hierarchy merge, exact custom preview) is done. R30-10 auto-customization/effective config (bounded read-only inspection, `config suggest|explain`, local-only suggestion/apply API/tab) is done. R30-11 merge risk and pre-merge checks (Level 1-5 risk, 8 configurable check kinds, migration 0024, rerun/ignore audit, incomplete never low/clean) is done. R30-12 change stack/impact (ordered layers, bounded impact, not_analysed honesty, Change stack navigator and Explain Change) is done. R30-13 security posture dashboard (severity/coverage/top rules-files/aging/SBOM, accessible chart/table, empty state, no person ranking) is done. R30-14 local verification scenarios (`verify suggest|run`, strict allowlisted direct argv, bounded evidence, redaction, stale-head refusal) is done. R30-15 finishing-touch recipes (opt-in patches/prompts in migration 0025, exports/handoff/custom body/Review Desk copy-download, no apply path) is done. R30-16 grounded Q&A (`POST /v1/runs/{runId}/ask`, deterministic stored-evidence answers, citations, stale-head no-leak refusal, Ask drawer) is done. R30-17 Parcelot/signed outbound webhook bridge (bounded SARIF/dependency import, migration 0026 outbox with HMAC/backoff/dead-letter, opt-in and silent when unset) is done. R30-18 settings studio (effective sources, scoped overrides in migration 0027, retention, redacted tools, exact preview, audit) is done. R30-19 triage queue (deterministic risk-ranked read-only queue with why-rank reasons, filters, saved views in migration 0028, no per-person ranking) is done. R30-20 local MCP server (stdio read-only bounded tools, exact-SHA guards, redacted errors, optional write-proposal tool off by default) is done. R30-21 quality corpus/calibration (synthetic corpus, deterministic 12-gate report, token cost unknown, no live quality claim) is done. All slices are fixture/disposable-Postgres/loopback verified; released in v2.0.0; external live gates remain. Keep local/free and human-controlled; live vendor accounts, paid services, auto-merge, automatic approvals and a generic agent runtime remain out of scope/external |
| **4.x Sovereignty, Deep Craft & Scale** | Done on local fixtures, disposable Postgres and browser QA; external gates unchanged | R40-01 atomic Postgres claim CTE and partial `0029` indexes (1,000-delivery benchmark 1/2/4 workers `1,169.76`/`2,175.60`/`2,798.89 del/s`, `tupFetchedDelta` ~`18K` vs ~`1.02M` baseline, 0 deadlocks, hot-path EXPLAIN plans in docs/bench), R40-02 `mcp serve --local` + corrupt-state quarantine + redacted persistence errors + marker-delimited `diffotter hook` manager, R40-03 43 offline analyzers + 11 `git apply --check` fix-suggestion rules + 32-case quality corpus (`quality report --gate` 12/12), R40-04 stdlib SSE stream + Postgres LISTEN/NOTIFY bridge + opt-in local auto-refresh, R40-05 monolith decomposition of all six named Go/React monoliths into cohesive modules (named React monoliths `539`/`748` lines, Go originals split into siblings of `73`-`749` lines, all under `800`), R40-06 clustered `RiverBank` mobile marks + hunk/file shortcuts + clean-tree Staged/Base switcher + Workbench policy-diff comparison + confirmed/audited Review Desk batch triage, R40-07 expanded [qa_browser.sh](../web/scripts/qa_browser.sh) (105 `AXE_OK`) and [qa_local_mode.sh](../web/scripts/qa_local_mode.sh) (12 `AXE_OK`) coverage across 1440/390/320 light/dark with live state persistence restart and auto-refresh checks, R40-08 full verification matrix on final uncommitted tree and `desloppify` objective score `83.2/100` (self-review completed; Mistral Vibe cross-model delegate unavailable after retry due provider auth error, recorded in handoff). R41-10 optional supporting decision model (advisory-only OpenRouter Jev `typesafe/jev-1.14` or Decisions-compatible client with strict ZDR/allowlist/redaction/bounds, exact USD cost, migration 0030, API/OpenAPI/TS, Setup/Review Desk UI and browser QA) shipped after R41-01..R41-09. R41-11 free-only provider routing tree and R41-12 automatic fix pull requests shipped with R41-13 post-rollout hardening (atomic multi-suggestion apply, durable fix_pr publish intents in migration 0031, independent auto-fix gating, hardened diff/forge race handling, 44 analyzers/14 suggestions, route health cooldown/timeout, sign-in-required dashboard links only when configured). Zero paid services, zero default egress, publishing stays off, external live gates unchanged |

## 0.2 execution queue

These are the shipped slices; continue with the [remaining execution order](#remaining-execution-order), not a new implementation of these IDs.

| ID | Shipped capability | Evidence / open follow-up |
| --- | --- | --- |
| R02-01 | OpenAPI read endpoints, workspace filtering and typed browser client | [Project map](PROJECT_MAP.md#source-and-test-ownership); filtering is not membership authorization |
| R02-02 | Signed ingress, duplicate receipt handling and Postgres persistence | [Synthetic shadow replay](OPERATIONS.md#run-a-shadow-smoke-without-github-or-a-model) and disposable DB suites |
| R02-03 | Installation auth, repository selection and revocation reconciliation | Loopback and DB evidence; approved live installation still open under R02-06 |
| R02-04a | Exact base/head fetch, GitHub patch normalization and mid-fetch freshness recheck | Loopback and DB fixtures; live provider response shapes still need R02-06 |
| R02-04b | Batch claims, retry/dead states, cancellation and atomic run completion | Store/worker fixtures. Claim ownership, crash retries and backoff fixed in R02-04c; outage and early-event outcomes fixed in R02-04d |
| R02-05 | Embedded Review Inbox and historical/incomplete states | Browser smoke; per-user access and cohort acceptance are separate |
| R02-06 | Versioned ledger, redacted export and pairing harness | [Evaluation](EVALUATION.md#pilot-harness-workflow); live read-only sandbox gate open |
| R02-07 | Embedded migrator and continuous worker | Fresh/upgrade DB tests through migration 0015 and worker lifecycle tests |

## Work after shadow

| ID | Shipped capability | Evidence / open follow-up |
| --- | --- | --- |
| R03-01 | Policy source and revision, budgets and explicit usage/cost | Deterministic and loopback provider tests; real provider deferred |
| R03-02 | Ledger comparison and optional local-command translation | Fixture tests; real comparison deferred |
| R04-01 | Review Desk, file ribbon, triage/audit, notes, exports, local recapture and Workbench | Browser fixtures, axe-core serious/critical scan matrix, keyboard walk and 200% zoom/reduced-motion checks; independent accessibility audit and team evaluation remain R04-01b |
| R04-02 | Exact-head dry-run previews and default-disabled check/review adapter | Loopback tests. Durable claims, paginated marker reconciliation and unknown-outcome recovery added in R04-02a; live promotion is R04-02b |
| R04-03 | Agent remediation output and per-file continuity | Engine and API contract tests; no automatic fix execution |
| R04-04 | Provider fallback, worker publish opt-in, multi-arch images and display preferences | Shipped in v0.8.0; wider rollout is not authorized by implementation |
| R05-01 | Policy hierarchy, learned rules, digest, Pilot Compare, issue context and scoped data export/removal | Local and fixture verification; team access is R05-06 |
| R05-02 | Authorized PR rerun commands, redacted delivery status and App manifest | Lifecycle fixtures and browser smoke; live install is R02-06 |
| R05-03 | Retention pruning, shared operator sign-in and protected downloads | Loopback API/UI and DB tests; not a team identity system |
| R05-04 | Setup CLI and guided Setup UI | Source tests and historical operator setup evidence; fresh sandbox open |
| R05-05 | Config precedence, shell completions, PR review CLI and web/SQL improvements | Released in v0.9.0; current paths in [Project map](PROJECT_MAP.md) |
| R05-06 | Opt-in team mode, route capability policy, named principals/memberships, verified actors and interface | DB/API/CLI/browser fixture evidence; live operator setup and independent team evaluation remain external |
| R10-01 | Compose deployment, CI and operator runbooks | Artifacts ship; two-week team soak remains open |
| R10-02 | Dependency SBOM and backup/restore drill | Release SBOM and disposable Postgres count parity; production backups require their own restore proof |
| R10-03 | Readiness, metrics, HTTP hardening, large-PR smoke and stable release artifacts | v1.0.0 shipped; independent accessibility audit and stable release-channel fix remain |

## Deferred scope

- A terminal UI, editor extensions beyond the R11-06 links, and multilingual output are outside the queue until requested.
- Reuse structured finding and snapshot exports for supervised fix handoff. Keep patch preview and human approval ahead of any coding-agent execution.
- Introduce retrieval indexes and language-aware context only when evaluation shows a concrete gap. Cross-repository context is limited to R11-08.
- Keep automatic merging, a generic agent runtime and individual developer performance rankings outside the current product scope.

## Pilot migration and release records

- Keep publishing disabled during shadow. Review matching commit pairs in a low-risk repository first. Expand to active and high-churn repositories after initial lifecycle and scope checks pass.
- Record each gate with checkout/build SHA, fixture provenance, schema/migration versions, the exact commands and observed results, explicit skipped or blocked checks, and recovery steps. For live work include authorized scope and rollback evidence.
- Later, preview any migration of exclusions, thresholds and rules individually. Preserve history and move learnings only with user approval and provenance. Switch one repo at a time after the publishing gate.
- For rollback after publication ships, disable DiffOtter publishing and required checks in the documented order, restore the previous publisher per repo, and retain authorized audit and run records.
- Prioritize a reproducible demo and quickstarts for public beta. Stable releases add ongoing compatibility, recovery and security guidance. Keep every feature, deployment artifact, and integration permanently free and open source under Apache-2.0 (self-hosted and local-first, zero paid tiers or mandatory cloud APIs).

[Contribution and release workflow](../CONTRIBUTING.md) · [Evaluation gates](EVALUATION.md)
