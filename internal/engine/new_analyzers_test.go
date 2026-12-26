package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func TestBuiltinAnalyzersCount44(t *testing.T) {
	specs := BuiltinAnalyzers()
	if len(specs) != 44 {
		t.Fatalf("expected 44 built-in analyzers, got %d", len(specs))
	}
}

func TestPostgresCredentialURLAnalyzer(t *testing.T) {
	patchText := strings.Join([]string{
		"diff --git a/config.env b/config.env",
		"--- /dev/null",
		"+++ b/config.env",
		"@@ -0,0 +1,4 @@",
		"+PROD_DB=postgresql://appuser:s3cr3tPass99@db.prod.internal:5432/app",
		"+LOCAL_DB=postgres://dev:localdev123@127.0.0.1:5434/diffotter",
		"+EXAMPLE_DB=postgresql://user:placeholder123@db.example.com/app",
		"+SAFE_DB=postgres://appuser:changeme999@prod.internal/app",
	}, "\n") + "\n"
	res := Run(context.Background(), testSnapshot(patchText, snapshot.File{Path: "config.env", Status: snapshot.FileAdded, Added: 4}), Options{})
	validateResult(t, res)
	if len(res.Findings) != 1 || res.Findings[0].Evidence[0].StartLine != 1 {
		t.Fatalf("expected only line 1 Postgres URL finding, got %+v", res.Findings)
	}
	if !strings.Contains(res.Findings[0].Message, "Postgres") {
		t.Fatalf("unexpected message: %q", res.Findings[0].Message)
	}
}

func TestNewGoTLSAndExecAnalyzers(t *testing.T) {
	goPatch := strings.Join([]string{
		"diff --git a/internal/cmd/runner.go b/internal/cmd/runner.go",
		"--- /dev/null",
		"+++ b/internal/cmd/runner.go",
		"@@ -0,0 +1,14 @@",
		"+package cmd",
		"+import (",
		"+  \"context\"",
		"+  \"crypto/tls\"",
		"+  \"fmt\"",
		"+  \"os/exec\"",
		"+)",
		"+func run(ctx context.Context, arg string) {",
		"+  _ = &tls.Config{MinVersion: tls.VersionTLS10}",
		"+  _ = &tls.Config{MinVersion: tls.VersionTLS12}",
		"+  _ = exec.Command(\"sh\", \"-c\", \"echo \" + arg)",
		"+  _ = exec.CommandContext(ctx, \"bash\", \"-c\", fmt.Sprintf(\"ls %s\", arg))",
		"+  _ = exec.Command(\"sh\", \"-c\", \"echo static\")",
		"+}",
	}, "\n") + "\n"
	res := Run(context.Background(), testSnapshot(goPatch, snapshot.File{Path: "internal/cmd/runner.go", Status: snapshot.FileAdded, Added: 14}), Options{})
	validateResult(t, res)
	lines := map[int]string{}
	for _, f := range res.Findings {
		lines[f.Evidence[0].StartLine] = f.Message
	}
	for _, want := range []int{9, 11, 12} {
		if _, ok := lines[want]; !ok {
			t.Fatalf("missing finding on line %d; got=%+v", want, res.Findings)
		}
	}
	for _, clean := range []int{10, 13} {
		if msg, ok := lines[clean]; ok {
			t.Fatalf("unexpected finding on line %d: %s", clean, msg)
		}
	}
}

func TestNewJSAndRustAndK8sAndGHAAnalyzers(t *testing.T) {
	jsPatch := strings.Join([]string{
		"diff --git a/src/query.ts b/src/query.ts",
		"--- /dev/null",
		"+++ b/src/query.ts",
		"@@ -0,0 +1,2 @@",
		"+const q = `SELECT * FROM users WHERE id = ${userId}`;",
		"+const safe = 'SELECT * FROM users WHERE id = $1';",
	}, "\n") + "\n"
	jsRes := Run(context.Background(), testSnapshot(jsPatch, snapshot.File{Path: "src/query.ts", Status: snapshot.FileAdded, Added: 2}), Options{})
	if len(jsRes.Findings) != 1 || jsRes.Findings[0].Evidence[0].StartLine != 1 {
		t.Fatalf("js findings = %+v, want only line 1", jsRes.Findings)
	}

	rsPatch := strings.Join([]string{
		"diff --git a/src/db.rs b/src/db.rs",
		"--- /dev/null",
		"+++ b/src/db.rs",
		"@@ -0,0 +1,2 @@",
		"+let q = format!(\"SELECT * FROM users WHERE id = {}\", id);",
		"+let ok = \"SELECT * FROM users WHERE id = $1\";",
	}, "\n") + "\n"
	rsRes := Run(context.Background(), testSnapshot(rsPatch, snapshot.File{Path: "src/db.rs", Status: snapshot.FileAdded, Added: 2}), Options{})
	if len(rsRes.Findings) != 1 || rsRes.Findings[0].Evidence[0].StartLine != 1 {
		t.Fatalf("rust findings = %+v, want only line 1", rsRes.Findings)
	}

	rsTestPatch := strings.Join([]string{
		"diff --git a/src/db_test.rs b/src/db_test.rs",
		"--- /dev/null",
		"+++ b/src/db_test.rs",
		"@@ -0,0 +1,1 @@",
		"+let q = format!(\"SELECT * FROM users WHERE id = {}\", id);",
	}, "\n") + "\n"
	rsTestRes := Run(context.Background(), testSnapshot(rsTestPatch, snapshot.File{Path: "src/db_test.rs", Status: snapshot.FileAdded, Added: 1}), Options{})
	if len(rsTestRes.Findings) != 0 {
		t.Fatalf("expected 0 findings in _test.rs, got %+v", rsTestRes.Findings)
	}

	k8sPatch := strings.Join([]string{
		"diff --git a/deploy/pod.yaml b/deploy/pod.yaml",
		"--- /dev/null",
		"+++ b/deploy/pod.yaml",
		"@@ -0,0 +1,3 @@",
		"+privileged: true",
		"+allowPrivilegeEscalation: true",
		"+allowPrivilegeEscalation: false",
	}, "\n") + "\n"
	k8sRes := Run(context.Background(), testSnapshot(k8sPatch, snapshot.File{Path: "deploy/pod.yaml", Status: snapshot.FileAdded, Added: 3}), Options{})
	if len(k8sRes.Findings) != 2 {
		t.Fatalf("k8s findings = %+v, want 2", k8sRes.Findings)
	}

	ghaPatch := strings.Join([]string{
		"diff --git a/.github/workflows/ci.yml b/.github/workflows/ci.yml",
		"--- /dev/null",
		"+++ b/.github/workflows/ci.yml",
		"@@ -0,0 +1,2 @@",
		"+permissions: write-all",
		"+permissions: read-all",
	}, "\n") + "\n"
	ghaRes := Run(context.Background(), testSnapshot(ghaPatch, snapshot.File{Path: ".github/workflows/ci.yml", Status: snapshot.FileAdded, Added: 2}), Options{})
	if len(ghaRes.Findings) != 1 || ghaRes.Findings[0].Evidence[0].StartLine != 1 {
		t.Fatalf("gha findings = %+v, want only line 1", ghaRes.Findings)
	}
}
