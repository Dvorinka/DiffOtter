package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/pilot"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func (s *Server) handleListAnalyzers(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	specs := engine.BuiltinAnalyzers()
	out := make([]AnalyzerInfo, 0, len(specs))
	for _, spec := range specs {
		out = append(out, AnalyzerInfo{
			ID:          spec.ID,
			Category:    spec.Category,
			Severity:    Severity(spec.Severity),
			Scope:       spec.Scope,
			Title:       spec.Title,
			Description: spec.Description,
		})
	}
	writeJSON(w, http.StatusOK, AnalyzerList{Analyzers: out, Count: len(out)})
}

func (s *Server) handleValidatePolicy(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	var req PolicyValidateRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	resp := PolicyValidateResponse{
		ProfileSource:     "built-in",
		FailOn:            "none",
		FailOnSource:      "built-in",
		MinSeverity:       "info",
		MinSeveritySource: "built-in",
		Suppressions:      []PolicyRuleInfo{},
		Errors:            []string{},
	}
	p, err := policy.Parse([]byte(req.PolicyJSON))
	if err != nil {
		var valErr *policy.ValidationError
		if errors.As(err, &valErr) {
			resp.Errors = append(resp.Errors, valErr.Problems...)
		} else {
			resp.Errors = append(resp.Errors, err.Error())
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp.Valid = true
	resp.PolicyRevision = engine.PolicyRevisionFor(p)
	resp.Profile = p.Profile
	if p.Profile != "" {
		resp.ProfileSource = "policy"
	}
	resp.FailOn = p.EffectiveFailOn()
	switch {
	case p.FailOn != "":
		resp.FailOnSource = "policy"
	case p.Profile != "" && resp.FailOn != "none":
		resp.FailOnSource = "profile"
	}
	resp.MinSeverity = p.EffectiveMinSeverity()
	switch {
	case p.MinSeverity != "":
		resp.MinSeveritySource = "policy"
	case p.Profile != "":
		resp.MinSeveritySource = "profile"
	}
	for _, rule := range p.Suppressions {
		resp.Suppressions = append(resp.Suppressions, PolicyRuleInfo{
			Category: rule.Category,
			Path:     rule.Path,
			Reason:   rule.Reason,
		})
	}
	if strings.TrimSpace(req.TestCategory) != "" {
		matchedRule, ok := p.Match(strings.TrimSpace(req.TestCategory), strings.TrimSpace(req.TestPath))
		resp.Match = &PolicyMatchResult{
			Matched:  ok,
			Category: strings.TrimSpace(req.TestCategory),
			Path:     strings.TrimSpace(req.TestPath),
			Reason:   matchedRule.Reason,
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func toAPILearnedRule(lr *store.LearnedRule) *LearnedRule {
	return &LearnedRule{
		ID:              string(lr.ID),
		WorkspaceID:     string(lr.WorkspaceID),
		RepositoryID:    string(lr.RepositoryID),
		Category:        lr.Category,
		PathPattern:     lr.PathPattern,
		Reason:          lr.Reason,
		Status:          lr.Status,
		SourceFindingID: string(lr.SourceFindingID),
		ProposedBy:      lr.ProposedBy,
		ReviewedBy:      lr.ReviewedBy,
		Verified:        lr.ActorID != "",
		CreatedAt:       lr.CreatedAt,
		UpdatedAt:       lr.UpdatedAt,
	}
}

func (s *Server) handleListLearnedRules(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	if workspace == "" {
		s.metaMu.RLock()
		defaultWS := s.meta.Workspace
		s.metaMu.RUnlock()
		workspace = s.resolveWorkspace(r.Context(), defaultWS)
	}
	if prob := s.requireWorkspaceScope(r, store.ID(workspace)); prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeJSON(w, http.StatusOK, LearnedRuleList{Rules: []*LearnedRule{}, Count: 0})
		return
	}
	stored, err := ws.ListLearnedRules(r.Context(), store.ID(workspace))
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list learned rules: %v", err)))
		return
	}
	out := make([]*LearnedRule, 0, len(stored))
	for _, lr := range stored {
		out = append(out, toAPILearnedRule(lr))
	}
	writeJSON(w, http.StatusOK, LearnedRuleList{Rules: out, Count: len(out)})
}

func (s *Server) handleCreateLearnedRule(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	if workspace == "" {
		s.metaMu.RLock()
		defaultWS := s.meta.Workspace
		s.metaMu.RUnlock()
		workspace = s.resolveWorkspace(r.Context(), defaultWS)
	}
	if prob := s.requireWorkspaceScope(r, store.ID(workspace)); prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support learned rules"))
		return
	}
	event := s.newAuditEvent(r, "settings.policy.create", "learned_rule", "", store.AuditOutcomeFailure)
	event.WorkspaceID = store.ID(workspace)
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	var req struct {
		RepositoryID    string `json:"repositoryId"`
		Category        string `json:"category"`
		PathPattern     string `json:"pathPattern"`
		Reason          string `json:"reason"`
		SourceFindingID string `json:"sourceFindingId"`
		ProposedBy      string `json:"proposedBy"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	cat := strings.TrimSpace(req.Category)
	reason := strings.TrimSpace(req.Reason)
	if cat == "" || reason == "" {
		writeProblem(w, InvalidInput(routeOf(r), "category and reason are required"))
		return
	}
	created, err := ws.CreateLearnedRule(r.Context(), &store.LearnedRule{
		WorkspaceID:     store.ID(workspace),
		RepositoryID:    store.ID(strings.TrimSpace(req.RepositoryID)),
		Category:        cat,
		PathPattern:     strings.TrimSpace(req.PathPattern),
		Reason:          reason,
		Status:          store.LearnedRuleProposed,
		SourceFindingID: store.ID(strings.TrimSpace(req.SourceFindingID)),
		ProposedBy:      s.actorName(r, strings.TrimSpace(req.ProposedBy)),
	})
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("create learned rule: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.TargetID = string(created.ID)
	writeJSON(w, http.StatusCreated, toAPILearnedRule(created))
}

func (s *Server) handleUpdateLearnedRule(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support learned rules"))
		return
	}
	ruleID := pathValue(r, "ruleId")
	existing, err := ws.GetLearnedRule(r.Context(), store.ID(ruleID))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("learned rule %q not found", ruleID)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get learned rule: %v", err)))
		return
	}
	if workspace != "" && string(existing.WorkspaceID) != workspace {
		if s.teamMode {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("learned rule %q not found", ruleID)))
		} else {
			writeProblem(w, Forbidden(routeOf(r), fmt.Sprintf("caller lacks access to learned rule %q", ruleID)))
		}
		return
	}
	if prob := s.requireWorkspaceScope(r, existing.WorkspaceID); prob != nil {
		writeProblem(w, prob)
		return
	}
	event := s.newAuditEvent(r, "settings.policy.update", "learned_rule", string(existing.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = existing.WorkspaceID
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	var req struct {
		Status     string `json:"status"`
		ReviewedBy string `json:"reviewedBy"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	status := strings.TrimSpace(req.Status)
	if !store.ValidLearnedRuleStatus(status) {
		writeProblem(w, InvalidInput(routeOf(r), "status must be proposed, approved, or revoked"))
		return
	}
	updated, err := ws.UpdateLearnedRuleStatus(r.Context(), existing.ID, status, s.actorName(r, strings.TrimSpace(req.ReviewedBy)))
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("update learned rule: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.Detail["state"] = updated.Status
	writeJSON(w, http.StatusOK, toAPILearnedRule(updated))
}

func (s *Server) handleExplainPolicy(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	var req PolicyExplainRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	resp := PolicyExplainResponse{
		Valid:                 true,
		ProfileSource:         "built-in",
		FailOn:                "none",
		FailOnSource:          "built-in",
		MinSeverity:           "info",
		MinSeveritySource:     "built-in",
		Layers:                []PolicyLayerSummaryDTO{},
		EffectiveSuppressions: []PolicyRuleProvDTO{},
		Errors:                []string{},
	}
	layers := make([]policy.PolicyLayer, 0, len(req.Layers))
	for i, input := range req.Layers {
		if strings.TrimSpace(input.PolicyJSON) == "" {
			continue
		}
		p, err := policy.Parse([]byte(input.PolicyJSON))
		if err != nil {
			resp.Valid = false
			resp.Errors = append(resp.Errors, fmt.Sprintf("layer[%d] (%s): %v", i, input.Scope, err))
			continue
		}
		layers = append(layers, policy.PolicyLayer{
			Scope:  input.Scope,
			Source: input.Source,
			Policy: p,
		})
	}
	if !resp.Valid {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	exp := policy.ResolveHierarchy(layers...)
	resp.EffectiveRevision = exp.EffectiveRevision
	resp.Profile = exp.Profile
	resp.ProfileSource = exp.ProfileSource
	resp.FailOn = exp.FailOn
	resp.FailOnSource = exp.FailOnSource
	resp.MinSeverity = exp.MinSeverity
	resp.MinSeveritySource = exp.MinSeveritySource
	for _, l := range exp.Layers {
		resp.Layers = append(resp.Layers, PolicyLayerSummaryDTO{
			Scope:            l.Scope,
			Source:           l.Source,
			Profile:          l.Profile,
			FailOn:           l.FailOn,
			MinSeverity:      l.MinSeverity,
			SuppressionCount: l.SuppressionCount,
			Revision:         l.Revision,
		})
	}
	for _, sr := range exp.EffectiveSuppressions {
		resp.EffectiveSuppressions = append(resp.EffectiveSuppressions, PolicyRuleProvDTO{
			Category: sr.Category,
			Path:     sr.Path,
			Reason:   sr.Reason,
			Scope:    sr.Scope,
			Source:   sr.Source,
		})
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePilotCompare(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	defer func() { _ = r.Body.Close() }()
	const maxPilotBodyBytes = 2 * 1024 * 1024
	var req PilotCompareRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, maxPilotBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid pilot compare JSON: %v", err)))
		return
	}
	named := make([]pilot.NamedLedger, 0, len(req.Ledgers))
	for _, l := range req.Ledgers {
		if strings.TrimSpace(l.Content) == "" {
			continue
		}
		named = append(named, pilot.NamedLedger{Name: l.Name, Content: l.Content})
	}
	report, err := pilot.CompareLedgers(named)
	if err != nil {
		writeProblem(w, InvalidInput(routeOf(r), err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, report)
}
