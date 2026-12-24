package configstore

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSCIMConfigValidationRedactionAndEnv(t *testing.T) {
	operatorToken := strings.Repeat("o", 32)
	scimToken := strings.Repeat("s", 32)
	cfg := Config{APIToken: operatorToken, SCIMToken: scimToken}
	if err := Validate(cfg); err != nil {
		t.Fatalf("Validate valid SCIM config: %v", err)
	}
	if err := ValidateSCIM(cfg, true, true); err != nil {
		t.Fatalf("ValidateSCIM valid config: %v", err)
	}
	if err := ValidateSCIM(cfg, false, true); err == nil || !strings.Contains(err.Error(), "TEAM_MODE") {
		t.Fatalf("ValidateSCIM without team mode = %v", err)
	}
	if err := ValidateSCIM(cfg, true, false); err == nil || !strings.Contains(err.Error(), "Postgres") {
		t.Fatalf("ValidateSCIM without Postgres = %v", err)
	}
	for _, invalid := range []Config{
		{APIToken: operatorToken, SCIMToken: "short"},
		{APIToken: operatorToken, SCIMToken: strings.Repeat("s", 31) + " "},
		{APIToken: operatorToken, SCIMToken: operatorToken},
		{APIToken: operatorToken, SCIMToken: strings.Repeat("s", 513)},
	} {
		if err := Validate(invalid); err == nil {
			t.Fatalf("Validate accepted invalid SCIM config: %+v", invalid)
		}
	}

	redacted := Redacted(cfg)
	if redacted.SCIMToken != RedactedPlaceholder {
		t.Fatalf("SCIM token not redacted: %q", redacted.SCIMToken)
	}
	if !StatusOf(cfg).SCIMTokenSet {
		t.Fatal("SCIM token status not set")
	}
	for _, value := range []any{cfg, redacted, StatusOf(cfg), ClearSecrets{SCIMToken: true}} {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("marshal config surface: %v", err)
		}
		if strings.Contains(strings.ToLower(string(encoded)), "scim") || strings.Contains(string(encoded), scimToken) {
			t.Fatalf("SCIM credential leaked into normal JSON contract: %s", encoded)
		}
	}

	merged := MergeUpdate(cfg, Config{}, ClearSecrets{})
	if merged.SCIMToken != scimToken {
		t.Fatal("MergeUpdate did not preserve SCIM token")
	}
	cleared := MergeUpdate(cfg, Config{}, ClearSecrets{SCIMToken: true})
	if cleared.SCIMToken != "" {
		t.Fatal("MergeUpdate did not clear SCIM token")
	}
	t.Setenv("DIFFOTTER_SCIM_TOKEN", strings.Repeat("e", 32))
	resolved := ResolveEnv(cfg)
	if resolved.SCIMToken != strings.Repeat("e", 32) {
		t.Fatalf("ResolveEnv SCIM token = %q", resolved.SCIMToken)
	}
}
