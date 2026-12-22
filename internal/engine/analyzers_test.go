package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func TestBuiltinAnalyzersRegistry(t *testing.T) {
	specs := BuiltinAnalyzers()
	if len(specs) < 6 {
		t.Fatalf("expected at least 6 built-in analyzers, got %d", len(specs))
	}
	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		if spec.ID == "" || spec.Category == "" || spec.Title == "" || spec.Description == "" {
			t.Fatalf("incomplete analyzer spec: %+v", spec)
		}
		if !spec.Severity.Valid() {
			t.Fatalf("invalid severity in analyzer spec: %+v", spec)
		}
		if seen[spec.ID] {
			t.Fatalf("duplicate analyzer id %q", spec.ID)
		}
		seen[spec.ID] = true
	}
}

func TestExtendedAnalyzersPositiveAndNegative(t *testing.T) {
	patchText := strings.Join([]string{
		"diff --git a/app.go b/app.go",
		"--- /dev/null",
		"+++ b/app.go",
		"@@ -0,0 +1,11 @@",
		"+cfg := &tls.Config{InsecureSkipVerify: true}",
		"+os.Chmod(path, 0o777)",
		"+dsn := \"https://svc:s3cr3tPassw0rd@db.prod.internal/api\"",
		"+local := \"http://dev:localpassword@localhost:5432/app\"",
		"+example := \"https://user:placeholder123@api.example.com/v1\"",
		"+gitlab := \"glpat-0123456789abcdefghij\"",
		"+npm := \"npm_0123456789abcdefghijklmnopqrstuvwxyz\"",
		"+pypi := \"pypi-AgEIcHlwaS5vcmc0123456789abcdefghij\"",
		"+safe := \"hello world\"",
		"+  debugger;",
		"+pdb.set_trace()",
	}, "\n") + "\n"

	snap := testSnapshot(patchText, snapshot.File{Path: "app.go", Status: snapshot.FileAdded, Added: 11})
	res := Run(context.Background(), snap, Options{})
	validateResult(t, res)

	wantSubstrings := map[int]string{
		1:  "InsecureSkipVerify",
		2:  "0777",
		3:  "non-loopback",
		6:  "GitLab",
		7:  "npm",
		8:  "PyPI",
		10: "Debugger",
		11: "Python debugger",
	}
	gotByLine := map[int]review.Finding{}
	for _, f := range res.Findings {
		if len(f.Evidence) == 0 {
			t.Fatalf("finding missing evidence: %+v", f)
		}
		gotByLine[f.Evidence[0].StartLine] = f
	}
	for line, want := range wantSubstrings {
		f, ok := gotByLine[line]
		if !ok {
			t.Fatalf("missing expected finding on line %d (want %q); got=%+v", line, want, res.Findings)
		}
		if !strings.Contains(f.Message, want) {
			t.Fatalf("line %d message = %q, want substring %q", line, f.Message, want)
		}
	}
	for _, cleanLine := range []int{4, 5, 9} {
		if f, ok := gotByLine[cleanLine]; ok {
			t.Fatalf("unexpected finding on clean line %d: %+v", cleanLine, f)
		}
	}
}

func TestSecurityAnalyzersJSAndPython(t *testing.T) {
	patchText := strings.Join([]string{
		"diff --git a/ui.tsx b/ui.tsx",
		"--- /dev/null",
		"+++ b/ui.tsx",
		"@@ -0,0 +1,4 @@",
		"+const agent = { rejectUnauthorized: false }",
		"+return <div dangerouslySetInnerHTML={{ __html: raw }} />",
		"+requests.get(url, verify=False)",
		"+breakpoint()",
	}, "\n") + "\n"
	snap := testSnapshot(patchText, snapshot.File{Path: "ui.tsx", Status: snapshot.FileAdded, Added: 4})
	p, err := policy.Parse([]byte(`{
		"schemaVersion": 1,
		"suppressions": [{"category": "debug-leftover", "path": "ui.tsx", "reason": "allowed in test fixture"}]
	}`))
	if err != nil {
		t.Fatalf("parse policy: %v", err)
	}
	res := Run(context.Background(), snap, Options{Policy: p, PolicySource: "test.json"})
	validateResult(t, res)
	if len(res.Findings) != 3 {
		t.Fatalf("active findings = %d, want 3: %+v", len(res.Findings), res.Findings)
	}
	if len(res.Suppressed) != 1 || res.Suppressed[0].Finding.Category != "debug-leftover" {
		t.Fatalf("suppressed = %+v, want 1 debug-leftover", res.Suppressed)
	}
}

func TestGoASTAndFilePatchAnalyzers(t *testing.T) {
	goPatch := strings.Join([]string{
		"diff --git a/internal/svc/handler.go b/internal/svc/handler.go",
		"--- /dev/null",
		"+++ b/internal/svc/handler.go",
		"@@ -0,0 +1,19 @@",
		"+package svc",
		"+import (",
		"+  \"database/sql\"",
		"+  \"fmt\"",
		"+  \"net/http\"",
		"+)",
		"+func run(db *sql.DB, items []string, id string) {",
		"+  for _, item := range items {",
		"+    defer cleanup(item)",
		"+    func() { defer ok() }()",
		"+  }",
		"+  _, err := db.Query(\"SELECT * FROM users WHERE id=\" + id)",
		"+  if err != nil {}",
		"+  _, _ = db.Exec(fmt.Sprintf(\"DELETE FROM x WHERE id=%s\", id))",
		"+  _, _ = db.Query(\"SELECT * FROM users WHERE id=$1\", id)",
		"+  _ = &http.Client{}",
		"+  _ = &http.Client{Timeout: 5}",
		"+  _ = http.ListenAndServe(\":8080\", nil)",
		"+}",
	}, "\n") + "\n"
	res := Run(context.Background(), testSnapshot(goPatch, snapshot.File{Path: "internal/svc/handler.go", Status: snapshot.FileAdded, Added: 19}), Options{})
	validateResult(t, res)
	lines := map[int]string{}
	for _, f := range res.Findings {
		lines[f.Evidence[0].StartLine] = f.Message
	}
	for _, wantLine := range []int{9, 12, 13, 14, 16, 18} {
		if _, ok := lines[wantLine]; !ok {
			t.Fatalf("missing Go AST finding on line %d; got=%+v", wantLine, res.Findings)
		}
	}
	for _, cleanLine := range []int{10, 15, 17} {
		if msg, ok := lines[cleanLine]; ok {
			t.Fatalf("unexpected Go AST finding on clean line %d: %s", cleanLine, msg)
		}
	}

	// Test file skips http.Client{} warning.
	testGoPatch := "diff --git a/internal/svc/handler_test.go b/internal/svc/handler_test.go\n--- /dev/null\n+++ b/internal/svc/handler_test.go\n@@ -0,0 +1,4 @@\n+package svc\n+func TestX() {\n+  _ = &http.Client{}\n+}\n"
	resTest := Run(context.Background(), testSnapshot(testGoPatch, snapshot.File{Path: "internal/svc/handler_test.go", Status: snapshot.FileAdded, Added: 4}), Options{})
	if len(resTest.Findings) != 0 {
		t.Fatalf("expected 0 findings on *_test.go http.Client{}, got %+v", resTest.Findings)
	}

	// GitHub Actions, Dockerfile, SQL (Up vs Down), and JS/TS.
	ghaPatch := "diff --git a/.github/workflows/ci.yml b/.github/workflows/ci.yml\n--- /dev/null\n+++ b/.github/workflows/ci.yml\n@@ -0,0 +1,3 @@\n+      - uses: actions/checkout@main\n+      - run: echo ${{ github.event.pull_request.title }}\n+      - uses: actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683\n"
	resGHA := Run(context.Background(), testSnapshot(ghaPatch, snapshot.File{Path: ".github/workflows/ci.yml", Status: snapshot.FileAdded, Added: 3}), Options{})
	if len(resGHA.Findings) != 2 {
		t.Fatalf("GHA findings = %d, want 2: %+v", len(resGHA.Findings), resGHA.Findings)
	}

	dockerPatch := "diff --git a/Dockerfile b/Dockerfile\n--- /dev/null\n+++ b/Dockerfile\n@@ -0,0 +1,3 @@\n+FROM alpine:latest\n+USER root\n+RUN curl -sSL https://example.com/install.sh | sh\n"
	resDock := Run(context.Background(), testSnapshot(dockerPatch, snapshot.File{Path: "Dockerfile", Status: snapshot.FileAdded, Added: 3}), Options{})
	if len(resDock.Findings) != 3 {
		t.Fatalf("Docker findings = %d, want 3: %+v", len(resDock.Findings), resDock.Findings)
	}

	sqlPatch := strings.Join([]string{
		"diff --git a/internal/store/migrations/0009_test.sql b/internal/store/migrations/0009_test.sql",
		"--- /dev/null",
		"+++ b/internal/store/migrations/0009_test.sql",
		"@@ -0,0 +1,7 @@",
		"+-- +goose Up",
		"+DROP TABLE users;",
		"+DELETE FROM sessions;",
		"+DELETE FROM sessions WHERE expired = true;",
		"+-- +goose Down",
		"+DROP TABLE audit_log;",
		"+TRUNCATE TABLE sessions;",
	}, "\n") + "\n"
	resSQL := Run(context.Background(), testSnapshot(sqlPatch, snapshot.File{Path: "internal/store/migrations/0009_test.sql", Status: snapshot.FileAdded, Added: 7}), Options{})
	if len(resSQL.Findings) != 2 {
		t.Fatalf("SQL findings = %d, want 2 (ignoring Down section and WHERE-scoped DELETE): %+v", len(resSQL.Findings), resSQL.Findings)
	}

	jsPatch := "diff --git a/web/src/a.ts b/web/src/a.ts\n--- /dev/null\n+++ b/web/src/a.ts\n@@ -0,0 +1,4 @@\n+eval(userInput)\n+new Function(\"return 1\")\n+el.innerHTML = data\n+child_process.exec(`ls ${dir}`)\n"
	resJS := Run(context.Background(), testSnapshot(jsPatch, snapshot.File{Path: "web/src/a.ts", Status: snapshot.FileAdded, Added: 4}), Options{})
	if len(resJS.Findings) != 4 {
		t.Fatalf("JS findings = %d, want 4: %+v", len(resJS.Findings), resJS.Findings)
	}
}
