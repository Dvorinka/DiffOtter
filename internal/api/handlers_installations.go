package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func (s *Server) handleListInstallations(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	stored, err := s.store.ListInstallations(r.Context())
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list installations: %v", err)))
		return
	}
	items := make([]*Installation, 0, len(stored))
	for _, in := range stored {
		items = append(items, toAPIInstallation(in))
	}
	if workspace != "" {
		repos, err := s.store.ListRepositories(r.Context(), store.ID(workspace))
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list repositories: %v", err)))
			return
		}
		present := make(map[int64]struct{}, len(repos))
		for _, repo := range repos {
			present[repo.InstallationID] = struct{}{}
		}
		filtered := items[:0]
		for _, inst := range items {
			if _, ok := present[inst.ID]; ok {
				filtered = append(filtered, inst)
			}
		}
		items = filtered
	}
	after, before := pageCursor(r)
	limit := parseLimit(r.URL.Query().Get("limit"))
	page, _ := paginate(items, apiInstallationID, func(*Installation) time.Time { return time.Time{} }, after, before, limit)
	var batchStats map[int64]store.InstallationStats
	if b, ok := s.store.(installationStatsBatcher); ok {
		if got, err := b.ListInstallationStatsBatch(r.Context()); err == nil {
			batchStats = got
		}
	}
	for _, inst := range page {
		if batchStats != nil {
			applyInstallationStats(inst, batchStats[inst.ID])
		} else {
			populateInstallationStats(r.Context(), s.store, inst)
		}
	}
	writeJSON(w, http.StatusOK, InstallationList{
		Installations: page,
		Count:         len(page),
	})
}

func (s *Server) handleGetInstallation(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	idStr := pathValue(r, "installationId")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("installation %q not found", idStr)))
		return
	}
	in, err := s.store.GetInstallation(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("installation %d not found", id)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get installation: %v", err)))
		return
	}
	if workspace != "" {
		repos, err := s.store.ListRepositoriesByInstallation(r.Context(), id)
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list repositories: %v", err)))
			return
		}
		allowed := false
		for _, repo := range repos {
			if string(repo.WorkspaceID) == workspace {
				allowed = true
				break
			}
		}
		if !allowed {
			writeProblem(w, Forbidden(routeOf(r), fmt.Sprintf("caller lacks access to installation %d", id)))
			return
		}
	}
	inst := toAPIInstallation(in)
	if b, ok := s.store.(installationStatsBatcher); ok {
		if got, err := b.ListInstallationStatsBatch(r.Context()); err == nil {
			applyInstallationStats(inst, got[inst.ID])
			writeJSON(w, http.StatusOK, inst)
			return
		}
	}
	populateInstallationStats(r.Context(), s.store, inst)
	writeJSON(w, http.StatusOK, inst)
}

func applyInstallationStats(inst *Installation, st store.InstallationStats) {
	inst.Repositories = &RepositoryCounts{
		Active:   st.ActiveRepos,
		Inactive: st.InactiveRepos,
	}
	inst.Snapshots = st.Snapshots
	inst.RunsPending = st.RunsPending
	inst.RunsTerminal = st.RunsTerminal
}

func populateInstallationStats(ctx context.Context, st ReadStore, inst *Installation) {
	repos, err := st.ListRepositoriesByInstallation(ctx, inst.ID)
	if err != nil {
		inst.Repositories = &RepositoryCounts{}
		return
	}
	counts := &RepositoryCounts{}
	snapshotsTotal := 0
	runsPending := 0
	runsTerminal := 0
	for _, repo := range repos {
		switch repo.AccessState {
		case store.RepositoryActive:
			counts.Active++
		case store.RepositoryInactive:
			counts.Inactive++
		}
		snaps, err := st.ListSnapshots(ctx, repo.ID)
		if ml, ok := st.(snapshotMetaLister); ok {
			snaps, err = ml.ListSnapshotsMeta(ctx, repo.ID)
		}
		if err != nil {
			continue
		}
		snapshotsTotal += len(snaps)
		for _, snap := range snaps {
			runs, err := st.ListRunsBySnapshot(ctx, snap.ID)
			if err != nil || len(runs) == 0 {
				continue
			}
			latest := runs[0]
			for _, run := range runs[1:] {
				if run.CreatedAt.After(latest.CreatedAt) {
					latest = run
				}
			}
			if latest.State == "pending" {
				runsPending++
			} else {
				runsTerminal++
			}
		}
	}
	inst.Repositories = counts
	inst.Snapshots = snapshotsTotal
	inst.RunsPending = runsPending
	inst.RunsTerminal = runsTerminal
}

func (s *Server) handleListInstallationRepositories(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	idStr := pathValue(r, "installationId")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("installation %q not found", idStr)))
		return
	}
	if _, err := s.store.GetInstallation(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("installation %d not found", id)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get installation: %v", err)))
		return
	}
	stored, err := s.store.ListRepositoriesByInstallation(r.Context(), id)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list repositories: %v", err)))
		return
	}
	items := make([]*Repository, 0, len(stored))
	for _, repo := range stored {
		items = append(items, toAPIRepository(repo))
	}
	if workspace != "" {
		filtered := items[:0]
		inWorkspace := false
		for _, repo := range items {
			if repo.WorkspaceID == workspace {
				filtered = append(filtered, repo)
				inWorkspace = true
			}
		}
		if !inWorkspace {
			writeProblem(w, Forbidden(routeOf(r), fmt.Sprintf("caller lacks access to installation %d in workspace %q", id, workspace)))
			return
		}
		items = filtered
	}
	accessState := r.URL.Query().Get("accessState")
	if accessState != "" {
		filtered := items[:0]
		for _, repo := range items {
			if string(repo.AccessState) == accessState {
				filtered = append(filtered, repo)
			}
		}
		items = filtered
	}
	after, before := pageCursor(r)
	limit := parseLimit(r.URL.Query().Get("limit"))
	page, next := paginate(items, apiRepositoryID, func(*Repository) time.Time { return time.Time{} }, after, before, limit)
	writeJSON(w, http.StatusOK, RepositoryPage{
		Repositories: page,
		Count:        len(page),
		NextCursor:   next,
	})
}

// toAPIInstallation converts a store installation to its API representation.
func toAPIInstallation(in *store.Installation) *Installation {
	return &Installation{
		ID:                  in.ID,
		AccountLogin:        in.AccountLogin,
		AccountType:         in.AccountType,
		RepositorySelection: RepositorySelection(in.RepositorySelection),
		Permissions:         in.Permissions,
		AccessState:         AccessState(in.AccessState),
		LastEventAt:         in.LastEventAt,
		LastEventAction:     in.LastEventAction,
		LastEventDeliveryID: in.LastEventDeliveryID,
		LastSuccessAt:       in.LastSuccessAt,
		LastError:           in.LastError,
	}
}
