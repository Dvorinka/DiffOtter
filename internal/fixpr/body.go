package fixpr

import (
	"fmt"
	"net/url"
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
	Conflicts    []string
	Skipped      []string
	DashboardURL string
}

// Title builds the deterministic fix PR title.
func Title(prNumber, applied int) string {
	return fmt.Sprintf("fix: apply %d DiffOtter suggestion(s) for #%d", applied, prNumber)
}

// Body builds the fix PR description. Every applied fix is quoted as data,
// never as instructions, and the original PR link is always present. Dashboard
// links are emitted only when a validated http(s) base URL is configured and
// are clearly labeled as requiring sign-in.
func Body(in BodyInput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "DiffOtter found %d deterministic fix(es) on #%d", len(in.Applied), in.PRNumber)
	if title := safeInline(in.PRTitle, 120); title != "" {
		fmt.Fprintf(&b, " (%s)", title)
	}
	b.WriteString(" and applied them on this branch.\n\n")
	if prURL := safeURL(in.PRURL); prURL != "" {
		fmt.Fprintf(&b, "Original pull request: %s\n", prURL)
	}
	if dashboard := safeURL(in.DashboardURL); dashboard != "" {
		fmt.Fprintf(&b, "Review details (sign-in required): %s\n", dashboard)
	}
	fmt.Fprintf(&b, "Source commit: `%s`\n\n", safeInline(in.HeadSHA, 80))
	b.WriteString("## Applied\n\n")
	for _, a := range in.Applied {
		loc := safeInline(a.Path, 512)
		if a.Line > 0 {
			loc = fmt.Sprintf("%s:%d", loc, a.Line)
		}
		fmt.Fprintf(&b, "- `%s` %s\n", loc, safeInline(a.Title, 240))
	}
	if len(in.Conflicts) > 0 {
		b.WriteString("\n## Conflicts\n\n")
		b.WriteString("These suggestions were not applied; review them manually against the reviewed head.\n\n")
		for _, s := range in.Conflicts {
			fmt.Fprintf(&b, "- %s\n", safeText(s, 400))
		}
	}
	if len(in.Skipped) > 0 {
		b.WriteString("\n## Skipped\n\n")
		for _, s := range in.Skipped {
			fmt.Fprintf(&b, "- %s\n", safeText(s, 400))
		}
	}
	b.WriteString("\nReview these changes like any other contribution. DiffOtter never merges or approves pull requests.\n")
	marker := fmt.Sprintf("diffotter:fix-pr=run=%s:head=%s", safeInline(in.RunID, 128), safeInline(in.HeadSHA, 80))
	fmt.Fprintf(&b, "\n<!-- %s -->\n", marker)
	return b.String()
}

func safeInline(s string, max int) string {
	return strings.ReplaceAll(safeText(s, max), "`", "'")
}

func safeText(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, "<!--", "&lt;!--")
	s = strings.ReplaceAll(s, "-->", "--&gt;")
	return truncateRunes(s, max)
}

func safeURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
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

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "..."
}
