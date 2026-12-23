# Roadmap

**v1.0.0 ships the local workflow and self-hostable shadow stack.** Release availability, live readiness, and permission to publish reviews are separate. The queue below is authoritative for remaining work. The [handoff](HANDOFF.md) records the baseline and the [completion brief](COMPLETION.md) gives every open item a testable finish line.

## Remaining execution order

Take the first row that is **Ready**, or **Queued** with every dependency Done. **External** rows need the operator, other people or elapsed time: skip them, do not wait. Do not reimplement shipped features.

| Order | ID | State | Depends on | Result |
| --- | --- | --- | --- | --- |
| 1 | [R10-04](COMPLETION.md#r10-04-release-channel-correctness) | Ready | - | Only stable tags publish; `latest` cannot move to a signing or prerelease tag |
| 2 | [R02-04c](COMPLETION.md#r02-04c-worker-claim-ownership) | Ready | - | Fenced claims, bounded crash retries and backoff. Two defects reproduced |
| 3 | [R02-04d](COMPLETION.md#r02-04d-lost-delivery-outcomes) | Queued | R02-04c | Outages and early events retry instead of being recorded as done. Two defects reproduced |
| 4 | [R04-02a](COMPLETION.md#r04-02a-durable-publication) | Queued | R02-04c | One external effect with recovery, proven locally. One defect reproduced |
| 5 | [R05-06a-d](COMPLETION.md#r05-06-team-access-and-actor-identity) | Ready | - | Route policy, named principals, verified audit actors, interface |
| 6 | [R04-01a](COMPLETION.md#r04-01-team-usability-and-accessibility) | Ready | - | No skipped browser check; accessibility scan and keyboard review fixed |
| 7 | [R11-01](COMPLETION.md#r11-01-forge-boundary) | Queued | 1-6 | Forge interface with no behaviour change |
| 8 | [R11-02](COMPLETION.md#r11-02-github-enterprise-server) | Queued | R11-01 | GitHub Enterprise Server |
| 9 | [R11-03](COMPLETION.md#r11-03-gitlab) | Queued | R11-01 | GitLab shadow adapter |
| 10 | [R11-04](COMPLETION.md#r11-04-forgejo) | Queued | R11-03 | Forgejo shadow adapter |
| 11 | [R11-05](COMPLETION.md#r11-05-bitbucket-cloud) | Queued | R11-03 | Bitbucket Cloud shadow adapter |
| 12 | [R11-06](COMPLETION.md#r11-06-editor-links) | Queued | 1-6 | Editor links in local mode |
| 13 | [R11-07](COMPLETION.md#r11-07-cost-export) | Queued | R05-06 | Usage and cost export |
| 14 | [R11-08](COMPLETION.md#r11-08-cross-repository-context) | Queued | R05-06 | Bounded cross-repository context |
| 15 | [R11-09](COMPLETION.md#r11-09-supervised-handoff) | Queued | 1-6 | Verified handoff bundle for coding agents |
| 16 | [R11-10](COMPLETION.md#r11-10-community-adapters) | Queued | R11-03 | Adapter guide with a compiled example |
| 17 | [R20-01](COMPLETION.md#r20-01-single-sign-on) | Queued | R05-06 | OpenID Connect sign-in |
| 18 | [R20-02](COMPLETION.md#r20-02-provisioning) | Queued | R20-01 | SCIM provisioning |
| 19 | [R20-03](COMPLETION.md#r20-03-audit-log) | Queued | R05-06 | Append-only audit events |
| 20 | [R20-04](COMPLETION.md#r20-04-residency-and-air-gap) | Queued | 1-6 | Verified offline operation |
| 21 | [R20-05](COMPLETION.md#r20-05-scale-and-kubernetes) | Queued | R02-04c | Measured scale and Kubernetes manifests |
| 22 | [R20-06](COMPLETION.md#r20-06-change-impact-and-release-intelligence) | Queued | 1-6 | Change impact and release notes |

### External gates

An agent cannot close these alone. The operator actions are the shortest path to unblocking them.

| ID | Operator action | Also needs |
| --- | --- | --- |
| [R10-04x](COMPLETION.md#r10-04-release-channel-correctness) | Approve a signed patch release. Separately decide whether to mark `v1.0.0` as GitHub's latest release now, since `v1.0.0-signed` currently holds it | R10-04 |
| [R02-06](COMPLETION.md#r02-06-live-read-only-sandbox) | Create the App on the sandbox repository, provide HTTPS ingress and place secrets in managed files | R02-04c, R02-04d |
| [R04-01b](COMPLETION.md#r04-01-team-usability-and-accessibility) | Arrange an independent accessibility reviewer and 5-8 reviewers | R05-06, R02-06, R04-01a |
| [R10-01](COMPLETION.md#r10-01-two-week-shadow-soak) | Name one team and a 14-day window | R10-04x, R02-06, R05-06 |
| [R04-02b](COMPLETION.md#r04-02b-approved-publishing-and-rollback) | Give explicit write approval for one repository | R04-02a, R04-01b, R10-01, [quality gates](EVALUATION.md#measurements-and-proposed-gates) |
| [R03-01/R03-02](COMPLETION.md#r03-01r03-02-optional-provider-and-paired-mira-evaluation) | Lift the exclusion on local AI and Mira, or approve another benchmark | - |
| Forge live checks | Provide a free test account per forge before calling it supported | R11-02 to R11-05 |

Required checks and rollout to more repositories are separate decisions. To close a milestone, record every in-scope gate as passed with evidence, or as deferred with its limit on the release claim.

## Milestones and promotion gates

| Release | State | Deliverables and gate |
| --- | --- | --- |
| **0.1 Local foundation** | Implemented in source | Stable staged, working-tree and merge-base capture, diff export, review schema v1, deterministic checks and CLI diagnostics. Fresh checkout builds. Machine output distinguishes invalid input, clean review and incomplete capture. Fixture provenance and distribution evidence remain release tasks |
| **0.2 GitHub shadow** | Shipped; live sandbox open | Durable ingress, current-commit capture and a read-only inbox are in source. Fresh selected-repo install, revocation, redelivery and scope evidence are still required. Mira remains the only publisher |
| **0.3 Review engine alpha** | Shipped core; live comparison deferred | Offline engine, policy/budget, ledger, comparison and optional adapters ship. No live model quality claim without exact-input pairing and adjudication |
| **0.4 Author and reviewer beta** | Shipped core; promotion open | Keyboard triage, diff navigation, dispositions, preview and gated publisher ship. Unique live effects, team usability, measured review quality and rollback still need evidence |
| **0.5 Team workflows** | Shipped tools; isolation open | Policy, learned rules, digests, revision history, exports and retention ship. Shared-token sign-in is not per-user authorization |
| **1.0 Stable GitHub release** | Published; field validation open | `v1.0.0` archives and image exist. Readiness, metrics, logging, security headers and recovery tooling ship. Stable release channel correctness, independent accessibility audit and two-week shadow soak are still open |
| **1.x Broader adoption** | Queued; not started | R11-01 to R11-10. Source slices close on fixtures. Each forge needs a live run before it is called supported |
| **2.x Scale, security, and insight** | Queued; not started | R20-01 to R20-06, self-hosted under Apache-2.0. Operator-validated size, incident and upgrade evidence is still required for scale claims |

## 0.2 execution queue

These are the shipped slices; continue with the [remaining execution order](#remaining-execution-order), not a new implementation of these IDs.

| ID | Shipped capability | Evidence / open follow-up |
| --- | --- | --- |
| R02-01 | OpenAPI read endpoints, workspace filtering and typed browser client | [Project map](PROJECT_MAP.md#source-and-test-ownership); filtering is not membership authorization |
| R02-02 | Signed ingress, duplicate receipt handling and Postgres persistence | [Synthetic shadow replay](OPERATIONS.md#run-a-shadow-smoke-without-github-or-a-model) and disposable DB suites |
| R02-03 | Installation auth, repository selection and revocation reconciliation | Loopback and DB evidence; approved live installation still open under R02-06 |
| R02-04a | Exact base/head fetch, GitHub patch normalization and mid-fetch freshness recheck | Loopback and DB fixtures; live provider response shapes still need R02-06 |
| R02-04b | Batch claims, retry/dead states, cancellation and atomic run completion | Store/worker fixtures. Claim ownership and crash retries are defective (R02-04c); outages and early events are lost (R02-04d) |
| R02-05 | Embedded Review Inbox and historical/incomplete states | Browser smoke; per-user access and cohort acceptance are separate |
| R02-06 | Versioned ledger, redacted export and pairing harness | [Evaluation](EVALUATION.md#pilot-harness-workflow); live read-only sandbox gate open |
| R02-07 | Embedded migrator and continuous worker | Fresh/upgrade DB tests through migration 0010 and worker lifecycle tests |

## Work after shadow

| ID | Shipped capability | Evidence / open follow-up |
| --- | --- | --- |
| R03-01 | Policy source and revision, budgets and explicit usage/cost | Deterministic and loopback provider tests; real provider deferred |
| R03-02 | Ledger comparison and optional Mira translation | Fixture tests; real pairing deferred |
| R04-01 | Review Desk, file ribbon, triage/audit, notes, exports, local recapture and Workbench | Browser fixtures and prior Android smoke; team/accessibility acceptance open |
| R04-02 | Exact-head dry-run previews and default-disabled check/review adapter | Loopback tests. A marker beyond the first 100 reviews is missed and duplicates the post (R04-02a); live promotion is R04-02b |
| R04-03 | Agent remediation output and per-file continuity | Engine and API contract tests; no automatic fix execution |
| R04-04 | Provider fallback, worker publish opt-in, multi-arch images and display preferences | Shipped in v0.8.0; wider rollout is not authorized by implementation |
| R05-01 | Policy hierarchy, learned rules, digest, Pilot Compare, issue context and scoped data export/removal | Local and fixture verification; team access is R05-06 |
| R05-02 | Authorized PR rerun commands, redacted delivery status and App manifest | Lifecycle fixtures and browser smoke; live install is R02-06 |
| R05-03 | Retention pruning, shared operator sign-in and protected downloads | Loopback API/UI and DB tests; not a team identity system |
| R05-04 | Setup CLI and guided Setup UI | Source tests and historical operator setup evidence; fresh sandbox open |
| R05-05 | Config precedence, shell completions, PR review CLI and web/SQL improvements | Released in v0.9.0; current paths in [Project map](PROJECT_MAP.md) |
| R10-01 | Compose deployment, CI and operator runbooks | Artifacts ship; two-week team soak remains open |
| R10-02 | Dependency SBOM and backup/restore drill | Release SBOM and disposable Postgres count parity; production backups require their own restore proof |
| R10-03 | Readiness, metrics, HTTP hardening, large-PR smoke and stable release artifacts | v1.0.0 shipped; independent accessibility audit and stable release-channel fix remain |

## Deferred scope

- A terminal UI, editor extensions beyond the R11-06 links, and multilingual output are outside the queue until requested.
- Reuse structured finding and snapshot exports for supervised fix handoff. Keep patch preview and human approval ahead of any coding-agent execution.
- Introduce retrieval indexes and language-aware context only when evaluation shows a concrete gap. Cross-repository context is limited to R11-08.
- Keep automatic merging, a generic agent runtime and individual developer performance rankings outside the current product scope.

## Pilot migration and release records

- Keep Mira publishing during shadow. Review matching commit pairs in a low-risk repository first. Expand to active and high-churn repositories after initial lifecycle and scope checks pass.
- Record each gate with checkout/build SHA, fixture provenance, schema/migration versions, the exact commands and observed results, explicit skipped or blocked checks, and recovery steps. For live work include authorized scope and rollback evidence.
- Later, preview any migration of exclusions, thresholds and rules individually. Preserve history and move learnings only with user approval and provenance. Switch one repo at a time after the publishing gate.
- For rollback after publication ships, disable DiffOtter publishing and required checks in the documented order, restore the previous publisher per repo, and retain authorized audit and run records.
- Prioritize a reproducible demo and quickstarts for public beta. Stable releases add ongoing compatibility, recovery and security guidance. Keep every feature, deployment artifact, and integration permanently free and open source under Apache-2.0 (self-hosted and local-first, zero paid tiers or mandatory cloud APIs).

[Contribution and release workflow](../CONTRIBUTING.md) · [Evaluation gates](EVALUATION.md)
