package policy

import (
	"strings"
	"testing"
)

func TestProfileDefinitionsAndPolicyParse(t *testing.T) {
	profiles := Profiles()
	if len(profiles) != 3 {
		t.Fatalf("profiles = %+v, want 3", profiles)
	}
	want := map[string]struct{ failOn, minSev string }{
		ProfileQuiet:     {"error", "error"},
		ProfileChill:     {"warning", "warning"},
		ProfileAssertive: {"info", "info"},
	}
	for _, spec := range profiles {
		w, ok := want[spec.Name]
		if !ok || spec.FailOn != w.failOn || spec.MinSeverity != w.minSev || spec.Summary == "" {
			t.Fatalf("unexpected profile spec: %+v", spec)
		}
		p, err := Parse([]byte(`{"schemaVersion":1,"profile":"` + spec.Name + `"}`))
		if err != nil {
			t.Fatalf("parse profile %s: %v", spec.Name, err)
		}
		if p.Profile != spec.Name || p.EffectiveFailOn() != w.failOn || p.EffectiveMinSeverity() != w.minSev {
			t.Fatalf("profile %s effective = failOn %q min %q", spec.Name, p.EffectiveFailOn(), p.EffectiveMinSeverity())
		}
		if p.Revision() == (&Policy{SchemaVersion: SchemaVersion}).Revision() {
			t.Fatalf("profile %s did not change policy revision", spec.Name)
		}
	}

	// Explicit overrides win over profile defaults in the same layer.
	p, err := Parse([]byte(`{"schemaVersion":1,"profile":"quiet","failOn":"warning","minSeverity":"info"}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.EffectiveFailOn() != "warning" || p.EffectiveMinSeverity() != "info" {
		t.Fatalf("override effective = %q/%q", p.EffectiveFailOn(), p.EffectiveMinSeverity())
	}

	// No profile leaves existing defaults unchanged.
	plain, err := Parse([]byte(`{"schemaVersion":1,"failOn":"none"}`))
	if err != nil {
		t.Fatal(err)
	}
	if plain.Profile != "" || plain.EffectiveFailOn() != "none" || plain.EffectiveMinSeverity() != "info" {
		t.Fatalf("plain defaults = %+v", plain)
	}

	// Unknown profile and invalid minSeverity are rejected with clear errors.
	if _, err := Parse([]byte(`{"schemaVersion":1,"profile":"loud"}`)); err == nil || !strings.Contains(err.Error(), "profile \"loud\" is not supported") {
		t.Fatalf("unknown profile error = %v", err)
	}
	if _, err := Parse([]byte(`{"schemaVersion":1,"profile":"Quiet"}`)); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("case-sensitive profile error = %v", err)
	}
	if _, err := Parse([]byte(`{"schemaVersion":1,"minSeverity":"fatal"}`)); err == nil || !strings.Contains(err.Error(), "minSeverity") {
		t.Fatalf("bad minSeverity error = %v", err)
	}
}

func TestResolveHierarchyProfilesAndSources(t *testing.T) {
	quiet := &Policy{SchemaVersion: SchemaVersion, Profile: ProfileQuiet}
	repoExplicit := &Policy{SchemaVersion: SchemaVersion, FailOn: "error"}
	exp := ResolveHierarchy(
		PolicyLayer{Scope: "operator", Source: "org.json", Policy: quiet},
		PolicyLayer{Scope: "repository", Source: ".diffotter.json", Policy: repoExplicit},
	)
	if exp.Profile != ProfileQuiet || exp.ProfileSource != "operator:org.json" {
		t.Fatalf("profile = %q from %q", exp.Profile, exp.ProfileSource)
	}
	if exp.FailOn != "error" || exp.FailOnSource != "repository:.diffotter.json" {
		t.Fatalf("failOn = %q from %q", exp.FailOn, exp.FailOnSource)
	}
	if exp.MinSeverity != "error" || exp.MinSeveritySource != "operator:org.json:profile.quiet" {
		t.Fatalf("minSeverity = %q from %q", exp.MinSeverity, exp.MinSeveritySource)
	}
	if len(exp.Layers) != 2 || exp.Layers[0].Profile != ProfileQuiet || exp.Layers[0].MinSeverity != "error" || exp.Layers[1].MinSeverity != "" {
		t.Fatalf("layers = %+v", exp.Layers)
	}

	assertive := &Policy{SchemaVersion: SchemaVersion, Profile: ProfileAssertive}
	chillOverride := &Policy{SchemaVersion: SchemaVersion, Profile: ProfileChill, FailOn: "error", MinSeverity: "warning"}
	exp2 := ResolveHierarchy(
		PolicyLayer{Scope: "operator", Source: "org.json", Policy: quiet},
		PolicyLayer{Scope: "workspace", Source: "workspace.json", Policy: assertive},
		PolicyLayer{Scope: "repository", Source: ".diffotter.json", Policy: chillOverride},
	)
	if exp2.Profile != ProfileChill || exp2.ProfileSource != "repository:.diffotter.json" {
		t.Fatalf("override profile = %q from %q", exp2.Profile, exp2.ProfileSource)
	}
	if exp2.FailOn != "error" || exp2.FailOnSource != "repository:.diffotter.json" {
		t.Fatalf("override failOn = %q from %q", exp2.FailOn, exp2.FailOnSource)
	}
	if exp2.MinSeverity != "warning" || exp2.MinSeveritySource != "repository:.diffotter.json" {
		t.Fatalf("override minSeverity = %q from %q", exp2.MinSeverity, exp2.MinSeveritySource)
	}

	builtin := ResolveHierarchy()
	if builtin.Profile != "" || builtin.ProfileSource != "built-in" || builtin.MinSeverity != "info" || builtin.MinSeveritySource != "built-in" || builtin.FailOn != "none" {
		t.Fatalf("builtin explanation = %+v", builtin)
	}
}
