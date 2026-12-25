package api

import (
	"net/http"

	"github.com/Dvorinka/DiffOtter/internal/autoconfig"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// localInspectionRoot returns the captured local checkout root when repository
// inspection is safe for this request: local mode only, loopback callers
// only. Demo, postgres, and team modes never read the filesystem, and no
// client-supplied path is ever accepted, so the endpoints cannot expose
// arbitrary filesystem reads.
func (s *Server) localInspectionRoot(r *http.Request) (string, *Problem) {
	s.metaMu.RLock()
	meta := s.meta
	s.metaMu.RUnlock()
	if meta.Mode != "local" || meta.LocalRoot == "" {
		return "", Conflict(routeOf(r), "repository inspection is only available in local mode (diffotter ui --local); demo, postgres, and team modes never read the filesystem")
	}
	if !isLoopbackRemote(r.RemoteAddr) {
		return "", Conflict(routeOf(r), "repository inspection is only available to loopback callers")
	}
	return meta.LocalRoot, nil
}

// handleGetPolicySuggestions serves the read-only suggestion preview for the
// local checkout. It never writes configuration.
func (s *Server) handleGetPolicySuggestions(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	root, prob := s.localInspectionRoot(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	report, err := autoconfig.Suggest(root, autoconfig.DefaultOptions())
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "inspect repository: "+err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, toAPIPolicySuggestions(report))
}

func toAPIPolicySuggestions(report *autoconfig.Report) PolicySuggestionsResponse {
	resp := PolicySuggestionsResponse{
		Available:                  true,
		SuggestedProfile:           report.SuggestedProfile,
		ProfileReason:              report.ProfileReason,
		Settings:                   []PolicySuggestionSetting{},
		Languages:                  []PolicyLanguageShare{},
		TestFrameworks:             []string{},
		CISystems:                  []string{},
		GuidelineFiles:             []PolicyGuidelineFile{},
		ExistingPolicyPath:         report.ExistingPolicyPath,
		ExistingPolicyError:        report.ExistingPolicyError,
		MergedPolicyJSON:           report.MergedPolicyJSON,
		NoOp:                       report.NoOp,
		EffectiveProfile:           report.Explanation.Profile,
		EffectiveProfileSource:     report.Explanation.ProfileSource,
		EffectiveFailOn:            report.Explanation.FailOn,
		EffectiveFailOnSource:      report.Explanation.FailOnSource,
		EffectiveMinSeverity:       report.Explanation.MinSeverity,
		EffectiveMinSeveritySource: report.Explanation.MinSeveritySource,
		Layers:                     []PolicyLayerSummaryDTO{},
	}
	obs := report.Observation
	resp.HasTests = obs.HasTests
	resp.HasCI = obs.HasCI
	resp.ScanTruncated = obs.ScanTruncated
	resp.GuidelineFilesSkipped = obs.GuidelineFilesSkipped
	resp.TestFrameworks = append(resp.TestFrameworks, obs.TestFrameworks...)
	resp.CISystems = append(resp.CISystems, obs.CISystems...)
	for _, l := range obs.Languages {
		resp.Languages = append(resp.Languages, PolicyLanguageShare{Language: l.Language, Files: l.Files})
	}
	for _, gf := range obs.GuidelineFiles {
		resp.GuidelineFiles = append(resp.GuidelineFiles, PolicyGuidelineFile{
			Path: gf.Path, Bytes: gf.Bytes, Status: gf.Status, Reason: gf.Reason, Digest: gf.Digest,
		})
	}
	for _, s := range report.Settings {
		resp.Settings = append(resp.Settings, PolicySuggestionSetting{
			Setting: s.Setting, Value: s.Value, Status: s.Status,
			ExistingValue: s.ExistingValue, Source: s.Source, Explanation: s.Explanation,
		})
	}
	for _, l := range report.Explanation.Layers {
		resp.Layers = append(resp.Layers, PolicyLayerSummaryDTO{
			Scope: l.Scope, Source: l.Source, Profile: l.Profile, FailOn: l.FailOn,
			MinSeverity: l.MinSeverity, SuppressionCount: l.SuppressionCount, Revision: l.Revision,
		})
	}
	return resp
}

// handleApplyPolicySuggestions writes the merged policy to the local
// checkout's .diffotter.json after explicit confirmation, validation, and an
// atomic write. It records an audit event for every apply attempt.
func (s *Server) handleApplyPolicySuggestions(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	root, prob := s.localInspectionRoot(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	event := s.newAuditEvent(r, "settings.policy.apply", "policy", ".diffotter.json", store.AuditOutcomeFailure)
	event.WorkspaceID = store.ID(workspace)
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()

	var req PolicySuggestionsApplyRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		event.Detail["reason"] = "invalid_request"
		writeProblem(w, prob)
		return
	}
	if !req.Confirm {
		event.Detail["reason"] = "confirmation_required"
		writeProblem(w, InvalidInput(routeOf(r), "apply requires explicit confirmation: send {\"confirm\":true}"))
		return
	}
	report, err := autoconfig.Suggest(root, autoconfig.DefaultOptions())
	if err != nil {
		event.Detail["reason"] = "inspection_failed"
		writeProblem(w, internalServerError(routeOf(r), "inspect repository: "+err.Error()))
		return
	}
	rel, revision, err := autoconfig.Apply(root, report)
	if err != nil {
		event.Detail["reason"] = "apply_refused"
		writeProblem(w, Conflict(routeOf(r), "apply refused: "+err.Error()))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.Detail["revision"] = revision
	writeJSON(w, http.StatusOK, PolicySuggestionsApplyResponse{
		Applied:          true,
		NoOp:             false,
		PolicyPath:       rel,
		PolicyRevision:   revision,
		MergedPolicyJSON: report.MergedPolicyJSON,
	})
}
