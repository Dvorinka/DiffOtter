package policy

import "strings"

// PolicyLayer represents one named layer in precedence order (lowest to highest:
// built-in -> operator -> workspace -> repository -> cli).
type PolicyLayer struct {
	Scope  string  `json:"scope"`
	Source string  `json:"source"`
	Policy *Policy `json:"policy"`
}

// LayerSummary records one layer's contribution to the effective policy.
type LayerSummary struct {
	Scope            string `json:"scope"`
	Source           string `json:"source"`
	Profile          string `json:"profile,omitempty"`
	FailOn           string `json:"failOn,omitempty"`
	MinSeverity      string `json:"minSeverity,omitempty"`
	SuppressionCount int    `json:"suppressionCount"`
	Revision         string `json:"revision"`
}

// AttributedSuppression carries the provenance scope/source of an active suppression.
type AttributedSuppression struct {
	Category string `json:"category"`
	Path     string `json:"path,omitempty"`
	Reason   string `json:"reason"`
	Scope    string `json:"scope"`
	Source   string `json:"source"`
}

// PolicyExplanation describes the effective merged policy and where each setting came from.
type PolicyExplanation struct {
	EffectivePolicy       *Policy                 `json:"effectivePolicy"`
	EffectiveRevision     string                  `json:"effectiveRevision"`
	Profile               string                  `json:"profile"`
	ProfileSource         string                  `json:"profileSource"`
	FailOn                string                  `json:"failOn"`
	FailOnSource          string                  `json:"failOnSource"`
	MinSeverity           string                  `json:"minSeverity"`
	MinSeveritySource     string                  `json:"minSeveritySource"`
	Layers                []LayerSummary          `json:"layers"`
	EffectiveSuppressions []AttributedSuppression `json:"effectiveSuppressions"`
}

// ResolveHierarchy merges ordered policy layers (lowest to highest precedence).
// Higher-precedence non-empty failOn overrides lower layers; suppressions are
// merged and deduplicated by (category, path) with the highest-precedence layer
// supplying the winning reason and provenance.
func ResolveHierarchy(layers ...PolicyLayer) PolicyExplanation {
	effective := &Policy{SchemaVersion: SchemaVersion}
	failOnSource := "built-in"
	minSeveritySource := "built-in"
	profileSource := "built-in"
	summaries := make([]LayerSummary, 0, len(layers))
	type key struct{ cat, path string }
	suppMap := make(map[key]AttributedSuppression)
	order := make([]key, 0)

	for _, layer := range layers {
		if layer.Policy == nil {
			continue
		}
		scope := strings.TrimSpace(layer.Scope)
		if scope == "" {
			scope = "policy"
		}
		src := strings.TrimSpace(layer.Source)
		if src == "" {
			src = scope
		}
		spec, hasProfile := Profile(layer.Policy.Profile)
		resolvedFailOn := layer.Policy.FailOn
		if resolvedFailOn == "" && hasProfile {
			resolvedFailOn = spec.FailOn
		}
		resolvedMinSeverity := layer.Policy.MinSeverity
		if resolvedMinSeverity == "" && hasProfile {
			resolvedMinSeverity = spec.MinSeverity
		}
		summaries = append(summaries, LayerSummary{
			Scope:            scope,
			Source:           src,
			Profile:          layer.Policy.Profile,
			FailOn:           resolvedFailOn,
			MinSeverity:      resolvedMinSeverity,
			SuppressionCount: len(layer.Policy.Suppressions),
			Revision:         layer.Policy.Revision(),
		})
		if layer.Policy.FailOn != "" {
			effective.FailOn = layer.Policy.FailOn
			failOnSource = scope + ":" + src
		} else if hasProfile {
			effective.FailOn = spec.FailOn
			failOnSource = scope + ":" + src + ":profile." + layer.Policy.Profile
		}
		if layer.Policy.MinSeverity != "" {
			effective.MinSeverity = layer.Policy.MinSeverity
			minSeveritySource = scope + ":" + src
		} else if hasProfile {
			effective.MinSeverity = spec.MinSeverity
			minSeveritySource = scope + ":" + src + ":profile." + layer.Policy.Profile
		}
		if layer.Policy.Profile != "" {
			effective.Profile = layer.Policy.Profile
			profileSource = scope + ":" + src
		}
		if layer.Policy.Context != nil {
			// The highest-precedence layer that names context wins, matching
			// failOn semantics; lower layers never merge repository lists.
			effective.Context = layer.Policy.Context
		}
		if layer.Policy.Output != nil {
			// Output customization is a whole configuration block; the
			// highest-precedence layer that sets it wins.
			effective.Output = layer.Policy.Output
		}
		if layer.Policy.PreMergeChecks != nil {
			// Pre-merge checks are a whole configuration block; the
			// highest-precedence layer that sets it wins.
			effective.PreMergeChecks = layer.Policy.PreMergeChecks
		}
		if layer.Policy.FinishingTouches != nil {
			// Finishing-touch recipes are a whole configuration block; the
			// highest-precedence layer that sets it wins.
			effective.FinishingTouches = layer.Policy.FinishingTouches
		}
		if layer.Policy.Suggestions != nil {
			// Fix suggestions are a whole configuration block; the
			// highest-precedence layer that sets it wins.
			effective.Suggestions = layer.Policy.Suggestions
		}
		if layer.Policy.Docstrings != nil {
			// Docstring suggestions are a whole configuration block; the
			// highest-precedence layer that sets it wins.
			effective.Docstrings = layer.Policy.Docstrings
		}
		for _, s := range layer.Policy.Suppressions {
			k := key{cat: s.Category, path: s.Path}
			if _, exists := suppMap[k]; !exists {
				order = append(order, k)
			}
			suppMap[k] = AttributedSuppression{
				Category: s.Category,
				Path:     s.Path,
				Reason:   s.Reason,
				Scope:    scope,
				Source:   src,
			}
		}
	}

	attributed := make([]AttributedSuppression, 0, len(order))
	for _, k := range order {
		item := suppMap[k]
		attributed = append(attributed, item)
		effective.Suppressions = append(effective.Suppressions, Suppression{
			Category: item.Category,
			Path:     item.Path,
			Reason:   item.Reason,
		})
	}

	return PolicyExplanation{
		EffectivePolicy:       effective,
		EffectiveRevision:     effective.Revision(),
		Profile:               effective.Profile,
		ProfileSource:         profileSource,
		FailOn:                effective.EffectiveFailOn(),
		FailOnSource:          failOnSource,
		MinSeverity:           effective.EffectiveMinSeverity(),
		MinSeveritySource:     minSeveritySource,
		Layers:                summaries,
		EffectiveSuppressions: attributed,
	}
}
