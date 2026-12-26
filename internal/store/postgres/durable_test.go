package postgres

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func durableWorkspaceRepoSnapshotRun(t *testing.T, s *Store) (*store.Repository, *store.Snapshot, *store.Run) {
	t.Helper()
	ctx := context.Background()
	ws := &store.Workspace{Name: "durable-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	repo := &store.Repository{
		WorkspaceID:         ws.ID,
		InstallationID:      99,
		ProviderRepository:  store.NewID("repo"),
		Owner:               "octo",
		Name:                "example",
		FullName:            "octo/example",
		RepositorySelection: "selected",
	}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	snap := &store.Snapshot{
		RepositoryID: repo.ID,
		Mode:         "base",
		Base:         "1111111111111111111111111111111111111111",
		Head:         "2222222222222222222222222222222222222222",
		PatchDigest:  "sha256:durable",
		Complete:     true,
	}
	if err := s.CreateSnapshot(ctx, snap); err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	run := &store.Run{
		SnapshotID:     snap.ID,
		PolicyRevision: "pol-1",
		State:          review.StatePending,
		Verdict:        review.VerdictUnknown,
	}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	return repo, snap, run
}

func durableFinding(runID store.ID, category, message, path string, severity review.Severity) *store.Finding {
	return &store.Finding{
		RunID:    runID,
		Severity: severity,
		Category: category,
		Message:  message,
		Evidence: []review.Evidence{{Path: path, Side: review.SideNew, StartLine: 1, EndLine: 1}},
	}
}

func recordDurableDelivery(t *testing.T, s *Store, id string) {
	t.Helper()
	if _, err := s.RecordDelivery(context.Background(), &store.Delivery{
		Event:      "pull_request",
		DeliveryID: id,
		Body:       []byte(`{"action":"opened"}`),
	}); err != nil {
		t.Fatalf("RecordDelivery %s: %v", id, err)
	}
}

func TestStoreDurableClaimConcurrent(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const deliveries = 6
	for i := 0; i < deliveries; i++ {
		recordDurableDelivery(t, s, fmt.Sprintf("durable-claim-%d", i))
	}

	const goroutines = 8
	type result struct {
		claimed int
		err     error
	}
	results := make(chan result, goroutines)
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			claimed, err := s.ClaimDeliveries(ctx, 2, 3, 5*time.Minute)
			results <- result{len(claimed), err}
		}()
	}
	wg.Wait()
	close(results)
	total := 0
	for r := range results {
		if r.err != nil {
			t.Fatalf("concurrent claim: %v", r.err)
		}
		total += r.claimed
	}
	if total != deliveries {
		t.Fatalf("claimed %d deliveries, want %d", total, deliveries)
	}

	list, err := s.ListDeliveries(ctx)
	if err != nil {
		t.Fatalf("ListDeliveries: %v", err)
	}
	attempts := 0
	for _, d := range list {
		if d.WorkState != store.WorkClaimed {
			t.Fatalf("delivery %s state = %q, want claimed", d.ID, d.WorkState)
		}
		if d.Attempts != 1 {
			t.Fatalf("delivery %s attempts = %d, want 1 (double claimed)", d.ID, d.Attempts)
		}
		attempts += d.Attempts
	}
	if attempts != deliveries {
		t.Fatalf("total attempts = %d, want %d", attempts, deliveries)
	}
}

func TestStoreDurableRetryAndDead(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	recordDurableDelivery(t, s, "durable-retry-dead")

	claimed, err := s.ClaimDeliveries(ctx, 10, 2, time.Minute)
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if len(claimed) != 1 || claimed[0].Attempts != 1 {
		t.Fatalf("first claim = %+v, want one attempt", claimed)
	}
	if err := s.MarkDeliveryFailed(ctx, claimed[0].ID, claimed[0].Attempts, "boom", 2, 0); err != nil {
		t.Fatalf("first failure: %v", err)
	}
	got, err := s.GetDelivery(ctx, claimed[0].ID)
	if err != nil {
		t.Fatalf("GetDelivery after failure: %v", err)
	}
	if got.WorkState != store.WorkPending || got.Attempts != 1 || got.LastError != "boom" || got.ClaimedAt != nil {
		t.Fatalf("after first failure = %+v, want pending attempt 1 with last error and no claim", got)
	}

	claimed, err = s.ClaimDeliveries(ctx, 10, 2, time.Minute)
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if len(claimed) != 1 || claimed[0].Attempts != 2 {
		t.Fatalf("second claim = %+v, want attempt 2", claimed)
	}
	if err := s.MarkDeliveryFailed(ctx, claimed[0].ID, claimed[0].Attempts, "boom again", 2, 0); err != nil {
		t.Fatalf("second failure: %v", err)
	}
	got, err = s.GetDelivery(ctx, claimed[0].ID)
	if err != nil {
		t.Fatalf("GetDelivery after exhaustion: %v", err)
	}
	if got.WorkState != store.WorkDead || got.Attempts != 2 || got.LastError != "boom again" {
		t.Fatalf("after exhaustion = %+v, want dead attempt 2", got)
	}

	reclaimed, err := s.ClaimDeliveries(ctx, 10, 2, time.Minute)
	if err != nil {
		t.Fatalf("claim after exhaustion: %v", err)
	}
	if len(reclaimed) != 0 {
		t.Fatalf("dead delivery reclaimed: %+v", reclaimed)
	}
}

func TestStoreDurableStaleClaimReclaim(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	recordDurableDelivery(t, s, "durable-stale")

	claimed, err := s.ClaimDeliveries(ctx, 1, 3, time.Minute)
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if len(claimed) != 1 {
		t.Fatalf("first claim = %d deliveries, want 1", len(claimed))
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE deliveries SET claimed_at = now() - interval '10 minutes' WHERE id = $1`,
		claimed[0].ID); err != nil {
		t.Fatalf("backdate claim: %v", err)
	}

	reclaimed, err := s.ClaimDeliveries(ctx, 1, 3, time.Minute)
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0].ID != claimed[0].ID || reclaimed[0].Attempts != 2 {
		t.Fatalf("reclaim = %+v, want the stale delivery at attempt 2", reclaimed)
	}
	got, err := s.GetDelivery(ctx, claimed[0].ID)
	if err != nil {
		t.Fatalf("GetDelivery after reclaim: %v", err)
	}
	if got.WorkState != store.WorkClaimed || got.ClaimedAt == nil {
		t.Fatalf("delivery after reclaim = %+v, want claimed with a fresh claim time", got)
	}
}

func TestStoreCompleteRunReplacesFindings(t *testing.T) {
	s := openTestStore(t)
	_, snap, run := durableWorkspaceRepoSnapshotRun(t, s)
	ctx := context.Background()

	first := []*store.Finding{
		durableFinding(run.ID, "secret", "first", "a.go", review.SeverityError),
		durableFinding(run.ID, "correctness", "second", "b.go", review.SeverityWarning),
	}
	if err := s.CompleteRun(ctx, run.ID, review.StateCompleted, review.VerdictNeedsAttention,
		review.Coverage{FilesSeen: 2, FilesAnalyzed: 1}, []string{"too large"}, nil, nil, nil, nil, nil, first); err != nil {
		t.Fatalf("first complete: %v", err)
	}
	got, err := s.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRun after first complete: %v", err)
	}
	if got.State != review.StateCompleted || got.Verdict != review.VerdictNeedsAttention ||
		got.Coverage == nil || got.Coverage.FilesSeen != 2 || got.Coverage.FilesAnalyzed != 1 ||
		len(got.IncompleteReasons) != 1 || got.IncompleteReasons[0] != "too large" || got.CompletedAt == nil {
		t.Fatalf("run after first complete = %+v", got)
	}
	findings, err := s.ListFindings(ctx, run.ID)
	if err != nil {
		t.Fatalf("ListFindings after first complete: %v", err)
	}
	if len(findings) != 2 {
		t.Fatalf("findings after first complete = %d, want 2", len(findings))
	}

	blocked := []*store.Finding{
		durableFinding(run.ID, "security", "blocked", "d.go", review.SeverityError),
	}
	if err := s.CompleteRun(ctx, run.ID, review.StateCompleted, review.VerdictClean, review.Coverage{}, nil, nil, nil, nil, nil, nil, blocked); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("completing a non-pending run err = %v, want ErrInvalidInput", err)
	}
	findings, err = s.ListFindings(ctx, run.ID)
	if err != nil {
		t.Fatalf("ListFindings after rejected complete: %v", err)
	}
	if len(findings) != 2 {
		t.Fatalf("findings after rejected complete = %d, want them untouched", len(findings))
	}

	// A pending run re-executed after a crash mid-write must replace its
	// findings instead of appending a second set.
	run2 := &store.Run{
		SnapshotID:     snap.ID,
		PolicyRevision: "pol-1",
		State:          review.StatePending,
		Verdict:        review.VerdictUnknown,
	}
	if err := s.CreateRun(ctx, run2); err != nil {
		t.Fatalf("CreateRun run2: %v", err)
	}
	if err := s.RecordFinding(ctx, durableFinding(run2.ID, "stale", "stale", "old.go", review.SeverityError)); err != nil {
		t.Fatalf("RecordFinding stale: %v", err)
	}
	replaced := []*store.Finding{
		durableFinding(run2.ID, "style", "replaced", "c.go", review.SeverityWarning),
	}
	if err := s.CompleteRun(ctx, run2.ID, review.StateCompleted, review.VerdictClean,
		review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, nil, nil, nil, nil, nil, replaced); err != nil {
		t.Fatalf("re-execute complete: %v", err)
	}
	findings, err = s.ListFindings(ctx, run2.ID)
	if err != nil {
		t.Fatalf("ListFindings after re-execute: %v", err)
	}
	if len(findings) != 1 || findings[0].Category != "style" || findings[0].Message != "replaced" {
		t.Fatalf("findings after re-execute = %+v, want the replacement only", findings)
	}
	got, err = s.GetRun(ctx, run2.ID)
	if err != nil {
		t.Fatalf("GetRun after re-execute: %v", err)
	}
	if got.Verdict != review.VerdictClean || got.Coverage.FilesAnalyzed != 1 || len(got.IncompleteReasons) != 0 {
		t.Fatalf("run after re-execute = %+v", got)
	}
	if err := s.CompleteRun(ctx, run2.ID, review.StateCompleted, review.VerdictClean, review.Coverage{}, nil, nil, nil, nil, nil, nil, blocked); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("completing a non-pending run2 err = %v, want ErrInvalidInput", err)
	}
	findings, err = s.ListFindings(ctx, run2.ID)
	if err != nil {
		t.Fatalf("ListFindings after rejected re-execute: %v", err)
	}
	if len(findings) != 1 || findings[0].Category != "style" {
		t.Fatalf("findings after rejected re-execute = %+v, want them untouched", findings)
	}
}

func TestStoreDurableStaleClaimFenced(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	recordDurableDelivery(t, s, "lease-lost")
	first, err := s.ClaimDeliveries(ctx, 1, 3, time.Minute)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim = %v, %v", first, err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE deliveries SET claimed_at = now() - interval '10 minutes'`); err != nil {
		t.Fatal(err)
	}
	second, err := s.ClaimDeliveries(ctx, 1, 3, time.Minute)
	if err != nil || len(second) != 1 {
		t.Fatalf("second claim = %v, %v", second, err)
	}
	if second[0].Attempts != 2 {
		t.Fatalf("replacement claim attempts = %d, want 2", second[0].Attempts)
	}
	if err := s.MarkDeliveryDone(ctx, first[0].ID, first[0].Attempts); !errors.Is(err, store.ErrClaimLost) {
		t.Fatalf("stale MarkDeliveryDone err = %v, want ErrClaimLost", err)
	}
	if err := s.MarkDeliveryFailed(ctx, first[0].ID, first[0].Attempts, "late failure", 3, time.Minute); !errors.Is(err, store.ErrClaimLost) {
		t.Fatalf("stale MarkDeliveryFailed err = %v, want ErrClaimLost", err)
	}
	got, err := s.GetDelivery(ctx, first[0].ID)
	if err != nil {
		t.Fatalf("GetDelivery: %v", err)
	}
	if got.WorkState != store.WorkClaimed || got.Attempts != 2 || got.LastError != "" {
		t.Fatalf("after stale finish = %+v, want replacement claim untouched", got)
	}
}

func TestStoreDurableInterruptedClaimsReachDead(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	recordDurableDelivery(t, s, "poison")
	for i := 0; i < 6; i++ {
		if _, err := s.ClaimDeliveries(ctx, 1, 3, time.Minute); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE deliveries SET claimed_at = now() - interval '10 minutes' WHERE work_state='claimed'`); err != nil {
			t.Fatal(err)
		}
	}
	var state string
	var attempts int
	if err := s.db.QueryRowContext(ctx, `SELECT work_state, attempts FROM deliveries`).Scan(&state, &attempts); err != nil {
		t.Fatal(err)
	}
	if state != "dead" || attempts != 3 {
		t.Fatalf("after 6 interrupted claims state=%s attempts=%d, want dead at 3", state, attempts)
	}
	got, err := s.GetDelivery(ctx, s.mustDeliveryID(t, "poison"))
	if err != nil {
		t.Fatalf("GetDelivery: %v", err)
	}
	if got.LastError != "claim expired after repeated interruption" || got.ClaimedAt != nil || got.NextAttemptAt != nil {
		t.Fatalf("dead interrupted delivery = %+v, want expired error and cleared claim/retry", got)
	}
}

func TestStoreDurableRetryDeliveryOnlyDead(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	recordDurableDelivery(t, s, "retry-dead")
	if err := s.RetryDelivery(ctx, "retry-dead"); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("retry pending delivery err = %v, want ErrInvalidInput", err)
	}
	claimed, err := s.ClaimDeliveries(ctx, 1, 1, time.Minute)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim = %v, err=%v", claimed, err)
	}
	if err := s.RetryDelivery(ctx, "retry-dead"); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("retry claimed delivery err = %v, want ErrInvalidInput", err)
	}
	if err := s.MarkDeliveryFailed(ctx, claimed[0].ID, claimed[0].Attempts, "boom", 1, 0); err != nil {
		t.Fatalf("mark dead: %v", err)
	}
	if err := s.RetryDelivery(ctx, "retry-dead"); err != nil {
		t.Fatalf("retry dead delivery: %v", err)
	}
	got, err := s.GetDelivery(ctx, claimed[0].ID)
	if err != nil {
		t.Fatalf("GetDelivery: %v", err)
	}
	if got.WorkState != store.WorkPending || got.Attempts != 0 || got.ClaimedAt != nil || got.NextAttemptAt != nil || got.LastError != "" {
		t.Fatalf("retried delivery = %+v, want clean pending attempt 0", got)
	}
	if err := s.RetryDelivery(ctx, "retry-dead"); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("second retry err = %v, want ErrInvalidInput", err)
	}
	if err := s.RetryDelivery(ctx, "missing-delivery"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing retry err = %v, want ErrNotFound", err)
	}
}

func (s *Store) mustDeliveryID(t *testing.T, deliveryID string) store.ID {
	t.Helper()
	var id store.ID
	if err := s.db.QueryRowContext(context.Background(), `SELECT id FROM deliveries WHERE delivery_id=$1`, deliveryID).Scan(&id); err != nil {
		t.Fatalf("lookup delivery %s: %v", deliveryID, err)
	}
	return id
}

func TestStoreDurableClaimReturnsOldestFirst(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	base := time.Now().UTC().Add(-time.Hour)
	// Insert out of ID order with explicit timestamps to prove RETURNING is sorted.
	rows := []struct {
		id         string
		deliveryID string
		createdAt  time.Time
	}{
		{"d_order_c", "order-c", base.Add(3 * time.Second)},
		{"d_order_a", "order-a", base.Add(1 * time.Second)},
		{"d_order_b", "order-b", base.Add(2 * time.Second)},
	}
	for _, r := range rows {
		if _, err := s.db.ExecContext(ctx,
			`INSERT INTO deliveries (id, event, delivery_id, body, created_at) VALUES ($1,$2,$3,$4,$5)`,
			r.id, "pull_request", r.deliveryID, []byte(`{"action":"opened"}`), r.createdAt); err != nil {
			t.Fatalf("insert delivery %s: %v", r.id, err)
		}
	}
	claimed, err := s.ClaimDeliveries(ctx, 2, 3, time.Minute)
	if err != nil {
		t.Fatalf("ClaimDeliveries: %v", err)
	}
	if len(claimed) != 2 {
		t.Fatalf("claimed = %d, want 2", len(claimed))
	}
	if claimed[0].ID != "d_order_a" || claimed[1].ID != "d_order_b" {
		t.Fatalf("claimed order = [%s %s], want [d_order_a d_order_b]", claimed[0].ID, claimed[1].ID)
	}
	rest, err := s.ClaimDeliveries(ctx, 2, 3, time.Minute)
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if len(rest) != 1 || rest[0].ID != "d_order_c" {
		t.Fatalf("second claimed = %+v, want d_order_c", rest)
	}
}
