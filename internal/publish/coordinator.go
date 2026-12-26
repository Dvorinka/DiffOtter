// Package publish coordinates durable, idempotent GitHub publications shared
// by the HTTP API and the worker.
package publish

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const (
	// DefaultClaimExpiry bounds a pending claim before another caller may
	// recover it by reconciling the GitHub marker.
	DefaultClaimExpiry = 2 * time.Minute

	finishTimeout = 10 * time.Second
)

var (
	// ErrPublisherUnavailable means GitHub credentials/client are absent.
	ErrPublisherUnavailable = errors.New("github publisher client is not configured")
	// ErrNotPublishable means the snapshot or run is not complete and matched.
	ErrNotPublishable = errors.New("snapshot or run is not publishable")
	// ErrHeadMismatch means the caller's confirmed head does not match.
	ErrHeadMismatch = errors.New("confirmHeadSha does not match snapshot head")
	// ErrInvalidMode means the requested publication mode is unsupported.
	ErrInvalidMode = errors.New("mode must be advisory_check or review_comment")
)

// Store is the narrow persistence surface the coordinator needs. Both the
// Postgres store and the API MemStore implement it.
type Store interface {
	GetRun(ctx context.Context, id store.ID) (*store.Run, error)
	GetSnapshot(ctx context.Context, id store.ID) (*store.Snapshot, error)
	GetRepository(ctx context.Context, id store.ID) (*store.Repository, error)
	GetInstallation(ctx context.Context, id int64) (*store.Installation, error)
	ListFindings(ctx context.Context, runID store.ID) ([]*store.Finding, error)
	ClaimPublishIntent(ctx context.Context, candidate *store.PublishIntent, claimExpiry time.Duration) (*store.PublishIntent, bool, error)
	FinishPublishIntent(ctx context.Context, id store.ID, attempt int, state, externalID, externalURL, lastError string, reconciled bool) (*store.PublishIntent, error)
}

// Coordinator owns publication bodies, claims and GitHub writes.
type Coordinator struct {
	store  Store
	client forge.Forge
}

// New returns a coordinator for one store and optional GitHub client.
func New(st Store, client forge.Forge) *Coordinator {
	return &Coordinator{store: st, client: client}
}

// Request identifies the run to publish and the caller-controlled options.
type Request struct {
	RunID          store.ID
	Mode           string
	Actor          string
	GlobalEnabled  bool
	ConfirmHeadSHA string
	// Output optionally customizes the published PR body/comments. Nil keeps
	// the default deterministic body byte-for-byte unchanged.
	Output *policy.OutputPolicy
	// DashboardURL is optional operator-configured API/dashboard base URL. When
	// set, the published body carries a sign-in-required dashboard link.
	DashboardURL string
}

// IdempotencyKey identifies one run/head/mode publication.
func IdempotencyKey(runID store.ID, headSHA, mode string) string {
	return string(runID) + ":" + headSHA + ":" + mode
}

// Publish checks the closed gates, claims the run/head/mode intent, re-checks
// head and permission through the GitHub reconcile call, and finishes the
// intent. An active claim or already published row returns its stored intent
// without writing.
func (c *Coordinator) Publish(ctx context.Context, req Request) (result *store.PublishIntent, retErr error) {
	mode := strings.TrimSpace(req.Mode)
	auditMode := mode
	if mode != "advisory_check" && mode != "review_comment" {
		auditMode = "invalid"
	}
	event := &store.AuditEvent{
		PrincipalID:   store.ActorIDFromContext(ctx),
		PrincipalName: "operator",
		Action:        "publish.intent",
		TargetType:    "run",
		TargetID:      string(req.RunID),
		Outcome:       store.AuditOutcomeFailure,
		Detail:        map[string]string{"mode": auditMode, "interface": "coordinator"},
	}
	if event.PrincipalID != "" {
		event.PrincipalName = strings.TrimSpace(req.Actor)
	} else if req.Actor == "worker" {
		event.PrincipalID = "worker"
		event.PrincipalName = "worker"
	}
	var workspaceID store.ID
	defer func() {
		event.WorkspaceID = workspaceID
		if result != nil && result.State != "" {
			event.Detail["state"] = result.State
		}
		switch {
		case retErr == nil && result != nil && result.State == store.PublishStatePublished:
			event.Outcome = store.AuditOutcomeSuccess
		case retErr == nil && result != nil && result.State == store.PublishStatePending:
			event.Outcome = store.AuditOutcomeAllow
		case errors.Is(retErr, ErrInvalidMode), errors.Is(retErr, ErrHeadMismatch),
			errors.Is(retErr, ErrNotPublishable), errors.Is(retErr, forge.ErrPublishDisabled),
			errors.Is(retErr, forge.ErrMissingWritePermission):
			event.Outcome = store.AuditOutcomeDeny
			event.Detail["reason"] = publishAuditReason(retErr)
		case retErr != nil:
			event.Detail["reason"] = publishAuditReason(retErr)
		}
		if audit, ok := c.store.(store.AuditStore); ok {
			bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			_ = audit.AppendAuditEvent(bounded, event)
		}
	}()
	if mode != "advisory_check" && mode != "review_comment" {
		return nil, ErrInvalidMode
	}
	run, err := c.store.GetRun(ctx, req.RunID)
	if err != nil {
		return nil, fmt.Errorf("get run: %w", err)
	}
	snap, err := c.store.GetSnapshot(ctx, run.SnapshotID)
	if err != nil {
		return nil, fmt.Errorf("get snapshot: %w", err)
	}
	repo, err := c.store.GetRepository(ctx, snap.RepositoryID)
	if err != nil {
		return nil, fmt.Errorf("get repository: %w", err)
	}
	workspaceID = repo.WorkspaceID
	inst, err := c.store.GetInstallation(ctx, repo.InstallationID)
	if err != nil {
		return nil, fmt.Errorf("get installation: %w", err)
	}
	if !req.GlobalEnabled || !repo.PublishEnabled {
		return nil, fmt.Errorf("%w: requires global opt-in and repository opt-in", forge.ErrPublishDisabled)
	}
	if c.client == nil {
		return nil, ErrPublisherUnavailable
	}
	if !snap.Complete || run.State != review.StateCompleted {
		return nil, fmt.Errorf("%w: snapshot complete=%t and run state=%s", ErrNotPublishable, snap.Complete, run.State)
	}
	if strings.TrimSpace(req.ConfirmHeadSHA) != "" && strings.TrimSpace(req.ConfirmHeadSHA) != snap.Head {
		return nil, fmt.Errorf("%w: %s", ErrHeadMismatch, snap.Head)
	}
	if snap.PullRequestNumber <= 0 {
		return nil, fmt.Errorf("%w: snapshot has no pull request number", ErrNotPublishable)
	}
	findings, err := c.store.ListFindings(ctx, run.ID)
	if err != nil {
		return nil, fmt.Errorf("list findings: %w", err)
	}
	body, comments := BuildReviewBody(ReviewBodyInput{Run: run, Snapshot: snap, Repo: repo, Findings: findings, Output: req.Output, FinishingTouches: run.FinishingTouches, DashboardURL: req.DashboardURL})
	candidate := &store.PublishIntent{
		RunID:          run.ID,
		SnapshotID:     snap.ID,
		HeadSHA:        snap.Head,
		Mode:           mode,
		State:          store.PublishStatePending,
		SummaryBody:    body,
		InlineCount:    len(comments),
		Actor:          strings.TrimSpace(req.Actor),
		IdempotencyKey: IdempotencyKey(run.ID, snap.Head, mode),
	}
	intent, claimed, err := c.store.ClaimPublishIntent(ctx, candidate, DefaultClaimExpiry)
	if err != nil {
		return nil, fmt.Errorf("claim publish intent: %w", err)
	}
	if !claimed {
		if intent.State == store.PublishStateSuperseded {
			return intent, fmt.Errorf("%w: publication was superseded", forge.ErrHeadSuperseded)
		}
		return intent, nil
	}

	gate := forge.PublishGate{
		GlobalEnabled: req.GlobalEnabled,
		RepoEnabled:   repo.PublishEnabled,
		Permissions:   inst.Permissions,
	}
	var outcome *forge.PublishOutcome
	if mode == "advisory_check" {
		conclusion := "success"
		if run.Verdict == review.VerdictNeedsAttention {
			conclusion = "neutral"
		}
		outcome, err = c.client.ReconcileCheckRun(
			ctx, gate, repo.InstallationID, repo.Owner, repo.Name, int(snap.PullRequestNumber),
			string(run.ID), snap.Head, "DiffOtter", fmt.Sprintf("DiffOtter: %s", run.Verdict), body, conclusion,
		)
	} else {
		outcome, err = c.client.ReconcilePullReview(
			ctx, gate, repo.InstallationID, repo.Owner, repo.Name, int(snap.PullRequestNumber),
			string(run.ID), snap.Head, body, comments,
		)
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	if err != nil {
		state, lastError := classifyError(err)
		finished, finishErr := c.store.FinishPublishIntent(finishCtx, intent.ID, intent.Attempts, state, "", "", lastError, false)
		if finishErr != nil {
			return intent, errors.Join(err, fmt.Errorf("finish publish intent: %w", finishErr))
		}
		return finished, err
	}
	finished, finishErr := c.store.FinishPublishIntent(finishCtx, intent.ID, intent.Attempts, store.PublishStatePublished, outcome.ExternalID, outcome.URL, "", outcome.Reconciled)
	if finishErr != nil {
		return intent, fmt.Errorf("record published intent: %w", finishErr)
	}
	return finished, nil
}

func (c *Coordinator) PublishStatus(ctx context.Context, req Request) (result *store.PublishIntent, retErr error) {
	event := &store.AuditEvent{
		PrincipalID:   store.ActorIDFromContext(ctx),
		PrincipalName: "operator",
		Action:        "publish.intent",
		TargetType:    "run",
		TargetID:      string(req.RunID),
		Outcome:       store.AuditOutcomeFailure,
		Detail:        map[string]string{"mode": "advisory_check", "interface": "status"},
	}
	if event.PrincipalID != "" {
		event.PrincipalName = strings.TrimSpace(req.Actor)
	} else if req.Actor == "worker" {
		event.PrincipalID = "worker"
		event.PrincipalName = "worker"
	}
	var workspaceID store.ID
	defer func() {
		event.WorkspaceID = workspaceID
		if result != nil && result.State != "" {
			event.Detail["state"] = result.State
		}
		switch {
		case retErr == nil && result != nil && result.State == store.PublishStatePublished:
			event.Outcome = store.AuditOutcomeSuccess
		case retErr == nil && result != nil && result.State == store.PublishStatePending:
			event.Outcome = store.AuditOutcomeAllow
		case errors.Is(retErr, forge.ErrHeadSuperseded), errors.Is(retErr, ErrHeadMismatch),
			errors.Is(retErr, forge.ErrPublishDisabled), errors.Is(retErr, forge.ErrMissingWritePermission):
			event.Outcome = store.AuditOutcomeDeny
			event.Detail["reason"] = publishAuditReason(retErr)
		case retErr != nil:
			event.Detail["reason"] = publishAuditReason(retErr)
		}
		if audit, ok := c.store.(store.AuditStore); ok {
			bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			_ = audit.AppendAuditEvent(bounded, event)
		}
	}()
	run, err := c.store.GetRun(ctx, req.RunID)
	if err != nil {
		return nil, fmt.Errorf("get run: %w", err)
	}
	snap, err := c.store.GetSnapshot(ctx, run.SnapshotID)
	if err != nil {
		return nil, fmt.Errorf("get snapshot: %w", err)
	}
	repo, err := c.store.GetRepository(ctx, snap.RepositoryID)
	if err != nil {
		return nil, fmt.Errorf("get repository: %w", err)
	}
	workspaceID = repo.WorkspaceID
	inst, err := c.store.GetInstallation(ctx, repo.InstallationID)
	if err != nil {
		return nil, fmt.Errorf("get installation: %w", err)
	}
	if !req.GlobalEnabled || !repo.PublishEnabled {
		return nil, fmt.Errorf("%w: requires global opt-in and repository opt-in", forge.ErrPublishDisabled)
	}
	if c.client == nil {
		return nil, ErrPublisherUnavailable
	}
	if run.State != review.StateIncomplete && run.State != review.StateFailed {
		return nil, fmt.Errorf("%w: status check requires incomplete or failed run (got %s)", ErrNotPublishable, run.State)
	}
	if strings.TrimSpace(req.ConfirmHeadSHA) != "" && strings.TrimSpace(req.ConfirmHeadSHA) != snap.Head {
		return nil, fmt.Errorf("%w: %s", ErrHeadMismatch, snap.Head)
	}
	if strings.TrimSpace(snap.Head) == "" || snap.PullRequestNumber <= 0 {
		return nil, fmt.Errorf("%w: snapshot has no exact head SHA or pull request number", ErrNotPublishable)
	}
	body := BuildIncompleteStatusBody(run, snap)
	candidate := &store.PublishIntent{
		RunID:          run.ID,
		SnapshotID:     snap.ID,
		HeadSHA:        snap.Head,
		Mode:           "advisory_check",
		State:          store.PublishStatePending,
		SummaryBody:    body,
		InlineCount:    0,
		Actor:          strings.TrimSpace(req.Actor),
		IdempotencyKey: IdempotencyKey(run.ID, snap.Head, "advisory_check"),
	}
	intent, claimed, err := c.store.ClaimPublishIntent(ctx, candidate, DefaultClaimExpiry)
	if err != nil {
		return nil, fmt.Errorf("claim publish intent: %w", err)
	}
	if !claimed {
		if intent.State == store.PublishStateSuperseded {
			return intent, fmt.Errorf("%w: publication was superseded", forge.ErrHeadSuperseded)
		}
		return intent, nil
	}
	gate := forge.PublishGate{
		GlobalEnabled: req.GlobalEnabled,
		RepoEnabled:   repo.PublishEnabled,
		Permissions:   inst.Permissions,
	}
	headLabel := snap.Head
	if len(headLabel) > 12 {
		headLabel = headLabel[:12]
	}
	title := fmt.Sprintf("DiffOtter: review %s for head %s", run.State, headLabel)
	outcome, err := c.client.ReconcileCheckRun(
		ctx, gate, repo.InstallationID, repo.Owner, repo.Name, int(snap.PullRequestNumber),
		string(run.ID), snap.Head, "DiffOtter", title, body, "neutral",
	)
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	if err != nil {
		state, lastError := classifyError(err)
		finished, finishErr := c.store.FinishPublishIntent(finishCtx, intent.ID, intent.Attempts, state, "", "", lastError, false)
		if finishErr != nil {
			return intent, errors.Join(err, fmt.Errorf("finish publish intent: %w", finishErr))
		}
		return finished, err
	}
	finished, finishErr := c.store.FinishPublishIntent(finishCtx, intent.ID, intent.Attempts, store.PublishStatePublished, outcome.ExternalID, outcome.URL, "", outcome.Reconciled)
	if finishErr != nil {
		return intent, fmt.Errorf("record published intent: %w", finishErr)
	}
	return finished, nil
}

// BuildIncompleteStatusBody renders the bounded head-specific informational
// status for an incomplete or failed run. It never claims a clean result,
// approval or fix, and only includes stored reasons without diff content.
func BuildIncompleteStatusBody(run *store.Run, snap *store.Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "DiffOtter review status for head %s\n\n", strings.TrimSpace(snap.Head))
	fmt.Fprintf(&b, "State: %s / unknown\n", run.State)
	b.WriteString("This is an informational status, not a review verdict. It does not approve, merge, auto-fix or claim a clean result for this head. Earlier-head reviews do not cover this head.\n\n")
	reasons := make([]string, 0, 8)
	appendReason := func(raw string) {
		value := strings.Join(strings.Fields(raw), " ")
		if value == "" {
			return
		}
		if len(value) > 200 {
			value = value[:200]
		}
		for _, existing := range reasons {
			if existing == value {
				return
			}
		}
		if len(reasons) < 8 {
			reasons = append(reasons, value)
		}
	}
	for _, reason := range snap.IncompleteReasons {
		appendReason(reason)
	}
	for _, reason := range run.IncompleteReasons {
		appendReason(reason)
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "review did not complete for this head")
	}
	b.WriteString("Reasons:\n")
	for _, reason := range reasons {
		fmt.Fprintf(&b, "- %s\n", reason)
	}
	b.WriteString("\nNext step: resolve the listed reasons and rerun the review for this head.\n")
	return b.String()
}

func publishAuditReason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrInvalidMode):
		return "invalid_mode"
	case errors.Is(err, ErrHeadMismatch), errors.Is(err, forge.ErrHeadSuperseded):
		return "head_mismatch"
	case errors.Is(err, ErrNotPublishable):
		return "not_publishable"
	case errors.Is(err, forge.ErrPublishDisabled):
		return "publish_disabled"
	case errors.Is(err, forge.ErrMissingWritePermission):
		return "missing_write_permission"
	case errors.Is(err, ErrPublisherUnavailable):
		return "publisher_unavailable"
	case errors.Is(err, forge.ErrWriteOutcomeUnknown):
		return "write_outcome_unknown"
	default:
		return "publish_failed"
	}
}

func classifyError(err error) (state, lastError string) {
	lastError = err.Error()
	switch {
	case errors.Is(err, forge.ErrHeadSuperseded):
		return store.PublishStateSuperseded, lastError
	case errors.Is(err, forge.ErrMissingWritePermission), errors.Is(err, forge.ErrPublishDisabled):
		return store.PublishStateFailed, lastError
	}
	if errors.Is(err, forge.ErrWriteOutcomeUnknown) {
		if code, ok := forge.StatusCode(err); ok && code >= 400 && code < 500 {
			return store.PublishStateFailed, lastError
		}
		return store.PublishStateUnknown, lastError
	}
	return store.PublishStateFailed, lastError
}
