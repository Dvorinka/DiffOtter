package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

// R30-19 queue saved views persistence (migration 0028).

const queueViewColumns = `id, workspace_id, name, filters, created_by, actor_id, created_at`

func scanQueueView(scan func(...any) error) (*store.QueueSavedView, error) {
	v := &store.QueueSavedView{}
	var actorID sql.NullString
	var filters []byte
	if err := scan(&v.ID, &v.WorkspaceID, &v.Name, &filters, &v.CreatedBy, &actorID, &v.CreatedAt); err != nil {
		return nil, err
	}
	if actorID.Valid {
		v.ActorID = store.ID(actorID.String)
	}
	if err := json.Unmarshal(filters, &v.Filters); err != nil {
		return nil, fmt.Errorf("decode queue view filters: %w", err)
	}
	return v, nil
}

// ListQueueViews returns every saved view stored for one workspace, ordered
// by name ascending then ID ascending.
func (s *Store) ListQueueViews(ctx context.Context, workspaceID store.ID) ([]*store.QueueSavedView, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+queueViewColumns+` FROM queue_saved_views
		 WHERE workspace_id=$1
		 ORDER BY name, id`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list queue views: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.QueueSavedView
	for rows.Next() {
		v, err := scanQueueView(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan queue view: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate queue views: %w", err)
	}
	return out, nil
}

// CreateQueueView inserts one saved view and returns the stored row. The
// actor ID comes from the verified context, never from the view payload. A
// duplicate (workspace, name) pair returns store.ErrDuplicate; reaching the
// per-workspace view bound returns store.ErrInvalidInput.
func (s *Store) CreateQueueView(ctx context.Context, view *store.QueueSavedView) (*store.QueueSavedView, error) {
	if err := view.Validate(); err != nil {
		return nil, err
	}
	filters, err := json.Marshal(view.Filters)
	if err != nil {
		return nil, fmt.Errorf("encode queue view filters: %w", err)
	}
	if len(filters) > store.MaxQueueViewFiltersBytes {
		return nil, store.ErrInvalidInput
	}
	var count int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM queue_saved_views WHERE workspace_id=$1`, view.WorkspaceID).Scan(&count); err != nil {
		return nil, fmt.Errorf("count queue views: %w", err)
	}
	if count >= store.MaxQueueViewsPerWorkspace {
		return nil, store.ErrInvalidInput
	}
	view.ActorID = store.ActorIDFromContext(ctx)
	if view.CreatedAt.IsZero() {
		view.CreatedAt = time.Now().UTC()
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO queue_saved_views (id, workspace_id, name, filters, created_by, actor_id, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		view.ID, view.WorkspaceID, view.Name, filters, view.CreatedBy,
		store.NullableActorID(ctx), view.CreatedAt)
	if err != nil {
		return nil, mapDuplicateErr(err, "queue view name")
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+queueViewColumns+` FROM queue_saved_views WHERE id=$1`, view.ID)
	if err != nil {
		return nil, fmt.Errorf("read queue view: %w", err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return nil, store.ErrNotFound
	}
	return scanQueueView(rows.Scan)
}

// DeleteQueueView removes one saved view owned by the workspace, returning
// store.ErrNotFound when none exists.
func (s *Store) DeleteQueueView(ctx context.Context, workspaceID, viewID store.ID) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM queue_saved_views WHERE workspace_id=$1 AND id=$2`,
		workspaceID, viewID)
	if err != nil {
		return fmt.Errorf("delete queue view: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("delete queue view rows: %w", err)
	} else if n == 0 {
		return store.ErrNotFound
	}
	return nil
}
