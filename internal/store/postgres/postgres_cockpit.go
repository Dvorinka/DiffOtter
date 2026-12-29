package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/rules"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// GetWorkspaceCockpit implements store.CockpitStore with bounded metadata queries.
func (s *Store) GetWorkspaceCockpit(ctx context.Context, workspaceID, project string, days int, learning store.CockpitLearningStatus) (*store.CockpitPayload, error) {
	if days <= 0 {
		days = 15
	}
	now := time.Now().UTC()
	since := now.Add(-time.Duration(days*2) * 24 * time.Hour)
	in := store.CockpitInput{
		Workspace: workspaceID,
		Project:   project,
		Days:      days,
		Now:       now,
		Learning:  learning,
	}

	var drafted int
	var lastRun sql.NullTime
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), MAX(created_at)
		FROM custom_rules
		WHERE ($1 = '' OR workspace_id = $1)
		  AND source = 'learned_reviews'`, workspaceID).Scan(&drafted, &lastRun); err == nil {
		in.Learning.DraftedCount = drafted
		if lastRun.Valid {
			in.Learning.LastRunAt = lastRun.Time.UTC().Format(time.RFC3339)
		}
	}

	// Only load patch bytes when bounded <= 256 KiB; never decode UTF-8 in SQL.
	snapRows, err := s.db.QueryContext(ctx, `
		SELECT s.id, repo.full_name, COALESCE(s.pull_request_number, 0), s.pr_title, s.pr_body,
		       CASE WHEN s.patch IS NOT NULL AND octet_length(s.patch) <= 262144 THEN s.patch ELSE NULL END,
		       s.issue_context, s.created_at
		FROM snapshots s
		JOIN repositories repo ON repo.id = s.repository_id
		WHERE ($1 = '' OR repo.workspace_id = $1)
		  AND ($2 = '' OR repo.id = $2 OR LOWER(repo.full_name) = LOWER($2))
		  AND s.created_at >= $3
		ORDER BY s.created_at DESC
		LIMIT 500`, workspaceID, project, since)
	if err != nil {
		return nil, fmt.Errorf("cockpit snapshots: %w", err)
	}
	for snapRows.Next() {
		var sf store.CockpitSnapshotFact
		var patchBytes []byte
		var issueRaw []byte
		if err := snapRows.Scan(&sf.SnapshotID, &sf.Repository, &sf.PullNumber, &sf.PRTitle, &sf.PRBody, &patchBytes, &issueRaw, &sf.CreatedAt); err != nil {
			_ = snapRows.Close()
			return nil, fmt.Errorf("scan cockpit snapshot: %w", err)
		}
		sf.Patch = patchBytes
		if len(issueRaw) > 0 {
			_ = json.Unmarshal(issueRaw, &sf.IssueContext)
		}
		in.Snapshots = append(in.Snapshots, sf)
	}
	if err := snapRows.Err(); err != nil {
		_ = snapRows.Close()
		return nil, fmt.Errorf("iterate cockpit snapshots: %w", err)
	}
	_ = snapRows.Close()

	runRows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.snapshot_id, repo.full_name, COALESCE(s.pull_request_number, 0), r.state, r.verdict,
		       r.created_at, r.completed_at, s.created_at
		FROM runs r
		JOIN snapshots s ON s.id = r.snapshot_id
		JOIN repositories repo ON repo.id = s.repository_id
		WHERE ($1 = '' OR repo.workspace_id = $1)
		  AND ($2 = '' OR repo.id = $2 OR LOWER(repo.full_name) = LOWER($2))
		  AND r.created_at >= $3
		ORDER BY r.created_at DESC
		LIMIT 1000`, workspaceID, project, since)
	if err != nil {
		return nil, fmt.Errorf("cockpit runs: %w", err)
	}
	for runRows.Next() {
		var rf store.CockpitRunFact
		var comp sql.NullTime
		if err := runRows.Scan(&rf.RunID, &rf.SnapshotID, &rf.Repository, &rf.PullNumber,
			&rf.State, &rf.Verdict, &rf.CreatedAt, &comp, &rf.SnapshotCreatedAt); err != nil {
			_ = runRows.Close()
			return nil, fmt.Errorf("scan cockpit run: %w", err)
		}
		if comp.Valid {
			t := comp.Time.UTC()
			rf.CompletedAt = &t
		}
		in.Runs = append(in.Runs, rf)
	}
	if err := runRows.Err(); err != nil {
		_ = runRows.Close()
		return nil, fmt.Errorf("iterate cockpit runs: %w", err)
	}
	_ = runRows.Close()

	findRows, err := s.db.QueryContext(ctx, `
		SELECT f.id, repo.full_name, COALESCE(s.pull_request_number, 0), s.id, f.severity, f.category,
		       f.message, f.evidence, f.disposition, f.lifecycle_state, f.created_at
		FROM findings f
		JOIN runs r ON r.id = f.run_id
		JOIN snapshots s ON s.id = r.snapshot_id
		JOIN repositories repo ON repo.id = s.repository_id
		WHERE ($1 = '' OR repo.workspace_id = $1)
		  AND ($2 = '' OR repo.id = $2 OR LOWER(repo.full_name) = LOWER($2))
		  AND f.suppressed = FALSE
		  AND f.created_at >= $3
		ORDER BY f.created_at DESC
		LIMIT 2000`, workspaceID, project, since)
	if err != nil {
		return nil, fmt.Errorf("cockpit findings: %w", err)
	}
	for findRows.Next() {
		var ff store.CockpitFindingFact
		var evRaw []byte
		if err := findRows.Scan(&ff.ID, &ff.Repository, &ff.PullNumber, &ff.SnapshotID,
			&ff.Severity, &ff.Category, &ff.Message, &evRaw, &ff.Disposition, &ff.LifecycleState, &ff.CreatedAt); err != nil {
			_ = findRows.Close()
			return nil, fmt.Errorf("scan cockpit finding: %w", err)
		}
		var ev []review.Evidence
		if len(evRaw) > 0 {
			_ = json.Unmarshal(evRaw, &ev)
			if len(ev) > 0 {
				ff.Path = ev[0].Path
			}
		}
		in.Findings = append(in.Findings, ff)
	}
	if err := findRows.Err(); err != nil {
		_ = findRows.Close()
		return nil, fmt.Errorf("iterate cockpit findings: %w", err)
	}
	_ = findRows.Close()

	return store.BuildCockpit(in), nil
}

// CollectPastReviewSignals fetches findings and review notes within since.
func (s *Store) CollectPastReviewSignals(ctx context.Context, workspaceID, repository string, since time.Time) ([]rules.PastFinding, []rules.PastNote, error) {
	fRows, err := s.db.QueryContext(ctx, `
		SELECT f.id, repo.full_name, COALESCE(s.pull_request_number, 0), s.pr_author,
		       f.category, f.severity, f.evidence, f.message,
		       f.disposition, f.disposition_note, f.disposition_by, f.lifecycle_state, f.created_at
		FROM findings f
		JOIN runs r ON r.id = f.run_id
		JOIN snapshots s ON s.id = r.snapshot_id
		JOIN repositories repo ON repo.id = s.repository_id
		WHERE ($1 = '' OR repo.workspace_id = $1)
		  AND ($2 = '' OR repo.id = $2 OR LOWER(repo.full_name) = LOWER($2))
		  AND f.suppressed = FALSE
		  AND f.created_at >= $3
		ORDER BY f.created_at DESC
		LIMIT 2000`, workspaceID, repository, since.UTC())
	if err != nil {
		return nil, nil, fmt.Errorf("collect past findings: %w", err)
	}
	var findings []rules.PastFinding
	for fRows.Next() {
		var pf rules.PastFinding
		var evRaw []byte
		if err := fRows.Scan(&pf.ID, &pf.Repository, &pf.PullNumber, &pf.PRAuthor,
			&pf.Category, &pf.Severity, &evRaw, &pf.Message,
			&pf.Disposition, &pf.DispositionNote, &pf.DispositionBy, &pf.LifecycleState, &pf.CreatedAt); err != nil {
			_ = fRows.Close()
			return nil, nil, fmt.Errorf("scan past finding: %w", err)
		}
		var ev []review.Evidence
		if len(evRaw) > 0 {
			_ = json.Unmarshal(evRaw, &ev)
			if len(ev) > 0 {
				pf.Path = ev[0].Path
			}
		}
		findings = append(findings, pf)
	}
	if err := fRows.Err(); err != nil {
		_ = fRows.Close()
		return nil, nil, err
	}
	_ = fRows.Close()

	nRows, err := s.db.QueryContext(ctx, `
		SELECT n.id, repo.full_name, COALESCE(s.pull_request_number, 0), s.pr_author, n.author, n.path, n.body, n.created_at
		FROM review_notes n
		JOIN snapshots s ON s.id = n.snapshot_id
		JOIN repositories repo ON repo.id = s.repository_id
		WHERE ($1 = '' OR repo.workspace_id = $1)
		  AND ($2 = '' OR repo.id = $2 OR LOWER(repo.full_name) = LOWER($2))
		  AND n.created_at >= $3
		ORDER BY n.created_at DESC
		LIMIT 1000`, workspaceID, repository, since.UTC())
	if err != nil {
		return nil, nil, fmt.Errorf("collect past notes: %w", err)
	}
	var notes []rules.PastNote
	for nRows.Next() {
		var pn rules.PastNote
		if err := nRows.Scan(&pn.ID, &pn.Repository, &pn.PullNumber, &pn.PRAuthor, &pn.Author, &pn.Path, &pn.Body, &pn.CreatedAt); err != nil {
			_ = nRows.Close()
			return nil, nil, fmt.Errorf("scan past note: %w", err)
		}
		notes = append(notes, pn)
	}
	if err := nRows.Err(); err != nil {
		_ = nRows.Close()
		return nil, nil, err
	}
	_ = nRows.Close()
	return findings, notes, nil
}
