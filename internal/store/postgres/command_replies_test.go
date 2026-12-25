package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func commandReplyCandidate(key string) *store.CommandReply {
	return &store.CommandReply{
		Forge:          "github",
		RepositoryID:   "repo_1",
		PullNumber:     42,
		CommentID:      55,
		HeadSHA:        "2222222222222222222222222222222222222222",
		Command:        "explain",
		FindingID:      "f_1",
		Outcome:        store.CommandOutcomeAnswered,
		State:          store.CommandReplyStatePending,
		ReplyBody:      "DiffOtter explain reply\n\n<!-- diffotter:cmd=55:explain:222222222222:f=f_1 -->\n",
		IdempotencyKey: key,
	}
}

func TestCommandReplyClaimFinishAndDedupe(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	key := store.CommandReplyIdempotencyKey("github", 55, "2222222222222222222222222222222222222222", "explain", "f_1")

	// First claim inserts a pending row.
	intent, claimed, err := s.ClaimCommandReply(ctx, commandReplyCandidate(key), time.Minute)
	if err != nil {
		t.Fatalf("ClaimCommandReply: %v", err)
	}
	if !claimed || intent.State != store.CommandReplyStatePending || intent.Attempts != 1 {
		t.Fatalf("first claim = %+v claimed=%t", intent, claimed)
	}

	// A concurrent claim against the active lease is refused.
	_, claimed, err = s.ClaimCommandReply(ctx, commandReplyCandidate(key), time.Minute)
	if err != nil {
		t.Fatalf("second ClaimCommandReply: %v", err)
	}
	if claimed {
		t.Fatal("active claim must not be reclaimable")
	}

	// Finishing with a stale attempt is fenced.
	if _, err := s.FinishCommandReply(ctx, intent.ID, 99, store.CommandReplyStatePublished, "1", "", "", false); !errors.Is(err, store.ErrClaimLost) {
		t.Fatalf("stale attempt finish = %v, want ErrClaimLost", err)
	}

	// Finishing with the claimed attempt records the outcome.
	finished, err := s.FinishCommandReply(ctx, intent.ID, intent.Attempts, store.CommandReplyStatePublished, "9001", "https://example.test/c/1", "", true)
	if err != nil {
		t.Fatalf("FinishCommandReply: %v", err)
	}
	if finished.State != store.CommandReplyStatePublished || finished.ExternalID != "9001" || !finished.Reconciled {
		t.Fatalf("finished = %+v", finished)
	}

	// A published row is returned without a new claim: exactly one write.
	existing, claimed, err := s.ClaimCommandReply(ctx, commandReplyCandidate(key), time.Minute)
	if err != nil {
		t.Fatalf("ClaimCommandReply on published: %v", err)
	}
	if claimed || existing.State != store.CommandReplyStatePublished {
		t.Fatalf("published row claim = %+v claimed=%t", existing, claimed)
	}

	// Listing returns the recorded reply for the pull request.
	replies, err := s.ListCommandReplies(ctx, "repo_1", 42)
	if err != nil {
		t.Fatalf("ListCommandReplies: %v", err)
	}
	if len(replies) != 1 || replies[0].IdempotencyKey != key {
		t.Fatalf("replies = %+v", replies)
	}
	other, err := s.ListCommandReplies(ctx, "repo_1", 43)
	if err != nil {
		t.Fatalf("ListCommandReplies other PR: %v", err)
	}
	if len(other) != 0 {
		t.Fatalf("other PR replies = %+v, want none", other)
	}
}

func TestCommandReplyUnknownReclaimedAndReconciled(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	key := store.CommandReplyIdempotencyKey("github", 56, "2222222222222222222222222222222222222222", "summarize", "")

	intent, claimed, err := s.ClaimCommandReply(ctx, commandReplyCandidate(key), time.Minute)
	if err != nil || !claimed {
		t.Fatalf("claim = %+v claimed=%t err=%v", intent, claimed, err)
	}
	// An ambiguous write outcome is recorded as unknown.
	if _, err := s.FinishCommandReply(ctx, intent.ID, intent.Attempts, store.CommandReplyStateUnknown, "", "", "timeout", false); err != nil {
		t.Fatalf("finish unknown: %v", err)
	}
	// The unknown row is reclaimed for another attempt, which then
	// reconciles on the forge marker instead of duplicating the comment.
	reclaimed, claimed, err := s.ClaimCommandReply(ctx, commandReplyCandidate(key), time.Minute)
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if !claimed || reclaimed.Attempts != 2 {
		t.Fatalf("reclaimed = %+v claimed=%t, want attempts=2", reclaimed, claimed)
	}
	if _, err := s.FinishCommandReply(ctx, reclaimed.ID, reclaimed.Attempts, store.CommandReplyStatePublished, "9002", "", "", true); err != nil {
		t.Fatalf("finish reconciled: %v", err)
	}
	replies, err := s.ListCommandReplies(ctx, "repo_1", 42)
	if err != nil {
		t.Fatalf("ListCommandReplies: %v", err)
	}
	if len(replies) != 1 || replies[0].State != store.CommandReplyStatePublished || !replies[0].Reconciled {
		t.Fatalf("replies = %+v, want one published reconciled row", replies)
	}
}

func TestCommandReplyRecordPreviewDedupes(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	key := store.CommandReplyIdempotencyKey("github", 57, "2222222222222222222222222222222222222222", "why", "f_9")
	preview := commandReplyCandidate(key)
	preview.State = store.CommandReplyStatePreviewed
	preview.Outcome = store.CommandOutcomeStaleHead
	preview.LastError = "skipped: global publishing opt-in is disabled"

	first, err := s.RecordCommandReply(ctx, preview)
	if err != nil {
		t.Fatalf("RecordCommandReply: %v", err)
	}
	if first.State != store.CommandReplyStatePreviewed {
		t.Fatalf("preview state = %q", first.State)
	}
	// Redelivery of the same command records no duplicate row.
	second, err := s.RecordCommandReply(ctx, preview)
	if err != nil {
		t.Fatalf("second RecordCommandReply: %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("duplicate preview row: first %s second %s", first.ID, second.ID)
	}
	replies, err := s.ListCommandReplies(ctx, "repo_1", 42)
	if err != nil {
		t.Fatalf("ListCommandReplies: %v", err)
	}
	if len(replies) != 1 {
		t.Fatalf("replies = %d, want exactly 1", len(replies))
	}
}

func TestCommandReplyClaimValidation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if _, _, err := s.ClaimCommandReply(ctx, nil, time.Minute); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("nil candidate = %v, want ErrInvalidInput", err)
	}
	bad := commandReplyCandidate("")
	if _, _, err := s.ClaimCommandReply(ctx, bad, time.Minute); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("missing key = %v, want ErrInvalidInput", err)
	}
	if _, _, err := s.ClaimCommandReply(ctx, commandReplyCandidate("k"), 0); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("zero expiry = %v, want ErrInvalidInput", err)
	}
	if _, err := s.FinishCommandReply(ctx, "cr_missing", 1, store.CommandReplyStatePreviewed, "", "", "", false); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("preview finish state = %v, want ErrInvalidInput", err)
	}
	if _, err := s.RecordCommandReply(ctx, &store.CommandReply{}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("empty record = %v, want ErrInvalidInput", err)
	}
}

func TestCommandReplyIdempotencyKeyShape(t *testing.T) {
	key := store.CommandReplyIdempotencyKey("github", 55, "abc", "explain", "f_1")
	want := "github:cmd:55:abc:explain:f_1"
	if key != want {
		t.Fatalf("key = %q, want %q", key, want)
	}
	if other := store.CommandReplyIdempotencyKey("github", 55, "abd", "explain", "f_1"); other == key {
		t.Fatal("different heads must produce different keys")
	}
	if other := store.CommandReplyIdempotencyKey("github", 55, "abc", "why", "f_1"); other == key {
		t.Fatal("different commands must produce different keys")
	}
}
