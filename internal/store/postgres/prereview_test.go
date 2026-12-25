package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// TestPreReviewPersistence exercises migration 0024: merge risk and
// pre-merge checks round-trip through CompleteRun and UpdateRunPreReview,
// and durable ignores upsert one record per run/check with the verified
// actor. DSN-gated like every other Postgres test in this package.
func TestPreReviewPersistence(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()

	ws := &store.Workspace{Name: "ws_pr"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: 9001, ProviderRepository: "p_pr",
		Owner: "acme", Name: "api", FullName: "acme/api",
		RepositorySelection: "selected", AccessState: store.RepositoryActive, CreatedAt: now,
	}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	snap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 7,
		PRTitle: "feat: x", PRBody: "## Summary\nbody\n",
		Mode: "base", Base: strings.Repeat("1", 40), Head: strings.Repeat("2", 40),
		PatchDigest: "sha256:pr", Complete: true, CreatedAt: now,
	}
	if err := s.CreateSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	// The PR body round-trips through the new snapshots.pr_body column.
	gotSnap, err := s.GetSnapshot(ctx, snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotSnap.PRBody != "## Summary\nbody\n" {
		t.Fatalf("PRBody = %q", gotSnap.PRBody)
	}

	run := &store.Run{
		SnapshotID: snap.ID, PolicyRevision: "local-review-v1",
		State: review.StatePending, Verdict: review.VerdictUnknown, CreatedAt: now,
	}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	risk := &review.MergeRisk{Level: 4, LevelName: "High", Score: 8, Reasons: []string{"sensitive paths"}}
	checks := []review.PreMergeCheckResult{
		{ID: "tests", Title: "Tests updated", Kind: "tests_updated", Mode: "error", Status: "error", Detail: "no tests"},
	}
	if err := s.CompleteRun(ctx, run.ID, review.StateCompleted, review.VerdictClean,
		review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, nil, nil, risk, checks, nil, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.MergeRisk == nil || got.MergeRisk.Level != 4 || got.MergeRisk.LevelName != "High" {
		t.Fatalf("MergeRisk = %+v", got.MergeRisk)
	}
	if len(got.PreMergeChecks) != 1 || got.PreMergeChecks[0].ID != "tests" || got.PreMergeChecks[0].Status != "error" {
		t.Fatalf("PreMergeChecks = %+v", got.PreMergeChecks)
	}

	// UpdateRunPreReview recomputes without touching state or findings.
	risk2 := &review.MergeRisk{Level: 2, LevelName: "Low", Score: 2, Reasons: []string{"recomputed"}}
	checks2 := []review.PreMergeCheckResult{
		{ID: "title", Title: "PR title", Kind: "pr_title", Mode: "warning", Status: "pass", Detail: "ok"},
	}
	if err := s.UpdateRunPreReview(ctx, run.ID, risk2, checks2); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.MergeRisk == nil || got.MergeRisk.Level != 2 {
		t.Fatalf("updated MergeRisk = %+v", got.MergeRisk)
	}
	if len(got.PreMergeChecks) != 1 || got.PreMergeChecks[0].ID != "title" {
		t.Fatalf("updated PreMergeChecks = %+v", got.PreMergeChecks)
	}
	if got.State != review.StateCompleted || got.Verdict != review.VerdictClean {
		t.Fatalf("UpdateRunPreReview changed state/verdict: %s/%s", got.State, got.Verdict)
	}
	if err := s.UpdateRunPreReview(ctx, "run_missing", risk2, checks2); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing run err = %v, want ErrNotFound", err)
	}

	// Ignore upserts one durable record per run/check with the verified actor.
	ctxActor := store.WithActorID(ctx, "principal_1")
	ig := &store.PreMergeCheckIgnore{RunID: run.ID, CheckID: "title", Actor: "alice", Reason: "first reason"}
	stored, err := s.IgnorePreMergeCheck(ctxActor, ig)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ActorID != "principal_1" {
		t.Fatalf("ActorID = %q, want principal_1 from the context", stored.ActorID)
	}
	ig2 := &store.PreMergeCheckIgnore{RunID: run.ID, CheckID: "title", Actor: "alice", Reason: "second reason"}
	if _, err := s.IgnorePreMergeCheck(ctxActor, ig2); err != nil {
		t.Fatal(err)
	}
	ignores, err := s.ListPreMergeCheckIgnores(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ignores) != 1 {
		t.Fatalf("ignores = %d, want exactly one upserted record", len(ignores))
	}
	if ignores[0].Reason != "second reason" || ignores[0].Actor != "alice" || ignores[0].ActorID != "principal_1" {
		t.Fatalf("ignore = %+v", ignores[0])
	}

	// Validation fences: empty reason, oversized reason, missing actor.
	if _, err := s.IgnorePreMergeCheck(ctx, &store.PreMergeCheckIgnore{RunID: run.ID, CheckID: "title", Actor: "alice", Reason: ""}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("empty reason err = %v", err)
	}
	if _, err := s.IgnorePreMergeCheck(ctx, &store.PreMergeCheckIgnore{RunID: run.ID, CheckID: "title", Actor: "alice", Reason: strings.Repeat("a", 2001)}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("oversized reason err = %v", err)
	}
	if _, err := s.IgnorePreMergeCheck(ctx, &store.PreMergeCheckIgnore{RunID: run.ID, CheckID: "title", Reason: "r"}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("missing actor err = %v", err)
	}
}
