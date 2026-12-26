package fixpr

import (
	"fmt"
	"strings"
)

// AppliedFinding describes one deterministic fix included in a fix PR.
type AppliedFinding struct {
	FindingID string
	Title     string
	Path      string
	Line      int
}

// BodyInput is the bounded material used to render a fix PR description.
type BodyInput struct {
	PRNumber     int
	PRTitle      string
	PRURL        string
	HeadSHA      string
	RunID        string
	Applied      []AppliedFinding
	Skipped      []string
	DashboardURL string
}

// Title builds the deterministic fix PR title.
func Title(prNumber, applied int) string {
	return fmt.Sprintf("fix: apply %d DiffOtter suggestion(s) for #%d", applied, prNumber)
}

// Body builds the fix PR description. Every applied fix is quoted as data,
// never as instructions, and the original PR link is always present.
func Body(in BodyInput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "DiffOtter found %d deterministic fix(es) on #%d", len(in.Applied), in.PRNumber)
	if strings.TrimSpace(in.PRTitle) != "" {
		fmt.Fprintf(&b, " (%s)", truncateRunes(strings.TrimSpace(in.PRTitle), 120))
	}
	b.WriteString(" and applied them on this branch.\n\n")
	if in.PRURL != "" {
		fmt.Fprintf(&b, "Original pull request: %s\n", in.PRURL)
	}
	if in.DashboardURL != "" {
		fmt.Fprintf(&b, "Review details (sign-in required): %s\n", strings.TrimRight(in.DashboardURL, "/"))
	}
	fmt.Fprintf(&b, "Source commit: `%s`\n\n", in.HeadSHA)
	b.WriteString("## Applied\n\n")
	for _, a := range in.Applied {
		loc := a.Path
		if a.Line > 0 {
			loc = fmt.Sprintf("%s:%d", a.Path, a.Line)
		}
		fmt.Fprintf(&b, "- `%s` %s\n", loc, oneLine(a.Title))
	}
	if len(in.Skipped) > 0 {
		b.WriteString("\n## Skipped\n\n")
		for _, s := range in.Skipped {
			fmt.Fprintf(&b, "- %s\n", oneLine(s))
		}
	}
	b.WriteString("\nReview these changes like any other contribution. DiffOtter never merges or approves pull requests.\n")
	marker := fmt.Sprintf("diffotter:fix-pr=run=%s:head=%s", in.RunID, in.HeadSHA)
	fmt.Fprintf(&b, "\n<!-- %s -->\n", marker)
	return b.String()
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "..."
}
