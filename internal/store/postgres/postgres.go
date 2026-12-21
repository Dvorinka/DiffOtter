// Package postgres implements store.Store on top of Postgres using pgx's
// database/sql driver. The schema (internal/store/migrations/0001_initial.sql)
// must be applied to the target database before Open is used.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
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

// Repositories

func (s *Store) CreateRepository(ctx context.Context, r *store.Repository) error {
	r.ID = store.NewID("r")
	r.CreatedAt = time.Now().UTC()
	if err := r.Validate(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO repositories
		   (id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		r.ID, r.WorkspaceID, r.InstallationID, r.ProviderRepository, r.Owner, r.Name, r.FullName, r.RepositorySelection, r.CreatedAt)
	if err != nil {
		return fmt.Errorf("create repository: %w", err)
	}
	return nil
}

func (s *Store) GetRepository(ctx context.Context, id store.ID) (*store.Repository, error) {
	r := &store.Repository{}
	err := s.db.QueryRowContext(ctx,
		`SELECT id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, created_at FROM repositories WHERE id=$1`,
		id).Scan(&r.ID, &r.WorkspaceID, &r.InstallationID, &r.ProviderRepository, &r.Owner, &r.Name, &r.FullName, &r.RepositorySelection, &r.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get repository: %w", err)
	}
	return r, nil
}

func (s *Store) GetRepositoryByProvider(ctx context.Context, installationID int64, providerRepository store.ID) (*store.Repository, error) {
	r := &store.Repository{}
	err := s.db.QueryRowContext(ctx,
		`SELECT id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, created_at FROM repositories WHERE installation_id=$1 AND provider_repository_id=$2`,
		installationID, providerRepository).Scan(&r.ID, &r.WorkspaceID, &r.InstallationID, &r.ProviderRepository, &r.Owner, &r.Name, &r.FullName, &r.RepositorySelection, &r.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get repository by provider: %w", err)
	}
	return r, nil
}

func (s *Store) ListRepositories(ctx context.Context, workspaceID store.ID) ([]*store.Repository, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, created_at FROM repositories WHERE workspace_id=$1 ORDER BY created_at`,
		workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list repositories: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Repository
	for rows.Next() {
		r := &store.Repository{}
		if err := rows.Scan(&r.ID, &r.WorkspaceID, &r.InstallationID, &r.ProviderRepository, &r.Owner, &r.Name, &r.FullName, &r.RepositorySelection, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan repository: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate repositories: %w", err)
	}
	return out, nil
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

func (s *Store) ListDeliveries(ctx context.Context) ([]*store.Delivery, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, event, delivery_id, body, created_at FROM deliveries ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("list deliveries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Delivery
	for rows.Next() {
		d := &store.Delivery{}
		if err := rows.Scan(&d.ID, &d.Event, &d.DeliveryID, &d.Body, &d.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan delivery: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deliveries: %w", err)
	}
	return out, nil
}

func (s *Store) GetDelivery(ctx context.Context, id store.ID) (*store.Delivery, error) {
	d := &store.Delivery{}
	err := s.db.QueryRowContext(ctx,
		`SELECT id, event, delivery_id, body, created_at FROM deliveries WHERE id=$1`, id).
		Scan(&d.ID, &d.Event, &d.DeliveryID, &d.Body, &d.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get delivery: %w", err)
	}
	return d, nil
}

// Snapshots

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
	var prNumber sql.NullInt64
	if sn.PullRequestNumber != 0 {
		prNumber = sql.NullInt64{Int64: sn.PullRequestNumber, Valid: true}
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO snapshots (id, repository_id, pull_request_number, mode, base, head, patch_digest, patch, complete, incomplete_reasons, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		sn.ID, sn.RepositoryID, prNumber, sn.Mode, sn.Base, sn.Head, sn.PatchDigest, sn.Patch, sn.Complete, reasons, sn.CreatedAt)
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
	var prNumber sql.NullInt64
	if sn.PullRequestNumber != 0 {
		prNumber = sql.NullInt64{Int64: sn.PullRequestNumber, Valid: true}
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE snapshots SET pull_request_number=$1, mode=$2, base=$3, head=$4, patch_digest=$5, patch=$6, complete=$7, incomplete_reasons=$8 WHERE id=$9`,
		prNumber, sn.Mode, sn.Base, sn.Head, sn.PatchDigest, sn.Patch, sn.Complete, reasons, sn.ID)
	if err != nil {
		return fmt.Errorf("update snapshot: %w", err)
	}
	return nil
}

func (s *Store) GetSnapshot(ctx context.Context, id store.ID) (*store.Snapshot, error) {
	sn := &store.Snapshot{}
	var reasons []byte
	var prNumber sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT id, repository_id, pull_request_number, mode, base, head, patch_digest, patch, complete, incomplete_reasons, created_at FROM snapshots WHERE id=$1`,
		id).Scan(&sn.ID, &sn.RepositoryID, &prNumber, &sn.Mode, &sn.Base, &sn.Head, &sn.PatchDigest, &sn.Patch, &sn.Complete, &reasons, &sn.CreatedAt)
	sn.PullRequestNumber = prNumber.Int64
	if err == sql.ErrNoRows {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get snapshot: %w", err)
	}
	if err := json.Unmarshal(reasons, &sn.IncompleteReasons); err != nil {
		return nil, fmt.Errorf("unmarshal incomplete reasons: %w", err)
	}
	return sn, nil
}

func (s *Store) ListSnapshots(ctx context.Context, repositoryID store.ID) ([]*store.Snapshot, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, repository_id, pull_request_number, mode, base, head, patch_digest, patch, complete, incomplete_reasons, created_at FROM snapshots WHERE repository_id=$1 ORDER BY created_at`,
		repositoryID)
	if err != nil {
		return nil, fmt.Errorf("list snapshots: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Snapshot
	for rows.Next() {
		sn := &store.Snapshot{}
		var reasons []byte
		var prNumber sql.NullInt64
		if err := rows.Scan(&sn.ID, &sn.RepositoryID, &prNumber, &sn.Mode, &sn.Base, &sn.Head, &sn.PatchDigest, &sn.Patch, &sn.Complete, &reasons, &sn.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan snapshot: %w", err)
		}
		sn.PullRequestNumber = prNumber.Int64
		if err := json.Unmarshal(reasons, &sn.IncompleteReasons); err != nil {
			return nil, fmt.Errorf("unmarshal incomplete reasons: %w", err)
		}
		out = append(out, sn)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate snapshots: %w", err)
	}
	return out, nil
}

// Runs

func (s *Store) CreateRun(ctx context.Context, r *store.Run) error {
	r.ID = store.NewID("run")
	r.CreatedAt = time.Now().UTC()
	if err := r.Validate(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO runs (id, snapshot_id, policy_revision, state, verdict, created_at, completed_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		r.ID, r.SnapshotID, r.PolicyRevision, r.State, r.Verdict, r.CreatedAt, r.CompletedAt)
	if err != nil {
		return fmt.Errorf("create run: %w", err)
	}
	return nil
}

func (s *Store) GetRun(ctx context.Context, id store.ID) (*store.Run, error) {
	r := &store.Run{}
	var completedAt sql.NullTime
	err := s.db.QueryRowContext(ctx,
		`SELECT id, snapshot_id, policy_revision, state, verdict, created_at, completed_at FROM runs WHERE id=$1`,
		id).Scan(&r.ID, &r.SnapshotID, &r.PolicyRevision, &r.State, &r.Verdict, &r.CreatedAt, &completedAt)
	if err == sql.ErrNoRows {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get run: %w", err)
	}
	if completedAt.Valid {
		r.CompletedAt = &completedAt.Time
	}
	return r, nil
}

func (s *Store) ListRunsBySnapshot(ctx context.Context, snapshotID store.ID) ([]*store.Run, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, snapshot_id, policy_revision, state, verdict, created_at, completed_at FROM runs WHERE snapshot_id=$1 ORDER BY created_at`,
		snapshotID)
	if err != nil {
		return nil, fmt.Errorf("list runs by snapshot: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Run
	for rows.Next() {
		r := &store.Run{}
		var completedAt sql.NullTime
		if err := rows.Scan(&r.ID, &r.SnapshotID, &r.PolicyRevision, &r.State, &r.Verdict, &r.CreatedAt, &completedAt); err != nil {
			return nil, fmt.Errorf("scan run: %w", err)
		}
		if completedAt.Valid {
			r.CompletedAt = &completedAt.Time
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate runs: %w", err)
	}
	return out, nil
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

func (s *Store) RecordFinding(ctx context.Context, f *store.Finding) error {
	f.ID = store.NewID("f")
	f.CreatedAt = time.Now().UTC()
	if err := f.Validate(); err != nil {
		return err
	}
	evidence, err := store.MarshalEvidence(f.Evidence)
	if err != nil {
		return fmt.Errorf("marshal evidence: %w", err)
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO findings (id, run_id, severity, category, message, evidence, suppressed, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		f.ID, f.RunID, f.Severity, f.Category, f.Message, evidence, f.Suppressed, f.CreatedAt)
	if err != nil {
		return fmt.Errorf("record finding: %w", err)
	}
	return nil
}

func (s *Store) ListFindings(ctx context.Context, runID store.ID) ([]*store.Finding, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, run_id, severity, category, message, evidence, suppressed, created_at FROM findings WHERE run_id=$1 ORDER BY created_at`,
		runID)
	if err != nil {
		return nil, fmt.Errorf("list findings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Finding
	for rows.Next() {
		f := &store.Finding{}
		var evidence []byte
		if err := rows.Scan(&f.ID, &f.RunID, &f.Severity, &f.Category, &f.Message, &evidence, &f.Suppressed, &f.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan finding: %w", err)
		}
		ev, err := store.UnmarshalEvidence(evidence)
		if err != nil {
			return nil, fmt.Errorf("unmarshal evidence: %w", err)
		}
		f.Evidence = ev
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate findings: %w", err)
	}
	return out, nil
}
