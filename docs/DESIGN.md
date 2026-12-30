# DiffOtter design system (Riverbed)

A review is a river you work downstream. **The current** shows the whole change at once. The **amber patch** from the logo marks the places where a person is needed. Every state is also written out in plain words. The language is live in `web/src`; run `just ui-demo` to see every view. `docs/design/riverbed.html` is the original prototype. Where they differ, the app wins.

## The one bold thing: the current

A horizontal ribbon where each file is a segment sized by lines changed. Use the same grammar on the desk, in inbox rows (as a mini ribbon), in the digest, and in terminal output where possible. Each visual channel has exactly one meaning:

| Channel | Meaning |
| --- | --- |
| Outline | Not reviewed by a person |
| Solid fill (`--seg-done`) | Reviewed by a person. Fill is the only channel for human progress |
| Diagonal hatch | Not analyzed by the machine (binary, skipped, provider failure). A run with hatching never shows a clean verdict |
| Amber tick below the bar | Changed since your last pass |
| Patch above the bar | A finding. Its color is the severity, its position is where the finding sits in the file |
| Ink patch | Accepted: a real problem, already decided |
| Hollow patch | Dismissed or resolved, still shown as history |
| Amber ring | The current selection |

Patches closer than 26px merge into one patch with a count. With many files the ribbon scrolls sideways instead of shrinking segments to nothing. Lists mark the selected row with `bg-surface-hover` and a 2px ink edge, not amber.

Never add a channel without retiring one. If a new state can't be expressed this way, write it in words next to the ribbon.

## Tokens

The values live in `web/src/index.css`. Read them there, and use the Tailwind names below instead of raw hex. Light is "Daylight shoal", dark is "Night river". Surfaces are flat: solid fills, 1px hairlines, no gradients, glows, or background patterns.

| Token | Light | Dark | Role |
| --- | --- | --- | --- |
| `canvas` | `#ECEEE6` | `#0E100C` | Page background |
| `surface` | `#FCFAF1` | `#171914` | Panels (`.panel`) and plates (`.plate`) |
| `surface-inset` | `#F3F3EA` | `#1D2019` | Wells, tab tracks, hunk headers |
| `surface-hover` | `#EFEFE5` | `#22261E` | Hover fill |
| `ink` / `ink-muted` / `ink-subtle` | | | Three text tiers, all at least 4.5:1 on canvas and surface |
| `line` / `line-strong` | | | Borders and hairlines |
| `amber-brand` / `amber-ink` / `amber-soft` | `#FFB24E` | `#FFB24E` | A human is needed here |
| `add-ink`, `ok` | `#1F6340` | `#74CF9B` | Additions, clean |
| `del-ink`, `danger` | `#982239` | `#FF8CA1` | Deletions, errors |
| `--seg-done`, `--hatch` | | | Read fill, not checked |

The light greens and roses are darker than the prototype's because they must stay readable on the diff gutters. Recheck contrast on `add-gutter` and `del-gutter` before changing them.

- Amber never decorates. If nothing needs a person, there is no amber on screen.
- The primary button is River Ink, not amber. Amber belongs to attention, not to commerce.
- Radii: 10px panels/plates, 8px controls, 4px marks and segments. Shadows are reserved for floating layers (dialogs, tooltips, toasts) via `--shadow-pop`; panels, plates, and the terminal deck have no shadow or gradient.
- `.plate`, `.plate-attn`, `.plate-ok`, `.plate-danger` style metric/readout surfaces with flat semantic fills. `.stamp` + `.stamp-{ok,attn,danger,neutral,muted}` style compact ledger states. `.signal-banner` uses an amber left rule. `.terminal-card` is the dark terminal deck. `.filter-console` is the unified filter bar.

## Type

- Self-hosted fonts in `web/public/fonts` (OFL): **Geist** variable for UI text and headings; **Geist Mono** variable for code, paths, SHAs, and numeric readouts. Geist matches the outlined wordmark. No external font fetch or CDN.
- `.eyebrow` is a 11.5px medium sans field label in `ink-subtle` (sentence case, no uppercase tracking).
- Scale: page title 26/600 desktop (22 mobile), section title 18/600, panel title 15/600, body 13-14, meta 12, code 13.5 mono default (12-15 user-selectable).
- Use sentence case for prose and actions. No middle-dot meta strings, no arrows appended to buttons unless provided by an icon.

## Shell and navigation

- Four primary destinations in a flat 52px top bar: **Reviews**, **Worktrees**, **Dashboard**, **Settings**. GitHub-style text tabs with icon, ink underline for the active tab, and no pill or amber chrome. Under `lg`, a flat four-item bottom bar replaces the top nav.
- `Worktrees` is the connection overview: the local worktree (or copyable local commands in server mode), connected repositories with their forge connection and review counts, recent CLI captures, and forge connection status.
- A compact `Watch | Act` lens sits on the right of the top bar. There is no workspace switcher; the active workspace is implicit for the connected instance.
- Clicking the wordmark returns to Reviews. Settings keeps its own sidebar for configuration sections (`AI providers`, `Repositories`, `Integrations`, `Review & rules`, `Approval & policies`, `Review look`, `System`).

## Severity and state

- Severity is always shape plus word plus color: error is a diamond, warning a triangle, info a dot. Color is never the only signal.
- Finding states are words (`Open`, `Accepted`, `Dismissed`, `Resolved`), not colored pills.
- Severity, human progress, CI status and AI coverage each keep their own channel (PRODUCT.md, Visual clarity requirements).

## AI providers

The `Settings -> AI providers` page is an operations center, not a card wall:

- Five compact summary plates show the active setup source (`Managed providers`, `Operator ENV`, or `Not configured`), fallback-chain size and trigger count, this month's spend and token volume, reliability (success rate and average latency, or a dash with no calls), and monthly budget use.
- If the operator configured the legacy `providerUrl` / `fallbackModels` / `providerRoutes` ENV or config file, an `Operator ENV / config` card shows the detected provider (for example OpenRouter), primary model, endpoint, fallback models/routes, positioned key state and free-only/private-HTTP policy. It is marked `Active` while no managed providers are enabled and `Standby` once managed providers take precedence. `Import to managed providers` copies the effective chain into the managed registry (sealed keys, model records and default fallback rule) without losing order; it never echoes secrets.
- Provider tiles use local, theme-tinted SVG marks from `web/public/brand/providers/` via CSS masks. Model rows and fallback-chain steps use model-family marks from `web/public/brand/models/` through `ModelIcon`. The marks are vendored from MIT-licensed [`@lobehub/icons-static-svg`](https://github.com/lobehub/lobe-icons) by `web/scripts/sync_brand_icons.mjs`; `custom.svg` and `local-command.svg` remain DiffOtter geometric marks. No runtime image fetch is made. Marks are monochrome on the Riverbed surface/soft semantic tiles.
- The operator chain card and `Fallback chain` tab render the configured order as numbered rows with model-family mark, exact model id, inherited endpoint, `Primary`/`Fallback` stamp and credential source, so the configured fallback models are always visible rather than flattened into generic chips.
- Managed provider cards show position, logo, health stamp (`Ready`, `Healthy · 412 ms`, `Cooling down`, or the last error), endpoint, key hint, model list with model marks and inline per-million pricing, and reorder/enable/delete controls.
- The preset catalog has provider logos, search, and `All / Cloud / Local / Custom & enterprise` filters; every preset keeps the existing connect dialog with offline paste detection, connection test, model chips, zero-price-only and private-LAN options.
- `Fallback chain` edits per-step provider order, shows the ordered chain as connected numbered rows, and exposes all seven failover triggers (timeout, rate limit, server error, auth refused, invalid response, context too small, budget spent). Unknown errors and invalid requests stop immediately; saved rules are enforced by the worker.
- `Budget & spend` presents month-to-date spend, cap, remaining, utilization and projected spend, then workspace/repository guardrails and saved rules with edit affordance. The Usage page adds reliability metrics and a `By provider` breakdown next to model/project/PR/step breakdowns.

## Verdicts are sentences

The top of every review is one sentence that says what happened and what it means:

> **Needs attention.** 1 error and 3 warnings across 4 files. 1 file was not analyzed, so this run can't read as clean.

Pills are only for states a person scans down many rows. Never put more than two pills in a header.

## Layout

```
rail(60) | snapshot bar: repo / #PR title ............ head SHA  Export  [Preview GitHub review]
         | verdict sentence
         | progress line ............................................... legend
         | [ the current ===================================================== ]
         | files (264) | diff, finding stitched under its line | findings + why flagged (352)
```

- The snapshot bar answers "what am I looking at": repo, PR, title and the exact head SHA.
- A finding opens inline under its anchored line as a "stitch" card, sticky to the left edge when the diff scrolls sideways. The gutter shows the patch mark.
- The inbox is grouped into lanes by who acts next: **Needs you**, **Waiting on the machine**, **Settled**. Each row is glyph, title, author and SHA, mini ribbon with a reason sentence, and age. Don't use metric-card grids.
- Responsive: under 1180px the evidence pane moves below. Under 760px the rail becomes a top bar and the panes stack. Check 390px and 1440px in both themes.
- The evidence panel is a compact, collapsible inspector with `Findings`, `Guide` and `Run` tabs. Collapsed, it becomes a 52px icon rail and the diff takes the width. A run with no findings shows a short status and the most important unread files, never a large empty placeholder.
- Watch and Act both keep reading progress: mark read, hide read, low-signal collapse, filters and `Next unread`. Watch still hides dispositions, batch triage, `Decide` and the deck.

## Large reviews

A pull request with 40 or more files, or 2,000 or more changed lines, switches the river to the large-review workflow:

- The overview states the facts plainly (`97 files`, `7,230 changed lines`) with one thick progress bar weighted by changed lines and a calm read count. There is no reading-time estimate.
- Files are split into 10-file chunks. The chunk rail shows each chunk's range, read count and changed lines; `Previous chunk` and `Next chunk` jump to the first unread file. `Next unread` and `Mark read and continue` sit in the overview, the diff footer and the phone dock.
- The file list sorts by impact first (open findings, then code and config, then larger changes; low-signal docs, tests, lockfiles and generated files last). It can also use patch order. A type filter covers code and config, files with findings, code, tests, docs, config, lockfiles and generated files. Low-signal files are collapsed by default but stay reachable by search or the `Show low-signal` toggle.
- File rows are full-width, two-line rows: filename, directory and aligned `+added -deleted` counts with a portal tooltip for the full path. Selection is `bg-surface-hover` with a 2px inset ink edge, never a thick outline. The keyboard focus ring is an inset 2px ink ring on the file button; pointer focus shows no ring.
- The `Current` river remains for smaller reviews and the phone `RiverBank`.

## Motion

There is exactly one ambient moment: on load, the current fills left to right and the patches drop in. Everything else moves only when a person acts: a segment fills when reviewed, a patch hollows when settled, a dialog pops. Respect `prefers-reduced-motion`.

## Copy

- Name actions by their outcome ("Preview GitHub review", "Mark reviewed", "Dismiss"), and have the toast echo the same verb ("Dismissed: ...").
- Empty and error states say what happened and the nearest recovery. Example: "No files changed since your last pass. Turn off the filter to see all 7."
- Label sample data in the UI, and keep "Shadow mode: nothing posts to GitHub" visible wherever publishing could be implied.

## Phones

A phone is not a narrow desktop. Below `lg` the desk changes shape:

- **The dock** (`#dock` in `AppShell`) holds the one next step, chosen from the state, with Files on the left and Decide on the right. Never stack action buttons at the top of a phone screen.
- **Rails become sheets.** `SheetContent` is a side panel on wide screens and rises from the bottom below `sm`, with a handle that drags down to close. Use it for every secondary surface.
- **The river has a lens.** On a narrow river the selected file widens until its name fits. A finger can drag along it: the tip names what is under the finger, and letting go opens it.
- **Files are the river running down the page** (`RiverBank`), each stretch as tall as its change.
- **Swiping the diff** moves between files. Every swipe also has a button.
- Code runs edge to edge (`.panel-bleed`). The other pages get a tab bar with four pages and More.
- Controls are at least 40px tall below `sm`, and inputs use 16px text so iOS does not zoom.

## Decide

`Deck` shows one finding at a time with its code. Right accepts, left dismisses, up resolves, down puts it last, `z` undoes. Every decision saves at once and offers undo in place of a confirm dialog. The same deck opens on desktop with `t`.

## Building blocks in web/src

| Need | Use |
| --- | --- |
| Ribbon, mini ribbon, patch mark | `Current`, `MiniCurrent`, `RiverBank`, `PatchGlyph`, `patchTone` in `web/src/components/Current.tsx` |
| Large-review chunks, file types, impact order, progress | `reviewFiles.ts`, `LargeReviewOverview.tsx`, `FilesPane.tsx` in `web/src/pages/reviewdesk/` |
| Provider marks, branding and cost formatting | `ProviderLogo.tsx`, `ModelIcon.tsx`, `lib/providerDisplay.ts`, `web/scripts/sync_brand_icons.mjs`, and local SVGs in `web/public/brand/{providers,models}/` |
| Provider operations UI | `ProvidersSection.tsx` (overview plates, operator ENV card and ordered fallback chain, managed cards, searchable presets, fallback rules, failover triggers) + `BudgetSection.tsx` |
| Connections and provider stats rail | `ConnectionsStatsRail` in `OverviewPage.tsx` (active provider/fallbacks, forge connections, calls/tokens/success/cost) |
| One finding at a time | `Deck` in `web/src/components/Deck.tsx` |
| Page title with its sentence, panel head, segmented control, bars, empty state | `web/src/components/Page.tsx` |
| What a run means, in words | `describeRun` in `web/src/lib/verdict.ts`. Never write a verdict sentence by hand |
| Which inbox lane, and the rail count | `laneOf` in `web/src/lib/verdict.ts` |
| Severity, decision, access, risk | `web/src/components/StatusBadges.tsx` |
| Server reasons shown as copy | `asSentence` in `web/src/lib/utils.ts` |

Every view covers: loading, empty, failed or denied, and its real content. The desk also covers pending, incomplete, failed, historical and clean. The primary button follows the state: "Decide" while findings are open, "Preview comment" once none are, "Run again" on a failed or incomplete run.

Before calling a UI change done, run `web/scripts/qa_browser.sh`, `web/scripts/qa_local_mode.sh` and `web/scripts/qa_large_review.sh`, and look at 1440, 390 and 320 px in both themes.

## GitHub review output

Published GitHub review bodies and inline comments follow the same rules without custom CSS or images: a plain conclusion and reviewed short SHA first, one native callout whose color is the review state, findings next, then a change map grouped by area with native GFM tables and collapsible `details` for drilldown. Merge risk, coverage and lines changed are short text bars that always sit beside their numbers; solid is analyzed and hatched is not. Severity keeps its shape and word (`◆` error, `▲` warning, `●` info). With operator-hosted artwork, [charts](GITHUB.md#optional-charts) replace the bars: the river rises with merge risk, stones show coverage, a scorecard of round charts gives the exact numbers, and the current runs above the change table with amber patches at open findings. A collapsed JSON [agent view](GITHUB.md#agent-view) repeats the review for coding agents. Findings carry safe pinned source links, a short code excerpt for the worst errors, exact one-click fixes that a person commits, and only supported commands; they never imply approval, merge, automatic fixes, test results or model claims. With images disabled the body stays complete and intentional. Optional hero artwork uses the approved otter mark and amber diff patch at 360px width, with one scene each for clean, open findings and incomplete coverage, from an operator-controlled public static URL only. The exact presentation and preview integration contract are in [GitHub review presentation](GITHUB.md#review-presentation-and-preview-contract), and asset setup is in [assets/README.md](../assets/README.md#review-hero-artwork).

## Anti-patterns that read as generic

- Identical rounded cards with the same soft shadow.
- Pill soup: more than two pills in a header.
- Gradient washes.
- Amber used as decoration.
- Cream with a serif display.
- Mono used for non-code labels.
- Numbered `01 / 02` markers on content that is not a sequence.
