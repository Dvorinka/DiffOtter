package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

const (
	setupHTTPTimeout       = 15 * time.Second
	defaultProviderTimeout = 60 * time.Second
)

// ID extractors for api contract types (used by paginate).
func apiInstallationID(x *Installation) string        { return fmt.Sprintf("%d", x.ID) }
func apiRepositoryID(x *Repository) string            { return x.ID }
func apiPullRevisionID(x *PullRequestRevision) string { return x.SnapshotID }
func apiRunID(x *Run) string                          { return x.ID }
func apiFindingID(x *Finding) string                  { return x.ID }

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.metaMu.RLock()
	ver := s.meta.Version
	s.metaMu.RUnlock()
	writeJSON(w, http.StatusOK, healthResponse{Status: "ok", Version: ver})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	s.metaMu.RLock()
	ver := s.meta.Version
	s.metaMu.RUnlock()
	dbr, ok := s.store.(dbStatsReader)
	if !ok {
		writeJSON(w, http.StatusOK, ReadyResponse{Status: "ready", Version: ver})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	stats, err := dbr.DBStats(ctx)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, ReadyResponse{
			Status:  "not_ready",
			Version: ver,
			Reason:  "database readiness check failed",
		})
		return
	}
	if stats.PendingMigrations > 0 {
		writeJSON(w, http.StatusServiceUnavailable, ReadyResponse{
			Status:            "not_ready",
			Version:           ver,
			Reason:            fmt.Sprintf("%d migration(s) pending", stats.PendingMigrations),
			AppliedMigrations: stats.AppliedMigrations,
			PendingMigrations: stats.PendingMigrations,
		})
		return
	}
	writeJSON(w, http.StatusOK, ReadyResponse{
		Status:            "ready",
		Version:           ver,
		AppliedMigrations: stats.AppliedMigrations,
		PendingMigrations: 0,
	})
}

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

func (s *Server) handleGetRepository(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	owner := pathValue(r, "owner")
	name := pathValue(r, "repo")
	repo, err := s.store.FindRepository(r.Context(), owner, name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("repository %s/%s not found", owner, name)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get repository: %v", err)))
		return
	}
	if prob := s.checkRepoObject(r, workspace, repo, fmt.Sprintf("repository %s/%s not found", owner, name), fmt.Sprintf("caller lacks access to repository %s/%s", owner, name)); prob != nil {
		writeProblem(w, prob)
		return
	}
	writeJSON(w, http.StatusOK, toAPIRepository(repo))
}

func (s *Server) handleListPullRevisions(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	owner := pathValue(r, "owner")
	name := pathValue(r, "repo")
	repo, err := s.store.FindRepository(r.Context(), owner, name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("repository %s/%s not found", owner, name)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get repository: %v", err)))
		return
	}
	if prob := s.checkRepoObject(r, workspace, repo, fmt.Sprintf("repository %s/%s not found", owner, name), fmt.Sprintf("caller lacks access to repository %s/%s", owner, name)); prob != nil {
		writeProblem(w, prob)
		return
	}
	stateFilter := r.URL.Query().Get("state")
	hasCompleteFilter := false
	wantComplete := false
	if completeFilter := r.URL.Query().Get("complete"); completeFilter != "" {
		hasCompleteFilter = true
		wantComplete, err = strconv.ParseBool(completeFilter)
		if err != nil {
			writeProblem(w, InvalidInput(routeOf(r), "complete must be a boolean"))
			return
		}
	}
	snaps, err := s.listSnapshotsMeta(r.Context(), repo.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list snapshots: %v", err)))
		return
	}
	snapIDs := make([]store.ID, 0, len(snaps))
	for _, snap := range snaps {
		if hasCompleteFilter && snap.Complete != wantComplete {
			continue
		}
		snapIDs = append(snapIDs, snap.ID)
	}
	var latestRuns map[store.ID]*store.Run
	if b, ok := s.store.(latestRunsBatcher); ok {
		latestRuns, err = b.ListLatestRunsBySnapshots(r.Context(), snapIDs)
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list latest runs: %v", err)))
			return
		}
	}
	var revisions []*PullRequestRevision
	for _, snap := range snaps {
		if hasCompleteFilter && snap.Complete != wantComplete {
			continue
		}
		var rev *PullRequestRevision
		if latestRuns != nil {
			rev = snapshotToRevisionWithRun(snap, latestRuns[snap.ID])
		} else {
			rev, err = snapshotToRevision(r.Context(), s.store, snap)
			if err != nil {
				writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("build revision: %v", err)))
				return
			}
		}
		if stateFilter != "" && rev.LatestRun == nil {
			continue
		}
		if stateFilter != "" && string(rev.LatestRun.State) != stateFilter {
			continue
		}
		revisions = append(revisions, rev)
	}
	after, before := pageCursor(r)
	limit := parseLimit(r.URL.Query().Get("limit"))
	page, next := paginate(revisions, apiPullRevisionID, func(x *PullRequestRevision) time.Time { return x.CreatedAt }, after, before, limit)
	pageSnapIDs := make([]store.ID, 0, len(page))
	pageRunIDs := make([]store.ID, 0, len(page))
	for _, rev := range page {
		if rev.Complete {
			pageSnapIDs = append(pageSnapIDs, store.ID(rev.SnapshotID))
			if rev.LatestRun != nil {
				pageRunIDs = append(pageRunIDs, store.ID(rev.LatestRun.ID))
			}
		}
	}
	var reviewsBySnap map[store.ID][]*store.FileReview
	if b, ok := s.store.(fileReviewsBatcher); ok && len(pageSnapIDs) > 0 {
		reviewsBySnap, _ = b.ListFileReviewsBySnapshots(r.Context(), pageSnapIDs)
	}
	var findingsByRun map[store.ID][]*store.Finding
	if b, ok := s.store.(findingsBatcher); ok && len(pageRunIDs) > 0 {
		findingsByRun, _ = b.ListFindingsByRuns(r.Context(), pageRunIDs)
	}
	for _, rev := range page {
		if !rev.Complete {
			continue
		}
		fullSnap, err := s.store.GetSnapshot(r.Context(), store.ID(rev.SnapshotID))
		if err != nil {
			continue
		}
		if reviewsBySnap != nil || findingsByRun != nil {
			var frs []*store.FileReview
			if reviewsBySnap != nil {
				frs = reviewsBySnap[fullSnap.ID]
			} else if ws, ok := s.store.(WorkspaceStore); ok {
				frs, _ = ws.ListFileReviews(r.Context(), fullSnap.ID)
			}
			var fs []*store.Finding
			if rev.LatestRun != nil {
				if findingsByRun != nil {
					fs = findingsByRun[store.ID(rev.LatestRun.ID)]
				} else {
					fs, _ = s.store.ListFindings(r.Context(), store.ID(rev.LatestRun.ID))
				}
			}
			rev.Ribbon = buildRevisionRibbonFromData(fullSnap, frs, fs)
		} else {
			rev.Ribbon = buildRevisionRibbon(r.Context(), s.store, fullSnap, rev.LatestRun)
		}
	}
	writeJSON(w, http.StatusOK, PullRequestRevisionPage{
		Revisions:  page,
		Count:      len(page),
		NextCursor: next,
	})
}

func (s *Server) handleGetPullRevision(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	owner := pathValue(r, "owner")
	name := pathValue(r, "repo")
	pullStr := pathValue(r, "pullNumber")
	pullNum, err := strconv.ParseInt(pullStr, 10, 64)
	if err != nil || pullNum < 1 {
		writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("pull request %q not found", pullStr)))
		return
	}
	repo, err := s.store.FindRepository(r.Context(), owner, name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("repository %s/%s not found", owner, name)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get repository: %v", err)))
		return
	}
	if prob := s.checkRepoObject(r, workspace, repo, fmt.Sprintf("repository %s/%s not found", owner, name), fmt.Sprintf("caller lacks access to repository %s/%s", owner, name)); prob != nil {
		writeProblem(w, prob)
		return
	}
	snaps, err := s.listSnapshotsMeta(r.Context(), repo.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list snapshots: %v", err)))
		return
	}
	var latest *store.Snapshot
	for _, snap := range snaps {
		if snap.PullRequestNumber != pullNum {
			continue
		}
		if latest == nil || snap.CreatedAt.After(latest.CreatedAt) {
			latest = snap
		}
	}
	if latest == nil {
		writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("pull request %d not found", pullNum)))
		return
	}
	rev, err := snapshotToRevision(r.Context(), s.store, latest)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("build revision: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, rev)
}

func (s *Server) handleGetSnapshot(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	idStr := pathValue(r, "snapshotId")
	snap, err := s.store.GetSnapshot(r.Context(), store.ID(idStr))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("snapshot %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get snapshot: %v", err)))
		return
	}
	repo, err := s.store.GetRepository(r.Context(), snap.RepositoryID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("snapshot %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get repository: %v", err)))
		return
	}
	if prob := s.checkRepoObject(r, workspace, repo, fmt.Sprintf("snapshot %q not found", idStr), fmt.Sprintf("caller lacks access to snapshot %q", idStr)); prob != nil {
		writeProblem(w, prob)
		return
	}
	out, err := snapshotToOutput(r.Context(), s.store, snap)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("build snapshot: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	idStr := pathValue(r, "snapshotId")
	snap, err := s.store.GetSnapshot(r.Context(), store.ID(idStr))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("snapshot %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get snapshot: %v", err)))
		return
	}
	repo, err := s.store.GetRepository(r.Context(), snap.RepositoryID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("snapshot %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get repository: %v", err)))
		return
	}
	if prob := s.checkRepoObject(r, workspace, repo, fmt.Sprintf("snapshot %q not found", idStr), fmt.Sprintf("caller lacks access to snapshot %q", idStr)); prob != nil {
		writeProblem(w, prob)
		return
	}
	runs, err := s.store.ListRunsBySnapshot(r.Context(), snap.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list runs: %v", err)))
		return
	}
	var out []*Run
	for _, run := range runs {
		runOut, err := runToOutput(r.Context(), s.store, run)
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("build run: %v", err)))
			return
		}
		out = append(out, runOut)
	}
	after, before := pageCursor(r)
	limit := parseLimit(r.URL.Query().Get("limit"))
	page, next := paginate(out, apiRunID, func(x *Run) time.Time { return x.CreatedAt }, after, before, limit)
	writeJSON(w, http.StatusOK, RunPage{Runs: page, Count: len(page), NextCursor: next})
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	idStr := pathValue(r, "runId")
	run, err := s.store.GetRun(r.Context(), store.ID(idStr))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("run %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get run: %v", err)))
		return
	}
	snap, err := s.store.GetSnapshot(r.Context(), run.SnapshotID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("run %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get snapshot: %v", err)))
		return
	}
	repo, err := s.store.GetRepository(r.Context(), snap.RepositoryID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("run %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get repository: %v", err)))
		return
	}
	if prob := s.checkRepoObject(r, workspace, repo, fmt.Sprintf("run %q not found", idStr), fmt.Sprintf("caller lacks access to run %q", idStr)); prob != nil {
		writeProblem(w, prob)
		return
	}
	runOut, err := runToOutput(r.Context(), s.store, run)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("build run: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, runOut)
}

func (s *Server) handleListFindings(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	idStr := pathValue(r, "runId")
	run, err := s.store.GetRun(r.Context(), store.ID(idStr))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("run %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get run: %v", err)))
		return
	}
	snap, err := s.store.GetSnapshot(r.Context(), run.SnapshotID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("run %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get snapshot: %v", err)))
		return
	}
	repo, err := s.store.GetRepository(r.Context(), snap.RepositoryID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("run %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get repository: %v", err)))
		return
	}
	if prob := s.checkRepoObject(r, workspace, repo, fmt.Sprintf("run %q not found", idStr), fmt.Sprintf("caller lacks access to run %q", idStr)); prob != nil {
		writeProblem(w, prob)
		return
	}
	severityFilter := r.URL.Query().Get("severity")
	includeSuppressed := false
	if suppressedParam := r.URL.Query().Get("suppressed"); suppressedParam != "" {
		includeSuppressed, err = strconv.ParseBool(suppressedParam)
		if err != nil {
			writeProblem(w, InvalidInput(routeOf(r), "suppressed must be a boolean"))
			return
		}
	}
	findings, err := s.store.ListFindings(r.Context(), run.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list findings: %v", err)))
		return
	}
	var shown []*Finding
	var suppressed []*SuppressedFinding
	for _, f := range findings {
		if severityFilter != "" && string(f.Severity) != severityFilter {
			continue
		}
		out := toAPIFinding(f)
		if f.Suppressed {
			suppressed = append(suppressed, &SuppressedFinding{Finding: *out, Reason: f.SuppressionReason})
			continue
		}
		shown = append(shown, out)
	}
	if !includeSuppressed {
		suppressed = nil
	}
	after, before := pageCursor(r)
	limit := parseLimit(r.URL.Query().Get("limit"))
	page, next := paginate(shown, apiFindingID, func(x *Finding) time.Time { return x.CreatedAt }, after, before, limit)
	writeJSON(w, http.StatusOK, FindingPage{
		Findings:   page,
		Suppressed: suppressed,
		Count:      len(page),
		NextCursor: next,
	})
}

func (s *Server) handleGetFinding(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	idStr := pathValue(r, "findingId")
	f, err := s.store.GetFinding(r.Context(), store.ID(idStr))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("finding %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get finding: %v", err)))
		return
	}
	run, err := s.store.GetRun(r.Context(), f.RunID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("finding %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get run: %v", err)))
		return
	}
	snap, err := s.store.GetSnapshot(r.Context(), run.SnapshotID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("finding %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get snapshot: %v", err)))
		return
	}
	repo, err := s.store.GetRepository(r.Context(), snap.RepositoryID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("finding %q not found", idStr)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get repository: %v", err)))
		return
	}
	if prob := s.checkRepoObject(r, workspace, repo, fmt.Sprintf("finding %q not found", idStr), fmt.Sprintf("caller lacks access to finding %q", idStr)); prob != nil {
		writeProblem(w, prob)
		return
	}
	writeJSON(w, http.StatusOK, toAPIFinding(f))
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

// toAPIRepository converts a store repository to its API representation.
func toAPIRepository(repo *store.Repository) *Repository {
	return &Repository{
		ID:                   string(repo.ID),
		WorkspaceID:          string(repo.WorkspaceID),
		InstallationID:       repo.InstallationID,
		ProviderRepositoryID: string(repo.ProviderRepository),
		Owner:                repo.Owner,
		Name:                 repo.Name,
		FullName:             repo.FullName,
		RepositorySelection:  RepositorySelection(repo.RepositorySelection),
		AccessState:          AccessState(repo.AccessState),
		PublishEnabled:       repo.PublishEnabled,
		LastEventAt:          repo.LastEventAt,
		LastEventAction:      repo.LastEventAction,
		LastEventDeliveryID:  repo.LastEventDeliveryID,
		LastSuccessAt:        repo.LastSuccessAt,
		LastError:            repo.LastError,
		CreatedAt:            repo.CreatedAt,
	}
}

func toAPIIssueRefs(in []store.IssueRef) []IssueRef {
	if len(in) == 0 {
		return nil
	}
	out := make([]IssueRef, len(in))
	for i, ref := range in {
		out[i] = IssueRef{
			Number:      ref.Number,
			Title:       ref.Title,
			State:       ref.State,
			HTMLURL:     ref.HTMLURL,
			Labels:      append([]string(nil), ref.Labels...),
			BodyExcerpt: ref.BodyExcerpt,
		}
	}
	return out
}

func snapshotToRevisionWithRun(snap *store.Snapshot, latest *store.Run) *PullRequestRevision {
	rev := &PullRequestRevision{
		SnapshotID:        string(snap.ID),
		RepositoryID:      string(snap.RepositoryID),
		PullRequestNumber: snap.PullRequestNumber,
		PRTitle:           snap.PRTitle,
		PRAuthor:          snap.PRAuthor,
		PRURL:             snap.PRURL,
		BaseRef:           snap.BaseRef,
		HeadRef:           snap.HeadRef,
		IssueContext:      toAPIIssueRefs(snap.IssueContext),
		Base:              snap.Base,
		Head:              snap.Head,
		Mode:              Mode(snap.Mode),
		PatchDigest:       snap.PatchDigest,
		Complete:          snap.Complete,
		IncompleteReasons: snap.IncompleteReasons,
		CreatedAt:         snap.CreatedAt,
	}
	if latest != nil {
		rev.LatestRun = &RunSummary{
			ID:        string(latest.ID),
			State:     State(latest.State),
			Verdict:   Verdict(latest.Verdict),
			CreatedAt: latest.CreatedAt,
		}
		if latest.Coverage != nil {
			cov := FromReviewCoverage(*latest.Coverage)
			rev.Coverage = &cov
		}
	}
	return rev
}

// snapshotToRevision builds a PullRequestRevision from a snapshot, attaching
// the latest run summary and coverage.
func snapshotToRevision(ctx context.Context, st ReadStore, snap *store.Snapshot) (*PullRequestRevision, error) {
	runs, err := st.ListRunsBySnapshot(ctx, snap.ID)
	if err != nil {
		return nil, err
	}
	var latest *store.Run
	if len(runs) > 0 {
		latest = runs[0]
		for _, run := range runs[1:] {
			if run.CreatedAt.After(latest.CreatedAt) {
				latest = run
			}
		}
	}
	return snapshotToRevisionWithRun(snap, latest), nil
}

// snapshotToOutput builds a Snapshot from a store snapshot with latest run.
func snapshotToOutput(ctx context.Context, st ReadStore, snap *store.Snapshot) (*Snapshot, error) {
	out := &Snapshot{
		ID:                string(snap.ID),
		RepositoryID:      string(snap.RepositoryID),
		PullRequestNumber: snap.PullRequestNumber,
		PRTitle:           snap.PRTitle,
		PRAuthor:          snap.PRAuthor,
		PRURL:             snap.PRURL,
		BaseRef:           snap.BaseRef,
		HeadRef:           snap.HeadRef,
		IssueContext:      toAPIIssueRefs(snap.IssueContext),
		Mode:              Mode(snap.Mode),
		Base:              snap.Base,
		Head:              snap.Head,
		PatchDigest:       snap.PatchDigest,
		Complete:          snap.Complete,
		IncompleteReasons: snap.IncompleteReasons,
		CreatedAt:         snap.CreatedAt,
	}
	runs, err := st.ListRunsBySnapshot(ctx, snap.ID)
	if err != nil {
		return nil, err
	}
	if len(runs) > 0 {
		latest := runs[0]
		for _, run := range runs[1:] {
			if run.CreatedAt.After(latest.CreatedAt) {
				latest = run
			}
		}
		out.LatestRun = &RunSummary{
			ID:        string(latest.ID),
			State:     State(latest.State),
			Verdict:   Verdict(latest.Verdict),
			CreatedAt: latest.CreatedAt,
		}
	}
	return out, nil
}

// runToOutput builds a Run from a store run with findings counts.
func runToOutput(ctx context.Context, st ReadStore, run *store.Run) (*Run, error) {
	out := &Run{
		ID:                string(run.ID),
		SnapshotID:        string(run.SnapshotID),
		PolicyRevision:    run.PolicyRevision,
		PolicySource:      run.PolicySource,
		State:             State(run.State),
		Verdict:           Verdict(run.Verdict),
		IncompleteReasons: run.IncompleteReasons,
		Unanchored:        append([]review.UnanchoredFinding(nil), run.Unanchored...),
		Docstrings:        append([]review.DocstringSuggestion(nil), run.Docstrings...),
		CreatedAt:         run.CreatedAt,
		CompletedAt:       run.CompletedAt,
	}
	if run.MergeRisk != nil {
		risk := *run.MergeRisk
		risk.Reasons = append([]string(nil), run.MergeRisk.Reasons...)
		out.MergeRisk = &risk
	}
	out.PreMergeChecks = toAPIPreMergeChecks(ctx, st, run)
	out.FinishingTouches = append([]review.FinishingTouchRecipe(nil), run.FinishingTouches...)
	if run.Usage != nil {
		out.Usage = &RunUsage{
			Provider:          run.Usage.Provider,
			InputTokens:       run.Usage.InputTokens,
			OutputTokens:      run.Usage.OutputTokens,
			UsageKnown:        run.Usage.UsageKnown,
			UnknownReason:     run.Usage.UnknownReason,
			CostKnown:         run.Usage.CostKnown,
			CostUSD:           run.Usage.CostUSD,
			UnknownCostReason: run.Usage.UnknownCostReason,
			Basis:             run.Usage.Basis,
		}
	}
	if run.Coverage != nil {
		cov := FromReviewCoverage(*run.Coverage)
		out.Coverage = &cov
	}
	findings, err := st.ListFindings(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	for _, f := range findings {
		if f.Suppressed {
			out.SuppressedCount++
		} else {
			out.FindingsCount++
		}
	}
	return out, nil
}

// toAPIPreMergeChecks maps stored pre-merge check results to the API wire
// type and merges any durable ignore recorded for the run. An ignored check
// keeps its original status; it is never converted to pass.
func toAPIPreMergeChecks(ctx context.Context, st ReadStore, run *store.Run) []PreMergeCheckResult {
	if len(run.PreMergeChecks) == 0 {
		return nil
	}
	ignoreByCheck := map[string]*store.PreMergeCheckIgnore{}
	if ignores, err := st.ListPreMergeCheckIgnores(ctx, run.ID); err == nil {
		for _, ig := range ignores {
			ignoreByCheck[ig.CheckID] = ig
		}
	}
	out := make([]PreMergeCheckResult, 0, len(run.PreMergeChecks))
	for _, c := range run.PreMergeChecks {
		api := PreMergeCheckResult{
			ID:       c.ID,
			Title:    c.Title,
			Kind:     c.Kind,
			Mode:     c.Mode,
			Status:   c.Status,
			Detail:   c.Detail,
			Evidence: append([]string(nil), c.Evidence...),
		}
		if ig, ok := ignoreByCheck[c.ID]; ok {
			api.Ignored = &PreMergeCheckIgnore{
				Reason:    ig.Reason,
				Actor:     ig.Actor,
				ActorID:   string(ig.ActorID),
				CreatedAt: ig.CreatedAt,
			}
		}
		out = append(out, api)
	}
	return out
}

// mergeStoredCheckIgnores merges durable ignores into review-typed check
// results (used by export rendering) without changing any status.
func mergeStoredCheckIgnores(ctx context.Context, st ReadStore, run *store.Run, checks []review.PreMergeCheckResult) []review.PreMergeCheckResult {
	if len(checks) == 0 {
		return nil
	}
	ignores, err := st.ListPreMergeCheckIgnores(ctx, run.ID)
	if err != nil || len(ignores) == 0 {
		return checks
	}
	ignoreByCheck := map[string]*store.PreMergeCheckIgnore{}
	for _, ig := range ignores {
		ignoreByCheck[ig.CheckID] = ig
	}
	out := make([]review.PreMergeCheckResult, len(checks))
	for i, c := range checks {
		out[i] = c
		if ig, ok := ignoreByCheck[c.ID]; ok {
			out[i].Ignored = &review.PreMergeCheckIgnore{
				Reason:    ig.Reason,
				Actor:     ig.Actor,
				ActorID:   string(ig.ActorID),
				CreatedAt: ig.CreatedAt,
			}
		}
	}
	return out
}

// toAPIFinding builds an api.Finding from a store finding.
func toAPIFinding(f *store.Finding) *Finding {
	disposition := f.Disposition
	if disposition == "" {
		disposition = store.DispositionOpen
	}
	version := f.Version
	if version <= 0 {
		version = 1
	}
	out := &Finding{
		ID:              string(f.ID),
		RunID:           string(f.RunID),
		Severity:        Severity(f.Severity),
		Category:        f.Category,
		Message:         f.Message,
		Suppressed:      f.Suppressed,
		Disposition:     disposition,
		DispositionNote: f.DispositionNote,
		DispositionBy:   f.DispositionBy,
		DispositionAt:   f.DispositionAt,
		Version:         version,
		CreatedAt:       f.CreatedAt,
	}
	for _, e := range f.Evidence {
		out.Evidence = append(out.Evidence, Evidence{
			Path:      e.Path,
			Side:      Side(e.Side),
			StartLine: e.StartLine,
			EndLine:   e.EndLine,
		})
	}
	for _, s := range f.Suggestions {
		out.Suggestions = append(out.Suggestions, Suggestion{
			Title:     s.Title,
			Summary:   s.Summary,
			Path:      s.Path,
			Side:      Side(s.Side),
			StartLine: s.StartLine,
			EndLine:   s.EndLine,
			Diff:      s.Diff,
		})
	}
	return out
}

// SetupConfigResponse is returned by GET /v1/setup with redacted secrets,
// presence booleans, and only the basename of the operator config file.
type SetupConfigResponse struct {
	ProviderURL            string   `json:"providerUrl"`
	ProviderModel          string   `json:"providerModel"`
	ProviderAPIKey         string   `json:"providerApiKey,omitempty"`
	ProviderAllowPrivate   bool     `json:"providerAllowPrivateHttp"`
	FallbackModels         []string `json:"fallbackModels"`
	FallbackURL            string   `json:"fallbackProviderUrl"`
	FallbackAPIKey         string   `json:"fallbackProviderApiKey,omitempty"`
	GitHubAppID            string   `json:"githubAppId"`
	GitHubAppPrivateKey    string   `json:"githubAppPrivateKey,omitempty"`
	GitHubWebhookSecret    string   `json:"githubWebhookSecret,omitempty"`
	GitHubAPIBaseURL       string   `json:"githubApiBaseUrl"`
	GitHubInstallationID   int64    `json:"githubInstallationId"`
	DSN                    string   `json:"dsn"`
	APIToken               string   `json:"apiToken,omitempty"`
	APIBaseURL             string   `json:"apiBaseUrl"`
	PublishEnabled         bool     `json:"publishEnabled"`
	AutoPublishMode        string   `json:"autoPublishMode"`
	ProviderAPIKeySet      bool     `json:"providerApiKeySet"`
	FallbackAPIKeySet      bool     `json:"fallbackProviderApiKeySet"`
	GitHubAppPrivateKeySet bool     `json:"githubAppPrivateKeySet"`
	GitHubWebhookSecretSet bool     `json:"githubWebhookSecretSet"`
	APITokenSet            bool     `json:"apiTokenSet"`
	DSNSet                 bool     `json:"dsnSet"`
	ConfigFile             string   `json:"configFile"`
}

// SetupConfigUpdateRequest is accepted by POST /v1/setup. Leaving a secret
// blank or sending the redacted placeholder preserves the existing value
// unless the matching clearSecrets flag is true.
type SetupConfigUpdateRequest struct {
	ProviderURL          string                   `json:"providerUrl"`
	ProviderModel        string                   `json:"providerModel"`
	ProviderAPIKey       string                   `json:"providerApiKey,omitempty"`
	ProviderAllowPrivate bool                     `json:"providerAllowPrivateHttp"`
	FallbackModels       []string                 `json:"fallbackModels"`
	FallbackURL          string                   `json:"fallbackProviderUrl"`
	FallbackAPIKey       string                   `json:"fallbackProviderApiKey,omitempty"`
	GitHubAppID          string                   `json:"githubAppId"`
	GitHubAppPrivateKey  string                   `json:"githubAppPrivateKey,omitempty"`
	GitHubWebhookSecret  string                   `json:"githubWebhookSecret,omitempty"`
	GitHubAPIBaseURL     string                   `json:"githubApiBaseUrl"`
	GitHubInstallationID int64                    `json:"githubInstallationId"`
	DSN                  string                   `json:"dsn"`
	APIToken             string                   `json:"apiToken,omitempty"`
	APIBaseURL           string                   `json:"apiBaseUrl"`
	PublishEnabled       bool                     `json:"publishEnabled"`
	AutoPublishMode      string                   `json:"autoPublishMode"`
	ClearSecrets         configstore.ClearSecrets `json:"clearSecrets,omitempty"`
}

type setupVerifyResponse struct {
	Healthy bool         `json:"healthy"`
	Checks  []setupCheck `json:"checks"`
}

type setupCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

func (s *Server) setupConfigPath() string {
	if s.configPath != "" {
		return s.configPath
	}
	return configstore.DefaultPath()
}

func (s *Server) handleGetSetup(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	path := s.setupConfigPath()
	cfg, err := configstore.Read(path)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("read config: %v", err)))
		return
	}
	red := configstore.Redacted(cfg)
	status := configstore.StatusOf(cfg)
	fallbacks := red.FallbackModels
	if fallbacks == nil {
		fallbacks = []string{}
	}
	autoMode := red.AutoPublishMode
	if autoMode == "" {
		autoMode = "off"
	}
	writeJSON(w, http.StatusOK, SetupConfigResponse{
		ProviderURL:            red.ProviderURL,
		ProviderModel:          red.ProviderModel,
		ProviderAPIKey:         red.ProviderAPIKey,
		ProviderAllowPrivate:   red.ProviderAllowPrivate,
		FallbackModels:         fallbacks,
		FallbackURL:            red.FallbackURL,
		FallbackAPIKey:         red.FallbackAPIKey,
		GitHubAppID:            red.GitHubAppID,
		GitHubAppPrivateKey:    red.GitHubAppPrivateKey,
		GitHubWebhookSecret:    red.GitHubWebhookSecret,
		GitHubAPIBaseURL:       red.GitHubAPIBaseURL,
		GitHubInstallationID:   red.GitHubInstallationID,
		DSN:                    red.DSN,
		APIToken:               red.APIToken,
		APIBaseURL:             red.APIBaseURL,
		PublishEnabled:         red.PublishEnabled,
		AutoPublishMode:        autoMode,
		ProviderAPIKeySet:      status.ProviderAPIKeySet,
		FallbackAPIKeySet:      status.FallbackAPIKeySet,
		GitHubAppPrivateKeySet: status.GitHubAppPrivateKeySet,
		GitHubWebhookSecretSet: status.GitHubWebhookSecretSet,
		APITokenSet:            status.APITokenSet,
		DSNSet:                 status.DSNSet,
		ConfigFile:             filepath.Base(path),
	})
}

func (s *Server) handlePutSetup(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	event := s.newAuditEvent(r, "settings.setup.update", "settings", "operator-config", store.AuditOutcomeFailure)
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	defer func() { _ = r.Body.Close() }()
	var payload SetupConfigUpdateRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid config JSON: %v", err)))
		return
	}
	// Reject local filesystem paths over HTTP (LFI guard); require inline PEM text.
	if pk := strings.TrimSpace(payload.GitHubAppPrivateKey); pk != "" && pk != configstore.RedactedPlaceholder && !strings.Contains(pk, "-----BEGIN") {
		writeProblem(w, InvalidInput(routeOf(r), "githubAppPrivateKey must contain inline PEM text (file paths are not accepted over HTTP)"))
		return
	}
	path := s.setupConfigPath()
	existing, err := configstore.Read(path)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("read config: %v", err)))
		return
	}
	incoming := configstore.Config{
		ProviderURL:          payload.ProviderURL,
		ProviderModel:        payload.ProviderModel,
		ProviderAPIKey:       payload.ProviderAPIKey,
		ProviderAllowPrivate: payload.ProviderAllowPrivate,
		FallbackModels:       payload.FallbackModels,
		FallbackURL:          payload.FallbackURL,
		FallbackAPIKey:       payload.FallbackAPIKey,
		GitHubAppID:          payload.GitHubAppID,
		GitHubAppPrivateKey:  payload.GitHubAppPrivateKey,
		GitHubWebhookSecret:  payload.GitHubWebhookSecret,
		GitHubAPIBaseURL:     payload.GitHubAPIBaseURL,
		GitHubInstallationID: payload.GitHubInstallationID,
		DSN:                  payload.DSN,
		APIToken:             payload.APIToken,
		APIBaseURL:           payload.APIBaseURL,
		PublishEnabled:       payload.PublishEnabled,
		AutoPublishMode:      payload.AutoPublishMode,
	}
	merged := configstore.MergeUpdate(existing, incoming, payload.ClearSecrets)
	if err := configstore.Validate(merged); err != nil {
		writeProblem(w, InvalidInput(routeOf(r), err.Error()))
		return
	}
	if err := configstore.Write(path, merged); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("write config: %v", err)))
		return
	}
	// Hot-reload safe runtime fields from effective config (env > file).
	eff := configstore.ResolveEnv(merged)
	var nextGH *github.Client
	if eff.GitHubAppID != "" && eff.GitHubAppPrivateKey != "" {
		if key, err := github.ParseAppPrivateKey([]byte(eff.GitHubAppPrivateKey)); err == nil {
			baseURL := eff.GitHubAPIBaseURL
			if baseURL == "" {
				baseURL = github.DefaultAPIBaseURL
			}
			baseURL = strings.TrimRight(baseURL, "/")
			source := &github.AppTokenSource{BaseURL: baseURL, AppID: eff.GitHubAppID, PrivateKey: key}
			nextGH = &github.Client{
				BaseURL: baseURL,
				Token:   source.Token,
			}
		}
	}
	s.metaMu.Lock()
	s.publishGloballyEnabled = eff.PublishEnabled
	s.meta.PublishGloballyEnabled = eff.PublishEnabled
	s.meta.ShadowOnly = !eff.PublishEnabled
	s.meta.AutoPublishMode = eff.AutoPublishMode
	s.meta.FallbackModels = append([]string(nil), eff.FallbackModels...)
	if nextGH == nil {
		s.forge = nil
	} else {
		s.forge = nextGH
	}
	s.metaMu.Unlock()

	event.Outcome = store.AuditOutcomeSuccess
	writeJSON(w, http.StatusOK, setupVerifyResponse{
		Healthy: true,
		Checks:  []setupCheck{{Name: "config", Status: "ok", Detail: fmt.Sprintf("saved to %s (0600)", filepath.Base(path))}},
	})
}

func (s *Server) handleVerifySetup(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	path := s.setupConfigPath()
	fileCfg, err := configstore.Read(path)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("read config: %v", err)))
		return
	}
	eff := configstore.ResolveEnv(fileCfg)
	s.metaMu.RLock()
	ver := s.meta.Version
	s.metaMu.RUnlock()

	var checks []setupCheck
	add := func(name, status, detail string) {
		checks = append(checks, setupCheck{Name: name, Status: status, Detail: detail})
	}
	add("version", "ok", fmt.Sprintf("%s (result schema v1)", ver))

	// Validate config invariants (incl. SSRF endpoint guards) before dialing anything.
	cfgErr := configstore.Validate(eff)

	// Provider check: validate by constructing the provider chain (no request sent).
	if eff.ProviderURL == "" && eff.ProviderModel == "" && len(eff.FallbackModels) == 0 {
		add("provider", "warn", "not configured (offline deterministic review only); configure in Setup")
	} else {
		_, err := engine.BuildProviderChain(engine.ProviderChainConfig{
			Endpoint:         eff.ProviderURL,
			Model:            eff.ProviderModel,
			APIKey:           eff.ProviderAPIKey,
			Timeout:          defaultProviderTimeout,
			AllowPrivateHTTP: eff.ProviderAllowPrivate,
			FallbackModels:   eff.FallbackModels,
			FallbackEndpoint: eff.FallbackURL,
			FallbackAPIKey:   eff.FallbackAPIKey,
		})
		if err != nil {
			add("provider", "fail", err.Error())
		} else {
			detail := "endpoint configured; primary key never sent to a different endpoint"
			if len(eff.FallbackModels) > 0 {
				detail = fmt.Sprintf("endpoint configured with %d fallback model(s)", len(eff.FallbackModels))
			}
			if eff.ProviderAllowPrivate {
				detail += "; private-LAN HTTP enabled"
			}
			add("provider", "ok", detail)
		}
	}

	// GitHub App check: validate URL first, then mint JWT and call GET /app.
	if cfgErr != nil && strings.Contains(cfgErr.Error(), "githubApiBaseUrl") {
		add("github-app", "fail", cfgErr.Error())
	} else if eff.GitHubAppID == "" {
		add("github-app", "warn", "not configured; configure in Setup")
	} else if eff.GitHubAppPrivateKey == "" {
		add("github-app", "fail", "GitHub App ID set but no private key")
	} else {
		key, err := github.ParseAppPrivateKey([]byte(eff.GitHubAppPrivateKey))
		if err != nil {
			add("github-app", "fail", err.Error())
		} else {
			baseURL := eff.GitHubAPIBaseURL
			if baseURL == "" {
				baseURL = github.DefaultAPIBaseURL
			}
			baseURL = strings.TrimRight(baseURL, "/")
			source := &github.AppTokenSource{BaseURL: baseURL, AppID: eff.GitHubAppID, PrivateKey: key}
			jwt, err := source.MintJWT()
			if err != nil {
				add("github-app", "fail", fmt.Sprintf("mint app JWT: %v", err))
			} else {
				client := forge.NoRedirectHTTPClient(nil, setupHTTPTimeout)
				req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, baseURL+"/app", nil)
				if err != nil {
					add("github-app", "fail", fmt.Sprintf("build request: %v", err))
				} else {
					req.Header.Set("Authorization", "Bearer "+jwt)
					req.Header.Set("Accept", "application/vnd.github+json")
					req.Header.Set("X-GitHub-Api-Version", github.APIVersion)
					resp, err := client.Do(req)
					if err != nil {
						add("github-app", "fail", fmt.Sprintf("GET /app: %v", err))
					} else {
						defer func() { _ = resp.Body.Close() }()
						if resp.StatusCode != http.StatusOK {
							add("github-app", "fail", fmt.Sprintf("GET /app returned HTTP %d", resp.StatusCode))
						} else {
							add("github-app", "ok", fmt.Sprintf("GitHub accepted JWT for app %s", eff.GitHubAppID))
							if eff.GitHubInstallationID > 0 {
								tok, err := source.Token(r.Context(), eff.GitHubInstallationID)
								if err != nil {
									add("github-installation", "fail", fmt.Sprintf("exchange installation token: %v", err))
								} else {
									req2, err := http.NewRequestWithContext(r.Context(), http.MethodGet, baseURL+"/installation/repositories?per_page=1", nil)
									if err != nil {
										add("github-installation", "fail", fmt.Sprintf("build request: %v", err))
									} else {
										req2.Header.Set("Authorization", "Bearer "+tok)
										req2.Header.Set("Accept", "application/vnd.github+json")
										req2.Header.Set("X-GitHub-Api-Version", github.APIVersion)
										resp2, err := client.Do(req2)
										if err != nil {
											add("github-installation", "fail", fmt.Sprintf("GET /installation/repositories: %v", err))
										} else {
											defer func() { _ = resp2.Body.Close() }()
											if resp2.StatusCode != http.StatusOK {
												add("github-installation", "fail", fmt.Sprintf("installation token rejected (HTTP %d)", resp2.StatusCode))
											} else {
												add("github-installation", "ok", fmt.Sprintf("installation %d token exchange OK", eff.GitHubInstallationID))
											}
										}
									}
								}
							} else {
								add("github-installation", "warn", "no installation ID configured")
							}
						}
					}
				}
			}
		}
	}

	if strings.TrimSpace(eff.GitHubWebhookSecret) != "" {
		add("webhook-secret", "ok", "webhook HMAC secret configured")
	} else {
		add("webhook-secret", "warn", "not configured; webhook ingress requires a signing secret")
	}

	// Database check.
	if eff.DSN == "" {
		add("database", "warn", "no DSN configured; local/demo modes do not need Postgres")
	} else {
		st, err := postgres.Open(eff.DSN)
		if err != nil {
			add("database", "fail", err.Error())
		} else {
			defer func() { _ = st.Close() }()
			stats, err := st.DBStats(r.Context())
			if err != nil {
				add("database", "fail", err.Error())
			} else if stats.PendingMigrations > 0 {
				add("database", "fail", fmt.Sprintf("%d migration(s) pending", stats.PendingMigrations))
			} else {
				add("database", "ok", fmt.Sprintf("migrations current (%d applied)", stats.AppliedMigrations))
			}
		}
	}

	if cfgErr != nil && !strings.Contains(cfgErr.Error(), "githubApiBaseUrl") {
		add("publishing", "fail", cfgErr.Error())
	} else if eff.PublishEnabled {
		add("publishing", "ok", fmt.Sprintf("enabled (auto-publish mode: %s; per-repo opt-in still required)", eff.AutoPublishMode))
	} else {
		add("publishing", "ok", fmt.Sprintf("shadow mode active (publishing disabled; auto-publish mode: %s)", eff.AutoPublishMode))
	}

	healthy := true
	for _, c := range checks {
		if c.Status == "fail" {
			healthy = false
		}
	}
	writeJSON(w, http.StatusOK, setupVerifyResponse{Healthy: healthy, Checks: checks})
}
