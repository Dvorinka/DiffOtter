package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func TestAuditCommandRejectsInvalidInput(t *testing.T) {
	for _, args := range [][]string{
		{"audit"},
		{"audit", "unknown"},
		{"audit", "list", "--limit", "0"},
		{"audit", "list", "--limit", "101"},
		{"audit", "list", "--from", "bad"},
		{"audit", "list", "--outcome", "bad"},
		{"audit", "export", "--format", "csv"},
		{"audit", "export", "--limit", "5001"},
	} {
		var stdout, stderr bytes.Buffer
		if code := Run(args, &stdout, &stderr); code != 2 {
			t.Fatalf("Run(%v) code=%d stdout=%s stderr=%s", args, code, stdout.String(), stderr.String())
		}
	}
}

func TestAuditCommandListAndExportPostgres(t *testing.T) {
	dsn := createTestDatabase(t)
	pgStore, err := postgres.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pgStore.Close() }()
	base := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	for _, event := range []*store.AuditEvent{
		{ID: "ae_1", OccurredAt: base, WorkspaceID: "ws1", Action: "auth.oidc.login", TargetType: "session", TargetID: "oidc", Outcome: store.AuditOutcomeSuccess},
		{ID: "ae_2", OccurredAt: base.Add(time.Minute), WorkspaceID: "ws1", Action: "export.run", TargetType: "run", TargetID: "run1", Outcome: store.AuditOutcomeSuccess},
		{ID: "ae_3", OccurredAt: base.Add(2 * time.Minute), WorkspaceID: "ws2", Action: "export.run", TargetType: "run", TargetID: "run2", Outcome: store.AuditOutcomeFailure},
	} {
		if err := pgStore.AppendAuditEvent(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"audit", "list", "--dsn", dsn, "--workspace", "ws1", "--action", "export.run", "--format", "json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("list code=%d stderr=%s", code, stderr.String())
	}
	var page api.AuditEventPage
	if err := json.Unmarshal(stdout.Bytes(), &page); err != nil {
		t.Fatalf("list JSON: %v\n%s", err, stdout.String())
	}
	if page.Count != 1 || page.Events[0].ID != "ae_2" {
		t.Fatalf("list page=%+v", page)
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"audit", "export", "--dsn", dsn, "--limit", "2", "--format", "json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("export code=%d stderr=%s", code, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Count != 2 || !page.Truncated || page.NextBefore == "" {
		t.Fatalf("export page=%+v", page)
	}
	events, err := pgStore.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "export.audit"})
	if err != nil || len(events.Events) != 1 || events.Events[0].Outcome != store.AuditOutcomeSuccess {
		t.Fatalf("export event=%+v err=%v", events, err)
	}
}

func TestAuditCommandHelpAndCompletions(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"audit", "--help"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "audit export") {
		t.Fatalf("help code=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		stdout.Reset()
		stderr.Reset()
		if code := Run([]string{"completion", shell}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "audit") {
			t.Fatalf("%s completion code=%d missing audit", shell, code)
		}
	}
}
