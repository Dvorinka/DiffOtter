package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func testOutboxItem(t *testing.T, dedupe string) *store.OutboxItem {
	t.Helper()
	return &store.OutboxItem{
		DestinationID:  "dst1",
		DestinationURL: "https://hooks.example.com/x",
		EventType:      "review_summary",
		Payload:        []byte(`{"schemaVersion":1,"event":"review_summary"}`),
		PayloadSHA256:  "deadbeef",
		DedupeKey:      dedupe,
		State:          store.OutboxStatePending,
		CreatedAt:      time.Now().UTC(),
	}
}

func TestOutboxEnqueueListAndDedupe(t *testing.T) {
	dsn := createTestDatabase(t)
	if _, err := Migrate(context.Background(), dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()

	item := testOutboxItem(t, "run:run_1:dst:dst1:event:review_summary")
	stored, err := s.EnqueueOutbox(ctx, item)
	if err != nil {
		t.Fatalf("EnqueueOutbox: %v", err)
	}
	if stored.ID == "" || stored.State != store.OutboxStatePending || stored.Attempts != 0 {
		t.Fatalf("stored = %+v", stored)
	}
	// Same dedupe key returns the existing row instead of duplicating.
	again, err := s.EnqueueOutbox(ctx, testOutboxItem(t, "run:run_1:dst:dst1:event:review_summary"))
	if err != nil {
		t.Fatalf("re-enqueue: %v", err)
	}
	if again.ID != stored.ID {
		t.Fatalf("dedupe returned id %s, want existing %s", again.ID, stored.ID)
	}
	// A different key enqueues a second row.
	if _, err := s.EnqueueOutbox(ctx, testOutboxItem(t, "run:run_1:dst:dst1:event:findings")); err != nil {
		t.Fatalf("second enqueue: %v", err)
	}
	items, err := s.ListOutbox(ctx, 10)
	if err != nil {
		t.Fatalf("ListOutbox: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	if string(items[0].Payload) == "" {
		t.Fatal("payload did not round-trip")
	}
}

func TestOutboxEnqueueValidation(t *testing.T) {
	dsn := createTestDatabase(t)
	if _, err := Migrate(context.Background(), dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()

	if _, err := s.EnqueueOutbox(ctx, nil); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("nil item error = %v", err)
	}
	bad := testOutboxItem(t, "k")
	bad.Payload = nil
	if _, err := s.EnqueueOutbox(ctx, bad); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("empty payload error = %v", err)
	}
	big := testOutboxItem(t, "k2")
	big.Payload = make([]byte, store.MaxOutboxPayloadBytes+1)
	if _, err := s.EnqueueOutbox(ctx, big); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("oversized payload error = %v", err)
	}
}

func TestOutboxClaimFinishAndFencing(t *testing.T) {
	dsn := createTestDatabase(t)
	if _, err := Migrate(context.Background(), dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()

	stored, err := s.EnqueueOutbox(ctx, testOutboxItem(t, "run:run_2:dst:dst1:event:sarif"))
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimOutbox(ctx, 10, 5, time.Minute)
	if err != nil {
		t.Fatalf("ClaimOutbox: %v", err)
	}
	if len(claimed) != 1 || claimed[0].ID != stored.ID || claimed[0].Attempts != 1 {
		t.Fatalf("claimed = %+v", claimed)
	}
	// A second claim while the lease is fresh returns nothing.
	again, err := s.ClaimOutbox(ctx, 10, 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 0 {
		t.Fatalf("second claim = %d, want 0 during lease", len(again))
	}
	// Finishing with a stale attempt is refused.
	if err := s.FinishOutboxDelivered(ctx, stored.ID, 99); !errors.Is(err, store.ErrClaimLost) {
		t.Fatalf("stale finish error = %v, want ErrClaimLost", err)
	}
	// Finishing with the claim attempt delivers.
	if err := s.FinishOutboxDelivered(ctx, stored.ID, 1); err != nil {
		t.Fatalf("FinishOutboxDelivered: %v", err)
	}
	items, err := s.ListOutbox(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if items[0].State != store.OutboxStateDelivered || items[0].DeliveredAt == nil {
		t.Fatalf("state = %+v, want delivered with timestamp", items[0])
	}
	// Delivered items are never claimed again.
	claimed, err = s.ClaimOutbox(ctx, 10, 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 0 {
		t.Fatalf("claimed delivered item: %+v", claimed)
	}
}

func TestOutboxRetryBackoffAndDeadLetter(t *testing.T) {
	dsn := createTestDatabase(t)
	if _, err := Migrate(context.Background(), dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()

	stored, err := s.EnqueueOutbox(ctx, testOutboxItem(t, "run:run_3:dst:dst1:event:handoff"))
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= 5; attempt++ {
		claimed, err := s.ClaimOutbox(ctx, 10, 5, time.Minute)
		if err != nil {
			t.Fatalf("claim attempt %d: %v", attempt, err)
		}
		if len(claimed) != 1 {
			t.Fatalf("attempt %d claimed = %d, want 1", attempt, len(claimed))
		}
		// Failure returns to pending with backoff until the limit, then dead.
		if err := s.FinishOutboxFailed(ctx, stored.ID, attempt, "destination returned status 500", 5, time.Hour); err != nil {
			t.Fatalf("finish attempt %d: %v", attempt, err)
		}
		items, err := s.ListOutbox(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		if attempt < 5 {
			if items[0].State != store.OutboxStatePending || items[0].NextAttemptAt == nil {
				t.Fatalf("attempt %d state = %+v, want pending with backoff", attempt, items[0])
			}
			// Backoff not yet due: no claim.
			none, err := s.ClaimOutbox(ctx, 10, 5, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if len(none) != 0 {
				t.Fatalf("attempt %d claimed during backoff", attempt)
			}
			// Force due and continue.
			if _, err := s.db.ExecContext(ctx, `UPDATE webhook_outbox SET next_attempt_at=$1 WHERE id=$2`, time.Now().Add(-time.Second), stored.ID); err != nil {
				t.Fatal(err)
			}
		} else {
			if items[0].State != store.OutboxStateDead {
				t.Fatalf("attempt 5 state = %q, want dead", items[0].State)
			}
		}
	}
	// Retry moves the dead item back to pending with attempts reset.
	if err := s.RetryOutbox(ctx, stored.ID); err != nil {
		t.Fatalf("RetryOutbox: %v", err)
	}
	items, err := s.ListOutbox(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if items[0].State != store.OutboxStatePending || items[0].Attempts != 0 || items[0].LastError != "" {
		t.Fatalf("after retry = %+v", items[0])
	}
	// Retrying a non-dead item is refused.
	if err := s.RetryOutbox(ctx, stored.ID); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("retry pending error = %v, want ErrInvalidInput", err)
	}
	if err := s.RetryOutbox(ctx, "ob_missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("retry missing error = %v, want ErrNotFound", err)
	}
}

func TestOutboxDefiniteFailureDeadLetters(t *testing.T) {
	dsn := createTestDatabase(t)
	if _, err := Migrate(context.Background(), dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()

	stored, err := s.EnqueueOutbox(ctx, testOutboxItem(t, "run:run_4:dst:dst1:event:findings"))
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimOutbox(ctx, 10, 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// Definite refusal: maxAttempts <= attempt dead-letters on the first failure.
	if err := s.FinishOutboxFailed(ctx, stored.ID, claimed[0].Attempts, "destination refused with status 400 (definite)", claimed[0].Attempts, 0); err != nil {
		t.Fatal(err)
	}
	items, err := s.ListOutbox(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if items[0].State != store.OutboxStateDead {
		t.Fatalf("state = %q, want dead", items[0].State)
	}
}

func TestOutboxExpiredClaimReclaimedAndDeadLettering(t *testing.T) {
	dsn := createTestDatabase(t)
	if _, err := Migrate(context.Background(), dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()

	stored, err := s.EnqueueOutbox(ctx, testOutboxItem(t, "run:run_5:dst:dst1:event:review_summary"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimOutbox(ctx, 10, 5, time.Minute); err != nil {
		t.Fatal(err)
	}
	// Age the claim beyond the lease: it becomes reclaimable.
	if _, err := s.db.ExecContext(ctx, `UPDATE webhook_outbox SET claimed_at=$1 WHERE id=$2`, time.Now().Add(-2*time.Minute), stored.ID); err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimOutbox(ctx, 10, 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 1 || claimed[0].Attempts != 2 {
		t.Fatalf("reclaimed = %+v, want attempts=2", claimed)
	}
	// Exhaust the attempt budget through expired claims: at the limit the
	// item dead-letters instead of being claimed forever.
	for attempt := 2; attempt <= 5; attempt++ {
		if _, err := s.db.ExecContext(ctx, `UPDATE webhook_outbox SET claimed_at=$1 WHERE id=$2`, time.Now().Add(-2*time.Minute), stored.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ClaimOutbox(ctx, 10, 5, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE webhook_outbox SET claimed_at=$1 WHERE id=$2`, time.Now().Add(-2*time.Minute), stored.ID); err != nil {
		t.Fatal(err)
	}
	claimed, err = s.ClaimOutbox(ctx, 10, 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 0 {
		t.Fatalf("claimed exhausted item: %+v", claimed)
	}
	items, err := s.ListOutbox(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if items[0].State != store.OutboxStateDead {
		t.Fatalf("state = %q, want dead after expired claims at the limit", items[0].State)
	}
}
