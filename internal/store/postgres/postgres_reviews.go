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
)

// Runs

const runColumns = `id, snapshot_id, policy_revision, policy_source, state, verdict, coverage, incomplete_reasons, unanchored_results, docstring_suggestions, merge_risk, premerge_checks, finishing_touches, usage, created_at, completed_at, support_summary`

func scanRun(scan func(...any) error) (*store.Run, error) {
	r := &store.Run{}
	var completedAt sql.NullTime
	var policySource string
	var coverageRaw, reasonsRaw, unanchoredRaw, docstringsRaw, mergeRiskRaw, premergeChecksRaw, finishingTouchesRaw, usageRaw, supportSummaryRaw []byte
	if err := scan(&r.ID, &r.SnapshotID, &r.PolicyRevision, &policySource, &r.State, &r.Verdict, &coverageRaw, &reasonsRaw, &unanchoredRaw, &docstringsRaw, &mergeRiskRaw, &premergeChecksRaw, &finishingTouchesRaw, &usageRaw, &r.CreatedAt, &completedAt, &supportSummaryRaw); err != nil {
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
	if len(supportSummaryRaw) > 0 {
		var summary review.SupportSummary
		if err := json.Unmarshal(supportSummaryRaw, &summary); err != nil {
			return nil, fmt.Errorf("unmarshal support summary: %w", err)
		}
		r.Support = &summary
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
	if len(reasons) == 0 || string(reasons) == "null" {
		reasons = []byte("[]")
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
	var supportSummary []byte
	if r.Support != nil {
		supportSummary, err = json.Marshal(r.Support)
		if err != nil {
			return err
		}
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO runs (id, snapshot_id, policy_revision, policy_source, state, verdict, coverage, incomplete_reasons, unanchored_results, docstring_suggestions, merge_risk, premerge_checks, finishing_touches, usage, created_at, completed_at, support_summary)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		r.ID, r.SnapshotID, r.PolicyRevision, r.PolicySource, r.State, r.Verdict, coverage, reasons, unanchored, docstrings, mergeRisk, premergeChecks, finishingTouches, usage, r.CreatedAt, r.CompletedAt, supportSummary)
	if err != nil {
		return fmt.Errorf("create run: %w", err)
	}
	s.publishRunEvent(ctx, store.EventRunUpdated, r.ID)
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

// ListQueuedFullRuns returns pending runs explicitly requested via
// POST /v1/snapshots/{snapshotId}/runs {"mode":"full"} so the worker can
// execute them with the active provider chain (R50-17).
func (s *Store) ListQueuedFullRuns(ctx context.Context, limit int) ([]*store.Run, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+runColumns+` FROM runs
		 WHERE state='pending' AND usage->>'basis'='queued-full-review'
		 ORDER BY created_at
		 LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list queued full runs: %w", err)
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
		return nil, fmt.Errorf("iterate queued full runs: %w", err)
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
	if incompleteReasons == nil {
		reasonsJSON = []byte("[]")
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
		support     []byte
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
		var support []byte
		if f.Support != nil {
			support, err = json.Marshal(f.Support)
			if err != nil {
				return fmt.Errorf("marshal finding support: %w", err)
			}
		}
		prepped = append(prepped, prepared{f, evidence, suggestions, support})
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
		fingerprint := p.finding.Fingerprint
		if fingerprint == "" {
			path := ""
			if len(p.finding.Evidence) > 0 {
				path = p.finding.Evidence[0].Path
			}
			fingerprint = store.ComputeFindingFingerprint(p.finding.Category, path, p.finding.Message)
		}
		lifecycle := p.finding.LifecycleState
		if lifecycle == "" {
			lifecycle = store.LifecyclePosted
		}
		var resolvedSnap any
		if p.finding.ResolvedInSnapshotID != "" {
			resolvedSnap = p.finding.ResolvedInSnapshotID
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO findings (id, run_id, severity, category, message, evidence, suggestions, suppressed, suppression_reason, disposition, disposition_note, disposition_by, disposition_at, version, created_at, support, lifecycle_state, fingerprint, resolved_in_snapshot_id)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
			p.finding.ID, p.finding.RunID, p.finding.Severity, p.finding.Category, p.finding.Message, p.evidence, p.suggestions, p.finding.Suppressed, p.finding.SuppressionReason, disposition, p.finding.DispositionNote, p.finding.DispositionBy, p.finding.DispositionAt, version, p.finding.CreatedAt, p.support, lifecycle, fingerprint, resolvedSnap); err != nil {
			return fmt.Errorf("record finding: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit complete run: %w", err)
	}
	s.publishRunEvent(ctx, store.EventRunUpdated, runID)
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

const findingColumns = `id, run_id, severity, category, message, evidence, suggestions, suppressed, suppression_reason, disposition, disposition_note, disposition_by, disposition_at, version, created_at, support, COALESCE(lifecycle_state, 'posted'), COALESCE(fingerprint, ''), COALESCE(resolved_in_snapshot_id, '')`

func scanFinding(scan func(...any) error) (*store.Finding, error) {
	f := &store.Finding{}
	var evidence []byte
	var suggestions []byte
	var supportRaw []byte
	var dispositionAt sql.NullTime
	if err := scan(&f.ID, &f.RunID, &f.Severity, &f.Category, &f.Message, &evidence, &suggestions, &f.Suppressed, &f.SuppressionReason, &f.Disposition, &f.DispositionNote, &f.DispositionBy, &dispositionAt, &f.Version, &f.CreatedAt, &supportRaw, &f.LifecycleState, &f.Fingerprint, &f.ResolvedInSnapshotID); err != nil {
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
	if len(supportRaw) > 0 {
		var support review.FindingSupport
		if err := json.Unmarshal(supportRaw, &support); err != nil {
			return nil, fmt.Errorf("unmarshal finding support: %w", err)
		}
		f.Support = &support
	}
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
	var supportJSON []byte
	if f.Support != nil {
		supportJSON, err = json.Marshal(f.Support)
		if err != nil {
			return fmt.Errorf("marshal finding support: %w", err)
		}
	}
	if f.Fingerprint == "" {
		path := ""
		if len(f.Evidence) > 0 {
			path = f.Evidence[0].Path
		}
		f.Fingerprint = store.ComputeFindingFingerprint(f.Category, path, f.Message)
	}
	if f.LifecycleState == "" {
		f.LifecycleState = store.LifecyclePosted
	}
	var resolvedSnap any
	if f.ResolvedInSnapshotID != "" {
		resolvedSnap = f.ResolvedInSnapshotID
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO findings (id, run_id, severity, category, message, evidence, suggestions, suppressed, suppression_reason, disposition, disposition_note, disposition_by, disposition_at, version, created_at, support, lifecycle_state, fingerprint, resolved_in_snapshot_id)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
		f.ID, f.RunID, f.Severity, f.Category, f.Message, evidence, suggestions, f.Suppressed, f.SuppressionReason, f.Disposition, f.DispositionNote, f.DispositionBy, f.DispositionAt, f.Version, f.CreatedAt, supportJSON, f.LifecycleState, f.Fingerprint, resolvedSnap)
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
	s.publishFindingEvent(ctx, store.EventFindingDispositionUpdated, id)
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
	s.publishSnapshotEvent(ctx, store.EventSnapshotUpdated, out.SnapshotID)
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
	s.publishSnapshotEvent(ctx, store.EventSnapshotUpdated, out.SnapshotID)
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
	s.publishSnapshotEvent(ctx, store.EventSnapshotUpdated, out.SnapshotID)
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
