package review

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func validFinishingTouchRecipe() FinishingTouchRecipe {
	return FinishingTouchRecipe{
		ID:      "recipe_format-cleanup",
		Name:    "format-cleanup",
		Title:   "Format cleanup",
		Kind:    FinishingTouchKindPatch,
		Status:  FinishingTouchStatusAvailable,
		Summary: "Trim trailing whitespace on 2 added lines.",
		Files:   []string{"app.go"},
		PatchHunks: []FinishingTouchPatchHunk{
			{
				Path:      "app.go",
				StartLine: 10,
				EndLine:   10,
				Diff:      "--- a/app.go\n+++ b/app.go\n@@ -8,3 +8,3 @@\n ctx\n-old  \n+old\n ctx\n",
			},
		},
	}
}

func TestFinishingTouchRecipeValidateValid(t *testing.T) {
	// Patch recipe.
	if err := validFinishingTouchRecipe().Validate(); err != nil {
		t.Errorf("valid patch recipe: %v", err)
	}
	// Prompt recipe.
	prompt := FinishingTouchRecipe{
		ID:         "recipe_changelog-entry",
		Name:       "changelog-entry",
		Title:      "Changelog entry",
		Kind:       FinishingTouchKindPrompt,
		Status:     FinishingTouchStatusAvailable,
		Summary:    "Suggested changelog entry.",
		PromptText: "Review and add manually.",
	}
	if err := prompt.Validate(); err != nil {
		t.Errorf("valid prompt recipe: %v", err)
	}
	// Skipped recipe.
	skipped := FinishingTouchRecipe{
		ID:         "recipe_import-cleanup",
		Name:       "import-cleanup",
		Title:      "Import cleanup",
		Kind:       FinishingTouchKindPrompt,
		Status:     FinishingTouchStatusSkipped,
		Summary:    "No imports found.",
		SkipReason: "no changed code files with visible added import lines found",
	}
	if err := skipped.Validate(); err != nil {
		t.Errorf("valid skipped recipe: %v", err)
	}
}

func TestFinishingTouchRecipeValidateInvalid(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*FinishingTouchRecipe)
		want   string
	}{
		{"missing id", func(r *FinishingTouchRecipe) { r.ID = "" }, "id is required"},
		{"missing name", func(r *FinishingTouchRecipe) { r.Name = "" }, "name is required"},
		{"missing title", func(r *FinishingTouchRecipe) { r.Title = "" }, "title is required"},
		{"bad kind", func(r *FinishingTouchRecipe) { r.Kind = "exec" }, "kind"},
		{"bad status", func(r *FinishingTouchRecipe) { r.Status = "pending" }, "status"},
		{"missing summary", func(r *FinishingTouchRecipe) { r.Summary = "" }, "summary is required"},
		{"skipped without reason", func(r *FinishingTouchRecipe) {
			r.Status = FinishingTouchStatusSkipped
			r.SkipReason = ""
			r.PatchHunks = nil
		}, "skipReason is required"},
		{"available patch without hunks", func(r *FinishingTouchRecipe) { r.PatchHunks = nil }, "patchHunks is required"},
		{"hunk missing path", func(r *FinishingTouchRecipe) { r.PatchHunks[0].Path = "" }, "path is required"},
		{"hunk bad line", func(r *FinishingTouchRecipe) { r.PatchHunks[0].StartLine = 0 }, "startLine must be >= 1"},
		{"hunk missing diff", func(r *FinishingTouchRecipe) { r.PatchHunks[0].Diff = "" }, "diff is required"},
	}
	for _, c := range cases {
		r := validFinishingTouchRecipe()
		c.mutate(&r)
		err := r.Validate()
		if err == nil {
			t.Errorf("%s: expected error, got nil", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q does not contain %q", c.name, err.Error(), c.want)
		}
	}
}

func TestFinishingTouchRecipeValidatePromptKind(t *testing.T) {
	r := FinishingTouchRecipe{
		ID:      "recipe_x",
		Name:    "x",
		Title:   "X",
		Kind:    FinishingTouchKindPrompt,
		Status:  FinishingTouchStatusAvailable,
		Summary: "s",
	}
	// Available prompt without prompt text.
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "promptText is required") {
		t.Errorf("expected promptText required error, got: %v", err)
	}
	// Available prompt with oversized prompt text.
	r.PromptText = strings.Repeat("x", MaxFinishingTouchPromptBytes+1)
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("expected exceeds error, got: %v", err)
	}
}

func TestValidateFinishingTouches(t *testing.T) {
	// Valid list.
	if err := ValidateFinishingTouches([]FinishingTouchRecipe{validFinishingTouchRecipe()}); err != nil {
		t.Errorf("valid list: %v", err)
	}
	// Empty list.
	if err := ValidateFinishingTouches(nil); err != nil {
		t.Errorf("nil list: %v", err)
	}
	// Duplicate IDs.
	r := validFinishingTouchRecipe()
	if err := ValidateFinishingTouches([]FinishingTouchRecipe{r, r}); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("expected duplicate error, got: %v", err)
	}
	// Too many.
	many := make([]FinishingTouchRecipe, MaxFinishingTouchRecipes+1)
	for i := range many {
		many[i] = validFinishingTouchRecipe()
		many[i].ID = "recipe_" + string(rune('a'+i))
	}
	if err := ValidateFinishingTouches(many); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Errorf("expected limit error, got: %v", err)
	}
}

func TestResultValidateWithFinishingTouches(t *testing.T) {
	r := Result{
		SchemaVersion: SchemaVersion,
		RunID:         "run_test",
		Snapshot: snapshot.Ref{
			Source:      "git",
			Mode:        snapshot.ModeBase,
			Base:        "base-commit",
			Head:        "head-commit",
			PatchDigest: "sha256:test",
		},
		State:            StateCompleted,
		Verdict:          VerdictClean,
		PolicyRevision:   "test",
		Findings:         []Finding{},
		Publication:      Publication{State: PublicationNotRequested},
		Coverage:         Coverage{FilesSeen: 0, FilesAnalyzed: 0, Skipped: []SkippedFile{}},
		FinishingTouches: []FinishingTouchRecipe{validFinishingTouchRecipe()},
	}
	if err := Validate(r); err != nil {
		t.Errorf("valid result with finishing touches: %v", err)
	}
	// Invalid recipe in result.
	r.FinishingTouches[0].Title = ""
	if err := Validate(r); err == nil {
		t.Error("expected validation error for invalid recipe in result")
	}
}

func TestRenderTextFinishingTouches(t *testing.T) {
	r := Result{
		FinishingTouches: []FinishingTouchRecipe{
			validFinishingTouchRecipe(),
			{
				ID:         "recipe_changelog-entry",
				Name:       "changelog-entry",
				Title:      "Changelog entry",
				Kind:       FinishingTouchKindPrompt,
				Status:     FinishingTouchStatusAvailable,
				Summary:    "Suggested entry.",
				PromptText: "Add to CHANGELOG.md",
			},
			{
				ID:         "recipe_import-cleanup",
				Name:       "import-cleanup",
				Title:      "Import cleanup",
				Kind:       FinishingTouchKindPrompt,
				Status:     FinishingTouchStatusSkipped,
				Summary:    "No imports.",
				SkipReason: "no import lines found",
			},
		},
	}
	out := RenderText(r)
	if !strings.Contains(out, "finishing-touch recipes: 3") {
		t.Error("text output missing recipe count")
	}
	if !strings.Contains(out, "Format cleanup") {
		t.Error("text output missing recipe title")
	}
	if !strings.Contains(out, "skipped: no import lines found") {
		t.Error("text output missing skip reason")
	}
	if !strings.Contains(out, "human approval only") {
		t.Error("text output missing human approval notice")
	}
}

func TestRenderMarkdownFinishingTouches(t *testing.T) {
	r := Result{
		FinishingTouches: []FinishingTouchRecipe{validFinishingTouchRecipe()},
	}
	out := RenderMarkdown(r)
	if !strings.Contains(out, "## Finishing-touch recipes") {
		t.Error("markdown output missing section header")
	}
	if !strings.Contains(out, "```diff") {
		t.Error("markdown output missing diff fence")
	}
	if !strings.Contains(out, "Human approval only") {
		t.Error("markdown output missing human approval notice")
	}
}

func TestRenderPromptFinishingTouches(t *testing.T) {
	r := Result{
		FinishingTouches: []FinishingTouchRecipe{
			{
				ID:         "recipe_changelog-entry",
				Name:       "changelog-entry",
				Title:      "Changelog entry",
				Kind:       FinishingTouchKindPrompt,
				Status:     FinishingTouchStatusAvailable,
				Summary:    "Suggested entry.",
				PromptText: "Add to CHANGELOG.md",
			},
		},
	}
	out := RenderAgentPrompt(r, nil)
	if !strings.Contains(out, "Finishing-Touch Recipes") {
		t.Error("prompt output missing section header")
	}
	if !strings.Contains(out, "human approval only") {
		t.Error("prompt output missing human approval notice")
	}
}

func TestRenderEmptyFinishingTouchesUnchanged(t *testing.T) {
	r := Result{}
	text := RenderText(r)
	if strings.Contains(text, "finishing-touch") {
		t.Error("text output should not mention finishing touches when empty")
	}
	md := RenderMarkdown(r)
	if strings.Contains(md, "Finishing-touch") {
		t.Error("markdown output should not mention finishing touches when empty")
	}
}
