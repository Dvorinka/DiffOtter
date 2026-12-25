package policy

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	// MaxFinishingTouchRecipes bounds the named recipes one policy may enable.
	MaxFinishingTouchPolicyRecipes = 8
	// MaxFinishingTouchRecipeNameBytes bounds one recipe name in policy.
	MaxFinishingTouchRecipeNameBytes = 64
	// MaxFinishingTouchInstructionsBytes bounds one custom instruction string.
	MaxFinishingTouchPolicyInstructionBytes = 500
	// MaxFinishingTouchInstructionEntries bounds the custom instruction map.
	MaxFinishingTouchInstructionEntries = 8
)

// Named finishing-touch recipes supported by this build. Recipes are
// deterministic, opt-in, and human-requested only; DiffOtter never executes,
// applies, commits, or pushes them.
const (
	RecipeFormatCleanup     = "format-cleanup"
	RecipeImportCleanup     = "import-cleanup"
	RecipeDocstringScaffold = "docstring-scaffold"
	RecipeTestScaffold      = "test-scaffold"
	RecipeChangelogEntry    = "changelog-entry"
)

// FinishingTouchRecipeNames lists the supported recipe names in deterministic
// order.
var FinishingTouchRecipeNames = []string{
	RecipeFormatCleanup,
	RecipeImportCleanup,
	RecipeDocstringScaffold,
	RecipeTestScaffold,
	RecipeChangelogEntry,
}

var recipeNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// FinishingTouchesPolicy opts into named finishing-touch recipes layered on
// stored review facts. It is off by default: an absent finishingTouches
// section means no recipes are generated and existing policy files and
// outputs are unchanged. Recipes are data for human approval only; DiffOtter
// never applies, commits, pushes, or executes them.
type FinishingTouchesPolicy struct {
	Enabled bool `json:"enabled,omitempty"`
	// Recipes optionally selects a subset of the named recipes. When empty
	// and Enabled is true, all named recipes are generated.
	Recipes []string `json:"recipes,omitempty"`
	// Instructions optionally maps a recipe name to a bounded custom
	// instruction string included in that recipe's result.
	Instructions map[string]string `json:"instructions,omitempty"`
}

// EffectiveRecipes returns the recipe names this policy enables, in
// deterministic order. When Recipes is empty and Enabled is true, all named
// recipes are returned.
func (f *FinishingTouchesPolicy) EffectiveRecipes() []string {
	if f == nil || !f.Enabled {
		return nil
	}
	if len(f.Recipes) == 0 {
		out := make([]string, len(FinishingTouchRecipeNames))
		copy(out, FinishingTouchRecipeNames)
		return out
	}
	out := make([]string, 0, len(f.Recipes))
	seen := make(map[string]struct{}, len(f.Recipes))
	for _, name := range FinishingTouchRecipeNames {
		for _, wanted := range f.Recipes {
			if wanted == name {
				if _, dup := seen[name]; !dup {
					seen[name] = struct{}{}
					out = append(out, name)
				}
				break
			}
		}
	}
	return out
}

// Validate checks the finishing-touches policy section. It rejects unknown
// recipe names, unknown instruction keys, duplicate recipes, oversized
// fields, and executable markup.
func (f *FinishingTouchesPolicy) Validate() error {
	if f == nil {
		return nil
	}
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	if len(f.Recipes) > MaxFinishingTouchPolicyRecipes {
		add("finishingTouches.recipes has %d entries (limit %d)", len(f.Recipes), MaxFinishingTouchPolicyRecipes)
	}
	seen := make(map[string]struct{}, len(f.Recipes))
	for i, name := range f.Recipes {
		prefix := fmt.Sprintf("finishingTouches.recipes[%d]", i)
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			add("%s is empty", prefix)
			continue
		}
		if len(trimmed) > MaxFinishingTouchRecipeNameBytes {
			add("%s exceeds %d bytes", prefix, MaxFinishingTouchRecipeNameBytes)
			continue
		}
		if !recipeNameRe.MatchString(trimmed) {
			add("%s %q is not a valid recipe name", prefix, name)
			continue
		}
		if !isKnownRecipe(trimmed) {
			add("%s %q is not a supported recipe (want one of %s)", prefix, name, strings.Join(FinishingTouchRecipeNames, ", "))
			continue
		}
		if _, dup := seen[trimmed]; dup {
			add("%s %q is duplicated", prefix, name)
			continue
		}
		seen[trimmed] = struct{}{}
	}
	if len(f.Instructions) > MaxFinishingTouchInstructionEntries {
		add("finishingTouches.instructions has %d entries (limit %d)", len(f.Instructions), MaxFinishingTouchInstructionEntries)
	}
	for name, instruction := range f.Instructions {
		trimmed := strings.TrimSpace(name)
		if !isKnownRecipe(trimmed) {
			add("finishingTouches.instructions key %q is not a supported recipe", name)
			continue
		}
		if len(instruction) > MaxFinishingTouchPolicyInstructionBytes {
			add("finishingTouches.instructions[%q] exceeds %d bytes", name, MaxFinishingTouchPolicyInstructionBytes)
		}
		if containsExecutableMarkup(instruction) {
			add("finishingTouches.instructions[%q] must not contain executable markup", name)
		}
	}
	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
}

func isKnownRecipe(name string) bool {
	for _, n := range FinishingTouchRecipeNames {
		if n == name {
			return true
		}
	}
	return false
}
