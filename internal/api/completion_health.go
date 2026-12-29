package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

type completionHealthStore interface {
	GetCompletionHealth(ctx context.Context, workspaceID store.ID, rng store.DigestRange) (*store.CompletionHealth, error)
}

func (s *Server) computeCompletionHealth(ctx context.Context, wsID store.ID, rng store.DigestRange) (*store.CompletionHealth, error) {
	if chs, ok := s.store.(completionHealthStore); ok {
		return chs.GetCompletionHealth(ctx, wsID, rng)
	}
	ws, ok := s.workspaceStore()
	if !ok {
		return store.BuildCompletionHealth(nil), nil
	}
	repos, err := ws.ListRepositories(ctx, wsID)
	if err != nil {
		return nil, err
	}
	var facts []store.CompletionRunFact
	for _, repo := range repos {
		snaps, err := ws.ListSnapshots(ctx, repo.ID)
		if err != nil {
			return nil, err
		}
		for _, snap := range snaps {
			runs, err := ws.ListRunsBySnapshot(ctx, snap.ID)
			if err != nil {
				return nil, err
			}
			for _, r := range runs {
				if !rng.Contains(r.CreatedAt) {
					continue
				}
				skipped := 0
				if r.Coverage != nil {
					skipped = len(r.Coverage.Skipped)
				}
				facts = append(facts, store.CompletionRunFact{
					State:             string(r.State),
					Verdict:           string(r.Verdict),
					SkippedFiles:      skipped,
					IncompleteReasons: r.IncompleteReasons,
				})
			}
		}
	}
	return store.BuildCompletionHealth(facts), nil
}

func (s *Server) handleGetCompletionHealth(w http.ResponseWriter, r *http.Request) {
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
	rng, err := store.ParseDigestRange(r.URL.Query().Get("from"), r.URL.Query().Get("to"), time.Now())
	if err != nil {
		writeProblem(w, InvalidInput(routeOf(r), err.Error()))
		return
	}
	health, err := s.computeCompletionHealth(r.Context(), store.ID(workspaceID), rng)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "completion health failed"))
		return
	}
	writeJSON(w, http.StatusOK, health)
}
