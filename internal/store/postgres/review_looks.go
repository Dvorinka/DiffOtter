package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

const reviewLookColumns = `id, workspace_id, name, appearance, created_by, COALESCE(actor_id, ''), updated_at`

func scanReviewLook(scan func(...any) error) (*store.ReviewLook, error) {
	l := &store.ReviewLook{}
	var appearance []byte
	if err := scan(&l.ID, &l.WorkspaceID, &l.Name, &appearance, &l.CreatedBy, &l.ActorID, &l.UpdatedAt); err != nil {
		return nil, err
	}
	l.Appearance = appearance
	return l, nil
}

// ListReviewLooks returns the saved looks of one workspace ordered by name.
func (s *Store) ListReviewLooks(ctx context.Context, workspaceID store.ID) ([]*store.ReviewLook, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+reviewLookColumns+` FROM review_looks WHERE workspace_id=$1 ORDER BY name, id`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list review looks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.ReviewLook
	for rows.Next() {
		l, err := scanReviewLook(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan review look: %w", err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate review looks: %w", err)
	}
	return out, nil
}

// SaveReviewLook inserts a look or replaces the one with the same name. The
// actor comes from the verified context, never from the payload.
func (s *Store) SaveReviewLook(ctx context.Context, look *store.ReviewLook) (*store.ReviewLook, error) {
	if err := look.Validate(); err != nil {
		return nil, err
	}
	saved, err := scanReviewLook(s.db.QueryRowContext(ctx,
		`INSERT INTO review_looks (id, workspace_id, name, appearance, created_by, actor_id, updated_at)
		 SELECT $1, $2, $3, $4::jsonb, $5, $6, NOW()
		 WHERE EXISTS (SELECT 1 FROM review_looks WHERE workspace_id=$2 AND name=$3)
		    OR (SELECT count(*) FROM review_looks WHERE workspace_id=$2) < $7
		 ON CONFLICT (workspace_id, name) DO UPDATE
		 SET appearance=EXCLUDED.appearance, created_by=EXCLUDED.created_by, actor_id=EXCLUDED.actor_id, updated_at=NOW()
		 RETURNING `+reviewLookColumns,
		string(look.ID), string(look.WorkspaceID), look.Name, string(look.Appearance), look.CreatedBy, store.NullableActorID(ctx), store.MaxReviewLooksPerWorkspace).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrInvalidInput
	}
	if err != nil {
		return nil, fmt.Errorf("save review look: %w", err)
	}
	return saved, nil
}

// DeleteReviewLook removes one look owned by the workspace.
func (s *Store) DeleteReviewLook(ctx context.Context, workspaceID, lookID store.ID) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM review_looks WHERE workspace_id=$1 AND id=$2`, workspaceID, lookID)
	if err != nil {
		return fmt.Errorf("delete review look: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("delete review look rows: %w", err)
	} else if n == 0 {
		return store.ErrNotFound
	}
	return nil
}
