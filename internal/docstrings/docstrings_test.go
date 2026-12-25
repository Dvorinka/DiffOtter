package docstrings

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

const newFilePatch = `diff --git a/calc.go b/calc.go
new file mode 100644
--- /dev/null
+++ b/calc.go
@@ -0,0 +1,14 @@
+package calc
+
+// Existing documents an already documented helper.
+func Existing() int { return 1 }
+
+func Add(a, b int) int {
+	return a + b
+}
+
+func (c *Cache) Get(key string) string {
+	return key
+}
+
+func init() {}
`

func TestGenerateGoASTFixtureAndGitApply(t *testing.T) {
	parsed := patch.Parse([]byte(newFilePatch))
	first := Generate(parsed)
	second := Generate(parsed)
	if fmt.Sprintf("%+v", first) != fmt.Sprintf("%+v", second) {
		t.Fatalf("generation is not deterministic")
	}
	if len(first) != 2 {
		t.Fatalf("suggestions = %+v, want Add and Get (Existing documented, init skipped)", first)
	}
	if first[0].Symbol != "Add" || first[0].Path != "calc.go" || first[0].StartLine != 6 || first[0].EndLine != 6 {
		t.Fatalf("first = %+v", first[0])
	}
	if first[0].Language != "go" || !strings.Contains(first[0].Signature, "func Add(a, b int) int") {
		t.Fatalf("first signature = %+v", first[0])
	}
	if !strings.HasPrefix(first[0].Docstring, "// Add documents the function with signature:") {
		t.Fatalf("docstring = %q", first[0].Docstring)
	}
	if first[1].Symbol != "Get" || first[1].StartLine != 10 || !strings.Contains(first[1].Signature, "func (c *Cache) Get(key string) string") {
		t.Fatalf("second = %+v", first[1])
	}
	for _, s := range first {
		if err := s.Validate(); err != nil {
			t.Fatalf("validate %s: %v", s.Symbol, err)
		}
		if !strings.Contains(s.Diff, "+"+s.Docstring+"\n") {
			t.Fatalf("diff missing docstring insert:\n%s", s.Diff)
		}
		if strings.Contains(s.Diff, "-") && strings.Contains(strings.Split(s.Diff, "\n")[3], "-") {
			t.Fatalf("insertion suggestion must not delete lines:\n%s", s.Diff)
		}
	}

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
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
	// Create head file content by applying the reviewed new-file patch.
	cmd := exec.Command("git", "apply", "-")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(newFilePatch)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git apply fixture: %v\n%s", err, out)
	}
	for _, s := range first {
		check := exec.Command("git", "apply", "--check", "-")
		check.Dir = dir
		check.Stdin = strings.NewReader(s.Diff)
		if out, err := check.CombinedOutput(); err != nil {
			t.Fatalf("git apply --check %s: %v\n%s\n%s", s.Symbol, err, out, s.Diff)
		}
	}
	if out, err := (func() ([]byte, error) {
		c := exec.Command("git", "apply", "-")
		c.Dir = dir
		c.Stdin = strings.NewReader(first[0].Diff)
		return c.CombinedOutput()
	})(); err != nil {
		t.Fatalf("git apply suggestion: %v\n%s", err, out)
	}
	content, err := os.ReadFile(filepath.Join(dir, "calc.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), first[0].Docstring+"\nfunc Add(a, b int) int {") {
		t.Fatalf("applied doc comment missing:\n%s", content)
	}
}

func TestGenerateSkipsTestsNonGoAndPartialHunks(t *testing.T) {
	parsed := patch.Parse([]byte(`diff --git a/calc_test.go b/calc_test.go
new file mode 100644
--- /dev/null
+++ b/calc_test.go
@@ -0,0 +1,3 @@
+package calc
+
+func TestAdd(t *testing.T) {}
diff --git a/note.py b/note.py
new file mode 100644
--- /dev/null
+++ b/note.py
@@ -0,0 +1,2 @@
+def add(a, b):
+    return a + b
diff --git a/partial.go b/partial.go
--- a/partial.go
+++ b/partial.go
@@ -10,2 +10,3 @@ func hidden() {
+	x := 1
 	return
 }
`))
	if got := Generate(parsed); len(got) != 0 {
		t.Fatalf("unexpected suggestions for skipped fixtures: %+v", got)
	}
}

func TestGenerateModifiedFunctionDeclarationAndLimit(t *testing.T) {
	parsed := patch.Parse([]byte(`diff --git a/mod.go b/mod.go
--- a/mod.go
+++ b/mod.go
@@ -1,4 +1,5 @@
 package mod
 
 func Changed(n int) int {
+	n++
 	return n
 }
`))
	got := Generate(parsed)
	if len(got) != 1 || got[0].Symbol != "Changed" || got[0].StartLine != 3 {
		t.Fatalf("modified suggestions = %+v", got)
	}
	if err := got[0].Validate(); err != nil {
		t.Fatal(err)
	}

	var b strings.Builder
	b.WriteString("diff --git a/many.go b/many.go\nnew file mode 100644\n--- /dev/null\n+++ b/many.go\n@@ -0,0 +1,27 @@\n+package many\n+\n")
	for i := 0; i < 25; i++ {
		fmt.Fprintf(&b, "+func F%d() int { return %d }\n", i, i)
	}
	limited := Generate(patch.Parse([]byte(b.String())))
	if len(limited) != review.MaxDocstringSuggestions {
		t.Fatalf("limited = %d, want %d", len(limited), review.MaxDocstringSuggestions)
	}
}
