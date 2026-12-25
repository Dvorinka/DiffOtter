package suggest

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

// fixturePatch returns a parsed patch with one Go file containing an added
// debugger statement and an added TLS bypass, plus a Python file.
func fixturePatch(t *testing.T) []patch.File {
	t.Helper()
	data := `diff --git a/app.go b/app.go
index 111..222 100644
--- a/app.go
+++ b/app.go
@@ -10,6 +10,8 @@ func handler() {
 	ctx := context.Background()
+	debugger;
+	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
 	return nil
 }
diff --git a/script.py b/script.py
index 333..444 100644
--- a/script.py
+++ b/script.py
@@ -1,5 +1,6 @@
 import requests
 def fetch():
     try:
         return requests.get(url, verify=False)
     except:
         pass
`
	parsed := patch.Parse([]byte(data))
	if len(parsed) != 2 {
		t.Fatalf("parsed %d files, want 2", len(parsed))
	}
	return parsed
}

func findingFor(category, message, path string, line int) review.Finding {
	return review.Finding{
		ID:       "f_test",
		Severity: review.SeverityWarning,
		Category: category,
		Message:  message,
		Evidence: []review.Evidence{{
			Path:      path,
			Side:      review.SideNew,
			StartLine: line,
			EndLine:   line,
		}},
	}
}

// addedLineNumber finds the new-side line number of the first added line
// whose trimmed text equals want in the named file.
func addedLineNumber(t *testing.T, parsed []patch.File, path, want string) int {
	t.Helper()
	for _, f := range parsed {
		if f.Path != path {
			continue
		}
		for _, line := range f.Added {
			if strings.TrimSpace(line.Text) == want {
				return line.Number
			}
		}
	}
	t.Fatalf("could not find added line %q in %s", want, path)
	return 0
}

// appFile returns the parsed patch.File for app.go.
func appFile(t *testing.T, parsed []patch.File) patch.File {
	t.Helper()
	for _, f := range parsed {
		if f.Path == "app.go" {
			return f
		}
	}
	t.Fatal("app.go not found in parsed patch")
	return patch.File{}
}

func TestGenerateDebugLeftover(t *testing.T) {
	parsed := fixturePatch(t)
	dbgLine := addedLineNumber(t, parsed, "app.go", "debugger;")
	findings := []review.Finding{
		findingFor("debug-leftover", "Debugger statement was left in added code.", "app.go", dbgLine),
	}
	out := Generate(findings, parsed)
	if len(out) != 1 {
		t.Fatalf("got %d findings, want 1", len(out))
	}
	sugs := out[0].Suggestions
	if len(sugs) != 1 {
		t.Fatalf("got %d suggestions, want 1", len(sugs))
	}
	s := sugs[0]
	if s.Path != "app.go" {
		t.Errorf("path = %q, want app.go", s.Path)
	}
	if s.Side != review.SideNew {
		t.Errorf("side = %q, want new", s.Side)
	}
	if !strings.Contains(s.Diff, "-") || !strings.Contains(s.Diff, "debugger;") {
		t.Errorf("diff does not remove the debugger line:\n%s", s.Diff)
	}
	if strings.Contains(s.Diff, "+debugger") || strings.Contains(s.Diff, "+\tdebugger") {
		t.Errorf("diff should not add a debugger line:\n%s", s.Diff)
	}
	if !strings.HasPrefix(s.Diff, "--- a/app.go\n+++ b/app.go\n@@") {
		t.Errorf("diff missing headers:\n%s", s.Diff)
	}
}

func TestGenerateTLSBypass(t *testing.T) {
	parsed := fixturePatch(t)
	var tlsLine int
	for _, f := range parsed {
		if f.Path != "app.go" {
			continue
		}
		for _, line := range f.Added {
			if strings.Contains(line.Text, "InsecureSkipVerify") {
				tlsLine = line.Number
			}
		}
	}
	if tlsLine == 0 {
		t.Fatal("could not find InsecureSkipVerify added line")
	}
	findings := []review.Finding{
		findingFor("security", "TLS verification is disabled via InsecureSkipVerify: true.", "app.go", tlsLine),
	}
	out := Generate(findings, parsed)
	sugs := out[0].Suggestions
	if len(sugs) != 1 {
		t.Fatalf("got %d suggestions, want 1", len(sugs))
	}
	s := sugs[0]
	if !strings.Contains(s.Diff, "InsecureSkipVerify: false") {
		t.Errorf("diff does not flip to false:\n%s", s.Diff)
	}
	if !strings.Contains(s.Diff, "InsecureSkipVerify: true") {
		t.Errorf("diff should show the old true value as removed:\n%s", s.Diff)
	}
}

func TestGeneratePyBareExcept(t *testing.T) {
	data := `diff --git a/script.py b/script.py
--- a/script.py
+++ b/script.py
@@ -1,3 +1,4 @@
 import requests
 def fetch():
+    except:
     try:
         pass
`
	parsed := patch.Parse([]byte(data))
	line := addedLineNumber(t, parsed, "script.py", "except:")
	findings := []review.Finding{
		findingFor("correctness", "Bare `except:` catches KeyboardInterrupt and SystemExit; catch a specific exception type.", "script.py", line),
	}
	out := Generate(findings, parsed)
	sugs := out[0].Suggestions
	if len(sugs) != 1 {
		t.Fatalf("got %d suggestions, want 1", len(sugs))
	}
	if !strings.Contains(sugs[0].Diff, "except Exception:") {
		t.Errorf("diff does not add except Exception:\n%s", sugs[0].Diff)
	}
}

func TestGenerateUnsupportedCategory(t *testing.T) {
	parsed := fixturePatch(t)
	dbgLine := addedLineNumber(t, parsed, "app.go", "debugger;")
	findings := []review.Finding{
		findingFor("secret", "Possible credential was added.", "app.go", dbgLine),
		findingFor("merge-conflict", "A merge conflict marker is present.", "app.go", dbgLine),
	}
	out := Generate(findings, parsed)
	for _, f := range out {
		if len(f.Suggestions) != 0 {
			t.Errorf("category %q got %d suggestions, want 0", f.Category, len(f.Suggestions))
		}
	}
}

func TestGenerateOldSideAnchor(t *testing.T) {
	parsed := fixturePatch(t)
	dbgLine := addedLineNumber(t, parsed, "app.go", "debugger;")
	f := findingFor("debug-leftover", "Debugger statement was left in added code.", "app.go", dbgLine)
	f.Evidence[0].Side = review.SideOld
	out := Generate([]review.Finding{f}, parsed)
	if len(out[0].Suggestions) != 0 {
		t.Errorf("old-side anchor got %d suggestions, want 0", len(out[0].Suggestions))
	}
}

func TestGenerateOutOfRangeLine(t *testing.T) {
	parsed := fixturePatch(t)
	findings := []review.Finding{
		findingFor("debug-leftover", "Debugger statement was left in added code.", "app.go", 9999),
	}
	out := Generate(findings, parsed)
	if len(out[0].Suggestions) != 0 {
		t.Errorf("out-of-range line got %d suggestions, want 0", len(out[0].Suggestions))
	}
}

func TestGeneratePathMismatch(t *testing.T) {
	parsed := fixturePatch(t)
	dbgLine := addedLineNumber(t, parsed, "app.go", "debugger;")
	findings := []review.Finding{
		findingFor("debug-leftover", "Debugger statement was left in added code.", "nonexistent.go", dbgLine),
	}
	out := Generate(findings, parsed)
	if len(out[0].Suggestions) != 0 {
		t.Errorf("path mismatch got %d suggestions, want 0", len(out[0].Suggestions))
	}
}

func TestGenerateMultiLineAnchor(t *testing.T) {
	parsed := fixturePatch(t)
	dbgLine := addedLineNumber(t, parsed, "app.go", "debugger;")
	f := findingFor("debug-leftover", "Debugger statement was left in added code.", "app.go", dbgLine)
	f.Evidence[0].EndLine = dbgLine + 1
	out := Generate([]review.Finding{f}, parsed)
	if len(out[0].Suggestions) != 0 {
		t.Errorf("multi-line anchor got %d suggestions, want 0", len(out[0].Suggestions))
	}
}

func TestGenerateDeterministic(t *testing.T) {
	parsed := fixturePatch(t)
	var tlsLine int
	for _, f := range parsed {
		if f.Path != "app.go" {
			continue
		}
		for _, line := range f.Added {
			if strings.Contains(line.Text, "InsecureSkipVerify") {
				tlsLine = line.Number
			}
		}
	}
	findings := []review.Finding{
		findingFor("security", "TLS verification is disabled via InsecureSkipVerify: true.", "app.go", tlsLine),
	}
	first := Generate(findings, parsed)
	second := Generate(findings, parsed)
	if len(first) != len(second) {
		t.Fatal("deterministic: different result lengths")
	}
	for i := range first {
		if len(first[i].Suggestions) != len(second[i].Suggestions) {
			t.Fatal("deterministic: different suggestion counts")
		}
		for j := range first[i].Suggestions {
			if first[i].Suggestions[j].Diff != second[i].Suggestions[j].Diff {
				t.Errorf("deterministic: diff differs between runs:\n%s\n---\n%s",
					first[i].Suggestions[j].Diff, second[i].Suggestions[j].Diff)
			}
		}
	}
}

func TestGenerateEmptyInputs(t *testing.T) {
	parsed := fixturePatch(t)
	if out := Generate(nil, parsed); len(out) != 0 {
		t.Errorf("nil findings: got %d, want 0", len(out))
	}
	findings := []review.Finding{findingFor("debug-leftover", "x", "app.go", 1)}
	if out := Generate(findings, nil); len(out) != 1 || len(out[0].Suggestions) != 0 {
		t.Errorf("nil parsed: got suggestions, want none")
	}
}

func TestValidateRejectsInjectedDiff(t *testing.T) {
	parsed := fixturePatch(t)
	file := appFile(t, parsed)
	dbgLine := addedLineNumber(t, parsed, "app.go", "debugger;")
	finding := findingFor("debug-leftover", "Debugger statement was left in added code.", "app.go", dbgLine)

	cases := []struct {
		name string
		diff string
	}{
		{"diff-git-header", "diff --git a/app.go b/app.go\n--- a/app.go\n+++ b/app.go\n@@ -12,1 +12,1 @@\n-debugger;\n"},
		{"multi-hunk", "--- a/app.go\n+++ b/app.go\n@@ -12,1 +12,1 @@\n-debugger;\n@@ -20,1 +20,1 @@\n-x\n+y\n"},
		{"rename-header", "--- a/app.go\n+++ b/app.go\nrename from app.go\n@@ -12,1 +12,1 @@\n-debugger;\n"},
		{"binary", "--- a/app.go\n+++ b/app.go\nBinary files a/app.go and b/app.go differ\n"},
		{"wrong-path", "--- a/other.go\n+++ b/other.go\n@@ -12,1 +12,1 @@\n-debugger;\n"},
		{"absolute-path", "--- a//etc/passwd\n+++ b//etc/passwd\n@@ -12,1 +12,1 @@\n-debugger;\n"},
		{"traversal", "--- a/../etc/passwd\n+++ b/../etc/passwd\n@@ -12,1 +12,1 @@\n-debugger;\n"},
		{"no-hunk-header", "--- a/app.go\n+++ b/app.go\n-debugger;\n"},
		{"malformed-line", "--- a/app.go\n+++ b/app.go\n@@ -12,1 +12,1 @@\n?debugger;\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := review.Suggestion{
				Title:     "Remove debugger statement",
				Summary:   "Delete the leftover debugger breakpoint line.",
				Path:      "app.go",
				Side:      review.SideNew,
				StartLine: dbgLine,
				EndLine:   dbgLine,
				Diff:      tc.diff,
			}
			if err := Validate(s, finding, file); err == nil {
				t.Errorf("expected rejection for %s, got none", tc.name)
			}
		})
	}
}

func TestValidateRejectsSecretInDiff(t *testing.T) {
	parsed := fixturePatch(t)
	file := appFile(t, parsed)
	dbgLine := addedLineNumber(t, parsed, "app.go", "debugger;")
	finding := findingFor("debug-leftover", "Debugger statement was left in added code.", "app.go", dbgLine)
	s := review.Suggestion{
		Title:     "Remove debugger statement",
		Summary:   "Delete the leftover debugger breakpoint line.",
		Path:      "app.go",
		Side:      review.SideNew,
		StartLine: dbgLine,
		EndLine:   dbgLine,
		Diff:      "--- a/app.go\n+++ b/app.go\n@@ -12,1 +12,1 @@\n-debugger; // ghp_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\n",
	}
	if err := Validate(s, finding, file); err == nil {
		t.Error("expected rejection for secret in diff, got none")
	}
}

func TestValidateRejectsPathMismatch(t *testing.T) {
	parsed := fixturePatch(t)
	file := appFile(t, parsed)
	dbgLine := addedLineNumber(t, parsed, "app.go", "debugger;")
	finding := findingFor("debug-leftover", "Debugger statement was left in added code.", "app.go", dbgLine)
	s := review.Suggestion{
		Title:     "Remove debugger statement",
		Summary:   "Delete the leftover debugger breakpoint line.",
		Path:      "other.go",
		Side:      review.SideNew,
		StartLine: dbgLine,
		EndLine:   dbgLine,
		Diff:      "--- a/other.go\n+++ b/other.go\n@@ -12,1 +12,1 @@\n-debugger;\n",
	}
	if err := Validate(s, finding, file); err == nil {
		t.Error("expected rejection for path mismatch, got none")
	}
}

func TestValidateRejectsOldSide(t *testing.T) {
	parsed := fixturePatch(t)
	file := appFile(t, parsed)
	dbgLine := addedLineNumber(t, parsed, "app.go", "debugger;")
	finding := findingFor("debug-leftover", "Debugger statement was left in added code.", "app.go", dbgLine)
	s := review.Suggestion{
		Title:     "Remove debugger statement",
		Summary:   "Delete the leftover debugger breakpoint line.",
		Path:      "app.go",
		Side:      review.SideOld,
		StartLine: dbgLine,
		EndLine:   dbgLine,
		Diff:      "--- a/app.go\n+++ b/app.go\n@@ -12,1 +12,1 @@\n-debugger;\n",
	}
	if err := Validate(s, finding, file); err == nil {
		t.Error("expected rejection for old side, got none")
	}
}

func TestValidateRejectsOutOfRange(t *testing.T) {
	parsed := fixturePatch(t)
	file := appFile(t, parsed)
	dbgLine := addedLineNumber(t, parsed, "app.go", "debugger;")
	finding := findingFor("debug-leftover", "Debugger statement was left in added code.", "app.go", dbgLine)
	s := review.Suggestion{
		Title:     "Remove debugger statement",
		Summary:   "Delete the leftover debugger breakpoint line.",
		Path:      "app.go",
		Side:      review.SideNew,
		StartLine: 9999,
		EndLine:   9999,
		Diff:      "--- a/app.go\n+++ b/app.go\n@@ -9999,1 +9999,1 @@\n-debugger;\n",
	}
	if err := Validate(s, finding, file); err == nil {
		t.Error("expected rejection for out-of-range line, got none")
	}
}

func TestValidateRejectsOversizedDiff(t *testing.T) {
	parsed := fixturePatch(t)
	file := appFile(t, parsed)
	dbgLine := addedLineNumber(t, parsed, "app.go", "debugger;")
	finding := findingFor("debug-leftover", "Debugger statement was left in added code.", "app.go", dbgLine)
	bigDiff := "--- a/app.go\n+++ b/app.go\n@@ -12,1 +12,1 @@\n" + strings.Repeat("-x\n", 5000)
	s := review.Suggestion{
		Title:     "Remove debugger statement",
		Summary:   "Delete the leftover debugger breakpoint line.",
		Path:      "app.go",
		Side:      review.SideNew,
		StartLine: dbgLine,
		EndLine:   dbgLine,
		Diff:      bigDiff,
	}
	if err := Validate(s, finding, file); err == nil {
		t.Error("expected rejection for oversized diff, got none")
	}
}

func TestValidateRejectsNonAddedLine(t *testing.T) {
	parsed := fixturePatch(t)
	file := appFile(t, parsed)
	// Line 10 is a context line (ctx := context.Background()), not an added line.
	finding := findingFor("debug-leftover", "Debugger statement was left in added code.", "app.go", 10)
	s := review.Suggestion{
		Title:     "Remove debugger statement",
		Summary:   "Delete the leftover debugger breakpoint line.",
		Path:      "app.go",
		Side:      review.SideNew,
		StartLine: 10,
		EndLine:   10,
		Diff:      "--- a/app.go\n+++ b/app.go\n@@ -10,1 +10,1 @@\n-\tctx := context.Background()\n",
	}
	if err := Validate(s, finding, file); err == nil {
		t.Error("expected rejection for non-added line, got none")
	}
}
