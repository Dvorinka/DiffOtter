package api

import "github.com/Dvorinka/DiffOtter/internal/store"

// SetEventSink registers the optional in-process invalidation listener.
func (m *MemStore) SetEventSink(sink store.EventSink) {
	m.eventSinkMu.Lock()
	m.eventSink = sink
	m.eventSinkMu.Unlock()
}

func (m *MemStore) publishEvent(ev store.ChangeEvent) {
	m.eventSinkMu.RLock()
	sink := m.eventSink
	m.eventSinkMu.RUnlock()
	if sink != nil {
		sink(ev)
	}
}

// eventForSnapshotLocked resolves the workspace and repository for a snapshot.
// Callers hold m.mu.
func (m *MemStore) eventForSnapshotLocked(eventType string, snapshotID store.ID) store.ChangeEvent {
	ev := store.ChangeEvent{Type: eventType, SnapshotID: snapshotID}
	sn := m.snapshots[snapshotID]
	if sn == nil {
		return ev
	}
	ev.RepositoryID = sn.RepositoryID
	if repo := m.repositories[sn.RepositoryID]; repo != nil {
		ev.WorkspaceID = repo.WorkspaceID
	}
	return ev
}

// eventForRunLocked resolves the snapshot, repository and workspace for a run.
// Callers hold m.mu.
func (m *MemStore) eventForRunLocked(eventType string, runID store.ID) store.ChangeEvent {
	ev := store.ChangeEvent{Type: eventType, RunID: runID}
	r := m.runs[runID]
	if r == nil {
		return ev
	}
	ev.SnapshotID = r.SnapshotID
	sn := m.snapshots[r.SnapshotID]
	if sn == nil {
		return ev
	}
	ev.RepositoryID = sn.RepositoryID
	if repo := m.repositories[sn.RepositoryID]; repo != nil {
		ev.WorkspaceID = repo.WorkspaceID
	}
	return ev
}

// eventForFindingLocked resolves the run chain for a finding. Callers hold m.mu.
func (m *MemStore) eventForFindingLocked(eventType string, f *store.Finding) store.ChangeEvent {
	ev := store.ChangeEvent{Type: eventType, FindingID: f.ID, RunID: f.RunID}
	r := m.runs[f.RunID]
	if r == nil {
		return ev
	}
	ev.SnapshotID = r.SnapshotID
	sn := m.snapshots[r.SnapshotID]
	if sn == nil {
		return ev
	}
	ev.RepositoryID = sn.RepositoryID
	if repo := m.repositories[sn.RepositoryID]; repo != nil {
		ev.WorkspaceID = repo.WorkspaceID
	}
	return ev
}
