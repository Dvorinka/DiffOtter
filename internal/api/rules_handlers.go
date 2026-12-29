package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/rules"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func (s *Server) handleListRules(w http.ResponseWriter, r *http.Request) {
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
	custom := []*store.CustomRule{}
	stats := []*store.RuleStat{}
	if rr, ok := s.store.(store.RulesAndRuntimeStore); ok {
		if list, err := rr.ListCustomRules(r.Context(), workspace); err == nil {
			custom = list
		}
		if st, err := rr.ListRuleStats(r.Context(), workspace); err == nil {
			stats = st
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rules":   custom,
		"library": rules.BuiltinLibrary(),
		"stats":   stats,
	})
}

func (s *Server) handleCreateRule(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	rr, ok := s.store.(store.RulesAndRuntimeStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support custom rules"))
		return
	}
	if workspace == "" {
		s.metaMu.RLock()
		defaultWS := s.meta.Workspace
		s.metaMu.RUnlock()
		workspace = s.resolveWorkspace(r.Context(), defaultWS)
	}
	var req store.CustomRule
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	req.ID = ""
	req.WorkspaceID = workspace
	req.Title = strings.TrimSpace(req.Title)
	req.Instruction = strings.TrimSpace(req.Instruction)
	if req.Title == "" || req.Instruction == "" {
		writeProblem(w, InvalidInput(routeOf(r), "title and instruction are required"))
		return
	}
	if req.Mode == "" {
		req.Mode = "active"
	}
	if req.Mode != "active" && req.Mode != "shadow_only" && req.Mode != "paused" {
		writeProblem(w, InvalidInput(routeOf(r), "mode must be active, shadow_only, or paused"))
		return
	}
	if req.Severity == "" {
		req.Severity = "warning"
	}
	if req.Severity != "info" && req.Severity != "warning" && req.Severity != "error" {
		writeProblem(w, InvalidInput(routeOf(r), "severity must be info, warning, or error"))
		return
	}
	if req.Source == "" {
		req.Source = "custom"
	}
	if !req.Enabled && req.Mode == "active" {
		req.Enabled = true
	}
	if err := rr.SaveCustomRule(r.Context(), &req); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("save rule: %v", err)))
		return
	}
	writeJSON(w, http.StatusCreated, req)
}

func (s *Server) handleUpdateRule(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	rr, ok := s.store.(store.RulesAndRuntimeStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support custom rules"))
		return
	}
	id := pathValue(r, "ruleId")
	if workspace == "" {
		s.metaMu.RLock()
		defaultWS := s.meta.Workspace
		s.metaMu.RUnlock()
		workspace = s.resolveWorkspace(r.Context(), defaultWS)
	}
	list, err := rr.ListCustomRules(r.Context(), workspace)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list rules: %v", err)))
		return
	}
	var existing *store.CustomRule
	for _, cand := range list {
		if cand.ID == id {
			existing = cand
			break
		}
	}
	if existing == nil {
		writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("rule %q not found", id)))
		return
	}
	var req struct {
		Title        *string `json:"title,omitempty"`
		Category     *string `json:"category,omitempty"`
		Severity     *string `json:"severity,omitempty"`
		PathPattern  *string `json:"pathPattern,omitempty"`
		Instruction  *string `json:"instruction,omitempty"`
		Mode         *string `json:"mode,omitempty"`
		PausedReason *string `json:"pausedReason,omitempty"`
		Enabled      *bool   `json:"enabled,omitempty"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	if req.Title != nil {
		existing.Title = strings.TrimSpace(*req.Title)
	}
	if req.Category != nil {
		existing.Category = strings.TrimSpace(*req.Category)
	}
	if req.Severity != nil {
		sev := strings.TrimSpace(*req.Severity)
		if sev != "info" && sev != "warning" && sev != "error" {
			writeProblem(w, InvalidInput(routeOf(r), "severity must be info, warning, or error"))
			return
		}
		existing.Severity = sev
	}
	if req.PathPattern != nil {
		existing.PathPattern = strings.TrimSpace(*req.PathPattern)
	}
	if req.Instruction != nil {
		existing.Instruction = strings.TrimSpace(*req.Instruction)
	}
	if req.Mode != nil {
		mode := strings.TrimSpace(*req.Mode)
		if mode != "active" && mode != "shadow_only" && mode != "paused" {
			writeProblem(w, InvalidInput(routeOf(r), "mode must be active, shadow_only, or paused"))
			return
		}
		existing.Mode = mode
	}
	if req.PausedReason != nil {
		existing.PausedReason = strings.TrimSpace(*req.PausedReason)
	}
	if req.Enabled != nil {
		existing.Enabled = *req.Enabled
	}
	if err := rr.SaveCustomRule(r.Context(), existing); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("update rule: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, existing)
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	rr, ok := s.store.(store.RulesAndRuntimeStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support custom rules"))
		return
	}
	id := pathValue(r, "ruleId")
	if err := rr.DeleteCustomRule(r.Context(), id); err != nil {
		writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("rule %q not found", id)))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleImportGuidelineRules(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	var req struct {
		Files []struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		} `json:"files"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	candidates := []rules.ImportedCandidate{}
	for _, f := range req.Files {
		if strings.TrimSpace(f.Content) == "" {
			continue
		}
		// Limit content scanned per file so pasted guidelines remain bounded.
		content := f.Content
		if len(content) > 64*1024 {
			content = content[:64*1024]
		}
		candidates = append(candidates, rules.ParseGuidelineRules(f.Path, content)...)
		if len(candidates) >= 50 {
			candidates = candidates[:50]
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"candidates": candidates,
		"count":      len(candidates),
		"notice":     "Imported candidates are untrusted suggestions and stay inactive until you review and save them.",
	})
}
