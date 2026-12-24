package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const cliSarifFixture = `{
  "version": "2.1.0",
  "runs": [{
    "tool": {"driver": {"name": "gosec", "rules": [{"id": "G101", "defaultConfiguration": {"level": "error"}}]}},
    "results": [
      {"ruleId": "G101", "message": {"text": "hardcoded credential"}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "a.go"}, "region": {"startLine": 2, "endLine": 2}}}]},
      {"ruleId": "G101", "message": {"text": "outside diff"}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "z.go"}, "region": {"startLine": 1, "endLine": 1}}}]}
    ]
  }]
}`

func TestReviewSARIFInFlag(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.go", "package a\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.go", "package a\nconst token = \"xyz\"\n")
	sarifPath := filepath.Join(repo, "external.sarif")
	if err := os.WriteFile(sarifPath, []byte(cliSarifFixture), 0o644); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := runCLI(t, repo, "review", "--format", "json", "--sarif-in", sarifPath)
	if code != 0 || errOut != "" {
		t.Fatalf("review --sarif-in: code=%d stderr=%q", code, errOut)
	}
	result := decodeReview(t, out)
	if len(result.Findings) != 1 || result.Findings[0].Category != "sarif:gosec:G101" || result.Findings[0].Severity != review.SeverityError {
		t.Fatalf("findings = %+v", result.Findings)
	}
	if len(result.Unanchored) != 1 || result.Unanchored[0].Reason != "path_not_in_diff" {
		t.Fatalf("unanchored = %+v", result.Unanchored)
	}

	// Without the opt-in flag, no external result appears.
	code, out, errOut = runCLI(t, repo, "review", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("review baseline: code=%d stderr=%q", code, errOut)
	}
	base := decodeReview(t, out)
	for _, f := range base.Findings {
		if strings.HasPrefix(f.Category, "sarif:") {
			t.Fatalf("SARIF findings appeared without opt-in: %+v", f)
		}
	}
	if len(base.Unanchored) != 0 {
		t.Fatalf("unanchored appeared without opt-in: %+v", base.Unanchored)
	}

	badPath := filepath.Join(repo, "bad.sarif")
	if err := os.WriteFile(badPath, []byte(`{"version":"1.0","runs":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runCLI(t, repo, "review", "--format", "json", "--sarif-in", badPath); code != 2 {
		t.Fatalf("invalid sarif exit = %d, want 2", code)
	}
	if code, _, _ := runCLI(t, repo, "review", "--sarif-in", filepath.Join(repo, "missing.sarif")); code != 2 {
		t.Fatalf("missing sarif exit = %d, want 2", code)
	}
	if code, _, _ := runCLI(t, repo, "review", "--sarif-in", "", "--format", "json"); code != 2 {
		t.Fatalf("empty --sarif-in exit = %d, want 2", code)
	}
	if code, _, _ := runCLI(t, repo, "review", "--pr", "o/r#1", "--sarif-in", sarifPath); code != 2 {
		t.Fatalf("--pr with --sarif-in exit = %d, want 2", code)
	}
}

func TestWorkerSARIFInValidation(t *testing.T) {
	var stderr strings.Builder
	if cfg, code := parseWorkerConfig([]string{"--store", t.TempDir(), "--sarif-in", "x.sarif"}, &stderr); cfg != nil || code != 2 {
		t.Fatalf("store + sarif-in = %v/%d stderr=%q", cfg, code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "--sarif-in requires --dsn") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	stderr.Reset()
	if cfg, code := parseWorkerConfig([]string{"--dsn", "postgres://x", "--sarif-in", " "}, &stderr); cfg != nil || code != 2 {
		t.Fatalf("empty sarif-in = %v/%d", cfg, code)
	}
	stderr.Reset()
	cfg, code := parseWorkerConfig([]string{"--dsn", "postgres://x", "--sarif-in", "a.sarif"}, &stderr)
	if cfg == nil || code != 0 || cfg.SARIFPath != "a.sarif" {
		t.Fatalf("valid sarif-in = %+v/%d stderr=%q", cfg, code, stderr.String())
	}
}

func TestWorkerStoresSARIFUnanchoredAndFindings(t *testing.T) {
	pgStore, _ := openTestPostgres(t)
	ctx := context.Background()
	ws := &store.Workspace{Name: fmt.Sprintf("sarif-ws-%d", time.Now().UnixNano())}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	inst := &store.Installation{
		ID: 910000000 + time.Now().UnixNano()%1000000, AccountLogin: "octo", AccountType: "Organization",
		RepositorySelection: "selected", AccessState: store.InstallationActive,
		Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read"},
	}
	if err := pgStore.UpsertInstallation(ctx, inst); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: inst.ID,
		ProviderRepository: store.ID(fmt.Sprintf("%d", 920000000+time.Now().UnixNano()%1000000)),
		Owner:              "octo", Name: "example", FullName: "octo/example",
		RepositorySelection: "selected", AccessState: store.RepositoryActive,
	}
	if err := pgStore.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	patchBytes := []byte("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n package a\n+const token = \"xyz\"\n")
	snap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 9, Mode: "base",
		Base: "1111111111111111111111111111111111111111", Head: "2222222222222222222222222222222222222222",
		PatchDigest: "sha256:sariftest", Patch: patchBytes, Complete: true,
	}
	if err := pgStore.CreateSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	run := &store.Run{
		SnapshotID: snap.ID, PolicyRevision: "built-in", PolicySource: "built-in",
		State: review.StatePending, Verdict: review.VerdictUnknown,
	}
	if err := pgStore.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	worker := &postgresWorker{store: pgStore, sarifInput: []byte(cliSarifFixture)}
	if _, completed, err := worker.executePendingRun(ctx, repo, inst, snap, run); err != nil || !completed {
		t.Fatalf("executePendingRun completed=%v err=%v", completed, err)
	}
	stored, err := pgStore.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Unanchored) != 1 || stored.Unanchored[0].Reason != "path_not_in_diff" {
		t.Fatalf("stored unanchored = %+v", stored.Unanchored)
	}
	findings, err := pgStore.ListFindings(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].Category != "sarif:gosec:G101" {
		t.Fatalf("stored findings = %+v", findings)
	}
}
