package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/handoff"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestHandoffCommandInputValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{"help", []string{"handoff", "--help"}, 0},
		{"help topic", []string{"help", "handoff"}, 0},
		{"help export", []string{"help", "handoff", "export"}, 0},
		{"help verify", []string{"help", "handoff", "verify"}, 0},
		{"no subcommand", []string{"handoff"}, 2},
		{"unknown subcommand", []string{"handoff", "bogus"}, 2},
		{"export no run", []string{"handoff", "export"}, 2},
		{"export no dsn", []string{"handoff", "export", "--run", "r1"}, 2},
		{"export bad format", []string{"handoff", "export", "--run", "r1", "--dsn", "x", "--format", "xml"}, 2},
		{"export extra arg", []string{"handoff", "export", "--run", "r1", "--dsn", "x", "extra"}, 2},
		{"verify no file", []string{"handoff", "verify"}, 2},
		{"verify bad format", []string{"handoff", "verify", "f.json", "--format", "xml"}, 2},
		{"verify missing file", []string{"handoff", "verify", "/nonexistent/file.json", "--head", "abc"}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut strings.Builder
			if code := Run(tc.args, &out, &errOut); code != tc.want {
				t.Fatalf("Run(%v) exit = %d, want %d (stderr: %s)", tc.args, code, tc.want, errOut.String())
			}
		})
	}
}

// buildTestBundle creates a valid handoff bundle for testing verify.
func buildTestBundle(t *testing.T) *handoff.Bundle {
	t.Helper()
	b, err := handoff.Build(handoff.BuildInput{
		Repository: &store.Repository{
			ID: "r1", Forge: "github", Owner: "octo", Name: "example", FullName: "octo/example", WorkspaceID: "w1",
		},
		Snapshot: &store.Snapshot{
			ID: "s1", RepositoryID: "r1",
			Base: "1111111111111111111111111111111111111111",
			Head: "2222222222222222222222222222222222222222",
			Mode: snapshot.ModeBase, PatchDigest: "sha256:abcd", Complete: true,
		},
		Run: &store.Run{
			ID: "run1", SnapshotID: "s1", PolicyRevision: "local-review-v1",
			State: review.StateCompleted, Verdict: review.VerdictNeedsAttention,
		},
		Findings: []*store.Finding{
			{
				ID: "f1", RunID: "run1", Severity: review.SeverityError, Category: "correctness",
				Message: "test finding", Disposition: store.DispositionAccepted,
				Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
			},
		},
		Now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return b
}

func writeBundleFile(t *testing.T, b *handoff.Bundle) string {
	t.Helper()
	raw, err := handoff.Encode(b)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	path := filepath.Join(t.TempDir(), "handoff.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

func TestHandoffVerifyFreshWithExplicitHead(t *testing.T) {
	b := buildTestBundle(t)
	path := writeBundleFile(t, b)

	var out, errOut strings.Builder
	code := Run([]string{"handoff", "verify", path, "--head", "2222222222222222222222222222222222222222"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut.String())
	}
	if !strings.Contains(out.String(), "verified") {
		t.Errorf("expected 'verified' in output, got: %s", out.String())
	}
}

func TestHandoffVerifyFreshJSON(t *testing.T) {
	b := buildTestBundle(t)
	path := writeBundleFile(t, b)

	var out, errOut strings.Builder
	code := Run([]string{"handoff", "verify", path, "--head", "2222222222222222222222222222222222222222", "--format", "json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut.String())
	}
	var res handoff.VerifyResult
	if err := json.Unmarshal([]byte(out.String()), &res); err != nil {
		t.Fatalf("unmarshal result: %v (output: %s)", err, out.String())
	}
	if !res.OK || res.Status != "verified" {
		t.Errorf("expected verified, got %+v", res)
	}
}

func TestHandoffVerifyStaleHead(t *testing.T) {
	b := buildTestBundle(t)
	path := writeBundleFile(t, b)

	var out, errOut strings.Builder
	code := Run([]string{"handoff", "verify", path, "--head", "3333333333333333333333333333333333333333"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stdout: %s)", code, out.String())
	}
	if !strings.Contains(out.String(), "stale") {
		t.Errorf("expected 'stale' in output, got: %s", out.String())
	}
}

func TestHandoffVerifyNoCurrentHead(t *testing.T) {
	b := buildTestBundle(t)
	path := writeBundleFile(t, b)

	// No --head, --repo, --dsn and no config: must fail closed.
	var out, errOut strings.Builder
	code := Run([]string{"handoff", "verify", path, "--config", "/nonexistent/config.json"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stdout: %s, stderr: %s)", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "no_current_head") {
		t.Errorf("expected 'no_current_head' in output, got: %s", out.String())
	}
}

func TestHandoffVerifyTamperedBundle(t *testing.T) {
	b := buildTestBundle(t)
	raw, err := handoff.Encode(b)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	// Tamper with the head.
	tampered := strings.Replace(string(raw), b.Snapshot.Head, "9999999999999999999999999999999999999999", 1)
	path := filepath.Join(t.TempDir(), "tampered.json")
	if err := os.WriteFile(path, []byte(tampered), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	var out, errOut strings.Builder
	code := Run([]string{"handoff", "verify", path, "--head", "2222222222222222222222222222222222222222"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stdout: %s)", code, out.String())
	}
	if !strings.Contains(out.String(), "invalid") {
		t.Errorf("expected 'invalid' in output, got: %s", out.String())
	}
}

func TestHandoffVerifyMalformedBundle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	var out, errOut strings.Builder
	code := Run([]string{"handoff", "verify", path, "--head", "abc"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !strings.Contains(out.String(), "invalid") {
		t.Errorf("expected 'invalid' in output, got: %s", out.String())
	}
}

func TestHandoffVerifyEmptyBundle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.json")
	if err := os.WriteFile(path, []byte(""), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	var out, errOut strings.Builder
	code := Run([]string{"handoff", "verify", path, "--head", "abc"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
}

func TestParseRepoFromURL(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"git@github.com:octo/example.git", "octo/example"},
		{"https://github.com/octo/example.git", "octo/example"},
		{"https://github.com/octo/example", "octo/example"},
		{"ssh://git@github.com/octo/example.git", "octo/example"},
		{"octo/example", "octo/example"},
		{"", ""},
		{"https://github.com/octo/example/sub/path", "octo/example/sub/path"},
	}
	for _, tc := range cases {
		got := parseRepoFromURL(tc.input)
		if got != tc.want {
			t.Errorf("parseRepoFromURL(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}
