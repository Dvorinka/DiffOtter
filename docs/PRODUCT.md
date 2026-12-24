# Product requirements

## Product brief

DiffOtter gives an author or reviewer one place to understand a code change, inspect evidence, and finish a review. The first users are maintainers and small engineering teams that already use GitHub and can self-host or bring their own model. The first user is a daily Mira reviewer who needs a clearer workspace and better terminal ergonomics.

The initial use case starts before opening a PR and continues through reviewing it after a push. DiffOtter is 100% open source and self-hosted under Apache-2.0, never a paid service, paid tier, or open-core split.

| User | Job | Success |
| --- | --- | --- |
| Author | Inspect staged or branch changes before opening a PR | Finds the right patch quickly, can locate and address each meaningful issue |
| Reviewer | Work through a PR, including new changes since the last pass | Sees what needs attention, walks to evidence, finishes with explicit file coverage and human decisions |
| Maintainer | Configure policy across several repositories | Understands effective settings, reruns a review, and can trace why a finding was shown or withheld |
| Operator | Run, upgrade and recover the installation | Can verify delivery, data boundaries, cost limits and restores with documented commands |

## The review path

1. **Open a snapshot.** For a local review, capture a working-tree, staged, or branch diff from the terminal. In the GitHub release, open a PR through the inbox, deep link or check, with repository, PR number and current commit visible.
2. **Orient.** Read the explicit scope, file count and additions/removals. Users need a fast sense of which files changed and where to start. Group related edits by purpose only when every group can trace back to the diff.
3. **Inspect.** Find a file by path and inspect its diff. Open a finding or note at its exact text. In team review, see source, evidence, assessment, policy and the snapshot used for each item.
4. **Decide.** Mark files reviewed, keep evidence-linked notes, and use human dispositions. When a result is expired or incomplete, show the reason in place. A clean run and an incomplete run have distinct states.
5. **Handoff.** Export local review results. In GitHub mode, preview the batch before publishing, and export machine-readable findings to the user’s preferred coding agent.

## Workflow capabilities

| Surface | Primary content | Default action |
| --- | --- | --- |
| Review desk | Snapshot identity, changed files, diff, notes and findings | Start at the most useful file, with exposed file order and clear review status |
| Inbox | Work assigned to me, awaiting review, changed since last visit, failed checks | Open an item with keyboard or click. Remember filters per user |
| Investigation | An anchored finding, evidence, relevant related code, coverage | Jump to source. Explicit action to accept, dismiss, resolve or leave a note |
| Run details | Timings, provider/model, skipped files, budgets, delivery outcome | Retry failed stages within policy and inspect exact snapshot |
| Repositories | Install access, enablement, effective policies, test mode | Enable one test repository first. Show setup result and recovery paths |
| Settings | Retention, model routing, publishing, notification destinations | Use prose labels and safe defaults. Provide the source and explanation for inherited values |
| Terminal | Review scope, output, run ID and actionable diagnostic | Pipe JSON/Markdown or open the associated review when configured |

## Review inbox workflow

The Review Desk and Inbox ship in the binary. Use `diffotter ui --demo` to exercise synthetic states without GitHub or a model. Team authorization and independent usability validation are separate from the shipped workflow. Use the following sequence for regression and cohort tasks.

1. Choose an authorized repository. Show a distinct state for no selected repo, missing permission, or a temporarily unavailable installation.
2. Open a PR and revision. Show commit identity and which revision the result covers. Historical items have their own route or selection and clearly state when a newer revision exists.
3. Inspect the latest run state, coverage and reasons. Surface queued, incomplete, failed, canceled, superseded and completed states. Explain any gap in available diff or evidence.
4. Jump from a finding to its path, side and line range on the reviewed commit. Preserve that selection when moving between the finding and its diff.
5. Test the same fixture set with keyboard at 1440 px and on a 390 px viewport. Check both historical and incomplete states, plus unauthorized and empty inboxes.

Preserve the [Riverbed design system](../.claude/skills/riverbed-design/SKILL.md). Dispositions, notes, reruns, publication previews, opt-in team mode (`read`/`review`/`operate` principals), OIDC PKCE S256 SSO, and isolated SCIM 2.0 provisioning are implemented; live publication and team field validation remain distinct gates in [Roadmap](ROADMAP.md#remaining-execution-order).

## Visual clarity requirements

Visual clarity is a release criterion. Independently of the eventual interface design, a reviewer should be able to answer five questions without opening settings or reading a long generated summary:

1. Which repository, PR or local snapshot am I looking at?
2. What changed since my last review?
3. What needs attention before I finish?
4. Which lines or sources support this finding?
5. What work remains, including files skipped or awaiting review?

Keep severity, human progress, CI status, and AI coverage separately readable. Use words and accessible names for important states alongside any color or icon. Reveal source and policy details when requested. A failed, incomplete, out-of-date, or unavailable result should remain distinguishable in a screenshot and during a keyboard-only pass. The [evaluation plan](EVALUATION.md) defines the comparable tasks and measures.

## Review states and language

- **No changes** states the selected scope and how to select a different one.
- **Pending, running, incomplete, failed, finished, and superseded** carry plain explanations. Findings, policy verdict and publishing outcome have their own fields. A provider failure never reads as approval.
- **Reviewed** describes a human's action on a file revision. When a push changes that file, the reviewer sees exactly which revision they last inspected. Keep unchanged-file progress when the file identity and content digest match.
- **Why this was flagged** should state the behavior, outcome and code or policy evidence. Show uncertainty when support is weak. Keep logs and confidence diagnostics available behind details.
- **Publishing controls** preview the exact GitHub result and its head SHA. Persist drafts and show whether a partial failure left a provider-side effect.
- **Empty and error states** preserve the person's work, name the affected action, and offer the nearest recovery. Blank filters, rejected patch imports, access revoked, provider outages, and unsupported files each have distinct messages.
- **Sample data** is visibly labeled. Documentation and onboarding samples use fictional names and identify hand-authored findings.

## Accessibility and performance acceptance

Target WCAG 2.2 AA for supported surfaces. Provide keyboard access, visible focus, appropriately named controls, reduced motion support, native dialog focus management, explicit labels for diff effects, and code scroll areas that stay within the page. Validate screen-reader flow for file selection, active evidence, line numbers and export. Verify 320 CSS px reflow for surrounding controls and standard 390/1440 px smoke coverage. Diff rows with long lines can scroll inside the code area.
[WCAG 2.2](https://www.w3.org/TR/WCAG22/)

Use the existing large-PR benchmarks and fixture UI tests for regression. Make file and line limits visible and preserve links to evidence when only part of a diff is available. Independent accessibility and cohort acceptance are tracked in [R04-01](COMPLETION.md#r04-01-team-usability-and-accessibility).

## Release boundaries

The local foundation is scoped to immutable snapshots, diff export, and a versioned result contract. The first integrated release adds GitHub ingestion, shadow runs, run observability and evidence without posting by default. AI content generation, multi-repo retrieval, agent handoff, team reporting and compliance build on those core invariants in [Roadmap](ROADMAP.md). DiffOtter stays permanently free and open source under Apache-2.0 with no paid hosted service, paywalled tiers, or paid API requirements. The review UI, CLI, policy, GitHub integration, local/open-weight provider interfaces, exports, and deployment docs all belong in the public project.
