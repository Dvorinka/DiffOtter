package api

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

// policyOverrideKey identifies one override scope in the in-memory map.
func policyOverrideKey(workspaceID, repositoryID store.ID) string {
	return string(workspaceID) + "\x00" + string(repositoryID)
}

func clonePolicyOverride(o *store.PolicyOverride) *store.PolicyOverride {
	cp := *o
	cp.Policy = append(json.RawMessage(nil), o.Policy...)
	return &cp
}

// GetPolicyOverride returns the in-memory override for one scope.
func (m *MemStore) GetPolicyOverride(_ context.Context, workspaceID, repositoryID store.ID) (*store.PolicyOverride, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	o, ok := m.policyOverrides[policyOverrideKey(workspaceID, repositoryID)]
	if !ok {
		return nil, store.ErrNotFound
	}
	return clonePolicyOverride(o), nil
}

// SetPolicyOverride inserts or replaces the in-memory override for one scope.
func (m *MemStore) SetPolicyOverride(ctx context.Context, override *store.PolicyOverride) (*store.PolicyOverride, error) {
	if err := override.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := clonePolicyOverride(override)
	cp.ActorID = store.ActorIDFromContext(ctx)
	cp.UpdatedAt = time.Now().UTC()
	m.policyOverrides[policyOverrideKey(cp.WorkspaceID, cp.RepositoryID)] = cp
	m.persistLocalStateLocked()
	return clonePolicyOverride(cp), nil
}

// DeletePolicyOverride removes the in-memory override for one scope.
func (m *MemStore) DeletePolicyOverride(_ context.Context, workspaceID, repositoryID store.ID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := policyOverrideKey(workspaceID, repositoryID)
	if _, ok := m.policyOverrides[key]; !ok {
		return store.ErrNotFound
	}
	delete(m.policyOverrides, key)
	m.persistLocalStateLocked()
	return nil
}

// ListPolicyOverrides returns every in-memory override for one workspace,
// workspace scope first, then repository scopes ordered by repository ID.
func (m *MemStore) ListPolicyOverrides(_ context.Context, workspaceID store.ID) ([]*store.PolicyOverride, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*store.PolicyOverride
	for _, o := range m.policyOverrides {
		if o.WorkspaceID == workspaceID {
			out = append(out, clonePolicyOverride(o))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].RepositoryID == "") != (out[j].RepositoryID == "") {
			return out[i].RepositoryID == ""
		}
		return out[i].RepositoryID < out[j].RepositoryID
	})
	return out, nil
}

// cloneQueueView copies one saved queue view.
func cloneQueueView(v *store.QueueSavedView) *store.QueueSavedView {
	cp := *v
	return &cp
}

// ListQueueViews returns every in-memory saved queue view for one workspace,
// ordered by name ascending then ID ascending.
func (m *MemStore) ListQueueViews(_ context.Context, workspaceID store.ID) ([]*store.QueueSavedView, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*store.QueueSavedView
	for _, v := range m.queueViews {
		if v.WorkspaceID == workspaceID {
			out = append(out, cloneQueueView(v))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// CreateQueueView inserts one in-memory saved queue view. A duplicate
// (workspace, name) pair returns store.ErrDuplicate; reaching the
// per-workspace view bound returns store.ErrInvalidInput.
func (m *MemStore) CreateQueueView(ctx context.Context, view *store.QueueSavedView) (*store.QueueSavedView, error) {
	if err := view.Validate(); err != nil {
		return nil, err
	}
	filters, err := json.Marshal(view.Filters)
	if err != nil {
		return nil, err
	}
	if len(filters) > store.MaxQueueViewFiltersBytes {
		return nil, store.ErrInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, v := range m.queueViews {
		if v.WorkspaceID != view.WorkspaceID {
			continue
		}
		count++
		if v.Name == view.Name {
			return nil, store.ErrDuplicate
		}
	}
	if count >= store.MaxQueueViewsPerWorkspace {
		return nil, store.ErrInvalidInput
	}
	cp := cloneQueueView(view)
	cp.ActorID = store.ActorIDFromContext(ctx)
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	m.queueViews[cp.ID] = cp
	m.persistLocalStateLocked()
	return cloneQueueView(cp), nil
}

// DeleteQueueView removes one in-memory saved queue view owned by the
// workspace.
func (m *MemStore) DeleteQueueView(_ context.Context, workspaceID, viewID store.ID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.queueViews[viewID]
	if !ok || v.WorkspaceID != workspaceID {
		return store.ErrNotFound
	}
	delete(m.queueViews, viewID)
	m.persistLocalStateLocked()
	return nil
}

func (m *MemStore) UpdateRunUsage(_ context.Context, runID store.ID, usage *store.RunUsage) error {
	if usage == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok {
		return store.ErrNotFound
	}
	cp := *usage
	r.Usage = &cp
	return nil
}

// AggregateRunUsage returns recorded run usage for workspaceID (all
// workspaces when empty) inside the inclusive [from, to] window, grouped by
// repository, provider label and UTC day via the shared store.AggregateUsage.
func (m *MemStore) AggregateRunUsage(_ context.Context, workspaceID store.ID, from, to time.Time) ([]*store.UsageRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rng := store.UsageRange{From: from.UTC(), To: to.UTC()}
	var facts []store.UsageFact
	for _, run := range m.runs {
		if !rng.Contains(run.CreatedAt) {
			continue
		}
		snap, ok := m.snapshots[run.SnapshotID]
		if !ok {
			continue
		}
		repo, ok := m.repositories[snap.RepositoryID]
		if !ok {
			continue
		}
		if workspaceID != "" && repo.WorkspaceID != workspaceID {
			continue
		}
		facts = append(facts, store.UsageFact{Repository: repo.FullName, CreatedAt: run.CreatedAt, Usage: run.Usage})
	}
	return store.AggregateUsage(facts), nil
}

// GetSecurityPosture aggregates security posture for workspaceID (all
// workspaces when empty) optionally narrowed to one repositoryID inside an
// optional inclusive range, via the shared store.BuildSecurityPosture so
// MemStore and Postgres return equal results.
func (m *MemStore) GetSecurityPosture(_ context.Context, workspaceID store.ID, repositoryID store.ID, rng store.DigestRange) (*store.SecurityPosture, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	in := store.SecurityPostureInput{Range: rng}

	// Collect in-scope repositories.
	repoInScope := map[store.ID]bool{}
	for _, repo := range m.repositories {
		if workspaceID != "" && repo.WorkspaceID != workspaceID {
			continue
		}
		if repositoryID != "" && repo.ID != repositoryID {
			continue
		}
		repoInScope[repo.ID] = true
		in.TotalRepositories++
	}

	// Collect in-scope snapshots.
	snapInScope := map[store.ID]bool{}
	for _, snap := range m.snapshots {
		if !repoInScope[snap.RepositoryID] {
			continue
		}
		if !rng.Contains(snap.CreatedAt) {
			continue
		}
		snapInScope[snap.ID] = true
		in.Snapshots = append(in.Snapshots, store.PostureSnapshotFact{
			ID: snap.ID, CreatedAt: snap.CreatedAt, Complete: snap.Complete,
		})
	}

	// Collect in-scope runs.
	runInScope := map[store.ID]bool{}
	for _, run := range m.runs {
		if !snapInScope[run.SnapshotID] {
			continue
		}
		if !rng.Contains(run.CreatedAt) {
			continue
		}
		runInScope[run.ID] = true
		in.Runs = append(in.Runs, store.PostureRunFact{
			SnapshotID: run.SnapshotID,
			CreatedAt:  run.CreatedAt,
			State:      string(run.State),
			Verdict:    string(run.Verdict),
			Coverage:   run.Coverage,
			Unanchored: run.Unanchored,
		})
	}

	// Collect in-scope findings.
	for _, f := range m.findings {
		if !runInScope[f.RunID] {
			continue
		}
		run := m.runs[f.RunID]
		if run == nil {
			continue
		}
		path := ""
		if len(f.Evidence) > 0 {
			path = f.Evidence[0].Path
		}
		in.Findings = append(in.Findings, store.PostureFindingFact{
			RunCreatedAt: run.CreatedAt,
			CreatedAt:    f.CreatedAt,
			Severity:     string(f.Severity),
			Category:     f.Category,
			Suppressed:   f.Suppressed,
			Disposition:  f.Disposition,
			Path:         path,
		})
	}

	return store.BuildSecurityPosture(in), nil
}

func (m *MemStore) CreateLearnedRule(ctx context.Context, rule *store.LearnedRule) (*store.LearnedRule, error) {
	if rule == nil || rule.WorkspaceID == "" || rule.Category == "" || rule.Reason == "" {
		return nil, store.ErrInvalidInput
	}
	status := rule.Status
	if status == "" {
		status = store.LearnedRuleProposed
	}
	if !store.ValidLearnedRuleStatus(status) {
		return nil, store.ErrInvalidInput
	}
	proposedBy := rule.ProposedBy
	if proposedBy == "" {
		proposedBy = "reviewer"
	}
	id := rule.ID
	if id == "" {
		id = store.NewID("lr_")
	}
	now := time.Now().UTC()
	saved := &store.LearnedRule{
		ID:              id,
		WorkspaceID:     rule.WorkspaceID,
		RepositoryID:    rule.RepositoryID,
		Category:        rule.Category,
		PathPattern:     rule.PathPattern,
		Reason:          rule.Reason,
		Status:          status,
		SourceFindingID: rule.SourceFindingID,
		ProposedBy:      proposedBy,
		ReviewedBy:      rule.ReviewedBy,
		ActorID:         store.ActorIDFromContext(ctx),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.learnedRules[id] = saved
	m.persistLocalStateLocked()
	cp := *saved
	return &cp, nil
}

func (m *MemStore) GetLearnedRule(_ context.Context, id store.ID) (*store.LearnedRule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	lr, ok := m.learnedRules[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := *lr
	return &cp, nil
}

func (m *MemStore) ListLearnedRules(_ context.Context, workspaceID store.ID) ([]*store.LearnedRule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.LearnedRule, 0, len(m.learnedRules))
	for _, lr := range m.learnedRules {
		if workspaceID == "" || lr.WorkspaceID == workspaceID {
			cp := *lr
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (m *MemStore) UpdateLearnedRuleStatus(ctx context.Context, id store.ID, status, reviewedBy string) (*store.LearnedRule, error) {
	if !store.ValidLearnedRuleStatus(status) {
		return nil, store.ErrInvalidInput
	}
	if reviewedBy == "" {
		reviewedBy = "operator"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	lr, ok := m.learnedRules[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	lr.Status = status
	lr.ReviewedBy = reviewedBy
	lr.ActorID = store.ActorIDFromContext(ctx)
	lr.UpdatedAt = time.Now().UTC()
	m.persistLocalStateLocked()
	cp := *lr
	return &cp, nil
}

// ListReviewLooks returns the in-memory saved looks of one workspace by name.
func (m *MemStore) ListReviewLooks(_ context.Context, workspaceID store.ID) ([]*store.ReviewLook, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*store.ReviewLook
	for _, l := range m.reviewLooks {
		if l.WorkspaceID == workspaceID {
			cp := *l
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// SaveReviewLook stores a look in memory, replacing the one with its name.
func (m *MemStore) SaveReviewLook(ctx context.Context, look *store.ReviewLook) (*store.ReviewLook, error) {
	if err := look.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *look
	count, replaces := 0, false
	for _, l := range m.reviewLooks {
		if l.WorkspaceID != look.WorkspaceID {
			continue
		}
		count++
		if l.Name == look.Name {
			cp.ID, replaces = l.ID, true
		}
	}
	if !replaces && count >= store.MaxReviewLooksPerWorkspace {
		return nil, store.ErrInvalidInput
	}
	cp.ActorID = store.ActorIDFromContext(ctx)
	cp.UpdatedAt = time.Now().UTC()
	m.reviewLooks[cp.ID] = &cp
	m.persistLocalStateLocked()
	out := cp
	return &out, nil
}

// DeleteReviewLook removes one in-memory look owned by the workspace.
func (m *MemStore) DeleteReviewLook(_ context.Context, workspaceID, lookID store.ID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if l, ok := m.reviewLooks[lookID]; !ok || l.WorkspaceID != workspaceID {
		return store.ErrNotFound
	}
	delete(m.reviewLooks, lookID)
	m.persistLocalStateLocked()
	return nil
}
