package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func (s *Store) ListProviders(ctx context.Context, workspaceID string) ([]*store.ProviderRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, name, protocol, base_url, sealed_key, key_hint, enabled,
		       position, free_only, timeout_seconds, max_retries, cooldown_until,
		       last_check_at, last_check_ms, last_error, created_at, updated_at
		FROM providers
		WHERE ($1 = '' OR workspace_id = $1)
		ORDER BY position ASC, id ASC`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list providers: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []*store.ProviderRecord{}
	for rows.Next() {
		p := &store.ProviderRecord{}
		var cooldown, lastCheck sql.NullTime
		var lastMs sql.NullInt32
		if err := rows.Scan(&p.ID, &p.WorkspaceID, &p.Name, &p.Protocol, &p.BaseURL, &p.SealedKey, &p.KeyHint,
			&p.Enabled, &p.Position, &p.FreeOnly, &p.TimeoutSeconds, &p.MaxRetries,
			&cooldown, &lastCheck, &lastMs, &p.LastError, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan provider: %w", err)
		}
		p.KeySet = p.SealedKey != ""
		if cooldown.Valid {
			t := cooldown.Time.UTC()
			p.CooldownUntil = &t
		}
		if lastCheck.Valid {
			t := lastCheck.Time.UTC()
			p.LastCheckAt = &t
		}
		if lastMs.Valid {
			v := int(lastMs.Int32)
			p.LastCheckMs = &v
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) SaveProvider(ctx context.Context, p *store.ProviderRecord) error {
	if p == nil || p.ID == "" || p.Name == "" {
		return fmt.Errorf("%w: provider id and name are required", store.ErrInvalidInput)
	}
	now := time.Now().UTC()
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	if p.TimeoutSeconds <= 0 {
		p.TimeoutSeconds = 90
	}
	if p.MaxRetries < 0 {
		p.MaxRetries = 0
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO providers (id, workspace_id, name, protocol, base_url, sealed_key, key_hint, enabled,
			position, free_only, timeout_seconds, max_retries, cooldown_until, last_check_at, last_check_ms, last_error, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			protocol = EXCLUDED.protocol,
			base_url = EXCLUDED.base_url,
			sealed_key = CASE WHEN EXCLUDED.sealed_key = '' THEN providers.sealed_key ELSE EXCLUDED.sealed_key END,
			key_hint = CASE WHEN EXCLUDED.sealed_key = '' THEN providers.key_hint ELSE EXCLUDED.key_hint END,
			enabled = EXCLUDED.enabled,
			position = EXCLUDED.position,
			free_only = EXCLUDED.free_only,
			timeout_seconds = EXCLUDED.timeout_seconds,
			max_retries = EXCLUDED.max_retries,
			cooldown_until = EXCLUDED.cooldown_until,
			last_check_at = COALESCE(EXCLUDED.last_check_at, providers.last_check_at),
			last_check_ms = COALESCE(EXCLUDED.last_check_ms, providers.last_check_ms),
			last_error = EXCLUDED.last_error,
			updated_at = EXCLUDED.updated_at`,
		p.ID, p.WorkspaceID, p.Name, p.Protocol, p.BaseURL, p.SealedKey, p.KeyHint, p.Enabled,
		p.Position, p.FreeOnly, p.TimeoutSeconds, p.MaxRetries, p.CooldownUntil,
		p.LastCheckAt, p.LastCheckMs, p.LastError, p.CreatedAt, p.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save provider: %w", err)
	}
	return nil
}

func (s *Store) DeleteProvider(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM providers WHERE id=$1`, id)
	if err != nil {
		return fmt.Errorf("delete provider: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) ReorderProviders(ctx context.Context, workspaceID string, orderedIDs []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin reorder providers: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for i, id := range orderedIDs {
		if _, err := tx.ExecContext(ctx,
			`UPDATE providers SET position=$1, updated_at=now() WHERE id=$2 AND ($3 = '' OR workspace_id=$3)`,
			i, id, workspaceID); err != nil {
			return fmt.Errorf("reorder provider %s: %w", id, err)
		}
	}
	return tx.Commit()
}

func (s *Store) ListProviderModels(ctx context.Context, providerID string) ([]*store.ProviderModelRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT provider_id, model_id, display_name, context_window,
		       input_price_per_1m, cached_input_price_per_1m, output_price_per_1m,
		       price_source, price_updated_at
		FROM provider_models
		WHERE provider_id = $1
		ORDER BY model_id ASC`, providerID)
	if err != nil {
		return nil, fmt.Errorf("list provider models: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []*store.ProviderModelRecord{}
	for rows.Next() {
		m := &store.ProviderModelRecord{}
		var inP, cacheP, outP sql.NullFloat64
		var upd sql.NullTime
		if err := rows.Scan(&m.ProviderID, &m.ModelID, &m.DisplayName, &m.ContextWindow,
			&inP, &cacheP, &outP, &m.PriceSource, &upd); err != nil {
			return nil, fmt.Errorf("scan provider model: %w", err)
		}
		if inP.Valid {
			v := inP.Float64
			m.InputPricePer1M = &v
		}
		if cacheP.Valid {
			v := cacheP.Float64
			m.CachedInputPricePer1M = &v
		}
		if outP.Valid {
			v := outP.Float64
			m.OutputPricePer1M = &v
		}
		if upd.Valid {
			t := upd.Time.UTC()
			m.PriceUpdatedAt = &t
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) UpsertProviderModel(ctx context.Context, m *store.ProviderModelRecord) error {
	if m == nil || m.ProviderID == "" || m.ModelID == "" {
		return fmt.Errorf("%w: providerId and modelId are required", store.ErrInvalidInput)
	}
	var upd any
	if m.PriceUpdatedAt != nil {
		upd = m.PriceUpdatedAt.UTC()
	} else if m.InputPricePer1M != nil || m.OutputPricePer1M != nil {
		now := time.Now().UTC()
		m.PriceUpdatedAt = &now
		upd = now
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO provider_models (provider_id, model_id, display_name, context_window,
			input_price_per_1m, cached_input_price_per_1m, output_price_per_1m, price_source, price_updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (provider_id, model_id) DO UPDATE SET
			display_name = CASE WHEN EXCLUDED.display_name = '' THEN provider_models.display_name ELSE EXCLUDED.display_name END,
			context_window = CASE WHEN EXCLUDED.context_window = 0 THEN provider_models.context_window ELSE EXCLUDED.context_window END,
			input_price_per_1m = COALESCE(EXCLUDED.input_price_per_1m, provider_models.input_price_per_1m),
			cached_input_price_per_1m = COALESCE(EXCLUDED.cached_input_price_per_1m, provider_models.cached_input_price_per_1m),
			output_price_per_1m = COALESCE(EXCLUDED.output_price_per_1m, provider_models.output_price_per_1m),
			price_source = CASE WHEN EXCLUDED.price_source = '' THEN provider_models.price_source ELSE EXCLUDED.price_source END,
			price_updated_at = COALESCE(EXCLUDED.price_updated_at, provider_models.price_updated_at)`,
		m.ProviderID, m.ModelID, m.DisplayName, m.ContextWindow,
		m.InputPricePer1M, m.CachedInputPricePer1M, m.OutputPricePer1M, m.PriceSource, upd)
	if err != nil {
		return fmt.Errorf("upsert provider model: %w", err)
	}
	return nil
}

func (s *Store) ListProviderRouting(ctx context.Context, workspaceID string) ([]*store.ProviderRoutingRule, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, COALESCE(repository_id, ''), step, provider_ids, failover_conditions, updated_at
		FROM provider_routing
		WHERE ($1 = '' OR workspace_id = $1)
		ORDER BY step ASC, id ASC`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list provider routing: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []*store.ProviderRoutingRule{}
	for rows.Next() {
		r := &store.ProviderRoutingRule{}
		var idsRaw, condRaw []byte
		if err := rows.Scan(&r.ID, &r.WorkspaceID, &r.RepositoryID, &r.Step, &idsRaw, &condRaw, &r.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan provider routing: %w", err)
		}
		_ = json.Unmarshal(idsRaw, &r.ProviderIDs)
		if r.ProviderIDs == nil {
			r.ProviderIDs = []string{}
		}
		r.FailoverConditions = store.DefaultFailoverConditions()
		if len(condRaw) > 0 && string(condRaw) != "{}" {
			_ = json.Unmarshal(condRaw, &r.FailoverConditions)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) SaveProviderRouting(ctx context.Context, rule *store.ProviderRoutingRule) error {
	if rule == nil || rule.Step == "" {
		return fmt.Errorf("%w: routing step is required", store.ErrInvalidInput)
	}
	if rule.ID == "" {
		rule.ID = string(store.NewID("prr_"))
	}
	if rule.ProviderIDs == nil {
		rule.ProviderIDs = []string{}
	}
	idsRaw, _ := json.Marshal(rule.ProviderIDs)
	condRaw, _ := json.Marshal(rule.FailoverConditions)
	var repoID any
	if rule.RepositoryID != "" {
		repoID = rule.RepositoryID
	}
	rule.UpdatedAt = time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO provider_routing (id, workspace_id, repository_id, step, provider_ids, failover_conditions, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (workspace_id, COALESCE(repository_id, ''), step) DO UPDATE SET
			provider_ids = EXCLUDED.provider_ids,
			failover_conditions = EXCLUDED.failover_conditions,
			updated_at = EXCLUDED.updated_at`,
		rule.ID, rule.WorkspaceID, repoID, rule.Step, idsRaw, condRaw, rule.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save provider routing: %w", err)
	}
	return nil
}

func (s *Store) RecordProviderCall(ctx context.Context, c *store.ProviderCall) error {
	if c == nil {
		return nil
	}
	if c.ID == "" {
		c.ID = string(store.NewID("pcall_"))
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now().UTC()
	}
	if c.Step == "" {
		c.Step = "first_read"
	}
	if c.Outcome == "" {
		c.Outcome = "ok"
	}
	if c.CostSource == "" {
		c.CostSource = "unknown"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO provider_calls (id, workspace_id, repository_id, snapshot_id, run_id, step, attempt,
			provider_id, provider_name, protocol, model, input_tokens, cached_input_tokens, cache_write_tokens,
			output_tokens, reasoning_tokens, duration_ms, outcome, error_code, cost_usd, cost_known, cost_source, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)`,
		c.ID, c.WorkspaceID, c.RepositoryID, c.SnapshotID, c.RunID, c.Step, c.Attempt,
		c.ProviderID, c.ProviderName, c.Protocol, c.Model, c.InputTokens, c.CachedInputTokens, c.CacheWriteTokens,
		c.OutputTokens, c.ReasoningTokens, c.DurationMs, c.Outcome, c.ErrorCode, c.CostUSD, c.CostKnown, c.CostSource, c.CreatedAt)
	if err != nil {
		return fmt.Errorf("record provider call: %w", err)
	}
	return nil
}

func (s *Store) ListProviderCalls(ctx context.Context, workspaceID string, from, to time.Time, project string) ([]*store.ProviderCall, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, repository_id, snapshot_id, run_id, step, attempt,
		       provider_id, provider_name, protocol, model, input_tokens, cached_input_tokens, cache_write_tokens,
		       output_tokens, reasoning_tokens, duration_ms, outcome, error_code, cost_usd, cost_known, cost_source, created_at
		FROM provider_calls
		WHERE ($1 = '' OR workspace_id = $1)
		  AND created_at >= $2 AND created_at <= $3
		  AND ($4 = '' OR repository_id = $4)
		ORDER BY created_at DESC, id DESC`,
		workspaceID, from.UTC(), to.UTC(), project)
	if err != nil {
		return nil, fmt.Errorf("list provider calls: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []*store.ProviderCall{}
	for rows.Next() {
		c := &store.ProviderCall{}
		var cost sql.NullFloat64
		if err := rows.Scan(&c.ID, &c.WorkspaceID, &c.RepositoryID, &c.SnapshotID, &c.RunID, &c.Step, &c.Attempt,
			&c.ProviderID, &c.ProviderName, &c.Protocol, &c.Model, &c.InputTokens, &c.CachedInputTokens, &c.CacheWriteTokens,
			&c.OutputTokens, &c.ReasoningTokens, &c.DurationMs, &c.Outcome, &c.ErrorCode, &cost, &c.CostKnown, &c.CostSource, &c.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan provider call: %w", err)
		}
		if cost.Valid {
			v := cost.Float64
			c.CostUSD = &v
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetUsageSummary(ctx context.Context, workspaceID string, from, to time.Time, project string) (*store.UsageSummary, error) {
	calls, err := s.ListProviderCalls(ctx, workspaceID, from, to, project)
	if err != nil {
		return nil, err
	}
	var limit *float64
	budgets, err := s.ListBudgets(ctx, workspaceID)
	if err == nil {
		for _, b := range budgets {
			if b.Enabled && b.RepositoryID == project && b.MonthlyLimitUSD != nil {
				v := *b.MonthlyLimitUSD
				limit = &v
				break
			}
			if b.Enabled && b.RepositoryID == "" && b.MonthlyLimitUSD != nil && limit == nil {
				v := *b.MonthlyLimitUSD
				limit = &v
			}
		}
	}
	return store.BuildUsageSummary(calls, from, to, limit), nil
}

func (s *Store) ListBudgets(ctx context.Context, workspaceID string) ([]*store.BudgetConfig, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, COALESCE(repository_id, ''), monthly_limit_usd, per_pr_limit_usd,
		       warn_percent, exceeded_action, enabled, updated_at
		FROM budgets
		WHERE ($1 = '' OR workspace_id = $1)
		ORDER BY repository_id NULLS FIRST, id ASC`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list budgets: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []*store.BudgetConfig{}
	for rows.Next() {
		b := &store.BudgetConfig{}
		var monthly, perPR sql.NullFloat64
		if err := rows.Scan(&b.ID, &b.WorkspaceID, &b.RepositoryID, &monthly, &perPR,
			&b.WarnPercent, &b.ExceededAction, &b.Enabled, &b.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan budget: %w", err)
		}
		if monthly.Valid {
			v := monthly.Float64
			b.MonthlyLimitUSD = &v
		}
		if perPR.Valid {
			v := perPR.Float64
			b.PerPRLimitUSD = &v
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) SaveBudget(ctx context.Context, b *store.BudgetConfig) error {
	if b == nil {
		return fmt.Errorf("%w: budget is required", store.ErrInvalidInput)
	}
	if b.ID == "" {
		b.ID = string(store.NewID("bud_"))
	}
	if b.WarnPercent <= 0 || b.WarnPercent > 100 {
		b.WarnPercent = 80
	}
	if b.ExceededAction == "" {
		b.ExceededAction = "free_or_local"
	}
	var repoID any
	if b.RepositoryID != "" {
		repoID = b.RepositoryID
	}
	b.UpdatedAt = time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO budgets (id, workspace_id, repository_id, monthly_limit_usd, per_pr_limit_usd, warn_percent, exceeded_action, enabled, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (workspace_id, COALESCE(repository_id, '')) DO UPDATE SET
			monthly_limit_usd = EXCLUDED.monthly_limit_usd,
			per_pr_limit_usd = EXCLUDED.per_pr_limit_usd,
			warn_percent = EXCLUDED.warn_percent,
			exceeded_action = EXCLUDED.exceeded_action,
			enabled = EXCLUDED.enabled,
			updated_at = EXCLUDED.updated_at`,
		b.ID, b.WorkspaceID, repoID, b.MonthlyLimitUSD, b.PerPRLimitUSD, b.WarnPercent, b.ExceededAction, b.Enabled, b.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save budget: %w", err)
	}
	return nil
}

// ReserveBudget atomically locks the matching budget row, expires stale
// reservations, sums settled + active reserved spend for the current UTC month,
// and reserves estimatedUSD when within the limit (R50-07).
func (s *Store) ReserveBudget(ctx context.Context, workspaceID, repoID, runID store.ID, estimatedUSD float64, expiresAt time.Time) (*store.BudgetReservationResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin reserve budget: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var budgetID, action string
	var monthly sql.NullFloat64
	var warnPct int
	err = tx.QueryRowContext(ctx, `
		SELECT id, monthly_limit_usd, warn_percent, exceeded_action
		FROM budgets
		WHERE workspace_id = $1
		  AND enabled = TRUE
		  AND (repository_id = $2 OR repository_id IS NULL)
		ORDER BY (repository_id IS NOT NULL) DESC
		LIMIT 1
		FOR UPDATE`, string(workspaceID), string(repoID)).Scan(&budgetID, &monthly, &warnPct, &action)
	if errors.Is(err, sql.ErrNoRows) || !monthly.Valid || monthly.Float64 <= 0 {
		return &store.BudgetReservationResult{Allowed: true, Action: "allow"}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lock budget: %w", err)
	}

	_, _ = tx.ExecContext(ctx, `UPDATE budget_reservations SET state='expired' WHERE budget_id=$1 AND state='reserved' AND expires_at < now()`, budgetID)

	monthStart := time.Now().UTC()
	monthStart = time.Date(monthStart.Year(), monthStart.Month(), 1, 0, 0, 0, 0, time.UTC)
	var spent, reserved float64
	if err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(CASE WHEN state='settled' THEN COALESCE(settled_usd, 0) ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN state='reserved' THEN reserved_usd ELSE 0 END), 0)
		FROM budget_reservations
		WHERE budget_id=$1 AND created_at >= $2`, budgetID, monthStart).Scan(&spent, &reserved); err != nil {
		return nil, fmt.Errorf("sum budget reservations: %w", err)
	}
	limit := monthly.Float64
	projected := spent + reserved + estimatedUSD
	pct := (spent + reserved) * 100.0 / limit
	res := &store.BudgetReservationResult{
		SpentUSD:       spent,
		ReservedUSD:    reserved,
		LimitUSD:       limit,
		PercentUsed:    pct,
		WarningReached: pct >= float64(warnPct),
	}
	if projected > limit && action != "alert_only" {
		res.Allowed = false
		res.Exceeded = true
		res.Action = action
		res.Reason = fmt.Sprintf("Monthly budget limit reached ($%.2f of $%.2f used/reserved)", spent+reserved, limit)
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return res, nil
	}
	resID := string(store.NewID("bres_"))
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO budget_reservations (id, budget_id, run_id, reserved_usd, state, expires_at)
		VALUES ($1,$2,$3,$4,'reserved',$5)`,
		resID, budgetID, string(runID), estimatedUSD, expiresAt.UTC()); err != nil {
		return nil, fmt.Errorf("insert budget reservation: %w", err)
	}
	res.Allowed = true
	res.ReservationID = resID
	res.Action = "allow"
	if projected > limit {
		res.Exceeded = true
		res.Action = "alert_only"
		res.Reason = fmt.Sprintf("Monthly budget limit exceeded ($%.2f of $%.2f); continuing in alert-only mode", spent+reserved, limit)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Store) SettleBudget(ctx context.Context, reservationID string, actualUSD float64, release bool) error {
	state := "settled"
	var settled any = actualUSD
	if release {
		state = "released"
		settled = nil
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE budget_reservations SET state=$1, settled_usd=$2
		WHERE id=$3 AND state='reserved'`, state, settled, reservationID)
	if err != nil {
		return fmt.Errorf("settle budget reservation: %w", err)
	}
	return nil
}
