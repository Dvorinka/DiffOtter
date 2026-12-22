package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func TestNewAnalyzersGoASTAndPythonAndCORS(t *testing.T) {
	goPatch := strings.Join([]string{
		"diff --git a/internal/svc/query.go b/internal/svc/query.go",
		"--- /dev/null",
		"+++ b/internal/svc/query.go",
		"@@ -0,0 +1,16 @@",
		"+package svc",
		"+import (\"context\"; \"database/sql\"; \"time\")",
		"+func Load(ctx context.Context, db *sql.DB) error {",
		"+\trows, err := db.QueryContext(context.Background(), \"SELECT 1\")",
		"+\tif err != nil {",
		"+\t\treturn err",
		"+\t}",
		"+\tdefer rows.Close()",
		"+\tfor rows.Next() {",
		"+\t\tselect {",
		"+\t\tcase <-time.After(time.Second):",
		"+\t\t}",
		"+\t}",
		"+\t_ = ctx",
		"+\treturn nil",
		"+}",
	}, "\n") + "\n"
	snapGo := testSnapshot(goPatch, snapshot.File{Path: "internal/svc/query.go", Status: snapshot.FileAdded, Added: 16})
	resGo := Run(context.Background(), snapGo, Options{})
	validateResult(t, resGo)
	var msgs []string
	for _, f := range resGo.Findings {
		msgs = append(msgs, f.Message)
	}
	joined := strings.Join(msgs, "\n")
	for _, want := range []string{"context.Background()", "time.After()", "rows.Err()"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing expected Go AST finding %q in:\n%s", want, joined)
		}
	}

	// Clean counterpart with propagated ctx, NewTimer, and rows.Err() emits zero findings.
	goClean := strings.Join([]string{
		"diff --git a/internal/svc/clean.go b/internal/svc/clean.go",
		"--- /dev/null",
		"+++ b/internal/svc/clean.go",
		"@@ -0,0 +1,12 @@",
		"+package svc",
		"+import (\"context\"; \"database/sql\")",
		"+func LoadClean(ctx context.Context, db *sql.DB) error {",
		"+\trows, err := db.QueryContext(ctx, \"SELECT 1\")",
		"+\tif err != nil {",
		"+\t\treturn err",
		"+\t}",
		"+\tdefer rows.Close()",
		"+\tfor rows.Next() {",
		"+\t}",
		"+\treturn rows.Err()",
		"+}",
	}, "\n") + "\n"
	resClean := Run(context.Background(), testSnapshot(goClean, snapshot.File{Path: "internal/svc/clean.go", Status: snapshot.FileAdded, Added: 12}), Options{})
	if len(resClean.Findings) != 0 {
		t.Fatalf("unexpected findings on clean Go code: %+v", resClean.Findings)
	}

	// Python & CORS checks.
	pyPatch := strings.Join([]string{
		"diff --git a/scripts/run.py b/scripts/run.py",
		"--- /dev/null",
		"+++ b/scripts/run.py",
		"@@ -0,0 +1,8 @@",
		"+def go(cmd, raw):",
		"+    subprocess.run(cmd, shell=True)",
		"+    data = yaml.load(raw)",
		"+    safe = yaml.load(raw, Loader=SafeLoader)",
		"+    obj = pickle.loads(raw)",
		"+    try:",
		"+        return safe",
		"+    except:",
		"+        return obj",
		"diff --git a/api/cors.go b/api/cors.go",
		"--- /dev/null",
		"+++ b/api/cors.go",
		"@@ -0,0 +1,2 @@",
		"+w.Header().Set(\"Access-Control-Allow-Credentials\", \"true\")",
		"+w.Header().Set(\"Access-Control-Allow-Origin\", \"*\")",
	}, "\n") + "\n"
	snapPy := &snapshot.Snapshot{
		Source: "git", Mode: snapshot.ModeBase, Base: "1", Head: "2", PatchDigest: "d", Complete: true, Patch: []byte(pyPatch),
		Files: []snapshot.File{
			{Path: "scripts/run.py", Status: snapshot.FileAdded, Added: 9},
			{Path: "api/cors.go", Status: snapshot.FileAdded, Added: 2},
		},
	}
	resPy := Run(context.Background(), snapPy, Options{})
	validateResult(t, resPy)
	var pyMsgs []string
	for _, f := range resPy.Findings {
		pyMsgs = append(pyMsgs, f.Message)
	}
	pyJoined := strings.Join(pyMsgs, "\n")
	for _, want := range []string{"shell=True", "yaml.load()", "pickle.load", "except:", "CORS"} {
		if !strings.Contains(pyJoined, want) {
			t.Fatalf("missing %q in:\n%s", want, pyJoined)
		}
	}
	// SafeLoader line (line 4) must not trigger yaml.load warning.
	for _, f := range resPy.Findings {
		if f.Evidence[0].Path == "scripts/run.py" && f.Evidence[0].StartLine == 4 {
			t.Fatalf("SafeLoader line falsely flagged: %+v", f)
		}
	}
}
