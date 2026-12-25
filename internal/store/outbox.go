package store

import (
	"context"
	"encoding/json"
	"time"
)

// Signed outbound webhook outbox states. pending items are due for delivery
// (a non-null claimed_at with a fresh lease means another drainer owns the
// claim), delivered items completed, and dead items exhausted their bounded
// retries or hit a definite refusal.
const (
	OutboxStatePending   = "pending"
	OutboxStateDelivered = "delivered"
	OutboxStateDead      = "dead"
)

// MaxOutboxPayloadBytes bounds one enqueued payload (256 KiB), matching the
// migration check constraint.
const MaxOutboxPayloadBytes = 256 * 1024

// MaxOutboxErrorBytes bounds the stored last_error text.
const MaxOutboxErrorBytes = 2000

// OutboxItem is one durable signed outbound webhook delivery. The payload is
// bounded deterministic JSON built from stored run/snapshot/finding facts;
// payload_sha256 pins the exact bytes that were signed. dedupe_key
// (run + destination + event) makes enqueue idempotent so a retried worker
// pass never duplicates a delivery.
type OutboxItem struct {
	ID             ID              `json:"id"`
	DestinationID  string          `json:"destinationId"`
	DestinationURL string          `json:"destinationUrl"`
	EventType      string          `json:"eventType"`
	Payload        json.RawMessage `json:"payload"`
	PayloadSHA256  string          `json:"payloadSha256"`
	DedupeKey      string          `json:"dedupeKey"`
	State          string          `json:"state"`
	Attempts       int             `json:"attempts"`
	ClaimedAt      *time.Time      `json:"claimedAt,omitempty"`
	NextAttemptAt  *time.Time      `json:"nextAttemptAt,omitempty"`
	LastError      string          `json:"lastError,omitempty"`
	CreatedAt      time.Time       `json:"createdAt"`
	DeliveredAt    *time.Time      `json:"deliveredAt,omitempty"`
}

// OutboxDedupeKey identifies one delivery uniquely: one run, one
// destination, one event type.
func OutboxDedupeKey(runID, destinationID, eventType string) string {
	return "run:" + runID + ":dst:" + destinationID + ":event:" + eventType
}

// OutboxStore is the additive persistence surface for the signed outbound
// webhook outbox. It is separate from Store so existing store
// implementations and test fakes do not need to support the outbox; callers
// fail closed (no enqueue, no network) when it is absent.
type OutboxStore interface {
	// EnqueueOutbox inserts one pending item. When the dedupe key already
	// exists it returns the existing row instead of duplicating, so retried
	// enqueue calls are idempotent.
	EnqueueOutbox(ctx context.Context, item *OutboxItem) (*OutboxItem, error)
	// ListOutbox returns the most recent items, newest first, bounded to
	// limit rows (metadata only; payloads stay in the store).
	ListOutbox(ctx context.Context, limit int) ([]*OutboxItem, error)
	// ClaimOutbox atomically moves up to limit due pending items to the
	// caller by incrementing attempts and setting a claim lease, mirroring
	// ClaimDeliveries. Expired claims under maxAttempts are reclaimable;
	// expired claims at the limit become dead.
	ClaimOutbox(ctx context.Context, limit, maxAttempts int, staleAfter time.Duration) ([]*OutboxItem, error)
	// FinishOutboxDelivered records delivery only when the attempt still
	// matches the caller's claim, returning ErrClaimLost otherwise.
	FinishOutboxDelivered(ctx context.Context, id ID, attempt int) error
	// FinishOutboxFailed returns the item to pending with a retry delay, or
	// to dead once its attempt reaches maxAttempts or the failure is
	// definite (maxAttempts <= attempt). It returns ErrClaimLost when the
	// attempt no longer matches the caller's claim.
	FinishOutboxFailed(ctx context.Context, id ID, attempt int, cause string, maxAttempts int, retryDelay time.Duration) error
	// RetryOutbox moves one dead item back to pending with attempts reset.
	// It returns ErrNotFound when the item is missing and ErrInvalidInput
	// for any other state.
	RetryOutbox(ctx context.Context, id ID) error
}
