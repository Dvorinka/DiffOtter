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
		NoticeDismissedAt:    repo.NoticeDismissedAt,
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
