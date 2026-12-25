package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/prereview"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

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
