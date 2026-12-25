package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/prereview"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// storedRunFacts builds the deterministic evaluation facts for one stored
// run from its snapshot, state, coverage and findings. PR metadata comes
// from the stored snapshot; the PR body is not persisted, so body-dependent
// facts stay empty rather than fabricated.
func (s *Server) storedRunFacts(r *http.Request, run *store.Run, snap *store.Snapshot) (prereview.Facts, error) {
	stored, err := s.store.ListFindings(r.Context(), run.ID)
	if err != nil {
		return prereview.Facts{}, err
	}
	findings := make([]review.Finding, 0, len(stored))
	for _, f := range stored {
		if f.Suppressed {
			continue
		}
		findings = append(findings, review.Finding{
			ID:       string(f.ID),
			Severity: f.Severity,
			Category: f.Category,
			Message:  f.Message,
			Evidence: f.Evidence,
		})
	}
	var coverage review.Coverage
	if run.Coverage != nil {
		coverage = *run.Coverage
	}
	return prereview.FactsFromParts(
		snap.Patch, snap.Complete, snap.IncompleteReasons,
		run.State, coverage, findings, run.IncompleteReasons,
		snap.PRTitle, snap.PRBody, len(snap.IssueContext), snap.PullRequestNumber > 0,
	), nil
}

// decodeOptionalJSONBody decodes a bounded optional JSON body. An empty body
// leaves dst untouched; unknown fields are rejected.
func decodeOptionalJSONBody(r *http.Request, dst any) *Problem {
	defer func() { _ = r.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxAPIRequestBytes+1))
	if err != nil {
		return InvalidInput(routeOf(r), fmt.Sprintf("read body: %v", err))
	}
	if len(raw) > maxAPIRequestBytes {
		return InvalidInput(routeOf(r), fmt.Sprintf("body exceeds %d bytes", maxAPIRequestBytes))
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return InvalidInput(routeOf(r), fmt.Sprintf("invalid JSON body: %v", err))
	}
	return nil
}

// handleRerunChecks recomputes the deterministic merge risk and configured
// pre-merge checks for one stored run from stored snapshot and run facts.
// An optional validated policyJson body supplies the pre-merge checks
// configuration; when absent no checks are configured. It never publishes,
// merges or executes anything.
func (s *Server) handleRerunChecks(w http.ResponseWriter, r *http.Request) {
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
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, Conflict(routeOf(r), "check rerun requires a workspace store"))
		return
	}
	event := s.newAuditEvent(r, "checks.rerun", "run", string(run.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = repo.WorkspaceID
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()

	var req ChecksRerunRequest
	if prob := decodeOptionalJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	var checksPolicy *policy.PreMergeChecksPolicy
	if strings.TrimSpace(req.PolicyJson) != "" {
		parsed, err := policy.Parse([]byte(req.PolicyJson))
		if err != nil {
			writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid policyJson: %v", err)))
			return
		}
		checksPolicy = parsed.PreMergeChecks
	}
	facts, err := s.storedRunFacts(r, run, snap)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list findings: %v", err)))
		return
	}
	risk := prereview.EvaluateRisk(facts)
	checks := prereview.EvaluateChecks(checksPolicy, facts)
	if err := ws.UpdateRunPreReview(r.Context(), run.ID, &risk, checks); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("run %q not found", run.ID)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("update run prereview: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	updated, err := s.store.GetRun(r.Context(), run.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get run: %v", err)))
		return
	}
	runOut, err := runToOutput(r.Context(), s.store, updated)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("build run: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, ChecksRerunResponse{
		Run:            runOut,
		MergeRisk:      runOut.MergeRisk,
		PreMergeChecks: runOut.PreMergeChecks,
	})
}

// handleIgnoreCheck records a durable ignore for one stored pre-merge check
// result with the verified actor from the auth context. The reason is
// required and bounded; the check must exist in the stored results. An
// ignored check keeps its original status and is never converted to pass.
func (s *Server) handleIgnoreCheck(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	run, _, repo, prob := s.authorizeRun(r, pathValue(r, "runId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, Conflict(routeOf(r), "check ignore requires a workspace store"))
		return
	}
	checkID := strings.TrimSpace(pathValue(r, "checkId"))
	event := s.newAuditEvent(r, "checks.ignore", "run", string(run.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = repo.WorkspaceID
	event.Detail["interface"] = "http"
	event.Detail["checkId"] = checkID
	defer func() { s.recordAudit(r, event) }()

	var req CheckIgnoreRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		writeProblem(w, InvalidInput(routeOf(r), "reason is required"))
		return
	}
	if len(reason) > review.MaxPreMergeIgnoreReasonBytes {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("reason exceeds %d bytes", review.MaxPreMergeIgnoreReasonBytes)))
		return
	}
	found := false
	for _, c := range run.PreMergeChecks {
		if c.ID == checkID {
			found = true
			break
		}
	}
	if !found {
		writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("check %q not found in the stored results for run %q", checkID, run.ID)))
		return
	}
	// The actor is the verified principal from the auth context, never a
	// request-body value.
	actorName := "operator"
	var actorID store.ID
	if caller := callerFromContext(r.Context()); caller != nil {
		actorName = caller.Name
		actorID = store.ID(caller.ID)
	}
	ctx := r.Context()
	if actorID != "" {
		ctx = store.WithActorID(ctx, actorID)
	}
	ignore := &store.PreMergeCheckIgnore{
		RunID:   run.ID,
		CheckID: checkID,
		Actor:   actorName,
		Reason:  reason,
	}
	if _, err := ws.IgnorePreMergeCheck(ctx, ignore); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("run %q not found", run.ID)))
			return
		}
		if errors.Is(err, store.ErrInvalidInput) {
			writeProblem(w, InvalidInput(routeOf(r), "invalid ignore request"))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("ignore check: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	updated, err := s.store.GetRun(r.Context(), run.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get run: %v", err)))
		return
	}
	checks := toAPIPreMergeChecks(r.Context(), s.store, updated)
	var ignored *PreMergeCheckResult
	for i := range checks {
		if checks[i].ID == checkID {
			ignored = &checks[i]
			break
		}
	}
	writeJSON(w, http.StatusOK, CheckIgnoreResponse{
		Check:          ignored,
		PreMergeChecks: checks,
	})
}
