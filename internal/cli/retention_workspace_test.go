package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func TestRetentionSetShowAndPrunePrecedenceCLI(t *testing.T) {
	dsn := createTestDatabase(t)
	pgStore, err := postgres.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pgStore.Close() }()
	ws := &store.Workspace{Name: "cli-ws"}
	if err := pgStore.CreateWorkspace(t.Context(), ws); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()

	// Missing flags are input errors.
	for _, args := range [][]string{
		{"retention", "set", "--dsn", dsn},
		{"retention", "set", "--dsn", dsn, "--workspace", "cli-ws"},
		{"retention", "set", "--dsn", dsn, "--workspace", "cli-ws", "--days", "0"},
		{"retention", "set", "--dsn", dsn, "--workspace", "cli-ws", "--days", "3651"},
		{"retention", "set", "--dsn", dsn, "--workspace", "cli-ws", "--days", "abc"},
		{"retention", "show", "--dsn", dsn},
		{"retention", "set", "--dsn", dsn, "--workspace", "missing", "--days", "7"},
		{"retention", "show", "--dsn", dsn, "--workspace", "missing"},
	} {
		code, _, errOut := runCLI(t, dir, args...)
		if code != 2 || errOut == "" {
			t.Fatalf("args %v: code=%d stderr=%q, want exit 2 with message", args, code, errOut)
		}
	}

	// Show inherits the global default before any setting.
	code, out, errOut := runCLI(t, dir, "retention", "show", "--dsn", dsn, "--workspace", "cli-ws")
	if code != 0 || errOut != "" || !strings.Contains(out, "retention inherit (global default 30 days)") {
		t.Fatalf("show inherit: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	// Set a workspace window and read it back in both formats.
	code, out, errOut = runCLI(t, dir, "retention", "set", "--dsn", dsn, "--workspace", "cli-ws", "--days", "7")
	if code != 0 || errOut != "" || !strings.Contains(out, "retention 7 days (source workspace)") {
		t.Fatalf("set: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, dir, "retention", "show", "--dsn", dsn, "--workspace", "cli-ws", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("show json: code=%d stderr=%q", code, errOut)
	}
	var view workspaceRetentionView
	if err := json.Unmarshal([]byte(out), &view); err != nil {
		t.Fatal(err)
	}
	if view.RetentionDays == nil || *view.RetentionDays != 7 || view.EffectiveDays != 7 || view.Source != "workspace" || view.WorkspaceName != "cli-ws" {
		t.Fatalf("show json view = %+v", view)
	}

	// Prune without --older-than runs in per-workspace mode; an explicit
	// --older-than overrides the workspace setting.
	code, out, errOut = runCLI(t, dir, "retention", "prune", "--dsn", dsn)
	if code != 0 || errOut != "" || !strings.Contains(out, "mode per-workspace") {
		t.Fatalf("prune default: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, dir, "retention", "prune", "--dsn", dsn, "--older-than", "5d")
	if code != 0 || errOut != "" || !strings.Contains(out, "mode explicit") {
		t.Fatalf("prune explicit: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	// Sub-day explicit windows remain valid.
	code, out, errOut = runCLI(t, dir, "retention", "prune", "--dsn", dsn, "--older-than", "36h")
	if code != 0 || errOut != "" || !strings.Contains(out, "mode explicit") {
		t.Fatalf("prune sub-day: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	code, _, errOut = runCLI(t, dir, "retention", "prune", "--dsn", dsn, "--older-than", "nope")
	if code != 2 || !strings.Contains(errOut, "invalid duration") {
		t.Fatalf("prune invalid duration: code=%d stderr=%q", code, errOut)
	}

	// Clearing restores the inherited default.
	code, out, errOut = runCLI(t, dir, "retention", "set", "--dsn", dsn, "--workspace", "cli-ws", "--days", "off")
	if code != 0 || errOut != "" || !strings.Contains(out, "retention inherit") {
		t.Fatalf("clear: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	got, err := pgStore.GetWorkspace(t.Context(), ws.ID)
	if err != nil || got.RetentionDays != nil {
		t.Fatalf("workspace after clear = %+v err=%v", got, err)
	}
}
