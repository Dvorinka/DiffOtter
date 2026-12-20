package cli

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

func renderReviewText(r review.Result) string {
	var b strings.Builder
	b.WriteString("DiffOtter review\n")
	fmt.Fprintf(&b, "run: %s\n", cleanText(r.RunID))
	fmt.Fprintf(&b, "state: %s\n", cleanText(string(r.State)))
	fmt.Fprintf(&b, "verdict: %s\n", cleanText(string(r.Verdict)))
	head := r.Snapshot.Head
	if r.Snapshot.Unborn || head == "" {
		head = "unborn"
	}
	fmt.Fprintf(
		&b, "snapshot: %s mode=%s base=%s head=%s\n",
		cleanText(r.Snapshot.Source), cleanText(string(r.Snapshot.Mode)),
		cleanText(r.Snapshot.Base), cleanText(head),
	)
	if r.Snapshot.PatchDigest != "" {
		fmt.Fprintf(&b, "patch digest: %s\n", cleanText(r.Snapshot.PatchDigest))
	}
	fmt.Fprintf(&b, "policy: %s\n", cleanText(r.PolicyRevision))
	fmt.Fprintf(&b, "publication: %s\n", cleanText(string(r.Publication.State)))
	fmt.Fprintf(&b, "coverage: %d of %d files analyzed", r.Coverage.FilesAnalyzed, r.Coverage.FilesSeen)
	if len(r.Coverage.Skipped) > 0 {
		fmt.Fprintf(&b, ", %d skipped", len(r.Coverage.Skipped))
	}
	b.WriteByte('\n')
	for _, skipped := range r.Coverage.Skipped {
		fmt.Fprintf(&b, "  skipped: %s (%s)\n", cleanText(skipped.Path), cleanText(skipped.Reason))
	}
	fmt.Fprintf(&b, "findings: %d\n", len(r.Findings))
	if len(r.Findings) == 0 && r.State == review.StateCompleted && r.Verdict == review.VerdictClean {
		b.WriteString("No findings.\n")
	}
	for i, finding := range r.Findings {
		fmt.Fprintf(
			&b, "%d. [%s] %s\n",
			i+1, cleanText(string(finding.Severity)), cleanText(finding.Category),
		)
		fmt.Fprintf(&b, "   %s\n", cleanText(finding.Message))
		for _, anchor := range finding.Evidence {
			writeTextEvidence(&b, "   ", anchor)
		}
	}
	if len(r.Suppressed) > 0 {
		fmt.Fprintf(&b, "suppressed: %d\n", len(r.Suppressed))
		for i, suppressed := range r.Suppressed {
			finding := suppressed.Finding
			fmt.Fprintf(
				&b, "  %d. [%s] %s\n",
				i+1, cleanText(string(finding.Severity)), cleanText(finding.Category),
			)
			fmt.Fprintf(&b, "     %s\n", cleanText(finding.Message))
			for _, anchor := range finding.Evidence {
				writeTextEvidence(&b, "     ", anchor)
			}
			fmt.Fprintf(&b, "     reason: %s\n", cleanText(suppressed.Reason))
		}
	}
	if len(r.IncompleteReasons) > 0 {
		b.WriteString("reasons:\n")
		for _, reason := range r.IncompleteReasons {
			fmt.Fprintf(&b, "- %s\n", cleanText(reason))
		}
	}
	return b.String()
}

func writeTextEvidence(b *strings.Builder, indent string, anchor review.Evidence) {
	if anchor.StartLine == anchor.EndLine {
		fmt.Fprintf(
			b, "%sevidence: %s (%s) line %d\n",
			indent, cleanText(anchor.Path), cleanText(string(anchor.Side)), anchor.StartLine,
		)
	} else {
		fmt.Fprintf(
			b, "%sevidence: %s (%s) lines %d-%d\n",
			indent, cleanText(anchor.Path), cleanText(string(anchor.Side)), anchor.StartLine, anchor.EndLine,
		)
	}
}

func writeMarkdownEvidence(b *strings.Builder, anchor review.Evidence) {
	if anchor.StartLine == anchor.EndLine {
		fmt.Fprintf(
			b, "- %s (%s), line %d\n",
			mdCode(anchor.Path), mdCode(string(anchor.Side)), anchor.StartLine,
		)
	} else {
		fmt.Fprintf(
			b, "- %s (%s), lines %d-%d\n",
			mdCode(anchor.Path), mdCode(string(anchor.Side)), anchor.StartLine, anchor.EndLine,
		)
	}
}

func renderReviewMarkdown(r review.Result) string {
	var b strings.Builder
	b.WriteString("# DiffOtter review\n\n")
	fmt.Fprintf(&b, "- **Run:** %s\n", mdCode(r.RunID))
	fmt.Fprintf(&b, "- **State:** %s\n", mdCode(string(r.State)))
	fmt.Fprintf(&b, "- **Verdict:** %s\n", mdCode(string(r.Verdict)))
	head := r.Snapshot.Head
	if r.Snapshot.Unborn || head == "" {
		head = "unborn"
	}
	fmt.Fprintf(
		&b, "- **Snapshot:** %s, mode %s, base %s, head %s\n",
		mdCode(r.Snapshot.Source), mdCode(string(r.Snapshot.Mode)),
		mdCode(r.Snapshot.Base), mdCode(head),
	)
	if r.Snapshot.PatchDigest != "" {
		fmt.Fprintf(&b, "- **Patch digest:** %s\n", mdCode(r.Snapshot.PatchDigest))
	}
	fmt.Fprintf(&b, "- **Policy revision:** %s\n", mdCode(r.PolicyRevision))
	fmt.Fprintf(&b, "- **Publication:** %s\n", mdCode(string(r.Publication.State)))
	fmt.Fprintf(
		&b, "- **Coverage:** %d of %d files analyzed",
		r.Coverage.FilesAnalyzed, r.Coverage.FilesSeen,
	)
	if len(r.Coverage.Skipped) > 0 {
		fmt.Fprintf(&b, "; %d skipped", len(r.Coverage.Skipped))
	}
	b.WriteString("\n")

	if len(r.Coverage.Skipped) > 0 {
		b.WriteString("\n## Skipped files\n\n")
		for _, skipped := range r.Coverage.Skipped {
			fmt.Fprintf(&b, "- %s - %s\n", mdCode(skipped.Path), mdEscape(skipped.Reason))
		}
	}

	b.WriteString("\n## Findings\n\n")
	if len(r.Findings) == 0 {
		if r.State == review.StateCompleted && r.Verdict == review.VerdictClean {
			b.WriteString("No findings.\n")
		} else {
			b.WriteString("No findings were recorded for this result.\n")
		}
	}
	for i, finding := range r.Findings {
		fmt.Fprintf(
			&b, "### %d. %s - %s\n\n",
			i+1, mdCode(string(finding.Severity)), mdCode(finding.Category),
		)
		fmt.Fprintf(&b, "%s\n\n", mdEscape(finding.Message))
		b.WriteString("Evidence:\n\n")
		for _, anchor := range finding.Evidence {
			writeMarkdownEvidence(&b, anchor)
		}
		b.WriteByte('\n')
	}

	if len(r.Suppressed) > 0 {
		b.WriteString("\n## Suppressed findings\n\n")
		for i, suppressed := range r.Suppressed {
			finding := suppressed.Finding
			fmt.Fprintf(
				&b, "### %d. %s - %s\n\n",
				i+1, mdCode(string(finding.Severity)), mdCode(finding.Category),
			)
			fmt.Fprintf(&b, "%s\n\n", mdEscape(finding.Message))
			fmt.Fprintf(&b, "Reason: %s\n\n", mdEscape(suppressed.Reason))
			b.WriteString("Evidence:\n\n")
			for _, anchor := range finding.Evidence {
				writeMarkdownEvidence(&b, anchor)
			}
			b.WriteByte('\n')
		}
	}

	if len(r.IncompleteReasons) > 0 {
		b.WriteString("## Reasons\n\n")
		for _, reason := range r.IncompleteReasons {
			fmt.Fprintf(&b, "- %s\n", mdEscape(reason))
		}
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

func cleanText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteByte(' ')
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			b.WriteByte('?')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func mdEscape(s string) string {
	replacer := strings.NewReplacer(
		`\`, `\\`,
		"`", "\\`",
		`*`, `\*`,
		`_`, `\_`,
		`[`, `\[`,
		`]`, `\]`,
		`&`, `&amp;`,
		`<`, `&lt;`,
		`>`, `&gt;`,
	)
	return replacer.Replace(cleanText(s))
}

func mdCode(s string) string {
	text := cleanText(s)
	if !strings.Contains(text, "`") {
		return "`" + text + "`"
	}
	longest := 0
	current := 0
	for _, r := range text {
		if r == '`' {
			current++
			if current > longest {
				longest = current
			}
		} else {
			current = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	return fence + " " + text + " " + fence
}
