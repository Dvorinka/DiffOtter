package engine

import (
	"context"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

const docstringFixturePatch = `diff --git a/calc.go b/calc.go
new file mode 100644
--- /dev/null
+++ b/calc.go
@@ -0,0 +1,5 @@
+package calc
+
+func Add(a, b int) int {
+	return a + b
+}
`

func docstringSnapshot() *snapshot.Snapshot {
	return testSnapshot(docstringFixturePatch, snapshot.File{Path: "calc.go", Status: snapshot.FileAdded, Added: 5})
}

func TestRunDocstringsDisabledByDefaultAndOptIn(t *testing.T) {
	snap := docstringSnapshot()
	off := Run(context.Background(), snap, Options{})
	validateResult(t, off)
	if len(off.Docstrings) != 0 {
		t.Fatalf("default run produced docstrings: %+v", off.Docstrings)
	}
	if off.State != review.StateCompleted || off.Verdict != review.VerdictClean {
		t.Fatalf("default state = %s/%s", off.State, off.Verdict)
	}

	p := &policy.Policy{SchemaVersion: policy.SchemaVersion, Docstrings: &policy.DocstringsPolicy{Enabled: true}}
	on := Run(context.Background(), snap, Options{Policy: p})
	validateResult(t, on)
	if len(on.Docstrings) != 1 {
		t.Fatalf("enabled docstrings = %+v", on.Docstrings)
	}
	d := on.Docstrings[0]
	if d.Symbol != "Add" || d.Path != "calc.go" || d.Language != "go" || d.Docstring == "" || d.Diff == "" {
		t.Fatalf("docstring suggestion = %+v", d)
	}
	if on.State != off.State || on.Verdict != off.Verdict || len(on.Findings) != len(off.Findings) || len(on.Suppressed) != len(off.Suppressed) {
		t.Fatalf("docstrings changed findings/verdict: off=%+v on=%+v", off, on)
	}

	disabled := &policy.Policy{SchemaVersion: policy.SchemaVersion, Docstrings: &policy.DocstringsPolicy{Enabled: false}}
	explicitOff := Run(context.Background(), snap, Options{Policy: disabled})
	validateResult(t, explicitOff)
	if len(explicitOff.Docstrings) != 0 {
		t.Fatalf("disabled docstrings = %+v", explicitOff.Docstrings)
	}
}

func TestRunDocstringsSkipsNonGoAndTestFiles(t *testing.T) {
	snap := testSnapshot(`diff --git a/calc_test.go b/calc_test.go
new file mode 100644
--- /dev/null
+++ b/calc_test.go
@@ -0,0 +1,3 @@
+package calc
+
+func TestAdd(t *testing.T) {}
diff --git a/app.py b/app.py
new file mode 100644
--- /dev/null
+++ b/app.py
@@ -0,0 +1,2 @@
+def add(a, b):
+    return a + b
`, snapshot.File{Path: "calc_test.go", Status: snapshot.FileAdded, Added: 3}, snapshot.File{Path: "app.py", Status: snapshot.FileAdded, Added: 2})
	p := &policy.Policy{SchemaVersion: policy.SchemaVersion, Docstrings: &policy.DocstringsPolicy{Enabled: true}}
	result := Run(context.Background(), snap, Options{Policy: p})
	validateResult(t, result)
	if len(result.Docstrings) != 0 {
		t.Fatalf("docstrings for skipped languages/tests = %+v", result.Docstrings)
	}
}
