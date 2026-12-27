package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/mcpcore"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

type agentConnectionStore interface {
	RecordPrincipalConnection(ctx context.Context, id store.ID, client string) (*store.Principal, error)
}

type connectPrincipalStore interface {
	CreatePrincipal(ctx context.Context, principal *store.Principal) error
	GetPrincipal(ctx context.Context, id store.ID) (*store.Principal, error)
	GetPrincipalByName(ctx context.Context, name string) (*store.Principal, error)
	ListPrincipals(ctx context.Context) ([]*store.Principal, error)
	RevokePrincipal(ctx context.Context, id store.ID) (*store.Principal, error)
	CreateMembership(ctx context.Context, membership *store.Membership) (*store.Membership, error)
	ListMemberships(ctx context.Context, principalID store.ID) ([]*store.Membership, error)
}

type connectEffectiveMemberships interface {
	ListEffectiveMemberships(ctx context.Context, principalID store.ID) ([]*store.Membership, error)
}

func (s *Server) recordAgentConnection(ctx context.Context, c *caller, client string) {
	if c == nil || c.Operator {
		return
	}
	cs, ok := s.store.(agentConnectionStore)
	if !ok {
		return
	}
	client = strings.TrimSpace(client)
	if client == "" {
		client = "mcp-client"
	}
	if len(client) > 120 {
		client = client[:120]
	}
	ctx2, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_, _ = cs.RecordPrincipalConnection(ctx2, store.ID(c.ID), client)
}

// mcpAuthorize is the same capability and workspace authorization path the
// HTTP API uses, evaluated for every MCP tool call.
func (s *Server) mcpAuthorize(ctx context.Context, capability string, workspaceID, repoID store.ID) error {
	c := callerFromContext(ctx)
	if c == nil {
		if !s.teamMode {
			return nil
		}
		return fmt.Errorf("unauthenticated")
	}
	if c.Operator {
		return nil
	}
	need := apiCapability(capability)
	if !c.allows(need, workspaceID, repoID) {
		if audit, ok := s.auditStore(); ok {
			event := &store.AuditEvent{
				WorkspaceID: workspaceID, PrincipalID: store.ID(c.ID), PrincipalName: c.Name,
				Action: "access.denied", TargetType: "mcp_tool", TargetID: capability,
				Outcome: store.AuditOutcomeDeny,
				Detail:  map[string]string{"reason": "capability_scope", "capability": capability},
			}
			actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			_ = audit.AppendAuditEvent(actx, event)
		}
		return fmt.Errorf("forbidden")
	}
	return nil
}

func apiCapability(c string) capability {
	switch c {
	case "read":
		return capabilityRead
	case "review":
		return capabilityReview
	case "operate":
		return capabilityOperate
	default:
		return capabilityRead
	}
}

func (s *Server) mcpCoreServer(r *http.Request, workspace string) (*mcpcore.Server, error) {
	st, ok := any(s.store).(mcpcore.Store)
	if !ok {
		return nil, errors.New("configured store does not support MCP")
	}
	s.metaMu.RLock()
	version := s.meta.Version
	s.metaMu.RUnlock()
	actor := "operator"
	if c := callerFromContext(r.Context()); c != nil {
		actor = c.Name
	}
	cfg := mcpcore.Config{
		Store:       st,
		Workspace:   workspace,
		AllowWrites: true,
		Version:     version,
		ConfigPath:  s.setupConfigPath(),
		ActorName:   actor,
		UIBaseURL:   s.dashboardURL(),
		Authorize:   s.mcpAuthorize,
		OnWrite:     s.mcpOnWrite(r),
		RecordConnection: func(ctx context.Context, client string) {
			if c := callerFromContext(r.Context()); c != nil && !c.Operator {
				s.recordAgentConnection(ctx, c, client)
			}
		},
		Stderr: io.Discard,
	}
	cfg.PublishRun = func(ctx context.Context, runID, mode, confirmHeadSHA string) (any, *mcpcore.Error) {
		ws, ok := s.workspaceStore()
		if !ok {
			return nil, &mcpcore.Error{Code: mcpcore.CodeToolError, Message: "configured store does not support publishing", Data: mcpcore.ErrData{Reason: "publish_unavailable"}}
		}
		req := r.WithContext(ctx)
		run, snap, repo, prob := s.authorizeRun(req, runID, workspaceFromContext(ctx))
		if prob != nil {
			return nil, &mcpcore.Error{Code: mcpcore.CodeNotFound, Message: "run not found", Data: mcpcore.ErrData{Reason: "not_found"}}
		}
		if !snap.Complete || run.State != "completed" {
			return nil, &mcpcore.Error{Code: mcpcore.CodeConflict, Message: "run is not publishable", Data: mcpcore.ErrData{Reason: "not_publishable"}}
		}
		s.metaMu.RLock()
		globalEnabled := s.publishGloballyEnabled
		forgeClient := s.forge
		s.metaMu.RUnlock()
		coordinator := publish.New(ws, forgeClient)
		intent, err := coordinator.Publish(ctx, publish.Request{
			RunID: run.ID, Mode: mode, Actor: s.actorName(req, actor),
			GlobalEnabled: globalEnabled, ConfirmHeadSHA: confirmHeadSHA, Output: publish.StoredOutput(ctx, s.store, repo, nil), DashboardURL: s.dashboardURL(),
		})
		if err != nil {
			reason := "publish_failed"
			switch {
			case errors.Is(err, publish.ErrPublisherUnavailable):
				reason = "publish_unavailable"
			case errors.Is(err, publish.ErrNotPublishable), errors.Is(err, publish.ErrHeadMismatch):
				reason = "not_publishable"
			}
			return nil, &mcpcore.Error{Code: mcpcore.CodeConflict, Message: "publication refused by configured gates", Data: mcpcore.ErrData{Reason: reason}}
		}
		return map[string]any{
			"published": intent.State == store.PublishStatePublished, "intentId": string(intent.ID),
			"state": intent.State, "mode": intent.Mode, "runId": string(run.ID), "snapshotId": string(snap.ID),
			"externalId": intent.ExternalID, "externalUrl": intent.ExternalURL,
			"links": map[string]any{"ui": deskLinkAPI(s.dashboardURL(), string(snap.ID))},
			"note":  "Publishing never merges or approves a pull request.",
		}, nil
	}
	return mcpcore.NewServer(cfg)
}

func deskLinkAPI(base, snapshotID string) string {
	path := "/#/desk/" + snapshotID
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return path
	}
	return base + path
}

func (s *Server) mcpOnWrite(r *http.Request) func(ctx context.Context, workspaceID store.ID, action, targetType, targetID string, detail map[string]string) {
	return func(ctx context.Context, workspaceID store.ID, action, targetType, targetID string, detail map[string]string) {
		req := r.WithContext(ctx)
		event := s.newAuditEvent(req, action, targetType, targetID, store.AuditOutcomeSuccess)
		if workspaceID != "" {
			// Trust the resolved resource workspace over any client-supplied query
			// or body workspace so writes cannot be misattributed.
			event.WorkspaceID = workspaceID
		}
		for k, v := range detail {
			event.Detail[k] = v
		}
		event.Detail["interface"] = "mcp"
		s.recordAudit(req, event)
	}
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	if c := callerFromContext(r.Context()); c != nil && !c.Operator {
		if clientHeader := strings.TrimSpace(r.Header.Get("X-DiffOtter-Client")); clientHeader != "" {
			s.recordAgentConnection(r.Context(), c, clientHeader)
		}
	}
	srv, err := s.mcpCoreServer(r, workspace)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support MCP"))
		return
	}
	srv.HTTPHandler().ServeHTTP(w, r)
}

// handleCreateReview stores a deterministic review of a unified diff through
// the same task tool the stdio and HTTP MCP transports use.
func (s *Server) handleCreateReview(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	defer func() { _ = r.Body.Close() }()
	const maxBody = 768 * 1024
	var in struct {
		Patch      string `json:"patch"`
		Repository string `json:"repository"`
		Workspace  string `json:"workspace"`
		Head       string `json:"head"`
		Base       string `json:"base"`
		Mode       string `json:"mode"`
		PolicyJSON string `json:"policyJson"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid review JSON: %v", err)))
		return
	}
	if strings.TrimSpace(in.Workspace) == "" && workspace != "" {
		in.Workspace = workspace
	}
	srv, err := s.mcpCoreServer(r, workspace)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support reviews"))
		return
	}
	args, _ := json.Marshal(in)
	out, rpcErr := srv.CallTool(r.Context(), "diffotter_review_patch", args)
	if rpcErr != nil {
		writeMCPErrorAsProblem(w, r, rpcErr)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func writeMCPErrorAsProblem(w http.ResponseWriter, r *http.Request, e *mcpcore.Error) {
	status := http.StatusInternalServerError
	detail := "request failed"
	switch e.Code {
	case mcpcore.CodeInvalidParams:
		status = http.StatusBadRequest
		detail = e.Message
	case mcpcore.CodeMethodNotFound:
		status = http.StatusNotFound
		detail = e.Message
	case mcpcore.CodeForbidden:
		status = http.StatusForbidden
		detail = e.Message
	case mcpcore.CodeNotFound:
		status = http.StatusNotFound
		detail = e.Message
	case mcpcore.CodeConflict:
		status = http.StatusConflict
		detail = e.Message
	case mcpcore.CodeStaleHead:
		status = http.StatusConflict
		detail = "stale head"
	}
	writeProblem(w, &Problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Detail: detail, Instance: routeOf(r)})
}

// --- Connect API: scoped agent tokens ---

var connectAgentName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{1,63}$`)

type connectAgentResponse struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description,omitempty"`
	Workspaces      []string `json:"workspaces"`
	Capabilities    []string `json:"capabilities"`
	CreatedAt       string   `json:"createdAt"`
	RevokedAt       string   `json:"revokedAt,omitempty"`
	Revoked         bool     `json:"revoked"`
	LastConnectedAt string   `json:"lastConnectedAt,omitempty"`
	LastClient      string   `json:"lastClient,omitempty"`
	Token           string   `json:"token,omitempty"`
}

type connectAgentListResponse struct {
	Agents   []connectAgentResponse `json:"agents"`
	Count    int                    `json:"count"`
	McpPath  string                 `json:"mcpPath"`
	ReadOnly bool                   `json:"readOnly"`
}

func connectMemberships(ctx context.Context, st connectPrincipalStore, id store.ID) ([]*store.Membership, error) {
	if em, ok := st.(connectEffectiveMemberships); ok {
		return em.ListEffectiveMemberships(ctx, id)
	}
	return st.ListMemberships(ctx, id)
}

func buildConnectAgent(ctx context.Context, st connectPrincipalStore, p *store.Principal) (connectAgentResponse, error) {
	out := connectAgentResponse{
		ID: string(p.ID), Name: p.Name, Description: p.Description,
		CreatedAt: p.CreatedAt.UTC().Format(time.RFC3339),
		Revoked:   p.RevokedAt != nil, LastClient: p.LastClient,
	}
	if p.RevokedAt != nil {
		out.RevokedAt = p.RevokedAt.UTC().Format(time.RFC3339)
	}
	if p.LastConnectedAt != nil {
		out.LastConnectedAt = p.LastConnectedAt.UTC().Format(time.RFC3339)
	}
	ms, err := connectMemberships(ctx, st, p.ID)
	if err != nil {
		return connectAgentResponse{}, err
	}
	out.Workspaces = []string{}
	out.Capabilities = []string{}
	seenWS := map[string]bool{}
	seenCap := map[string]bool{}
	for _, m := range ms {
		if !seenWS[string(m.WorkspaceID)] {
			seenWS[string(m.WorkspaceID)] = true
			out.Workspaces = append(out.Workspaces, string(m.WorkspaceID))
		}
		if !seenCap[m.Capability] {
			seenCap[m.Capability] = true
			out.Capabilities = append(out.Capabilities, m.Capability)
		}
	}
	return out, nil
}

func (s *Server) handleListConnectAgents(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	st, ok := s.store.(connectPrincipalStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support agent tokens"))
		return
	}
	principals, err := st.ListPrincipals(r.Context())
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "list agent tokens failed"))
		return
	}
	agents := make([]connectAgentResponse, 0, len(principals))
	for _, p := range principals {
		if !store.IsAgentTokenPrincipal(p) {
			continue
		}
		agent, aerr := buildConnectAgent(r.Context(), st, p)
		if aerr != nil {
			writeProblem(w, internalServerError(routeOf(r), "load agent token details failed"))
			return
		}
		agents = append(agents, agent)
	}
	writeJSON(w, http.StatusOK, connectAgentListResponse{
		Agents: agents, Count: len(agents), McpPath: "/v1/mcp", ReadOnly: false,
	})
}

func generateAgentToken() (token, hash string, err error) {
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return "", "", err
	}
	token = "dot_" + base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:]), nil
}

func (s *Server) handleCreateConnectAgent(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	st, ok := s.store.(connectPrincipalStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support agent tokens"))
		return
	}
	var in struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Workspace   string `json:"workspace"`
		Capability  string `json:"capability"`
	}
	if prob := decodeJSONBody(r, &in); prob != nil {
		writeProblem(w, prob)
		return
	}
	name := strings.TrimSpace(in.Name)
	if !connectAgentName.MatchString(name) {
		writeProblem(w, InvalidInput(routeOf(r), "name must be 2..64 chars of letters, digits, dot, dash or underscore, starting with a letter or digit"))
		return
	}
	description := strings.TrimSpace(in.Description)
	if len(description) > 200 {
		writeProblem(w, InvalidInput(routeOf(r), "description exceeds 200 bytes"))
		return
	}
	capName := strings.TrimSpace(in.Capability)
	if capName == "" {
		capName = "read"
	}
	if !store.ValidMembershipCapability(capName) {
		writeProblem(w, InvalidInput(routeOf(r), "capability must be read, review or operate (writes are opt-in; default read)"))
		return
	}
	if existing, err := st.GetPrincipalByName(r.Context(), name); err == nil && existing != nil {
		writeProblem(w, Conflict(routeOf(r), fmt.Sprintf("agent token %q already exists", name)))
		return
	}
	// Resolve target workspace.
	wsRef := strings.TrimSpace(in.Workspace)
	var workspace *store.Workspace
	finder, hasFinder := s.store.(workspaceFinder)
	lister, hasLister := s.store.(workspaceLister)
	if wsRef != "" {
		if hasFinder {
			if wres, err := finder.FindWorkspace(r.Context(), wsRef); err == nil && wres != nil {
				workspace = wres
			}
		}
		if workspace == nil && hasLister {
			if wss, err := lister.ListWorkspaces(r.Context()); err == nil {
				for _, wres := range wss {
					if string(wres.ID) == wsRef || wres.Name == wsRef {
						workspace = wres
						break
					}
				}
			}
		}
		if workspace == nil {
			writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("workspace %q not found; pass an existing workspace id or name", wsRef)))
			return
		}
	} else if hasLister {
		wss, err := lister.ListWorkspaces(r.Context())
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), "list workspaces failed"))
			return
		}
		if len(wss) == 0 {
			writeProblem(w, InvalidInput(routeOf(r), "no workspace exists yet; configure a workspace before creating an agent token"))
			return
		}
		preferred := ""
		s.metaMu.RLock()
		preferred = s.meta.Workspace
		s.metaMu.RUnlock()
		for _, wres := range wss {
			if wres.Name == preferred || string(wres.ID) == preferred {
				workspace = wres
				break
			}
		}
		if workspace == nil {
			workspace = wss[0]
		}
	}
	if workspace == nil {
		writeProblem(w, InvalidInput(routeOf(r), "workspace is required"))
		return
	}
	token, hash, err := generateAgentToken()
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "generate token failed"))
		return
	}
	principal := &store.Principal{Name: name, TokenHash: hash, Description: description}
	event := s.newAuditEvent(r, "connect.agent.create", "principal", name, store.AuditOutcomeFailure)
	event.WorkspaceID = workspace.ID
	event.Detail["capability"] = capName
	event.Detail["workspace"] = string(workspace.ID)
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	if err := st.CreatePrincipal(r.Context(), principal); err != nil {
		if errors.Is(err, store.ErrDuplicate) || strings.Contains(err.Error(), "duplicate") {
			writeProblem(w, Conflict(routeOf(r), "agent token name already exists"))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), "create agent token failed"))
		return
	}
	membership, err := st.CreateMembership(r.Context(), &store.Membership{
		PrincipalID: principal.ID, WorkspaceID: workspace.ID, Capability: capName,
	})
	if err != nil {
		// Fail closed: revoke the just-created principal so no unscoped token exists.
		_, _ = st.RevokePrincipal(r.Context(), principal.ID)
		writeProblem(w, internalServerError(routeOf(r), "grant agent token capability failed"))
		return
	}
	_ = membership
	event.Outcome = store.AuditOutcomeSuccess
	event.TargetID = string(principal.ID)
	agent, berr := buildConnectAgent(r.Context(), st, principal)
	if berr != nil {
		writeProblem(w, internalServerError(routeOf(r), "load created agent token failed"))
		return
	}
	agent.Token = token
	writeJSON(w, http.StatusCreated, map[string]any{
		"agent": agent, "token": token, "shownOnce": true,
		"notice": "Copy this token now. Only its SHA-256 digest is stored and it is never returned again. Default capability is read-only; review and operate are opt-in for writes.",
	})
}

func (s *Server) handleRevokeConnectAgent(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	st, ok := s.store.(connectPrincipalStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support agent tokens"))
		return
	}
	ref := strings.TrimSpace(pathValue(r, "agentId"))
	if ref == "" {
		writeProblem(w, InvalidInput(routeOf(r), "agentId is required"))
		return
	}
	target, err := st.GetPrincipal(r.Context(), store.ID(ref))
	if err != nil {
		target, err = st.GetPrincipalByName(r.Context(), ref)
		if err != nil {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("agent token %q not found", ref)))
			return
		}
	}
	if !store.IsAgentTokenPrincipal(target) {
		writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("agent token %q not found", ref)))
		return
	}
	confirm := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("confirm")), "true")
	agent, aerr := buildConnectAgent(r.Context(), st, target)
	if aerr != nil {
		writeProblem(w, internalServerError(routeOf(r), "load agent token details failed"))
		return
	}
	if !confirm {
		writeJSON(w, http.StatusOK, map[string]any{
			"confirmationRequired": true, "revoked": false, "agent": agent,
			"notice": "Preview only. Repeat with confirm=true to revoke this token immediately.",
		})
		return
	}
	revoked, err := st.RevokePrincipal(r.Context(), target.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "revoke agent token failed"))
		return
	}
	event := s.newAuditEvent(r, "connect.agent.revoke", "principal", string(revoked.ID), store.AuditOutcomeSuccess)
	ms, merr := connectMemberships(r.Context(), st, revoked.ID)
	if merr != nil {
		writeProblem(w, internalServerError(routeOf(r), "load agent token details failed"))
		return
	}
	if len(ms) > 0 {
		event.WorkspaceID = ms[0].WorkspaceID
	}
	event.Detail["state"] = "revoked"
	event.Detail["interface"] = "http"
	s.recordAudit(r, event)
	revokedAgent, berr := buildConnectAgent(r.Context(), st, revoked)
	if berr != nil {
		writeProblem(w, internalServerError(routeOf(r), "load revoked agent token failed"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true, "confirmationRequired": false, "agent": revokedAgent})
}
