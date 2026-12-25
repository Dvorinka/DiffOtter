package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const prereviewTestPatch = `diff --git a/auth/login.go b/auth/login.go
new file mode 100644
--- /dev/null
+++ b/auth/login.go
@@ -0,0 +1,3 @@
+package auth
+
+func Login() {}
`

// seedPreReviewRun builds a MemStore with one workspace, repository,
// complete snapshot and completed run carrying stored merge risk and
// pre-merge check results.
func seedPreReviewRun(t *testing.T) *MemStore {
	t.Helper()
	ms := NewMemStore()
	ctx := context.Background()
	now := time.Now().UTC()
	ms.workspaces["ws1"] = &store.Workspace{ID: "ws1", Name: "shadow", CreatedAt: now}
	ms.repositories["repo1"] = &store.Repository{
		ID: "repo1", WorkspaceID: "ws1", InstallationID: 1, ProviderRepository: "p1",
		Owner: "acme", Name: "api", FullName: "acme/api",
		RepositorySelection: "selected", AccessState: store.RepositoryActive, CreatedAt: now,
	}
	ms.snapshots["snap1"] = &store.Snapshot{
		ID: "snap1", RepositoryID: "repo1", PullRequestNumber: 42,
		PRTitle: "feat: add login", PRBody: "## Summary\nadds login\n",
		Mode: snapshot.ModeBase, Base: strings.Repeat("1", 40), Head: strings.Repeat("2", 40),
		PatchDigest: "sha256:test", Patch: []byte(prereviewTestPatch), Complete: true, CreatedAt: now,
	}
	run := &store.Run{
		ID: "run1", SnapshotID: "snap1", PolicyRevision: "local-review-v1",
		State: review.StatePending, Verdict: review.VerdictUnknown, CreatedAt: now,
	}
	if err := ms.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	checks := []review.PreMergeCheckResult{
		{ID: "tests", Title: "Tests updated", Kind: "tests_updated", Mode: "error", Status: "error", Detail: "1 code file(s) changed with no test file updates"},
	}
	risk := &review.MergeRisk{Level: 3, LevelName: "Moderate", Score: 5, Reasons: []string{"code changed without tests"}}
	if err := ms.CompleteRun(ctx, "run1", review.StateCompleted, review.VerdictClean,
		review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, nil, nil, risk, checks, nil, nil); err != nil {
		t.Fatal(err)
	}
	return ms
}

func newPreReviewServer(t *testing.T, ms *MemStore) *httptest.Server {
	t.Helper()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: false, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func TestGetRunExposesMergeRiskAndChecks(t *testing.T) {
	ts := newPreReviewServer(t, seedPreReviewRun(t))
	resp, body := get(t, ts.URL+"/v1/runs/run1", nil)
	requireStatus(t, resp, 200)
	var run Run
	if err := json.Unmarshal(body, &run); err != nil {
		t.Fatalf("unmarshal run: %v", err)
	}
	if run.MergeRisk == nil || run.MergeRisk.Level != 3 || run.MergeRisk.LevelName != "Moderate" {
		t.Fatalf("mergeRisk = %+v", run.MergeRisk)
	}
	if len(run.PreMergeChecks) != 1 || run.PreMergeChecks[0].ID != "tests" || run.PreMergeChecks[0].Status != "error" {
		t.Fatalf("preMergeChecks = %+v", run.PreMergeChecks)
	}
}

func TestSnapshotSummaryExposesStoredMergeRisk(t *testing.T) {
	ts := newPreReviewServer(t, seedPreReviewRun(t))
	resp, body := get(t, ts.URL+"/v1/snapshots/snap1/summary", nil)
	requireStatus(t, resp, 200)
	var summary SnapshotSummaryResponse
	if err := json.Unmarshal(body, &summary); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if summary.MergeRisk == nil || summary.MergeRisk.Level != 3 {
		t.Fatalf("summary mergeRisk = %+v, want the stored rating", summary.MergeRisk)
	}
	if len(summary.PreMergeChecks) != 1 {
		t.Fatalf("summary preMergeChecks = %+v", summary.PreMergeChecks)
	}
}

func TestSnapshotSummaryDerivesDefaultRiskWithoutStoredRun(t *testing.T) {
	ms := seedPreReviewRun(t)
	// A second snapshot with no runs: the summary must derive a deterministic
	// default from the snapshot facts, and an incomplete snapshot never rates
	// low.
	ms.snapshots["snap2"] = &store.Snapshot{
		ID: "snap2", RepositoryID: "repo1", PullRequestNumber: 43,
		Mode: snapshot.ModeBase, Base: strings.Repeat("1", 40), Head: strings.Repeat("3", 40),
		PatchDigest: "sha256:test2", Patch: []byte(prereviewTestPatch),
		Complete: false, IncompleteReasons: []string{"patch unavailable"}, CreatedAt: time.Now().UTC(),
	}
	ts := newPreReviewServer(t, ms)
	resp, body := get(t, ts.URL+"/v1/snapshots/snap2/summary", nil)
	requireStatus(t, resp, 200)
	var summary SnapshotSummaryResponse
	if err := json.Unmarshal(body, &summary); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if summary.MergeRisk == nil {
		t.Fatal("summary must derive a deterministic default merge risk")
	}
	if summary.MergeRisk.Level < 4 {
		t.Fatalf("incomplete snapshot derived level %d, want >= 4", summary.MergeRisk.Level)
	}
}

func TestRerunChecksEndpoint(t *testing.T) {
	ts := newPreReviewServer(t, seedPreReviewRun(t))

	// Missing run: 404.
	resp, _ := doJSON(t, http.MethodPost, ts.URL+"/v1/runs/nope/checks/rerun", map[string]any{})
	requireStatus(t, resp, 404)

	// Invalid policyJson: 400.
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run1/checks/rerun", map[string]any{
		"policyJson": `{"schemaVersion":1,"preMergeChecks":{"checks":[{"id":"x","kind":"nope","mode":"error"}]}}`,
	})
	requireStatus(t, resp, 400)

	// Unknown body key: 400.
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run1/checks/rerun", map[string]any{
		"policyJson": "{}", "execute": true,
	})
	requireStatus(t, resp, 400)

	// Valid rerun with a configured checks policy: recomputes and persists.
	policyJSON := `{"schemaVersion":1,"preMergeChecks":{"checks":[{"id":"title","kind":"pr_title","mode":"error","minLength":100}]}}`
	resp, body := doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run1/checks/rerun", map[string]any{
		"policyJson": policyJSON,
	})
	requireStatus(t, resp, 200)
	var out ChecksRerunResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("unmarshal rerun response: %v", err)
	}
	if out.MergeRisk == nil {
		t.Fatal("rerun response missing merge risk")
	}
	if len(out.PreMergeChecks) != 1 || out.PreMergeChecks[0].ID != "title" {
		t.Fatalf("rerun checks = %+v", out.PreMergeChecks)
	}
	// The stored PR title "feat: add login" is shorter than 100: error.
	if out.PreMergeChecks[0].Status != "error" {
		t.Fatalf("title check status = %q, want error (%s)", out.PreMergeChecks[0].Status, out.PreMergeChecks[0].Detail)
	}

	// The result persisted: GET the run again.
	resp, body = get(t, ts.URL+"/v1/runs/run1", nil)
	requireStatus(t, resp, 200)
	var run Run
	if err := json.Unmarshal(body, &run); err != nil {
		t.Fatalf("unmarshal run: %v", err)
	}
	if len(run.PreMergeChecks) != 1 || run.PreMergeChecks[0].ID != "title" {
		t.Fatalf("persisted checks = %+v", run.PreMergeChecks)
	}

	// Rerun without a policy: no checks configured, risk still recomputed.
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run1/checks/rerun", nil)
	requireStatus(t, resp, 200)
	var empty ChecksRerunResponse
	if err := json.Unmarshal(body, &empty); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(empty.PreMergeChecks) != 0 {
		t.Fatalf("no-policy rerun checks = %+v, want none", empty.PreMergeChecks)
	}
	if empty.MergeRisk == nil {
		t.Fatal("no-policy rerun must still recompute merge risk")
	}
}

func TestIgnoreCheckEndpoint(t *testing.T) {
	ts := newPreReviewServer(t, seedPreReviewRun(t))

	// Missing run: 404.
	resp, _ := doJSON(t, http.MethodPost, ts.URL+"/v1/runs/nope/checks/tests/ignore", map[string]any{"reason": "r"})
	requireStatus(t, resp, 404)

	// Empty reason: 400.
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run1/checks/tests/ignore", map[string]any{"reason": "  "})
	requireStatus(t, resp, 400)

	// Oversized reason: 400.
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run1/checks/tests/ignore", map[string]any{"reason": strings.Repeat("a", 2001)})
	requireStatus(t, resp, 400)

	// Unknown check: 404.
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run1/checks/nope/ignore", map[string]any{"reason": "r"})
	requireStatus(t, resp, 404)

	// Valid ignore: 200, status unchanged, actor recorded.
	resp, body := doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run1/checks/tests/ignore", map[string]any{"reason": "accepted risk for this PR"})
	requireStatus(t, resp, 200)
	var out CheckIgnoreResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("unmarshal ignore response: %v", err)
	}
	if out.Check == nil {
		t.Fatal("ignore response missing the check")
	}
	if out.Check.Status != "error" {
		t.Fatalf("ignored check status = %q, must stay error (never converted to pass)", out.Check.Status)
	}
	if out.Check.Ignored == nil || out.Check.Ignored.Reason != "accepted risk for this PR" {
		t.Fatalf("ignored info = %+v", out.Check.Ignored)
	}
	if out.Check.Ignored.Actor == "" {
		t.Fatal("ignored actor must come from the verified auth context")
	}

	// The ignore persisted and is merged into run reads.
	resp, body = get(t, ts.URL+"/v1/runs/run1", nil)
	requireStatus(t, resp, 200)
	var run Run
	if err := json.Unmarshal(body, &run); err != nil {
		t.Fatalf("unmarshal run: %v", err)
	}
	if len(run.PreMergeChecks) != 1 || run.PreMergeChecks[0].Ignored == nil {
		t.Fatalf("persisted checks = %+v, want merged ignore", run.PreMergeChecks)
	}
	if run.PreMergeChecks[0].Status != "error" {
		t.Fatalf("persisted status = %q, must stay error", run.PreMergeChecks[0].Status)
	}

	// Re-ignore upserts the single durable record.
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run1/checks/tests/ignore", map[string]any{"reason": "updated reason"})
	requireStatus(t, resp, 200)
	var again CheckIgnoreResponse
	if err := json.Unmarshal(body, &again); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if again.Check == nil || again.Check.Ignored == nil || again.Check.Ignored.Reason != "updated reason" {
		t.Fatalf("upserted ignore = %+v", again.Check)
	}
	if again.Check.Status != "error" {
		t.Fatalf("upserted status = %q, must stay error", again.Check.Status)
	}
}

func TestRerunAndIgnoreRequireOperateCapability(t *testing.T) {
	// Team mode with a read-only principal must be rejected on both routes.
	ms := seedPreReviewRun(t)
	reader := &store.Principal{ID: "pr1", Name: "reader", TokenHash: teamTokenHash("dot_reader_secret")}
	if err := ms.CreatePrincipal(context.Background(), reader); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.CreateMembership(context.Background(), &store.Membership{
		ID: "m1", PrincipalID: "pr1", WorkspaceID: "ws1", Capability: "read",
	}); err != nil {
		t.Fatal(err)
	}
	srv := New(ms,
		WithMeta(ServerMeta{Mode: "postgres", Version: "1.0.0", Workspace: "shadow"}),
		WithTeamMode(true),
	)
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/runs/run1/checks/rerun", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer dot_reader_secret")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 403 && resp.StatusCode != 404 {
		t.Fatalf("read-only principal rerun status = %d, want 403/404", resp.StatusCode)
	}

	req2, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/runs/run1/checks/tests/ignore", strings.NewReader(`{"reason":"r"}`))
	if err != nil {
		t.Fatal(err)
	}
	req2.Header.Set("Authorization", "Bearer dot_reader_secret")
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp2.Body.Close() }()
	if resp2.StatusCode != 403 && resp2.StatusCode != 404 {
		t.Fatalf("read-only principal ignore status = %d, want 403/404", resp2.StatusCode)
	}
}
