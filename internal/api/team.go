package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

type callerContextKey struct{}
type workspaceContextKey struct{}

// teamStore is the persistence surface needed to authenticate team principals.
type teamStore interface {
	GetPrincipalByTokenHash(ctx context.Context, tokenHash string) (*store.Principal, error)
	ListEffectiveMemberships(ctx context.Context, principalID store.ID) ([]*store.Membership, error)
}

type caller struct {
	ID          string
	Name        string
	Operator    bool
	Memberships []store.Membership
}

func callerFromContext(ctx context.Context) *caller {
	c, _ := ctx.Value(callerContextKey{}).(*caller)
	return c
}

func workspaceFromContext(ctx context.Context) string {
	ws, _ := ctx.Value(workspaceContextKey{}).(string)
	return ws
}

func (c *caller) allows(need capability, workspaceID, repoID store.ID) bool {
	if c == nil {
		return false
	}
	if c.Operator {
		return true
	}
	for _, m := range c.Memberships {
		if m.WorkspaceID != workspaceID {
			continue
		}
		if !capabilityAllows(capability(m.Capability), need) {
			continue
		}
		if m.RepositoryID == "" {
			return true
		}
		if repoID != "" && m.RepositoryID == repoID {
			return true
		}
	}
	return false
}

func (c *caller) allowsWorkspace(need capability, workspaceID store.ID) bool {
	if c == nil {
		return false
	}
	if c.Operator {
		return true
	}
	for _, m := range c.Memberships {
		if m.WorkspaceID == workspaceID && m.RepositoryID == "" && capabilityAllows(capability(m.Capability), need) {
			return true
		}
	}
	return false
}

// defaultScopedWorkspace resolves a unique workspace for a scoped token only
// when its effective memberships cover exactly one workspace and include a
// workspace-wide grant. Multi-workspace and repository-only grants stay
// ambiguous and require explicit workspace selection.
func defaultScopedWorkspace(c *caller) string {
	if c == nil || c.Operator {
		return ""
	}
	seen := map[string]struct{}{}
	workspaceWide := map[string]bool{}
	for _, m := range c.Memberships {
		ws := string(m.WorkspaceID)
		if ws == "" {
			continue
		}
		seen[ws] = struct{}{}
		if m.RepositoryID == "" {
			workspaceWide[ws] = true
		}
	}
	if len(seen) != 1 {
		return ""
	}
	for ws := range seen {
		if workspaceWide[ws] {
			return ws
		}
	}
	return ""
}

func (c *caller) hasAnyCapability(need capability) bool {
	if c == nil {
		return false
	}
	if c.Operator {
		return true
	}
	for _, m := range c.Memberships {
		if capabilityAllows(capability(m.Capability), need) {
			return true
		}
	}
	return false
}

func (s *Server) resolveCallerWorkspace(r *http.Request, c *caller) string {
	raw := strings.TrimSpace(r.URL.Query().Get("workspace"))
	if raw != "" {
		return s.resolveWorkspace(r.Context(), raw)
	}
	if c != nil && !c.Operator {
		return defaultScopedWorkspace(c)
	}
	return ""
}

// authenticateTeam resolves the operator token or a named principal bearer
// token into the caller context. Revoked or unknown tokens fail with 401.
func (s *Server) authenticateTeam(r *http.Request) (*caller, string, *Problem) {
	auth := r.Header.Get("Authorization")
	const bearer = "Bearer "
	if !strings.HasPrefix(auth, bearer) {
		return nil, "", Unauthorized(routeOf(r), "missing or invalid bearer token")
	}
	token := strings.TrimSpace(auth[len(bearer):])
	if token == "" {
		return nil, "", Unauthorized(routeOf(r), "missing or invalid bearer token")
	}
	if s.token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) == 1 {
		c := &caller{ID: "operator", Name: "operator", Operator: true}
		return c, s.resolveWorkspace(r.Context(), r.URL.Query().Get("workspace")), nil
	}
	c, prob := s.lookupPrincipalToken(r.Context(), token)
	if prob != nil {
		return nil, "", prob
	}
	return c, s.resolveCallerWorkspace(r, c), nil
}

// lookupPrincipalToken resolves a scoped principal bearer token into a caller
// with its effective memberships. Revoked or unknown tokens are Unauthorized.
func (s *Server) lookupPrincipalToken(ctx context.Context, token string) (*caller, *Problem) {
	ts, ok := s.store.(teamStore)
	if !ok {
		return nil, Unauthorized("", "missing or invalid bearer token")
	}
	digest := sha256.Sum256([]byte(token))
	hash := hex.EncodeToString(digest[:])
	p, err := ts.GetPrincipalByTokenHash(ctx, hash)
	if err != nil || p.RevokedAt != nil {
		return nil, Unauthorized("", "missing or invalid bearer token")
	}
	memberships, err := ts.ListEffectiveMemberships(ctx, p.ID)
	if err != nil {
		return nil, internalServerError("", "resolve principal membership failed")
	}
	c := &caller{ID: string(p.ID), Name: p.Name}
	for _, m := range memberships {
		c.Memberships = append(c.Memberships, *m)
	}
	return c, nil
}

// checkRepoObject applies workspace filtering and team capability scope for one
// repository. Out-of-scope objects are 404 in team mode.
func (s *Server) checkRepoObject(r *http.Request, workspace string, repo *store.Repository, notFoundMsg, forbiddenMsg string) *Problem {
	if repo == nil {
		return NotFound(routeOf(r), notFoundMsg)
	}
	if workspace != "" && string(repo.WorkspaceID) != workspace {
		event := s.newAuditEvent(r, "access.object", "repository", string(repo.ID), store.AuditOutcomeDeny)
		event.WorkspaceID = repo.WorkspaceID
		event.Detail["reason"] = "workspace_scope"
		s.recordAudit(r, event)
		if s.teamMode {
			return NotFound(routeOf(r), notFoundMsg)
		}
		return Forbidden(routeOf(r), forbiddenMsg)
	}
	if c := callerFromContext(r.Context()); c != nil && !c.Operator {
		need := routeCapabilityFromContext(r.Context())
		if !c.allows(need, repo.WorkspaceID, repo.ID) {
			event := s.newAuditEvent(r, "access.object", "repository", string(repo.ID), store.AuditOutcomeDeny)
			event.WorkspaceID = repo.WorkspaceID
			event.Detail["reason"] = "capability_scope"
			event.Detail["capability"] = string(need)
			s.recordAudit(r, event)
			return NotFound(routeOf(r), notFoundMsg)
		}
	}
	return nil
}

// requireWorkspaceScope requires a workspace-wide membership for team callers.
func (s *Server) requireWorkspaceScope(r *http.Request, workspaceID store.ID) *Problem {
	c := callerFromContext(r.Context())
	if c == nil || c.Operator {
		return nil
	}
	need := routeCapabilityFromContext(r.Context())
	if c == nil || !c.allowsWorkspace(need, workspaceID) {
		event := s.newAuditEvent(r, "access.workspace", "workspace", string(workspaceID), store.AuditOutcomeDeny)
		event.WorkspaceID = workspaceID
		event.Detail["reason"] = "workspace_membership_required"
		event.Detail["capability"] = string(need)
		s.recordAudit(r, event)
		return Forbidden(routeOf(r), "workspace-wide membership required")
	}
	return nil
}

func highestCapability(memberships []store.Membership) string {
	best := ""
	for _, m := range memberships {
		if capabilityRank(capability(m.Capability)) > capabilityRank(capability(best)) {
			best = m.Capability
		}
	}
	return best
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	if c := callerFromContext(r.Context()); c != nil {
		capability := "operate"
		if !c.Operator {
			capability = highestCapability(c.Memberships)
		}
		writeJSON(w, http.StatusOK, MeResponse{
			Name:       c.Name,
			Capability: capability,
			Operator:   c.Operator,
			TeamMode:   true,
		})
		return
	}
	writeJSON(w, http.StatusOK, MeResponse{
		Name:       "operator",
		Capability: "operate",
		Operator:   true,
		TeamMode:   false,
	})
}

func (s *Server) actorName(r *http.Request, requested string) string {
	if c := callerFromContext(r.Context()); c != nil {
		return c.Name
	}
	return requested
}

func (s *Server) filterRepositoriesForCaller(r *http.Request, repos []*store.Repository) []*store.Repository {
	c := callerFromContext(r.Context())
	if c == nil || c.Operator {
		return repos
	}
	need := routeCapabilityFromContext(r.Context())
	out := make([]*store.Repository, 0, len(repos))
	for _, repo := range repos {
		if c.allows(need, repo.WorkspaceID, repo.ID) {
			out = append(out, repo)
		}
	}
	return out
}
