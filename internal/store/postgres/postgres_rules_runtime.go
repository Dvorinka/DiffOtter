package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/rules"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func (s *Store) ListCustomRules(ctx context.Context, workspaceID string) ([]*store.CustomRule, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, COALESCE(repository_id, ''), rule_key, title, category,
		       severity, path_pattern, instruction, mode, source, paused_reason, enabled,
		       created_at, updated_at
		FROM custom_rules
		WHERE ($1 = '' OR workspace_id = $1)
		ORDER BY created_at DESC, id ASC`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list custom rules: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []*store.CustomRule{}
	for rows.Next() {
		r := &store.CustomRule{}
		if err := rows.Scan(&r.ID, &r.WorkspaceID, &r.RepositoryID, &r.RuleKey, &r.Title,
			&r.Category, &r.Severity, &r.PathPattern, &r.Instruction, &r.Mode,
			&r.Source, &r.PausedReason, &r.Enabled, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan custom rule: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) SaveCustomRule(ctx context.Context, r *store.CustomRule) error {
	if r == nil || r.Title == "" || r.Instruction == "" {
		return fmt.Errorf("%w: rule title and instruction are required", store.ErrInvalidInput)
	}
	if r.ID == "" {
		r.ID = string(store.NewID("crule_"))
	}
	if r.Category == "" {
		r.Category = "correctness"
	}
	if r.Severity == "" {
		r.Severity = "warning"
	}
	if r.Mode == "" {
		r.Mode = "active"
	}
	if r.Source == "" {
		r.Source = "custom"
	}
	now := time.Now().UTC()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now
	}
	r.UpdatedAt = now
	var repoID any
	if r.RepositoryID != "" {
		repoID = r.RepositoryID
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO custom_rules (id, workspace_id, repository_id, rule_key, title, category,
			severity, path_pattern, instruction, mode, source, paused_reason, enabled, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		ON CONFLICT (id) DO UPDATE SET
			title = EXCLUDED.title,
			category = EXCLUDED.category,
			severity = EXCLUDED.severity,
			path_pattern = EXCLUDED.path_pattern,
			instruction = EXCLUDED.instruction,
			mode = EXCLUDED.mode,
			paused_reason = EXCLUDED.paused_reason,
			enabled = EXCLUDED.enabled,
			updated_at = EXCLUDED.updated_at`,
		r.ID, r.WorkspaceID, repoID, r.RuleKey, r.Title, r.Category,
		r.Severity, r.PathPattern, r.Instruction, r.Mode, r.Source, r.PausedReason,
		r.Enabled, r.CreatedAt, r.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save custom rule: %w", err)
	}
	return nil
}

func (s *Store) DeleteCustomRule(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM custom_rules WHERE id=$1`, id)
	if err != nil {
		return fmt.Errorf("delete custom rule: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) ListRuleStats(ctx context.Context, workspaceID string) ([]*store.RuleStat, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT workspace_id, rule_key, total_findings, fixed_count, dismissed_count,
		       merged_open_count, suggested_pause, updated_at
		FROM rule_stats
		WHERE ($1 = '' OR workspace_id = $1)
		ORDER BY suggested_pause DESC, total_findings DESC, rule_key ASC`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list rule stats: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []*store.RuleStat{}
	for rows.Next() {
		st := &store.RuleStat{}
		if err := rows.Scan(&st.WorkspaceID, &st.RuleKey, &st.TotalFindings,
			&st.FixedCount, &st.DismissedCount, &st.MergedOpenCount,
			&st.SuggestedPause, &st.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan rule stat: %w", err)
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *Store) RecordRuleOutcome(ctx context.Context, workspaceID, ruleKey string, deltaTotal, deltaFixed, deltaDismissed, deltaMergedOpen int) error {
	if workspaceID == "" || ruleKey == "" {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin record rule outcome: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var total, fixed int
	err = tx.QueryRowContext(ctx, `
		INSERT INTO rule_stats (workspace_id, rule_key, total_findings, fixed_count, dismissed_count, merged_open_count, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,now())
		ON CONFLICT (workspace_id, rule_key) DO UPDATE SET
			total_findings = rule_stats.total_findings + EXCLUDED.total_findings,
			fixed_count = rule_stats.fixed_count + EXCLUDED.fixed_count,
			dismissed_count = rule_stats.dismissed_count + EXCLUDED.dismissed_count,
			merged_open_count = rule_stats.merged_open_count + EXCLUDED.merged_open_count,
			updated_at = now()
		RETURNING total_findings, fixed_count`,
		workspaceID, ruleKey, deltaTotal, deltaFixed, deltaDismissed, deltaMergedOpen).Scan(&total, &fixed)
	if err != nil {
		return fmt.Errorf("upsert rule stat: %w", err)
	}
	suggested := rules.ShouldSuggestPause(total, fixed)
	if _, err := tx.ExecContext(ctx,
		`UPDATE rule_stats SET suggested_pause=$1 WHERE workspace_id=$2 AND rule_key=$3`,
		suggested, workspaceID, ruleKey); err != nil {
		return fmt.Errorf("update suggested_pause: %w", err)
	}
	return tx.Commit()
}

func (s *Store) ListRuntimeSettings(ctx context.Context) ([]*store.RuntimeSetting, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT key, value, secret, updated_by, updated_at
		FROM runtime_settings
		ORDER BY key ASC`)
	if err != nil {
		return nil, fmt.Errorf("list runtime settings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []*store.RuntimeSetting{}
	for rows.Next() {
		rs := &store.RuntimeSetting{}
		if err := rows.Scan(&rs.Key, &rs.Value, &rs.Secret, &rs.UpdatedBy, &rs.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan runtime setting: %w", err)
		}
		out = append(out, rs)
	}
	return out, rows.Err()
}

func (s *Store) UpsertRuntimeSetting(ctx context.Context, rs *store.RuntimeSetting) error {
	if rs == nil || rs.Key == "" {
		return fmt.Errorf("%w: runtime setting key is required", store.ErrInvalidInput)
	}
	if rs.UpdatedBy == "" {
		rs.UpdatedBy = "operator"
	}
	rs.UpdatedAt = time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO runtime_settings (key, value, secret, updated_by, updated_at)
		VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (key) DO UPDATE SET
			value = EXCLUDED.value,
			secret = EXCLUDED.secret,
			updated_by = EXCLUDED.updated_by,
			updated_at = EXCLUDED.updated_at`,
		rs.Key, rs.Value, rs.Secret, rs.UpdatedBy, rs.UpdatedAt)
	if err != nil {
		return fmt.Errorf("upsert runtime setting: %w", err)
	}
	return nil
}

func (s *Store) DeleteRuntimeSetting(ctx context.Context, key string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM runtime_settings WHERE key=$1`, key)
	if err != nil {
		return fmt.Errorf("delete runtime setting: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) DismissRepositoryNotice(ctx context.Context, repoID store.ID) error {
	res, err := s.db.ExecContext(ctx, `UPDATE repositories SET notice_dismissed_at=now() WHERE id=$1`, string(repoID))
	if err != nil {
		return fmt.Errorf("dismiss repository notice: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// MarkFindingsFixedByFingerprint marks open/posted findings from prior
// snapshots of the same PR whose fingerprint disappeared in the new snapshot
// as lifecycle_state='fixed' (R50-11).
func (s *Store) MarkFindingsFixedByFingerprint(ctx context.Context, repoID store.ID, pullNumber int64, newSnapshotID store.ID, currentFingerprints map[string]bool) (int, []string, error) {
	if pullNumber <= 0 {
		return 0, nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT f.id, f.category, f.fingerprint, f.message
		FROM findings f
		JOIN runs r ON r.id = f.run_id
		JOIN snapshots s ON s.id = r.snapshot_id
		WHERE s.repository_id = $1
		  AND s.pull_request_number = $2
		  AND s.id <> $3
		  AND f.suppressed = FALSE
		  AND f.lifecycle_state = 'posted'`,
		string(repoID), pullNumber, string(newSnapshotID))
	if err != nil {
		return 0, nil, fmt.Errorf("query prior findings: %w", err)
	}
	type candidate struct {
		id, category, fp string
	}
	var toFix []candidate
	for rows.Next() {
		var id, cat, fp, msg string
		if err := rows.Scan(&id, &cat, &fp, &msg); err != nil {
			_ = rows.Close()
			return 0, nil, err
		}
		if fp == "" {
			fp = store.ComputeFindingFingerprint(cat, "", msg)
		}
		if !currentFingerprints[fp] {
			toFix = append(toFix, candidate{id: id, category: cat, fp: fp})
		}
	}
	if err := rows.Close(); err != nil {
		return 0, nil, err
	}
	if len(toFix) == 0 {
		return 0, nil, nil
	}
	var cats []string
	fixed := 0
	for _, c := range toFix {
		res, err := s.db.ExecContext(ctx, `
			UPDATE findings
			SET lifecycle_state = $1, resolved_in_snapshot_id = $2
			WHERE id = $3 AND lifecycle_state = 'posted'`,
			store.LifecycleFixed, string(newSnapshotID), c.id)
		if err != nil {
			return fixed, cats, fmt.Errorf("mark finding fixed: %w", err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			fixed++
			cats = append(cats, c.category)
		}
	}
	return fixed, cats, nil
}

// ListDeliveriesMeta returns delivery metadata newest-first without reading
// the potentially large raw body column.
func (s *Store) ListDeliveriesMeta(ctx context.Context, limit int) ([]*store.Delivery, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, forge, event, delivery_id, work_state, attempts, claimed_at, next_attempt_at, last_error, created_at
		FROM deliveries
		ORDER BY created_at DESC, id DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list deliveries meta: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []*store.Delivery{}
	for rows.Next() {
		d := &store.Delivery{}
		var claimedAt, nextAt sql.NullTime
		if err := rows.Scan(&d.ID, &d.Forge, &d.Event, &d.DeliveryID, &d.WorkState, &d.Attempts,
			&claimedAt, &nextAt, &d.LastError, &d.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan delivery meta: %w", err)
		}
		if claimedAt.Valid {
			t := claimedAt.Time.UTC()
			d.ClaimedAt = &t
		}
		if nextAt.Valid {
			t := nextAt.Time.UTC()
			d.NextAttemptAt = &t
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// GetOverview returns the consolidated Overview payload in compact metadata
// queries. It never selects snapshots.patch or deliveries.body.
func (s *Store) GetOverview(ctx context.Context, workspaceID string, project string, includeInactive bool) (*store.OverviewPayload, error) {
	now := time.Now().UTC()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	out := &store.OverviewPayload{
		Workspace:         workspaceID,
		Project:           project,
		Lanes:             []store.ProjectLane{},
		DisconnectedRepos: []store.ProjectLane{},
		PRs:               []store.OverviewPRRow{},
		CLIRuns:           []store.OverviewPRRow{},
	}

	repoRows, err := s.db.QueryContext(ctx, `
		SELECT id, owner, name, full_name, access_state, last_error, notice_dismissed_at
		FROM repositories
		WHERE ($1 = '' OR workspace_id = $1)
		ORDER BY full_name ASC`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("overview repos: %w", err)
	}
	defer func() { _ = repoRows.Close() }()
	laneMap := map[string]*store.ProjectLane{}
	var repoOrder []string
	for repoRows.Next() {
		var id, owner, name, fullName, accessState, lastErr string
		var dismissed sql.NullTime
		if err := repoRows.Scan(&id, &owner, &name, &fullName, &accessState, &lastErr, &dismissed); err != nil {
			return nil, err
		}
		lane := &store.ProjectLane{
			RepositoryID:    id,
			Owner:           owner,
			Name:            name,
			FullName:        fullName,
			AccessState:     accessState,
			LastError:       lastErr,
			NoticeDismissed: dismissed.Valid,
			Active:          accessState == store.RepositoryActive,
		}
		laneMap[id] = lane
		repoOrder = append(repoOrder, id)
	}
	if err := repoRows.Err(); err != nil {
		return nil, err
	}

	// Latest snapshot per (repository_id, pull_request_number) without patch bytes.
	prRows, err := s.db.QueryContext(ctx, `
		WITH latest_snaps AS (
			SELECT DISTINCT ON (s.repository_id, s.pull_request_number)
				s.id, s.repository_id, s.pull_request_number, s.pr_title, s.pr_author,
				s.base_ref, s.head_ref, s.created_at
			FROM snapshots s
			JOIN repositories repo ON repo.id = s.repository_id
			WHERE ($1 = '' OR repo.workspace_id = $1)
			  AND s.pull_request_number > 0
			ORDER BY s.repository_id, s.pull_request_number, s.created_at DESC
		),
		latest_runs AS (
			SELECT DISTINCT ON (r.snapshot_id)
				r.id, r.snapshot_id, r.state, r.verdict,
				COALESCE((r.merge_risk->>'level')::int, 0) AS risk_level,
				COALESCE(r.merge_risk->>'levelName', '') AS risk_name,
				r.created_at
			FROM runs r
			JOIN latest_snaps ls ON ls.id = r.snapshot_id
			ORDER BY r.snapshot_id, r.created_at DESC
		),
		finding_counts AS (
			SELECT f.run_id,
				COUNT(*) FILTER (WHERE f.suppressed = FALSE AND f.lifecycle_state = 'posted' AND f.disposition = 'open') AS open_cnt
			FROM findings f
			JOIN latest_runs lr ON lr.id = f.run_id
			GROUP BY f.run_id
		),
		fixed_counts AS (
			SELECT s.repository_id, s.pull_request_number,
				COUNT(*) AS fixed_cnt
			FROM findings f
			JOIN runs r ON r.id = f.run_id
			JOIN snapshots s ON s.id = r.snapshot_id
			JOIN repositories repo ON repo.id = s.repository_id
			WHERE ($1 = '' OR repo.workspace_id = $1)
			  AND s.pull_request_number > 0
			  AND f.suppressed = FALSE
			  AND f.lifecycle_state = 'fixed'
			GROUP BY s.repository_id, s.pull_request_number
		)
		SELECT ls.repository_id, ls.pull_request_number, ls.pr_title, ls.pr_author,
		       ls.base_ref, ls.head_ref, ls.id, ls.created_at,
		       COALESCE(lr.id, ''), COALESCE(lr.state, 'pending'), COALESCE(lr.verdict, 'unknown'),
		       COALESCE(lr.risk_level, 0), COALESCE(lr.risk_name, ''),
		       COALESCE(fc.open_cnt, 0), COALESCE(fxc.fixed_cnt, 0)
		FROM latest_snaps ls
		LEFT JOIN latest_runs lr ON lr.snapshot_id = ls.id
		LEFT JOIN finding_counts fc ON fc.run_id = lr.id
		LEFT JOIN fixed_counts fxc ON fxc.repository_id = ls.repository_id AND fxc.pull_request_number = ls.pull_request_number
		ORDER BY ls.created_at DESC`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("overview prs: %w", err)
	}
	defer func() { _ = prRows.Close() }()

	type rawPR struct {
		row     store.OverviewPRRow
		baseRef string
		headRef string
	}
	var allPRs []rawPR
	byRepoStack := map[string][]store.StackCandidate{}
	for prRows.Next() {
		var p rawPR
		if err := prRows.Scan(&p.row.RepositoryID, &p.row.PullNumber, &p.row.Title, &p.row.Author,
			&p.baseRef, &p.headRef, &p.row.SnapshotID, &p.row.UpdatedAt,
			&p.row.RunID, &p.row.State, &p.row.Verdict, &p.row.RiskLevel, &p.row.RiskName,
			&p.row.OpenFindings, &p.row.FixedFindings); err != nil {
			return nil, err
		}
		if lane, ok := laneMap[p.row.RepositoryID]; ok {
			p.row.FullName = lane.FullName
			p.row.Owner = lane.Owner
			p.row.Repo = lane.Name
			lane.OpenPRs++
			lane.OpenFindings += p.row.OpenFindings
			lane.FixedFindings += p.row.FixedFindings
			if p.row.UpdatedAt.After(lane.LastActivityAt) {
				lane.LastActivityAt = p.row.UpdatedAt
			}
			switch {
			case p.row.State == "failed":
				lane.FailedPRs++
			case p.row.State == "incomplete":
				lane.IncompletePRs++
			case p.row.Verdict == "needs_attention":
				lane.AttentionPRs++
			case p.row.Verdict == "clean":
				lane.CleanPRs++
			}
			if lane.Active || includeInactive {
				byRepoStack[p.row.RepositoryID] = append(byRepoStack[p.row.RepositoryID], store.StackCandidate{
					Number:  int(p.row.PullNumber),
					BaseRef: p.baseRef,
					HeadRef: p.headRef,
				})
			}
		}
		allPRs = append(allPRs, p)
	}
	if err := prRows.Err(); err != nil {
		return nil, err
	}

	stackByRepo := map[string]map[int]store.StackInfo{}
	for rid, cands := range byRepoStack {
		stackByRepo[rid] = store.DetectStacks(cands)
	}

	for _, p := range allPRs {
		lane := laneMap[p.row.RepositoryID]
		if lane != nil && !lane.Active && !includeInactive {
			continue
		}
		if project != "" && p.row.RepositoryID != project && (lane == nil || lane.FullName != project) {
			continue
		}
		if stMap, ok := stackByRepo[p.row.RepositoryID]; ok {
			if info, found := stMap[int(p.row.PullNumber)]; found {
				cp := info
				p.row.Stack = &cp
			}
		}
		p.row.Source = "pr"
		p.row.PRState = "open"
		if p.row.State == "canceled" || p.row.State == "superseded" {
			p.row.Skipped = true
			if p.row.State == "canceled" {
				p.row.PRState = "closed"
			}
		}
		if !p.row.UpdatedAt.Before(dayStart) {
			p.row.ReviewedToday = true
			out.ReviewedTodayCount++
		}
		if p.row.Skipped {
			out.SkippedCount++
		}
		if p.row.Verdict == "needs_attention" {
			out.NeedsAttentionCount++
		}
		out.PRs = append(out.PRs, p.row)
		out.OpenFindings += p.row.OpenFindings
		out.FixedFindings += p.row.FixedFindings
	}
	if len(out.PRs) > 100 {
		out.PRs = out.PRs[:100]
	}

	// Latest local/CLI captures (pull_request_number IS NULL or 0), zero patch bytes selected.
	cliRows, cliErr := s.db.QueryContext(ctx, `
		WITH latest_runs AS (
			SELECT DISTINCT ON (r.snapshot_id)
				r.id, r.snapshot_id, r.state, r.verdict,
				COALESCE((r.merge_risk->>'level')::int, 0) AS risk_level,
				COALESCE(r.merge_risk->>'levelName', '') AS risk_name
			FROM runs r
			ORDER BY r.snapshot_id, r.created_at DESC
		),
		finding_counts AS (
			SELECT f.run_id,
				COUNT(*) FILTER (WHERE f.suppressed = FALSE AND f.lifecycle_state = 'posted' AND f.disposition = 'open') AS open_cnt
			FROM findings f
			GROUP BY f.run_id
		)
		SELECT s.repository_id, s.pr_title, s.pr_author, s.mode, s.id, s.created_at,
		       COALESCE(lr.id, ''), COALESCE(lr.state, 'pending'), COALESCE(lr.verdict, 'unknown'),
		       COALESCE(lr.risk_level, 0), COALESCE(lr.risk_name, ''),
		       COALESCE(fc.open_cnt, 0)
		FROM snapshots s
		JOIN repositories repo ON repo.id = s.repository_id
		LEFT JOIN latest_runs lr ON lr.snapshot_id = s.id
		LEFT JOIN finding_counts fc ON fc.run_id = lr.id
		WHERE ($1 = '' OR repo.workspace_id = $1)
		  AND COALESCE(s.pull_request_number, 0) = 0
		ORDER BY s.created_at DESC
		LIMIT 50`, workspaceID)
	if cliErr != nil {
		return nil, fmt.Errorf("overview cli runs: %w", cliErr)
	}
	for cliRows.Next() {
		var row store.OverviewPRRow
		var mode string
		if scanErr := cliRows.Scan(&row.RepositoryID, &row.Title, &row.Author, &mode,
			&row.SnapshotID, &row.UpdatedAt, &row.RunID, &row.State, &row.Verdict,
			&row.RiskLevel, &row.RiskName, &row.OpenFindings); scanErr != nil {
			_ = cliRows.Close()
			return nil, fmt.Errorf("scan overview cli run: %w", scanErr)
		}
		lane := laneMap[row.RepositoryID]
		if lane != nil {
			row.FullName = lane.FullName
			row.Owner = lane.Owner
			row.Repo = lane.Name
			if !lane.Active && !includeInactive {
				continue
			}
		}
		if project != "" && row.RepositoryID != project && (lane == nil || lane.FullName != project) {
			continue
		}
		if row.Title == "" {
			row.Title = "Local " + mode + " diff"
		}
		row.Source = "cli"
		row.PRState = "local"
		if row.State == "canceled" || row.State == "superseded" {
			row.Skipped = true
			out.SkippedCount++
		}
		if !row.UpdatedAt.Before(dayStart) {
			row.ReviewedToday = true
			out.ReviewedTodayCount++
		}
		if row.Verdict == "needs_attention" {
			out.NeedsAttentionCount++
		}
		out.CLIRuns = append(out.CLIRuns, row)
	}
	if err := cliRows.Err(); err != nil {
		_ = cliRows.Close()
		return nil, fmt.Errorf("iterate overview cli runs: %w", err)
	}
	_ = cliRows.Close()

	for _, id := range repoOrder {
		lane := laneMap[id]
		if !lane.Active {
			if !lane.NoticeDismissed {
				out.DisconnectedRepos = append(out.DisconnectedRepos, *lane)
			}
			if !includeInactive {
				continue
			}
		}
		if lane.OpenPRs == 0 && lane.FailedPRs == 0 && lane.AttentionPRs == 0 {
			out.QuietLanes++
		}
		out.Lanes = append(out.Lanes, *lane)
	}
	sort.Slice(out.Lanes, func(i, j int) bool {
		if out.Lanes[i].AttentionPRs+out.Lanes[i].FailedPRs != out.Lanes[j].AttentionPRs+out.Lanes[j].FailedPRs {
			return out.Lanes[i].AttentionPRs+out.Lanes[i].FailedPRs > out.Lanes[j].AttentionPRs+out.Lanes[j].FailedPRs
		}
		return out.Lanes[i].LastActivityAt.After(out.Lanes[j].LastActivityAt)
	})

	since := time.Now().UTC().AddDate(0, 0, -14)
	if h, err := s.GetCompletionHealth(ctx, store.ID(workspaceID), store.DigestRange{From: &since}); err == nil {
		out.Health = h
	}
	if stats, err := s.ListRuleStats(ctx, workspaceID); err == nil {
		for _, st := range stats {
			if st.SuggestedPause {
				out.NoisyRuleAlerts++
			}
		}
	}
	monthStart := time.Now().UTC()
	monthStart = time.Date(monthStart.Year(), monthStart.Month(), 1, 0, 0, 0, 0, time.UTC)
	if summary, err := s.GetUsageSummary(ctx, workspaceID, monthStart, time.Now().UTC(), project); err == nil {
		out.MonthSpendUSD = summary.TotalCostUSD
		out.MonthBudgetUSD = summary.BudgetLimitUSD
	}
	_ = errors.Is // keep import usage explicit if expanded
	return out, nil
}
