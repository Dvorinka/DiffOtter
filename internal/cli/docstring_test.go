package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewDocstringsOptInOnly(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "calc.go", "package calc\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "calc.go", "package calc\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n")
	original, err := os.ReadFile(filepath.Join(repo, "calc.go"))
	if err != nil {
		t.Fatal(err)
	}

	// Default off: no docstring suggestions in JSON or prompt.
	code, out, errOut := runCLI(t, repo, "review", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("default review: code=%d stderr=%q", code, errOut)
	}
	base := decodeReview(t, out)
	if len(base.Docstrings) != 0 {
		t.Fatalf("default docstrings = %+v", base.Docstrings)
	}
	code, out, errOut = runCLI(t, repo, "review", "--format", "prompt")
	if code != 0 || errOut != "" || strings.Contains(out, "Docstring Suggestions") {
		t.Fatalf("default prompt: code=%d stderr=%q out=%q", code, errOut, out)
	}

	// Explicit opt-in: deterministic Go docstring suggestion in every format.
	writeFile(t, repo, ".diffotter.json", `{"schemaVersion":1,"docstrings":{"enabled":true}}`)
	code, out, errOut = runCLI(t, repo, "review", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("enabled review: code=%d stderr=%q", code, errOut)
	}
	enabled := decodeReview(t, out)
	if len(enabled.Docstrings) != 1 || enabled.Docstrings[0].Symbol != "Add" ||
		enabled.Docstrings[0].Path != "calc.go" || !strings.Contains(enabled.Docstrings[0].Docstring, "// Add documents") {
		t.Fatalf("enabled docstrings = %+v", enabled.Docstrings)
	}
	if enabled.State != base.State || enabled.Verdict != base.Verdict || len(enabled.Findings) != len(base.Findings) {
		t.Fatalf("docstrings changed verdict/findings")
	}
	for _, format := range []string{"text", "markdown", "prompt"} {
		code, out, errOut = runCLI(t, repo, "review", "--format", format)
		if code != 0 || errOut != "" {
			t.Fatalf("format %s: code=%d stderr=%q", format, code, errOut)
		}
		if !strings.Contains(out, "Add documents the function with signature") {
			t.Fatalf("format %s missing docstring suggestion:\n%s", format, out)
		}
	}
	after, err := os.ReadFile(filepath.Join(repo, "calc.go"))
	if err != nil || string(after) != string(original) {
		t.Fatalf("review modified the working file: %q", string(after))
	}

	// Explicitly disabled and invalid docstrings key behavior.
	writeFile(t, repo, ".diffotter.json", `{"schemaVersion":1,"docstrings":{"enabled":false}}`)
	code, out, errOut = runCLI(t, repo, "review", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("disabled review: code=%d stderr=%q", code, errOut)
	}
	if disabled := decodeReview(t, out); len(disabled.Docstrings) != 0 {
		t.Fatalf("disabled docstrings = %+v", disabled.Docstrings)
	}
	writeFile(t, repo, ".diffotter.json", `{"schemaVersion":1,"docstrings":{"enabled":true,"autoApply":true}}`)
	if code, _, errOut := runCLI(t, repo, "review", "--format", "json"); code != 2 || !strings.Contains(errOut, "unknown field") {
		t.Fatalf("invalid docstrings key: code=%d stderr=%q", code, errOut)
	}
}
