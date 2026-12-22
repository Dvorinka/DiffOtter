package mira

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func echoJSON(output string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(output))
	return fmt.Sprintf("sh -c 'printf %%s %s | base64 -d'", encoded)
}

func TestMiraAdapterID(t *testing.T) {
	a := New(Config{Command: "mira review"})
	if got := a.ID(); got != "mira:mira review" {
		t.Fatalf("ID = %q, want %q", got, "mira:mira review")
	}
}

func TestMiraAdapterDefaults(t *testing.T) {
	a := New(Config{})
	if a.command != DefaultCommand {
		t.Fatalf("command = %q, want %q", a.command, DefaultCommand)
	}
	if a.timeout != DefaultTimeout {
		t.Fatalf("timeout = %v, want %v", a.timeout, DefaultTimeout)
	}
}

func TestMiraAdapterSuccessfulReview(t *testing.T) {
	output := `{
		"schema_version": 1,
		"status": "completed",
		"findings": [
			{
				"severity": "error",
				"category": "merge-conflict",
				"message": "A merge conflict marker is present.",
				"file": "a.txt",
				"side": "new",
				"start_line": 2,
				"end_line": 2
			},
			{
				"severity": "warning",
				"category": "correctness",
				"message": "Handle the empty case.",
				"file": "b.go",
				"side": "new",
				"start_line": 5,
				"end_line": 5
			}
		],
		"coverage": {
			"files_seen": 2,
			"files_analyzed": 2,
			"skipped": []
		},
		"incomplete_reasons": []
	}`
	a := New(Config{Command: echoJSON(output)})
	ctx := context.Background()
	resp, err := a.Review(ctx, engine.Request{
		Snapshot: snapshot.Ref{
			Source:      "git",
			Mode:        "working_tree",
			Base:        "abc123",
			Head:        "def456",
			PatchDigest: "sha256:digest",
		},
		Patch: []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if len(resp.Findings) != 2 {
		t.Fatalf("findings = %d, want 2", len(resp.Findings))
	}
	if resp.Findings[0].Severity != "error" || resp.Findings[0].Category != "merge-conflict" {
		t.Fatalf("finding[0] = %+v", resp.Findings[0])
	}
	if resp.Findings[1].Severity != "warning" || resp.Findings[1].Category != "correctness" {
		t.Fatalf("finding[1] = %+v", resp.Findings[1])
	}
	if len(resp.IncompleteReasons) != 0 {
		t.Fatalf("incomplete_reasons = %v, want empty", resp.IncompleteReasons)
	}
}

func TestMiraAdapterEmptyFindings(t *testing.T) {
	output := `{
		"schema_version": 1,
		"status": "completed",
		"findings": [],
		"coverage": {
			"files_seen": 1,
			"files_analyzed": 1,
			"skipped": []
		},
		"incomplete_reasons": []
	}`
	a := New(Config{Command: echoJSON(output)})
	ctx := context.Background()
	resp, err := a.Review(ctx, engine.Request{
		Snapshot: snapshot.Ref{
			Source: "git",
			Mode:   "working_tree",
			Base:   "abc123",
			Head:   "def456",
		},
		Patch: []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if len(resp.Findings) != 0 {
		t.Fatalf("findings = %d, want 0", len(resp.Findings))
	}
}

func TestMiraAdapterIncompleteReasons(t *testing.T) {
	output := `{
		"schema_version": 1,
		"status": "incomplete",
		"findings": [],
		"coverage": {
			"files_seen": 1,
			"files_analyzed": 1,
			"skipped": []
		},
		"incomplete_reasons": ["provider coverage gap", "timeout"]
	}`
	a := New(Config{Command: echoJSON(output)})
	ctx := context.Background()
	resp, err := a.Review(ctx, engine.Request{
		Snapshot: snapshot.Ref{
			Source: "git",
			Mode:   "working_tree",
			Base:   "abc123",
			Head:   "def456",
		},
		Patch: []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if len(resp.IncompleteReasons) != 2 {
		t.Fatalf("incomplete_reasons = %v, want 2", resp.IncompleteReasons)
	}
	if resp.IncompleteReasons[0] != "provider coverage gap" || resp.IncompleteReasons[1] != "timeout" {
		t.Fatalf("incomplete_reasons = %v", resp.IncompleteReasons)
	}
}

func TestMiraAdapterCoverageSkips(t *testing.T) {
	output := `{
		"schema_version": 1,
		"status": "completed",
		"findings": [],
		"coverage": {
			"files_seen": 3,
			"files_analyzed": 2,
			"skipped": [
				{"path": "binary.png", "reason": "binary"},
				{"path": "large.dat", "reason": "too_large"}
			]
		},
		"incomplete_reasons": []
	}`
	a := New(Config{Command: echoJSON(output)})
	ctx := context.Background()
	resp, err := a.Review(ctx, engine.Request{
		Snapshot: snapshot.Ref{
			Source: "git",
			Mode:   "working_tree",
			Base:   "abc123",
			Head:   "def456",
		},
		Patch: []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if len(resp.IncompleteReasons) != 2 {
		t.Fatalf("incomplete_reasons = %v, want 2 coverage skip reasons", resp.IncompleteReasons)
	}
	if !strings.Contains(resp.IncompleteReasons[0], "provider_skipped: binary.png (binary)") {
		t.Fatalf("reason[0] = %q, want provider_skipped for binary.png", resp.IncompleteReasons[0])
	}
	if !strings.Contains(resp.IncompleteReasons[1], "provider_skipped: large.dat (too_large)") {
		t.Fatalf("reason[1] = %q, want provider_skipped for large.dat", resp.IncompleteReasons[1])
	}
}

func TestMiraAdapterEmptyPatch(t *testing.T) {
	a := New(Config{Command: "mira review"})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{
			Source: "git",
			Mode:   "working_tree",
			Base:   "abc123",
			Head:   "def456",
		},
		Patch: []byte{},
	})
	if err == nil || !errors.Is(err, ErrEmptyPatch) {
		t.Fatalf("err = %v, want ErrEmptyPatch", err)
	}
}

func TestMiraAdapterInvalidUTF8(t *testing.T) {
	a := New(Config{Command: "mira review"})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{
			Source: "git",
			Mode:   "working_tree",
			Base:   "abc123",
			Head:   "def456",
		},
		Patch: []byte("diff\xff\xfe\n"),
	})
	if err == nil || !strings.Contains(err.Error(), "not valid UTF-8") {
		t.Fatalf("err = %v, want UTF-8 error", err)
	}
}

func TestMiraAdapterCommandFailure(t *testing.T) {
	a := New(Config{Command: "sh -c 'echo boom >&2; exit 1'"})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{
			Source: "git",
			Mode:   "working_tree",
			Base:   "abc123",
			Head:   "def456",
		},
		Patch: []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err == nil {
		t.Fatal("expected error from failing command")
	}
	if !strings.Contains(err.Error(), "exit 1") && !strings.Contains(err.Error(), "command failed") {
		t.Fatalf("err = %v, want command failure message", err)
	}
}

func TestMiraAdapterInvalidJSON(t *testing.T) {
	a := New(Config{Command: "sh -c 'echo not json'"})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{
			Source: "git",
			Mode:   "working_tree",
			Base:   "abc123",
			Head:   "def456",
		},
		Patch: []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Fatalf("err = %v, want invalid JSON error", err)
	}
}

func TestMiraAdapterUnrecognizedSeverity(t *testing.T) {
	output := `{
		"schema_version": 1,
		"status": "completed",
		"findings": [
			{
				"severity": "critical",
				"category": "security",
				"message": "bad",
				"file": "a.txt",
				"side": "new",
				"start_line": 1
			}
		],
		"coverage": {"files_seen": 1, "files_analyzed": 1, "skipped": []},
		"incomplete_reasons": []
	}`
	a := New(Config{Command: echoJSON(output)})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{
			Source: "git",
			Mode:   "working_tree",
			Base:   "abc123",
			Head:   "def456",
		},
		Patch: []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err == nil || !strings.Contains(err.Error(), "unrecognized severity") {
		t.Fatalf("err = %v, want unrecognized severity error", err)
	}
}

func TestMiraAdapterMissingCategory(t *testing.T) {
	output := `{
		"schema_version": 1,
		"status": "completed",
		"findings": [
			{
				"severity": "error",
				"category": "",
				"message": "bad",
				"file": "a.txt",
				"side": "new",
				"start_line": 1
			}
		],
		"coverage": {"files_seen": 1, "files_analyzed": 1, "skipped": []},
		"incomplete_reasons": []
	}`
	a := New(Config{Command: echoJSON(output)})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{
			Source: "git",
			Mode:   "working_tree",
			Base:   "abc123",
			Head:   "def456",
		},
		Patch: []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err == nil || !strings.Contains(err.Error(), "missing category") {
		t.Fatalf("err = %v, want missing category error", err)
	}
}

func TestMiraAdapterUnrecognizedSide(t *testing.T) {
	output := `{
		"schema_version": 1,
		"status": "completed",
		"findings": [
			{
				"severity": "error",
				"category": "security",
				"message": "bad",
				"file": "a.txt",
				"side": "left",
				"start_line": 1
			}
		],
		"coverage": {"files_seen": 1, "files_analyzed": 1, "skipped": []},
		"incomplete_reasons": []
	}`
	a := New(Config{Command: echoJSON(output)})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{
			Source: "git",
			Mode:   "working_tree",
			Base:   "abc123",
			Head:   "def456",
		},
		Patch: []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err == nil || !strings.Contains(err.Error(), "unrecognized side") {
		t.Fatalf("err = %v, want unrecognized side error", err)
	}
}

func TestMiraAdapterInvalidStartLine(t *testing.T) {
	output := `{
		"schema_version": 1,
		"status": "completed",
		"findings": [
			{
				"severity": "error",
				"category": "security",
				"message": "bad",
				"file": "a.txt",
				"side": "new",
				"start_line": 0
			}
		],
		"coverage": {"files_seen": 1, "files_analyzed": 1, "skipped": []},
		"incomplete_reasons": []
	}`
	a := New(Config{Command: echoJSON(output)})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{
			Source: "git",
			Mode:   "working_tree",
			Base:   "abc123",
			Head:   "def456",
		},
		Patch: []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err == nil || !strings.Contains(err.Error(), "start_line must be >= 1") {
		t.Fatalf("err = %v, want invalid start_line error", err)
	}
}

func TestMiraAdapterUnsupportedSchemaVersion(t *testing.T) {
	output := `{
		"schema_version": 2,
		"status": "completed",
		"findings": [],
		"coverage": {"files_seen": 1, "files_analyzed": 1, "skipped": []},
		"incomplete_reasons": []
	}`
	a := New(Config{Command: echoJSON(output)})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{
			Source: "git",
			Mode:   "working_tree",
			Base:   "abc123",
			Head:   "def456",
		},
		Patch: []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err == nil || !strings.Contains(err.Error(), "unsupported schema version") {
		t.Fatalf("err = %v, want unsupported schema version error", err)
	}
}

func TestMiraAdapterCommandTimeout(t *testing.T) {
	a := New(Config{Command: "sh -c 'sleep 2; echo done'", Timeout: 50 * time.Millisecond})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{
			Source: "git",
			Mode:   "working_tree",
			Base:   "abc123",
			Head:   "def456",
		},
		Patch: []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !strings.Contains(err.Error(), "context") && !strings.Contains(err.Error(), "deadline") && !strings.Contains(err.Error(), "signal") && !strings.Contains(err.Error(), "killed") {
		t.Fatalf("err = %v, want context deadline error", err)
	}
}

func TestMiraAdapterStripsForgeCredentials(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "ghp_secret_should_not_leak")
	t.Setenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY", "private-key-material")
	t.Setenv("GH_TOKEN", "gho_secret_should_not_leak")
	a := New(Config{Command: "sh", Args: []string{"-c", `if [ -n "$GITHUB_TOKEN$DIFFOTTER_GITHUB_APP_PRIVATE_KEY$GH_TOKEN" ]; then echo leaked >&2; exit 9; fi; printf '{"schema_version":1,"status":"completed","findings":[],"coverage":{"files_seen":1,"files_analyzed":1,"skipped":[]}}'`}})
	resp, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{Source: "git", Mode: "working_tree", Base: "a", Head: "b"},
		Patch:    []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if len(resp.Findings) != 0 {
		t.Fatalf("findings = %d, want 0", len(resp.Findings))
	}
}

func TestTranslateSeverity(t *testing.T) {
	cases := []struct {
		in   string
		want review.Severity
		ok   bool
	}{
		{"error", review.SeverityError, true},
		{"warning", review.SeverityWarning, true},
		{"info", review.SeverityInfo, true},
		{"critical", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := translateSeverity(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("translateSeverity(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestTranslateSide(t *testing.T) {
	cases := []struct {
		in   string
		want review.Side
		ok   bool
	}{
		{"new", review.SideNew, true},
		{"old", review.SideOld, true},
		{"left", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := translateSide(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("translateSide(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
