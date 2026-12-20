# Evaluation and launch gates

## Baselines

Compare against the current Mira configuration first, then three classes of challenger: CodeRabbit for GitHub workflow, Greptile for workspace and context, and Macroscope for correctness. Include Kodus for terminal usability, Qodo for rules and agent handoff, GitHub Copilot for friction, and Reviewable for revision progress. Keep paid experiments within authorized accounts and review terms applicable to each benchmark.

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
| Cost | Provider and attributable infra per PR, plus cost per confirmed finding | Budget enforcement and explained estimates on every test run. Aim for cost per confirmed finding at or below Mira on matched BYOK setup |
| Accessibility | Keyboard flows, screen-reader comprehension, contrast, zoom and 320/390 px reflow | Independent WCAG AA audit for public stable release. No hidden or inaccessible primary review action |
| Adoption | Repeated usage among invited users and preference after doing the same tasks | At least one real team independently uses it for two weeks and can roll back. Five reports of favorite and missing daily workflows |

Publication progresses from private shadow to opt-in one-repo posts and then wider rollout. Gates fail closed for publication where results are partial or access is stale. Missed measurements remain explicitly pending. An open-source launch can publish honest results even when a baseline performs better. Use the resulting gaps to reorder the roadmap.
