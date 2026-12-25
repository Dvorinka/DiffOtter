package postgres

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestSecurityPostureRangeFilterEqualityAndRepositoryScope(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	t1 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)

	ws := &store.Workspace{Name: "posture-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	inst := &store.Installation{ID: 88123, AccountLogin: "octo", AccountType: "Organization", RepositorySelection: "all", AccessState: store.InstallationActive}
	if err := s.UpsertInstallation(ctx, inst); err != nil {
		t.Fatal(err)
	}

	// Two repositories in the same workspace.
	repoA := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: inst.ID, ProviderRepository: "posture-repo-a",
		Owner: "octo", Name: "app-a", FullName: "octo/app-a",
		RepositorySelection: "all", AccessState: store.RepositoryActive,
	}
	repoB := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: inst.ID, ProviderRepository: "posture-repo-b",
		Owner: "octo", Name: "app-b", FullName: "octo/app-b",
		RepositorySelection: "all", AccessState: store.RepositoryActive,
	}
	for _, repo := range []*store.Repository{repoA, repoB} {
		if err := s.CreateRepository(ctx, repo); err != nil {
			t.Fatal(err)
		}
	}

	patch := []byte("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n package a\n+var x = 1\n")

	// RepoA: one snapshot with a completed run (scanned), one snapshot with no runs (unscanned).
	snapA1 := &store.Snapshot{RepositoryID: repoA.ID, PullRequestNumber: 1, Mode: "base", Base: "b1", Head: "h1", PatchDigest: "sha256:da1", Patch: patch, Complete: true}
	snapA2 := &store.Snapshot{RepositoryID: repoA.ID, PullRequestNumber: 2, Mode: "base", Base: "b2", Head: "h2", PatchDigest: "sha256:da2", Patch: patch, Complete: true}
	// RepoB: one snapshot with an incomplete run.
	snapB1 := &store.Snapshot{RepositoryID: repoB.ID, PullRequestNumber: 1, Mode: "base", Base: "b3", Head: "h3", PatchDigest: "sha256:db1", Patch: patch, Complete: false}
	for _, snap := range []*store.Snapshot{snapA1, snapA2, snapB1} {
		if err := s.CreateSnapshot(ctx, snap); err != nil {
			t.Fatal(err)
		}
	}
	for id, at := range map[store.ID]time.Time{snapA1.ID: t1, snapA2.ID: t2, snapB1.ID: t3} {
		if _, err := s.db.ExecContext(ctx, `UPDATE snapshots SET created_at=$1 WHERE id=$2`, at, id); err != nil {
			t.Fatal(err)
		}
	}

	// Runs: repoA snap1 completed at t1, repoB snap1 incomplete at t3.
	runA1 := &store.Run{SnapshotID: snapA1.ID, PolicyRevision: "built-in", State: review.StatePending, Verdict: review.VerdictUnknown}
	runB1 := &store.Run{SnapshotID: snapB1.ID, PolicyRevision: "built-in", State: review.StatePending, Verdict: review.VerdictUnknown}
	for _, run := range []*store.Run{runA1, runB1} {
		if err := s.CreateRun(ctx, run); err != nil {
			t.Fatal(err)
		}
	}

	anchor := []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 2, EndLine: 2}}
	anchorMod := []review.Evidence{{Path: "go.mod", Side: review.SideNew, StartLine: 1, EndLine: 1}}

	// RepoA run: completed, needs_attention, with coverage and findings including SARIF + dependency.
	if err := s.CompleteRun(ctx, runA1.ID, review.StateCompleted, review.VerdictNeedsAttention,
		review.Coverage{FilesSeen: 5, FilesAnalyzed: 4, Skipped: []review.SkippedFile{{Path: "a.bin", Reason: "binary"}}},
		nil,
		[]review.UnanchoredFinding{{Category: "sarif:trivy:CVE-9", Tool: "trivy", Severity: review.SeverityError, Message: "unanchored", Reason: "path_not_in_diff"}},
		nil, nil, nil, nil,
		[]*store.Finding{
			{Severity: review.SeverityError, Category: "sarif:trivy:CVE-2026-0001", Message: "dep issue", Evidence: anchorMod, Disposition: store.DispositionOpen},
			{Severity: review.SeverityWarning, Category: "security", Message: "open issue", Evidence: anchor, Disposition: store.DispositionOpen},
			{Severity: review.SeverityInfo, Category: "style", Message: "suppressed issue", Evidence: anchor, Suppressed: true, SuppressionReason: "policy", Disposition: store.DispositionOpen},
			{Severity: review.SeverityWarning, Category: "correctness", Message: "dismissed issue", Evidence: anchor, Disposition: store.DispositionDismissed},
		}); err != nil {
		t.Fatal(err)
	}

	// RepoB run: incomplete, no coverage.
	if err := s.CompleteRun(ctx, runB1.ID, review.StateIncomplete, review.VerdictUnknown,
		review.Coverage{}, []string{"patch too large"}, nil, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}

	for id, at := range map[store.ID]time.Time{runA1.ID: t1, runB1.ID: t3} {
		if _, err := s.db.ExecContext(ctx, `UPDATE runs SET created_at=$1 WHERE id=$2`, at, id); err != nil {
			t.Fatal(err)
		}
	}
	// Set finding created_at for aging tests.
	if _, err := s.db.ExecContext(ctx, `UPDATE findings SET created_at=$1 WHERE category=$2`, t1, "sarif:trivy:CVE-2026-0001"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE findings SET created_at=$1 WHERE category=$2`, t2, "security"); err != nil {
		t.Fatal(err)
	}

	// --- Workspace-wide, unfiltered ---
	all, err := s.GetSecurityPosture(ctx, ws.ID, "", store.DigestRange{})
	if err != nil {
		t.Fatal(err)
	}
	if all.TotalRepositories != 2 {
		t.Fatalf("TotalRepositories = %d, want 2", all.TotalRepositories)
	}
	if all.SnapshotsTotal != 3 || all.SnapshotsScanned != 1 || all.SnapshotsUnscanned != 2 {
		t.Fatalf("snapshots = total:%d scanned:%d unscanned:%d, want 3/1/2",
			all.SnapshotsTotal, all.SnapshotsScanned, all.SnapshotsUnscanned)
	}
	if all.RunsTotal != 2 || all.RunsCompleted != 1 || all.RunsIncomplete != 1 {
		t.Fatalf("runs = total:%d completed:%d incomplete:%d, want 2/1/1",
			all.RunsTotal, all.RunsCompleted, all.RunsIncomplete)
	}
	// Active findings: error (sarif:trivy, open) + warning (security, open) = 2 active
	// Suppressed: 1, Dismissed: 1 (not active)
	if all.SeverityError != 1 || all.SeverityWarning != 1 || all.SeverityInfo != 0 {
		t.Fatalf("severity = %d/%d/%d, want 1/1/0", all.SeverityError, all.SeverityWarning, all.SeverityInfo)
	}
	if all.SuppressedFindings != 1 || all.DismissedFindings != 1 || all.OpenFindings != 2 {
		t.Fatalf("dispositions = suppressed:%d dismissed:%d open:%d, want 1/1/2",
			all.SuppressedFindings, all.DismissedFindings, all.OpenFindings)
	}
	if all.UnanchoredResults != 1 {
		t.Fatalf("unanchoredResults = %d, want 1", all.UnanchoredResults)
	}
	if all.CoverageState != store.PostureCoveragePartial {
		t.Fatalf("coverageState = %q, want %q", all.CoverageState, store.PostureCoveragePartial)
	}
	// SARIF + dependency inputs
	if all.SarifInputs != 1 || all.DependencyInputs != 1 {
		t.Fatalf("inputs = sarif:%d dependency:%d, want 1/1", all.SarifInputs, all.DependencyInputs)
	}
	if all.SbomStatus != store.PostureSbomAvailable {
		t.Fatalf("sbomStatus = %q, want %q", all.SbomStatus, store.PostureSbomAvailable)
	}

	// --- Repository filter: repoA only ---
	repoAOnly, err := s.GetSecurityPosture(ctx, ws.ID, repoA.ID, store.DigestRange{})
	if err != nil {
		t.Fatal(err)
	}
	if repoAOnly.TotalRepositories != 1 || repoAOnly.SnapshotsTotal != 2 || repoAOnly.RunsTotal != 1 {
		t.Fatalf("repoA: repos=%d snaps=%d runs=%d, want 1/2/1",
			repoAOnly.TotalRepositories, repoAOnly.SnapshotsTotal, repoAOnly.RunsTotal)
	}
	if repoAOnly.SnapshotsScanned != 1 || repoAOnly.SnapshotsUnscanned != 1 {
		t.Fatalf("repoA snapshots: scanned=%d unscanned=%d, want 1/1",
			repoAOnly.SnapshotsScanned, repoAOnly.SnapshotsUnscanned)
	}

	// --- Repository filter: repoB only ---
	repoBOnly, err := s.GetSecurityPosture(ctx, ws.ID, repoB.ID, store.DigestRange{})
	if err != nil {
		t.Fatal(err)
	}
	if repoBOnly.TotalRepositories != 1 || repoBOnly.SnapshotsTotal != 1 || repoBOnly.RunsTotal != 1 {
		t.Fatalf("repoB: repos=%d snaps=%d runs=%d, want 1/1/1",
			repoBOnly.TotalRepositories, repoBOnly.SnapshotsTotal, repoBOnly.RunsTotal)
	}
	if repoBOnly.RunsIncomplete != 1 || repoBOnly.RunsCompleted != 0 {
		t.Fatalf("repoB runs: incomplete=%d completed=%d, want 1/0",
			repoBOnly.RunsIncomplete, repoBOnly.RunsCompleted)
	}
	if repoBOnly.SnapshotsScanned != 0 || repoBOnly.SnapshotsUnscanned != 1 {
		t.Fatalf("repoB snapshots: scanned=%d unscanned=%d, want 0/1",
			repoBOnly.SnapshotsScanned, repoBOnly.SnapshotsUnscanned)
	}
	// RepoB has no dependency findings -> not_configured
	if repoBOnly.SbomStatus != store.PostureSbomNotConfigured {
		t.Fatalf("repoB sbomStatus = %q, want %q", repoBOnly.SbomStatus, store.PostureSbomNotConfigured)
	}

	// --- Range filter: only t1 (repoA run) ---
	from, to := t1, t1
	ranged, err := s.GetSecurityPosture(ctx, ws.ID, "", store.DigestRange{From: &from, To: &to})
	if err != nil {
		t.Fatal(err)
	}
	if ranged.SnapshotsTotal != 1 || ranged.RunsTotal != 1 {
		t.Fatalf("ranged: snaps=%d runs=%d, want 1/1", ranged.SnapshotsTotal, ranged.RunsTotal)
	}
	// Aging reference should be the explicit `to` (t1)
	if ranged.AgingReference != t1.Format(time.RFC3339) {
		t.Fatalf("agingReference = %q, want %q", ranged.AgingReference, t1.Format(time.RFC3339))
	}

	// --- Empty future range ---
	futureFrom := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	futureTo := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	empty, err := s.GetSecurityPosture(ctx, ws.ID, "", store.DigestRange{From: &futureFrom, To: &futureTo})
	if err != nil {
		t.Fatal(err)
	}
	if !empty.IsEmpty || empty.RunsTotal != 0 || empty.SnapshotsTotal != 0 {
		t.Fatalf("empty: isEmpty=%t runs=%d snaps=%d, want true/0/0",
			empty.IsEmpty, empty.RunsTotal, empty.SnapshotsTotal)
	}
	if empty.CoverageState != store.PostureCoverageNone {
		t.Fatalf("empty coverageState = %q, want %q", empty.CoverageState, store.PostureCoverageNone)
	}
	if empty.SbomStatus != store.PostureSbomUnavailable {
		t.Fatalf("empty sbomStatus = %q, want %q", empty.SbomStatus, store.PostureSbomUnavailable)
	}

	// --- Equality: Postgres result matches pure builder over same facts ---
	// Build the expected result from the same facts the Postgres query should read.
	expectedAll := store.BuildSecurityPosture(store.SecurityPostureInput{
		TotalRepositories: 2,
		Snapshots: []store.PostureSnapshotFact{
			{ID: snapA1.ID, CreatedAt: t1, Complete: true},
			{ID: snapA2.ID, CreatedAt: t2, Complete: true},
			{ID: snapB1.ID, CreatedAt: t3, Complete: false},
		},
		Runs: []store.PostureRunFact{
			{SnapshotID: snapA1.ID, CreatedAt: t1, State: "completed", Verdict: "needs_attention",
				Coverage:   &review.Coverage{FilesSeen: 5, FilesAnalyzed: 4, Skipped: []review.SkippedFile{{Path: "a.bin", Reason: "binary"}}},
				Unanchored: []review.UnanchoredFinding{{Category: "sarif:trivy:CVE-9", Tool: "trivy", Severity: review.SeverityError, Message: "unanchored", Reason: "path_not_in_diff"}}},
			{SnapshotID: snapB1.ID, CreatedAt: t3, State: "incomplete", Verdict: "unknown", Coverage: &review.Coverage{}},
		},
		Findings: []store.PostureFindingFact{
			{RunCreatedAt: t1, CreatedAt: t1, Severity: "error", Category: "sarif:trivy:CVE-2026-0001", Disposition: store.DispositionOpen, Path: "go.mod"},
			{RunCreatedAt: t1, CreatedAt: t2, Severity: "warning", Category: "security", Disposition: store.DispositionOpen, Path: "a.go"},
			{RunCreatedAt: t1, CreatedAt: t1, Severity: "info", Category: "style", Suppressed: true, Disposition: store.DispositionOpen, Path: "a.go"},
			{RunCreatedAt: t1, CreatedAt: t1, Severity: "warning", Category: "correctness", Disposition: store.DispositionDismissed, Path: "a.go"},
		},
	})

	// Compare key fields (not reflect.DeepEqual since aging reference may differ
	// due to finding created_at updates).
	if all.SeverityError != expectedAll.SeverityError ||
		all.SeverityWarning != expectedAll.SeverityWarning ||
		all.SuppressedFindings != expectedAll.SuppressedFindings ||
		all.OpenFindings != expectedAll.OpenFindings ||
		all.DismissedFindings != expectedAll.DismissedFindings ||
		all.RunsTotal != expectedAll.RunsTotal ||
		all.RunsCompleted != expectedAll.RunsCompleted ||
		all.RunsIncomplete != expectedAll.RunsIncomplete ||
		all.SnapshotsTotal != expectedAll.SnapshotsTotal ||
		all.SnapshotsScanned != expectedAll.SnapshotsScanned ||
		all.SnapshotsUnscanned != expectedAll.SnapshotsUnscanned ||
		all.UnanchoredResults != expectedAll.UnanchoredResults ||
		all.SarifInputs != expectedAll.SarifInputs ||
		all.DependencyInputs != expectedAll.DependencyInputs ||
		all.CoverageState != expectedAll.CoverageState ||
		all.SbomStatus != expectedAll.SbomStatus {
		t.Fatalf("Postgres/pure builder mismatch:\ngot      %+v\nexpected %+v", all, expectedAll)
	}

	// TopRules should match between Postgres and pure builder.
	if !reflect.DeepEqual(all.TopRules, expectedAll.TopRules) {
		t.Fatalf("TopRules mismatch:\ngot      %+v\nexpected %+v", all.TopRules, expectedAll.TopRules)
	}
	if !reflect.DeepEqual(all.TopFiles, expectedAll.TopFiles) {
		t.Fatalf("TopFiles mismatch:\ngot      %+v\nexpected %+v", all.TopFiles, expectedAll.TopFiles)
	}
}
