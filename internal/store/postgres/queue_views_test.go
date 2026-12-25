package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// TestQueueViewsPersistence covers migration 0028 queue_saved_views
// persistence: create, list ordering, duplicate name, workspace isolation,
// delete and the per-workspace bound.
func TestQueueViewsPersistence(t *testing.T) {
	dsn := createTestDatabase(t)
	if _, err := Migrate(context.Background(), dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()

	ws := &store.Workspace{Name: "queue-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	other := &store.Workspace{Name: "queue-ws-other"}
	if err := s.CreateWorkspace(ctx, other); err != nil {
		t.Fatalf("create other workspace: %v", err)
	}

	// Empty list for a fresh workspace.
	views, err := s.ListQueueViews(ctx, ws.ID)
	if err != nil {
		t.Fatalf("list empty: %v", err)
	}
	if len(views) != 0 {
		t.Fatalf("fresh workspace views = %d", len(views))
	}

	// Create two views; list is ordered by name then ID.
	v1, err := s.CreateQueueView(ctx, &store.QueueSavedView{
		ID: "qv_b", WorkspaceID: ws.ID, Name: "Blocked",
		Filters:   store.QueueFilters{State: store.QueueStateBlocked},
		CreatedBy: "alice",
	})
	if err != nil {
		t.Fatalf("create v1: %v", err)
	}
	if v1.ActorID != "" {
		t.Fatalf("actor id without context = %q", v1.ActorID)
	}
	if _, err := s.CreateQueueView(ctx, &store.QueueSavedView{
		ID: "qv_a", WorkspaceID: ws.ID, Name: "Attention",
		Filters:   store.QueueFilters{State: store.QueueStateAttention, MinRiskLevel: 3},
		CreatedBy: "bob",
	}); err != nil {
		t.Fatalf("create v2: %v", err)
	}
	views, err = s.ListQueueViews(ctx, ws.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(views) != 2 || views[0].Name != "Attention" || views[1].Name != "Blocked" {
		t.Fatalf("list order = %+v", views)
	}
	if views[0].Filters.MinRiskLevel != 3 || views[0].Filters.State != store.QueueStateAttention {
		t.Fatalf("filters round-trip = %+v", views[0].Filters)
	}
	if views[0].CreatedBy != "bob" || views[0].CreatedAt.IsZero() {
		t.Fatalf("created metadata = %+v", views[0])
	}

	// Duplicate (workspace, name) is ErrDuplicate.
	if _, err := s.CreateQueueView(ctx, &store.QueueSavedView{
		ID: "qv_dup", WorkspaceID: ws.ID, Name: "Blocked",
		Filters: store.QueueFilters{}, CreatedBy: "alice",
	}); !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("duplicate name = %v, want ErrDuplicate", err)
	}
	// The same name in another workspace is fine.
	if _, err := s.CreateQueueView(ctx, &store.QueueSavedView{
		ID: "qv_other", WorkspaceID: other.ID, Name: "Blocked",
		Filters: store.QueueFilters{}, CreatedBy: "alice",
	}); err != nil {
		t.Fatalf("same name other workspace: %v", err)
	}
	// Workspace isolation on list and delete.
	otherViews, err := s.ListQueueViews(ctx, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(otherViews) != 1 {
		t.Fatalf("other workspace views = %d", len(otherViews))
	}
	if err := s.DeleteQueueView(ctx, other.ID, "qv_b"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("cross-workspace delete = %v, want ErrNotFound", err)
	}

	// Invalid views are rejected.
	for _, bad := range []*store.QueueSavedView{
		{ID: "", WorkspaceID: ws.ID, Name: "x", CreatedBy: "a"},
		{ID: "qv_x", WorkspaceID: ws.ID, Name: "", CreatedBy: "a"},
		{ID: "qv_x", WorkspaceID: ws.ID, Name: strings.Repeat("n", 81), CreatedBy: "a"},
		{ID: "qv_x", WorkspaceID: ws.ID, Name: "x", Filters: store.QueueFilters{State: "bogus"}, CreatedBy: "a"},
		{ID: "qv_x", WorkspaceID: ws.ID, Name: "x", CreatedBy: ""},
	} {
		if _, err := s.CreateQueueView(ctx, bad); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatalf("invalid view accepted: %+v err=%v", bad, err)
		}
	}

	// Delete works and repeats as ErrNotFound.
	if err := s.DeleteQueueView(ctx, ws.ID, "qv_a"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := s.DeleteQueueView(ctx, ws.ID, "qv_a"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("repeat delete = %v, want ErrNotFound", err)
	}
	views, err = s.ListQueueViews(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 1 || views[0].ID != "qv_b" {
		t.Fatalf("after delete = %+v", views)
	}

	// The verified context actor is persisted.
	actorCtx := store.WithActorID(ctx, "principal-1")
	v3, err := s.CreateQueueView(actorCtx, &store.QueueSavedView{
		ID: "qv_c", WorkspaceID: ws.ID, Name: "Actor view",
		Filters: store.QueueFilters{}, CreatedBy: "alice",
	})
	if err != nil {
		t.Fatalf("create with actor: %v", err)
	}
	if v3.ActorID != "principal-1" {
		t.Fatalf("actor id = %q, want principal-1", v3.ActorID)
	}
}

// TestQueueDataShapeFromPostgres seeds snapshots and runs through the
// Postgres store, collects queue facts with the shared collector and builds
// the queue with the shared pure builder, proving the Postgres path returns
// the same deterministic shape as any other store.
// TestQueueDataShapeFromPostgres seeds snapshots and runs through the
// Postgres store, collects queue facts with the shared collector and builds
// the queue with the shared pure builder, proving the Postgres path returns
// the same deterministic shape as any other store. CreateSnapshot/CreateRun
// assign their own IDs and timestamps, so the test captures the assigned IDs
// and pins created_at directly for a deterministic build.
func TestQueueDataShapeFromPostgres(t *testing.T) {
	dsn := createTestDatabase(t)
	if _, err := Migrate(context.Background(), dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	ws := &store.Workspace{Name: "queue-shape-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: 4242, ProviderRepository: "q-repo-1",
		Owner: "octo", Name: "shape", FullName: "octo/shape",
		RepositorySelection: "selected", AccessState: store.RepositoryActive,
	}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("create repository: %v", err)
	}

	// PR 1: completed run with stored critical risk and an error check.
	snap1 := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 1,
		PRTitle: "critical change", PRAuthor: "alice",
		Mode: snapshot.ModeBase, Base: strings.Repeat("b", 40), Head: strings.Repeat("1", 40),
		PatchDigest: "sha256:q1", Complete: true,
	}
	if err := s.CreateSnapshot(ctx, snap1); err != nil {
		t.Fatalf("create snapshot 1: %v", err)
	}
	run1 := &store.Run{
		SnapshotID: snap1.ID, PolicyRevision: "local-review-v1",
		State: review.StateCompleted, Verdict: review.VerdictNeedsAttention,
		Coverage: &review.Coverage{FilesSeen: 2, FilesAnalyzed: 2},
	}
	if err := s.CreateRun(ctx, run1); err != nil {
		t.Fatalf("create run 1: %v", err)
	}
	risk := &review.MergeRisk{Level: 5, LevelName: "Critical", Score: 11, Reasons: []string{"touches auth"}}
	checks := []review.PreMergeCheckResult{
		{ID: "linked_issue", Title: "Linked issue", Kind: "linked_issue", Mode: "error", Status: "error", Detail: "missing"},
	}
	if err := s.UpdateRunPreReview(ctx, run1.ID, risk, checks); err != nil {
		t.Fatalf("update prereview: %v", err)
	}

	// PR 2: older snapshot reviewed, newest snapshot unreviewed (stale head).
	snap2old := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 2,
		PRTitle: "stale change", PRAuthor: "bob",
		Mode: snapshot.ModeBase, Base: strings.Repeat("b", 40), Head: strings.Repeat("2", 40),
		PatchDigest: "sha256:q2a", Complete: true,
	}
	snap2new := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 2,
		PRTitle: "stale change", PRAuthor: "bob",
		Mode: snapshot.ModeBase, Base: strings.Repeat("b", 40), Head: strings.Repeat("3", 40),
		PatchDigest: "sha256:q2b", Complete: true,
	}
	for _, sn := range []*store.Snapshot{snap2old, snap2new} {
		if err := s.CreateSnapshot(ctx, sn); err != nil {
			t.Fatalf("create snapshot: %v", err)
		}
	}
	run2 := &store.Run{
		SnapshotID: snap2old.ID, PolicyRevision: "local-review-v1",
		State: review.StateCompleted, Verdict: review.VerdictClean,
		Coverage: &review.Coverage{FilesSeen: 1, FilesAnalyzed: 1},
	}
	if err := s.CreateRun(ctx, run2); err != nil {
		t.Fatalf("create run 2: %v", err)
	}

	// Pin deterministic timestamps (the store stamps its own on create).
	for _, stmt := range []struct {
		query string
		args  []any
	}{
		{`UPDATE snapshots SET created_at=$1 WHERE id=$2`, []any{now.Add(-time.Hour), snap1.ID}},
		{`UPDATE snapshots SET created_at=$1 WHERE id=$2`, []any{now.Add(-3 * time.Hour), snap2old.ID}},
		{`UPDATE snapshots SET created_at=$1 WHERE id=$2`, []any{now.Add(-30 * time.Minute), snap2new.ID}},
		{`UPDATE runs SET created_at=$1 WHERE id=$2`, []any{now.Add(-time.Hour), run1.ID}},
		{`UPDATE runs SET created_at=$1 WHERE id=$2`, []any{now.Add(-3 * time.Hour), run2.ID}},
	} {
		if _, err := s.db.ExecContext(ctx, stmt.query, stmt.args...); err != nil {
			t.Fatalf("pin timestamp: %v", err)
		}
	}

	// Collect through the shared collector and build with the shared builder.
	in, err := store.CollectQueueInput(ctx, s, ws.ID, nil)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(in.Snapshots) != 3 || len(in.Runs) != 2 {
		t.Fatalf("facts = %d snapshots / %d runs", len(in.Snapshots), len(in.Runs))
	}
	q, err := store.BuildQueue(store.QueueInput{Snapshots: in.Snapshots, Runs: in.Runs})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if q.Total != 2 {
		t.Fatalf("total = %d, want 2", q.Total)
	}
	// The critical-risk blocked PR ranks first.
	top := q.Items[0]
	if top.PullRequestNumber != 1 || top.RiskLevel != 5 || top.RiskSource != store.QueueRiskSourceStored {
		t.Fatalf("top item = %+v", top)
	}
	if top.State != store.QueueStateBlocked || top.Checks.Error != 1 {
		t.Fatalf("top state = %q checks = %+v", top.State, top.Checks)
	}
	if top.Repository != "octo/shape" || top.SnapshotID != string(snap1.ID) || top.RunID != string(run1.ID) {
		t.Fatalf("top identity = %+v", top)
	}
	// The stale PR is flagged and never ready.
	stale := q.Items[1]
	if stale.PullRequestNumber != 2 || !stale.StaleHead {
		t.Fatalf("stale item = %+v", stale)
	}
	if stale.SnapshotID != string(snap2new.ID) || stale.RunID != string(run2.ID) {
		t.Fatalf("stale item identity = %+v", stale)
	}
	if stale.State == store.QueueStateReady {
		t.Fatalf("stale item ready: %+v", stale)
	}
	// Author association: alice has one snapshot (first_time); bob has two,
	// so his newest pull request is returning.
	if top.AuthorAssociation != store.QueueAuthorFirstTime {
		t.Fatalf("top association = %q", top.AuthorAssociation)
	}
	if stale.AuthorAssociation != store.QueueAuthorReturning {
		t.Fatalf("stale association = %q", stale.AuthorAssociation)
	}
	// Age reference falls back to the latest recorded timestamp.
	if q.AgeReferenceSource != "latest_recorded" || q.AgeReference != now.Add(-30*time.Minute).Format(time.RFC3339) {
		t.Fatalf("age reference = %q/%q", q.AgeReference, q.AgeReferenceSource)
	}

	// Repository narrowing returns only that repository's facts.
	narrowed, err := store.CollectQueueInput(ctx, s, ws.ID, []store.ID{repo.ID})
	if err != nil {
		t.Fatalf("collect narrowed: %v", err)
	}
	if len(narrowed.Snapshots) != 3 {
		t.Fatalf("narrowed snapshots = %d", len(narrowed.Snapshots))
	}
	// An unknown repository ID narrows to nothing.
	empty, err := store.CollectQueueInput(ctx, s, ws.ID, []store.ID{"no-such-repo"})
	if err != nil {
		t.Fatalf("collect empty: %v", err)
	}
	if len(empty.Snapshots) != 0 {
		t.Fatalf("empty narrow snapshots = %d", len(empty.Snapshots))
	}
}
