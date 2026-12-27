package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestWorkspaceRetentionSetGetBoundsAndUpgradePreservation(t *testing.T) {
	dsn := createTestDatabase(t)
	ctx := context.Background()
	if _, err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	ws := &store.Workspace{Name: "retention-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetWorkspace(ctx, ws.ID)
	if err != nil || got.RetentionDays != nil {
		t.Fatalf("initial workspace = %+v err=%v", got, err)
	}

	days := 14
	updated, err := s.SetWorkspaceRetention(ctx, ws.ID, &days)
	if err != nil || updated.RetentionDays == nil || *updated.RetentionDays != 14 {
		t.Fatalf("set retention = %+v err=%v", updated, err)
	}
	got, err = s.GetWorkspace(ctx, ws.ID)
	if err != nil || got.RetentionDays == nil || *got.RetentionDays != 14 {
		t.Fatalf("get after set = %+v err=%v", got, err)
	}
	found, err := s.FindWorkspace(ctx, "retention-ws")
	if err != nil || found.RetentionDays == nil || *found.RetentionDays != 14 {
		t.Fatalf("find by name = %+v err=%v", found, err)
	}
	list, err := s.ListWorkspaces(ctx)
	if err != nil || len(list) != 1 || list[0].RetentionDays == nil || *list[0].RetentionDays != 14 {
		t.Fatalf("list = %+v err=%v", list, err)
	}

	for _, bad := range []int{0, -1, store.MaxRetentionDays + 1} {
		if _, err := s.SetWorkspaceRetention(ctx, ws.ID, &bad); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatalf("days=%d error = %v, want ErrInvalidInput", bad, err)
		}
	}
	if _, err := s.SetWorkspaceRetention(ctx, "w_missing", &days); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing workspace error = %v, want ErrNotFound", err)
	}

	updated, err = s.SetWorkspaceRetention(ctx, ws.ID, nil)
	if err != nil || updated.RetentionDays != nil {
		t.Fatalf("clear retention = %+v err=%v", updated, err)
	}

	// Upgrade preservation: a pre-0019 schema keeps its rows and gains a NULL
	// retention_days column that can then be set.
	upDSN := createTestDatabase(t)
	db := openRawDB(t, upDSN)
	applyMigrationUps(t, db, 0, 18)
	if _, err := db.Exec(`INSERT INTO workspaces (id, name) VALUES ('w-pre', 'pre-retention')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	applied, err := Migrate(ctx, upDSN)
	if err != nil {
		t.Fatalf("Migrate upgrade: %v", err)
	}
	if len(applied) != 16 || applied[0] != "0019_workspace_retention.sql" || applied[1] != "0020_finding_suggestions.sql" || applied[2] != "0021_command_replies.sql" || applied[3] != "0022_run_unanchored.sql" || applied[4] != "0023_run_docstrings.sql" || applied[5] != "0024_run_prereview.sql" || applied[6] != "0025_run_finishing_touches.sql" || applied[7] != "0026_webhook_outbox.sql" || applied[8] != "0027_policy_overrides.sql" || applied[9] != "0028_queue_saved_views.sql" || applied[10] != "0029_delivery_claim_indexes.sql" || applied[11] != "0030_finding_support.sql" || applied[12] != "0031_fix_pr_intents.sql" || applied[13] != "0032_agent_tokens.sql" || applied[14] != "0033_review_looks.sql" || applied[15] != "0034_snapshot_skipped_files.sql" {
		t.Fatalf("upgrade applied = %v, want [0019_workspace_retention.sql 0020_finding_suggestions.sql 0021_command_replies.sql 0022_run_unanchored.sql 0023_run_docstrings.sql 0024_run_prereview.sql 0025_run_finishing_touches.sql 0026_webhook_outbox.sql 0027_policy_overrides.sql 0028_queue_saved_views.sql 0029_delivery_claim_indexes.sql 0030_finding_support.sql 0031_fix_pr_intents.sql 0032_agent_tokens.sql 0033_review_looks.sql 0034_snapshot_skipped_files.sql]", applied)
	}
	upStore, err := Open(upDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upStore.Close() }()
	pre, err := upStore.GetWorkspace(ctx, "w-pre")
	if err != nil || pre.Name != "pre-retention" || pre.RetentionDays != nil {
		t.Fatalf("pre-upgrade workspace = %+v err=%v", pre, err)
	}
	upgraded, err := upStore.SetWorkspaceRetention(ctx, "w-pre", &days)
	if err != nil || upgraded.RetentionDays == nil || *upgraded.RetentionDays != 14 {
		t.Fatalf("set after upgrade = %+v err=%v", upgraded, err)
	}
}

// seedPruneFixture creates two workspaces (one with retention_days=1, one
// inheriting the default), one repository and one superseded patched snapshot
// per workspace, all created ten days ago, plus one terminal delivery created
// ten days ago.
func seedPruneFixture(t *testing.T, dsn string) {
	t.Helper()
	db := openRawDB(t, dsn)
	defer func() { _ = db.Close() }()
	now := time.Now().UTC()
	old := now.Add(-10 * 24 * time.Hour)
	if _, err := db.Exec(`INSERT INTO workspaces (id, name, created_at, retention_days) VALUES
		('w-short', 'short', $1, 1), ('w-default', 'default', $1, NULL)`, now); err != nil {
		t.Fatal(err)
	}
	for _, ws := range []string{"w-short", "w-default"} {
		repoID := "r-" + ws
		if _, err := db.Exec(`INSERT INTO repositories (id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state)
			VALUES ($1, $2, 1, $1, 'octo', $1, 'octo/' || $1, 'selected', 'active')`, repoID, ws); err != nil {
			t.Fatal(err)
		}
		snapID := "s-" + ws
		if _, err := db.Exec(`INSERT INTO snapshots (id, repository_id, mode, base, head, patch_digest, patch, complete, created_at)
			VALUES ($1, $2, 'base', repeat('1', 40), repeat('2', 40), 'sha256:test', $3, true, $4)`,
			snapID, repoID, []byte("diff --git a/a.go b/a.go"), old); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO runs (id, snapshot_id, policy_revision, state, verdict, created_at)
			VALUES ($1, $2, 'local-review-v1', 'superseded', 'unknown', $3)`, "run-"+ws, snapID, old); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO deliveries (id, event, delivery_id, body, work_state, created_at)
		VALUES ('d-old', 'pull_request', 'dlv-old', $1, 'done', $2)`, []byte("{}"), old); err != nil {
		t.Fatal(err)
	}
}

func patchBytesOf(t *testing.T, s *Store, ctx context.Context, snapID store.ID) []byte {
	t.Helper()
	snap, err := s.GetSnapshot(ctx, snapID)
	if err != nil {
		t.Fatal(err)
	}
	return snap.Patch
}

func TestPruneOldDataPerWorkspaceRetentionAndExplicitOverride(t *testing.T) {
	dsn := createTestDatabase(t)
	ctx := context.Background()
	if _, err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	seedPruneFixture(t, dsn)

	// Per-workspace dry-run with the 30-day global default: only the workspace
	// with retention_days=1 matches its ten-day-old snapshot; the inheriting
	// workspace and the instance-scoped delivery stay below the default cutoff.
	report, err := s.PruneOldData(ctx, store.PruneOptions{DefaultRetentionDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	if !report.DryRun || report.RetentionMode != "per-workspace" || report.DefaultRetentionDays != 30 {
		t.Fatalf("dry-run report = %+v", report)
	}
	if report.PatchesCleared != 1 || report.DeliveriesCount != 0 {
		t.Fatalf("dry-run counts = patches %d deliveries %d, want 1 and 0", report.PatchesCleared, report.DeliveriesCount)
	}
	if len(report.WorkspaceCutoffs) != 1 || report.WorkspaceCutoffs[0].WorkspaceID != "w-short" || report.WorkspaceCutoffs[0].RetentionDays != 1 {
		t.Fatalf("workspace cutoffs = %+v", report.WorkspaceCutoffs)
	}

	// Apply: only the short-retention workspace patch is cleared.
	report, err = s.PruneOldData(ctx, store.PruneOptions{DefaultRetentionDays: 30, Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.DryRun || report.PatchesCleared != 1 {
		t.Fatalf("applied report = %+v", report)
	}
	if patch := patchBytesOf(t, s, ctx, "s-w-short"); patch != nil {
		t.Fatalf("short workspace patch not cleared: %d bytes", len(patch))
	}
	if patch := patchBytesOf(t, s, ctx, "s-w-default"); patch == nil {
		t.Fatal("default workspace patch was cleared under per-workspace mode")
	}

	// Explicit override: one global window applies to every workspace and to
	// the instance-scoped deliveries.
	fiveDays := 5 * 24 * time.Hour
	report, err = s.PruneOldData(ctx, store.PruneOptions{DefaultRetentionDays: 30, ExplicitOlderThan: &fiveDays})
	if err != nil {
		t.Fatal(err)
	}
	if report.RetentionMode != "explicit" || len(report.WorkspaceCutoffs) != 0 {
		t.Fatalf("explicit dry-run report = %+v", report)
	}
	if report.PatchesCleared != 1 || report.DeliveriesCount != 1 {
		t.Fatalf("explicit dry-run counts = patches %d deliveries %d, want 1 and 1", report.PatchesCleared, report.DeliveriesCount)
	}
	report, err = s.PruneOldData(ctx, store.PruneOptions{DefaultRetentionDays: 30, ExplicitOlderThan: &fiveDays, Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.PatchesCleared != 1 || report.DeliveriesCount != 1 {
		t.Fatalf("explicit applied counts = patches %d deliveries %d, want 1 and 1", report.PatchesCleared, report.DeliveriesCount)
	}
	if patch := patchBytesOf(t, s, ctx, "s-w-default"); patch != nil {
		t.Fatalf("default workspace patch not cleared under explicit override: %d bytes", len(patch))
	}
	var remaining int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM deliveries WHERE id='d-old'`).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatal("terminal delivery survived the explicit override prune")
	}

	// Invalid options fail closed.
	zero := time.Duration(0)
	if _, err := s.PruneOldData(ctx, store.PruneOptions{ExplicitOlderThan: &zero}); err == nil {
		t.Fatal("explicit zero window was accepted")
	}
	negative := -time.Hour
	if _, err := s.PruneOldData(ctx, store.PruneOptions{ExplicitOlderThan: &negative}); err == nil {
		t.Fatal("explicit negative window was accepted")
	}
}
