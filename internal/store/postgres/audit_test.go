package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestMigrateAuditEventsAndPreserveThemAcrossRepositoryDeletion(t *testing.T) {
	dsn := createTestDatabase(t)
	db := openRawDB(t, dsn)
	applyMigrationUps(t, db, 0, 17)
	if _, err := db.Exec(`INSERT INTO workspaces (id, name) VALUES ('w-pre', 'pre-existing')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO installations (id, account_login, repository_selection, access_state) VALUES (42, 'octo', 'selected', 'active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO repositories (id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state) VALUES ('r-pre', 'w-pre', 42, 'provider-pre', 'octo', 'one', 'octo/one', 'selected', 'active')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	applied, err := Migrate(context.Background(), dsn)
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if len(applied) != 19 || applied[0] != "0018_audit_events.sql" || applied[1] != "0019_workspace_retention.sql" || applied[2] != "0020_finding_suggestions.sql" || applied[3] != "0021_command_replies.sql" || applied[4] != "0022_run_unanchored.sql" || applied[5] != "0023_run_docstrings.sql" || applied[6] != "0024_run_prereview.sql" || applied[7] != "0025_run_finishing_touches.sql" || applied[8] != "0026_webhook_outbox.sql" || applied[9] != "0027_policy_overrides.sql" || applied[10] != "0028_queue_saved_views.sql" || applied[11] != "0029_delivery_claim_indexes.sql" || applied[12] != "0030_finding_support.sql" || applied[13] != "0031_fix_pr_intents.sql" || applied[14] != "0032_agent_tokens.sql" || applied[15] != "0033_review_looks.sql" || applied[16] != "0034_snapshot_skipped_files.sql" || applied[17] != "0035_providers_usage_budgets.sql" || applied[18] != "0036_finding_lifecycle_and_rules.sql" {
		t.Fatalf("applied=%v", applied)
	}
	db = openRawDB(t, dsn)
	var foreignKeys int
	if err := db.QueryRow(`SELECT COUNT(*) FROM information_schema.table_constraints WHERE table_schema='public' AND table_name='audit_events' AND constraint_type='FOREIGN KEY'`).Scan(&foreignKeys); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if foreignKeys != 0 {
		t.Fatalf("audit_events has %d foreign keys", foreignKeys)
	}

	s, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()
	base := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	for _, event := range []*store.AuditEvent{
		{ID: "ae_1", OccurredAt: base, WorkspaceID: "w-pre", PrincipalID: "p1", PrincipalName: "alice", Action: "auth.oidc.login", TargetType: "session", TargetID: "oidc", Outcome: store.AuditOutcomeSuccess},
		{ID: "ae_2", OccurredAt: base.Add(time.Minute), WorkspaceID: "w-pre", PrincipalID: "p1", PrincipalName: "alice", Action: "export.run", TargetType: "run", TargetID: "run1", Outcome: store.AuditOutcomeSuccess, Detail: map[string]string{"format": "json"}},
		{ID: "ae_3", OccurredAt: base.Add(2 * time.Minute), WorkspaceID: "w-other", Action: "repository.data.delete", TargetType: "repository", TargetID: "r-pre", Outcome: store.AuditOutcomeSuccess},
	} {
		if err := s.AppendAuditEvent(ctx, event); err != nil {
			t.Fatalf("AppendAuditEvent: %v", err)
		}
	}
	page, err := s.ListAuditEvents(ctx, store.AuditEventFilter{WorkspaceID: "w-pre", Limit: 1})
	if err != nil || len(page.Events) != 1 || page.Events[0].ID != "ae_2" || !page.Truncated {
		t.Fatalf("first page=%+v err=%v", page, err)
	}
	page, err = s.ListAuditEvents(ctx, store.AuditEventFilter{WorkspaceID: "w-pre", Before: page.NextBefore, Limit: 2})
	if err != nil || len(page.Events) != 1 || page.Events[0].ID != "ae_1" || page.Truncated {
		t.Fatalf("second page=%+v err=%v", page, err)
	}
	page, err = s.ListAuditEvents(ctx, store.AuditEventFilter{Action: "export.run", Outcome: store.AuditOutcomeSuccess, PrincipalID: "p1", From: auditTimePtr(base), To: auditTimePtr(base.Add(time.Hour))})
	if err != nil || len(page.Events) != 1 || page.Events[0].Detail["format"] != "json" {
		t.Fatalf("filtered page=%+v err=%v", page, err)
	}
	if _, err := s.ListAuditEvents(ctx, store.AuditEventFilter{Before: "missing"}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("unknown cursor error=%v", err)
	}
	if err := s.AppendAuditEvent(ctx, &store.AuditEvent{Action: "bad action", TargetType: "run", Outcome: "unknown"}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("invalid append error=%v", err)
	}

	if _, err := s.DeleteRepositoryData(ctx, "r-pre"); err != nil {
		t.Fatal(err)
	}
	page, err = s.ListAuditEvents(ctx, store.AuditEventFilter{TargetType: "repository", TargetID: "r-pre"})
	if err != nil || len(page.Events) != 1 || page.Events[0].ID != "ae_3" {
		t.Fatalf("event lost after deletion: %+v err=%v", page, err)
	}
	if _, err := s.PruneOldData(ctx, store.PruneOptions{DefaultRetentionDays: store.DefaultRetentionDays, Apply: true}); err != nil {
		t.Fatal(err)
	}
	page, err = s.ListAuditEvents(ctx, store.AuditEventFilter{Limit: 10})
	if err != nil || len(page.Events) != 3 {
		t.Fatalf("prune deleted audit events: %+v err=%v", page, err)
	}
}

func auditTimePtr(t time.Time) *time.Time { return &t }
