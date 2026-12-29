package api

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

type capability string

const (
	capabilityPublic  capability = ""
	capabilityRead    capability = "read"
	capabilityReview  capability = "review"
	capabilityOperate capability = "operate"
	capabilitySCIM    capability = "scim"
)

func capabilityRank(c capability) int {
	switch c {
	case capabilityRead:
		return 1
	case capabilityReview:
		return 2
	case capabilityOperate:
		return 3
	default:
		return 0
	}
}

func capabilityAllows(have, need capability) bool {
	return capabilityRank(need) > 0 && capabilityRank(have) >= capabilityRank(need)
}

type routeCapabilityKey struct{}

func routeCapabilityFromContext(ctx context.Context) capability {
	if c, ok := ctx.Value(routeCapabilityKey{}).(capability); ok {
		return c
	}
	return capabilityRead
}

type apiRoute struct {
	pattern      string
	capability   capability
	instanceOnly bool
	handler      http.HandlerFunc
}

func (s *Server) routeTable() []apiRoute {
	return []apiRoute{
		// Public probes and metadata.
		{"GET /v1/health", capabilityPublic, false, s.handleHealth},
		{"GET /v1/readyz", capabilityPublic, false, s.handleReady},
		{"GET /v1/meta", capabilityPublic, false, s.handleMeta},

		// OIDC single sign-on routes. Login and callback are public (the
		// callback validates state/nonce/PKCE). Logout is public but
		// CSRF-protected when a session cookie is present.
		{"GET /v1/auth/oidc/login", capabilityPublic, false, s.handleOIDCLogin},
		{"GET /v1/auth/oidc/callback", capabilityPublic, false, s.handleOIDCCallback},
		{"POST /v1/auth/oidc/logout", capabilityPublic, false, s.handleOIDCLogout},

		// SCIM provisioning uses a separate credential and never falls back
		// to operator, principal, or session authentication.
		{"GET /scim/v2/ServiceProviderConfig", capabilitySCIM, false, s.handleSCIMServiceProviderConfig},
		{"GET /scim/v2/Schemas", capabilitySCIM, false, s.handleSCIMSchemas},
		{"GET /scim/v2/ResourceTypes", capabilitySCIM, false, s.handleSCIMResourceTypes},
		{"GET /scim/v2/Users", capabilitySCIM, false, s.handleSCIMListUsers},
		{"POST /scim/v2/Users", capabilitySCIM, false, s.handleSCIMCreateUser},
		{"GET /scim/v2/Users/{userId}", capabilitySCIM, false, s.handleSCIMGetUser},
		{"PUT /scim/v2/Users/{userId}", capabilitySCIM, false, s.handleSCIMReplaceUser},
		{"PATCH /scim/v2/Users/{userId}", capabilitySCIM, false, s.handleSCIMPatchUser},
		{"DELETE /scim/v2/Users/{userId}", capabilitySCIM, false, s.handleSCIMDeleteUser},
		{"GET /scim/v2/Groups", capabilitySCIM, false, s.handleSCIMListGroups},
		{"POST /scim/v2/Groups", capabilitySCIM, false, s.handleSCIMCreateGroup},
		{"GET /scim/v2/Groups/{groupId}", capabilitySCIM, false, s.handleSCIMGetGroup},
		{"PUT /scim/v2/Groups/{groupId}", capabilitySCIM, false, s.handleSCIMReplaceGroup},
		{"PATCH /scim/v2/Groups/{groupId}", capabilitySCIM, false, s.handleSCIMPatchGroup},
		{"DELETE /scim/v2/Groups/{groupId}", capabilitySCIM, false, s.handleSCIMDeleteGroup},

		{"GET /v1/me", capabilityRead, false, s.handleMe},
		{"GET /v1/boot", capabilityRead, false, s.handleGetBoot},
		{"GET /v1/overview", capabilityRead, false, s.handleGetOverview},
		{"GET /v1/system/sovereignty", capabilityRead, false, s.handleGetSovereignty},
		{"GET /v1/events/stream", capabilityRead, false, s.handleEventStream},

		// Instance-wide operate routes: operator token only in team mode.
		{"GET /v1/metrics", capabilityOperate, true, s.handleMetrics},
		{"GET /v1/installations", capabilityOperate, true, s.handleListInstallations},
		{"GET /v1/installations/{installationId}", capabilityOperate, true, s.handleGetInstallation},
		{"GET /v1/installations/{installationId}/repositories", capabilityOperate, true, s.handleListInstallationRepositories},
		{"GET /v1/deliveries", capabilityOperate, true, s.handleListDeliveries},
		{"POST /v1/admin/retention/prune", capabilityOperate, true, s.handlePruneRetention},
		{"GET /v1/connect/agents", capabilityOperate, true, s.handleListConnectAgents},
		{"POST /v1/connect/agents", capabilityOperate, true, s.handleCreateConnectAgent},
		{"DELETE /v1/connect/agents/{agentId}", capabilityOperate, true, s.handleRevokeConnectAgent},
		{"GET /v1/audit-events", capabilityOperate, true, s.handleListAuditEvents},
		{"GET /v1/audit-events/export", capabilityOperate, true, s.handleExportAuditEvents},
		{"GET /v1/setup", capabilityOperate, true, s.handleGetSetup},
		{"POST /v1/setup", capabilityOperate, true, s.handlePutSetup},
		{"POST /v1/setup/verify", capabilityOperate, true, s.handleVerifySetup},
		{"GET /v1/settings/schema", capabilityRead, false, s.handleGetSettingsSchema},
		{"GET /v1/settings/runtime", capabilityOperate, true, s.handleGetRuntimeSettings},
		{"PATCH /v1/settings/runtime", capabilityOperate, true, s.handlePatchRuntimeSettings},
		{"DELETE /v1/settings/runtime/{key}", capabilityOperate, true, s.handleDeleteRuntimeSetting},
		{"POST /v1/settings/runtime/sync", capabilityOperate, true, s.handleSyncRuntimeSettings},
		{"GET /v1/settings/runtime/diff", capabilityOperate, true, s.handleDiffRuntimeSettings},
		{"GET /v1/providers", capabilityRead, false, s.handleListProviders},
		{"POST /v1/providers", capabilityOperate, false, s.handleSaveProvider},
		{"DELETE /v1/providers/{providerId}", capabilityOperate, false, s.handleDeleteProvider},
		{"PUT /v1/providers/order", capabilityOperate, false, s.handleReorderProviders},
		{"POST /v1/providers/detect", capabilityOperate, false, s.handleDetectProvider},
		{"GET /v1/providers/presets", capabilityRead, false, s.handleListProviderPresets},
		{"POST /v1/providers/test", capabilityOperate, false, s.handleTestProvider},
		{"GET /v1/providers/local-detect", capabilityOperate, false, s.handleLocalDetect},
		{"GET /v1/providers/{providerId}/models", capabilityRead, false, s.handleListProviderModels},
		{"PUT /v1/providers/{providerId}/models/{modelId}/price", capabilityOperate, false, s.handleUpsertProviderModelPrice},
		{"GET /v1/providers/routing", capabilityRead, false, s.handleListProviderRouting},
		{"PUT /v1/providers/routing", capabilityOperate, false, s.handleSaveProviderRouting},
		{"GET /v1/usage/summary", capabilityRead, false, s.handleGetUsageSummary},
		{"GET /v1/budgets", capabilityRead, false, s.handleListBudgets},
		{"PUT /v1/budgets", capabilityOperate, false, s.handleSaveBudget},
		{"GET /v1/rules", capabilityRead, false, s.handleListRules},
		{"POST /v1/rules", capabilityOperate, false, s.handleCreateRule},
		{"PATCH /v1/rules/{ruleId}", capabilityOperate, false, s.handleUpdateRule},
		{"DELETE /v1/rules/{ruleId}", capabilityOperate, false, s.handleDeleteRule},
		{"POST /v1/rules/import-guidelines", capabilityOperate, false, s.handleImportGuidelineRules},
		{"POST /v1/rules/learn-from-reviews", capabilityOperate, false, s.handleLearnRulesFromReviews},
		{"POST /v1/repos/{owner}/{repo}/dismiss-notice", capabilityOperate, false, s.handleDismissRepoNotice},

		// Read routes.
		{"GET /v1/repos", capabilityRead, false, s.handleListRepositories},
		{"GET /v1/repos/{owner}/{repo}", capabilityRead, false, s.handleGetRepository},
		{"GET /v1/repos/{owner}/{repo}/security-posture", capabilityRead, false, s.handleGetRepoSecurityPosture},
		{"GET /v1/repos/{owner}/{repo}/pulls", capabilityRead, false, s.handleListPullRevisions},
		{"GET /v1/repos/{owner}/{repo}/pulls/{pullNumber}", capabilityRead, false, s.handleGetPullRevision},
		{"GET /v1/snapshots/{snapshotId}", capabilityRead, false, s.handleGetSnapshot},
		{"GET /v1/snapshots/{snapshotId}/diff", capabilityRead, false, s.handleGetSnapshotDiff},
		{"GET /v1/snapshots/{snapshotId}/summary", capabilityRead, false, s.handleGetSnapshotSummary},
		{"GET /v1/snapshots/{snapshotId}/since-last-look", capabilityRead, false, s.handleGetSnapshotSinceLastLook},
		{"GET /v1/snapshots/{snapshotId}/runs", capabilityRead, false, s.handleListRuns},
		{"GET /v1/snapshots/{snapshotId}/file-reviews", capabilityRead, false, s.handleListFileReviews},
		{"GET /v1/snapshots/{snapshotId}/notes", capabilityRead, false, s.handleListReviewNotes},
		{"GET /v1/runs/{runId}", capabilityRead, false, s.handleGetRun},
		{"POST /v1/runs/{runId}/ask", capabilityRead, false, s.handleAskRun},
		{"GET /v1/runs/{runId}/findings", capabilityRead, false, s.handleListFindings},
		{"GET /v1/runs/{runId}/export", capabilityRead, false, s.handleExportRun},
		{"GET /v1/runs/{runId}/publish-intents", capabilityRead, false, s.handleListPublishIntents},
		{"GET /v1/findings/{findingId}", capabilityRead, false, s.handleGetFinding},
		{"GET /v1/findings/{findingId}/audits", capabilityRead, false, s.handleListFindingAudits},
		{"GET /v1/policy/analyzers", capabilityRead, false, s.handleListAnalyzers},
		{"POST /v1/policy/validate", capabilityRead, false, s.handleValidatePolicy},
		{"POST /v1/policy/explain", capabilityRead, false, s.handleExplainPolicy},
		{"GET /v1/policy/suggestions", capabilityRead, false, s.handleGetPolicySuggestions},
		{"POST /v1/policy/suggestions/apply", capabilityOperate, false, s.handleApplyPolicySuggestions},
		{"GET /v1/policy/learnings", capabilityRead, false, s.handleListLearnedRules},
		{"GET /v1/workspace/digest", capabilityRead, false, s.handleGetWorkspaceDigest},
		{"GET /v1/workspace/cockpit", capabilityRead, false, s.handleGetWorkspaceCockpit},
		{"GET /v1/workspace/completion-health", capabilityRead, false, s.handleGetCompletionHealth},
		{"GET /v1/workspace/security-posture", capabilityRead, false, s.handleGetWorkspaceSecurityPosture},
		{"GET /v1/workspace/queue", capabilityRead, false, s.handleGetWorkspaceQueue},
		{"GET /v1/workspace/queue/views", capabilityRead, false, s.handleListQueueViews},
		{"POST /v1/workspace/queue/views", capabilityReview, false, s.handleCreateQueueView},
		{"DELETE /v1/workspace/queue/views/{viewId}", capabilityReview, false, s.handleDeleteQueueView},
		{"GET /v1/workspace/usage", capabilityRead, false, s.handleGetWorkspaceUsage},
		{"GET /v1/workspace/retention", capabilityOperate, false, s.handleGetWorkspaceRetention},
		{"PUT /v1/workspace/retention", capabilityOperate, false, s.handleSetWorkspaceRetention},
		{"GET /v1/settings/studio", capabilityRead, false, s.handleGetStudio},
		{"PUT /v1/settings/studio", capabilityOperate, false, s.handlePutStudio},
		{"DELETE /v1/settings/studio", capabilityOperate, false, s.handleDeleteStudio},
		{"POST /v1/settings/studio/preview", capabilityRead, false, s.handleStudioPreview},
		{"GET /v1/settings/looks", capabilityRead, false, s.handleListLooks},
		{"POST /v1/settings/looks", capabilityOperate, false, s.handleSaveLook},
		{"DELETE /v1/settings/looks/{lookId}", capabilityOperate, false, s.handleDeleteLook},
		{"POST /v1/pilot/compare", capabilityRead, false, s.handlePilotCompare},

		// Review mutation routes.
		{"POST /v1/snapshots/{snapshotId}/runs", capabilityReview, false, s.handleCreateRun},
		{"PUT /v1/snapshots/{snapshotId}/file-reviews", capabilityReview, false, s.handleUpsertFileReview},
		{"POST /v1/snapshots/{snapshotId}/notes", capabilityReview, false, s.handleCreateReviewNote},
		{"PATCH /v1/notes/{noteId}", capabilityReview, false, s.handleUpdateReviewNote},
		{"PATCH /v1/findings/{findingId}", capabilityReview, false, s.handleUpdateFindingDisposition},
		{"POST /v1/policy/learnings", capabilityReview, false, s.handleCreateLearnedRule},
		{"POST /v1/runs/{runId}/publish-preview", capabilityReview, false, s.handleCreatePublishPreview},
		{"POST /v1/review/patch", capabilityReview, false, s.handleReviewPatch},
		{"POST /v1/reviews", capabilityReview, false, s.handleCreateReview},
		{"POST /v1/mcp", capabilityRead, false, s.handleMCP},

		// Operate routes scoped to a repository or workspace.
		{"PATCH /v1/repos/{owner}/{repo}", capabilityOperate, false, s.handleUpdateRepository},
		{"GET /v1/repos/{owner}/{repo}/export", capabilityOperate, false, s.handleExportRepository},
		{"DELETE /v1/repos/{owner}/{repo}/data", capabilityOperate, false, s.handleDeleteRepositoryData},
		{"PATCH /v1/policy/learnings/{ruleId}", capabilityOperate, false, s.handleUpdateLearnedRule},
		{"POST /v1/runs/{runId}/publish", capabilityOperate, false, s.handlePublishRun},
		{"POST /v1/runs/{runId}/checks/rerun", capabilityOperate, false, s.handleRerunChecks},
		{"POST /v1/runs/{runId}/checks/{checkId}/ignore", capabilityOperate, false, s.handleIgnoreCheck},
		{"POST /v1/local/refresh", capabilityOperate, false, s.handleLocalRefresh},
	}
}

// Mux registers the route table on mux and wraps every entry with one
// authentication and capability policy.
func (s *Server) Mux(mux *http.ServeMux) {
	for _, route := range s.routeTable() {
		route := route
		mux.HandleFunc(route.pattern, s.wrapRoute(route))
	}
}

func (s *Server) wrapRoute(route apiRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if route.capability == capabilitySCIM {
			s.wrapSCIMRoute(route)(w, r)
			return
		}
		if s.scimToken != "" && s.requestHasSCIMToken(r) {
			event := s.newAuditEvent(r, "access.denied", "route", r.URL.Path, store.AuditOutcomeDeny)
			event.PrincipalID = "scim"
			event.PrincipalName = "scim"
			event.Detail["reason"] = "scim_credential_rejected"
			s.recordAudit(r, event)
			writeProblem(w, Unauthorized(routeOf(r), "SCIM credential is not valid on this route"))
			return
		}
		if route.capability == capabilityPublic {
			// Logout is public but clears server-side session state; enforce
			// the double-submit CSRF check when a session cookie is present.
			if r.Method == http.MethodPost && s.sessionCookiePresent(r) {
				if prob := s.checkCSRF(r); prob != nil {
					event := s.newAuditEvent(r, "access.csrf", "route", r.URL.Path, store.AuditOutcomeDeny)
					event.Detail["reason"] = "csrf_failed"
					s.recordAudit(r, event)
					writeProblem(w, prob)
					return
				}
			}
			route.handler(w, r)
			return
		}
		if s.teamMode {
			// Try bearer token first, then session cookie. Bearer token
			// automation is unaffected by session/CSRF handling.
			caller, workspace, prob := s.authenticateTeam(r)
			authViaSession := false
			if prob != nil {
				// Fall back to session cookie authentication.
				if c := s.authenticateSession(r); c != nil {
					caller = c
					workspace = s.resolveCallerWorkspace(r, c)
					prob = nil
					authViaSession = true
				}
			}
			if prob != nil {
				writeProblem(w, prob)
				return
			}
			if authViaSession {
				if prob := s.checkCSRF(r); prob != nil {
					event := s.newAuditEventForCaller(r, caller, "access.csrf", "route", r.URL.Path, store.AuditOutcomeDeny)
					event.WorkspaceID = store.ID(workspace)
					event.Detail["reason"] = "csrf_failed"
					s.recordAudit(r, event)
					writeProblem(w, prob)
					return
				}
			}
			if route.instanceOnly && !caller.Operator {
				event := s.newAuditEventForCaller(r, caller, "access.denied", "route", r.URL.Path, store.AuditOutcomeDeny)
				event.WorkspaceID = store.ID(workspace)
				event.Detail["reason"] = "instance_operator_required"
				event.Detail["capability"] = string(route.capability)
				s.recordAudit(r, event)
				writeProblem(w, Forbidden(routeOf(r), "instance operator token required"))
				return
			}
			if !caller.Operator && !caller.hasAnyCapability(route.capability) {
				event := s.newAuditEventForCaller(r, caller, "access.denied", "route", r.URL.Path, store.AuditOutcomeDeny)
				event.WorkspaceID = store.ID(workspace)
				event.Detail["reason"] = "capability_required"
				event.Detail["capability"] = string(route.capability)
				s.recordAudit(r, event)
				writeProblem(w, Forbidden(routeOf(r), "caller lacks required capability"))
				return
			}
			ctx := context.WithValue(r.Context(), callerContextKey{}, caller)
			ctx = context.WithValue(ctx, workspaceContextKey{}, workspace)
			ctx = context.WithValue(ctx, routeCapabilityKey{}, route.capability)
			ctx = store.WithActorID(ctx, store.ID(caller.ID))
			route.handler(w, r.WithContext(ctx))
			return
		}
		bearerToken := ""
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
			bearerToken = strings.TrimSpace(auth[len("Bearer "):])
		}
		operatorOK := s.token != "" && bearerToken != "" && subtle.ConstantTimeCompare([]byte(bearerToken), []byte(s.token)) == 1
		if s.token != "" && !operatorOK && bearerToken == "" {
			writeProblem(w, Unauthorized(routeOf(r), "missing or invalid bearer token"))
			return
		}
		if !operatorOK && bearerToken != "" {
			// Scoped agent/principal tokens are honored even without team mode:
			// capabilities and workspace memberships still apply.
			c, prob := s.lookupPrincipalToken(r.Context(), bearerToken)
			if prob != nil {
				if s.token != "" {
					writeProblem(w, Unauthorized(routeOf(r), "missing or invalid bearer token"))
					return
				}
				writeProblem(w, Unauthorized(routeOf(r), "missing or invalid bearer token"))
				return
			}
			if route.instanceOnly && !c.Operator {
				event := s.newAuditEventForCaller(r, c, "access.denied", "route", r.URL.Path, store.AuditOutcomeDeny)
				event.Detail["reason"] = "instance_operator_required"
				event.Detail["capability"] = string(route.capability)
				s.recordAudit(r, event)
				writeProblem(w, Forbidden(routeOf(r), "instance operator token required"))
				return
			}
			if !c.Operator && !c.hasAnyCapability(route.capability) {
				event := s.newAuditEventForCaller(r, c, "access.denied", "route", r.URL.Path, store.AuditOutcomeDeny)
				event.Detail["reason"] = "capability_required"
				event.Detail["capability"] = string(route.capability)
				s.recordAudit(r, event)
				writeProblem(w, Forbidden(routeOf(r), "caller lacks required capability"))
				return
			}
			workspace := s.resolveCallerWorkspace(r, c)
			ctx := context.WithValue(r.Context(), routeCapabilityKey{}, route.capability)
			ctx = context.WithValue(ctx, callerContextKey{}, c)
			ctx = context.WithValue(ctx, workspaceContextKey{}, workspace)
			ctx = store.WithActorID(ctx, store.ID(c.ID))
			// Record last connection for agent tokens when hitting the MCP endpoint.
			if r.URL.Path == "/v1/mcp" && strings.TrimSpace(r.Header.Get("X-DiffOtter-Client")) != "" {
				s.recordAgentConnection(r.Context(), c, r.Header.Get("X-DiffOtter-Client"))
			}
			route.handler(w, r.WithContext(ctx))
			return
		}
		if s.token == "" && bearerToken != "" {
			// In dev mode an explicit Authorization header still has to resolve to a
			// scoped principal; capabilities and instance-only routes still apply.
			c, perr := s.lookupPrincipalToken(r.Context(), bearerToken)
			if c != nil && perr == nil {
				if route.instanceOnly && !c.Operator {
					event := s.newAuditEventForCaller(r, c, "access.denied", "route", r.URL.Path, store.AuditOutcomeDeny)
					event.Detail["reason"] = "instance_operator_required"
					event.Detail["capability"] = string(route.capability)
					s.recordAudit(r, event)
					writeProblem(w, Forbidden(routeOf(r), "instance operator token required"))
					return
				}
				if !c.Operator && !c.hasAnyCapability(route.capability) {
					event := s.newAuditEventForCaller(r, c, "access.denied", "route", r.URL.Path, store.AuditOutcomeDeny)
					event.Detail["reason"] = "capability_required"
					event.Detail["capability"] = string(route.capability)
					s.recordAudit(r, event)
					writeProblem(w, Forbidden(routeOf(r), "caller lacks required capability"))
					return
				}
				workspace := s.resolveCallerWorkspace(r, c)
				ctx := context.WithValue(r.Context(), routeCapabilityKey{}, route.capability)
				ctx = context.WithValue(ctx, callerContextKey{}, c)
				ctx = context.WithValue(ctx, workspaceContextKey{}, workspace)
				ctx = store.WithActorID(ctx, store.ID(c.ID))
				if r.URL.Path == "/v1/mcp" && strings.TrimSpace(r.Header.Get("X-DiffOtter-Client")) != "" {
					s.recordAgentConnection(r.Context(), c, r.Header.Get("X-DiffOtter-Client"))
				}
				route.handler(w, r.WithContext(ctx))
				return
			}
			// An invalid bearer in dev mode stays unauthenticated; handlers that
			// require a caller (team mode) reject it, dev reads remain loopback-only.
		}
		ctx := context.WithValue(r.Context(), routeCapabilityKey{}, route.capability)
		route.handler(w, r.WithContext(ctx))
	}
}
