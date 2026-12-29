package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// workerProgressBuffer coalesces per-delivery repository and installation
// progress writes into one update per target per worker pass, avoiding
// row-lock convoys across concurrent workers while keeping the latest event
// and success metadata visible.
type workerProgressBuffer struct {
	repos map[store.ID]*workerProgressTarget
	insts map[int64]*workerProgressTarget
}

type workerProgressTarget struct {
	hasEvent          bool
	eventAction       string
	eventDeliveryID   string
	hasSuccess        bool
	successAction     string
	successDeliveryID string
	forge             string
}

func (w *postgresWorker) queueRepositoryEvent(repoID store.ID, action, deliveryID string) {
	if w.progress.repos == nil {
		w.progress.repos = map[store.ID]*workerProgressTarget{}
	}
	t := w.progress.repos[repoID]
	if t == nil {
		t = &workerProgressTarget{}
		w.progress.repos[repoID] = t
	}
	t.hasEvent, t.eventAction, t.eventDeliveryID = true, action, deliveryID
}

func (w *postgresWorker) queueInstallationEvent(ctx context.Context, installationID int64, action, deliveryID string) {
	if w.progress.insts == nil {
		w.progress.insts = map[int64]*workerProgressTarget{}
	}
	t := w.progress.insts[installationID]
	if t == nil {
		t = &workerProgressTarget{forge: store.ForgeFromContext(ctx)}
		w.progress.insts[installationID] = t
	}
	t.hasEvent, t.eventAction, t.eventDeliveryID = true, action, deliveryID
}

func (w *postgresWorker) queueRepositorySuccess(repoID store.ID, action, deliveryID string) {
	if w.progress.repos == nil {
		w.progress.repos = map[store.ID]*workerProgressTarget{}
	}
	t := w.progress.repos[repoID]
	if t == nil {
		t = &workerProgressTarget{}
		w.progress.repos[repoID] = t
	}
	t.hasSuccess, t.successAction, t.successDeliveryID = true, action, deliveryID
}

func (w *postgresWorker) queueInstallationSuccess(ctx context.Context, installationID int64, action, deliveryID string) {
	if w.progress.insts == nil {
		w.progress.insts = map[int64]*workerProgressTarget{}
	}
	t := w.progress.insts[installationID]
	if t == nil {
		t = &workerProgressTarget{forge: store.ForgeFromContext(ctx)}
		w.progress.insts[installationID] = t
	}
	t.hasSuccess, t.successAction, t.successDeliveryID = true, action, deliveryID
}

// flush writes at most one progress/event update per repository or
// installation touched by this pass, preserving the latest success timestamp
// and last event action/delivery.
func (w *postgresWorker) flushProgress(ctx context.Context) error {
	if len(w.progress.repos) == 0 && len(w.progress.insts) == 0 {
		return nil
	}
	flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workerMarkTimeout)
	defer cancel()
	var firstErr error
	keepFirst := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for repoID, t := range w.progress.repos {
		if t.hasSuccess {
			keepFirst(w.store.RecordRepositoryProgress(flushCtx, repoID, t.successAction, t.successDeliveryID, true, ""))
			if t.hasEvent && (t.eventAction != t.successAction || t.eventDeliveryID != t.successDeliveryID) {
				keepFirst(w.store.RecordRepositoryEvent(flushCtx, repoID, t.eventAction, t.eventDeliveryID))
			}
		} else if t.hasEvent {
			keepFirst(w.store.RecordRepositoryEvent(flushCtx, repoID, t.eventAction, t.eventDeliveryID))
		}
	}
	for installationID, t := range w.progress.insts {
		instCtx := store.WithForge(flushCtx, t.forge)
		if t.hasSuccess {
			keepFirst(w.store.RecordInstallationProgress(instCtx, installationID, t.successAction, t.successDeliveryID, true, ""))
			if t.hasEvent && (t.eventAction != t.successAction || t.eventDeliveryID != t.successDeliveryID) {
				keepFirst(w.store.RecordInstallationEvent(instCtx, installationID, t.eventAction, t.eventDeliveryID))
			}
		} else if t.hasEvent {
			keepFirst(w.store.RecordInstallationEvent(instCtx, installationID, t.eventAction, t.eventDeliveryID))
		}
	}
	w.progress.repos = nil
	w.progress.insts = nil
	return firstErr
}

// reviewTarget resolves the repository and installation for a review and
// applies the explicit allowed scope and recorded permission health. It
// returns a deferred suffix when the delivery is a scope decision and must not
// retry. A missing installation is retryable: the PR event can arrive before
// the installation event. For GitLab and Forgejo, which have no installation
// webhook events, the project is auto-registered from the merge request or
// pull request payload on first sight. Database errors are returned so the
// delivery retries.
func (w *postgresWorker) reviewTarget(ctx context.Context, event *forge.PullRequestEvent) (*store.Repository, *store.Installation, string, bool, error) {
	forgeName := store.ForgeFromContext(ctx)
	inst, err := w.store.GetInstallation(ctx, event.InstallationID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			if forgeName == forge.GitLab || forgeName == forge.Forgejo || forgeName == forge.Bitbucket || forgeName == forge.AzureDevOps {
				inst, err = w.autoRegisterForgeProject(ctx, event, forgeName)
				if err != nil {
					return nil, nil, "", false, err
				}
			} else {
				return nil, nil, "", false, fmt.Errorf("%w: installation %d has not been recorded yet", errInstallationUnknown, event.InstallationID)
			}
		} else {
			return nil, nil, "", false, fmt.Errorf("get installation: %w", err)
		}
	}
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	repo, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			if forgeName == forge.GitLab || forgeName == forge.Forgejo || forgeName == forge.Bitbucket || forgeName == forge.AzureDevOps {
				repo, err = w.autoRegisterForgeRepository(ctx, inst, event, forgeName)
				if err != nil {
					return nil, nil, "", false, err
				}
			} else {
				return nil, nil, " deferred=repository_not_in_installation", false, nil
			}
		} else {
			return nil, nil, "", false, fmt.Errorf("get repository: %w", err)
		}
	}
	if repo.AccessState != store.RepositoryActive {
		return nil, nil, " deferred=repository_not_active", false, nil
	}
	if inst.AccessState != store.InstallationActive {
		return nil, nil, " deferred=repository_not_active", false, nil
	}
	if missing := missingRequiredPermission(inst.Permissions); missing != "" {
		return nil, nil, " deferred=" + missing, false, nil
	}
	return repo, inst, "", true, nil
}

// autoRegisterForgeProject creates an installation row for a GitLab project or
// Forgejo repository seen for the first time in a merge/pul request webhook.
// Neither forge has installation lifecycle events; the presence of a verified
// webhook delivery is the registration signal. Permissions record the read
// scopes the shadow adapter needs.
func splitForgeNamespace(fullName string) (string, string) {
	idx := strings.LastIndex(fullName, "/")
	if idx < 0 {
		return fullName, fullName
	}
	return fullName[:idx], fullName[idx+1:]
}

func (w *postgresWorker) autoRegisterForgeProject(ctx context.Context, event *forge.PullRequestEvent, forgeName string) (*store.Installation, error) {
	owner, _ := splitForgeNamespace(event.Repository.FullName)
	now := time.Now().UTC()
	permissions := map[string]string{
		"api":             "read",
		"read_repository": "read",
	}
	accountType := "Project"
	if forgeName == forge.Forgejo {
		permissions = map[string]string{
			"repository": "read",
			"repo":       "read",
		}
		accountType = "Repository"
	}
	if forgeName == forge.Bitbucket {
		permissions = map[string]string{
			"pullrequest": "read",
			"repository":  "read",
			"read":        "read",
		}
		accountType = "Workspace"
	}
	if forgeName == forge.AzureDevOps {
		permissions = map[string]string{
			"git":  "read",
			"work": "read",
		}
		accountType = "Organization"
	}
	inst := &store.Installation{
		ID:                  event.InstallationID,
		Forge:               forgeName,
		AccountLogin:        owner,
		AccountType:         accountType,
		RepositorySelection: "all",
		Permissions:         permissions,
		AccessState:         store.InstallationActive,
		LastEventAt:         &now,
		LastEventAction:     event.Action,
		LastSuccessAt:       &now,
	}
	if err := w.store.UpsertInstallation(ctx, inst); err != nil {
		return nil, fmt.Errorf("auto-register %s project: %w", forgeName, err)
	}
	return inst, nil
}

// autoRegisterForgeRepository creates a repository row for a GitLab project or
// Forgejo repository seen for the first time in a merge/pul request webhook.
func (w *postgresWorker) autoRegisterForgeRepository(ctx context.Context, inst *store.Installation, event *forge.PullRequestEvent, forgeName string) (*store.Repository, error) {
	ws, err := w.ensureWorkspace(ctx)
	if err != nil {
		return nil, fmt.Errorf("ensure workspace: %w", err)
	}
	owner, name := splitForgeNamespace(event.Repository.FullName)
	now := time.Now().UTC()
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	repo := &store.Repository{
		Forge:               forgeName,
		WorkspaceID:         ws.ID,
		InstallationID:      event.InstallationID,
		ProviderRepository:  providerID,
		Owner:               owner,
		Name:                name,
		FullName:            event.Repository.FullName,
		RepositorySelection: "all",
		AccessState:         store.RepositoryActive,
		LastEventAt:         &now,
		LastEventAction:     event.Action,
	}
	stored, err := w.store.UpsertRepository(ctx, repo)
	if err != nil {
		return nil, fmt.Errorf("auto-register %s repository: %w", forgeName, err)
	}
	return stored, nil
}

func (w *postgresWorker) reviewSkipped(ctx context.Context, inst *store.Installation, repo *store.Repository, action, deliveryID, suffix string) (reviewOutcome, error) {
	w.queueRepositoryEvent(repo.ID, action, deliveryID)
	w.queueInstallationEvent(ctx, inst.ID, action, deliveryID)
	return reviewOutcome{suffix: suffix}, nil
}

func (w *postgresWorker) recordReviewSuccess(ctx context.Context, inst *store.Installation, repo *store.Repository, action, deliveryID string) error {
	w.queueRepositorySuccess(repo.ID, action, deliveryID)
	w.queueInstallationSuccess(ctx, inst.ID, action, deliveryID)
	return nil
}

type snapshotMetaStore interface {
	ListSnapshotsMeta(ctx context.Context, repositoryID store.ID) ([]*store.Snapshot, error)
}

type snapshotMetaByPRStore interface {
	ListSnapshotsMetaByPullRequest(ctx context.Context, repositoryID store.ID, pullRequestNumber int64) ([]*store.Snapshot, error)
}

func (w *postgresWorker) listSnapshotsMeta(ctx context.Context, repoID store.ID) ([]*store.Snapshot, error) {
	if ml, ok := w.store.(snapshotMetaStore); ok {
		return ml.ListSnapshotsMeta(ctx, repoID)
	}
	return w.store.ListSnapshots(ctx, repoID)
}

func (w *postgresWorker) listSnapshotsMetaByPR(ctx context.Context, repoID store.ID, prNumber int64) ([]*store.Snapshot, error) {
	if ml, ok := w.store.(snapshotMetaByPRStore); ok {
		return ml.ListSnapshotsMetaByPullRequest(ctx, repoID, prNumber)
	}
	return w.listSnapshotsMeta(ctx, repoID)
}

func (w *postgresWorker) fetchLinkedIssues(ctx context.Context, inst *store.Installation, installationID int64, owner, name string, pull *forge.PullState) []store.IssueRef {
	f := w.forgeFor(store.ForgeFromContext(ctx))
	if f == nil || inst == nil || pull == nil {
		return nil
	}
	if perm := inst.Permissions["issues"]; perm != "read" && perm != "write" {
		// GitLab uses different permission names; accept api read scope too.
		if perm := inst.Permissions["api"]; perm != "read" && perm != "write" {
			if perm := inst.Permissions["read_api"]; perm != "read" && perm != "write" {
				// Forgejo uses repository/repo scope names.
				if perm := inst.Permissions["repository"]; perm != "read" && perm != "write" {
					if perm := inst.Permissions["repo"]; perm != "read" && perm != "write" {
						// Bitbucket Cloud uses pullrequest/repository/read scopes.
						if perm := inst.Permissions["pullrequest"]; perm != "read" && perm != "write" {
							if perm := inst.Permissions["read"]; perm != "read" && perm != "write" {
								if perm := inst.Permissions["git"]; perm != "read" && perm != "write" {
									return nil
								}
							}
						}
					}
				}
			}
		}
	}
	nums := forge.ExtractLinkedIssueNumbers(pull.Title+"\n"+pull.Body, 3)
	if len(nums) == 0 {
		return nil
	}
	out := make([]store.IssueRef, 0, len(nums))
	for _, n := range nums {
		summary, err := f.FetchIssue(ctx, installationID, owner, name, n)
		if err != nil || summary == nil {
			continue
		}
		out = append(out, store.IssueRef{
			Number:      summary.Number,
			Title:       summary.Title,
			State:       summary.State,
			HTMLURL:     summary.HTMLURL,
			Labels:      summary.Labels,
			BodyExcerpt: summary.BodyExcerpt,
		})
	}
	return out
}

func toEngineIssueContext(issues []store.IssueRef) []engine.IssueContextItem {
	if len(issues) == 0 {
		return nil
	}
	out := make([]engine.IssueContextItem, 0, len(issues))
	for _, iss := range issues {
		out = append(out, engine.IssueContextItem{
			Number:      iss.Number,
			Title:       iss.Title,
			State:       iss.State,
			Labels:      iss.Labels,
			BodyExcerpt: iss.BodyExcerpt,
		})
	}
	return out
}

func (w *postgresWorker) applyReview(ctx context.Context, delivery *forge.Delivery, plan *forge.Plan, attempt int) (reviewOutcome, error) {
	event := plan.PullRequest
	repo, inst, suffix, ok, err := w.reviewTarget(ctx, event)
	if err != nil {
		return reviewOutcome{}, err
	}
	if !ok {
		return reviewOutcome{suffix: suffix, deferred: true}, nil
	}
	existing, err := w.listSnapshotsMetaByPR(ctx, repo.ID, int64(event.PullRequest.Number))
	if err != nil {
		return reviewOutcome{}, fmt.Errorf("list snapshots: %w", err)
	}
	baseSHA := event.PullRequest.BaseSHA
	headSHA := event.PullRequest.HeadSHA

	var fetchedPatch []byte
	var patchResult *forge.PatchResult
	var fetchErr error
	patchFetched := false
	var issueCtx []store.IssueRef
	prTitle := event.PullRequest.Title
	prBody := ""
	prAuthor := event.PullRequest.Author
	prURL := event.PullRequest.HTMLURL
	baseRef := event.PullRequest.BaseRef
	headRef := event.PullRequest.HeadRef
	f := w.forgeFor(store.ForgeFromContext(ctx))
	if f != nil {
		owner, name, _ := strings.Cut(event.Repository.FullName, "/")
		pull, fetchPullErr := f.FetchPull(ctx, event.InstallationID, owner, name, event.PullRequest.Number)
		switch {
		case fetchPullErr != nil:
			fetchErr = fetchPullErr
		case pull.HeadSHA != event.PullRequest.HeadSHA || (event.PullRequest.BaseSHA != "" && pull.BaseSHA != event.PullRequest.BaseSHA):
			return w.reviewSkipped(ctx, inst, repo, event.Action, delivery.DeliveryID, " stale=true")
		case pull.State != "open":
			return w.reviewSkipped(ctx, inst, repo, event.Action, delivery.DeliveryID, " current="+pull.State)
		case pull.Draft:
			return w.reviewSkipped(ctx, inst, repo, event.Action, delivery.DeliveryID, " current=draft")
		default:
			if pull.Title != "" {
				prTitle = pull.Title
			}
			if pull.Body != "" {
				prBody = boundedPRBody(pull.Body)
			}
			if pull.Author != "" {
				prAuthor = pull.Author
			}
			effSettings := w.effectiveRuntimeSettings(ctx)
			if allowed, _ := policy.EvaluateAuthorFilter(prAuthor, policy.AuthorFilterConfig{
				Mode: effSettings["prAuthorFilterMode"].Value,
				List: effSettings["prAuthorFilterList"].Value,
			}); !allowed {
				return w.reviewSkipped(ctx, inst, repo, event.Action, delivery.DeliveryID, " skipped=author_filter")
			}
			if pull.HTMLURL != "" {
				prURL = pull.HTMLURL
			}
			if pull.BaseRef != "" {
				baseRef = pull.BaseRef
			}
			if pull.HeadRef != "" {
				headRef = pull.HeadRef
			}
			if pull.BaseSHA != "" {
				baseSHA = pull.BaseSHA
			}
			if pull.HeadSHA != "" {
				headSHA = pull.HeadSHA
			}
			issueCtx = w.fetchLinkedIssues(ctx, inst, event.InstallationID, owner, name, pull)
			fetchedPatch, patchResult, fetchErr = fetchPullPatchBounded(ctx, f, event.InstallationID, owner, name, event.PullRequest.Number, baseSHA, headSHA)
			if errors.Is(fetchErr, forge.ErrPullChanged) {
				return w.reviewSkipped(ctx, inst, repo, event.Action, delivery.DeliveryID, " stale=true")
			}
			patchFetched = fetchErr == nil
		}
	}

	var snap *store.Snapshot
	if headSHA != "" {
		for _, s := range existing {
			if s.PullRequestNumber != int64(event.PullRequest.Number) || s.Head != headSHA {
				continue
			}
			if baseSHA != "" && s.Base != "" && s.Base != baseSHA {
				continue
			}
			snap = s
			break
		}
	}

	fetchReason := "patch not fetched in shadow mode"
	if fetchErr != nil {
		fetchReason = "patch not fetched: " + fetchErr.Error()
	}
	isNew := snap == nil
	if isNew {
		snap = &store.Snapshot{
			RepositoryID:      repo.ID,
			PullRequestNumber: int64(event.PullRequest.Number),
			PRTitle:           prTitle,
			PRBody:            prBody,
			PRAuthor:          prAuthor,
			PRURL:             prURL,
			BaseRef:           baseRef,
			HeadRef:           headRef,
			IssueContext:      issueCtx,
			Mode:              snapshot.ModeBase,
			Base:              baseSHA,
			Head:              headSHA,
		}
		if patchFetched {
			snap.Patch = fetchedPatch
			snap.PatchDigest = patchSnapshotDigest(fetchedPatch)
			snap.Complete, snap.IncompleteReasons, snap.SkippedFiles = patchResultStatus(patchResult)
		} else {
			sum := sha256.Sum256(delivery.Body)
			snap.PatchDigest = "delivery-sha256:" + hex.EncodeToString(sum[:])
			snap.IncompleteReasons = []string{fetchReason}
		}
		if err := w.store.CreateSnapshot(ctx, snap); err != nil {
			return reviewOutcome{}, fmt.Errorf("create snapshot: %w", err)
		}
		for _, s := range existing {
			if s.PullRequestNumber != int64(event.PullRequest.Number) {
				continue
			}
			if err := w.supersedePending(ctx, s.ID); err != nil {
				return reviewOutcome{}, err
			}
		}
	} else {
		newComplete := patchResultComplete(patchResult)
		if fetchErr != nil || (snap.Complete && patchFetched && !newComplete) {
			// The metadata listing does not hydrate the stored patch bytes.
			// On a fetch failure or when a partial redelivery must not downgrade
			// an already complete same-head snapshot, load the full row so an
			// update never overwrites the stored patch with nil or partial bytes.
			full, getErr := w.store.GetSnapshot(ctx, snap.ID)
			if getErr != nil {
				return reviewOutcome{}, fmt.Errorf("load existing snapshot: %w", getErr)
			}
			snap = full
		}
		dirty := false
		if snap.Base == "" && baseSHA != "" {
			snap.Base = baseSHA
			dirty = true
		}
		if snap.Head == "" && headSHA != "" {
			snap.Head = headSHA
			dirty = true
		}
		if prTitle != "" && snap.PRTitle == "" {
			snap.PRTitle = prTitle
			dirty = true
		}
		if prBody != "" && snap.PRBody == "" {
			snap.PRBody = prBody
			dirty = true
		}
		if prAuthor != "" && snap.PRAuthor == "" {
			snap.PRAuthor = prAuthor
			dirty = true
		}
		if prURL != "" && snap.PRURL == "" {
			snap.PRURL = prURL
			dirty = true
		}
		if baseRef != "" && snap.BaseRef == "" {
			snap.BaseRef = baseRef
			dirty = true
		}
		if headRef != "" && snap.HeadRef == "" {
			snap.HeadRef = headRef
			dirty = true
		}
		if len(issueCtx) > 0 && len(snap.IssueContext) == 0 {
			snap.IssueContext = issueCtx
			dirty = true
		}
		if patchFetched {
			// Never downgrade an already complete snapshot for the same exact
			// head/base because a later redelivery saw a partial fetch. The
			// stored complete patch remains the authoritative evidence.
			if !snap.Complete || newComplete {
				newComplete, newReasons, newSkipped := patchResultStatus(patchResult)
				newDigest := patchSnapshotDigest(fetchedPatch)
				if snap.PatchDigest != newDigest || snap.Complete != newComplete ||
					!sameStrings(snap.IncompleteReasons, newReasons) ||
					!sameStrings(snap.SkippedFiles, newSkipped) || len(snap.Patch) == 0 {
					snap.Patch = fetchedPatch
					snap.PatchDigest = newDigest
					snap.Complete = newComplete
					snap.IncompleteReasons = newReasons
					snap.SkippedFiles = newSkipped
					dirty = true
				}
			}
		}
		if fetchErr != nil && !snap.Complete && (len(snap.IncompleteReasons) != 1 || snap.IncompleteReasons[0] != fetchReason) {
			snap.IncompleteReasons = []string{fetchReason}
			dirty = true
		}
		if dirty {
			if err := w.store.UpdateSnapshot(ctx, snap); err != nil {
				return reviewOutcome{}, fmt.Errorf("update snapshot: %w", err)
			}
		}
	}
	run, err := w.ensureRun(ctx, snap, isNew)
	if err != nil {
		return reviewOutcome{}, err
	}
	if fetchErr != nil {
		if errors.Is(fetchErr, forge.ErrPatchUnavailable) || errors.Is(fetchErr, forge.ErrPatchTooLarge) {
			var statusNote string
			if run.State == review.StatePending {
				finalizeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workerFinalizeTimeout)
				reasons := appendHeadReadinessReason([]string{fetchReason}, snap, review.StateIncomplete)
				err := w.store.CompleteRun(finalizeCtx, run.ID, review.StateIncomplete, review.VerdictUnknown, review.Coverage{}, reasons, []review.UnanchoredFinding(nil), nil, nil, nil, nil, nil)
				if err == nil {
					statusNote = w.publishIncompleteStatus(finalizeCtx, repo, snap, run, &review.Result{State: review.StateIncomplete, Verdict: review.VerdictUnknown})
				}
				cancel()
				if err != nil {
					return reviewOutcome{}, fmt.Errorf("complete run incomplete: %w", err)
				}
			}
			return reviewOutcome{
				snapshotID: snap.ID,
				runID:      run.ID,
				suffix:     " outcome=incomplete/unknown" + statusNote,
			}, nil
		}
		if attempt >= workerMaxAttempts && run.State == review.StatePending {
			finalizeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workerFinalizeTimeout)
			reasons := appendHeadReadinessReason([]string{fetchReason}, snap, review.StateFailed)
			err := w.store.CompleteRun(finalizeCtx, run.ID, review.StateFailed, review.VerdictUnknown, review.Coverage{}, reasons, nil, nil, nil, nil, nil, nil)
			if err == nil {
				_ = w.publishIncompleteStatus(finalizeCtx, repo, snap, run, &review.Result{State: review.StateFailed, Verdict: review.VerdictUnknown})
			}
			cancel()
			if err != nil {
				return reviewOutcome{}, fmt.Errorf("complete run failed: %w", err)
			}
		}
		return reviewOutcome{}, fetchErr
	}
	suffix, completed, err := w.executePendingRun(ctx, repo, inst, snap, run)
	if err != nil {
		return reviewOutcome{}, err
	}
	if completed {
		if err := w.recordReviewSuccess(ctx, inst, repo, event.Action, delivery.DeliveryID); err != nil {
			return reviewOutcome{}, err
		}
	}
	return reviewOutcome{snapshotID: snap.ID, runID: run.ID, suffix: suffix}, nil
}
