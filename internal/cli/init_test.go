package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitCreatesValidPolicyAndRespectsForce(t *testing.T) {
	dir := t.TempDir()

	code, out, errOut := runCLI(t, dir, "init")
	if code != 0 || errOut != "" || !strings.Contains(out, "Created .diffotter.json (preset=standard, failOn=warning)") {
		t.Fatalf("init default: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, dir, "config", "validate", "--config", filepath.Join(dir, ".diffotter.json"))
	if code != 0 || errOut != "" || !strings.Contains(out, "valid") {
		t.Fatalf("config validate after init: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	// Refuse overwrite without --force.
	code, _, errOut = runCLI(t, dir, "init")
	if code != 2 || !strings.Contains(errOut, "already exists") {
		t.Fatalf("init overwrite without force: code=%d stderr=%q", code, errOut)
	}

	// Overwrite with --force and strict preset.
	code, out, errOut = runCLI(t, dir, "init", "--preset", "strict", "--force")
	if code != 0 || errOut != "" || !strings.Contains(out, "failOn=info") {
		t.Fatalf("init strict force: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	// Custom output path and --fail-on override.
	custom := filepath.Join(dir, "sub", "policy.json")
	code, _, errOut = runCLI(t, dir, "init", "--output", custom, "--fail-on", "error")
	if code != 0 || errOut != "" {
		t.Fatalf("init custom: code=%d stderr=%q", code, errOut)
	}
	if data, err := os.ReadFile(custom); err != nil || !strings.Contains(string(data), `"failOn": "error"`) {
		t.Fatalf("custom policy = %q err=%v", string(data), err)
	}

	// Reject invalid preset / fail-on.
	if code, _, _ := runCLI(t, dir, "init", "--preset", "nope", "--force"); code != 2 {
		t.Fatalf("invalid preset exit = %d, want 2", code)
	}
	if code, _, _ := runCLI(t, dir, "init", "--fail-on", "critical", "--force"); code != 2 {
		t.Fatalf("invalid fail-on exit = %d, want 2", code)
	}
}
