package policy

import (
	"strings"
	"testing"
)

func validCheckJSON() string {
	return `{"schemaVersion":1,"preMergeChecks":{"checks":[{"id":"tests","kind":"tests_updated","mode":"error"}]}}`
}

func TestParsePreMergeChecksValid(t *testing.T) {
	p, err := Parse([]byte(validCheckJSON()))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if p.PreMergeChecks == nil || len(p.PreMergeChecks.Checks) != 1 {
		t.Fatalf("preMergeChecks = %+v", p.PreMergeChecks)
	}
	c := p.PreMergeChecks.Checks[0]
	if c.ID != "tests" || c.Kind != PreMergeCheckKindTestsUpdated || c.Mode != "error" {
		t.Fatalf("check = %+v", c)
	}
}

func TestParsePreMergeChecksAbsentSectionUnchanged(t *testing.T) {
	p, err := Parse([]byte(`{"schemaVersion":1,"failOn":"warning"}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if p.PreMergeChecks != nil {
		t.Fatalf("absent section must stay nil, got %+v", p.PreMergeChecks)
	}
}

func TestParsePreMergeChecksUnknownKeyRejected(t *testing.T) {
	_, err := Parse([]byte(`{"schemaVersion":1,"preMergeChecks":{"checks":[{"id":"a","kind":"tests_updated","mode":"error","command":"rm -rf /"}]}}`))
	if err == nil {
		t.Fatal("unknown check key must be rejected")
	}
	if !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("error = %v, want unknown field", err)
	}
}

func TestPreMergeChecksValidation(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*PreMergeCheckConfig)
		wantErr string
	}{
		{"missing id", func(c *PreMergeCheckConfig) { c.ID = "" }, "id is required"},
		{"bad id chars", func(c *PreMergeCheckConfig) { c.ID = "Tests Updated" }, "must match"},
		{"id too long", func(c *PreMergeCheckConfig) { c.ID = strings.Repeat("a", 65) }, "exceeds 64 bytes"},
		{"unknown kind", func(c *PreMergeCheckConfig) { c.Kind = "vibes" }, "kind"},
		{"unknown mode", func(c *PreMergeCheckConfig) { c.Mode = "block" }, "mode"},
		{"empty mode", func(c *PreMergeCheckConfig) { c.Mode = "" }, "mode"},
		{"negative minLength", func(c *PreMergeCheckConfig) { c.MinLength = -1 }, "minLength"},
		{"oversized minLength", func(c *PreMergeCheckConfig) { c.MinLength = MaxPreMergeMinLength + 1 }, "minLength"},
		{"absolute pattern", func(c *PreMergeCheckConfig) { c.Kind = PreMergeCheckKindPRTitle; c.Pattern = "/etc/passwd" }, "repository-relative"},
		{"parent pattern", func(c *PreMergeCheckConfig) { c.Kind = PreMergeCheckKindPRTitle; c.Pattern = "../x" }, ".."},
		{"oversized pattern", func(c *PreMergeCheckConfig) { c.Kind = PreMergeCheckKindPRTitle; c.Pattern = strings.Repeat("a", 201) }, "pattern exceeds"},
		{"oversized template", func(c *PreMergeCheckConfig) { c.Kind = PreMergeCheckKindPRTitle; c.Template = strings.Repeat("a", 501) }, "template exceeds"},
		{"too many sections", func(c *PreMergeCheckConfig) {
			c.Kind = PreMergeCheckKindPRDescription
			for i := 0; i <= MaxPreMergeSections; i++ {
				c.RequiredSections = append(c.RequiredSections, "s")
			}
		}, "requiredSections has"},
		{"empty section", func(c *PreMergeCheckConfig) {
			c.Kind = PreMergeCheckKindPRDescription
			c.RequiredSections = []string{""}
		}, "requiredSections[0] is empty"},
		{"companion required for changelog", func(c *PreMergeCheckConfig) { c.Kind = PreMergeCheckKindChangelogDocs }, "companionPaths is required"},
		{"companion required for migration", func(c *PreMergeCheckConfig) { c.Kind = PreMergeCheckKindMigrationSafety }, "companionPaths is required"},
		{"companion required for security", func(c *PreMergeCheckConfig) { c.Kind = PreMergeCheckKindSecuritySensitive }, "companionPaths is required"},
		{"paths required for custom", func(c *PreMergeCheckConfig) {
			c.Kind = PreMergeCheckKindCustomPaths
			c.CompanionPaths = []string{"docs/*"}
		}, "paths is required"},
		{"companion required for custom", func(c *PreMergeCheckConfig) {
			c.Kind = PreMergeCheckKindCustomPaths
			c.Paths = []string{"src/*"}
		}, "companionPaths is required"},
		{"paths rejected for pr_title", func(c *PreMergeCheckConfig) { c.Paths = []string{"a/*"} }, "not supported for kind"},
		{"companion rejected for tests_updated", func(c *PreMergeCheckConfig) { c.CompanionPaths = []string{"a/*"} }, "not supported for kind"},
		{"bad companion glob", func(c *PreMergeCheckConfig) {
			c.Kind = PreMergeCheckKindChangelogDocs
			c.CompanionPaths = []string{"/abs"}
		}, "repository-relative"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := PreMergeCheckConfig{ID: "ok", Kind: PreMergeCheckKindTestsUpdated, Mode: "warning"}
			tc.mutate(&c)
			p := &PreMergeChecksPolicy{Checks: []PreMergeCheckConfig{c}}
			err := p.Validate()
			if err == nil {
				t.Fatalf("expected error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestPreMergeChecksDuplicateIDs(t *testing.T) {
	p := &PreMergeChecksPolicy{Checks: []PreMergeCheckConfig{
		{ID: "dup", Kind: PreMergeCheckKindTestsUpdated, Mode: "off"},
		{ID: "dup", Kind: PreMergeCheckKindLinkedIssue, Mode: "off"},
	}}
	if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "duplicated") {
		t.Fatalf("err = %v, want duplicated", err)
	}
}

func TestPreMergeChecksCountBound(t *testing.T) {
	p := &PreMergeChecksPolicy{}
	for i := 0; i <= MaxPreMergeChecks; i++ {
		p.Checks = append(p.Checks, PreMergeCheckConfig{ID: "c" + strings.Repeat("x", i%10) + string(rune('a'+i%26)), Kind: PreMergeCheckKindTestsUpdated, Mode: "off"})
	}
	// Ensure unique IDs within the bound test.
	p.Checks = p.Checks[:MaxPreMergeChecks+1]
	for i := range p.Checks {
		p.Checks[i].ID = "check-" + strings.Repeat("x", i%50) + string(rune('a'+i%26)) + string(rune('0'+i%10))
	}
	if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("err = %v, want limit error", err)
	}
}

func TestPreMergeChecksAllKindsValid(t *testing.T) {
	p := &PreMergeChecksPolicy{Checks: []PreMergeCheckConfig{
		{ID: "title", Kind: PreMergeCheckKindPRTitle, Mode: "error", Pattern: "feat:*", MinLength: 5, Template: "feat:"},
		{ID: "desc", Kind: PreMergeCheckKindPRDescription, Mode: "warning", MinLength: 10, RequiredSections: []string{"## Summary"}},
		{ID: "issue", Kind: PreMergeCheckKindLinkedIssue, Mode: "error"},
		{ID: "tests", Kind: PreMergeCheckKindTestsUpdated, Mode: "warning"},
		{ID: "changelog", Kind: PreMergeCheckKindChangelogDocs, Mode: "off", CompanionPaths: []string{"CHANGELOG*"}},
		{ID: "migration", Kind: PreMergeCheckKindMigrationSafety, Mode: "error", CompanionPaths: []string{"docs/*"}},
		{ID: "security", Kind: PreMergeCheckKindSecuritySensitive, Mode: "warning", CompanionPaths: []string{"tests/*"}},
		{ID: "custom", Kind: PreMergeCheckKindCustomPaths, Mode: "error", Paths: []string{"src/*"}, CompanionPaths: []string{"docs/*"}},
	}}
	if err := p.Validate(); err != nil {
		t.Fatalf("all kinds valid: %v", err)
	}
}

func TestPreMergeChecksHierarchyWholeBlockWins(t *testing.T) {
	// The highest-precedence layer that sets preMergeChecks wins as a whole
	// block, matching output customization semantics.
	base := &Policy{SchemaVersion: 1, PreMergeChecks: &PreMergeChecksPolicy{Checks: []PreMergeCheckConfig{
		{ID: "base", Kind: PreMergeCheckKindTestsUpdated, Mode: "off"},
	}}}
	override := &Policy{SchemaVersion: 1, PreMergeChecks: &PreMergeChecksPolicy{Checks: []PreMergeCheckConfig{
		{ID: "override", Kind: PreMergeCheckKindLinkedIssue, Mode: "error"},
	}}}
	layers := []PolicyLayer{
		{Scope: "repository", Source: "repo", Policy: base},
		{Scope: "workspace", Source: "ws", Policy: override},
	}
	explanation := ResolveHierarchy(layers...)
	effective := explanation.EffectivePolicy
	if effective.PreMergeChecks == nil || len(effective.PreMergeChecks.Checks) != 1 || effective.PreMergeChecks.Checks[0].ID != "override" {
		t.Fatalf("effective preMergeChecks = %+v, want the workspace block", effective.PreMergeChecks)
	}
}
