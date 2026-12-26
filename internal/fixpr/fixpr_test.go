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
		Conflicts:    []string{"Remove second debugger statement (`app.go`): conflicts with another suggestion near line 4"},
		Skipped:      []string{"`x.go`: stale suggestion"},
		DashboardURL: "https://diffotter.example/",
	})
	for _, want := range []string{
		"https://github.com/o/r/pull/7",
		"Review details (sign-in required): https://diffotter.example",
		"`app.go:4` Remove debugger statement",
		"## Conflicts",
		"conflicts with another suggestion near line 4",
		"`x.go`: stale suggestion",
		"<!-- diffotter:fix-pr=run=run1:head=abc123 -->",
		"never merges",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q:\n%s", want, body)
		}
	}
	// No dashboard configuration means no dashboard line; unsafe URLs are
	// omitted and untrusted titles cannot forge the reconciliation marker.
	noDash := Body(BodyInput{PRNumber: 7, HeadSHA: "abc123", RunID: "run1", Applied: []AppliedFinding{{Title: "Fix <!-- diffotter:forged -->", Path: "app.go", Line: 1}}, DashboardURL: "javascript:alert(1)"})
	if strings.Contains(noDash, "Review details") || strings.Contains(noDash, "javascript:") {
		t.Fatalf("unsafe or unset dashboard URL leaked:\n%s", noDash)
	}
	if strings.Count(noDash, "<!--") != 1 {
		t.Fatalf("forged HTML comment not neutralized:\n%s", noDash)
	}
}

func TestParseDiffCRLFEmptyContextAndSoleLineDeletion(t *testing.T) {
	// CRLF diff with an empty context line (stripped to a blank line) and a
	// standard sole-line deletion header (@@ -1 +0,0 @@) must parse and apply.
	crlfFile := "only line\r\n"
	diff := "--- a/only.txt\r\n+++ b/only.txt\r\n@@ -1 +0,0 @@\r\n-only line\r\n"
	got, err := Apply([]byte(crlfFile), diff)
	if err != nil {
		t.Fatalf("apply sole deletion: %v", err)
	}
	if string(got) != "" {
		t.Fatalf("sole deletion result = %q, want empty file", got)
	}
	crlf := "a\r\n\r\nb\r\n"
	emptyContextDiff := "--- a/app.txt\r\n+++ b/app.txt\r\n@@ -1,3 +1,3 @@\r\n a\r\n\r\n-b\r\n+c\r\n"
	if _, err := ParseDiff(emptyContextDiff); err != nil {
		t.Fatalf("parse empty context line: %v", err)
	}
	got, err = Apply([]byte(crlf), emptyContextDiff)
	if err != nil {
		t.Fatalf("apply CRLF replacement: %v", err)
	}
	if string(got) != "a\r\n\r\nc\r\n" {
		t.Fatalf("CRLF replacement result = %q", got)
	}
	// Deleting the sole line without a trailing newline also yields empty.
	got, err = Apply([]byte("only line"), "--- a/only.txt\n+++ b/only.txt\n@@ -1,1 +0,0 @@\n-only line\n")
	if err != nil || string(got) != "" {
		t.Fatalf("sole-line no-newline deletion = %q err=%v", got, err)
	}
}

func TestParseDiffRejectsUnsafePathsAndOversizedDiff(t *testing.T) {
	badDiffs := []string{
		"--- a/../secret.txt\n+++ b/../secret.txt\n@@ -1,1 +1,1 @@\n-a\n+b\n",
		"--- a//etc/passwd\n+++ b//etc/passwd\n@@ -1,1 +1,1 @@\n-a\n+b\n",
		"--- a/dir\\file.txt\n+++ b/dir\\file.txt\n@@ -1,1 +1,1 @@\n-a\n+b\n",
		"--- a/old.txt\n+++ b/new.txt\n@@ -1,1 +1,1 @@\n-a\n+b\n",
	}
	for _, diff := range badDiffs {
		if _, err := ParseDiff(diff); err == nil {
			t.Fatalf("unsafe diff accepted: %q", diff)
		}
	}
	oversized := "--- a/x\n+++ b/x\n@@ -1,1 +1,1 @@\n-a\n+" + strings.Repeat("b", MaxDiffBytes) + "\n"
	if _, err := ParseDiff(oversized); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("oversized diff error = %v", err)
	}
	var manyLines strings.Builder
	manyLines.WriteString("--- a/x\n+++ b/x\n@@ -1,1 +1,1 @@\n-a\n+b\n")
	for i := 0; i < MaxDiffLines; i++ {
		manyLines.WriteString(" \n")
	}
	if _, err := ParseDiff(manyLines.String()); err == nil {
		t.Fatal("over-limit line count accepted")
	}
}

func TestApplyForPathRejectsMismatchAndStaleDuplicateLines(t *testing.T) {
	content := []byte("keep\nsame\nsame\n")
	diff := "--- a/app.go\n+++ b/app.go\n@@ -2,1 +2,1 @@\n-same\n+changed\n"
	if _, err := ApplyForPath(content, "other.go", diff); err == nil {
		t.Fatal("path mismatch accepted")
	}
	got, err := ApplyForPath(content, "app.go", diff)
	if err != nil {
		t.Fatalf("apply at exact line: %v", err)
	}
	if string(got) != "keep\nchanged\nsame\n" {
		t.Fatalf("exact line replacement = %q", got)
	}
	// Moving the matching text elsewhere must not be silently applied when
	// the declared line is stale.
	stale := []byte("same\nkeep\nsame\n")
	if _, err := Apply(stale, diff); err == nil {
		t.Fatal("stale line number matched a duplicate line elsewhere")
	}
}

func TestApplyAtomicAdjacentAndConflictingSuggestions(t *testing.T) {
	content := []byte("package main\n\tdebugger;\n\tdebugger;\n")
	first := Edit{Key: "first", Path: "app.go", Diff: "--- a/app.go\n+++ b/app.go\n@@ -1,2 +1,1 @@\n package main\n-\tdebugger;\n"}
	second := Edit{Key: "second", Path: "app.go", Diff: "--- a/app.go\n+++ b/app.go\n@@ -2,2 +2,1 @@\n \tdebugger;\n-\tdebugger;\n"}
	conflict := Edit{Key: "conflict", Path: "app.go", Diff: "--- a/app.go\n+++ b/app.go\n@@ -1,2 +1,2 @@\n package main\n-\tdebugger;\n+\tprintln(\"x\")\n"}
	stale := Edit{Key: "stale", Path: "app.go", Diff: "--- a/app.go\n+++ b/app.go\n@@ -1,2 +1,2 @@\n package main\n-\tprintln(\"missing\")\n+\tprintln(\"x\")\n"}
	wrongPath := Edit{Key: "wrong", Path: "other.go", Diff: second.Diff}
	result := ApplyAtomic(content, "app.go", []Edit{first, second, conflict, stale, wrongPath})
	if string(result.Content) != "package main\n" {
		t.Fatalf("atomic result = %q, want both adjacent debuggers removed", result.Content)
	}
	if strings.Join(result.Applied, ",") != "first,second" {
		t.Fatalf("applied = %v, want first,second", result.Applied)
	}
	if len(result.Conflicts) != 3 {
		t.Fatalf("conflicts = %+v, want 3", result.Conflicts)
	}
	reasons := map[string]string{}
	for _, c := range result.Conflicts {
		reasons[c.Key] = c.Reason
	}
	if !strings.Contains(reasons["conflict"], "conflicts with another suggestion near line 1") &&
		!strings.Contains(reasons["conflict"], "conflicts with another suggestion near line 2") {
		t.Fatalf("conflict reason = %q", reasons["conflict"])
	}
	if !strings.Contains(reasons["stale"], "no longer matches") {
		t.Fatalf("stale reason = %q", reasons["stale"])
	}
	if !strings.Contains(reasons["wrong"], "does not match target path") {
		t.Fatalf("wrong path reason = %q", reasons["wrong"])
	}
}

func TestApplyAtomicPreservesCRLFAndNoOps(t *testing.T) {
	content := []byte("a\r\nverify=False\r\nb\r\n")
	edit := Edit{Key: "tls", Path: "app.py", Diff: "--- a/app.py\n+++ b/app.py\n@@ -1,3 +1,3 @@\n a\n-verify=False\n+verify=True\n b\n"}
	result := ApplyAtomic(content, "app.py", []Edit{edit})
	if string(result.Content) != "a\r\nverify=True\r\nb\r\n" {
		t.Fatalf("CRLF atomic result = %q", result.Content)
	}
	if len(result.Applied) != 1 || len(result.Conflicts) != 0 {
		t.Fatalf("result = %+v", result)
	}
	noop := Edit{Key: "noop", Path: "app.py", Diff: "--- a/app.py\n+++ b/app.py\n@@ -1,3 +1,3 @@\n a\n-verify=False\n+verify=False\n b\n"}
	noopResult := ApplyAtomic(content, "app.py", []Edit{noop})
	if len(noopResult.Applied) != 0 || len(noopResult.Conflicts) != 1 || string(noopResult.Content) != string(content) {
		t.Fatalf("no-op result = %+v", noopResult)
	}
	if noopResult.Conflicts[0].Reason != "suggestion makes no changes" {
		t.Fatalf("no-op reason = %q", noopResult.Conflicts[0].Reason)
	}
}
