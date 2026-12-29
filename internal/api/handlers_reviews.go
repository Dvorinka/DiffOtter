package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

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
	if run.Support != nil {
		summary := *run.Support
		summary.Errors = append([]string(nil), run.Support.Errors...)
		out.Support = &summary
	}
	if run.Usage != nil {
		total := run.Usage.TotalTokens
		if total == 0 && run.Usage.UsageKnown {
			total = run.Usage.InputTokens + run.Usage.CachedInputTokens + run.Usage.OutputTokens + run.Usage.ReasoningTokens
		}
		out.Usage = &RunUsage{
			Provider:          run.Usage.Provider,
			InputTokens:       run.Usage.InputTokens,
			CachedInputTokens: run.Usage.CachedInputTokens,
			CacheWriteTokens:  run.Usage.CacheWriteTokens,
			OutputTokens:      run.Usage.OutputTokens,
			ReasoningTokens:   run.Usage.ReasoningTokens,
			TotalTokens:       total,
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
		ID:                   string(f.ID),
		RunID:                string(f.RunID),
		Severity:             Severity(f.Severity),
		Category:             f.Category,
		Message:              f.Message,
		Suppressed:           f.Suppressed,
		Disposition:          disposition,
		DispositionNote:      f.DispositionNote,
		DispositionBy:        f.DispositionBy,
		DispositionAt:        f.DispositionAt,
		LifecycleState:       f.LifecycleState,
		Fingerprint:          f.Fingerprint,
		ResolvedInSnapshotID: f.ResolvedInSnapshotID,
		Version:              version,
		CreatedAt:            f.CreatedAt,
	}
	for _, e := range f.Evidence {
		out.Evidence = append(out.Evidence, Evidence{
			Path:      e.Path,
			Side:      Side(e.Side),
			StartLine: e.StartLine,
			EndLine:   e.EndLine,
		})
	}
	if f.Support != nil {
		sp := *f.Support
		if f.Support.Probabilities != nil {
			sp.Probabilities = make(map[string]float64, len(f.Support.Probabilities))
			for k, v := range f.Support.Probabilities {
				sp.Probabilities[k] = v
			}
		}
		out.Support = &sp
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
