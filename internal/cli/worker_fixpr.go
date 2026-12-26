package cli

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/fixpr"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

type suggestionGroup struct {
	path        string
	suggestions []review.Suggestion
}

// autoFixPR files a deterministic fix pull request when automatic fixes are
// enabled and the review produced applicable suggestions. It runs only with
// the same publishing gates as every other write: global opt-in, repository
// opt-in, contents write, pull_requests write, and an unchanged open PR head.
func (w *postgresWorker) runAutoFixPR(ctx context.Context, repo *store.Repository, snap *store.Snapshot, run *store.Run, findings []*store.Finding) string {
	if !w.autoFixPR || !w.publishGloballyEnabled || !repo.PublishEnabled || snap == nil || !snap.Complete || snap.PullRequestNumber <= 0 {
		return ""
	}
	fp := forge.AsFixPullForge(w.forgeFor(store.ForgeFromContext(ctx)))
	if fp == nil {
		return ""
	}
	groups := collectSuggestionGroups(findings)
	if len(groups) == 0 {
		return ""
	}
	inst, err := w.store.GetInstallation(ctx, repo.InstallationID)
	if err != nil {
		return " fix_pr_err=" + boundedNote(fmt.Sprintf("installation: %v", err))
	}
	gate := forge.PublishGate{
		GlobalEnabled: w.publishGloballyEnabled,
		RepoEnabled:   repo.PublishEnabled,
		Permissions:   inst.Permissions,
	}
	if err := gate.Check("contents"); err != nil {
		if errors.Is(err, forge.ErrMissingWritePermission) {
			return " fix_pr_skip=contents_write_required"
		}
		if errors.Is(err, forge.ErrPublishDisabled) {
			return " fix_pr_skip=publish_disabled"
		}
		return " fix_pr_err=" + boundedNote(err.Error())
	}
	if err := gate.Check("pull_requests"); err != nil {
		return " fix_pr_skip=pull_requests_write_required"
	}

	var edits []forge.FixFileEdit
	var applied []fixpr.AppliedFinding
	var skipped []string
	for _, g := range groups {
		file, err := fp.FetchFileAtRef(ctx, repo.InstallationID, repo.Owner, repo.Name, g.path, snap.Head, 1024*1024)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("`%s`: head file could not be fetched", g.path))
			continue
		}
		content := file.Content
		changed := false
		for _, s := range g.suggestions {
			next, applyErr := fixpr.Apply(content, s.Diff)
			if applyErr != nil {
				skipped = append(skipped, fmt.Sprintf("%s (%s): suggestion no longer applies to the head file", s.Title, g.path))
				continue
			}
			if string(next) == string(content) {
				continue
			}
			content = next
			changed = true
			applied = append(applied, fixpr.AppliedFinding{
				FindingID: findingIDForSuggestion(findings, g.path, s),
				Title:     s.Title,
				Path:      g.path,
				Line:      s.StartLine,
			})
		}
		if changed {
			edits = append(edits, forge.FixFileEdit{Path: g.path, Content: content})
		}
	}
	if len(edits) == 0 {
		return " fix_pr_skip=no_applicable_fixes"
	}

	branch := fixBranchName(snap.PullRequestNumber, run.ID)
	body := fixpr.Body(fixpr.BodyInput{
		PRNumber:     int(snap.PullRequestNumber),
		PRTitle:      snap.PRTitle,
		PRURL:        snap.PRURL,
		HeadSHA:      snap.Head,
		RunID:        string(run.ID),
		Applied:      applied,
		Skipped:      skipped,
		DashboardURL: w.dashboardURL,
	})
	outcome, err := fp.CreateFixPull(ctx, gate, repo.InstallationID, repo.Owner, repo.Name, int(snap.PullRequestNumber), forge.FixPullRequest{
		HeadRef: snap.HeadRef,
		HeadSHA: snap.Head,
		Branch:  branch,
		Title:   fixpr.Title(int(snap.PullRequestNumber), len(applied)),
		Body:    body,
		Files:   edits,
	})
	if err != nil {
		if errors.Is(err, forge.ErrMissingWritePermission) {
			return " fix_pr_skip=contents_write_required"
		}
		if errors.Is(err, forge.ErrPublishDisabled) {
			return " fix_pr_skip=publish_disabled"
		}
		if errors.Is(err, forge.ErrHeadSuperseded) {
			return " fix_pr_skip=head_superseded"
		}
		return " fix_pr_err=" + boundedNote(err.Error())
	}
	state := "published"
	if outcome.Reconciled {
		state = "reconciled"
	}
	return fmt.Sprintf(" fix_pr=%s:%s", state, outcome.URL)
}

// collectSuggestionGroups groups unsuppressed finding suggestions by path in
// deterministic finding order.
func collectSuggestionGroups(findings []*store.Finding) []suggestionGroup {
	byPath := map[string][]review.Suggestion{}
	var order []string
	for _, f := range findings {
		if f == nil || f.Suppressed || len(f.Suggestions) == 0 {
			continue
		}
		for _, s := range f.Suggestions {
			if strings.TrimSpace(s.Path) == "" || strings.TrimSpace(s.Diff) == "" {
				continue
			}
			if _, ok := byPath[s.Path]; !ok {
				order = append(order, s.Path)
			}
			byPath[s.Path] = append(byPath[s.Path], s)
		}
	}
	sort.Strings(order)
	out := make([]suggestionGroup, 0, len(order))
	for _, p := range order {
		out = append(out, suggestionGroup{path: p, suggestions: byPath[p]})
	}
	return out
}

func findingIDForSuggestion(findings []*store.Finding, path string, s review.Suggestion) string {
	for _, f := range findings {
		if f == nil || f.Suppressed {
			continue
		}
		for _, cand := range f.Suggestions {
			if cand.Path == path && cand.Title == s.Title && cand.StartLine == s.StartLine {
				return string(f.ID)
			}
		}
	}
	return ""
}

func fixBranchName(prNumber int64, runID store.ID) string {
	raw := strings.ToLower(string(runID))
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	suffix := b.String()
	if len(suffix) > 8 {
		suffix = suffix[len(suffix)-8:]
	}
	if suffix == "" {
		suffix = "run"
	}
	return fmt.Sprintf("diffotter/fix-pr%d-%s", prNumber, suffix)
}

func boundedNote(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		return s[:200] + "..."
	}
	return s
}
