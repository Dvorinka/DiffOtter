package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	deliveries      []*store.Delivery
	localEnabled    bool
	localOpts       snapshot.Options
	localPolicyPath string
}

// NewMemStore returns an empty in-memory WorkspaceStore.
func NewMemStore() *MemStore {
	return &MemStore{
		installations: map[int64]*store.Installation{},
		repositories:  map[store.ID]*store.Repository{},
		snapshots:     map[store.ID]*store.Snapshot{},
		runs:          map[store.ID]*store.Run{},
		findings:      map[store.ID]*store.Finding{},
		audits:        map[store.ID][]*store.FindingAudit{},
		fileReviews:   map[store.ID]map[string]*store.FileReview{},
		notes:         map[store.ID]*store.ReviewNote{},
		publish:       map[store.ID][]*store.PublishIntent{},
		learnedRules:  map[store.ID]*store.LearnedRule{},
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
	return &cp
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
	m.runs[r.ID] = &cp
	return nil
}

func (m *MemStore) CompleteRun(_ context.Context, runID store.ID, state review.State, verdict review.Verdict, coverage review.Coverage, incompleteReasons []string, findings []*store.Finding) error {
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
	return &cp, nil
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

func (m *MemStore) UpdateFindingDisposition(_ context.Context, id store.ID, expectedVersion int, disposition, note, actor string) (*store.Finding, error) {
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

func (m *MemStore) UpsertFileReview(_ context.Context, fr *store.FileReview) (*store.FileReview, error) {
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

func (m *MemStore) CreateReviewNote(_ context.Context, note *store.ReviewNote) (*store.ReviewNote, error) {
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

func (m *MemStore) CreatePublishIntent(_ context.Context, intent *store.PublishIntent) (*store.PublishIntent, error) {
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
	saved := &store.PublishIntent{
		ID:          store.NewID("pi_"),
		RunID:       intent.RunID,
		SnapshotID:  intent.SnapshotID,
		HeadSHA:     intent.HeadSHA,
		Mode:        intent.Mode,
		State:       intent.State,
		SummaryBody: intent.SummaryBody,
		InlineCount: intent.InlineCount,
		Actor:       actor,
		ExternalID:  intent.ExternalID,
		ExternalURL: intent.ExternalURL,
		Reconciled:  intent.Reconciled,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	m.publish[intent.RunID] = append([]*store.PublishIntent{saved}, m.publish[intent.RunID]...)
	cp := *saved
	return &cp, nil
}

func (m *MemStore) ListPublishIntents(_ context.Context, runID store.ID) ([]*store.PublishIntent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := m.publish[runID]
	out := make([]*store.PublishIntent, len(list))
	for i, pi := range list {
		cp := *pi
		out[i] = &cp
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

func (m *MemStore) CreateLearnedRule(_ context.Context, rule *store.LearnedRule) (*store.LearnedRule, error) {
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

func (m *MemStore) UpdateLearnedRuleStatus(_ context.Context, id store.ID, status, reviewedBy string) (*store.LearnedRule, error) {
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
	lr.UpdatedAt = time.Now().UTC()
	cp := *lr
	return &cp, nil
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
		"+\t\tTimeout:   30 * time.Second,",
		" \t}",
		" }",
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
		]
	}`))
	pr42RunID := store.ID("run_pr42_latest")
	pr42Result := runDeterministicOnSnapshot(context.Background(), pr42Snap, string(pr42RunID), demoPolicy, ".diffotter.json")
	pr42Cov := pr42Result.Coverage
	m.runs[pr42RunID] = &store.Run{
		ID:             pr42RunID,
		SnapshotID:     pr42Snap.ID,
		PolicyRevision: pr42Result.PolicyRevision,
		PolicySource:   ".diffotter.json",
		State:          pr42Result.State,
		Verdict:        pr42Result.Verdict,
		Coverage:       &pr42Cov,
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
