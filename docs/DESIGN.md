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

The values live in `web/src/index.css`. Read them there, and use the Tailwind names below instead of raw hex. Light is "Daylight shoal", dark is "Night river".

| Token | Light | Dark | Role |
| --- | --- | --- | --- |
| `canvas` | `#E6E7DA` | `#0A0C08` | Page background. Warm stone with a faint survey contour overlay |
| `surface` | `#F8F5E8` | `#13160E` | Panels (`.panel`) and plates (`.plate`) |
| `surface-elevated` | `#FDFBF2` | `#1A1D13` | Lit top edge of plates and popovers |
| `surface-inset` | `#EDEADD` | `#191C13` | Wells, tab tracks, hunk headers |
| `ink` / `ink-muted` / `ink-subtle` | | | Three text tiers, all at least 4.5:1 on canvas and surface |
| `line` / `line-strong` | | | Borders and hairlines |
| `amber-brand` / `amber-ink` / `amber-soft` | `#FFB24E` | `#FFB24E` | A human is needed here |
| `river` / `river-soft` / `river-border` | `#2F6B5F` | `#7FC4AE` | Data curves, secondary instrument accent |
| `add-ink`, `ok` | `#1F6340` | | Additions, clean |
| `del-ink`, `danger` | `#982239` | | Deletions, errors |
| `--seg-done`, `--hatch` | | | Read fill, not checked |

The light greens and roses are darker than the prototype's because they must stay readable on the diff gutters. Recheck contrast on `add-gutter` and `del-gutter` before changing them.

- Amber never decorates. If nothing needs a person, there is no amber on screen.
- The primary button is River Ink, not amber. Amber belongs to attention, not to commerce.
- Radii follow depth: 16px panels/plates, 10px controls, 4-5px marks and segments. Panels carry a top-lit gradient and a soft ambient shadow; floating layers (dialogs, tooltips, toasts, mobile dock) use `--shadow-pop`.
- `.plate`, `.plate-attn`, `.plate-ok`, `.plate-danger` style metric/readout surfaces. `.stamp` + `.stamp-{ok,attn,danger,neutral,muted}` style compact ledger states. `.signal-banner` carries a striped amber edge. `.terminal-card` is the dark terminal deck. `.filter-console` is the unified filter bar.

## Type

- Self-hosted fonts in `web/public/fonts` (OFL): **Instrument Serif** for page titles, panel heads, dialog titles, and hero numerals; **Instrument Sans** variable for UI text; **JetBrains Mono** variable for code, data, and `.eyebrow` field labels. No external font fetch or CDN.
- `.eyebrow` is a 10px mono uppercase micro-label with wide tracking for readout fields and group headings; page titles never use eyebrow text above them.
- Scale: page title 48/400 serif (mobile 40), section title 24-30 serif, panel title 22 serif, body 13-14, meta 12, code 12.5 mono.
- Use sentence case for prose and actions. No middle-dot meta strings, no arrows appended to buttons unless provided by an icon.

## Severity and state

- Severity is always shape plus word plus color: error is a diamond, warning a triangle, info a dot. Color is never the only signal.
- Finding states are words (`Open`, `Accepted`, `Dismissed`, `Resolved`), not colored pills.
- Severity, human progress, CI status and AI coverage each keep their own channel (PRODUCT.md, Visual clarity requirements).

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
| One finding at a time | `Deck` in `web/src/components/Deck.tsx` |
| Page title with its sentence, panel head, segmented control, bars, empty state | `web/src/components/Page.tsx` |
| What a run means, in words | `describeRun` in `web/src/lib/verdict.ts`. Never write a verdict sentence by hand |
| Which inbox lane, and the rail count | `laneOf` in `web/src/lib/verdict.ts` |
| Severity, decision, access, risk | `web/src/components/StatusBadges.tsx` |
| Server reasons shown as copy | `asSentence` in `web/src/lib/utils.ts` |

Every view covers: loading, empty, failed or denied, and its real content. The desk also covers pending, incomplete, failed, historical and clean. The primary button follows the state: "Decide" while findings are open, "Preview comment" once none are, "Run again" on a failed or incomplete run.

Before calling a UI change done, run `web/scripts/qa_browser.sh` and `web/scripts/qa_local_mode.sh`, and look at 1440 and 390 px in both themes.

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
