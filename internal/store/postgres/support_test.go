package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/migrations"
)

func validFindingSupportFixture() *review.FindingSupport {
	return &review.FindingSupport{
		Provider:    "jev",
		Model:       "typesafe/jev-1.14",
		Status:      review.SupportStatusVerified,
		Assessment:  review.SupportAssessmentActionable,
		Confidence:  0.91,
		Probability: 0.91,
		Probabilities: map[string]float64{
			"actionable":            0.91,
			"likely_false_positive": 0.06,
			"needs_context":         0.03,
		},
		Advisory: true,
	}
}

func validSupportSummaryFixture() *review.SupportSummary {
	return &review.SupportSummary{
		Provider:                 "jev",
		Model:                    "typesafe/jev-1.14",
		Status:                   review.SupportSummaryCompleted,
		CheckedCount:             1,
		VerifiedCount:            1,
		ActionableCount:          1,
		LikelyFalsePositiveCount: 0,
		NeedsContextCount:        0,
		AbstainedCount:           0,
		SkippedCount:             0,
		UnavailableCount:         0,
		InputTokens:              412,
		OutputTokens:             18,
		TotalTokens:              430,
		UsageKnown:               true,
		CostUSD:                  0.00042,
		CostKnown:                true,
		AdvisoryOnly:             true,
	}
}

func TestMigration0030UpDownPreservesRowsAndColumns(t *testing.T) {
	dsn := createTestDatabase(t)
	db := openRawDB(t, dsn)
	// Apply 0001..0029 by raw SQL without the ledger, insert a pre-existing
	// run/finding, then let Migrate apply 0030.
	applyMigrationUps(t, db, 0, 29)
	if _, err := db.Exec(`INSERT INTO workspaces (id, name) VALUES ('w-pre', 'pre-support')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO installations (id, account_login, repository_selection, access_state) VALUES (1, 'octo', 'all', 'active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO repositories (id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state) VALUES ('r-pre', 'w-pre', 1, 'p-pre', 'octo', 'pre', 'octo/pre', 'all', 'active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO snapshots (id, repository_id, mode, base, head, patch_digest, complete) VALUES ('s-pre', 'r-pre', 'base', 'b', 'h', 'sha256:pre', true)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO runs (id, snapshot_id, policy_revision, state, verdict) VALUES ('run-pre', 's-pre', 'local-review-v1', 'completed', 'needs_attention')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO findings (id, run_id, severity, category, message, evidence) VALUES ('f-pre', 'run-pre', 'warning', 'security', 'pre support finding', '[{"path":"a.go","side":"new","startLine":1,"endLine":1}]'::jsonb)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	applied, err := Migrate(context.Background(), dsn)
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if len(applied) != 5 || applied[0] != "0030_finding_support.sql" || applied[1] != "0031_fix_pr_intents.sql" || applied[2] != "0032_agent_tokens.sql" || applied[3] != "0033_review_looks.sql" || applied[4] != "0034_snapshot_skipped_files.sql" {
		t.Fatalf("applied = %v, want [0030_finding_support.sql 0031_fix_pr_intents.sql 0032_agent_tokens.sql 0033_review_looks.sql 0034_snapshot_skipped_files.sql]", applied)
	}

	db = openRawDB(t, dsn)
	var exists bool
	if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='findings' AND column_name='support')`).Scan(&exists); err != nil || !exists {
		t.Fatalf("findings.support missing: %v exists=%t", err, exists)
	}
	if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='runs' AND column_name='support_summary')`).Scan(&exists); err != nil || !exists {
		t.Fatalf("runs.support_summary missing: %v exists=%t", err, exists)
	}
	// CHECK constraint rejects malformed support JSON shapes.
	if _, err := db.Exec(`UPDATE findings SET support='[]'::jsonb WHERE id='f-pre'`); err == nil {
		t.Fatal("findings.support array accepted by check constraint")
	}
	if _, err := db.Exec(`UPDATE runs SET support_summary='[]'::jsonb WHERE id='run-pre'`); err == nil {
		t.Fatal("runs.support_summary array accepted by check constraint")
	}
	// Down section drops both columns.
	raw, err := migrations.FS.ReadFile("0030_finding_support.sql")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	downIdx := strings.Index(text, "-- +goose Down")
	if downIdx < 0 {
		t.Fatal("migration 0030 missing Down section")
	}
	for _, stmt := range strings.Split(text[downIdx+len("-- +goose Down"):], ";") {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("down statement %q: %v", stmt, err)
		}
	}
	if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='findings' AND column_name='support')`).Scan(&exists); err != nil || exists {
		t.Fatalf("findings.support still present after down: %v exists=%t", err, exists)
	}
	if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='runs' AND column_name='support_summary')`).Scan(&exists); err != nil || exists {
		t.Fatalf("runs.support_summary still present after down: %v exists=%t", err, exists)
	}
	// Re-apply Up preserves the pre-existing rows with NULL support.
	stmts, err := migrations.UpStatements("0030_finding_support.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("up statement: %v", err)
		}
	}
	var name string
	if err := db.QueryRow(`SELECT name FROM workspaces WHERE id='w-pre'`).Scan(&name); err != nil || name != "pre-support" {
		t.Fatalf("pre-existing workspace = %q err=%v", name, err)
	}
	if err := db.QueryRow(`SELECT coalesce(support::text, '') FROM findings WHERE id='f-pre'`).Scan(&name); err != nil || name != "" {
		t.Fatalf("pre-existing finding support = %q err=%v", name, err)
	}
	_ = db.Close()
}

func TestSupportPersistenceRoundTrip(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	ws := &store.Workspace{Name: "support-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	inst := &store.Installation{ID: 424242, AccountLogin: "octo", AccountType: "Organization", RepositorySelection: "all", AccessState: store.InstallationActive}
	if err := s.UpsertInstallation(ctx, inst); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: inst.ID, ProviderRepository: "support-repo",
		Owner: "octo", Name: "support-app", FullName: "octo/support-app",
		RepositorySelection: "all", AccessState: store.RepositoryActive,
	}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	snap := &store.Snapshot{RepositoryID: repo.ID, PullRequestNumber: 9, Mode: "base", Base: "b", Head: "h", PatchDigest: "sha256:support", Patch: []byte("diff --git a/a.go b/a.go\n"), Complete: true}
	if err := s.CreateSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	// CreateRun persists the support summary when present.
	createdSummary := validSupportSummaryFixture()
	createdSummary.CostUSD = 0.5
	run := &store.Run{
		SnapshotID:     snap.ID,
		PolicyRevision: "local-review-v1",
		State:          review.StatePending,
		Verdict:        review.VerdictUnknown,
		Support:        createdSummary,
	}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	gotRun, err := s.GetRun(ctx, run.ID)
	if err != nil || gotRun.Support == nil || gotRun.Support.CostUSD != 0.5 || gotRun.Support.Status != review.SupportSummaryCompleted {
		t.Fatalf("CreateRun/GetRun support = %+v err=%v", gotRun, err)
	}
	runs, err := s.ListRunsBySnapshot(ctx, snap.ID)
	if err != nil || len(runs) != 1 || runs[0].Support == nil || runs[0].Support.Model != "typesafe/jev-1.14" {
		t.Fatalf("ListRunsBySnapshot support = %+v err=%v", runs, err)
	}

	// CompleteRun persists finding support atomically; GetFinding/ListFindings return it.
	finding := &store.Finding{
		RunID:    run.ID,
		Severity: review.SeverityWarning,
		Category: "correctness",
		Message:  "Synthetic support finding.",
		Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
		Support:  validFindingSupportFixture(),
	}
	if err := s.CompleteRun(ctx, run.ID, review.StateCompleted, review.VerdictNeedsAttention,
		review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, nil, nil, nil, nil, nil, []*store.Finding{finding}); err != nil {
		t.Fatalf("CompleteRun: %v", err)
	}
	findings, err := s.ListFindings(ctx, run.ID)
	if err != nil || len(findings) != 1 {
		t.Fatalf("ListFindings = %+v err=%v", findings, err)
	}
	stored := findings[0]
	if stored.Support == nil || stored.Support.Assessment != review.SupportAssessmentActionable ||
		stored.Support.Confidence != 0.91 || stored.Support.Probabilities["needs_context"] != 0.03 || !stored.Support.Advisory {
		t.Fatalf("stored finding support = %+v", stored.Support)
	}
	byID, err := s.GetFinding(ctx, stored.ID)
	if err != nil || byID.Support == nil || byID.Support.Assessment != review.SupportAssessmentActionable {
		t.Fatalf("GetFinding support = %+v err=%v", byID, err)
	}

	// UpdateRunSupport updates only the support summary, validates input, and clears on nil.
	updatedSummary := &review.SupportSummary{
		Provider:           "jev",
		Model:              "typesafe/jev-1.14",
		Status:             review.SupportSummaryPartial,
		CheckedCount:       2,
		VerifiedCount:      1,
		ActionableCount:    1,
		AbstainedCount:     1,
		UsageKnown:         false,
		UnknownUsageReason: "timeout",
		CostKnown:          false,
		UnknownCostReason:  "timeout",
		AdvisoryOnly:       true,
		Errors:             []string{"timeout"},
	}
	if err := s.UpdateRunSupport(ctx, run.ID, updatedSummary); err != nil {
		t.Fatalf("UpdateRunSupport: %v", err)
	}
	after, err := s.GetRun(ctx, run.ID)
	if err != nil || after.Support == nil || after.Support.Status != review.SupportSummaryPartial || len(after.Support.Errors) != 1 || after.Support.Errors[0] != "timeout" {
		t.Fatalf("after UpdateRunSupport = %+v err=%v", after, err)
	}
	if after.State != review.StateCompleted || after.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("UpdateRunSupport changed state/verdict: %s/%s", after.State, after.Verdict)
	}
	findingsAfter, _ := s.ListFindings(ctx, run.ID)
	if len(findingsAfter) != 1 || findingsAfter[0].Support == nil {
		t.Fatal("UpdateRunSupport changed findings")
	}
	if err := s.UpdateRunSupport(ctx, run.ID, &review.SupportSummary{Status: review.SupportSummaryCompleted, AdvisoryOnly: true}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("invalid summary err = %v, want ErrInvalidInput", err)
	}
	if err := s.UpdateRunSupport(ctx, "run_missing", updatedSummary); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing run err = %v, want ErrNotFound", err)
	}
	if err := s.UpdateRunSupport(ctx, run.ID, nil); err != nil {
		t.Fatalf("clear support: %v", err)
	}
	cleared, err := s.GetRun(ctx, run.ID)
	if err != nil || cleared.Support != nil {
		t.Fatalf("cleared support = %+v err=%v", cleared.Support, err)
	}
}
