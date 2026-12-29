package api

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// MemStore is a thread-safe in-memory implementation of WorkspaceStore used for
// demo mode, local repository review UI mode, and API tests.
// Local state file persistence is attached via AttachLocalStateFile.
type MemStore struct {
	mu                sync.RWMutex
	workspaces        map[store.ID]*store.Workspace
	installations     map[int64]*store.Installation
	repositories      map[store.ID]*store.Repository
	snapshots         map[store.ID]*store.Snapshot
	runs              map[store.ID]*store.Run
	findings          map[store.ID]*store.Finding
	audits            map[store.ID][]*store.FindingAudit
	fileReviews       map[store.ID]map[string]*store.FileReview
	notes             map[store.ID]*store.ReviewNote
	publish           map[store.ID][]*store.PublishIntent
	learnedRules      map[store.ID]*store.LearnedRule
	principals        map[store.ID]*store.Principal
	memberships       map[store.ID][]*store.Membership
	scimGroups        map[store.ID]*store.SCIMGroup
	scimMembers       map[store.ID]map[store.ID]struct{}
	deliveries        []*store.Delivery
	auditEvents       []*store.AuditEvent
	checkIgnores      map[store.ID]map[string]*store.PreMergeCheckIgnore
	policyOverrides   map[string]*store.PolicyOverride
	queueViews        map[store.ID]*store.QueueSavedView
	reviewLooks       map[store.ID]*store.ReviewLook
	providers         map[string]*store.ProviderRecord
	providerModels    map[string][]*store.ProviderModelRecord
	providerRouting   map[string]*store.ProviderRoutingRule
	providerCalls     []*store.ProviderCall
	budgets           map[string]*store.BudgetConfig
	reservations      map[string]*memReservation
	customRules       map[string]*store.CustomRule
	ruleStats         map[string]*store.RuleStat
	runtimeSettings   map[string]*store.RuntimeSetting
	localEnabled      bool
	refNow            *time.Time
	localOpts         snapshot.Options
	localPolicyPath   string
	localStatePath    string
	localStateErr     string
	eventSink         store.EventSink
	eventSinkMu       sync.RWMutex
	savedDispositions map[string]localStateFinding
	savedFileReviews  map[string]*store.FileReview
	savedNotes        []*store.ReviewNote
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
		reviewLooks:     map[store.ID]*store.ReviewLook{},
		providers:       map[string]*store.ProviderRecord{},
		providerModels:  map[string][]*store.ProviderModelRecord{},
		providerRouting: map[string]*store.ProviderRoutingRule{},
		budgets:         map[string]*store.BudgetConfig{},
		reservations:    map[string]*memReservation{},
		customRules:     map[string]*store.CustomRule{},
		ruleStats:       map[string]*store.RuleStat{},
		runtimeSettings: map[string]*store.RuntimeSetting{},
	}
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func (m *MemStore) nowUTC() time.Time {
	if m.refNow != nil {
		return m.refNow.UTC()
	}
	return time.Now().UTC()
}

func sameUTCDay(a, b time.Time) bool {
	ya, ma, da := a.UTC().Date()
	yb, mb, db := b.UTC().Date()
	return ya == yb && ma == mb && da == db
}

func cloneFinding(f *store.Finding) *store.Finding {
	cp := *f
	cp.DispositionAt = cloneTimePtr(f.DispositionAt)
	cp.Evidence = append([]review.Evidence(nil), f.Evidence...)
	cp.Suggestions = append([]review.Suggestion(nil), f.Suggestions...)
	if f.Support != nil {
		sp := *f.Support
		if f.Support.Probabilities != nil {
			sp.Probabilities = make(map[string]float64, len(f.Support.Probabilities))
			for k, v := range f.Support.Probabilities {
				sp.Probabilities[k] = v
			}
		}
		cp.Support = &sp
	}
	return &cp
}

func cloneSupportSummary(s *review.SupportSummary) *review.SupportSummary {
	if s == nil {
		return nil
	}
	cp := *s
	cp.Errors = append([]string(nil), s.Errors...)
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
