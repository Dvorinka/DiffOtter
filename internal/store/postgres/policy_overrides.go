package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

const policyOverrideColumns = `workspace_id, repository_id, policy, updated_by, actor_id, updated_at`

func scanPolicyOverride(scan func(...any) error) (*store.PolicyOverride, error) {
	o := &store.PolicyOverride{}
	var repositoryID, actorID sql.NullString
	var policy []byte
	if err := scan(&o.WorkspaceID, &repositoryID, &policy, &o.UpdatedBy, &actorID, &o.UpdatedAt); err != nil {
		return nil, err
	}
	if repositoryID.Valid {
		o.RepositoryID = store.ID(repositoryID.String)
	}
	if actorID.Valid {
		o.ActorID = store.ID(actorID.String)
	}
	o.Policy = policy
	return o, nil
}

// nullableRepositoryID converts an empty repository ID to SQL NULL so the
// workspace-scoped partial unique index applies.
func nullableRepositoryID(id store.ID) any {
	if id == "" {
		return nil
	}
	return string(id)
}

// GetPolicyOverride returns the override for one scope (empty repositoryID
// selects the workspace scope), or store.ErrNotFound.
func (s *Store) GetPolicyOverride(ctx context.Context, workspaceID, repositoryID store.ID) (*store.PolicyOverride, error) {
	o, err := scanPolicyOverride(s.db.QueryRowContext(ctx,
		`SELECT `+policyOverrideColumns+` FROM policy_overrides
		 WHERE workspace_id=$1 AND repository_id IS NOT DISTINCT FROM $2`,
		workspaceID, nullableRepositoryID(repositoryID)).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get policy override: %w", err)
	}
	return o, nil
}

// SetPolicyOverride inserts or replaces the override for one scope and
// returns the stored row. The actor ID comes from the verified context, never
// from the override payload. Workspace-scoped and repository-scoped rows
// conflict on their respective partial unique indexes.
func (s *Store) SetPolicyOverride(ctx context.Context, override *store.PolicyOverride) (*store.PolicyOverride, error) {
	if err := override.Validate(); err != nil {
		return nil, err
	}
	override.ActorID = store.ActorIDFromContext(ctx)
	override.UpdatedAt = time.Now().UTC()
	var err error
	if override.RepositoryID == "" {
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO policy_overrides (workspace_id, repository_id, policy, updated_by, actor_id, updated_at)
			 VALUES ($1, NULL, $2, $3, $4, $5)
			 ON CONFLICT (workspace_id) WHERE repository_id IS NULL
			 DO UPDATE SET policy=EXCLUDED.policy, updated_by=EXCLUDED.updated_by, actor_id=EXCLUDED.actor_id, updated_at=EXCLUDED.updated_at`,
			override.WorkspaceID, override.Policy, override.UpdatedBy,
			store.NullableActorID(ctx), override.UpdatedAt)
	} else {
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO policy_overrides (workspace_id, repository_id, policy, updated_by, actor_id, updated_at)
			 VALUES ($1, $2, $3, $4, $5, $6)
			 ON CONFLICT (workspace_id, repository_id) WHERE repository_id IS NOT NULL
			 DO UPDATE SET policy=EXCLUDED.policy, updated_by=EXCLUDED.updated_by, actor_id=EXCLUDED.actor_id, updated_at=EXCLUDED.updated_at`,
			override.WorkspaceID, nullableRepositoryID(override.RepositoryID), override.Policy,
			override.UpdatedBy, store.NullableActorID(ctx), override.UpdatedAt)
	}
	if err != nil {
		return nil, fmt.Errorf("set policy override: %w", err)
	}
	return s.GetPolicyOverride(ctx, override.WorkspaceID, override.RepositoryID)
}

// DeletePolicyOverride removes the override for one scope, returning
// store.ErrNotFound when none exists.
func (s *Store) DeletePolicyOverride(ctx context.Context, workspaceID, repositoryID store.ID) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM policy_overrides WHERE workspace_id=$1 AND repository_id IS NOT DISTINCT FROM $2`,
		workspaceID, nullableRepositoryID(repositoryID))
	if err != nil {
		return fmt.Errorf("delete policy override: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("delete policy override rows: %w", err)
	} else if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// ListPolicyOverrides returns every override stored for one workspace,
// workspace scope first, then repository scopes ordered by repository ID.
func (s *Store) ListPolicyOverrides(ctx context.Context, workspaceID store.ID) ([]*store.PolicyOverride, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+policyOverrideColumns+` FROM policy_overrides
		 WHERE workspace_id=$1
		 ORDER BY (repository_id IS NOT NULL), repository_id`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list policy overrides: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.PolicyOverride
	for rows.Next() {
		o, err := scanPolicyOverride(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan policy override: %w", err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate policy overrides: %w", err)
	}
	return out, nil
}
