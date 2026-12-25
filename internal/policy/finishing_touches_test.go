package policy

import (
	"strings"
	"testing"
)

func TestFinishingTouchesPolicyValidateValid(t *testing.T) {
	cases := []struct {
		name   string
		policy *FinishingTouchesPolicy
	}{
		{"nil", nil},
		{"disabled", &FinishingTouchesPolicy{Enabled: false}},
		{"enabled all", &FinishingTouchesPolicy{Enabled: true}},
		{"enabled subset", &FinishingTouchesPolicy{Enabled: true, Recipes: []string{RecipeFormatCleanup, RecipeChangelogEntry}}},
		{"with instructions", &FinishingTouchesPolicy{
			Enabled: true,
			Recipes: []string{RecipeFormatCleanup},
			Instructions: map[string]string{
				RecipeFormatCleanup: "Use tabs",
			},
		}},
	}
	for _, c := range cases {
		if err := c.policy.Validate(); err != nil {
			t.Errorf("%s: unexpected error: %v", c.name, err)
		}
	}
}

func TestFinishingTouchesPolicyValidateInvalid(t *testing.T) {
	cases := []struct {
		name   string
		policy *FinishingTouchesPolicy
		want   string
	}{
		{
			"unknown recipe",
			&FinishingTouchesPolicy{Enabled: true, Recipes: []string{"nonexistent"}},
			"not a supported recipe",
		},
		{
			"duplicate recipe",
			&FinishingTouchesPolicy{Enabled: true, Recipes: []string{RecipeFormatCleanup, RecipeFormatCleanup}},
			"duplicated",
		},
		{
			"invalid name format",
			&FinishingTouchesPolicy{Enabled: true, Recipes: []string{"Invalid_Name"}},
			"not a valid recipe name",
		},
		{
			"too many recipes",
			&FinishingTouchesPolicy{Enabled: true, Recipes: []string{
				RecipeFormatCleanup, RecipeImportCleanup, RecipeDocstringScaffold,
				RecipeTestScaffold, RecipeChangelogEntry, "a", "b", "c", "d",
			}},
			"limit",
		},
		{
			"unknown instruction key",
			&FinishingTouchesPolicy{
				Enabled:      true,
				Instructions: map[string]string{"nonexistent": "text"},
			},
			"not a supported recipe",
		},
		{
			"oversized instruction",
			&FinishingTouchesPolicy{
				Enabled: true,
				Instructions: map[string]string{
					RecipeFormatCleanup: strings.Repeat("x", MaxFinishingTouchPolicyInstructionBytes+1),
				},
			},
			"exceeds",
		},
		{
			"executable markup in instruction",
			&FinishingTouchesPolicy{
				Enabled: true,
				Instructions: map[string]string{
					RecipeFormatCleanup: "<script>alert(1)</script>",
				},
			},
			"executable markup",
		},
	}
	for _, c := range cases {
		err := c.policy.Validate()
		if err == nil {
			t.Errorf("%s: expected error, got nil", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q does not contain %q", c.name, err.Error(), c.want)
		}
	}
}

func TestFinishingTouchesPolicyEffectiveRecipes(t *testing.T) {
	// Nil policy.
	var nilPolicy *FinishingTouchesPolicy
	if got := nilPolicy.EffectiveRecipes(); got != nil {
		t.Errorf("nil policy: expected nil, got %v", got)
	}
	// Disabled.
	disabled := &FinishingTouchesPolicy{Enabled: false}
	if got := disabled.EffectiveRecipes(); got != nil {
		t.Errorf("disabled: expected nil, got %v", got)
	}
	// Enabled with no recipes = all.
	all := &FinishingTouchesPolicy{Enabled: true}
	got := all.EffectiveRecipes()
	if len(got) != len(FinishingTouchRecipeNames) {
		t.Errorf("enabled all: expected %d, got %d", len(FinishingTouchRecipeNames), len(got))
	}
	// Enabled with subset.
	subset := &FinishingTouchesPolicy{Enabled: true, Recipes: []string{RecipeChangelogEntry, RecipeFormatCleanup}}
	got = subset.EffectiveRecipes()
	if len(got) != 2 {
		t.Fatalf("subset: expected 2, got %d", len(got))
	}
	// Should be in deterministic order (policy order, not request order).
	if got[0] != RecipeFormatCleanup || got[1] != RecipeChangelogEntry {
		t.Errorf("subset order: got %v", got)
	}
}

func TestPolicyParseFinishingTouches(t *testing.T) {
	data := `{
		"schemaVersion": 1,
		"finishingTouches": {
			"enabled": true,
			"recipes": ["format-cleanup", "changelog-entry"],
			"instructions": {
				"format-cleanup": "Use tabs"
			}
		}
	}`
	p, err := Parse([]byte(data))
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if p.FinishingTouches == nil {
		t.Fatal("expected FinishingTouches to be parsed")
	}
	if !p.FinishingTouches.Enabled {
		t.Error("expected enabled")
	}
	if len(p.FinishingTouches.Recipes) != 2 {
		t.Errorf("expected 2 recipes, got %d", len(p.FinishingTouches.Recipes))
	}
	if p.FinishingTouches.Instructions[RecipeFormatCleanup] != "Use tabs" {
		t.Error("expected custom instruction")
	}
}

func TestPolicyParseFinishingTouchesUnknownKey(t *testing.T) {
	data := `{
		"schemaVersion": 1,
		"finishingTouches": {
			"enabled": true,
			"unknownField": "value"
		}
	}`
	_, err := Parse([]byte(data))
	if err == nil {
		t.Fatal("expected error for unknown field")
	}
	if !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("expected unknown field error, got: %v", err)
	}
}

func TestPolicyParseFinishingTouchesInvalidRecipe(t *testing.T) {
	data := `{
		"schemaVersion": 1,
		"finishingTouches": {
			"enabled": true,
			"recipes": ["nonexistent-recipe"]
		}
	}`
	_, err := Parse([]byte(data))
	if err == nil {
		t.Fatal("expected error for unknown recipe")
	}
	if !strings.Contains(err.Error(), "not a supported recipe") {
		t.Errorf("expected unsupported recipe error, got: %v", err)
	}
}

func TestHierarchyMergeFinishingTouches(t *testing.T) {
	lower := &Policy{
		SchemaVersion: SchemaVersion,
		FinishingTouches: &FinishingTouchesPolicy{
			Enabled: true,
			Recipes: []string{RecipeFormatCleanup},
		},
	}
	higher := &Policy{
		SchemaVersion: SchemaVersion,
		FinishingTouches: &FinishingTouchesPolicy{
			Enabled: true,
			Recipes: []string{RecipeChangelogEntry},
		},
	}
	// Higher layer wins (whole block).
	exp := ResolveHierarchy(
		PolicyLayer{Scope: "repo", Source: "lower", Policy: lower},
		PolicyLayer{Scope: "cli", Source: "higher", Policy: higher},
	)
	if exp.EffectivePolicy.FinishingTouches == nil {
		t.Fatal("expected FinishingTouches in effective policy")
	}
	recipes := exp.EffectivePolicy.FinishingTouches.EffectiveRecipes()
	if len(recipes) != 1 || recipes[0] != RecipeChangelogEntry {
		t.Errorf("expected higher layer recipes to win, got %v", recipes)
	}
	// Lower layer only.
	exp2 := ResolveHierarchy(
		PolicyLayer{Scope: "repo", Source: "lower", Policy: lower},
	)
	if exp2.EffectivePolicy.FinishingTouches == nil {
		t.Fatal("expected FinishingTouches from single layer")
	}
	recipes2 := exp2.EffectivePolicy.FinishingTouches.EffectiveRecipes()
	if len(recipes2) != 1 || recipes2[0] != RecipeFormatCleanup {
		t.Errorf("expected lower layer recipes, got %v", recipes2)
	}
}
