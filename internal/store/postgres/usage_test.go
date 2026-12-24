package postgres

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// openUsageTestStore returns a migrated store plus its DSN so tests can
// adjust run timestamps directly for date-range filtering.
func openUsageTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dsn := createTestDatabase(t)
	mig := openRawDB(t, dsn)
	applyMigrationUps(t, mig, 0, 0)
	_ = mig.Close()
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dsn
}

func seedUsageRun(t *testing.T, s *Store, db *sql.DB, repoID store.ID, snapID store.ID, createdAt time.Time, usage *store.RunUsage) store.ID {
	t.Helper()
	ctx := context.Background()
	if snapID == "" {
		sn := &store.Snapshot{
			RepositoryID: repoID,
			Mode:         snapshot.ModeWorkingTree,
			Base:         "main",
			Head:         "feature",
			PatchDigest:  "sha256:abc",
			Complete:     true,
		}
		if err := s.CreateSnapshot(ctx, sn); err != nil {
			t.Fatalf("CreateSnapshot: %v", err)
		}
		snapID = sn.ID
	}
	run := &store.Run{
		SnapshotID:     snapID,
		PolicyRevision: "pol-1",
		State:          review.StateCompleted,
		Verdict:        review.VerdictClean,
		Usage:          usage,
	}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if _, err := db.Exec("UPDATE runs SET created_at=$1 WHERE id=$2", createdAt.UTC(), run.ID); err != nil {
		t.Fatalf("adjust run created_at: %v", err)
	}
	return run.ID
}

func TestAggregateRunUsageGroupsFiltersAndUnknownColumns(t *testing.T) {
	s, dsn := openUsageTestStore(t)
	ctx := context.Background()
	db := openRawDB(t, dsn)
	defer func() { _ = db.Close() }()

	ws := &store.Workspace{Name: "ws-usage"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	otherWS := &store.Workspace{Name: "ws-other"}
	if err := s.CreateWorkspace(ctx, otherWS); err != nil {
		t.Fatalf("CreateWorkspace other: %v", err)
	}
	newRepo := func(workspaceID store.ID, fullName string, installationID int64) *store.Repository {
		r := &store.Repository{
			WorkspaceID:         workspaceID,
			InstallationID:      installationID,
			ProviderRepository:  store.NewID("repo"),
			Owner:               "octo",
			Name:                fullName,
			FullName:            fullName,
			RepositorySelection: "all",
		}
		if err := s.CreateRepository(ctx, r); err != nil {
			t.Fatalf("CreateRepository %s: %v", fullName, err)
		}
		return r
	}
	repoOne := newRepo(ws.ID, "octo/one", 11)
	repoTwo := newRepo(ws.ID, "octo/two", 11)
	repoOther := newRepo(otherWS.ID, "octo/other", 12)

	day1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	day3 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

	known := &store.RunUsage{Provider: "acme:model-x", Basis: "provider", UsageKnown: true, InputTokens: 100, OutputTokens: 50, CostKnown: true, CostUSD: 0.25}
	known2 := &store.RunUsage{Provider: "acme:model-x", Basis: "provider", UsageKnown: true, InputTokens: 300, OutputTokens: 150, CostKnown: true, CostUSD: 0.75}
	unknownUsage := &store.RunUsage{Provider: "acme:model-x", Basis: "provider", UsageKnown: false, UnknownReason: "timeout", CostKnown: false, UnknownCostReason: "timeout"}
	local := &store.RunUsage{Basis: "deterministic-local", UsageKnown: true, CostKnown: false, UnknownCostReason: "no provider spend"}

	seedUsageRun(t, s, db, repoOne.ID, "", day1, known)
	seedUsageRun(t, s, db, repoOne.ID, "", day1, known2)
	seedUsageRun(t, s, db, repoOne.ID, "", day1, unknownUsage)
	seedUsageRun(t, s, db, repoOne.ID, "", day2, nil)
	seedUsageRun(t, s, db, repoTwo.ID, "", day1, local)
	seedUsageRun(t, s, db, repoOther.ID, "", day1, known)
	seedUsageRun(t, s, db, repoOne.ID, "", day3, known)

	full := store.UsageRange{
		From: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		To:   time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC),
	}

	// Workspace scope: only ws-usage rows, grouped and ordered.
	rows, err := s.AggregateRunUsage(ctx, ws.ID, full.From, full.To)
	if err != nil {
		t.Fatalf("AggregateRunUsage: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4: %+v", len(rows), rows)
	}
	wantOrder := [][3]string{
		{"2026-12-20", "octo/one", "acme:model-x"},
		{"2026-12-20", "octo/two", "deterministic-local"},
		{"2026-12-21", "octo/one", "(unknown)"},
		{"2026-12-22", "octo/one", "acme:model-x"},
	}
	for i, want := range wantOrder {
		got := [3]string{rows[i].Day, rows[i].Repository, rows[i].Provider}
		if got != want {
			t.Fatalf("row %d = %v, want %v", i, got, want)
		}
	}
	merged := rows[0]
	if merged.Runs != 3 || merged.UsageKnownRuns != 2 || merged.UnknownUsageRuns != 1 ||
		merged.InputTokens != 400 || merged.OutputTokens != 200 ||
		merged.CostKnownRuns != 2 || merged.UnknownCostRuns != 1 || merged.CostUSD != 1.0 {
		t.Fatalf("merged row = %+v", merged)
	}
	unknownRow := rows[2]
	if unknownRow.UsageKnownRuns != 0 || unknownRow.UnknownUsageRuns != 1 ||
		unknownRow.CostKnownRuns != 0 || unknownRow.UnknownCostRuns != 1 ||
		unknownRow.InputTokens != 0 || unknownRow.CostUSD != 0 {
		t.Fatalf("unknown row = %+v, want explicit unknown counts and zero known sums", unknownRow)
	}
	localRow := rows[1]
	if localRow.Provider != "deterministic-local" || localRow.CostKnownRuns != 0 || localRow.UnknownCostRuns != 1 {
		t.Fatalf("local row = %+v", localRow)
	}

	// Empty workspaceID aggregates every workspace.
	allRows, err := s.AggregateRunUsage(ctx, "", full.From, full.To)
	if err != nil {
		t.Fatalf("AggregateRunUsage all: %v", err)
	}
	totalRuns := int64(0)
	for _, row := range allRows {
		totalRuns += row.Runs
	}
	if totalRuns != 7 {
		t.Fatalf("all-workspace runs = %d, want 7", totalRuns)
	}

	// Date filtering: only day2 is inside a one-day window.
	day2Rows, err := s.AggregateRunUsage(ctx, ws.ID,
		time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 21, 23, 59, 59, 0, time.UTC))
	if err != nil {
		t.Fatalf("AggregateRunUsage day2: %v", err)
	}
	if len(day2Rows) != 1 || day2Rows[0].Day != "2026-12-21" || day2Rows[0].Runs != 1 {
		t.Fatalf("day2 rows = %+v", day2Rows)
	}

	// Inclusive bounds: a run exactly at from and exactly at to is included.
	edgeRows, err := s.AggregateRunUsage(ctx, ws.ID, day1, day1)
	if err != nil {
		t.Fatalf("AggregateRunUsage edge: %v", err)
	}
	edgeRuns := int64(0)
	for _, row := range edgeRows {
		edgeRuns += row.Runs
	}
	if edgeRuns != 4 {
		t.Fatalf("edge runs = %d, want 4 (three day1 ws runs plus repoTwo local)", edgeRuns)
	}
}
