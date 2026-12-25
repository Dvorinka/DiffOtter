package postgres

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestWorkspaceDigestRangeFilterCoverageAndEquality(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	t1 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)

	ws := &store.Workspace{Name: "digest-range-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	inst := &store.Installation{ID: 77123, AccountLogin: "octo", AccountType: "Organization", RepositorySelection: "all", AccessState: store.InstallationActive}
	if err := s.UpsertInstallation(ctx, inst); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: inst.ID, ProviderRepository: "digest-range-repo",
		Owner: "octo", Name: "digest-app", FullName: "octo/digest-app",
		RepositorySelection: "all", AccessState: store.RepositoryActive,
	}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	patch := []byte("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n package a\n+var x = 1\n")
	snap1 := &store.Snapshot{RepositoryID: repo.ID, PullRequestNumber: 1, Mode: "base", Base: "b1", Head: "h1", PatchDigest: "sha256:d1", Patch: patch, Complete: true}
	snap2 := &store.Snapshot{RepositoryID: repo.ID, PullRequestNumber: 2, Mode: "base", Base: "b2", Head: "h2", PatchDigest: "sha256:d2", Patch: patch, Complete: true}
	for _, snap := range []*store.Snapshot{snap1, snap2} {
		if err := s.CreateSnapshot(ctx, snap); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE snapshots SET created_at=$1 WHERE id=$2`, t1, snap1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE snapshots SET created_at=$1 WHERE id=$2`, t3, snap2.ID); err != nil {
		t.Fatal(err)
	}

	run1 := &store.Run{SnapshotID: snap1.ID, PolicyRevision: "built-in", State: review.StatePending, Verdict: review.VerdictUnknown}
	run2 := &store.Run{SnapshotID: snap2.ID, PolicyRevision: "built-in", State: review.StatePending, Verdict: review.VerdictUnknown}
	run3 := &store.Run{SnapshotID: snap2.ID, PolicyRevision: "built-in", State: review.StatePending, Verdict: review.VerdictUnknown}
	for _, run := range []*store.Run{run1, run2, run3} {
		if err := s.CreateRun(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	anchor := []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 2, EndLine: 2}}
	if err := s.CompleteRun(ctx, run1.ID, review.StateCompleted, review.VerdictClean,
		review.Coverage{FilesSeen: 4, FilesAnalyzed: 3, Skipped: []review.SkippedFile{{Path: "a.bin", Reason: "binary"}}}, nil, nil, nil, nil, nil, nil,
		[]*store.Finding{{Severity: review.SeverityWarning, Category: "security", Message: "accepted issue", Evidence: anchor, Disposition: store.DispositionAccepted}}); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteRun(ctx, run2.ID, review.StateCompleted, review.VerdictNeedsAttention,
		review.Coverage{FilesSeen: 2, FilesAnalyzed: 2}, nil, nil, nil, nil, nil, nil,
		[]*store.Finding{
			{Severity: review.SeverityWarning, Category: "correctness", Message: "open issue", Evidence: anchor},
			{Severity: review.SeverityInfo, Category: "style", Message: "suppressed issue", Evidence: anchor, Suppressed: true, SuppressionReason: "policy"},
		}); err != nil {
		t.Fatal(err)
	}
	for id, at := range map[store.ID]time.Time{run1.ID: t1, run2.ID: t3, run3.ID: t2} {
		if _, err := s.db.ExecContext(ctx, `UPDATE runs SET created_at=$1 WHERE id=$2`, at, id); err != nil {
			t.Fatal(err)
		}
	}

	rules := []*store.LearnedRule{
		{WorkspaceID: ws.ID, RepositoryID: repo.ID, Category: "security", Reason: "proposed rule", Status: store.LearnedRuleProposed, ProposedBy: "dev"},
		{WorkspaceID: ws.ID, RepositoryID: repo.ID, Category: "correctness", Reason: "approved rule", Status: store.LearnedRuleApproved, ProposedBy: "dev"},
		{WorkspaceID: ws.ID, RepositoryID: repo.ID, Category: "style", Reason: "revoked rule", Status: store.LearnedRuleRevoked, ProposedBy: "dev"},
	}
	for i, rule := range rules {
		created, err := s.CreateLearnedRule(ctx, rule)
		if err != nil {
			t.Fatal(err)
		}
		at := []time.Time{t1, t2, t3}[i]
		if _, err := s.db.ExecContext(ctx, `UPDATE learned_rules SET created_at=$1 WHERE id=$2`, at, created.ID); err != nil {
			t.Fatal(err)
		}
	}

	from, to := t2, t3
	got, err := s.GetWorkspaceDigestStats(ctx, ws.ID, store.DigestRange{From: &from, To: &to})
	if err != nil {
		t.Fatal(err)
	}
	expected := store.BuildWorkspaceDigestStats(store.DigestInput{
		TotalRepositories: 1,
		Snapshots:         []store.DigestSnapshotFact{{CreatedAt: t3}},
		Runs: []store.DigestRunFact{
			{CreatedAt: t2, Verdict: "unknown", State: "pending", Coverage: nil},
			{CreatedAt: t3, Verdict: "needs_attention", State: "completed", Coverage: &review.Coverage{FilesSeen: 2, FilesAnalyzed: 2}},
		},
		Findings: []store.DigestFindingFact{
			{RunCreatedAt: t3, Category: "correctness", Disposition: store.DispositionOpen},
			{RunCreatedAt: t3, Category: "style", Suppressed: true},
		},
		Rules: []store.DigestRuleFact{{CreatedAt: t2, Status: store.LearnedRuleApproved}},
	})
	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("range digest mismatch:\ngot      %+v\nwant     %+v", got, expected)
	}
	if got.TotalSnapshots != 1 || got.TotalRuns != 2 || got.TotalFindings != 1 || got.SuppressedFindings != 1 ||
		got.LearnedRulesApproved != 1 || got.LearnedRulesProposed != 0 ||
		got.Coverage.UnavailableRuns != 1 || got.Coverage.FilesSeen != 2 || len(got.Trends) != 2 ||
		got.Trends[0].Day != "2026-11-02" || got.Trends[1].Day != "2026-11-05" {
		t.Fatalf("unexpected range digest: %+v", got)
	}

	// Single-day inclusive boundary includes only t1 snapshot/run/rule.
	one := t1
	day1, err := s.GetWorkspaceDigestStats(ctx, ws.ID, store.DigestRange{From: &one, To: &one})
	if err != nil {
		t.Fatal(err)
	}
	if day1.TotalSnapshots != 1 || day1.TotalRuns != 1 || day1.TotalFindings != 1 || day1.AcceptedFindings != 1 ||
		day1.LearnedRulesProposed != 1 || day1.Coverage.SkippedFiles != 1 || len(day1.Trends) != 1 ||
		day1.Trends[0].Day != "2026-11-01" || day1.Trends[0].Accepted != 1 || day1.Trends[0].Clean != 1 {
		t.Fatalf("day1 digest = %+v", day1)
	}

	// Unfiltered all-history keeps all workspace records and ignores revoked rules.
	all, err := s.GetWorkspaceDigestStats(ctx, ws.ID, store.DigestRange{})
	if err != nil {
		t.Fatal(err)
	}
	if all.TotalSnapshots != 2 || all.TotalRuns != 3 || all.TotalFindings != 2 || all.SuppressedFindings != 1 ||
		all.OpenFindings != 1 || all.AcceptedFindings != 1 || all.LearnedRulesProposed != 1 || all.LearnedRulesApproved != 1 ||
		all.Coverage.FilesSeen != 6 || all.Coverage.FilesAnalyzed != 5 || all.Coverage.SkippedFiles != 1 ||
		all.Coverage.UnavailableRuns != 1 || len(all.Trends) != 3 {
		t.Fatalf("all digest = %+v", all)
	}

	// Empty future window returns zero counts and a non-nil empty trend slice.
	futureFrom := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	futureTo := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	empty, err := s.GetWorkspaceDigestStats(ctx, ws.ID, store.DigestRange{From: &futureFrom, To: &futureTo})
	if err != nil {
		t.Fatal(err)
	}
	if empty.TotalSnapshots != 0 || empty.TotalRuns != 0 || empty.TotalFindings != 0 || len(empty.Trends) != 0 || empty.Trends == nil || empty.TotalRepositories != 1 {
		t.Fatalf("empty digest = %+v", empty)
	}
}
