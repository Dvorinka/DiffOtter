package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

const engineStackPatch = `diff --git a/internal/engine/run.go b/internal/engine/run.go
--- a/internal/engine/run.go
+++ b/internal/engine/run.go
@@ -1,4 +1,8 @@
 package engine
 
+// Run reviews one snapshot.
+func Run() error {
+	return nil
+}
+
 func helper() {}
diff --git a/web/src/App.tsx b/web/src/App.tsx
--- a/web/src/App.tsx
+++ b/web/src/App.tsx
@@ -1 +1 @@
-export const x = 1;
+export const x = 2;
`

func TestRunAttachesChangeStack(t *testing.T) {
	snap := testSnapshot(engineStackPatch)
	result := Run(context.Background(), snap, Options{})
	validateResult(t, result)

	if result.ChangeStack == nil {
		t.Fatalf("result.ChangeStack is nil")
	}
	stack := result.ChangeStack
	if !stack.Complete {
		t.Errorf("stack.Complete = false, want true")
	}
	if len(stack.Layers) == 0 {
		t.Fatalf("no layers")
	}
	// Every parsed file grouped exactly once.
	parsed := patch.Parse(snap.Patch)
	seen := map[string]int{}
	for _, layer := range stack.Layers {
		for _, f := range layer.Files {
			seen[f.Path]++
		}
	}
	if len(seen) != len(parsed) {
		t.Errorf("grouped %d files, parsed %d", len(seen), len(parsed))
	}
	for p, n := range seen {
		if n != 1 {
			t.Errorf("path %q grouped %d times", p, n)
		}
	}
	// Go symbols detected from the new-side hunk.
	if len(stack.Impact.GoSymbols.Symbols) == 0 {
		t.Errorf("no Go symbols detected: %+v", stack.Impact.GoSymbols)
	}
	found := false
	for _, s := range stack.Impact.GoSymbols.Symbols {
		if s.Name == "Run" && s.Kind == "func" && s.Exported {
			found = true
		}
	}
	if !found {
		t.Errorf("Run func symbol not detected: %+v", stack.Impact.GoSymbols.Symbols)
	}
	// No local checkout root: direct dependents not_analysed with a reason.
	dd := stack.Impact.DirectDependents
	if dd.Status != review.ChangeAnalysisNotAnalysed || dd.Reason == "" {
		t.Errorf("direct dependents = %+v, want not_analysed with reason", dd)
	}
	// Explain lines exist and are grounded.
	if len(stack.Explain) == 0 {
		t.Errorf("no explain lines")
	}
}

func TestRunChangeStackIncompleteSnapshotCaveat(t *testing.T) {
	snap := testSnapshot(engineStackPatch)
	snap.Complete = false
	snap.IncompleteReasons = []string{"working tree changed during capture"}
	result := Run(context.Background(), snap, Options{})
	validateResult(t, result)
	if result.ChangeStack == nil {
		t.Fatalf("ChangeStack nil")
	}
	if result.ChangeStack.Complete {
		t.Errorf("stack.Complete = true for incomplete snapshot")
	}
	found := false
	for _, line := range result.ChangeStack.Explain {
		if strings.Contains(line.Text, "Caveat") {
			found = true
		}
	}
	if !found {
		t.Errorf("incomplete stack lacks caveat: %v", result.ChangeStack.Explain)
	}
}

func TestRunChangeStackLocalDependents(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "internal", "engine"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "internal", "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "internal", "api", "handlers.go"), []byte(`package api

import "example.com/app/internal/engine"

func Handle() { engine.Run() }
`), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := testSnapshot(engineStackPatch)
	snap.RepoRoot = root
	result := Run(context.Background(), snap, Options{})
	validateResult(t, result)
	dd := result.ChangeStack.Impact.DirectDependents
	if dd.Status == review.ChangeAnalysisNotAnalysed {
		t.Fatalf("local root must enable dependent analysis: %+v", dd)
	}
	if len(dd.GoDependents) != 1 || dd.GoDependents[0].File != "internal/api/handlers.go" {
		t.Errorf("goDependents = %+v", dd.GoDependents)
	}
}

func TestSummarizeSnapshotIncludesIdenticalChangeStack(t *testing.T) {
	// The summary path and the run path must compute the same stack from the
	// same stored facts (no local root on either side here).
	snap := testSnapshot(engineStackPatch)
	result := Run(context.Background(), snap, Options{})

	parsed := patch.Parse(snap.Patch)
	sumFindings := make([]SummaryFinding, 0, len(result.Findings))
	for _, f := range result.Findings {
		p := ""
		if len(f.Evidence) > 0 {
			p = f.Evidence[0].Path
		}
		sumFindings = append(sumFindings, SummaryFinding{Severity: f.Severity, Category: f.Category, Path: p})
	}
	sum := SummarizeSnapshot(result.RunID, true, nil, parsed, sumFindings)
	if sum.ChangeStack == nil {
		t.Fatalf("summary.ChangeStack is nil")
	}

	runJSON, err := json.Marshal(result.ChangeStack)
	if err != nil {
		t.Fatal(err)
	}
	sumJSON, err := json.Marshal(sum.ChangeStack)
	if err != nil {
		t.Fatal(err)
	}
	if string(runJSON) != string(sumJSON) {
		t.Errorf("run and summary change stacks differ:\nrun: %s\nsum: %s", runJSON, sumJSON)
	}
}

func TestSummarizeSnapshotChangeStackDeterministic(t *testing.T) {
	parsed := patch.Parse([]byte(engineStackPatch))
	a := SummarizeSnapshot("s1", true, nil, parsed, nil)
	b := SummarizeSnapshot("s1", true, nil, parsed, nil)
	aJSON, _ := json.Marshal(a.ChangeStack)
	bJSON, _ := json.Marshal(b.ChangeStack)
	if string(aJSON) != string(bJSON) {
		t.Errorf("non-deterministic summary stack:\n%s\n%s", aJSON, bJSON)
	}
}

var _ = snapshot.ModeWorkingTree
