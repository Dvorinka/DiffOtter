package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/changestack"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/handoff"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func toAPIPublishIntent(pi *store.PublishIntent) *PublishIntent {
	return &PublishIntent{
		ID:          string(pi.ID),
		RunID:       string(pi.RunID),
		SnapshotID:  string(pi.SnapshotID),
		HeadSHA:     pi.HeadSHA,
		Mode:        pi.Mode,
		State:       pi.State,
		SummaryBody: pi.SummaryBody,
		InlineCount: pi.InlineCount,
		Actor:       pi.Actor,
		Verified:    pi.ActorID != "",
		ExternalID:  pi.ExternalID,
		ExternalURL: pi.ExternalURL,
		Reconciled:  pi.Reconciled,
		LastError:   pi.LastError,
		CreatedAt:   pi.CreatedAt,
		UpdatedAt:   pi.UpdatedAt,
	}
}

func (s *Server) handleCreatePublishPreview(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support publish previews"))
		return
	}
	run, snap, repo, prob := s.authorizeRun(r, pathValue(r, "runId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	event := s.newAuditEvent(r, "publish.preview", "run", string(run.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = repo.WorkspaceID
	event.Detail["mode"] = "preview"
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	if !snap.Complete || run.State != review.StateCompleted {
		writeProblem(w, Conflict(routeOf(r), fmt.Sprintf("cannot preview publication for snapshot complete=%t and run state=%s", snap.Complete, run.State)))
		return
	}
	var req struct {
		Actor      string `json:"actor"`
		PolicyJSON string `json:"policyJson,omitempty"`
	}
	if r.ContentLength > 0 {
		if prob := decodeJSONBody(r, &req); prob != nil {
			writeProblem(w, prob)
			return
		}
	}
	var outputPolicy *policy.OutputPolicy
	if strings.TrimSpace(req.PolicyJSON) != "" {
		parsedPolicy, parseErr := policy.Parse([]byte(req.PolicyJSON))
		if parseErr != nil {
			writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid policy JSON: %v", parseErr)))
			return
		}
		outputPolicy = parsedPolicy.Output
	} else {
		outputPolicy = publish.StoredOutput(r.Context(), s.store, repo, nil)
	}
	findings, err := s.store.ListFindings(r.Context(), run.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list findings: %v", err)))
		return
	}
	// The preview body is rendered by the same shared deterministic renderer
	// the publish coordinator uses, so it is byte-for-byte identical to what
	// a live publication of this run would post.
	body, comments := publish.BuildReviewBody(publish.ReviewBodyInput{Run: run, Snapshot: snap, Repo: repo, Findings: findings, Output: outputPolicy, FinishingTouches: run.FinishingTouches, DashboardURL: s.dashboardURL()})

	intent, err := ws.CreatePublishIntent(r.Context(), &store.PublishIntent{
		RunID:       run.ID,
		SnapshotID:  snap.ID,
		HeadSHA:     snap.Head,
		Mode:        "preview",
		State:       "previewed",
		SummaryBody: body,
		InlineCount: len(comments),
		Actor:       s.actorName(r, strings.TrimSpace(req.Actor)),
	})
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("create publish preview: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.TargetID = string(intent.ID)
	event.TargetType = "publish_intent"
	writeJSON(w, http.StatusCreated, toAPIPublishIntent(intent))
}

func (s *Server) handleListPublishIntents(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeJSON(w, http.StatusOK, PublishIntentList{Intents: []*PublishIntent{}, Count: 0})
		return
	}
	run, _, _, prob := s.authorizeRun(r, pathValue(r, "runId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	stored, err := ws.ListPublishIntents(r.Context(), run.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list publish intents: %v", err)))
		return
	}
	out := make([]*PublishIntent, 0, len(stored))
	for _, pi := range stored {
		out = append(out, toAPIPublishIntent(pi))
	}
	writeJSON(w, http.StatusOK, PublishIntentList{Intents: out, Count: len(out)})
}

func (s *Server) handleReviewPatch(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	defer func() { _ = r.Body.Close() }()
	const maxPatchBodyBytes = 512 * 1024
	var req PatchReviewRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, maxPatchBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid patch review JSON: %v", err)))
		return
	}
	if strings.TrimSpace(req.Patch) == "" {
		writeProblem(w, InvalidInput(routeOf(r), "patch text is required"))
		return
	}
	var activePolicy *policy.Policy
	policySource := "built-in"
	if strings.TrimSpace(req.PolicyJSON) != "" {
		parsedPolicy, err := policy.Parse([]byte(req.PolicyJSON))
		if err != nil {
			writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid policy JSON: %v", err)))
			return
		}
		activePolicy = parsedPolicy
		policySource = "inline"
	}

	patchBytes := []byte(req.Patch)
	if !strings.HasSuffix(req.Patch, "\n") {
		patchBytes = append(patchBytes, '\n')
	}
	sum := sha256.Sum256(patchBytes)
	digest := "sha256:" + hex.EncodeToString(sum[:])

	parsed := patch.Parse(patchBytes)
	snap := &snapshot.Snapshot{
		Source:      "workbench",
		Mode:        snapshot.ModeWorkingTree,
		Base:        "workbench-base",
		Head:        "workbench-head",
		PatchDigest: digest,
		Complete:    true,
		Patch:       patchBytes,
	}
	for _, f := range parsed {
		path := f.Path
		status := snapshot.FileModified
		switch {
		case f.Binary && path == "":
			continue
		case path == "":
			path = f.OldPath
			status = snapshot.FileDeleted
		case f.OldPath == "":
			status = snapshot.FileAdded
		case f.OldPath != path:
			status = snapshot.FileRenamed
		}
		snap.Files = append(snap.Files, snapshot.File{
			Path:       path,
			OldPath:    f.OldPath,
			Status:     status,
			Added:      len(f.Added),
			Deleted:    f.Deleted,
			Binary:     f.Binary,
			Skipped:    f.Binary,
			SkipReason: binaryReason(f.Binary),
		})
	}

	started := time.Now()
	result := engine.Run(r.Context(), snap, engine.Options{
		Policy:       activePolicy,
		PolicySource: policySource,
	})
	analysisMs := float64(time.Since(started).Microseconds()) / 1000.0
	sumFindings := make([]engine.SummaryFinding, 0, len(result.Findings)+len(result.Suppressed))
	for _, f := range result.Findings {
		p := ""
		if len(f.Evidence) > 0 {
			p = f.Evidence[0].Path
		}
		sumFindings = append(sumFindings, engine.SummaryFinding{Severity: f.Severity, Category: f.Category, Path: p})
	}
	for _, sf := range result.Suppressed {
		p := ""
		if len(sf.Finding.Evidence) > 0 {
			p = sf.Finding.Evidence[0].Path
		}
		sumFindings = append(sumFindings, engine.SummaryFinding{Severity: sf.Finding.Severity, Category: sf.Finding.Category, Path: p, Suppressed: true})
	}
	engSummary := engine.SummarizeSnapshot(result.RunID, true, nil, parsed, sumFindings)
	signals := make([]RiskSignalDTO, 0, len(engSummary.RiskSignals))
	for _, sig := range engSummary.RiskSignals {
		signals = append(signals, RiskSignalDTO{Kind: sig.Kind, Severity: sig.Severity, Title: sig.Title, Detail: sig.Detail})
	}
	subsystems := make([]SubsystemGroupDTO, 0, len(engSummary.Subsystems))
	for _, g := range engSummary.Subsystems {
		subsystems = append(subsystems, SubsystemGroupDTO{Name: g.Name, Files: g.Files, Added: g.Added, Deleted: g.Deleted, FindingCount: g.FindingCount})
	}
	s.metaMu.RLock()
	ver := s.meta.Version
	s.metaMu.RUnlock()
	sarifBytes, err := review.RenderSARIF(result, ver)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("render sarif: %v", err)))
		return
	}
	storeSnap := &store.Snapshot{
		ID:          store.ID(result.RunID),
		Mode:        snap.Mode,
		Base:        snap.Base,
		Head:        snap.Head,
		PatchDigest: digest,
		Patch:       patchBytes,
		Complete:    true,
	}
	writeJSON(w, http.StatusOK, PatchReviewResponse{
		Diff: buildSnapshotDiffFromParsed(storeSnap, parsed),
		Summary: SnapshotSummaryResponse{
			SnapshotID:         engSummary.SnapshotID,
			RiskLevel:          engSummary.RiskLevel,
			RiskScore:          engSummary.RiskScore,
			RiskSignals:        signals,
			Subsystems:         subsystems,
			TestFilesChanged:   engSummary.TestFilesChanged,
			CodeFilesChanged:   engSummary.CodeFilesChanged,
			TotalAdded:         engSummary.TotalAdded,
			TotalDeleted:       engSummary.TotalDeleted,
			Walkthrough:        engSummary.Walkthrough,
			PriorReviewedFiles: []PriorReviewedFile{},
			ChangeStack:        engSummary.ChangeStack,
		},
		Result:     result,
		SARIF:      string(sarifBytes),
		Markdown:   review.RenderMarkdown(result),
		Prompt:     review.RenderAgentPrompt(result, patchBytes),
		AnalysisMs: &analysisMs,
	})
}

func (s *Server) handleExportRun(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	run, snap, repo, prob := s.authorizeRun(r, pathValue(r, "runId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "sarif"
	}
	switch format {
	case "sarif", "markdown", "json", "prompt", "handoff":
	default:
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("unsupported export format %q (want sarif, markdown, json, prompt, or handoff)", format)))
		return
	}
	event := s.newAuditEvent(r, "export.run", "run", string(run.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = repo.WorkspaceID
	event.Detail["format"] = format
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	stored, err := s.store.ListFindings(r.Context(), run.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list findings: %v", err)))
		return
	}
	res := review.Result{
		SchemaVersion:  review.SchemaVersion,
		RunID:          string(run.ID),
		Snapshot:       snapshot.Ref{Source: "diffotter", Mode: snap.Mode, Base: snap.Base, Head: snap.Head, PatchDigest: snap.PatchDigest},
		State:          run.State,
		Verdict:        run.Verdict,
		PolicyRevision: run.PolicyRevision,
		PolicySource:   run.PolicySource,
		Findings:       []review.Finding{},
		Publication:    review.Publication{State: review.PublicationNotRequested},
	}
	if res.Snapshot.Mode == "" {
		res.Snapshot.Mode = snapshot.ModeBase
	}
	if run.Coverage != nil {
		res.Coverage = *run.Coverage
	}
	if len(run.IncompleteReasons) > 0 {
		res.IncompleteReasons = append([]string(nil), run.IncompleteReasons...)
	}
	if len(run.Unanchored) > 0 {
		res.Unanchored = append([]review.UnanchoredFinding(nil), run.Unanchored...)
	}
	if len(run.Docstrings) > 0 {
		res.Docstrings = append([]review.DocstringSuggestion(nil), run.Docstrings...)
	}
	if run.MergeRisk != nil {
		risk := *run.MergeRisk
		risk.Reasons = append([]string(nil), run.MergeRisk.Reasons...)
		res.MergeRisk = &risk
	}
	if len(run.PreMergeChecks) > 0 {
		res.PreMergeChecks = mergeStoredCheckIgnores(r.Context(), s.store, run, run.PreMergeChecks)
	}
	if len(run.FinishingTouches) > 0 {
		res.FinishingTouches = append([]review.FinishingTouchRecipe(nil), run.FinishingTouches...)
	}
	if run.Support != nil {
		summary := *run.Support
		summary.Errors = append([]string(nil), run.Support.Errors...)
		res.Support = &summary
	}
	for _, f := range stored {
		rf := review.Finding{
			ID:          string(f.ID),
			Severity:    f.Severity,
			Category:    f.Category,
			Message:     f.Message,
			Evidence:    f.Evidence,
			Suggestions: f.Suggestions,
		}
		if f.Support != nil {
			sp := *f.Support
			rf.Support = &sp
		}
		if f.Suppressed {
			reason := f.SuppressionReason
			if reason == "" {
				reason = "suppressed by policy"
			}
			res.Suppressed = append(res.Suppressed, review.SuppressedFinding{Finding: rf, Reason: reason})
		} else {
			res.Findings = append(res.Findings, rf)
		}
	}
	// The change stack is recomputed from the stored snapshot and findings
	// with the shared deterministic function; it is not persisted, so the
	// export always reflects the exact stored facts. A stored snapshot
	// carries no local checkout root, so direct dependents are not_analysed.
	{
		counts := make(map[string]int, len(res.Findings))
		for _, f := range res.Findings {
			if len(f.Evidence) > 0 && f.Evidence[0].Path != "" {
				counts[f.Evidence[0].Path]++
			}
		}
		stack := changestack.Compute(r.Context(), changestack.Input{
			Parsed:            patch.Parse(snap.Patch),
			FindingCounts:     counts,
			Complete:          snap.Complete && run.State == review.StateCompleted,
			IncompleteReasons: append(append([]string(nil), snap.IncompleteReasons...), run.IncompleteReasons...),
			RepoRoot:          "",
		})
		res.ChangeStack = &stack
	}
	safeID := strings.Map(func(c rune) rune {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			return c
		}
		return '_'
	}, string(run.ID))

	s.metaMu.RLock()
	ver := s.meta.Version
	s.metaMu.RUnlock()

	switch format {
	case "sarif":
		raw, err := review.RenderSARIF(res, ver)
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("render sarif: %v", err)))
			return
		}
		w.Header().Set("Content-Type", "application/sarif+json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="diffotter-%s.sarif.json"`, safeID))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	case "markdown":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="diffotter-%s.md"`, safeID))
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, review.RenderMarkdown(res))
	case "json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="diffotter-%s.json"`, safeID))
		w.WriteHeader(http.StatusOK)
		_ = review.EncodeJSON(w, res)
	case "prompt":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="diffotter-%s-prompt.md"`, safeID))
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, review.RenderAgentPrompt(res, snap.Patch))
	case "handoff":
		bundle, err := handoff.Build(handoff.BuildInput{
			Repository: repo,
			Snapshot:   snap,
			Run:        run,
			Findings:   stored,
			Patch:      snap.Patch,
			Version:    ver,
		})
		if err != nil {
			switch {
			case errors.Is(err, handoff.ErrNoAcceptedFindings):
				writeProblem(w, InvalidInput(routeOf(r), "run has no accepted findings to hand off"))
			case errors.Is(err, handoff.ErrRunNotCurrent):
				writeProblem(w, Conflict(routeOf(r), fmt.Sprintf("run state %q is not completed", run.State)))
			case errors.Is(err, handoff.ErrSnapshotIncomplete):
				writeProblem(w, Conflict(routeOf(r), "snapshot is incomplete"))
			case errors.Is(err, handoff.ErrMissingHead):
				writeProblem(w, Conflict(routeOf(r), "snapshot has no exact head SHA"))
			case errors.Is(err, handoff.ErrBundleTooLarge), errors.Is(err, handoff.ErrTooManyFindings):
				writeProblem(w, InvalidInput(routeOf(r), err.Error()))
			default:
				writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("build handoff: %v", err)))
			}
			return
		}
		raw, err := handoff.Encode(bundle)
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("encode handoff: %v", err)))
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="diffotter-%s-handoff.json"`, safeID))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}
	event.Outcome = store.AuditOutcomeSuccess
}

func (s *Server) handleListDeliveries(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	var stored []*store.Delivery
	var err error
	if rr, ok := s.store.(store.RulesAndRuntimeStore); ok {
		stored, err = rr.ListDeliveriesMeta(r.Context(), 200)
	} else if dl, ok := s.store.(deliveryLister); ok {
		stored, err = dl.ListDeliveries(r.Context())
	} else {
		writeJSON(w, http.StatusOK, DeliveryList{Deliveries: []*DeliveryInfo{}, Count: 0})
		return
	}
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list deliveries: %v", err)))
		return
	}
	stateFilter := strings.TrimSpace(r.URL.Query().Get("workState"))
	// Newest first, capped at 50 rows; never expose raw webhook payload bodies.
	items := make([]*DeliveryInfo, 0, min(len(stored), 50))
	for _, d := range stored {
		if len(items) >= 50 {
			break
		}
		if stateFilter != "" && string(d.WorkState) != stateFilter {
			continue
		}
		items = append(items, &DeliveryInfo{
			ID:         string(d.ID),
			Event:      d.Event,
			DeliveryID: d.DeliveryID,
			WorkState:  string(d.WorkState),
			Attempts:   d.Attempts,
			LastError:  d.LastError,
			ClaimedAt:  d.ClaimedAt,
			CreatedAt:  d.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, DeliveryList{Deliveries: items, Count: len(items)})
}

func (s *Server) handleUpdateRepository(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	updater, ok := s.store.(repoPublishUpdater)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support updating repository settings"))
		return
	}
	owner := pathValue(r, "owner")
	name := pathValue(r, "repo")
	repo, err := s.store.FindRepository(r.Context(), owner, name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("repository %s/%s not found", owner, name)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get repository: %v", err)))
		return
	}
	if prob := s.checkRepoObject(r, workspace, repo, fmt.Sprintf("repository %s/%s not found", owner, name), fmt.Sprintf("caller lacks access to repository %s/%s", owner, name)); prob != nil {
		writeProblem(w, prob)
		return
	}
	event := s.newAuditEvent(r, "settings.repository.update", "repository", string(repo.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = repo.WorkspaceID
	event.Detail["setting"] = "publish_enabled"
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	var req RepositoryUpdateRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	updated, err := updater.SetRepositoryPublishEnabled(r.Context(), repo.ID, req.PublishEnabled)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("update repository: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.Detail["state"] = strconv.FormatBool(updated.PublishEnabled)
	writeJSON(w, http.StatusOK, toAPIRepository(updated))
}

func (s *Server) handlePublishRun(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support publishing"))
		return
	}
	run, _, repo, prob := s.authorizeRun(r, pathValue(r, "runId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	var req PublishRunRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	mode := strings.TrimSpace(req.Mode)
	if mode != "advisory_check" && mode != "review_comment" {
		writeProblem(w, InvalidInput(routeOf(r), "mode must be advisory_check or review_comment"))
		return
	}
	s.metaMu.RLock()
	globalEnabled := s.publishGloballyEnabled
	ghClient := s.forge
	s.metaMu.RUnlock()
	var outputPolicy *policy.OutputPolicy
	if strings.TrimSpace(req.PolicyJSON) != "" {
		parsedPolicy, parseErr := policy.Parse([]byte(req.PolicyJSON))
		if parseErr != nil {
			writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid policy JSON: %v", parseErr)))
			return
		}
		outputPolicy = parsedPolicy.Output
	} else {
		outputPolicy = publish.StoredOutput(r.Context(), s.store, repo, nil)
	}
	coordinator := publish.New(ws, ghClient)
	intent, err := coordinator.Publish(r.Context(), publish.Request{
		RunID:          run.ID,
		Mode:           mode,
		Actor:          s.actorName(r, strings.TrimSpace(req.Actor)),
		GlobalEnabled:  globalEnabled,
		ConfirmHeadSHA: strings.TrimSpace(req.ConfirmHeadSHA),
		Output:         outputPolicy,
		DashboardURL:   s.dashboardURL(),
	})
	if err != nil {
		switch {
		case intent != nil && (intent.State == store.PublishStatePending || intent.State == store.PublishStateUnknown):
			writeJSON(w, http.StatusAccepted, toAPIPublishIntent(intent))
		case errors.Is(err, forge.ErrPublishDisabled):
			writeProblem(w, Conflict(routeOf(r), "GitHub publishing is disabled (shadow mode): requires both global DIFFOTTER_PUBLISH_ENABLED=true and repository opt-in"))
		case errors.Is(err, publish.ErrPublisherUnavailable):
			writeProblem(w, Conflict(routeOf(r), "GitHub publisher client is not configured"))
		case errors.Is(err, publish.ErrNotPublishable), errors.Is(err, publish.ErrHeadMismatch):
			writeProblem(w, Conflict(routeOf(r), err.Error()))
		case errors.Is(err, forge.ErrMissingWritePermission), errors.Is(err, forge.ErrHeadSuperseded):
			writeProblem(w, Conflict(routeOf(r), err.Error()))
		default:
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("publish to github: %v", err)))
		}
		return
	}
	switch intent.State {
	case store.PublishStatePending, store.PublishStateUnknown:
		writeJSON(w, http.StatusAccepted, toAPIPublishIntent(intent))
	case store.PublishStatePublished:
		writeJSON(w, http.StatusCreated, toAPIPublishIntent(intent))
	default:
		writeProblem(w, Conflict(routeOf(r), fmt.Sprintf("publication state is %s", intent.State)))
	}
}

func (s *Server) handleLocalRefresh(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	s.metaMu.RLock()
	isLocal := s.meta.Mode == "local"
	s.metaMu.RUnlock()
	mem, ok := s.store.(*MemStore)
	if !ok || !isLocal {
		writeProblem(w, Conflict(routeOf(r), "local re-capture is available only in --local mode"))
		return
	}
	var req LocalRefreshRequest
	if r.ContentLength > 0 {
		if prob := decodeJSONBody(r, &req); prob != nil {
			writeProblem(w, prob)
			return
		}
	}
	mem.mu.RLock()
	mode := mem.localOpts.Mode
	baseRef := mem.localOpts.BaseRef
	mem.mu.RUnlock()
	if strings.TrimSpace(req.Mode) != "" {
		nextMode := snapshot.Mode(strings.TrimSpace(req.Mode))
		if !nextMode.Valid() {
			writeProblem(w, InvalidInput(routeOf(r), "mode must be working_tree, staged, or base"))
			return
		}
		mode = nextMode
	}
	if strings.TrimSpace(req.BaseRef) != "" {
		baseRef = strings.TrimSpace(req.BaseRef)
	}
	if mode == snapshot.ModeBase && strings.TrimSpace(baseRef) == "" {
		writeProblem(w, InvalidInput(routeOf(r), "baseRef is required when mode is base"))
		return
	}
	snap, run, err := mem.RefreshLocalWithOpts(mode, baseRef)
	if err != nil {
		if errors.Is(err, store.ErrInvalidInput) {
			writeProblem(w, InvalidInput(routeOf(r), err.Error()))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("refresh local checkout: %v", err)))
		return
	}
	s.metaMu.Lock()
	s.meta.LocalMode = string(mode)
	if mode == snapshot.ModeBase {
		s.meta.LocalBaseRef = baseRef
	} else {
		s.meta.LocalBaseRef = ""
	}
	s.metaMu.Unlock()
	writeJSON(w, http.StatusOK, LocalRefreshResponse{
		SnapshotID:  string(snap.ID),
		RunID:       string(run.ID),
		PatchDigest: snap.PatchDigest,
		Complete:    snap.Complete,
		Mode:        string(mode),
		BaseRef:     baseRef,
	})
}
