package review

import (
	"fmt"
	"strings"
)

// Suggestion bounds for one committable fix suggestion.
const (
	// MaxSuggestionDiffBytes bounds the unified diff hunk text of one suggestion.
	MaxSuggestionDiffBytes = 4096
	// MaxSuggestionDiffLines bounds the number of lines in one suggestion diff.
	MaxSuggestionDiffLines = 64
	// MaxSuggestionTitleBytes bounds the suggestion title.
	MaxSuggestionTitleBytes = 200
	// MaxSuggestionSummaryBytes bounds the suggestion summary.
	MaxSuggestionSummaryBytes = 500
	// MaxSuggestionsPerFinding bounds the suggestions attached to one finding.
	MaxSuggestionsPerFinding = 4
)

// Suggestion is one deterministic, line-anchored fix suggestion for a
// finding. It is data only: DiffOtter never applies, commits, or pushes it.
// A human copies the diff and applies it manually. The diff is a single
// unified diff hunk (with ---/+++ headers) that transforms the captured head
// (new-side) file inside the visible changed-line range of the reviewed
// patch. Side is always "new": suggestions never touch old-side or hidden
// lines.
type Suggestion struct {
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	Path      string `json:"path"`
	Side      Side   `json:"side"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Diff      string `json:"diff"`
}

// Validate checks the structural invariants of one suggestion. Anchoring
// against the captured patch (path match, visible range, hunk shape) is
// verified separately by the suggest package, which has access to the patch.
func (s Suggestion) Validate() error {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	if strings.TrimSpace(s.Title) == "" {
		add("title is required")
	} else if len(s.Title) > MaxSuggestionTitleBytes {
		add("title exceeds %d bytes", MaxSuggestionTitleBytes)
	}
	if strings.TrimSpace(s.Summary) == "" {
		add("summary is required")
	} else if len(s.Summary) > MaxSuggestionSummaryBytes {
		add("summary exceeds %d bytes", MaxSuggestionSummaryBytes)
	}
	if strings.TrimSpace(s.Path) == "" {
		add("path is required")
	}
	if s.Side != SideNew {
		add("side must be %q (suggestions only touch the new side)", SideNew)
	}
	if s.StartLine < 1 {
		add("startLine must be >= 1")
	}
	if s.EndLine < s.StartLine {
		add("endLine %d is before startLine %d", s.EndLine, s.StartLine)
	}
	if strings.TrimSpace(s.Diff) == "" {
		add("diff is required")
	} else {
		if len(s.Diff) > MaxSuggestionDiffBytes {
			add("diff exceeds %d bytes", MaxSuggestionDiffBytes)
		}
		if lines := strings.Count(s.Diff, "\n") + 1; lines > MaxSuggestionDiffLines {
			add("diff has %d lines (limit %d)", lines, MaxSuggestionDiffLines)
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("invalid suggestion: %s", strings.Join(problems, "; "))
	}
	return nil
}
