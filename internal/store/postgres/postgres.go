// Package postgres implements store.Store on top of Postgres using pgx's
// database/sql driver. The schema (internal/store/migrations/0001_initial.sql)
// must be applied to the target database before Open is used.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// Store is a Postgres-backed implementation of store.Store.
type Store struct {
	db  *sql.DB
	dsn string

	eventSinkMu   sync.RWMutex
	eventSink     store.EventSink
	notifyEvents  bool
	eventBatch    bool
	eventMu       sync.Mutex
	pendingEvents []store.ChangeEvent
}

// Open connects to Postgres using dsn (a standard postgres connection string)
// and returns a Store. The schema migrations must already be applied.
func Open(dsn string) (*Store, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetConnMaxIdleTime(5 * time.Minute)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping store: %w", err)
	}
	return &Store{db: db, dsn: dsn}, nil
}

// Close releases the Postgres connection pool.
func (s *Store) Close() error {
	return s.db.Close()
}

// Workspaces

func (s *Store) CreateWorkspace(ctx context.Context, w *store.Workspace) error {
	w.ID = store.NewID("w")
	w.CreatedAt = time.Now().UTC()
	if err := w.Validate(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO workspaces (id, name, created_at, retention_days) VALUES ($1, $2, $3, $4)`,
		w.ID, w.Name, w.CreatedAt, w.RetentionDays)
	if err != nil {
		return fmt.Errorf("create workspace: %w", err)
	}
	return nil
}

func (s *Store) GetWorkspace(ctx context.Context, id store.ID) (*store.Workspace, error) {
	w := &store.Workspace{}
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, created_at, retention_days FROM workspaces WHERE id=$1`, id).
		Scan(&w.ID, &w.Name, &w.CreatedAt, &w.RetentionDays)
	if err == sql.ErrNoRows {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get workspace: %w", err)
	}
	return w, nil
}

// SetWorkspaceRetention sets or clears (nil days) the per-workspace retention
// window and returns the updated workspace.
func (s *Store) SetWorkspaceRetention(ctx context.Context, id store.ID, days *int) (*store.Workspace, error) {
	if days != nil && (*days < store.MinRetentionDays || *days > store.MaxRetentionDays) {
		return nil, store.ErrInvalidInput
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE workspaces SET retention_days=$2 WHERE id=$1`, id, days)
	if err != nil {
		return nil, fmt.Errorf("set workspace retention: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, fmt.Errorf("set workspace retention rows: %w", err)
	} else if n == 0 {
		return nil, store.ErrNotFound
	}
	return s.GetWorkspace(ctx, id)
}

func (s *Store) ListWorkspaces(ctx context.Context) ([]*store.Workspace, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, created_at, retention_days FROM workspaces ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Workspace
	for rows.Next() {
		w := &store.Workspace{}
		if err := rows.Scan(&w.ID, &w.Name, &w.CreatedAt, &w.RetentionDays); err != nil {
			return nil, fmt.Errorf("scan workspace: %w", err)
		}
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workspaces: %w", err)
	}
	return out, nil
}

// FindWorkspace resolves a workspace by exact ID or name using a single query.
func (s *Store) FindWorkspace(ctx context.Context, idOrName string) (*store.Workspace, error) {
	w := &store.Workspace{}
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, created_at, retention_days FROM workspaces WHERE id=$1 OR name=$1 ORDER BY CASE WHEN id=$1 THEN 0 ELSE 1 END LIMIT 1`,
		idOrName).Scan(&w.ID, &w.Name, &w.CreatedAt, &w.RetentionDays)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find workspace: %w", err)
	}
	return w, nil
}

// SetRepositoryPublishEnabled toggles per-repository publishing opt-in.
func (s *Store) SetRepositoryPublishEnabled(ctx context.Context, repoID store.ID, enabled bool) (*store.Repository, error) {
	r, err := scanRepository(s.db.QueryRowContext(ctx,
		`UPDATE repositories SET publish_enabled=$1 WHERE id=$2 RETURNING `+repositoryColumns,
		enabled, repoID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("set repository publish enabled: %w", err)
	}
	return r, nil
}

const repositoryColumns = `id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state, publish_enabled, last_event_at, last_event_action, last_event_delivery_id, last_success_at, last_error, created_at, forge`

func scanRepository(scan func(...any) error) (*store.Repository, error) {
	r := &store.Repository{}
	var lastEventAt, lastSuccessAt sql.NullTime
	if err := scan(&r.ID, &r.WorkspaceID, &r.InstallationID, &r.ProviderRepository, &r.Owner, &r.Name, &r.FullName, &r.RepositorySelection, &r.AccessState, &r.PublishEnabled, &lastEventAt, &r.LastEventAction, &r.LastEventDeliveryID, &lastSuccessAt, &r.LastError, &r.CreatedAt, &r.Forge); err != nil {
		return nil, fmt.Errorf("scan repository: %w", err)
	}
	if lastEventAt.Valid {
		r.LastEventAt = &lastEventAt.Time
	}
	if lastSuccessAt.Valid {
		r.LastSuccessAt = &lastSuccessAt.Time
	}
	return r, nil
}

// Repositories

func (s *Store) CreateRepository(ctx context.Context, r *store.Repository) error {
	r.ID = store.NewID("r")
	r.CreatedAt = time.Now().UTC()
	if err := r.Validate(); err != nil {
		return err
	}
	if r.AccessState == "" {
		r.AccessState = store.RepositoryUnknown
	}
	if r.RepositorySelection == "" {
		r.RepositorySelection = "selected"
	}
	if r.Forge == "" {
		r.Forge = store.ForgeGitHub
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO repositories
		   (id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state, publish_enabled, last_event_at, last_event_action, last_event_delivery_id, last_success_at, last_error, created_at, forge)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		r.ID, r.WorkspaceID, r.InstallationID, r.ProviderRepository, r.Owner, r.Name, r.FullName, r.RepositorySelection, r.AccessState, r.PublishEnabled, r.LastEventAt, r.LastEventAction, r.LastEventDeliveryID, r.LastSuccessAt, r.LastError, r.CreatedAt, r.Forge)
	if err != nil {
		return fmt.Errorf("create repository: %w", err)
	}
	return nil
}

// UpsertRepository inserts or updates a repository keyed by its immutable
// forge ID and returns the stored row. On insert the caller may leave ID
// empty; on update the existing ID is preserved. Webhooks cannot opt into
// publishing or overwrite concurrent operator edits. Losing access revokes consent.
func (s *Store) UpsertRepository(ctx context.Context, r *store.Repository) (*store.Repository, error) {
	if r.AccessState == "" {
		r.AccessState = store.RepositoryUnknown
	}
	if r.RepositorySelection == "" {
		r.RepositorySelection = "selected"
	}
	if r.Forge == "" {
		r.Forge = store.ForgeGitHub
	}
	if r.ID == "" {
		r.ID = store.NewID("r")
	}
	now := time.Now().UTC()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	row := s.db.QueryRowContext(ctx,
		`INSERT INTO repositories
		   (id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state, publish_enabled, last_event_at, last_event_action, last_event_delivery_id, last_success_at, last_error, created_at, forge)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
		 ON CONFLICT (forge, installation_id, provider_repository_id) DO UPDATE SET
		   workspace_id = EXCLUDED.workspace_id,
		   owner = EXCLUDED.owner,
		   name = EXCLUDED.name,
		   full_name = EXCLUDED.full_name,
		   repository_selection = EXCLUDED.repository_selection,
		   access_state = EXCLUDED.access_state,
		   publish_enabled = repositories.publish_enabled AND repositories.access_state = 'active' AND EXCLUDED.access_state = 'active',
		   last_event_at = EXCLUDED.last_event_at,
		   last_event_action = EXCLUDED.last_event_action,
		   last_event_delivery_id = EXCLUDED.last_event_delivery_id,
		   last_success_at = EXCLUDED.last_success_at,
		   last_error = EXCLUDED.last_error
		 RETURNING `+repositoryColumns,
		r.ID, r.WorkspaceID, r.InstallationID, r.ProviderRepository, r.Owner, r.Name, r.FullName, r.RepositorySelection, r.AccessState, r.PublishEnabled, r.LastEventAt, r.LastEventAction, r.LastEventDeliveryID, r.LastSuccessAt, r.LastError, r.CreatedAt, r.Forge)
	stored, err := scanRepository(row.Scan)
	if err != nil {
		return nil, err
	}
	return stored, nil
}

func (s *Store) GetRepository(ctx context.Context, id store.ID) (*store.Repository, error) {
	r, err := scanRepository(s.db.QueryRowContext(ctx,
		`SELECT `+repositoryColumns+` FROM repositories WHERE id=$1`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Store) GetRepositoryByProvider(ctx context.Context, installationID int64, providerRepository store.ID) (*store.Repository, error) {
	r, err := scanRepository(s.db.QueryRowContext(ctx,
		`SELECT `+repositoryColumns+` FROM repositories WHERE forge=$1 AND installation_id=$2 AND provider_repository_id=$3`,
		store.ForgeFromContext(ctx), installationID, providerRepository).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

// FindRepository returns the repository matching owner and name. When several
// workspaces track the same owner/name the most recently created row wins.
func (s *Store) FindRepository(ctx context.Context, owner, name string) (*store.Repository, error) {
	r, err := scanRepository(s.db.QueryRowContext(ctx,
		`SELECT `+repositoryColumns+` FROM repositories WHERE owner=$1 AND name=$2 ORDER BY created_at DESC LIMIT 1`,
		owner, name).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Store) ListRepositories(ctx context.Context, workspaceID store.ID) ([]*store.Repository, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+repositoryColumns+` FROM repositories WHERE workspace_id=$1 ORDER BY created_at`,
		workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list repositories: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Repository
	for rows.Next() {
		r, err := scanRepository(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate repositories: %w", err)
	}
	return out, nil
}

func (s *Store) ListRepositoriesByInstallation(ctx context.Context, installationID int64) ([]*store.Repository, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+repositoryColumns+` FROM repositories WHERE forge=$1 AND installation_id=$2 ORDER BY created_at`,
		store.ForgeFromContext(ctx), installationID)
	if err != nil {
		return nil, fmt.Errorf("list repositories by installation: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Repository
	for rows.Next() {
		r, err := scanRepository(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate repositories by installation: %w", err)
	}
	return out, nil
}

// DeactivateRepositories marks every installation repository not in keep
// inactive and cancels its pending runs. It returns the deactivated rows.
func (s *Store) DeactivateRepositories(ctx context.Context, installationID int64, keep map[store.ID]struct{}, action, deliveryID string) ([]*store.Repository, error) {
	repos, err := s.ListRepositoriesByInstallation(ctx, installationID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	deactivated := make([]*store.Repository, 0, len(repos))
	for _, r := range repos {
		if _, ok := keep[r.ProviderRepository]; ok {
			continue
		}
		if r.AccessState == store.RepositoryInactive {
			continue
		}
		if _, err := s.cancelPendingRunsForRepository(ctx, r.ID, action, deliveryID); err != nil {
			return deactivated, err
		}
		r.AccessState = store.RepositoryInactive
		r.LastEventAt = &now
		r.LastEventAction = action
		r.LastEventDeliveryID = deliveryID
		stored, err := s.UpsertRepository(ctx, r)
		if err != nil {
			return deactivated, err
		}
		deactivated = append(deactivated, stored)
	}
	return deactivated, nil
}

// CancelInstallationWork cancels pending runs and marks all repositories for
// the installation inactive. It returns the number of canceled runs.
func (s *Store) CancelInstallationWork(ctx context.Context, installationID int64, action, deliveryID string) (int, error) {
	repos, err := s.ListRepositoriesByInstallation(ctx, installationID)
	if err != nil {
		return 0, err
	}
	now := time.Now().UTC()
	canceled := 0
	for _, r := range repos {
		n, err := s.cancelPendingRunsForRepository(ctx, r.ID, action, deliveryID)
		if err != nil {
			return canceled, err
		}
		canceled += n
		r.AccessState = store.RepositoryInactive
		r.LastEventAt = &now
		r.LastEventAction = action
		r.LastEventDeliveryID = deliveryID
		if _, err := s.UpsertRepository(ctx, r); err != nil {
			return canceled, err
		}
	}
	return canceled, nil
}

func (s *Store) cancelPendingRunsForRepository(ctx context.Context, repositoryID store.ID, action, deliveryID string) (int, error) {
	snapshots, err := s.ListSnapshots(ctx, repositoryID)
	if err != nil {
		return 0, fmt.Errorf("list snapshots: %w", err)
	}
	canceled := 0
	for _, sn := range snapshots {
		runs, err := s.ListRunsBySnapshot(ctx, sn.ID)
		if err != nil {
			return canceled, fmt.Errorf("list runs: %w", err)
		}
		for _, r := range runs {
			if r.State != review.StatePending {
				continue
			}
			if _, err := s.db.ExecContext(ctx,
				`UPDATE runs SET state='canceled', verdict='unknown' WHERE id=$1 AND state='pending'`,
				r.ID); err != nil {
				return canceled, fmt.Errorf("cancel run %s: %w", r.ID, err)
			}
			canceled++
		}
	}
	return canceled, nil
}

// Installations

const installationColumns = `id, account_login, account_type, repository_selection, permissions, access_state, last_event_at, last_event_action, last_event_delivery_id, last_success_at, last_error, created_at, updated_at, forge`

func scanInstallation(scan func(...any) error) (*store.Installation, error) {
	i := &store.Installation{}
	var lastEventAt, lastSuccessAt sql.NullTime
	var permissions []byte
	if err := scan(&i.ID, &i.AccountLogin, &i.AccountType, &i.RepositorySelection, &permissions, &i.AccessState, &lastEventAt, &i.LastEventAction, &i.LastEventDeliveryID, &lastSuccessAt, &i.LastError, &i.CreatedAt, &i.UpdatedAt, &i.Forge); err != nil {
		return nil, fmt.Errorf("scan installation: %w", err)
	}
	if permissions != nil {
		if err := json.Unmarshal(permissions, &i.Permissions); err != nil {
			return nil, fmt.Errorf("unmarshal permissions: %w", err)
		}
	}
	if i.Permissions == nil {
		i.Permissions = map[string]string{}
	}
	if lastEventAt.Valid {
		i.LastEventAt = &lastEventAt.Time
	}
	if lastSuccessAt.Valid {
		i.LastSuccessAt = &lastSuccessAt.Time
	}
	return i, nil
}

func (s *Store) UpsertInstallation(ctx context.Context, i *store.Installation) error {
	if err := i.Validate(); err != nil {
		return err
	}
	if i.RepositorySelection == "" {
		i.RepositorySelection = "selected"
	}
	if i.AccessState == "" {
		i.AccessState = store.InstallationUnknown
	}
	if i.Forge == "" {
		i.Forge = store.ForgeGitHub
	}
	if i.Permissions == nil {
		i.Permissions = map[string]string{}
	}
	now := time.Now().UTC()
	if i.CreatedAt.IsZero() {
		i.CreatedAt = now
	}
	if i.UpdatedAt.IsZero() {
		i.UpdatedAt = now
	}
	permissions, err := json.Marshal(i.Permissions)
	if err != nil {
		return fmt.Errorf("marshal permissions: %w", err)
	}
	var lastEventAt, lastSuccessAt sql.NullTime
	if i.LastEventAt != nil {
		lastEventAt = sql.NullTime{Time: *i.LastEventAt, Valid: true}
	}
	if i.LastSuccessAt != nil {
		lastSuccessAt = sql.NullTime{Time: *i.LastSuccessAt, Valid: true}
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO installations
		   (id, account_login, account_type, repository_selection, permissions, access_state, last_event_at, last_event_action, last_event_delivery_id, last_success_at, last_error, created_at, updated_at, forge)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		 ON CONFLICT (forge, id) DO UPDATE SET
		   account_login = EXCLUDED.account_login,
		   account_type = EXCLUDED.account_type,
		   repository_selection = EXCLUDED.repository_selection,
		   permissions = EXCLUDED.permissions,
		   access_state = EXCLUDED.access_state,
		   last_event_at = EXCLUDED.last_event_at,
		   last_event_action = EXCLUDED.last_event_action,
		   last_event_delivery_id = EXCLUDED.last_event_delivery_id,
		   last_success_at = EXCLUDED.last_success_at,
		   last_error = EXCLUDED.last_error,
		   updated_at = NOW()`,
		i.ID, i.AccountLogin, i.AccountType, i.RepositorySelection, permissions, i.AccessState, lastEventAt, i.LastEventAction, i.LastEventDeliveryID, lastSuccessAt, i.LastError, i.CreatedAt, i.UpdatedAt, i.Forge)
	if err != nil {
		return fmt.Errorf("upsert installation: %w", err)
	}
	return nil
}

func (s *Store) GetInstallation(ctx context.Context, id int64) (*store.Installation, error) {
	i, err := scanInstallation(s.db.QueryRowContext(ctx,
		`SELECT `+installationColumns+` FROM installations WHERE forge=$1 AND id=$2`, store.ForgeFromContext(ctx), id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return i, nil
}

func (s *Store) ListInstallations(ctx context.Context) ([]*store.Installation, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+installationColumns+` FROM installations ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list installations: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Installation
	for rows.Next() {
		i, err := scanInstallation(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate installations: %w", err)
	}
	return out, nil
}

// Progress records the last event and either advances last_success_at
// (success) or sets last_error without advancing success (failure).
func (s *Store) RecordRepositoryProgress(ctx context.Context, repositoryID store.ID, action, deliveryID string, success bool, cause string) error {
	now := time.Now().UTC()
	var lastSuccess sql.NullTime
	lastError := cause
	if success {
		lastSuccess = sql.NullTime{Time: now, Valid: true}
		lastError = ""
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE repositories
		 SET last_event_at=$1, last_event_action=$2, last_event_delivery_id=$3,
		     last_success_at=$4, last_error=$5
		 WHERE id=$6`,
		now, action, deliveryID, lastSuccess, lastError, repositoryID)
	if err != nil {
		return fmt.Errorf("record repository progress: %w", err)
	}
	return requireOneRow(res, "repository")
}

func (s *Store) RecordInstallationProgress(ctx context.Context, installationID int64, action, deliveryID string, success bool, cause string) error {
	now := time.Now().UTC()
	var lastSuccess sql.NullTime
	lastError := cause
	if success {
		lastSuccess = sql.NullTime{Time: now, Valid: true}
		lastError = ""
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE installations
		 SET last_event_at=$1, last_event_action=$2, last_event_delivery_id=$3,
		     last_success_at=$4, last_error=$5, updated_at=NOW()
		 WHERE forge=$6 AND id=$7`,
		now, action, deliveryID, lastSuccess, lastError, store.ForgeFromContext(ctx), installationID)
	if err != nil {
		return fmt.Errorf("record installation progress: %w", err)
	}
	return requireOneRow(res, "installation")
}

// RecordRepositoryEvent/RecordInstallationEvent update the last event
// without touching success or error state.
func (s *Store) RecordRepositoryEvent(ctx context.Context, repositoryID store.ID, action, deliveryID string) error {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx,
		`UPDATE repositories SET last_event_at=$1, last_event_action=$2, last_event_delivery_id=$3 WHERE id=$4`,
		now, action, deliveryID, repositoryID)
	if err != nil {
		return fmt.Errorf("record repository event: %w", err)
	}
	return requireOneRow(res, "repository")
}

func (s *Store) RecordInstallationEvent(ctx context.Context, installationID int64, action, deliveryID string) error {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx,
		`UPDATE installations SET last_event_at=$1, last_event_action=$2, last_event_delivery_id=$3, updated_at=NOW() WHERE forge=$4 AND id=$5`,
		now, action, deliveryID, store.ForgeFromContext(ctx), installationID)
	if err != nil {
		return fmt.Errorf("record installation event: %w", err)
	}
	return requireOneRow(res, "installation")
}
