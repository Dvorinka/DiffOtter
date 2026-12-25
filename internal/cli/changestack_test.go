package cli

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

func TestReviewOutputIncludesChangeStack(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "go.mod", "module example.com/app\n\ngo 1.27\n")
	writeFile(t, repo, "internal/engine/run.go", "package engine\n\nfunc helper() {}\n")
	writeFile(t, repo, "web/src/App.tsx", "export const x = 1;\n")
	writeFile(t, repo, "docs/CLI.md", "# CLI\n")
	commitAll(t, repo, "initial")

	// Change a Go file (new exported func), a UI file and a docs file.
	writeFile(t, repo, "internal/engine/run.go", "package engine\n\nfunc helper() {}\n\n// Run reviews.\nfunc Run() error {\n\treturn nil\n}\n")
	writeFile(t, repo, "web/src/App.tsx", "export const x = 2;\n")
	writeFile(t, repo, "docs/CLI.md", "# CLI\n\nMore docs.\n")

	// JSON output carries the additive changeStack field.
	code, out, errOut := runCLI(t, repo, "review", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("review json: code=%d stderr=%q", code, errOut)
	}
	result := decodeReview(t, out)
	if result.ChangeStack == nil {
		t.Fatalf("JSON review result has no changeStack")
	}
	stack := result.ChangeStack
	if !stack.Complete {
		t.Errorf("stack.Complete = false for a complete local review")
	}
	seen := map[string]int{}
	for _, layer := range stack.Layers {
		for _, f := range layer.Files {
			seen[f.Path]++
		}
	}
	for _, want := range []string{"internal/engine/run.go", "web/src/App.tsx", "docs/CLI.md"} {
		if seen[want] != 1 {
			t.Errorf("path %q grouped %d times, want 1 (all: %v)", want, seen[want], seen)
		}
	}
	// Local review has a repository root: direct dependents are analysed.
	dd := stack.Impact.DirectDependents
	if dd.Status == review.ChangeAnalysisNotAnalysed {
		t.Errorf("local CLI review must analyse direct dependents, got not_analysed: %s", dd.Reason)
	}
	// Go symbol detected from the new-side hunk.
	foundRun := false
	for _, s := range stack.Impact.GoSymbols.Symbols {
		if s.Name == "Run" && s.Kind == "func" {
			foundRun = true
		}
	}
	if !foundRun {
		t.Errorf("Run func not detected in local review: %+v", stack.Impact.GoSymbols.Symbols)
	}

	// Determinism: identical review produces an identical change stack.
	code, out2, errOut2 := runCLI(t, repo, "review", "--format", "json")
	if code != 0 || errOut2 != "" {
		t.Fatalf("second review: code=%d stderr=%q", code, errOut2)
	}
	second := decodeReview(t, out2)
	if second.ChangeStack == nil {
		t.Fatalf("second result has no changeStack")
	}
	if second.RunID != result.RunID {
		t.Fatalf("runId changed across identical reviews")
	}

	// Text output renders the change stack section.
	code, out, errOut = runCLI(t, repo, "review", "--format", "text")
	if code != 0 || errOut != "" {
		t.Fatalf("review text: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{"change stack:", "layer Runtime and core", "internal/engine/run.go", "explain change:"} {
		if !strings.Contains(out, want) {
			t.Errorf("text output missing %q:\n%s", want, out)
		}
	}

	// Markdown output renders the change stack section.
	code, out, errOut = runCLI(t, repo, "review", "--format", "markdown")
	if code != 0 || errOut != "" {
		t.Fatalf("review markdown: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{"## Change stack", "### Layer Runtime and core", "### Explain change"} {
		if !strings.Contains(out, want) {
			t.Errorf("markdown output missing %q:\n%s", want, out)
		}
	}
}
