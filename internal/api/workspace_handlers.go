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
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/changestack"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/handoff"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/pilot"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/prereview"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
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
		path := f.Path
		status := "modified"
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
	parsed := patch.Parse(snap.Patch)
	files := make([]DiffFile, 0, len(parsed))
	for _, f := range parsed {
		path := f.Path
		status := "modified"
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

func (s *Server) approvedLearnedPolicy(ctx context.Context, workspaceID, repoID store.ID) (*policy.Policy, string) {
	ws, ok := s.workspaceStore()
	if !ok {
		return nil, "built-in"
	}
	rules, err := ws.ListLearnedRules(ctx, workspaceID)
	if err != nil || len(rules) == 0 {
		return nil, "built-in"
	}
	var suppressions []policy.Suppression
	for _, lr := range rules {
		if lr.Status != store.LearnedRuleApproved {
			continue
		}
		if lr.RepositoryID != "" && lr.RepositoryID != repoID {
			continue
		}
		suppressions = append(suppressions, policy.Suppression{
			Category: lr.Category,
			Path:     lr.PathPattern,
			Reason:   fmt.Sprintf("learned rule %s: %s", lr.ID, lr.Reason),
		})
	}
	if len(suppressions) == 0 {
		return nil, "built-in"
	}
	return &policy.Policy{
		SchemaVersion: policy.SchemaVersion,
		Suppressions:  suppressions,
	}, "built-in+learned"
}

func (s *Server) handleCreateRun(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support creating runs"))
		return
	}
	snap, repo, prob := s.authorizeSnapshot(r, pathValue(r, "snapshotId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	effPolicy, effSource := s.approvedLearnedPolicy(r.Context(), repo.WorkspaceID, repo.ID)
	run := &store.Run{
		SnapshotID:     snap.ID,
		PolicyRevision: engine.PolicyRevisionFor(effPolicy),
		PolicySource:   effSource,
		Usage: &store.RunUsage{
			Basis:             "deterministic-local",
			UsageKnown:        true,
			CostKnown:         false,
			UnknownCostReason: "deterministic local rerun: no provider spend; infrastructure cost not attributed",
		},
		State:   review.StatePending,
		Verdict: review.VerdictUnknown,
	}
	if err := ws.CreateRun(r.Context(), run); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("create run: %v", err)))
		return
	}
	if snap.Complete {
		result := runDeterministicOnSnapshot(r.Context(), snap, string(run.ID), effPolicy, effSource)
		findings := resultToStoreFindings(run.ID, result)
		if err := ws.CompleteRun(r.Context(), run.ID, result.State, result.Verdict, result.Coverage, result.IncompleteReasons, result.Unanchored, result.Docstrings, result.MergeRisk, result.PreMergeChecks, result.FinishingTouches, findings); err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("complete rerun: %v", err)))
			return
		}
		if refreshed, err := ws.GetRun(r.Context(), run.ID); err == nil {
			run = refreshed
		}
	}
	out, err := runToOutput(r.Context(), s.store, run)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("build run: %v", err)))
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func runDeterministicOnSnapshot(ctx context.Context, snap *store.Snapshot, runID string, pol *policy.Policy, policySource string) review.Result {
	engineSnap := &snapshot.Snapshot{
		Source:      "github",
		Mode:        snap.Mode,
		Base:        snap.Base,
		Head:        snap.Head,
		PatchDigest: snap.PatchDigest,
		Complete:    snap.Complete,
		Patch:       snap.Patch,
	}
	if engineSnap.Mode == "" {
		engineSnap.Mode = snapshot.ModeBase
	}
	for _, f := range patch.Parse(snap.Patch) {
		path := f.Path
		status := snapshot.FileModified
		switch {
		case f.Binary && path == "":
			continue
		case path == "":
			path = f.OldPath
			status = snapshot.FileDeleted
		case f.OldPath == "":
			status = snapshot.FileAdded
		case f.OldPath != path:
			status = snapshot.FileRenamed
		}
		engineSnap.Files = append(engineSnap.Files, snapshot.File{
			Path:       path,
			OldPath:    f.OldPath,
			Status:     status,
			Added:      len(f.Added),
			Deleted:    f.Deleted,
			Binary:     f.Binary,
			Skipped:    f.Binary,
			SkipReason: binaryReason(f.Binary),
		})
	}
	return engine.Run(ctx, engineSnap, engine.Options{
		RunID:            runID,
		Policy:           pol,
		PolicySource:     policySource,
		PRTitle:          snap.PRTitle,
		PRBody:           snap.PRBody,
		LinkedIssueCount: len(snap.IssueContext),
		HasPRMetadata:    snap.PullRequestNumber > 0,
	})
}

func binaryReason(binary bool) string {
	if binary {
		return "binary"
	}
	return ""
}

func resultToStoreFindings(runID store.ID, result review.Result) []*store.Finding {
	findings := make([]*store.Finding, 0, len(result.Findings)+len(result.Suppressed))
	for _, f := range result.Findings {
		findings = append(findings, &store.Finding{
			RunID:       runID,
			Severity:    f.Severity,
			Category:    f.Category,
			Message:     f.Message,
			Evidence:    f.Evidence,
			Suggestions: f.Suggestions,
			Disposition: store.DispositionOpen,
			Version:     1,
		})
	}
	for _, sf := range result.Suppressed {
		findings = append(findings, &store.Finding{
			RunID:             runID,
			Severity:          sf.Finding.Severity,
			Category:          sf.Finding.Category,
			Message:           sf.Finding.Message,
			Evidence:          sf.Finding.Evidence,
			Suggestions:       sf.Finding.Suggestions,
			Suppressed:        true,
			SuppressionReason: sf.Reason,
			Disposition:       store.DispositionOpen,
			Version:           1,
		})
	}
	return findings
}

func (s *Server) handleUpdateFindingDisposition(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support disposition updates"))
		return
	}
	f, _, _, prob := s.authorizeFinding(r, pathValue(r, "findingId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	var req struct {
		Disposition     string `json:"disposition"`
		Note            string `json:"note"`
		Actor           string `json:"actor"`
		ExpectedVersion int    `json:"expectedVersion"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	disposition := strings.TrimSpace(req.Disposition)
	if !store.ValidDisposition(disposition) {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("disposition %q must be open, accepted, dismissed, or resolved", disposition)))
		return
	}
	updated, err := ws.UpdateFindingDisposition(r.Context(), f.ID, req.ExpectedVersion, disposition, strings.TrimSpace(req.Note), s.actorName(r, strings.TrimSpace(req.Actor)))
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeProblem(w, Conflict(routeOf(r), err.Error()))
			return
		}
		if errors.Is(err, store.ErrInvalidInput) {
			writeProblem(w, InvalidInput(routeOf(r), err.Error()))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("update disposition: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, toAPIFinding(updated))
}

func (s *Server) handleListFindingAudits(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeJSON(w, http.StatusOK, FindingAuditList{Audits: []*FindingAudit{}, Count: 0})
		return
	}
	f, _, _, prob := s.authorizeFinding(r, pathValue(r, "findingId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	stored, err := ws.ListFindingAudits(r.Context(), f.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list finding audits: %v", err)))
		return
	}
	audits := make([]*FindingAudit, 0, len(stored))
	for _, a := range stored {
		audits = append(audits, &FindingAudit{
			ID:                  string(a.ID),
			FindingID:           string(a.FindingID),
			Actor:               a.Actor,
			Verified:            a.ActorID != "",
			PreviousDisposition: a.PreviousDisposition,
			NewDisposition:      a.NewDisposition,
			Note:                a.Note,
			CreatedAt:           a.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, FindingAuditList{Audits: audits, Count: len(audits)})
}

func (s *Server) handleListFileReviews(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeJSON(w, http.StatusOK, FileReviewList{FileReviews: []*FileReview{}, Count: 0})
		return
	}
	snap, _, prob := s.authorizeSnapshot(r, pathValue(r, "snapshotId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	stored, err := ws.ListFileReviews(r.Context(), snap.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list file reviews: %v", err)))
		return
	}
	out := make([]*FileReview, 0, len(stored))
	for _, fr := range stored {
		out = append(out, &FileReview{
			ID:            string(fr.ID),
			SnapshotID:    string(fr.SnapshotID),
			Path:          fr.Path,
			ContentDigest: fr.ContentDigest,
			Reviewed:      fr.Reviewed,
			Reviewer:      fr.Reviewer,
			Verified:      fr.ActorID != "",
			ReviewedAt:    fr.ReviewedAt,
		})
	}
	writeJSON(w, http.StatusOK, FileReviewList{FileReviews: out, Count: len(out)})
}

func (s *Server) handleUpsertFileReview(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support file reviews"))
		return
	}
	snap, _, prob := s.authorizeSnapshot(r, pathValue(r, "snapshotId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	var req struct {
		Path          string `json:"path"`
		ContentDigest string `json:"contentDigest"`
		Reviewed      bool   `json:"reviewed"`
		Reviewer      string `json:"reviewer"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	filePath := strings.TrimSpace(req.Path)
	if filePath == "" {
		writeProblem(w, InvalidInput(routeOf(r), "path is required"))
		return
	}
	saved, err := ws.UpsertFileReview(r.Context(), &store.FileReview{
		SnapshotID:    snap.ID,
		Path:          filePath,
		ContentDigest: strings.TrimSpace(req.ContentDigest),
		Reviewed:      req.Reviewed,
		Reviewer:      s.actorName(r, strings.TrimSpace(req.Reviewer)),
	})
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("upsert file review: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, &FileReview{
		ID:            string(saved.ID),
		SnapshotID:    string(saved.SnapshotID),
		Path:          saved.Path,
		ContentDigest: saved.ContentDigest,
		Reviewed:      saved.Reviewed,
		Reviewer:      saved.Reviewer,
		Verified:      saved.ActorID != "",
		ReviewedAt:    saved.ReviewedAt,
	})
}

func toAPIReviewNote(n *store.ReviewNote) *ReviewNote {
	return &ReviewNote{
		ID:         string(n.ID),
		SnapshotID: string(n.SnapshotID),
		Path:       n.Path,
		Side:       Side(n.Side),
		StartLine:  n.StartLine,
		EndLine:    n.EndLine,
		Author:     n.Author,
		Verified:   n.ActorID != "",
		Body:       n.Body,
		Resolved:   n.Resolved,
		CreatedAt:  n.CreatedAt,
		UpdatedAt:  n.UpdatedAt,
	}
}

func (s *Server) handleListReviewNotes(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeJSON(w, http.StatusOK, ReviewNoteList{Notes: []*ReviewNote{}, Count: 0})
		return
	}
	snap, _, prob := s.authorizeSnapshot(r, pathValue(r, "snapshotId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	stored, err := ws.ListReviewNotes(r.Context(), snap.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list review notes: %v", err)))
		return
	}
	out := make([]*ReviewNote, 0, len(stored))
	for _, n := range stored {
		out = append(out, toAPIReviewNote(n))
	}
	writeJSON(w, http.StatusOK, ReviewNoteList{Notes: out, Count: len(out)})
}

func (s *Server) handleCreateReviewNote(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support review notes"))
		return
	}
	snap, _, prob := s.authorizeSnapshot(r, pathValue(r, "snapshotId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	var req struct {
		Path      string `json:"path"`
		Side      string `json:"side"`
		StartLine int    `json:"startLine"`
		EndLine   int    `json:"endLine"`
		Author    string `json:"author"`
		Body      string `json:"body"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	side, ok := review.Side(strings.TrimSpace(req.Side)).Valid()
	if !ok {
		writeProblem(w, InvalidInput(routeOf(r), "side must be old or new"))
		return
	}
	filePath := strings.TrimSpace(req.Path)
	body := strings.TrimSpace(req.Body)
	if filePath == "" || body == "" || req.StartLine < 1 {
		writeProblem(w, InvalidInput(routeOf(r), "path, body, and startLine >= 1 are required"))
		return
	}
	endLine := req.EndLine
	if endLine < req.StartLine {
		endLine = req.StartLine
	}
	created, err := ws.CreateReviewNote(r.Context(), &store.ReviewNote{
		SnapshotID: snap.ID,
		Path:       filePath,
		Side:       side,
		StartLine:  req.StartLine,
		EndLine:    endLine,
		Author:     s.actorName(r, strings.TrimSpace(req.Author)),
		Body:       body,
	})
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("create review note: %v", err)))
		return
	}
	writeJSON(w, http.StatusCreated, toAPIReviewNote(created))
}

func (s *Server) handleUpdateReviewNote(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support review notes"))
		return
	}
	noteID := pathValue(r, "noteId")
	existing, err := ws.GetReviewNote(r.Context(), store.ID(noteID))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("note %q not found", noteID)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get note: %v", err)))
		return
	}
	if _, _, prob := s.authorizeSnapshot(r, string(existing.SnapshotID), workspace); prob != nil {
		writeProblem(w, prob)
		return
	}
	var req struct {
		Body     *string `json:"body"`
		Resolved *bool   `json:"resolved"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	body := existing.Body
	if req.Body != nil && strings.TrimSpace(*req.Body) != "" {
		body = strings.TrimSpace(*req.Body)
	}
	resolved := existing.Resolved
	if req.Resolved != nil {
		resolved = *req.Resolved
	}
	updated, err := ws.UpdateReviewNote(r.Context(), existing.ID, body, resolved)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("update note: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, toAPIReviewNote(updated))
}

func toAPIPublishIntent(pi *store.PublishIntent) *PublishIntent {
	return &PublishIntent{
		ID:          string(pi.ID),
		RunID:       string(pi.RunID),
		SnapshotID:  string(pi.SnapshotID),
		HeadSHA:     pi.HeadSHA,
		Mode:        pi.Mode,
		State:       pi.State,
		SummaryBody: pi.SummaryBody,
		InlineCount: pi.InlineCount,
		Actor:       pi.Actor,
		Verified:    pi.ActorID != "",
		ExternalID:  pi.ExternalID,
		ExternalURL: pi.ExternalURL,
		Reconciled:  pi.Reconciled,
		LastError:   pi.LastError,
		CreatedAt:   pi.CreatedAt,
		UpdatedAt:   pi.UpdatedAt,
	}
}

func (s *Server) handleCreatePublishPreview(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support publish previews"))
		return
	}
	run, snap, repo, prob := s.authorizeRun(r, pathValue(r, "runId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	event := s.newAuditEvent(r, "publish.preview", "run", string(run.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = repo.WorkspaceID
	event.Detail["mode"] = "preview"
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	if !snap.Complete || run.State != review.StateCompleted {
		writeProblem(w, Conflict(routeOf(r), fmt.Sprintf("cannot preview publication for snapshot complete=%t and run state=%s", snap.Complete, run.State)))
		return
	}
	var req struct {
		Actor      string `json:"actor"`
		PolicyJSON string `json:"policyJson,omitempty"`
	}
	if r.ContentLength > 0 {
		if prob := decodeJSONBody(r, &req); prob != nil {
			writeProblem(w, prob)
			return
		}
	}
	var outputPolicy *policy.OutputPolicy
	if strings.TrimSpace(req.PolicyJSON) != "" {
		parsedPolicy, parseErr := policy.Parse([]byte(req.PolicyJSON))
		if parseErr != nil {
			writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid policy JSON: %v", parseErr)))
			return
		}
		outputPolicy = parsedPolicy.Output
	}
	findings, err := s.store.ListFindings(r.Context(), run.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list findings: %v", err)))
		return
	}
	// The preview body is rendered by the same shared deterministic renderer
	// the publish coordinator uses, so it is byte-for-byte identical to what
	// a live publication of this run would post.
	body, comments := publish.BuildReviewBody(publish.ReviewBodyInput{Run: run, Snapshot: snap, Repo: repo, Findings: findings, Output: outputPolicy, FinishingTouches: run.FinishingTouches})

	intent, err := ws.CreatePublishIntent(r.Context(), &store.PublishIntent{
		RunID:       run.ID,
		SnapshotID:  snap.ID,
		HeadSHA:     snap.Head,
		Mode:        "preview",
		State:       "previewed",
		SummaryBody: body,
		InlineCount: len(comments),
		Actor:       s.actorName(r, strings.TrimSpace(req.Actor)),
	})
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("create publish preview: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.TargetID = string(intent.ID)
	event.TargetType = "publish_intent"
	writeJSON(w, http.StatusCreated, toAPIPublishIntent(intent))
}

func (s *Server) handleListPublishIntents(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeJSON(w, http.StatusOK, PublishIntentList{Intents: []*PublishIntent{}, Count: 0})
		return
	}
	run, _, _, prob := s.authorizeRun(r, pathValue(r, "runId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	stored, err := ws.ListPublishIntents(r.Context(), run.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list publish intents: %v", err)))
		return
	}
	out := make([]*PublishIntent, 0, len(stored))
	for _, pi := range stored {
		out = append(out, toAPIPublishIntent(pi))
	}
	writeJSON(w, http.StatusOK, PublishIntentList{Intents: out, Count: len(out)})
}

func (s *Server) handleListAnalyzers(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	specs := engine.BuiltinAnalyzers()
	out := make([]AnalyzerInfo, 0, len(specs))
	for _, spec := range specs {
		out = append(out, AnalyzerInfo{
			ID:          spec.ID,
			Category:    spec.Category,
			Severity:    Severity(spec.Severity),
			Scope:       spec.Scope,
			Title:       spec.Title,
			Description: spec.Description,
		})
	}
	writeJSON(w, http.StatusOK, AnalyzerList{Analyzers: out, Count: len(out)})
}

func (s *Server) handleValidatePolicy(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	var req PolicyValidateRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	resp := PolicyValidateResponse{
		ProfileSource:     "built-in",
		FailOn:            "none",
		FailOnSource:      "built-in",
		MinSeverity:       "info",
		MinSeveritySource: "built-in",
		Suppressions:      []PolicyRuleInfo{},
		Errors:            []string{},
	}
	p, err := policy.Parse([]byte(req.PolicyJSON))
	if err != nil {
		var valErr *policy.ValidationError
		if errors.As(err, &valErr) {
			resp.Errors = append(resp.Errors, valErr.Problems...)
		} else {
			resp.Errors = append(resp.Errors, err.Error())
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp.Valid = true
	resp.PolicyRevision = engine.PolicyRevisionFor(p)
	resp.Profile = p.Profile
	if p.Profile != "" {
		resp.ProfileSource = "policy"
	}
	resp.FailOn = p.EffectiveFailOn()
	switch {
	case p.FailOn != "":
		resp.FailOnSource = "policy"
	case p.Profile != "" && resp.FailOn != "none":
		resp.FailOnSource = "profile"
	}
	resp.MinSeverity = p.EffectiveMinSeverity()
	switch {
	case p.MinSeverity != "":
		resp.MinSeveritySource = "policy"
	case p.Profile != "":
		resp.MinSeveritySource = "profile"
	}
	for _, rule := range p.Suppressions {
		resp.Suppressions = append(resp.Suppressions, PolicyRuleInfo{
			Category: rule.Category,
			Path:     rule.Path,
			Reason:   rule.Reason,
		})
	}
	if strings.TrimSpace(req.TestCategory) != "" {
		matchedRule, ok := p.Match(strings.TrimSpace(req.TestCategory), strings.TrimSpace(req.TestPath))
		resp.Match = &PolicyMatchResult{
			Matched:  ok,
			Category: strings.TrimSpace(req.TestCategory),
			Path:     strings.TrimSpace(req.TestPath),
			Reason:   matchedRule.Reason,
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetSnapshotSummary(w http.ResponseWriter, r *http.Request) {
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
	parsed := patch.Parse(snap.Patch)
	runs, _ := s.store.ListRunsBySnapshot(r.Context(), snap.ID)
	var sumFindings []engine.SummaryFinding
	var latest *store.Run
	var latestStored []*store.Finding
	if len(runs) > 0 {
		latest = runs[len(runs)-1]
		if stored, err := s.store.ListFindings(r.Context(), latest.ID); err == nil {
			latestStored = stored
			sumFindings = make([]engine.SummaryFinding, 0, len(stored))
			for _, f := range stored {
				p := ""
				if len(f.Evidence) > 0 {
					p = f.Evidence[0].Path
				}
				sumFindings = append(sumFindings, engine.SummaryFinding{
					Severity:   f.Severity,
					Category:   f.Category,
					Path:       p,
					Suppressed: f.Suppressed,
				})
			}
		}
	}
	sum := engine.SummarizeSnapshot(string(snap.ID), snap.Complete, snap.IncompleteReasons, parsed, sumFindings)
	signals := make([]RiskSignalDTO, 0, len(sum.RiskSignals))
	for _, sig := range sum.RiskSignals {
		signals = append(signals, RiskSignalDTO{
			Kind: sig.Kind, Severity: sig.Severity, Title: sig.Title, Detail: sig.Detail,
		})
	}
	subsystems := make([]SubsystemGroupDTO, 0, len(sum.Subsystems))
	for _, g := range sum.Subsystems {
		subsystems = append(subsystems, SubsystemGroupDTO{
			Name: g.Name, Files: g.Files, Added: g.Added, Deleted: g.Deleted, FindingCount: g.FindingCount,
		})
	}

	// Cross-revision continuity: compare per-file content digests rather than
	// the whole-snapshot patch digest so unchanged files stay marked reviewed.
	currentFileDigests := make(map[string]string, len(parsed))
	for _, pf := range parsed {
		p := pf.Path
		if p == "" {
			p = pf.OldPath
		}
		if p != "" {
			currentFileDigests[p] = fileContentDigest(pf)
		}
	}
	priorFiles := make([]PriorReviewedFile, 0)
	if ws, ok := s.workspaceStore(); ok && snap.PullRequestNumber > 0 {
		if allSnaps, err := s.listSnapshotsMeta(r.Context(), repo.ID); err == nil {
			seen := map[string]struct{}{}
			for i := len(allSnaps) - 1; i >= 0; i-- {
				other := allSnaps[i]
				if other.ID == snap.ID || other.PullRequestNumber != snap.PullRequestNumber {
					continue
				}
				if reviews, err := ws.ListFileReviews(r.Context(), other.ID); err == nil {
					for _, fr := range reviews {
						if !fr.Reviewed {
							continue
						}
						if _, exists := seen[fr.Path]; exists {
							continue
						}
						seen[fr.Path] = struct{}{}
						curDigest := currentFileDigests[fr.Path]
						same := fr.ContentDigest != "" && (fr.ContentDigest == curDigest || (curDigest == "" && fr.ContentDigest == snap.PatchDigest))
						priorFiles = append(priorFiles, PriorReviewedFile{
							Path:            fr.Path,
							PriorSnapshotID: string(other.ID),
							SameDigest:      same,
							Reviewer:        fr.Reviewer,
							ReviewedAt:      fr.ReviewedAt,
						})
					}
				}
			}
		}
	}
	sort.Slice(priorFiles, func(i, j int) bool { return priorFiles[i].Path < priorFiles[j].Path })

	// Merge risk and pre-merge checks: use the latest stored run's results
	// when present; otherwise derive the deterministic default from the
	// stored snapshot and findings. Nothing is fabricated: an incomplete
	// snapshot never rates low risk.
	var mergeRisk *review.MergeRisk
	var premergeChecks []PreMergeCheckResult
	if latest != nil {
		if latest.MergeRisk != nil {
			risk := *latest.MergeRisk
			risk.Reasons = append([]string(nil), latest.MergeRisk.Reasons...)
			mergeRisk = &risk
		}
		premergeChecks = toAPIPreMergeChecks(r.Context(), s.store, latest)
	}
	if mergeRisk == nil {
		state := review.StateCompleted
		if !snap.Complete {
			state = review.StateIncomplete
		}
		var coverage review.Coverage
		var runReasons []string
		if latest != nil {
			state = latest.State
			runReasons = latest.IncompleteReasons
			if latest.Coverage != nil {
				coverage = *latest.Coverage
			}
		}
		reviewFindings := make([]review.Finding, 0, len(latestStored))
		for _, f := range latestStored {
			if f.Suppressed {
				continue
			}
			reviewFindings = append(reviewFindings, review.Finding{
				ID:       string(f.ID),
				Severity: f.Severity,
				Category: f.Category,
				Message:  f.Message,
				Evidence: f.Evidence,
			})
		}
		facts := prereview.FactsFromParts(snap.Patch, snap.Complete, snap.IncompleteReasons, state, coverage, reviewFindings, runReasons, snap.PRTitle, snap.PRBody, len(snap.IssueContext), snap.PullRequestNumber > 0)
		risk := prereview.EvaluateRisk(facts)
		mergeRisk = &risk
	}

	writeJSON(w, http.StatusOK, SnapshotSummaryResponse{
		SnapshotID:         sum.SnapshotID,
		RiskLevel:          sum.RiskLevel,
		RiskScore:          sum.RiskScore,
		RiskSignals:        signals,
		Subsystems:         subsystems,
		TestFilesChanged:   sum.TestFilesChanged,
		CodeFilesChanged:   sum.CodeFilesChanged,
		TotalAdded:         sum.TotalAdded,
		TotalDeleted:       sum.TotalDeleted,
		Walkthrough:        sum.Walkthrough,
		PriorReviewedFiles: priorFiles,
		MergeRisk:          mergeRisk,
		PreMergeChecks:     premergeChecks,
		ChangeStack:        sum.ChangeStack,
	})
}

func (s *Server) handleGetWorkspaceDigest(w http.ResponseWriter, r *http.Request) {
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
	rng, rangeErr := store.ParseDigestRange(r.URL.Query().Get("from"), r.URL.Query().Get("to"), time.Now())
	if rangeErr != nil {
		writeProblem(w, InvalidInput(routeOf(r), rangeErr.Error()))
		return
	}
	var stats *store.WorkspaceDigestStats
	if agg, ok := s.store.(workspaceDigestAggregator); ok {
		var err error
		stats, err = agg.GetWorkspaceDigestStats(r.Context(), store.ID(workspaceID), rng)
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("aggregate workspace digest: %v", err)))
			return
		}
	} else {
		in, err := s.collectWorkspaceDigestFacts(r.Context(), store.ID(workspaceID), rng)
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("aggregate workspace digest: %v", err)))
			return
		}
		stats = store.BuildWorkspaceDigestStats(*in)
	}

	var acceptanceRate *float64
	if triaged := stats.AcceptedFindings + stats.DismissedFindings + stats.ResolvedFindings; triaged > 0 {
		rate := float64(stats.AcceptedFindings+stats.ResolvedFindings) / float64(triaged)
		acceptanceRate = &rate
	}

	toSorted := func(m map[string]int) []NamedCount {
		out := make([]NamedCount, 0, len(m))
		for k, v := range m {
			out = append(out, NamedCount{Name: k, Count: v})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Count != out[j].Count {
				return out[i].Count > out[j].Count
			}
			return out[i].Name < out[j].Name
		})
		return out
	}

	verdicts := toSorted(stats.VerdictCounts)
	states := toSorted(stats.StateCounts)
	cats := toSorted(stats.CategoryCounts)
	trends := make([]DigestTrendPoint, 0, len(stats.Trends))
	for _, trend := range stats.Trends {
		trends = append(trends, DigestTrendPoint{
			Day: trend.Day, Runs: trend.Runs, Clean: trend.Clean, NeedsAttention: trend.NeedsAttention,
			UnknownVerdict: trend.UnknownVerdict, Findings: trend.Findings, Suppressed: trend.Suppressed,
			Open: trend.Open, Accepted: trend.Accepted, Dismissed: trend.Dismissed, Resolved: trend.Resolved,
			FilesSeen: trend.FilesSeen, FilesAnalyzed: trend.FilesAnalyzed, SkippedFiles: trend.SkippedFiles,
			CoverageUnavailableRuns: trend.CoverageUnavailableRuns,
		})
	}

	var md strings.Builder
	fmt.Fprintf(&md, "# DiffOtter Workspace Digest (%s)\n\n", displayWS)
	fromText, toText := "", ""
	if rng.From != nil {
		fromText = rng.From.UTC().Format(time.RFC3339)
	}
	if rng.To != nil {
		toText = rng.To.UTC().Format(time.RFC3339)
	}
	if rng.Bounded() {
		fmt.Fprintf(&md, "- Range: %s to %s (inclusive UTC)\n", rangeLabel(fromText, "start"), rangeLabel(toText, "now"))
	}
	fmt.Fprintf(&md, "- Repositories: %d\n- Snapshots: %d\n- Runs: %d\n", stats.TotalRepositories, stats.TotalSnapshots, stats.TotalRuns)
	fmt.Fprintf(&md, "- Active findings: %d (suppressed: %d)\n", stats.TotalFindings, stats.SuppressedFindings)
	fmt.Fprintf(&md, "- Dispositions: open=%d, accepted=%d, dismissed=%d, resolved=%d\n",
		stats.OpenFindings, stats.AcceptedFindings, stats.DismissedFindings, stats.ResolvedFindings)
	if acceptanceRate != nil {
		fmt.Fprintf(&md, "- Actionable ratio (accepted+resolved / triaged): %.0f%%\n", *acceptanceRate*100)
	}
	fmt.Fprintf(&md, "- Coverage: %d analyzed / %d seen files, %d skipped (%d runs without coverage)\n",
		stats.Coverage.FilesAnalyzed, stats.Coverage.FilesSeen, stats.Coverage.SkippedFiles, stats.Coverage.UnavailableRuns)
	fmt.Fprintf(&md, "- Learned rules: %d proposed, %d approved\n", stats.LearnedRulesProposed, stats.LearnedRulesApproved)
	if len(cats) > 0 {
		md.WriteString("\n## Top Finding Categories\n")
		for i, c := range cats {
			if i >= 5 {
				break
			}
			fmt.Fprintf(&md, "- %s: %d\n", c.Name, c.Count)
		}
	}
	if len(trends) > 0 {
		md.WriteString("\n## Daily Trend (UTC, last 31 days)\n")
		md.WriteString("| Day | Runs | Clean | Needs attention | Findings | Accepted | Dismissed | Resolved | Files seen | Analyzed | Skipped |\n")
		md.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
		startIdx := 0
		if len(trends) > 31 {
			startIdx = len(trends) - 31
		}
		for _, t := range trends[startIdx:] {
			fmt.Fprintf(&md, "| %s | %d | %d | %d | %d | %d | %d | %d | %d | %d | %d |\n",
				t.Day, t.Runs, t.Clean, t.NeedsAttention, t.Findings, t.Accepted, t.Dismissed, t.Resolved,
				t.FilesSeen, t.FilesAnalyzed, t.SkippedFiles)
		}
	}

	writeJSON(w, http.StatusOK, WorkspaceDigest{
		Workspace:            displayWS,
		GeneratedAt:          time.Now().UTC(),
		From:                 fromText,
		To:                   toText,
		TotalRepositories:    stats.TotalRepositories,
		TotalSnapshots:       stats.TotalSnapshots,
		TotalRuns:            stats.TotalRuns,
		TotalFindings:        stats.TotalFindings,
		SuppressedFindings:   stats.SuppressedFindings,
		OpenFindings:         stats.OpenFindings,
		AcceptedFindings:     stats.AcceptedFindings,
		DismissedFindings:    stats.DismissedFindings,
		ResolvedFindings:     stats.ResolvedFindings,
		AcceptanceRate:       acceptanceRate,
		LearnedRulesProposed: stats.LearnedRulesProposed,
		LearnedRulesApproved: stats.LearnedRulesApproved,
		VerdictBreakdown:     verdicts,
		StateBreakdown:       states,
		TopCategories:        cats,
		Coverage: DigestCoverage{
			FilesSeen:       stats.Coverage.FilesSeen,
			FilesAnalyzed:   stats.Coverage.FilesAnalyzed,
			SkippedFiles:    stats.Coverage.SkippedFiles,
			UnavailableRuns: stats.Coverage.UnavailableRuns,
		},
		Trends:          trends,
		MarkdownSummary: md.String(),
	})
}

func rangeLabel(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// collectWorkspaceDigestFacts builds range-filtered digest facts for stores
// without a SQL aggregator (MemStore/demo/local), using the same shared
// aggregation builder as Postgres so both paths return equal stats.
func (s *Server) collectWorkspaceDigestFacts(ctx context.Context, workspaceID store.ID, rng store.DigestRange) (*store.DigestInput, error) {
	repos, err := s.store.ListRepositories(ctx, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list repositories: %w", err)
	}
	in := &store.DigestInput{TotalRepositories: len(repos)}
	for _, repo := range repos {
		snaps, err := s.listSnapshotsMeta(ctx, repo.ID)
		if err != nil {
			continue
		}
		for _, snap := range snaps {
			if rng.Contains(snap.CreatedAt) {
				in.Snapshots = append(in.Snapshots, store.DigestSnapshotFact{CreatedAt: snap.CreatedAt})
			}
			runs, err := s.store.ListRunsBySnapshot(ctx, snap.ID)
			if err != nil {
				continue
			}
			for _, run := range runs {
				if !rng.Contains(run.CreatedAt) {
					continue
				}
				in.Runs = append(in.Runs, store.DigestRunFact{
					CreatedAt: run.CreatedAt, Verdict: string(run.Verdict), State: string(run.State), Coverage: run.Coverage,
				})
				findings, err := s.store.ListFindings(ctx, run.ID)
				if err != nil {
					continue
				}
				for _, f := range findings {
					in.Findings = append(in.Findings, store.DigestFindingFact{
						RunCreatedAt: run.CreatedAt, Category: f.Category, Suppressed: f.Suppressed, Disposition: f.Disposition,
					})
				}
			}
		}
	}
	if ws, ok := s.workspaceStore(); ok {
		if rules, err := ws.ListLearnedRules(ctx, workspaceID); err == nil {
			for _, lr := range rules {
				if !rng.Contains(lr.CreatedAt) {
					continue
				}
				if lr.Status != store.LearnedRuleProposed && lr.Status != store.LearnedRuleApproved {
					continue
				}
				in.Rules = append(in.Rules, store.DigestRuleFact{CreatedAt: lr.CreatedAt, Status: lr.Status})
			}
		}
	}
	return in, nil
}

// handleGetWorkspaceSecurityPosture serves GET /v1/workspace/security-posture:
// aggregated security posture for a workspace with an optional inclusive UTC
// from/to range (same semantics as the digest) and an optional repository
// filter. In team mode it requires workspace-wide read membership.
func (s *Server) handleGetWorkspaceSecurityPosture(w http.ResponseWriter, r *http.Request) {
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

	rng, rangeErr := store.ParseDigestRange(r.URL.Query().Get("from"), r.URL.Query().Get("to"), time.Now())
	if rangeErr != nil {
		writeProblem(w, InvalidInput(routeOf(r), rangeErr.Error()))
		return
	}

	// Optional repository filter (owner/repo format).
	var filterRepoID store.ID
	var filterRepoName string
	if repoFilter := strings.TrimSpace(r.URL.Query().Get("repository")); repoFilter != "" {
		parts := strings.SplitN(repoFilter, "/", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			writeProblem(w, InvalidInput(routeOf(r), "repository filter must be owner/repo"))
			return
		}
		repo, err := s.store.FindRepository(r.Context(), strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("repository %s not found", repoFilter)))
				return
			}
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("find repository: %v", err)))
			return
		}
		if prob := s.checkRepoObject(r, workspaceID, repo, fmt.Sprintf("repository %s not found", repoFilter), fmt.Sprintf("caller lacks access to repository %s", repoFilter)); prob != nil {
			writeProblem(w, prob)
			return
		}
		filterRepoID = repo.ID
		filterRepoName = repo.FullName
	}

	posture := s.buildSecurityPosture(r.Context(), store.ID(workspaceID), filterRepoID, rng)
	writeJSON(w, http.StatusOK, toSecurityPostureResponse(displayWS, filterRepoName, rng, posture))
}

// handleGetRepoSecurityPosture serves GET /v1/repos/{owner}/{repo}/security-posture:
// the same posture schema scoped to one repository. In team mode an
// out-of-scope repository returns 404.
func (s *Server) handleGetRepoSecurityPosture(w http.ResponseWriter, r *http.Request) {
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

	rng, rangeErr := store.ParseDigestRange(r.URL.Query().Get("from"), r.URL.Query().Get("to"), time.Now())
	if rangeErr != nil {
		writeProblem(w, InvalidInput(routeOf(r), rangeErr.Error()))
		return
	}

	posture := s.buildSecurityPosture(r.Context(), repo.WorkspaceID, repo.ID, rng)
	writeJSON(w, http.StatusOK, toSecurityPostureResponse(string(repo.WorkspaceID), repo.FullName, rng, posture))
}

// buildSecurityPosture resolves the posture for one scope, using the store's
// SQL aggregator when available and the shared pure builder over collected
// facts otherwise, so both paths return equal results.
func (s *Server) buildSecurityPosture(ctx context.Context, workspaceID, repositoryID store.ID, rng store.DigestRange) *store.SecurityPosture {
	if agg, ok := s.store.(securityPostureAggregator); ok {
		if posture, err := agg.GetSecurityPosture(ctx, workspaceID, repositoryID, rng); err == nil {
			return posture
		}
	}
	in, err := s.collectSecurityPostureFacts(ctx, workspaceID, repositoryID, rng)
	if err != nil {
		return store.BuildSecurityPosture(store.SecurityPostureInput{Range: rng})
	}
	return store.BuildSecurityPosture(*in)
}

// collectSecurityPostureFacts builds range-filtered posture facts for stores
// without a SQL aggregator (MemStore/demo/local), using the same shared
// aggregation builder as Postgres so both paths return equal results.
func (s *Server) collectSecurityPostureFacts(ctx context.Context, workspaceID, repositoryID store.ID, rng store.DigestRange) (*store.SecurityPostureInput, error) {
	var repos []*store.Repository
	if repositoryID != "" {
		repo, err := s.store.GetRepository(ctx, repositoryID)
		if err != nil {
			return nil, fmt.Errorf("get repository: %w", err)
		}
		repos = []*store.Repository{repo}
	} else {
		var err error
		repos, err = s.store.ListRepositories(ctx, workspaceID)
		if err != nil {
			return nil, fmt.Errorf("list repositories: %w", err)
		}
	}
	in := &store.SecurityPostureInput{TotalRepositories: len(repos), Range: rng}
	for _, repo := range repos {
		snaps, err := s.listSnapshotsMeta(ctx, repo.ID)
		if err != nil {
			continue
		}
		for _, snap := range snaps {
			if !rng.Contains(snap.CreatedAt) {
				continue
			}
			in.Snapshots = append(in.Snapshots, store.PostureSnapshotFact{
				ID: snap.ID, CreatedAt: snap.CreatedAt, Complete: snap.Complete,
			})
			runs, err := s.store.ListRunsBySnapshot(ctx, snap.ID)
			if err != nil {
				continue
			}
			for _, run := range runs {
				if !rng.Contains(run.CreatedAt) {
					continue
				}
				in.Runs = append(in.Runs, store.PostureRunFact{
					SnapshotID: snap.ID,
					CreatedAt:  run.CreatedAt,
					State:      string(run.State),
					Verdict:    string(run.Verdict),
					Coverage:   run.Coverage,
					Unanchored: run.Unanchored,
				})
				findings, err := s.store.ListFindings(ctx, run.ID)
				if err != nil {
					continue
				}
				for _, f := range findings {
					path := ""
					if len(f.Evidence) > 0 {
						path = f.Evidence[0].Path
					}
					in.Findings = append(in.Findings, store.PostureFindingFact{
						RunCreatedAt: run.CreatedAt,
						CreatedAt:    f.CreatedAt,
						Severity:     string(f.Severity),
						Category:     f.Category,
						Suppressed:   f.Suppressed,
						Disposition:  f.Disposition,
						Path:         path,
					})
				}
			}
		}
	}
	return in, nil
}

// toSecurityPostureResponse maps the store posture aggregate to the API
// response shape, echoing the effective range bounds.
func toSecurityPostureResponse(workspace, repository string, rng store.DigestRange, p *store.SecurityPosture) SecurityPostureResponse {
	fromText, toText := "", ""
	if rng.From != nil {
		fromText = rng.From.UTC().Format(time.RFC3339)
	}
	if rng.To != nil {
		toText = rng.To.UTC().Format(time.RFC3339)
	}
	topRules := make([]PostureTopEntry, 0, len(p.TopRules))
	for _, e := range p.TopRules {
		topRules = append(topRules, PostureTopEntry{Name: e.Name, Count: e.Count})
	}
	topFiles := make([]PostureTopEntry, 0, len(p.TopFiles))
	for _, e := range p.TopFiles {
		topFiles = append(topFiles, PostureTopEntry{Name: e.Name, Count: e.Count})
	}
	return SecurityPostureResponse{
		Workspace:             workspace,
		Repository:            repository,
		GeneratedAt:           time.Now().UTC(),
		From:                  fromText,
		To:                    toText,
		TotalRepositories:     p.TotalRepositories,
		SeverityError:         p.SeverityError,
		SeverityWarning:       p.SeverityWarning,
		SeverityInfo:          p.SeverityInfo,
		SuppressedFindings:    p.SuppressedFindings,
		OpenFindings:          p.OpenFindings,
		AcceptedFindings:      p.AcceptedFindings,
		DismissedFindings:     p.DismissedFindings,
		ResolvedFindings:      p.ResolvedFindings,
		RunsTotal:             p.RunsTotal,
		RunsCompleted:         p.RunsCompleted,
		RunsIncomplete:        p.RunsIncomplete,
		RunsFailed:            p.RunsFailed,
		RunsPending:           p.RunsPending,
		RunsOther:             p.RunsOther,
		VerdictClean:          p.VerdictClean,
		VerdictNeedsAttention: p.VerdictNeedsAttention,
		VerdictUnknown:        p.VerdictUnknown,
		SnapshotsTotal:        p.SnapshotsTotal,
		SnapshotsScanned:      p.SnapshotsScanned,
		SnapshotsUnscanned:    p.SnapshotsUnscanned,
		FilesSeen:             p.FilesSeen,
		FilesAnalyzed:         p.FilesAnalyzed,
		FilesSkipped:          p.FilesSkipped,
		RunsWithoutCoverage:   p.RunsWithoutCoverage,
		UnanchoredResults:     p.UnanchoredResults,
		CoverageState:         p.CoverageState,
		TopRules:              topRules,
		TopFiles:              topFiles,
		AgingReference:        p.AgingReference,
		Aging0To7Days:         p.Aging0To7Days,
		Aging8To30Days:        p.Aging8To30Days,
		Aging31Plus:           p.Aging31Plus,
		AgingUnknown:          p.AgingUnknown,
		DependencyInputs:      p.DependencyInputs,
		SarifInputs:           p.SarifInputs,
		SbomStatus:            p.SbomStatus,
		IsEmpty:               p.IsEmpty,
	}
}

// handleGetWorkspaceUsage serves GET /v1/workspace/usage: recorded run usage
// summed by repository, provider and UTC day over an inclusive window, as
// deterministic JSON or formula-neutralised CSV. In team mode it requires a
// workspace-wide read membership, like the workspace digest.
func (s *Server) handleGetWorkspaceUsage(w http.ResponseWriter, r *http.Request) {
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
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "csv" {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("unsupported format %q: want json or csv", format)))
		return
	}
	rng, err := store.ParseUsageRange(r.URL.Query().Get("from"), r.URL.Query().Get("to"), time.Now())
	if err != nil {
		writeProblem(w, InvalidInput(routeOf(r), err.Error()))
		return
	}
	event := s.newAuditEvent(r, "export.usage", "workspace", workspaceID, store.AuditOutcomeFailure)
	event.WorkspaceID = store.ID(workspaceID)
	event.Detail["format"] = format
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	agg, ok := s.store.(usageAggregator)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "usage aggregation is not supported by this store"))
		return
	}
	rows, err := agg.AggregateRunUsage(r.Context(), store.ID(workspaceID), rng.From, rng.To)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("aggregate usage: %v", err)))
		return
	}
	export := NewUsageExport(displayWS, rng, rows)
	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if err := WriteUsageCSV(w, export); err != nil {
			return
		}
		event.Outcome = store.AuditOutcomeSuccess
		return
	}
	writeJSON(w, http.StatusOK, export)
	event.Outcome = store.AuditOutcomeSuccess
}

func toAPILearnedRule(lr *store.LearnedRule) *LearnedRule {
	return &LearnedRule{
		ID:              string(lr.ID),
		WorkspaceID:     string(lr.WorkspaceID),
		RepositoryID:    string(lr.RepositoryID),
		Category:        lr.Category,
		PathPattern:     lr.PathPattern,
		Reason:          lr.Reason,
		Status:          lr.Status,
		SourceFindingID: string(lr.SourceFindingID),
		ProposedBy:      lr.ProposedBy,
		ReviewedBy:      lr.ReviewedBy,
		Verified:        lr.ActorID != "",
		CreatedAt:       lr.CreatedAt,
		UpdatedAt:       lr.UpdatedAt,
	}
}

func (s *Server) handleListLearnedRules(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	if workspace == "" {
		s.metaMu.RLock()
		defaultWS := s.meta.Workspace
		s.metaMu.RUnlock()
		workspace = s.resolveWorkspace(r.Context(), defaultWS)
	}
	if prob := s.requireWorkspaceScope(r, store.ID(workspace)); prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeJSON(w, http.StatusOK, LearnedRuleList{Rules: []*LearnedRule{}, Count: 0})
		return
	}
	stored, err := ws.ListLearnedRules(r.Context(), store.ID(workspace))
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list learned rules: %v", err)))
		return
	}
	out := make([]*LearnedRule, 0, len(stored))
	for _, lr := range stored {
		out = append(out, toAPILearnedRule(lr))
	}
	writeJSON(w, http.StatusOK, LearnedRuleList{Rules: out, Count: len(out)})
}

func (s *Server) handleCreateLearnedRule(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	if workspace == "" {
		s.metaMu.RLock()
		defaultWS := s.meta.Workspace
		s.metaMu.RUnlock()
		workspace = s.resolveWorkspace(r.Context(), defaultWS)
	}
	if prob := s.requireWorkspaceScope(r, store.ID(workspace)); prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support learned rules"))
		return
	}
	event := s.newAuditEvent(r, "settings.policy.create", "learned_rule", "", store.AuditOutcomeFailure)
	event.WorkspaceID = store.ID(workspace)
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	var req struct {
		RepositoryID    string `json:"repositoryId"`
		Category        string `json:"category"`
		PathPattern     string `json:"pathPattern"`
		Reason          string `json:"reason"`
		SourceFindingID string `json:"sourceFindingId"`
		ProposedBy      string `json:"proposedBy"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	cat := strings.TrimSpace(req.Category)
	reason := strings.TrimSpace(req.Reason)
	if cat == "" || reason == "" {
		writeProblem(w, InvalidInput(routeOf(r), "category and reason are required"))
		return
	}
	created, err := ws.CreateLearnedRule(r.Context(), &store.LearnedRule{
		WorkspaceID:     store.ID(workspace),
		RepositoryID:    store.ID(strings.TrimSpace(req.RepositoryID)),
		Category:        cat,
		PathPattern:     strings.TrimSpace(req.PathPattern),
		Reason:          reason,
		Status:          store.LearnedRuleProposed,
		SourceFindingID: store.ID(strings.TrimSpace(req.SourceFindingID)),
		ProposedBy:      s.actorName(r, strings.TrimSpace(req.ProposedBy)),
	})
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("create learned rule: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.TargetID = string(created.ID)
	writeJSON(w, http.StatusCreated, toAPILearnedRule(created))
}

func (s *Server) handleUpdateLearnedRule(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support learned rules"))
		return
	}
	ruleID := pathValue(r, "ruleId")
	existing, err := ws.GetLearnedRule(r.Context(), store.ID(ruleID))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("learned rule %q not found", ruleID)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("get learned rule: %v", err)))
		return
	}
	if workspace != "" && string(existing.WorkspaceID) != workspace {
		if s.teamMode {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("learned rule %q not found", ruleID)))
		} else {
			writeProblem(w, Forbidden(routeOf(r), fmt.Sprintf("caller lacks access to learned rule %q", ruleID)))
		}
		return
	}
	if prob := s.requireWorkspaceScope(r, existing.WorkspaceID); prob != nil {
		writeProblem(w, prob)
		return
	}
	event := s.newAuditEvent(r, "settings.policy.update", "learned_rule", string(existing.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = existing.WorkspaceID
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	var req struct {
		Status     string `json:"status"`
		ReviewedBy string `json:"reviewedBy"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	status := strings.TrimSpace(req.Status)
	if !store.ValidLearnedRuleStatus(status) {
		writeProblem(w, InvalidInput(routeOf(r), "status must be proposed, approved, or revoked"))
		return
	}
	updated, err := ws.UpdateLearnedRuleStatus(r.Context(), existing.ID, status, s.actorName(r, strings.TrimSpace(req.ReviewedBy)))
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("update learned rule: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.Detail["state"] = updated.Status
	writeJSON(w, http.StatusOK, toAPILearnedRule(updated))
}

func (s *Server) handleExplainPolicy(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	var req PolicyExplainRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	resp := PolicyExplainResponse{
		Valid:                 true,
		ProfileSource:         "built-in",
		FailOn:                "none",
		FailOnSource:          "built-in",
		MinSeverity:           "info",
		MinSeveritySource:     "built-in",
		Layers:                []PolicyLayerSummaryDTO{},
		EffectiveSuppressions: []PolicyRuleProvDTO{},
		Errors:                []string{},
	}
	layers := make([]policy.PolicyLayer, 0, len(req.Layers))
	for i, input := range req.Layers {
		if strings.TrimSpace(input.PolicyJSON) == "" {
			continue
		}
		p, err := policy.Parse([]byte(input.PolicyJSON))
		if err != nil {
			resp.Valid = false
			resp.Errors = append(resp.Errors, fmt.Sprintf("layer[%d] (%s): %v", i, input.Scope, err))
			continue
		}
		layers = append(layers, policy.PolicyLayer{
			Scope:  input.Scope,
			Source: input.Source,
			Policy: p,
		})
	}
	if !resp.Valid {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	exp := policy.ResolveHierarchy(layers...)
	resp.EffectiveRevision = exp.EffectiveRevision
	resp.Profile = exp.Profile
	resp.ProfileSource = exp.ProfileSource
	resp.FailOn = exp.FailOn
	resp.FailOnSource = exp.FailOnSource
	resp.MinSeverity = exp.MinSeverity
	resp.MinSeveritySource = exp.MinSeveritySource
	for _, l := range exp.Layers {
		resp.Layers = append(resp.Layers, PolicyLayerSummaryDTO{
			Scope:            l.Scope,
			Source:           l.Source,
			Profile:          l.Profile,
			FailOn:           l.FailOn,
			MinSeverity:      l.MinSeverity,
			SuppressionCount: l.SuppressionCount,
			Revision:         l.Revision,
		})
	}
	for _, sr := range exp.EffectiveSuppressions {
		resp.EffectiveSuppressions = append(resp.EffectiveSuppressions, PolicyRuleProvDTO{
			Category: sr.Category,
			Path:     sr.Path,
			Reason:   sr.Reason,
			Scope:    sr.Scope,
			Source:   sr.Source,
		})
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePilotCompare(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	defer func() { _ = r.Body.Close() }()
	const maxPilotBodyBytes = 2 * 1024 * 1024
	var req PilotCompareRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, maxPilotBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid pilot compare JSON: %v", err)))
		return
	}
	named := make([]pilot.NamedLedger, 0, len(req.Ledgers))
	for _, l := range req.Ledgers {
		if strings.TrimSpace(l.Content) == "" {
			continue
		}
		named = append(named, pilot.NamedLedger{Name: l.Name, Content: l.Content})
	}
	report, err := pilot.CompareLedgers(named)
	if err != nil {
		writeProblem(w, InvalidInput(routeOf(r), err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleReviewPatch(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	defer func() { _ = r.Body.Close() }()
	const maxPatchBodyBytes = 512 * 1024
	var req PatchReviewRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, maxPatchBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid patch review JSON: %v", err)))
		return
	}
	if strings.TrimSpace(req.Patch) == "" {
		writeProblem(w, InvalidInput(routeOf(r), "patch text is required"))
		return
	}
	var activePolicy *policy.Policy
	policySource := "built-in"
	if strings.TrimSpace(req.PolicyJSON) != "" {
		parsedPolicy, err := policy.Parse([]byte(req.PolicyJSON))
		if err != nil {
			writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid policy JSON: %v", err)))
			return
		}
		activePolicy = parsedPolicy
		policySource = "inline"
	}

	patchBytes := []byte(req.Patch)
	if !strings.HasSuffix(req.Patch, "\n") {
		patchBytes = append(patchBytes, '\n')
	}
	sum := sha256.Sum256(patchBytes)
	digest := "sha256:" + hex.EncodeToString(sum[:])

	parsed := patch.Parse(patchBytes)
	snap := &snapshot.Snapshot{
		Source:      "workbench",
		Mode:        snapshot.ModeWorkingTree,
		Base:        "workbench-base",
		Head:        "workbench-head",
		PatchDigest: digest,
		Complete:    true,
		Patch:       patchBytes,
	}
	for _, f := range parsed {
		path := f.Path
		status := snapshot.FileModified
		switch {
		case f.Binary && path == "":
			continue
		case path == "":
			path = f.OldPath
			status = snapshot.FileDeleted
		case f.OldPath == "":
			status = snapshot.FileAdded
		case f.OldPath != path:
			status = snapshot.FileRenamed
		}
		snap.Files = append(snap.Files, snapshot.File{
			Path:       path,
			OldPath:    f.OldPath,
			Status:     status,
			Added:      len(f.Added),
			Deleted:    f.Deleted,
			Binary:     f.Binary,
			Skipped:    f.Binary,
			SkipReason: binaryReason(f.Binary),
		})
	}

	result := engine.Run(r.Context(), snap, engine.Options{
		Policy:       activePolicy,
		PolicySource: policySource,
	})
	sumFindings := make([]engine.SummaryFinding, 0, len(result.Findings)+len(result.Suppressed))
	for _, f := range result.Findings {
		p := ""
		if len(f.Evidence) > 0 {
			p = f.Evidence[0].Path
		}
		sumFindings = append(sumFindings, engine.SummaryFinding{Severity: f.Severity, Category: f.Category, Path: p})
	}
	for _, sf := range result.Suppressed {
		p := ""
		if len(sf.Finding.Evidence) > 0 {
			p = sf.Finding.Evidence[0].Path
		}
		sumFindings = append(sumFindings, engine.SummaryFinding{Severity: sf.Finding.Severity, Category: sf.Finding.Category, Path: p, Suppressed: true})
	}
	engSummary := engine.SummarizeSnapshot(result.RunID, true, nil, parsed, sumFindings)
	signals := make([]RiskSignalDTO, 0, len(engSummary.RiskSignals))
	for _, sig := range engSummary.RiskSignals {
		signals = append(signals, RiskSignalDTO{Kind: sig.Kind, Severity: sig.Severity, Title: sig.Title, Detail: sig.Detail})
	}
	subsystems := make([]SubsystemGroupDTO, 0, len(engSummary.Subsystems))
	for _, g := range engSummary.Subsystems {
		subsystems = append(subsystems, SubsystemGroupDTO{Name: g.Name, Files: g.Files, Added: g.Added, Deleted: g.Deleted, FindingCount: g.FindingCount})
	}
	s.metaMu.RLock()
	ver := s.meta.Version
	s.metaMu.RUnlock()
	sarifBytes, err := review.RenderSARIF(result, ver)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("render sarif: %v", err)))
		return
	}
	storeSnap := &store.Snapshot{
		ID:          store.ID(result.RunID),
		Mode:        snap.Mode,
		Base:        snap.Base,
		Head:        snap.Head,
		PatchDigest: digest,
		Patch:       patchBytes,
		Complete:    true,
	}
	writeJSON(w, http.StatusOK, PatchReviewResponse{
		Diff: buildSnapshotDiff(storeSnap),
		Summary: SnapshotSummaryResponse{
			SnapshotID:         engSummary.SnapshotID,
			RiskLevel:          engSummary.RiskLevel,
			RiskScore:          engSummary.RiskScore,
			RiskSignals:        signals,
			Subsystems:         subsystems,
			TestFilesChanged:   engSummary.TestFilesChanged,
			CodeFilesChanged:   engSummary.CodeFilesChanged,
			TotalAdded:         engSummary.TotalAdded,
			TotalDeleted:       engSummary.TotalDeleted,
			Walkthrough:        engSummary.Walkthrough,
			PriorReviewedFiles: []PriorReviewedFile{},
			ChangeStack:        engSummary.ChangeStack,
		},
		Result:   result,
		SARIF:    string(sarifBytes),
		Markdown: review.RenderMarkdown(result),
		Prompt:   review.RenderAgentPrompt(result, patchBytes),
	})
}

func (s *Server) handleExportRun(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	run, snap, repo, prob := s.authorizeRun(r, pathValue(r, "runId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "sarif"
	}
	switch format {
	case "sarif", "markdown", "json", "prompt", "handoff":
	default:
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("unsupported export format %q (want sarif, markdown, json, prompt, or handoff)", format)))
		return
	}
	event := s.newAuditEvent(r, "export.run", "run", string(run.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = repo.WorkspaceID
	event.Detail["format"] = format
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	stored, err := s.store.ListFindings(r.Context(), run.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list findings: %v", err)))
		return
	}
	res := review.Result{
		SchemaVersion:  review.SchemaVersion,
		RunID:          string(run.ID),
		Snapshot:       snapshot.Ref{Source: "diffotter", Mode: snap.Mode, Base: snap.Base, Head: snap.Head, PatchDigest: snap.PatchDigest},
		State:          run.State,
		Verdict:        run.Verdict,
		PolicyRevision: run.PolicyRevision,
		PolicySource:   run.PolicySource,
		Findings:       []review.Finding{},
		Publication:    review.Publication{State: review.PublicationNotRequested},
	}
	if res.Snapshot.Mode == "" {
		res.Snapshot.Mode = snapshot.ModeBase
	}
	if run.Coverage != nil {
		res.Coverage = *run.Coverage
	}
	if len(run.IncompleteReasons) > 0 {
		res.IncompleteReasons = append([]string(nil), run.IncompleteReasons...)
	}
	if len(run.Unanchored) > 0 {
		res.Unanchored = append([]review.UnanchoredFinding(nil), run.Unanchored...)
	}
	if len(run.Docstrings) > 0 {
		res.Docstrings = append([]review.DocstringSuggestion(nil), run.Docstrings...)
	}
	if run.MergeRisk != nil {
		risk := *run.MergeRisk
		risk.Reasons = append([]string(nil), run.MergeRisk.Reasons...)
		res.MergeRisk = &risk
	}
	if len(run.PreMergeChecks) > 0 {
		res.PreMergeChecks = mergeStoredCheckIgnores(r.Context(), s.store, run, run.PreMergeChecks)
	}
	if len(run.FinishingTouches) > 0 {
		res.FinishingTouches = append([]review.FinishingTouchRecipe(nil), run.FinishingTouches...)
	}
	for _, f := range stored {
		rf := review.Finding{
			ID:          string(f.ID),
			Severity:    f.Severity,
			Category:    f.Category,
			Message:     f.Message,
			Evidence:    f.Evidence,
			Suggestions: f.Suggestions,
		}
		if f.Suppressed {
			reason := f.SuppressionReason
			if reason == "" {
				reason = "suppressed by policy"
			}
			res.Suppressed = append(res.Suppressed, review.SuppressedFinding{Finding: rf, Reason: reason})
		} else {
			res.Findings = append(res.Findings, rf)
		}
	}
	// The change stack is recomputed from the stored snapshot and findings
	// with the shared deterministic function; it is not persisted, so the
	// export always reflects the exact stored facts. A stored snapshot
	// carries no local checkout root, so direct dependents are not_analysed.
	{
		counts := make(map[string]int, len(res.Findings))
		for _, f := range res.Findings {
			if len(f.Evidence) > 0 && f.Evidence[0].Path != "" {
				counts[f.Evidence[0].Path]++
			}
		}
		stack := changestack.Compute(r.Context(), changestack.Input{
			Parsed:            patch.Parse(snap.Patch),
			FindingCounts:     counts,
			Complete:          snap.Complete && run.State == review.StateCompleted,
			IncompleteReasons: append(append([]string(nil), snap.IncompleteReasons...), run.IncompleteReasons...),
			RepoRoot:          "",
		})
		res.ChangeStack = &stack
	}
	safeID := strings.Map(func(c rune) rune {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			return c
		}
		return '_'
	}, string(run.ID))

	s.metaMu.RLock()
	ver := s.meta.Version
	s.metaMu.RUnlock()

	switch format {
	case "sarif":
		raw, err := review.RenderSARIF(res, ver)
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("render sarif: %v", err)))
			return
		}
		w.Header().Set("Content-Type", "application/sarif+json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="diffotter-%s.sarif.json"`, safeID))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	case "markdown":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="diffotter-%s.md"`, safeID))
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, review.RenderMarkdown(res))
	case "json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="diffotter-%s.json"`, safeID))
		w.WriteHeader(http.StatusOK)
		_ = review.EncodeJSON(w, res)
	case "prompt":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="diffotter-%s-prompt.md"`, safeID))
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, review.RenderAgentPrompt(res, snap.Patch))
	case "handoff":
		bundle, err := handoff.Build(handoff.BuildInput{
			Repository: repo,
			Snapshot:   snap,
			Run:        run,
			Findings:   stored,
			Patch:      snap.Patch,
			Version:    ver,
		})
		if err != nil {
			switch {
			case errors.Is(err, handoff.ErrNoAcceptedFindings):
				writeProblem(w, InvalidInput(routeOf(r), "run has no accepted findings to hand off"))
			case errors.Is(err, handoff.ErrRunNotCurrent):
				writeProblem(w, Conflict(routeOf(r), fmt.Sprintf("run state %q is not completed", run.State)))
			case errors.Is(err, handoff.ErrSnapshotIncomplete):
				writeProblem(w, Conflict(routeOf(r), "snapshot is incomplete"))
			case errors.Is(err, handoff.ErrMissingHead):
				writeProblem(w, Conflict(routeOf(r), "snapshot has no exact head SHA"))
			case errors.Is(err, handoff.ErrBundleTooLarge), errors.Is(err, handoff.ErrTooManyFindings):
				writeProblem(w, InvalidInput(routeOf(r), err.Error()))
			default:
				writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("build handoff: %v", err)))
			}
			return
		}
		raw, err := handoff.Encode(bundle)
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("encode handoff: %v", err)))
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="diffotter-%s-handoff.json"`, safeID))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}
	event.Outcome = store.AuditOutcomeSuccess
}

func (s *Server) handleListDeliveries(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	dl, ok := s.store.(deliveryLister)
	if !ok {
		writeJSON(w, http.StatusOK, DeliveryList{Deliveries: []*DeliveryInfo{}, Count: 0})
		return
	}
	stored, err := dl.ListDeliveries(r.Context())
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list deliveries: %v", err)))
		return
	}
	stateFilter := strings.TrimSpace(r.URL.Query().Get("workState"))
	// Newest first, capped at 50 rows; never expose raw webhook payload bodies.
	items := make([]*DeliveryInfo, 0, min(len(stored), 50))
	for i := len(stored) - 1; i >= 0 && len(items) < 50; i-- {
		d := stored[i]
		if stateFilter != "" && string(d.WorkState) != stateFilter {
			continue
		}
		items = append(items, &DeliveryInfo{
			ID:         string(d.ID),
			Event:      d.Event,
			DeliveryID: d.DeliveryID,
			WorkState:  string(d.WorkState),
			Attempts:   d.Attempts,
			LastError:  d.LastError,
			ClaimedAt:  d.ClaimedAt,
			CreatedAt:  d.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, DeliveryList{Deliveries: items, Count: len(items)})
}

func (s *Server) handleUpdateRepository(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	updater, ok := s.store.(repoPublishUpdater)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support updating repository settings"))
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
	event := s.newAuditEvent(r, "settings.repository.update", "repository", string(repo.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = repo.WorkspaceID
	event.Detail["setting"] = "publish_enabled"
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	var req RepositoryUpdateRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	updated, err := updater.SetRepositoryPublishEnabled(r.Context(), repo.ID, req.PublishEnabled)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("update repository: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.Detail["state"] = strconv.FormatBool(updated.PublishEnabled)
	writeJSON(w, http.StatusOK, toAPIRepository(updated))
}

func (s *Server) handlePublishRun(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ws, ok := s.workspaceStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support publishing"))
		return
	}
	run, _, _, prob := s.authorizeRun(r, pathValue(r, "runId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	var req PublishRunRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	mode := strings.TrimSpace(req.Mode)
	if mode != "advisory_check" && mode != "review_comment" {
		writeProblem(w, InvalidInput(routeOf(r), "mode must be advisory_check or review_comment"))
		return
	}
	s.metaMu.RLock()
	globalEnabled := s.publishGloballyEnabled
	ghClient := s.forge
	s.metaMu.RUnlock()
	var outputPolicy *policy.OutputPolicy
	if strings.TrimSpace(req.PolicyJSON) != "" {
		parsedPolicy, parseErr := policy.Parse([]byte(req.PolicyJSON))
		if parseErr != nil {
			writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid policy JSON: %v", parseErr)))
			return
		}
		outputPolicy = parsedPolicy.Output
	}
	coordinator := publish.New(ws, ghClient)
	intent, err := coordinator.Publish(r.Context(), publish.Request{
		RunID:          run.ID,
		Mode:           mode,
		Actor:          s.actorName(r, strings.TrimSpace(req.Actor)),
		GlobalEnabled:  globalEnabled,
		ConfirmHeadSHA: strings.TrimSpace(req.ConfirmHeadSHA),
		Output:         outputPolicy,
	})
	if err != nil {
		switch {
		case intent != nil && (intent.State == store.PublishStatePending || intent.State == store.PublishStateUnknown):
			writeJSON(w, http.StatusAccepted, toAPIPublishIntent(intent))
		case errors.Is(err, forge.ErrPublishDisabled):
			writeProblem(w, Conflict(routeOf(r), "GitHub publishing is disabled (shadow mode): requires both global DIFFOTTER_PUBLISH_ENABLED=true and repository opt-in"))
		case errors.Is(err, publish.ErrPublisherUnavailable):
			writeProblem(w, Conflict(routeOf(r), "GitHub publisher client is not configured"))
		case errors.Is(err, publish.ErrNotPublishable), errors.Is(err, publish.ErrHeadMismatch):
			writeProblem(w, Conflict(routeOf(r), err.Error()))
		case errors.Is(err, forge.ErrMissingWritePermission), errors.Is(err, forge.ErrHeadSuperseded):
			writeProblem(w, Conflict(routeOf(r), err.Error()))
		default:
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("publish to github: %v", err)))
		}
		return
	}
	switch intent.State {
	case store.PublishStatePending, store.PublishStateUnknown:
		writeJSON(w, http.StatusAccepted, toAPIPublishIntent(intent))
	case store.PublishStatePublished:
		writeJSON(w, http.StatusCreated, toAPIPublishIntent(intent))
	default:
		writeProblem(w, Conflict(routeOf(r), fmt.Sprintf("publication state is %s", intent.State)))
	}
}

func (s *Server) handleLocalRefresh(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	s.metaMu.RLock()
	isLocal := s.meta.Mode == "local"
	s.metaMu.RUnlock()
	mem, ok := s.store.(*MemStore)
	if !ok || !isLocal {
		writeProblem(w, Conflict(routeOf(r), "local re-capture is available only in --local mode"))
		return
	}
	var req LocalRefreshRequest
	if r.ContentLength > 0 {
		if prob := decodeJSONBody(r, &req); prob != nil {
			writeProblem(w, prob)
			return
		}
	}
	mem.mu.RLock()
	mode := mem.localOpts.Mode
	baseRef := mem.localOpts.BaseRef
	mem.mu.RUnlock()
	if strings.TrimSpace(req.Mode) != "" {
		nextMode := snapshot.Mode(strings.TrimSpace(req.Mode))
		if !nextMode.Valid() {
			writeProblem(w, InvalidInput(routeOf(r), "mode must be working_tree, staged, or base"))
			return
		}
		mode = nextMode
	}
	if strings.TrimSpace(req.BaseRef) != "" {
		baseRef = strings.TrimSpace(req.BaseRef)
	}
	if mode == snapshot.ModeBase && strings.TrimSpace(baseRef) == "" {
		writeProblem(w, InvalidInput(routeOf(r), "baseRef is required when mode is base"))
		return
	}
	snap, run, err := mem.RefreshLocalWithOpts(mode, baseRef)
	if err != nil {
		if errors.Is(err, store.ErrInvalidInput) {
			writeProblem(w, InvalidInput(routeOf(r), err.Error()))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("refresh local checkout: %v", err)))
		return
	}
	s.metaMu.Lock()
	s.meta.LocalMode = string(mode)
	if mode == snapshot.ModeBase {
		s.meta.LocalBaseRef = baseRef
	} else {
		s.meta.LocalBaseRef = ""
	}
	s.metaMu.Unlock()
	writeJSON(w, http.StatusOK, LocalRefreshResponse{
		SnapshotID:  string(snap.ID),
		RunID:       string(run.ID),
		PatchDigest: snap.PatchDigest,
		Complete:    snap.Complete,
		Mode:        string(mode),
		BaseRef:     baseRef,
	})
}

func safeFilenameSegment(raw string) string {
	return strings.Map(func(c rune) rune {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			return c
		}
		return '_'
	}, raw)
}

func (s *Server) handleExportRepository(w http.ResponseWriter, r *http.Request) {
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
	event := s.newAuditEvent(r, "export.repository", "repository", string(repo.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = repo.WorkspaceID
	event.Detail["format"] = "json"
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	snaps, err := s.listSnapshotsMeta(r.Context(), repo.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list snapshots: %v", err)))
		return
	}
	bundle := RepoExportBundle{
		ExportedAt:     time.Now().UTC(),
		Repository:     toAPIRepository(repo),
		Snapshots:      make([]*Snapshot, 0, len(snaps)),
		Runs:           []*Run{},
		Findings:       []*Finding{},
		FileReviews:    []*FileReview{},
		Notes:          []*ReviewNote{},
		PublishIntents: []*PublishIntent{},
		LearnedRules:   []*LearnedRule{},
	}
	ws, hasWS := s.workspaceStore()
	for _, sn := range snaps {
		runs, err := s.store.ListRunsBySnapshot(r.Context(), sn.ID)
		if err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list runs: %v", err)))
			return
		}
		apiSnap := &Snapshot{
			ID:                string(sn.ID),
			RepositoryID:      string(sn.RepositoryID),
			PullRequestNumber: sn.PullRequestNumber,
			PRTitle:           sn.PRTitle,
			PRAuthor:          sn.PRAuthor,
			PRURL:             sn.PRURL,
			BaseRef:           sn.BaseRef,
			HeadRef:           sn.HeadRef,
			IssueContext:      toAPIIssueRefs(sn.IssueContext),
			Mode:              Mode(sn.Mode),
			Base:              sn.Base,
			Head:              sn.Head,
			PatchDigest:       sn.PatchDigest,
			Complete:          sn.Complete,
			IncompleteReasons: sn.IncompleteReasons,
			CreatedAt:         sn.CreatedAt,
		}
		var latest *store.Run
		for _, ru := range runs {
			if latest == nil || ru.CreatedAt.After(latest.CreatedAt) {
				latest = ru
			}
			findings, err := s.store.ListFindings(r.Context(), ru.ID)
			if err != nil {
				writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list findings: %v", err)))
				return
			}
			apiRun := &Run{
				ID:                string(ru.ID),
				SnapshotID:        string(ru.SnapshotID),
				PolicyRevision:    ru.PolicyRevision,
				PolicySource:      ru.PolicySource,
				State:             State(ru.State),
				Verdict:           Verdict(ru.Verdict),
				IncompleteReasons: ru.IncompleteReasons,
				CreatedAt:         ru.CreatedAt,
				CompletedAt:       ru.CompletedAt,
			}
			if ru.Coverage != nil {
				cov := FromReviewCoverage(*ru.Coverage)
				apiRun.Coverage = &cov
			}
			if ru.Usage != nil {
				apiRun.Usage = &RunUsage{
					Provider:          ru.Usage.Provider,
					InputTokens:       ru.Usage.InputTokens,
					OutputTokens:      ru.Usage.OutputTokens,
					UsageKnown:        ru.Usage.UsageKnown,
					UnknownReason:     ru.Usage.UnknownReason,
					CostKnown:         ru.Usage.CostKnown,
					CostUSD:           ru.Usage.CostUSD,
					UnknownCostReason: ru.Usage.UnknownCostReason,
					Basis:             ru.Usage.Basis,
				}
			}
			for _, f := range findings {
				if f.Suppressed {
					apiRun.SuppressedCount++
				} else {
					apiRun.FindingsCount++
				}
				bundle.Findings = append(bundle.Findings, toAPIFinding(f))
			}
			bundle.Runs = append(bundle.Runs, apiRun)
			if hasWS {
				if intents, err := ws.ListPublishIntents(r.Context(), ru.ID); err == nil {
					for _, pi := range intents {
						bundle.PublishIntents = append(bundle.PublishIntents, toAPIPublishIntent(pi))
					}
				}
			}
		}
		if latest != nil {
			apiSnap.LatestRun = &RunSummary{
				ID:        string(latest.ID),
				State:     State(latest.State),
				Verdict:   Verdict(latest.Verdict),
				CreatedAt: latest.CreatedAt,
			}
		}
		bundle.Snapshots = append(bundle.Snapshots, apiSnap)
		if hasWS {
			if frs, err := ws.ListFileReviews(r.Context(), sn.ID); err == nil {
				for _, fr := range frs {
					bundle.FileReviews = append(bundle.FileReviews, &FileReview{
						ID:            string(fr.ID),
						SnapshotID:    string(fr.SnapshotID),
						Path:          fr.Path,
						ContentDigest: fr.ContentDigest,
						Reviewed:      fr.Reviewed,
						Reviewer:      fr.Reviewer,
						Verified:      fr.ActorID != "",
						ReviewedAt:    fr.ReviewedAt,
					})
				}
			}
			if notes, err := ws.ListReviewNotes(r.Context(), sn.ID); err == nil {
				for _, n := range notes {
					bundle.Notes = append(bundle.Notes, &ReviewNote{
						ID:         string(n.ID),
						SnapshotID: string(n.SnapshotID),
						Path:       n.Path,
						Side:       Side(n.Side),
						StartLine:  n.StartLine,
						EndLine:    n.EndLine,
						Author:     n.Author,
						Verified:   n.ActorID != "",
						Body:       n.Body,
						Resolved:   n.Resolved,
						CreatedAt:  n.CreatedAt,
						UpdatedAt:  n.UpdatedAt,
					})
				}
			}
		}
	}
	if hasWS {
		if rules, err := ws.ListLearnedRules(r.Context(), repo.WorkspaceID); err == nil {
			for _, lr := range rules {
				if lr.RepositoryID == "" || lr.RepositoryID == repo.ID {
					bundle.LearnedRules = append(bundle.LearnedRules, toAPILearnedRule(lr))
				}
			}
		}
	}
	fname := fmt.Sprintf("diffotter-repo-export-%s-%s.json", safeFilenameSegment(owner), safeFilenameSegment(name))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fname))
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(bundle); err != nil {
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
}

func (s *Server) handleDeleteRepositoryData(w http.ResponseWriter, r *http.Request) {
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
	var req RepoDeleteRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	if strings.TrimSpace(req.ConfirmRepo) != repo.FullName {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("confirmRepo must exactly match %q", repo.FullName)))
		return
	}
	deleter, ok := s.store.(repoDataDeleter)
	if !ok {
		writeProblem(w, Conflict(routeOf(r), "configured store does not support repository data deletion"))
		return
	}
	event := s.newAuditEvent(r, "repository.data.delete", "repository", string(repo.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = repo.WorkspaceID
	event.Detail["repository"] = repo.FullName
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	rep, err := deleter.DeleteRepositoryData(r.Context(), repo.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("delete repository data: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.Detail["count"] = strconv.FormatInt(rep.SnapshotsDeleted+rep.LearnedRulesDeleted, 10)
	writeJSON(w, http.StatusOK, RepoDeleteResponse{
		RepositoryID:        string(rep.RepositoryID),
		FullName:            repo.FullName,
		SnapshotsDeleted:    rep.SnapshotsDeleted,
		LearnedRulesDeleted: rep.LearnedRulesDeleted,
		DeletedAt:           rep.DeletedAt,
	})
}

func parseRetentionDuration(raw string) (time.Duration, error) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return 0, errors.New("olderThan is required (for example 30d or 720h)")
	}
	if strings.HasSuffix(s, "d") {
		numStr := strings.TrimSuffix(s, "d")
		days, err := strconv.Atoi(numStr)
		if err != nil || days <= 0 {
			return 0, fmt.Errorf("invalid duration %q (expected positive days like 30d)", raw)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid duration %q (expected positive duration like 30d or 720h)", raw)
	}
	return d, nil
}

func (s *Server) handlePruneRetention(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	var req RetentionPruneRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	opts := store.PruneOptions{DefaultRetentionDays: store.DefaultRetentionDays, Apply: req.Apply}
	if raw := strings.TrimSpace(req.OlderThan); raw != "" {
		dur, err := parseRetentionDuration(raw)
		if err != nil {
			writeProblem(w, InvalidInput(routeOf(r), err.Error()))
			return
		}
		opts.ExplicitOlderThan = &dur
	}
	event := s.newAuditEvent(r, "retention.prune", "retention", "global", store.AuditOutcomeFailure)
	event.Detail["apply"] = strconv.FormatBool(req.Apply)
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	pruner, ok := s.store.(retentionPruner)
	if !ok {
		writeProblem(w, Conflict(routeOf(r), "retention pruning requires Postgres storage (not available in demo or local mode)"))
		return
	}
	rep, err := pruner.PruneOldData(r.Context(), opts)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("prune retention data: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.Detail["count"] = strconv.FormatInt(rep.DeliveriesCount+rep.PatchesCleared, 10)
	resp := RetentionPruneResponse{
		DryRun:               rep.DryRun,
		Cutoff:               rep.Cutoff,
		DeliveriesCount:      rep.DeliveriesCount,
		PatchesCleared:       rep.PatchesCleared,
		RetentionMode:        rep.RetentionMode,
		DefaultRetentionDays: rep.DefaultRetentionDays,
	}
	for _, wc := range rep.WorkspaceCutoffs {
		resp.WorkspaceCutoffs = append(resp.WorkspaceCutoffs, WorkspacePruneCutoff{
			WorkspaceID:   string(wc.WorkspaceID),
			RetentionDays: wc.RetentionDays,
			Cutoff:        wc.Cutoff,
		})
	}
	writeJSON(w, http.StatusOK, resp)
}

// resolveRetentionWorkspace resolves the target workspace for the retention
// set/show routes, mirroring the digest handler's resolution and scope rules.
func (s *Server) resolveRetentionWorkspace(r *http.Request) (*store.Workspace, *Problem) {
	workspaceID, prob := s.authRequired(r)
	if prob != nil {
		return nil, prob
	}
	displayWS := strings.TrimSpace(r.URL.Query().Get("workspace"))
	if displayWS == "" {
		s.metaMu.RLock()
		displayWS = s.meta.Workspace
		s.metaMu.RUnlock()
	}
	if workspaceID == "" {
		workspaceID = s.resolveWorkspace(r.Context(), displayWS)
	}
	if workspaceID == "" {
		return nil, InvalidInput(routeOf(r), "workspace is required (pass ?workspace=<id|name>)")
	}
	if prob := s.requireWorkspaceScope(r, store.ID(workspaceID)); prob != nil {
		return nil, prob
	}
	finder, ok := s.store.(workspaceFinder)
	if !ok {
		return nil, internalServerError(routeOf(r), "configured store does not support workspace lookup")
	}
	ws, err := finder.FindWorkspace(r.Context(), workspaceID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, NotFound(routeOf(r), fmt.Sprintf("workspace %q not found", workspaceID))
		}
		return nil, internalServerError(routeOf(r), fmt.Sprintf("find workspace: %v", err))
	}
	return ws, nil
}

func toWorkspaceRetentionResponse(ws *store.Workspace) WorkspaceRetentionResponse {
	resp := WorkspaceRetentionResponse{
		WorkspaceID:   string(ws.ID),
		WorkspaceName: ws.Name,
		EffectiveDays: store.DefaultRetentionDays,
		Source:        "global-default",
	}
	if ws.RetentionDays != nil {
		days := *ws.RetentionDays
		resp.RetentionDays = &days
		resp.EffectiveDays = days
		resp.Source = "workspace"
	}
	return resp
}

func (s *Server) handleGetWorkspaceRetention(w http.ResponseWriter, r *http.Request) {
	ws, prob := s.resolveRetentionWorkspace(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	writeJSON(w, http.StatusOK, toWorkspaceRetentionResponse(ws))
}

func (s *Server) handleSetWorkspaceRetention(w http.ResponseWriter, r *http.Request) {
	ws, prob := s.resolveRetentionWorkspace(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	setter, ok := s.store.(workspaceRetentionSetter)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support updating workspace retention"))
		return
	}
	event := s.newAuditEvent(r, "settings.workspace.retention", "workspace", string(ws.ID), store.AuditOutcomeFailure)
	event.WorkspaceID = ws.ID
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	var req WorkspaceRetentionRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	if req.RetentionDays != nil && (*req.RetentionDays < store.MinRetentionDays || *req.RetentionDays > store.MaxRetentionDays) {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("retentionDays must be between %d and %d or null", store.MinRetentionDays, store.MaxRetentionDays)))
		return
	}
	updated, err := setter.SetWorkspaceRetention(r.Context(), ws.ID, req.RetentionDays)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("set workspace retention: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	writeJSON(w, http.StatusOK, toWorkspaceRetentionResponse(updated))
}
