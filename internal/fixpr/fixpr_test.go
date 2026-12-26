package fixpr

import (
	"strings"
	"testing"
)

const sampleFile = "package main\n\nfunc main() {\n\tdebugger;\n\tprintln(\"hi\")\n}\n"

const sampleDiff = `--- a/app.go
+++ b/app.go
@@ -2,5 +2,4 @@
 
 func main() {
-	debugger;
 	println("hi")
 }
`

func TestApplyRemovesDebuggerLine(t *testing.T) {
	got, err := Apply([]byte(sampleFile), sampleDiff)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	want := "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestApplyReplacesLine(t *testing.T) {
	file := "a\nverify=False\nb\n"
	diff := "--- a/app.py\n+++ b/app.py\n@@ -1,3 +1,3 @@\n a\n-verify=False\n+verify=True\n b\n"
	got, err := Apply([]byte(file), diff)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "a\nverify=True\nb\n" {
		t.Fatalf("got %q", got)
	}
}

func TestApplyRejectsStaleContext(t *testing.T) {
	file := "package main\n\nfunc main() {\n\tprintln(\"changed\")\n}\n"
	if _, err := Apply([]byte(file), sampleDiff); err == nil {
		t.Fatal("expected stale hunk to fail")
	}
}

func TestParseDiffRejectsMultiFileAndHeaderInjection(t *testing.T) {
	bad := []string{
		"diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1,1 +1,1 @@\n-a\n+b\n",
		"--- a/x\n+++ b/x\n@@ -1,1 +1,1 @@\n-a\n+b\n--- a/y\n+++ b/y\n@@ -1,1 +1,1 @@\n-c\n+d\n",
		"--- a/x\n+++ b/x\n@@ -1,2 +1,1 @@\n-a\n+b\n",
	}
	for _, diff := range bad {
		if _, err := ParseDiff(diff); err == nil {
			t.Fatalf("expected diff to be rejected: %q", diff)
		}
	}
}

func TestTitleAndBody(t *testing.T) {
	title := Title(7, 2)
	if title != "fix: apply 2 DiffOtter suggestion(s) for #7" {
		t.Fatalf("title %q", title)
	}
	body := Body(BodyInput{
		PRNumber:     7,
		PRTitle:      "add handler",
		PRURL:        "https://github.com/o/r/pull/7",
		HeadSHA:      "abc123",
		RunID:        "run1",
		Applied:      []AppliedFinding{{Title: "Remove debugger statement", Path: "app.go", Line: 4}},
		Skipped:      []string{"`x.go`: stale suggestion"},
		DashboardURL: "https://diffotter.example/",
	})
	for _, want := range []string{
		"https://github.com/o/r/pull/7",
		"https://diffotter.example",
		"`app.go:4` Remove debugger statement",
		"`x.go`: stale suggestion",
		"<!-- diffotter:fix-pr=run=run1:head=abc123 -->",
		"never merges",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q:\n%s", want, body)
		}
	}
}
