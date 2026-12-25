package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// UpdateRunPreReview persists recomputed deterministic merge-risk and
// pre-merge check results for an existing run. It never touches findings,
// state or verdict, so a safe rerun cannot launder a review outcome.
func (s *Store) UpdateRunPreReview(ctx context.Context, runID store.ID, mergeRisk *review.MergeRisk, premergeChecks []review.PreMergeCheckResult) error {
	var mergeRiskJSON []byte
	var err error
	if mergeRisk != nil {
		if err := review.ValidateMergeRisk(mergeRisk); err != nil {
			return fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
		}
		mergeRiskJSON, err = json.Marshal(mergeRisk)
		if err != nil {
			return fmt.Errorf("marshal merge risk: %w", err)
		}
	}
	premergeChecksJSON, err := json.Marshal(premergeChecks)
	if err != nil {
		return fmt.Errorf("marshal premerge checks: %w", err)
	}
	if premergeChecks == nil {
		premergeChecksJSON = []byte("[]")
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE runs SET merge_risk=$1, premerge_checks=$2 WHERE id=$3`,
		mergeRiskJSON, premergeChecksJSON, runID)
	if err != nil {
		return fmt.Errorf("update run prereview: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("rows affected: %w", err)
	} else if n == 0 {
		return store.ErrNotFound
	}
	s.publishRunEvent(ctx, store.EventRunUpdated, runID)
	return nil
}

// IgnorePreMergeCheck upserts one durable ignore per run/check with the
// verified actor and returns the stored record. The actor comes from the
// auth context, never a request body.
func (s *Store) IgnorePreMergeCheck(ctx context.Context, ignore *store.PreMergeCheckIgnore) (*store.PreMergeCheckIgnore, error) {
	if err := ignore.Validate(); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO premerge_check_ignores (run_id, check_id, actor, actor_id, reason, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6)
		 ON CONFLICT (run_id, check_id) DO UPDATE SET actor=$3, actor_id=$4, reason=$5, created_at=$6`,
		string(ignore.RunID), ignore.CheckID, ignore.Actor, store.NullableActorID(ctx), ignore.Reason, now)
	if err != nil {
		return nil, fmt.Errorf("ignore premerge check: %w", err)
	}
	stored := *ignore
	stored.ActorID = store.ActorIDFromContext(ctx)
	stored.CreatedAt = now
	s.publishRunEvent(ctx, store.EventRunUpdated, ignore.RunID)
	return &stored, nil
}

// ListPreMergeCheckIgnores returns the durable ignores recorded for one
// run, ordered by check ID.
func (s *Store) ListPreMergeCheckIgnores(ctx context.Context, runID store.ID) ([]*store.PreMergeCheckIgnore, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT run_id, check_id, actor, actor_id, reason, created_at FROM premerge_check_ignores WHERE run_id=$1 ORDER BY check_id`,
		string(runID))
	if err != nil {
		return nil, fmt.Errorf("list premerge check ignores: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.PreMergeCheckIgnore
	for rows.Next() {
		ig := &store.PreMergeCheckIgnore{}
		var actorID *string
		if err := rows.Scan(&ig.RunID, &ig.CheckID, &ig.Actor, &actorID, &ig.Reason, &ig.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan premerge check ignore: %w", err)
		}
		if actorID != nil {
			ig.ActorID = store.ID(*actorID)
		}
		out = append(out, ig)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate premerge check ignores: %w", err)
	}
	return out, nil
}
