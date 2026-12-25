package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// TestChecksRerunAndIgnoreEndToEnd runs the checks subcommands against a
// fresh migrated Postgres database: rerun recomputes and persists the
// deterministic merge risk and configured checks, and ignore records a
// durable operator ignore that keeps the check status. DSN-gated like the
// other Postgres CLI tests.
func TestChecksRerunAndIgnoreEndToEnd(t *testing.T) {
	pgStore, dsn := openTestPostgres(t)
	ctx := context.Background()
	now := time.Now().UTC()

	ws := &store.Workspace{Name: "ws_checks"}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: 4242, ProviderRepository: "p_checks",
		Owner: "acme", Name: "api", FullName: "acme/api",
		RepositorySelection: "selected", AccessState: store.RepositoryActive, CreatedAt: now,
	}
	if err := pgStore.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	patch := []byte("diff --git a/auth/login.go b/auth/login.go\nnew file mode 100644\n--- /dev/null\n+++ b/auth/login.go\n@@ -0,0 +1,3 @@\n+package auth\n+\n+func Login() {}\n")
	snap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 11,
		PRTitle: "add login", PRBody: "## Summary\nadds login\n",
		Mode: snapshot.ModeBase, Base: strings.Repeat("1", 40), Head: strings.Repeat("2", 40),
		PatchDigest: "sha256:checks", Patch: patch, Complete: true, CreatedAt: now,
	}
	if err := pgStore.CreateSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	run := &store.Run{
		SnapshotID: snap.ID, PolicyRevision: "local-review-v1",
		State: review.StatePending, Verdict: review.VerdictUnknown, CreatedAt: now,
	}
	if err := pgStore.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := pgStore.CompleteRun(ctx, run.ID, review.StateCompleted, review.VerdictClean,
		review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, nil, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}

	// Rerun without a policy: merge risk recomputed and persisted, no checks.
	var stdout, stderr bytes.Buffer
	code := Run([]string{"checks", "rerun", "--run", string(run.ID), "--dsn", dsn, "--format", "json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("rerun exit = %d, stderr = %s", code, stderr.String())
	}
	var out checksCLIOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("rerun stdout not JSON: %v\n%s", err, stdout.String())
	}
	if out.MergeRisk == nil {
		t.Fatal("rerun JSON missing mergeRisk")
	}
	// The patch touches a sensitive auth path with no tests: at least Low.
	if out.MergeRisk.Level < 2 {
		t.Fatalf("merge risk level = %d, want >= 2", out.MergeRisk.Level)
	}
	if len(out.PreMergeChecks) != 0 {
		t.Fatalf("no-policy rerun checks = %+v, want none", out.PreMergeChecks)
	}
	stored, err := pgStore.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.MergeRisk == nil || stored.MergeRisk.Level != out.MergeRisk.Level {
		t.Fatalf("persisted merge risk = %+v", stored.MergeRisk)
	}

	// Rerun with a policy file configuring a tests_updated check.
	policyPath := t.TempDir() + "/policy.json"
	policyJSON := `{"schemaVersion":1,"preMergeChecks":{"checks":[{"id":"tests","kind":"tests_updated","mode":"error"}]}}`
	if err := os.WriteFile(policyPath, []byte(policyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"checks", "rerun", "--run", string(run.ID), "--policy", policyPath, "--dsn", dsn, "--format", "json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("policy rerun exit = %d, stderr = %s", code, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("policy rerun stdout not JSON: %v", err)
	}
	if len(out.PreMergeChecks) != 1 || out.PreMergeChecks[0].ID != "tests" {
		t.Fatalf("policy rerun checks = %+v", out.PreMergeChecks)
	}
	// Code changed with no test files: error status.
	if out.PreMergeChecks[0].Status != review.PreMergeCheckStatusError {
		t.Fatalf("tests check status = %q, want error (%s)", out.PreMergeChecks[0].Status, out.PreMergeChecks[0].Detail)
	}

	// Ignore records a durable operator ignore; the status stays error.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"checks", "ignore", "--run", string(run.ID), "--check", "tests", "--reason", "accepted for this PR", "--dsn", dsn, "--format", "json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("ignore exit = %d, stderr = %s", code, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("ignore stdout not JSON: %v", err)
	}
	if len(out.PreMergeChecks) != 1 || out.PreMergeChecks[0].Ignored == nil {
		t.Fatalf("ignore output checks = %+v", out.PreMergeChecks)
	}
	if out.PreMergeChecks[0].Status != review.PreMergeCheckStatusError {
		t.Fatalf("ignored status = %q, must stay error", out.PreMergeChecks[0].Status)
	}
	if out.PreMergeChecks[0].Ignored.Actor != "operator" {
		t.Fatalf("ignored actor = %q, want operator", out.PreMergeChecks[0].Ignored.Actor)
	}
	ignores, err := pgStore.ListPreMergeCheckIgnores(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ignores) != 1 || ignores[0].Reason != "accepted for this PR" || ignores[0].Actor != "operator" {
		t.Fatalf("stored ignores = %+v", ignores)
	}

	// Unknown check refuses with exit 1.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"checks", "ignore", "--run", string(run.ID), "--check", "nope", "--reason", "r", "--dsn", dsn}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "not found") {
		t.Fatalf("unknown check exit = %d, stderr = %s", code, stderr.String())
	}
}
