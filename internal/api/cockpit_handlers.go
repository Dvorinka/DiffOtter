package api

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/settings"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func (s *Server) handleGetWorkspaceCockpit(w http.ResponseWriter, r *http.Request) {
	workspaceID, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	displayWS := r.URL.Query().Get("workspace")
	if displayWS == "" {
		s.metaMu.RLock()
		displayWS = s.meta.Workspace
		s.metaMu.RUnlock()
	}
	if workspaceID == "" {
		workspaceID = s.resolveWorkspace(r.Context(), displayWS)
	}
	if workspaceID == "" {
		if s.teamMode {
			writeProblem(w, Forbidden(routeOf(r), "workspace-wide membership required"))
			return
		}
	} else if prob := s.requireWorkspaceScope(r, store.ID(workspaceID)); prob != nil {
		writeProblem(w, prob)
		return
	}

	days := 15
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 365 {
			writeProblem(w, InvalidInput(routeOf(r), "days must be an integer between 1 and 365"))
			return
		}
		days = n
	}
	project := strings.TrimSpace(r.URL.Query().Get("project"))

	overrides, _ := s.loadRuntimeOverrides(r)
	eff := settings.EffectiveValues(overrides, os.LookupEnv)
	learning := store.CockpitLearningStatus{
		Enabled:         settings.ParseBool(eff["learnFromPastReviews"].Value, false),
		WindowDays:      settings.ParseInt(eff["learnWindowDays"].Value, 90),
		ExcludedAuthors: settings.ParseCSV(eff["learnExcludedAuthors"].Value),
	}

	cs, ok := s.store.(store.CockpitStore)
	if !ok {
		writeJSON(w, http.StatusOK, store.BuildCockpit(store.CockpitInput{
			Workspace: displayWS,
			Project:   project,
			Days:      days,
			Now:       time.Now().UTC(),
			Learning:  learning,
		}))
		return
	}
	payload, err := cs.GetWorkspaceCockpit(r.Context(), workspaceID, project, days, learning)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("workspace cockpit: %v", err)))
		return
	}
	if payload.Workspace == "" {
		payload.Workspace = displayWS
	}
	writeJSON(w, http.StatusOK, payload)
}
