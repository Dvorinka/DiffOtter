package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

const (
	setupHTTPTimeout      = 15 * time.Second
	defaultProviderTimeout = 60 * time.Second
)

// ID extractors for api contract types (used by paginate).
func apiInstallationID(x *Installation) string        { return fmt.Sprintf("%d", x.ID) }
func apiRepositoryID(x *Repository) string            { return x.ID }
func apiPullRevisionID(x *PullRequestRevision) string { return x.SnapshotID }
func apiRunID(x *Run) string                          { return x.ID }
func apiFindingID(x *Finding) string                  { return x.ID }

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, healthResponse{Status: "ok", Version: "0.8.0"})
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
	for _, inst := range page {
		populateInstallationStats(r.Context(), s.store, inst)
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
	populateInstallationStats(r.Context(), s.store, inst)
	writeJSON(w, http.StatusOK, inst)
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
	if workspace != "" && string(repo.WorkspaceID) != workspace {
		writeProblem(w, Forbidden(routeOf(r), fmt.Sprintf("caller lacks access to repository %s/%s", owner, name)))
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
	if workspace != "" && string(repo.WorkspaceID) != workspace {
		writeProblem(w, Forbidden(routeOf(r), fmt.Sprintf("caller lacks access to repository %s/%s", owner, name)))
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
	var revisions []*PullRequestRevision
	for _, snap := range snaps {
		if hasCompleteFilter && snap.Complete != wantComplete {
			continue
		}
		rev, err := snapshotToRevision(r.Context(), s.store, snap)
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("build revision: %v", err)))
			return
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
	for _, rev := range page {
		if rev.Complete {
			if fullSnap, err := s.store.GetSnapshot(r.Context(), store.ID(rev.SnapshotID)); err == nil {
				rev.Ribbon = buildRevisionRibbon(r.Context(), s.store, fullSnap, rev.LatestRun)
			}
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
	if workspace != "" && string(repo.WorkspaceID) != workspace {
		writeProblem(w, Forbidden(routeOf(r), fmt.Sprintf("caller lacks access to repository %s/%s", owner, name)))
		return
	}
	snaps, err := s.store.ListSnapshots(r.Context(), repo.ID)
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
	if workspace != "" && string(repo.WorkspaceID) != workspace {
		writeProblem(w, Forbidden(routeOf(r), fmt.Sprintf("caller lacks access to snapshot %q", idStr)))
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
	if workspace != "" && string(repo.WorkspaceID) != workspace {
		writeProblem(w, Forbidden(routeOf(r), fmt.Sprintf("caller lacks access to snapshot %q", idStr)))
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
	if workspace != "" && string(repo.WorkspaceID) != workspace {
		writeProblem(w, Forbidden(routeOf(r), fmt.Sprintf("caller lacks access to run %q", idStr)))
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
	if workspace != "" && string(repo.WorkspaceID) != workspace {
		writeProblem(w, Forbidden(routeOf(r), fmt.Sprintf("caller lacks access to run %q", idStr)))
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
	if workspace != "" && string(repo.WorkspaceID) != workspace {
		writeProblem(w, Forbidden(routeOf(r), fmt.Sprintf("caller lacks access to finding %q", idStr)))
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

// snapshotToRevision builds a PullRequestRevision from a snapshot, attaching
// the latest run summary and coverage.
func snapshotToRevision(ctx context.Context, st ReadStore, snap *store.Snapshot) (*PullRequestRevision, error) {
	rev := &PullRequestRevision{
		SnapshotID:        string(snap.ID),
		RepositoryID:      string(snap.RepositoryID),
		PullRequestNumber: snap.PullRequestNumber,
		PRTitle:           snap.PRTitle,
		PRAuthor:          snap.PRAuthor,
		PRURL:             snap.PRURL,
		BaseRef:           snap.BaseRef,
		HeadRef:           snap.HeadRef,
		Base:              snap.Base,
		Head:              snap.Head,
		Mode:              Mode(snap.Mode),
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
	return rev, nil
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
		CreatedAt:         run.CreatedAt,
		CompletedAt:       run.CompletedAt,
	}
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
	return out
}

// setupConfigPayload is the JSON body for setup GET/PUT. Secrets are redacted
// on GET and accepted in full on PUT.
type setupConfigPayload struct {
	ProviderURL          string   `json:"providerUrl"`
	ProviderModel        string   `json:"providerModel"`
	ProviderAPIKey       string   `json:"providerApiKey,omitempty"`
	ProviderAllowPrivate bool     `json:"providerAllowPrivateHttp"`
	FallbackModels       []string `json:"fallbackModels"`
	FallbackURL          string   `json:"fallbackProviderUrl"`
	FallbackAPIKey       string   `json:"fallbackProviderApiKey,omitempty"`
	GitHubAppID          string   `json:"githubAppId"`
	GitHubAppPrivateKey  string   `json:"githubAppPrivateKey,omitempty"`
	GitHubWebhookSecret  string   `json:"githubWebhookSecret,omitempty"`
	GitHubAPIBaseURL     string   `json:"githubApiBaseUrl"`
	GitHubInstallationID int64    `json:"githubInstallationId"`
	DSN                  string   `json:"dsn"`
	PublishEnabled       bool     `json:"publishEnabled"`
	AutoPublishMode      string   `json:"autoPublishMode"`
}

type setupVerifyResponse struct {
	Healthy bool              `json:"healthy"`
	Checks  []setupCheck      `json:"checks"`
}

type setupCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

func (s *Server) handleGetSetup(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	path := s.configPath
	if path == "" {
		path = configstore.DefaultPath()
	}
	cfg, err := configstore.Read(path)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("read config: %v", err)))
		return
	}
	red := configstore.Redacted(cfg)
	writeJSON(w, http.StatusOK, setupConfigPayload{
		ProviderURL:          red.ProviderURL,
		ProviderModel:        red.ProviderModel,
		ProviderAPIKey:       red.ProviderAPIKey,
		ProviderAllowPrivate: red.ProviderAllowPrivate,
		FallbackModels:       red.FallbackModels,
		FallbackURL:          red.FallbackURL,
		FallbackAPIKey:       red.FallbackAPIKey,
		GitHubAppID:          red.GitHubAppID,
		GitHubAppPrivateKey:  red.GitHubAppPrivateKey,
		GitHubWebhookSecret:  red.GitHubWebhookSecret,
		GitHubAPIBaseURL:     red.GitHubAPIBaseURL,
		GitHubInstallationID: red.GitHubInstallationID,
		DSN:                  red.DSN,
		PublishEnabled:       red.PublishEnabled,
		AutoPublishMode:      red.AutoPublishMode,
	})
}

func (s *Server) handlePutSetup(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	path := s.configPath
	if path == "" {
		path = configstore.DefaultPath()
	}
	var payload setupConfigPayload
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("read body: %v", err)))
		return
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid config JSON: %v", err)))
		return
	}
	cfg := configstore.Config{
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
		PublishEnabled:       payload.PublishEnabled,
		AutoPublishMode:      payload.AutoPublishMode,
	}
	if err := configstore.Write(path, cfg); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("write config: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, setupVerifyResponse{Healthy: true, Checks: []setupCheck{{Name: "config", Status: "ok", Detail: fmt.Sprintf("written to %s", path)}}})
}

func (s *Server) handleVerifySetup(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	path := s.configPath
	if path == "" {
		path = configstore.DefaultPath()
	}
	fileCfg, err := configstore.Read(path)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("read config: %v", err)))
		return
	}

	var checks []setupCheck
	add := func(name, status, detail string) {
		checks = append(checks, setupCheck{Name: name, Status: status, Detail: detail})
	}
	add("version", "ok", "0.8.0 (result schema v1)")

	// Provider check: validate by constructing the provider (no request sent).
	endpoint := fileCfg.ProviderURL
	model := fileCfg.ProviderModel
	if endpoint == "" && model == "" && len(fileCfg.FallbackModels) == 0 {
		add("provider", "warn", "not configured (offline deterministic review only); configure in Setup")
	} else if endpoint == "" || model == "" {
		add("provider", "fail", "provider URL and model are both required")
	} else {
		_, err := engine.NewOpenAICompatible(engine.OpenAIConfig{
			Endpoint:         endpoint,
			Model:            model,
			APIKey:           fileCfg.ProviderAPIKey,
			Timeout:          defaultProviderTimeout,
			AllowPrivateHTTP: fileCfg.ProviderAllowPrivate,
		})
		if err != nil {
			add("provider", "fail", err.Error())
		} else {
			detail := "endpoint configured; primary key never sent to a different endpoint"
			if len(fileCfg.FallbackModels) > 0 {
				detail = fmt.Sprintf("endpoint configured with %d fallback model(s)", len(fileCfg.FallbackModels))
			}
			if fileCfg.ProviderAllowPrivate {
				detail += "; private-LAN HTTP enabled"
			}
			add("provider", "ok", detail)
		}
	}

	// GitHub App check: mint JWT and call GET /app.
	if fileCfg.GitHubAppID == "" {
		add("github-app", "warn", "not configured; configure in Setup")
	} else if fileCfg.GitHubAppPrivateKey == "" {
		add("github-app", "fail", "GitHub App ID set but no private key")
	} else {
		key, err := github.ParseAppPrivateKey([]byte(fileCfg.GitHubAppPrivateKey))
		if err != nil {
			add("github-app", "fail", err.Error())
		} else {
			baseURL := fileCfg.GitHubAPIBaseURL
			if baseURL == "" {
				baseURL = github.DefaultAPIBaseURL
			}
			baseURL = strings.TrimRight(baseURL, "/")
			source := &github.AppTokenSource{BaseURL: baseURL, AppID: fileCfg.GitHubAppID, PrivateKey: key}
			jwt, err := source.MintJWT()
			if err != nil {
				add("github-app", "fail", fmt.Sprintf("mint app JWT: %v", err))
			} else {
				client := &http.Client{Timeout: setupHTTPTimeout}
				req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, baseURL+"/app", nil)
				if err != nil {
					add("github-app", "fail", fmt.Sprintf("build request: %v", err))
				} else {
					req.Header.Set("Authorization", "Bearer "+jwt)
					req.Header.Set("Accept", "application/vnd.github+json")
					resp, err := client.Do(req)
					if err != nil {
						add("github-app", "fail", fmt.Sprintf("GET /app: %v", err))
					} else {
						defer func() { _ = resp.Body.Close() }()
						if resp.StatusCode != http.StatusOK {
							add("github-app", "fail", fmt.Sprintf("GET /app returned HTTP %d", resp.StatusCode))
						} else {
							add("github-app", "ok", fmt.Sprintf("GitHub accepted JWT for app %s", fileCfg.GitHubAppID))
							if fileCfg.GitHubInstallationID > 0 {
								tok, err := source.Token(r.Context(), fileCfg.GitHubInstallationID)
								if err != nil {
									add("github-installation", "fail", fmt.Sprintf("exchange installation token: %v", err))
								} else {
									req2, err := http.NewRequestWithContext(r.Context(), http.MethodGet, baseURL+"/installation/repositories?per_page=1", nil)
									if err != nil {
										add("github-installation", "fail", fmt.Sprintf("build request: %v", err))
									} else {
										req2.Header.Set("Authorization", "Bearer "+tok)
										req2.Header.Set("Accept", "application/vnd.github+json")
										resp2, err := client.Do(req2)
										if err != nil {
											add("github-installation", "fail", fmt.Sprintf("GET /installation/repositories: %v", err))
										} else {
											defer func() { _ = resp2.Body.Close() }()
											if resp2.StatusCode != http.StatusOK {
												add("github-installation", "fail", fmt.Sprintf("installation token rejected (HTTP %d)", resp2.StatusCode))
											} else {
												add("github-installation", "ok", fmt.Sprintf("installation %d token exchange OK", fileCfg.GitHubInstallationID))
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

	// Database check.
	if fileCfg.DSN == "" {
		add("database", "warn", "no DSN configured; local/demo modes do not need Postgres")
	} else {
		store, err := postgres.Open(fileCfg.DSN)
		if err != nil {
			add("database", "fail", err.Error())
		} else {
			defer func() { _ = store.Close() }()
			stats, err := store.DBStats(r.Context())
			if err != nil {
				add("database", "fail", err.Error())
			} else if stats.PendingMigrations > 0 {
				add("database", "fail", fmt.Sprintf("%d migration(s) pending", stats.PendingMigrations))
			} else {
				add("database", "ok", fmt.Sprintf("migrations current (%d applied)", stats.AppliedMigrations))
			}
		}
	}

	healthy := true
	for _, c := range checks {
		if c.Status == "fail" {
			healthy = false
		}
	}
	writeJSON(w, http.StatusOK, setupVerifyResponse{Healthy: healthy, Checks: checks})
}
