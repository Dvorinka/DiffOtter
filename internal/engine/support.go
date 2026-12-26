package engine

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

// SupportFindingInput is one bounded, untrusted active finding handed to an
// optional supporting decision model. It carries only the visible excerpt
// around the anchor, never the full patch, issue bodies or related context.
type SupportFindingInput struct {
	ID        string
	Path      string
	Side      review.Side
	StartLine int
	EndLine   int
	Severity  review.Severity
	Category  string
	Message   string
	Snippet   string
}

// SupportRequest is the bounded input for one support verification pass.
type SupportRequest struct {
	Findings []SupportFindingInput
}

// SupportResponse carries the per-finding advisory assessments keyed by
// finding ID plus the aggregate summary.
type SupportResponse struct {
	Findings map[string]review.FindingSupport
	Summary  review.SupportSummary
}

// SupportVerifier is an optional supporting decision model. Its results are
// advisory only: the engine never suppresses findings, changes severity or
// changes the verdict because of them.
type SupportVerifier interface {
	ID() string
	Verify(ctx context.Context, req SupportRequest) (SupportResponse, error)
}

// SupportIdentity optionally names the verifier for zero-finding summaries.
type SupportIdentity interface {
	SupportProvider() string
	SupportModel() string
}

const (
	supportSnippetContextLines = 3
	supportSnippetMaxBytes     = 1200
)

// ExtractFindingSnippet returns the visible hunk excerpt around anchor, with
// contextLines lines of context on each side, bounded to maxBytes. Only lines
// visible in the parsed diff hunks are ever included; it returns an empty
// string when the anchor is not visible.
func ExtractFindingSnippet(parsed []patch.File, anchor review.Evidence, contextLines, maxBytes int) string {
	if anchor.StartLine < 1 || len(parsed) == 0 {
		return ""
	}
	if contextLines < 0 {
		contextLines = 0
	}
	endLine := anchor.EndLine
	if endLine < anchor.StartLine {
		endLine = anchor.StartLine
	}
	var file *patch.File
	for i := range parsed {
		pf := &parsed[i]
		if pf.Path == anchor.Path || (pf.OldPath != "" && pf.OldPath == anchor.Path) {
			file = pf
			break
		}
	}
	if file == nil || len(file.Hunks) == 0 {
		return ""
	}
	lineNo := func(l patch.HunkLine) int {
		if anchor.Side == review.SideOld {
			return l.OldLine
		}
		return l.NewLine
	}
	for _, h := range file.Hunks {
		first, last := -1, -1
		for i, l := range h.Lines {
			n := lineNo(l)
			if n >= anchor.StartLine && n <= endLine {
				if first < 0 {
					first = i
				}
				last = i
			}
		}
		if first < 0 {
			continue
		}
		lo := max(0, first-contextLines)
		hi := min(len(h.Lines), last+1+contextLines)
		var lines []string
		for _, l := range h.Lines[lo:hi] {
			prefix := " "
			switch l.Kind {
			case "add":
				prefix = "+"
			case "delete":
				prefix = "-"
			}
			lines = append(lines, prefix+l.Text)
		}
		return truncateBytes(strings.Join(lines, "\n"), maxBytes)
	}
	return ""
}

func truncateBytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := s[:maxBytes]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

func supportIdentity(verifier SupportVerifier) (provider, model string) {
	if id, ok := verifier.(SupportIdentity); ok {
		return id.SupportProvider(), id.SupportModel()
	}
	return verifier.ID(), ""
}

// attachSupport runs the advisory support verifier over active findings. It
// never mutates findings, severity, state or verdict; failures become
// visible unavailable support records instead of failing the run.
func attachSupport(ctx context.Context, verifier SupportVerifier, r *review.Result, parsed []patch.File) {
	provider, model := supportIdentity(verifier)
	if len(r.Findings) == 0 {
		reason := "no findings to check; no support request sent"
		r.Support = &review.SupportSummary{
			Provider:           provider,
			Model:              model,
			Status:             review.SupportSummaryCompleted,
			CheckedCount:       0,
			UnknownUsageReason: reason,
			UnknownCostReason:  reason,
			AdvisoryOnly:       true,
		}
		return
	}
	inputs := make([]SupportFindingInput, 0, len(r.Findings))
	for _, f := range r.Findings {
		in := SupportFindingInput{
			ID:       f.ID,
			Severity: f.Severity,
			Category: f.Category,
			Message:  f.Message,
		}
		if len(f.Evidence) > 0 {
			anchor := f.Evidence[0]
			in.Path = anchor.Path
			in.Side = anchor.Side
			in.StartLine = anchor.StartLine
			in.EndLine = anchor.EndLine
			in.Snippet = ExtractFindingSnippet(parsed, anchor, supportSnippetContextLines, supportSnippetMaxBytes)
		}
		inputs = append(inputs, in)
	}
	response, err := verifier.Verify(ctx, SupportRequest{Findings: inputs})
	if err != nil {
		attachUnavailableSupport(r, provider, model, "unavailable")
		return
	}
	summary := response.Summary
	if summary.Status == "" {
		summary = summarizeSupport(r.Findings, response.Findings, provider, model)
	}
	if summary.Provider == "" {
		summary.Provider = provider
	}
	if summary.Model == "" {
		summary.Model = model
	}
	summary.AdvisoryOnly = true
	for i := range r.Findings {
		sp, ok := response.Findings[r.Findings[i].ID]
		if !ok {
			sp = review.FindingSupport{
				Status:   review.SupportStatusUnavailable,
				Reason:   "missing_support",
				Advisory: true,
			}
		}
		sp.Advisory = true
		if sp.Provider == "" {
			sp.Provider = provider
		}
		if sp.Model == "" {
			sp.Model = model
		}
		r.Findings[i].Support = &sp
	}
	r.Support = &summary
}

func attachUnavailableSupport(r *review.Result, provider, model, reason string) {
	summary := review.SupportSummary{
		Provider:           provider,
		Model:              model,
		Status:             review.SupportSummaryUnavailable,
		CheckedCount:       len(r.Findings),
		UnavailableCount:   len(r.Findings),
		UnknownUsageReason: "support verifier unavailable",
		UnknownCostReason:  "support verifier unavailable",
		AdvisoryOnly:       true,
		Errors:             []string{reason},
	}
	if len(r.Findings) == 0 {
		summary.Status = review.SupportSummaryCompleted
		summary.UnavailableCount = 0
	}
	for i := range r.Findings {
		r.Findings[i].Support = &review.FindingSupport{
			Provider: provider,
			Model:    model,
			Status:   review.SupportStatusUnavailable,
			Reason:   reason,
			Advisory: true,
		}
	}
	r.Support = &summary
}

func summarizeSupport(findings []review.Finding, supports map[string]review.FindingSupport, provider, model string) review.SupportSummary {
	summary := review.SupportSummary{
		Provider:           provider,
		Model:              model,
		CheckedCount:       len(findings),
		UnknownUsageReason: "support verifier omitted usage",
		UnknownCostReason:  "support verifier omitted cost",
		AdvisoryOnly:       true,
	}
	for _, f := range findings {
		sp, ok := supports[f.ID]
		if !ok {
			summary.UnavailableCount++
			continue
		}
		switch sp.Status {
		case review.SupportStatusVerified:
			summary.VerifiedCount++
			switch sp.Assessment {
			case review.SupportAssessmentActionable:
				summary.ActionableCount++
			case review.SupportAssessmentLikelyFalsePositive:
				summary.LikelyFalsePositiveCount++
			case review.SupportAssessmentNeedsContext:
				summary.NeedsContextCount++
			}
		case review.SupportStatusAbstained:
			summary.AbstainedCount++
		case review.SupportStatusSkipped:
			summary.SkippedCount++
		default:
			summary.UnavailableCount++
		}
	}
	switch {
	case summary.UnavailableCount > 0 && summary.VerifiedCount == 0:
		summary.Status = review.SupportSummaryUnavailable
	case summary.VerifiedCount == len(findings):
		summary.Status = review.SupportSummaryCompleted
	default:
		summary.Status = review.SupportSummaryPartial
	}
	return summary
}
