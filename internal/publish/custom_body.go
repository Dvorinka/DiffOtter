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
			sumFindings = append(sumFindings, engine.SummaryFinding{Severity: f.Severity, Category: f.Category, Path: p, Suppressed: true})
			continue
		}
		if f.Disposition == store.DispositionDismissed {
			dismissed++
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

	// Inline comments follow findings order; disabled findings omit comments.
	var comments []forge.PullReviewComment
	if flags.Findings {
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
			commentBody := formatInlineComment(out.InlineCommentTemplate, f, ev, side)
			comments = append(comments, forge.PullReviewComment{
				Path: ev.Path, Line: ev.StartLine, Side: side, Body: commentBody,
			})
		}
	}

	var b strings.Builder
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
		}
		b.WriteString(renderBoundedTemplate(out.PRMessageTemplate, policy.PRTemplatePlaceholderNames, values, 4000))
		b.WriteString("\n\n")
	} else {
		fmt.Fprintf(&b, "DiffOtter review for %s PR #%d (head %s)\n", review.MDEscape(repo.FullName), snap.PullRequestNumber, shortSHA(snap.Head))
	}

	if !complete {
		b.WriteString("\n> **Incomplete run:** ")
		fmt.Fprintf(&b, "snapshot complete=%t, run state=%s. This body is not a clean summary and publication is refused.\n", snap.Complete, run.State)
		for _, reason := range snap.IncompleteReasons {
			fmt.Fprintf(&b, "> - Snapshot incomplete reason: %s\n", review.MDEscape(reason))
		}
		for _, reason := range run.IncompleteReasons {
			fmt.Fprintf(&b, "> - Run incomplete reason: %s\n", review.MDEscape(reason))
		}
	}
	if out.Tone != "" || out.Language != "" || out.FormattingNotes != "" {
		b.WriteString("\n## Review guidance\n")
		if out.Tone != "" {
			fmt.Fprintf(&b, "- Tone: %s\n", review.MDEscape(out.Tone))
		}
		if out.Language != "" {
			fmt.Fprintf(&b, "- Language: %s\n", review.MDEscape(out.Language))
		}
		if out.FormattingNotes != "" {
			fmt.Fprintf(&b, "- Formatting notes: %s\n", review.MDEscape(out.FormattingNotes))
		}
	}
	if link := dashboardLink(in.DashboardURL); link != "" {
		fmt.Fprintf(&b, "\nReview details (sign-in required): %s\n", link)
	}

	if flags.Summary {
		b.WriteString("\n## Summary\n")
		fmt.Fprintf(&b, "- State: %s | Verdict: %s | Policy: %s", review.MDEscape(string(run.State)), review.MDEscape(string(run.Verdict)), review.MDEscape(run.PolicyRevision))
		if strings.TrimSpace(run.PolicySource) != "" {
			fmt.Fprintf(&b, " (%s)", review.MDEscape(run.PolicySource))
		}
		b.WriteString("\n")
		fmt.Fprintf(&b, "- Base: %s | Head: %s\n", review.MDCode(snap.Base), review.MDCode(snap.Head))
		fmt.Fprintf(&b, "- Changes: %d file(s) (+%d / -%d), %d code file(s), %d test file(s)\n",
			len(parsed), sum.TotalAdded, sum.TotalDeleted, sum.CodeFilesChanged, sum.TestFilesChanged)
		if len(sum.Subsystems) > 0 {
			parts := make([]string, 0, maxSubsystemRows)
			for i, g := range sum.Subsystems {
				if i >= maxSubsystemRows {
					break
				}
				parts = append(parts, fmt.Sprintf("%s (%d file(s), %d finding(s))", review.MDEscape(g.Name), len(g.Files), g.FindingCount))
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
				fmt.Fprintf(&b, "- ... and %d more file(s) not listed (row bound %d).\n", len(rows)-maxWalkthroughRows, maxWalkthroughRows)
				break
			}
			fmt.Fprintf(&b, "- %s: %s, +%d/-%d, %d finding(s)", review.MDCode(neutralizeComments(row.path)), row.status, row.added, row.deleted, row.findings)
			if len(row.markers) > 0 {
				fmt.Fprintf(&b, " [%s]", strings.Join(row.markers, ", "))
			}
			b.WriteString("\n")
		}
	}

	if flags.MergeRisk {
		b.WriteString("\n## Merge risk\n")
		if run.MergeRisk != nil {
			fmt.Fprintf(&b, "- Level: %d (%s) (score %d)\n", run.MergeRisk.Level, review.MDEscape(run.MergeRisk.LevelName), run.MergeRisk.Score)
			if len(run.MergeRisk.Reasons) > 0 {
				reasons := make([]string, 0, len(run.MergeRisk.Reasons))
				for _, reason := range run.MergeRisk.Reasons {
					reasons = append(reasons, review.MDEscape(reason))
				}
				fmt.Fprintf(&b, "- Reasons: %s\n", strings.Join(reasons, "; "))
			}
		} else if complete {
			fmt.Fprintf(&b, "- Level: %s (score %d)\n", review.MDEscape(sum.RiskLevel), sum.RiskScore)
			if len(sum.RiskSignals) > 0 {
				reasons := make([]string, 0, len(sum.RiskSignals))
				for _, sig := range sum.RiskSignals {
					reasons = append(reasons, review.MDEscape(sig.Title))
				}
				fmt.Fprintf(&b, "- Reasons: %s\n", strings.Join(reasons, "; "))
			}
		} else {
			b.WriteString("- Risk: not assessed (incomplete snapshot or run)\n")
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
				fmt.Fprintf(&b, "- [%s] %s (mode %s): %s", review.MDEscape(c.Status), review.MDEscape(c.Title), review.MDEscape(c.Mode), review.MDEscape(c.Detail))
				if c.Ignored != nil {
					fmt.Fprintf(&b, " (ignored by %s: %s)", review.MDEscape(c.Ignored.Actor), review.MDEscape(c.Ignored.Reason))
				}
				b.WriteString("\n")
			}
			if len(run.PreMergeChecks) > listed {
				fmt.Fprintf(&b, "- ... and %d more check(s) not listed (row bound %d).\n", len(run.PreMergeChecks)-listed, maxPreMergeRows)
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
			fmt.Fprintf(&b, "- %d/%d file(s) analyzed, %d skipped\n", run.Coverage.FilesAnalyzed, run.Coverage.FilesSeen, len(run.Coverage.Skipped))
			if sum.CodeFilesChanged > 0 && sum.TestFilesChanged == 0 {
				fmt.Fprintf(&b, "- Test gap: %d code file(s) changed without test updates\n", sum.CodeFilesChanged)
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
					fmt.Fprintf(&b, "- ... and %d more skipped file(s) not listed\n", len(skipped)-maxSkippedRows)
					break
				}
				fmt.Fprintf(&b, "  - skipped %s: %s\n", review.MDCode(neutralizeComments(sf.Path)), review.MDEscape(sf.Reason))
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
			lines = append(lines, fmt.Sprintf("- %s: %s (matched %s)", review.MDCode(inst.Pattern), review.MDEscape(inst.Instruction), review.MDCode(strings.Join(shown, ", "))))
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
		if len(active) == 0 {
			if complete {
				b.WriteString("- No active findings.\n")
			} else {
				b.WriteString("- Findings not assessed: the run is incomplete.\n")
			}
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
					fmt.Fprintf(&b, "- [%s] %s at %s (%s side): %s\n", f.Severity, review.MDEscape(f.Category), review.MDCode(fmt.Sprintf("%s:%d", a.path, ev.StartLine)), ev.Side, review.MDEscape(f.Message))
				} else {
					fmt.Fprintf(&b, "- [%s] %s: %s\n", f.Severity, review.MDEscape(f.Category), review.MDEscape(f.Message))
				}
			}
			if len(active) > listed {
				fmt.Fprintf(&b, "- ... and %d more finding(s) not listed (row bound %d).\n", len(active)-listed, maxFindingRows)
			}
		}
		if suppressed > 0 || dismissed > 0 {
			fmt.Fprintf(&b, "- %d finding(s) suppressed by policy, %d dismissed by a reviewer.\n", suppressed, dismissed)
		}
	}

	if flags.Suggestions {
		b.WriteString("\n## Suggestions\n")
		listed := 0
		for _, a := range active {
			for _, s := range a.f.Suggestions {
				if listed >= 20 {
					break
				}
				listed++
				fmt.Fprintf(&b, "- **%s** at %s line %d: %s\n", review.MDEscape(s.Title), review.MDCode(neutralizeComments(s.Path)), s.StartLine, review.MDEscape(s.Summary))
				b.WriteString("  ```diff\n")
				for _, line := range strings.Split(strings.TrimRight(s.Diff, "\n"), "\n") {
					fmt.Fprintf(&b, "  %s\n", line)
				}
				b.WriteString("  ```\n")
			}
		}
		if listed == 0 {
			b.WriteString("- No deterministic suggestions recorded for this run.\n")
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
				fmt.Fprintf(&b, "- **%s** [%s/%s]: %s\n", review.MDEscape(recipe.Title), review.MDEscape(recipe.Kind), review.MDEscape(recipe.Status), review.MDEscape(recipe.Summary))
				if recipe.Status == review.FinishingTouchStatusSkipped && recipe.SkipReason != "" {
					fmt.Fprintf(&b, "  - Skipped: %s\n", review.MDEscape(recipe.SkipReason))
				}
				if recipe.CustomInstructions != "" {
					fmt.Fprintf(&b, "  - Custom instructions: %s\n", review.MDEscape(recipe.CustomInstructions))
				}
				for _, h := range recipe.PatchHunks {
					if listed > 10 {
						break
					}
					fmt.Fprintf(&b, "  - Patch for %s line %d:\n", review.MDCode(neutralizeComments(h.Path)), h.StartLine)
					b.WriteString("    ```diff\n")
					for _, line := range strings.Split(strings.TrimRight(h.Diff, "\n"), "\n") {
						fmt.Fprintf(&b, "    %s\n", line)
					}
					b.WriteString("    ```\n")
				}
				if recipe.PromptText != "" {
					fmt.Fprintf(&b, "  - Supervised prompt:\n")
					b.WriteString("    ```text\n")
					for _, line := range strings.Split(strings.TrimRight(recipe.PromptText, "\n"), "\n") {
						fmt.Fprintf(&b, "    %s\n", review.MDEscape(line))
					}
					b.WriteString("    ```\n")
				}
			}
			if len(in.FinishingTouches) > listed {
				fmt.Fprintf(&b, "- ... and %d more recipe(s) not listed.\n", len(in.FinishingTouches)-listed)
			}
		} else {
			b.WriteString("- No finishing-touch recipes configured for this run.\n")
		}
	}

	marker := forge.PublishMarker(string(run.ID), snap.Head)
	body := b.String()
	if len(body)+len(marker)+2 > maxBodyBytes {
		keep := maxBodyBytes - len(marker) - len(truncationNote) - 2
		body = truncateUTF8(body, keep) + truncationNote
	}
	body = strings.TrimRight(body, "\n") + "\n\n" + marker + "\n"
	return body, comments
}

func formatInlineComment(template string, f *store.Finding, ev review.Evidence, side string) string {
	if strings.TrimSpace(template) == "" {
		return fmt.Sprintf("[%s] %s: %s", f.Severity, review.MDEscape(f.Category), review.MDEscape(f.Message))
	}
	values := map[string]string{
		"severity":         string(f.Severity),
		"category":         review.MDEscape(f.Category),
		"message":          review.MDEscape(f.Message),
		"path":             review.MDEscape(ev.Path),
		"line":             strconv.Itoa(ev.StartLine),
		"side":             side,
		"finding_id":       review.MDEscape(string(f.ID)),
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
