package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestWorkerAutoPublishShadowAndIdempotentReconcile(t *testing.T) {
	pgStore, _ := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	installID := int64(900000 + nano%100000)
	repoID := int64(700000 + nano%100000)
	baseSHA := "1111111111111111111111111111111111111111"
	headSHA := "2222222222222222222222222222222222222222"

	var (
		mu          sync.Mutex
		checkRuns   []github.CheckRun
		pullReviews []github.PullReview
		writeCount  int
		nextID      int64 = 100
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/7":
			_, _ = fmt.Fprintf(w, `{"number":7,"state":"open","draft":false,"head":{"sha":%q},"base":{"sha":%q}}`, headSHA, baseSHA)
		case r.Method == http.MethodGet && r.URL.Path == fmt.Sprintf("/repos/octo/example/commits/%s/check-runs", headSHA):
			_ = json.NewEncoder(w).Encode(map[string]any{"check_runs": checkRuns})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/check-runs":
			writeCount++
			var req github.CheckRunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode check run: %v", err)
			}
			nextID++
			cr := github.CheckRun{
				ID: nextID, Name: req.Name, HeadSHA: req.HeadSHA, Status: req.Status,
				Conclusion: req.Conclusion, ExternalID: req.ExternalID,
				HTMLURL: fmt.Sprintf("https://github.com/octo/example/runs/%d", nextID),
				Output:  req.Output,
			}
			checkRuns = append(checkRuns, cr)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(cr)
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/repos/octo/example/check-runs/"):
			writeCount++
			idStr := strings.TrimPrefix(r.URL.Path, "/repos/octo/example/check-runs/")
			var req github.CheckRunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode check run patch: %v", err)
			}
			for i := range checkRuns {
				if fmt.Sprintf("%d", checkRuns[i].ID) == idStr {
					checkRuns[i].Output = req.Output
					checkRuns[i].Conclusion = req.Conclusion
					_ = json.NewEncoder(w).Encode(checkRuns[i])
					return
				}
			}
			http.NotFound(w, r)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/7/reviews":
			_ = json.NewEncoder(w).Encode(pullReviews)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/pulls/7/reviews":
			writeCount++
			var req github.PullReviewRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode pull review: %v", err)
			}
			nextID++
			rev := github.PullReview{
				ID: nextID, CommitID: req.CommitID, Body: req.Body, State: "COMMENTED",
				HTMLURL: fmt.Sprintf("https://github.com/octo/example/pull/7#pullrequestreview-%d", nextID),
			}
			pullReviews = append(pullReviews, rev)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(rev)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ws := &store.Workspace{Name: fmt.Sprintf("pub-ws-%d", nano)}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	inst := &store.Installation{
		ID: installID, AccountLogin: "octo", AccountType: "Organization",
		RepositorySelection: "selected", AccessState: store.InstallationActive,
		Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "write", "checks": "write"},
	}
	if err := pgStore.UpsertInstallation(ctx, inst); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: installID,
		ProviderRepository: store.ID(fmt.Sprintf("%d", repoID)),
		Owner:              "octo", Name: "example", FullName: "octo/example",
		RepositorySelection: "selected", AccessState: store.RepositoryActive,
	}
	if err := pgStore.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	patchBytes := []byte("diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1 +1,2 @@\n package main\n+// TODO: handle error\n")
	snap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 7, Mode: "base",
		Base: baseSHA, Head: headSHA, PatchDigest: "sha256:test", Patch: patchBytes, Complete: true,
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
	ghClient := &github.Client{
		BaseURL: srv.URL,
		Token:   func(context.Context, int64) (string, error) { return "tok", nil },
	}

	// 1. Shadow mode default performs 0 GitHub writes.
	shadowWorker := &postgresWorker{store: pgStore, forge: ghClient, policySource: "built-in"}
	suffix, completed, err := shadowWorker.executePendingRun(ctx, repo, inst, snap, run)
	if err != nil || !completed {
		t.Fatalf("shadow executePendingRun: completed=%v err=%v", completed, err)
	}
	if strings.Contains(suffix, "publish=") || writeCount != 0 {
		t.Fatalf("shadow mode must not publish: suffix=%q writes=%d", suffix, writeCount)
	}

	// 2. Opted-in worker publishes both check run and review comment.
	repo, err = pgStore.SetRepositoryPublishEnabled(ctx, repo.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	run2 := &store.Run{
		SnapshotID: snap.ID, PolicyRevision: "built-in", PolicySource: "built-in",
		State: review.StatePending, Verdict: review.VerdictUnknown,
	}
	if err := pgStore.CreateRun(ctx, run2); err != nil {
		t.Fatal(err)
	}
	// A look saved in the dashboard must reach the published review.
	if _, err := pgStore.SetPolicyOverride(ctx, &store.PolicyOverride{
		WorkspaceID: ws.ID, UpdatedBy: "test",
		Policy: []byte(`{"schemaVersion":1,"output":{"appearance":{"look":"plain","note":"Saved in the dashboard"}}}`),
	}); err != nil {
		t.Fatal(err)
	}
	pubWorker := &postgresWorker{
		store: pgStore, forge: ghClient, policySource: "built-in",
		publishGloballyEnabled: true, autoPublishMode: "both",
	}
	suffix, completed, err = pubWorker.executePendingRun(ctx, repo, inst, snap, run2)
	if err != nil || !completed {
		t.Fatalf("publish executePendingRun: completed=%v err=%v", completed, err)
	}
	if !strings.Contains(suffix, "publish=advisory_check:") || !strings.Contains(suffix, "publish=review_comment:") {
		t.Fatalf("expected both publish markers in suffix, got %q", suffix)
	}
	if len(checkRuns) != 1 || len(pullReviews) != 1 {
		t.Fatalf("expected 1 check run and 1 pull review, got checks=%d reviews=%d", len(checkRuns), len(pullReviews))
	}
	if body := pullReviews[0].Body; !strings.Contains(body, "Saved in the dashboard") || strings.Contains(body, "## What changed") {
		t.Fatalf("published review ignores the saved look\n%s", body)
	}
	intents, err := pgStore.ListPublishIntents(ctx, run2.ID)
	if err != nil || len(intents) != 2 {
		t.Fatalf("expected 2 publish intents, got %d (err=%v)", len(intents), err)
	}

	// 3. Reconciling the same run updates in place with 0 duplicate external objects.
	marker := github.PublishMarker(string(run2.ID), headSHA)
	if !strings.Contains(checkRuns[0].Output.Summary, marker) || !strings.Contains(pullReviews[0].Body, marker) {
		t.Fatalf("expected publish marker %q on external objects", marker)
	}
	res := &review.Result{State: review.StateCompleted, Verdict: review.VerdictClean}
	recSuffix := pubWorker.autoPublish(ctx, repo, snap, run2, res)
	if strings.Contains(recSuffix, "publish_err=") {
		t.Fatalf("reconcile failed: %q", recSuffix)
	}
	if len(checkRuns) != 1 || len(pullReviews) != 1 {
		t.Fatalf("reconcile created duplicates: checks=%d reviews=%d", len(checkRuns), len(pullReviews))
	}
}

func TestParseWorkerAutoPublishValidation(t *testing.T) {
	var stderr bytes.Buffer
	if cfg, code := parseWorkerConfig([]string{"--dsn", "postgres://x", "--auto-publish-mode", "bogus"}, &stderr); cfg != nil || code != 2 {
		t.Fatalf("expected exit 2 for bogus auto-publish-mode, got cfg=%+v code=%d", cfg, code)
	}
	stderr.Reset()
	cfg, code := parseWorkerConfig([]string{"--dsn", "postgres://x", "--publish-enabled", "--auto-publish-mode", "both", "--allow-private-http", "--fallback-model", "m2,m3"}, &stderr)
	if code != 0 || cfg == nil {
		t.Fatalf("valid worker flags rejected: code=%d stderr=%s", code, stderr.String())
	}
	if !cfg.PublishEnabled || cfg.AutoPublishMode != "both" || !cfg.AllowPrivateHTTP || len(cfg.FallbackModels) != 2 {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}
}
