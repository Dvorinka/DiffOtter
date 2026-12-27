package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// applyCommand handles an authorized /diffotter review|rerun PR comment by
// fetching live PR state, creating/reusing the snapshot for its base/head, and
// creating and running a fresh review run.
func (w *postgresWorker) applyCommand(ctx context.Context, delivery *forge.Delivery, plan *forge.Plan) (reviewOutcome, error) {
	event := plan.IssueComment
	f := w.forgeFor(store.ForgeFromContext(ctx))
	if f == nil {
		return reviewOutcome{suffix: " deferred=github_client_unconfigured", deferred: true}, nil
	}
	inst, err := w.store.GetInstallation(ctx, event.InstallationID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return reviewOutcome{}, fmt.Errorf("%w: installation %d has not been recorded yet", errInstallationUnknown, event.InstallationID)
		}
		return reviewOutcome{}, fmt.Errorf("get installation: %w", err)
	}
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	repo, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return reviewOutcome{suffix: " deferred=repository_not_in_installation", deferred: true}, nil
		}
		return reviewOutcome{}, fmt.Errorf("get repository: %w", err)
	}
	if repo.AccessState != store.RepositoryActive {
		return reviewOutcome{suffix: " deferred=repository_not_active", deferred: true}, nil
	}
	if inst.AccessState != store.InstallationActive {
		return reviewOutcome{suffix: " deferred=repository_not_active", deferred: true}, nil
	}
	if missing := missingRequiredPermission(inst.Permissions); missing != "" {
		return reviewOutcome{suffix: " deferred=" + missing, deferred: true}, nil
	}

	owner, name, _ := strings.Cut(event.Repository.FullName, "/")
	pull, err := f.FetchPull(ctx, event.InstallationID, owner, name, event.IssueNumber)
	if err != nil {
		return reviewOutcome{}, fmt.Errorf("fetch pull #%d: %w", event.IssueNumber, err)
	}
	if pull.State != "open" {
		return w.reviewSkipped(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID, " current="+pull.State)
	}
	if pull.Draft {
		return w.reviewSkipped(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID, " current=draft")
	}
	fetchedPatch, patchResult, fetchErr := fetchPullPatchBounded(ctx, f, event.InstallationID, owner, name, event.IssueNumber, pull.BaseSHA, pull.HeadSHA)
	if errors.Is(fetchErr, forge.ErrPullChanged) {
		return w.reviewSkipped(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID, " stale=true")
	}
	if fetchErr != nil {
		return reviewOutcome{}, fmt.Errorf("fetch pull patch #%d: %w", event.IssueNumber, fetchErr)
	}
	issueCtx := w.fetchLinkedIssues(ctx, inst, event.InstallationID, owner, name, pull)
	existing, err := w.listSnapshotsMetaByPR(ctx, repo.ID, int64(event.IssueNumber))
	if err != nil {
		return reviewOutcome{}, fmt.Errorf("list snapshots: %w", err)
	}
	var snap *store.Snapshot
	for _, s := range existing {
		if s.PullRequestNumber == int64(event.IssueNumber) && s.Base == pull.BaseSHA && s.Head == pull.HeadSHA {
			snap = s
			break
		}
	}
	completePatch := patchResultComplete(patchResult)
	var missingReasons []string
	if !completePatch {
		missingReasons = missingPatchReasonsFromResult(patchResult)
	}
	keepComplete := false
	if snap != nil && snap.Complete && !completePatch {
		// Same exact head/base already has a complete stored patch. Never
		// downgrade it because a command refetch saw a partial response.
		full, getErr := w.store.GetSnapshot(ctx, snap.ID)
		if getErr != nil {
			return reviewOutcome{}, fmt.Errorf("load existing command snapshot: %w", getErr)
		}
		snap = full
		keepComplete = true
	}
	if snap == nil {
		snap = &store.Snapshot{
			RepositoryID:      repo.ID,
			PullRequestNumber: int64(event.IssueNumber),
			PRTitle:           pull.Title,
			PRBody:            boundedPRBody(pull.Body),
			PRAuthor:          pull.Author,
			PRURL:             pull.HTMLURL,
			BaseRef:           pull.BaseRef,
			HeadRef:           pull.HeadRef,
			IssueContext:      issueCtx,
			Mode:              snapshot.ModeBase,
			Base:              pull.BaseSHA,
			Head:              pull.HeadSHA,
			Patch:             fetchedPatch,
			PatchDigest:       patchSnapshotDigest(fetchedPatch),
			Complete:          completePatch,
			IncompleteReasons: missingReasons,
		}
		if err := w.store.CreateSnapshot(ctx, snap); err != nil {
			return reviewOutcome{}, fmt.Errorf("create command snapshot: %w", err)
		}
		for _, s := range existing {
			if s.PullRequestNumber == int64(event.IssueNumber) {
				if err := w.supersedePending(ctx, s.ID); err != nil {
					return reviewOutcome{}, err
				}
			}
		}
	} else {
		snap.PRTitle = firstNonEmpty(pull.Title, snap.PRTitle)
		if snap.PRBody == "" && pull.Body != "" {
			snap.PRBody = boundedPRBody(pull.Body)
		}
		snap.PRAuthor = firstNonEmpty(pull.Author, snap.PRAuthor)
		snap.PRURL = firstNonEmpty(pull.HTMLURL, snap.PRURL)
		snap.BaseRef = firstNonEmpty(pull.BaseRef, snap.BaseRef)
		snap.HeadRef = firstNonEmpty(pull.HeadRef, snap.HeadRef)
		if len(issueCtx) > 0 {
			snap.IssueContext = issueCtx
		}
		if !keepComplete {
			snap.Patch = fetchedPatch
			snap.PatchDigest = patchSnapshotDigest(fetchedPatch)
			snap.Complete = completePatch
			snap.IncompleteReasons = missingReasons
		}
		if err := w.store.UpdateSnapshot(ctx, snap); err != nil {
			return reviewOutcome{}, fmt.Errorf("update command snapshot: %w", err)
		}
	}
	effPolicy, effSource := effectivePolicyWithLearnedRules(ctx, w.store, repo.WorkspaceID, repo.ID, w.policy, w.policySource)
	run := &store.Run{
		SnapshotID:     snap.ID,
		PolicyRevision: engine.PolicyRevisionFor(effPolicy),
		PolicySource:   effSource,
		Usage:          runUsage(w.provider),
		State:          review.StatePending,
		Verdict:        review.VerdictUnknown,
	}
	if err := w.store.CreateRun(ctx, run); err != nil {
		return reviewOutcome{}, fmt.Errorf("create command run: %w", err)
	}
	suffix, completed, err := w.executePendingRun(ctx, repo, inst, snap, run)
	if err != nil {
		return reviewOutcome{}, err
	}
	if completed {
		if err := w.recordReviewSuccess(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID); err != nil {
			return reviewOutcome{}, err
		}
	}
	return reviewOutcome{snapshotID: snap.ID, runID: run.ID, suffix: suffix}, nil
}

// commandReplyClaimExpiry bounds a pending command reply claim before another
// worker may recover it by reconciling the forge marker.
const commandReplyClaimExpiry = 2 * time.Minute

// resolveCommandTarget mirrors the installation and repository resolution of
// applyCommand for query commands (explain/why/summarize): the same scope,
// active-state and permission deferrals apply, and a missing installation is
// retryable because the comment can arrive before the installation event.
func (w *postgresWorker) resolveCommandTarget(ctx context.Context, event *forge.IssueCommentEvent) (*store.Repository, *store.Installation, string, bool, error) {
	inst, err := w.store.GetInstallation(ctx, event.InstallationID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, "", false, fmt.Errorf("%w: installation %d has not been recorded yet", errInstallationUnknown, event.InstallationID)
		}
		return nil, nil, "", false, fmt.Errorf("get installation: %w", err)
	}
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	repo, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, " deferred=repository_not_in_installation", false, nil
		}
		return nil, nil, "", false, fmt.Errorf("get repository: %w", err)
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

// findExactHeadReview locates the stored reviewed head for one pull request:
// the complete snapshot whose Head is exactly the current live head SHA and
// its most recent completed run. It returns a refusal outcome when no
// completed run exists for the exact current head, distinguishing a stale
// stored head from a pull request that was never reviewed. It never returns
// data from another commit, pull request or repository.
func (w *postgresWorker) findExactHeadReview(ctx context.Context, repoID store.ID, pullNumber int64, liveHead string) (*store.Snapshot, *store.Run, string, error) {
	snapshots, err := w.listSnapshotsMeta(ctx, repoID)
	if err != nil {
		return nil, nil, "", fmt.Errorf("list snapshots: %w", err)
	}
	var prSnapshots []*store.Snapshot
	var match *store.Snapshot
	for _, s := range snapshots {
		if s.PullRequestNumber != pullNumber {
			continue
		}
		prSnapshots = append(prSnapshots, s)
		if s.Head == liveHead && s.Complete && match == nil {
			match = s
		}
	}
	if match == nil {
		if len(prSnapshots) > 0 {
			return nil, nil, store.CommandOutcomeStaleHead, nil
		}
		return nil, nil, store.CommandOutcomeNoCompletedRun, nil
	}
	runs, err := w.store.ListRunsBySnapshot(ctx, match.ID)
	if err != nil {
		return nil, nil, "", fmt.Errorf("list runs: %w", err)
	}
	// ListRunsBySnapshot orders by created_at ascending; the last completed
	// run is the most recent deterministic answer for this exact head.
	var completed *store.Run
	for _, r := range runs {
		if r.State == review.StateCompleted {
			completed = r
		}
	}
	if completed == nil {
		return nil, nil, store.CommandOutcomeNoCompletedRun, nil
	}
	return match, completed, "", nil
}

// commandReplyGateError reports why an external command reply write is
// refused: the same global and repository publishing opt-in as review
// publication, plus issue or pull request write permission. The returned
// strings are static operator-facing reasons, never comment content.
func (w *postgresWorker) commandReplyGateError(repo *store.Repository, inst *store.Installation) string {
	if !w.publishGloballyEnabled {
		return "global publishing opt-in is disabled"
	}
	if !repo.PublishEnabled {
		return "repository publishing opt-in is disabled"
	}
	issuesWrite := inst.Permissions["issues"] == "write"
	pullsWrite := inst.Permissions["pull_requests"] == "write"
	if !issuesWrite && !pullsWrite {
		return "installation lacks issues or pull_requests write permission"
	}
	return ""
}

// applyQueryCommand handles an authorized /diffotter explain|why|summarize|help
// PR comment. Explain/why/summarize answer strictly from the stored run,
// snapshot, policy revision and finding evidence for the exact current live
// head, deterministically and without any provider call. Help answers with the
// static command guide for any open non-draft pull request. Every reply is
// delivered through the same publication gates as reviews; when the gates are
// closed it is recorded as a local preview outcome instead of an external
// write.
func (w *postgresWorker) applyQueryCommand(ctx context.Context, delivery *forge.Delivery, plan *forge.Plan) (reviewOutcome, error) {
	event := plan.IssueComment
	f := w.forgeFor(store.ForgeFromContext(ctx))
	if f == nil {
		return reviewOutcome{suffix: " deferred=github_client_unconfigured", deferred: true}, nil
	}
	repo, inst, suffix, ok, err := w.resolveCommandTarget(ctx, event)
	if err != nil {
		return reviewOutcome{}, err
	}
	if !ok {
		return reviewOutcome{suffix: suffix, deferred: true}, nil
	}

	owner, name, _ := strings.Cut(event.Repository.FullName, "/")
	pull, err := f.FetchPull(ctx, event.InstallationID, owner, name, event.IssueNumber)
	if err != nil {
		return reviewOutcome{}, fmt.Errorf("fetch pull #%d: %w", event.IssueNumber, err)
	}
	if pull.State != "open" {
		return w.reviewSkipped(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID, " current="+pull.State)
	}
	if pull.Draft {
		return w.reviewSkipped(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID, " current=draft")
	}

	forgeName := store.ForgeFromContext(ctx)
	marker := forge.CommandReplyMarker(event.CommentID, event.Command, pull.HeadSHA, event.CommandArg)
	if event.Command == forge.CommandHelp {
		body := publish.BuildCommandHelp(repo, int64(event.IssueNumber), marker)
		replySuffix, replyErr := w.deliverCommandReply(ctx, event, repo, inst, f, forgeName, pull.HeadSHA, marker, body, store.CommandOutcomeHelp)
		if replyErr != nil {
			return reviewOutcome{}, replyErr
		}
		if err := w.recordReviewSuccess(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID); err != nil {
			return reviewOutcome{}, err
		}
		return reviewOutcome{suffix: replySuffix}, nil
	}

	snap, run, refusalOutcome, err := w.findExactHeadReview(ctx, repo.ID, int64(event.IssueNumber), pull.HeadSHA)
	if err != nil {
		return reviewOutcome{}, err
	}

	var body, outcome string
	if run != nil {
		findings, listErr := w.store.ListFindings(ctx, run.ID)
		if listErr != nil {
			return reviewOutcome{}, fmt.Errorf("list findings: %w", listErr)
		}
		reply := publish.BuildCommandReply(publish.CommandReplyInput{
			Command:   event.Command,
			FindingID: event.CommandArg,
			Marker:    marker,
			Run:       run,
			Snapshot:  snap,
			Repo:      repo,
			Findings:  findings,
		})
		body, outcome = reply.Body, reply.Outcome
	} else {
		outcome = refusalOutcome
		body = publish.BuildCommandRefusal(repo, int64(event.IssueNumber), event.Command, outcome, marker)
	}

	replySuffix, replyErr := w.deliverCommandReply(ctx, event, repo, inst, f, forgeName, pull.HeadSHA, marker, body, outcome)
	if replyErr != nil {
		return reviewOutcome{}, replyErr
	}
	if err := w.recordReviewSuccess(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID); err != nil {
		return reviewOutcome{}, err
	}
	return reviewOutcome{suffix: replySuffix}, nil
}

// deliverCommandReply persists the deterministic reply outcome and, only when
// every publication gate is open and the forge adapter supports comment
// replies, posts exactly one external comment fenced by a durable claim and
// reconciled on the marker. When the gates are closed or the capability is
// absent it writes nothing externally and records a previewed row with a
// clear skipped reason. It never logs or returns the comment body.
func (w *postgresWorker) deliverCommandReply(ctx context.Context, event *forge.IssueCommentEvent, repo *store.Repository, inst *store.Installation, f forge.Forge, forgeName, headSHA, marker, body, outcome string) (suffix string, retErr error) {
	key := store.CommandReplyIdempotencyKey(forgeName, event.CommentID, headSHA, event.Command, event.CommandArg)
	replyStore, hasReplyStore := w.store.(store.CommandReplyStore)
	replier, hasReplier := f.(forge.IssueCommentReplier)
	gateReason := w.commandReplyGateError(repo, inst)

	finalState := store.CommandReplyStatePreviewed
	auditReason := gateReason
	defer func() {
		w.recordCommandReplyAudit(ctx, repo, event.Command, outcome, finalState, auditReason)
	}()

	if gateReason != "" || !hasReplier || !hasReplyStore {
		if gateReason == "" {
			switch {
			case !hasReplier:
				auditReason = "forge adapter does not support comment replies"
			default:
				auditReason = "command reply store is unavailable"
			}
		}
		if hasReplyStore {
			candidate := &store.CommandReply{
				Forge:          forgeName,
				RepositoryID:   repo.ID,
				PullNumber:     int64(event.IssueNumber),
				CommentID:      event.CommentID,
				HeadSHA:        headSHA,
				Command:        event.Command,
				FindingID:      event.CommandArg,
				Outcome:        outcome,
				State:          store.CommandReplyStatePreviewed,
				ReplyBody:      body,
				IdempotencyKey: key,
				LastError:      "skipped: " + auditReason,
			}
			if _, err := replyStore.RecordCommandReply(ctx, candidate); err != nil {
				return "", fmt.Errorf("record command reply preview: %w", err)
			}
		}
		return fmt.Sprintf(" reply=%s:previewed", outcome), nil
	}

	candidate := &store.CommandReply{
		Forge:          forgeName,
		RepositoryID:   repo.ID,
		PullNumber:     int64(event.IssueNumber),
		CommentID:      event.CommentID,
		HeadSHA:        headSHA,
		Command:        event.Command,
		FindingID:      event.CommandArg,
		Outcome:        outcome,
		State:          store.CommandReplyStatePending,
		ReplyBody:      body,
		IdempotencyKey: key,
	}
	intent, claimed, err := replyStore.ClaimCommandReply(ctx, candidate, commandReplyClaimExpiry)
	if err != nil {
		return "", fmt.Errorf("claim command reply: %w", err)
	}
	if !claimed {
		// Another worker holds the claim or the reply is already published:
		// report the stored state and never write a duplicate.
		finalState = intent.State
		return fmt.Sprintf(" reply=%s:%s", outcome, intent.State), nil
	}

	gate := forge.PublishGate{
		GlobalEnabled: w.publishGloballyEnabled,
		RepoEnabled:   repo.PublishEnabled,
		Permissions:   inst.Permissions,
	}
	published, err := replier.ReconcileIssueComment(ctx, gate, repo.InstallationID, repo.Owner, repo.Name, event.IssueNumber, headSHA, marker, body)
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workerMarkTimeout)
	defer cancel()
	if err != nil {
		state, lastError := classifyCommandReplyError(err)
		finalState = state
		auditReason = "reply write failed"
		finished, finishErr := replyStore.FinishCommandReply(finishCtx, intent.ID, intent.Attempts, state, "", "", lastError, false)
		if finishErr != nil {
			return "", errors.Join(err, fmt.Errorf("finish command reply: %w", finishErr))
		}
		_ = finished
		// Returning the error retries the delivery with backoff; the claim
		// and marker reconciliation heal ambiguous outcomes on retry.
		return fmt.Sprintf(" reply=%s:%s", outcome, state), err
	}
	finalState = store.CommandReplyStatePublished
	finished, finishErr := replyStore.FinishCommandReply(finishCtx, intent.ID, intent.Attempts, store.CommandReplyStatePublished, published.ExternalID, published.URL, "", published.Reconciled)
	if finishErr != nil {
		return "", fmt.Errorf("record published command reply: %w", finishErr)
	}
	return fmt.Sprintf(" reply=%s:published:%s", outcome, finished.ExternalID), nil
}

// classifyCommandReplyError maps a reply write failure to a durable intent
// state, mirroring the publish coordinator: definite refusals are failed and
// safe to retry, ambiguous outcomes after a write attempt are unknown.
func classifyCommandReplyError(err error) (state, lastError string) {
	lastError = err.Error()
	switch {
	case errors.Is(err, forge.ErrHeadSuperseded):
		return store.CommandReplyStateSuperseded, lastError
	case errors.Is(err, forge.ErrMissingWritePermission), errors.Is(err, forge.ErrPublishDisabled):
		return store.CommandReplyStateFailed, lastError
	}
	if errors.Is(err, forge.ErrWriteOutcomeUnknown) {
		if code, ok := forge.StatusCode(err); ok && code >= 400 && code < 500 {
			return store.CommandReplyStateFailed, lastError
		}
		return store.CommandReplyStateUnknown, lastError
	}
	return store.CommandReplyStateFailed, lastError
}

// recordCommandReplyAudit appends a best-effort audit event for one command
// reply. The detail carry only allowlisted operational codes: never the
// comment body, the reply body, finding text or any secret.
func (w *postgresWorker) recordCommandReplyAudit(ctx context.Context, repo *store.Repository, command, outcome, state, reason string) {
	audit, ok := w.store.(store.AuditStore)
	if !ok {
		return
	}
	event := &store.AuditEvent{
		WorkspaceID:   repo.WorkspaceID,
		PrincipalID:   "worker",
		PrincipalName: "worker",
		Action:        "command.reply",
		TargetType:    "repository",
		TargetID:      string(repo.ID),
		Outcome:       store.AuditOutcomeAllow,
		Detail: map[string]string{
			"mode":       command,
			"result":     outcome,
			"state":      state,
			"forge":      repo.Forge,
			"repository": repo.FullName,
		},
	}
	switch state {
	case store.CommandReplyStatePublished:
		event.Outcome = store.AuditOutcomeSuccess
	case store.CommandReplyStateFailed, store.CommandReplyStateUnknown:
		event.Outcome = store.AuditOutcomeFailure
	}
	if reason != "" {
		event.Detail["reason"] = reason
		if state == store.CommandReplyStatePreviewed {
			event.Outcome = store.AuditOutcomeDeny
		}
	}
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = audit.AppendAuditEvent(bounded, event)
}

func effectivePolicyWithLearnedRules(ctx context.Context, st store.Store, workspaceID, repoID store.ID, base *policy.Policy, baseSource string) (*policy.Policy, string) {
	if baseSource == "" {
		if base != nil {
			baseSource = "policy"
		} else {
			baseSource = "built-in"
		}
	}
	// Stored scoped review policy overrides (R30-18 settings studio) layer on
	// top of the operator policy through the shared hierarchy semantics:
	// operator -> workspace override -> repository override, applied before
	// learned rules so saved studio settings affect future reviews. Overrides
	// that fail strict parsing are skipped defensively; studio writes are
	// validated strictly, so this only guards against corrupt rows.
	merged := base
	source := baseSource
	var layers []policy.PolicyLayer
	if base != nil {
		layers = append(layers, policy.PolicyLayer{Scope: "operator", Source: baseSource, Policy: base})
	}
	overrideApplied := false
	if wsOverride, err := st.GetPolicyOverride(ctx, workspaceID, ""); err == nil && wsOverride != nil {
		if p, perr := policy.Parse(wsOverride.Policy); perr == nil {
			layers = append(layers, policy.PolicyLayer{Scope: "workspace", Source: "override", Policy: p})
			overrideApplied = true
		}
	}
	if repoID != "" {
		if repoOverride, err := st.GetPolicyOverride(ctx, workspaceID, repoID); err == nil && repoOverride != nil {
			if p, perr := policy.Parse(repoOverride.Policy); perr == nil {
				layers = append(layers, policy.PolicyLayer{Scope: "repository", Source: "override", Policy: p})
				overrideApplied = true
			}
		}
	}
	if overrideApplied {
		merged = policy.ResolveHierarchy(layers...).EffectivePolicy
		source = baseSource + "+override"
	}
	rules, err := st.ListLearnedRules(ctx, workspaceID)
	if err != nil || len(rules) == 0 {
		return merged, source
	}
	var extra []policy.Suppression
	for _, lr := range rules {
		if lr.Status != store.LearnedRuleApproved {
			continue
		}
		if lr.RepositoryID != "" && lr.RepositoryID != repoID {
			continue
		}
		extra = append(extra, policy.Suppression{
			Category: lr.Category,
			Path:     lr.PathPattern,
			Reason:   fmt.Sprintf("learned rule %s: %s", lr.ID, lr.Reason),
		})
	}
	if len(extra) == 0 {
		return merged, source
	}
	combined := &policy.Policy{SchemaVersion: policy.SchemaVersion}
	if merged != nil {
		*combined = *merged
		combined.Suppressions = append([]policy.Suppression(nil), merged.Suppressions...)
	}
	combined.Suppressions = append(combined.Suppressions, extra...)
	return combined, source + "+learned"
}
