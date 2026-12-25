package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func finishingTouchesFixtureSnapshot(t *testing.T) *snapshot.Snapshot {
	t.Helper()
	patch := `diff --git a/app.go b/app.go
index 111..222 100644
--- a/app.go
+++ b/app.go
@@ -1,3 +1,6 @@
 package main
 
+import "fmt"
+
+func handler() {
+	fmt.Println("hello")   
+}
`
	return &snapshot.Snapshot{
		Source:      "git",
		Mode:        snapshot.ModeBase,
		RepoRoot:    t.TempDir(),
		Base:        "base-sha",
		Head:        "head-sha",
		PatchDigest: "sha256:test",
		Complete:    true,
		Patch:       []byte(patch),
		Files: []snapshot.File{
			{Path: "app.go"},
		},
	}
}

func TestEngineFinishingTouchesDefaultOff(t *testing.T) {
	snap := finishingTouchesFixtureSnapshot(t)
	result := Run(context.Background(), snap, Options{})
	if len(result.FinishingTouches) != 0 {
		t.Errorf("expected no finishing touches by default, got %d", len(result.FinishingTouches))
	}
}

func TestEngineFinishingTouchesEnabled(t *testing.T) {
	snap := finishingTouchesFixtureSnapshot(t)
	p := &policy.Policy{
		SchemaVersion: policy.SchemaVersion,
		FinishingTouches: &policy.FinishingTouchesPolicy{
			Enabled: true,
			Recipes: []string{policy.RecipeFormatCleanup, policy.RecipeChangelogEntry},
		},
	}
	result := Run(context.Background(), snap, Options{Policy: p})
	if len(result.FinishingTouches) != 2 {
		t.Fatalf("expected 2 finishing touch recipes, got %d", len(result.FinishingTouches))
	}
	for _, r := range result.FinishingTouches {
		if err := r.Validate(); err != nil {
			t.Errorf("recipe %s failed validation: %v", r.Name, err)
		}
	}
	// Format cleanup should find the trailing whitespace.
	var foundFormat bool
	for _, r := range result.FinishingTouches {
		if r.Name == policy.RecipeFormatCleanup {
			foundFormat = true
			if r.Status != review.FinishingTouchStatusAvailable {
				t.Errorf("format-cleanup should be available, got %s (reason: %s)", r.Status, r.SkipReason)
			}
		}
	}
	if !foundFormat {
		t.Error("format-cleanup recipe not found")
	}
}

func TestEngineFinishingTouchesDisabledPolicy(t *testing.T) {
	snap := finishingTouchesFixtureSnapshot(t)
	p := &policy.Policy{
		SchemaVersion: policy.SchemaVersion,
		FinishingTouches: &policy.FinishingTouchesPolicy{
			Enabled: false,
		},
	}
	result := Run(context.Background(), snap, Options{Policy: p})
	if len(result.FinishingTouches) != 0 {
		t.Errorf("expected no finishing touches when disabled, got %d", len(result.FinishingTouches))
	}
}

func TestEngineFinishingTouchesDeterministic(t *testing.T) {
	snap := finishingTouchesFixtureSnapshot(t)
	p := &policy.Policy{
		SchemaVersion:    policy.SchemaVersion,
		FinishingTouches: &policy.FinishingTouchesPolicy{Enabled: true},
	}
	first := Run(context.Background(), snap, Options{Policy: p})
	second := Run(context.Background(), snap, Options{Policy: p})
	if len(first.FinishingTouches) != len(second.FinishingTouches) {
		t.Fatalf("determinism: got %d then %d recipes", len(first.FinishingTouches), len(second.FinishingTouches))
	}
	for i := range first.FinishingTouches {
		if first.FinishingTouches[i].ID != second.FinishingTouches[i].ID {
			t.Errorf("recipe %d ID differs between runs", i)
		}
		if first.FinishingTouches[i].Summary != second.FinishingTouches[i].Summary {
			t.Errorf("recipe %d summary differs between runs", i)
		}
	}
}

func TestEngineFinishingTouchesIncompleteSnapshot(t *testing.T) {
	snap := finishingTouchesFixtureSnapshot(t)
	snap.Complete = false
	snap.IncompleteReasons = []string{"patch truncated"}
	p := &policy.Policy{
		SchemaVersion:    policy.SchemaVersion,
		FinishingTouches: &policy.FinishingTouchesPolicy{Enabled: true},
	}
	result := Run(context.Background(), snap, Options{Policy: p})
	// All recipes should be skipped with explicit reasons for incomplete snapshots.
	for _, r := range result.FinishingTouches {
		if r.Status != review.FinishingTouchStatusSkipped {
			t.Errorf("recipe %s should be skipped for incomplete snapshot, got %s", r.Name, r.Status)
		}
		if r.SkipReason == "" {
			t.Errorf("recipe %s missing skip reason", r.Name)
		}
	}
}

func TestEngineFinishingTouchesResultValidates(t *testing.T) {
	snap := finishingTouchesFixtureSnapshot(t)
	p := &policy.Policy{
		SchemaVersion:    policy.SchemaVersion,
		FinishingTouches: &policy.FinishingTouchesPolicy{Enabled: true},
	}
	result := Run(context.Background(), snap, Options{Policy: p})
	if err := review.Validate(result); err != nil {
		t.Errorf("result with finishing touches failed validation: %v", err)
	}
	// Also verify JSON encoding works.
	var buf strings.Builder
	if err := review.EncodeJSON(&buf, result); err != nil {
		t.Errorf("JSON encoding failed: %v", err)
	}
}
