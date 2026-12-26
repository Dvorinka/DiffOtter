package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

// Deliveries

func (s *Store) RecordDelivery(ctx context.Context, d *store.Delivery) (bool, error) {
	d.ID = store.NewID("d")
	d.CreatedAt = time.Now().UTC()
	if d.Forge == "" {
		d.Forge = store.ForgeGitHub
	}
	if err := d.Validate(); err != nil {
		return false, err
	}
	var newID string
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO deliveries (id, event, delivery_id, body, created_at, forge) VALUES ($1,$2,$3,$4,$5,$6)
		 ON CONFLICT (forge, delivery_id) DO NOTHING
		 RETURNING id`,
		d.ID, d.Event, d.DeliveryID, d.Body, d.CreatedAt, d.Forge).Scan(&newID)
	if err == sql.ErrNoRows {
		// delivery_id already present.
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("record delivery: %w", err)
	}
	return false, nil
}

const deliveryColumns = `id, event, delivery_id, body, created_at, work_state, attempts, claimed_at, next_attempt_at, last_error, forge`

const deliveryReturningColumns = `d.id, d.event, d.delivery_id, d.body, d.created_at, d.work_state, d.attempts, d.claimed_at, d.next_attempt_at, d.last_error, d.forge`

func scanDelivery(scan func(...any) error) (*store.Delivery, error) {
	d := &store.Delivery{}
	var claimedAt, nextAttemptAt sql.NullTime
	if err := scan(&d.ID, &d.Event, &d.DeliveryID, &d.Body, &d.CreatedAt, &d.WorkState, &d.Attempts, &claimedAt, &nextAttemptAt, &d.LastError, &d.Forge); err != nil {
		return nil, fmt.Errorf("scan delivery: %w", err)
	}
	if claimedAt.Valid {
		d.ClaimedAt = &claimedAt.Time
	}
	if nextAttemptAt.Valid {
		d.NextAttemptAt = &nextAttemptAt.Time
	}
	return d, nil
}

func (s *Store) ListDeliveries(ctx context.Context) ([]*store.Delivery, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+deliveryColumns+` FROM deliveries ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("list deliveries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Delivery
	for rows.Next() {
		d, err := scanDelivery(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deliveries: %w", err)
	}
	return out, nil
}

func (s *Store) GetDelivery(ctx context.Context, id store.ID) (*store.Delivery, error) {
	d, err := scanDelivery(s.db.QueryRowContext(ctx,
		`SELECT `+deliveryColumns+` FROM deliveries WHERE id=$1`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return d, nil
}

// ClaimDeliveries atomically marks expired claims that exhausted
// maxAttempts as dead, then claims up to limit pending deliveries that are
// due (or expired claims still under the attempt limit), oldest first.
// Every claim increments attempts as a fencing token. Concurrent claims skip
// each other's locked rows.
func (s *Store) ClaimDeliveries(ctx context.Context, limit, maxAttempts int, staleAfter time.Duration) ([]*store.Delivery, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("%w: claim limit must be positive", store.ErrInvalidInput)
	}
	if maxAttempts <= 0 {
		return nil, fmt.Errorf("%w: max attempts must be positive", store.ErrInvalidInput)
	}
	now := time.Now().UTC()
	cutoff := now.Add(-staleAfter)
	// One atomic statement: expire interrupted claims that exhausted their
	// attempts, then claim the oldest due or stale-still-reclaimable rows. The
	// data-modifying CTE executes even though the main statement does not read
	// it; the two row sets are disjoint by the attempts predicate. Each
	// candidate branch is index-ordered so LIMIT stops early instead of
	// scanning and sorting every pending row through a BitmapOr.
	rows, err := s.db.QueryContext(ctx,
		`WITH expired AS (
		   UPDATE deliveries
		      SET work_state='dead', last_error='claim expired after repeated interruption',
		          claimed_at=NULL, next_attempt_at=NULL
		    WHERE work_state='claimed' AND claimed_at < $2 AND attempts >= $3
		    RETURNING id
		 ), pending_candidates AS (
		   SELECT id, created_at FROM deliveries
		    WHERE work_state = 'pending'
		      AND (next_attempt_at IS NULL OR next_attempt_at <= $4)
		    ORDER BY created_at, id
		    LIMIT $1
		    FOR UPDATE SKIP LOCKED
		 ), claimed_candidates AS (
		   SELECT id, created_at FROM deliveries
		    WHERE work_state = 'claimed' AND claimed_at < $2 AND attempts < $3
		    ORDER BY created_at, id
		    LIMIT $1
		    FOR UPDATE SKIP LOCKED
		 ), candidate AS (
		   SELECT id, created_at FROM pending_candidates
		   UNION ALL
		   SELECT id, created_at FROM claimed_candidates
		   ORDER BY created_at, id
		   LIMIT $1
		 )
		 UPDATE deliveries d
		    SET work_state='claimed', attempts=d.attempts+1, claimed_at=$4, next_attempt_at=NULL
		   FROM candidate c
		  WHERE d.id = c.id
		 RETURNING `+deliveryReturningColumns, limit, cutoff, maxAttempts, now)
	if err != nil {
		return nil, fmt.Errorf("claim deliveries: %w", err)
	}
	var claimed []*store.Delivery
	for rows.Next() {
		d, err := scanDelivery(rows.Scan)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		claimed = append(claimed, d)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("iterate claimed deliveries: %w", err)
	}
	_ = rows.Close()
	// RETURNING order is unspecified; keep the documented oldest-first order.
	sort.Slice(claimed, func(i, j int) bool {
		if !claimed[i].CreatedAt.Equal(claimed[j].CreatedAt) {
			return claimed[i].CreatedAt.Before(claimed[j].CreatedAt)
		}
		return claimed[i].ID < claimed[j].ID
	})
	return claimed, nil
}

func (s *Store) MarkDeliveryDone(ctx context.Context, id store.ID, attempt int) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE deliveries
		 SET work_state='done', last_error='', claimed_at=NULL, next_attempt_at=NULL
		 WHERE id=$1 AND work_state='claimed' AND attempts=$2`, id, attempt)
	if err != nil {
		return fmt.Errorf("mark delivery done: %w", err)
	}
	return requireClaimRow(res)
}

func (s *Store) MarkDeliveryFailed(ctx context.Context, id store.ID, attempt int, cause string, maxAttempts int, retryDelay time.Duration) error {
	var nextAttempt any
	if retryDelay > 0 {
		nextAttempt = time.Now().UTC().Add(retryDelay)
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE deliveries
		 SET work_state = CASE WHEN attempts >= $4 THEN 'dead' ELSE 'pending' END,
		     last_error = $3, claimed_at = NULL,
		     next_attempt_at = CASE WHEN attempts >= $4 THEN NULL ELSE $5::timestamptz END
		 WHERE id = $1 AND work_state='claimed' AND attempts=$2`,
		id, attempt, cause, maxAttempts, nextAttempt)
	if err != nil {
		return fmt.Errorf("mark delivery failed: %w", err)
	}
	return requireClaimRow(res)
}

// RetryDelivery moves one dead delivery back to pending and resets its
// attempt counter so a later worker pass claims it as attempt one.
func (s *Store) RetryDelivery(ctx context.Context, deliveryID string) error {
	if strings.TrimSpace(deliveryID) == "" {
		return fmt.Errorf("%w: delivery ID is required", store.ErrInvalidInput)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin retry delivery: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var id store.ID
	var state string
	err = tx.QueryRowContext(ctx,
		`SELECT id, work_state FROM deliveries WHERE forge=$1 AND delivery_id=$2 FOR UPDATE`, store.ForgeFromContext(ctx), deliveryID).Scan(&id, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lookup delivery: %w", err)
	}
	if state != string(store.WorkDead) {
		return fmt.Errorf("%w: delivery %s is %s, want dead", store.ErrInvalidInput, deliveryID, state)
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE deliveries
		 SET work_state='pending', attempts=0, claimed_at=NULL, next_attempt_at=NULL, last_error=''
		 WHERE id=$1 AND work_state='dead'`, id)
	if err != nil {
		return fmt.Errorf("retry delivery: %w", err)
	}
	if err := requireOneRow(res, "retried delivery"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit retry delivery: %w", err)
	}
	return nil
}

func requireClaimRow(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if n == 0 {
		return store.ErrClaimLost
	}
	return nil
}

func requireOneRow(res sql.Result, what string) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: %s not found", store.ErrNotFound, what)
	}
	return nil
}
