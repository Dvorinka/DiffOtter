package api

import (
	"context"
	"sort"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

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

func (m *MemStore) CreateRepository(_ context.Context, r *store.Repository) error {
	if r == nil {
		return store.ErrInvalidInput
	}
	if r.ID == "" {
		r.ID = store.NewID("repo_")
	}
	if err := r.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.workspaces[r.WorkspaceID]; !ok {
		return store.ErrNotFound
	}
	for _, existing := range m.repositories {
		if existing.InstallationID == r.InstallationID && existing.ProviderRepository == r.ProviderRepository {
			return store.ErrDuplicate
		}
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	cp := *r
	m.repositories[cp.ID] = &cp
	return nil
}

func (m *MemStore) CreateSnapshot(_ context.Context, sn *store.Snapshot) error {
	if sn == nil {
		return store.ErrInvalidInput
	}
	if sn.ID == "" {
		sn.ID = store.NewID("s")
	}
	if err := sn.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.repositories[sn.RepositoryID]; !ok {
		return store.ErrNotFound
	}
	if _, exists := m.snapshots[sn.ID]; exists {
		return store.ErrDuplicate
	}
	if sn.CreatedAt.IsZero() {
		sn.CreatedAt = time.Now().UTC()
	}
	cp := *sn
	cp.IncompleteReasons = append([]string(nil), sn.IncompleteReasons...)
	cp.IssueContext = cloneIssueRefs(sn.IssueContext)
	cp.Patch = append([]byte(nil), sn.Patch...)
	m.snapshots[cp.ID] = &cp
	return nil
}
