package publish

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// buildCustomReviewBody renders opt-in customizable PR output. It is only
// called when ReviewBodyInput.Output is non-nil, so the default body path is
// untouched. All stored facts remain bounded and escaped; templates only
// substitute documented placeholders and never execute code.
func buildCustomReviewBody(in ReviewBodyInput) (string, []forge.PullReviewComment) {
	run, snap, repo, out := in.Run, in.Snapshot, in.Repo, in.Output
	flags := out.EffectiveSections()
	complete := snap.Complete && run.State == review.StateCompleted
	parsed := patch.Parse(snap.Patch)

	type rankedFinding struct {
		f    *store.Finding
		path string
		line int
	}
	var active []rankedFinding
	suppressed, dismissed := 0, 0
	sumFindings := make([]engine.SummaryFinding, 0, len(in.Findings))
	for _, f := range in.Findings {
		p, line := "", 0
		if len(f.Evidence) > 0 {
			p = f.Evidence[0].Path
			line = f.Evidence[0].StartLine
		}
		if f.Suppressed {
			suppressed++
			if complete {
				sumFindings = append(sumFindings, engine.SummaryFinding{Severity: f.Severity, Category: f.Category, Path: p, Suppressed: true})
			}
			continue
		}
		if f.Disposition == store.DispositionDismissed {
			dismissed++
			continue
		}
		if !complete {
			continue
		}
		active = append(active, rankedFinding{f: f, path: p, line: line})
		sumFindings = append(sumFindings, engine.SummaryFinding{Severity: f.Severity, Category: f.Category, Path: p})
	}
	sort.Slice(active, func(i, j int) bool {
		a, b := active[i], active[j]
		if a.path != b.path {
			return a.path < b.path
		}
		if a.line != b.line {
			return a.line < b.line
		}
		if severityRank(a.f.Severity) != severityRank(b.f.Severity) {
			return severityRank(a.f.Severity) < severityRank(b.f.Severity)
		}
		if a.f.Category != b.f.Category {
			return a.f.Category < b.f.Category
		}
		if a.f.Message != b.f.Message {
			return a.f.Message < b.f.Message
		}
		return a.f.ID < b.f.ID
	})
	findingByPath := map[string]int{}
	for _, a := range active {
		if a.path != "" {
			findingByPath[a.path]++
		}
	}
	sum := engine.SummarizeSnapshot(string(snap.ID), complete, snap.IncompleteReasons, parsed, sumFindings)

	// Inline comments follow findings order; disabled findings omit comments,
	// and incomplete runs never render inline comments as assessed findings.
	var comments []forge.PullReviewComment
	if flags.Findings && complete {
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
			var commentBody string
			if strings.TrimSpace(out.InlineCommentTemplate) == "" {
				commentBody = defaultInlineComment(repo, snap, f, inlineFix(in, parsed, f), labelsFromOutput(out).prefix(in, parsed, f, ""))
			} else {
				commentBody = formatInlineComment(out.InlineCommentTemplate, f, ev, side)
			}
			comments = append(comments, forge.PullReviewComment{
				Path: ev.Path, Line: ev.StartLine, Side: side, Body: commentBody,
			})
		}
	}

	var b strings.Builder
	openFindings := 0
	for _, a := range active {
		if isOpen(a.f) {
			openFindings++
		}
	}
	if hero := heroBlockFromOutput(out, heroStateFor(complete, coverageIsFull(run.Coverage, len(parsed)), openFindings)); hero != "" {
		b.WriteString(hero)
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(out.PRMessageTemplate) != "" {
		values := map[string]string{
			"repo":            repo.FullName,
			"pull_number":     strconv.FormatInt(snap.PullRequestNumber, 10),
			"base_sha":        snap.Base,
			"head_sha":        snap.Head,
			"state":           string(run.State),
			"verdict":         string(run.Verdict),
			"risk_level":      sum.RiskLevel,
			"risk_score":      strconv.Itoa(sum.RiskScore),
			"policy_revision": run.PolicyRevision,
			"finding_count":   strconv.Itoa(len(active)),
			"inline_count":    strconv.Itoa(len(comments)),
		}
		if !complete {
			values["risk_level"] = "not assessed"
			values["risk_score"] = "unavailable"
			values["verdict"] = "not assessed"
		}
		b.WriteString(renderBoundedTemplate(out.PRMessageTemplate, policy.PRTemplatePlaceholderNames, values, 4000))
		b.WriteString("\n\n")
	} else {
		fmt.Fprintf(&b, "DiffOtter review for %s PR #%d (head %s)\n", escapeMarkdownText(repo.FullName), snap.PullRequestNumber, shortSHA(snap.Head))
	}

	if !complete {
		b.WriteString("\n> **Incomplete run:** ")
		fmt.Fprintf(&b, "snapshot complete=%t, run state=%s. This body is not a clean summary and publication is refused.\n", snap.Complete, run.State)
		for _, reason := range snap.IncompleteReasons {
			fmt.Fprintf(&b, "> - Snapshot incomplete reason: %s\n", escapeMarkdownText(reason))
		}
		for _, reason := range run.IncompleteReasons {
			fmt.Fprintf(&b, "> - Run incomplete reason: %s\n", escapeMarkdownText(reason))
		}
	}
	if out.Tone != "" || out.Language != "" || out.FormattingNotes != "" {
		b.WriteString("\n## Review guidance\n")
		if out.Tone != "" {
			fmt.Fprintf(&b, "- Tone: %s\n", escapeMarkdownText(out.Tone))
		}
		if out.Language != "" {
			fmt.Fprintf(&b, "- Language: %s\n", escapeMarkdownText(out.Language))
		}
		if out.FormattingNotes != "" {
			fmt.Fprintf(&b, "- Formatting notes: %s\n", escapeMarkdownText(out.FormattingNotes))
		}
	}
	if link := dashboardLink(in.DashboardURL); link != "" {
		fmt.Fprintf(&b, "\nReview details (sign-in required): %s\n", link)
	}

	if flags.Summary {
		b.WriteString("\n## Summary\n")
		verdict := escapeMarkdownText(string(run.Verdict))
		if !complete {
			verdict = "not assessed (run incomplete)"
		}
		fmt.Fprintf(&b, "- State: %s | Verdict: %s | Policy: %s", escapeMarkdownText(string(run.State)), verdict, escapeMarkdownText(run.PolicyRevision))
		if strings.TrimSpace(run.PolicySource) != "" {
			fmt.Fprintf(&b, " (%s)", escapeMarkdownText(run.PolicySource))
		}
		b.WriteString("\n")
		fmt.Fprintf(&b, "- Base: %s | Head: %s\n", review.MDCode(snap.Base), review.MDCode(snap.Head))
		fmt.Fprintf(&b, "- Changes: %s (+%d / -%d), %s, %s\n",
			countWord(len(parsed), "file"), sum.TotalAdded, sum.TotalDeleted,
			countWord(sum.CodeFilesChanged, "code file"), countWord(sum.TestFilesChanged, "test file"))
		if len(sum.Subsystems) > 0 {
			parts := make([]string, 0, maxSubsystemRows)
			for i, g := range sum.Subsystems {
				if i >= maxSubsystemRows {
					break
				}
				parts = append(parts, fmt.Sprintf("%s (%s, %s)", escapeMarkdownText(g.Name), countWord(len(g.Files), "file"), findingWord(g.FindingCount)))
			}
			fmt.Fprintf(&b, "- Subsystems: %s\n", strings.Join(parts, "; "))
		}
	}

	if flags.Walkthrough {
		b.WriteString("\n## Walkthrough\n")
		rows := make([]struct {
			path     string
			status   string
			added    int
			deleted  int
			findings int
			markers  []string
		}, 0, len(parsed))
		for _, pf := range parsed {
			p := pf.Path
			status := "modified"
			switch {
			case pf.Binary:
				status = "binary"
			case pf.Path == "" && pf.OldPath != "":
				p = pf.OldPath
				status = "deleted"
			case pf.OldPath == "" && pf.Path != "":
				status = "added"
			case pf.Path != pf.OldPath:
				status = "renamed"
			}
			if p == "" {
				continue
			}
			var markers []string
			if pf.Binary {
				markers = append(markers, "binary")
			} else {
				if engine.IsTestPath(p) {
					markers = append(markers, "test")
				}
				if engine.IsSensitivePath(p) {
					markers = append(markers, "sensitive")
				}
				if engine.IsMigrationPath(p) {
					markers = append(markers, "migration")
				}
			}
			rows = append(rows, struct {
				path     string
				status   string
				added    int
				deleted  int
				findings int
				markers  []string
			}{p, status, len(pf.Added), pf.Deleted, findingByPath[p], markers})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].path < rows[j].path })
		if len(rows) == 0 {
			b.WriteString("No file changes are visible in this snapshot.\n")
		}
		for i, row := range rows {
			if i >= maxWalkthroughRows {
				fmt.Fprintf(&b, "- ... and %s not listed (row bound %d).\n", countWord(len(rows)-maxWalkthroughRows, "more file"), maxWalkthroughRows)
				break
			}
			fmt.Fprintf(&b, "- %s: %s, +%d/-%d, %s", review.MDCode(neutralizeComments(row.path)), row.status, row.added, row.deleted, findingWord(row.findings))
			if len(row.markers) > 0 {
				fmt.Fprintf(&b, " [%s]", strings.Join(row.markers, ", "))
			}
			b.WriteString("\n")
		}
	}

	if flags.MergeRisk {
		b.WriteString("\n## Merge risk\n")
		if !complete {
			b.WriteString("- Risk: not assessed (incomplete snapshot or run)\n")
		} else if run.MergeRisk != nil {
			fmt.Fprintf(&b, "- Level: %d (%s) (score %d)\n", run.MergeRisk.Level, escapeMarkdownText(run.MergeRisk.LevelName), run.MergeRisk.Score)
			if len(run.MergeRisk.Reasons) > 0 {
				reasons := make([]string, 0, len(run.MergeRisk.Reasons))
				for _, reason := range run.MergeRisk.Reasons {
					reasons = append(reasons, escapeMarkdownText(naturalizeCounts(reason)))
				}
				fmt.Fprintf(&b, "- Reasons: %s\n", strings.Join(reasons, "; "))
			}
		} else {
			fmt.Fprintf(&b, "- Level: %s (score %d)\n", escapeMarkdownText(sum.RiskLevel), sum.RiskScore)
			if len(sum.RiskSignals) > 0 {
				reasons := make([]string, 0, len(sum.RiskSignals))
				for _, sig := range sum.RiskSignals {
					reasons = append(reasons, escapeMarkdownText(sig.Title))
				}
				fmt.Fprintf(&b, "- Reasons: %s\n", strings.Join(reasons, "; "))
			}
		}
	}

	if flags.PreMergeChecks {
		b.WriteString("\n## Pre-merge checks\n")
		if len(run.PreMergeChecks) > 0 {
			listed := 0
			for _, c := range run.PreMergeChecks {
				if listed >= maxPreMergeRows {
					break
				}
				listed++
				fmt.Fprintf(&b, "- [%s] %s (mode %s): %s", escapeMarkdownText(c.Status), escapeMarkdownText(c.Title), escapeMarkdownText(c.Mode), escapeMarkdownText(c.Detail))
				if c.Ignored != nil {
					fmt.Fprintf(&b, " (ignored by %s: %s)", escapeMarkdownText(c.Ignored.Actor), escapeMarkdownText(c.Ignored.Reason))
				}
				b.WriteString("\n")
			}
			if len(run.PreMergeChecks) > listed {
				fmt.Fprintf(&b, "- ... and %s not listed (row bound %d).\n", countWord(len(run.PreMergeChecks)-listed, "more check"), maxPreMergeRows)
			}
		} else {
			b.WriteString("- No configured pre-merge checks for this run.\n")
		}
	}

	if flags.Coverage {
		b.WriteString("\n## Coverage\n")
		if run.Coverage == nil {
			b.WriteString("- Coverage unavailable: no coverage record stored for this run.\n")
		} else {
			fmt.Fprintf(&b, "- %d of %d files analyzed, %d skipped\n", run.Coverage.FilesAnalyzed, run.Coverage.FilesSeen, len(run.Coverage.Skipped))
			if sum.CodeFilesChanged > 0 && sum.TestFilesChanged == 0 {
				fmt.Fprintf(&b, "- Test gap: %s changed without test updates\n", countWord(sum.CodeFilesChanged, "code file"))
			}
			skipped := append([]review.SkippedFile(nil), run.Coverage.Skipped...)
			sort.Slice(skipped, func(i, j int) bool {
				if skipped[i].Path != skipped[j].Path {
					return skipped[i].Path < skipped[j].Path
				}
				return skipped[i].Reason < skipped[j].Reason
			})
			for i, sf := range skipped {
				if i >= maxSkippedRows {
					fmt.Fprintf(&b, "- ... and %s not listed\n", countWord(len(skipped)-maxSkippedRows, "more skipped file"))
					break
				}
				fmt.Fprintf(&b, "  - skipped %s: %s\n", review.MDCode(neutralizeComments(sf.Path)), escapeMarkdownText(sf.Reason))
			}
		}
	}

	if len(out.PathInstructions) > 0 {
		changed := make([]string, 0, len(parsed))
		for _, pf := range parsed {
			p := pf.Path
			if p == "" {
				p = pf.OldPath
			}
			if p != "" {
				changed = append(changed, p)
			}
		}
		sort.Strings(changed)
		var lines []string
		for _, inst := range out.PathInstructions {
			var matched []string
			for _, p := range changed {
				if ok, err := path.Match(inst.Pattern, p); err == nil && ok {
					matched = append(matched, p)
				}
			}
			if len(matched) == 0 {
				continue
			}
			shown := matched
			if len(shown) > 10 {
				shown = shown[:10]
			}
			lines = append(lines, fmt.Sprintf("- %s: %s (matched %s)", review.MDCode(inst.Pattern), escapeMarkdownText(inst.Instruction), review.MDCode(strings.Join(shown, ", "))))
		}
		if len(lines) > 0 {
			b.WriteString("\n## Path instructions\n")
			for _, line := range lines {
				b.WriteString(line + "\n")
			}
		}
	}

	if flags.Findings {
		b.WriteString("\n## Findings\n")
		if !complete {
			b.WriteString("- Findings not assessed: the run is incomplete.\n")
		} else if len(active) == 0 {
			b.WriteString("- No active findings.\n")
		} else {
			listed := 0
			for _, a := range active {
				if listed >= maxFindingRows {
					break
				}
				listed++
				f := a.f
				if a.path != "" {
					ev := f.Evidence[0]
					fmt.Fprintf(&b, "- [%s] %s at %s (%s side): %s\n", f.Severity, escapeMarkdownText(f.Category), review.MDCode(fmt.Sprintf("%s:%d", a.path, ev.StartLine)), ev.Side, escapeMarkdownText(f.Message))
				} else {
					fmt.Fprintf(&b, "- [%s] %s: %s\n", f.Severity, escapeMarkdownText(f.Category), escapeMarkdownText(f.Message))
				}
			}
			if len(active) > listed {
				fmt.Fprintf(&b, "- ... and %s not listed (row bound %d).\n", countWord(len(active)-listed, "more finding"), maxFindingRows)
			}
		}
		if complete && (suppressed > 0 || dismissed > 0) {
			fmt.Fprintf(&b, "- %s suppressed by policy, %s dismissed by a reviewer.\n", countWord(suppressed, "finding"), countWord(dismissed, "finding"))
		}
	}

	if flags.Suggestions {
		b.WriteString("\n## Suggestions\n")
		if !complete {
			b.WriteString("- Suggestions not assessed: the run is incomplete.\n")
		} else {
			listed := 0
			for _, a := range active {
				for _, s := range a.f.Suggestions {
					if listed >= 20 {
						break
					}
					listed++
					fmt.Fprintf(&b, "- **%s** at %s line %d: %s\n\n", clippingEscaped(s.Title, 160), safeCodeSpan(s.Path, maxFieldPathBytes), s.StartLine, clippingEscaped(s.Summary, maxFieldReasonBytes))
					b.WriteString(fencedCodeBlock("diff", s.Diff, maxFieldDiffBytes))
					b.WriteString("\n\n")
				}
			}
			if listed == 0 {
				b.WriteString("- No deterministic suggestions recorded for this run.\n")
			}
		}
	}

	if flags.FinishingTouches {
		b.WriteString("\n## Finishing touches\n")
		if len(in.FinishingTouches) > 0 {
			b.WriteString("Named, opt-in recipes derived from stored review facts. Human approval only; DiffOtter never applies, commits, or pushes them.\n")
			listed := 0
			for _, recipe := range in.FinishingTouches {
				if listed >= 10 {
					break
				}
				listed++
				fmt.Fprintf(&b, "- **%s** [%s/%s]: %s\n", escapeMarkdownText(recipe.Title), escapeMarkdownText(recipe.Kind), escapeMarkdownText(recipe.Status), escapeMarkdownText(recipe.Summary))
				if recipe.Status == review.FinishingTouchStatusSkipped && recipe.SkipReason != "" {
					fmt.Fprintf(&b, "  - Skipped: %s\n", escapeMarkdownText(recipe.SkipReason))
				}
				if recipe.CustomInstructions != "" {
					fmt.Fprintf(&b, "  - Custom instructions: %s\n", escapeMarkdownText(recipe.CustomInstructions))
				}
				for _, h := range recipe.PatchHunks {
					if listed > 10 {
						break
					}
					fmt.Fprintf(&b, "  - Patch for %s line %d:\n\n", safeCodeSpan(h.Path, maxFieldPathBytes), h.StartLine)
					b.WriteString(fencedCodeBlock("diff", h.Diff, maxFieldDiffBytes))
					b.WriteString("\n\n")
				}
				if recipe.PromptText != "" {
					fmt.Fprintf(&b, "  - Supervised prompt:\n\n")
					b.WriteString(fencedCodeBlock("text", recipe.PromptText, maxFieldDiffBytes))
					b.WriteString("\n\n")
				}
			}
			if len(in.FinishingTouches) > listed {
				fmt.Fprintf(&b, "- ... and %s not listed.\n", countWord(len(in.FinishingTouches)-listed, "more recipe"))
			}
		} else {
			b.WriteString("- No finishing-touch recipes configured for this run.\n")
		}
	}

	marker := forge.PublishMarker(string(run.ID), snap.Head)
	body := strings.TrimRight(b.String(), "\n")
	if len(body)+len(marker)+3 > maxBodyBytes {
		keep := maxBodyBytes - len(marker) - 3 - len(truncationNote)
		if keep < 0 {
			keep = 0
		}
		body = truncateMarkdownSafe(body, keep) + truncationNote
	}
	body = strings.TrimRight(body, "\n") + "\n\n" + marker + "\n"
	return body, comments
}

func formatInlineComment(template string, f *store.Finding, ev review.Evidence, side string) string {
	if strings.TrimSpace(template) == "" {
		return fmt.Sprintf("[%s] %s: %s", f.Severity, escapeMarkdownText(f.Category), escapeMarkdownText(f.Message))
	}
	values := map[string]string{
		"severity":         clippingEscaped(string(f.Severity), 40),
		"category":         clippingEscaped(f.Category, maxFieldCategoryBytes),
		"message":          clippingEscaped(f.Message, maxFieldMessageBytes),
		"path":             clippingEscaped(ev.Path, maxFieldPathBytes),
		"line":             strconv.Itoa(ev.StartLine),
		"side":             clippingEscaped(side, 20),
		"finding_id":       clippingEscaped(string(f.ID), maxFieldIDBytes),
		"suggestion_count": strconv.Itoa(len(f.Suggestions)),
	}
	return renderBoundedTemplate(template, policy.InlineTemplatePlaceholderNames, values, 8000)
}

func renderBoundedTemplate(template string, _ []string, values map[string]string, maxBytes int) string {
	var b strings.Builder
	rest := template
	for {
		open := strings.Index(rest, "{{")
		closeIdx := strings.Index(rest, "}}")
		if open < 0 || closeIdx < 0 || closeIdx < open {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:open])
		name := strings.TrimSpace(rest[open+2 : closeIdx])
		if value, ok := values[name]; ok {
			b.WriteString(value)
		}
		rest = rest[closeIdx+2:]
	}
	out := neutralizeComments(review.CleanText(b.String()))
	return truncateUTF8(out, maxBytes)
}

// compile-time references keep imports used when custom output evolves.
var _ = engine.SummarizeSnapshot
var _ = policy.OutputPolicy{}
