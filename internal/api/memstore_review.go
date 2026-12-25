package api

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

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
	cp.Support = cloneSupportSummary(r.Support)
	if r.MergeRisk != nil {
		riskCopy := *r.MergeRisk
		riskCopy.Reasons = append([]string(nil), r.MergeRisk.Reasons...)
		cp.MergeRisk = &riskCopy
	}
	m.runs[r.ID] = &cp
	m.publishEvent(m.eventForRunLocked(store.EventRunUpdated, r.ID))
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
	m.publishEvent(m.eventForRunLocked(store.EventRunUpdated, runID))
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
	cp.Support = cloneSupportSummary(r.Support)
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

// UpdateRunSupport persists or clears the advisory support summary for an
// existing run without touching findings, state or verdict.
func (m *MemStore) UpdateRunSupport(_ context.Context, runID store.ID, support *review.SupportSummary) error {
	if support != nil {
		if err := review.ValidateSupportSummary(*support); err != nil {
			return fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok {
		return store.ErrNotFound
	}
	r.Support = cloneSupportSummary(support)
	return nil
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
			cp.Support = cloneSupportSummary(r.Support)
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
	m.persistLocalStateLocked()
	m.publishEvent(m.eventForFindingLocked(store.EventFindingDispositionUpdated, f))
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
	m.persistLocalStateLocked()
	m.publishEvent(m.eventForSnapshotLocked(store.EventSnapshotUpdated, fr.SnapshotID))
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
	m.persistLocalStateLocked()
	m.publishEvent(m.eventForSnapshotLocked(store.EventSnapshotUpdated, saved.SnapshotID))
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
	m.persistLocalStateLocked()
	m.publishEvent(m.eventForSnapshotLocked(store.EventSnapshotUpdated, n.SnapshotID))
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
