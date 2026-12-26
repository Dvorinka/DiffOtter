package publish

import (
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// Deterministic output bounds. GitHub caps a review body at 65536 characters;
// the renderer stays below that and bounds every repeatable section so one
// oversized input can never produce an unbounded or unstable body.
const (
	maxBodyBytes       = 60000
	maxWalkthroughRows = 100
	maxFindingRows     = 100
	maxSkippedRows     = 50
	maxSubsystemRows   = 10
	maxInlineComments  = 50
	maxPreMergeRows    = 50
	maxInlineBodyBytes = 4000
)

const truncationNote = "\n\n[DiffOtter: output truncated at the deterministic size bound.]"
const inlineTruncationNote = "\n\n[DiffOtter: comment truncated at the deterministic size bound.]"

// ReviewBodyInput carries the stored facts for one run/snapshot publication.
// Every field is read-only input; the renderer never mutates it.
type ReviewBodyInput struct {
	Run      *store.Run
	Snapshot *store.Snapshot
	Repo     *store.Repository
	Findings []*store.Finding
	// Output optionally customizes sections, templates, tone notes and path
	// instructions. Nil preserves the default published body byte-for-byte.
	Output *policy.OutputPolicy
	// FinishingTouches optionally carries the computed finishing-touch recipe
	// results to render in the custom body. Nil preserves the placeholder
	// message when the section is enabled but no recipes are configured.
	FinishingTouches []review.FinishingTouchRecipe
	// DashboardURL is optional operator-configured API/dashboard base URL. When
	// set, the body includes a clearly labeled sign-in-required link; it is
	// never derived from request headers and public share links are not added.
	DashboardURL string
}

type rankedFinding struct {
	f    *store.Finding
	path string
	line int
}

// BuildReviewBody renders the deterministic PR review body shared by the
// publish coordinator (live review_comment and advisory_check) and the API
// preview handler, so a preview is byte-for-byte identical to what would be
// published for the same run, snapshot and findings. It also returns the
// inline review comments derived from the same findings.
//
// The body starts with a plain conclusion and reviewed short SHA, keeps risk
// and coverage gaps in one callout, lists findings before the change map, and
// groups that map by responsibility. The body embeds exactly one DiffOtter
// reconciliation marker, appended last. All untrusted text (finding messages,
// categories, paths, reasons) is escaped, every section is bounded and
// sorted, and no timestamps or map iteration order can leak into the output.
// An incomplete snapshot or non-completed run never renders as a clean
// summary or approval.
func BuildReviewBody(in ReviewBodyInput) (string, []forge.PullReviewComment) {
	if in.Output != nil && hasCustomRenderer(in.Output) {
		return buildCustomReviewBody(in)
	}
	run, snap, repo := in.Run, in.Snapshot, in.Repo
	complete := snap.Complete && run.State == review.StateCompleted
	parsed := patch.Parse(snap.Patch)

	var active []rankedFinding
	suppressed, dismissed := 0, 0
	sumFindings := make([]engine.SummaryFinding, 0, len(in.Findings))
	for _, f := range in.Findings {
		path, line := "", 0
		if len(f.Evidence) > 0 {
			path = f.Evidence[0].Path
			line = f.Evidence[0].StartLine
		}
		if f.Suppressed {
			suppressed++
			sumFindings = append(sumFindings, engine.SummaryFinding{
				Severity: f.Severity, Category: f.Category, Path: path, Suppressed: true,
			})
			continue
		}
		if f.Disposition == store.DispositionDismissed {
			dismissed++
			continue
		}
		active = append(active, rankedFinding{f: f, path: path, line: line})
		sumFindings = append(sumFindings, engine.SummaryFinding{
			Severity: f.Severity, Category: f.Category, Path: path,
		})
	}
	sort.Slice(active, func(i, j int) bool {
		a, b := active[i], active[j]
		if severityRank(a.f.Severity) != severityRank(b.f.Severity) {
			return severityRank(a.f.Severity) < severityRank(b.f.Severity)
		}
		if a.path != b.path {
			return a.path < b.path
		}
		if a.line != b.line {
			return a.line < b.line
		}
		if a.f.Category != b.f.Category {
			return a.f.Category < b.f.Category
		}
		if a.f.Message != b.f.Message {
			return a.f.Message < b.f.Message
		}
		return a.f.ID < b.f.ID
	})

	// active is worst-first, so the first open finding sets the severity.
	openActive := 0
	var openSeverity review.Severity
	for _, a := range active {
		if isOpen(a.f) {
			if openActive == 0 {
				openSeverity = a.f.Severity
			}
			openActive++
		}
	}

	sum := engine.SummarizeSnapshot(string(snap.ID), complete, snap.IncompleteReasons, parsed, sumFindings)
	fileCount := len(parsed)
	native := isGitHub(repo)
	coverageFull := coverageIsFull(run.Coverage, fileCount)

	var blocks blockBuilder
	if hero := heroBlockFromOutput(in.Output, heroStateFor(complete, coverageFull, openActive)); hero != "" {
		blocks.add(hero)
	}

	// Human conclusion and reviewed short SHA.
	repoName := escapeMarkdownText(repo.FullName)
	shortHead := safeCodeSpan(shortSHA(snap.Head), 24)
	var heading, lead string
	switch {
	case !complete:
		heading = "Review incomplete: findings and risk not assessed"
		lead = fmt.Sprintf("**%s PR #%d** at %s. Results were not assessed; this is not a clean review or approval.", repoName, snap.PullRequestNumber, shortHead)
	case openActive > 0:
		heading = fmt.Sprintf("Needs attention: %s", findingCountWord(openActive))
		lead = fmt.Sprintf("**%s PR #%d** at %s.", repoName, snap.PullRequestNumber, shortHead)
	case len(active) > 0:
		heading = fmt.Sprintf("No open findings; %s already decided", findingRecordWord(len(active)))
		lead = fmt.Sprintf("**%s PR #%d** at %s.", repoName, snap.PullRequestNumber, shortHead)
	case complete && run.Coverage != nil && coverageFull:
		heading = "No actionable findings in this review"
		lead = fmt.Sprintf("**%s PR #%d** at %s. Advisory only. DiffOtter does not approve or merge.", repoName, snap.PullRequestNumber, shortHead)
	case complete && run.Coverage != nil:
		heading = "Coverage incomplete: no actionable findings in analyzed files"
		lead = fmt.Sprintf("**%s PR #%d** at %s. Partial coverage is not a clean review or approval.", repoName, snap.PullRequestNumber, shortHead)
	default:
		heading = "Coverage unavailable: not a clean review"
		lead = fmt.Sprintf("**%s PR #%d** at %s. Unknown coverage is not a clean review or approval.", repoName, snap.PullRequestNumber, shortHead)
	}
	blocks.add(fmt.Sprintf("## %s\n\n%s", heading, lead))

	// One risk explanation based on stored signals.
	riskLine := "**Risk: not assessed.** Do not treat missing findings as a clean result."
	if complete {
		label := fmt.Sprintf("%s, score %d", escapeMarkdownText(capitalizeFirst(sum.RiskLevel)), sum.RiskScore)
		reasons := make([]string, 0, len(sum.RiskSignals))
		for _, sig := range sum.RiskSignals {
			reasons = append(reasons, sig.Title)
		}
		if run.MergeRisk != nil {
			label = fmt.Sprintf("%s (Level %d, score %d)", escapeMarkdownText(run.MergeRisk.LevelName), run.MergeRisk.Level, run.MergeRisk.Score)
			reasons = run.MergeRisk.Reasons
		}
		parts := make([]string, 0, maxRiskReasons)
		for i, reason := range reasons {
			if i >= maxRiskReasons {
				break
			}
			if clipped := strings.TrimRight(clippingEscaped(naturalizeCounts(reason), maxFieldReasonBytes), "."); clipped != "" {
				parts = append(parts, clipped)
			}
		}
		riskLine = fmt.Sprintf("**Risk: %s.**", label)
		if len(parts) > 0 {
			riskLine += " " + strings.Join(parts, "; ") + "."
		} else if run.MergeRisk == nil {
			riskLine += " No risk signals were recorded from the stored snapshot facts."
		}
	}

	var skippedSorted []review.SkippedFile
	if run.Coverage != nil {
		skippedSorted = append([]review.SkippedFile(nil), run.Coverage.Skipped...)
		sort.Slice(skippedSorted, func(i, j int) bool {
			if skippedSorted[i].Path != skippedSorted[j].Path {
				return skippedSorted[i].Path < skippedSorted[j].Path
			}
			return skippedSorted[i].Reason < skippedSorted[j].Reason
		})
	}
	testGap := ""
	if sum.CodeFilesChanged > 0 && sum.TestFilesChanged == 0 {
		testGap = fmt.Sprintf("**Test gap.** %s changed with no test file updates in this snapshot.", countWord(sum.CodeFilesChanged, "code file"))
	}
	coverageLine := ""
	if complete && coverageFull {
		coverageLine = fmt.Sprintf("**Coverage:** %d of %d files analyzed", run.Coverage.FilesAnalyzed, run.Coverage.FilesSeen)
		if sum.TestFilesChanged > 0 {
			coverageLine += fmt.Sprintf("; %s updated", countWord(sum.TestFilesChanged, "test file"))
		}
		coverageLine += "."
	}

	// Everything a person must weigh sits in one callout, so its color is the
	// state of the review. A clean, fully covered review has no callout.
	if !complete || openActive > 0 || !coverageFull {
		notes := []string{riskLine}
		if !complete {
			notes = append(notes, incompleteNote(snap, run, len(active)))
		}
		if coverageLine == "" {
			notes = append(notes, coverageGapNote(run.Coverage, skippedSorted))
		}
		notes = append(notes, testGap)
		blocks.add(renderCallout(calloutKind(complete, coverageFull, openSeverity), native, notes))
		blocks.add(coverageLine)
	} else {
		blocks.add(riskLine)
		blocks.add(coverageLine)
		blocks.add(renderCallout("NOTE", native, []string{testGap}))
	}

	// Findings come first after the conclusion. Incomplete runs never present
	// stored findings as assessed.
	if complete && len(active) > 0 {
		blocks.add("## Findings\n\nRun `/diffotter explain <id>` with any finding ID for its stored evidence. Findings are advisory; DiffOtter never approves or merges.")
		visible := min(len(active), maxCompactVisibleRows)
		snippets := 0
		for i, a := range active[:visible] {
			snippet := ""
			if out := in.Output; snippets < maxCodeContexts && a.f.Severity == review.SeverityError && isOpen(a.f) && (out == nil || out.Appearance.ShowCodeContext()) {
				if snippet = codeContext(parsed, a.f); snippet != "" {
					snippets++
				}
			}
			blocks.add(renderFindingBlock(i+1, a.f, repo, snap, snippet))
		}
		if len(active) > visible {
			var more strings.Builder
			fmt.Fprintf(&more, "<details>\n<summary>More findings (%d)</summary>\n\n", len(active)-visible)
			listed := visible
			for _, a := range active[visible:] {
				if listed >= maxFindingRows {
					break
				}
				listed++
				more.WriteString("- " + renderCompactFinding(a.f, repo, snap) + "\n")
			}
			if len(active) > listed {
				fmt.Fprintf(&more, "- ... and %s not listed (row bound %d).\n", countWord(len(active)-listed, "more finding"), maxFindingRows)
			}
			more.WriteString("</details>")
			blocks.add(more.String())
		}
	}
	if complete && (suppressed > 0 || dismissed > 0) {
		var parts []string
		if suppressed > 0 {
			parts = append(parts, countWord(suppressed, "finding")+" suppressed by policy")
		}
		if dismissed > 0 {
			parts = append(parts, countWord(dismissed, "finding")+" dismissed by a reviewer")
		}
		blocks.add(strings.Join(parts, "; ") + ".")
	}

	if len(run.PreMergeChecks) > 0 {
		blocks.add(renderPreMergeChecks(run.PreMergeChecks))
	}

	// Change map grouped by responsibility with factual counts and filenames.
	layers := []review.ChangeLayer{}
	if sum.ChangeStack != nil {
		layers = sum.ChangeStack.Layers
	}
	if fileCount == 0 && len(layers) == 0 {
		blocks.add("## What changed\n\nNo file changes are visible in this snapshot.")
	} else {
		blocks.add(renderChangeMap(layers, fileCount, sum.TotalAdded, sum.TotalDeleted))
		blocks.add(renderFileScope(layers, fileCount, snap, run))
	}
	if len(skippedSorted) > maxCompactSkippedShow {
		var sd strings.Builder
		fmt.Fprintf(&sd, "<details>\n<summary>Skipped files (%d, not analyzed)</summary>\n\n", len(skippedSorted))
		listed := 0
		for _, sf := range skippedSorted {
			if listed >= maxSkippedRows {
				break
			}
			listed++
			fmt.Fprintf(&sd, "- %s: %s\n", safeCodeSpan(sf.Path, maxFieldPathBytes), clippingEscaped(sf.Reason, maxFieldReasonBytes))
		}
		if len(skippedSorted) > listed {
			fmt.Fprintf(&sd, "- ... and %s not listed (row bound %d).\n", countWord(len(skippedSorted)-listed, "more skipped file"), maxSkippedRows)
		}
		sd.WriteString("</details>")
		blocks.add(sd.String())
	}

	// Identity and policy details keep full hashes out of the busy top and
	// preserve exact revision facts for audit.
	var identity strings.Builder
	identity.WriteString("<details>\n<summary>Review identity and policy</summary>\n\n")
	fmt.Fprintf(&identity, "- Base: %s\n", safeCodeSpan(snap.Base, 80))
	fmt.Fprintf(&identity, "- Head: %s (reviewed)\n", safeCodeSpan(snap.Head, 80))
	verdictText := safeCodeSpan(string(run.Verdict), 40)
	if !complete {
		verdictText = "not assessed (run incomplete)"
	} else if run.Verdict == review.VerdictClean && !coverageFull {
		verdictText = "withheld because coverage is partial, not a clean review"
		if run.Coverage == nil {
			verdictText = "withheld because coverage is unavailable, not a clean review"
		}
	}
	fmt.Fprintf(&identity, "- Run: %s, verdict %s\n", safeCodeSpan(string(run.State), 40), verdictText)
	fmt.Fprintf(&identity, "- Policy: %s", safeCodeSpan(run.PolicyRevision, 120))
	if strings.TrimSpace(run.PolicySource) != "" {
		fmt.Fprintf(&identity, " (%s)", escapeMarkdownText(run.PolicySource))
	}
	identity.WriteString("\n</details>")
	blocks.add(identity.String())

	if link := dashboardLink(in.DashboardURL); link != "" {
		blocks.add("Review details (sign-in required): " + link)
	}

	// Inline comments follow the same sorted order as the active findings.
	var comments []forge.PullReviewComment
	if complete {
		for _, a := range active {
			if len(comments) >= maxInlineComments {
				break
			}
			f := a.f
			if len(f.Evidence) == 0 || f.Evidence[0].StartLine <= 0 {
				continue
			}
			ev := f.Evidence[0]
			side := "RIGHT"
			if ev.Side == review.SideOld {
				side = "LEFT"
			}
			comments = append(comments, forge.PullReviewComment{
				Path: ev.Path,
				Line: ev.StartLine,
				Side: side,
				Body: defaultInlineComment(repo, snap, f, inlineFix(in, parsed, f)),
			})
		}
	}

	marker := forge.PublishMarker(string(run.ID), snap.Head)
	return assembleBlocks(blocks.blocks, marker, maxBodyBytes), comments
}

func coverageIsFull(cov *review.Coverage, fileCount int) bool {
	return cov != nil && cov.FilesAnalyzed == cov.FilesSeen && len(cov.Skipped) == 0 && cov.FilesSeen >= fileCount
}

func findingCountWord(n int) string {
	if n == 1 {
		return "1 open finding"
	}
	return fmt.Sprintf("%d open findings", n)
}

func findingRecordWord(n int) string {
	if n == 1 {
		return "1 recorded finding"
	}
	return fmt.Sprintf("%d recorded findings", n)
}

func countWord(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func renderChangeMap(layers []review.ChangeLayer, fileCount, added, deleted int) string {
	var b strings.Builder
	b.WriteString("## What changed\n\n")
	changeParts := make([]string, 0, 2)
	if added > 0 {
		changeParts = append(changeParts, fmt.Sprintf("+%d", added))
	}
	if deleted > 0 {
		changeParts = append(changeParts, fmt.Sprintf("-%d", deleted))
	}
	line := fmt.Sprintf("**%s changed", countWord(fileCount, "file"))
	if len(changeParts) > 0 {
		line += ", " + strings.Join(changeParts, " / ")
	}
	line += fmt.Sprintf(" across %s.**", countWord(len(layers), "area"))
	b.WriteString(line + "\n\n")
	if len(layers) == 0 {
		b.WriteString("No file changes are visible in this snapshot.\n")
		return b.String()
	}
	b.WriteString("| Area | Change | Files |\n")
	b.WriteString("| --- | --- | --- |\n")
	for _, layer := range layers {
		change := countWord(layer.FileCount, "file")
		if layer.Added > 0 || layer.Deleted > 0 {
			parts := make([]string, 0, 2)
			if layer.Added > 0 {
				parts = append(parts, fmt.Sprintf("+%d", layer.Added))
			}
			if layer.Deleted > 0 {
				parts = append(parts, fmt.Sprintf("-%d", layer.Deleted))
			}
			change += ", " + strings.Join(parts, " / ")
		}
		signals := []string{change}
		if layer.FindingCount > 0 {
			signals = append(signals, findingWord(layer.FindingCount))
		}
		tests, migrations, sensitive, binaries := 0, 0, 0, 0
		for _, f := range layer.Files {
			if f.Test {
				tests++
			}
			if f.Migration {
				migrations++
			}
			if f.Sensitive {
				sensitive++
			}
			if f.Binary {
				binaries++
			}
		}
		// The Tests area already says so in its name.
		if tests > 0 && tests < layer.FileCount {
			signals = append(signals, countWord(tests, "test file"))
		}
		if migrations > 0 {
			signals = append(signals, countWord(migrations, "migration file"))
		}
		if sensitive > 0 {
			signals = append(signals, countWord(sensitive, "sensitive path"))
		}
		if binaries > 0 {
			signals = append(signals, countWord(binaries, "binary file"))
		}
		var names []string
		shown := layer.Files
		if len(shown) > maxTableFilesPerRow {
			shown = shown[:maxTableFilesPerRow]
		}
		for _, f := range shown {
			names = append(names, safeTableCodeSpan(path.Base(f.Path), maxTablePathBytes))
		}
		if layer.FileCount > len(shown) {
			names = append(names, fmt.Sprintf("+%d more", layer.FileCount-len(shown)))
		}
		if len(names) == 0 {
			names = append(names, "-")
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n",
			escapeMarkdownText(layer.Title), strings.Join(signals, ", "), strings.Join(names, ", "))
	}
	return strings.TrimRight(b.String(), "\n")
}

func findingWord(n int) string {
	if n == 1 {
		return "1 finding"
	}
	return fmt.Sprintf("%d findings", n)
}

func renderFileScope(layers []review.ChangeLayer, fileCount int, snap *store.Snapshot, run *store.Run) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<details>\n<summary>Files and review scope (%s)</summary>\n\n", countWord(fileCount, "file"))
	fmt.Fprintf(&b, "Compared %s to %s. ", safeCodeSpan(shortSHA(snap.Base), 24), safeCodeSpan(shortSHA(snap.Head), 24))
	if run.Coverage == nil {
		b.WriteString("Coverage is unavailable for this run.")
	} else if len(run.Coverage.Skipped) > 0 {
		fmt.Fprintf(&b, "%d of %d files analyzed, %d skipped.", run.Coverage.FilesAnalyzed, run.Coverage.FilesSeen, len(run.Coverage.Skipped))
	} else {
		fmt.Fprintf(&b, "%d of %d files analyzed.", run.Coverage.FilesAnalyzed, run.Coverage.FilesSeen)
	}
	b.WriteString("\n\n")
	listed := 0
	for _, layer := range layers {
		if listed >= maxWalkthroughRows {
			break
		}
		fmt.Fprintf(&b, "**%s**\n\n", escapeMarkdownText(layer.Title))
		for _, f := range layer.Files {
			if listed >= maxWalkthroughRows {
				break
			}
			listed++
			changeParts := make([]string, 0, 2)
			if f.Added > 0 {
				changeParts = append(changeParts, fmt.Sprintf("+%d", f.Added))
			}
			if f.Deleted > 0 {
				changeParts = append(changeParts, fmt.Sprintf("-%d", f.Deleted))
			}
			meta := escapeMarkdownText(f.Status)
			if len(changeParts) > 0 {
				meta += ", " + strings.Join(changeParts, " / ")
			}
			if f.FindingCount > 0 {
				meta += ", " + findingWord(f.FindingCount)
			}
			var markers []string
			if f.Test {
				markers = append(markers, "test")
			}
			if f.Sensitive {
				markers = append(markers, "sensitive")
			}
			if f.Migration {
				markers = append(markers, "migration")
			}
			if f.Binary {
				markers = append(markers, "binary")
			}
			line := fmt.Sprintf("- %s (%s)", safeCodeSpan(f.Path, maxFieldPathBytes), meta)
			if len(markers) > 0 {
				line += " [" + strings.Join(markers, ", ") + "]"
			}
			b.WriteString(line + "\n")
		}
		b.WriteString("\n")
	}
	if listed < fileCount {
		fmt.Fprintf(&b, "- ... and %s not listed (row bound %d).\n\n", countWord(fileCount-listed, "more file"), maxWalkthroughRows)
	}
	b.WriteString("</details>")
	return b.String()
}

// renderFindingBlock renders one finding as a located heading and its message.
// snippet is an optional fenced excerpt of the reviewed diff.
func renderFindingBlock(index int, f *store.Finding, repo *store.Repository, snap *store.Snapshot, snippet string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### %d. %s in %s", index, severityWord(f.Severity), clippingEscaped(f.Category, maxFieldCategoryBytes))
	var facts []string
	if id := safeFindingID(f.ID); id != "" {
		facts = append(facts, "`"+id+"`")
	}
	if len(f.Evidence) == 0 {
		facts = append(facts, "no line anchor stored")
	} else {
		fmt.Fprintf(&b, " at %s", linkedAnchor(repo, snap, f.Evidence[0]))
		if f.Evidence[0].Side == review.SideOld {
			facts = append(facts, "old side")
		}
	}
	fmt.Fprintf(&b, "\n\n%s", clippingEscaped(f.Message, maxFieldMessageBytes))
	if len(facts) > 0 {
		fmt.Fprintf(&b, " (%s)", strings.Join(facts, ", "))
	}
	for _, extra := range []string{alsoCited(repo, snap, f), dispositionLine(f), snippet} {
		if extra != "" {
			b.WriteString("\n\n" + extra)
		}
	}
	if len(f.Suggestions) > 0 {
		suggestion := f.Suggestions[0]
		fmt.Fprintf(&b, "\n\n<details>\n<summary>Suggested fix: %s</summary>\n\n", clippingEscaped(suggestion.Title, 160))
		if strings.TrimSpace(suggestion.Summary) != "" {
			b.WriteString(clippingEscaped(suggestion.Summary, maxFieldReasonBytes) + "\n\n")
		}
		b.WriteString(fencedCodeBlock("diff", suggestion.Diff, maxFieldDiffBytes))
		b.WriteString("\n</details>")
		if len(f.Suggestions) > 1 {
			fmt.Fprintf(&b, "\n\nThe Review Desk lists %s.", countWord(len(f.Suggestions)-1, "more suggestion"))
		}
	}
	return b.String()
}

func renderCompactFinding(f *store.Finding, repo *store.Repository, snap *store.Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%s in %s", severityWord(f.Severity), clippingEscaped(f.Category, 100))
	if id := safeFindingID(f.ID); id != "" {
		fmt.Fprintf(&b, " (`%s`)", id)
	}
	fmt.Fprintf(&b, ":** %s", strings.TrimRight(clippingEscaped(f.Message, 240), ".! "))
	if len(f.Evidence) > 0 {
		ev := f.Evidence[0]
		if ev.Path != "" && ev.StartLine > 0 {
			fmt.Fprintf(&b, " at %s", safeCodeSpan(fmt.Sprintf("%s:%d", ev.Path, ev.StartLine), 180))
			if link := sourceLink(repo, snap, ev); link != "" {
				fmt.Fprintf(&b, " ([open line](<%s>))", link)
			}
		}
	}
	out := strings.TrimRight(b.String(), ".! ")
	return out + "."
}

// defaultInlineComment renders a targeted inline review comment. The comment
// already sits on the cited line, so it does not repeat the anchor. fix is an
// optional committable suggestion block and is dropped whole rather than cut.
func defaultInlineComment(repo *store.Repository, snap *store.Snapshot, f *store.Finding, fix string) string {
	parts := []string{
		fmt.Sprintf("**%s in %s:** %s", severityWord(f.Severity), clippingEscaped(f.Category, maxFieldCategoryBytes), clippingEscaped(f.Message, maxFieldMessageBytes)),
		alsoCited(repo, snap, f),
		dispositionLine(f),
	}
	if fix != "" {
		parts = append(parts, fix)
	} else if len(f.Suggestions) > 0 {
		parts = append(parts, "A suggested fix is stored in the Review Desk. Apply it by hand only if it fits.")
	}
	footer := "Advisory only. DiffOtter does not approve or merge."
	if id := safeFindingID(f.ID); id != "" {
		footer = fmt.Sprintf("Run `/diffotter explain %s` for the stored evidence. ", id) + footer
	}
	parts = append(parts, footer)
	var blocks blockBuilder
	for _, part := range parts {
		blocks.add(part)
	}
	out := strings.Join(blocks.blocks, "\n\n")
	if len(out) <= maxInlineBodyBytes {
		return out
	}
	if fix != "" {
		return defaultInlineComment(repo, snap, f, "")
	}
	return truncateMarkdownSafe(out, maxInlineBodyBytes-len(inlineTruncationNote)) + inlineTruncationNote
}

// severityRank orders errors before warnings before info for deterministic
// finding sorting.
func severityRank(s review.Severity) int {
	switch s {
	case review.SeverityError:
		return 0
	case review.SeverityWarning:
		return 1
	default:
		return 2
	}
}

// dashboardLink validates the operator-configured dashboard base URL before it
// is placed in a Markdown PR body. Only http(s) origins/URLs without query,
// credentials or unsafe characters are accepted; anything else is omitted.
func dashboardLink(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, " \t\r\n<>\"`") {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ""
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ""
	}
	return strings.TrimRight(raw, "/")
}

func shortSHA(sha string) string {
	return sha[:min(12, len(sha))]
}

// neutralizeComments removes HTML comment openers from untrusted text so a
// finding message or path can never forge a DiffOtter reconciliation marker.
func neutralizeComments(s string) string {
	return strings.ReplaceAll(s, "<!--", "&lt;!--")
}

// truncateUTF8 cuts s to at most max bytes without splitting a UTF-8 rune.
func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 0 {
		return ""
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
