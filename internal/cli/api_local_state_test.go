package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseApiServeStateFileValidation(t *testing.T) {
	t.Setenv("DIFFOTTER_LOCAL_STATE_FILE", "")
	t.Setenv("DIFFOTTER_CONFIG", filepath.Join(t.TempDir(), "missing.json"))

	var stderr strings.Builder
	cfg, code := parseApiServeConfig([]string{"--demo", "--state-file", "/tmp/x.json"}, false, &stderr)
	if cfg != nil || code != 2 || !strings.Contains(stderr.String(), "only supported with --local") {
		t.Fatalf("expected --demo --state-file rejection, got cfg=%v code=%d stderr=%q", cfg, code, stderr.String())
	}

	stderr.Reset()
	statePath := filepath.Join(t.TempDir(), "local-state.json")
	cfg, code = parseApiServeConfig([]string{"--local", "--state-file", statePath}, false, &stderr)
	if cfg == nil || code != 0 || cfg.StateFile != statePath {
		t.Fatalf("expected --local --state-file accepted, got cfg=%+v code=%d stderr=%q", cfg, code, stderr.String())
	}

	if err := os.WriteFile(statePath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIFFOTTER_LOCAL_STATE_FILE", statePath)
	stderr.Reset()
	cfg, code = parseApiServeConfig([]string{}, true, &stderr)
	if cfg == nil || code != 0 || cfg.StateFile != statePath {
		t.Fatalf("expected env DIFFOTTER_LOCAL_STATE_FILE accepted in default local ui mode, got cfg=%+v code=%d stderr=%q", cfg, code, stderr.String())
	}
}
