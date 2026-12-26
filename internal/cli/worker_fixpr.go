package cli

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/fixpr"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

type suggestionItem struct {
	findingID  string
	suggestion review.Suggestion
}

type suggestionGroup struct {
	path        string
	suggestions []suggestionItem
}

// autoFixPR files a deterministic fix pull request when automatic fixes are
// enabled and the review produced applicable suggestions. It runs only with
// the same publishing gates as every other write: global opt-in, repository
// opt-in, contents write, pull_requests write, and an unchanged open PR head.
// It records a durable publish intent (mode fix_pr) before writing so retries
// and concurrent workers reconcile instead of duplicating. Errors are reported
// on the delivery line and never fail the completed review.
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
	var conflicts []string
	var skipped []string
	for _, g := range groups {
		file, err := fp.FetchFileAtRef(ctx, repo.InstallationID, repo.Owner, repo.Name, g.path, snap.Head, 1024*1024)
		if err != nil {
			if errors.Is(err, forge.ErrFileTooLarge) {
				skipped = append(skipped, fmt.Sprintf("`%s`: head file exceeds the 1 MiB fix limit", g.path))
			} else {
				skipped = append(skipped, fmt.Sprintf("`%s`: head file could not be fetched", g.path))
			}
			continue
		}
		editsInput := make([]fixpr.Edit, 0, len(g.suggestions))
		byKey := make(map[string]suggestionItem, len(g.suggestions))
		for i, item := range g.suggestions {
			key := strconv.Itoa(i)
			byKey[key] = item
			editsInput = append(editsInput, fixpr.Edit{Key: key, Path: g.path, Diff: item.suggestion.Diff})
		}
		result := fixpr.ApplyAtomic(file.Content, g.path, editsInput)
		changed := string(result.Content) != string(file.Content)
		for _, key := range result.Applied {
			item, ok := byKey[key]
			if !ok || !changed {
				continue
			}
			applied = append(applied, fixpr.AppliedFinding{
				FindingID: item.findingID,
				Title:     item.suggestion.Title,
				Path:      g.path,
				Line:      item.suggestion.StartLine,
			})
		}
		for _, conflict := range result.Conflicts {
			item, ok := byKey[conflict.Key]
			if !ok {
				conflicts = append(conflicts, fmt.Sprintf("`%s`: %s", g.path, conflict.Reason))
				continue
			}
			conflicts = append(conflicts, fmt.Sprintf("%s (`%s`): %s", item.suggestion.Title, g.path, conflict.Reason))
		}
		if changed && len(result.Applied) > 0 {
			edits = append(edits, forge.FixFileEdit{Path: g.path, Content: result.Content})
		}
	}
	if len(edits) == 0 {
		note := " fix_pr_skip=no_applicable_fixes"
		if len(conflicts) > 0 {
			note += fmt.Sprintf(" conflicts=%d", len(conflicts))
		}
		return note
	}

	branch := fixBranchName(snap.PullRequestNumber, run.ID)
	body := fixpr.Body(fixpr.BodyInput{
		PRNumber:     int(snap.PullRequestNumber),
		PRTitle:      snap.PRTitle,
		PRURL:        snap.PRURL,
		HeadSHA:      snap.Head,
		RunID:        string(run.ID),
		Applied:      applied,
		Conflicts:    conflicts,
		Skipped:      skipped,
		DashboardURL: w.dashboardURL,
	})
	candidate := &store.PublishIntent{
		RunID:          run.ID,
		SnapshotID:     snap.ID,
		HeadSHA:        snap.Head,
		Mode:           "fix_pr",
		State:          store.PublishStatePending,
		SummaryBody:    body,
		InlineCount:    len(applied),
		Actor:          "worker",
		IdempotencyKey: publish.IdempotencyKey(run.ID, snap.Head, "fix_pr"),
	}
	intent, claimed, claimErr := w.store.ClaimPublishIntent(ctx, candidate, publish.DefaultClaimExpiry)
	if claimErr != nil {
		return " fix_pr_err=" + boundedNote(fmt.Sprintf("claim intent: %v", claimErr))
	}
	if !claimed {
		return fixIntentNote(intent)
	}

	outcome, fixErr := fp.CreateFixPull(ctx, gate, repo.InstallationID, repo.Owner, repo.Name, int(snap.PullRequestNumber), forge.FixPullRequest{
		HeadRef: snap.HeadRef,
		HeadSHA: snap.Head,
		Branch:  branch,
		Title:   fixpr.Title(int(snap.PullRequestNumber), len(applied)),
		Body:    body,
		Files:   edits,
	})
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if fixErr != nil {
		state, lastError := classifyFixPullError(fixErr)
		if _, finishErr := w.store.FinishPublishIntent(finishCtx, intent.ID, intent.Attempts, state, "", "", boundedNote(lastError), false); finishErr != nil {
			return " fix_pr_err=" + boundedNote(fmt.Sprintf("%s (record intent: %v)", lastError, finishErr))
		}
		switch {
		case errors.Is(fixErr, forge.ErrHeadSuperseded):
			return " fix_pr_skip=head_superseded"
		case errors.Is(fixErr, forge.ErrMissingWritePermission):
			return " fix_pr_skip=contents_write_required"
		case errors.Is(fixErr, forge.ErrPublishDisabled):
			return " fix_pr_skip=publish_disabled"
		default:
			return " fix_pr_err=" + boundedNote(lastError)
		}
	}
	if _, finishErr := w.store.FinishPublishIntent(finishCtx, intent.ID, intent.Attempts, store.PublishStatePublished, outcome.ExternalID, outcome.URL, "", outcome.Reconciled); finishErr != nil {
		return " fix_pr_err=" + boundedNote(fmt.Sprintf("fix PR %s created but intent recording failed: %v", outcome.URL, finishErr))
	}
	state := "published"
	if outcome.Reconciled {
		state = "reconciled"
	}
	return fmt.Sprintf(" fix_pr=%s:%s", state, outcome.URL)
}

func fixIntentNote(intent *store.PublishIntent) string {
	if intent == nil {
		return " fix_pr_skip=already_recorded"
	}
	switch intent.State {
	case store.PublishStatePublished:
		if intent.ExternalURL != "" {
			return " fix_pr=reconciled:" + intent.ExternalURL
		}
		return " fix_pr_skip=already_recorded"
	case store.PublishStateSuperseded:
		return " fix_pr_skip=head_superseded"
	case store.PublishStatePending:
		return " fix_pr_pending=claimed"
	default:
		return " fix_pr_skip=intent_" + boundedNote(intent.State)
	}
}

func classifyFixPullError(err error) (state, lastError string) {
	lastError = err.Error()
	switch {
	case errors.Is(err, forge.ErrHeadSuperseded):
		return store.PublishStateSuperseded, lastError
	case errors.Is(err, forge.ErrMissingWritePermission), errors.Is(err, forge.ErrPublishDisabled):
		return store.PublishStateFailed, lastError
	}
	if errors.Is(err, forge.ErrWriteOutcomeUnknown) {
		if code, ok := forge.StatusCode(err); ok && code >= 400 && code < 500 {
			return store.PublishStateFailed, lastError
		}
		return store.PublishStateUnknown, lastError
	}
	return store.PublishStateFailed, lastError
}

// collectSuggestionGroups groups unsuppressed finding suggestions by path in
// deterministic finding order, sorting paths and suggestions within each path.
func collectSuggestionGroups(findings []*store.Finding) []suggestionGroup {
	byPath := map[string][]suggestionItem{}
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
			byPath[s.Path] = append(byPath[s.Path], suggestionItem{findingID: string(f.ID), suggestion: s})
		}
	}
	sort.Strings(order)
	out := make([]suggestionGroup, 0, len(order))
	for _, p := range order {
		items := byPath[p]
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].suggestion.StartLine != items[j].suggestion.StartLine {
				return items[i].suggestion.StartLine < items[j].suggestion.StartLine
			}
			if items[i].suggestion.EndLine != items[j].suggestion.EndLine {
				return items[i].suggestion.EndLine < items[j].suggestion.EndLine
			}
			if items[i].suggestion.Title != items[j].suggestion.Title {
				return items[i].suggestion.Title < items[j].suggestion.Title
			}
			return items[i].findingID < items[j].findingID
		})
		out = append(out, suggestionGroup{path: p, suggestions: items})
	}
	return out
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
	r := []rune(s)
	if len(r) > 200 {
		return string(r[:200]) + "..."
	}
	return s
}
