package suggest_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/suggest"
)

// TestGitApplyCheck verifies that generated suggestions apply cleanly with
// git apply --check on a fixture repo at the captured head working tree, and
// that the resulting file content matches the intended replacement. Rejected
// suggestions must leave the repo unchanged.
func TestGitApplyCheck(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	// Build a fixture repo: base commit, then apply the reviewed patch to
	// reach the head working tree.
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("init", "-q", "-b", "main")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")

	baseContent := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(baseContent), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "main.go")
	run("commit", "-q", "-m", "base")

	// The reviewed patch adds a debugger line and a TLS bypass line.
	// Base file has 7 lines; the hunk covers lines 5-7 (old) and 5-9 (new).
	reviewedPatch := `diff --git a/main.go b/main.go
--- a/main.go
+++ b/main.go
@@ -5,3 +5,5 @@
 func main() {
+	debugger;
+	_ = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
 	fmt.Println("hello")
 }
`
	// Apply the reviewed patch to reach the head working tree.
	cmd := exec.Command("git", "apply", "-")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(reviewedPatch)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git apply reviewed patch: %v\n%s", err, out)
	}

	// Parse the reviewed patch and generate suggestions.
	parsed := patch.Parse([]byte(reviewedPatch))
	var dbgLine, tlsLine int
	for _, f := range parsed {
		for _, line := range f.Added {
			trimmed := strings.TrimSpace(line.Text)
			if trimmed == "debugger;" {
				dbgLine = line.Number
			}
			if strings.Contains(line.Text, "InsecureSkipVerify") {
				tlsLine = line.Number
			}
		}
	}
	if dbgLine == 0 || tlsLine == 0 {
		t.Fatalf("dbgLine=%d tlsLine=%d, want both non-zero", dbgLine, tlsLine)
	}

	findings := []review.Finding{
		{
			ID:       "f_dbg",
			Severity: review.SeverityWarning,
			Category: "debug-leftover",
			Message:  "Debugger statement was left in added code.",
			Evidence: []review.Evidence{{Path: "main.go", Side: review.SideNew, StartLine: dbgLine, EndLine: dbgLine}},
		},
		{
			ID:       "f_tls",
			Severity: review.SeverityWarning,
			Category: "security",
			Message:  "TLS verification is disabled via InsecureSkipVerify: true.",
			Evidence: []review.Evidence{{Path: "main.go", Side: review.SideNew, StartLine: tlsLine, EndLine: tlsLine}},
		},
	}

	out := suggest.Generate(findings, parsed)

	// The debugger suggestion must pass git apply --check and produce the
	// expected file content.
	dbgSug := out[0].Suggestions
	if len(dbgSug) != 1 {
		t.Fatalf("debugger: got %d suggestions, want 1", len(dbgSug))
	}
	checkApply(t, dir, dbgSug[0].Diff)
	applyAndVerify(t, dir, dbgSug[0].Diff, "main.go", func(content string) bool {
		return !strings.Contains(content, "debugger;")
	})

	// Reset and verify the TLS suggestion.
	run("checkout", "--", "main.go")
	cmd = exec.Command("git", "apply", "-")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(reviewedPatch)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("re-apply reviewed patch: %v\n%s", err, out)
	}

	tlsSug := out[1].Suggestions
	if len(tlsSug) != 1 {
		t.Fatalf("tls: got %d suggestions, want 1", len(tlsSug))
	}
	checkApply(t, dir, tlsSug[0].Diff)
	applyAndVerify(t, dir, tlsSug[0].Diff, "main.go", func(content string) bool {
		return strings.Contains(content, "InsecureSkipVerify: false") &&
			!strings.Contains(content, "InsecureSkipVerify: true")
	})
}

// TestGitApplyCheckRejected leaves the repo unchanged for invalid suggestions.
func TestGitApplyCheckRejected(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	content := "package main\n\nfunc main() {\n\tdebugger;\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "main.go")
	run("commit", "-q", "-m", "base")

	before, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}

	// A suggestion targeting a different path must not apply.
	badDiff := "--- a/other.go\n+++ b/other.go\n@@ -1,1 +1,1 @@\n-x\n+y\n"
	cmd := exec.Command("git", "apply", "--check", "-")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(badDiff)
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("git apply --check should have failed for wrong path:\n%s", out)
	}

	after, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Error("repo changed after rejected suggestion")
	}
}

func checkApply(t *testing.T, dir, diff string) {
	t.Helper()
	cmd := exec.Command("git", "apply", "--check", "-")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(diff)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git apply --check failed:\n%s\ndiff:\n%s", out, diff)
	}
}

func applyAndVerify(t *testing.T, dir, diff, path string, want func(string) bool) {
	t.Helper()
	cmd := exec.Command("git", "apply", "-")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(diff)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git apply failed: %v\n%s\ndiff:\n%s", err, out, diff)
	}
	content, err := os.ReadFile(filepath.Join(dir, path))
	if err != nil {
		t.Fatal(err)
	}
	if !want(string(content)) {
		t.Errorf("resulting content does not match expectation:\n%s", content)
	}
}
