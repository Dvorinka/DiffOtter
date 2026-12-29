package cli

import (
	"fmt"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

func renderReviewText(r review.Result) string {
	return review.RenderText(r)
}

func renderReviewCompact(r review.Result) string {
	var errs, warns, infos int
	for _, f := range r.Findings {
		switch f.Severity {
		case review.SeverityError:
			errs++
		case review.SeverityWarning:
			warns++
		default:
			infos++
		}
	}
	var b strings.Builder
	fmt.Fprintf(
		&b,
		"diffotter: %s verdict=%s files=%d findings=%d (errors=%d, warnings=%d, info=%d)\n",
		r.State, r.Verdict, r.Coverage.FilesAnalyzed, len(r.Findings), errs, warns, infos,
	)
	for _, f := range r.Findings {
		loc := "(unanchored)"
		if len(f.Evidence) > 0 {
			ev := f.Evidence[0]
			loc = fmt.Sprintf("%s:%d", cleanText(ev.Path), ev.StartLine)
		}
		fmt.Fprintf(
			&b,
			"[%s] %s %s - %s\n",
			strings.ToUpper(string(f.Severity)),
			loc,
			cleanText(f.Category),
			cleanText(f.Message),
		)
	}
	return b.String()
}

func renderReviewMarkdown(r review.Result) string {
	return review.RenderMarkdown(r)
}

func cleanText(s string) string {
	return review.CleanText(s)
}
