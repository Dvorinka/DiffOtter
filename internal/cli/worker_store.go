package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const shadowWorkspaceName = "shadow"

type postgresWorker struct {
	store                  store.Store
	github                 *github.Client
	provider               engine.Provider
	policy                 *policy.Policy
	policySource           string
	publishGloballyEnabled bool
	autoPublishMode        string
}

func githubClientFromConfig(cfg configstore.Config, maxPatchBytes int64) (*github.Client, error) {
	baseURL := strings.TrimSpace(cfg.GitHubAPIBaseURL)
	if baseURL == "" {
		baseURL = github.DefaultAPIBaseURL
	}
	if appID := strings.TrimSpace(cfg.GitHubAppID); appID != "" {
		keyPEM := cfg.GitHubAppPrivateKey
		if keyPEM == "" {
			return nil, errors.New("DIFFOTTER_GITHUB_APP_PRIVATE_KEY or DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE (or githubAppPrivateKey in config) is required when GitHub App ID is set")
		}
		key, err := github.ParseAppPrivateKey([]byte(keyPEM))
		if err != nil {
			return nil, err
		}
		source := &github.AppTokenSource{BaseURL: baseURL, AppID: appID, PrivateKey: key}
		return &github.Client{BaseURL: baseURL, Token: source.Token, MaxPatchBytes: maxPatchBytes}, nil
	}
	if token := os.Getenv("DIFFOTTER_GITHUB_TOKEN"); token != "" {
		return &github.Client{
			BaseURL:       baseURL,
			MaxPatchBytes: maxPatchBytes,
			Token: func(context.Context, int64) (string, error) {
				return token, nil
			},
		}, nil
	}
	return nil, nil
}

func (w *postgresWorker) ensureWorkspace(ctx context.Context) (*store.Workspace, error) {
	workspaces, err := w.store.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	for _, ws := range workspaces {
		if ws.Name == shadowWorkspaceName {
			return ws, nil
		}
	}
	ws := &store.Workspace{Name: shadowWorkspaceName}
	if err := w.store.CreateWorkspace(ctx, ws); err != nil {
		return nil, err
	}
	return ws, nil
}

type reviewOutcome struct {
	snapshotID store.ID
	runID      store.ID
	suffix     string
	deferred   bool
}

func clonePermissions(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return "unknown"
}

// missingRequiredPermission reports the first required permission that is
// not recorded as read/write, or perms=unknown when no permissions are
// recorded. Required scopes are metadata, contents and pull_requests.
func missingRequiredPermission(permissions map[string]string) string {
	if len(permissions) == 0 {
		return "perms=unknown"
	}
	for _, name := range []string{"metadata", "contents", "pull_requests"} {
		if value := permissions[name]; value != "read" && value != "write" {
			return "perms=missing:" + name
		}
	}
	return ""
}

// reviewTarget resolves the repository and installation for a review and
// applies the explicit allowed scope and recorded permission health. It
// returns a deferred suffix when the delivery must not create a snapshot or
// run.
func (w *postgresWorker) reviewTarget(ctx context.Context, event *github.PullRequestEvent) (*store.Repository, *store.Installation, string, bool) {
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	repo, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, " deferred=repository_not_in_installation", false
		}
		return nil, nil, "", false
	}
	if repo.AccessState != store.RepositoryActive {
		return nil, nil, " deferred=repository_not_active", false
	}
	inst, err := w.store.GetInstallation(ctx, event.InstallationID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, " deferred=repository_not_in_installation", false
		}
		return nil, nil, "", false
	}
	if inst.AccessState != store.InstallationActive {
		return nil, nil, " deferred=repository_not_active", false
	}
	if missing := missingRequiredPermission(inst.Permissions); missing != "" {
		return nil, nil, " deferred=" + missing, false
	}
	return repo, inst, "", true
}

func (w *postgresWorker) reviewSkipped(ctx context.Context, inst *store.Installation, repo *store.Repository, action, deliveryID, suffix string) (reviewOutcome, error) {
	if err := w.store.RecordRepositoryEvent(ctx, repo.ID, action, deliveryID); err != nil {
		return reviewOutcome{}, fmt.Errorf("record repository event: %w", err)
	}
	if err := w.store.RecordInstallationEvent(ctx, inst.ID, action, deliveryID); err != nil {
		return reviewOutcome{}, fmt.Errorf("record installation event: %w", err)
	}
	return reviewOutcome{suffix: suffix}, nil
}

func (w *postgresWorker) recordReviewSuccess(ctx context.Context, inst *store.Installation, repo *store.Repository, action, deliveryID string) error {
	if err := w.store.RecordRepositoryProgress(ctx, repo.ID, action, deliveryID, true, ""); err != nil {
		return fmt.Errorf("record repository progress: %w", err)
	}
	if err := w.store.RecordInstallationProgress(ctx, inst.ID, action, deliveryID, true, ""); err != nil {
		return fmt.Errorf("record installation progress: %w", err)
	}
	return nil
}

type snapshotMetaStore interface {
	ListSnapshotsMeta(ctx context.Context, repositoryID store.ID) ([]*store.Snapshot, error)
}

func (w *postgresWorker) listSnapshotsMeta(ctx context.Context, repoID store.ID) ([]*store.Snapshot, error) {
	if ml, ok := w.store.(snapshotMetaStore); ok {
		return ml.ListSnapshotsMeta(ctx, repoID)
	}
	return w.store.ListSnapshots(ctx, repoID)
}

func (w *postgresWorker) fetchLinkedIssues(ctx context.Context, inst *store.Installation, installationID int64, owner, name string, pull *github.PullState) []store.IssueRef {
	if w.github == nil || inst == nil || pull == nil {
		return nil
	}
	if perm := inst.Permissions["issues"]; perm != "read" && perm != "write" {
		return nil
	}
	nums := github.ExtractLinkedIssueNumbers(pull.Title+"\n"+pull.Body, 3)
	if len(nums) == 0 {
		return nil
	}
	out := make([]store.IssueRef, 0, len(nums))
	for _, n := range nums {
		summary, err := w.github.FetchIssue(ctx, installationID, owner, name, n)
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

func (w *postgresWorker) applyReview(ctx context.Context, delivery *github.Delivery, plan *github.Plan) (reviewOutcome, error) {
	event := plan.PullRequest
	repo, inst, suffix, ok := w.reviewTarget(ctx, event)
	if !ok {
		return reviewOutcome{suffix: suffix, deferred: true}, nil
	}
	existing, err := w.listSnapshotsMeta(ctx, repo.ID)
	if err != nil {
		return reviewOutcome{}, fmt.Errorf("list snapshots: %w", err)
	}
	var snap *store.Snapshot
	for _, s := range existing {
		if s.PullRequestNumber == int64(event.PullRequest.Number) && s.Base == event.PullRequest.BaseSHA && s.Head == event.PullRequest.HeadSHA {
			snap = s
			break
		}
	}

	var fetchedPatch []byte
	var fetchErr error
	patchFetched := false
	var issueCtx []store.IssueRef
	prTitle := event.PullRequest.Title
	prAuthor := event.PullRequest.Author
	prURL := event.PullRequest.HTMLURL
	baseRef := event.PullRequest.BaseRef
	headRef := event.PullRequest.HeadRef
	if w.github != nil {
		owner, name, _ := strings.Cut(event.Repository.FullName, "/")
		pull, fetchPullErr := w.github.FetchPull(ctx, event.InstallationID, owner, name, event.PullRequest.Number)
		switch {
		case fetchPullErr != nil:
			fetchErr = fetchPullErr
		case pull.HeadSHA != event.PullRequest.HeadSHA || pull.BaseSHA != event.PullRequest.BaseSHA:
			return w.reviewSkipped(ctx, inst, repo, event.Action, delivery.DeliveryID, " stale=true")
		case pull.State != "open":
			return w.reviewSkipped(ctx, inst, repo, event.Action, delivery.DeliveryID, " current="+pull.State)
		case pull.Draft:
			return w.reviewSkipped(ctx, inst, repo, event.Action, delivery.DeliveryID, " current=draft")
		default:
			if pull.Title != "" {
				prTitle = pull.Title
			}
			if pull.Author != "" {
				prAuthor = pull.Author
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
			issueCtx = w.fetchLinkedIssues(ctx, inst, event.InstallationID, owner, name, pull)
			fetchedPatch, fetchErr = w.github.FetchPullPatch(ctx, event.InstallationID, owner, name, event.PullRequest.Number, event.PullRequest.BaseSHA, event.PullRequest.HeadSHA)
			if errors.Is(fetchErr, github.ErrPullChanged) {
				return w.reviewSkipped(ctx, inst, repo, event.Action, delivery.DeliveryID, " stale=true")
			}
			patchFetched = fetchErr == nil
		}
	}

	isNew := snap == nil
	if isNew {
		snap = &store.Snapshot{
			RepositoryID:      repo.ID,
			PullRequestNumber: int64(event.PullRequest.Number),
			PRTitle:           prTitle,
			PRAuthor:          prAuthor,
			PRURL:             prURL,
			BaseRef:           baseRef,
			HeadRef:           headRef,
			IssueContext:      issueCtx,
			Mode:              snapshot.ModeBase,
			Base:              event.PullRequest.BaseSHA,
			Head:              event.PullRequest.HeadSHA,
		}
		if patchFetched {
			sum := sha256.Sum256(fetchedPatch)
			snap.Patch = fetchedPatch
			snap.PatchDigest = "sha256:" + hex.EncodeToString(sum[:])
			snap.Complete = true
		} else {
			sum := sha256.Sum256(delivery.Body)
			snap.PatchDigest = "delivery-sha256:" + hex.EncodeToString(sum[:])
			reason := "patch not fetched in shadow mode"
			if fetchErr != nil {
				reason = "patch not fetched: " + fetchErr.Error()
			}
			snap.IncompleteReasons = []string{reason}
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
		dirty := false
		if prTitle != "" && snap.PRTitle == "" {
			snap.PRTitle = prTitle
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
		if patchFetched && !snap.Complete {
			sum := sha256.Sum256(fetchedPatch)
			snap.Patch = fetchedPatch
			snap.PatchDigest = "sha256:" + hex.EncodeToString(sum[:])
			snap.Complete = true
			snap.IncompleteReasons = nil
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
	suffix, completed, err := w.executePendingRun(ctx, repo, snap, run)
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

// applyCommand handles an authorized /diffotter review|rerun PR comment by
// fetching live PR state, creating/reusing the snapshot for its base/head, and
// creating and running a fresh review run.
func (w *postgresWorker) applyCommand(ctx context.Context, delivery *github.Delivery, plan *github.Plan) (reviewOutcome, error) {
	event := plan.IssueComment
	if w.github == nil {
		return reviewOutcome{suffix: " deferred=github_client_unconfigured", deferred: true}, nil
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
	inst, err := w.store.GetInstallation(ctx, event.InstallationID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return reviewOutcome{suffix: " deferred=repository_not_in_installation", deferred: true}, nil
		}
		return reviewOutcome{}, fmt.Errorf("get installation: %w", err)
	}
	if inst.AccessState != store.InstallationActive {
		return reviewOutcome{suffix: " deferred=repository_not_active", deferred: true}, nil
	}
	if missing := missingRequiredPermission(inst.Permissions); missing != "" {
		return reviewOutcome{suffix: " deferred=" + missing, deferred: true}, nil
	}

	owner, name, _ := strings.Cut(event.Repository.FullName, "/")
	pull, err := w.github.FetchPull(ctx, event.InstallationID, owner, name, event.IssueNumber)
	if err != nil {
		return reviewOutcome{}, fmt.Errorf("fetch pull #%d: %w", event.IssueNumber, err)
	}
	if pull.State != "open" {
		return w.reviewSkipped(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID, " current="+pull.State)
	}
	if pull.Draft {
		return w.reviewSkipped(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID, " current=draft")
	}
	fetchedPatch, fetchErr := w.github.FetchPullPatch(ctx, event.InstallationID, owner, name, event.IssueNumber, pull.BaseSHA, pull.HeadSHA)
	if errors.Is(fetchErr, github.ErrPullChanged) {
		return w.reviewSkipped(ctx, inst, repo, "command_"+event.Command, delivery.DeliveryID, " stale=true")
	}
	if fetchErr != nil {
		return reviewOutcome{}, fmt.Errorf("fetch pull patch #%d: %w", event.IssueNumber, fetchErr)
	}
	issueCtx := w.fetchLinkedIssues(ctx, inst, event.InstallationID, owner, name, pull)
	existing, err := w.listSnapshotsMeta(ctx, repo.ID)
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
	sum := sha256.Sum256(fetchedPatch)
	if snap == nil {
		snap = &store.Snapshot{
			RepositoryID:      repo.ID,
			PullRequestNumber: int64(event.IssueNumber),
			PRTitle:           pull.Title,
			PRAuthor:          pull.Author,
			PRURL:             pull.HTMLURL,
			BaseRef:           pull.BaseRef,
			HeadRef:           pull.HeadRef,
			IssueContext:      issueCtx,
			Mode:              snapshot.ModeBase,
			Base:              pull.BaseSHA,
			Head:              pull.HeadSHA,
			Patch:             fetchedPatch,
			PatchDigest:       "sha256:" + hex.EncodeToString(sum[:]),
			Complete:          true,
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
		snap.PRAuthor = firstNonEmpty(pull.Author, snap.PRAuthor)
		snap.PRURL = firstNonEmpty(pull.HTMLURL, snap.PRURL)
		snap.BaseRef = firstNonEmpty(pull.BaseRef, snap.BaseRef)
		snap.HeadRef = firstNonEmpty(pull.HeadRef, snap.HeadRef)
		if len(issueCtx) > 0 {
			snap.IssueContext = issueCtx
		}
		snap.Patch = fetchedPatch
		snap.PatchDigest = "sha256:" + hex.EncodeToString(sum[:])
		snap.Complete = true
		snap.IncompleteReasons = nil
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
	suffix, completed, err := w.executePendingRun(ctx, repo, snap, run)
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

func effectivePolicyWithLearnedRules(ctx context.Context, st store.Store, workspaceID, repoID store.ID, base *policy.Policy, baseSource string) (*policy.Policy, string) {
	if baseSource == "" {
		if base != nil {
			baseSource = "policy"
		} else {
			baseSource = "built-in"
		}
	}
	rules, err := st.ListLearnedRules(ctx, workspaceID)
	if err != nil || len(rules) == 0 {
		return base, baseSource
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
		return base, baseSource
	}
	merged := &policy.Policy{SchemaVersion: policy.SchemaVersion}
	if base != nil {
		merged.FailOn = base.FailOn
		merged.Suppressions = append(merged.Suppressions, base.Suppressions...)
	}
	merged.Suppressions = append(merged.Suppressions, extra...)
	return merged, baseSource + "+learned"
}

func providerCostFromEnv(inTokens, outTokens int64) (float64, bool, string) {
	inRaw := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_INPUT_COST_PER_1M"))
	outRaw := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_OUTPUT_COST_PER_1M"))
	if inRaw == "" || outRaw == "" {
		return 0, false, "pricing rates are not configured on the worker"
	}
	inRate, err := strconv.ParseFloat(inRaw, 64)
	if err != nil || inRate < 0 {
		return 0, false, "invalid DIFFOTTER_PROVIDER_INPUT_COST_PER_1M"
	}
	outRate, err := strconv.ParseFloat(outRaw, 64)
	if err != nil || outRate < 0 {
		return 0, false, "invalid DIFFOTTER_PROVIDER_OUTPUT_COST_PER_1M"
	}
	cost := (float64(inTokens)*inRate + float64(outTokens)*outRate) / 1_000_000.0
	return cost, true, ""
}

func (w *postgresWorker) executePendingRun(ctx context.Context, repo *store.Repository, snap *store.Snapshot, run *store.Run) (string, bool, error) {
	// A complete snapshot with an empty patch is a known-empty review
	// (no changed files), not a pending fetch: run the engine over it.
	if run.State != review.StatePending || !snap.Complete {
		return "", false, nil
	}
	engineSnap := &snapshot.Snapshot{
		Source:      "github",
		Mode:        snapshot.ModeBase,
		Base:        snap.Base,
		Head:        snap.Head,
		PatchDigest: snap.PatchDigest,
		Complete:    true,
		Patch:       snap.Patch,
	}
	for _, f := range patch.Parse(snap.Patch) {
		path := f.Path
		status := snapshot.FileModified
		switch {
		case path == "":
			path = f.OldPath
			status = snapshot.FileDeleted
		case f.OldPath == "":
			status = snapshot.FileAdded
		case f.OldPath != path:
			status = snapshot.FileRenamed
		}
		engineSnap.Files = append(engineSnap.Files, snapshot.File{
			Path:    path,
			OldPath: f.OldPath,
			Status:  status,
			Added:   len(f.Added),
		})
	}
	effPolicy, effSource := effectivePolicyWithLearnedRules(ctx, w.store, repo.WorkspaceID, repo.ID, w.policy, w.policySource)
	result := engine.Run(ctx, engineSnap, engine.Options{
		RunID:        string(run.ID),
		Provider:     w.provider,
		Policy:       effPolicy,
		PolicySource: effSource,
		IssueContext: toEngineIssueContext(snap.IssueContext),
	})
	findings := make([]*store.Finding, 0, len(result.Findings)+len(result.Suppressed))
	for _, f := range result.Findings {
		findings = append(findings, &store.Finding{
			RunID:    run.ID,
			Severity: f.Severity,
			Category: f.Category,
			Message:  f.Message,
			Evidence: f.Evidence,
		})
	}
	for _, sf := range result.Suppressed {
		findings = append(findings, &store.Finding{
			RunID:             run.ID,
			Severity:          sf.Finding.Severity,
			Category:          sf.Finding.Category,
			Message:           sf.Finding.Message,
			Evidence:          sf.Finding.Evidence,
			Suppressed:        true,
			SuppressionReason: sf.Reason,
		})
	}
	if err := w.store.CompleteRun(ctx, run.ID, result.State, result.Verdict, result.Coverage, result.IncompleteReasons, findings); err != nil {
		return "", false, fmt.Errorf("complete run: %w", err)
	}
	if result.Usage != nil && w.provider != nil {
		costUSD, costKnown, unknownCostReason := 0.0, false, "provider usage not returned"
		if result.Usage.UsageKnown {
			costUSD, costKnown, unknownCostReason = providerCostFromEnv(result.Usage.InputTokens, result.Usage.OutputTokens)
		}
		usage := &store.RunUsage{
			Provider:          result.Usage.Provider,
			InputTokens:       result.Usage.InputTokens,
			OutputTokens:      result.Usage.OutputTokens,
			UsageKnown:        result.Usage.UsageKnown,
			UnknownReason:     result.Usage.UnknownReason,
			CostKnown:         costKnown,
			CostUSD:           costUSD,
			UnknownCostReason: unknownCostReason,
			Basis:             "provider",
		}
		if err := w.store.UpdateRunUsage(ctx, run.ID, usage); err != nil {
			return "", false, fmt.Errorf("update run usage: %w", err)
		}
	}
	suffix := fmt.Sprintf(" outcome=%s/%s", result.State, result.Verdict)
	if w.publishGloballyEnabled && repo.PublishEnabled && w.autoPublishMode != "" && w.autoPublishMode != "off" && w.github != nil && snap.Complete && result.State == review.StateCompleted && snap.PullRequestNumber > 0 {
		suffix += w.autoPublish(ctx, repo, snap, run, &result, findings)
	}
	return suffix, true, nil
}

func (w *postgresWorker) autoPublish(ctx context.Context, repo *store.Repository, snap *store.Snapshot, run *store.Run, result *review.Result, findings []*store.Finding) string {
	inst, err := w.store.GetInstallation(ctx, repo.InstallationID)
	if err != nil {
		return " publish_err=installation_unavailable"
	}
	gate := github.PublishGate{
		GlobalEnabled: w.publishGloballyEnabled,
		RepoEnabled:   repo.PublishEnabled,
		Permissions:   inst.Permissions,
	}
	var body strings.Builder
	var comments []github.PullReviewComment
	headShort := snap.Head
	if len(headShort) > 12 {
		headShort = headShort[:12]
	}
	fmt.Fprintf(&body, "DiffOtter review for %s PR #%d (head %s)\n", repo.FullName, snap.PullRequestNumber, headShort)
	fmt.Fprintf(&body, "State: %s | Verdict: %s | Policy: %s\n", result.State, result.Verdict, run.PolicyRevision)
	for _, f := range findings {
		if f.Suppressed || f.Disposition == store.DispositionDismissed {
			continue
		}
		if len(f.Evidence) > 0 && f.Evidence[0].StartLine > 0 {
			ev := f.Evidence[0]
			side := "RIGHT"
			if ev.Side == review.SideOld {
				side = "LEFT"
			}
			comments = append(comments, github.PullReviewComment{
				Path: ev.Path,
				Line: ev.StartLine,
				Side: side,
				Body: fmt.Sprintf("[%s] %s: %s", f.Severity, f.Category, f.Message),
			})
		}
		fmt.Fprintf(&body, "- [%s] %s: %s\n", f.Severity, f.Category, f.Message)
	}
	modes := []string{w.autoPublishMode}
	if w.autoPublishMode == "both" {
		modes = []string{"advisory_check", "review_comment"}
	}
	var notes []string
	for _, mode := range modes {
		var outcome *github.PublishOutcome
		if mode == "advisory_check" {
			conclusion := "success"
			if result.Verdict == review.VerdictNeedsAttention {
				conclusion = "neutral"
			}
			outcome, err = w.github.ReconcileCheckRun(
				ctx, gate, repo.InstallationID, repo.Owner, repo.Name, int(snap.PullRequestNumber),
				string(run.ID), snap.Head, "DiffOtter", fmt.Sprintf("DiffOtter: %s", result.Verdict), body.String(), conclusion,
			)
		} else {
			outcome, err = w.github.ReconcilePullReview(
				ctx, gate, repo.InstallationID, repo.Owner, repo.Name, int(snap.PullRequestNumber),
				string(run.ID), snap.Head, body.String(), comments,
			)
		}
		if err != nil {
			notes = append(notes, fmt.Sprintf("publish_err=%s:%v", mode, err))
			continue
		}
		_, recordErr := w.store.CreatePublishIntent(ctx, &store.PublishIntent{
			RunID:       run.ID,
			SnapshotID:  snap.ID,
			HeadSHA:     snap.Head,
			Mode:        mode,
			State:       "published",
			SummaryBody: body.String(),
			InlineCount: len(comments),
			Actor:       "worker",
			ExternalID:  outcome.ExternalID,
			ExternalURL: outcome.URL,
			Reconciled:  outcome.Reconciled,
		})
		if recordErr != nil {
			notes = append(notes, fmt.Sprintf("publish_err=%s:record_intent", mode))
			continue
		}
		notes = append(notes, fmt.Sprintf("publish=%s:%s", mode, outcome.ExternalID))
	}
	if len(notes) == 0 {
		return ""
	}
	return " " + strings.Join(notes, " ")
}

// runUsage records the usage and cost basis for a pending run. The current
// provider adapter does not report token usage, so provider runs are stored
// as explicitly unknown with a reason instead of zero; deterministic runs
// have no provider usage and no attributable provider cost.
func runUsage(provider engine.Provider) *store.RunUsage {
	if provider == nil {
		return &store.RunUsage{
			Basis:             "deterministic-local",
			UsageKnown:        true,
			CostKnown:         false,
			UnknownCostReason: "deterministic local run: no provider spend; infrastructure cost not attributed",
		}
	}
	return &store.RunUsage{
		Provider:          provider.ID(),
		Basis:             "provider",
		UsageKnown:        false,
		UnknownReason:     "provider usage not reported by the current adapter",
		CostKnown:         false,
		UnknownCostReason: "provider usage not reported by the current adapter",
	}
}

func (w *postgresWorker) ensureRun(ctx context.Context, snap *store.Snapshot, isNew bool) (*store.Run, error) {
	if !isNew {
		runs, err := w.store.ListRunsBySnapshot(ctx, snap.ID)
		if err != nil {
			return nil, fmt.Errorf("list runs: %w", err)
		}
		if len(runs) > 0 {
			return runs[len(runs)-1], nil
		}
	}
	run := &store.Run{
		SnapshotID:     snap.ID,
		PolicyRevision: engine.PolicyRevisionFor(w.policy),
		PolicySource:   w.policySource,
		Usage:          runUsage(w.provider),
		State:          review.StatePending,
		Verdict:        review.VerdictUnknown,
	}
	if err := w.store.CreateRun(ctx, run); err != nil {
		return nil, fmt.Errorf("create run: %w", err)
	}
	return run, nil
}

func (w *postgresWorker) supersedePending(ctx context.Context, snapshotID store.ID) error {
	runs, err := w.store.ListRunsBySnapshot(ctx, snapshotID)
	if err != nil {
		return fmt.Errorf("list runs: %w", err)
	}
	for _, r := range runs {
		if r.State != review.StatePending {
			continue
		}
		if err := w.store.UpdateRunState(ctx, r.ID, review.StateSuperseded, review.VerdictUnknown); err != nil {
			return fmt.Errorf("supersede run %s: %w", r.ID, err)
		}
	}
	return nil
}

// applyInstallation reconciles an installation and its repositories from an
// authoritative created/modified/unsuspend event. A selected installation
// deactivates repositories removed from the selection and cancels their
// pending runs; an all-selection installation does not deactivate unknown
// repositories because the event does not list them.
func (w *postgresWorker) applyInstallation(ctx context.Context, deliveryID string, plan *github.Plan) (int, error) {
	event := plan.Installation
	now := time.Now().UTC()
	existing, getErr := w.store.GetInstallation(ctx, event.InstallationID)
	installation := &store.Installation{
		ID:                  event.InstallationID,
		AccountLogin:        firstNonEmpty(event.AccountLogin, existingAccount(existing)),
		AccountType:         firstNonEmpty(event.AccountType, existingType(existing)),
		RepositorySelection: event.RepositorySelection,
		Permissions:         clonePermissions(event.Permissions),
		AccessState:         store.InstallationActive,
	}
	switch {
	case getErr == nil:
		installation.CreatedAt = existing.CreatedAt
		if event.RepositorySelection != "" {
			installation.RepositorySelection = event.RepositorySelection
		} else {
			installation.RepositorySelection = existing.RepositorySelection
		}
		if len(event.Permissions) > 0 {
			installation.Permissions = clonePermissions(event.Permissions)
		} else {
			installation.Permissions = clonePermissions(existing.Permissions)
		}
	case errors.Is(getErr, store.ErrNotFound):
		// New installation: account login falls back to "unknown" only if
		// the event omitted it.
	default:
		return 0, fmt.Errorf("get installation: %w", getErr)
	}
	if installation.RepositorySelection == "" {
		installation.RepositorySelection = "selected"
	}
	if installation.AccountLogin == "" {
		installation.AccountLogin = "unknown"
	}

	keep := make(map[store.ID]struct{}, len(event.Repositories))
	ws, err := w.ensureWorkspace(ctx)
	if err != nil {
		return 0, fmt.Errorf("ensure workspace: %w", err)
	}
	for _, repo := range event.Repositories {
		providerID := store.ID(strconv.FormatInt(repo.ID, 10))
		owner, name, _ := strings.Cut(repo.FullName, "/")
		record := &store.Repository{
			WorkspaceID:         ws.ID,
			InstallationID:      event.InstallationID,
			ProviderRepository:  providerID,
			Owner:               owner,
			Name:                name,
			FullName:            repo.FullName,
			RepositorySelection: installation.RepositorySelection,
			AccessState:         store.RepositoryActive,
			LastEventAt:         &now,
			LastEventAction:     event.Action,
			LastEventDeliveryID: deliveryID,
			LastError:           "",
		}
		if prior, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID); err == nil {
			record.ID = prior.ID
			record.WorkspaceID = prior.WorkspaceID
			record.LastSuccessAt = prior.LastSuccessAt
		} else if !errors.Is(err, store.ErrNotFound) {
			return 0, fmt.Errorf("get repository: %w", err)
		}
		if _, err := w.store.UpsertRepository(ctx, record); err != nil {
			return 0, fmt.Errorf("upsert repository: %w", err)
		}
		keep[providerID] = struct{}{}
	}
	if installation.RepositorySelection == "selected" {
		if _, err := w.store.DeactivateRepositories(ctx, event.InstallationID, keep, event.Action, deliveryID); err != nil {
			return 0, fmt.Errorf("deactivate repositories: %w", err)
		}
	} else if event.Action == "unsuspend" && len(event.Repositories) == 0 {
		// An all-selection unsuspend with no repository list reactivates the
		// installation's repositories; canceled runs are not resurrected.
		repos, err := w.store.ListRepositoriesByInstallation(ctx, event.InstallationID)
		if err != nil {
			return 0, fmt.Errorf("list repositories: %w", err)
		}
		for _, repo := range repos {
			repo.AccessState = store.RepositoryActive
			repo.LastEventAt = &now
			repo.LastEventAction = event.Action
			repo.LastEventDeliveryID = deliveryID
			repo.LastError = ""
			if _, err := w.store.UpsertRepository(ctx, repo); err != nil {
				return 0, fmt.Errorf("reactivate repository: %w", err)
			}
		}
	}
	installation.LastEventAt = &now
	installation.LastEventAction = event.Action
	installation.LastEventDeliveryID = deliveryID
	installation.LastSuccessAt = &now
	installation.LastError = ""
	if err := w.store.UpsertInstallation(ctx, installation); err != nil {
		return 0, fmt.Errorf("upsert installation: %w", err)
	}
	repos, err := w.store.ListRepositoriesByInstallation(ctx, event.InstallationID)
	if err != nil {
		return 0, fmt.Errorf("list repositories: %w", err)
	}
	return len(repos), nil
}

func existingAccount(installation *store.Installation) string {
	if installation == nil {
		return ""
	}
	return installation.AccountLogin
}

func existingType(installation *store.Installation) string {
	if installation == nil {
		return ""
	}
	return installation.AccountType
}

// applyCancel suspends or deletes an installation, cancels every pending run
// for its repositories, and deactivates those repositories. Canceled runs
// are terminal and are not reactivated by a later unsuspend or reinstall.
func (w *postgresWorker) applyCancel(ctx context.Context, deliveryID string, plan *github.Plan) (int, error) {
	event := plan.Installation
	accessState := store.InstallationDeleted
	if event.Action == "suspend" {
		accessState = store.InstallationSuspended
	}
	canceled, err := w.store.CancelInstallationWork(ctx, event.InstallationID, event.Action, deliveryID)
	if err != nil {
		return 0, fmt.Errorf("cancel installation work: %w", err)
	}
	now := time.Now().UTC()
	existing, getErr := w.store.GetInstallation(ctx, event.InstallationID)
	installation := &store.Installation{
		ID:                  event.InstallationID,
		AccountLogin:        firstNonEmpty(event.AccountLogin, existingAccount(existing)),
		AccountType:         firstNonEmpty(event.AccountType, existingType(existing)),
		RepositorySelection: "selected",
		Permissions:         map[string]string{},
		AccessState:         accessState,
	}
	if getErr == nil {
		installation.CreatedAt = existing.CreatedAt
		installation.RepositorySelection = existing.RepositorySelection
		installation.Permissions = clonePermissions(existing.Permissions)
		if event.RepositorySelection != "" {
			installation.RepositorySelection = event.RepositorySelection
		}
		if len(event.Permissions) > 0 {
			installation.Permissions = clonePermissions(event.Permissions)
		}
	} else if !errors.Is(getErr, store.ErrNotFound) {
		return canceled, fmt.Errorf("get installation: %w", getErr)
	}
	if installation.AccountLogin == "" {
		installation.AccountLogin = "unknown"
	}
	installation.LastEventAt = &now
	installation.LastEventAction = event.Action
	installation.LastEventDeliveryID = deliveryID
	installation.LastSuccessAt = &now
	installation.LastError = ""
	if err := w.store.UpsertInstallation(ctx, installation); err != nil {
		return canceled, fmt.Errorf("upsert installation: %w", err)
	}
	return canceled, nil
}

// applyInstallationRepositories reconciles incremental repository additions
// and removals for an existing installation.
func (w *postgresWorker) applyInstallationRepositories(ctx context.Context, deliveryID string, plan *github.Plan) (int, error) {
	event := plan.InstallationRepositories
	now := time.Now().UTC()
	ws, err := w.ensureWorkspace(ctx)
	if err != nil {
		return 0, fmt.Errorf("ensure workspace: %w", err)
	}
	selection := event.RepositorySelection
	if selection == "" {
		if inst, getErr := w.store.GetInstallation(ctx, event.InstallationID); getErr == nil && inst.RepositorySelection != "" {
			selection = inst.RepositorySelection
		} else {
			selection = "selected"
		}
	}
	for _, repo := range event.RepositoriesAdded {
		providerID := store.ID(strconv.FormatInt(repo.ID, 10))
		owner, name, _ := strings.Cut(repo.FullName, "/")
		record := &store.Repository{
			WorkspaceID:         ws.ID,
			InstallationID:      event.InstallationID,
			ProviderRepository:  providerID,
			Owner:               owner,
			Name:                name,
			FullName:            repo.FullName,
			RepositorySelection: selection,
			AccessState:         store.RepositoryActive,
			LastEventAt:         &now,
			LastEventAction:     event.Action,
			LastEventDeliveryID: deliveryID,
		}
		if prior, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID); err == nil {
			record.ID = prior.ID
			record.WorkspaceID = prior.WorkspaceID
			record.LastSuccessAt = prior.LastSuccessAt
		} else if !errors.Is(err, store.ErrNotFound) {
			return 0, fmt.Errorf("get repository: %w", err)
		}
		if _, err := w.store.UpsertRepository(ctx, record); err != nil {
			return 0, fmt.Errorf("upsert added repository: %w", err)
		}
	}
	for _, repo := range event.RepositoriesRemoved {
		providerID := store.ID(strconv.FormatInt(repo.ID, 10))
		prior, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("get removed repository: %w", err)
		}
		if err := w.cancelPendingRunsForRepo(ctx, prior.ID); err != nil {
			return 0, err
		}
		prior.AccessState = store.RepositoryInactive
		prior.LastEventAt = &now
		prior.LastEventAction = event.Action
		prior.LastEventDeliveryID = deliveryID
		if _, err := w.store.UpsertRepository(ctx, prior); err != nil {
			return 0, fmt.Errorf("deactivate removed repository: %w", err)
		}
	}
	repos, err := w.store.ListRepositoriesByInstallation(ctx, event.InstallationID)
	if err != nil {
		return 0, fmt.Errorf("list repositories: %w", err)
	}
	return len(repos), nil
}

// applyRepositoryRename updates owner/name/full_name for an immutable provider
// repository ID without losing snapshot or run history.
func (w *postgresWorker) applyRepositoryRename(ctx context.Context, deliveryID string, plan *github.Plan) error {
	event := plan.Repository
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	prior, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get renamed repository: %w", err)
	}
	now := time.Now().UTC()
	owner, name, _ := strings.Cut(event.Repository.FullName, "/")
	prior.Owner = owner
	prior.Name = name
	prior.FullName = event.Repository.FullName
	prior.LastEventAt = &now
	prior.LastEventAction = event.Action
	prior.LastEventDeliveryID = deliveryID
	if _, err := w.store.UpsertRepository(ctx, prior); err != nil {
		return fmt.Errorf("update renamed repository: %w", err)
	}
	return nil
}

// applyRepositoryDelete deactivates one repository and cancels its pending runs.
func (w *postgresWorker) applyRepositoryDelete(ctx context.Context, deliveryID string, plan *github.Plan) (int, error) {
	event := plan.Repository
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	prior, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("get deleted repository: %w", err)
	}
	canceled, err := w.cancelPendingRunsForRepoCount(ctx, prior.ID)
	if err != nil {
		return canceled, err
	}
	now := time.Now().UTC()
	prior.AccessState = store.RepositoryInactive
	prior.LastEventAt = &now
	prior.LastEventAction = event.Action
	prior.LastEventDeliveryID = deliveryID
	if _, err := w.store.UpsertRepository(ctx, prior); err != nil {
		return canceled, fmt.Errorf("deactivate deleted repository: %w", err)
	}
	return canceled, nil
}

func (w *postgresWorker) cancelPendingRunsForRepo(ctx context.Context, repoID store.ID) error {
	_, err := w.cancelPendingRunsForRepoCount(ctx, repoID)
	return err
}

func (w *postgresWorker) cancelPendingRunsForRepoCount(ctx context.Context, repoID store.ID) (int, error) {
	snaps, err := w.listSnapshotsMeta(ctx, repoID)
	if err != nil {
		return 0, fmt.Errorf("list snapshots: %w", err)
	}
	canceled := 0
	for _, s := range snaps {
		runs, err := w.store.ListRunsBySnapshot(ctx, s.ID)
		if err != nil {
			return canceled, fmt.Errorf("list runs: %w", err)
		}
		for _, r := range runs {
			if r.State != review.StatePending {
				continue
			}
			if err := w.store.UpdateRunState(ctx, r.ID, review.StateCanceled, review.VerdictUnknown); err != nil {
				return canceled, fmt.Errorf("cancel run %s: %w", r.ID, err)
			}
			canceled++
		}
	}
	return canceled, nil
}

// cancelPendingPRRuns cancels pending runs for a PR that was closed or
// converted to draft so stale work does not stay pending indefinitely.
func (w *postgresWorker) cancelPendingPRRuns(ctx context.Context, event *github.PullRequestEvent) (int, error) {
	providerID := store.ID(strconv.FormatInt(event.Repository.ID, 10))
	repo, err := w.store.GetRepositoryByProvider(ctx, event.InstallationID, providerID)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("get repository: %w", err)
	}
	snaps, err := w.listSnapshotsMeta(ctx, repo.ID)
	if err != nil {
		return 0, fmt.Errorf("list snapshots: %w", err)
	}
	canceled := 0
	for _, s := range snaps {
		if s.PullRequestNumber != int64(event.PullRequest.Number) {
			continue
		}
		runs, err := w.store.ListRunsBySnapshot(ctx, s.ID)
		if err != nil {
			return canceled, fmt.Errorf("list runs: %w", err)
		}
		for _, r := range runs {
			if r.State != review.StatePending {
				continue
			}
			if err := w.store.UpdateRunState(ctx, r.ID, review.StateCanceled, review.VerdictUnknown); err != nil {
				return canceled, fmt.Errorf("cancel pending PR run %s: %w", r.ID, err)
			}
			canceled++
		}
	}
	return canceled, nil
}
