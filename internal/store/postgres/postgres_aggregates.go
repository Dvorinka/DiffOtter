package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// UpdateRunSupport persists (or clears) the optional advisory supporting
// decision model summary for a run without touching state, verdict or findings.
func (s *Store) UpdateRunSupport(ctx context.Context, runID store.ID, support *review.SupportSummary) error {
	var raw []byte
	if support != nil {
		if err := review.ValidateSupportSummary(*support); err != nil {
			return fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
		}
		encoded, err := json.Marshal(support)
		if err != nil {
			return fmt.Errorf("marshal support summary: %w", err)
		}
		raw = encoded
	}
	res, err := s.db.ExecContext(ctx, `UPDATE runs SET support_summary=$1 WHERE id=$2`, raw, runID)
	if err != nil {
		return fmt.Errorf("update run support: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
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

// GetCompletionHealth aggregates finished / partial / incomplete / failed /
// pending run counts and top grouped causes for R50-01.
func (s *Store) GetCompletionHealth(ctx context.Context, workspaceID store.ID, rng store.DigestRange) (*store.CompletionHealth, error) {
	var fromParam, toParam any
	if rng.From != nil {
		fromParam = rng.From.UTC()
	}
	if rng.To != nil {
		toParam = rng.To.UTC()
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT ru.state,
		       ru.verdict,
		       CASE WHEN jsonb_typeof(ru.coverage->'skipped') = 'array' THEN jsonb_array_length(ru.coverage->'skipped') ELSE 0 END,
		       CASE WHEN jsonb_typeof(ru.incomplete_reasons) = 'array' THEN ru.incomplete_reasons ELSE '[]'::jsonb END
		FROM runs ru
		JOIN snapshots sn ON sn.id = ru.snapshot_id
		JOIN repositories r ON r.id = sn.repository_id
		WHERE ($1 = '' OR r.workspace_id = $1)
		  AND ($2::timestamptz IS NULL OR ru.created_at >= $2)
		  AND ($3::timestamptz IS NULL OR ru.created_at <= $3)`,
		string(workspaceID), fromParam, toParam)
	if err != nil {
		return nil, fmt.Errorf("completion health query: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var facts []store.CompletionRunFact
	for rows.Next() {
		var f store.CompletionRunFact
		var reasonsRaw []byte
		if err := rows.Scan(&f.State, &f.Verdict, &f.SkippedFiles, &reasonsRaw); err != nil {
			return nil, fmt.Errorf("scan completion health row: %w", err)
		}
		if len(reasonsRaw) > 0 {
			_ = json.Unmarshal(reasonsRaw, &f.IncompleteReasons)
		}
		facts = append(facts, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate completion health rows: %w", err)
	}
	return store.BuildCompletionHealth(facts), nil
}
