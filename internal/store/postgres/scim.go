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

var _ store.SCIMStore = (*Store)(nil)
var _ store.EffectiveMembershipStore = (*Store)(nil)

func scimNullString(value string) any {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return value
}

func (s *Store) GetPrincipalByExternalID(ctx context.Context, externalID string) (*store.Principal, error) {
	externalID = strings.TrimSpace(externalID)
	if externalID == "" {
		return nil, store.ErrNotFound
	}
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`SELECT `+principalColumns+` FROM principals WHERE external_id=$1`, externalID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get principal by external ID: %w", err)
	}
	return p, nil
}

func (s *Store) UpdatePrincipalSCIM(ctx context.Context, id store.ID, name, displayName, externalID string, revoked *bool) (*store.Principal, error) {
	name = strings.TrimSpace(name)
	if id == "" || name == "" {
		return nil, fmt.Errorf("%w: principal ID and name are required", store.ErrInvalidInput)
	}
	query := `UPDATE principals SET name=$2, display_name=$3, external_id=$4, updated_at=NOW()`
	args := []any{id, name, scimNullString(displayName), scimNullString(externalID)}
	if revoked != nil {
		query += `, revoked_at=CASE WHEN $5::boolean THEN COALESCE(revoked_at, NOW()) ELSE NULL END`
		args = append(args, *revoked)
	}
	query += ` WHERE id=$1 RETURNING ` + principalColumns
	p, err := scanPrincipal(s.db.QueryRowContext(ctx, query, args...).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update principal SCIM metadata: %w", mapDuplicateErr(err, "principal name or external ID already exists"))
	}
	return p, nil
}

func (s *Store) SetPrincipalRevoked(ctx context.Context, id store.ID, revoked bool) (*store.Principal, error) {
	query := `UPDATE principals SET revoked_at=NULL, updated_at=NOW() WHERE id=$1 RETURNING ` + principalColumns
	if revoked {
		query = `UPDATE principals SET revoked_at=COALESCE(revoked_at, NOW()), updated_at=NOW() WHERE id=$1 RETURNING ` + principalColumns
	}
	p, err := scanPrincipal(s.db.QueryRowContext(ctx, query, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("set principal revocation: %w", err)
	}
	return p, nil
}

const scimGroupColumns = `id, display_name, external_id, workspace_id, repository_id, capability, created_at, updated_at`

func scanSCIMGroup(scan func(...any) error) (*store.SCIMGroup, error) {
	g := &store.SCIMGroup{}
	var externalID, repositoryID sql.NullString
	if err := scan(&g.ID, &g.DisplayName, &externalID, &g.WorkspaceID, &repositoryID, &g.Capability, &g.CreatedAt, &g.UpdatedAt); err != nil {
		return nil, err
	}
	if externalID.Valid {
		g.ExternalID = externalID.String
	}
	if repositoryID.Valid {
		g.RepositoryID = store.ID(repositoryID.String)
	}
	return g, nil
}

func validateSCIMGroup(group *store.SCIMGroup) error {
	if group == nil || strings.TrimSpace(group.DisplayName) == "" || strings.TrimSpace(string(group.WorkspaceID)) == "" || !store.ValidMembershipCapability(group.Capability) {
		return fmt.Errorf("%w: group display name, workspace, and valid capability are required", store.ErrInvalidInput)
	}
	return nil
}

func (s *Store) CreateSCIMGroup(ctx context.Context, group *store.SCIMGroup, principalIDs []store.ID) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin SCIM group create: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := createSCIMGroup(ctx, tx, group); err != nil {
		return err
	}
	if err := setSCIMGroupMembers(ctx, tx, group.ID, principalIDs); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit SCIM group create: %w", err)
	}
	return nil
}

func createSCIMGroup(ctx context.Context, db rowQuerier, group *store.SCIMGroup) error {
	if err := validateSCIMGroup(group); err != nil {
		return err
	}
	if group.ID == "" {
		group.ID = store.NewID("sg_")
	}
	group.CreatedAt = time.Now().UTC()
	group.UpdatedAt = group.CreatedAt
	var repositoryID any
	if group.RepositoryID != "" {
		repositoryID = string(group.RepositoryID)
	}
	created, err := scanSCIMGroup(db.QueryRowContext(ctx,
		`INSERT INTO scim_groups (id, display_name, external_id, workspace_id, repository_id, capability, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+scimGroupColumns,
		group.ID, strings.TrimSpace(group.DisplayName), scimNullString(group.ExternalID), group.WorkspaceID, repositoryID, group.Capability, group.CreatedAt, group.UpdatedAt).Scan)
	if err != nil {
		return fmt.Errorf("create SCIM group: %w", mapDuplicateErr(err, "group display name or external ID already exists"))
	}
	*group = *created
	return nil
}

func (s *Store) GetSCIMGroup(ctx context.Context, id store.ID) (*store.SCIMGroup, error) {
	g, err := scanSCIMGroup(s.db.QueryRowContext(ctx,
		`SELECT `+scimGroupColumns+` FROM scim_groups WHERE id=$1`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get SCIM group: %w", err)
	}
	return g, nil
}

func (s *Store) GetSCIMGroupByName(ctx context.Context, displayName string) (*store.SCIMGroup, error) {
	g, err := scanSCIMGroup(s.db.QueryRowContext(ctx,
		`SELECT `+scimGroupColumns+` FROM scim_groups WHERE display_name=$1`, strings.TrimSpace(displayName)).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get SCIM group by name: %w", err)
	}
	return g, nil
}

func (s *Store) GetSCIMGroupByExternalID(ctx context.Context, externalID string) (*store.SCIMGroup, error) {
	externalID = strings.TrimSpace(externalID)
	if externalID == "" {
		return nil, store.ErrNotFound
	}
	g, err := scanSCIMGroup(s.db.QueryRowContext(ctx,
		`SELECT `+scimGroupColumns+` FROM scim_groups WHERE external_id=$1`, externalID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get SCIM group by external ID: %w", err)
	}
	return g, nil
}

func (s *Store) ListSCIMGroups(ctx context.Context) ([]*store.SCIMGroup, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+scimGroupColumns+` FROM scim_groups ORDER BY display_name, id`)
	if err != nil {
		return nil, fmt.Errorf("list SCIM groups: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.SCIMGroup, 0)
	for rows.Next() {
		g, err := scanSCIMGroup(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan SCIM group: %w", err)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate SCIM groups: %w", err)
	}
	return out, nil
}

func (s *Store) UpdateSCIMGroup(ctx context.Context, group *store.SCIMGroup, principalIDs []store.ID) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin SCIM group update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := updateSCIMGroup(ctx, tx, group); err != nil {
		return err
	}
	if err := setSCIMGroupMembers(ctx, tx, group.ID, principalIDs); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit SCIM group update: %w", err)
	}
	return nil
}

func updateSCIMGroup(ctx context.Context, db rowQuerier, group *store.SCIMGroup) error {
	if err := validateSCIMGroup(group); err != nil {
		return err
	}
	if group.ID == "" {
		return fmt.Errorf("%w: group ID is required", store.ErrInvalidInput)
	}
	var repositoryID any
	if group.RepositoryID != "" {
		repositoryID = string(group.RepositoryID)
	}
	updated, err := scanSCIMGroup(db.QueryRowContext(ctx,
		`UPDATE scim_groups SET display_name=$2, external_id=$3, workspace_id=$4, repository_id=$5, capability=$6, updated_at=NOW()
		 WHERE id=$1 RETURNING `+scimGroupColumns,
		group.ID, strings.TrimSpace(group.DisplayName), scimNullString(group.ExternalID), group.WorkspaceID, repositoryID, group.Capability).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("update SCIM group: %w", mapDuplicateErr(err, "group display name or external ID already exists"))
	}
	*group = *updated
	return nil
}

func (s *Store) DeleteSCIMGroup(ctx context.Context, id store.ID) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM scim_groups WHERE id=$1`, id)
	if err != nil {
		return fmt.Errorf("delete SCIM group: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("SCIM group rows affected: %w", err)
	} else if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) SetSCIMGroupMembers(ctx context.Context, groupID store.ID, principalIDs []store.ID) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin SCIM group membership update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := setSCIMGroupMembers(ctx, tx, groupID, principalIDs); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit SCIM group membership update: %w", err)
	}
	return nil
}

func setSCIMGroupMembers(ctx context.Context, db rowQuerier, groupID store.ID, principalIDs []store.ID) error {
	if groupID == "" {
		return fmt.Errorf("%w: group ID is required", store.ErrInvalidInput)
	}
	var exists int
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM scim_groups WHERE id=$1`, groupID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	} else if err != nil {
		return fmt.Errorf("check SCIM group: %w", err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM scim_group_members WHERE group_id=$1`, groupID); err != nil {
		return fmt.Errorf("clear SCIM group members: %w", err)
	}
	seen := make(map[store.ID]struct{}, len(principalIDs))
	for _, principalID := range principalIDs {
		if principalID == "" {
			return fmt.Errorf("%w: principal ID is required", store.ErrInvalidInput)
		}
		if _, ok := seen[principalID]; ok {
			continue
		}
		seen[principalID] = struct{}{}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO scim_group_members (group_id, principal_id) VALUES ($1,$2)`, groupID, principalID); err != nil {
			return fmt.Errorf("add SCIM group member: %w", err)
		}
	}
	return nil
}

const scimPrincipalColumns = `p.id, p.name, p.token_hash, p.oidc_issuer, p.oidc_subject, p.external_id, p.display_name, p.description, p.last_client, p.last_connected_at, p.created_at, p.updated_at, p.revoked_at`

func (s *Store) ListSCIMGroupMembers(ctx context.Context, groupID store.ID) ([]*store.Principal, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+scimPrincipalColumns+` FROM scim_group_members gm
		 JOIN principals p ON p.id=gm.principal_id
		 WHERE gm.group_id=$1 ORDER BY p.name, p.id`, groupID)
	if err != nil {
		return nil, fmt.Errorf("list SCIM group members: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.Principal, 0)
	for rows.Next() {
		p, err := scanPrincipal(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan SCIM group member: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate SCIM group members: %w", err)
	}
	return out, nil
}

func (s *Store) ListEffectiveMemberships(ctx context.Context, principalID store.ID) ([]*store.Membership, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, principal_id, workspace_id, repository_id, capability, created_at FROM (
			SELECT id, principal_id, workspace_id, repository_id, capability, created_at
			FROM memberships WHERE principal_id=$1
			UNION ALL
			SELECT 'scim:'||g.id||':'||gm.principal_id AS id, gm.principal_id,
				g.workspace_id, g.repository_id, g.capability, g.created_at
			FROM scim_group_members gm
			JOIN scim_groups g ON g.id=gm.group_id
			WHERE gm.principal_id=$1
		) effective
		 ORDER BY workspace_id, repository_id NULLS FIRST, capability, created_at, id`, principalID)
	if err != nil {
		return nil, fmt.Errorf("list effective memberships: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.Membership, 0)
	for rows.Next() {
		m, err := scanMembership(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan effective membership: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate effective memberships: %w", err)
	}
	return out, nil
}
