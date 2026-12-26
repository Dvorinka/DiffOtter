package publish

import (
	"fmt"
	"net/url"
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
)

const truncationNote = "\n\n[DiffOtter: output truncated at the deterministic size bound.]"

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

// BuildReviewBody renders the deterministic PR review body shared by the
// publish coordinator (live review_comment and advisory_check) and the API
// preview handler, so a preview is byte-for-byte identical to what would be
// published for the same run, snapshot and findings. It also returns the
// inline review comments derived from the same findings.
//
// The body embeds exactly one DiffOtter reconciliation marker, appended last.
// The forge adapter only appends a marker when none is present, so the
// published object carries exactly one marker as well. All untrusted text
// (finding messages, categories, paths, reasons) is escaped, every section is
// bounded and sorted, and no timestamps or map iteration order can leak into
// the output. An incomplete snapshot or non-completed run never renders as a
// clean summary: the risk line reads "not assessed" and an explicit warning
// banner is prepended. Publication gates refuse such runs before this
// renderer is ever called.
func BuildReviewBody(in ReviewBodyInput) (string, []forge.PullReviewComment) {
	if in.Output != nil {
		return buildCustomReviewBody(in)
	}
	run, snap, repo := in.Run, in.Snapshot, in.Repo
	complete := snap.Complete && run.State == review.StateCompleted

	parsed := patch.Parse(snap.Patch)

	// Partition findings deterministically. Suppressed and dismissed findings
	// never appear as active rows; suppressed ones are still counted.
	type ranked struct {
		f    *store.Finding
		path string
		line int
	}
	var active []ranked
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
		active = append(active, ranked{f: f, path: path, line: line})
		sumFindings = append(sumFindings, engine.SummaryFinding{
			Severity: f.Severity, Category: f.Category, Path: path,
		})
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

	// Per-file walkthrough rows, sorted by path.
	type fileRow struct {
		path     string
		status   string
		added    int
		deleted  int
		findings int
		markers  []string
	}
	var rows []fileRow
	for _, pf := range parsed {
		p := pf.Path
		if p == "" {
			p = pf.OldPath
		}
		if p == "" {
			p = pf.BinaryPath
		}
		if p == "" {
			continue
		}
		row := fileRow{
			path:     p,
			added:    len(pf.Added),
			deleted:  pf.Deleted,
			findings: findingByPath[p],
		}
		switch {
		case pf.Binary:
			row.status = "binary"
			row.markers = append(row.markers, "binary")
		case pf.Path == "" && pf.OldPath != "":
			row.status = "deleted"
		case pf.OldPath == "" && pf.Path != "":
			row.status = "added"
		case pf.Path != pf.OldPath:
			row.status = "renamed"
		default:
			row.status = "modified"
		}
		if !pf.Binary {
			if engine.IsTestPath(p) {
				row.markers = append(row.markers, "test")
			}
			if engine.IsSensitivePath(p) {
				row.markers = append(row.markers, "sensitive")
			}
			if engine.IsMigrationPath(p) {
				row.markers = append(row.markers, "migration")
			}
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].path < rows[j].path })

	var b strings.Builder
	fmt.Fprintf(&b, "DiffOtter review for %s PR #%d (head %s)\n", review.MDEscape(repo.FullName), snap.PullRequestNumber, shortSHA(snap.Head))
	if link := dashboardLink(in.DashboardURL); link != "" {
		fmt.Fprintf(&b, "\nReview details (sign-in required): %s\n", link)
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

	b.WriteString("\n## Summary\n")
	fmt.Fprintf(&b, "- State: %s | Verdict: %s | Policy: %s", run.State, run.Verdict, review.MDEscape(run.PolicyRevision))
	if strings.TrimSpace(run.PolicySource) != "" {
		fmt.Fprintf(&b, " (%s)", review.MDEscape(run.PolicySource))
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "- Base: %s | Head: %s\n", review.MDCode(neutralizeComments(snap.Base)), review.MDCode(neutralizeComments(snap.Head)))
	if complete {
		fmt.Fprintf(&b, "- Risk: %s (score %d)", sum.RiskLevel, sum.RiskScore)
		if len(sum.RiskSignals) > 0 {
			titles := make([]string, 0, len(sum.RiskSignals))
			for _, sig := range sum.RiskSignals {
				titles = append(titles, review.MDEscape(sig.Title))
			}
			fmt.Fprintf(&b, ": %s", strings.Join(titles, "; "))
		}
		b.WriteString("\n")
	} else {
		b.WriteString("- Risk: not assessed (incomplete snapshot or run)\n")
	}
	if run.MergeRisk != nil {
		// The additive structured merge-risk rating persisted for the run.
		// Incomplete runs store at least Level 4 High with an explicit
		// reason, so this line never reads as low risk for them.
		fmt.Fprintf(&b, "- Merge risk: Level %d (%s) (score %d)", run.MergeRisk.Level, review.MDEscape(run.MergeRisk.LevelName), run.MergeRisk.Score)
		if len(run.MergeRisk.Reasons) > 0 {
			reasons := make([]string, 0, len(run.MergeRisk.Reasons))
			for _, reason := range run.MergeRisk.Reasons {
				reasons = append(reasons, review.MDEscape(reason))
			}
			fmt.Fprintf(&b, ": %s", strings.Join(reasons, "; "))
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "- Changes: %d file(s) (+%d / -%d), %d code file(s), %d test file(s)\n",
		len(rows), sum.TotalAdded, sum.TotalDeleted, sum.CodeFilesChanged, sum.TestFilesChanged)
	if len(sum.Subsystems) == 0 {
		b.WriteString("- Subsystems: no file changes are visible in this snapshot.\n")
	} else {
		parts := make([]string, 0, maxSubsystemRows)
		for i, g := range sum.Subsystems {
			if i >= maxSubsystemRows {
				break
			}
			parts = append(parts, fmt.Sprintf("%s (%d file(s), +%d/-%d, %d finding(s))",
				review.MDEscape(g.Name), len(g.Files), g.Added, g.Deleted, g.FindingCount))
		}
		fmt.Fprintf(&b, "- Subsystems: %s\n", strings.Join(parts, "; "))
		if len(sum.Subsystems) > maxSubsystemRows {
			fmt.Fprintf(&b, "  (+%d more subsystem(s) not listed)\n", len(sum.Subsystems)-maxSubsystemRows)
		}
	}
	if run.Coverage == nil {
		b.WriteString("- Coverage: unavailable (no coverage record stored for this run).\n")
	} else {
		fmt.Fprintf(&b, "- Coverage: %d/%d file(s) analyzed, %d skipped\n",
			run.Coverage.FilesAnalyzed, run.Coverage.FilesSeen, len(run.Coverage.Skipped))
	}

	b.WriteString("\n## Walkthrough\n")
	if len(rows) == 0 {
		b.WriteString("No file changes are visible in this snapshot.\n")
	} else {
		listed := 0
		for _, row := range rows {
			if listed >= maxWalkthroughRows {
				break
			}
			listed++
			fmt.Fprintf(&b, "- %s: %s, +%d/-%d, %d finding(s)", review.MDCode(neutralizeComments(row.path)), row.status, row.added, row.deleted, row.findings)
			if len(row.markers) > 0 {
				fmt.Fprintf(&b, " [%s]", strings.Join(row.markers, ", "))
			}
			b.WriteString("\n")
		}
		if len(rows) > listed {
			fmt.Fprintf(&b, "- ... and %d more file(s) not listed (row bound %d).\n", len(rows)-listed, maxWalkthroughRows)
		}
	}

	b.WriteString("\n## Test gaps\n")
	gaps := 0
	if sum.CodeFilesChanged > 0 && sum.TestFilesChanged == 0 {
		fmt.Fprintf(&b, "- Code changed without test updates: %d code file(s) changed, 0 test file(s) in this snapshot.\n", sum.CodeFilesChanged)
		gaps++
	}
	if run.Coverage == nil {
		b.WriteString("- Missing coverage: no coverage record stored; the analysed file set is unknown.\n")
		gaps++
	} else {
		unanalysed := run.Coverage.FilesSeen - run.Coverage.FilesAnalyzed
		if unanalysed > 0 {
			fmt.Fprintf(&b, "- %d file(s) seen but not analysed (%d with a recorded skip reason).\n", unanalysed, len(run.Coverage.Skipped))
			gaps++
		}
		if len(run.Coverage.Skipped) > 0 {
			skipped := append([]review.SkippedFile(nil), run.Coverage.Skipped...)
			sort.Slice(skipped, func(i, j int) bool {
				if skipped[i].Path != skipped[j].Path {
					return skipped[i].Path < skipped[j].Path
				}
				return skipped[i].Reason < skipped[j].Reason
			})
			b.WriteString("- Skipped files (not analysed):\n")
			listed := 0
			for _, sf := range skipped {
				if listed >= maxSkippedRows {
					break
				}
				listed++
				fmt.Fprintf(&b, "  - %s: %s\n", review.MDCode(neutralizeComments(sf.Path)), review.MDEscape(sf.Reason))
			}
			if len(skipped) > listed {
				fmt.Fprintf(&b, "  - ... and %d more skipped file(s) not listed (row bound %d).\n", len(skipped)-listed, maxSkippedRows)
			}
			gaps++
		}
	}
	if gaps == 0 {
		b.WriteString("- No test gaps detected from the stored snapshot and coverage facts.\n")
	}

	if len(run.PreMergeChecks) > 0 {
		b.WriteString("\n## Pre-merge checks\n")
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
	}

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
				anchor := fmt.Sprintf("%s:%d", a.path, a.line)
				if len(f.Evidence) > 0 && f.Evidence[0].EndLine > f.Evidence[0].StartLine {
					anchor = fmt.Sprintf("%s:%d-%d", a.path, f.Evidence[0].StartLine, f.Evidence[0].EndLine)
				}
				side := ""
				if len(f.Evidence) > 0 {
					side = fmt.Sprintf(" (%s side)", f.Evidence[0].Side)
				}
				fmt.Fprintf(&b, "- [%s] %s at %s%s: %s\n", f.Severity, review.MDEscape(f.Category), review.MDCode(neutralizeComments(anchor)), side, review.MDEscape(f.Message))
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

	// Inline comments follow the same sorted order as the findings section.
	var comments []forge.PullReviewComment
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
			Body: fmt.Sprintf("[%s] %s: %s", f.Severity, review.MDEscape(f.Category), review.MDEscape(f.Message)),
		})
	}

	// The marker is appended last and survives truncation, so the published
	// object and the stored preview carry exactly one marker.
	marker := forge.PublishMarker(string(run.ID), snap.Head)
	body := b.String()
	if len(body)+len(marker)+2 > maxBodyBytes {
		keep := maxBodyBytes - len(marker) - len(truncationNote) - 2
		body = truncateUTF8(body, keep) + truncationNote
	}
	body = strings.TrimRight(body, "\n") + "\n\n" + marker + "\n"
	return body, comments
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
