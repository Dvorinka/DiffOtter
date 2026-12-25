package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const (
	maxSinceFiles    = 200
	maxSinceFindings = 100
)

// handleGetSnapshotSinceLastLook compares a stored snapshot with the previous
// stored snapshot for the same repository and pull request, using only stored
// patches, runs and findings. It is read-only and bounded; missing or partial
// evidence is reported explicitly and never presented as a clean comparison.
func (s *Server) handleGetSnapshotSinceLastLook(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	snap, repo, prob := s.authorizeSnapshot(r, pathValue(r, "snapshotId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ctx := r.Context()
	response := SnapshotSinceResponse{
		SnapshotID:        string(snap.ID),
		RepositoryID:      string(repo.ID),
		PullRequestNumber: snap.PullRequestNumber,
		CurrentHead:       snap.Head,
		Files:             []SinceFileChange{},
		Findings: SinceFindings{
			Added:   []SinceFinding{},
			Removed: []SinceFinding{},
		},
	}
	unavailable := func(reason string) {
		response.Available = false
		response.Reason = reason
		writeJSON(w, http.StatusOK, response)
	}
	if snap.PullRequestNumber <= 0 {
		unavailable("snapshot has no pull request number; push comparison requires a pull request snapshot")
		return
	}
	if !snap.Complete {
		unavailable("current snapshot is incomplete; a partial capture cannot be compared reliably")
		return
	}
	prev, ok, err := s.previousSnapshotForPR(ctx, snap, repo.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list snapshots: %v", err)))
		return
	}
	if !ok {
		unavailable("no previous snapshot is stored for this pull request")
		return
	}
	if _, _, prob := s.authorizeSnapshot(r, string(prev.ID), workspace); prob != nil {
		writeProblem(w, prob)
		return
	}
	response.PreviousSnapshotID = string(prev.ID)
	response.PreviousHead = prev.Head
	if !prev.Complete {
		unavailable("previous snapshot is incomplete; a partial capture cannot be compared reliably")
		return
	}
	if prev.Patch == nil && prev.PatchDigest != "" {
		unavailable("previous snapshot patch is no longer stored (retention pruned raw patch bytes)")
		return
	}

	sinceFiles, counts, total, truncated := compareSnapshotFiles(snap.Patch, prev.Patch)
	response.Available = true
	response.Files = sinceFiles
	response.FilesTotal = total
	response.FilesTruncated = truncated
	response.Counts = counts

	response.Findings = s.compareSnapshotFindings(ctx, snap, prev)
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) previousSnapshotForPR(ctx context.Context, current *store.Snapshot, repoID store.ID) (*store.Snapshot, bool, error) {
	type prSnapshotLister interface {
		ListSnapshotsMetaByPullRequest(ctx context.Context, repositoryID store.ID, pullRequestNumber int64) ([]*store.Snapshot, error)
	}
	var metas []*store.Snapshot
	var err error
	if lister, ok := s.store.(prSnapshotLister); ok {
		metas, err = lister.ListSnapshotsMetaByPullRequest(ctx, repoID, current.PullRequestNumber)
	} else {
		metas, err = s.listSnapshotsMeta(ctx, repoID)
	}
	if err != nil {
		return nil, false, err
	}
	filtered := make([]*store.Snapshot, 0, len(metas))
	for _, m := range metas {
		if m == nil || m.RepositoryID != repoID || m.PullRequestNumber != current.PullRequestNumber {
			continue
		}
		if m.ID == current.ID {
			filtered = append(filtered, current)
			continue
		}
		filtered = append(filtered, m)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if !filtered[i].CreatedAt.Equal(filtered[j].CreatedAt) {
			return filtered[i].CreatedAt.Before(filtered[j].CreatedAt)
		}
		return filtered[i].ID < filtered[j].ID
	})
	idx := -1
	for i, m := range filtered {
		if m.ID == current.ID {
			idx = i
			break
		}
	}
	if idx <= 0 {
		// Current metadata might be absent from the lister; fall back to the
		// newest snapshot strictly older than the current one.
		for i := len(metas) - 1; i >= 0; i-- {
			m := metas[i]
			if m == nil || m.ID == current.ID || m.RepositoryID != repoID || m.PullRequestNumber != current.PullRequestNumber {
				continue
			}
			if m.CreatedAt.Before(current.CreatedAt) || (m.CreatedAt.Equal(current.CreatedAt) && m.ID < current.ID) {
				idx = -1
				full, getErr := s.store.GetSnapshot(ctx, m.ID)
				if getErr != nil {
					return nil, false, getErr
				}
				return full, true, nil
			}
		}
		return nil, false, nil
	}
	prevID := filtered[idx-1].ID
	full, err := s.store.GetSnapshot(ctx, prevID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return full, true, nil
}

func compareSnapshotFiles(currentPatch, previousPatch []byte) ([]SinceFileChange, SinceCounts, int, bool) {
	current := map[string]patch.File{}
	previous := map[string]patch.File{}
	currentOrder := make([]string, 0)
	for _, f := range patch.Parse(currentPatch) {
		p := sinceFilePath(f)
		if p == "" {
			continue
		}
		if _, exists := current[p]; !exists {
			currentOrder = append(currentOrder, p)
		}
		current[p] = f
	}
	for _, f := range patch.Parse(previousPatch) {
		p := sinceFilePath(f)
		if p == "" {
			continue
		}
		previous[p] = f
	}
	paths := make([]string, 0, len(current)+len(previous))
	seen := map[string]bool{}
	for _, p := range currentOrder {
		if !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	for p := range previous {
		if !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)

	var counts SinceCounts
	files := make([]SinceFileChange, 0, len(paths))
	for _, p := range paths {
		cur, hasCur := current[p]
		prev, hasPrev := previous[p]
		entry := SinceFileChange{Path: p}
		if hasCur {
			entry.Added = len(cur.Added)
			entry.Deleted = cur.Deleted
		}
		if hasPrev {
			entry.PreviousAdded = len(prev.Added)
			entry.PreviousDeleted = prev.Deleted
		}
		entry.AddedDelta = entry.Added - entry.PreviousAdded
		entry.DeletedDelta = entry.Deleted - entry.PreviousDeleted
		switch {
		case hasCur && !hasPrev:
			entry.Change = "added"
			counts.FilesAdded++
		case !hasCur && hasPrev:
			entry.Change = "removed"
			counts.FilesRemoved++
		case fileContentDigest(cur) != fileContentDigest(prev):
			entry.Change = "changed"
			counts.FilesChanged++
		default:
			entry.Change = "unchanged"
			counts.FilesSame++
		}
		if hasCur {
			counts.LinesAdded += entry.Added
			counts.LinesDeleted += entry.Deleted
		}
		if hasPrev {
			counts.AddedLineDelta -= entry.PreviousAdded
			counts.DeletedLineDelta -= entry.PreviousDeleted
		}
		if hasCur {
			counts.AddedLineDelta += entry.Added
			counts.DeletedLineDelta += entry.Deleted
		}
		files = append(files, entry)
	}
	total := len(files)
	truncated := false
	if len(files) > maxSinceFiles {
		files = files[:maxSinceFiles]
		truncated = true
	}
	return files, counts, total, truncated
}

func sinceFilePath(f patch.File) string {
	if f.Path != "" {
		return f.Path
	}
	if f.OldPath != "" {
		return f.OldPath
	}
	return f.BinaryPath
}

func (s *Server) compareSnapshotFindings(ctx context.Context, current, previous *store.Snapshot) SinceFindings {
	out := SinceFindings{
		Added:   []SinceFinding{},
		Removed: []SinceFinding{},
	}
	curRun, curFindings, ok, err := s.latestRunFindings(ctx, current.ID)
	if err != nil {
		out.Reason = "current run findings could not be read"
		return out
	}
	if !ok {
		out.Reason = "current snapshot has no stored run findings yet"
		return out
	}
	prevRun, prevFindings, prevOK, err := s.latestRunFindings(ctx, previous.ID)
	if err != nil {
		out.Reason = "previous run findings could not be read"
		return out
	}
	if !prevOK {
		out.Reason = "previous snapshot has no stored run to compare findings against"
		return out
	}
	out.Available = true
	out.CurrentRunID = string(curRun.ID)
	out.PreviousRunID = string(prevRun.ID)

	currentByKey := map[string]*store.Finding{}
	for _, f := range curFindings {
		if f.Suppressed {
			continue
		}
		key := sinceFindingKey(f)
		if _, dup := currentByKey[key]; !dup {
			currentByKey[key] = f
		}
	}
	previousKeys := map[string]bool{}
	for _, f := range prevFindings {
		if f.Suppressed {
			continue
		}
		previousKeys[sinceFindingKey(f)] = true
	}
	var added []*store.Finding
	var unchanged int
	for key, finding := range currentByKey {
		if previousKeys[key] {
			unchanged++
			continue
		}
		added = append(added, finding)
	}
	for _, f := range prevFindings {
		if f.Suppressed {
			continue
		}
		if _, still := currentByKey[sinceFindingKey(f)]; !still {
			out.Removed = append(out.Removed, toSinceFinding(f))
		}
	}
	sort.Slice(added, func(i, j int) bool { return sinceFindingLess(added[i], added[j]) })
	for _, f := range added {
		out.Added = append(out.Added, toSinceFinding(f))
	}
	sort.Slice(out.Removed, func(i, j int) bool {
		return sinceFindingLessValues(out.Removed[i], out.Removed[j])
	})
	out.AddedCount = len(out.Added)
	out.RemovedCount = len(out.Removed)
	out.UnchangedCount = unchanged
	if len(out.Added) > maxSinceFindings {
		out.Added = out.Added[:maxSinceFindings]
		out.Truncated = true
	}
	if len(out.Removed) > maxSinceFindings {
		out.Removed = out.Removed[:maxSinceFindings]
		out.Truncated = true
	}
	return out
}

func (s *Server) latestRunFindings(ctx context.Context, snapshotID store.ID) (*store.Run, []*store.Finding, bool, error) {
	runs, err := s.store.ListRunsBySnapshot(ctx, snapshotID)
	if err != nil {
		return nil, nil, false, err
	}
	if len(runs) == 0 {
		return nil, nil, false, nil
	}
	latest := runs[len(runs)-1]
	findings, err := s.store.ListFindings(ctx, latest.ID)
	if err != nil {
		return nil, nil, false, err
	}
	return latest, findings, true, nil
}

func sinceFindingKey(f *store.Finding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\x00%s\x00%s", f.Severity, f.Category, f.Message)
	for _, e := range f.Evidence {
		fmt.Fprintf(&b, "\x00%s|%s|%d|%d", e.Path, e.Side, e.StartLine, e.EndLine)
	}
	return b.String()
}

func toSinceFinding(f *store.Finding) SinceFinding {
	ev := make([]Evidence, 0, len(f.Evidence))
	for _, e := range f.Evidence {
		ev = append(ev, Evidence{
			Path:      e.Path,
			Side:      Side(e.Side),
			StartLine: e.StartLine,
			EndLine:   e.EndLine,
		})
	}
	return SinceFinding{
		Severity: string(f.Severity),
		Category: f.Category,
		Message:  f.Message,
		Evidence: ev,
	}
}

func sinceFindingLess(a, b *store.Finding) bool {
	if len(a.Evidence) > 0 && len(b.Evidence) > 0 {
		ae, be := a.Evidence[0], b.Evidence[0]
		if ae.Path != be.Path {
			return ae.Path < be.Path
		}
		if ae.StartLine != be.StartLine {
			return ae.StartLine < be.StartLine
		}
	}
	if a.Severity != b.Severity {
		ra, rb := severityRankAPI(a.Severity), severityRankAPI(b.Severity)
		if ra != rb {
			return ra < rb
		}
		return a.Severity < b.Severity
	}
	if a.Category != b.Category {
		return a.Category < b.Category
	}
	return a.Message < b.Message
}

func sinceFindingLessValues(a, b SinceFinding) bool {
	if len(a.Evidence) > 0 && len(b.Evidence) > 0 {
		ae, be := a.Evidence[0], b.Evidence[0]
		if ae.Path != be.Path {
			return ae.Path < be.Path
		}
		if ae.StartLine != be.StartLine {
			return ae.StartLine < be.StartLine
		}
	}
	if a.Severity != b.Severity {
		ra, rb := severityRankAPI(review.Severity(a.Severity)), severityRankAPI(review.Severity(b.Severity))
		if ra != rb {
			return ra < rb
		}
		return a.Severity < b.Severity
	}
	if a.Category != b.Category {
		return a.Category < b.Category
	}
	return a.Message < b.Message
}

func severityRankAPI(s review.Severity) int {
	switch s {
	case review.SeverityError:
		return 0
	case review.SeverityWarning:
		return 1
	default:
		return 2
	}
}
