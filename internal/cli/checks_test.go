package cli

import (
	"bytes"
	"strings"
	"testing"
)

func runCLICapture(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestChecksCommandHelpAndValidation(t *testing.T) {
	// No subcommand: usage on stderr, exit 2.
	code, _, stderr := runCLICapture("checks")
	if code != 2 || !strings.Contains(stderr, "Usage: diffotter checks") {
		t.Fatalf("code = %d stderr = %q", code, stderr)
	}
	// Help: exit 0.
	code, stdout, _ := runCLICapture("checks", "help")
	if code != 0 || !strings.Contains(stdout, "rerun") || !strings.Contains(stdout, "ignore") {
		t.Fatalf("code = %d stdout = %q", code, stdout)
	}
	// Unknown subcommand: exit 2.
	code, _, stderr = runCLICapture("checks", "nope")
	if code != 2 || !strings.Contains(stderr, "unknown checks subcommand") {
		t.Fatalf("code = %d stderr = %q", code, stderr)
	}
	// Top-level help lists checks.
	code, stdout, _ = runCLICapture("help", "checks")
	if code != 0 || !strings.Contains(stdout, "checks rerun") {
		t.Fatalf("code = %d stdout = %q", code, stdout)
	}
}

func TestChecksRerunValidation(t *testing.T) {
	// Missing --run: exit 2.
	code, _, stderr := runCLICapture("checks", "rerun")
	if code != 2 || !strings.Contains(stderr, "--run is required") {
		t.Fatalf("code = %d stderr = %q", code, stderr)
	}
	// Bad format: exit 2.
	code, _, stderr = runCLICapture("checks", "rerun", "--run", "run1", "--format", "yaml")
	if code != 2 || !strings.Contains(stderr, "unsupported format") {
		t.Fatalf("code = %d stderr = %q", code, stderr)
	}
	// Missing DSN: exit 2.
	code, _, stderr = runCLICapture("checks", "rerun", "--run", "run1")
	if code != 2 || !strings.Contains(stderr, "--dsn is required") {
		t.Fatalf("code = %d stderr = %q", code, stderr)
	}
	// Bad policy file: exit 2.
	code, _, stderr = runCLICapture("checks", "rerun", "--run", "run1", "--policy", "/nonexistent/policy.json", "--dsn", "host=127.0.0.1 port=1 dbname=x sslmode=disable")
	if code != 2 || !strings.Contains(stderr, "load policy") {
		t.Fatalf("code = %d stderr = %q", code, stderr)
	}
}

func TestChecksIgnoreValidation(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"missing run", []string{"checks", "ignore", "--check", "c", "--reason", "r"}, "--run is required"},
		{"missing check", []string{"checks", "ignore", "--run", "r", "--reason", "r"}, "--check is required"},
		{"missing reason", []string{"checks", "ignore", "--run", "r", "--check", "c"}, "--reason is required"},
		{"empty reason", []string{"checks", "ignore", "--run", "r", "--check", "c", "--reason", "  "}, "--reason is required"},
		{"oversized reason", []string{"checks", "ignore", "--run", "r", "--check", "c", "--reason", strings.Repeat("a", 2001)}, "exceeds 2000 bytes"},
		{"bad format", []string{"checks", "ignore", "--run", "r", "--check", "c", "--reason", "r", "--format", "xml"}, "unsupported format"},
		{"missing dsn", []string{"checks", "ignore", "--run", "r", "--check", "c", "--reason", "r"}, "--dsn is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := runCLICapture(tc.args...)
			if code != 2 || !strings.Contains(stderr, tc.wantErr) {
				t.Fatalf("code = %d stderr = %q, want containing %q", code, stderr, tc.wantErr)
			}
		})
	}
}

func TestChecksCompletionScriptsMentionChecks(t *testing.T) {
	for _, script := range []string{bashCompletionScript, zshCompletionScript, fishCompletionScript} {
		if !strings.Contains(script, "checks") {
			t.Fatalf("completion script missing checks command")
		}
	}
	if !strings.Contains(bashCompletionScript, "rerun ignore") {
		t.Fatal("bash completion missing checks subcommands")
	}
}
