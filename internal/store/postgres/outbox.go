package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

const outboxColumns = `id, destination_id, destination_url, event_type, payload, payload_sha256, dedupe_key, state, attempts, claimed_at, next_attempt_at, last_error, created_at, delivered_at`

func scanOutboxItem(scan func(...any) error) (*store.OutboxItem, error) {
	item := &store.OutboxItem{}
	var payload []byte
	var claimedAt, nextAttemptAt, deliveredAt sql.NullTime
	if err := scan(&item.ID, &item.DestinationID, &item.DestinationURL, &item.EventType,
		&payload, &item.PayloadSHA256, &item.DedupeKey, &item.State, &item.Attempts,
		&claimedAt, &nextAttemptAt, &item.LastError, &item.CreatedAt, &deliveredAt); err != nil {
		return nil, err
	}
	item.Payload = payload
	if claimedAt.Valid {
		t := claimedAt.Time
		item.ClaimedAt = &t
	}
	if nextAttemptAt.Valid {
		t := nextAttemptAt.Time
		item.NextAttemptAt = &t
	}
	if deliveredAt.Valid {
		t := deliveredAt.Time
		item.DeliveredAt = &t
	}
	return item, nil
}

func validOutboxCandidate(item *store.OutboxItem) error {
	if item == nil {
		return fmt.Errorf("%w: outbox item is required", store.ErrInvalidInput)
	}
	if strings.TrimSpace(item.DestinationID) == "" || strings.TrimSpace(item.DestinationURL) == "" ||
		strings.TrimSpace(item.EventType) == "" || strings.TrimSpace(item.DedupeKey) == "" ||
		strings.TrimSpace(item.PayloadSHA256) == "" {
		return fmt.Errorf("%w: invalid outbox item", store.ErrInvalidInput)
	}
	if len(item.Payload) == 0 || len(item.Payload) > store.MaxOutboxPayloadBytes {
		return fmt.Errorf("%w: outbox payload is %d bytes (limit %d)", store.ErrInvalidInput, len(item.Payload), store.MaxOutboxPayloadBytes)
	}
	if len(item.LastError) > store.MaxOutboxErrorBytes {
		return fmt.Errorf("%w: outbox last_error is %d bytes (limit %d)", store.ErrInvalidInput, len(item.LastError), store.MaxOutboxErrorBytes)
	}
	return nil
}

// EnqueueOutbox inserts one pending item, returning the existing row when
// the dedupe key is already present so retried enqueues never duplicate a
// delivery.
func (s *Store) EnqueueOutbox(ctx context.Context, item *store.OutboxItem) (*store.OutboxItem, error) {
	if err := validOutboxCandidate(item); err != nil {
		return nil, err
	}
	id := item.ID
	if id == "" {
		id = store.NewID("ob")
	}
	now := time.Now().UTC()
	row := s.db.QueryRowContext(ctx,
		`INSERT INTO webhook_outbox (id, destination_id, destination_url, event_type, payload, payload_sha256, dedupe_key, state, attempts, claimed_at, next_attempt_at, last_error, created_at, delivered_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,'pending',0,NULL,NULL,'',$8,NULL)
		 ON CONFLICT (dedupe_key) DO NOTHING
		 RETURNING `+outboxColumns,
		id, item.DestinationID, item.DestinationURL, item.EventType, []byte(item.Payload),
		item.PayloadSHA256, item.DedupeKey, now)
	inserted, err := scanOutboxItem(row.Scan)
	if err == nil {
		return inserted, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("enqueue outbox item: %w", err)
	}
	existing, err := scanOutboxItem(s.db.QueryRowContext(ctx,
		`SELECT `+outboxColumns+` FROM webhook_outbox WHERE dedupe_key=$1`, item.DedupeKey).Scan)
	if err != nil {
		return nil, fmt.Errorf("lookup existing outbox item: %w", err)
	}
	return existing, nil
}

// ListOutbox returns the most recent items newest first, bounded to limit.
func (s *Store) ListOutbox(ctx context.Context, limit int) ([]*store.OutboxItem, error) {
	if limit <= 0 || limit > 500 {
		return nil, fmt.Errorf("%w: outbox list limit must be between 1 and 500", store.ErrInvalidInput)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+outboxColumns+` FROM webhook_outbox ORDER BY created_at DESC, id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list outbox items: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var items []*store.OutboxItem
	for rows.Next() {
		item, err := scanOutboxItem(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan outbox item: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate outbox items: %w", err)
	}
	return items, nil
}

// ClaimOutbox mirrors ClaimDeliveries: expired claims at the attempt limit
// become dead, then due pending items (never claimed, backed off and due, or
// claims expired after staleAfter under the limit) are claimed one lease at
// a time with attempts incremented as the fencing token.
func (s *Store) ClaimOutbox(ctx context.Context, limit, maxAttempts int, staleAfter time.Duration) ([]*store.OutboxItem, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("%w: claim limit must be positive", store.ErrInvalidInput)
	}
	if maxAttempts <= 0 {
		return nil, fmt.Errorf("%w: max attempts must be positive", store.ErrInvalidInput)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin outbox claim: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC()
	cutoff := now.Add(-staleAfter)
	if _, err := tx.ExecContext(ctx,
		`UPDATE webhook_outbox
		 SET state='dead', last_error='claim expired after repeated interruption',
		     claimed_at=NULL, next_attempt_at=NULL
		 WHERE state='pending' AND claimed_at IS NOT NULL AND claimed_at < $1 AND attempts >= $2`,
		cutoff, maxAttempts); err != nil {
		return nil, fmt.Errorf("expire interrupted outbox claims: %w", err)
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT `+outboxColumns+` FROM webhook_outbox
		 WHERE state='pending'
		   AND (next_attempt_at IS NULL OR next_attempt_at <= $2)
		   AND (claimed_at IS NULL OR claimed_at < $3)
		 ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT $1`, limit, now, cutoff)
	if err != nil {
		return nil, fmt.Errorf("claim outbox items: %w", err)
	}
	var claimed []*store.OutboxItem
	for rows.Next() {
		item, err := scanOutboxItem(rows.Scan)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		claimed = append(claimed, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("iterate claimed outbox items: %w", err)
	}
	_ = rows.Close()
	for _, item := range claimed {
		if item.Attempts >= maxAttempts {
			// A pending item already at the limit (for example after a
			// retry reset raced a claim) goes dead instead of being
			// delivered beyond the bounded attempt budget.
			if _, err := tx.ExecContext(ctx,
				`UPDATE webhook_outbox SET state='dead', last_error='attempt limit reached before claim', claimed_at=NULL, next_attempt_at=NULL
				 WHERE id=$1 AND state='pending'`, item.ID); err != nil {
				return nil, fmt.Errorf("dead-letter exhausted outbox item: %w", err)
			}
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE webhook_outbox SET attempts=attempts+1, claimed_at=$2, next_attempt_at=NULL WHERE id=$1 AND state='pending'`,
			item.ID, now); err != nil {
			return nil, fmt.Errorf("mark outbox item claimed: %w", err)
		}
		item.Attempts++
		claimedAt := now
		item.ClaimedAt = &claimedAt
		item.NextAttemptAt = nil
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit outbox claim: %w", err)
	}
	var owned []*store.OutboxItem
	for _, item := range claimed {
		if item.ClaimedAt != nil {
			owned = append(owned, item)
		}
	}
	return owned, nil
}

// FinishOutboxDelivered records delivery fencing on the claim attempt.
func (s *Store) FinishOutboxDelivered(ctx context.Context, id store.ID, attempt int) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE webhook_outbox
		 SET state='delivered', delivered_at=$3, claimed_at=NULL, next_attempt_at=NULL, last_error=''
		 WHERE id=$1 AND state='pending' AND attempts=$2`, id, attempt, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("finish outbox delivered: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return store.ErrClaimLost
	}
	return nil
}

// FinishOutboxFailed returns the item to pending with a retry delay, or to
// dead when the attempt reached maxAttempts (definite failures pass
// maxAttempts <= attempt). Fenced on the claim attempt.
func (s *Store) FinishOutboxFailed(ctx context.Context, id store.ID, attempt int, cause string, maxAttempts int, retryDelay time.Duration) error {
	if len(cause) > store.MaxOutboxErrorBytes {
		cause = cause[:store.MaxOutboxErrorBytes]
	}
	now := time.Now().UTC()
	var res sql.Result
	var err error
	if attempt >= maxAttempts {
		res, err = s.db.ExecContext(ctx,
			`UPDATE webhook_outbox
			 SET state='dead', last_error=$3, claimed_at=NULL, next_attempt_at=NULL
			 WHERE id=$1 AND state='pending' AND attempts=$2`, id, attempt, cause)
	} else {
		next := now.Add(retryDelay)
		res, err = s.db.ExecContext(ctx,
			`UPDATE webhook_outbox
			 SET state='pending', last_error=$3, claimed_at=NULL, next_attempt_at=$4
			 WHERE id=$1 AND state='pending' AND attempts=$2`, id, attempt, cause, next)
	}
	if err != nil {
		return fmt.Errorf("finish outbox failed: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return store.ErrClaimLost
	}
	return nil
}

// RetryOutbox moves one dead item back to pending with attempts reset,
// mirroring RetryDelivery.
func (s *Store) RetryOutbox(ctx context.Context, id store.ID) error {
	if strings.TrimSpace(string(id)) == "" {
		return fmt.Errorf("%w: outbox item ID is required", store.ErrInvalidInput)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin retry outbox: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var state string
	err = tx.QueryRowContext(ctx,
		`SELECT state FROM webhook_outbox WHERE id=$1 FOR UPDATE`, id).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lookup outbox item: %w", err)
	}
	if state != store.OutboxStateDead {
		return fmt.Errorf("%w: outbox item %s is %s, want dead", store.ErrInvalidInput, id, state)
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE webhook_outbox
		 SET state='pending', attempts=0, claimed_at=NULL, next_attempt_at=NULL, last_error=''
		 WHERE id=$1 AND state='dead'`, id)
	if err != nil {
		return fmt.Errorf("retry outbox item: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return store.ErrClaimLost
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit retry outbox: %w", err)
	}
	return nil
}
