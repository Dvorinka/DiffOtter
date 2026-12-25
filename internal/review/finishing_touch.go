package review

import (
	"fmt"
	"strings"
)

// Finishing-touch recipe bounds.
const (
	// MaxFinishingTouchRecipes bounds the recipe results on one run.
	MaxFinishingTouchRecipes = 8
	// MaxFinishingTouchTitleBytes bounds one recipe title.
	MaxFinishingTouchTitleBytes = 200
	// MaxFinishingTouchSummaryBytes bounds one recipe summary.
	MaxFinishingTouchSummaryBytes = 500
	// MaxFinishingTouchInstructionsBytes bounds the built-in instructions text.
	MaxFinishingTouchInstructionsBytes = 2000
	// MaxFinishingTouchCustomInstructionsBytes bounds per-recipe custom instructions.
	MaxFinishingTouchCustomInstructionsBytes = 500
	// MaxFinishingTouchFiles bounds the file paths listed on one recipe.
	MaxFinishingTouchFiles = 50
	// MaxFinishingTouchPathBytes bounds one file path on a recipe.
	MaxFinishingTouchPathBytes = 512
	// MaxFinishingTouchPromptBytes bounds the prompt text of one recipe.
	MaxFinishingTouchPromptBytes = 8000
	// MaxFinishingTouchSkipReasonBytes bounds one skip reason.
	MaxFinishingTouchSkipReasonBytes = 500
	// MaxFinishingTouchPatchHunks bounds the patch hunks on one recipe.
	MaxFinishingTouchPatchHunks = 20
)

// Finishing-touch recipe kinds.
const (
	// FinishingTouchKindPatch marks a recipe that emits reviewable unified
	// diff hunks for a human to copy and apply manually.
	FinishingTouchKindPatch = "patch"
	// FinishingTouchKindPrompt marks a recipe that emits a bounded supervised
	// agent prompt for a human to review and run themselves.
	FinishingTouchKindPrompt = "prompt"
)

// Finishing-touch recipe statuses.
const (
	// FinishingTouchStatusAvailable marks a recipe that produced output.
	FinishingTouchStatusAvailable = "available"
	// FinishingTouchStatusSkipped marks a recipe that produced no output, with
	// an explicit reason recorded in SkipReason.
	FinishingTouchStatusSkipped = "skipped"
)

// FinishingTouchPatchHunk is one validated unified diff hunk emitted by a
// patch-kind recipe. It is data only: DiffOtter never applies it.
type FinishingTouchPatchHunk struct {
	Path      string `json:"path"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Diff      string `json:"diff"`
}

// FinishingTouchRecipe is one named, opt-in finishing-touch recipe result.
// Recipes are deterministic, human-requested only, and never executed or
// applied by DiffOtter. A patch-kind recipe carries validated unified diff
// hunks; a prompt-kind recipe carries a bounded supervised agent prompt.
// Every result carries explicit "human approval only; never applied
// automatically" semantics.
type FinishingTouchRecipe struct {
	ID                 string                    `json:"id"`
	Name               string                    `json:"name"`
	Title              string                    `json:"title"`
	Kind               string                    `json:"kind"`
	Status             string                    `json:"status"`
	Summary            string                    `json:"summary"`
	Instructions       string                    `json:"instructions,omitempty"`
	CustomInstructions string                    `json:"customInstructions,omitempty"`
	Files              []string                  `json:"files,omitempty"`
	PatchHunks         []FinishingTouchPatchHunk `json:"patchHunks,omitempty"`
	PromptText         string                    `json:"promptText,omitempty"`
	SkipReason         string                    `json:"skipReason,omitempty"`
}

// Validate checks the structural invariants of one finishing-touch recipe
// result. Patch anchoring against the captured patch is verified separately
// by the recipes package, which has access to the parsed patch.
func (r FinishingTouchRecipe) Validate() error {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	if strings.TrimSpace(r.ID) == "" {
		add("id is required")
	}
	if strings.TrimSpace(r.Name) == "" {
		add("name is required")
	}
	if strings.TrimSpace(r.Title) == "" {
		add("title is required")
	} else if len(r.Title) > MaxFinishingTouchTitleBytes {
		add("title exceeds %d bytes", MaxFinishingTouchTitleBytes)
	}
	switch r.Kind {
	case FinishingTouchKindPatch, FinishingTouchKindPrompt:
	default:
		add("kind %q is not supported (want %q or %q)", r.Kind, FinishingTouchKindPatch, FinishingTouchKindPrompt)
	}
	switch r.Status {
	case FinishingTouchStatusAvailable, FinishingTouchStatusSkipped:
	default:
		add("status %q is not supported (want %q or %q)", r.Status, FinishingTouchStatusAvailable, FinishingTouchStatusSkipped)
	}
	if strings.TrimSpace(r.Summary) == "" {
		add("summary is required")
	} else if len(r.Summary) > MaxFinishingTouchSummaryBytes {
		add("summary exceeds %d bytes", MaxFinishingTouchSummaryBytes)
	}
	if len(r.Instructions) > MaxFinishingTouchInstructionsBytes {
		add("instructions exceeds %d bytes", MaxFinishingTouchInstructionsBytes)
	}
	if len(r.CustomInstructions) > MaxFinishingTouchCustomInstructionsBytes {
		add("customInstructions exceeds %d bytes", MaxFinishingTouchCustomInstructionsBytes)
	}
	if len(r.Files) > MaxFinishingTouchFiles {
		add("files has %d entries (limit %d)", len(r.Files), MaxFinishingTouchFiles)
	}
	for i, f := range r.Files {
		if strings.TrimSpace(f) == "" {
			add("files[%d] is empty", i)
		} else if len(f) > MaxFinishingTouchPathBytes {
			add("files[%d] exceeds %d bytes", i, MaxFinishingTouchPathBytes)
		}
	}
	if r.Status == FinishingTouchStatusSkipped {
		if strings.TrimSpace(r.SkipReason) == "" {
			add("skipReason is required when status is skipped")
		} else if len(r.SkipReason) > MaxFinishingTouchSkipReasonBytes {
			add("skipReason exceeds %d bytes", MaxFinishingTouchSkipReasonBytes)
		}
	}
	if r.Status == FinishingTouchStatusAvailable {
		switch r.Kind {
		case FinishingTouchKindPatch:
			if len(r.PatchHunks) == 0 {
				add("patchHunks is required for an available patch recipe")
			}
			if len(r.PatchHunks) > MaxFinishingTouchPatchHunks {
				add("patchHunks has %d entries (limit %d)", len(r.PatchHunks), MaxFinishingTouchPatchHunks)
			}
			for i, h := range r.PatchHunks {
				if strings.TrimSpace(h.Path) == "" {
					add("patchHunks[%d].path is required", i)
				}
				if h.StartLine < 1 {
					add("patchHunks[%d].startLine must be >= 1", i)
				}
				if h.EndLine < h.StartLine {
					add("patchHunks[%d].endLine %d is before startLine %d", i, h.EndLine, h.StartLine)
				}
				if strings.TrimSpace(h.Diff) == "" {
					add("patchHunks[%d].diff is required", i)
				} else {
					if len(h.Diff) > MaxSuggestionDiffBytes {
						add("patchHunks[%d].diff exceeds %d bytes", i, MaxSuggestionDiffBytes)
					}
					if lines := strings.Count(h.Diff, "\n") + 1; lines > MaxSuggestionDiffLines {
						add("patchHunks[%d].diff has %d lines (limit %d)", i, lines, MaxSuggestionDiffLines)
					}
				}
			}
		case FinishingTouchKindPrompt:
			if strings.TrimSpace(r.PromptText) == "" {
				add("promptText is required for an available prompt recipe")
			} else if len(r.PromptText) > MaxFinishingTouchPromptBytes {
				add("promptText exceeds %d bytes", MaxFinishingTouchPromptBytes)
			}
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("invalid finishing-touch recipe: %s", strings.Join(problems, "; "))
	}
	return nil
}

// ValidateFinishingTouches checks the additive finishing-touches invariants
// on a review result.
func ValidateFinishingTouches(recipes []FinishingTouchRecipe) error {
	if len(recipes) > MaxFinishingTouchRecipes {
		return fmt.Errorf("finishingTouches has %d entries (limit %d)", len(recipes), MaxFinishingTouchRecipes)
	}
	seen := make(map[string]struct{}, len(recipes))
	for i, r := range recipes {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("finishingTouches[%d]: %v", i, err)
		}
		if _, dup := seen[r.ID]; dup {
			return fmt.Errorf("finishingTouches has duplicate id %q", r.ID)
		}
		seen[r.ID] = struct{}{}
	}
	return nil
}
