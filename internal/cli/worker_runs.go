package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/budget"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/outbox"
	"github.com/Dvorinka/DiffOtter/internal/parcelot"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/settings"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func cloneFindingSupportPtr(in *review.FindingSupport) *review.FindingSupport {
	if in == nil {
		return nil
	}
	cp := *in
	if in.Probabilities != nil {
		cp.Probabilities = make(map[string]float64, len(in.Probabilities))
		for k, v := range in.Probabilities {
			cp.Probabilities[k] = v
		}
	}
	return &cp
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

func (w *postgresWorker) executePendingRun(ctx context.Context, repo *store.Repository, inst *store.Installation, snap *store.Snapshot, run *store.Run) (string, bool, error) {
	// A complete snapshot with an empty patch is a known-empty review
	// (no changed files), not a pending fetch: run the engine over it.
	if run.State != review.StatePending {
		return "", false, nil
	}
	if !snap.Complete && len(snap.Patch) == 0 && !hasMissingPatchReasons(snap.IncompleteReasons) {
		// An incomplete snapshot with no available patch text (for example a
		// transient fetch outage) stays pending for the delivery retry. A
		// partial snapshot with explicit missing-file metadata still runs the
		// local analysis over its available files and finishes incomplete.
		return "", false, nil
	}
	engineSnap := &snapshot.Snapshot{
		Source:            "github",
		Mode:              snapshot.ModeBase,
		Base:              snap.Base,
		Head:              snap.Head,
		PatchDigest:       snap.PatchDigest,
		Complete:          snap.Complete,
		IncompleteReasons: append([]string(nil), snap.IncompleteReasons...),
		Patch:             snap.Patch,
	}
	seenPaths := map[string]struct{}{}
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
		if path == "" {
			path = f.BinaryPath
		}
		if path == "" {
			continue
		}
		if _, exists := seenPaths[path]; exists {
			continue
		}
		seenPaths[path] = struct{}{}
		engineSnap.Files = append(engineSnap.Files, snapshot.File{
			Path:       path,
			OldPath:    f.OldPath,
			Status:     status,
			Added:      len(f.Added),
			Deleted:    f.Deleted,
			Binary:     f.Binary,
			Skipped:    f.Binary,
			SkipReason: map[bool]string{true: "binary", false: ""}[f.Binary],
		})
	}
	addSkipped := func(outcomes []forge.PatchFileOutcome) {
		for _, missing := range outcomes {
			path := missing.Path
			if path == "" {
				continue
			}
			if _, exists := seenPaths[path]; exists {
				continue
			}
			seenPaths[path] = struct{}{}
			engineSnap.Files = append(engineSnap.Files, snapshot.File{
				Path:       path,
				Status:     snapshot.FileModified,
				Binary:     missing.Reason == forge.PatchReasonBinary,
				Skipped:    true,
				SkipReason: missingPatchSkipReason(missing),
			})
		}
	}
	addSkipped(parseMissingPatchReasons(snap.IncompleteReasons))
	addSkipped(parseMissingPatchReasons(snap.SkippedFiles))
	effPolicy, effSource := effectivePolicyWithLearnedRules(ctx, w.store, repo.WorkspaceID, repo.ID, w.policy, w.policySource)
	if w.autoFixPR && w.publishGloballyEnabled && repo.PublishEnabled && snap.PullRequestNumber > 0 &&
		(effPolicy == nil || effPolicy.Suggestions == nil || !effPolicy.Suggestions.Enabled) {
		// Automatic fix pull requests need deterministic suggestions even when
		// the repository policy did not opt in to displaying them. Shadow
		// repositories without publishing opt-in keep default-off behavior.
		var base policy.Policy
		if effPolicy != nil {
			base = *effPolicy
		}
		base.Suggestions = &policy.SuggestionsPolicy{Enabled: true}
		effPolicy = &base
	}
	related := w.fetchRelatedContext(ctx, repo, inst, effPolicy)
	// The opt-in Parcelot bridge fetches and normalizes external scan
	// results before the review. A configured but unreachable or invalid
	// source marks the run explicitly incomplete, never silently clean.
	var parcelotSARIF []byte
	if w.parcelotConfig != nil {
		fetchCtx, cancel := context.WithTimeout(ctx, parcelot.RequestTimeout+5*time.Second)
		exp, fetchErr := parcelot.Load(fetchCtx, *w.parcelotConfig, w.parcelotClient)
		cancel()
		if fetchErr != nil {
			return w.failRunIncomplete(ctx, snap, repo, run, fmt.Sprintf("parcelot bridge fetch failed: %v", fetchErr), "parcelot=failed")
		}
		normalized, normErr := parcelot.Normalize(exp)
		if normErr != nil {
			return w.failRunIncomplete(ctx, snap, repo, run, fmt.Sprintf("parcelot bridge normalization failed: %v", normErr), "parcelot=invalid")
		}
		parcelotSARIF = normalized
	}
	var sarifInputs [][]byte
	if len(parcelotSARIF) > 0 {
		sarifInputs = append(sarifInputs, parcelotSARIF)
	}
	activeProvider := w.provider
	dynAdapter, budgetReasons := w.resolveDynamicProvider(ctx, repo, snap, run)
	if dynAdapter != nil {
		activeProvider = dynAdapter
	} else if len(budgetReasons) > 0 {
		// Budget explicitly blocked paid AI review (deterministic_only).
		activeProvider = nil
	}
	effSettings := w.effectiveRuntimeSettings(ctx)
	useAgentInst := settings.ParseBool(effSettings["useAgentInstructions"].Value, false)
	var reviewCats []string
	if rc := effSettings["reviewCategories"]; rc.Source == settings.SourceOverride || rc.Source == settings.SourceEnvironment {
		reviewCats = policy.ParseCategoryList(rc.Value)
	}
	var budgets engine.Budgets
	if dynAdapter != nil {
		budgets.MaxPatchBytes = dynAdapter.recommendedMaxPatchBytes()
	}
	result := engine.Run(withProviderRunMeta(ctx, repo, snap, run), engineSnap, engine.Options{
		RunID:                string(run.ID),
		Provider:             activeProvider,
		Policy:               effPolicy,
		PolicySource:         effSource,
		Budgets:              budgets,
		IssueContext:         toEngineIssueContext(snap.IssueContext),
		RelatedContext:       related.items,
		SARIFInput:           w.sarifInput,
		SARIFInputs:          sarifInputs,
		PRTitle:              snap.PRTitle,
		PRBody:               snap.PRBody,
		LinkedIssueCount:     len(snap.IssueContext),
		HasPRMetadata:        snap.PullRequestNumber > 0,
		SupportVerifier:      w.supportVerifier,
		UseAgentInstructions: useAgentInst,
		ReviewCategories:     reviewCats,
	})
	if dynAdapter != nil && dynAdapter.resID != "" {
		_ = budget.Settle(context.WithoutCancel(ctx), dynAdapter.budgetSt, dynAdapter.resID, dynAdapter.totalCost, result.State != review.StateCompleted && dynAdapter.totalCost == 0)
	}
	for _, br := range budgetReasons {
		result.IncompleteReasons = appendReasonUnique(result.IncompleteReasons, br)
	}
	// Record what the policy requested in run coverage: fetched files carry
	// bytes and digest, skipped files carry the refusal reason. Raw related
	// source is never persisted.
	if len(related.records) > 0 {
		result.Coverage.RelatedFiles = append(result.Coverage.RelatedFiles, related.records...)
	}
	// A provider run that promised related context must never read as clean
	// when files were refused or failed: flip it to incomplete with reasons.
	if len(related.reasons) > 0 {
		for _, reason := range related.reasons {
			result.IncompleteReasons = appendReasonUnique(result.IncompleteReasons, reason)
		}
		if result.State == review.StateCompleted {
			result.State = review.StateIncomplete
			result.Verdict = review.VerdictUnknown
		}
	}
	findings := make([]*store.Finding, 0, len(result.Findings)+len(result.Suppressed))
	for _, f := range result.Findings {
		findings = append(findings, &store.Finding{
			RunID:       run.ID,
			Severity:    f.Severity,
			Category:    f.Category,
			Message:     f.Message,
			Evidence:    f.Evidence,
			Suggestions: f.Suggestions,
			Support:     cloneFindingSupportPtr(f.Support),
		})
	}
	for _, sf := range result.Suppressed {
		findings = append(findings, &store.Finding{
			RunID:             run.ID,
			Severity:          sf.Finding.Severity,
			Category:          sf.Finding.Category,
			Message:           sf.Finding.Message,
			Evidence:          sf.Finding.Evidence,
			Suggestions:       sf.Finding.Suggestions,
			Support:           cloneFindingSupportPtr(sf.Finding.Support),
			Suppressed:        true,
			SuppressionReason: sf.Reason,
		})
	}
	if !snap.Complete && result.State == review.StateCompleted {
		result.State = review.StateIncomplete
		result.Verdict = review.VerdictUnknown
		result.IncompleteReasons = appendReasonUnique(result.IncompleteReasons, "snapshot marked incomplete")
	}
	if result.State != review.StateCompleted {
		result.IncompleteReasons = appendHeadReadinessReason(result.IncompleteReasons, snap, result.State)
	}
	finalizeCtx, finalizeCancel := context.WithTimeout(context.WithoutCancel(ctx), workerFinalizeTimeout)
	defer finalizeCancel()
	if err := w.store.CompleteRun(finalizeCtx, run.ID, result.State, result.Verdict, result.Coverage, result.IncompleteReasons, result.Unanchored, result.Docstrings, result.MergeRisk, result.PreMergeChecks, result.FinishingTouches, findings); err != nil {
		return "", false, fmt.Errorf("complete run: %w", err)
	}
	w.reconcileFindingLifecycle(finalizeCtx, repo, snap, findings)
	if result.Support != nil {
		if supportStore, ok := w.store.(store.SupportStore); ok {
			if err := supportStore.UpdateRunSupport(finalizeCtx, run.ID, result.Support); err != nil {
				return "", false, fmt.Errorf("update run support: %w", err)
			}
		}
	}
	outboxSuffix := ""
	if len(w.outboxDests) > 0 {
		outboxSuffix = w.enqueueOutboxEvents(finalizeCtx, repo, snap, run, &result, parcelotSARIF)
	}
	if result.Usage != nil && activeProvider != nil {
		costUSD, costKnown, unknownCostReason := 0.0, false, "provider usage not returned"
		if result.Usage.CostKnown {
			costUSD, costKnown, unknownCostReason = result.Usage.CostUSD, true, ""
		} else if result.Usage.UsageKnown {
			costUSD, costKnown, unknownCostReason = providerCostFromEnv(result.Usage.InputTokens, result.Usage.OutputTokens)
		}
		totalTok := result.Usage.InputTokens + result.Usage.OutputTokens
		usage := &store.RunUsage{
			Provider:          result.Usage.Provider,
			InputTokens:       result.Usage.InputTokens,
			OutputTokens:      result.Usage.OutputTokens,
			TotalTokens:       totalTok,
			UsageKnown:        result.Usage.UsageKnown,
			UnknownReason:     result.Usage.UnknownReason,
			CostKnown:         costKnown,
			CostUSD:           costUSD,
			UnknownCostReason: unknownCostReason,
			Basis:             "provider",
		}
		if err := w.store.UpdateRunUsage(finalizeCtx, run.ID, usage); err != nil {
			return "", false, fmt.Errorf("update run usage: %w", err)
		}
	}
	suffix := fmt.Sprintf(" outcome=%s/%s findings=%d", result.State, result.Verdict, len(result.Findings))
	if result.Usage != nil && result.Usage.UsageKnown {
		suffix += fmt.Sprintf(" tokens=%d/%d", result.Usage.InputTokens, result.Usage.OutputTokens)
	}
	if len(related.records) > 0 {
		suffix += fmt.Sprintf(" related=%d/%d", related.fetched, len(related.records))
	}
	if result.Support != nil {
		suffix += fmt.Sprintf(" support=%s/%d", result.Support.Status, result.Support.CheckedCount)
	}
	suffix += outboxSuffix
	f := w.forgeFor(store.ForgeFromContext(ctx))
	if w.publishGloballyEnabled && repo.PublishEnabled && w.autoPublishMode != "" && w.autoPublishMode != "off" && f != nil && snap.Complete && result.State == review.StateCompleted && snap.PullRequestNumber > 0 {
		suffix += w.autoPublish(ctx, repo, snap, run, &result)
	}
	// Approval policy guard stays strictly inert unless both global and
	// repository publishing flags are enabled.
	if w.publishGloballyEnabled && repo.PublishEnabled && snap.PullRequestNumber > 0 {
		changedFiles := make([]string, 0, len(engineSnap.Files))
		for _, ef := range engineSnap.Files {
			if ef.Path != "" {
				changedFiles = append(changedFiles, ef.Path)
			}
		}
		blockingChecks := 0
		for _, ch := range result.PreMergeChecks {
			if ch.Status == review.PreMergeCheckStatusError {
				blockingChecks++
			}
		}
		riskLevel, riskKnown := 0, false
		if result.MergeRisk != nil && result.MergeRisk.Level > 0 {
			riskLevel, riskKnown = result.MergeRisk.Level, true
		}
		if decision, err := publish.EvaluateApprovalGuard(policy.ApprovalInput{
			Config: policy.ApprovalConfig{
				PublishEnabled:            w.publishGloballyEnabled,
				RepoPublishEnabled:        repo.PublishEnabled,
				AutoApproveEnabled:        settings.ParseBool(effSettings["autoApproveEnabled"].Value, false),
				AutoApprovePolicy:         effSettings["autoApprovePolicy"].Value,
				HumanApprovalFiles:        effSettings["humanApprovalFiles"].Value,
				ReadyForHumanLabelEnabled: settings.ParseBool(effSettings["readyForHumanLabelEnabled"].Value, false),
				ReadyForHumanLabel:        effSettings["readyForHumanLabel"].Value,
			},
			SnapshotComplete: snap.Complete,
			RunState:         string(result.State),
			Verdict:          string(result.Verdict),
			OpenFindings:     len(result.Findings),
			BlockingChecks:   blockingChecks,
			MergeRiskLevel:   riskLevel,
			MergeRiskKnown:   riskKnown,
			ChangedFiles:     changedFiles,
		}); err == nil {
			if decision.ApproveAllowed {
				suffix += " approval=eligible"
			} else if decision.EmitReadyForHumanLabel && decision.ReadyForHumanLabel != "" {
				suffix += " ready_label=" + boundedNote(decision.ReadyForHumanLabel)
			}
		}
	}
	// Automatic fix PRs run independently of auto-publish modes. Their own
	// gates (global + repository opt-in + write permissions) fail closed, and
	// any failure is reported as a delivery note without failing the review.
	if note := strings.TrimSpace(w.runAutoFixPR(ctx, repo, snap, run, findings)); note != "" {
		suffix += " " + note
	}
	if result.State != review.StateCompleted {
		suffix += w.publishIncompleteStatus(finalizeCtx, repo, snap, run, &result)
	}
	return suffix, true, nil
}

type queuedFullRunLister interface {
	ListQueuedFullRuns(ctx context.Context, limit int) ([]*store.Run, error)
}

// executeQueuedFullRuns drains pending runs queued via the API "Review again"
// endpoint (mode="full") so they run through the active provider chain (R50-17).
func (w *postgresWorker) executeQueuedFullRuns(ctx context.Context, stdout, stderr io.Writer) int {
	lister, ok := w.store.(queuedFullRunLister)
	if !ok {
		return 0
	}
	runs, err := lister.ListQueuedFullRuns(ctx, 10)
	if err != nil {
		printf(stderr, "diffotter: list queued full runs: %v\n", err)
		return 0
	}
	ran := 0
	for _, run := range runs {
		snap, err := w.store.GetSnapshot(ctx, run.SnapshotID)
		if err != nil {
			printf(stderr, "diffotter: queued full run %s snapshot: %v\n", run.ID, err)
			continue
		}
		repo, err := w.store.GetRepository(ctx, snap.RepositoryID)
		if err != nil {
			printf(stderr, "diffotter: queued full run %s repo: %v\n", run.ID, err)
			continue
		}
		inst, err := w.store.GetInstallation(ctx, repo.InstallationID)
		if err != nil {
			inst = nil
		}
		rctx := store.WithForge(ctx, repo.Forge)
		procCtx, cancel := context.WithTimeout(rctx, workerClaimTimeout)
		suffix, completed, execErr := w.executePendingRun(procCtx, repo, inst, snap, run)
		cancel()
		if execErr != nil {
			printf(stderr, "diffotter: queued full run %s failed: %v\n", run.ID, execErr)
			continue
		}
		if completed {
			ran++
			printf(stdout, "rerun snapshot=%s run=%s%s\n", snap.ID, run.ID, suffix)
		}
	}
	return ran
}

// failRunIncomplete marks a pending run explicitly incomplete with the given
// reason (never silently clean) and returns the outcome suffix.
func (w *postgresWorker) failRunIncomplete(ctx context.Context, snap *store.Snapshot, repo *store.Repository, run *store.Run, reason, suffix string) (string, bool, error) {
	finalizeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workerFinalizeTimeout)
	defer cancel()
	result := &review.Result{State: review.StateIncomplete, Verdict: review.VerdictUnknown}
	if run.State == review.StatePending {
		reasons := appendHeadReadinessReason([]string{reason}, snap, review.StateIncomplete)
		if err := w.store.CompleteRun(finalizeCtx, run.ID, review.StateIncomplete, review.VerdictUnknown, review.Coverage{}, reasons, nil, nil, nil, nil, nil, nil); err != nil {
			return "", false, fmt.Errorf("complete run incomplete: %w", err)
		}
	}
	note := w.publishIncompleteStatus(finalizeCtx, repo, snap, run, result)
	return fmt.Sprintf(" outcome=incomplete/unknown %s%s", suffix, note), true, nil
}

// enqueueOutboxEvents enqueues signed outbound webhook deliveries for the
// completed run to every configured destination subscribed to each event.
// The returned suffix makes the outcome visible on the delivery line; the
// outbox never touches the publishing gates.
func (w *postgresWorker) enqueueOutboxEvents(ctx context.Context, repo *store.Repository, snap *store.Snapshot, run *store.Run, result *review.Result, parcelotSARIF []byte) string {
	outboxStore, ok := w.store.(store.OutboxStore)
	if !ok {
		return " outbox=unavailable"
	}
	facts := outbox.Facts{
		RunID:             string(run.ID),
		SnapshotID:        string(snap.ID),
		Repository:        repo.FullName,
		BaseSHA:           snap.Base,
		HeadSHA:           snap.Head,
		State:             string(result.State),
		Verdict:           string(result.Verdict),
		PolicyRevision:    result.PolicyRevision,
		FilesSeen:         result.Coverage.FilesSeen,
		FilesAnalyzed:     result.Coverage.FilesAnalyzed,
		FilesSkipped:      len(result.Coverage.Skipped),
		IncompleteReasons: result.IncompleteReasons,
		Findings:          result.Findings,
		SuppressedCount:   len(result.Suppressed),
		Unanchored:        result.Unanchored,
		SARIFTools:        sarifToolsFromResult(result),
		SARIFDigest:       sarifInputsDigest(w.sarifInput, parcelotSARIF),
	}
	if result.MergeRisk != nil {
		facts.MergeRiskLevel = result.MergeRisk.Level
		facts.MergeRiskName = result.MergeRisk.LevelName
		facts.MergeRiskScore = result.MergeRisk.Score
	}
	n, err := outbox.EnqueueRunEvents(ctx, outboxStore, w.outboxDests, facts)
	if err != nil {
		return " outbox=error"
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" outbox=%d", n)
}

// sarifToolsFromResult derives the sorted external SARIF tool names present
// in a result from finding categories and unanchored records.
func sarifToolsFromResult(result *review.Result) []string {
	set := map[string]struct{}{}
	for _, f := range result.Findings {
		if strings.HasPrefix(f.Category, "sarif:") {
			parts := strings.SplitN(f.Category, ":", 3)
			if len(parts) >= 2 && parts[1] != "" {
				set[parts[1]] = struct{}{}
			}
		}
	}
	for _, u := range result.Unanchored {
		if u.Tool != "" {
			set[u.Tool] = struct{}{}
		}
	}
	tools := make([]string, 0, len(set))
	for t := range set {
		tools = append(tools, t)
	}
	sort.Strings(tools)
	return tools
}

// sarifInputsDigest pins the exact external SARIF inputs of a run for the
// outbox sarif event payload.
func sarifInputsDigest(inputs ...[]byte) string {
	h := sha256.New()
	for _, input := range inputs {
		if len(input) == 0 {
			continue
		}
		_, _ = fmt.Fprintf(h, "%d:", len(input))
		_, _ = h.Write(input)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (w *postgresWorker) autoPublish(ctx context.Context, repo *store.Repository, snap *store.Snapshot, run *store.Run, result *review.Result) string {
	f := w.forgeFor(store.ForgeFromContext(ctx))
	coordinator := publish.New(w.store, f)
	modes := []string{w.autoPublishMode}
	if w.autoPublishMode == "both" {
		modes = []string{"advisory_check", "review_comment"}
	}
	var notes []string
	for _, mode := range modes {
		var output *policy.OutputPolicy
		if w.policy != nil {
			output = w.policy.Output
		}
		output = publish.StoredOutput(ctx, w.store, repo, output)
		intent, err := coordinator.Publish(ctx, publish.Request{
			RunID:         run.ID,
			Mode:          mode,
			Actor:         "worker",
			GlobalEnabled: w.publishGloballyEnabled,
			Output:        output,
			DashboardURL:  w.dashboardURL,
		})
		if err != nil {
			if intent != nil && (intent.State == store.PublishStatePending || intent.State == store.PublishStateUnknown) {
				notes = append(notes, fmt.Sprintf("publish_pending=%s:%s", mode, intent.State))
				continue
			}
			notes = append(notes, fmt.Sprintf("publish_err=%s:%v", mode, err))
			continue
		}
		switch intent.State {
		case store.PublishStatePublished:
			notes = append(notes, fmt.Sprintf("publish=%s:%s", mode, intent.ExternalID))
		case store.PublishStatePending, store.PublishStateUnknown:
			notes = append(notes, fmt.Sprintf("publish_pending=%s:%s", mode, intent.State))
		default:
			notes = append(notes, fmt.Sprintf("publish_err=%s:%s", mode, intent.State))
		}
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
			latest := runs[len(runs)-1]
			if !snap.Complete || (latest.State != review.StateFailed && latest.State != review.StateIncomplete) {
				return latest, nil
			}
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
