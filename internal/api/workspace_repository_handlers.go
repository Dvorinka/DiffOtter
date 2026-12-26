package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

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
