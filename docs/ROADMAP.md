# Roadmap

The release order is local snapshot and review contracts, safe GitHub ingestion, calibrated review publication, team workflow, then broader forge and enterprise coverage. Ranges are focused engineering weeks from the previous gate, excluding external approvals and pilot recruitment. Re-estimate after the first private pilot.

| Release | Estimate | Outcomes | Exit gate |
| --- | --- | --- | --- |
| **0.1 Local foundation** | 1-2 weeks | Release checks, Go snapshot model, patch capture CLI, fixture corpus, versioned review result | Repeatable runs for staged, unstaged and branch changes. Invalid input and incomplete state are distinguishable. Public result and fixture provenance validated |
| **0.2 GitHub shadow** | 2-3 weeks | Go service, Postgres migrations, GitHub App onboarding, selected repos, webhook ingestion, snapshot and run states, signed-in review inbox, read-only shadow mode | Fresh installation on a sandbox repo. Each delivery retries safely. Stale snapshots are superseded. Incomplete runs are distinguishable in the review surface. Mira remains the only publisher |
| **0.3 Review engine alpha** | 3-5 weeks | Deterministic analyses, supported BYOK provider, optional Mira adapter spike, structured evidence, per-run budgets, policy, explainable suppressions, headless CLI and JSON | Offline eval can run from a pinned manifest. Compare baseline and challenger on matched inputs. Human adjudicates high-severity disagreements. Partial failures are explicit |
| **0.4 Author and reviewer beta** | 3-5 weeks | Deliberate publishing, GitHub check and review comments, re-reviews, dispositions, grouped tours, side-by-side diff, keyboard triage, CLI-to-desk links and structured handoff | No duplicate posts in retry and force-push fixtures. Stale preflights stop writes and raced writes are reconciled on the original SHA. 50 paired shadow reviews and first usability cohort. A pilot repo passes rollback drill |
| **0.5 Team workflows** | 4-6 weeks | Org/repo/path policy, approved learnings, ticket metadata with access controls, Markdown/JSON/SARIF, Slack digests with opt-in, reviewed-revision history, context with rationale | Team can explain inherited settings, remove a repository and restore a deployment. Authorization, roll-up and deletion tests pass. Public feedback cycle established |
| **1.0 Stable GitHub release** | 3-5 weeks | Signed release artifacts, supported Compose install, least-privilege app setup, backup/restore, upgrade docs and retention controls, API versioning, accessibility pass | Independent install and restore, two weeks of healthy pilot use, promoted quality thresholds and documented rollback, no open release-blocking bugs |
| **1.x Broader adoption** | After 1.0 and demand confirmation | GitLab first, Forgejo and Bitbucket next as demanded, GHES, org-approved cross-repo context, community adapters, IDE integration, cost exports, delegation to existing coding agents | Per-forge compatibility matrix and durable snapshot semantics. Integrations comply with scoped access and retention |
| **2.x Enterprise and insight** | Driven by validated adoption | SSO and login policy, SCIM, audited roles, data residency/air gap packages, optional Kubernetes, queue scale, security posture and change-impact reports, richer release digests | Compliance evidence, workload sizing, incident response, upgrade/rollback drills and permission audits supported by real operators |

## Capability sequence by surface

| Capability | First usable | Depth after evidence |
| --- | --- | --- |
| Local terminal | `diff`, `review` (deterministic plus explicit provider with budgets), `version`, SARIF output, `config validate`, `doctor`, `eval`, explainable suppressions, snapshot fixtures | `status`, optional TUI |
| GitHub | Selected repos and read-only ingestion | Native batched review, checks, replies/re-run, draft controls, current-head deep links, permission-scoped comments, GHES |
| Review intelligence | Deterministic and structured findings with a single BYOK provider | Evidence-backed scope selection, language-aware context, budget-level routing, opt-in learned rules, ACL-aware cross-repo relationships |
| Human review tools | Clear snapshot scope, diff navigation, notes and file progress | Comparisons since last pass, progressive disclosure, finding queue, ready-to-publish drafts, stable permalink, accessible mobile triage |
| Automation | CI JSON and safe exit codes | Advisory gate to start, configured fail-on-severity and transparent required checks after stability |
| Fix handoff | Export note and evidence | User-approved patch preview, immutable targets, supervised handoff to existing agents, worktree isolation as needed |
| Project context | Repository metadata and Git revision | Issue links, selected docs, read-only issue tracker context, opted-in org imports, change impact |
| Operations and insight | Run status, delivery log, failure reasons | Cost budgets, latency and incident diagnosis, repo-level review metrics, release summaries, opt-in Slack and GitHub notifications |
| Open source and ecosystem | Public docs, Apache-2.0 license and reproducible local CLI | Public specs, distributions, backup and migration guides, signed releases, contribution support, optional managed deployment |
| Accessibility and performance | Keyboard, responsive and time-to-evidence requirements | Screen-reader validation, visual regression, large patch strategies, latency/cost SLOs, multilingual review output |

Local review alpha capabilities now exist in the CLI: deterministic checks, explicit OpenAI-compatible provider, per-run provider budgets, schema v1 outputs, evidence validation, CI thresholds, SARIF output, policy with explainable suppressions, `config validate`, `doctor`, and an offline `eval` runner for pinned local manifests. The 0.3 exit gate still requires paired baseline/challenger captures, human adjudication of high-severity disagreements, and the optional Mira adapter spike.

GitHub shadow work has started with the stdlib webhook verification, ingress handler, durable file-backed delivery store, `diffotter webhook serve` command, and normalized pull request and installation event parsers (`internal/github`, `internal/cli`): HMAC-SHA256 signature checks, bounded JSON-object delivery reads, idempotent recording before acknowledgement with explicit accepted, duplicate, rejected, and unrecorded responses, atomic per-delivery files that deduplicate across restarts and list deterministically with explicit corrupt-entry errors, loopback-by-default listener, graceful shutdown, and validated event fields with auto-review and cancel-work lifecycle predicates. GitHub App onboarding, worker consumption, and the review inbox remain roadmap work.

## First implementation

| Order | Work item | Deliverable and finish condition |
| --- | --- | --- |
| 1 | Repository foundation | Go CLI entry point, reproducible tests, and dependency policy in the public repository. Confirm build from a new checkout |
| 2 | Snapshot contract | Capture stable representations of staged, unstaged, and committed changes. Tests pin base/head, lines, available file scope, and what happens if a file changes during capture |
| 3 | Result contract | Define coverage, skipped content, finding evidence, statuses, and machine output. Lay out how an adapter can translate Mira output and where evidence loss is reported |
| 4 | CLI patch capture | Deliver `diff` and `version` locally. Test output redirection, standard fixtures, path filters, base validation, binary changes, and no mutations to the checkout |
| 5 | Baseline | Create a licensed fixture manifest and capture paired Mira results for the same commit pairs. Record the incumbent configuration and uncertainty to support subsequent comparison |

The [CLI specification](CLI.md) and [architecture](ARCHITECTURE.md) are the contract for this work.

## GitHub shadow implementation

1. **R02-01 Snapshot API.** Expose the 0.1 snapshot and finding anchors through the API. Extend the contract with run state and delivery metadata. The same path, line and snapshot resolve to the same evidence in both CLI and API fixtures.
2. **R02-02 Postgres and ingress.** Add workspace, repository, delivery, snapshot and run migrations. Verify the signed webhook at ingress, acknowledge after persistence, enqueue via the same transaction. Replay fixtures verify no success acknowledgement after a failed enqueue.
3. **R02-03 Installation experience.** Build connect, select one repo, and open the first shadow review. Expose installation health, token scope, last successful event and missing permissions. A maintainer completes setup on a scratch repo using the docs.
4. **R02-04 Head-aware worker.** Resolve base and head, store an immutable bounded patch, recheck current state on renew/retry, and mark canceled or superseded jobs visibly. Cover draft, close/reopen, force-push, uninstall, pagination and size caps in tests.
5. **R02-05 Review inbox.** Connect a review surface to the snapshot API once interaction design is available. Preserve the local CLI workflow. Show freshness and incompleteness according to real fixture states. Verify latest and historical results are distinguishable in two viewport sizes.
6. **R02-06 Pilot harness.** Run exported fixtures, keep costs visible, adjudicate noise and compare to the incumbent. Record evidence with each release. Verify no credentials in exports and either engine can be disabled or swapped while preserving notes.

Dependencies flow from snapshot contract to ingress and installation, then worker and inbox. The evaluation harness can progress once the contract stabilizes. Reserve explicit review time for permissions, lifecycle recovery, and a dry run of the setup documentation.

## Pilot and migration

- Keep the existing Mira installation operating while DiffOtter ingests a small approved GitHub repository in shadow mode. Capture read-only comparable runs by commit pair. Choose a low-risk repo, an active repo, and eventually a codebase with heavy churn.
- Test selected repositories in batches. Switch publisher per repository only after a gate. A repo has one default AI publisher, while sibling tools may produce private measurements.
- Export or map configuration explicitly. Support exclusions, severity thresholds, repository rules and models through a preview of recognized fields. Treat old comments as existing history. Carry forward learnings only with user approval and provenance.
- To roll back, disable DiffOtter publishing and optional required checks in the documented order, re-enable the previous publisher per repo, and keep logs and run exports available to diagnose the transition.

## Release governance

Manage public roadmap and issues alongside source. Each milestone has a demo, a verifiable gate and a release note. Use semantic versioning for the stable API and machine-readable output, with documented deprecations. Promote versions after the preceding gate passes. Keep hosted pricing decisions outside the core deployment path. Review the roadmap after each milestone using pilot behavior and maintenance capacity.

Defer a full IDE, generic coding-agent runtime, automatic merging, and individual developer performance rankings until there is evidence of demand. Keep review rules available to self-hosted teams. Pull-request reading, conclusions and safe publishing take priority.

## Go-to-market and maintenance

- **Private alpha.** Invite the maintainer of an existing Mira installation and one or two GitHub-first teams. Prioritize time to first useful review, false positives, and the number of avoidable operator interventions.
- **Public beta.** Publish a reproducible demo repository, quickstarts for the CLI and self-hosted GitHub App, published artifacts, limitations, and measured pilot results. Recruit contributors using narrowly scoped, tested adapter or language issues.
- **Stable release.** Maintain compatibility for documented interfaces, review upstream API changes, refresh the evaluator, and run periodic backup recovery. Publish deployment, upgrade, retention and security contact guidance.
- **Long-term funding.** Keep self-hosting functional and budget-transparent. Consider managed hosting, paid support, and sponsorship after learning what teams will pay to avoid operating themselves. Test hosted costs separately from BYOK review costs.
- **Roadmap review.** Revisit scope after each gate. Use observed demand to decide which forge, IDE or advanced integration comes next. A feature list is evidence of breadth. Comparative claims require measured review quality and user outcomes.

See [Contribution and release plan](../CONTRIBUTING.md) and [Evaluation](EVALUATION.md).
