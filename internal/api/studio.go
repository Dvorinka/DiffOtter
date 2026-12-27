package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// R30-18 review settings studio. The studio reads and writes persistent
// scoped review policy overrides (migration 0027) and explains the effective
// policy with per-setting sources. Precedence follows the shared hierarchy
// semantics: built-in -> operator -> workspace override -> repository
// override -> learned rules. No secrets are ever rendered back; connected
// tools are redacted status only.

// StudioWorkspaceInfo identifies the workspace in a studio response.
type StudioWorkspaceInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// StudioRepositoryInfo identifies the repository scope in a studio response.
type StudioRepositoryInfo struct {
	Owner    string `json:"owner"`
	Name     string `json:"name"`
	FullName string `json:"fullName"`
}

// StudioLayerSummary records one layer's contribution to the effective policy.
type StudioLayerSummary struct {
	Scope            string `json:"scope"`
	Source           string `json:"source"`
	Profile          string `json:"profile,omitempty"`
	FailOn           string `json:"failOn,omitempty"`
	MinSeverity      string `json:"minSeverity,omitempty"`
	SuppressionCount int    `json:"suppressionCount"`
	Revision         string `json:"revision"`
}

// StudioSuppression carries one active suppression with its provenance.
type StudioSuppression struct {
	Category string `json:"category"`
	Path     string `json:"path,omitempty"`
	Reason   string `json:"reason"`
	Scope    string `json:"scope"`
	Source   string `json:"source"`
}

// StudioEffectiveSettings is the resolved effective review policy with
// per-setting sources. Whole-block sections carry the winning layer's block.
type StudioEffectiveSettings struct {
	Profile           string                         `json:"profile"`
	ProfileSource     string                         `json:"profileSource"`
	FailOn            string                         `json:"failOn"`
	FailOnSource      string                         `json:"failOnSource"`
	MinSeverity       string                         `json:"minSeverity"`
	MinSeveritySource string                         `json:"minSeveritySource"`
	Output            *policy.OutputPolicy           `json:"output,omitempty"`
	PreMergeChecks    *policy.PreMergeChecksPolicy   `json:"preMergeChecks,omitempty"`
	FinishingTouches  *policy.FinishingTouchesPolicy `json:"finishingTouches,omitempty"`
	Docstrings        *policy.DocstringsPolicy       `json:"docstrings,omitempty"`
	Suggestions       *policy.SuggestionsPolicy      `json:"suggestions,omitempty"`
	Revision          string                         `json:"revision"`
}

// StudioOverrideInfo describes one stored override without any secret content.
type StudioOverrideInfo struct {
	Scope      string          `json:"scope"`
	Repository string          `json:"repository,omitempty"`
	Policy     json.RawMessage `json:"policy"`
	Revision   string          `json:"revision"`
	UpdatedBy  string          `json:"updatedBy"`
	UpdatedAt  string          `json:"updatedAt"`
}

// StudioOverrideSummary is the visible summary of one repository override.
type StudioOverrideSummary struct {
	Repository string `json:"repository"`
	Revision   string `json:"revision"`
	UpdatedBy  string `json:"updatedBy"`
	UpdatedAt  string `json:"updatedAt"`
}

// StudioRetentionInfo reports the workspace retention setting and the
// effective window (existing workspace retention behavior, default 30 days).
type StudioRetentionInfo struct {
	RetentionDays *int   `json:"retentionDays"`
	DefaultDays   int    `json:"defaultDays"`
	EffectiveDays int    `json:"effectiveDays"`
	Source        string `json:"source"`
}

// StudioParcelotStatus is the redacted Parcelot bridge status. Token values
// are never returned, only whether one is set.
type StudioParcelotStatus struct {
	Configured bool   `json:"configured"`
	Project    string `json:"project,omitempty"`
	File       string `json:"file,omitempty"`
	TokenSet   bool   `json:"tokenSet"`
}

// StudioOutboxDestination is one redacted outbox destination (id and events
// only; URL and secret are never rendered).
type StudioOutboxDestination struct {
	ID     string   `json:"id"`
	Events []string `json:"events"`
}

// StudioOutboxStatus is the redacted signed outbound webhook outbox status.
type StudioOutboxStatus struct {
	Configured   bool                      `json:"configured"`
	Destinations []StudioOutboxDestination `json:"destinations"`
	Count        int                       `json:"count"`
	SecretSet    bool                      `json:"secretSet"`
}

// StudioConnectedTools carries redacted connected-tool status with an explicit
// environment/config management note. It never contains secret values.
type StudioConnectedTools struct {
	Parcelot StudioParcelotStatus `json:"parcelot"`
	Outbox   StudioOutboxStatus   `json:"outbox"`
	Note     string               `json:"note"`
}

// StudioSettingsResponse is returned by GET /v1/settings/studio.
type StudioSettingsResponse struct {
	SchemaVersion       int                     `json:"schemaVersion"`
	Workspace           StudioWorkspaceInfo     `json:"workspace"`
	Repository          *StudioRepositoryInfo   `json:"repository,omitempty"`
	Scope               string                  `json:"scope"`
	Effective           StudioEffectiveSettings `json:"effective"`
	Layers              []StudioLayerSummary    `json:"layers"`
	Suppressions        []StudioSuppression     `json:"suppressions"`
	WorkspaceOverride   *StudioOverrideInfo     `json:"workspaceOverride,omitempty"`
	RepositoryOverride  *StudioOverrideInfo     `json:"repositoryOverride,omitempty"`
	RepositoryOverrides []StudioOverrideSummary `json:"repositoryOverrides"`
	Retention           StudioRetentionInfo     `json:"retention"`
	ConnectedTools      StudioConnectedTools    `json:"connectedTools"`
}

// StudioOverrideRequest is accepted by PUT /v1/settings/studio.
type StudioOverrideRequest struct {
	Workspace  string `json:"workspace"`
	Repository string `json:"repository,omitempty"`
	PolicyJson string `json:"policyJson"`
}

// StudioOverrideResponse is returned by PUT /v1/settings/studio.
type StudioOverrideResponse struct {
	Override  StudioOverrideInfo      `json:"override"`
	Effective StudioEffectiveSettings `json:"effective"`
}

// StudioDeleteResponse is returned by DELETE /v1/settings/studio.
type StudioDeleteResponse struct {
	Deleted    bool   `json:"deleted"`
	Scope      string `json:"scope"`
	Workspace  string `json:"workspace"`
	Repository string `json:"repository,omitempty"`
}

// StudioPreviewRequest is accepted by POST /v1/settings/studio/preview.
type StudioPreviewRequest struct {
	Workspace  string `json:"workspace"`
	Repository string `json:"repository,omitempty"`
	PolicyJson string `json:"policyJson"`
	RunID      string `json:"runId,omitempty"`
	// Example renders an invented review (findings, clean or partial) when no
	// run is selected.
	Example string `json:"example,omitempty"`
}

// StudioPreviewResponse is returned by POST /v1/settings/studio/preview. The
// body is rendered by the shared deterministic publish renderer, byte-identical
// to a publish preview for the same run and effective output policy. When no
// accessible run is selected the response states previewAvailable=false with an
// explicit reason and never fabricates a body.
type StudioPreviewResponse struct {
	PreviewAvailable bool                    `json:"previewAvailable"`
	Reason           string                  `json:"reason,omitempty"`
	RunID            string                  `json:"runId,omitempty"`
	Body             string                  `json:"body,omitempty"`
	InlineComment    string                  `json:"inlineComment,omitempty"`
	PolicyRevision   string                  `json:"policyRevision"`
	Effective        StudioEffectiveSettings `json:"effective"`
	Layers           []StudioLayerSummary    `json:"layers"`
}

// studioScope is one resolved workspace (and optional repository) scope.
type studioScope struct {
	workspace  *store.Workspace
	repository *store.Repository
}

func (sc *studioScope) scopeName() string {
	if sc.repository != nil {
		return "repository"
	}
	return "workspace"
}

func (sc *studioScope) repositoryName() string {
	if sc.repository == nil {
		return ""
	}
	return sc.repository.FullName
}

// splitOwnerRepo splits an owner/repo reference, rejecting anything else.
func splitOwnerRepo(raw string) (owner, name string, ok bool) {
	parts := strings.Split(strings.TrimSpace(raw), "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", "", false
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), true
}

// studioActor returns the verified actor name from the auth context only.
func (s *Server) studioActor(r *http.Request) string {
	if c := callerFromContext(r.Context()); c != nil {
		return c.Name
	}
	return "operator"
}

// resolveStudioScope resolves the workspace and optional owner/repo repository
// and enforces team-mode scoping for the route capability: a repository scope
// requires the capability on that repository (404 when out of scope), a
// workspace scope requires a workspace-wide membership.
func (s *Server) resolveStudioScope(r *http.Request, workspaceRaw, repositoryRaw string) (*studioScope, *Problem) {
	contextWorkspace, prob := s.authRequired(r)
	if prob != nil {
		return nil, prob
	}
	displayWS := strings.TrimSpace(workspaceRaw)
	if displayWS == "" {
		displayWS = strings.TrimSpace(r.URL.Query().Get("workspace"))
	}
	if displayWS == "" {
		s.metaMu.RLock()
		displayWS = s.meta.Workspace
		s.metaMu.RUnlock()
	}
	// An explicit workspace reference (body or query) wins over the auth
	// context workspace; team scope checks below still enforce membership.
	workspaceID := contextWorkspace
	if displayWS != "" {
		if resolved := s.resolveWorkspace(r.Context(), displayWS); resolved != "" {
			workspaceID = resolved
		}
	}
	if workspaceID == "" {
		return nil, InvalidInput(routeOf(r), "workspace is required")
	}
	finder, ok := s.store.(workspaceFinder)
	if !ok {
		return nil, internalServerError(routeOf(r), "configured store does not support workspace lookup")
	}
	ws, err := finder.FindWorkspace(r.Context(), workspaceID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, NotFound(routeOf(r), fmt.Sprintf("workspace %q not found", workspaceID))
		}
		return nil, internalServerError(routeOf(r), "find workspace failed")
	}
	scope := &studioScope{workspace: ws}
	repoRaw := strings.TrimSpace(repositoryRaw)
	if repoRaw == "" {
		repoRaw = strings.TrimSpace(r.URL.Query().Get("repository"))
	}
	if repoRaw == "" {
		if prob := s.requireWorkspaceScope(r, ws.ID); prob != nil {
			return nil, prob
		}
		return scope, nil
	}
	owner, name, ok := splitOwnerRepo(repoRaw)
	if !ok {
		return nil, InvalidInput(routeOf(r), "repository must be owner/repo")
	}
	repo, err := s.store.FindRepository(r.Context(), owner, name)
	if err != nil || repo == nil || repo.WorkspaceID != ws.ID {
		return nil, NotFound(routeOf(r), "repository not found")
	}
	if prob := s.checkRepoObject(r, string(ws.ID), repo, "repository not found", "repository out of scope"); prob != nil {
		return nil, prob
	}
	scope.repository = repo
	return scope, nil
}

// studioOverrideStore returns the policy override persistence surface.
func (s *Server) studioOverrideStore() (store.PolicyOverrideStore, bool) {
	pos, ok := s.store.(store.PolicyOverrideStore)
	return pos, ok
}

// loadStoredOverride reads and strictly parses one stored override. Corrupt
// rows (writes are validated strictly) are reported as absent.
func loadStoredOverride(pos store.PolicyOverrideStore, ctx context.Context, workspaceID, repositoryID store.ID) (*store.PolicyOverride, *policy.Policy) {
	o, err := pos.GetPolicyOverride(ctx, workspaceID, repositoryID)
	if err != nil || o == nil {
		return nil, nil
	}
	p, perr := policy.Parse(o.Policy)
	if perr != nil {
		return nil, nil
	}
	return o, p
}

// studioLayers builds the hierarchy layers for one scope: stored workspace
// override, stored repository override, then an optional draft applied at the
// requested scope (the draft replaces the stored override at that scope).
func studioLayers(pos store.PolicyOverrideStore, ctx context.Context, scope *studioScope, draft *policy.Policy) []policy.PolicyLayer {
	var layers []policy.PolicyLayer
	if _, wsPolicy := loadStoredOverride(pos, ctx, scope.workspace.ID, ""); wsPolicy != nil {
		layers = append(layers, policy.PolicyLayer{Scope: "workspace", Source: "override", Policy: wsPolicy})
	}
	if scope.repository != nil {
		if draft != nil {
			layers = append(layers, policy.PolicyLayer{Scope: "repository", Source: "override-draft", Policy: draft})
		} else if _, repoPolicy := loadStoredOverride(pos, ctx, scope.workspace.ID, scope.repository.ID); repoPolicy != nil {
			layers = append(layers, policy.PolicyLayer{Scope: "repository", Source: "override", Policy: repoPolicy})
		}
	} else if draft != nil {
		layers = append(layers, policy.PolicyLayer{Scope: "workspace", Source: "override-draft", Policy: draft})
	}
	return layers
}

func toStudioEffective(expl policy.PolicyExplanation) StudioEffectiveSettings {
	eff := expl.EffectivePolicy
	return StudioEffectiveSettings{
		Profile:           expl.Profile,
		ProfileSource:     expl.ProfileSource,
		FailOn:            expl.FailOn,
		FailOnSource:      expl.FailOnSource,
		MinSeverity:       expl.MinSeverity,
		MinSeveritySource: expl.MinSeveritySource,
		Output:            eff.Output,
		PreMergeChecks:    eff.PreMergeChecks,
		FinishingTouches:  eff.FinishingTouches,
		Docstrings:        eff.Docstrings,
		Suggestions:       eff.Suggestions,
		Revision:          expl.EffectiveRevision,
	}
}

func toStudioLayers(summaries []policy.LayerSummary) []StudioLayerSummary {
	out := make([]StudioLayerSummary, 0, len(summaries))
	for _, l := range summaries {
		out = append(out, StudioLayerSummary{
			Scope:            l.Scope,
			Source:           l.Source,
			Profile:          l.Profile,
			FailOn:           l.FailOn,
			MinSeverity:      l.MinSeverity,
			SuppressionCount: l.SuppressionCount,
			Revision:         l.Revision,
		})
	}
	return out
}

func toStudioSuppressions(suppressions []policy.AttributedSuppression) []StudioSuppression {
	out := make([]StudioSuppression, 0, len(suppressions))
	for _, s := range suppressions {
		out = append(out, StudioSuppression{
			Category: s.Category,
			Path:     s.Path,
			Reason:   s.Reason,
			Scope:    s.Scope,
			Source:   s.Source,
		})
	}
	return out
}

func toStudioOverrideInfo(o *store.PolicyOverride, p *policy.Policy, repositoryName string) *StudioOverrideInfo {
	if o == nil || p == nil {
		return nil
	}
	return &StudioOverrideInfo{
		Scope:      o.Scope(),
		Repository: repositoryName,
		Policy:     o.Policy,
		Revision:   p.Revision(),
		UpdatedBy:  o.UpdatedBy,
		UpdatedAt:  o.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

// studioConnectedTools builds the redacted connected-tools status from the
// effective operator configuration (env over file). Secret values are never
// read into the response; only presence booleans, destination ids and events.
func (s *Server) studioConnectedTools() StudioConnectedTools {
	tools := StudioConnectedTools{
		Outbox: StudioOutboxStatus{Destinations: []StudioOutboxDestination{}},
		Note:   "Connected tools are managed through environment variables and the operator config file (Setup page); the studio shows redacted status only and never renders secret values.",
	}
	cfg, err := configstore.Read(s.setupConfigPath())
	if err != nil {
		return tools
	}
	eff := configstore.ResolveEnv(cfg)
	parcelotConfigured := strings.TrimSpace(eff.ParcelotURL) != "" || strings.TrimSpace(eff.ParcelotFile) != ""
	tools.Parcelot = StudioParcelotStatus{
		Configured: parcelotConfigured,
		TokenSet:   strings.TrimSpace(eff.ParcelotToken) != "",
	}
	if parcelotConfigured {
		tools.Parcelot.Project = eff.ParcelotProject
		if f := strings.TrimSpace(eff.ParcelotFile); f != "" {
			// Only the basename is shown; full local paths never leave the host.
			tools.Parcelot.File = path.Base(f)
		}
	}
	dests := eff.OutboxDestinations
	tools.Outbox.Configured = len(dests) > 0
	tools.Outbox.Count = len(dests)
	for _, d := range dests {
		events := append([]string(nil), d.Events...)
		tools.Outbox.Destinations = append(tools.Outbox.Destinations, StudioOutboxDestination{ID: d.ID, Events: events})
		if strings.TrimSpace(d.Secret) != "" {
			tools.Outbox.SecretSet = true
		}
	}
	return tools
}

func toStudioRetention(ws *store.Workspace) StudioRetentionInfo {
	info := StudioRetentionInfo{
		DefaultDays:   store.DefaultRetentionDays,
		EffectiveDays: store.DefaultRetentionDays,
		Source:        "global-default",
	}
	if ws.RetentionDays != nil {
		days := *ws.RetentionDays
		info.RetentionDays = &days
		info.EffectiveDays = days
		info.Source = "workspace"
	}
	return info
}

// handleGetStudio serves GET /v1/settings/studio (read capability).
func (s *Server) handleGetStudio(w http.ResponseWriter, r *http.Request) {
	scope, prob := s.resolveStudioScope(r, "", "")
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	pos, ok := s.studioOverrideStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support policy overrides"))
		return
	}
	ctx := r.Context()
	layers := studioLayers(pos, ctx, scope, nil)
	expl := policy.ResolveHierarchy(layers...)
	resp := StudioSettingsResponse{
		SchemaVersion:  policy.SchemaVersion,
		Workspace:      StudioWorkspaceInfo{ID: string(scope.workspace.ID), Name: scope.workspace.Name},
		Scope:          scope.scopeName(),
		Effective:      toStudioEffective(expl),
		Layers:         toStudioLayers(expl.Layers),
		Suppressions:   toStudioSuppressions(expl.EffectiveSuppressions),
		Retention:      toStudioRetention(scope.workspace),
		ConnectedTools: s.studioConnectedTools(),
	}
	if scope.repository != nil {
		resp.Repository = &StudioRepositoryInfo{
			Owner:    scope.repository.Owner,
			Name:     scope.repository.Name,
			FullName: scope.repository.FullName,
		}
	}
	if wsOverride, wsPolicy := loadStoredOverride(pos, ctx, scope.workspace.ID, ""); wsOverride != nil {
		resp.WorkspaceOverride = toStudioOverrideInfo(wsOverride, wsPolicy, "")
	}
	if scope.repository != nil {
		if repoOverride, repoPolicy := loadStoredOverride(pos, ctx, scope.workspace.ID, scope.repository.ID); repoOverride != nil {
			resp.RepositoryOverride = toStudioOverrideInfo(repoOverride, repoPolicy, scope.repository.FullName)
		}
	}
	// Visible repository override summaries for the workspace. In team mode
	// only repositories the caller can read are listed.
	overrides, err := pos.ListPolicyOverrides(ctx, scope.workspace.ID)
	if err == nil {
		for _, o := range overrides {
			if o.RepositoryID == "" {
				continue
			}
			repo, rerr := s.store.GetRepository(ctx, o.RepositoryID)
			if rerr != nil || repo == nil || repo.WorkspaceID != scope.workspace.ID {
				continue
			}
			if s.teamMode {
				c := callerFromContext(ctx)
				if c == nil || !c.allows(capabilityRead, repo.WorkspaceID, repo.ID) {
					continue
				}
			}
			p, perr := policy.Parse(o.Policy)
			if perr != nil {
				continue
			}
			resp.RepositoryOverrides = append(resp.RepositoryOverrides, StudioOverrideSummary{
				Repository: repo.FullName,
				Revision:   p.Revision(),
				UpdatedBy:  o.UpdatedBy,
				UpdatedAt:  o.UpdatedAt.UTC().Format(time.RFC3339),
			})
		}
	}
	if resp.RepositoryOverrides == nil {
		resp.RepositoryOverrides = []StudioOverrideSummary{}
	}
	writeJSON(w, http.StatusOK, resp)
}

// parseStudioPolicy strictly parses and bounds one draft policy document.
func parseStudioPolicy(r *http.Request, raw string) (*policy.Policy, *Problem) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, InvalidInput(routeOf(r), "policyJson is required")
	}
	if len(trimmed) > store.MaxPolicyOverrideBytes {
		return nil, InvalidInput(routeOf(r), fmt.Sprintf("policyJson is %d bytes (limit %d)", len(trimmed), store.MaxPolicyOverrideBytes))
	}
	p, err := policy.Parse([]byte(trimmed))
	if err != nil {
		return nil, InvalidInput(routeOf(r), fmt.Sprintf("invalid policy JSON: %v", err))
	}
	return p, nil
}

// handlePutStudio serves PUT /v1/settings/studio (operate capability). The
// override is saved with the verified actor from the auth context and records
// a settings.studio.update audit event without policy content.
func (s *Server) handlePutStudio(w http.ResponseWriter, r *http.Request) {
	var req StudioOverrideRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	scope, prob := s.resolveStudioScope(r, req.Workspace, req.Repository)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	pos, ok := s.studioOverrideStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support policy overrides"))
		return
	}
	parsed, prob := parseStudioPolicy(r, req.PolicyJson)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	policyJSON, err := json.Marshal(parsed)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "encode policy failed"))
		return
	}
	targetID := string(scope.workspace.ID)
	targetType := "workspace"
	if scope.repository != nil {
		targetID = string(scope.repository.ID)
		targetType = "repository"
	}
	event := s.newAuditEvent(r, "settings.studio.update", targetType, targetID, store.AuditOutcomeFailure)
	event.WorkspaceID = scope.workspace.ID
	event.Detail["scope"] = scope.scopeName()
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	var repositoryID store.ID
	if scope.repository != nil {
		repositoryID = scope.repository.ID
	}
	saved, err := pos.SetPolicyOverride(r.Context(), &store.PolicyOverride{
		WorkspaceID:  scope.workspace.ID,
		RepositoryID: repositoryID,
		Policy:       policyJSON,
		UpdatedBy:    s.studioActor(r),
	})
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "save policy override failed"))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.Detail["revision"] = parsed.Revision()
	layers := studioLayers(pos, r.Context(), scope, nil)
	expl := policy.ResolveHierarchy(layers...)
	writeJSON(w, http.StatusOK, StudioOverrideResponse{
		Override:  *toStudioOverrideInfo(saved, parsed, scope.repositoryName()),
		Effective: toStudioEffective(expl),
	})
}

// handleDeleteStudio serves DELETE /v1/settings/studio (operate capability)
// and records a settings.studio.delete audit event.
func (s *Server) handleDeleteStudio(w http.ResponseWriter, r *http.Request) {
	scope, prob := s.resolveStudioScope(r, "", "")
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	pos, ok := s.studioOverrideStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support policy overrides"))
		return
	}
	targetID := string(scope.workspace.ID)
	targetType := "workspace"
	if scope.repository != nil {
		targetID = string(scope.repository.ID)
		targetType = "repository"
	}
	event := s.newAuditEvent(r, "settings.studio.delete", targetType, targetID, store.AuditOutcomeFailure)
	event.WorkspaceID = scope.workspace.ID
	event.Detail["scope"] = scope.scopeName()
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	var repositoryID store.ID
	if scope.repository != nil {
		repositoryID = scope.repository.ID
	}
	if err := pos.DeletePolicyOverride(r.Context(), scope.workspace.ID, repositoryID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), "no policy override exists for this scope"))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), "delete policy override failed"))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	writeJSON(w, http.StatusOK, StudioDeleteResponse{
		Deleted:    true,
		Scope:      scope.scopeName(),
		Workspace:  string(scope.workspace.ID),
		Repository: scope.repositoryName(),
	})
}

// handleStudioPreview serves POST /v1/settings/studio/preview (read
// capability). It validates the draft strictly, resolves the effective policy
// with the draft applied at the requested scope, and renders the exact PR
// review body through the shared deterministic publish renderer when an
// accessible completed run is selected. It is read-only: no mutations, no
// audit writes.
func (s *Server) handleStudioPreview(w http.ResponseWriter, r *http.Request) {
	var req StudioPreviewRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	scope, prob := s.resolveStudioScope(r, req.Workspace, req.Repository)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	pos, ok := s.studioOverrideStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support policy overrides"))
		return
	}
	parsed, prob := parseStudioPolicy(r, req.PolicyJson)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ctx := r.Context()
	layers := studioLayers(pos, ctx, scope, parsed)
	expl := policy.ResolveHierarchy(layers...)
	resp := StudioPreviewResponse{
		PreviewAvailable: false,
		PolicyRevision:   expl.EffectiveRevision,
		Effective:        toStudioEffective(expl),
		Layers:           toStudioLayers(expl.Layers),
	}
	runID := strings.TrimSpace(req.RunID)
	if example := strings.TrimSpace(req.Example); runID == "" && example != "" {
		in, ok := publish.ExampleInput(example)
		if !ok {
			writeProblem(w, InvalidInput(routeOf(r), "example must be findings, clean or partial"))
			return
		}
		in.Output, in.DashboardURL = expl.EffectivePolicy.Output, s.dashboardURL()
		body, comments := publish.BuildReviewBody(in)
		resp.PreviewAvailable, resp.Body = true, body
		if len(comments) > 0 {
			resp.InlineComment = comments[0].Body
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if runID == "" {
		resp.Reason = "no_review_selected"
		writeJSON(w, http.StatusOK, resp)
		return
	}
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	run, snap, repo, prob := s.authorizeRun(r, runID, workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	// The run must belong to the requested scope: the same workspace, and the
	// same repository when a repository scope was requested.
	if repo.WorkspaceID != scope.workspace.ID {
		writeProblem(w, NotFound(routeOf(r), "run not found"))
		return
	}
	if scope.repository != nil && repo.ID != scope.repository.ID {
		writeProblem(w, NotFound(routeOf(r), "run not found"))
		return
	}
	resp.RunID = string(run.ID)
	if !snap.Complete || run.State != review.StateCompleted {
		resp.Reason = "run_not_completed"
		writeJSON(w, http.StatusOK, resp)
		return
	}
	findings, err := s.store.ListFindings(ctx, run.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "list findings failed"))
		return
	}
	// The same shared deterministic renderer the publish coordinator and the
	// publish preview handler use, so the body is byte-identical to a publish
	// preview for the same run and effective output policy.
	body, comments := publish.BuildReviewBody(publish.ReviewBodyInput{
		Run:              run,
		Snapshot:         snap,
		Repo:             repo,
		Findings:         findings,
		Output:           expl.EffectivePolicy.Output,
		FinishingTouches: run.FinishingTouches,
		DashboardURL:     s.dashboardURL(),
	})
	resp.PreviewAvailable = true
	resp.Body = body
	if len(comments) > 0 {
		resp.InlineComment = comments[0].Body
	}
	writeJSON(w, http.StatusOK, resp)
}
