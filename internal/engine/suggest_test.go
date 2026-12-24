package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

const suggestionFixturePatch = `diff --git a/app.go b/app.go
--- a/app.go
+++ b/app.go
@@ -1,4 +1,6 @@
 package main
 
 func main() {
+	debugger;
 	println("hi")
 }
`

func suggestionTestSnapshot() *snapshot.Snapshot {
	return testSnapshot(suggestionFixturePatch, snapshot.File{
		Path:   "app.go",
		Status: snapshot.FileModified,
		Added:  2,
	})
}

func TestRunSuggestionsDisabledByDefault(t *testing.T) {
	result := Run(context.Background(), suggestionTestSnapshot(), Options{})
	validateResult(t, result)
	for _, f := range result.Findings {
		if len(f.Suggestions) != 0 {
			t.Errorf("finding %s has %d suggestions with default policy, want 0", f.ID, len(f.Suggestions))
		}
	}
}

func TestRunSuggestionsEnabledByPolicy(t *testing.T) {
	p := &policy.Policy{
		SchemaVersion: policy.SchemaVersion,
		Suggestions:   &policy.SuggestionsPolicy{Enabled: true},
	}
	result := Run(context.Background(), suggestionTestSnapshot(), Options{Policy: p})
	validateResult(t, result)

	var found bool
	for _, f := range result.Findings {
		if f.Category != "debug-leftover" {
			continue
		}
		found = true
		if len(f.Suggestions) != 1 {
			t.Fatalf("debug-leftover finding has %d suggestions, want 1", len(f.Suggestions))
		}
		s := f.Suggestions[0]
		if s.Path != "app.go" {
			t.Errorf("suggestion path = %q, want app.go", s.Path)
		}
		if !strings.Contains(s.Diff, "--- a/app.go") || !strings.Contains(s.Diff, "+++ b/app.go") {
			t.Errorf("suggestion diff missing headers:\n%s", s.Diff)
		}
		if strings.Contains(s.Diff, "+debugger") || strings.Contains(s.Diff, "+\tdebugger") {
			t.Errorf("suggestion should delete, not add, the debugger line:\n%s", s.Diff)
		}
	}
	if !found {
		t.Fatal("no debug-leftover finding produced by the fixture patch")
	}
}

func TestRunSuggestionsDisabledExplicitly(t *testing.T) {
	p := &policy.Policy{
		SchemaVersion: policy.SchemaVersion,
		Suggestions:   &policy.SuggestionsPolicy{Enabled: false},
	}
	result := Run(context.Background(), suggestionTestSnapshot(), Options{Policy: p})
	validateResult(t, result)
	for _, f := range result.Findings {
		if len(f.Suggestions) != 0 {
			t.Errorf("finding %s has %d suggestions with suggestions.enabled=false, want 0", f.ID, len(f.Suggestions))
		}
	}
}

func TestRunSuggestionsDeterministicAcrossRuns(t *testing.T) {
	p := &policy.Policy{
		SchemaVersion: policy.SchemaVersion,
		Suggestions:   &policy.SuggestionsPolicy{Enabled: true},
	}
	first := Run(context.Background(), suggestionTestSnapshot(), Options{Policy: p})
	second := Run(context.Background(), suggestionTestSnapshot(), Options{Policy: p})
	if len(first.Findings) != len(second.Findings) {
		t.Fatalf("finding count differs: %d vs %d", len(first.Findings), len(second.Findings))
	}
	for i := range first.Findings {
		if len(first.Findings[i].Suggestions) != len(second.Findings[i].Suggestions) {
			t.Fatalf("suggestion count differs for finding %d", i)
		}
		for j := range first.Findings[i].Suggestions {
			if first.Findings[i].Suggestions[j].Diff != second.Findings[i].Suggestions[j].Diff {
				t.Errorf("suggestion diff differs between runs for finding %d", i)
			}
		}
	}
}
