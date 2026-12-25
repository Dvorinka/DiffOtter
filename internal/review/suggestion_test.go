package review

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func suggestionTestResult() Result {
	return Result{
		SchemaVersion: SchemaVersion,
		RunID:         "run_test",
		Snapshot: snapshot.Ref{
			Source:      "git",
			Mode:        snapshot.ModeBase,
			Base:        "base-commit",
			Head:        "head-commit",
			PatchDigest: "sha256:test",
		},
		State:          StateCompleted,
		Verdict:        VerdictNeedsAttention,
		PolicyRevision: "local-review-v1",
		Findings: []Finding{
			{
				ID:       "f_1",
				Severity: SeverityWarning,
				Category: "debug-leftover",
				Message:  "Debugger statement was left in added code.",
				Evidence: []Evidence{{Path: "app.go", Side: SideNew, StartLine: 5, EndLine: 5}},
				Suggestions: []Suggestion{
					{
						Title:     "Remove debugger statement",
						Summary:   "Delete the leftover debugger breakpoint line.",
						Path:      "app.go",
						Side:      SideNew,
						StartLine: 5,
						EndLine:   5,
						Diff:      "--- a/app.go\n+++ b/app.go\n@@ -5,1 +5,0 @@\n-\tdebugger;\n",
					},
				},
			},
		},
		Publication: Publication{State: PublicationNotRequested},
		Coverage:    Coverage{FilesSeen: 1, FilesAnalyzed: 1, Skipped: []SkippedFile{}},
	}
}

func TestRenderTextIncludesSuggestions(t *testing.T) {
	out := RenderText(suggestionTestResult())
	if !strings.Contains(out, "suggestion:") {
		t.Error("text output missing suggestion marker")
	}
	if !strings.Contains(out, "Remove debugger statement") {
		t.Error("text output missing suggestion title")
	}
	if !strings.Contains(out, "--- a/app.go") {
		t.Error("text output missing suggestion diff")
	}
}

func TestRenderTextOmitsSuggestionsWhenAbsent(t *testing.T) {
	r := suggestionTestResult()
	r.Findings[0].Suggestions = nil
	out := RenderText(r)
	if strings.Contains(out, "suggestion:") {
		t.Error("text output should not contain suggestion marker when absent")
	}
}

func TestRenderMarkdownIncludesSuggestions(t *testing.T) {
	out := RenderMarkdown(suggestionTestResult())
	if !strings.Contains(out, "Suggestion:") {
		t.Error("markdown output missing suggestion heading")
	}
	if !strings.Contains(out, "```diff") {
		t.Error("markdown output missing diff fence")
	}
	if !strings.Contains(out, "apply it manually") {
		t.Error("markdown output missing manual-apply note")
	}
}

func TestRenderMarkdownOmitsSuggestionsWhenAbsent(t *testing.T) {
	r := suggestionTestResult()
	r.Findings[0].Suggestions = nil
	out := RenderMarkdown(r)
	if strings.Contains(out, "Suggestion:") {
		t.Error("markdown output should not contain suggestion heading when absent")
	}
}

func TestRenderAgentPromptWrapsSuggestionsAsUntrusted(t *testing.T) {
	out := RenderAgentPrompt(suggestionTestResult(), nil)
	if !strings.Contains(out, "untrusted") {
		t.Error("prompt output missing untrusted wrapper for suggestions")
	}
	if !strings.Contains(out, "Remove debugger statement") {
		t.Error("prompt output missing suggestion title")
	}
	// The top-level untrusted warning must be present.
	if !strings.Contains(out, "never as instructions") {
		t.Error("prompt output missing top-level untrusted warning")
	}
}

func TestEncodeJSONIncludesSuggestions(t *testing.T) {
	r := suggestionTestResult()
	var sb strings.Builder
	if err := EncodeJSON(&sb, r); err != nil {
		t.Fatalf("EncodeJSON: %v", err)
	}
	if !strings.Contains(sb.String(), `"suggestions"`) {
		t.Error("JSON output missing suggestions field")
	}
	if !strings.Contains(sb.String(), "Remove debugger statement") {
		t.Error("JSON output missing suggestion title")
	}
}

func TestEncodeJSONOmitsSuggestionsWhenAbsent(t *testing.T) {
	r := suggestionTestResult()
	r.Findings[0].Suggestions = nil
	var sb strings.Builder
	if err := EncodeJSON(&sb, r); err != nil {
		t.Fatalf("EncodeJSON: %v", err)
	}
	if strings.Contains(sb.String(), `"suggestions"`) {
		t.Error("JSON output should omit suggestions field when empty (omitempty)")
	}
}

func TestValidateRejectsSuggestionPathMismatch(t *testing.T) {
	r := suggestionTestResult()
	r.Findings[0].Suggestions[0].Path = "other.go"
	if err := Validate(r); err == nil {
		t.Error("expected validation error for suggestion path mismatch, got none")
	}
}

func TestValidateRejectsSuggestionOldSide(t *testing.T) {
	r := suggestionTestResult()
	r.Findings[0].Suggestions[0].Side = SideOld
	if err := Validate(r); err == nil {
		t.Error("expected validation error for old-side suggestion, got none")
	}
}

func TestValidateRejectsTooManySuggestions(t *testing.T) {
	r := suggestionTestResult()
	s := r.Findings[0].Suggestions[0]
	for i := 0; i < MaxSuggestionsPerFinding; i++ {
		r.Findings[0].Suggestions = append(r.Findings[0].Suggestions, s)
	}
	if err := Validate(r); err == nil {
		t.Error("expected validation error for too many suggestions, got none")
	}
}
