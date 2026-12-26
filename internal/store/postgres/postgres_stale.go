package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

// FinalizeStalePendingRuns atomically moves at most 100 pending runs older
// than olderThan to failed/unknown with explicit reasons. Superseded,
// canceled, completed and failed runs are never touched, and the conditional
// state='pending' update guarantees exactly one caller records the transition.
func (s *Store) FinalizeStalePendingRuns(ctx context.Context, olderThan time.Time, reasons []string) ([]store.StaleRunFinalization, error) {
	if len(reasons) == 0 {
		reasons = []string{"pending review expired before completion"}
	}
	reasonsJSON, err := json.Marshal(reasons)
	if err != nil {
		return nil, fmt.Errorf("marshal stale run reasons: %w", err)
	}
	rows, err := s.db.QueryContext(ctx,
		`WITH stale AS (
		   SELECT r.id
		     FROM runs r
		    WHERE r.state='pending' AND r.created_at < $1
		    ORDER BY r.created_at, r.id
		    LIMIT 100
		    FOR UPDATE SKIP LOCKED
		 )
		 UPDATE runs r
		    SET state='failed',
		        verdict='unknown',
		        completed_at=now(),
		        coverage='{"filesSeen":0,"filesAnalyzed":0,"skipped":[]}'::jsonb,
		        incomplete_reasons=$2
		   FROM stale s, snapshots sn, repositories repo
		  WHERE r.id=s.id AND r.state='pending'
		    AND r.snapshot_id=sn.id AND sn.repository_id=repo.id
		 RETURNING r.id, r.snapshot_id, repo.id, repo.workspace_id`,
		olderThan, reasonsJSON)
	if err != nil {
		return nil, fmt.Errorf("finalize stale pending runs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []store.StaleRunFinalization
	for rows.Next() {
		var item store.StaleRunFinalization
		if err := rows.Scan(&item.RunID, &item.SnapshotID, &item.RepositoryID, &item.WorkspaceID); err != nil {
			return nil, fmt.Errorf("scan stale run finalization: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stale run finalizations: %w", err)
	}
	_ = rows.Close()
	for _, item := range out {
		s.publishRunEvent(ctx, store.EventRunUpdated, item.RunID)
	}
	return out, nil
}

var _ store.PendingRunCleanupStore = (*Store)(nil)
