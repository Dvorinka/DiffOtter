package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestOverviewCLIRunsCockpitAndLearningSignals(t *testing.T) {
	dsn := createTestDatabase(t)
	ctx := context.Background()
	if _, err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()

	// Empty workspace cockpit must report honest zeroes and "Needs data".
	emptyWS := &store.Workspace{Name: "ws-empty"}
	if err := s.CreateWorkspace(ctx, emptyWS); err != nil {
		t.Fatalf("CreateWorkspace empty: %v", err)
	}
	emptyCP, err := s.GetWorkspaceCockpit(ctx, string(emptyWS.ID), "", 15, store.CockpitLearningStatus{WindowDays: 90})
	if err != nil {
		t.Fatalf("empty GetWorkspaceCockpit: %v", err)
	}
	if emptyCP.PRsProcessed != 0 || emptyCP.SuggestionsSent != 0 || emptyCP.NegativeVoteRate != nil {
		t.Fatalf("expected honest zeroes on empty cockpit: %+v", emptyCP)
	}
	if emptyCP.Productivity.DeployFreqTier != "Needs data" || emptyCP.Productivity.CycleTimeTier != "Needs data" ||
		emptyCP.Productivity.BugRatioTier != "Needs data" || emptyCP.Productivity.PRSizeTier != "Needs data" {
		t.Fatalf("expected Needs data tiers on empty cockpit: %+v", emptyCP.Productivity)
	}

	// Populated workspace with one PR (issue checklist, findings, dispositions, note) and one CLI run.
	ws := &store.Workspace{Name: "ws-cockpit"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if err := s.UpsertInstallation(ctx, &store.Installation{
		ID: 801, AccountLogin: "octo", RepositorySelection: "selected", AccessState: store.InstallationActive,
	}); err != nil {
		t.Fatalf("UpsertInstallation: %v", err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: 801, ProviderRepository: "8011",
		Owner: "octo", Name: "pay", FullName: "octo/pay",
		RepositorySelection: "selected", AccessState: store.RepositoryActive,
	}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	prPatch := []byte("diff --git a/client.go b/client.go\n--- a/client.go\n+++ b/client.go\n@@ -1 +1,2 @@\n+Timeout: 30 * time.Second\n")
	prSnap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 12,
		PRTitle: "Add 30s webhook timeout", PRAuthor: "alice",
		BaseRef: "main", HeadRef: "feat/timeout", Mode: snapshot.ModeBase,
		Base: "1111111111111111111111111111111111111111", Head: "2222222222222222222222222222222222222222",
		PatchDigest: "sha256:cp1", Patch: prPatch, Complete: true,
		IssueContext: []store.IssueRef{{
			Number: 77, Title: "Webhook timeout", State: "open",
			BodyExcerpt: "- [ ] Add 30s timeout to webhook client\n",
		}},
	}
	if err := s.CreateSnapshot(ctx, prSnap); err != nil {
		t.Fatalf("CreateSnapshot PR: %v", err)
	}
	prRun := &store.Run{SnapshotID: prSnap.ID, PolicyRevision: "v1", State: review.StatePending, Verdict: review.VerdictUnknown}
	if err := s.CreateRun(ctx, prRun); err != nil {
		t.Fatalf("CreateRun PR: %v", err)
	}
	fErr := &store.Finding{
		Severity: review.SeverityError, Category: "security", Message: "TLS verify disabled",
		Evidence: []review.Evidence{{Path: "client.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
	}
	fAcc := &store.Finding{
		Severity: review.SeverityWarning, Category: "timeout", Message: "Add explicit timeout",
		Evidence: []review.Evidence{{Path: "client.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
	}
	fDis := &store.Finding{
		Severity: review.SeverityInfo, Category: "style", Message: "Rename helper",
		Evidence: []review.Evidence{{Path: "client.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
	}
	if err := s.CompleteRun(ctx, prRun.ID, review.StateCompleted, review.VerdictNeedsAttention,
		review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, nil, nil, nil, nil, nil,
		[]*store.Finding{fErr, fAcc, fDis}); err != nil {
		t.Fatalf("CompleteRun PR: %v", err)
	}
	if _, err := s.UpdateFindingDisposition(ctx, fAcc.ID, 1, store.DispositionAccepted, "Done in patch", "bob"); err != nil {
		t.Fatalf("accept finding: %v", err)
	}
	if _, err := s.UpdateFindingDisposition(ctx, fDis.ID, 1, store.DispositionDismissed, "Keep existing helper name", "alice"); err != nil {
		t.Fatalf("dismiss finding: %v", err)
	}
	if _, err := s.CreateReviewNote(ctx, &store.ReviewNote{
		SnapshotID: prSnap.ID, Path: "client.go", Side: review.SideNew, StartLine: 1, EndLine: 1,
		Author: "bob", Body: "Always enforce explicit HTTP client timeouts before merging.",
	}); err != nil {
		t.Fatalf("CreateReviewNote: %v", err)
	}

	// CLI run (pull_request_number = 0).
	cliSnap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 0, PRTitle: "CLI local review",
		PRAuthor: "tdvorak", Mode: snapshot.ModeWorkingTree,
		Base: "1111111111111111111111111111111111111111", Head: "working-tree",
		PatchDigest: "sha256:cli1", Patch: prPatch, Complete: true,
	}
	if err := s.CreateSnapshot(ctx, cliSnap); err != nil {
		t.Fatalf("CreateSnapshot CLI: %v", err)
	}
	cliRun := &store.Run{SnapshotID: cliSnap.ID, PolicyRevision: "v1", State: review.StatePending, Verdict: review.VerdictUnknown}
	if err := s.CreateRun(ctx, cliRun); err != nil {
		t.Fatalf("CreateRun CLI: %v", err)
	}
	if err := s.CompleteRun(ctx, cliRun.ID, review.StateCompleted, review.VerdictClean,
		review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, nil, nil, nil, nil, nil, nil); err != nil {
		t.Fatalf("CompleteRun CLI: %v", err)
	}

	// Verify Overview extended fields and CLI runs.
	ov, err := s.GetOverview(ctx, string(ws.ID), "", false)
	if err != nil {
		t.Fatalf("GetOverview: %v", err)
	}
	if len(ov.PRs) != 1 || ov.PRs[0].Source != "pr" || ov.PRs[0].PRState != "open" || !ov.PRs[0].ReviewedToday {
		t.Fatalf("unexpected overview PR rows: %+v", ov.PRs)
	}
	if len(ov.CLIRuns) != 1 || ov.CLIRuns[0].Source != "cli" || ov.CLIRuns[0].PRState != "local" || !ov.CLIRuns[0].ReviewedToday {
		t.Fatalf("unexpected overview CLI rows: %+v", ov.CLIRuns)
	}
	if ov.ReviewedTodayCount != 2 || ov.NeedsAttentionCount != 1 {
		t.Fatalf("unexpected overview counts: today=%d skipped=%d attention=%d", ov.ReviewedTodayCount, ov.SkippedCount, ov.NeedsAttentionCount)
	}

	// Verify populated Cockpit payload.
	cp, err := s.GetWorkspaceCockpit(ctx, string(ws.ID), "", 15, store.CockpitLearningStatus{Enabled: true, WindowDays: 90, ExcludedAuthors: []string{"bot"}})
	if err != nil {
		t.Fatalf("GetWorkspaceCockpit populated: %v", err)
	}
	if cp.PRsProcessed != 1 || cp.SuggestionsSent != 3 || cp.SuggestionsImplemented != 1 || cp.NegativeVotes != 1 || cp.CriticalUnaddressed != 1 {
		t.Fatalf("unexpected cockpit metrics: %+v", cp)
	}
	if cp.NegativeVoteRate == nil || *cp.NegativeVoteRate != 50 {
		t.Fatalf("expected negativeVoteRate 50, got %v", cp.NegativeVoteRate)
	}
	if len(cp.Hotspots) != 1 || len(cp.DebtItems) != 1 || len(cp.DeliveredAsAsked) != 1 || cp.DeliveredAsAsked[0].Status != "met" {
		t.Fatalf("unexpected cockpit lists: hotspots=%+v debt=%+v delivered=%+v", cp.Hotspots, cp.DebtItems, cp.DeliveredAsAsked)
	}

	// Verify CollectPastReviewSignals scoped to workspace, repository, and window.
	since := time.Now().UTC().Add(-24 * time.Hour)
	findings, notes, err := s.CollectPastReviewSignals(ctx, string(ws.ID), "octo/pay", since)
	if err != nil {
		t.Fatalf("CollectPastReviewSignals: %v", err)
	}
	if len(findings) != 3 || len(notes) != 1 {
		t.Fatalf("expected 3 findings and 1 note, got findings=%d notes=%d", len(findings), len(notes))
	}
	noneFindings, noneNotes, err := s.CollectPastReviewSignals(ctx, string(ws.ID), "octo/other", since)
	if err != nil || len(noneFindings) != 0 || len(noneNotes) != 0 {
		t.Fatalf("expected 0 signals for unrelated repo, got findings=%d notes=%d err=%v", len(noneFindings), len(noneNotes), err)
	}
}
