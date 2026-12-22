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
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/migrations"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// Store is a Postgres-backed implementation of store.Store.
type Store struct {
	db *sql.DB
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
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping store: %w", err)
	}
	return &Store{db: db}, nil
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
		`INSERT INTO workspaces (id, name, created_at) VALUES ($1, $2, $3)`,
		w.ID, w.Name, w.CreatedAt)
	if err != nil {
		return fmt.Errorf("create workspace: %w", err)
	}
	return nil
}

func (s *Store) GetWorkspace(ctx context.Context, id store.ID) (*store.Workspace, error) {
	w := &store.Workspace{}
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, created_at FROM workspaces WHERE id=$1`, id).
		Scan(&w.ID, &w.Name, &w.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get workspace: %w", err)
	}
	return w, nil
}

func (s *Store) ListWorkspaces(ctx context.Context) ([]*store.Workspace, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, created_at FROM workspaces ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Workspace
	for rows.Next() {
		w := &store.Workspace{}
		if err := rows.Scan(&w.ID, &w.Name, &w.CreatedAt); err != nil {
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
		`SELECT id, name, created_at FROM workspaces WHERE id=$1 OR name=$1 ORDER BY CASE WHEN id=$1 THEN 0 ELSE 1 END LIMIT 1`,
		idOrName).Scan(&w.ID, &w.Name, &w.CreatedAt)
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

const repositoryColumns = `id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state, publish_enabled, last_event_at, last_event_action, last_event_delivery_id, last_success_at, last_error, created_at`

func scanRepository(scan func(...any) error) (*store.Repository, error) {
	r := &store.Repository{}
	var lastEventAt, lastSuccessAt sql.NullTime
	if err := scan(&r.ID, &r.WorkspaceID, &r.InstallationID, &r.ProviderRepository, &r.Owner, &r.Name, &r.FullName, &r.RepositorySelection, &r.AccessState, &r.PublishEnabled, &lastEventAt, &r.LastEventAction, &r.LastEventDeliveryID, &lastSuccessAt, &r.LastError, &r.CreatedAt); err != nil {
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
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO repositories
		   (id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state, publish_enabled, last_event_at, last_event_action, last_event_delivery_id, last_success_at, last_error, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		r.ID, r.WorkspaceID, r.InstallationID, r.ProviderRepository, r.Owner, r.Name, r.FullName, r.RepositorySelection, r.AccessState, r.PublishEnabled, r.LastEventAt, r.LastEventAction, r.LastEventDeliveryID, r.LastSuccessAt, r.LastError, r.CreatedAt)
	if err != nil {
		return fmt.Errorf("create repository: %w", err)
	}
	return nil
}

// UpsertRepository inserts or updates a repository keyed by its immutable
// forge ID and returns the stored row. On insert the caller may leave ID
// empty; on update the existing ID is preserved.
func (s *Store) UpsertRepository(ctx context.Context, r *store.Repository) (*store.Repository, error) {
	if r.AccessState == "" {
		r.AccessState = store.RepositoryUnknown
	}
	if r.RepositorySelection == "" {
		r.RepositorySelection = "selected"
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
		   (id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state, publish_enabled, last_event_at, last_event_action, last_event_delivery_id, last_success_at, last_error, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		 ON CONFLICT (installation_id, provider_repository_id) DO UPDATE SET
		   workspace_id = EXCLUDED.workspace_id,
		   owner = EXCLUDED.owner,
		   name = EXCLUDED.name,
		   full_name = EXCLUDED.full_name,
		   repository_selection = EXCLUDED.repository_selection,
		   access_state = EXCLUDED.access_state,
		   publish_enabled = EXCLUDED.publish_enabled,
		   last_event_at = EXCLUDED.last_event_at,
		   last_event_action = EXCLUDED.last_event_action,
		   last_event_delivery_id = EXCLUDED.last_event_delivery_id,
		   last_success_at = EXCLUDED.last_success_at,
		   last_error = EXCLUDED.last_error
		 RETURNING `+repositoryColumns,
		r.ID, r.WorkspaceID, r.InstallationID, r.ProviderRepository, r.Owner, r.Name, r.FullName, r.RepositorySelection, r.AccessState, r.PublishEnabled, r.LastEventAt, r.LastEventAction, r.LastEventDeliveryID, r.LastSuccessAt, r.LastError, r.CreatedAt)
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
		`SELECT `+repositoryColumns+` FROM repositories WHERE installation_id=$1 AND provider_repository_id=$2`,
		installationID, providerRepository).Scan)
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
		`SELECT `+repositoryColumns+` FROM repositories WHERE installation_id=$1 ORDER BY created_at`,
		installationID)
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

// Deliveries

func (s *Store) RecordDelivery(ctx context.Context, d *store.Delivery) (bool, error) {
	d.ID = store.NewID("d")
	d.CreatedAt = time.Now().UTC()
	if err := d.Validate(); err != nil {
		return false, err
	}
	var newID string
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO deliveries (id, event, delivery_id, body, created_at) VALUES ($1,$2,$3,$4,$5)
		 ON CONFLICT (delivery_id) DO NOTHING
		 RETURNING id`,
		d.ID, d.Event, d.DeliveryID, d.Body, d.CreatedAt).Scan(&newID)
	if err == sql.ErrNoRows {
		// delivery_id already present.
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("record delivery: %w", err)
	}
	return false, nil
}

const deliveryColumns = `id, event, delivery_id, body, created_at, work_state, attempts, claimed_at, last_error`

func scanDelivery(scan func(...any) error) (*store.Delivery, error) {
	d := &store.Delivery{}
	var claimedAt sql.NullTime
	if err := scan(&d.ID, &d.Event, &d.DeliveryID, &d.Body, &d.CreatedAt, &d.WorkState, &d.Attempts, &claimedAt, &d.LastError); err != nil {
		return nil, fmt.Errorf("scan delivery: %w", err)
	}
	if claimedAt.Valid {
		d.ClaimedAt = &claimedAt.Time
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

// ClaimDeliveries atomically claims pending deliveries plus claimed ones
// whose claim expired before the cutoff, oldest first. Concurrent claims
// skip each other's locked rows.
func (s *Store) ClaimDeliveries(ctx context.Context, limit int, staleAfter time.Duration) ([]*store.Delivery, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("%w: claim limit must be positive", store.ErrInvalidInput)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin claim: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	cutoff := time.Now().UTC().Add(-staleAfter)
	rows, err := tx.QueryContext(ctx,
		`SELECT `+deliveryColumns+` FROM deliveries
		 WHERE work_state = 'pending' OR (work_state = 'claimed' AND claimed_at < $2)
		 ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT $1`, limit, cutoff)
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
	now := time.Now().UTC()
	for _, d := range claimed {
		if _, err := tx.ExecContext(ctx,
			`UPDATE deliveries SET work_state='claimed', attempts=attempts+1, claimed_at=$2 WHERE id=$1`,
			d.ID, now); err != nil {
			return nil, fmt.Errorf("mark delivery claimed: %w", err)
		}
		d.WorkState = store.WorkClaimed
		d.Attempts++
		claimedAt := now
		d.ClaimedAt = &claimedAt
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit claim: %w", err)
	}
	return claimed, nil
}

func (s *Store) MarkDeliveryDone(ctx context.Context, id store.ID) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE deliveries SET work_state='done', last_error='' WHERE id=$1`, id)
	if err != nil {
		return fmt.Errorf("mark delivery done: %w", err)
	}
	return requireOneRow(res, "delivery")
}

func (s *Store) MarkDeliveryFailed(ctx context.Context, id store.ID, cause string, maxAttempts int) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE deliveries
		 SET work_state = CASE WHEN attempts >= $2 THEN 'dead' ELSE 'pending' END,
		     last_error = $3, claimed_at = NULL
		 WHERE id = $1`, id, maxAttempts, cause)
	if err != nil {
		return fmt.Errorf("mark delivery failed: %w", err)
	}
	return requireOneRow(res, "delivery")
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

// Installations

const installationColumns = `id, account_login, account_type, repository_selection, permissions, access_state, last_event_at, last_event_action, last_event_delivery_id, last_success_at, last_error, created_at, updated_at`

func scanInstallation(scan func(...any) error) (*store.Installation, error) {
	i := &store.Installation{}
	var lastEventAt, lastSuccessAt sql.NullTime
	var permissions []byte
	if err := scan(&i.ID, &i.AccountLogin, &i.AccountType, &i.RepositorySelection, &permissions, &i.AccessState, &lastEventAt, &i.LastEventAction, &i.LastEventDeliveryID, &lastSuccessAt, &i.LastError, &i.CreatedAt, &i.UpdatedAt); err != nil {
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
		   (id, account_login, account_type, repository_selection, permissions, access_state, last_event_at, last_event_action, last_event_delivery_id, last_success_at, last_error, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		 ON CONFLICT (id) DO UPDATE SET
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
		i.ID, i.AccountLogin, i.AccountType, i.RepositorySelection, permissions, i.AccessState, lastEventAt, i.LastEventAction, i.LastEventDeliveryID, lastSuccessAt, i.LastError, i.CreatedAt, i.UpdatedAt)
	if err != nil {
		return fmt.Errorf("upsert installation: %w", err)
	}
	return nil
}

func (s *Store) GetInstallation(ctx context.Context, id int64) (*store.Installation, error) {
	i, err := scanInstallation(s.db.QueryRowContext(ctx,
		`SELECT `+installationColumns+` FROM installations WHERE id=$1`, id).Scan)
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
		 WHERE id=$6`,
		now, action, deliveryID, lastSuccess, lastError, installationID)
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
		`UPDATE installations SET last_event_at=$1, last_event_action=$2, last_event_delivery_id=$3, updated_at=NOW() WHERE id=$4`,
		now, action, deliveryID, installationID)
	if err != nil {
		return fmt.Errorf("record installation event: %w", err)
	}
	return requireOneRow(res, "installation")
}

// Snapshots

const snapshotMetaColumns = `id, repository_id, pull_request_number, pr_title, pr_author, pr_url, base_ref, head_ref, issue_context, mode, base, head, patch_digest, complete, incomplete_reasons, created_at`
const snapshotFullColumns = `id, repository_id, pull_request_number, pr_title, pr_author, pr_url, base_ref, head_ref, issue_context, mode, base, head, patch_digest, patch, complete, incomplete_reasons, created_at`

func scanSnapshot(scan func(...any) error, withPatch bool) (*store.Snapshot, error) {
	sn := &store.Snapshot{}
	var reasons, issueRaw []byte
	var prNumber sql.NullInt64
	var err error
	if withPatch {
		err = scan(&sn.ID, &sn.RepositoryID, &prNumber, &sn.PRTitle, &sn.PRAuthor, &sn.PRURL, &sn.BaseRef, &sn.HeadRef, &issueRaw, &sn.Mode, &sn.Base, &sn.Head, &sn.PatchDigest, &sn.Patch, &sn.Complete, &reasons, &sn.CreatedAt)
	} else {
		err = scan(&sn.ID, &sn.RepositoryID, &prNumber, &sn.PRTitle, &sn.PRAuthor, &sn.PRURL, &sn.BaseRef, &sn.HeadRef, &issueRaw, &sn.Mode, &sn.Base, &sn.Head, &sn.PatchDigest, &sn.Complete, &reasons, &sn.CreatedAt)
	}
	if err != nil {
		return nil, err
	}
	sn.PullRequestNumber = prNumber.Int64
	if err := json.Unmarshal(reasons, &sn.IncompleteReasons); err != nil {
		return nil, fmt.Errorf("unmarshal incomplete reasons: %w", err)
	}
	if len(issueRaw) > 0 {
		if err := json.Unmarshal(issueRaw, &sn.IssueContext); err != nil {
			return nil, fmt.Errorf("unmarshal issue context: %w", err)
		}
	}
	return sn, nil
}

func marshalIssueContext(items []store.IssueRef) ([]byte, error) {
	if len(items) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(items)
}

func (s *Store) CreateSnapshot(ctx context.Context, sn *store.Snapshot) error {
	sn.ID = store.NewID("s")
	sn.CreatedAt = time.Now().UTC()
	if err := sn.Validate(); err != nil {
		return err
	}
	reasons, err := json.Marshal(sn.IncompleteReasons)
	if err != nil {
		return fmt.Errorf("marshal incomplete reasons: %w", err)
	}
	issueJSON, err := marshalIssueContext(sn.IssueContext)
	if err != nil {
		return fmt.Errorf("marshal issue context: %w", err)
	}
	var prNumber sql.NullInt64
	if sn.PullRequestNumber != 0 {
		prNumber = sql.NullInt64{Int64: sn.PullRequestNumber, Valid: true}
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO snapshots (id, repository_id, pull_request_number, pr_title, pr_author, pr_url, base_ref, head_ref, issue_context, mode, base, head, patch_digest, patch, complete, incomplete_reasons, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		sn.ID, sn.RepositoryID, prNumber, sn.PRTitle, sn.PRAuthor, sn.PRURL, sn.BaseRef, sn.HeadRef, issueJSON, sn.Mode, sn.Base, sn.Head, sn.PatchDigest, sn.Patch, sn.Complete, reasons, sn.CreatedAt)
	if err != nil {
		return fmt.Errorf("create snapshot: %w", err)
	}
	return nil
}

func (s *Store) UpdateSnapshot(ctx context.Context, sn *store.Snapshot) error {
	if err := sn.Validate(); err != nil {
		return err
	}
	reasons, err := json.Marshal(sn.IncompleteReasons)
	if err != nil {
		return fmt.Errorf("marshal incomplete reasons: %w", err)
	}
	issueJSON, err := marshalIssueContext(sn.IssueContext)
	if err != nil {
		return fmt.Errorf("marshal issue context: %w", err)
	}
	var prNumber sql.NullInt64
	if sn.PullRequestNumber != 0 {
		prNumber = sql.NullInt64{Int64: sn.PullRequestNumber, Valid: true}
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE snapshots SET pull_request_number=$1, pr_title=$2, pr_author=$3, pr_url=$4, base_ref=$5, head_ref=$6, issue_context=$7, mode=$8, base=$9, head=$10, patch_digest=$11, patch=$12, complete=$13, incomplete_reasons=$14 WHERE id=$15`,
		prNumber, sn.PRTitle, sn.PRAuthor, sn.PRURL, sn.BaseRef, sn.HeadRef, issueJSON, sn.Mode, sn.Base, sn.Head, sn.PatchDigest, sn.Patch, sn.Complete, reasons, sn.ID)
	if err != nil {
		return fmt.Errorf("update snapshot: %w", err)
	}
	return nil
}

func (s *Store) GetSnapshot(ctx context.Context, id store.ID) (*store.Snapshot, error) {
	sn, err := scanSnapshot(s.db.QueryRowContext(ctx,
		`SELECT `+snapshotFullColumns+` FROM snapshots WHERE id=$1`,
		id).Scan, true)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get snapshot: %w", err)
	}
	return sn, nil
}

func (s *Store) ListSnapshots(ctx context.Context, repositoryID store.ID) ([]*store.Snapshot, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+snapshotFullColumns+` FROM snapshots WHERE repository_id=$1 ORDER BY created_at`,
		repositoryID)
	if err != nil {
		return nil, fmt.Errorf("list snapshots: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Snapshot
	for rows.Next() {
		sn, err := scanSnapshot(rows.Scan, true)
		if err != nil {
			return nil, fmt.Errorf("scan snapshot: %w", err)
		}
		out = append(out, sn)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate snapshots: %w", err)
	}
	return out, nil
}

// ListSnapshotsMeta returns snapshot metadata for a repository without loading
// potentially large patch BYTEA payloads.
func (s *Store) ListSnapshotsMeta(ctx context.Context, repositoryID store.ID) ([]*store.Snapshot, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+snapshotMetaColumns+` FROM snapshots WHERE repository_id=$1 ORDER BY created_at`,
		repositoryID)
	if err != nil {
		return nil, fmt.Errorf("list snapshots meta: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Snapshot
	for rows.Next() {
		sn, err := scanSnapshot(rows.Scan, false)
		if err != nil {
			return nil, fmt.Errorf("scan snapshot meta: %w", err)
		}
		out = append(out, sn)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate snapshots meta: %w", err)
	}
	return out, nil
}

// PruneOldData removes terminal deliveries older than olderThan and clears raw
// patch bytes on superseded/canceled snapshots older than olderThan while
// preserving snapshot metadata, findings, and audit history.
func (s *Store) PruneOldData(ctx context.Context, olderThan time.Time, apply bool) (*store.PruneReport, error) {
	report := &store.PruneReport{DryRun: !apply, Cutoff: olderThan.UTC()}
	const patchFilter = `
		created_at < $1 AND patch IS NOT NULL AND EXISTS (
			SELECT 1 FROM (
				SELECT state FROM runs WHERE runs.snapshot_id = snapshots.id ORDER BY created_at DESC LIMIT 1
			) latest WHERE latest.state IN ('superseded', 'canceled')
		)`
	if !apply {
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM deliveries WHERE work_state IN ('done','dead') AND created_at < $1`,
			report.Cutoff).Scan(&report.DeliveriesCount); err != nil {
			return nil, fmt.Errorf("count prunable deliveries: %w", err)
		}
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM snapshots WHERE`+patchFilter,
			report.Cutoff).Scan(&report.PatchesCleared); err != nil {
			return nil, fmt.Errorf("count prunable patches: %w", err)
		}
		return report, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin prune: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	delRes, err := tx.ExecContext(ctx,
		`DELETE FROM deliveries WHERE work_state IN ('done','dead') AND created_at < $1`,
		report.Cutoff)
	if err != nil {
		return nil, fmt.Errorf("delete old deliveries: %w", err)
	}
	if report.DeliveriesCount, err = delRes.RowsAffected(); err != nil {
		return nil, fmt.Errorf("deliveries rows affected: %w", err)
	}
	patchRes, err := tx.ExecContext(ctx,
		`UPDATE snapshots SET patch = NULL WHERE`+patchFilter,
		report.Cutoff)
	if err != nil {
		return nil, fmt.Errorf("clear old patches: %w", err)
	}
	if report.PatchesCleared, err = patchRes.RowsAffected(); err != nil {
		return nil, fmt.Errorf("patches rows affected: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit prune: %w", err)
	}
	return report, nil
}

// DBStats reports applied/pending schema migrations and delivery queue counts.
func (s *Store) DBStats(ctx context.Context) (*store.DBStats, error) {
	stats := &store.DBStats{}
	files, err := migrations.Files()
	if err != nil {
		return nil, err
	}
	var hasLedger bool
	if err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema='public' AND table_name='diffotter_schema_migrations')`,
	).Scan(&hasLedger); err != nil {
		return nil, fmt.Errorf("check migrations table: %w", err)
	}
	if hasLedger {
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM diffotter_schema_migrations`).Scan(&stats.AppliedMigrations); err != nil {
			return nil, fmt.Errorf("count applied migrations: %w", err)
		}
	}
	if len(files) > stats.AppliedMigrations {
		stats.PendingMigrations = len(files) - stats.AppliedMigrations
	}
	if tableExists(ctx, s.db, "deliveries") {
		rows, err := s.db.QueryContext(ctx, `SELECT work_state, COUNT(*) FROM deliveries GROUP BY work_state`)
		if err != nil {
			return nil, fmt.Errorf("count deliveries by state: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var state string
			var count int
			if err := rows.Scan(&state, &count); err != nil {
				return nil, fmt.Errorf("scan delivery count: %w", err)
			}
			switch store.WorkState(state) {
			case store.WorkPending:
				stats.PendingDeliveries = count
			case store.WorkClaimed:
				stats.ClaimedDeliveries = count
			case store.WorkDead:
				stats.DeadDeliveries = count
			}
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("iterate delivery counts: %w", err)
		}
	}
	return stats, nil
}

// Runs

const runColumns = `id, snapshot_id, policy_revision, policy_source, state, verdict, coverage, incomplete_reasons, usage, created_at, completed_at`

func scanRun(scan func(...any) error) (*store.Run, error) {
	r := &store.Run{}
	var completedAt sql.NullTime
	var policySource string
	var coverageRaw, reasonsRaw, usageRaw []byte
	if err := scan(&r.ID, &r.SnapshotID, &r.PolicyRevision, &policySource, &r.State, &r.Verdict, &coverageRaw, &reasonsRaw, &usageRaw, &r.CreatedAt, &completedAt); err != nil {
		return nil, fmt.Errorf("scan run: %w", err)
	}
	r.PolicySource = policySource
	if len(coverageRaw) > 0 {
		var coverage review.Coverage
		if err := json.Unmarshal(coverageRaw, &coverage); err != nil {
			return nil, fmt.Errorf("unmarshal coverage: %w", err)
		}
		r.Coverage = &coverage
	}
	if len(reasonsRaw) > 0 {
		if err := json.Unmarshal(reasonsRaw, &r.IncompleteReasons); err != nil {
			return nil, fmt.Errorf("unmarshal incomplete reasons: %w", err)
		}
	}
	if len(usageRaw) > 0 {
		if err := json.Unmarshal(usageRaw, &r.Usage); err != nil {
			return nil, fmt.Errorf("unmarshal usage: %w", err)
		}
	}
	if completedAt.Valid {
		r.CompletedAt = &completedAt.Time
	}
	return r, nil
}

func marshalRunMeta(r *store.Run) (coverage, reasons, usage []byte, err error) {
	if r.Coverage != nil {
		coverage, err = json.Marshal(r.Coverage)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("marshal coverage: %w", err)
		}
	}
	if r.IncompleteReasons != nil {
		reasons, err = json.Marshal(r.IncompleteReasons)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("marshal incomplete reasons: %w", err)
		}
	}
	if r.Usage != nil {
		usage, err = json.Marshal(r.Usage)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("marshal usage: %w", err)
		}
	}
	return coverage, reasons, usage, nil
}

func (s *Store) CreateRun(ctx context.Context, r *store.Run) error {
	r.ID = store.NewID("run")
	r.CreatedAt = time.Now().UTC()
	if err := r.Validate(); err != nil {
		return err
	}
	coverage, reasons, usage, err := marshalRunMeta(r)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO runs (id, snapshot_id, policy_revision, policy_source, state, verdict, coverage, incomplete_reasons, usage, created_at, completed_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		r.ID, r.SnapshotID, r.PolicyRevision, r.PolicySource, r.State, r.Verdict, coverage, reasons, usage, r.CreatedAt, r.CompletedAt)
	if err != nil {
		return fmt.Errorf("create run: %w", err)
	}
	return nil
}

func (s *Store) GetRun(ctx context.Context, id store.ID) (*store.Run, error) {
	r, err := scanRun(s.db.QueryRowContext(ctx,
		`SELECT `+runColumns+` FROM runs WHERE id=$1`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Store) ListRunsBySnapshot(ctx context.Context, snapshotID store.ID) ([]*store.Run, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+runColumns+` FROM runs WHERE snapshot_id=$1 ORDER BY created_at`, snapshotID)
	if err != nil {
		return nil, fmt.Errorf("list runs by snapshot: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Run
	for rows.Next() {
		r, err := scanRun(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate runs: %w", err)
	}
	return out, nil
}

// CompleteRun replaces a pending run's findings and final metadata in one
// transaction. A run that is missing or no longer pending is an error and
// leaves stored findings untouched; re-executing a pending run (for
// example after a crash mid-write) replaces instead of duplicating.
func (s *Store) CompleteRun(ctx context.Context, runID store.ID, state review.State, verdict review.Verdict, coverage review.Coverage, incompleteReasons []string, findings []*store.Finding) error {
	coverageJSON, err := json.Marshal(coverage)
	if err != nil {
		return fmt.Errorf("marshal coverage: %w", err)
	}
	reasonsJSON, err := json.Marshal(incompleteReasons)
	if err != nil {
		return fmt.Errorf("marshal incomplete reasons: %w", err)
	}
	type prepared struct {
		finding  *store.Finding
		evidence []byte
	}
	prepped := make([]prepared, 0, len(findings))
	for _, f := range findings {
		f.RunID = runID
		f.ID = store.NewID("f")
		f.CreatedAt = time.Now().UTC()
		if err := f.Validate(); err != nil {
			return err
		}
		evidence, err := store.MarshalEvidence(f.Evidence)
		if err != nil {
			return fmt.Errorf("marshal evidence: %w", err)
		}
		prepped = append(prepped, prepared{f, evidence})
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin complete run: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx,
		`UPDATE runs SET state=$1, verdict=$2, completed_at=now(), coverage=$3, incomplete_reasons=$4
		 WHERE id=$5 AND state='pending'`,
		state, verdict, coverageJSON, reasonsJSON, runID)
	if err != nil {
		return fmt.Errorf("complete run: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("rows affected: %w", err)
	} else if n == 0 {
		return fmt.Errorf("%w: run %s is not pending", store.ErrInvalidInput, runID)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM findings WHERE run_id=$1`, runID); err != nil {
		return fmt.Errorf("clear findings: %w", err)
	}
	for _, p := range prepped {
		disposition := p.finding.Disposition
		if disposition == "" {
			disposition = store.DispositionOpen
		}
		version := p.finding.Version
		if version <= 0 {
			version = 1
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO findings (id, run_id, severity, category, message, evidence, suppressed, suppression_reason, disposition, disposition_note, disposition_by, disposition_at, version, created_at)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
			p.finding.ID, p.finding.RunID, p.finding.Severity, p.finding.Category, p.finding.Message, p.evidence, p.finding.Suppressed, p.finding.SuppressionReason, disposition, p.finding.DispositionNote, p.finding.DispositionBy, p.finding.DispositionAt, version, p.finding.CreatedAt); err != nil {
			return fmt.Errorf("record finding: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit complete run: %w", err)
	}
	return nil
}

func (s *Store) UpdateRunState(ctx context.Context, id store.ID, state review.State, verdict review.Verdict) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE runs SET state=$1, verdict=$2, completed_at=now() WHERE id=$3`,
		state, verdict, id)
	if err != nil {
		return fmt.Errorf("update run state: %w", err)
	}
	return nil
}

// Findings

const findingColumns = `id, run_id, severity, category, message, evidence, suppressed, suppression_reason, disposition, disposition_note, disposition_by, disposition_at, version, created_at`

func scanFinding(scan func(...any) error) (*store.Finding, error) {
	f := &store.Finding{}
	var evidence []byte
	var dispositionAt sql.NullTime
	if err := scan(&f.ID, &f.RunID, &f.Severity, &f.Category, &f.Message, &evidence, &f.Suppressed, &f.SuppressionReason, &f.Disposition, &f.DispositionNote, &f.DispositionBy, &dispositionAt, &f.Version, &f.CreatedAt); err != nil {
		return nil, fmt.Errorf("scan finding: %w", err)
	}
	ev, err := store.UnmarshalEvidence(evidence)
	if err != nil {
		return nil, fmt.Errorf("unmarshal evidence: %w", err)
	}
	f.Evidence = ev
	if dispositionAt.Valid {
		f.DispositionAt = &dispositionAt.Time
	}
	return f, nil
}

func (s *Store) RecordFinding(ctx context.Context, f *store.Finding) error {
	f.ID = store.NewID("f")
	f.CreatedAt = time.Now().UTC()
	if f.Disposition == "" {
		f.Disposition = store.DispositionOpen
	}
	if f.Version <= 0 {
		f.Version = 1
	}
	if err := f.Validate(); err != nil {
		return err
	}
	evidence, err := store.MarshalEvidence(f.Evidence)
	if err != nil {
		return fmt.Errorf("marshal evidence: %w", err)
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO findings (id, run_id, severity, category, message, evidence, suppressed, suppression_reason, disposition, disposition_note, disposition_by, disposition_at, version, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		f.ID, f.RunID, f.Severity, f.Category, f.Message, evidence, f.Suppressed, f.SuppressionReason, f.Disposition, f.DispositionNote, f.DispositionBy, f.DispositionAt, f.Version, f.CreatedAt)
	if err != nil {
		return fmt.Errorf("record finding: %w", err)
	}
	return nil
}

func (s *Store) ListFindings(ctx context.Context, runID store.ID) ([]*store.Finding, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+findingColumns+` FROM findings WHERE run_id=$1 ORDER BY created_at`,
		runID)
	if err != nil {
		return nil, fmt.Errorf("list findings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Finding
	for rows.Next() {
		f, err := scanFinding(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate findings: %w", err)
	}
	return out, nil
}

func (s *Store) GetFinding(ctx context.Context, id store.ID) (*store.Finding, error) {
	f, err := scanFinding(s.db.QueryRowContext(ctx,
		`SELECT `+findingColumns+` FROM findings WHERE id=$1`,
		id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

// UpdateFindingDisposition applies an optimistic-locked human disposition
// change and appends a finding_audits entry in the same transaction.
func (s *Store) UpdateFindingDisposition(ctx context.Context, id store.ID, expectedVersion int, disposition, note, actor string) (*store.Finding, error) {
	if !store.ValidDisposition(disposition) {
		return nil, fmt.Errorf("%w: unsupported disposition %q", store.ErrInvalidInput, disposition)
	}
	if actor == "" {
		actor = "reviewer"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin disposition update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	current, err := scanFinding(tx.QueryRowContext(ctx,
		`SELECT `+findingColumns+` FROM findings WHERE id=$1 FOR UPDATE`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if expectedVersion > 0 && current.Version != expectedVersion {
		return nil, fmt.Errorf("%w: finding version %d != expected %d", store.ErrConflict, current.Version, expectedVersion)
	}
	now := time.Now().UTC()
	nextVersion := current.Version + 1
	updated, err := scanFinding(tx.QueryRowContext(ctx,
		`UPDATE findings
		 SET disposition=$1, disposition_note=$2, disposition_by=$3, disposition_at=$4, version=$5
		 WHERE id=$6
		 RETURNING `+findingColumns,
		disposition, note, actor, now, nextVersion, id).Scan)
	if err != nil {
		return nil, err
	}
	auditID := store.NewID("fa")
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO finding_audits (id, finding_id, actor, previous_disposition, new_disposition, note, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		auditID, id, actor, current.Disposition, disposition, note, now); err != nil {
		return nil, fmt.Errorf("insert finding audit: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit disposition update: %w", err)
	}
	return updated, nil
}

func (s *Store) ListFindingAudits(ctx context.Context, findingID store.ID) ([]*store.FindingAudit, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, finding_id, actor, previous_disposition, new_disposition, note, created_at
		 FROM finding_audits WHERE finding_id=$1 ORDER BY created_at DESC`,
		findingID)
	if err != nil {
		return nil, fmt.Errorf("list finding audits: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.FindingAudit, 0)
	for rows.Next() {
		a := &store.FindingAudit{}
		if err := rows.Scan(&a.ID, &a.FindingID, &a.Actor, &a.PreviousDisposition, &a.NewDisposition, &a.Note, &a.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan finding audit: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate finding audits: %w", err)
	}
	return out, nil
}

func (s *Store) UpsertFileReview(ctx context.Context, fr *store.FileReview) (*store.FileReview, error) {
	if fr.SnapshotID == "" || fr.Path == "" {
		return nil, store.ErrInvalidInput
	}
	if fr.ID == "" {
		fr.ID = store.NewID("fr")
	}
	if fr.Reviewer == "" {
		fr.Reviewer = "reviewer"
	}
	now := time.Now().UTC()
	out := &store.FileReview{}
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO file_reviews (id, snapshot_id, path, content_digest, reviewed, reviewer, reviewed_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7)
		 ON CONFLICT (snapshot_id, path) DO UPDATE SET
		   content_digest = EXCLUDED.content_digest,
		   reviewed = EXCLUDED.reviewed,
		   reviewer = EXCLUDED.reviewer,
		   reviewed_at = EXCLUDED.reviewed_at
		 RETURNING id, snapshot_id, path, content_digest, reviewed, reviewer, reviewed_at`,
		fr.ID, fr.SnapshotID, fr.Path, fr.ContentDigest, fr.Reviewed, fr.Reviewer, now).
		Scan(&out.ID, &out.SnapshotID, &out.Path, &out.ContentDigest, &out.Reviewed, &out.Reviewer, &out.ReviewedAt)
	if err != nil {
		return nil, fmt.Errorf("upsert file review: %w", err)
	}
	return out, nil
}

func (s *Store) ListFileReviews(ctx context.Context, snapshotID store.ID) ([]*store.FileReview, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, snapshot_id, path, content_digest, reviewed, reviewer, reviewed_at
		 FROM file_reviews WHERE snapshot_id=$1 ORDER BY path`,
		snapshotID)
	if err != nil {
		return nil, fmt.Errorf("list file reviews: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.FileReview, 0)
	for rows.Next() {
		fr := &store.FileReview{}
		if err := rows.Scan(&fr.ID, &fr.SnapshotID, &fr.Path, &fr.ContentDigest, &fr.Reviewed, &fr.Reviewer, &fr.ReviewedAt); err != nil {
			return nil, fmt.Errorf("scan file review: %w", err)
		}
		out = append(out, fr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate file reviews: %w", err)
	}
	return out, nil
}

func (s *Store) CreateReviewNote(ctx context.Context, note *store.ReviewNote) (*store.ReviewNote, error) {
	if note.SnapshotID == "" || note.Path == "" || note.Body == "" || note.StartLine < 1 || note.EndLine < note.StartLine {
		return nil, store.ErrInvalidInput
	}
	if _, ok := note.Side.Valid(); !ok {
		return nil, store.ErrInvalidInput
	}
	if note.ID == "" {
		note.ID = store.NewID("rn")
	}
	if note.Author == "" {
		note.Author = "reviewer"
	}
	now := time.Now().UTC()
	out := &store.ReviewNote{}
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO review_notes (id, snapshot_id, path, side, start_line, end_line, author, body, resolved, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		 RETURNING id, snapshot_id, path, side, start_line, end_line, author, body, resolved, created_at, updated_at`,
		note.ID, note.SnapshotID, note.Path, note.Side, note.StartLine, note.EndLine, note.Author, note.Body, note.Resolved, now, now).
		Scan(&out.ID, &out.SnapshotID, &out.Path, &out.Side, &out.StartLine, &out.EndLine, &out.Author, &out.Body, &out.Resolved, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("create review note: %w", err)
	}
	return out, nil
}

func (s *Store) GetReviewNote(ctx context.Context, id store.ID) (*store.ReviewNote, error) {
	out := &store.ReviewNote{}
	err := s.db.QueryRowContext(ctx,
		`SELECT id, snapshot_id, path, side, start_line, end_line, author, body, resolved, created_at, updated_at
		 FROM review_notes WHERE id=$1`, id).
		Scan(&out.ID, &out.SnapshotID, &out.Path, &out.Side, &out.StartLine, &out.EndLine, &out.Author, &out.Body, &out.Resolved, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get review note: %w", err)
	}
	return out, nil
}

func (s *Store) UpdateReviewNote(ctx context.Context, id store.ID, body string, resolved bool) (*store.ReviewNote, error) {
	now := time.Now().UTC()
	out := &store.ReviewNote{}
	err := s.db.QueryRowContext(ctx,
		`UPDATE review_notes SET body=$1, resolved=$2, updated_at=$3 WHERE id=$4
		 RETURNING id, snapshot_id, path, side, start_line, end_line, author, body, resolved, created_at, updated_at`,
		body, resolved, now, id).
		Scan(&out.ID, &out.SnapshotID, &out.Path, &out.Side, &out.StartLine, &out.EndLine, &out.Author, &out.Body, &out.Resolved, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update review note: %w", err)
	}
	return out, nil
}

func (s *Store) ListReviewNotes(ctx context.Context, snapshotID store.ID) ([]*store.ReviewNote, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, snapshot_id, path, side, start_line, end_line, author, body, resolved, created_at, updated_at
		 FROM review_notes WHERE snapshot_id=$1 ORDER BY created_at`,
		snapshotID)
	if err != nil {
		return nil, fmt.Errorf("list review notes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.ReviewNote, 0)
	for rows.Next() {
		n := &store.ReviewNote{}
		if err := rows.Scan(&n.ID, &n.SnapshotID, &n.Path, &n.Side, &n.StartLine, &n.EndLine, &n.Author, &n.Body, &n.Resolved, &n.CreatedAt, &n.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan review note: %w", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate review notes: %w", err)
	}
	return out, nil
}

func (s *Store) CreatePublishIntent(ctx context.Context, intent *store.PublishIntent) (*store.PublishIntent, error) {
	if intent.RunID == "" || intent.SnapshotID == "" || intent.HeadSHA == "" || intent.Mode == "" || intent.State == "" {
		return nil, store.ErrInvalidInput
	}
	if intent.ID == "" {
		intent.ID = store.NewID("pi")
	}
	if intent.Actor == "" {
		intent.Actor = "operator"
	}
	now := time.Now().UTC()
	out := &store.PublishIntent{}
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO publish_intents (id, run_id, snapshot_id, head_sha, mode, state, summary_body, inline_count, actor, external_id, external_url, reconciled, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		 RETURNING id, run_id, snapshot_id, head_sha, mode, state, summary_body, inline_count, actor, external_id, external_url, reconciled, created_at, updated_at`,
		intent.ID, intent.RunID, intent.SnapshotID, intent.HeadSHA, intent.Mode, intent.State, intent.SummaryBody, intent.InlineCount, intent.Actor, intent.ExternalID, intent.ExternalURL, intent.Reconciled, now, now).
		Scan(&out.ID, &out.RunID, &out.SnapshotID, &out.HeadSHA, &out.Mode, &out.State, &out.SummaryBody, &out.InlineCount, &out.Actor, &out.ExternalID, &out.ExternalURL, &out.Reconciled, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("create publish intent: %w", err)
	}
	return out, nil
}

func (s *Store) ListPublishIntents(ctx context.Context, runID store.ID) ([]*store.PublishIntent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, run_id, snapshot_id, head_sha, mode, state, summary_body, inline_count, actor, external_id, external_url, reconciled, created_at, updated_at
		 FROM publish_intents WHERE run_id=$1 ORDER BY created_at DESC`,
		runID)
	if err != nil {
		return nil, fmt.Errorf("list publish intents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.PublishIntent, 0)
	for rows.Next() {
		pi := &store.PublishIntent{}
		if err := rows.Scan(&pi.ID, &pi.RunID, &pi.SnapshotID, &pi.HeadSHA, &pi.Mode, &pi.State, &pi.SummaryBody, &pi.InlineCount, &pi.Actor, &pi.ExternalID, &pi.ExternalURL, &pi.Reconciled, &pi.CreatedAt, &pi.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan publish intent: %w", err)
		}
		out = append(out, pi)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate publish intents: %w", err)
	}
	return out, nil
}

// UpdateRunUsage persists explicit token usage/cost metadata on a run.
func (s *Store) UpdateRunUsage(ctx context.Context, runID store.ID, usage *store.RunUsage) error {
	if usage == nil {
		return nil
	}
	raw, err := json.Marshal(usage)
	if err != nil {
		return fmt.Errorf("marshal run usage: %w", err)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE runs SET usage=$1 WHERE id=$2`, raw, runID)
	if err != nil {
		return fmt.Errorf("update run usage: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) CreateLearnedRule(ctx context.Context, rule *store.LearnedRule) (*store.LearnedRule, error) {
	if rule == nil || rule.WorkspaceID == "" || rule.Category == "" || rule.Reason == "" {
		return nil, store.ErrInvalidInput
	}
	if rule.ID == "" {
		rule.ID = store.NewID("lr_")
	}
	if rule.Status == "" {
		rule.Status = store.LearnedRuleProposed
	}
	if !store.ValidLearnedRuleStatus(rule.Status) {
		return nil, store.ErrInvalidInput
	}
	if rule.ProposedBy == "" {
		rule.ProposedBy = "reviewer"
	}
	var repoID sql.NullString
	if rule.RepositoryID != "" {
		repoID = sql.NullString{String: string(rule.RepositoryID), Valid: true}
	}
	now := time.Now().UTC()
	out := &store.LearnedRule{}
	var scannedRepo sql.NullString
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO learned_rules (id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		 RETURNING id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, created_at, updated_at`,
		rule.ID, rule.WorkspaceID, repoID, rule.Category, rule.PathPattern, rule.Reason, rule.Status, rule.SourceFindingID, rule.ProposedBy, rule.ReviewedBy, now, now).
		Scan(&out.ID, &out.WorkspaceID, &scannedRepo, &out.Category, &out.PathPattern, &out.Reason, &out.Status, &out.SourceFindingID, &out.ProposedBy, &out.ReviewedBy, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("create learned rule: %w", err)
	}
	if scannedRepo.Valid {
		out.RepositoryID = store.ID(scannedRepo.String)
	}
	return out, nil
}

func (s *Store) GetLearnedRule(ctx context.Context, id store.ID) (*store.LearnedRule, error) {
	out := &store.LearnedRule{}
	var scannedRepo sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, created_at, updated_at
		 FROM learned_rules WHERE id=$1`, id).
		Scan(&out.ID, &out.WorkspaceID, &scannedRepo, &out.Category, &out.PathPattern, &out.Reason, &out.Status, &out.SourceFindingID, &out.ProposedBy, &out.ReviewedBy, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get learned rule: %w", err)
	}
	if scannedRepo.Valid {
		out.RepositoryID = store.ID(scannedRepo.String)
	}
	return out, nil
}

func (s *Store) ListLearnedRules(ctx context.Context, workspaceID store.ID) ([]*store.LearnedRule, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, created_at, updated_at
		 FROM learned_rules WHERE ($1 = '' OR workspace_id = $1) ORDER BY created_at DESC`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list learned rules: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.LearnedRule, 0)
	for rows.Next() {
		lr := &store.LearnedRule{}
		var scannedRepo sql.NullString
		if err := rows.Scan(&lr.ID, &lr.WorkspaceID, &scannedRepo, &lr.Category, &lr.PathPattern, &lr.Reason, &lr.Status, &lr.SourceFindingID, &lr.ProposedBy, &lr.ReviewedBy, &lr.CreatedAt, &lr.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan learned rule: %w", err)
		}
		if scannedRepo.Valid {
			lr.RepositoryID = store.ID(scannedRepo.String)
		}
		out = append(out, lr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate learned rules: %w", err)
	}
	return out, nil
}

func (s *Store) UpdateLearnedRuleStatus(ctx context.Context, id store.ID, status, reviewedBy string) (*store.LearnedRule, error) {
	if !store.ValidLearnedRuleStatus(status) {
		return nil, store.ErrInvalidInput
	}
	if reviewedBy == "" {
		reviewedBy = "operator"
	}
	now := time.Now().UTC()
	out := &store.LearnedRule{}
	var scannedRepo sql.NullString
	err := s.db.QueryRowContext(ctx,
		`UPDATE learned_rules SET status=$1, reviewed_by=$2, updated_at=$3 WHERE id=$4
		 RETURNING id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, created_at, updated_at`,
		status, reviewedBy, now, id).
		Scan(&out.ID, &out.WorkspaceID, &scannedRepo, &out.Category, &out.PathPattern, &out.Reason, &out.Status, &out.SourceFindingID, &out.ProposedBy, &out.ReviewedBy, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update learned rule status: %w", err)
	}
	if scannedRepo.Valid {
		out.RepositoryID = store.ID(scannedRepo.String)
	}
	return out, nil
}

func idsToStrings(ids []store.ID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = string(id)
	}
	return out
}

// ListLatestRunsBySnapshots returns the newest run for each snapshot ID in one query.
func (s *Store) ListLatestRunsBySnapshots(ctx context.Context, snapshotIDs []store.ID) (map[store.ID]*store.Run, error) {
	out := make(map[store.ID]*store.Run, len(snapshotIDs))
	if len(snapshotIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT DISTINCT ON (snapshot_id) `+runColumns+`
		 FROM runs
		 WHERE snapshot_id = ANY($1::text[])
		 ORDER BY snapshot_id, created_at DESC`,
		idsToStrings(snapshotIDs))
	if err != nil {
		return nil, fmt.Errorf("list latest runs by snapshots: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		r, err := scanRun(rows.Scan)
		if err != nil {
			return nil, err
		}
		out[r.SnapshotID] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate latest runs by snapshots: %w", err)
	}
	return out, nil
}

// ListFindingsByRuns returns findings grouped by run ID in one query.
func (s *Store) ListFindingsByRuns(ctx context.Context, runIDs []store.ID) (map[store.ID][]*store.Finding, error) {
	out := make(map[store.ID][]*store.Finding, len(runIDs))
	if len(runIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+findingColumns+`
		 FROM findings
		 WHERE run_id = ANY($1::text[])
		 ORDER BY created_at`,
		idsToStrings(runIDs))
	if err != nil {
		return nil, fmt.Errorf("list findings by runs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		f, err := scanFinding(rows.Scan)
		if err != nil {
			return nil, err
		}
		out[f.RunID] = append(out[f.RunID], f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate findings by runs: %w", err)
	}
	return out, nil
}

// ListFileReviewsBySnapshots returns file reviews grouped by snapshot ID in one query.
func (s *Store) ListFileReviewsBySnapshots(ctx context.Context, snapshotIDs []store.ID) (map[store.ID][]*store.FileReview, error) {
	out := make(map[store.ID][]*store.FileReview, len(snapshotIDs))
	if len(snapshotIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, snapshot_id, path, content_digest, reviewed, reviewer, reviewed_at
		 FROM file_reviews
		 WHERE snapshot_id = ANY($1::text[])
		 ORDER BY path`,
		idsToStrings(snapshotIDs))
	if err != nil {
		return nil, fmt.Errorf("list file reviews by snapshots: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		fr := &store.FileReview{}
		if err := rows.Scan(&fr.ID, &fr.SnapshotID, &fr.Path, &fr.ContentDigest, &fr.Reviewed, &fr.Reviewer, &fr.ReviewedAt); err != nil {
			return nil, fmt.Errorf("scan file review: %w", err)
		}
		out[fr.SnapshotID] = append(out[fr.SnapshotID], fr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate file reviews by snapshots: %w", err)
	}
	return out, nil
}

// ListInstallationStatsBatch aggregates repository, snapshot, and latest-run
// counts across all installations in a single SQL query.
func (s *Store) ListInstallationStatsBatch(ctx context.Context) (map[int64]store.InstallationStats, error) {
	out := map[int64]store.InstallationStats{}
	rows, err := s.db.QueryContext(ctx, `
		WITH latest_runs AS (
			SELECT DISTINCT ON (snapshot_id) snapshot_id, state
			FROM runs
			ORDER BY snapshot_id, created_at DESC
		),
		repo_counts AS (
			SELECT installation_id,
			       COUNT(*) FILTER (WHERE access_state = 'active') AS active_repos,
			       COUNT(*) FILTER (WHERE access_state = 'inactive') AS inactive_repos
			FROM repositories
			GROUP BY installation_id
		),
		snap_counts AS (
			SELECT r.installation_id,
			       COUNT(sn.id) AS snapshots,
			       COUNT(lr.snapshot_id) FILTER (WHERE lr.state = 'pending') AS runs_pending,
			       COUNT(lr.snapshot_id) FILTER (WHERE lr.state IS NOT NULL AND lr.state <> 'pending') AS runs_terminal
			FROM repositories r
			JOIN snapshots sn ON sn.repository_id = r.id
			LEFT JOIN latest_runs lr ON lr.snapshot_id = sn.id
			GROUP BY r.installation_id
		)
		SELECT rc.installation_id,
		       rc.active_repos,
		       rc.inactive_repos,
		       COALESCE(sc.snapshots, 0),
		       COALESCE(sc.runs_pending, 0),
		       COALESCE(sc.runs_terminal, 0)
		FROM repo_counts rc
		LEFT JOIN snap_counts sc ON sc.installation_id = rc.installation_id`)
	if err != nil {
		return nil, fmt.Errorf("list installation stats batch: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var instID int64
		var st store.InstallationStats
		if err := rows.Scan(&instID, &st.ActiveRepos, &st.InactiveRepos, &st.Snapshots, &st.RunsPending, &st.RunsTerminal); err != nil {
			return nil, fmt.Errorf("scan installation stats: %w", err)
		}
		out[instID] = st
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate installation stats: %w", err)
	}
	return out, nil
}

// GetWorkspaceDigestStats aggregates review health metrics for workspaceID
// (or all workspaces when workspaceID is empty) using SQL aggregates.
func (s *Store) GetWorkspaceDigestStats(ctx context.Context, workspaceID store.ID) (*store.WorkspaceDigestStats, error) {
	stats := &store.WorkspaceDigestStats{
		VerdictCounts:  map[string]int{},
		StateCounts:    map[string]int{},
		CategoryCounts: map[string]int{},
	}
	if err := s.db.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM repositories WHERE ($1 = '' OR workspace_id = $1)),
			(SELECT COUNT(*) FROM snapshots sn JOIN repositories r ON r.id = sn.repository_id WHERE ($1 = '' OR r.workspace_id = $1)),
			(SELECT COUNT(*) FROM runs ru JOIN snapshots sn ON sn.id = ru.snapshot_id JOIN repositories r ON r.id = sn.repository_id WHERE ($1 = '' OR r.workspace_id = $1)),
			(SELECT COUNT(*) FROM learned_rules WHERE ($1 = '' OR workspace_id = $1) AND status = 'proposed'),
			(SELECT COUNT(*) FROM learned_rules WHERE ($1 = '' OR workspace_id = $1) AND status = 'approved')`,
		string(workspaceID)).Scan(
		&stats.TotalRepositories,
		&stats.TotalSnapshots,
		&stats.TotalRuns,
		&stats.LearnedRulesProposed,
		&stats.LearnedRulesApproved,
	); err != nil {
		return nil, fmt.Errorf("workspace digest core counts: %w", err)
	}

	runRows, err := s.db.QueryContext(ctx, `
		SELECT ru.verdict, ru.state, COUNT(*)
		FROM runs ru
		JOIN snapshots sn ON sn.id = ru.snapshot_id
		JOIN repositories r ON r.id = sn.repository_id
		WHERE ($1 = '' OR r.workspace_id = $1)
		GROUP BY ru.verdict, ru.state`, string(workspaceID))
	if err != nil {
		return nil, fmt.Errorf("workspace digest run counts: %w", err)
	}
	defer func() { _ = runRows.Close() }()
	for runRows.Next() {
		var verdict, state string
		var count int
		if err := runRows.Scan(&verdict, &state, &count); err != nil {
			return nil, fmt.Errorf("scan workspace digest run counts: %w", err)
		}
		stats.VerdictCounts[verdict] += count
		stats.StateCounts[state] += count
	}
	if err := runRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workspace digest run counts: %w", err)
	}

	if err := s.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE NOT f.suppressed),
			COUNT(*) FILTER (WHERE f.suppressed),
			COUNT(*) FILTER (WHERE NOT f.suppressed AND f.disposition = 'accepted'),
			COUNT(*) FILTER (WHERE NOT f.suppressed AND f.disposition = 'dismissed'),
			COUNT(*) FILTER (WHERE NOT f.suppressed AND f.disposition = 'resolved'),
			COUNT(*) FILTER (WHERE NOT f.suppressed AND f.disposition NOT IN ('accepted','dismissed','resolved'))
		FROM findings f
		JOIN runs ru ON ru.id = f.run_id
		JOIN snapshots sn ON sn.id = ru.snapshot_id
		JOIN repositories r ON r.id = sn.repository_id
		WHERE ($1 = '' OR r.workspace_id = $1)`,
		string(workspaceID)).Scan(
		&stats.TotalFindings,
		&stats.SuppressedFindings,
		&stats.AcceptedFindings,
		&stats.DismissedFindings,
		&stats.ResolvedFindings,
		&stats.OpenFindings,
	); err != nil {
		return nil, fmt.Errorf("workspace digest finding counts: %w", err)
	}

	catRows, err := s.db.QueryContext(ctx, `
		SELECT f.category, COUNT(*)
		FROM findings f
		JOIN runs ru ON ru.id = f.run_id
		JOIN snapshots sn ON sn.id = ru.snapshot_id
		JOIN repositories r ON r.id = sn.repository_id
		WHERE ($1 = '' OR r.workspace_id = $1) AND NOT f.suppressed
		GROUP BY f.category`, string(workspaceID))
	if err != nil {
		return nil, fmt.Errorf("workspace digest category counts: %w", err)
	}
	defer func() { _ = catRows.Close() }()
	for catRows.Next() {
		var cat string
		var count int
		if err := catRows.Scan(&cat, &count); err != nil {
			return nil, fmt.Errorf("scan workspace digest category: %w", err)
		}
		stats.CategoryCounts[cat] = count
	}
	if err := catRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workspace digest categories: %w", err)
	}
	return stats, nil
}

// DeleteRepositoryData transactionally deletes all snapshots for repositoryID
// (cascading runs, findings, audits, file reviews, notes, and publish intents)
// plus repo-scoped learned rules while retaining the repository row itself.
func (s *Store) DeleteRepositoryData(ctx context.Context, repositoryID store.ID) (*store.RepoDeleteReport, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin delete repository data: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	snapRes, err := tx.ExecContext(ctx, `DELETE FROM snapshots WHERE repository_id=$1`, repositoryID)
	if err != nil {
		return nil, fmt.Errorf("delete repository snapshots: %w", err)
	}
	snapsDeleted, err := snapRes.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("snapshots rows affected: %w", err)
	}
	ruleRes, err := tx.ExecContext(ctx, `DELETE FROM learned_rules WHERE repository_id=$1`, repositoryID)
	if err != nil {
		return nil, fmt.Errorf("delete repository learned rules: %w", err)
	}
	rulesDeleted, err := ruleRes.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("learned rules rows affected: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit delete repository data: %w", err)
	}
	return &store.RepoDeleteReport{
		RepositoryID:        repositoryID,
		SnapshotsDeleted:    snapsDeleted,
		LearnedRulesDeleted: rulesDeleted,
		DeletedAt:           time.Now().UTC().Format(time.RFC3339),
	}, nil
}
