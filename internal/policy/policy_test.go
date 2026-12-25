package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseValidPolicy(t *testing.T) {
	p, err := Parse([]byte(`{
		"schemaVersion": 1,
		"failOn": "warning",
		"suppressions": [
			{"category": "secret", "path": "docs/*.md", "reason": "fixture example"},
			{"category": "merge-conflict", "reason": "generated file"}
		]
	}`))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if p.FailOn != "warning" || len(p.Suppressions) != 2 {
		t.Fatalf("Parse() = %+v", p)
	}
	if p.EffectiveFailOn() != "warning" {
		t.Fatalf("EffectiveFailOn() = %q", p.EffectiveFailOn())
	}
	if !strings.HasPrefix(p.Revision(), "policy_") || len(p.Revision()) != len("policy_")+16 {
		t.Fatalf("Revision() = %q", p.Revision())
	}
	again, err := Parse([]byte(`{"schemaVersion":1,"failOn":"warning"}`))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if p.Revision() == again.Revision() {
		t.Fatalf("different policy content must change the revision")
	}

	s, ok := p.Match("secret", "docs/example.md")
	if !ok || s.Reason != "fixture example" {
		t.Fatalf("Match glob = %+v, %v", s, ok)
	}
	if _, ok := p.Match("secret", "docs/nested/example.md"); ok {
		t.Fatalf("single-star pattern must not cross directories")
	}
	if _, ok := p.Match("merge-conflict", "any/path.go"); !ok {
		t.Fatalf("empty path suppression must match any path")
	}
	if _, ok := p.Match("other", "docs/example.md"); ok {
		t.Fatalf("category mismatch must not match")
	}
}

func TestParseRejectsInvalidPolicies(t *testing.T) {
	cases := []struct {
		name string
		data string
		want string
	}{
		{"empty", "", "policy file is empty"},
		{"malformed", "{", "malformed policy JSON"},
		{"unknown key", `{"schemaVersion":1,"apiKey":"x"}`, "unknown field"},
		{"trailing data", `{"schemaVersion":1} {}`, "trailing data"},
		{"missing schema", `{"failOn":"warning"}`, "schemaVersion 0"},
		{"bad failOn", `{"schemaVersion":1,"failOn":"fatal"}`, "failOn"},
		{"missing category", `{"schemaVersion":1,"suppressions":[{"reason":"x"}]}`, "category is required"},
		{"missing reason", `{"schemaVersion":1,"suppressions":[{"category":"secret"}]}`, "reason is required"},
		{"bad pattern", `{"schemaVersion":1,"suppressions":[{"category":"secret","path":"[","reason":"x"}]}`, "not a valid pattern"},
		{"parent segment", `{"schemaVersion":1,"suppressions":[{"category":"secret","path":"../x","reason":"x"}]}`, "repository-relative"},
		{"absolute path", `{"schemaVersion":1,"suppressions":[{"category":"secret","path":"/x","reason":"x"}]}`, "repository-relative"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.data))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse() error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestLoadAndDiscover(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	path, err := Discover(nested, root)
	if err != nil || path != "" {
		t.Fatalf("Discover() = %q, %v; want none", path, err)
	}
	policyPath := filepath.Join(root, FileName)
	if err := os.WriteFile(policyPath, []byte(`{"schemaVersion":1,"failOn":"error"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	path, err = Discover(nested, root)
	if err != nil || path != policyPath {
		t.Fatalf("Discover() = %q, %v; want %q", path, err, policyPath)
	}
	p, err := Load(policyPath)
	if err != nil || p.FailOn != "error" {
		t.Fatalf("Load() = %+v, %v", p, err)
	}

	oversized := filepath.Join(root, "big.json")
	if err := os.WriteFile(oversized, []byte(strings.Repeat(" ", MaxFileBytes+1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(oversized); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("Load(oversized) error = %v", err)
	}
}

func TestNilPolicyDefaults(t *testing.T) {
	var p *Policy
	if p.EffectiveFailOn() != "none" || p.Revision() != "" {
		t.Fatalf("nil policy defaults wrong")
	}
	if _, ok := p.Match("secret", "a.go"); ok {
		t.Fatalf("nil policy must not match")
	}
}

func TestParseSuggestionsPolicy(t *testing.T) {
	// Absent suggestions section: nil, existing configs unchanged.
	p, err := Parse([]byte(`{"schemaVersion":1}`))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if p.Suggestions != nil {
		t.Fatalf("Suggestions = %+v, want nil when absent", p.Suggestions)
	}

	// Enabled.
	p, err = Parse([]byte(`{"schemaVersion":1,"suggestions":{"enabled":true}}`))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if p.Suggestions == nil || !p.Suggestions.Enabled {
		t.Fatalf("Suggestions = %+v, want enabled", p.Suggestions)
	}

	// Explicitly disabled.
	p, err = Parse([]byte(`{"schemaVersion":1,"suggestions":{"enabled":false}}`))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if p.Suggestions == nil || p.Suggestions.Enabled {
		t.Fatalf("Suggestions = %+v, want disabled", p.Suggestions)
	}

	// Unknown key inside suggestions is rejected.
	if _, err = Parse([]byte(`{"schemaVersion":1,"suggestions":{"enabled":true,"apply":true}}`)); err == nil {
		t.Fatal("expected rejection for unknown suggestions key, got none")
	}
}
