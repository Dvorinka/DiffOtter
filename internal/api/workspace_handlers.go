package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const maxAPIRequestBytes = 256 * 1024

func decodeJSONBody(r *http.Request, dst any) *Problem {
	defer func() { _ = r.Body.Close() }()
	dec := json.NewDecoder(io.LimitReader(r.Body, maxAPIRequestBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return InvalidInput(routeOf(r), fmt.Sprintf("invalid JSON body: %v", err))
	}
	return nil
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	s.metaMu.RLock()
	meta := s.meta
	s.metaMu.RUnlock()
	// The local checkout root feeds the Review Desk "Open in editor" links.
	// It is a local-mode, loopback-only detail: never expose filesystem paths
	// in demo, postgres or team responses, or to non-loopback callers even if
	// an operator bound a local-mode server to a public interface.
	if meta.Mode != "local" || !isLoopbackRemote(r.RemoteAddr) {
		meta.LocalRoot = ""
		meta.LocalStatePersistError = ""
	}
	if reporter, ok := s.store.(interface{ LocalStatePersistError() string }); ok {
		if meta.Mode == "local" && isLoopbackRemote(r.RemoteAddr) {
			meta.LocalStatePersistError = reporter.LocalStatePersistError()
		}
	}
	// Public provider chain summary: keep fallback models visible on the UI
	// without exposing credentials or managed-provider details.
	if eff, err := s.effectiveLegacyConfig(); err == nil {
		ws := s.resolveWorkspace(r.Context(), meta.Workspace)
		registryActive := false
		if ps, ok := s.store.(store.ProviderRegistryStore); ok {
			if list, lerr := ps.ListProviders(r.Context(), ws); lerr == nil && len(list) > 0 {
				registryActive = true
			}
		}
		legacy := buildLegacyProviderSummary(eff, registryActive)
		switch {
		case registryActive:
			meta.ProviderSource = "registry"
			meta.ProviderName = "Managed providers"
			meta.PrimaryModel = ""
			meta.FallbackModels = nil
			meta.ModelCount = 0
			meta.ProviderFreeOnly = false
		case legacy.Configured:
			meta.ProviderSource = "environment"
			meta.ProviderName = legacy.Name
			meta.PrimaryModel = legacy.ProviderModel
			meta.FallbackModels = append([]string{}, legacy.FallbackModels...)
			meta.ModelCount = legacy.ModelCount
			meta.ProviderFreeOnly = legacy.FreeOnly
		default:
			meta.ProviderSource = "none"
			meta.ProviderName = ""
			meta.PrimaryModel = ""
			meta.FallbackModels = nil
			meta.ModelCount = 0
			meta.ProviderFreeOnly = false
		}
	}
	writeJSON(w, http.StatusOK, meta)
}

// isLoopbackRemote reports whether a host:port remote address belongs to a
// loopback interface. Forwarded headers are deliberately not trusted here.
func isLoopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) authorizeSnapshot(r *http.Request, snapshotID string, workspace string) (*store.Snapshot, *store.Repository, *Problem) {
	snap, err := s.store.GetSnapshot(r.Context(), store.ID(snapshotID))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, NotFound(routeOf(r), fmt.Sprintf("snapshot %q not found", snapshotID))
		}
		return nil, nil, internalServerError(routeOf(r), fmt.Sprintf("get snapshot: %v", err))
	}
	repo, err := s.store.GetRepository(r.Context(), snap.RepositoryID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, NotFound(routeOf(r), fmt.Sprintf("snapshot %q not found", snapshotID))
		}
		return nil, nil, internalServerError(routeOf(r), fmt.Sprintf("get repository: %v", err))
	}
	if prob := s.checkRepoObject(r, workspace, repo, fmt.Sprintf("snapshot %q not found", snapshotID), fmt.Sprintf("caller lacks access to snapshot %q", snapshotID)); prob != nil {
		return nil, nil, prob
	}
	return snap, repo, nil
}

func (s *Server) authorizeRun(r *http.Request, runID string, workspace string) (*store.Run, *store.Snapshot, *store.Repository, *Problem) {
	run, err := s.store.GetRun(r.Context(), store.ID(runID))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, nil, NotFound(routeOf(r), fmt.Sprintf("run %q not found", runID))
		}
		return nil, nil, nil, internalServerError(routeOf(r), fmt.Sprintf("get run: %v", err))
	}
	snap, repo, prob := s.authorizeSnapshot(r, string(run.SnapshotID), workspace)
	if prob != nil {
		return nil, nil, nil, prob
	}
	return run, snap, repo, nil
}

func (s *Server) authorizeFinding(r *http.Request, findingID string, workspace string) (*store.Finding, *store.Run, *store.Snapshot, *Problem) {
	f, err := s.store.GetFinding(r.Context(), store.ID(findingID))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, nil, NotFound(routeOf(r), fmt.Sprintf("finding %q not found", findingID))
		}
		return nil, nil, nil, internalServerError(routeOf(r), fmt.Sprintf("get finding: %v", err))
	}
	run, snap, _, prob := s.authorizeRun(r, string(f.RunID), workspace)
	if prob != nil {
		return nil, nil, nil, prob
	}
	return f, run, snap, nil
}

func fileContentDigest(f patch.File) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00%t\x00", f.OldPath, f.Path, f.Binary)
	for _, hunk := range f.Hunks {
		_, _ = fmt.Fprintf(h, "%s\x00", hunk.Header)
		for _, l := range hunk.Lines {
			_, _ = fmt.Fprintf(h, "%s:%s\n", l.Kind, l.Text)
		}
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)[:12])
}

func severityPriority(sev review.Severity) int {
	switch sev {
	case review.SeverityError:
		return 3
	case review.SeverityWarning:
		return 2
	case review.SeverityInfo:
		return 1
	default:
		return 0
	}
}

func buildRevisionRibbon(ctx context.Context, st ReadStore, snap *store.Snapshot, latestRun *RunSummary) *RevisionRibbon {
	var fileReviews []*store.FileReview
	if ws, ok := st.(WorkspaceStore); ok {
		fileReviews, _ = ws.ListFileReviews(ctx, snap.ID)
	}
	var findings []*store.Finding
	if latestRun != nil {
		findings, _ = st.ListFindings(ctx, store.ID(latestRun.ID))
	}
	return buildRevisionRibbonFromData(snap, fileReviews, findings)
}

// deriveDiffFileMeta resolves the display path and status for one parsed patch file.
func deriveDiffFileMeta(f patch.File) (path, status string) {
	path = f.Path
	status = "modified"
	switch {
	case f.Binary && path == "" && f.OldPath == "":
		if f.BinaryPath != "" {
			path = f.BinaryPath
		} else {
			path = "(binary)"
		}
		status = "binary"
	case f.Binary:
		status = "binary"
	case path == "":
		path = f.OldPath
		status = "deleted"
	case f.OldPath == "":
		status = "added"
	case f.OldPath != path:
		status = "renamed"
	}
	return path, status
}

func buildRevisionRibbonFromData(snap *store.Snapshot, fileReviews []*store.FileReview, findings []*store.Finding) *RevisionRibbon {
	parsed := patch.Parse(snap.Patch)
	if len(parsed) == 0 {
		return nil
	}
	reviewed := map[string]bool{}
	for _, fr := range fileReviews {
		if fr.Reviewed {
			reviewed[fr.Path] = true
		}
	}
	fileFindings := map[string]int{}
	fileWorst := map[string]review.Severity{}
	openTotal := 0
	for _, f := range findings {
		if f.Suppressed {
			continue
		}
		disp := f.Disposition
		if disp == "" {
			disp = store.DispositionOpen
		}
		if disp != store.DispositionOpen {
			continue
		}
		openTotal++
		if len(f.Evidence) > 0 && f.Evidence[0].Path != "" {
			p := f.Evidence[0].Path
			fileFindings[p]++
			if severityPriority(f.Severity) > severityPriority(fileWorst[p]) {
				fileWorst[p] = f.Severity
			}
		}
	}
	ribbonFiles := make([]RibbonFile, 0, len(parsed))
	reviewedCount := 0
	for _, f := range parsed {
		path, status := deriveDiffFileMeta(f)
		isRev := !f.Binary && reviewed[path]
		if isRev {
			reviewedCount++
		}
		ribbonFiles = append(ribbonFiles, RibbonFile{
			Path:          path,
			Status:        status,
			Binary:        f.Binary,
			Added:         len(f.Added),
			Deleted:       f.Deleted,
			Reviewed:      isRev,
			FindingsCount: fileFindings[path],
			WorstSeverity: string(fileWorst[path]),
		})
	}
	return &RevisionRibbon{
		Files:             ribbonFiles,
		OpenFindingsCount: openTotal,
		ReviewedCount:     reviewedCount,
	}
}

func buildSnapshotDiff(snap *store.Snapshot) SnapshotDiff {
	return buildSnapshotDiffFromParsed(snap, patch.Parse(snap.Patch))
}

func buildSnapshotDiffFromParsed(snap *store.Snapshot, parsed []patch.File) SnapshotDiff {
	files := make([]DiffFile, 0, len(parsed))
	for _, f := range parsed {
		path, status := deriveDiffFileMeta(f)
		hunks := make([]DiffHunk, 0, len(f.Hunks))
		for _, h := range f.Hunks {
			lines := make([]DiffLine, 0, len(h.Lines))
			for _, l := range h.Lines {
				lines = append(lines, DiffLine{
					Kind:    l.Kind,
					OldLine: l.OldLine,
					NewLine: l.NewLine,
					Text:    l.Text,
				})
			}
			hunks = append(hunks, DiffHunk{
				Header:   h.Header,
				OldStart: h.OldStart,
				OldCount: h.OldCount,
				NewStart: h.NewStart,
				NewCount: h.NewCount,
				Lines:    lines,
			})
		}
		files = append(files, DiffFile{
			Path:          path,
			OldPath:       f.OldPath,
			Status:        status,
			Binary:        f.Binary,
			Added:         len(f.Added),
			Deleted:       f.Deleted,
			ContentDigest: fileContentDigest(f),
			Hunks:         hunks,
		})
	}
	return SnapshotDiff{
		SnapshotID:        string(snap.ID),
		Base:              snap.Base,
		Head:              snap.Head,
		PatchDigest:       snap.PatchDigest,
		PatchBytes:        len(snap.Patch),
		Complete:          snap.Complete,
		IncompleteReasons: snap.IncompleteReasons,
		Files:             files,
	}
}

func (s *Server) handleGetSnapshotDiff(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	snap, _, prob := s.authorizeSnapshot(r, pathValue(r, "snapshotId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	writeJSON(w, http.StatusOK, buildSnapshotDiff(snap))
}
