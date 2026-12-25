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
	"strings"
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
// empty; on update the existing ID is preserved.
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
		   publish_enabled = EXCLUDED.publish_enabled,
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin claim: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC()
	cutoff := now.Add(-staleAfter)
	if _, err := tx.ExecContext(ctx,
		`UPDATE deliveries
		 SET work_state='dead', last_error='claim expired after repeated interruption',
		     claimed_at=NULL, next_attempt_at=NULL
		 WHERE work_state='claimed' AND claimed_at < $1 AND attempts >= $2`,
		cutoff, maxAttempts); err != nil {
		return nil, fmt.Errorf("expire interrupted deliveries: %w", err)
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT `+deliveryColumns+` FROM deliveries
		 WHERE (work_state = 'pending' AND (next_attempt_at IS NULL OR next_attempt_at <= $2))
		    OR (work_state = 'claimed' AND claimed_at < $3 AND attempts < $4)
		 ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT $1`, limit, now, cutoff, maxAttempts)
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
	for _, d := range claimed {
		if _, err := tx.ExecContext(ctx,
			`UPDATE deliveries SET work_state='claimed', attempts=attempts+1, claimed_at=$2, next_attempt_at=NULL WHERE id=$1`,
			d.ID, now); err != nil {
			return nil, fmt.Errorf("mark delivery claimed: %w", err)
		}
		d.WorkState = store.WorkClaimed
		d.Attempts++
		claimedAt := now
		d.ClaimedAt = &claimedAt
		d.NextAttemptAt = nil
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit claim: %w", err)
	}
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

// Snapshots

const snapshotMetaColumns = `id, repository_id, pull_request_number, pr_title, pr_body, pr_author, pr_url, base_ref, head_ref, issue_context, mode, base, head, patch_digest, complete, incomplete_reasons, created_at`
const snapshotFullColumns = `id, repository_id, pull_request_number, pr_title, pr_body, pr_author, pr_url, base_ref, head_ref, issue_context, mode, base, head, patch_digest, patch, complete, incomplete_reasons, created_at`

func scanSnapshot(scan func(...any) error, withPatch bool) (*store.Snapshot, error) {
	sn := &store.Snapshot{}
	var reasons, issueRaw []byte
	var prNumber sql.NullInt64
	var prBody sql.NullString
	var err error
	if withPatch {
		err = scan(&sn.ID, &sn.RepositoryID, &prNumber, &sn.PRTitle, &prBody, &sn.PRAuthor, &sn.PRURL, &sn.BaseRef, &sn.HeadRef, &issueRaw, &sn.Mode, &sn.Base, &sn.Head, &sn.PatchDigest, &sn.Patch, &sn.Complete, &reasons, &sn.CreatedAt)
	} else {
		err = scan(&sn.ID, &sn.RepositoryID, &prNumber, &sn.PRTitle, &prBody, &sn.PRAuthor, &sn.PRURL, &sn.BaseRef, &sn.HeadRef, &issueRaw, &sn.Mode, &sn.Base, &sn.Head, &sn.PatchDigest, &sn.Complete, &reasons, &sn.CreatedAt)
	}
	if err != nil {
		return nil, err
	}
	sn.PullRequestNumber = prNumber.Int64
	if prBody.Valid {
		sn.PRBody = prBody.String
	}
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
		`INSERT INTO snapshots (id, repository_id, pull_request_number, pr_title, pr_body, pr_author, pr_url, base_ref, head_ref, issue_context, mode, base, head, patch_digest, patch, complete, incomplete_reasons, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`,
		sn.ID, sn.RepositoryID, prNumber, sn.PRTitle, sn.PRBody, sn.PRAuthor, sn.PRURL, sn.BaseRef, sn.HeadRef, issueJSON, sn.Mode, sn.Base, sn.Head, sn.PatchDigest, sn.Patch, sn.Complete, reasons, sn.CreatedAt)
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
		`UPDATE snapshots SET pull_request_number=$1, pr_title=$2, pr_body=$3, pr_author=$4, pr_url=$5, base_ref=$6, head_ref=$7, issue_context=$8, mode=$9, base=$10, head=$11, patch_digest=$12, patch=$13, complete=$14, incomplete_reasons=$15 WHERE id=$16`,
		prNumber, sn.PRTitle, sn.PRBody, sn.PRAuthor, sn.PRURL, sn.BaseRef, sn.HeadRef, issueJSON, sn.Mode, sn.Base, sn.Head, sn.PatchDigest, sn.Patch, sn.Complete, reasons, sn.ID)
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

// PruneOldData removes terminal deliveries older than the effective cutoff and
// clears raw patch bytes on superseded/canceled snapshots older than the
// effective cutoff while preserving snapshot metadata, findings, and audit
// history. Cutoff precedence: an explicit window (opts.ExplicitRetentionDays)
// overrides every workspace setting with one global cutoff; otherwise each
// workspace's retention_days applies to its snapshots and
// opts.DefaultRetentionDays is the fallback. Deliveries are instance-scoped
// (no workspace foreign key), so they always use the global window: the
// explicit window when set, otherwise the default.
func (s *Store) PruneOldData(ctx context.Context, opts store.PruneOptions) (*store.PruneReport, error) {
	if opts.DefaultRetentionDays <= 0 {
		opts.DefaultRetentionDays = store.DefaultRetentionDays
	}
	now := time.Now().UTC()
	defaultCutoff := now.Add(-time.Duration(opts.DefaultRetentionDays) * 24 * time.Hour)
	report := &store.PruneReport{DryRun: !opts.Apply, Cutoff: defaultCutoff, DefaultRetentionDays: opts.DefaultRetentionDays}
	explicit := opts.ExplicitOlderThan != nil
	if explicit {
		if *opts.ExplicitOlderThan <= 0 {
			return nil, fmt.Errorf("explicit retention window must be positive")
		}
		report.RetentionMode = "explicit"
		report.Cutoff = now.Add(-*opts.ExplicitOlderThan)
	} else {
		report.RetentionMode = "per-workspace"
	}
	// Global cutoff for instance-scoped deliveries.
	deliveryCutoff := report.Cutoff

	// Snapshot patch filter. In per-workspace mode the cutoff is resolved per
	// snapshot through its repository's workspace: the workspace retention_days
	// window when set, otherwise the global default cutoff.
	const patchFilterPerWorkspace = `
		patch IS NOT NULL AND created_at < COALESCE(
			(SELECT now() - make_interval(days => w.retention_days)
			 FROM repositories r JOIN workspaces w ON w.id = r.workspace_id
			 WHERE r.id = snapshots.repository_id),
			$1)
		AND EXISTS (
			SELECT 1 FROM (
				SELECT state FROM runs WHERE runs.snapshot_id = snapshots.id ORDER BY created_at DESC LIMIT 1
			) latest WHERE latest.state IN ('superseded', 'canceled')
		)`
	const patchFilterGlobal = `
		patch IS NOT NULL AND created_at < $1
		AND EXISTS (
			SELECT 1 FROM (
				SELECT state FROM runs WHERE runs.snapshot_id = snapshots.id ORDER BY created_at DESC LIMIT 1
			) latest WHERE latest.state IN ('superseded', 'canceled')
		)`
	patchFilter := patchFilterPerWorkspace
	patchArg := defaultCutoff
	if explicit {
		patchFilter = patchFilterGlobal
		patchArg = report.Cutoff
	}

	if !opts.Apply {
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM deliveries WHERE work_state IN ('done','dead') AND created_at < $1`,
			deliveryCutoff).Scan(&report.DeliveriesCount); err != nil {
			return nil, fmt.Errorf("count prunable deliveries: %w", err)
		}
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM snapshots WHERE`+patchFilter,
			patchArg).Scan(&report.PatchesCleared); err != nil {
			return nil, fmt.Errorf("count prunable patches: %w", err)
		}
		if !explicit {
			if err := s.loadWorkspaceCutoffs(ctx, report, now); err != nil {
				return nil, err
			}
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
		deliveryCutoff)
	if err != nil {
		return nil, fmt.Errorf("delete old deliveries: %w", err)
	}
	if report.DeliveriesCount, err = delRes.RowsAffected(); err != nil {
		return nil, fmt.Errorf("deliveries rows affected: %w", err)
	}
	patchRes, err := tx.ExecContext(ctx,
		`UPDATE snapshots SET patch = NULL WHERE`+patchFilter,
		patchArg)
	if err != nil {
		return nil, fmt.Errorf("clear old patches: %w", err)
	}
	if report.PatchesCleared, err = patchRes.RowsAffected(); err != nil {
		return nil, fmt.Errorf("patches rows affected: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit prune: %w", err)
	}
	if !explicit {
		if err := s.loadWorkspaceCutoffs(ctx, report, now); err != nil {
			return nil, err
		}
	}
	return report, nil
}

// loadWorkspaceCutoffs records the effective cutoff of each workspace with its
// own retention_days configured (bounded to 100 entries) for prune evidence.
func (s *Store) loadWorkspaceCutoffs(ctx context.Context, report *store.PruneReport, now time.Time) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, retention_days FROM workspaces WHERE retention_days IS NOT NULL ORDER BY id LIMIT 100`)
	if err != nil {
		return fmt.Errorf("list workspace retention settings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id store.ID
		var days int
		if err := rows.Scan(&id, &days); err != nil {
			return fmt.Errorf("scan workspace retention: %w", err)
		}
		report.WorkspaceCutoffs = append(report.WorkspaceCutoffs, store.WorkspacePruneCutoff{
			WorkspaceID:   id,
			RetentionDays: days,
			Cutoff:        now.Add(-time.Duration(days) * 24 * time.Hour),
		})
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate workspace retention: %w", err)
	}
	return nil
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

const runColumns = `id, snapshot_id, policy_revision, policy_source, state, verdict, coverage, incomplete_reasons, unanchored_results, docstring_suggestions, merge_risk, premerge_checks, finishing_touches, usage, created_at, completed_at`

func scanRun(scan func(...any) error) (*store.Run, error) {
	r := &store.Run{}
	var completedAt sql.NullTime
	var policySource string
	var coverageRaw, reasonsRaw, unanchoredRaw, docstringsRaw, mergeRiskRaw, premergeChecksRaw, finishingTouchesRaw, usageRaw []byte
	if err := scan(&r.ID, &r.SnapshotID, &r.PolicyRevision, &policySource, &r.State, &r.Verdict, &coverageRaw, &reasonsRaw, &unanchoredRaw, &docstringsRaw, &mergeRiskRaw, &premergeChecksRaw, &finishingTouchesRaw, &usageRaw, &r.CreatedAt, &completedAt); err != nil {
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
	if len(unanchoredRaw) > 0 {
		if err := json.Unmarshal(unanchoredRaw, &r.Unanchored); err != nil {
			return nil, fmt.Errorf("unmarshal unanchored results: %w", err)
		}
	}
	if len(docstringsRaw) > 0 {
		if err := json.Unmarshal(docstringsRaw, &r.Docstrings); err != nil {
			return nil, fmt.Errorf("unmarshal docstring suggestions: %w", err)
		}
	}
	if len(mergeRiskRaw) > 0 {
		if err := json.Unmarshal(mergeRiskRaw, &r.MergeRisk); err != nil {
			return nil, fmt.Errorf("unmarshal merge risk: %w", err)
		}
	}
	if len(premergeChecksRaw) > 0 {
		if err := json.Unmarshal(premergeChecksRaw, &r.PreMergeChecks); err != nil {
			return nil, fmt.Errorf("unmarshal premerge checks: %w", err)
		}
	}
	if len(finishingTouchesRaw) > 0 {
		if err := json.Unmarshal(finishingTouchesRaw, &r.FinishingTouches); err != nil {
			return nil, fmt.Errorf("unmarshal finishing touches: %w", err)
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

func marshalRunMeta(r *store.Run) (coverage, reasons, unanchored, docstrings, mergeRisk, premergeChecks, finishingTouches, usage []byte, err error) {
	if r.Coverage != nil {
		coverage, err = json.Marshal(r.Coverage)
		if err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("marshal coverage: %w", err)
		}
	}
	if r.IncompleteReasons != nil {
		reasons, err = json.Marshal(r.IncompleteReasons)
		if err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("marshal incomplete reasons: %w", err)
		}
	}
	if len(r.Unanchored) > 0 {
		unanchored, err = json.Marshal(r.Unanchored)
		if err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("marshal unanchored results: %w", err)
		}
	}
	if len(r.Docstrings) > 0 {
		docstrings, err = json.Marshal(r.Docstrings)
		if err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("marshal docstring suggestions: %w", err)
		}
	}
	if r.MergeRisk != nil {
		mergeRisk, err = json.Marshal(r.MergeRisk)
		if err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("marshal merge risk: %w", err)
		}
	}
	if len(r.PreMergeChecks) > 0 {
		premergeChecks, err = json.Marshal(r.PreMergeChecks)
		if err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("marshal premerge checks: %w", err)
		}
	}
	if len(r.FinishingTouches) > 0 {
		finishingTouches, err = json.Marshal(r.FinishingTouches)
		if err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("marshal finishing touches: %w", err)
		}
	}
	if r.Usage != nil {
		usage, err = json.Marshal(r.Usage)
		if err != nil {
			return nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("marshal usage: %w", err)
		}
	}
	return coverage, reasons, unanchored, docstrings, mergeRisk, premergeChecks, finishingTouches, usage, nil
}

func (s *Store) CreateRun(ctx context.Context, r *store.Run) error {
	r.ID = store.NewID("run")
	r.CreatedAt = time.Now().UTC()
	if err := r.Validate(); err != nil {
		return err
	}
	coverage, reasons, unanchored, docstrings, mergeRisk, premergeChecks, finishingTouches, usage, err := marshalRunMeta(r)
	if err != nil {
		return err
	}
	if unanchored == nil {
		unanchored = []byte("[]")
	}
	if docstrings == nil {
		docstrings = []byte("[]")
	}
	if premergeChecks == nil {
		premergeChecks = []byte("[]")
	}
	if finishingTouches == nil {
		finishingTouches = []byte("[]")
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO runs (id, snapshot_id, policy_revision, policy_source, state, verdict, coverage, incomplete_reasons, unanchored_results, docstring_suggestions, merge_risk, premerge_checks, finishing_touches, usage, created_at, completed_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		r.ID, r.SnapshotID, r.PolicyRevision, r.PolicySource, r.State, r.Verdict, coverage, reasons, unanchored, docstrings, mergeRisk, premergeChecks, finishingTouches, usage, r.CreatedAt, r.CompletedAt)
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
func (s *Store) CompleteRun(ctx context.Context, runID store.ID, state review.State, verdict review.Verdict, coverage review.Coverage, incompleteReasons []string, unanchored []review.UnanchoredFinding, docstrings []review.DocstringSuggestion, mergeRisk *review.MergeRisk, premergeChecks []review.PreMergeCheckResult, finishingTouches []review.FinishingTouchRecipe, findings []*store.Finding) error {
	coverageJSON, err := json.Marshal(coverage)
	if err != nil {
		return fmt.Errorf("marshal coverage: %w", err)
	}
	reasonsJSON, err := json.Marshal(incompleteReasons)
	if err != nil {
		return fmt.Errorf("marshal incomplete reasons: %w", err)
	}
	unanchoredJSON, err := json.Marshal(unanchored)
	if err != nil {
		return fmt.Errorf("marshal unanchored results: %w", err)
	}
	if unanchored == nil {
		unanchoredJSON = []byte("[]")
	}
	docstringsJSON, err := json.Marshal(docstrings)
	if err != nil {
		return fmt.Errorf("marshal docstring suggestions: %w", err)
	}
	if docstrings == nil {
		docstringsJSON = []byte("[]")
	}
	var mergeRiskJSON []byte
	if mergeRisk != nil {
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
	finishingTouchesJSON, err := json.Marshal(finishingTouches)
	if err != nil {
		return fmt.Errorf("marshal finishing touches: %w", err)
	}
	if finishingTouches == nil {
		finishingTouchesJSON = []byte("[]")
	}
	type prepared struct {
		finding     *store.Finding
		evidence    []byte
		suggestions []byte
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
		suggestions, err := store.MarshalSuggestions(f.Suggestions)
		if err != nil {
			return fmt.Errorf("marshal suggestions: %w", err)
		}
		prepped = append(prepped, prepared{f, evidence, suggestions})
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin complete run: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx,
		`UPDATE runs SET state=$1, verdict=$2, completed_at=now(), coverage=$3, incomplete_reasons=$4, unanchored_results=$5, docstring_suggestions=$6, merge_risk=$7, premerge_checks=$8, finishing_touches=$9
		 WHERE id=$10 AND state='pending'`,
		state, verdict, coverageJSON, reasonsJSON, unanchoredJSON, docstringsJSON, mergeRiskJSON, premergeChecksJSON, finishingTouchesJSON, runID)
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
			`INSERT INTO findings (id, run_id, severity, category, message, evidence, suggestions, suppressed, suppression_reason, disposition, disposition_note, disposition_by, disposition_at, version, created_at)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
			p.finding.ID, p.finding.RunID, p.finding.Severity, p.finding.Category, p.finding.Message, p.evidence, p.suggestions, p.finding.Suppressed, p.finding.SuppressionReason, disposition, p.finding.DispositionNote, p.finding.DispositionBy, p.finding.DispositionAt, version, p.finding.CreatedAt); err != nil {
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

const findingColumns = `id, run_id, severity, category, message, evidence, suggestions, suppressed, suppression_reason, disposition, disposition_note, disposition_by, disposition_at, version, created_at`

func scanFinding(scan func(...any) error) (*store.Finding, error) {
	f := &store.Finding{}
	var evidence []byte
	var suggestions []byte
	var dispositionAt sql.NullTime
	if err := scan(&f.ID, &f.RunID, &f.Severity, &f.Category, &f.Message, &evidence, &suggestions, &f.Suppressed, &f.SuppressionReason, &f.Disposition, &f.DispositionNote, &f.DispositionBy, &dispositionAt, &f.Version, &f.CreatedAt); err != nil {
		return nil, fmt.Errorf("scan finding: %w", err)
	}
	ev, err := store.UnmarshalEvidence(evidence)
	if err != nil {
		return nil, fmt.Errorf("unmarshal evidence: %w", err)
	}
	f.Evidence = ev
	sug, err := store.UnmarshalSuggestions(suggestions)
	if err != nil {
		return nil, fmt.Errorf("unmarshal suggestions: %w", err)
	}
	f.Suggestions = sug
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
	suggestions, err := store.MarshalSuggestions(f.Suggestions)
	if err != nil {
		return fmt.Errorf("marshal suggestions: %w", err)
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO findings (id, run_id, severity, category, message, evidence, suggestions, suppressed, suppression_reason, disposition, disposition_note, disposition_by, disposition_at, version, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		f.ID, f.RunID, f.Severity, f.Category, f.Message, evidence, suggestions, f.Suppressed, f.SuppressionReason, f.Disposition, f.DispositionNote, f.DispositionBy, f.DispositionAt, f.Version, f.CreatedAt)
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
		`INSERT INTO finding_audits (id, finding_id, actor, actor_id, previous_disposition, new_disposition, note, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		auditID, id, actor, store.NullableActorID(ctx), current.Disposition, disposition, note, now); err != nil {
		return nil, fmt.Errorf("insert finding audit: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit disposition update: %w", err)
	}
	return updated, nil
}

func (s *Store) ListFindingAudits(ctx context.Context, findingID store.ID) ([]*store.FindingAudit, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, finding_id, actor, actor_id, previous_disposition, new_disposition, note, created_at
		 FROM finding_audits WHERE finding_id=$1 ORDER BY created_at DESC`,
		findingID)
	if err != nil {
		return nil, fmt.Errorf("list finding audits: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.FindingAudit, 0)
	for rows.Next() {
		a := &store.FindingAudit{}
		var actorID sql.NullString
		if err := rows.Scan(&a.ID, &a.FindingID, &a.Actor, &actorID, &a.PreviousDisposition, &a.NewDisposition, &a.Note, &a.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan finding audit: %w", err)
		}
		a.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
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
	var actorID sql.NullString
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO file_reviews (id, snapshot_id, path, content_digest, reviewed, reviewer, actor_id, reviewed_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		 ON CONFLICT (snapshot_id, path) DO UPDATE SET
		   content_digest = EXCLUDED.content_digest,
		   reviewed = EXCLUDED.reviewed,
		   reviewer = EXCLUDED.reviewer,
		   actor_id = EXCLUDED.actor_id,
		   reviewed_at = EXCLUDED.reviewed_at
		 RETURNING id, snapshot_id, path, content_digest, reviewed, reviewer, actor_id, reviewed_at`,
		fr.ID, fr.SnapshotID, fr.Path, fr.ContentDigest, fr.Reviewed, fr.Reviewer, store.NullableActorID(ctx), now).
		Scan(&out.ID, &out.SnapshotID, &out.Path, &out.ContentDigest, &out.Reviewed, &out.Reviewer, &actorID, &out.ReviewedAt)
	if err != nil {
		return nil, fmt.Errorf("upsert file review: %w", err)
	}
	out.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
	return out, nil
}

func (s *Store) ListFileReviews(ctx context.Context, snapshotID store.ID) ([]*store.FileReview, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, snapshot_id, path, content_digest, reviewed, reviewer, actor_id, reviewed_at
		 FROM file_reviews WHERE snapshot_id=$1 ORDER BY path`,
		snapshotID)
	if err != nil {
		return nil, fmt.Errorf("list file reviews: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.FileReview, 0)
	for rows.Next() {
		fr := &store.FileReview{}
		var actorID sql.NullString
		if err := rows.Scan(&fr.ID, &fr.SnapshotID, &fr.Path, &fr.ContentDigest, &fr.Reviewed, &fr.Reviewer, &actorID, &fr.ReviewedAt); err != nil {
			return nil, fmt.Errorf("scan file review: %w", err)
		}
		fr.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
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
	var actorID sql.NullString
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO review_notes (id, snapshot_id, path, side, start_line, end_line, author, actor_id, body, resolved, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		 RETURNING id, snapshot_id, path, side, start_line, end_line, author, actor_id, body, resolved, created_at, updated_at`,
		note.ID, note.SnapshotID, note.Path, note.Side, note.StartLine, note.EndLine, note.Author, store.NullableActorID(ctx), note.Body, note.Resolved, now, now).
		Scan(&out.ID, &out.SnapshotID, &out.Path, &out.Side, &out.StartLine, &out.EndLine, &out.Author, &actorID, &out.Body, &out.Resolved, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("create review note: %w", err)
	}
	out.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
	return out, nil
}

func (s *Store) GetReviewNote(ctx context.Context, id store.ID) (*store.ReviewNote, error) {
	out := &store.ReviewNote{}
	var actorID sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT id, snapshot_id, path, side, start_line, end_line, author, actor_id, body, resolved, created_at, updated_at
		 FROM review_notes WHERE id=$1`, id).
		Scan(&out.ID, &out.SnapshotID, &out.Path, &out.Side, &out.StartLine, &out.EndLine, &out.Author, &actorID, &out.Body, &out.Resolved, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get review note: %w", err)
	}
	out.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
	return out, nil
}

func (s *Store) UpdateReviewNote(ctx context.Context, id store.ID, body string, resolved bool) (*store.ReviewNote, error) {
	now := time.Now().UTC()
	out := &store.ReviewNote{}
	var actorID sql.NullString
	err := s.db.QueryRowContext(ctx,
		`UPDATE review_notes SET body=$1, resolved=$2, updated_at=$3 WHERE id=$4
		 RETURNING id, snapshot_id, path, side, start_line, end_line, author, actor_id, body, resolved, created_at, updated_at`,
		body, resolved, now, id).
		Scan(&out.ID, &out.SnapshotID, &out.Path, &out.Side, &out.StartLine, &out.EndLine, &out.Author, &actorID, &out.Body, &out.Resolved, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update review note: %w", err)
	}
	out.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
	return out, nil
}

func (s *Store) ListReviewNotes(ctx context.Context, snapshotID store.ID) ([]*store.ReviewNote, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, snapshot_id, path, side, start_line, end_line, author, actor_id, body, resolved, created_at, updated_at
		 FROM review_notes WHERE snapshot_id=$1 ORDER BY created_at`,
		snapshotID)
	if err != nil {
		return nil, fmt.Errorf("list review notes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.ReviewNote, 0)
	for rows.Next() {
		n := &store.ReviewNote{}
		var actorID sql.NullString
		if err := rows.Scan(&n.ID, &n.SnapshotID, &n.Path, &n.Side, &n.StartLine, &n.EndLine, &n.Author, &actorID, &n.Body, &n.Resolved, &n.CreatedAt, &n.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan review note: %w", err)
		}
		n.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate review notes: %w", err)
	}
	return out, nil
}

const publishIntentColumns = `id, run_id, snapshot_id, head_sha, mode, state, summary_body, inline_count, actor, actor_id, external_id, external_url, reconciled, idempotency_key, attempts, claim_expires_at, last_error, created_at, updated_at`

func scanPublishIntent(scan func(...any) error) (*store.PublishIntent, error) {
	pi := &store.PublishIntent{}
	var actorID, idempotencyKey sql.NullString
	var claimExpiresAt sql.NullTime
	if err := scan(&pi.ID, &pi.RunID, &pi.SnapshotID, &pi.HeadSHA, &pi.Mode, &pi.State,
		&pi.SummaryBody, &pi.InlineCount, &pi.Actor, &actorID, &pi.ExternalID, &pi.ExternalURL, &pi.Reconciled,
		&idempotencyKey, &pi.Attempts, &claimExpiresAt, &pi.LastError, &pi.CreatedAt, &pi.UpdatedAt); err != nil {
		return nil, err
	}
	pi.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
	if idempotencyKey.Valid {
		pi.IdempotencyKey = idempotencyKey.String
	}
	if claimExpiresAt.Valid {
		t := claimExpiresAt.Time
		pi.ClaimExpiresAt = &t
	}
	return pi, nil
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
	var idempotencyKey any
	if intent.IdempotencyKey != "" {
		idempotencyKey = intent.IdempotencyKey
	}
	var claimExpiresAt any
	if intent.ClaimExpiresAt != nil {
		claimExpiresAt = *intent.ClaimExpiresAt
	}
	out, err := scanPublishIntent(s.db.QueryRowContext(ctx,
		`INSERT INTO publish_intents (id, run_id, snapshot_id, head_sha, mode, state, summary_body, inline_count, actor, actor_id, external_id, external_url, reconciled, idempotency_key, attempts, claim_expires_at, last_error, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
		 RETURNING `+publishIntentColumns,
		intent.ID, intent.RunID, intent.SnapshotID, intent.HeadSHA, intent.Mode, intent.State, intent.SummaryBody, intent.InlineCount, intent.Actor, store.NullableActorID(ctx), intent.ExternalID, intent.ExternalURL, intent.Reconciled, idempotencyKey, intent.Attempts, claimExpiresAt, intent.LastError, now, now).Scan)
	if err != nil {
		return nil, fmt.Errorf("create publish intent: %w", err)
	}
	return out, nil
}

func (s *Store) ListPublishIntents(ctx context.Context, runID store.ID) ([]*store.PublishIntent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+publishIntentColumns+` FROM publish_intents WHERE run_id=$1 ORDER BY created_at DESC`,
		runID)
	if err != nil {
		return nil, fmt.Errorf("list publish intents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.PublishIntent, 0)
	for rows.Next() {
		pi, err := scanPublishIntent(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan publish intent: %w", err)
		}
		out = append(out, pi)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate publish intents: %w", err)
	}
	return out, nil
}

// ClaimPublishIntent atomically inserts or reclaims a live publication claim
// keyed by idempotency_key. An active pending claim, published row or
// superseded row is returned with claimed=false. Expired pending, unknown and
// failed rows are reclaimed for another attempt.
func (s *Store) ClaimPublishIntent(ctx context.Context, candidate *store.PublishIntent, claimExpiry time.Duration) (*store.PublishIntent, bool, error) {
	if candidate == nil || candidate.RunID == "" || candidate.SnapshotID == "" || candidate.HeadSHA == "" ||
		candidate.Mode == "" || candidate.IdempotencyKey == "" || claimExpiry <= 0 {
		return nil, false, fmt.Errorf("%w: invalid publish claim", store.ErrInvalidInput)
	}
	for tries := 0; tries < 5; tries++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, false, fmt.Errorf("begin publish claim: %w", err)
		}
		existing, err := scanPublishIntent(tx.QueryRowContext(ctx,
			`SELECT `+publishIntentColumns+` FROM publish_intents WHERE idempotency_key=$1 FOR UPDATE`,
			candidate.IdempotencyKey).Scan)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			_ = tx.Rollback()
			return nil, false, fmt.Errorf("lookup publish claim: %w", err)
		}
		if errors.Is(err, sql.ErrNoRows) {
			id := candidate.ID
			if id == "" {
				id = store.NewID("pi")
			}
			actor := candidate.Actor
			if actor == "" {
				actor = "operator"
			}
			now := time.Now().UTC()
			claimExpiresAt := now.Add(claimExpiry)
			inserted, insertErr := scanPublishIntent(tx.QueryRowContext(ctx,
				`INSERT INTO publish_intents (id, run_id, snapshot_id, head_sha, mode, state, summary_body, inline_count, actor, actor_id, external_id, external_url, reconciled, idempotency_key, attempts, claim_expires_at, last_error, created_at, updated_at)
				 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'','',FALSE,$11,1,$12,'',$13,$13)
				 ON CONFLICT (idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING
				 RETURNING `+publishIntentColumns,
				id, candidate.RunID, candidate.SnapshotID, candidate.HeadSHA, candidate.Mode,
				store.PublishStatePending, candidate.SummaryBody, candidate.InlineCount, actor,
				store.NullableActorID(ctx), candidate.IdempotencyKey, claimExpiresAt, now).Scan)
			if errors.Is(insertErr, sql.ErrNoRows) {
				_ = tx.Rollback()
				continue
			}
			if insertErr != nil {
				_ = tx.Rollback()
				return nil, false, fmt.Errorf("create publish claim: %w", insertErr)
			}
			if err := tx.Commit(); err != nil {
				return nil, false, fmt.Errorf("commit publish claim: %w", err)
			}
			return inserted, true, nil
		}
		now := time.Now().UTC()
		switch existing.State {
		case store.PublishStatePublished, store.PublishStateSuperseded:
			if err := tx.Commit(); err != nil {
				return nil, false, fmt.Errorf("commit publish claim lookup: %w", err)
			}
			return existing, false, nil
		case store.PublishStatePending:
			if existing.ClaimExpiresAt != nil && now.Before(*existing.ClaimExpiresAt) {
				if err := tx.Commit(); err != nil {
					return nil, false, fmt.Errorf("commit publish claim lookup: %w", err)
				}
				return existing, false, nil
			}
		case store.PublishStateUnknown, store.PublishStateFailed:
		default:
			if err := tx.Commit(); err != nil {
				return nil, false, fmt.Errorf("commit publish claim lookup: %w", err)
			}
			return existing, false, nil
		}
		claimed, err := scanPublishIntent(tx.QueryRowContext(ctx,
			`UPDATE publish_intents
			 SET state=$2, attempts=attempts+1, claim_expires_at=$3, last_error='', updated_at=$4
			 WHERE id=$1
			 RETURNING `+publishIntentColumns,
			existing.ID, store.PublishStatePending, now.Add(claimExpiry), now).Scan)
		if err != nil {
			_ = tx.Rollback()
			return nil, false, fmt.Errorf("reclaim publish intent: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return nil, false, fmt.Errorf("commit publish reclaim: %w", err)
		}
		return claimed, true, nil
	}
	return nil, false, fmt.Errorf("publish claim contention: %w", store.ErrConflict)
}

// FinishPublishIntent updates a claimed pending intent only when its attempt
// still matches. Claim expiry is cleared and the final state and external
// result are recorded.
func (s *Store) FinishPublishIntent(ctx context.Context, id store.ID, attempt int, state, externalID, externalURL, lastError string, reconciled bool) (*store.PublishIntent, error) {
	switch state {
	case store.PublishStatePublished, store.PublishStateFailed, store.PublishStateSuperseded, store.PublishStateUnknown:
	default:
		return nil, fmt.Errorf("%w: unsupported publish finish state %q", store.ErrInvalidInput, state)
	}
	now := time.Now().UTC()
	out, err := scanPublishIntent(s.db.QueryRowContext(ctx,
		`UPDATE publish_intents
		 SET state=$3, external_id=$4, external_url=$5, last_error=$6, reconciled=$7,
		     claim_expires_at=NULL, updated_at=$8
		 WHERE id=$1 AND attempts=$2 AND state='pending'
		 RETURNING `+publishIntentColumns,
		id, attempt, state, externalID, externalURL, lastError, reconciled, now).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrClaimLost
	}
	if err != nil {
		return nil, fmt.Errorf("finish publish intent: %w", err)
	}
	return out, nil
}

// Principals and memberships.

const principalColumns = `id, name, token_hash, oidc_issuer, oidc_subject, external_id, display_name, created_at, updated_at, revoked_at`

func scanPrincipal(scan func(...any) error) (*store.Principal, error) {
	p := &store.Principal{}
	var revokedAt sql.NullTime
	var oidcIssuer, oidcSubject, externalID, displayName sql.NullString
	if err := scan(&p.ID, &p.Name, &p.TokenHash, &oidcIssuer, &oidcSubject, &externalID, &displayName, &p.CreatedAt, &p.UpdatedAt, &revokedAt); err != nil {
		return nil, err
	}
	if oidcIssuer.Valid {
		p.OIDCIssuer = oidcIssuer.String
	}
	if oidcSubject.Valid {
		p.OIDCSubject = oidcSubject.String
	}
	if externalID.Valid {
		p.ExternalID = externalID.String
	}
	if displayName.Valid {
		p.DisplayName = displayName.String
	}
	if revokedAt.Valid {
		t := revokedAt.Time
		p.RevokedAt = &t
	}
	return p, nil
}

func mapDuplicateErr(err error, what string) error {
	if err != nil && strings.Contains(err.Error(), "duplicate key") {
		return fmt.Errorf("%w: %s", store.ErrDuplicate, what)
	}
	return err
}

func (s *Store) CreatePrincipal(ctx context.Context, principal *store.Principal) error {
	if principal == nil || strings.TrimSpace(principal.Name) == "" || strings.TrimSpace(principal.TokenHash) == "" {
		return fmt.Errorf("%w: principal name and token hash are required", store.ErrInvalidInput)
	}
	if principal.ID == "" {
		principal.ID = store.NewID("pr_")
	}
	principal.CreatedAt = time.Now().UTC()
	principal.UpdatedAt = principal.CreatedAt
	var oidcIssuer, oidcSubject, externalID, displayName any
	var revokedAt any
	if principal.RevokedAt != nil {
		revokedAt = *principal.RevokedAt
	}
	if strings.TrimSpace(principal.OIDCIssuer) != "" && strings.TrimSpace(principal.OIDCSubject) != "" {
		oidcIssuer = strings.TrimSpace(principal.OIDCIssuer)
		oidcSubject = strings.TrimSpace(principal.OIDCSubject)
	}
	if strings.TrimSpace(principal.ExternalID) != "" {
		externalID = strings.TrimSpace(principal.ExternalID)
	}
	if strings.TrimSpace(principal.DisplayName) != "" {
		displayName = strings.TrimSpace(principal.DisplayName)
	}
	created, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`INSERT INTO principals (id, name, token_hash, oidc_issuer, oidc_subject, external_id, display_name, created_at, updated_at, revoked_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		 RETURNING `+principalColumns,
		principal.ID, strings.TrimSpace(principal.Name), principal.TokenHash, oidcIssuer, oidcSubject, externalID, displayName, principal.CreatedAt, principal.UpdatedAt, revokedAt).Scan)
	if err != nil {
		return fmt.Errorf("create principal: %w", mapDuplicateErr(err, "principal name, token hash, OIDC identity, or external ID already exists"))
	}
	*principal = *created
	return nil
}

func (s *Store) GetPrincipal(ctx context.Context, id store.ID) (*store.Principal, error) {
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`SELECT `+principalColumns+` FROM principals WHERE id=$1`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get principal: %w", err)
	}
	return p, nil
}

func (s *Store) GetPrincipalByName(ctx context.Context, name string) (*store.Principal, error) {
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`SELECT `+principalColumns+` FROM principals WHERE name=$1`, strings.TrimSpace(name)).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get principal by name: %w", err)
	}
	return p, nil
}

func (s *Store) GetPrincipalByTokenHash(ctx context.Context, tokenHash string) (*store.Principal, error) {
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`SELECT `+principalColumns+` FROM principals WHERE token_hash=$1`, tokenHash).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get principal by token: %w", err)
	}
	return p, nil
}

func (s *Store) GetPrincipalByOIDC(ctx context.Context, issuer, subject string) (*store.Principal, error) {
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`SELECT `+principalColumns+` FROM principals WHERE oidc_issuer=$1 AND oidc_subject=$2`,
		strings.TrimSpace(issuer), strings.TrimSpace(subject)).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get principal by oidc: %w", err)
	}
	return p, nil
}

func (s *Store) SetPrincipalOIDC(ctx context.Context, id store.ID, issuer, subject string) (*store.Principal, error) {
	issuer = strings.TrimSpace(issuer)
	subject = strings.TrimSpace(subject)
	if (issuer == "") != (subject == "") {
		return nil, fmt.Errorf("%w: oidc issuer and subject must both be set or both be empty", store.ErrInvalidInput)
	}
	var issuerArg, subjectArg any
	if issuer != "" {
		issuerArg = issuer
		subjectArg = subject
	}
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`UPDATE principals SET oidc_issuer=$2, oidc_subject=$3 WHERE id=$1
		 RETURNING `+principalColumns, id, issuerArg, subjectArg).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("set principal oidc: %w", mapDuplicateErr(err, "OIDC identity already linked to another principal"))
	}
	return p, nil
}

func (s *Store) ListPrincipals(ctx context.Context) ([]*store.Principal, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+principalColumns+` FROM principals ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("list principals: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.Principal, 0)
	for rows.Next() {
		p, err := scanPrincipal(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan principal: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate principals: %w", err)
	}
	return out, nil
}

func (s *Store) RevokePrincipal(ctx context.Context, id store.ID) (*store.Principal, error) {
	p, err := scanPrincipal(s.db.QueryRowContext(ctx,
		`UPDATE principals SET revoked_at = COALESCE(revoked_at, NOW()) WHERE id=$1
		 RETURNING `+principalColumns, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("revoke principal: %w", err)
	}
	return p, nil
}

const membershipColumns = `id, principal_id, workspace_id, repository_id, capability, created_at`

func scanMembership(scan func(...any) error) (*store.Membership, error) {
	m := &store.Membership{}
	var repoID sql.NullString
	if err := scan(&m.ID, &m.PrincipalID, &m.WorkspaceID, &repoID, &m.Capability, &m.CreatedAt); err != nil {
		return nil, err
	}
	if repoID.Valid {
		m.RepositoryID = store.ID(repoID.String)
	}
	return m, nil
}

func (s *Store) CreateMembership(ctx context.Context, membership *store.Membership) (*store.Membership, error) {
	if membership == nil || membership.PrincipalID == "" || membership.WorkspaceID == "" || !store.ValidMembershipCapability(membership.Capability) {
		return nil, fmt.Errorf("%w: principal, workspace and valid capability are required", store.ErrInvalidInput)
	}
	if membership.ID == "" {
		membership.ID = store.NewID("m_")
	}
	membership.CreatedAt = time.Now().UTC()
	var repoID any
	if membership.RepositoryID != "" {
		repoID = string(membership.RepositoryID)
	}
	out, err := scanMembership(s.db.QueryRowContext(ctx,
		`INSERT INTO memberships (id, principal_id, workspace_id, repository_id, capability, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6)
		 ON CONFLICT DO NOTHING
		 RETURNING `+membershipColumns,
		membership.ID, membership.PrincipalID, membership.WorkspaceID, repoID, membership.Capability, membership.CreatedAt).Scan)
	if err == nil {
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("create membership: %w", mapDuplicateErr(err, "membership already exists"))
	}
	existing, lookupErr := scanMembership(s.db.QueryRowContext(ctx,
		`SELECT `+membershipColumns+` FROM memberships
		 WHERE principal_id=$1 AND workspace_id=$2 AND capability=$3
		   AND repository_id IS NOT DISTINCT FROM $4`,
		membership.PrincipalID, membership.WorkspaceID, membership.Capability, repoID).Scan)
	if errors.Is(lookupErr, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if lookupErr != nil {
		return nil, fmt.Errorf("lookup membership: %w", lookupErr)
	}
	return existing, nil
}

func (s *Store) ListMemberships(ctx context.Context, principalID store.ID) ([]*store.Membership, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+membershipColumns+` FROM memberships WHERE principal_id=$1 ORDER BY workspace_id, repository_id NULLS FIRST, capability, created_at`,
		principalID)
	if err != nil {
		return nil, fmt.Errorf("list memberships: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.Membership, 0)
	for rows.Next() {
		m, err := scanMembership(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan membership: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate memberships: %w", err)
	}
	return out, nil
}

func (s *Store) DeleteMembership(ctx context.Context, id store.ID) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM memberships WHERE id=$1`, id)
	if err != nil {
		return fmt.Errorf("delete membership: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("membership rows affected: %w", err)
	} else if n == 0 {
		return store.ErrNotFound
	}
	return nil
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
	var scannedRepo, actorID sql.NullString
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO learned_rules (id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, actor_id, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		 RETURNING id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, actor_id, created_at, updated_at`,
		rule.ID, rule.WorkspaceID, repoID, rule.Category, rule.PathPattern, rule.Reason, rule.Status, rule.SourceFindingID, rule.ProposedBy, rule.ReviewedBy, store.NullableActorID(ctx), now, now).
		Scan(&out.ID, &out.WorkspaceID, &scannedRepo, &out.Category, &out.PathPattern, &out.Reason, &out.Status, &out.SourceFindingID, &out.ProposedBy, &out.ReviewedBy, &actorID, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("create learned rule: %w", err)
	}
	if scannedRepo.Valid {
		out.RepositoryID = store.ID(scannedRepo.String)
	}
	out.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
	return out, nil
}

func (s *Store) GetLearnedRule(ctx context.Context, id store.ID) (*store.LearnedRule, error) {
	out := &store.LearnedRule{}
	var scannedRepo, actorID sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, actor_id, created_at, updated_at
		 FROM learned_rules WHERE id=$1`, id).
		Scan(&out.ID, &out.WorkspaceID, &scannedRepo, &out.Category, &out.PathPattern, &out.Reason, &out.Status, &out.SourceFindingID, &out.ProposedBy, &out.ReviewedBy, &actorID, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get learned rule: %w", err)
	}
	if scannedRepo.Valid {
		out.RepositoryID = store.ID(scannedRepo.String)
	}
	out.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
	return out, nil
}

func (s *Store) ListLearnedRules(ctx context.Context, workspaceID store.ID) ([]*store.LearnedRule, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, actor_id, created_at, updated_at
		 FROM learned_rules WHERE ($1 = '' OR workspace_id = $1) ORDER BY created_at DESC`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list learned rules: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*store.LearnedRule, 0)
	for rows.Next() {
		lr := &store.LearnedRule{}
		var scannedRepo, actorID sql.NullString
		if err := rows.Scan(&lr.ID, &lr.WorkspaceID, &scannedRepo, &lr.Category, &lr.PathPattern, &lr.Reason, &lr.Status, &lr.SourceFindingID, &lr.ProposedBy, &lr.ReviewedBy, &actorID, &lr.CreatedAt, &lr.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan learned rule: %w", err)
		}
		if scannedRepo.Valid {
			lr.RepositoryID = store.ID(scannedRepo.String)
		}
		lr.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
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
	var scannedRepo, actorID sql.NullString
	err := s.db.QueryRowContext(ctx,
		`UPDATE learned_rules SET status=$1, reviewed_by=$2, actor_id=$3, updated_at=$4 WHERE id=$5
		 RETURNING id, workspace_id, repository_id, category, path_pattern, reason, status, source_finding_id, proposed_by, reviewed_by, actor_id, created_at, updated_at`,
		status, reviewedBy, store.NullableActorID(ctx), now, id).
		Scan(&out.ID, &out.WorkspaceID, &scannedRepo, &out.Category, &out.PathPattern, &out.Reason, &out.Status, &out.SourceFindingID, &out.ProposedBy, &out.ReviewedBy, &actorID, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update learned rule status: %w", err)
	}
	if scannedRepo.Valid {
		out.RepositoryID = store.ID(scannedRepo.String)
	}
	out.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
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
		`SELECT id, snapshot_id, path, content_digest, reviewed, reviewer, actor_id, reviewed_at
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
		var actorID sql.NullString
		if err := rows.Scan(&fr.ID, &fr.SnapshotID, &fr.Path, &fr.ContentDigest, &fr.Reviewed, &fr.Reviewer, &actorID, &fr.ReviewedAt); err != nil {
			return nil, fmt.Errorf("scan file review: %w", err)
		}
		fr.ActorID = store.ActorIDFromNull(actorID.Valid, actorID.String)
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
// (or all workspaces when workspaceID is empty) inside an optional inclusive
// range. Facts are read with workspace/range predicates and aggregated by the
// shared store.BuildWorkspaceDigestStats so Postgres, fallback and tests agree.
// No new index was added: digest reads are bounded to one workspace and the
// existing repository/snapshot join indexes cover current usage.
func (s *Store) GetWorkspaceDigestStats(ctx context.Context, workspaceID store.ID, rng store.DigestRange) (*store.WorkspaceDigestStats, error) {
	var fromParam, toParam any
	if rng.From != nil {
		fromParam = rng.From.UTC()
	}
	if rng.To != nil {
		toParam = rng.To.UTC()
	}
	in := store.DigestInput{}
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM repositories WHERE ($1 = '' OR workspace_id = $1)`,
		string(workspaceID)).Scan(&in.TotalRepositories); err != nil {
		return nil, fmt.Errorf("workspace digest repository count: %w", err)
	}

	snapRows, err := s.db.QueryContext(ctx, `
		SELECT sn.created_at
		FROM snapshots sn
		JOIN repositories r ON r.id = sn.repository_id
		WHERE ($1 = '' OR r.workspace_id = $1)
		  AND ($2::timestamptz IS NULL OR sn.created_at >= $2)
		  AND ($3::timestamptz IS NULL OR sn.created_at <= $3)
		ORDER BY sn.created_at, sn.id`, string(workspaceID), fromParam, toParam)
	if err != nil {
		return nil, fmt.Errorf("workspace digest snapshots: %w", err)
	}
	for snapRows.Next() {
		var createdAt time.Time
		if err := snapRows.Scan(&createdAt); err != nil {
			_ = snapRows.Close()
			return nil, fmt.Errorf("scan workspace digest snapshot: %w", err)
		}
		in.Snapshots = append(in.Snapshots, store.DigestSnapshotFact{CreatedAt: createdAt})
	}
	if err := snapRows.Err(); err != nil {
		_ = snapRows.Close()
		return nil, fmt.Errorf("iterate workspace digest snapshots: %w", err)
	}
	_ = snapRows.Close()

	runRows, err := s.db.QueryContext(ctx, `
		SELECT ru.created_at, ru.verdict, ru.state, ru.coverage
		FROM runs ru
		JOIN snapshots sn ON sn.id = ru.snapshot_id
		JOIN repositories r ON r.id = sn.repository_id
		WHERE ($1 = '' OR r.workspace_id = $1)
		  AND ($2::timestamptz IS NULL OR ru.created_at >= $2)
		  AND ($3::timestamptz IS NULL OR ru.created_at <= $3)
		ORDER BY ru.created_at, ru.id`, string(workspaceID), fromParam, toParam)
	if err != nil {
		return nil, fmt.Errorf("workspace digest runs: %w", err)
	}
	for runRows.Next() {
		var createdAt time.Time
		var verdict, state string
		var coverageRaw []byte
		if err := runRows.Scan(&createdAt, &verdict, &state, &coverageRaw); err != nil {
			_ = runRows.Close()
			return nil, fmt.Errorf("scan workspace digest run: %w", err)
		}
		fact := store.DigestRunFact{CreatedAt: createdAt, Verdict: verdict, State: state}
		if len(coverageRaw) > 0 && strings.TrimSpace(string(coverageRaw)) != "null" {
			var cov review.Coverage
			if err := json.Unmarshal(coverageRaw, &cov); err != nil {
				_ = runRows.Close()
				return nil, fmt.Errorf("unmarshal workspace digest coverage: %w", err)
			}
			fact.Coverage = &cov
		}
		in.Runs = append(in.Runs, fact)
	}
	if err := runRows.Err(); err != nil {
		_ = runRows.Close()
		return nil, fmt.Errorf("iterate workspace digest runs: %w", err)
	}
	_ = runRows.Close()

	findingRows, err := s.db.QueryContext(ctx, `
		SELECT ru.created_at, f.category, f.suppressed, f.disposition
		FROM findings f
		JOIN runs ru ON ru.id = f.run_id
		JOIN snapshots sn ON sn.id = ru.snapshot_id
		JOIN repositories r ON r.id = sn.repository_id
		WHERE ($1 = '' OR r.workspace_id = $1)
		  AND ($2::timestamptz IS NULL OR ru.created_at >= $2)
		  AND ($3::timestamptz IS NULL OR ru.created_at <= $3)
		ORDER BY ru.created_at, f.id`, string(workspaceID), fromParam, toParam)
	if err != nil {
		return nil, fmt.Errorf("workspace digest findings: %w", err)
	}
	for findingRows.Next() {
		var fact store.DigestFindingFact
		if err := findingRows.Scan(&fact.RunCreatedAt, &fact.Category, &fact.Suppressed, &fact.Disposition); err != nil {
			_ = findingRows.Close()
			return nil, fmt.Errorf("scan workspace digest finding: %w", err)
		}
		in.Findings = append(in.Findings, fact)
	}
	if err := findingRows.Err(); err != nil {
		_ = findingRows.Close()
		return nil, fmt.Errorf("iterate workspace digest findings: %w", err)
	}
	_ = findingRows.Close()

	ruleRows, err := s.db.QueryContext(ctx, `
		SELECT created_at, status
		FROM learned_rules
		WHERE ($1 = '' OR workspace_id = $1)
		  AND status IN ('proposed', 'approved')
		  AND ($2::timestamptz IS NULL OR created_at >= $2)
		  AND ($3::timestamptz IS NULL OR created_at <= $3)
		ORDER BY created_at, id`, string(workspaceID), fromParam, toParam)
	if err != nil {
		return nil, fmt.Errorf("workspace digest learned rules: %w", err)
	}
	for ruleRows.Next() {
		var fact store.DigestRuleFact
		if err := ruleRows.Scan(&fact.CreatedAt, &fact.Status); err != nil {
			_ = ruleRows.Close()
			return nil, fmt.Errorf("scan workspace digest learned rule: %w", err)
		}
		in.Rules = append(in.Rules, fact)
	}
	if err := ruleRows.Err(); err != nil {
		_ = ruleRows.Close()
		return nil, fmt.Errorf("iterate workspace digest learned rules: %w", err)
	}
	_ = ruleRows.Close()
	return store.BuildWorkspaceDigestStats(in), nil
}

// AggregateRunUsage returns recorded run usage for workspaceID (all
// workspaces when workspaceID is empty) inside the inclusive [from, to]
// window, grouped by repository, provider label and UTC day. The SQL query
// filters and attributes runs; the shared store.AggregateUsage grouping keeps
// unknown usage and cost in their own columns identically for every export
// path.
func (s *Store) AggregateRunUsage(ctx context.Context, workspaceID store.ID, from, to time.Time) ([]*store.UsageRow, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.full_name, ru.usage, ru.created_at
		FROM runs ru
		JOIN snapshots sn ON sn.id = ru.snapshot_id
		JOIN repositories r ON r.id = sn.repository_id
		WHERE ($1 = '' OR r.workspace_id = $1)
		  AND ru.created_at >= $2 AND ru.created_at <= $3
		ORDER BY ru.created_at, ru.id`,
		string(workspaceID), from.UTC(), to.UTC())
	if err != nil {
		return nil, fmt.Errorf("query run usage: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var facts []store.UsageFact
	for rows.Next() {
		var fullName string
		var usageRaw []byte
		var createdAt time.Time
		if err := rows.Scan(&fullName, &usageRaw, &createdAt); err != nil {
			return nil, fmt.Errorf("scan run usage: %w", err)
		}
		var usage *store.RunUsage
		if len(usageRaw) > 0 {
			if err := json.Unmarshal(usageRaw, &usage); err != nil {
				return nil, fmt.Errorf("unmarshal run usage: %w", err)
			}
		}
		facts = append(facts, store.UsageFact{Repository: fullName, CreatedAt: createdAt, Usage: usage})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate run usage: %w", err)
	}
	return store.AggregateUsage(facts), nil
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

// GetSecurityPosture aggregates security posture for workspaceID (all
// workspaces when empty) optionally narrowed to one repositoryID (all
// repositories when empty) inside an optional inclusive range. Facts are
// read with workspace/repository/range predicates and aggregated by the
// shared store.BuildSecurityPosture so Postgres, fallback and tests agree.
// No new index was added: posture reads are bounded to one workspace and
// the existing repository/snapshot/run join indexes cover current usage.
func (s *Store) GetSecurityPosture(ctx context.Context, workspaceID store.ID, repositoryID store.ID, rng store.DigestRange) (*store.SecurityPosture, error) {
	var fromParam, toParam any
	if rng.From != nil {
		fromParam = rng.From.UTC()
	}
	if rng.To != nil {
		toParam = rng.To.UTC()
	}
	wsID := string(workspaceID)
	repoID := string(repositoryID)

	in := store.SecurityPostureInput{Range: rng}

	// Repository count in scope.
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM repositories
		 WHERE ($1 = '' OR workspace_id = $1)
		   AND ($2 = '' OR id = $2)`,
		wsID, repoID).Scan(&in.TotalRepositories); err != nil {
		return nil, fmt.Errorf("posture repository count: %w", err)
	}

	// Snapshots in scope.
	snapRows, err := s.db.QueryContext(ctx, `
		SELECT sn.id, sn.created_at, sn.complete
		FROM snapshots sn
		JOIN repositories r ON r.id = sn.repository_id
		WHERE ($1 = '' OR r.workspace_id = $1)
		  AND ($2 = '' OR r.id = $2)
		  AND ($3::timestamptz IS NULL OR sn.created_at >= $3)
		  AND ($4::timestamptz IS NULL OR sn.created_at <= $4)
		ORDER BY sn.created_at, sn.id`, wsID, repoID, fromParam, toParam)
	if err != nil {
		return nil, fmt.Errorf("posture snapshots: %w", err)
	}
	for snapRows.Next() {
		var fact store.PostureSnapshotFact
		if err := snapRows.Scan(&fact.ID, &fact.CreatedAt, &fact.Complete); err != nil {
			_ = snapRows.Close()
			return nil, fmt.Errorf("scan posture snapshot: %w", err)
		}
		in.Snapshots = append(in.Snapshots, fact)
	}
	if err := snapRows.Err(); err != nil {
		_ = snapRows.Close()
		return nil, fmt.Errorf("iterate posture snapshots: %w", err)
	}
	_ = snapRows.Close()

	// Runs in scope (filtered by run.created_at, matching digest semantics).
	runRows, err := s.db.QueryContext(ctx, `
		SELECT ru.snapshot_id, ru.created_at, ru.state, ru.verdict, ru.coverage, ru.unanchored_results
		FROM runs ru
		JOIN snapshots sn ON sn.id = ru.snapshot_id
		JOIN repositories r ON r.id = sn.repository_id
		WHERE ($1 = '' OR r.workspace_id = $1)
		  AND ($2 = '' OR r.id = $2)
		  AND ($3::timestamptz IS NULL OR ru.created_at >= $3)
		  AND ($4::timestamptz IS NULL OR ru.created_at <= $4)
		ORDER BY ru.created_at, ru.id`, wsID, repoID, fromParam, toParam)
	if err != nil {
		return nil, fmt.Errorf("posture runs: %w", err)
	}
	for runRows.Next() {
		var fact store.PostureRunFact
		var coverageRaw, unanchoredRaw []byte
		if err := runRows.Scan(&fact.SnapshotID, &fact.CreatedAt, &fact.State, &fact.Verdict, &coverageRaw, &unanchoredRaw); err != nil {
			_ = runRows.Close()
			return nil, fmt.Errorf("scan posture run: %w", err)
		}
		if len(coverageRaw) > 0 && strings.TrimSpace(string(coverageRaw)) != "null" {
			var cov review.Coverage
			if err := json.Unmarshal(coverageRaw, &cov); err != nil {
				_ = runRows.Close()
				return nil, fmt.Errorf("unmarshal posture coverage: %w", err)
			}
			fact.Coverage = &cov
		}
		if len(unanchoredRaw) > 0 && strings.TrimSpace(string(unanchoredRaw)) != "null" {
			var unanchored []review.UnanchoredFinding
			if err := json.Unmarshal(unanchoredRaw, &unanchored); err != nil {
				_ = runRows.Close()
				return nil, fmt.Errorf("unmarshal posture unanchored: %w", err)
			}
			fact.Unanchored = unanchored
		}
		in.Runs = append(in.Runs, fact)
	}
	if err := runRows.Err(); err != nil {
		_ = runRows.Close()
		return nil, fmt.Errorf("iterate posture runs: %w", err)
	}
	_ = runRows.Close()

	// Findings in scope (filtered by their run's created_at, matching digest).
	findingRows, err := s.db.QueryContext(ctx, `
		SELECT ru.created_at, f.created_at, f.severity, f.category, f.suppressed, f.disposition, f.evidence
		FROM findings f
		JOIN runs ru ON ru.id = f.run_id
		JOIN snapshots sn ON sn.id = ru.snapshot_id
		JOIN repositories r ON r.id = sn.repository_id
		WHERE ($1 = '' OR r.workspace_id = $1)
		  AND ($2 = '' OR r.id = $2)
		  AND ($3::timestamptz IS NULL OR ru.created_at >= $3)
		  AND ($4::timestamptz IS NULL OR ru.created_at <= $4)
		ORDER BY ru.created_at, f.id`, wsID, repoID, fromParam, toParam)
	if err != nil {
		return nil, fmt.Errorf("posture findings: %w", err)
	}
	for findingRows.Next() {
		var fact store.PostureFindingFact
		var evidenceRaw []byte
		if err := findingRows.Scan(&fact.RunCreatedAt, &fact.CreatedAt, &fact.Severity, &fact.Category, &fact.Suppressed, &fact.Disposition, &evidenceRaw); err != nil {
			_ = findingRows.Close()
			return nil, fmt.Errorf("scan posture finding: %w", err)
		}
		if len(evidenceRaw) > 0 {
			evidence, err := store.UnmarshalEvidence(evidenceRaw)
			if err == nil && len(evidence) > 0 {
				fact.Path = evidence[0].Path
			}
		}
		in.Findings = append(in.Findings, fact)
	}
	if err := findingRows.Err(); err != nil {
		_ = findingRows.Close()
		return nil, fmt.Errorf("iterate posture findings: %w", err)
	}
	_ = findingRows.Close()

	return store.BuildSecurityPosture(in), nil
}
