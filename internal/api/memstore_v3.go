package api

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/rules"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

type memReservation struct {
	id        string
	budgetID  string
	runID     string
	reserved  float64
	settled   float64
	state     string
	expiresAt time.Time
	createdAt time.Time
}

// --- ProviderRegistryStore ---

func (m *MemStore) ListProviders(_ context.Context, workspaceID string) ([]*store.ProviderRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []*store.ProviderRecord{}
	for _, p := range m.providers {
		if workspaceID != "" && p.WorkspaceID != workspaceID {
			continue
		}
		cp := *p
		cp.SealedKey = ""
		cp.CooldownUntil = cloneTimePtr(p.CooldownUntil)
		cp.LastCheckAt = cloneTimePtr(p.LastCheckAt)
		if p.LastCheckMs != nil {
			v := *p.LastCheckMs
			cp.LastCheckMs = &v
		}
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Position != out[j].Position {
			return out[i].Position < out[j].Position
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemStore) SaveProvider(_ context.Context, p *store.ProviderRecord) error {
	if p == nil || p.ID == "" || p.Name == "" {
		return store.ErrInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	cp := *p
	if existing, ok := m.providers[p.ID]; ok {
		if cp.SealedKey == "" {
			cp.SealedKey = existing.SealedKey
			cp.KeyHint = existing.KeyHint
			cp.KeySet = existing.KeySet
		}
		if cp.CreatedAt.IsZero() {
			cp.CreatedAt = existing.CreatedAt
		}
	} else if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	cp.KeySet = cp.SealedKey != ""
	if cp.TimeoutSeconds <= 0 {
		cp.TimeoutSeconds = 90
	}
	cp.UpdatedAt = now
	m.providers[cp.ID] = &cp
	return nil
}

func (m *MemStore) DeleteProvider(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.providers[id]; !ok {
		return store.ErrNotFound
	}
	delete(m.providers, id)
	delete(m.providerModels, id)
	return nil
}

func (m *MemStore) ReorderProviders(_ context.Context, workspaceID string, orderedIDs []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, id := range orderedIDs {
		if p, ok := m.providers[id]; ok && (workspaceID == "" || p.WorkspaceID == workspaceID) {
			p.Position = i
			p.UpdatedAt = time.Now().UTC()
		}
	}
	return nil
}

func (m *MemStore) ListProviderModels(_ context.Context, providerID string) ([]*store.ProviderModelRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	src := m.providerModels[providerID]
	out := make([]*store.ProviderModelRecord, 0, len(src))
	for _, mod := range src {
		cp := *mod
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModelID < out[j].ModelID })
	return out, nil
}

func (m *MemStore) UpsertProviderModel(_ context.Context, mod *store.ProviderModelRecord) error {
	if mod == nil || mod.ProviderID == "" || mod.ModelID == "" {
		return store.ErrInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	cp := *mod
	if cp.PriceUpdatedAt == nil && (cp.InputPricePer1M != nil || cp.OutputPricePer1M != nil) {
		cp.PriceUpdatedAt = &now
	}
	list := m.providerModels[cp.ProviderID]
	for i, cur := range list {
		if cur.ModelID == cp.ModelID {
			if cp.DisplayName == "" {
				cp.DisplayName = cur.DisplayName
			}
			if cp.ContextWindow == 0 {
				cp.ContextWindow = cur.ContextWindow
			}
			list[i] = &cp
			return nil
		}
	}
	m.providerModels[cp.ProviderID] = append(list, &cp)
	return nil
}

func (m *MemStore) ListProviderRouting(_ context.Context, workspaceID string) ([]*store.ProviderRoutingRule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []*store.ProviderRoutingRule{}
	for _, r := range m.providerRouting {
		if workspaceID != "" && r.WorkspaceID != workspaceID {
			continue
		}
		cp := *r
		cp.ProviderIDs = append([]string(nil), r.ProviderIDs...)
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Step != out[j].Step {
			return out[i].Step < out[j].Step
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemStore) SaveProviderRouting(_ context.Context, rule *store.ProviderRoutingRule) error {
	if rule == nil || rule.Step == "" {
		return store.ErrInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := rule.WorkspaceID + "|" + rule.RepositoryID + "|" + rule.Step
	cp := *rule
	if cp.ID == "" {
		cp.ID = string(store.NewID("prr_"))
	}
	cp.ProviderIDs = append([]string(nil), rule.ProviderIDs...)
	cp.UpdatedAt = time.Now().UTC()
	rule.ID = cp.ID
	rule.UpdatedAt = cp.UpdatedAt
	m.providerRouting[key] = &cp
	return nil
}

func (m *MemStore) RecordProviderCall(_ context.Context, call *store.ProviderCall) error {
	if call == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *call
	if cp.ID == "" {
		cp.ID = string(store.NewID("pcall_"))
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	if cp.Step == "" {
		cp.Step = "first_read"
	}
	if cp.Outcome == "" {
		cp.Outcome = "ok"
	}
	if cp.CostSource == "" {
		cp.CostSource = "unknown"
	}
	m.providerCalls = append(m.providerCalls, &cp)
	return nil
}

func (m *MemStore) ListProviderCalls(_ context.Context, workspaceID string, from, to time.Time, project string) ([]*store.ProviderCall, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []*store.ProviderCall{}
	for _, c := range m.providerCalls {
		if workspaceID != "" && c.WorkspaceID != workspaceID {
			continue
		}
		if !from.IsZero() && c.CreatedAt.Before(from) {
			continue
		}
		if !to.IsZero() && c.CreatedAt.After(to) {
			continue
		}
		if project != "" && c.RepositoryID != project {
			continue
		}
		cp := *c
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (m *MemStore) GetUsageSummary(ctx context.Context, workspaceID string, from, to time.Time, project string) (*store.UsageSummary, error) {
	calls, err := m.ListProviderCalls(ctx, workspaceID, from, to, project)
	if err != nil {
		return nil, err
	}
	var limit *float64
	m.mu.RLock()
	for _, b := range m.budgets {
		if !b.Enabled || (workspaceID != "" && b.WorkspaceID != workspaceID) || b.MonthlyLimitUSD == nil {
			continue
		}
		if b.RepositoryID == project {
			v := *b.MonthlyLimitUSD
			limit = &v
			break
		}
		if b.RepositoryID == "" && limit == nil {
			v := *b.MonthlyLimitUSD
			limit = &v
		}
	}
	m.mu.RUnlock()
	return store.BuildUsageSummary(calls, from, to, limit), nil
}

func (m *MemStore) ListBudgets(_ context.Context, workspaceID string) ([]*store.BudgetConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []*store.BudgetConfig{}
	for _, b := range m.budgets {
		if workspaceID != "" && b.WorkspaceID != workspaceID {
			continue
		}
		cp := *b
		if b.MonthlyLimitUSD != nil {
			v := *b.MonthlyLimitUSD
			cp.MonthlyLimitUSD = &v
		}
		if b.PerPRLimitUSD != nil {
			v := *b.PerPRLimitUSD
			cp.PerPRLimitUSD = &v
		}
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RepositoryID < out[j].RepositoryID })
	return out, nil
}

func (m *MemStore) SaveBudget(_ context.Context, b *store.BudgetConfig) error {
	if b == nil {
		return store.ErrInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *b
	if cp.ID == "" {
		cp.ID = string(store.NewID("bud_"))
	}
	if cp.WarnPercent <= 0 || cp.WarnPercent > 100 {
		cp.WarnPercent = 80
	}
	if cp.ExceededAction == "" {
		cp.ExceededAction = "free_or_local"
	}
	cp.UpdatedAt = time.Now().UTC()
	b.ID = cp.ID
	b.WarnPercent = cp.WarnPercent
	b.ExceededAction = cp.ExceededAction
	b.UpdatedAt = cp.UpdatedAt
	m.budgets[cp.WorkspaceID+"|"+cp.RepositoryID] = &cp
	return nil
}

func (m *MemStore) ReserveBudget(_ context.Context, workspaceID, repoID, runID store.ID, estimatedUSD float64, expiresAt time.Time) (*store.BudgetReservationResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var match *store.BudgetConfig
	for _, b := range m.budgets {
		if !b.Enabled || b.WorkspaceID != string(workspaceID) || b.MonthlyLimitUSD == nil || *b.MonthlyLimitUSD <= 0 {
			continue
		}
		if b.RepositoryID == string(repoID) {
			match = b
			break
		}
		if b.RepositoryID == "" && match == nil {
			match = b
		}
	}
	if match == nil {
		return &store.BudgetReservationResult{Allowed: true, Action: "allow"}, nil
	}
	now := time.Now().UTC()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	var spent, reserved float64
	for _, r := range m.reservations {
		if r.budgetID != match.ID || r.createdAt.Before(monthStart) {
			continue
		}
		if r.state == "reserved" && r.expiresAt.Before(now) {
			r.state = "expired"
			continue
		}
		switch r.state {
		case "settled":
			spent += r.settled
		case "reserved":
			reserved += r.reserved
		}
	}
	limit := *match.MonthlyLimitUSD
	pct := (spent + reserved) * 100 / limit
	res := &store.BudgetReservationResult{
		SpentUSD:       spent,
		ReservedUSD:    reserved,
		LimitUSD:       limit,
		PercentUsed:    pct,
		WarningReached: pct >= float64(match.WarnPercent),
	}
	if spent+reserved+estimatedUSD > limit && match.ExceededAction != "alert_only" {
		res.Allowed = false
		res.Exceeded = true
		res.Action = match.ExceededAction
		res.Reason = "Monthly budget limit reached"
		return res, nil
	}
	id := string(store.NewID("bres_"))
	m.reservations[id] = &memReservation{
		id:        id,
		budgetID:  match.ID,
		runID:     string(runID),
		reserved:  estimatedUSD,
		state:     "reserved",
		expiresAt: expiresAt.UTC(),
		createdAt: now,
	}
	res.Allowed = true
	res.ReservationID = id
	res.Action = "allow"
	return res, nil
}

func (m *MemStore) SettleBudget(_ context.Context, reservationID string, actualUSD float64, release bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.reservations[reservationID]
	if !ok || r.state != "reserved" {
		return nil
	}
	if release {
		r.state = "released"
		return nil
	}
	r.state = "settled"
	r.settled = actualUSD
	return nil
}

// --- RulesAndRuntimeStore ---

func (m *MemStore) ListCustomRules(_ context.Context, workspaceID string) ([]*store.CustomRule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []*store.CustomRule{}
	for _, r := range m.customRules {
		if workspaceID != "" && r.WorkspaceID != workspaceID {
			continue
		}
		cp := *r
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (m *MemStore) SaveCustomRule(_ context.Context, r *store.CustomRule) error {
	if r == nil || r.Title == "" || r.Instruction == "" {
		return store.ErrInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	cp := *r
	if cp.ID == "" {
		cp.ID = string(store.NewID("crule_"))
	}
	if cp.Category == "" {
		cp.Category = "correctness"
	}
	if cp.Severity == "" {
		cp.Severity = "warning"
	}
	if cp.Mode == "" {
		cp.Mode = "active"
	}
	if cp.Source == "" {
		cp.Source = "custom"
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	cp.UpdatedAt = now
	r.ID = cp.ID
	r.CreatedAt = cp.CreatedAt
	r.UpdatedAt = cp.UpdatedAt
	m.customRules[cp.ID] = &cp
	return nil
}

func (m *MemStore) DeleteCustomRule(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.customRules[id]; !ok {
		return store.ErrNotFound
	}
	delete(m.customRules, id)
	return nil
}

func (m *MemStore) ListRuleStats(_ context.Context, workspaceID string) ([]*store.RuleStat, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []*store.RuleStat{}
	for _, st := range m.ruleStats {
		if workspaceID != "" && st.WorkspaceID != workspaceID {
			continue
		}
		cp := *st
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SuggestedPause != out[j].SuggestedPause {
			return out[i].SuggestedPause
		}
		return out[i].TotalFindings > out[j].TotalFindings
	})
	return out, nil
}

func (m *MemStore) RecordRuleOutcome(_ context.Context, workspaceID, ruleKey string, deltaTotal, deltaFixed, deltaDismissed, deltaMergedOpen int) error {
	if workspaceID == "" || ruleKey == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := workspaceID + "|" + ruleKey
	st := m.ruleStats[key]
	if st == nil {
		st = &store.RuleStat{WorkspaceID: workspaceID, RuleKey: ruleKey}
		m.ruleStats[key] = st
	}
	st.TotalFindings += deltaTotal
	st.FixedCount += deltaFixed
	st.DismissedCount += deltaDismissed
	st.MergedOpenCount += deltaMergedOpen
	st.SuggestedPause = rules.ShouldSuggestPause(st.TotalFindings, st.FixedCount)
	st.UpdatedAt = time.Now().UTC()
	return nil
}

func (m *MemStore) ListRuntimeSettings(_ context.Context) ([]*store.RuntimeSetting, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []*store.RuntimeSetting{}
	for _, rs := range m.runtimeSettings {
		cp := *rs
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (m *MemStore) UpsertRuntimeSetting(_ context.Context, rs *store.RuntimeSetting) error {
	if rs == nil || rs.Key == "" {
		return store.ErrInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *rs
	if cp.UpdatedBy == "" {
		cp.UpdatedBy = "operator"
	}
	cp.UpdatedAt = time.Now().UTC()
	m.runtimeSettings[cp.Key] = &cp
	return nil
}

func (m *MemStore) DeleteRuntimeSetting(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.runtimeSettings[key]; !ok {
		return store.ErrNotFound
	}
	delete(m.runtimeSettings, key)
	return nil
}

func (m *MemStore) DismissRepositoryNotice(_ context.Context, repoID store.ID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	repo, ok := m.repositories[repoID]
	if !ok {
		return store.ErrNotFound
	}
	now := time.Now().UTC()
	repo.NoticeDismissedAt = &now
	return nil
}

func (m *MemStore) MarkFindingsFixedByFingerprint(_ context.Context, repoID store.ID, pullNumber int64, newSnapshotID store.ID, currentFingerprints map[string]bool) (int, []string, error) {
	if pullNumber <= 0 {
		return 0, nil, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	priorSnaps := map[store.ID]bool{}
	for _, sn := range m.snapshots {
		if sn.RepositoryID == repoID && sn.PullRequestNumber == pullNumber && sn.ID != newSnapshotID {
			priorSnaps[sn.ID] = true
		}
	}
	priorRuns := map[store.ID]bool{}
	for _, r := range m.runs {
		if priorSnaps[r.SnapshotID] {
			priorRuns[r.ID] = true
		}
	}
	fixed := 0
	var cats []string
	for _, f := range m.findings {
		if !priorRuns[f.RunID] || f.Suppressed || (f.LifecycleState != "" && f.LifecycleState != store.LifecyclePosted) {
			continue
		}
		fp := f.Fingerprint
		if fp == "" {
			fp = store.ComputeFindingFingerprint(f.Category, "", f.Message)
		}
		if !currentFingerprints[fp] {
			f.LifecycleState = store.LifecycleFixed
			f.ResolvedInSnapshotID = string(newSnapshotID)
			fixed++
			cats = append(cats, f.Category)
		}
	}
	return fixed, cats, nil
}

func (m *MemStore) ListDeliveriesMeta(_ context.Context, limit int) ([]*store.Delivery, error) {
	if limit <= 0 {
		limit = 50
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.Delivery, 0, min(len(m.deliveries), limit))
	for i := len(m.deliveries) - 1; i >= 0 && len(out) < limit; i-- {
		d := m.deliveries[i]
		cp := *d
		cp.Body = nil
		out = append(out, &cp)
	}
	return out, nil
}

func (m *MemStore) GetCompletionHealth(_ context.Context, workspaceID store.ID, rng store.DigestRange) (*store.CompletionHealth, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	facts := []store.CompletionRunFact{}
	for _, r := range m.runs {
		if rng.From != nil && r.CreatedAt.Before(*rng.From) {
			continue
		}
		if rng.To != nil && r.CreatedAt.After(*rng.To) {
			continue
		}
		sn := m.snapshots[r.SnapshotID]
		if sn == nil {
			continue
		}
		repo := m.repositories[sn.RepositoryID]
		if repo == nil || (workspaceID != "" && repo.WorkspaceID != workspaceID) {
			continue
		}
		skipped := 0
		if r.Coverage != nil {
			skipped = len(r.Coverage.Skipped)
		}
		facts = append(facts, store.CompletionRunFact{
			State:             string(r.State),
			Verdict:           string(r.Verdict),
			SkippedFiles:      skipped,
			IncompleteReasons: r.IncompleteReasons,
		})
	}
	return store.BuildCompletionHealth(facts), nil
}

func (m *MemStore) GetOverview(ctx context.Context, workspaceID string, project string, includeInactive bool) (*store.OverviewPayload, error) {
	m.mu.RLock()
	refNow := m.nowUTC()
	out := &store.OverviewPayload{
		Workspace:         workspaceID,
		Project:           project,
		Lanes:             []store.ProjectLane{},
		DisconnectedRepos: []store.ProjectLane{},
		PRs:               []store.OverviewPRRow{},
		CLIRuns:           []store.OverviewPRRow{},
	}
	laneMap := map[string]*store.ProjectLane{}
	for _, repo := range m.repositories {
		if workspaceID != "" && string(repo.WorkspaceID) != workspaceID {
			continue
		}
		lane := &store.ProjectLane{
			RepositoryID:    string(repo.ID),
			Owner:           repo.Owner,
			Name:            repo.Name,
			FullName:        repo.FullName,
			AccessState:     repo.AccessState,
			LastError:       repo.LastError,
			NoticeDismissed: repo.NoticeDismissedAt != nil,
			Active:          repo.AccessState == store.RepositoryActive,
		}
		laneMap[lane.RepositoryID] = lane
	}
	// Latest snapshot per (repo, PR), plus CLI/local captures (PullRequestNumber <= 0).
	latestSnaps := map[string]*store.Snapshot{}
	for _, sn := range m.snapshots {
		if _, ok := laneMap[string(sn.RepositoryID)]; !ok {
			continue
		}
		key := string(sn.RepositoryID) + "#" + strconv.FormatInt(sn.PullRequestNumber, 10)
		if sn.PullRequestNumber <= 0 {
			key = string(sn.RepositoryID) + "#cli#" + string(sn.ID)
			if m.localEnabled && m.refNow == nil {
				key = string(sn.RepositoryID) + "#local"
			}
		}
		if cur, exists := latestSnaps[key]; !exists || sn.CreatedAt.After(cur.CreatedAt) {
			latestSnaps[key] = sn
		}
	}
	// Latest run per snapshot.
	latestRun := map[store.ID]*store.Run{}
	for _, r := range m.runs {
		if cur, exists := latestRun[r.SnapshotID]; !exists || r.CreatedAt.After(cur.CreatedAt) {
			latestRun[r.SnapshotID] = r
		}
	}
	byRepoStack := map[string][]store.StackCandidate{}
	type rawPR struct {
		row              store.OverviewPRRow
		baseRef, headRef string
		isCLI            bool
	}
	var allPRs []rawPR
	for _, sn := range latestSnaps {
		lane := laneMap[string(sn.RepositoryID)]
		isCLI := sn.PullRequestNumber <= 0
		title := sn.PRTitle
		if title == "" && isCLI {
			title = "Local " + string(sn.Mode) + " diff"
		}
		source := "pr"
		prState := "open"
		if isCLI {
			source = "cli"
			prState = "local"
		}
		row := store.OverviewPRRow{
			RepositoryID:  string(sn.RepositoryID),
			FullName:      lane.FullName,
			Owner:         lane.Owner,
			Repo:          lane.Name,
			PullNumber:    sn.PullRequestNumber,
			Title:         title,
			Author:        sn.PRAuthor,
			SnapshotID:    string(sn.ID),
			State:         "pending",
			Verdict:       "unknown",
			Source:        source,
			PRState:       prState,
			LinesChanged:  store.CountPatchLinesChanged(sn.Patch),
			ReviewedToday: sameUTCDay(sn.CreatedAt, refNow),
			UpdatedAt:     sn.CreatedAt,
		}
		if r := latestRun[sn.ID]; r != nil {
			row.RunID = string(r.ID)
			row.State = string(r.State)
			row.Verdict = string(r.Verdict)
			if r.State == "canceled" || r.State == "superseded" {
				row.Skipped = true
				if !isCLI && r.State == "canceled" {
					row.PRState = "closed"
				}
			}
			if r.CompletedAt != nil && sameUTCDay(*r.CompletedAt, refNow) {
				row.ReviewedToday = true
			}
			if r.MergeRisk != nil {
				row.RiskLevel = r.MergeRisk.Level
				row.RiskName = r.MergeRisk.LevelName
			}
			for _, f := range m.findings {
				if f.RunID != r.ID || f.Suppressed {
					continue
				}
				if f.LifecycleState == store.LifecycleFixed {
					row.FixedFindings++
				} else if f.Disposition == "" || f.Disposition == store.DispositionOpen {
					row.OpenFindings++
				}
			}
		}
		if !isCLI {
			// Count fixed findings from earlier snapshots of the same PR as well.
			if row.FixedFindings == 0 {
				for _, oldSn := range m.snapshots {
					if oldSn.RepositoryID == sn.RepositoryID && oldSn.PullRequestNumber == sn.PullRequestNumber && oldSn.ID != sn.ID {
						for _, f := range m.findings {
							if f.ResolvedInSnapshotID == string(sn.ID) || (f.LifecycleState == store.LifecycleFixed && latestRun[oldSn.ID] != nil && f.RunID == latestRun[oldSn.ID].ID) {
								row.FixedFindings++
							}
						}
					}
				}
			}
			lane.OpenPRs++
			lane.OpenFindings += row.OpenFindings
			lane.FixedFindings += row.FixedFindings
			if row.UpdatedAt.After(lane.LastActivityAt) {
				lane.LastActivityAt = row.UpdatedAt
			}
			switch {
			case row.State == "failed":
				lane.FailedPRs++
			case row.State == "incomplete":
				lane.IncompletePRs++
			case row.Verdict == "needs_attention":
				lane.AttentionPRs++
			case row.Verdict == "clean":
				lane.CleanPRs++
			}
			if lane.Active || includeInactive {
				byRepoStack[row.RepositoryID] = append(byRepoStack[row.RepositoryID], store.StackCandidate{
					Number:  int(row.PullNumber),
					BaseRef: sn.BaseRef,
					HeadRef: sn.HeadRef,
				})
			}
		}
		allPRs = append(allPRs, rawPR{row: row, baseRef: sn.BaseRef, headRef: sn.HeadRef, isCLI: isCLI})
	}
	for _, st := range m.ruleStats {
		if (workspaceID == "" || st.WorkspaceID == workspaceID) && st.SuggestedPause {
			out.NoisyRuleAlerts++
		}
	}
	m.mu.RUnlock()

	stackByRepo := map[string]map[int]store.StackInfo{}
	for rid, cands := range byRepoStack {
		stackByRepo[rid] = store.DetectStacks(cands)
	}
	for _, p := range allPRs {
		lane := laneMap[p.row.RepositoryID]
		if lane != nil && !lane.Active && !includeInactive {
			continue
		}
		if project != "" && p.row.RepositoryID != project && (lane == nil || !strings.EqualFold(lane.FullName, project)) {
			continue
		}
		if p.isCLI {
			out.CLIRuns = append(out.CLIRuns, p.row)
			if p.row.ReviewedToday {
				out.ReviewedTodayCount++
			}
			if p.row.Skipped {
				out.SkippedCount++
			}
			if p.row.Verdict == "needs_attention" {
				out.NeedsAttentionCount++
			}
			if m.localEnabled {
				out.PRs = append(out.PRs, p.row)
			}
			continue
		}
		if info, ok := stackByRepo[p.row.RepositoryID][int(p.row.PullNumber)]; ok {
			cp := info
			p.row.Stack = &cp
		}
		out.PRs = append(out.PRs, p.row)
		out.OpenFindings += p.row.OpenFindings
		out.FixedFindings += p.row.FixedFindings
		if p.row.ReviewedToday {
			out.ReviewedTodayCount++
		}
		if p.row.Skipped {
			out.SkippedCount++
		}
		if p.row.Verdict == "needs_attention" {
			out.NeedsAttentionCount++
		}
	}
	sort.Slice(out.PRs, func(i, j int) bool { return out.PRs[i].UpdatedAt.After(out.PRs[j].UpdatedAt) })
	sort.Slice(out.CLIRuns, func(i, j int) bool { return out.CLIRuns[i].UpdatedAt.After(out.CLIRuns[j].UpdatedAt) })
	for _, lane := range laneMap {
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
		return out.Lanes[i].FullName < out.Lanes[j].FullName
	})
	if h, err := m.GetCompletionHealth(ctx, store.ID(workspaceID), store.DigestRange{}); err == nil {
		out.Health = h
	}
	if sum, err := m.GetUsageSummary(ctx, workspaceID, time.Now().UTC().AddDate(0, 0, -30), time.Now().UTC().Add(24*time.Hour), project); err == nil {
		out.MonthSpendUSD = sum.TotalCostUSD
		out.MonthBudgetUSD = sum.BudgetLimitUSD
	}
	return out, nil
}

// seedV3DemoData adds synthetic providers, 14 days of token/cost history,
// a budget, stacked PRs, two fixed findings, and one noisy rule alert so the
// offline demo exercises every V3 UI surface cleanly.
func seedV3DemoData(m *MemStore, now time.Time) {
	f64 := func(v float64) *float64 { return &v }
	ms := func(v int) *int { return &v }
	tAt := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }

	m.providers["prov_openai"] = &store.ProviderRecord{
		ID: "prov_openai", WorkspaceID: "shadow", Name: "Primary OpenAI-compatible",
		Protocol: "openai_chat", BaseURL: "https://api.example.com/v1/chat/completions",
		KeySet: true, KeyHint: "sk-...demo", Enabled: true, Position: 0,
		TimeoutSeconds: 90, MaxRetries: 2, LastCheckAt: tAt(10 * time.Minute), LastCheckMs: ms(412),
		CreatedAt: now.Add(-14 * 24 * time.Hour), UpdatedAt: now.Add(-10 * time.Minute),
	}
	m.providers["prov_anthropic"] = &store.ProviderRecord{
		ID: "prov_anthropic", WorkspaceID: "shadow", Name: "Anthropic fallback",
		Protocol: "anthropic", BaseURL: "https://api.anthropic.com/v1/messages",
		KeySet: true, KeyHint: "sk-ant-...demo", Enabled: true, Position: 1,
		TimeoutSeconds: 90, MaxRetries: 1, LastCheckAt: tAt(25 * time.Minute), LastCheckMs: ms(680),
		CreatedAt: now.Add(-14 * 24 * time.Hour), UpdatedAt: now.Add(-25 * time.Minute),
	}
	m.providers["prov_ollama"] = &store.ProviderRecord{
		ID: "prov_ollama", WorkspaceID: "shadow", Name: "Local Ollama",
		Protocol: "ollama", BaseURL: "http://127.0.0.1:11434",
		KeySet: false, Enabled: true, Position: 2,
		TimeoutSeconds: 120, MaxRetries: 0, LastCheckAt: tAt(5 * time.Minute), LastCheckMs: ms(48),
		CreatedAt: now.Add(-7 * 24 * time.Hour), UpdatedAt: now.Add(-5 * time.Minute),
	}
	m.providerModels["prov_openai"] = []*store.ProviderModelRecord{
		{ProviderID: "prov_openai", ModelID: "gpt-4.1-mini", DisplayName: "GPT-4.1 mini", ContextWindow: 128000, InputPricePer1M: f64(0.40), CachedInputPricePer1M: f64(0.10), OutputPricePer1M: f64(1.60), PriceSource: "manual"},
		{ProviderID: "prov_openai", ModelID: "custom/preview-coder", DisplayName: "Preview Coder", ContextWindow: 64000},
	}
	m.providerModels["prov_anthropic"] = []*store.ProviderModelRecord{
		{ProviderID: "prov_anthropic", ModelID: "claude-sonnet-4-5", DisplayName: "Claude Sonnet 4.5", ContextWindow: 200000, InputPricePer1M: f64(3.00), CachedInputPricePer1M: f64(0.30), OutputPricePer1M: f64(15.00), PriceSource: "manual"},
	}
	m.providerModels["prov_ollama"] = []*store.ProviderModelRecord{
		{ProviderID: "prov_ollama", ModelID: "qwen2.5-coder:32b", DisplayName: "Qwen 2.5 Coder 32B", ContextWindow: 32768, InputPricePer1M: f64(0), OutputPricePer1M: f64(0), PriceSource: "local_free"},
	}
	m.providerRouting["shadow||default"] = &store.ProviderRoutingRule{
		ID: "prr_default", WorkspaceID: "shadow", Step: "default",
		ProviderIDs:        []string{"prov_openai", "prov_anthropic", "prov_ollama"},
		FailoverConditions: store.DefaultFailoverConditions(),
		UpdatedAt:          now.Add(-1 * time.Hour),
	}
	m.budgets["shadow|"] = &store.BudgetConfig{
		ID: "bud_ws", WorkspaceID: "shadow", MonthlyLimitUSD: f64(25.00),
		PerPRLimitUSD: f64(1.00), WarnPercent: 80, ExceededAction: "free_or_local",
		Enabled: true, UpdatedAt: now.Add(-24 * time.Hour),
	}

	// 14 days of synthetic provider_calls including cached + reasoning + 2 unknown-price calls.
	for day := 13; day >= 0; day-- {
		ts := now.Add(-time.Duration(day)*24*time.Hour - 2*time.Hour)
		inTok := int64(18000 + (day%4)*4500)
		cacheTok := int64(6000 + (day%3)*2500)
		outTok := int64(3200 + (day%5)*700)
		reasonTok := int64(900 + (day%2)*400)
		cost := (float64(inTok)*0.40 + float64(cacheTok)*0.10 + float64(outTok+reasonTok)*1.60) / 1_000_000
		m.providerCalls = append(m.providerCalls, &store.ProviderCall{
			ID:                string(store.NewID("pcall_")),
			WorkspaceID:       "shadow",
			RepositoryID:      "repo_payments",
			SnapshotID:        "snap_pr42_head",
			RunID:             "run_pr42_latest",
			Step:              "first_read",
			Attempt:           1,
			ProviderID:        "prov_openai",
			ProviderName:      "Primary OpenAI-compatible",
			Protocol:          "openai_chat",
			Model:             "gpt-4.1-mini",
			InputTokens:       inTok,
			CachedInputTokens: cacheTok,
			OutputTokens:      outTok,
			ReasoningTokens:   reasonTok,
			DurationMs:        2400 + int64(day*90),
			Outcome:           "ok",
			CostUSD:           f64(cost),
			CostKnown:         true,
			CostSource:        "price_list",
			CreatedAt:         ts,
		})
		if day%3 == 0 {
			anthCost := (float64(9000)*3.0 + float64(1800)*15.0) / 1_000_000
			m.providerCalls = append(m.providerCalls, &store.ProviderCall{
				ID:           string(store.NewID("pcall_")),
				WorkspaceID:  "shadow",
				RepositoryID: "repo_payments",
				SnapshotID:   "snap_pr43_clean",
				RunID:        "run_pr43_clean",
				Step:         "second_look",
				Attempt:      2,
				ProviderID:   "prov_anthropic",
				ProviderName: "Anthropic fallback",
				Protocol:     "anthropic",
				Model:        "claude-sonnet-4-5",
				InputTokens:  9000,
				OutputTokens: 1800,
				DurationMs:   3800,
				Outcome:      "ok",
				CostUSD:      f64(anthCost),
				CostKnown:    true,
				CostSource:   "price_list",
				CreatedAt:    ts.Add(15 * time.Minute),
			})
		}
	}
	// Two unknown-price calls so the inline price editor demo state is visible.
	for i := 0; i < 2; i++ {
		m.providerCalls = append(m.providerCalls, &store.ProviderCall{
			ID:           string(store.NewID("pcall_")),
			WorkspaceID:  "shadow",
			RepositoryID: "repo_payments",
			SnapshotID:   "snap_pr42_head",
			Step:         "first_read",
			Attempt:      1,
			ProviderID:   "prov_openai",
			ProviderName: "Primary OpenAI-compatible",
			Protocol:     "openai_chat",
			Model:        "custom/preview-coder",
			InputTokens:  6400,
			OutputTokens: 1100,
			DurationMs:   1900,
			Outcome:      "ok",
			CostKnown:    false,
			CostSource:   "unknown",
			CreatedAt:    now.Add(-time.Duration(i+1) * 3 * time.Hour),
		})
	}

	// Stacked PR chain: PR #42 -> PR #49.
	m.snapshots["snap_pr49_stacked"] = &store.Snapshot{
		ID: "snap_pr49_stacked", RepositoryID: "repo_payments",
		PullRequestNumber: 49, PRTitle: "Add webhook timeout metrics and alert threshold",
		PRAuthor: "alice", PRURL: "https://github.com/octo/payments-api/pull/49",
		BaseRef: "feat/webhook-timeout", HeadRef: "feat/webhook-timeout-metrics",
		Mode: "base", Base: "a94f3c2d88b1e60722c3481a95d11e8f7b02c410",
		Head: "b12c34d56e78f90123456789abcdef0123456789", PatchDigest: "sha256:stack49demo",
		Complete: true, CreatedAt: now.Add(-2 * time.Minute),
	}
	m.runs["run_pr49_stacked"] = &store.Run{
		ID: "run_pr49_stacked", SnapshotID: "snap_pr49_stacked",
		PolicyRevision: "local-review-v1", PolicySource: ".diffotter.json",
		State: "completed", Verdict: "clean", CreatedAt: now.Add(-2 * time.Minute),
		CompletedAt: tAt(1 * time.Minute),
	}

	// Two findings automatically marked fixed on push in PR #42 history.
	m.findings["f_pr42_fixed_1"] = &store.Finding{
		ID: "f_pr42_fixed_1", RunID: "run_pr42_superseded",
		Severity: "warning", Category: "timeout",
		Message:        "HTTP client constructed without an explicit timeout.",
		LifecycleState: store.LifecycleFixed, ResolvedInSnapshotID: "snap_pr42_head",
		Disposition: store.DispositionOpen, Version: 1, CreatedAt: now.Add(-44 * time.Minute),
	}
	m.findings["f_pr42_fixed_2"] = &store.Finding{
		ID: "f_pr42_fixed_2", RunID: "run_pr42_superseded",
		Severity: "info", Category: "style",
		Message:        "Missing brief comment explaining expiry boundary behavior.",
		LifecycleState: store.LifecycleFixed, ResolvedInSnapshotID: "snap_pr42_head",
		Disposition: store.DispositionOpen, Version: 1, CreatedAt: now.Add(-44 * time.Minute),
	}

	// Custom rules & one noisy rule triggering pause suggestion (34 findings, 2 fixed = 5.9%).
	m.customRules["crule_demo_ssrf"] = &store.CustomRule{
		ID: "crule_demo_ssrf", WorkspaceID: "shadow", RuleKey: "lib.sec.ssrf",
		Title: "Validate outbound URLs against SSRF", Category: "security", Severity: "error",
		Instruction: "Reject loopback, link-local, RFC1918, and cloud metadata addresses on user-controlled outbound requests.",
		Mode:        "active", Source: "library", Enabled: true,
		CreatedAt: now.Add(-10 * 24 * time.Hour), UpdatedAt: now.Add(-10 * 24 * time.Hour),
	}
	m.customRules["crule_demo_style"] = &store.CustomRule{
		ID: "crule_demo_style", WorkspaceID: "shadow", RuleKey: "custom.trailing-comment",
		Title: "Require trailing doc notes on helper functions", Category: "style", Severity: "info",
		Instruction: "Flag unexported helpers missing a short purpose comment.",
		Mode:        "active", Source: "custom", Enabled: true,
		CreatedAt: now.Add(-8 * 24 * time.Hour), UpdatedAt: now.Add(-2 * 24 * time.Hour),
	}
	m.ruleStats["shadow|custom.trailing-comment"] = &store.RuleStat{
		WorkspaceID: "shadow", RuleKey: "custom.trailing-comment",
		TotalFindings: 34, FixedCount: 2, DismissedCount: 14, MergedOpenCount: 18,
		SuggestedPause: true, UpdatedAt: now.Add(-1 * time.Hour),
	}
	m.ruleStats["shadow|lib.sec.ssrf"] = &store.RuleStat{
		WorkspaceID: "shadow", RuleKey: "lib.sec.ssrf",
		TotalFindings: 12, FixedCount: 9, DismissedCount: 1, MergedOpenCount: 2,
		SuggestedPause: false, UpdatedAt: now.Add(-2 * time.Hour),
	}

	// Demo CLI runs (PullRequestNumber == 0) so Overview CLI tab shows real demo entries.
	cliPatch1 := []byte("diff --git a/internal/webhook/retry.go b/internal/webhook/retry.go\n--- a/internal/webhook/retry.go\n+++ b/internal/webhook/retry.go\n@@ -10,3 +10,6 @@ func Backoff(attempt int) time.Duration {\n \tbase := time.Second << attempt\n+\t// Demo local CLI capture adding bounded jitter.\n+\treturn base + 150*time.Millisecond\n+\t\n }\n")
	m.snapshots["snap_cli_working_tree"] = &store.Snapshot{
		ID: "snap_cli_working_tree", RepositoryID: "repo_payments", PullRequestNumber: 0,
		PRTitle: "Local CLI review: webhook retry jitter", PRAuthor: "tdvorak",
		BaseRef: "main", HeadRef: "working-tree", Mode: "working_tree",
		Base: "a94f3c2d88b1e60722c3481a95d11e8f7b02c410", Head: "working-tree",
		PatchDigest: digestOf(cliPatch1), Patch: cliPatch1, Complete: true,
		CreatedAt: now.Add(-12 * time.Minute),
	}
	m.runs["run_cli_working_tree"] = &store.Run{
		ID: "run_cli_working_tree", SnapshotID: "snap_cli_working_tree",
		PolicyRevision: "local-review-v1", PolicySource: ".diffotter.json",
		State: "completed", Verdict: "needs_attention", CreatedAt: now.Add(-12 * time.Minute),
		CompletedAt: tAt(11 * time.Minute),
	}
	m.findings["f_cli_1"] = &store.Finding{
		ID: "f_cli_1", RunID: "run_cli_working_tree", Severity: "warning", Category: "reliability",
		Message:     "Jitter constant is deterministic; vary per delivery to avoid synchronized retries.",
		Disposition: store.DispositionOpen, Version: 1, CreatedAt: now.Add(-11 * time.Minute),
	}

	cliPatch2 := []byte("diff --git a/internal/payout/idempotency.go b/internal/payout/idempotency.go\n--- a/internal/payout/idempotency.go\n+++ b/internal/payout/idempotency.go\n@@ -4,3 +4,5 @@ func RequireKey(key string) error {\n \tif key == \"\" {\n+\t\treturn errMissingIdempotencyKey\n \t}\n+\treturn nil\n }\n")
	m.snapshots["snap_cli_staged"] = &store.Snapshot{
		ID: "snap_cli_staged", RepositoryID: "repo_payments", PullRequestNumber: 0,
		PRTitle: "Staged CLI review: payout idempotency guard", PRAuthor: "tdvorak",
		BaseRef: "main", HeadRef: "staged", Mode: "staged",
		Base: "a94f3c2d88b1e60722c3481a95d11e8f7b02c410", Head: "staged",
		PatchDigest: digestOf(cliPatch2), Patch: cliPatch2, Complete: true,
		CreatedAt: now.Add(-35 * time.Minute),
	}
	m.runs["run_cli_staged"] = &store.Run{
		ID: "run_cli_staged", SnapshotID: "snap_cli_staged",
		PolicyRevision: "local-review-v1", PolicySource: ".diffotter.json",
		State: "completed", Verdict: "clean", CreatedAt: now.Add(-35 * time.Minute),
		CompletedAt: tAt(34 * time.Minute),
	}

	// Historical demo PRs across days 2..12 and prev window (day 20) for rich
	// cockpit trends, votes, hotspots, debt, deliveredAsAsked, and learning.
	pr40Patch := []byte("diff --git a/internal/auth/session.go b/internal/auth/session.go\n--- a/internal/auth/session.go\n+++ b/internal/auth/session.go\n@@ -12,2 +12,6 @@ func VerifyCookie(c string) bool {\n+\t// Enforce SameSite=Strict and CSRF origin verification.\n+\treturn verifyCSRFOrigin(c) && checkSessionExpiry(c)\n }\n")
	m.snapshots["snap_pr40_hist"] = &store.Snapshot{
		ID: "snap_pr40_hist", RepositoryID: "repo_payments", PullRequestNumber: 40,
		PRTitle: "Enforce CSRF origin verification on session cookies", PRAuthor: "alice",
		BaseRef: "main", HeadRef: "fix/csrf-origin", Mode: "base",
		Base: "1111111111111111111111111111111111111111", Head: "40abcdef11112222333344445555666677778888",
		PatchDigest: digestOf(pr40Patch), Patch: pr40Patch, Complete: true,
		IssueContext: []store.IssueRef{{
			Number: 102, Title: "Add CSRF origin check on cookies", State: "open",
			BodyExcerpt: "- [ ] Verify CSRF origin header on session cookie validation\n- [ ] Check session expiry on cookie read",
		}},
		CreatedAt: now.Add(-3 * 24 * time.Hour),
	}
	m.runs["run_pr40_hist"] = &store.Run{
		ID: "run_pr40_hist", SnapshotID: "snap_pr40_hist",
		PolicyRevision: "local-review-v1", PolicySource: ".diffotter.json",
		State: "completed", Verdict: "needs_attention", CreatedAt: now.Add(-3 * 24 * time.Hour),
		CompletedAt: tAt(3*24*time.Hour - 25*time.Minute),
	}
	m.findings["f_pr40_acc"] = &store.Finding{
		ID: "f_pr40_acc", RunID: "run_pr40_hist", Severity: "error", Category: "security",
		Message:     "Ensure CSRF origin comparison uses exact scheme and host match.",
		Disposition: store.DispositionAccepted, DispositionBy: "bob", DispositionNote: "Always compare exact scheme and host for CSRF origin headers.",
		Version: 1, CreatedAt: now.Add(-3 * 24 * time.Hour),
	}
	m.findings["f_pr40_dis"] = &store.Finding{
		ID: "f_pr40_dis", RunID: "run_pr40_hist", Severity: "info", Category: "style",
		Message:     "Rename helper verifyCSRFOrigin to checkOrigin.",
		Disposition: store.DispositionDismissed, DispositionBy: "alice", DispositionNote: "Keep explicit verifyCSRFOrigin naming in auth package.",
		Version: 1, CreatedAt: now.Add(-3 * 24 * time.Hour),
	}

	pr39Patch := []byte("diff --git a/internal/webhook/client.go b/internal/webhook/client.go\n--- a/internal/webhook/client.go\n+++ b/internal/webhook/client.go\n@@ -10,2 +10,5 @@ func Do(req *http.Request) error {\n+\t// Bounded read to prevent unbounded memory growth.\n+\tbody, err := io.ReadAll(io.LimitReader(resp.Body, 65536))\n+\t_ = body\n+\treturn err\n }\n")
	m.snapshots["snap_pr39_hist"] = &store.Snapshot{
		ID: "snap_pr39_hist", RepositoryID: "repo_payments", PullRequestNumber: 39,
		PRTitle: "Bound webhook response reads with LimitReader", PRAuthor: "carol",
		BaseRef: "main", HeadRef: "fix/bound-reads", Mode: "base",
		Base: "1111111111111111111111111111111111111111", Head: "39abcdef11112222333344445555666677778888",
		PatchDigest: digestOf(pr39Patch), Patch: pr39Patch, Complete: true,
		CreatedAt: now.Add(-7 * 24 * time.Hour),
	}
	m.runs["run_pr39_hist"] = &store.Run{
		ID: "run_pr39_hist", SnapshotID: "snap_pr39_hist",
		PolicyRevision: "local-review-v1", PolicySource: ".diffotter.json",
		State: "completed", Verdict: "clean", CreatedAt: now.Add(-7 * 24 * time.Hour),
		CompletedAt: tAt(7*24*time.Hour - 2*time.Hour),
	}
	m.findings["f_pr39_res"] = &store.Finding{
		ID: "f_pr39_res", RunID: "run_pr39_hist", Severity: "warning", Category: "performance",
		Message:     "Reuse buffer pool when decoding high-volume webhook payloads.",
		Disposition: store.DispositionResolved, DispositionBy: "carol",
		Version: 1, CreatedAt: now.Add(-7 * 24 * time.Hour),
	}
	m.notes["rn_pr39_learn"] = &store.ReviewNote{
		ID: "rn_pr39_learn", SnapshotID: "snap_pr39_hist", Path: "internal/webhook/client.go",
		Side: "new", StartLine: 11, EndLine: 12, Author: "bob",
		Body:      "Always wrap external HTTP response reads with io.LimitReader before decoding JSON.",
		CreatedAt: now.Add(-7 * 24 * time.Hour), UpdatedAt: now.Add(-7 * 24 * time.Hour),
	}

	pr38Patch := []byte("diff --git a/internal/webhook/client.go b/internal/webhook/client.go\n--- a/internal/webhook/client.go\n+++ b/internal/webhook/client.go\n@@ -2,1 +2,3 @@ package webhook\n+\t// Demo historical webhook refactor\n+\tvar maxRetries = 3\n")
	m.snapshots["snap_pr38_hist"] = &store.Snapshot{
		ID: "snap_pr38_hist", RepositoryID: "repo_payments", PullRequestNumber: 38,
		PRTitle: "Extract webhook retry cap constant", PRAuthor: "dan",
		BaseRef: "main", HeadRef: "chore/retry-cap", Mode: "base",
		Base: "1111111111111111111111111111111111111111", Head: "38abcdef11112222333344445555666677778888",
		PatchDigest: digestOf(pr38Patch), Patch: pr38Patch, Complete: true,
		CreatedAt: now.Add(-11 * 24 * time.Hour),
	}
	m.runs["run_pr38_hist"] = &store.Run{
		ID: "run_pr38_hist", SnapshotID: "snap_pr38_hist",
		PolicyRevision: "local-review-v1", PolicySource: ".diffotter.json",
		State: "completed", Verdict: "clean", CreatedAt: now.Add(-11 * 24 * time.Hour),
		CompletedAt: tAt(11*24*time.Hour - 45*time.Minute),
	}
	m.findings["f_pr38_dis"] = &store.Finding{
		ID: "f_pr38_dis", RunID: "run_pr38_hist", Severity: "info", Category: "style",
		Message:     "Export maxRetries for test inspection.",
		Disposition: store.DispositionDismissed, DispositionBy: "dan",
		Version: 1, CreatedAt: now.Add(-11 * 24 * time.Hour),
	}

	// Prior-window PR so prevPrsProcessed > 0 on the default 15-day cockpit view.
	m.snapshots["snap_pr37_prev"] = &store.Snapshot{
		ID: "snap_pr37_prev", RepositoryID: "repo_payments", PullRequestNumber: 37,
		PRTitle: "Normalize currency rounding error message", PRAuthor: "bob",
		BaseRef: "main", HeadRef: "fix/rounding-msg", Mode: "base",
		Base: "1111111111111111111111111111111111111111", Head: "37abcdef11112222333344445555666677778888",
		PatchDigest: "sha256:pr37prev", Complete: true,
		CreatedAt: now.Add(-20 * 24 * time.Hour),
	}
	m.runs["run_pr37_prev"] = &store.Run{
		ID: "run_pr37_prev", SnapshotID: "snap_pr37_prev",
		PolicyRevision: "local-review-v1", PolicySource: ".diffotter.json",
		State: "completed", Verdict: "clean", CreatedAt: now.Add(-20 * 24 * time.Hour),
		CompletedAt: tAt(20*24*time.Hour - 20*time.Minute),
	}
}

// GetWorkspaceCockpit implements store.CockpitStore over MemStore.
func (m *MemStore) GetWorkspaceCockpit(_ context.Context, workspaceID, project string, days int, learning store.CockpitLearningStatus) (*store.CockpitPayload, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	in := store.CockpitInput{
		Workspace: workspaceID,
		Project:   project,
		Days:      days,
		Now:       m.nowUTC(),
		Learning:  learning,
	}
	in.Learning.DraftedCount = 0
	for _, r := range m.customRules {
		if (workspaceID == "" || r.WorkspaceID == workspaceID) && r.Source == "learned_reviews" {
			in.Learning.DraftedCount++
			if ts := r.CreatedAt.UTC().Format(time.RFC3339); in.Learning.LastRunAt == "" || ts > in.Learning.LastRunAt {
				in.Learning.LastRunAt = ts
			}
		}
	}

	repoMatch := func(repo *store.Repository) bool {
		if repo == nil {
			return false
		}
		if workspaceID != "" && string(repo.WorkspaceID) != workspaceID {
			return false
		}
		if project != "" && string(repo.ID) != project && !strings.EqualFold(repo.FullName, project) {
			return false
		}
		return true
	}

	for _, sn := range m.snapshots {
		repo := m.repositories[sn.RepositoryID]
		if !repoMatch(repo) {
			continue
		}
		in.Snapshots = append(in.Snapshots, store.CockpitSnapshotFact{
			SnapshotID:   string(sn.ID),
			Repository:   repo.FullName,
			PullNumber:   sn.PullRequestNumber,
			PRTitle:      sn.PRTitle,
			PRBody:       sn.PRBody,
			Patch:        sn.Patch,
			IssueContext: sn.IssueContext,
			CreatedAt:    sn.CreatedAt,
		})
	}
	runByID := map[store.ID]*store.Run{}
	for _, r := range m.runs {
		sn := m.snapshots[r.SnapshotID]
		if sn == nil {
			continue
		}
		repo := m.repositories[sn.RepositoryID]
		if !repoMatch(repo) {
			continue
		}
		runByID[r.ID] = r
		in.Runs = append(in.Runs, store.CockpitRunFact{
			RunID:             string(r.ID),
			SnapshotID:        string(sn.ID),
			Repository:        repo.FullName,
			PullNumber:        sn.PullRequestNumber,
			State:             string(r.State),
			Verdict:           string(r.Verdict),
			CreatedAt:         r.CreatedAt,
			CompletedAt:       r.CompletedAt,
			SnapshotCreatedAt: sn.CreatedAt,
		})
	}
	for _, f := range m.findings {
		if f.Suppressed {
			continue
		}
		r := runByID[f.RunID]
		if r == nil {
			continue
		}
		sn := m.snapshots[r.SnapshotID]
		repo := m.repositories[sn.RepositoryID]
		path := ""
		if len(f.Evidence) > 0 {
			path = f.Evidence[0].Path
		}
		in.Findings = append(in.Findings, store.CockpitFindingFact{
			ID:             string(f.ID),
			Repository:     repo.FullName,
			PullNumber:     sn.PullRequestNumber,
			SnapshotID:     string(sn.ID),
			Severity:       string(f.Severity),
			Category:       f.Category,
			Message:        f.Message,
			Path:           path,
			Disposition:    f.Disposition,
			LifecycleState: f.LifecycleState,
			CreatedAt:      f.CreatedAt,
		})
	}
	return store.BuildCockpit(in), nil
}

// CollectPastReviewSignals returns findings and notes within since for learning.
func (m *MemStore) CollectPastReviewSignals(_ context.Context, workspaceID, repository string, since time.Time) ([]rules.PastFinding, []rules.PastNote, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	matchRepo := func(repo *store.Repository) bool {
		if repo == nil {
			return false
		}
		if workspaceID != "" && string(repo.WorkspaceID) != workspaceID {
			return false
		}
		if repository != "" && string(repo.ID) != repository && !strings.EqualFold(repo.FullName, repository) {
			return false
		}
		return true
	}

	var findings []rules.PastFinding
	for _, f := range m.findings {
		if f.Suppressed || (!since.IsZero() && f.CreatedAt.Before(since)) {
			continue
		}
		r := m.runs[f.RunID]
		if r == nil {
			continue
		}
		sn := m.snapshots[r.SnapshotID]
		if sn == nil {
			continue
		}
		repo := m.repositories[sn.RepositoryID]
		if !matchRepo(repo) {
			continue
		}
		path := ""
		if len(f.Evidence) > 0 {
			path = f.Evidence[0].Path
		}
		findings = append(findings, rules.PastFinding{
			ID:              string(f.ID),
			Repository:      repo.FullName,
			PullNumber:      sn.PullRequestNumber,
			PRAuthor:        sn.PRAuthor,
			Category:        f.Category,
			Severity:        string(f.Severity),
			Path:            path,
			Message:         f.Message,
			Disposition:     f.Disposition,
			DispositionNote: f.DispositionNote,
			DispositionBy:   f.DispositionBy,
			LifecycleState:  f.LifecycleState,
			CreatedAt:       f.CreatedAt,
		})
	}
	var notes []rules.PastNote
	for _, n := range m.notes {
		if !since.IsZero() && n.CreatedAt.Before(since) {
			continue
		}
		sn := m.snapshots[n.SnapshotID]
		if sn == nil {
			continue
		}
		repo := m.repositories[sn.RepositoryID]
		if !matchRepo(repo) {
			continue
		}
		notes = append(notes, rules.PastNote{
			ID:         string(n.ID),
			Repository: repo.FullName,
			PullNumber: sn.PullRequestNumber,
			PRAuthor:   sn.PRAuthor,
			Author:     n.Author,
			Path:       n.Path,
			Body:       n.Body,
			CreatedAt:  n.CreatedAt,
		})
	}
	return findings, notes, nil
}
