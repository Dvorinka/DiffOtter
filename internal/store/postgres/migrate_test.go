package postgres

import (
	"context"
	"strings"
	"sync"
	"testing"
)

func TestMigrateEmptyAndIdempotent(t *testing.T) {
	dsn := createTestDatabase(t)
	ctx := context.Background()

	applied, err := Migrate(ctx, dsn)
	if err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if len(applied) < 9 {
		t.Fatalf("applied = %d migrations, want >= 9: %v", len(applied), applied)
	}
	if applied[len(applied)-1] != "0009_pr_metadata_and_indexes.sql" {
		t.Fatalf("last applied = %q, want 0009_pr_metadata_and_indexes.sql", applied[len(applied)-1])
	}

	// Second call is a no-op.
	again, err := Migrate(ctx, dsn)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("expected 0 newly applied migrations on second run, got %v", again)
	}

	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	stats, err := s.DBStats(ctx)
	if err != nil {
		t.Fatalf("DBStats: %v", err)
	}
	if stats.PendingMigrations != 0 || stats.AppliedMigrations != len(applied) {
		t.Fatalf("stats = %+v", stats)
	}
}

// Concurrent --auto-migrate callers (api + webhook + worker booting together
// against a fresh database) must serialize instead of racing DDL.
func TestMigrateConcurrentCallers(t *testing.T) {
	dsn := createTestDatabase(t)
	ctx := context.Background()
	const callers = 4
	var wg sync.WaitGroup
	errs := make([]error, callers)
	appliedCounts := make([]int, callers)
	for i := range callers {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			applied, err := Migrate(ctx, dsn)
			appliedCounts[slot] = len(applied)
			errs[slot] = err
		}(i)
	}
	wg.Wait()
	total := 0
	for i := range callers {
		if errs[i] != nil {
			t.Fatalf("caller %d Migrate: %v", i, errs[i])
		}
		total += appliedCounts[i]
	}
	if total < 9 {
		t.Fatalf("total newly applied across callers = %d, want >= 9 (each migration exactly once): %v", total, appliedCounts)
	}
}

func TestMigrateBaselinesPreMigratedSchema(t *testing.T) {
	dsn := createTestDatabase(t)
	db := openRawDB(t, dsn)
	// Apply 0001..0008 via raw SQL without creating diffotter_schema_migrations.
	applyMigrationUps(t, db, 0, 8)
	if _, err := db.Exec(`INSERT INTO workspaces (id, name) VALUES ('w-pre', 'pre-existing')`); err != nil {
		_ = db.Close()
		t.Fatalf("seed workspace: %v", err)
	}
	_ = db.Close()

	applied, err := Migrate(context.Background(), dsn)
	if err != nil {
		t.Fatalf("Migrate on pre-migrated DB: %v", err)
	}
	if len(applied) != 1 || applied[0] != "0009_pr_metadata_and_indexes.sql" {
		t.Fatalf("applied = %v, want [0009_pr_metadata_and_indexes.sql]", applied)
	}

	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ws, err := s.GetWorkspace(context.Background(), "w-pre")
	if err != nil || ws.Name != "pre-existing" {
		t.Fatalf("preserved workspace = %+v, err=%v", ws, err)
	}
	if !strings.Contains(ws.Name, "pre-existing") {
		t.Fatalf("unexpected name %q", ws.Name)
	}
}
