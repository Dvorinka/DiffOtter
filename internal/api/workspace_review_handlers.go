package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

type queuedFullRunCapable interface {
	ListQueuedFullRuns(ctx context.Context, limit int) ([]*store.Run, error)
}

func (s *Server) approvedLearnedPolicy(ctx context.Context, workspaceID, repoID store.ID) (*policy.Policy, string) {
	ws, ok := s.workspaceStore()
	if !ok {
		return nil, "built-in"
	}
	rules, err := ws.ListLearnedRules(ctx, workspaceID)
	if err != nil || len(rules) == 0 {
		return nil, "built-in"
	}
	var suppressions []policy.Suppression
	for _, lr := range rules {
		if lr.Status != store.LearnedRuleApproved {
			continue
		}
		if lr.RepositoryID != "" && lr.RepositoryID != repoID {
			continue
		}
		suppressions = append(suppressions, policy.Suppression{
			Category: lr.Category,
			Path:     lr.PathPattern,
			Reason:   fmt.Sprintf("learned rule %s: %s", lr.ID, lr.Reason),
		})
	}
	if len(suppressions) == 0 {
		return nil, "built-in"
	}
	return &policy.Policy{
		SchemaVersion: policy.SchemaVersion,
		Suppressions:  suppressions,
	}, "built-in+learned"
}

func (s *Server) handleCreateRun(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support creating runs"))
		return
	}
	snap, repo, prob := s.authorizeSnapshot(r, pathValue(r, "snapshotId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	var createReq struct {
		Mode string `json:"mode"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if prob := decodeJSONBody(r, &createReq); prob != nil {
			writeProblem(w, prob)
			return
		}
	}
	runMode := strings.ToLower(strings.TrimSpace(createReq.Mode))
	if runMode == "" {
		runMode = "quick_checks"
	}
	if runMode != "quick_checks" && runMode != "full" {
		writeProblem(w, InvalidInput(routeOf(r), "mode must be full or quick_checks"))
		return
	}
	effPolicy, effSource := s.approvedLearnedPolicy(r.Context(), repo.WorkspaceID, repo.ID)
	basis := "deterministic-local"
	costReason := "deterministic local rerun: no provider spend; infrastructure cost not attributed"
	if runMode == "full" {
		basis = "queued-full-review"
		costReason = "full review requested; provider spend recorded when the worker executes"
	}
	run := &store.Run{
		SnapshotID:     snap.ID,
		PolicyRevision: engine.PolicyRevisionFor(effPolicy),
		PolicySource:   effSource,
		Usage: &store.RunUsage{
			Basis:             basis,
			UsageKnown:        runMode == "quick_checks",
			CostKnown:         false,
			UnknownCostReason: costReason,
		},
		State:   review.StatePending,
		Verdict: review.VerdictUnknown,
	}
	if err := ws.CreateRun(r.Context(), run); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("create run: %v", err)))
		return
	}
	if runMode == "full" {
		// In full mode, invoke an inline rerun provider hook when present.
		// On non-Postgres stores (demo/local) with no background worker, run
		// deterministic analysis inline so the run never strands as pending.
		// On Postgres stores, leave the run pending with basis="queued-full-review"
		// for the worker to execute with the active provider chain.
		if s.rerunProviderFn != nil && snap.Complete {
			if err := s.rerunProviderFn(r.Context(), repo, snap, run, effPolicy, effSource); err != nil {
				writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("full review failed: %v", err)))
				return
			}
			if refreshed, err := ws.GetRun(r.Context(), run.ID); err == nil {
				run = refreshed
			}
		} else if _, isQueuedWorker := s.store.(queuedFullRunCapable); !isQueuedWorker && snap.Complete {
			result := runDeterministicOnSnapshot(r.Context(), snap, string(run.ID), effPolicy, effSource)
			findings := resultToStoreFindings(run.ID, result)
			if err := ws.CompleteRun(r.Context(), run.ID, result.State, result.Verdict, result.Coverage, result.IncompleteReasons, result.Unanchored, result.Docstrings, result.MergeRisk, result.PreMergeChecks, result.FinishingTouches, findings); err != nil {
				writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("complete full rerun: %v", err)))
				return
			}
			if refreshed, err := ws.GetRun(r.Context(), run.ID); err == nil {
				run = refreshed
			}
		}
		out, err := runToOutput(r.Context(), s.store, run)
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("build run: %v", err)))
			return
		}
		status := http.StatusAccepted
		if run.State != review.StatePending {
			status = http.StatusCreated
		}
		writeJSON(w, status, out)
		return
	}
	if snap.Complete {
		result := runDeterministicOnSnapshot(r.Context(), snap, string(run.ID), effPolicy, effSource)
		findings := resultToStoreFindings(run.ID, result)
		if err := ws.CompleteRun(r.Context(), run.ID, result.State, result.Verdict, result.Coverage, result.IncompleteReasons, result.Unanchored, result.Docstrings, result.MergeRisk, result.PreMergeChecks, result.FinishingTouches, findings); err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("complete rerun: %v", err)))
			return
		}
		if refreshed, err := ws.GetRun(r.Context(), run.ID); err == nil {
			run = refreshed
		}
	}
	out, err := runToOutput(r.Context(), s.store, run)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("build run: %v", err)))
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func runDeterministicOnSnapshot(ctx context.Context, snap *store.Snapshot, runID string, pol *policy.Policy, policySource string) review.Result {
	engineSnap := &snapshot.Snapshot{
		Source:      "github",
		Mode:        snap.Mode,
		Base:        snap.Base,
		Head:        snap.Head,
		PatchDigest: snap.PatchDigest,
		Complete:    snap.Complete,
		Patch:       snap.Patch,
	}
	if engineSnap.Mode == "" {
		engineSnap.Mode = snapshot.ModeBase
	}
	for _, f := range patch.Parse(snap.Patch) {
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
		engineSnap.Files = append(engineSnap.Files, snapshot.File{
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
	return engine.Run(ctx, engineSnap, engine.Options{
		RunID:            runID,
		Policy:           pol,
		PolicySource:     policySource,
		PRTitle:          snap.PRTitle,
		PRBody:           snap.PRBody,
		LinkedIssueCount: len(snap.IssueContext),
		HasPRMetadata:    snap.PullRequestNumber > 0,
	})
}

func binaryReason(binary bool) string {
	if binary {
		return "binary"
	}
	return ""
}

func resultToStoreFindings(runID store.ID, result review.Result) []*store.Finding {
	findings := make([]*store.Finding, 0, len(result.Findings)+len(result.Suppressed))
	for _, f := range result.Findings {
		findings = append(findings, &store.Finding{
			RunID:       runID,
			Severity:    f.Severity,
			Category:    f.Category,
			Message:     f.Message,
			Evidence:    f.Evidence,
			Suggestions: f.Suggestions,
			Disposition: store.DispositionOpen,
			Version:     1,
		})
	}
	for _, sf := range result.Suppressed {
		findings = append(findings, &store.Finding{
			RunID:             runID,
			Severity:          sf.Finding.Severity,
			Category:          sf.Finding.Category,
			Message:           sf.Finding.Message,
			Evidence:          sf.Finding.Evidence,
			Suggestions:       sf.Finding.Suggestions,
			Suppressed:        true,
			SuppressionReason: sf.Reason,
			Disposition:       store.DispositionOpen,
			Version:           1,
		})
	}
	return findings
}

func (s *Server) handleUpdateFindingDisposition(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support disposition updates"))
		return
	}
	f, run, snap, prob := s.authorizeFinding(r, pathValue(r, "findingId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	_ = run
	var event *store.AuditEvent
	if snap != nil {
		if repo, rerr := s.store.GetRepository(r.Context(), snap.RepositoryID); rerr == nil {
			event = s.newAuditEvent(r, "finding.triage", "finding", string(f.ID), store.AuditOutcomeFailure)
			event.WorkspaceID = repo.WorkspaceID
			event.Detail["repository"] = repo.FullName
			event.Detail["interface"] = "http"
			defer func() { s.recordAudit(r, event) }()
		}
	}
	var req struct {
		Disposition     string `json:"disposition"`
		Note            string `json:"note"`
		Actor           string `json:"actor"`
		ExpectedVersion int    `json:"expectedVersion"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	disposition := strings.TrimSpace(req.Disposition)
	if !store.ValidDisposition(disposition) {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("disposition %q must be open, accepted, dismissed, or resolved", disposition)))
		return
	}
	updated, err := ws.UpdateFindingDisposition(r.Context(), f.ID, req.ExpectedVersion, disposition, strings.TrimSpace(req.Note), s.actorName(r, strings.TrimSpace(req.Actor)))
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeProblem(w, Conflict(routeOf(r), err.Error()))
			return
		}
		if errors.Is(err, store.ErrInvalidInput) {
			writeProblem(w, InvalidInput(routeOf(r), err.Error()))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("update disposition: %v", err)))
		return
	}
	if event != nil {
		event.Outcome = store.AuditOutcomeSuccess
		event.Detail["state"] = disposition
	}
	writeJSON(w, http.StatusOK, toAPIFinding(updated))
}

func (s *Server) handleListFindingAudits(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeJSON(w, http.StatusOK, FindingAuditList{Audits: []*FindingAudit{}, Count: 0})
		return
	}
	f, _, _, prob := s.authorizeFinding(r, pathValue(r, "findingId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	stored, err := ws.ListFindingAudits(r.Context(), f.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list finding audits: %v", err)))
		return
	}
	audits := make([]*FindingAudit, 0, len(stored))
	for _, a := range stored {
		audits = append(audits, &FindingAudit{
			ID:                  string(a.ID),
			FindingID:           string(a.FindingID),
			Actor:               a.Actor,
			Verified:            a.ActorID != "",
			PreviousDisposition: a.PreviousDisposition,
			NewDisposition:      a.NewDisposition,
			Note:                a.Note,
			CreatedAt:           a.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, FindingAuditList{Audits: audits, Count: len(audits)})
}

func (s *Server) handleListFileReviews(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeJSON(w, http.StatusOK, FileReviewList{FileReviews: []*FileReview{}, Count: 0})
		return
	}
	snap, _, prob := s.authorizeSnapshot(r, pathValue(r, "snapshotId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	stored, err := ws.ListFileReviews(r.Context(), snap.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list file reviews: %v", err)))
		return
	}
	out := make([]*FileReview, 0, len(stored))
	for _, fr := range stored {
		out = append(out, &FileReview{
			ID:            string(fr.ID),
			SnapshotID:    string(fr.SnapshotID),
			Path:          fr.Path,
			ContentDigest: fr.ContentDigest,
			Reviewed:      fr.Reviewed,
			Reviewer:      fr.Reviewer,
			Verified:      fr.ActorID != "",
			ReviewedAt:    fr.ReviewedAt,
		})
	}
	writeJSON(w, http.StatusOK, FileReviewList{FileReviews: out, Count: len(out)})
}

func (s *Server) handleUpsertFileReview(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support file reviews"))
		return
	}
	snap, repo, prob := s.authorizeSnapshot(r, pathValue(r, "snapshotId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	var req struct {
		Path          string `json:"path"`
		ContentDigest string `json:"contentDigest"`
		Reviewed      bool   `json:"reviewed"`
		Reviewer      string `json:"reviewer"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	filePath := strings.TrimSpace(req.Path)
	if filePath == "" {
		writeProblem(w, InvalidInput(routeOf(r), "path is required"))
		return
	}
	saved, err := ws.UpsertFileReview(r.Context(), &store.FileReview{
		SnapshotID:    snap.ID,
		Path:          filePath,
		ContentDigest: strings.TrimSpace(req.ContentDigest),
		Reviewed:      req.Reviewed,
		Reviewer:      s.actorName(r, strings.TrimSpace(req.Reviewer)),
	})
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("upsert file review: %v", err)))
		return
	}
	event := s.newAuditEvent(r, "file.review", "snapshot", string(snap.ID), store.AuditOutcomeSuccess)
	event.WorkspaceID = repo.WorkspaceID
	event.Detail["repository"] = repo.FullName
	event.Detail["state"] = fmt.Sprintf("%t", saved.Reviewed)
	event.Detail["interface"] = "http"
	s.recordAudit(r, event)
	writeJSON(w, http.StatusOK, &FileReview{
		ID:            string(saved.ID),
		SnapshotID:    string(saved.SnapshotID),
		Path:          saved.Path,
		ContentDigest: saved.ContentDigest,
		Reviewed:      saved.Reviewed,
		Reviewer:      saved.Reviewer,
		Verified:      saved.ActorID != "",
		ReviewedAt:    saved.ReviewedAt,
	})
}

func toAPIReviewNote(n *store.ReviewNote) *ReviewNote {
	return &ReviewNote{
		ID:         string(n.ID),
		SnapshotID: string(n.SnapshotID),
		Path:       n.Path,
		Side:       Side(n.Side),
		StartLine:  n.StartLine,
		EndLine:    n.EndLine,
		Author:     n.Author,
		Verified:   n.ActorID != "",
		Body:       n.Body,
		Resolved:   n.Resolved,
		CreatedAt:  n.CreatedAt,
		UpdatedAt:  n.UpdatedAt,
	}
}

func (s *Server) handleListReviewNotes(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeJSON(w, http.StatusOK, ReviewNoteList{Notes: []*ReviewNote{}, Count: 0})
		return
	}
	snap, _, prob := s.authorizeSnapshot(r, pathValue(r, "snapshotId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	stored, err := ws.ListReviewNotes(r.Context(), snap.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list review notes: %v", err)))
		return
	}
	out := make([]*ReviewNote, 0, len(stored))
	for _, n := range stored {
		out = append(out, toAPIReviewNote(n))
	}
	writeJSON(w, http.StatusOK, ReviewNoteList{Notes: out, Count: len(out)})
}

func (s *Server) handleCreateReviewNote(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support review notes"))
		return
	}
	snap, repo, prob := s.authorizeSnapshot(r, pathValue(r, "snapshotId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	var req struct {
		Path      string `json:"path"`
		Side      string `json:"side"`
		StartLine int    `json:"startLine"`
		EndLine   int    `json:"endLine"`
		Author    string `json:"author"`
		Body      string `json:"body"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	side, ok := review.Side(strings.TrimSpace(req.Side)).Valid()
	if !ok {
		writeProblem(w, InvalidInput(routeOf(r), "side must be old or new"))
		return
	}
	filePath := strings.TrimSpace(req.Path)
	body := strings.TrimSpace(req.Body)
	if filePath == "" || body == "" || req.StartLine < 1 {
		writeProblem(w, InvalidInput(routeOf(r), "path, body, and startLine >= 1 are required"))
		return
	}
	endLine := req.EndLine
	if endLine < req.StartLine {
		endLine = req.StartLine
	}
	created, err := ws.CreateReviewNote(r.Context(), &store.ReviewNote{
		SnapshotID: snap.ID,
		Path:       filePath,
		Side:       side,
		StartLine:  req.StartLine,
		EndLine:    endLine,
		Author:     s.actorName(r, strings.TrimSpace(req.Author)),
		Body:       body,
	})
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("create review note: %v", err)))
		return
	}
	event := s.newAuditEvent(r, "note.create", "snapshot", string(snap.ID), store.AuditOutcomeSuccess)
	event.WorkspaceID = repo.WorkspaceID
	event.Detail["repository"] = repo.FullName
	event.Detail["state"] = "created"
	event.Detail["interface"] = "http"
	s.recordAudit(r, event)
	writeJSON(w, http.StatusCreated, toAPIReviewNote(created))
}

func (s *Server) handleUpdateReviewNote(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support review notes"))
		return
	}
	noteID := pathValue(r, "noteId")
	existing, err := ws.GetReviewNote(r.Context(), store.ID(noteID))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("note %q not found", noteID)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get note: %v", err)))
		return
	}
	_, repo, prob := s.authorizeSnapshot(r, string(existing.SnapshotID), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	var req struct {
		Body     *string `json:"body"`
		Resolved *bool   `json:"resolved"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	body := existing.Body
	if req.Body != nil && strings.TrimSpace(*req.Body) != "" {
		body = strings.TrimSpace(*req.Body)
	}
	resolved := existing.Resolved
	if req.Resolved != nil {
		resolved = *req.Resolved
	}
	updated, err := ws.UpdateReviewNote(r.Context(), existing.ID, body, resolved)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("update note: %v", err)))
		return
	}
	uevent := s.newAuditEvent(r, "note.update", "note", string(existing.ID), store.AuditOutcomeSuccess)
	uevent.WorkspaceID = repo.WorkspaceID
	uevent.Detail["repository"] = repo.FullName
	uevent.Detail["state"] = fmt.Sprintf("resolved=%t", resolved)
	uevent.Detail["interface"] = "http"
	s.recordAudit(r, uevent)
	writeJSON(w, http.StatusOK, toAPIReviewNote(updated))
}
