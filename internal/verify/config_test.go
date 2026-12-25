package verify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseConfigValid(t *testing.T) {
	data := `{
		"schemaVersion": 1,
		"allowedExecutables": ["go", "make", "bash"],
		"scenarios": [
			{"id": "go-test", "title": "Run Go tests", "argv": ["go", "test", "./..."]},
			{"id": "make-check", "title": "Run make check", "argv": ["make", "check"], "timeoutSeconds": 120, "maxOutputBytes": 131072}
		]
	}`
	cfg, err := ParseConfig([]byte(data))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	if cfg.SchemaVersion != 1 {
		t.Fatalf("schemaVersion = %d", cfg.SchemaVersion)
	}
	if len(cfg.Scenarios) != 2 {
		t.Fatalf("scenarios = %d", len(cfg.Scenarios))
	}
	sc, err := cfg.FindScenario("go-test")
	if err != nil {
		t.Fatalf("FindScenario: %v", err)
	}
	if sc.TimeoutSeconds != DefaultTimeoutSeconds {
		t.Fatalf("default timeout = %d", sc.TimeoutSeconds)
	}
	if sc.MaxOutputBytes != DefaultMaxOutputBytes {
		t.Fatalf("default maxOutputBytes = %d", sc.MaxOutputBytes)
	}
	if sc.Cwd != "." {
		t.Fatalf("default cwd = %q", sc.Cwd)
	}
}

func TestParseConfigStrictUnknownKeys(t *testing.T) {
	data := `{
		"schemaVersion": 1,
		"allowedExecutables": ["go"],
		"unknownKey": true,
		"scenarios": []
	}`
	if _, err := ParseConfig([]byte(data)); err == nil {
		t.Fatal("expected error for unknown top-level key")
	}
	data = `{
		"schemaVersion": 1,
		"allowedExecutables": ["go"],
		"scenarios": [{"id": "x", "title": "t", "argv": ["go"], "unknownField": 1}]
	}`
	if _, err := ParseConfig([]byte(data)); err == nil {
		t.Fatal("expected error for unknown scenario key")
	}
}

func TestParseConfigWrongSchemaVersion(t *testing.T) {
	data := `{"schemaVersion": 2, "allowedExecutables": [], "scenarios": []}`
	if _, err := ParseConfig([]byte(data)); err == nil {
		t.Fatal("expected error for schemaVersion 2")
	}
}

func TestParseConfigDuplicateIDs(t *testing.T) {
	data := `{
		"schemaVersion": 1,
		"allowedExecutables": ["go"],
		"scenarios": [
			{"id": "test", "title": "a", "argv": ["go"]},
			{"id": "test", "title": "b", "argv": ["go"]}
		]
	}`
	if _, err := ParseConfig([]byte(data)); err == nil {
		t.Fatal("expected error for duplicate ids")
	}
}

func TestParseConfigBadIDPattern(t *testing.T) {
	for _, id := range []string{"", "A", "-bad", "bad id", strings.Repeat("a", 65), "UPPER"} {
		data := `{"schemaVersion": 1, "allowedExecutables": ["go"], "scenarios": [{"id": "` + id + `", "title": "t", "argv": ["go"]}]}`
		if _, err := ParseConfig([]byte(data)); err == nil {
			t.Fatalf("expected error for id %q", id)
		}
	}
}

func TestParseConfigExecutableNotAllowlisted(t *testing.T) {
	data := `{
		"schemaVersion": 1,
		"allowedExecutables": ["go"],
		"scenarios": [{"id": "x", "title": "t", "argv": ["rm", "-rf", "/"]}]
	}`
	if _, err := ParseConfig([]byte(data)); err == nil {
		t.Fatal("expected error for non-allowlisted executable")
	}
}

func TestParseConfigEmptyAllowlistDeniesAll(t *testing.T) {
	data := `{
		"schemaVersion": 1,
		"allowedExecutables": [],
		"scenarios": [{"id": "x", "title": "t", "argv": ["go"]}]
	}`
	if _, err := ParseConfig([]byte(data)); err == nil {
		t.Fatal("expected error: empty allowlist denies all")
	}
}

func TestParseConfigArgvBounds(t *testing.T) {
	// Too many args.
	args := make([]string, MaxArgv+1)
	for i := range args {
		args[i] = "x"
	}
	args[0] = "go"
	data := `{"schemaVersion": 1, "allowedExecutables": ["go"], "scenarios": [{"id": "x", "title": "t", "argv": [`
	for i, a := range args {
		if i > 0 {
			data += ","
		}
		data += `"` + a + `"`
	}
	data += `]}]}`
	if _, err := ParseConfig([]byte(data)); err == nil {
		t.Fatal("expected error for too many argv entries")
	}

	// Arg too long.
	longArg := strings.Repeat("a", MaxArgBytes+1)
	data = `{"schemaVersion": 1, "allowedExecutables": ["go"], "scenarios": [{"id": "x", "title": "t", "argv": ["go", "` + longArg + `"]}]}`
	if _, err := ParseConfig([]byte(data)); err == nil {
		t.Fatal("expected error for oversized arg")
	}
}

func TestParseConfigTimeoutBounds(t *testing.T) {
	data := `{"schemaVersion": 1, "allowedExecutables": ["go"], "scenarios": [{"id": "x", "title": "t", "argv": ["go"], "timeoutSeconds": 301}]}`
	if _, err := ParseConfig([]byte(data)); err == nil {
		t.Fatal("expected error for timeoutSeconds > 300")
	}
	data = `{"schemaVersion": 1, "allowedExecutables": ["go"], "scenarios": [{"id": "x", "title": "t", "argv": ["go"], "timeoutSeconds": -1}]}`
	if _, err := ParseConfig([]byte(data)); err == nil {
		t.Fatal("expected error for negative timeoutSeconds")
	}
}

func TestParseConfigMaxOutputBounds(t *testing.T) {
	data := `{"schemaVersion": 1, "allowedExecutables": ["go"], "scenarios": [{"id": "x", "title": "t", "argv": ["go"], "maxOutputBytes": 1048577}]}`
	if _, err := ParseConfig([]byte(data)); err == nil {
		t.Fatal("expected error for maxOutputBytes > 1048576")
	}
}

func TestValidateCwd(t *testing.T) {
	for _, cwd := range []string{"/abs/path", "../escape", "a/../../b", ".."} {
		if err := ValidateCwd(cwd); err == nil {
			t.Fatalf("expected error for cwd %q", cwd)
		}
	}
	for _, cwd := range []string{"", ".", "subdir", "a/b/c", "web/scripts"} {
		if err := ValidateCwd(cwd); err != nil {
			t.Fatalf("unexpected error for cwd %q: %v", cwd, err)
		}
	}
}

func TestLoadConfigTooLarge(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	big := strings.Repeat("x", MaxConfigBytes+1)
	if err := os.WriteFile(path, []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("expected error for oversized config")
	}
}

func TestLoadConfigMissing(t *testing.T) {
	if _, err := LoadConfig("/nonexistent/path/config.json"); err == nil {
		t.Fatal("expected error for missing config")
	}
}

func TestFindScenarioNotFound(t *testing.T) {
	cfg := &Config{SchemaVersion: 1, Scenarios: []Scenario{{ID: "a", Argv: []string{"go"}}}}
	if _, err := cfg.FindScenario("b"); err == nil {
		t.Fatal("expected ErrScenarioNotFound")
	}
}
