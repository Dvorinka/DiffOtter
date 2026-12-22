package policy

import "testing"

func TestResolveHierarchyPrecedenceAndProvenance(t *testing.T) {
	op, err := Parse([]byte(`{"schemaVersion":1,"failOn":"error","suppressions":[{"category":"secret","path":"docs/*","reason":"op default"},{"category":"debug-leftover","reason":"op debug rule"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	repo, err := Parse([]byte(`{"schemaVersion":1,"failOn":"warning","suppressions":[{"category":"secret","path":"docs/*","reason":"repo override"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	exp := ResolveHierarchy(
		PolicyLayer{Scope: "operator", Source: "org.json", Policy: op},
		PolicyLayer{Scope: "repository", Source: ".diffotter.json", Policy: repo},
	)
	if exp.FailOn != "warning" || exp.FailOnSource != "repository:.diffotter.json" {
		t.Fatalf("failOn = %q from %q", exp.FailOn, exp.FailOnSource)
	}
	if len(exp.EffectiveSuppressions) != 2 {
		t.Fatalf("suppressions = %+v", exp.EffectiveSuppressions)
	}
	if exp.EffectiveSuppressions[0].Reason != "repo override" || exp.EffectiveSuppressions[0].Scope != "repository" {
		t.Fatalf("expected repo override, got %+v", exp.EffectiveSuppressions[0])
	}
	if exp.EffectiveSuppressions[1].Scope != "operator" {
		t.Fatalf("expected operator provenance on second rule, got %+v", exp.EffectiveSuppressions[1])
	}
	if exp.EffectiveRevision == "" || len(exp.Layers) != 2 {
		t.Fatalf("unexpected explanation metadata: %+v", exp)
	}
}
