package api

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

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
	m.mu.RLock()
	dir := m.localOpts.Dir
	m.mu.RUnlock()
	opts := snapshot.Options{Dir: dir, Mode: mode, BaseRef: strings.TrimSpace(baseRef)}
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
	m.rehydrateLocalStateLocked()
	m.publishEvent(m.eventForSnapshotLocked(store.EventSnapshotCaptured, snapID))
	m.publishEvent(m.eventForRunLocked(store.EventRunUpdated, runID))
	snapCopy := *storedSnap
	runCopy := *storedRun
	return &snapCopy, &runCopy, nil
}

var _ WorkspaceStore = (*MemStore)(nil)
var _ = errors.Is
