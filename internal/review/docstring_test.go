package review

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func docstringTestSuggestion() DocstringSuggestion {
	return DocstringSuggestion{
		Title:     "Add Go doc comment for Add",
		Summary:   "Changed Go function Add has no visible doc comment.",
		Path:      "calc.go",
		Side:      SideNew,
		StartLine: 3,
		EndLine:   3,
		Symbol:    "Add",
		Language:  "go",
		Signature: "func Add(a, b int) int",
		Docstring: "// Add documents the function with signature: func Add(a, b int) int.",
		Diff:      "--- a/calc.go\n+++ b/calc.go\n@@ -1,2 +1,3 @@\n package calc\n+// Add documents the function with signature: func Add(a, b int) int.\n func Add(a, b int) int {\n",
	}
}

func TestDocstringSuggestionValidationAndRendering(t *testing.T) {
	d := docstringTestSuggestion()
	if err := d.Validate(); err != nil {
		t.Fatalf("valid docstring suggestion failed: %v", err)
	}
	base := Result{
		SchemaVersion: SchemaVersion, RunID: "run_doc", Snapshot: snapshot.Ref{Source: "git", Mode: snapshot.ModeWorkingTree, Base: "b", Head: "h"},
		State: StateCompleted, Verdict: VerdictClean, Coverage: Coverage{FilesSeen: 1, FilesAnalyzed: 1},
		PolicyRevision: "local-review-v1", Publication: Publication{State: PublicationNotRequested},
		Docstrings: []DocstringSuggestion{d},
	}
	if err := Validate(base); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	text := RenderText(base)
	if !strings.Contains(text, "docstring suggestions: 1") || !strings.Contains(text, "Add documents the function") {
		t.Fatalf("text missing docstrings:\n%s", text)
	}
	md := RenderMarkdown(base)
	if !strings.Contains(md, "## Docstring suggestions") || !strings.Contains(md, "```diff") || !strings.Contains(md, "never edits") {
		t.Fatalf("markdown missing docstrings:\n%s", md)
	}
	prompt := RenderAgentPrompt(base, nil)
	if !strings.Contains(prompt, "## Docstring Suggestions (human approval only)") || !strings.Contains(prompt, "func Add(a, b int) int") || !strings.Contains(prompt, "untrusted snippet") {
		t.Fatalf("prompt missing docstrings:\n%s", prompt)
	}

	bad := d
	bad.Docstring = " "
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "docstring is required") {
		t.Fatalf("empty docstring error = %v", err)
	}
	bad = d
	bad.Diff = ""
	if err := Validate(Result{SchemaVersion: SchemaVersion, RunID: "r", Snapshot: base.Snapshot, State: StateCompleted, Verdict: VerdictClean, Coverage: base.Coverage, PolicyRevision: "p", Publication: base.Publication, Docstrings: []DocstringSuggestion{bad}}); err == nil || !strings.Contains(err.Error(), "diff is required") {
		t.Fatalf("empty diff error = %v", err)
	}
}
