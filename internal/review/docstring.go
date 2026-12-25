package review

import (
	"fmt"
	"strings"
)

// Docstring suggestion bounds.
const (
	MaxDocstringSuggestions    = 20
	MaxDocstringTextBytes      = 1024
	MaxDocstringSummaryBytes   = 500
	MaxDocstringSymbolBytes    = 128
	MaxDocstringSignatureBytes = 1024
)

// DocstringSuggestion is one deterministic, reviewable suggestion to add a
// doc comment to a changed function. It is data only for human review:
// DiffOtter never edits files, commits, or pushes it. The diff is a single
// unified diff hunk anchored to a visible new-side declaration line.
type DocstringSuggestion struct {
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	Path      string `json:"path"`
	Side      Side   `json:"side"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Symbol    string `json:"symbol"`
	Language  string `json:"language"`
	Signature string `json:"signature,omitempty"`
	Docstring string `json:"docstring"`
	Diff      string `json:"diff"`
}

// Validate checks the structural invariants of one docstring suggestion.
// Patch anchoring (path/line visibility and hunk shape) is verified by the
// generator package which has the parsed patch.
func (d DocstringSuggestion) Validate() error {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	if strings.TrimSpace(d.Title) == "" {
		add("title is required")
	} else if len(d.Title) > MaxSuggestionTitleBytes {
		add("title exceeds %d bytes", MaxSuggestionTitleBytes)
	}
	if strings.TrimSpace(d.Summary) == "" {
		add("summary is required")
	} else if len(d.Summary) > MaxDocstringSummaryBytes {
		add("summary exceeds %d bytes", MaxDocstringSummaryBytes)
	}
	if strings.TrimSpace(d.Path) == "" {
		add("path is required")
	}
	if d.Side != SideNew {
		add("side must be %q (docstrings only touch the new side)", SideNew)
	}
	if d.StartLine < 1 {
		add("startLine must be >= 1")
	}
	if d.EndLine < d.StartLine {
		add("endLine %d is before startLine %d", d.EndLine, d.StartLine)
	}
	if strings.TrimSpace(d.Symbol) == "" {
		add("symbol is required")
	} else if len(d.Symbol) > MaxDocstringSymbolBytes {
		add("symbol exceeds %d bytes", MaxDocstringSymbolBytes)
	}
	if strings.TrimSpace(d.Language) == "" {
		add("language is required")
	}
	if len(d.Signature) > MaxDocstringSignatureBytes {
		add("signature exceeds %d bytes", MaxDocstringSignatureBytes)
	}
	if strings.TrimSpace(d.Docstring) == "" {
		add("docstring is required")
	} else if len(d.Docstring) > MaxDocstringTextBytes {
		add("docstring exceeds %d bytes", MaxDocstringTextBytes)
	}
	if strings.TrimSpace(d.Diff) == "" {
		add("diff is required")
	} else {
		if len(d.Diff) > MaxSuggestionDiffBytes {
			add("diff exceeds %d bytes", MaxSuggestionDiffBytes)
		}
		if lines := strings.Count(d.Diff, "\n") + 1; lines > MaxSuggestionDiffLines {
			add("diff has %d lines (limit %d)", lines, MaxSuggestionDiffLines)
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("invalid docstring suggestion: %s", strings.Join(problems, "; "))
	}
	return nil
}
