package postgres

import (
	"context"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestOverviewRulesRuntimeAndLifecycle(t *testing.T) {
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

	ws := &store.Workspace{Name: "ws-v3"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if err := s.UpsertInstallation(ctx, &store.Installation{
		ID: 700, AccountLogin: "acme", RepositorySelection: "selected", AccessState: store.InstallationActive,
	}); err != nil {
		t.Fatalf("UpsertInstallation: %v", err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: 700, ProviderRepository: "7001",
		Owner: "acme", Name: "api", FullName: "acme/api",
		RepositorySelection: "selected", AccessState: store.RepositoryActive,
	}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	// Create a second inactive repository to test disconnect notices + default filtering.
	repoOld := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: 700, ProviderRepository: "7002",
		Owner: "acme", Name: "old", FullName: "acme/old",
		RepositorySelection: "selected", AccessState: store.RepositoryInactive,
	}
	if err := s.CreateRepository(ctx, repoOld); err != nil {
		t.Fatalf("CreateRepository old: %v", err)
	}

	// Delivery meta excludes raw body bytes.
	if _, err := s.RecordDelivery(ctx, &store.Delivery{
		Event: "pull_request", DeliveryID: "dlv-secret-body", Body: []byte(`{"huge":"payload"}`),
	}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	meta, err := s.ListDeliveriesMeta(ctx, 10)
	if err != nil || len(meta) != 1 || len(meta[0].Body) != 0 {
		t.Fatalf("ListDeliveriesMeta = %+v, err=%v (body must stay empty)", meta, err)
	}

	// Stacked PR chain #10 -> #11 + finding fixed on push.
	s1 := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 10, PRTitle: "Base PR",
		BaseRef: "main", HeadRef: "feat/base", Mode: snapshot.ModeBase,
		Base: "1111111111111111111111111111111111111111", Head: "2222222222222222222222222222222222222222",
		PatchDigest: "sha256:s1", Patch: []byte("diff --git a/a.go b/a.go\n"), Complete: true,
	}
	if err := s.CreateSnapshot(ctx, s1); err != nil {
		t.Fatalf("CreateSnapshot s1: %v", err)
	}
	r1 := &store.Run{SnapshotID: s1.ID, PolicyRevision: "v1", State: review.StatePending, Verdict: review.VerdictUnknown}
	if err := s.CreateRun(ctx, r1); err != nil {
		t.Fatalf("CreateRun r1: %v", err)
	}
	fOld := &store.Finding{
		Severity: review.SeverityWarning, Category: "security", Message: "Missing timeout",
		Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
	}
	if err := s.CompleteRun(ctx, r1.ID, review.StateCompleted, review.VerdictNeedsAttention, review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, nil, nil, nil, nil, nil, []*store.Finding{fOld}); err != nil {
		t.Fatalf("CompleteRun r1: %v", err)
	}

	s2 := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 10, PRTitle: "Base PR",
		BaseRef: "main", HeadRef: "feat/base", Mode: snapshot.ModeBase,
		Base: "1111111111111111111111111111111111111111", Head: "3333333333333333333333333333333333333333",
		PatchDigest: "sha256:s2", Complete: true,
	}
	if err := s.CreateSnapshot(ctx, s2); err != nil {
		t.Fatalf("CreateSnapshot s2: %v", err)
	}
	fixed, cats, err := s.MarkFindingsFixedByFingerprint(ctx, repo.ID, 10, s2.ID, map[string]bool{})
	if err != nil || fixed != 1 || len(cats) != 1 || cats[0] != "security" {
		t.Fatalf("MarkFindingsFixedByFingerprint = (%d, %v, %v)", fixed, cats, err)
	}

	sStack := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 11, PRTitle: "Child PR",
		BaseRef: "feat/base", HeadRef: "feat/child", Mode: snapshot.ModeBase,
		Base: "3333333333333333333333333333333333333333", Head: "4444444444444444444444444444444444444444",
		PatchDigest: "sha256:s3", Complete: true,
	}
	if err := s.CreateSnapshot(ctx, sStack); err != nil {
		t.Fatalf("CreateSnapshot sStack: %v", err)
	}

	// Custom rule + noisy rule pause suggestion.
	if err := s.SaveCustomRule(ctx, &store.CustomRule{
		WorkspaceID: string(ws.ID), Title: "No sleeps in tests", Category: "testing",
		Severity: "warning", Instruction: "Use channels instead of sleep.", Enabled: true,
	}); err != nil {
		t.Fatalf("SaveCustomRule: %v", err)
	}
	if err := s.RecordRuleOutcome(ctx, string(ws.ID), "noisy.rule", 30, 1, 10, 19); err != nil {
		t.Fatalf("RecordRuleOutcome: %v", err)
	}
	stats, err := s.ListRuleStats(ctx, string(ws.ID))
	if err != nil || len(stats) != 1 || !stats[0].SuggestedPause {
		t.Fatalf("ListRuleStats = %+v, err=%v", stats, err)
	}

	// Runtime settings CRUD.
	if err := s.UpsertRuntimeSetting(ctx, &store.RuntimeSetting{Key: "logProbes", Value: "true"}); err != nil {
		t.Fatalf("UpsertRuntimeSetting: %v", err)
	}
	rs, err := s.ListRuntimeSettings(ctx)
	if err != nil || len(rs) != 1 || rs[0].Value != "true" {
		t.Fatalf("ListRuntimeSettings = %+v, err=%v", rs, err)
	}
	if err := s.DeleteRuntimeSetting(ctx, "logProbes"); err != nil {
		t.Fatalf("DeleteRuntimeSetting: %v", err)
	}

	// Overview hides inactive repo from lanes, reports it in DisconnectedRepos,
	// detects stack PR #10 -> #11, and dismisses the disconnect notice cleanly.
	ov, err := s.GetOverview(ctx, string(ws.ID), "", false)
	if err != nil {
		t.Fatalf("GetOverview: %v", err)
	}
	if len(ov.Lanes) != 1 || ov.Lanes[0].FullName != "acme/api" {
		t.Fatalf("unexpected lanes: %+v", ov.Lanes)
	}
	if len(ov.DisconnectedRepos) != 1 || ov.DisconnectedRepos[0].FullName != "acme/old" {
		t.Fatalf("unexpected disconnected repos: %+v", ov.DisconnectedRepos)
	}
	if ov.NoisyRuleAlerts != 1 {
		t.Fatalf("NoisyRuleAlerts = %d, want 1", ov.NoisyRuleAlerts)
	}
	stacked := 0
	for _, pr := range ov.PRs {
		if pr.Stack != nil && pr.Stack.Total == 2 {
			stacked++
		}
	}
	if stacked != 2 {
		t.Fatalf("expected 2 stacked PRs, got %d (%+v)", stacked, ov.PRs)
	}
	if err := s.DismissRepositoryNotice(ctx, repoOld.ID); err != nil {
		t.Fatalf("DismissRepositoryNotice: %v", err)
	}
	ov2, err := s.GetOverview(ctx, string(ws.ID), "", false)
	if err != nil || len(ov2.DisconnectedRepos) != 0 {
		t.Fatalf("expected dismissed disconnect notice, got %+v err=%v", ov2.DisconnectedRepos, err)
	}
}
