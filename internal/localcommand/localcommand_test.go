package localcommand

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

func TestLocalCommandAdapterID(t *testing.T) {
	a := New(Config{Command: "custom-review --json"})
	if got := a.ID(); got != "local-command:custom-review --json" {
		t.Fatalf("ID = %q, want %q", got, "local-command:custom-review --json")
	}
	if got := New(Config{}).ID(); got != "local-command" {
		t.Fatalf("empty ID = %q, want %q", got, "local-command")
	}
}

func TestLocalCommandAdapterDefaults(t *testing.T) {
	a := New(Config{})
	if a.command != "" {
		t.Fatalf("command = %q, want empty default", a.command)
	}
	if a.timeout != DefaultTimeout {
		t.Fatalf("timeout = %v, want %v", a.timeout, DefaultTimeout)
	}
}

func TestLocalCommandAdapterSuccessfulReview(t *testing.T) {
	output := `{
		"schemaVersion": 1,
		"status": "completed",
		"findings": [
			{
				"severity": "error",
				"category": "merge-conflict",
				"message": "A merge conflict marker is present.",
				"file": "a.txt",
				"side": "new",
				"startLine": 2,
				"endLine": 2
			},
			{
				"severity": "warning",
				"category": "correctness",
				"message": "Handle the empty case.",
				"file": "b.go",
				"side": "new",
				"startLine": 5,
				"endLine": 5
			}
		],
		"coverage": {
			"filesSeen": 2,
			"filesAnalyzed": 2,
			"skipped": []
		},
		"incompleteReasons": []
	}`
	a := New(Config{Command: echoJSON(output)})
	resp, err := a.Review(context.Background(), engine.Request{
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
		t.Fatalf("incomplete reasons = %v, want empty", resp.IncompleteReasons)
	}
}

func TestLocalCommandAdapterEmptyFindings(t *testing.T) {
	output := `{
		"schemaVersion": 1,
		"status": "completed",
		"findings": [],
		"coverage": {
			"filesSeen": 1,
			"filesAnalyzed": 1,
			"skipped": []
		},
		"incompleteReasons": []
	}`
	a := New(Config{Command: echoJSON(output)})
	resp, err := a.Review(context.Background(), engine.Request{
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

func TestLocalCommandAdapterIncompleteReasons(t *testing.T) {
	output := `{
		"schemaVersion": 1,
		"status": "incomplete",
		"findings": [],
		"coverage": {
			"filesSeen": 1,
			"filesAnalyzed": 1,
			"skipped": []
		},
		"incompleteReasons": ["provider coverage gap", "timeout"]
	}`
	a := New(Config{Command: echoJSON(output)})
	resp, err := a.Review(context.Background(), engine.Request{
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
		t.Fatalf("incomplete reasons = %v, want 2", resp.IncompleteReasons)
	}
	if resp.IncompleteReasons[0] != "provider coverage gap" || resp.IncompleteReasons[1] != "timeout" {
		t.Fatalf("incomplete reasons = %v", resp.IncompleteReasons)
	}
}

func TestLocalCommandAdapterStatusFailClosed(t *testing.T) {
	t.Run("failed without reasons", func(t *testing.T) {
		output := `{
			"schemaVersion": 1,
			"status": "failed",
			"findings": [],
			"coverage": {"filesSeen": 1, "filesAnalyzed": 0, "skipped": []},
			"incompleteReasons": []
		}`
		a := New(Config{Command: echoJSON(output)})
		_, err := a.Review(context.Background(), engine.Request{
			Snapshot: snapshot.Ref{Source: "git", Mode: "working_tree", Base: "a", Head: "b"},
			Patch:    []byte("diff --git a/a.txt b/a.txt\n"),
		})
		if err == nil || !strings.Contains(err.Error(), "reported status failed") {
			t.Fatalf("err = %v, want reported status failed error", err)
		}
	})

	t.Run("failed with reasons", func(t *testing.T) {
		output := `{
			"schemaVersion": 1,
			"status": "failed",
			"findings": [],
			"coverage": {"filesSeen": 1, "filesAnalyzed": 0, "skipped": []},
			"incompleteReasons": ["parser crashed", "  ", "bad input"]
		}`
		a := New(Config{Command: echoJSON(output)})
		_, err := a.Review(context.Background(), engine.Request{
			Snapshot: snapshot.Ref{Source: "git", Mode: "working_tree", Base: "a", Head: "b"},
			Patch:    []byte("diff --git a/a.txt b/a.txt\n"),
		})
		if err == nil || !strings.Contains(err.Error(), "reported status failed") ||
			!strings.Contains(err.Error(), "parser crashed; bad input") {
			t.Fatalf("err = %v, want reported status failed with reasons", err)
		}
	})

	t.Run("incomplete without reasons or skipped", func(t *testing.T) {
		output := `{
			"schemaVersion": 1,
			"status": "incomplete",
			"findings": [],
			"coverage": {"filesSeen": 1, "filesAnalyzed": 1, "skipped": []},
			"incompleteReasons": []
		}`
		a := New(Config{Command: echoJSON(output)})
		resp, err := a.Review(context.Background(), engine.Request{
			Snapshot: snapshot.Ref{Source: "git", Mode: "working_tree", Base: "a", Head: "b"},
			Patch:    []byte("diff --git a/a.txt b/a.txt\n"),
		})
		if err != nil {
			t.Fatalf("Review: %v", err)
		}
		if len(resp.IncompleteReasons) != 1 || resp.IncompleteReasons[0] != "local-command reported status incomplete" {
			t.Fatalf("incomplete reasons = %v, want default incomplete reason", resp.IncompleteReasons)
		}
	})
}

func TestLocalCommandAdapterCoverageSkips(t *testing.T) {
	output := `{
		"schemaVersion": 1,
		"status": "completed",
		"findings": [],
		"coverage": {
			"filesSeen": 3,
			"filesAnalyzed": 2,
			"skipped": [
				{"path": "binary.png", "reason": "binary"},
				{"path": "large.dat", "reason": "too_large"}
			]
		},
		"incompleteReasons": []
	}`
	a := New(Config{Command: echoJSON(output)})
	resp, err := a.Review(context.Background(), engine.Request{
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
		t.Fatalf("incomplete reasons = %v, want 2 coverage skip reasons", resp.IncompleteReasons)
	}
	if !strings.Contains(resp.IncompleteReasons[0], "provider_skipped: binary.png (binary)") {
		t.Fatalf("reason[0] = %q, want provider_skipped for binary.png", resp.IncompleteReasons[0])
	}
	if !strings.Contains(resp.IncompleteReasons[1], "provider_skipped: large.dat (too_large)") {
		t.Fatalf("reason[1] = %q, want provider_skipped for large.dat", resp.IncompleteReasons[1])
	}
}

func TestLocalCommandAdapterEmptyPatch(t *testing.T) {
	a := New(Config{Command: "custom-review"})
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

func TestLocalCommandAdapterEmptyCommand(t *testing.T) {
	a := New(Config{})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{Source: "git", Mode: "working_tree", Base: "a", Head: "b"},
		Patch:    []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err == nil || !strings.Contains(err.Error(), "command is empty") {
		t.Fatalf("err = %v, want command is empty error", err)
	}
}

func TestLocalCommandAdapterInvalidUTF8(t *testing.T) {
	a := New(Config{Command: "custom-review"})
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

func TestLocalCommandAdapterCommandFailure(t *testing.T) {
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
	if !strings.Contains(err.Error(), "exit 1") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want command failure message with stderr", err)
	}
}

func TestLocalCommandAdapterInvalidJSON(t *testing.T) {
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

func TestLocalCommandAdapterUnrecognizedStatus(t *testing.T) {
	output := `{
		"schemaVersion": 1,
		"status": "finished",
		"findings": [],
		"coverage": {"filesSeen": 1, "filesAnalyzed": 1, "skipped": []},
		"incompleteReasons": []
	}`
	a := New(Config{Command: echoJSON(output)})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{Source: "git", Mode: "working_tree", Base: "a", Head: "b"},
		Patch:    []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err == nil || !strings.Contains(err.Error(), "unrecognized status") {
		t.Fatalf("err = %v, want unrecognized status error", err)
	}
}

func TestLocalCommandAdapterUnrecognizedSeverity(t *testing.T) {
	output := `{
		"schemaVersion": 1,
		"status": "completed",
		"findings": [
			{
				"severity": "critical",
				"category": "security",
				"message": "bad",
				"file": "a.txt",
				"side": "new",
				"startLine": 1
			}
		],
		"coverage": {"filesSeen": 1, "filesAnalyzed": 1, "skipped": []},
		"incompleteReasons": []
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

func TestLocalCommandAdapterMissingCategory(t *testing.T) {
	output := `{
		"schemaVersion": 1,
		"status": "completed",
		"findings": [
			{
				"severity": "error",
				"category": "",
				"message": "bad",
				"file": "a.txt",
				"side": "new",
				"startLine": 1
			}
		],
		"coverage": {"filesSeen": 1, "filesAnalyzed": 1, "skipped": []},
		"incompleteReasons": []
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

func TestLocalCommandAdapterMissingMessage(t *testing.T) {
	output := `{
		"schemaVersion": 1,
		"status": "completed",
		"findings": [
			{
				"severity": "error",
				"category": "security",
				"message": "",
				"file": "a.txt",
				"side": "new",
				"startLine": 1
			}
		],
		"coverage": {"filesSeen": 1, "filesAnalyzed": 1, "skipped": []},
		"incompleteReasons": []
	}`
	a := New(Config{Command: echoJSON(output)})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{Source: "git", Mode: "working_tree", Base: "a", Head: "b"},
		Patch:    []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err == nil || !strings.Contains(err.Error(), "missing message") {
		t.Fatalf("err = %v, want missing message error", err)
	}
}

func TestLocalCommandAdapterUnrecognizedSide(t *testing.T) {
	output := `{
		"schemaVersion": 1,
		"status": "completed",
		"findings": [
			{
				"severity": "error",
				"category": "security",
				"message": "bad",
				"file": "a.txt",
				"side": "left",
				"startLine": 1
			}
		],
		"coverage": {"filesSeen": 1, "filesAnalyzed": 1, "skipped": []},
		"incompleteReasons": []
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

func TestLocalCommandAdapterInvalidStartLine(t *testing.T) {
	output := `{
		"schemaVersion": 1,
		"status": "completed",
		"findings": [
			{
				"severity": "error",
				"category": "security",
				"message": "bad",
				"file": "a.txt",
				"side": "new",
				"startLine": 0
			}
		],
		"coverage": {"filesSeen": 1, "filesAnalyzed": 1, "skipped": []},
		"incompleteReasons": []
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
	if err == nil || !strings.Contains(err.Error(), "startLine must be >= 1") {
		t.Fatalf("err = %v, want invalid startLine error", err)
	}
}

func TestLocalCommandAdapterUnsupportedSchemaVersion(t *testing.T) {
	output := `{
		"schemaVersion": 2,
		"status": "completed",
		"findings": [],
		"coverage": {"filesSeen": 1, "filesAnalyzed": 1, "skipped": []},
		"incompleteReasons": []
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

func TestLocalCommandAdapterCommandTimeout(t *testing.T) {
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
	if !strings.Contains(err.Error(), "timed out") && !strings.Contains(err.Error(), "context") && !strings.Contains(err.Error(), "deadline") && !strings.Contains(err.Error(), "signal") && !strings.Contains(err.Error(), "killed") {
		t.Fatalf("err = %v, want timeout or context deadline error", err)
	}
}

func TestFilteredChildEnvStripsSecretsAndPreservesPath(t *testing.T) {
	in := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/tmp/home",
		"DIFFOTTER_DSN=postgres://secret",
		"DIFFOTTER_OIDC_CLIENT_SECRET=oidc-secret",
		"DIFFOTTER_PARCELOT_TOKEN=parcelot-secret",
		"DIFFOTTER_OUTBOX_DESTINATIONS=[]",
		"DIFFOTTER_AZUREDEVOPS_TOKEN=azdo-secret",
		"DIFFOTTER_GITHUB_APP_PRIVATE_KEY=pem",
		"DIFFOTTER_API_TOKEN=api-secret",
		"DIFFOTTER_SCIM_TOKEN=scim-secret",
		"GH_TOKEN=gho-secret",
		"GITHUB_TOKEN=ghp-secret",
		"GITLAB_TOKEN=gl-secret",
		"BITBUCKET_TOKEN=bb-secret",
		"FORGEJO_TOKEN=fj-secret",
		"AZURE_DEVOPS_TOKEN=ado-secret",
		"AZDO_PERSONAL_ACCESS_TOKEN=azdo-pat",
		"PARCELOT_TOKEN=pt-secret",
		"DATABASE_URL=postgres://db",
		"PGPASSWORD=pw",
	}
	got := filteredChildEnv(in)
	joined := strings.Join(got, "\n")
	if !strings.Contains(joined, "PATH=/usr/bin:/bin") || !strings.Contains(joined, "HOME=/tmp/home") {
		t.Fatalf("filteredChildEnv dropped required non-secret env vars: %v", got)
	}
	if len(got) != 2 {
		t.Fatalf("filteredChildEnv = %v, want only PATH and HOME", got)
	}
}

func TestLocalCommandAdapterStripsForgeCredentials(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "ghp_secret_should_not_leak")
	t.Setenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY", "private-key-material")
	t.Setenv("DIFFOTTER_DSN", "postgres://user:pass@localhost/db")
	t.Setenv("DIFFOTTER_OIDC_CLIENT_SECRET", "oidc-secret")
	t.Setenv("DIFFOTTER_PARCELOT_TOKEN", "parcelot-secret")
	t.Setenv("DIFFOTTER_OUTBOX_DESTINATIONS", `[{"id":"x"}]`)
	t.Setenv("DIFFOTTER_AZUREDEVOPS_TOKEN", "azdo-secret")
	t.Setenv("GH_TOKEN", "gho_secret_should_not_leak")
	t.Setenv("GITLAB_TOKEN", "glpat_secret_should_not_leak")
	t.Setenv("DIFFOTTER_GITLAB_TOKEN", "gl-secret")
	t.Setenv("BITBUCKET_TOKEN", "bb-secret")
	t.Setenv("FORGEJO_TOKEN", "fj-secret")
	t.Setenv("AZURE_DEVOPS_TOKEN", "ado-secret")
	t.Setenv("AZDO_PERSONAL_ACCESS_TOKEN", "azdo-pat")
	t.Setenv("PARCELOT_TOKEN", "pt-secret")
	t.Setenv("DATABASE_URL", "postgres://secret")
	t.Setenv("PGPASSWORD", "pg-secret")
	t.Setenv("DIFFOTTER_API_TOKEN", "api-secret")
	a := New(Config{Command: "sh", Args: []string{"-c", `if [ -n "$GITHUB_TOKEN$DIFFOTTER_GITHUB_APP_PRIVATE_KEY$DIFFOTTER_DSN$DIFFOTTER_OIDC_CLIENT_SECRET$DIFFOTTER_PARCELOT_TOKEN$DIFFOTTER_OUTBOX_DESTINATIONS$DIFFOTTER_AZUREDEVOPS_TOKEN$GH_TOKEN$GITLAB_TOKEN$DIFFOTTER_GITLAB_TOKEN$BITBUCKET_TOKEN$FORGEJO_TOKEN$AZURE_DEVOPS_TOKEN$AZDO_PERSONAL_ACCESS_TOKEN$PARCELOT_TOKEN$DATABASE_URL$PGPASSWORD$DIFFOTTER_API_TOKEN" ]; then echo leaked >&2; exit 9; fi; printf '{"schemaVersion":1,"status":"completed","findings":[],"coverage":{"filesSeen":1,"filesAnalyzed":1,"skipped":[]}}'`}})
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

func TestLocalCommandAdapterOutputBound(t *testing.T) {
	a := New(Config{Command: "sh", Args: []string{"-c", "head -c 3000000 /dev/zero | tr '\\0' ' '"}})
	_, err := a.Review(context.Background(), engine.Request{
		Snapshot: snapshot.Ref{Source: "git", Mode: "working_tree", Base: "a", Head: "b"},
		Patch:    []byte("diff --git a/a.txt b/a.txt\n"),
	})
	if err == nil || !strings.Contains(err.Error(), "output exceeds") {
		t.Fatalf("err = %v, want output bound error", err)
	}
}

func TestBoundedBuffer(t *testing.T) {
	b := newBoundedBuffer(5)
	n, err := b.Write([]byte("abc"))
	if err != nil || n != 3 {
		t.Fatalf("first Write = (%d, %v), want (3, nil)", n, err)
	}
	n, err = b.Write([]byte("defgh"))
	if err != nil || n != 5 {
		t.Fatalf("second Write = (%d, %v), want (5, nil)", n, err)
	}
	if got := string(b.Bytes()); got != "abcde" {
		t.Fatalf("Bytes = %q, want %q", got, "abcde")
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
