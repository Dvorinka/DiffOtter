package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// Review looks: the built-in looks and the ones a workspace saved. Using a
// look means saving it as output.appearance in a policy override, so there is
// one source of truth for what a pull request gets.

// ReviewLookInfo is one saved look in API responses.
type ReviewLookInfo struct {
	ID         string                  `json:"id"`
	Name       string                  `json:"name"`
	Appearance policy.OutputAppearance `json:"appearance"`
	CreatedBy  string                  `json:"createdBy"`
	UpdatedAt  string                  `json:"updatedAt"`
}

// ReviewLooksResponse is returned by GET /v1/settings/looks.
type ReviewLooksResponse struct {
	BuiltIn []policy.Look    `json:"builtIn"`
	Saved   []ReviewLookInfo `json:"saved"`
	// ImageBaseURL is where this release's images are published. It is only a
	// suggestion: DiffOtter never uses it until somebody saves it.
	ImageBaseURL string `json:"imageBaseUrl"`
}

// ReviewLookSaveRequest is accepted by POST /v1/settings/looks.
type ReviewLookSaveRequest struct {
	Workspace  string                  `json:"workspace"`
	Name       string                  `json:"name"`
	Appearance policy.OutputAppearance `json:"appearance"`
}

// ReviewLookDeleteResponse is returned by DELETE /v1/settings/looks/{lookId}.
type ReviewLookDeleteResponse struct {
	Deleted bool   `json:"deleted"`
	ID      string `json:"id"`
}

var releaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// publishedImageBase is the public folder with the review images of a
// release. Unreleased builds point at the main branch.
func publishedImageBase(version string) string {
	ref := "main"
	if releaseVersion.MatchString(version) {
		ref = "v" + version
	}
	return "https://raw.githubusercontent.com/Dvorinka/DiffOtter/" + ref + "/assets/review"
}

func toReviewLookInfo(l *store.ReviewLook) (ReviewLookInfo, bool) {
	info := ReviewLookInfo{ID: string(l.ID), Name: l.Name, CreatedBy: l.CreatedBy, UpdatedAt: l.UpdatedAt.UTC().Format(time.RFC3339)}
	return info, json.Unmarshal(l.Appearance, &info.Appearance) == nil
}

// handleListLooks serves GET /v1/settings/looks (read capability).
func (s *Server) handleListLooks(w http.ResponseWriter, r *http.Request) {
	scope, prob := s.resolveStudioScope(r, "", "")
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	s.metaMu.RLock()
	version := s.meta.Version
	s.metaMu.RUnlock()
	resp := ReviewLooksResponse{BuiltIn: policy.BuiltInLooks(), Saved: []ReviewLookInfo{}, ImageBaseURL: publishedImageBase(version)}
	if ls, ok := s.store.(store.ReviewLookStore); ok {
		looks, err := ls.ListReviewLooks(r.Context(), scope.workspace.ID)
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), "list saved looks failed"))
			return
		}
		for _, l := range looks {
			if info, ok := toReviewLookInfo(l); ok {
				resp.Saved = append(resp.Saved, info)
			}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleSaveLook serves POST /v1/settings/looks (operate capability). Saving
// under an existing name replaces that look. The image address is a property
// of the install, so it is not stored with a look.
func (s *Server) handleSaveLook(w http.ResponseWriter, r *http.Request) {
	var req ReviewLookSaveRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	scope, prob := s.resolveStudioScope(r, req.Workspace, "")
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ls, ok := s.store.(store.ReviewLookStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support saved looks"))
		return
	}
	name := strings.TrimSpace(req.Name)
	for _, l := range policy.BuiltInLooks() {
		if strings.EqualFold(l.Name, name) {
			writeProblem(w, Conflict(routeOf(r), "that name belongs to a built-in look; choose another one"))
			return
		}
	}
	req.Appearance.HeroImageBaseURL = ""
	if err := req.Appearance.Validate(); err != nil {
		writeProblem(w, InvalidInput(routeOf(r), err.Error()))
		return
	}
	appearance, err := json.Marshal(req.Appearance)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "encode look failed"))
		return
	}
	look := &store.ReviewLook{ID: store.NewID("look_"), WorkspaceID: scope.workspace.ID, Name: name, Appearance: appearance, CreatedBy: s.studioActor(r)}
	if err := look.Validate(); err != nil {
		writeProblem(w, InvalidInput(routeOf(r), "a look needs a name of 1 to 60 characters"))
		return
	}
	event := s.newAuditEvent(r, "settings.look.save", "review_look", string(look.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = scope.workspace.ID
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	saved, err := ls.SaveReviewLook(r.Context(), look)
	if errors.Is(err, store.ErrInvalidInput) {
		writeProblem(w, InvalidInput(routeOf(r), "this workspace already has 50 saved looks; delete one first"))
		return
	}
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "save look failed"))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.TargetID = string(saved.ID)
	info, _ := toReviewLookInfo(saved)
	writeJSON(w, http.StatusOK, info)
}

// handleDeleteLook serves DELETE /v1/settings/looks/{lookId} (operate
// capability). Repositories that use the look keep their settings.
func (s *Server) handleDeleteLook(w http.ResponseWriter, r *http.Request) {
	scope, prob := s.resolveStudioScope(r, "", "")
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ls, ok := s.store.(store.ReviewLookStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support saved looks"))
		return
	}
	id := pathValue(r, "lookId")
	event := s.newAuditEvent(r, "settings.look.delete", "review_look", id, store.AuditOutcomeFailure)
	event.WorkspaceID = scope.workspace.ID
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	if err := ls.DeleteReviewLook(r.Context(), scope.workspace.ID, store.ID(id)); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), "saved look not found"))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), "delete look failed"))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	writeJSON(w, http.StatusOK, ReviewLookDeleteResponse{Deleted: true, ID: id})
}
