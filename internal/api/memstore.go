package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// MemStore is a thread-safe in-memory implementation of WorkspaceStore used for
// demo mode, local repository review UI mode, and API tests.
type MemStore struct {
	mu              sync.RWMutex
	workspaces      map[store.ID]*store.Workspace
	installations   map[int64]*store.Installation
	repositories    map[store.ID]*store.Repository
	snapshots       map[store.ID]*store.Snapshot
	runs            map[store.ID]*store.Run
	findings        map[store.ID]*store.Finding
	audits          map[store.ID][]*store.FindingAudit
	fileReviews     map[store.ID]map[string]*store.FileReview
	notes           map[store.ID]*store.ReviewNote
	publish         map[store.ID][]*store.PublishIntent
	learnedRules    map[store.ID]*store.LearnedRule
	principals      map[store.ID]*store.Principal
	memberships     map[store.ID][]*store.Membership
	scimGroups      map[store.ID]*store.SCIMGroup
	scimMembers     map[store.ID]map[store.ID]struct{}
	deliveries      []*store.Delivery
	auditEvents     []*store.AuditEvent
	checkIgnores    map[store.ID]map[string]*store.PreMergeCheckIgnore
	policyOverrides map[string]*store.PolicyOverride
	queueViews      map[store.ID]*store.QueueSavedView
	localEnabled    bool
	localOpts       snapshot.Options
	localPolicyPath string
}

// NewMemStore returns an empty in-memory WorkspaceStore.
func NewMemStore() *MemStore {
	return &MemStore{
		workspaces:      map[store.ID]*store.Workspace{},
		installations:   map[int64]*store.Installation{},
		repositories:    map[store.ID]*store.Repository{},
		snapshots:       map[store.ID]*store.Snapshot{},
		runs:            map[store.ID]*store.Run{},
		findings:        map[store.ID]*store.Finding{},
		audits:          map[store.ID][]*store.FindingAudit{},
		fileReviews:     map[store.ID]map[string]*store.FileReview{},
		notes:           map[store.ID]*store.ReviewNote{},
		publish:         map[store.ID][]*store.PublishIntent{},
		learnedRules:    map[store.ID]*store.LearnedRule{},
		principals:      map[store.ID]*store.Principal{},
		memberships:     map[store.ID][]*store.Membership{},
		scimGroups:      map[store.ID]*store.SCIMGroup{},
		scimMembers:     map[store.ID]map[store.ID]struct{}{},
		checkIgnores:    map[store.ID]map[string]*store.PreMergeCheckIgnore{},
		policyOverrides: map[string]*store.PolicyOverride{},
		queueViews:      map[store.ID]*store.QueueSavedView{},
	}
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func cloneFinding(f *store.Finding) *store.Finding {
	cp := *f
	cp.DispositionAt = cloneTimePtr(f.DispositionAt)
	cp.Evidence = append([]review.Evidence(nil), f.Evidence...)
	cp.Suggestions = append([]review.Suggestion(nil), f.Suggestions...)
	return &cp
}

func cloneWorkspace(w *store.Workspace) *store.Workspace {
	cp := *w
	if w.RetentionDays != nil {
		days := *w.RetentionDays
		cp.RetentionDays = &days
	}
	return &cp
}

// CreateWorkspace stores a new in-memory workspace.
func (m *MemStore) CreateWorkspace(_ context.Context, w *store.Workspace) error {
	if err := w.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if w.ID == "" {
		w.ID = store.NewID("w")
	}
	if w.CreatedAt.IsZero() {
		w.CreatedAt = time.Now().UTC()
	}
	if _, exists := m.workspaces[w.ID]; exists {
		return store.ErrConflict
	}
	m.workspaces[w.ID] = cloneWorkspace(w)
	return nil
}

// GetWorkspace returns the in-memory workspace by ID.
func (m *MemStore) GetWorkspace(_ context.Context, id store.ID) (*store.Workspace, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	w, ok := m.workspaces[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return cloneWorkspace(w), nil
}

// FindWorkspace resolves an in-memory workspace by exact ID or name.
func (m *MemStore) FindWorkspace(_ context.Context, idOrName string) (*store.Workspace, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if w, ok := m.workspaces[store.ID(idOrName)]; ok {
		return cloneWorkspace(w), nil
	}
	for _, w := range m.workspaces {
		if w.Name == idOrName {
			return cloneWorkspace(w), nil
		}
	}
	return nil, store.ErrNotFound
}

// ListWorkspaces returns all in-memory workspaces ordered by creation time.
func (m *MemStore) ListWorkspaces(_ context.Context) ([]*store.Workspace, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.Workspace, 0, len(m.workspaces))
	for _, w := range m.workspaces {
		out = append(out, cloneWorkspace(w))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

// SetWorkspaceRetention sets or clears (nil days) the in-memory per-workspace
// retention window and returns the updated workspace.
func (m *MemStore) SetWorkspaceRetention(_ context.Context, id store.ID, days *int) (*store.Workspace, error) {
	if days != nil && (*days < store.MinRetentionDays || *days > store.MaxRetentionDays) {
		return nil, store.ErrInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.workspaces[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := cloneWorkspace(w)
	if days == nil {
		cp.RetentionDays = nil
	} else {
		v := *days
		cp.RetentionDays = &v
	}
	m.workspaces[id] = cp
	return cloneWorkspace(cp), nil
}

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
	return nil
}

func (m *MemStore) ListInstallations(context.Context) ([]*store.Installation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.Installation, 0, len(m.installations))
	for _, in := range m.installations {
		cp := *in
		cp.LastEventAt = cloneTimePtr(in.LastEventAt)
		cp.LastSuccessAt = cloneTimePtr(in.LastSuccessAt)
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *MemStore) GetInstallation(_ context.Context, id int64) (*store.Installation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	in, ok := m.installations[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := *in
	cp.LastEventAt = cloneTimePtr(in.LastEventAt)
	cp.LastSuccessAt = cloneTimePtr(in.LastSuccessAt)
	return &cp, nil
}

func (m *MemStore) ListRepositoriesByInstallation(_ context.Context, installationID int64) ([]*store.Repository, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.Repository, 0)
	for _, repo := range m.repositories {
		if repo.InstallationID == installationID {
			cp := *repo
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FullName < out[j].FullName })
	return out, nil
}

func (m *MemStore) ListRepositories(_ context.Context, workspaceID store.ID) ([]*store.Repository, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.Repository, 0)
	for _, repo := range m.repositories {
		if workspaceID == "" || repo.WorkspaceID == workspaceID {
			cp := *repo
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FullName < out[j].FullName })
	return out, nil
}

func (m *MemStore) GetRepository(_ context.Context, id store.ID) (*store.Repository, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	repo, ok := m.repositories[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := *repo
	return &cp, nil
}

func (m *MemStore) FindRepository(_ context.Context, owner, name string) (*store.Repository, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, repo := range m.repositories {
		if repo.Owner == owner && repo.Name == name {
			cp := *repo
			return &cp, nil
		}
	}
	return nil, store.ErrNotFound
}

func (m *MemStore) GetRepositoryByProvider(_ context.Context, installationID int64, providerRepository store.ID) (*store.Repository, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, repo := range m.repositories {
		if repo.InstallationID == installationID && repo.ProviderRepository == providerRepository {
			cp := *repo
			return &cp, nil
		}
	}
	return nil, store.ErrNotFound
}

func cloneIssueRefs(in []store.IssueRef) []store.IssueRef {
	if len(in) == 0 {
		return nil
	}
	out := make([]store.IssueRef, len(in))
	for i, ref := range in {
		ref.Labels = append([]string(nil), ref.Labels...)
		out[i] = ref
	}
	return out
}

func (m *MemStore) GetSnapshot(_ context.Context, id store.ID) (*store.Snapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	sn, ok := m.snapshots[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := *sn
	cp.IncompleteReasons = append([]string(nil), sn.IncompleteReasons...)
	cp.IssueContext = cloneIssueRefs(sn.IssueContext)
	cp.Patch = append([]byte(nil), sn.Patch...)
	return &cp, nil
}

func (m *MemStore) ListSnapshots(_ context.Context, repositoryID store.ID) ([]*store.Snapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.Snapshot, 0)
	for _, sn := range m.snapshots {
		if sn.RepositoryID == repositoryID {
			cp := *sn
			cp.IncompleteReasons = append([]string(nil), sn.IncompleteReasons...)
			cp.IssueContext = cloneIssueRefs(sn.IssueContext)
			cp.Patch = append([]byte(nil), sn.Patch...)
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// DeleteRepositoryData removes all snapshots (cascading runs, findings,
// audits, file reviews, notes, and publish intents) and repo-scoped learned
// rules for repositoryID.
func (m *MemStore) DeleteRepositoryData(_ context.Context, repositoryID store.ID) (*store.RepoDeleteReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var snapsDeleted, rulesDeleted int64
	snapIDs := map[store.ID]bool{}
	for id, sn := range m.snapshots {
		if sn.RepositoryID == repositoryID {
			snapIDs[id] = true
			delete(m.snapshots, id)
			delete(m.fileReviews, id)
			snapsDeleted++
		}
	}
	for id, n := range m.notes {
		if snapIDs[n.SnapshotID] {
			delete(m.notes, id)
		}
	}
	runIDs := map[store.ID]bool{}
	for id, r := range m.runs {
		if snapIDs[r.SnapshotID] {
			runIDs[id] = true
			delete(m.runs, id)
			delete(m.publish, id)
		}
	}
	for id, f := range m.findings {
		if runIDs[f.RunID] {
			delete(m.findings, id)
			delete(m.audits, id)
		}
	}
	for id, lr := range m.learnedRules {
		if lr.RepositoryID == repositoryID {
			delete(m.learnedRules, id)
			rulesDeleted++
		}
	}
	return &store.RepoDeleteReport{
		RepositoryID:        repositoryID,
		SnapshotsDeleted:    snapsDeleted,
		LearnedRulesDeleted: rulesDeleted,
		DeletedAt:           time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func (m *MemStore) CreateRun(_ context.Context, r *store.Run) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.ID == "" {
		r.ID = store.NewID("run_")
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	if err := r.Validate(); err != nil {
		return err
	}
	cp := *r
	cp.PreMergeChecks = clonePreMergeChecks(r.PreMergeChecks)
	if r.MergeRisk != nil {
		riskCopy := *r.MergeRisk
		riskCopy.Reasons = append([]string(nil), r.MergeRisk.Reasons...)
		cp.MergeRisk = &riskCopy
	}
	m.runs[r.ID] = &cp
	return nil
}

func (m *MemStore) CompleteRun(_ context.Context, runID store.ID, state review.State, verdict review.Verdict, coverage review.Coverage, incompleteReasons []string, unanchored []review.UnanchoredFinding, docstrings []review.DocstringSuggestion, mergeRisk *review.MergeRisk, premergeChecks []review.PreMergeCheckResult, finishingTouches []review.FinishingTouchRecipe, findings []*store.Finding) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok || r.State != review.StatePending {
		return fmt.Errorf("%w: run %s is not pending", store.ErrInvalidInput, runID)
	}
	now := time.Now().UTC()
	covCopy := coverage
	r.State = state
	r.Verdict = verdict
	r.Coverage = &covCopy
	r.IncompleteReasons = append([]string(nil), incompleteReasons...)
	r.Unanchored = append([]review.UnanchoredFinding(nil), unanchored...)
	r.Docstrings = append([]review.DocstringSuggestion(nil), docstrings...)
	if mergeRisk != nil {
		riskCopy := *mergeRisk
		riskCopy.Reasons = append([]string(nil), mergeRisk.Reasons...)
		r.MergeRisk = &riskCopy
	} else {
		r.MergeRisk = nil
	}
	r.PreMergeChecks = clonePreMergeChecks(premergeChecks)
	r.FinishingTouches = append([]review.FinishingTouchRecipe(nil), finishingTouches...)
	r.CompletedAt = &now
	for id, f := range m.findings {
		if f.RunID == runID {
			delete(m.findings, id)
		}
	}
	for _, f := range findings {
		cp := cloneFinding(f)
		cp.RunID = runID
		if cp.ID == "" {
			cp.ID = store.NewID("f_")
		}
		if cp.Disposition == "" {
			cp.Disposition = store.DispositionOpen
		}
		if cp.Version <= 0 {
			cp.Version = 1
		}
		cp.CreatedAt = now
		m.findings[cp.ID] = cp
	}
	return nil
}

func (m *MemStore) GetRun(_ context.Context, id store.ID) (*store.Run, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.runs[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := *r
	cp.CompletedAt = cloneTimePtr(r.CompletedAt)
	cp.IncompleteReasons = append([]string(nil), r.IncompleteReasons...)
	cp.Unanchored = append([]review.UnanchoredFinding(nil), r.Unanchored...)
	cp.Docstrings = append([]review.DocstringSuggestion(nil), r.Docstrings...)
	cp.PreMergeChecks = clonePreMergeChecks(r.PreMergeChecks)
	if r.MergeRisk != nil {
		riskCopy := *r.MergeRisk
		riskCopy.Reasons = append([]string(nil), r.MergeRisk.Reasons...)
		cp.MergeRisk = &riskCopy
	}
	return &cp, nil
}

// clonePreMergeChecks deep-copies stored pre-merge check results so callers
// can never mutate MemStore state through a returned slice.
func clonePreMergeChecks(checks []review.PreMergeCheckResult) []review.PreMergeCheckResult {
	if len(checks) == 0 {
		return nil
	}
	out := make([]review.PreMergeCheckResult, len(checks))
	for i, c := range checks {
		out[i] = c
		out[i].Evidence = append([]string(nil), c.Evidence...)
		if c.Ignored != nil {
			ig := *c.Ignored
			out[i].Ignored = &ig
		}
	}
	return out
}

// UpdateRunPreReview persists recomputed deterministic merge-risk and
// pre-merge check results for an existing run without touching findings,
// state or verdict.
func (m *MemStore) UpdateRunPreReview(_ context.Context, runID store.ID, mergeRisk *review.MergeRisk, premergeChecks []review.PreMergeCheckResult) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok {
		return store.ErrNotFound
	}
	if mergeRisk != nil {
		riskCopy := *mergeRisk
		riskCopy.Reasons = append([]string(nil), mergeRisk.Reasons...)
		r.MergeRisk = &riskCopy
	} else {
		r.MergeRisk = nil
	}
	r.PreMergeChecks = clonePreMergeChecks(premergeChecks)
	return nil
}

// IgnorePreMergeCheck upserts one durable ignore per run/check with the
// verified actor and returns the stored record.
func (m *MemStore) IgnorePreMergeCheck(ctx context.Context, ignore *store.PreMergeCheckIgnore) (*store.PreMergeCheckIgnore, error) {
	if err := ignore.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.runs[ignore.RunID]; !ok {
		return nil, store.ErrNotFound
	}
	byCheck, ok := m.checkIgnores[ignore.RunID]
	if !ok {
		byCheck = map[string]*store.PreMergeCheckIgnore{}
		m.checkIgnores[ignore.RunID] = byCheck
	}
	now := time.Now().UTC()
	stored := *ignore
	stored.ActorID = store.ActorIDFromContext(ctx)
	stored.CreatedAt = now
	byCheck[ignore.CheckID] = &stored
	cp := stored
	return &cp, nil
}

// ListPreMergeCheckIgnores returns the durable ignores recorded for one
// run, ordered by check ID.
func (m *MemStore) ListPreMergeCheckIgnores(_ context.Context, runID store.ID) ([]*store.PreMergeCheckIgnore, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	byCheck := m.checkIgnores[runID]
	out := make([]*store.PreMergeCheckIgnore, 0, len(byCheck))
	for _, ig := range byCheck {
		cp := *ig
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CheckID < out[j].CheckID })
	return out, nil
}

func (m *MemStore) ListRunsBySnapshot(_ context.Context, snapshotID store.ID) ([]*store.Run, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.Run, 0)
	for _, r := range m.runs {
		if r.SnapshotID == snapshotID {
			cp := *r
			cp.CompletedAt = cloneTimePtr(r.CompletedAt)
			cp.IncompleteReasons = append([]string(nil), r.IncompleteReasons...)
			cp.PreMergeChecks = clonePreMergeChecks(r.PreMergeChecks)
			if r.MergeRisk != nil {
				riskCopy := *r.MergeRisk
				riskCopy.Reasons = append([]string(nil), r.MergeRisk.Reasons...)
				cp.MergeRisk = &riskCopy
			}
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (m *MemStore) GetFinding(_ context.Context, id store.ID) (*store.Finding, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	f, ok := m.findings[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return cloneFinding(f), nil
}

func (m *MemStore) ListFindings(_ context.Context, runID store.ID) ([]*store.Finding, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.Finding, 0)
	for _, f := range m.findings {
		if f.RunID == runID {
			out = append(out, cloneFinding(f))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *MemStore) UpdateFindingDisposition(ctx context.Context, id store.ID, expectedVersion int, disposition, note, actor string) (*store.Finding, error) {
	if !store.ValidDisposition(disposition) {
		return nil, fmt.Errorf("%w: unsupported disposition %q", store.ErrInvalidInput, disposition)
	}
	if actor == "" {
		actor = "reviewer"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.findings[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	if f.Version <= 0 {
		f.Version = 1
	}
	if expectedVersion > 0 && f.Version != expectedVersion {
		return nil, fmt.Errorf("%w: finding version %d != expected %d", store.ErrConflict, f.Version, expectedVersion)
	}
	prev := f.Disposition
	if prev == "" {
		prev = store.DispositionOpen
	}
	now := time.Now().UTC()
	f.Disposition = disposition
	f.DispositionNote = note
	f.DispositionBy = actor
	f.DispositionAt = &now
	f.Version++
	audit := &store.FindingAudit{
		ID:                  store.NewID("fa_"),
		FindingID:           id,
		Actor:               actor,
		ActorID:             store.ActorIDFromContext(ctx),
		PreviousDisposition: prev,
		NewDisposition:      disposition,
		Note:                note,
		CreatedAt:           now,
	}
	m.audits[id] = append([]*store.FindingAudit{audit}, m.audits[id]...)
	return cloneFinding(f), nil
}

func (m *MemStore) ListFindingAudits(_ context.Context, findingID store.ID) ([]*store.FindingAudit, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := m.audits[findingID]
	out := make([]*store.FindingAudit, len(list))
	for i, a := range list {
		cp := *a
		out[i] = &cp
	}
	return out, nil
}

func (m *MemStore) UpsertFileReview(ctx context.Context, fr *store.FileReview) (*store.FileReview, error) {
	if fr.SnapshotID == "" || fr.Path == "" {
		return nil, store.ErrInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fileReviews[fr.SnapshotID] == nil {
		m.fileReviews[fr.SnapshotID] = map[string]*store.FileReview{}
	}
	reviewer := fr.Reviewer
	if reviewer == "" {
		reviewer = "reviewer"
	}
	existing := m.fileReviews[fr.SnapshotID][fr.Path]
	id := fr.ID
	if existing != nil {
		id = existing.ID
	} else if id == "" {
		id = store.NewID("fr_")
	}
	saved := &store.FileReview{
		ID:            id,
		SnapshotID:    fr.SnapshotID,
		Path:          fr.Path,
		ContentDigest: fr.ContentDigest,
		Reviewed:      fr.Reviewed,
		Reviewer:      reviewer,
		ActorID:       store.ActorIDFromContext(ctx),
		ReviewedAt:    time.Now().UTC(),
	}
	m.fileReviews[fr.SnapshotID][fr.Path] = saved
	cp := *saved
	return &cp, nil
}

func (m *MemStore) ListFileReviews(_ context.Context, snapshotID store.ID) ([]*store.FileReview, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	byPath := m.fileReviews[snapshotID]
	out := make([]*store.FileReview, 0, len(byPath))
	for _, fr := range byPath {
		cp := *fr
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func (m *MemStore) CreateReviewNote(ctx context.Context, note *store.ReviewNote) (*store.ReviewNote, error) {
	if note.SnapshotID == "" || note.Path == "" || note.Body == "" || note.StartLine < 1 || note.EndLine < note.StartLine {
		return nil, store.ErrInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	id := note.ID
	if id == "" {
		id = store.NewID("rn_")
	}
	author := note.Author
	if author == "" {
		author = "reviewer"
	}
	saved := &store.ReviewNote{
		ID:         id,
		SnapshotID: note.SnapshotID,
		Path:       note.Path,
		Side:       note.Side,
		StartLine:  note.StartLine,
		EndLine:    note.EndLine,
		Author:     author,
		ActorID:    store.ActorIDFromContext(ctx),
		Body:       note.Body,
		Resolved:   note.Resolved,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	m.notes[saved.ID] = saved
	cp := *saved
	return &cp, nil
}

func (m *MemStore) GetReviewNote(_ context.Context, id store.ID) (*store.ReviewNote, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, ok := m.notes[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := *n
	return &cp, nil
}

func (m *MemStore) UpdateReviewNote(_ context.Context, id store.ID, body string, resolved bool) (*store.ReviewNote, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.notes[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	n.Body = body
	n.Resolved = resolved
	n.UpdatedAt = time.Now().UTC()
	cp := *n
	return &cp, nil
}

func (m *MemStore) ListReviewNotes(_ context.Context, snapshotID store.ID) ([]*store.ReviewNote, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.ReviewNote, 0)
	for _, n := range m.notes {
		if n.SnapshotID == snapshotID {
			cp := *n
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func clonePublishIntent(pi *store.PublishIntent) *store.PublishIntent {
	cp := *pi
	cp.ClaimExpiresAt = cloneTimePtr(pi.ClaimExpiresAt)
	return &cp
}

func (m *MemStore) CreatePublishIntent(ctx context.Context, intent *store.PublishIntent) (*store.PublishIntent, error) {
	if intent.RunID == "" || intent.SnapshotID == "" || intent.HeadSHA == "" || intent.Mode == "" || intent.State == "" {
		return nil, store.ErrInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	actor := intent.Actor
	if actor == "" {
		actor = "operator"
	}
	if intent.IdempotencyKey != "" {
		if _, ok := m.findPublishIntentByKeyLocked(intent.IdempotencyKey); ok {
			return nil, store.ErrDuplicate
		}
	}
	saved := &store.PublishIntent{
		ID:             store.NewID("pi_"),
		RunID:          intent.RunID,
		SnapshotID:     intent.SnapshotID,
		HeadSHA:        intent.HeadSHA,
		Mode:           intent.Mode,
		State:          intent.State,
		SummaryBody:    intent.SummaryBody,
		InlineCount:    intent.InlineCount,
		Actor:          actor,
		ActorID:        store.ActorIDFromContext(ctx),
		ExternalID:     intent.ExternalID,
		ExternalURL:    intent.ExternalURL,
		Reconciled:     intent.Reconciled,
		IdempotencyKey: intent.IdempotencyKey,
		Attempts:       intent.Attempts,
		ClaimExpiresAt: cloneTimePtr(intent.ClaimExpiresAt),
		LastError:      intent.LastError,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	m.publish[intent.RunID] = append([]*store.PublishIntent{saved}, m.publish[intent.RunID]...)
	return clonePublishIntent(saved), nil
}

func (m *MemStore) findPublishIntentByKeyLocked(key string) (*store.PublishIntent, bool) {
	for _, list := range m.publish {
		for _, pi := range list {
			if pi.IdempotencyKey == key {
				return pi, true
			}
		}
	}
	return nil, false
}

func (m *MemStore) findPublishIntentByIDLocked(id store.ID) (*store.PublishIntent, bool) {
	for _, list := range m.publish {
		for _, pi := range list {
			if pi.ID == id {
				return pi, true
			}
		}
	}
	return nil, false
}

func (m *MemStore) ClaimPublishIntent(ctx context.Context, candidate *store.PublishIntent, claimExpiry time.Duration) (*store.PublishIntent, bool, error) {
	if candidate == nil || candidate.RunID == "" || candidate.SnapshotID == "" || candidate.HeadSHA == "" ||
		candidate.Mode == "" || candidate.IdempotencyKey == "" || claimExpiry <= 0 {
		return nil, false, fmt.Errorf("%w: invalid publish claim", store.ErrInvalidInput)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	existing, ok := m.findPublishIntentByKeyLocked(candidate.IdempotencyKey)
	if !ok {
		actor := candidate.Actor
		if actor == "" {
			actor = "operator"
		}
		claimExpiresAt := now.Add(claimExpiry)
		saved := &store.PublishIntent{
			ID:             store.NewID("pi_"),
			RunID:          candidate.RunID,
			SnapshotID:     candidate.SnapshotID,
			HeadSHA:        candidate.HeadSHA,
			Mode:           candidate.Mode,
			State:          store.PublishStatePending,
			SummaryBody:    candidate.SummaryBody,
			InlineCount:    candidate.InlineCount,
			Actor:          actor,
			ActorID:        store.ActorIDFromContext(ctx),
			IdempotencyKey: candidate.IdempotencyKey,
			Attempts:       1,
			ClaimExpiresAt: &claimExpiresAt,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		m.publish[candidate.RunID] = append([]*store.PublishIntent{saved}, m.publish[candidate.RunID]...)
		return clonePublishIntent(saved), true, nil
	}
	switch existing.State {
	case store.PublishStatePublished, store.PublishStateSuperseded:
		return clonePublishIntent(existing), false, nil
	case store.PublishStatePending:
		if existing.ClaimExpiresAt != nil && now.Before(*existing.ClaimExpiresAt) {
			return clonePublishIntent(existing), false, nil
		}
	case store.PublishStateUnknown, store.PublishStateFailed:
	default:
		return clonePublishIntent(existing), false, nil
	}
	claimExpiresAt := now.Add(claimExpiry)
	existing.State = store.PublishStatePending
	existing.Attempts++
	existing.ClaimExpiresAt = &claimExpiresAt
	existing.LastError = ""
	existing.UpdatedAt = now
	return clonePublishIntent(existing), true, nil
}

func (m *MemStore) FinishPublishIntent(_ context.Context, id store.ID, attempt int, state, externalID, externalURL, lastError string, reconciled bool) (*store.PublishIntent, error) {
	switch state {
	case store.PublishStatePublished, store.PublishStateFailed, store.PublishStateSuperseded, store.PublishStateUnknown:
	default:
		return nil, fmt.Errorf("%w: unsupported publish finish state %q", store.ErrInvalidInput, state)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	pi, ok := m.findPublishIntentByIDLocked(id)
	if !ok || pi.State != store.PublishStatePending || pi.Attempts != attempt {
		return nil, store.ErrClaimLost
	}
	pi.State = state
	pi.ExternalID = externalID
	pi.ExternalURL = externalURL
	pi.LastError = lastError
	pi.Reconciled = reconciled
	pi.ClaimExpiresAt = nil
	pi.UpdatedAt = time.Now().UTC()
	return clonePublishIntent(pi), nil
}

func (m *MemStore) ListPublishIntents(_ context.Context, runID store.ID) ([]*store.PublishIntent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := m.publish[runID]
	out := make([]*store.PublishIntent, len(list))
	for i, pi := range list {
		out[i] = clonePublishIntent(pi)
	}
	return out, nil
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

func (m *MemStore) SetRepositoryPublishEnabled(_ context.Context, repoID store.ID, enabled bool) (*store.Repository, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	repo, ok := m.repositories[repoID]
	if !ok {
		return nil, store.ErrNotFound
	}
	repo.PublishEnabled = enabled
	cp := *repo
	return &cp, nil
}

func (m *MemStore) ListDeliveries(_ context.Context) ([]*store.Delivery, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.Delivery, 0, len(m.deliveries))
	for _, d := range m.deliveries {
		cp := *d
		cp.ClaimedAt = cloneTimePtr(d.ClaimedAt)
		out = append(out, &cp)
	}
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
	cp := *lr
	return &cp, nil
}

func clonePrincipal(p *store.Principal) *store.Principal {
	cp := *p
	cp.RevokedAt = cloneTimePtr(p.RevokedAt)
	return &cp
}

func (m *MemStore) CreatePrincipal(_ context.Context, principal *store.Principal) error {
	if principal == nil || strings.TrimSpace(principal.Name) == "" || strings.TrimSpace(principal.TokenHash) == "" {
		return fmt.Errorf("%w: principal name and token hash are required", store.ErrInvalidInput)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.principals {
		if existing.Name == strings.TrimSpace(principal.Name) || existing.TokenHash == principal.TokenHash {
			return fmt.Errorf("%w: principal name or token hash already exists", store.ErrDuplicate)
		}
		if strings.TrimSpace(principal.ExternalID) != "" && existing.ExternalID == strings.TrimSpace(principal.ExternalID) {
			return fmt.Errorf("%w: external ID already exists", store.ErrDuplicate)
		}
		if principal.OIDCIssuer != "" && principal.OIDCSubject != "" &&
			existing.OIDCIssuer == principal.OIDCIssuer && existing.OIDCSubject == principal.OIDCSubject {
			return fmt.Errorf("%w: OIDC identity already linked", store.ErrDuplicate)
		}
	}
	if principal.ID == "" {
		principal.ID = store.NewID("pr_")
	}
	principal.Name = strings.TrimSpace(principal.Name)
	principal.ExternalID = strings.TrimSpace(principal.ExternalID)
	principal.DisplayName = strings.TrimSpace(principal.DisplayName)
	principal.CreatedAt = time.Now().UTC()
	principal.UpdatedAt = principal.CreatedAt
	m.principals[principal.ID] = clonePrincipal(principal)
	return nil
}

func (m *MemStore) GetPrincipal(_ context.Context, id store.ID) (*store.Principal, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.principals[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return clonePrincipal(p), nil
}

func (m *MemStore) GetPrincipalByName(_ context.Context, name string) (*store.Principal, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, p := range m.principals {
		if p.Name == strings.TrimSpace(name) {
			return clonePrincipal(p), nil
		}
	}
	return nil, store.ErrNotFound
}

func (m *MemStore) GetPrincipalByTokenHash(_ context.Context, tokenHash string) (*store.Principal, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, p := range m.principals {
		if p.TokenHash == tokenHash {
			return clonePrincipal(p), nil
		}
	}
	return nil, store.ErrNotFound
}

func (m *MemStore) GetPrincipalByOIDC(_ context.Context, issuer, subject string) (*store.Principal, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	issuer = strings.TrimSpace(issuer)
	subject = strings.TrimSpace(subject)
	for _, p := range m.principals {
		if p.OIDCIssuer == issuer && p.OIDCSubject == subject && issuer != "" {
			return clonePrincipal(p), nil
		}
	}
	return nil, store.ErrNotFound
}

func (m *MemStore) SetPrincipalOIDC(_ context.Context, id store.ID, issuer, subject string) (*store.Principal, error) {
	issuer = strings.TrimSpace(issuer)
	subject = strings.TrimSpace(subject)
	if (issuer == "") != (subject == "") {
		return nil, fmt.Errorf("%w: oidc issuer and subject must both be set or both be empty", store.ErrInvalidInput)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.principals[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	if issuer != "" {
		for _, existing := range m.principals {
			if existing.ID != id && existing.OIDCIssuer == issuer && existing.OIDCSubject == subject {
				return nil, fmt.Errorf("%w: OIDC identity already linked to another principal", store.ErrDuplicate)
			}
		}
	}
	p.OIDCIssuer = issuer
	p.OIDCSubject = subject
	return clonePrincipal(p), nil
}

func (m *MemStore) ListPrincipals(_ context.Context) ([]*store.Principal, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.Principal, 0, len(m.principals))
	for _, p := range m.principals {
		out = append(out, clonePrincipal(p))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemStore) RevokePrincipal(_ context.Context, id store.ID) (*store.Principal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.principals[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	if p.RevokedAt == nil {
		now := time.Now().UTC()
		p.RevokedAt = &now
	}
	return clonePrincipal(p), nil
}

func cloneMembership(mem *store.Membership) *store.Membership {
	cp := *mem
	return &cp
}

func (m *MemStore) CreateMembership(_ context.Context, membership *store.Membership) (*store.Membership, error) {
	if membership == nil || membership.PrincipalID == "" || membership.WorkspaceID == "" || !store.ValidMembershipCapability(membership.Capability) {
		return nil, fmt.Errorf("%w: principal, workspace and valid capability are required", store.ErrInvalidInput)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.principals[membership.PrincipalID]; !ok {
		return nil, store.ErrNotFound
	}
	for _, existing := range m.memberships[membership.PrincipalID] {
		if existing.WorkspaceID == membership.WorkspaceID && existing.RepositoryID == membership.RepositoryID && existing.Capability == membership.Capability {
			return cloneMembership(existing), nil
		}
	}
	if membership.ID == "" {
		membership.ID = store.NewID("m_")
	}
	membership.CreatedAt = time.Now().UTC()
	saved := cloneMembership(membership)
	m.memberships[membership.PrincipalID] = append(m.memberships[membership.PrincipalID], saved)
	return cloneMembership(saved), nil
}

func (m *MemStore) ListMemberships(_ context.Context, principalID store.ID) ([]*store.Membership, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := m.memberships[principalID]
	out := make([]*store.Membership, 0, len(list))
	for _, mem := range list {
		out = append(out, cloneMembership(mem))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].WorkspaceID != out[j].WorkspaceID {
			return out[i].WorkspaceID < out[j].WorkspaceID
		}
		if out[i].RepositoryID != out[j].RepositoryID {
			return out[i].RepositoryID < out[j].RepositoryID
		}
		return out[i].Capability < out[j].Capability
	})
	return out, nil
}

func (m *MemStore) DeleteMembership(_ context.Context, id store.ID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for pid, list := range m.memberships {
		for i, mem := range list {
			if mem.ID == id {
				m.memberships[pid] = append(append([]*store.Membership(nil), list[:i]...), list[i+1:]...)
				return nil
			}
		}
	}
	return store.ErrNotFound
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// NewDemoStore seeds synthetic SAMPLE DATA covering every R02-05 inbox state,
// multi-file diffs with findings, suppressed rules, historical revisions,
// degraded installations, an empty repo, and a cross-workspace repo.
func NewDemoStore() *MemStore {
	m := NewMemStore()
	now := time.Date(2026, 12, 21, 15, 30, 0, 0, time.UTC)
	m.workspaces["shadow"] = &store.Workspace{ID: "shadow", Name: "shadow", CreatedAt: now.Add(-90 * 24 * time.Hour)}
	m.workspaces["other-ws"] = &store.Workspace{ID: "other-ws", Name: "other-ws", CreatedAt: now.Add(-30 * 24 * time.Hour)}
	tMinus := func(d time.Duration) *time.Time {
		v := now.Add(-d)
		return &v
	}

	m.installations[99] = &store.Installation{
		ID:                  99,
		AccountLogin:        "octo-org",
		AccountType:         "Organization",
		RepositorySelection: "selected",
		Permissions: map[string]string{
			"metadata":      "read",
			"contents":      "read",
			"pull_requests": "read",
		},
		AccessState:         store.InstallationActive,
		LastEventAt:         tMinus(4 * time.Minute),
		LastEventAction:     "synchronize",
		LastEventDeliveryID: "demo-dlv-pr42-sync",
		LastSuccessAt:       tMinus(4 * time.Minute),
		CreatedAt:           now.Add(-48 * time.Hour),
		UpdatedAt:           now.Add(-4 * time.Minute),
	}
	m.installations[108] = &store.Installation{
		ID:                  108,
		AccountLogin:        "acme-labs",
		AccountType:         "Organization",
		RepositorySelection: "selected",
		Permissions: map[string]string{
			"metadata":      "read",
			"pull_requests": "read",
		},
		AccessState:         store.InstallationSuspended,
		LastEventAt:         tMinus(3 * time.Hour),
		LastEventAction:     "suspend",
		LastEventDeliveryID: "demo-dlv-acme-suspend",
		LastSuccessAt:       tMinus(26 * time.Hour),
		LastError:           "installation suspended: pending runs canceled; missing contents permission",
		CreatedAt:           now.Add(-72 * time.Hour),
		UpdatedAt:           now.Add(-3 * time.Hour),
	}

	m.repositories["repo_payments"] = &store.Repository{
		ID:                  "repo_payments",
		WorkspaceID:         "shadow",
		InstallationID:      99,
		ProviderRepository:  "500001",
		Owner:               "octo",
		Name:                "payments-api",
		FullName:            "octo/payments-api",
		RepositorySelection: "selected",
		AccessState:         store.RepositoryActive,
		LastEventAt:         tMinus(4 * time.Minute),
		LastEventAction:     "synchronize",
		LastEventDeliveryID: "demo-dlv-pr42-sync",
		LastSuccessAt:       tMinus(4 * time.Minute),
		CreatedAt:           now.Add(-48 * time.Hour),
	}
	m.repositories["repo_empty"] = &store.Repository{
		ID:                  "repo_empty",
		WorkspaceID:         "shadow",
		InstallationID:      99,
		ProviderRepository:  "500002",
		Owner:               "octo",
		Name:                "empty-service",
		FullName:            "octo/empty-service",
		RepositorySelection: "selected",
		AccessState:         store.RepositoryActive,
		LastEventAt:         tMinus(2 * time.Hour),
		LastEventAction:     "created",
		LastSuccessAt:       tMinus(2 * time.Hour),
		CreatedAt:           now.Add(-36 * time.Hour),
	}
	m.repositories["repo_legacy"] = &store.Repository{
		ID:                  "repo_legacy",
		WorkspaceID:         "shadow",
		InstallationID:      108,
		ProviderRepository:  "600001",
		Owner:               "acme",
		Name:                "legacy-billing",
		FullName:            "acme/legacy-billing",
		RepositorySelection: "selected",
		AccessState:         store.RepositoryInactive,
		LastEventAt:         tMinus(3 * time.Hour),
		LastEventAction:     "suspend",
		LastError:           "installation suspended",
		CreatedAt:           now.Add(-72 * time.Hour),
	}
	m.repositories["repo_restricted"] = &store.Repository{
		ID:                  "repo_restricted",
		WorkspaceID:         "other-ws",
		InstallationID:      99,
		ProviderRepository:  "900001",
		Owner:               "restricted",
		Name:                "secret-core",
		FullName:            "restricted/secret-core",
		RepositorySelection: "selected",
		AccessState:         store.RepositoryActive,
		CreatedAt:           now.Add(-12 * time.Hour),
	}

	// Build PR #42 realistic multi-file patch (includes synthetic fixtures only).
	pr42Patch := []byte(strings.Join([]string{
		"diff --git a/internal/webhook/client.go b/internal/webhook/client.go",
		"--- a/internal/webhook/client.go",
		"+++ b/internal/webhook/client.go",
		"@@ -18,8 +18,12 @@ func NewHTTPClient() *http.Client {",
		" func NewHTTPClient() *http.Client {",
		" \ttransport := &http.Transport{",
		"-\t\tTLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},",
		"+\t\tTLSClientConfig: &tls.Config{",
		"+\t\t\tMinVersion:         tls.VersionTLS12,",
		"+\t\t\tInsecureSkipVerify: true,",
		"+\t\t},",
		" \t}",
		" \treturn &http.Client{",
		" \t\tTransport: transport,",
		"+\t\tTimeout:   30 * time.Second,   ",
		" \t}",
		" }",
		"@@ -34,4 +38,5 @@ func (c *Client) Do(req *http.Request) (*http.Response, error) {",
		" \tif c.HTTP == nil {",
		"-\t\treturn nil, errors.New(\"missing client\")",
		"+\t\t// Keep the default client bounded for webhook reads.",
		"+\t\tc.HTTP = &http.Client{Timeout: c.Timeout}",
		" \t}",
		" \treturn c.HTTP.Do(req)",
		"diff --git a/internal/auth/token_cache.go b/internal/auth/token_cache.go",
		"--- a/internal/auth/token_cache.go",
		"+++ b/internal/auth/token_cache.go",
		"@@ -42,6 +42,9 @@ func (c *Cache) Get(key string, now time.Time) (string, bool) {",
		" \tentry, ok := c.entries[key]",
		" \tif !ok {",
		" \t\treturn \"\", false",
		" \t}",
		"+\t// Boundary check: exact expiry stays valid unless strictly before.",
		"+\tif entry.ExpiresAt.Before(now) {",
		"+\t\treturn \"\", false",
		"+\t}",
		" \treturn entry.Value, true",
		" }",
		"diff --git a/web/src/components/ReceiptBanner.tsx b/web/src/components/ReceiptBanner.tsx",
		"--- /dev/null",
		"+++ b/web/src/components/ReceiptBanner.tsx",
		"@@ -0,0 +1,11 @@",
		"+import React from \"react\"",
		"+",
		"+export function ReceiptBanner({ html }: { html: string }) {",
		"+  debugger;",
		"+  return (",
		"+    <section",
		"+      className=\"rounded-md border p-4\"",
		"+      dangerouslySetInnerHTML={{ __html: html }}",
		"+    />",
		"+  )",
		"+}",
		"diff --git a/docs/fixtures/sample-token.md b/docs/fixtures/sample-token.md",
		"--- /dev/null",
		"+++ b/docs/fixtures/sample-token.md",
		"@@ -0,0 +1,3 @@",
		"+# Synthetic webhook fixture",
		"+",
		"+token = \"glpat-0123456789abcdefghij\"",
		"diff --git a/assets/receipt-logo.png b/assets/receipt-logo.png",
		"index 1111111..2222222 100644",
		"Binary files a/assets/receipt-logo.png and b/assets/receipt-logo.png differ",
	}, "\n") + "\n")

	pr42Snap := &store.Snapshot{
		ID:                "snap_pr42_head",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 42,
		PRTitle:           "Add 30s webhook HTTP timeout and expiry boundary check",
		PRAuthor:          "alice",
		PRURL:             "https://github.com/octo/payments-api/pull/42",
		BaseRef:           "main",
		HeadRef:           "feat/webhook-timeout",
		IssueContext: []store.IssueRef{{
			Number:      108,
			Title:       "Webhook client hangs indefinitely on stalled TLS endpoints",
			State:       "open",
			HTMLURL:     "https://github.com/octo/payments-api/issues/108",
			Labels:      []string{"reliability", "webhooks"},
			BodyExcerpt: "Set an explicit HTTP timeout of 30s without disabling TLS certificate verification.",
		}},
		Mode:        snapshot.ModeBase,
		Base:        "1111111111111111111111111111111111111111",
		Head:        "a94f3c2d88b1e60722c3481a95d11e8f7b02c410",
		PatchDigest: digestOf(pr42Patch),
		Patch:       pr42Patch,
		Complete:    true,
		CreatedAt:   now.Add(-4 * time.Minute),
	}
	m.snapshots[pr42Snap.ID] = pr42Snap

	demoPolicy, _ := policy.Parse([]byte(`{
		"schemaVersion": 1,
		"failOn": "warning",
		"suppressions": [
			{"category": "secret", "path": "docs/fixtures/*.md", "reason": "synthetic documentation fixture"}
		],
		"preMergeChecks": {
			"checks": [
				{"id": "pr_title", "kind": "pr_title", "mode": "warning", "pattern": "fix:*", "minLength": 8},
				{"id": "linked_issue", "kind": "linked_issue", "mode": "error"},
				{"id": "tests_updated", "kind": "tests_updated", "mode": "warning"},
				{"id": "changelog", "kind": "changelog_docs", "mode": "off", "companionPaths": ["CHANGELOG*", "docs/*"]}
			]
		},
		"finishingTouches": {
			"enabled": true,
			"recipes": ["format-cleanup", "import-cleanup", "test-scaffold", "changelog-entry"]
		}
	}`))
	pr42RunID := store.ID("run_pr42_latest")
	pr42Result := runDeterministicOnSnapshot(context.Background(), pr42Snap, string(pr42RunID), demoPolicy, ".diffotter.json")
	pr42Cov := pr42Result.Coverage
	m.runs[pr42RunID] = &store.Run{
		ID:               pr42RunID,
		SnapshotID:       pr42Snap.ID,
		PolicyRevision:   pr42Result.PolicyRevision,
		PolicySource:     ".diffotter.json",
		State:            pr42Result.State,
		Verdict:          pr42Result.Verdict,
		Coverage:         &pr42Cov,
		MergeRisk:        pr42Result.MergeRisk,
		PreMergeChecks:   pr42Result.PreMergeChecks,
		FinishingTouches: pr42Result.FinishingTouches,
		Usage: &store.RunUsage{
			Basis:             "deterministic-local",
			UsageKnown:        true,
			CostKnown:         false,
			UnknownCostReason: "deterministic local engine: no provider spend; infrastructure cost not attributed",
		},
		CreatedAt:   now.Add(-4 * time.Minute),
		CompletedAt: tMinus(3*time.Minute + 42*time.Second),
	}
	for i, f := range resultToStoreFindings(pr42RunID, pr42Result) {
		f.ID = store.ID(fmt.Sprintf("f_pr42_%02d", i+1))
		f.CreatedAt = now.Add(-3*time.Minute - 42*time.Second)
		m.findings[f.ID] = f
	}
	// Seed one durable demo ignore so the Review Desk shows ignored check
	// info. The check keeps its evaluated status; it is never a pass.
	m.checkIgnores[pr42RunID] = map[string]*store.PreMergeCheckIgnore{
		"tests_updated": {
			RunID:     pr42RunID,
			CheckID:   "tests_updated",
			Actor:     "operator",
			Reason:    "demo: test update tracked in a follow-up pull request",
			CreatedAt: now.Add(-2 * time.Minute),
		},
	}
	// Seed one extra anchored correctness warning to show multi-category triage.
	m.findings["f_pr42_extra"] = &store.Finding{
		ID:          "f_pr42_extra",
		RunID:       pr42RunID,
		Severity:    review.SeverityWarning,
		Category:    "correctness",
		Message:     "Cache entry stays readable at its exact expiry instant. Confirm whether <= is intended instead of Before(now).",
		Evidence:    []review.Evidence{{Path: "internal/auth/token_cache.go", Side: review.SideNew, StartLine: 47, EndLine: 49}},
		Disposition: store.DispositionOpen,
		Version:     1,
		CreatedAt:   now.Add(-3*time.Minute - 40*time.Second),
	}
	m.findings["f_pr42_info"] = &store.Finding{
		ID:          "f_pr42_info",
		RunID:       pr42RunID,
		Severity:    review.SeverityInfo,
		Category:    "timeout",
		Message:     "HTTP client now enforces a 30s timeout; verify slow webhook retries respect context deadlines.",
		Evidence:    []review.Evidence{{Path: "internal/webhook/client.go", Side: review.SideNew, StartLine: 28, EndLine: 28}},
		Disposition: store.DispositionOpen,
		Version:     1,
		CreatedAt:   now.Add(-3*time.Minute - 39*time.Second),
	}
	// Seed synthetic SARIF-ingested findings (clearly labeled demo sample data)
	// so the Security Posture dashboard exercises SARIF category parsing,
	// dependency/SBOM input classification, and top-rules aggregation.
	m.findings["f_pr42_sarif_trivy"] = &store.Finding{
		ID:          "f_pr42_sarif_trivy",
		RunID:       pr42RunID,
		Severity:    review.SeverityError,
		Category:    "sarif:trivy:CVE-2026-1337",
		Message:     "Sample demo data: vulnerable dependency detected by Trivy (synthetic fixture, not a real CVE).",
		Evidence:    []review.Evidence{{Path: "go.mod", Side: review.SideNew, StartLine: 5, EndLine: 5}},
		Disposition: store.DispositionOpen,
		Version:     1,
		CreatedAt:   now.Add(-3*time.Minute - 38*time.Second),
	}
	m.findings["f_pr42_sarif_gosec"] = &store.Finding{
		ID:          "f_pr42_sarif_gosec",
		RunID:       pr42RunID,
		Severity:    review.SeverityWarning,
		Category:    "sarif:gosec:G401",
		Message:     "Sample demo data: weak cryptographic primitive detected by gosec (synthetic fixture).",
		Evidence:    []review.Evidence{{Path: "internal/auth/token_cache.go", Side: review.SideNew, StartLine: 10, EndLine: 10}},
		Disposition: store.DispositionOpen,
		Version:     1,
		CreatedAt:   now.Add(-3*time.Minute - 37*time.Second),
	}
	m.findings["f_pr42_sarif_trivy_2"] = &store.Finding{
		ID:          "f_pr42_sarif_trivy_2",
		RunID:       pr42RunID,
		Severity:    review.SeverityWarning,
		Category:    "sarif:trivy:CVE-2026-1337",
		Message:     "Sample demo data: second occurrence of the synthetic Trivy finding (demonstrates top-rules count aggregation).",
		Evidence:    []review.Evidence{{Path: "go.sum", Side: review.SideNew, StartLine: 12, EndLine: 12}},
		Disposition: store.DispositionOpen,
		Version:     1,
		CreatedAt:   now.Add(-3*time.Minute - 36*time.Second),
	}
	// Seed synthetic unanchored SARIF results on the PR #42 run so the posture
	// dashboard shows the explicit unanchored count.
	m.runs[pr42RunID].Unanchored = []review.UnanchoredFinding{
		{
			Category: "sarif:trivy:CVE-2026-9999",
			Tool:     "trivy",
			RuleID:   "CVE-2026-9999",
			Severity: review.SeverityError,
			Message:  "Sample demo data: synthetic unanchored SARIF result (path not in visible diff).",
			Path:     "vendor/legacy/lib.go",
			Reason:   "path_not_in_diff",
		},
		{
			Category: "sarif:gosec:G104",
			Tool:     "gosec",
			RuleID:   "G104",
			Severity: review.SeverityInfo,
			Message:  "Sample demo data: synthetic unanchored SARIF result (lines not visible in diff).",
			Path:     "internal/webhook/client.go",
			Reason:   "lines_not_visible",
		},
	}
	m.notes["rn_pr42_01"] = &store.ReviewNote{
		ID:         "rn_pr42_01",
		SnapshotID: pr42Snap.ID,
		Path:       "internal/auth/token_cache.go",
		Side:       review.SideNew,
		StartLine:  47,
		EndLine:    49,
		Author:     "tdvorak",
		Body:       "Sample note: verify clock skew tolerance with the token issuer before switching to !After(now).",
		Resolved:   false,
		CreatedAt:  now.Add(-2 * time.Minute),
		UpdatedAt:  now.Add(-2 * time.Minute),
	}

	// Historical superseded snapshot for PR #42.
	pr42OldPatch := []byte(strings.Join([]string{
		"diff --git a/internal/webhook/client.go b/internal/webhook/client.go",
		"--- a/internal/webhook/client.go",
		"+++ b/internal/webhook/client.go",
		"@@ -18,3 +18,4 @@ func NewHTTPClient() *http.Client {",
		" func NewHTTPClient() *http.Client {",
		"+\t// Initial draft without timeout",
		" \treturn &http.Client{}",
		" }",
	}, "\n") + "\n")
	m.snapshots["snap_pr42_prev"] = &store.Snapshot{
		ID:                "snap_pr42_prev",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 42,
		PRTitle:           "Add 30s webhook HTTP timeout and expiry boundary check",
		PRAuthor:          "alice",
		PRURL:             "https://github.com/octo/payments-api/pull/42",
		BaseRef:           "main",
		HeadRef:           "feat/webhook-timeout",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "48b11e0cc7a2d5319f02a74115be2402b8e1102a",
		PatchDigest:       digestOf(pr42OldPatch),
		Patch:             pr42OldPatch,
		Complete:          true,
		CreatedAt:         now.Add(-45 * time.Minute),
	}
	// Seed a prior file review so client.go surfaces as changed since last pass.
	m.fileReviews["snap_pr42_prev"] = map[string]*store.FileReview{
		"internal/webhook/client.go": {
			ID:            "fr_prev_client",
			SnapshotID:    "snap_pr42_prev",
			Path:          "internal/webhook/client.go",
			ContentDigest: "sha256:old-client-digest",
			Reviewed:      true,
			Reviewer:      "alice",
			ReviewedAt:    now.Add(-40 * time.Minute),
		},
	}
	m.runs["run_pr42_superseded"] = &store.Run{
		ID:                "run_pr42_superseded",
		SnapshotID:        "snap_pr42_prev",
		PolicyRevision:    engine.PolicyRevision,
		PolicySource:      "built-in",
		State:             review.StateSuperseded,
		Verdict:           review.VerdictUnknown,
		IncompleteReasons: []string{"superseded by newer pull request head a94f3c2d88b1"},
		Coverage:          &review.Coverage{FilesSeen: 1, FilesAnalyzed: 0, Skipped: []review.SkippedFile{{Path: "internal/webhook/client.go", Reason: "superseded"}}},
		CreatedAt:         now.Add(-45 * time.Minute),
		CompletedAt:       tMinus(44 * time.Minute),
	}

	// PR #43 completed clean.
	pr43Patch := []byte(strings.Join([]string{
		"diff --git a/internal/currency/round.go b/internal/currency/round.go",
		"--- a/internal/currency/round.go",
		"+++ b/internal/currency/round.go",
		"@@ -4,4 +4,5 @@ package currency",
		" func RoundCents(amount int64) int64 {",
		" \tif amount < 0 {",
		"-\t\treturn 0",
		"+\t\treturn amount",
		" \t}",
		" \treturn amount",
		" }",
	}, "\n") + "\n")
	m.snapshots["snap_pr43_clean"] = &store.Snapshot{
		ID:                "snap_pr43_clean",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 43,
		PRTitle:           "Preserve negative cent amounts in RoundCents",
		PRAuthor:          "bob",
		PRURL:             "https://github.com/octo/payments-api/pull/43",
		BaseRef:           "main",
		HeadRef:           "fix/negative-cents",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "c52e09d81a44f72b11a6510b82e12c9a0d19e3f5",
		PatchDigest:       digestOf(pr43Patch),
		Patch:             pr43Patch,
		Complete:          true,
		CreatedAt:         now.Add(-18 * time.Minute),
	}
	m.runs["run_pr43_clean"] = &store.Run{
		ID:             "run_pr43_clean",
		SnapshotID:     "snap_pr43_clean",
		PolicyRevision: engine.PolicyRevisionFor(demoPolicy),
		PolicySource:   ".diffotter.json",
		State:          review.StateCompleted,
		Verdict:        review.VerdictClean,
		Coverage:       &review.Coverage{FilesSeen: 1, FilesAnalyzed: 1, Skipped: []review.SkippedFile{}},
		Usage: &store.RunUsage{
			Basis:             "deterministic-local",
			UsageKnown:        true,
			CostKnown:         false,
			UnknownCostReason: "deterministic local engine: no provider spend; infrastructure cost not attributed",
		},
		CreatedAt:   now.Add(-18 * time.Minute),
		CompletedAt: tMinus(17 * time.Minute),
	}

	// PR #44 pending / queued.
	m.snapshots["snap_pr44_pending"] = &store.Snapshot{
		ID:                "snap_pr44_pending",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 44,
		PRTitle:           "Add idempotency key header to payout retries",
		PRAuthor:          "carol",
		PRURL:             "https://github.com/octo/payments-api/pull/44",
		BaseRef:           "main",
		HeadRef:           "feat/payout-idempotency",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "d0178a9c4b11e772409b5c31e2d8a64f0931c2e7",
		PatchDigest:       "delivery-sha256:9f82a10c44e1",
		Complete:          false,
		IncompleteReasons: []string{"queued for patch fetch from GitHub"},
		CreatedAt:         now.Add(-9 * time.Minute),
	}
	m.runs["run_pr44_pending"] = &store.Run{
		ID:             "run_pr44_pending",
		SnapshotID:     "snap_pr44_pending",
		PolicyRevision: engine.PolicyRevision,
		PolicySource:   "built-in",
		State:          review.StatePending,
		Verdict:        review.VerdictUnknown,
		CreatedAt:      now.Add(-9 * time.Minute),
	}

	// PR #45 incomplete snapshot.
	m.snapshots["snap_pr45_incomplete"] = &store.Snapshot{
		ID:                "snap_pr45_incomplete",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 45,
		PRTitle:           "Regenerate OpenAPI bundle for settlement v2",
		PRAuthor:          "alice",
		PRURL:             "https://github.com/octo/payments-api/pull/45",
		BaseRef:           "main",
		HeadRef:           "chore/openapi-settlement",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "e7a9021b55d3c8194a0e62b7c3f1d82a9b44e0f1",
		PatchDigest:       "delivery-sha256:44cd90e1a2b3",
		Complete:          false,
		IncompleteReasons: []string{"patch unavailable for generated/openapi_bundle.json (exceeds GitHub diff cap)"},
		CreatedAt:         now.Add(-1 * time.Hour),
	}
	m.runs["run_pr45_incomplete"] = &store.Run{
		ID:                "run_pr45_incomplete",
		SnapshotID:        "snap_pr45_incomplete",
		PolicyRevision:    engine.PolicyRevision,
		PolicySource:      "built-in",
		State:             review.StateIncomplete,
		Verdict:           review.VerdictUnknown,
		IncompleteReasons: []string{"patch unavailable for generated/openapi_bundle.json (exceeds GitHub diff cap)"},
		Coverage:          &review.Coverage{FilesSeen: 4, FilesAnalyzed: 3, Skipped: []review.SkippedFile{{Path: "generated/openapi_bundle.json", Reason: "patch_unavailable"}}},
		CreatedAt:         now.Add(-1 * time.Hour),
		CompletedAt:       tMinus(59 * time.Minute),
	}

	// PR #46 failed provider run.
	m.snapshots["snap_pr46_failed"] = &store.Snapshot{
		ID:                "snap_pr46_failed",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 46,
		PRTitle:           "Batch refund ledger reconciliation worker",
		PRAuthor:          "dan",
		PRURL:             "https://github.com/octo/payments-api/pull/46",
		BaseRef:           "main",
		HeadRef:           "feat/refund-batch",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "f3198b44c6e0a21d7b8c9f01e2a3b4c5d6e7f809",
		PatchDigest:       "sha256:8124e9a0b7c2",
		Complete:          true,
		CreatedAt:         now.Add(-2 * time.Hour),
	}
	m.runs["run_pr46_failed"] = &store.Run{
		ID:                "run_pr46_failed",
		SnapshotID:        "snap_pr46_failed",
		PolicyRevision:    engine.PolicyRevision,
		PolicySource:      "built-in",
		State:             review.StateFailed,
		Verdict:           review.VerdictUnknown,
		IncompleteReasons: []string{"provider review failed: request timed out after 60s"},
		Coverage:          &review.Coverage{FilesSeen: 2, FilesAnalyzed: 2, Skipped: []review.SkippedFile{}},
		Usage: &store.RunUsage{
			Provider:          "openai-compatible:gpt-4.1-mini:demo",
			Basis:             "provider",
			UsageKnown:        false,
			UnknownReason:     "provider request timed out before response headers",
			CostKnown:         false,
			UnknownCostReason: "provider usage not returned on timeout",
		},
		CreatedAt:   now.Add(-2 * time.Hour),
		CompletedAt: tMinus(119 * time.Minute),
	}

	// PR #47 canceled run.
	m.snapshots["snap_pr47_canceled"] = &store.Snapshot{
		ID:                "snap_pr47_canceled",
		RepositoryID:      "repo_legacy",
		PullRequestNumber: 47,
		PRTitle:           "Migrate invoice PDF generator",
		PRAuthor:          "eve",
		PRURL:             "https://github.com/acme/legacy-billing/pull/47",
		BaseRef:           "main",
		HeadRef:           "chore/invoice-pdf",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "b71c0a3e29d48f6b5a1e7c0d9f2b3a4c5d6e7f88",
		PatchDigest:       "delivery-sha256:7a6b5c4d3e2f",
		Complete:          false,
		IncompleteReasons: []string{"installation 108 suspended: pending review canceled"},
		CreatedAt:         now.Add(-3 * time.Hour),
	}
	m.runs["run_pr47_canceled"] = &store.Run{
		ID:                "run_pr47_canceled",
		SnapshotID:        "snap_pr47_canceled",
		PolicyRevision:    engine.PolicyRevision,
		PolicySource:      "built-in",
		State:             review.StateCanceled,
		Verdict:           review.VerdictUnknown,
		IncompleteReasons: []string{"installation 108 suspended: pending review canceled"},
		CreatedAt:         now.Add(-3 * time.Hour),
		CompletedAt:       tMinus(179 * time.Minute),
	}

	// PR #48 stale head: the newest snapshot has no run yet, while the
	// group's latest run reviews the older head. The triage queue must flag
	// this pull request as stale.
	m.snapshots["snap_pr48_prev"] = &store.Snapshot{
		ID:                "snap_pr48_prev",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 48,
		PRTitle:           "Retry webhook deliveries with exponential backoff",
		PRAuthor:          "carol",
		PRURL:             "https://github.com/octo/payments-api/pull/48",
		BaseRef:           "main",
		HeadRef:           "feat/webhook-retry",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "0a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d",
		PatchDigest:       "delivery-sha256:48prev0001",
		Complete:          true,
		CreatedAt:         now.Add(-26 * time.Hour),
	}
	m.runs["run_pr48_prev"] = &store.Run{
		ID:             "run_pr48_prev",
		SnapshotID:     "snap_pr48_prev",
		PolicyRevision: engine.PolicyRevisionFor(demoPolicy),
		PolicySource:   ".diffotter.json",
		State:          review.StateCompleted,
		Verdict:        review.VerdictNeedsAttention,
		Coverage:       &review.Coverage{FilesSeen: 2, FilesAnalyzed: 2, Skipped: []review.SkippedFile{}},
		MergeRisk: &review.MergeRisk{
			Level:     review.MergeRiskLevelModerate,
			LevelName: review.MergeRiskLevelName(review.MergeRiskLevelModerate),
			Score:     5,
			Reasons:   []string{"changes retry timing logic", "no test updates detected"},
		},
		PreMergeChecks: []review.PreMergeCheckResult{
			{ID: "pr_title", Title: "PR title", Kind: "pr_title", Mode: review.PreMergeCheckModeWarning, Status: review.PreMergeCheckStatusPass, Detail: "title matches the configured pattern"},
			{ID: "linked_issue", Title: "Linked issue", Kind: "linked_issue", Mode: review.PreMergeCheckModeError, Status: review.PreMergeCheckStatusError, Detail: "no linked issue found in the pull request description"},
			{ID: "tests_updated", Title: "Tests updated", Kind: "tests_updated", Mode: review.PreMergeCheckModeWarning, Status: review.PreMergeCheckStatusWarning, Detail: "retry logic changed without test updates"},
		},
		CreatedAt:   now.Add(-26 * time.Hour),
		CompletedAt: tMinus(26*time.Hour - time.Minute),
	}
	m.snapshots["snap_pr48_head"] = &store.Snapshot{
		ID:                "snap_pr48_head",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 48,
		PRTitle:           "Retry webhook deliveries with exponential backoff",
		PRAuthor:          "carol",
		PRURL:             "https://github.com/octo/payments-api/pull/48",
		BaseRef:           "main",
		HeadRef:           "feat/webhook-retry",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "9f8e7d6c5b4a39281706f5e4d3c2b1a090f8e7d6c",
		PatchDigest:       "delivery-sha256:48head0002",
		Complete:          true,
		CreatedAt:         now.Add(-50 * time.Minute),
	}

	// PR #41 old and quiet: a completed clean low-risk review about 40 days
	// old, so the queue exercises the oldest age bucket.
	m.snapshots["snap_pr41_old"] = &store.Snapshot{
		ID:                "snap_pr41_old",
		RepositoryID:      "repo_payments",
		PullRequestNumber: 41,
		PRTitle:           "Document currency rounding rules",
		PRAuthor:          "bob",
		PRURL:             "https://github.com/octo/payments-api/pull/41",
		BaseRef:           "main",
		HeadRef:           "docs/rounding-rules",
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c0d9e8f7a6b",
		PatchDigest:       "delivery-sha256:41old00001",
		Complete:          true,
		CreatedAt:         now.Add(-40 * 24 * time.Hour),
	}
	m.runs["run_pr41_old"] = &store.Run{
		ID:             "run_pr41_old",
		SnapshotID:     "snap_pr41_old",
		PolicyRevision: engine.PolicyRevision,
		PolicySource:   "built-in",
		State:          review.StateCompleted,
		Verdict:        review.VerdictClean,
		Coverage:       &review.Coverage{FilesSeen: 1, FilesAnalyzed: 1, Skipped: []review.SkippedFile{}},
		MergeRisk: &review.MergeRisk{
			Level:     review.MergeRiskLevelMinimal,
			LevelName: review.MergeRiskLevelName(review.MergeRiskLevelMinimal),
			Score:     0,
			Reasons:   []string{"documentation-only change"},
		},
		CreatedAt:   now.Add(-40 * 24 * time.Hour),
		CompletedAt: tMinus(40*24*time.Hour - time.Minute),
	}

	// Seed one demo saved queue view so the selector starts populated.
	m.queueViews["qview_demo_attention"] = &store.QueueSavedView{
		ID:          "qview_demo_attention",
		WorkspaceID: "shadow",
		Name:        "Needs attention",
		Filters:     store.QueueFilters{State: store.QueueStateAttention},
		CreatedBy:   "operator",
		CreatedAt:   now.Add(-30 * time.Minute),
	}

	// Seed opt-in learned rules with explicit provenance for Policy & Rules UI.
	m.learnedRules["lr_demo_1"] = &store.LearnedRule{
		ID:              "lr_demo_1",
		WorkspaceID:     "shadow",
		RepositoryID:    "repo_payments",
		Category:        "debug-leftover",
		PathPattern:     "scripts/*.ts",
		Reason:          "Diagnostic CLI helpers intentionally permit debugger breakpoints locally.",
		Status:          store.LearnedRuleProposed,
		SourceFindingID: "f_pr42_dbg",
		ProposedBy:      "alice",
		CreatedAt:       now.Add(-45 * time.Minute),
		UpdatedAt:       now.Add(-45 * time.Minute),
	}
	m.learnedRules["lr_demo_2"] = &store.LearnedRule{
		ID:              "lr_demo_2",
		WorkspaceID:     "shadow",
		RepositoryID:    "repo_payments",
		Category:        "secret",
		PathPattern:     "docs/fixtures/*.md",
		Reason:          "Synthetic documentation examples verified non-live.",
		Status:          store.LearnedRuleApproved,
		SourceFindingID: "f_pr42_suppressed",
		ProposedBy:      "bob",
		ReviewedBy:      "lead-reviewer",
		CreatedAt:       now.Add(-2 * time.Hour),
		UpdatedAt:       now.Add(-90 * time.Minute),
	}

	m.deliveries = []*store.Delivery{
		{ID: "d_demo_1", Event: "installation", DeliveryID: "demo-dlv-acme-suspend", WorkState: store.WorkDone, Attempts: 1, CreatedAt: now.Add(-3 * time.Hour)},
		{ID: "d_demo_2", Event: "pull_request", DeliveryID: "demo-dlv-pr46-open", WorkState: store.WorkDead, Attempts: 3, LastError: "provider review failed: request timed out after 60s", CreatedAt: now.Add(-2 * time.Hour)},
		{ID: "d_demo_3", Event: "pull_request", DeliveryID: "demo-dlv-pr44-open", WorkState: store.WorkPending, Attempts: 0, CreatedAt: now.Add(-9 * time.Minute)},
		{ID: "d_demo_4", Event: "pull_request", DeliveryID: "demo-dlv-pr42-sync", WorkState: store.WorkDone, Attempts: 1, CreatedAt: now.Add(-4 * time.Minute)},
	}

	return m
}

// NewLocalStore captures the local Git checkout and seeds the resulting
// snapshot, run, and findings into an in-memory WorkspaceStore.
func NewLocalStore(opts snapshot.Options, policyPath string) (*MemStore, error) {
	m := NewMemStore()
	m.localEnabled = true
	m.localOpts = opts
	m.localPolicyPath = policyPath
	if _, _, err := m.RefreshLocal(); err != nil {
		return nil, err
	}
	return m, nil
}

// RefreshLocal re-captures the configured local Git checkout and stores a fresh
// snapshot/run pair inside the in-memory store.
func (m *MemStore) RefreshLocal() (*store.Snapshot, *store.Run, error) {
	m.mu.RLock()
	mode, baseRef := m.localOpts.Mode, m.localOpts.BaseRef
	m.mu.RUnlock()
	return m.RefreshLocalWithOpts(mode, baseRef)
}

// RefreshLocalWithOpts updates the local capture scope (working_tree, staged,
// or base with baseRef) and captures a fresh snapshot/run pair.
func (m *MemStore) RefreshLocalWithOpts(mode snapshot.Mode, baseRef string) (*store.Snapshot, *store.Run, error) {
	if !m.localEnabled {
		return nil, nil, fmt.Errorf("%w: refresh is available only in --local mode", store.ErrConflict)
	}
	opts := snapshot.Options{Mode: mode, BaseRef: strings.TrimSpace(baseRef)}
	if opts.Mode == "" {
		opts.Mode = snapshot.ModeWorkingTree
	}
	if opts.Mode == snapshot.ModeBase && opts.BaseRef == "" {
		return nil, nil, fmt.Errorf("%w: baseRef is required when mode is base", store.ErrInvalidInput)
	}
	if opts.Mode != snapshot.ModeBase {
		opts.BaseRef = ""
	}
	snap, err := snapshot.Capture(opts)
	if err != nil {
		return nil, nil, err
	}
	m.mu.Lock()
	m.localOpts = opts
	policyPath := m.localPolicyPath
	m.mu.Unlock()
	var activePolicy *policy.Policy
	policySource := "built-in"
	if policyPath != "" {
		activePolicy, err = policy.Load(policyPath)
		if err != nil {
			return nil, nil, err
		}
		policySource = policyPath
	} else if snap.RepoRoot != "" {
		if discovered, derr := policy.Discover(".", snap.RepoRoot); derr == nil && discovered != "" {
			if loaded, lerr := policy.Load(discovered); lerr == nil {
				activePolicy = loaded
				policySource = discovered
			}
		}
	}
	result := engine.Run(context.Background(), snap, engine.Options{
		Policy:       activePolicy,
		PolicySource: policySource,
	})

	now := time.Now().UTC()
	owner, name := "local", "checkout"
	if snap.RepoRoot != "" {
		parts := strings.Split(strings.TrimRight(snap.RepoRoot, "/"), "/")
		if len(parts) > 0 && parts[len(parts)-1] != "" {
			name = parts[len(parts)-1]
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.installations[1] = &store.Installation{
		ID:                  1,
		AccountLogin:        owner,
		AccountType:         "Local",
		RepositorySelection: "selected",
		Permissions:         map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read"},
		AccessState:         store.InstallationActive,
		LastEventAt:         &now,
		LastEventAction:     "local_capture",
		LastSuccessAt:       &now,
		CreatedAt:           now,
		UpdatedAt:           now,
	}
	m.workspaces["local"] = &store.Workspace{ID: "local", Name: "local", CreatedAt: now}
	m.repositories["repo_local"] = &store.Repository{
		ID:                  "repo_local",
		WorkspaceID:         "local",
		InstallationID:      1,
		ProviderRepository:  "local-1",
		Owner:               owner,
		Name:                name,
		FullName:            owner + "/" + name,
		RepositorySelection: "selected",
		AccessState:         store.RepositoryActive,
		LastEventAt:         &now,
		LastEventAction:     "local_capture",
		LastSuccessAt:       &now,
		CreatedAt:           now,
	}
	headRef := ""
	if snap.RepoRoot != "" {
		if out, err := exec.Command("git", "-C", snap.RepoRoot, "rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
			headRef = strings.TrimSpace(string(out))
		}
	}
	modeLabel := "Working tree"
	switch opts.Mode {
	case snapshot.ModeStaged:
		modeLabel = "Staged"
	case snapshot.ModeBase:
		modeLabel = "Branch diff vs " + opts.BaseRef
	}
	prTitle := modeLabel + " changes"
	if headRef != "" && headRef != "HEAD" {
		prTitle += " on " + headRef
	}

	snapID := store.NewID("snap_local_")
	storedSnap := &store.Snapshot{
		ID:                snapID,
		RepositoryID:      "repo_local",
		PullRequestNumber: 1,
		PRTitle:           prTitle,
		PRAuthor:          "local",
		BaseRef:           opts.BaseRef,
		HeadRef:           headRef,
		Mode:              snap.Mode,
		Base:              snap.Base,
		Head:              snap.Head,
		PatchDigest:       snap.PatchDigest,
		Patch:             snap.Patch,
		Complete:          snap.Complete,
		IncompleteReasons: snap.IncompleteReasons,
		CreatedAt:         now,
	}
	// Ensure we stay safe against patch parse unused import warnings.
	_ = patch.Parse
	m.snapshots[snapID] = storedSnap
	cov := result.Coverage
	runID := store.NewID("run_local_")
	storedRun := &store.Run{
		ID:                runID,
		SnapshotID:        snapID,
		PolicyRevision:    result.PolicyRevision,
		PolicySource:      result.PolicySource,
		State:             result.State,
		Verdict:           result.Verdict,
		Coverage:          &cov,
		IncompleteReasons: result.IncompleteReasons,
		Usage: &store.RunUsage{
			Basis:             "deterministic-local",
			UsageKnown:        true,
			CostKnown:         false,
			UnknownCostReason: "local checkout capture: no provider spend",
		},
		CreatedAt:   now,
		CompletedAt: &now,
	}
	m.runs[runID] = storedRun
	for i, f := range resultToStoreFindings(runID, result) {
		f.ID = store.ID(fmt.Sprintf("f_%s_%02d", runID, i+1))
		f.CreatedAt = now
		m.findings[f.ID] = f
	}
	snapCopy := *storedSnap
	runCopy := *storedRun
	return &snapCopy, &runCopy, nil
}

var _ WorkspaceStore = (*MemStore)(nil)
var _ = errors.Is
