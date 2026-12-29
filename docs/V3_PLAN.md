# DiffOtter 3 plan

Examined 2026-12-27 on v2.1.0 (`b008824`), with a copy of a working instance: 104 reviews, 47 pull requests, 111 repositories. This document holds the evidence, the target and the acceptance checks for roadmap rows R50-01 to R50-19. No application code was changed while writing it; R50-19 and the label frames of R50-13 were built afterwards.

Read in this order: the short version, the screens, then the row you are taking.

## The short version

1. **DiffOtter should be a place to look, not a place to work.** The owner lets agents write and fix code and opens DiffOtter to see what happened everywhere. Accept, dismiss and resolve become an option that is off by default.
2. **Any provider, any order.** Today one instance has one chain, one wire protocol, two key slots, a hard-coded list of free models, and needs a restart after a change.
3. **Show what reviews cost and let a budget act.** Token data is thrown away before it is stored, and the usage endpoint has no page.
4. **Thirteen destinations become six.** Overview, Reviews, Review look, Quality, Usage, Settings.
5. **Prove that reviews finish.** In the copied data 14 of 104 completed. Almost all of those runs predate the batching fix in v2.1.0. Measure it before anything else is called reliable.

## Screens

Drawn with the Riverbed tokens and invented data. Source: [mockups.html](design/v3/mockups.html).

| Screen | Dark | Light |
| --- | --- | --- |
| Overview: one lane per project | [overview](design/v3/img/overview.png) | [overview](design/v3/img/overview-light.png) |
| Review: one pull request | [review](design/v3/img/review.png) | [review](design/v3/img/review-light.png) |
| Usage | [usage](design/v3/img/usage.png) | |
| AI providers | [providers](design/v3/img/providers.png) | |
| GitHub comment with label frames | [comment](design/v3/img/comment.png) | |

![Overview](design/v3/img/overview.png)

What the pictures decide:

- **Overview.** The river stays the one bold thing, now one lane per project over time. Width is changed lines, a hatched stretch was not read, a dashed end is being read now, patches are findings. Below it one row per pull request, never one row per push.
- **No project switcher.** Everything is shown. Pressing a project filters every page and puts it in the address, so the view can be shared and reloaded.
- **Review.** Changes are grouped by what they do. Generated files, lock files and images fold into one striped part. Pushes, runs and re-reads fold into a history of a few lines. Findings that a later push fixed move to "Fixed on the way".
- **Amber keeps its meaning**: a person is needed, and nothing else.

## Page map

| Today | Becomes | Why |
| --- | --- | --- |
| Inbox, Queue | Overview and Reviews | Both list the same pull requests. The inbox shows one project, the queue shows all |
| Review Desk | Review | Reading first. Decide appears only in Triage mode |
| Digest, Posture | Quality | They repeat run, verdict, disposition and coverage counts over the same dates |
| - | Usage | New |
| Review look | Review look | New and already built (R50-19). Choosing what a review looks like is the heart of the product, so it stays in the main menu and never moves into Settings |
| Policy, Studio | Settings, What to review | Two editors for the same rules |
| Installations | Settings, Projects | Long list whose main visible action is Delete |
| Setup | Settings, AI providers and This server | |
| Connect | Settings, Agents | |
| Workbench | "Try a patch" in Reviews | Useful, but not a daily destination |
| Pilot | Command line only | Shows demo data by default and compares files most owners never have |

Old addresses redirect. No feature is lost except the Pilot page, whose command stays.

## Work items

Every item ends with the repository gates: Go tests, web typecheck, lint, tests and build, embedded `dist` parity, browser QA at 1440, 390 and 320 px in both themes, and axe.

### R50-01 Prove that reviews finish

- **Evidence.** 14 of 104 copied runs completed. About 45 stopped at "patch unavailable for a changed file", 31 at the 128 KiB limit, 5 on provider timeouts and 5 expired. `internal/engine/batch.go` and the GitHub recovery path shipped in v2.1.0 after nearly all of these. One run has been made since; it completed in about three minutes. One run proves nothing.
- **State (2026-12-28).** Live pull requests in a large private repository were still stopped because one binary font or oversized XSD fixture made the snapshot incomplete, even though the rest of the patch was available. Binary, generated and too-large files now become explicit skipped coverage ([0034](../internal/store/migrations/0034_snapshot_skipped_files.sql), `PatchResult.Skipped`); only unavailable/unknown gaps block. A very large patch above the provider batch budget (for example a 563-file pull request with 4.5 MB of text diff) can still stop as incomplete; the aggregate below must name that cause.
- **Do.** Add a small "finished / partly read / stopped, and why" aggregate to the workspace API. Read it after 30 real pull requests or 14 days.
- **Accept.** At least 95% of eligible runs finish and every stopped run names one cause and one action. If it misses, the top cause becomes the next item before R50-08.

### R50-02 Provider registry

- **Evidence.** `internal/configstore/provider_routes.go` (lines 18-31) allows two keys, `primary` and `fallback`. `internal/engine/provider.go` speaks only OpenAI-compatible chat completions. `web/src/lib/providerTree.ts` (lines 2-26) and `FreeOnlyProviderEndpoint` hard-code one vendor and a list of free models. The worker reads its provider once at start.
- **Do.**
  - Table `providers`: id, name, protocol, base address, sealed key, enabled, position, last check, last error. Any number of rows, each with its own key.
  - Protocols: OpenAI chat, OpenAI responses, Anthropic messages, Gemini, Ollama, and a local command. One Go interface; each protocol is one file with recorded fixtures.
  - Table `provider_models`: model id, context size, prices for fresh input, cached input, output, and the date and source of the price. Filled from the provider's own list where it has one. A person can type any model.
  - Resolve the chain when a run is claimed, not when the worker starts.
  - Import today's `providerUrl`, `providerRoutes` and fallback fields once. Environment settings still win and are shown as locked.
  - "Free only" becomes a price filter on a provider: skip any model whose known price is above zero. No model names in code.
- **Accept.** Add three providers of three protocols in the page and use them without a restart. `rg ':free' web/src internal --glob '!*_test.go'` finds no model list. Keys never appear in a response, log or export.

### R50-03 Order, failover and steps

- **Do.** One ordered list for the instance. A project may use its own order. Each review step (first read, second look, summary, answer to a comment) may pick another starting point. Move on for: timeout, rate limit, server error, wrong key, answer that cannot be parsed, context too small, budget spent. Each condition can be turned off. A failing provider rests for a growing time, then is tried again.
- **Why it wins.** Kodus documents one fallback model that is tried once. Mira and Robin state none.
- **Accept.** With fixtures: first provider returns 429, second times out, third answers, and the run stores all three attempts with reason, time and cost. Order can be changed by dragging, by keyboard and by the API.

### R50-04 Connect a provider with one paste

- **Do.** One field takes a key or an address. DiffOtter suggests the vendor from the key's form and always lets the person correct it. A key is sent only to the address shown on screen, after the person presses Connect; it is never tried against several vendors. Then: list models, send a tiny test, show latency, save. Offer Ollama or LM Studio when one answers on this computer.
- **Accept.** From nothing to a tested provider in one paste and one press. A wrong key says "This key was refused" and keeps the field.

### R50-05 Store what a review used

- **Evidence.** `store.RunUsage` has no cached tokens, model, step, time or attempts. `TotalTokens` is dropped in `worker_runs.go:255-263`. Support-model use is missing from `/v1/workspace/usage`.
- **Do.** Table `provider_calls`: run, step, attempt, provider, model, fresh input, cached input, cache write, output, reasoning, duration, outcome, cost, cost source (reported, from price list, unknown). Index on `(workspace_id, created_at)`. Daily rollup table for charts. Unknown stays unknown and is never shown as zero.
- **Accept.** Fixtures for each protocol match the vendor's numbers. The sum of calls equals the run, day and month totals. A year of rows answers the Usage page in under 200 ms.

### R50-06 Usage page

- **Do.** As drawn: this month, forecast, average per pull request; daily stacked bars; breakdown by model, project, pull request and step; a plain list of the most expensive pull requests with the reason ("read 4 times", "first provider timed out"). Long-context price tiers get their own line where a vendor has them. Export stays.
- **Accept.** Every number opens the rows behind it. Costs of unknown price are listed as "3 calls with no price", with a way to add one.

![Usage](design/v3/img/usage.png)

### R50-07 A budget that acts

- **Do.** Monthly amount for the instance and optionally per project. At 80%: tell the owner. At 100%, the owner's choice: use only free or local providers, review without AI, or keep going. A single pull request can have a ceiling. Reserve the estimated cost before a call, settle after it, so parallel workers cannot overspend.
- **Why it wins.** Kodus's spend limit only sends alerts. CodeRabbit has a cap, but for its own credits.
- **Accept.** A test with eight parallel workers stays within the limit plus one call. A run reviewed without AI says so in the app and on GitHub.

### R50-08 Shell with six destinations

- **State (2026-12-28).** The header project switcher is gone; the route formerly called Inbox is now Overview and loads all projects with pull requests in one feed. A searchable project filter sits in the Overview toolbar, lists every connected project, persists as `?project=`, survives reload and Back, and the command palette offers `Show only <project>`. The 13 destinations have not yet been reduced to six.
- **Do.** Apply the page map. Labels always visible on desktop; a bottom bar on phones with Overview, Reviews, Review look, Usage and More. Find (Ctrl K) reaches every project, pull request and setting.
- **Accept.** Old addresses redirect. Filtering by project survives reload and Back. No page needs a selected project to load.

### R50-09 Overview

- **Do.** One endpoint, `GET /v1/overview?from&to&project`, returns lanes, totals and latest reviews in one call. Lanes are SVG up to 60 projects; quiet projects fold into "14 quiet projects".
- **Accept.** One API call after sign-in. Under 100 ms at the server and first useful paint under 1 s on a local network with 111 projects and 5,000 reviews. The lanes have a text table for screen readers.

### R50-10 Review page and long pull requests

- **Evidence.** One row per push. A 170-file ribbon that cannot be read. The page stops at 100 findings and 50 runs and says nothing.
- **Do.** Group by responsibility, reusing the change map that GitHub comments already use. Fold generated, lock, vendored and binary files. Fold pushes, runs and tool reads into the history. Load file contents when opened. "Copy for my agent" gives every open finding with file, line, reason and check as one text.
- **Accept.** A 500-file, 40-push, 300-finding fixture opens in under 1 s, stays at 60 frames per second while scrolling, and shows the true totals. Nothing is silently cut: "Show the other 200".

![Review](design/v3/img/review.png)

### R50-11 Findings that follow the code

- **Evidence.** 152 of 159 findings are open, because only a person can close one. `web/src/lib/verdict.ts` (lines 99-105) ignores decisions, so even deciding every finding leaves the pull request in "Needs you".
- **Do.** States set by the machine: posted, fixed (the anchored code changed and the check no longer fires), merged while open, outdated. Compare by rule, file and surrounding lines, not line number. Setting "How do you work?": Overview (default) or Triage. Triage brings back accept, dismiss, resolve and the keys. Lanes must use the state of findings.
- **Accept.** Push a fix and the finding moves to "Fixed on the way" without a press. In Overview mode no page asks for a decision.

### R50-12 Lost projects leave

- **Evidence.** Repositories and installations are never removed or hidden. `GET /v1/repos` returns inactive ones. Transfers are ignored in `internal/forge/plan.go` (lines 194-220). The app opens the first repository, so a dead one can greet the owner forever (`web/src/App.tsx` (lines 193-209), banner in `web/src/pages/InboxPage.tsx` (lines 554-559)).
- **Do.** Inactive projects leave every normal list and appear under Settings, Projects, "No longer connected", with "Reconnect" and "Remove". A lost connection is announced once and can be closed for good. Handle `transferred`, `archived` and `unarchived`. Join a returning repository by the forge's own id, so a new installation continues the old history and does not create a second row. Remove history only after the owner confirms.
- **Accept.** Suspend, uninstall, transfer, delete and reinstall fixtures end with one row per real repository and no permanent banner.

### R50-13 Label frames in GitHub comments

- **State.** Built with R50-19 for severity, area and "fix ready". Off unless a look turns them on. Still open: a confidence frame, and a check on a real GitHub comment after the files are in a release.
- **Do.** Add small two-part labels above the finding: `diffotter | review`, `area | reliability`, `severity | error`, `confidence | high`. They are **added**; the current text, order and evidence stay, and severity is also written in words. Static SVG files served by the instance or the existing public asset address, with alt text. No shields.io or other third party. Setting: labels on (default), off.
- **Accept.** Golden files for GitHub light and dark, e-mail and a broken-image view. The comment is complete without the pictures.

![Comment](design/v3/img/comment.png)

### R50-14 Settings

- **Do.** Six sections: AI providers, Projects, What to review, Budget, Agents, This server. How comments look has its own page (R50-19). Search inside settings. Each row has a sentence and its real current value, plus "Set by the server" when an environment value wins. Bring in what has no page: other forges, sign-in with OpenID Connect, webhooks out, Parcelot, route timeout, prices. Save on change with Undo, except keys and destructive actions.
- **Accept.** Every key in the config store has a page, or a written reason why it is for the server only. GitHub App setup is one press through the manifest flow and returns to the app connected.

### R50-15 Own controls

- **State (2026-12-28).** Native selects are gone: `SelectField` is now a custom listbox with search for long lists, groups, portal positioning, full keyboard navigation and focus return, used by every existing call site. Plain checkboxes, date fields, tooltips and scrollbars remain open.
- **Evidence.** One native select primitive used 25 times (`web/src/components/ui/primitives.tsx` (line 53)), 13 plain checkboxes, 4 date fields, about 40 `title` tooltips, default scrollbars.
- **Do.** Select with search, checkbox, switch, date range, tooltip, menu, toast. Build on Radix where it exists, one style file, keyboard and touch first. File selection may still open the system window.
- **Accept.** A lint rule fails on `<select>`, `type="date"`, unstyled `type="checkbox"` and `title=` on elements outside `components/ui`.

### R50-16 Speed

- **Evidence.** Meta, me, repositories and pulls load one after another before any page (`App.tsx:174-350`). The inbox reads whole patches to draw a list. The queue makes one query per snapshot, up to 2,000. `/v1/deliveries` loads every raw body. No index on `runs(created_at)`. About 535 KB of JavaScript and CSS before the first page, not compressed with brotli.
- **Do.** One boot call. Lists never select patch or body columns. Replace the per-row queries with one. Aggregate in SQL. Add the index concurrently. Split routes, precompress assets. Add a small query cache with stale-while-revalidate; server events say what to refresh.
- **Accept.** Budgets in CI: first load at most 180 KB brotli; no list endpoint above 100 ms or 5 queries on the 5,000-review seed.

### R50-17 Run again means run again

- **Evidence.** The main "Run again" button calls a handler that only repeats the fixed checks and never asks the AI (`workspace_review_handlers.go:50-100`).
- **Do.** "Review again" queues a full review with the current providers and shows the expected cost. "Repeat the quick checks" stays in the menu.
- **Accept.** An end-to-end test sees a provider call after the press.

### R50-18 Learn from noise

- **Do.** Track per rule how often the finding was fixed. A rule that is almost never acted on in 30 findings is suggested for pausing; the owner can allow automatic pausing. New rules can start in a "tell only DiffOtter" state. Import `AGENTS.md`, Claude rule files and Cursor rules as suggestions that a person approves. Open an issue for findings merged while open, if turned on.
- **Accept.** Pausing always names the rule, the numbers and the way back. Imported text is treated as untrusted data.

### R50-19 Review look

![Review look](design/v3/img/review-look.png)

- **Evidence.** The options existed but had no page: they were typed as JSON in Studio. Worse, settings saved in Studio never reached a pull request. The worker and the Publish button read only the operator's policy file.
- **Built.** One page in the main menu. Six looks shown as small real previews: Plain, Standard, Otter, Charts, Everything, For agents. Every picture and section has its own switch, next to a live preview from the same renderer that publishes. A person can save their own looks, use one everywhere or for one repository, and copy or paste a look as JSON. Saved settings now reach published reviews from the worker, the Publish button and MCP.
- **Left.** Reorder sections by dragging. Own pictures by upload, once the instance can serve them publicly. Compare two looks side by side. A look per kind of pull request, for example shorter for dependency updates.
- **Accept.** The preview and the published comment are the same bytes. A clean install shows a complete review with every picture off.

## Against the others

Checked 2026-12-27 on public pages, and for Kodus also in a local self-hosted copy. Advertised abilities, not measured quality.

| | DiffOtter 3 | Kodus | Mira | Robin | CodeRabbit |
| --- | --- | --- | --- | --- | --- |
| Licence | Apache-2.0, everything | AGPL core, commercial extensions | Apache-2.0 | MIT | Closed |
| Own provider | Any, six protocols | Wide list | Yes | OpenAI-compatible, Anthropic | Not stated |
| Fallback | As many as you like, in your order, per project and step | One model, tried once | Not stated | None | Not applicable |
| Cost view | Day, project, pull request, model, step | Day, pull request, review, developer, model, task | Not stated | None | Credits |
| Limit | Changes provider or stops the AI | Alerts only | Not stated | None | Stops at the cap |
| Analytics when self-hosted | Included | Cockpit needs an Enterprise licence | Included | None | Enterprise only |
| Very large pull request | Read in parts and says what was not read | Skips above 2,000 files | Not stated | Agent reads files | Plan limits |

Worth learning from: Kodus's provider grid, rule library and issues from suggestions that were not used; Mira's code index; Robin's very small install; CodeRabbit's checks that start as warnings.

**Do not copy Kodus code.** Its core is AGPL-3.0 and extensions, including the token page, has a commercial licence. DiffOtter is Apache-2.0. Ideas only.

"Best of all" needs proof, not a table. [Evaluation](EVALUATION.md) already defines the matched comparison: same pull requests, same model, blind scoring. Run it against Kodus and Mira after R50-03 and publish the numbers, including the ones DiffOtter loses.

## Order and hand-over

- **First wave, independent:** R50-01, R50-02, R50-12, R50-15, R50-17.
- **Then:** R50-03 and R50-05, followed by R50-04, R50-06, R50-07.
- **Shell:** R50-08, then R50-09, R50-10, R50-11, R50-14.
- **Any time after R50-01:** R50-13, R50-16, R50-18.

One agent owns `web/src/components/ui` (R50-15) and finishes it before the shell. One agent owns migrations; numbers are taken in merge order. Compare each finished screen with the picture above at the same size, and say where you chose differently and why.

Not checked: finding quality of any product, accessibility with a real screen reader, GitLab, Forgejo, Bitbucket and Azure DevOps against live servers.

## Implementation status (2026-12-29, `feat/v3-superior-overhaul`)

- **Done (source, tests, browser QA, and local-mode QA verified):** `R50-02` through `R50-19` (and `R51-01` through `R51-05` in [settings-contract.md](settings-contract.md)). Clean logs, noise/classification fixes, 6 provider protocols with hot reload, ordered failover per instance/repo/step, atomic monthly and per-PR budgets, `provider_calls` usage accounting, **4-destination floating Riverbed shell + global `Watch | Act` lens** (superseding the initial 6-destination sidebar: `Overview`, `Stats`, `Review look`, `Settings`, plus 4-tab mobile bar with zero overflow sheet; `Watch` observatory and read-only `Review`, `Act` triage queue/patch tester and interactive `Review`; unified `Stats` hub; streamlined 5-section `Settings` with collapsible grouped runtime settings), 15 legacy hash redirects, Riverbed own controls (`check_own_controls: OK`), single `/v1/boot` startup (`boot=1 overview=0`), first-load bundle `128.9 KB` Brotli (`104.3 KB` core entry/react/CSS + preloaded `radix`/`icons`, <= `180 KB`), real queued full rerun, custom rules + 30-rule library + guideline importer + noise pause, PR stack detection, confidence label frames, typed 45-field settings registry + atomic `0600` ENV sync, `diffotter settings|providers|budget|stats|stack` CLI, compact review output, and 5 MCP settings tools + `diffotter://settings/schema` resource.
- **In progress (external live gate open):** `R50-01` completion-health API/UI/CLI and CT 920 v2.3.1 baseline audit (205 runs; 50.0% completion since v2.3.0+, 24 provider timeouts) are complete; verifying >=95% completion across 30 post-deploy live PRs remains external after authorized deployment.
- **Still external / not claimed passed:** live GitHub rendering/image proxy for new confidence SVGs, live provider billing/key checks, live CodeRabbit/Graphite/Kodus blind matched PR scoring, real screen-reader cohort review, and CT 920 rollout.

Real screenshots and the code sweep behind this plan show a private install, so they are not in the repository. On the owner's computer they are in `.examination/2026-12-27/` of the main checkout, which git ignores.
