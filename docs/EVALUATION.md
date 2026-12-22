# Evaluation and launch gates

## Baselines

Compare against the current Mira configuration first, then three classes of challenger: CodeRabbit for GitHub workflow, Greptile for workspace and context, and Macroscope for correctness. Include Kodus for terminal usability, Qodo for rules and agent handoff, GitHub Copilot for friction, and Reviewable for revision progress. Run only free, local, or self-hosted open-source experiments (never paid APIs or commercial hosted services); compare only against publicly documented behavior or authorized local tools.

The local CLI can run an offline evaluation manifest of pinned local Git cases (`diffotter eval --manifest <path>`): each case captures a real snapshot, runs deterministic review, and reports matched, missed, unexpected, and errored outcomes explicitly. The manifest schema is in the [CLI specification](CLI.md#offline-evaluation). Baseline/challenger comparison on the same manifest, provider-inclusive evaluation, and human adjudication of high-severity disagreements remain roadmap work.

Build a test manifest with repo and exact base/head IDs, language, diff size, review category, change intent, licensed fixture reference, task, expected evidence and issue adjudication. Every seeded defect or expected finding has a human explanation tied to the snapshot. Include clean PRs, changes with only nits, ambiguous changes, changes with intentionally missing context, provider rate limiting, stale runs and partial patches.

| Suite | Method |
| --- | --- |
| Public reproducibility | Use a reviewed subset of public fixtures and documented data licenses. Include SWE-PRBench and risk-stratified projects, record known sampling and historical-PR leakage constraints. [SWE-PRBench](https://arxiv.org/abs/2603.26130), [Code Review Bench methodology](https://github.com/withmartian/code-review-benchmark/blob/main/methodology/full.md) |
| Private dogfood | Minimum 50 matched PRs across at least 3 repositories and several change types. Record allowed tools and models, never send internal source to a vendor without approval. Use pinned snapshots and config. Start in shadow mode |
| Clean changes | Include changes with no actionable issue to detect spam and false confidence. Confirm a clean result includes coverage and completeness |
| Operational fixtures | Replay valid and invalid deliveries, duplicate events, partial fetches, cancels, permission changes, outages and rate limits. Inspect local test fixtures for proof of recovery and race handling |
| Usability cohort | 5-8 reviewers initially. Counterbalance tool order, use equivalent tasks, time setup separately, and collect observed misreads and tablet/mobile failures. Expand before using result as public comparative copy |

Two human reviewers independently label actionable findings and missed known issues. Use a third to break ties. Hide vendor names and duplicated issue wording where possible. Deduplicate issue reports by cause and evidence before scoring. Report recall, precision and an explicit unmatched bucket. A second pass on a random sample captures output variance. Keep total counts and uncertainty intervals next to aggregate numbers. Use summaries and deployment metadata in the public report. Share private examples only after access and anonymization are approved.

## Pilot harness workflow

1. **Run the local baseline.** Use `diffotter eval --manifest <path> --format json` with synthetic or licensed cases. Pin the checkout and expected base/head separately and retain the result for each case. The in-repo starting fixtures are the manifest scenarios in [eval tests](../internal/cli/eval_test.go) and [result contracts](../internal/review/testdata).
2. **Replay shadow fixture events.** Use the [synthetic smoke](OPERATIONS.md#run-a-shadow-smoke-without-github-or-a-model) and [DB integration tests](../internal/cli/postgres_test.go) for ingress, duplicate delivery, cancellation and findings. Extend the harness with captured safe response shapes, empty and missing patches, pagination/caps, revoked access, reordered events and partial writes. Keep DB, App and model dependencies explicit per case.
3. **Pair independent engine runs.** Capture DiffOtter and Mira with the same repository, base, head, patch digest or documented input difference, and authorized model setup. Record incomplete/failed runs in the dataset rather than filtering them away. Baseline labels and adjudication notes are keyed to the case and evidence, so changing either engine preserves them.
4. **Record and adjudicate.** Keep one ledger row per case and engine run with the evidence fields below. Score unique actionable findings and matched misses, then independently label high-severity disagreements. Report what cannot be compared.
5. **Promote using live evidence.** With approved sandbox access, repeat fresh install, redelivery, head transitions and first inbox review. Verify Mira was the publisher throughout. Keep source scope and local/self-hosted model setup explicit (never paid runs). A green local fixture validates that fixture and leaves the live gate open.

| Evidence | Record |
| --- | --- |
| Case identity | Stable case ID, license/source, repo or sanitized alias, immutable base/head, patch digest, fixture or capture version |
| Engine and input | Build SHA, model/adapter version, policy revision, scope, result state, verdict, coverage, skipped reasons and evidence references |
| Operations | Event/delivery/run correlation, attempts, timestamps, failures, versioned schema and exact replay commands |
| Cost and latency | Queue and execution time, provider or local compute basis, token counts where available, attributable cost or explicit unknown |
| Decision | Matched finding, missed issue, unexpected finding, adjudicated severity, reviewer rationale and disagreement resolution |

Pilot export and paired-provider result collection are R02-06 deliverables (the ledger/export/pair CLI is implemented in source and tested; live paired collection remains). Until live collection exists, keep an operator-owned ledger with these fields and use shared fixture IDs. Export only approved metadata and source. Keep App/DB/model credentials, auth headers and private prompts outside the export. [Roadmap](ROADMAP.md#02-execution-queue)

## Measurements and proposed gates

Targets are hypotheses. Code quality comparisons require matched scope and cost comparisons require a named workload and cost basis. Log model/config/version, provider use, wall-clock time, ground truth source and evaluated scope for each run.

| Measure | Definition | Pilot promotion gate |
| --- | --- | --- |
| Actionable precision | Valid and relevant unique findings / triaged unique findings | At least 80% for published warning-or-higher items on the private cohort and improved over or equivalent to Mira with uncertainty reported |
| High-severity recall | Found anchor-supported high-severity known issues / labeled high-severity issues | At least 90% of the incumbent's measured recall and at least 70% absolute, with sample sufficiency disclosed. Review every comparative miss |
| Noise | Duplicate or low-value comments per PR and rate of clean PRs with a warning | Fewer low-value comments than baseline and no duplicate publication in retry fixtures |
| Evidence integrity | Valid evidence path and old/new range on the correct snapshot | 100% of externally published inline items in test and pilot sample. Unsupported anchors are shown separately |
| Correctness of state | Explicit partial, failure, stale and skipped outcomes | 100% of known failure fixtures, no false success checks. Report observed publish races and reconciliation time |
| First useful action | Time from PR open to opening the correct evidence and choosing a disposition | Target 25% lower median versus incumbent UI, with equal or higher task accuracy |
| Setup | Time and success installing App and opening a first real review on a test repo | Under 10 minutes for at least 4 of 5 users with dependencies ready, and no operator intervention |
| Latency | Time from accepted GitHub event to first usable result, including queue | p50 under 45s and p95 under 180s on an agreed small and medium PR workload, excluding labeled provider incidents only in a separately reported measure |
| Cost | Local compute and token usage per PR on self-hosted/open-weight setups (`0` paid API spend) | Zero paid API spend; resource and token budgets explained on every test run |
| Accessibility | Keyboard flows, screen-reader comprehension, contrast, zoom and 320/390 px reflow | Independent WCAG AA audit for public stable release. No hidden or inaccessible primary review action |
| Adoption | Repeated usage among invited users and preference after doing the same tasks | At least one real team independently uses it for two weeks and can roll back. Five reports of favorite and missing daily workflows |

Publication progresses from private shadow to opt-in one-repo posts and then wider rollout. Gates fail closed for publication where results are partial or access is stale. Missed measurements remain explicitly pending. An open-source launch can publish honest results even when a baseline performs better. Use the resulting gaps to reorder the roadmap.
