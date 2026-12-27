package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/migrations"
)

// Snapshots

const snapshotMetaColumns = `id, repository_id, pull_request_number, pr_title, pr_body, pr_author, pr_url, base_ref, head_ref, issue_context, mode, base, head, patch_digest, complete, incomplete_reasons, skipped_files, created_at`
const snapshotFullColumns = `id, repository_id, pull_request_number, pr_title, pr_body, pr_author, pr_url, base_ref, head_ref, issue_context, mode, base, head, patch_digest, patch, complete, incomplete_reasons, skipped_files, created_at`

func scanSnapshot(scan func(...any) error, withPatch bool) (*store.Snapshot, error) {
	sn := &store.Snapshot{}
	var reasons, skipped, issueRaw []byte
	var prNumber sql.NullInt64
	var prBody sql.NullString
	var err error
	if withPatch {
		err = scan(&sn.ID, &sn.RepositoryID, &prNumber, &sn.PRTitle, &prBody, &sn.PRAuthor, &sn.PRURL, &sn.BaseRef, &sn.HeadRef, &issueRaw, &sn.Mode, &sn.Base, &sn.Head, &sn.PatchDigest, &sn.Patch, &sn.Complete, &reasons, &skipped, &sn.CreatedAt)
	} else {
		err = scan(&sn.ID, &sn.RepositoryID, &prNumber, &sn.PRTitle, &prBody, &sn.PRAuthor, &sn.PRURL, &sn.BaseRef, &sn.HeadRef, &issueRaw, &sn.Mode, &sn.Base, &sn.Head, &sn.PatchDigest, &sn.Complete, &reasons, &skipped, &sn.CreatedAt)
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
	if len(skipped) > 0 {
		if err := json.Unmarshal(skipped, &sn.SkippedFiles); err != nil {
			return nil, fmt.Errorf("unmarshal skipped files: %w", err)
		}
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
	skipped, err := json.Marshal(sn.SkippedFiles)
	if err != nil {
		return fmt.Errorf("marshal skipped files: %w", err)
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
		`INSERT INTO snapshots (id, repository_id, pull_request_number, pr_title, pr_body, pr_author, pr_url, base_ref, head_ref, issue_context, mode, base, head, patch_digest, patch, complete, incomplete_reasons, skipped_files, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
		sn.ID, sn.RepositoryID, prNumber, sn.PRTitle, sn.PRBody, sn.PRAuthor, sn.PRURL, sn.BaseRef, sn.HeadRef, issueJSON, sn.Mode, sn.Base, sn.Head, sn.PatchDigest, sn.Patch, sn.Complete, reasons, skipped, sn.CreatedAt)
	if err != nil {
		return fmt.Errorf("create snapshot: %w", err)
	}
	s.publishSnapshotEvent(ctx, store.EventSnapshotCaptured, sn.ID)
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
	skipped, err := json.Marshal(sn.SkippedFiles)
	if err != nil {
		return fmt.Errorf("marshal skipped files: %w", err)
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
		`UPDATE snapshots SET pull_request_number=$1, pr_title=$2, pr_body=$3, pr_author=$4, pr_url=$5, base_ref=$6, head_ref=$7, issue_context=$8, mode=$9, base=$10, head=$11, patch_digest=$12, patch=$13, complete=$14, incomplete_reasons=$15, skipped_files=$16 WHERE id=$17`,
		prNumber, sn.PRTitle, sn.PRBody, sn.PRAuthor, sn.PRURL, sn.BaseRef, sn.HeadRef, issueJSON, sn.Mode, sn.Base, sn.Head, sn.PatchDigest, sn.Patch, sn.Complete, reasons, skipped, sn.ID)
	if err != nil {
		return fmt.Errorf("update snapshot: %w", err)
	}
	s.publishSnapshotEvent(ctx, store.EventSnapshotUpdated, sn.ID)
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

// ListSnapshotsMetaByPullRequest returns snapshot metadata for one pull request
// without loading patch bytes, using the (repository_id, pull_request_number,
// created_at, id) index added in migration 0029.
func (s *Store) ListSnapshotsMetaByPullRequest(ctx context.Context, repositoryID store.ID, pullRequestNumber int64) ([]*store.Snapshot, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+snapshotMetaColumns+` FROM snapshots WHERE repository_id=$1 AND pull_request_number=$2 ORDER BY created_at, id`,
		repositoryID, pullRequestNumber)
	if err != nil {
		return nil, fmt.Errorf("list snapshots meta by pull request: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*store.Snapshot
	for rows.Next() {
		sn, err := scanSnapshot(rows.Scan, false)
		if err != nil {
			return nil, fmt.Errorf("scan snapshot meta by pull request: %w", err)
		}
		out = append(out, sn)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate snapshots meta by pull request: %w", err)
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
