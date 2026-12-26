package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

// R30-19 triage and risk queue API. The queue ranks the latest snapshot per
// repository and pull request by deterministic review risk and readiness,
// with explicit why-this-rank reasons, bounded filters and workspace saved
// views. It is strictly read-only over review data: no auto-merge,
// auto-approve or auto-assign exists anywhere in this surface, and no
// per-person ranking fields are produced. Saved views are the only mutation
// and require workspace-wide review membership in team mode.

// QueueViewInfo is one saved queue view as returned by the API.
type QueueViewInfo struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	Filters   store.QueueFilters `json:"filters"`
	CreatedBy string             `json:"createdBy"`
	CreatedAt string             `json:"createdAt"`
}

// WorkspaceQueueResponse is the GET /v1/workspace/queue payload.
type WorkspaceQueueResponse struct {
	Workspace          string             `json:"workspace"`
	Items              []store.QueueItem  `json:"items"`
	Total              int                `json:"total"`
	Truncated          bool               `json:"truncated"`
	InputTruncated     bool               `json:"inputTruncated"`
	IsEmpty            bool               `json:"isEmpty"`
	AgeReference       string             `json:"ageReference,omitempty"`
	AgeReferenceSource string             `json:"ageReferenceSource"`
	Filters            store.QueueFilters `json:"filters"`
	AppliedView        string             `json:"appliedView,omitempty"`
	SavedViews         []QueueViewInfo    `json:"savedViews"`
	// ReadOnly is always true: the queue never merges, approves or assigns.
	ReadOnly bool `json:"readOnly"`
}

// QueueViewListResponse is the GET /v1/workspace/queue/views payload.
type QueueViewListResponse struct {
	Workspace string          `json:"workspace"`
	Views     []QueueViewInfo `json:"views"`
}

// QueueViewCreateRequest is the POST /v1/workspace/queue/views payload.
type QueueViewCreateRequest struct {
	Name    string             `json:"name"`
	Filters store.QueueFilters `json:"filters"`
}

// QueueViewResponse is the POST /v1/workspace/queue/views payload.
type QueueViewResponse struct {
	View QueueViewInfo `json:"view"`
}

// QueueViewDeleteResponse is the DELETE /v1/workspace/queue/views/{viewId} payload.
type QueueViewDeleteResponse struct {
	Deleted bool   `json:"deleted"`
	ID      string `json:"id"`
}

func toQueueViewInfo(v *store.QueueSavedView) QueueViewInfo {
	return QueueViewInfo{
		ID:        string(v.ID),
		Name:      v.Name,
		Filters:   v.Filters,
		CreatedBy: v.CreatedBy,
		CreatedAt: v.CreatedAt.UTC().Format(time.RFC3339),
	}
}

// queueViewStore detects saved-view support on the configured store.
func (s *Server) queueViewStore() (store.QueueViewStore, bool) {
	vs, ok := s.store.(store.QueueViewStore)
	return vs, ok
}

// listQueueViewInfos returns the workspace saved views, empty when the store
// does not support them.
func (s *Server) listQueueViewInfos(r *http.Request, workspaceID store.ID) []QueueViewInfo {
	vs, ok := s.queueViewStore()
	if !ok {
		return []QueueViewInfo{}
	}
	views, err := vs.ListQueueViews(r.Context(), workspaceID)
	if err != nil {
		return []QueueViewInfo{}
	}
	out := make([]QueueViewInfo, 0, len(views))
	for _, v := range views {
		out = append(out, toQueueViewInfo(v))
	}
	return out
}

// resolveQueueWorkspace resolves the workspace for queue routes the same way
// the digest and posture handlers do.
func (s *Server) resolveQueueWorkspace(r *http.Request) (string, string, *Problem) {
	workspaceID, prob := s.authRequired(r)
	if prob != nil {
		return "", "", prob
	}
	displayWS := r.URL.Query().Get("workspace")
	if displayWS == "" {
		if workspaceID != "" {
			displayWS = workspaceID
		} else {
			s.metaMu.RLock()
			displayWS = s.meta.Workspace
			s.metaMu.RUnlock()
		}
	}
	if workspaceID == "" {
		workspaceID = s.resolveWorkspace(r.Context(), displayWS)
	}
	return workspaceID, displayWS, nil
}

// parseQueueFilters reads and validates the queue filter query parameters.
// Explicit parameters override the base filters (usually a saved view).
func parseQueueFilters(r *http.Request, base store.QueueFilters) (store.QueueFilters, *time.Time, *Problem) {
	f := base
	q := r.URL.Query()
	if v := strings.TrimSpace(q.Get("state")); v != "" {
		f.State = v
	}
	if v := strings.TrimSpace(q.Get("authorAssociation")); v != "" {
		f.AuthorAssociation = v
	}
	if v := strings.TrimSpace(q.Get("repository")); v != "" {
		f.Repository = v
	}
	for _, key := range []string{"minRiskLevel", "riskLevel"} {
		raw := strings.TrimSpace(q.Get(key))
		if raw == "" {
			continue
		}
		var n int
		if _, err := fmt.Sscanf(raw, "%d", &n); err != nil || n < 0 || n > 5 {
			return f, nil, InvalidInput(routeOf(r), fmt.Sprintf("%s must be an integer 0..5", key))
		}
		if key == "minRiskLevel" {
			f.MinRiskLevel = n
		} else {
			f.RiskLevel = n
		}
	}
	if err := f.Validate(); err != nil {
		return f, nil, InvalidInput(routeOf(r), err.Error())
	}
	var asOf *time.Time
	if raw := strings.TrimSpace(q.Get("asOf")); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return f, nil, InvalidInput(routeOf(r), "asOf must be RFC3339")
		}
		t := parsed.UTC()
		asOf = &t
	}
	return f, asOf, nil
}

// handleGetWorkspaceQueue serves GET /v1/workspace/queue (read capability).
// In team mode only repositories the caller can read contribute items;
// out-of-scope repositories are omitted, and an explicit repository filter
// outside the caller's scope returns 404.
func (s *Server) handleGetWorkspaceQueue(w http.ResponseWriter, r *http.Request) {
	workspaceID, displayWS, prob := s.resolveQueueWorkspace(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	if workspaceID == "" {
		writeProblem(w, Forbidden(routeOf(r), "workspace-wide membership required"))
		return
	}

	// Optional saved view supplies the base filters; explicit query
	// parameters override them.
	base := store.QueueFilters{}
	appliedView := ""
	if viewRef := strings.TrimSpace(r.URL.Query().Get("view")); viewRef != "" {
		vs, ok := s.queueViewStore()
		if !ok {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("saved view %q not found", viewRef)))
			return
		}
		views, err := vs.ListQueueViews(r.Context(), store.ID(workspaceID))
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), "list saved views failed"))
			return
		}
		var found *store.QueueSavedView
		for _, v := range views {
			if string(v.ID) == viewRef || v.Name == viewRef {
				found = v
				break
			}
		}
		if found == nil {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("saved view %q not found", viewRef)))
			return
		}
		base = found.Filters
		appliedView = string(found.ID)
	}

	filters, asOf, prob := parseQueueFilters(r, base)
	if prob != nil {
		writeProblem(w, prob)
		return
	}

	// Team mode repository scoping: only repositories the caller can read
	// contribute queue items.
	repos, err := s.store.ListRepositories(r.Context(), store.ID(workspaceID))
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "list repositories failed"))
		return
	}
	allowed := s.filterRepositoriesForCaller(r, repos)
	if filters.Repository != "" {
		parts := strings.SplitN(filters.Repository, "/", 2)
		repo, err := s.store.FindRepository(r.Context(), strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("repository %s not found", filters.Repository)))
				return
			}
			writeProblem(w, internalServerError(routeOf(r), "find repository failed"))
			return
		}
		if prob := s.checkRepoObject(r, workspaceID, repo, fmt.Sprintf("repository %s not found", filters.Repository), fmt.Sprintf("caller lacks access to repository %s", filters.Repository)); prob != nil {
			writeProblem(w, prob)
			return
		}
		allowed = []*store.Repository{repo}
	}
	repoIDs := make([]store.ID, 0, len(allowed))
	for _, repo := range allowed {
		repoIDs = append(repoIDs, repo.ID)
	}

	in, err := store.CollectQueueInput(r.Context(), s.store, store.ID(workspaceID), repoIDs)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "collect queue facts failed"))
		return
	}
	queue, err := store.BuildQueue(store.QueueInput{
		Snapshots: in.Snapshots,
		Runs:      in.Runs,
		AsOf:      asOf,
		Filters:   filters,
	})
	if err != nil {
		writeProblem(w, InvalidInput(routeOf(r), err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, WorkspaceQueueResponse{
		Workspace:          displayWS,
		Items:              queue.Items,
		Total:              queue.Total,
		Truncated:          queue.Truncated,
		InputTruncated:     queue.InputTruncated,
		IsEmpty:            queue.IsEmpty,
		AgeReference:       queue.AgeReference,
		AgeReferenceSource: queue.AgeReferenceSource,
		Filters:            filters,
		AppliedView:        appliedView,
		SavedViews:         s.listQueueViewInfos(r, store.ID(workspaceID)),
		ReadOnly:           true,
	})
}

// handleListQueueViews serves GET /v1/workspace/queue/views (read capability).
func (s *Server) handleListQueueViews(w http.ResponseWriter, r *http.Request) {
	workspaceID, displayWS, prob := s.resolveQueueWorkspace(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	if workspaceID == "" {
		writeProblem(w, Forbidden(routeOf(r), "workspace-wide membership required"))
		return
	}
	writeJSON(w, http.StatusOK, QueueViewListResponse{
		Workspace: displayWS,
		Views:     s.listQueueViewInfos(r, store.ID(workspaceID)),
	})
}

// handleCreateQueueView serves POST /v1/workspace/queue/views (review
// capability, workspace-wide membership in team mode). The actor comes from
// the verified auth context only. A queue.view.create audit event is
// recorded without filter content.
func (s *Server) handleCreateQueueView(w http.ResponseWriter, r *http.Request) {
	workspaceID, _, prob := s.resolveQueueWorkspace(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	if workspaceID == "" {
		writeProblem(w, Forbidden(routeOf(r), "workspace-wide membership required"))
		return
	}
	if prob := s.requireWorkspaceScope(r, store.ID(workspaceID)); prob != nil {
		writeProblem(w, prob)
		return
	}
	vs, ok := s.queueViewStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support queue saved views"))
		return
	}
	var req QueueViewCreateRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	name := strings.TrimSpace(req.Name)
	view := &store.QueueSavedView{
		ID:          store.NewID("qview_"),
		WorkspaceID: store.ID(workspaceID),
		Name:        name,
		Filters:     req.Filters,
		CreatedBy:   s.studioActor(r),
		CreatedAt:   time.Now().UTC(),
	}
	if err := view.Validate(); err != nil {
		writeProblem(w, InvalidInput(routeOf(r), "invalid saved view: name must be 1..80 printable characters and filters must be valid"))
		return
	}
	event := s.newAuditEvent(r, "queue.view.create", "queue_view", string(view.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = store.ID(workspaceID)
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	saved, err := vs.CreateQueueView(r.Context(), view)
	if err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			writeProblem(w, Conflict(routeOf(r), "a saved view with this name already exists in the workspace"))
			return
		}
		if errors.Is(err, store.ErrInvalidInput) {
			writeProblem(w, InvalidInput(routeOf(r), "invalid saved view or workspace view limit reached"))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), "create saved view failed"))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.Detail["name"] = saved.Name
	writeJSON(w, http.StatusOK, QueueViewResponse{View: toQueueViewInfo(saved)})
}

// handleDeleteQueueView serves DELETE /v1/workspace/queue/views/{viewId}
// (review capability, workspace-wide membership in team mode). A
// queue.view.delete audit event is recorded.
func (s *Server) handleDeleteQueueView(w http.ResponseWriter, r *http.Request) {
	workspaceID, _, prob := s.resolveQueueWorkspace(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	if workspaceID == "" {
		writeProblem(w, Forbidden(routeOf(r), "workspace-wide membership required"))
		return
	}
	if prob := s.requireWorkspaceScope(r, store.ID(workspaceID)); prob != nil {
		writeProblem(w, prob)
		return
	}
	vs, ok := s.queueViewStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support queue saved views"))
		return
	}
	viewID := store.ID(pathValue(r, "viewId"))
	if strings.TrimSpace(string(viewID)) == "" {
		writeProblem(w, InvalidInput(routeOf(r), "viewId is required"))
		return
	}
	event := s.newAuditEvent(r, "queue.view.delete", "queue_view", string(viewID), store.AuditOutcomeFailure)
	event.WorkspaceID = store.ID(workspaceID)
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	if err := vs.DeleteQueueView(r.Context(), store.ID(workspaceID), viewID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), "saved view not found"))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), "delete saved view failed"))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	writeJSON(w, http.StatusOK, QueueViewDeleteResponse{Deleted: true, ID: string(viewID)})
}
