package publish

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func finishingTouchesBodyInput(t *testing.T) ReviewBodyInput {
	t.Helper()
	return ReviewBodyInput{
		Run: &store.Run{
			ID:             "run_test",
			SnapshotID:     "snap_test",
			PolicyRevision: "policy_test",
			State:          review.StateCompleted,
			Verdict:        review.VerdictClean,
		},
		Snapshot: &store.Snapshot{
			ID:       "snap_test",
			Base:     "base-sha",
			Head:     "head-sha",
			Complete: true,
			Patch: []byte(`diff --git a/app.go b/app.go
index 111..222 100644
--- a/app.go
+++ b/app.go
@@ -1,3 +1,4 @@
 package main
 
+func handler() {}
+`),
		},
		Repo: &store.Repository{
			FullName: "owner/repo",
		},
		Findings: []*store.Finding{},
		Output:   &policy.OutputPolicy{},
	}
}

func TestCustomBodyFinishingTouchesPlaceholderWhenNone(t *testing.T) {
	in := finishingTouchesBodyInput(t)
	body, _ := BuildReviewBody(in)
	if !strings.Contains(body, "## Finishing touches") {
		t.Error("expected Finishing touches section")
	}
	if !strings.Contains(body, "No finishing-touch recipes configured") {
		t.Error("expected placeholder message when no recipes")
	}
}

func TestCustomBodyFinishingTouchesWithRecipes(t *testing.T) {
	in := finishingTouchesBodyInput(t)
	in.FinishingTouches = []review.FinishingTouchRecipe{
		{
			ID:      "recipe_format-cleanup",
			Name:    "format-cleanup",
			Title:   "Format cleanup",
			Kind:    review.FinishingTouchKindPatch,
			Status:  review.FinishingTouchStatusAvailable,
			Summary: "Trim trailing whitespace on 1 added line.",
			Files:   []string{"app.go"},
			PatchHunks: []review.FinishingTouchPatchHunk{
				{
					Path:      "app.go",
					StartLine: 4,
					EndLine:   4,
					Diff:      "--- a/app.go\n+++ b/app.go\n@@ -2,3 +2,3 @@\n \n-func handler() {}  \n+func handler() {}\n",
				},
			},
		},
		{
			ID:         "recipe_changelog-entry",
			Name:       "changelog-entry",
			Title:      "Changelog entry",
			Kind:       review.FinishingTouchKindPrompt,
			Status:     review.FinishingTouchStatusAvailable,
			Summary:    "Suggested changelog entry.",
			PromptText: "Add entry to CHANGELOG.md",
		},
		{
			ID:         "recipe_import-cleanup",
			Name:       "import-cleanup",
			Title:      "Import cleanup",
			Kind:       review.FinishingTouchKindPrompt,
			Status:     review.FinishingTouchStatusSkipped,
			Summary:    "No imports found.",
			SkipReason: "no changed code files with visible added import lines found",
		},
	}
	body, _ := BuildReviewBody(in)
	if !strings.Contains(body, "## Finishing touches") {
		t.Error("expected Finishing touches section")
	}
	if !strings.Contains(body, "Format cleanup") {
		t.Error("expected format-cleanup recipe title")
	}
	if !strings.Contains(body, "Changelog entry") {
		t.Error("expected changelog-entry recipe title")
	}
	if !strings.Contains(body, "Human approval only") {
		t.Error("expected human approval notice")
	}
	if !strings.Contains(body, "Skipped: no changed code files") {
		t.Error("expected skip reason for import-cleanup")
	}
	if !strings.Contains(body, "```diff") {
		t.Error("expected diff fence for patch recipe")
	}
	if strings.Contains(body, "No finishing-touch recipes configured") {
		t.Error("should not show placeholder when recipes are present")
	}
}

func TestCustomBodyFinishingTouchesSectionDisabled(t *testing.T) {
	in := finishingTouchesBodyInput(t)
	falseVal := false
	in.Output.Sections = &policy.OutputSections{
		FinishingTouches: &falseVal,
	}
	in.FinishingTouches = []review.FinishingTouchRecipe{
		{
			ID:      "recipe_format-cleanup",
			Name:    "format-cleanup",
			Title:   "Format cleanup",
			Kind:    review.FinishingTouchKindPatch,
			Status:  review.FinishingTouchStatusAvailable,
			Summary: "Trim whitespace.",
			PatchHunks: []review.FinishingTouchPatchHunk{
				{Path: "app.go", StartLine: 4, EndLine: 4, Diff: "--- a/app.go\n+++ b/app.go\n@@ -1,1 +1,1 @@\n-a\n+b\n"},
			},
		},
	}
	body, _ := BuildReviewBody(in)
	if strings.Contains(body, "## Finishing touches") {
		t.Error("section should be omitted when disabled")
	}
}

func TestDefaultBodyUnchangedWithoutOutput(t *testing.T) {
	in := finishingTouchesBodyInput(t)
	in.Output = nil
	in.FinishingTouches = []review.FinishingTouchRecipe{
		{
			ID:      "recipe_format-cleanup",
			Name:    "format-cleanup",
			Title:   "Format cleanup",
			Kind:    review.FinishingTouchKindPatch,
			Status:  review.FinishingTouchStatusAvailable,
			Summary: "Trim whitespace.",
			PatchHunks: []review.FinishingTouchPatchHunk{
				{Path: "app.go", StartLine: 4, EndLine: 4, Diff: "--- a/app.go\n+++ b/app.go\n@@ -1,1 +1,1 @@\n-a\n+b\n"},
			},
		},
	}
	body, _ := BuildReviewBody(in)
	// Default body (no Output) should not contain the custom Finishing touches section.
	if strings.Contains(body, "## Finishing touches") {
		t.Error("default body should not contain custom Finishing touches section")
	}
}
