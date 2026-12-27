package cli

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

type blockingProvider struct {
	calls int
}

func runWorkerCLI(t *testing.T, testDSN string, flags ...string) (string, int) {
	t.Helper()
	args := append([]string{"worker", "--dsn", testDSN}, flags...)
	code, out, errOut := runCLI(t, t.TempDir(), args...)
	if code != 0 {
		t.Fatalf("worker exit = %d\nstdout=%s\nstderr=%s", code, out, errOut)
	}
	return out, code
}

func (p *blockingProvider) ID() string { return "blocking-provider" }

func (p *blockingProvider) Review(ctx context.Context, _ engine.Request) (engine.Response, error) {
	p.calls++
	<-ctx.Done()
	return engine.Response{}, ctx.Err()
}

func TestWorkerPostgresPartialSnapshotLocalEvidenceStatusAndRedelivery(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	repoID := int64(820000000 + nano%10000000)
	const baseSHA = "1111111111111111111111111111111111111111"
	const headSHA = "2222222222222222222222222222222222222222"
	var (
		mu          sync.Mutex
		checkRuns   []github.CheckRun
		reviewPosts int
		fixCalls    int
		unexpected  []string
		nextID      int64 = 500
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/42":
			_, _ = fmt.Fprintf(w, `{"number":42,"title":"partial patch","body":"","state":"open","draft":false,"head":{"sha":%q,"ref":"feature"},"base":{"sha":%q,"ref":"main"},"user":{"login":"alice"},"html_url":"https://github.com/octo/example/pull/42"}`, headSHA, baseSHA)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/42/files":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"filename": "a.go", "status": "modified", "patch": "@@ -0,0 +1,2 @@\n+<<<<<<< HEAD\n+plain"},
				{"filename": "logo.png", "status": "modified"},
				{"filename": "gone.txt", "status": "modified"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/contents/logo.png":
			_, _ = w.Write([]byte{0x00, 0x01, 0x02, 'x'})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/contents/gone.txt":
			http.NotFound(w, r)
		case r.Method == http.MethodGet && r.URL.Path == fmt.Sprintf("/repos/octo/example/commits/%s/check-runs", headSHA):
			_ = json.NewEncoder(w).Encode(map[string]any{"check_runs": checkRuns})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/check-runs":
			var req github.CheckRunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode check run: %v", err)
			}
			nextID++
			cr := github.CheckRun{
				ID: nextID, Name: req.Name, HeadSHA: req.HeadSHA, Status: req.Status,
				Conclusion: req.Conclusion, ExternalID: req.ExternalID, Output: req.Output,
				HTMLURL: fmt.Sprintf("https://github.com/octo/example/runs/%d", nextID),
			}
			checkRuns = append(checkRuns, cr)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(cr)
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/repos/octo/example/check-runs/"):
			t.Errorf("unexpected check run update for new head status")
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/pulls/42/reviews":
			reviewPosts++
			w.WriteHeader(http.StatusInternalServerError)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/42/reviews":
			_ = json.NewEncoder(w).Encode([]any{})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls":
			fixCalls++
			_ = json.NewEncoder(w).Encode([]any{})
		default:
			unexpected = append(unexpected, r.Method+" "+r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)
	permissions := `{"metadata":"read","contents":"write","pull_requests":"write","checks":"write","issues":"read"}`
	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("partial-install-%d", nano), 99, "created", "octo-org", "selected", permissions, []int64{repoID})
	// Register the repository through the installation event first, then opt it
	// into publishing before the pull request delivery is processed.
	installationOut, installationErr := runWorkerCLI(t, testDSN, "--publish-enabled", "--auto-publish-mode", "advisory_check", "--auto-fix-pr=false")
	if installationOut == "" || installationErr != 0 {
		t.Fatalf("installation pass out=%q code=%d", installationOut, installationErr)
	}
	repo, err := pgStore.GetRepositoryByProvider(ctx, 99, store.ID(fmt.Sprint(repoID)))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider: %v", err)
	}
	if _, err := pgStore.SetRepositoryPublishEnabled(ctx, repo.ID, true); err != nil {
		t.Fatalf("SetRepositoryPublishEnabled: %v", err)
	}
	deliveryID := fmt.Sprintf("partial-review-%d", nano)
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: prPullPayload(99, repoID, 42, baseSHA, headSHA)}); err != nil {
		t.Fatal(err)
	}
	args := []string{"worker", "--dsn", testDSN, "--publish-enabled", "--auto-publish-mode", "advisory_check", "--auto-fix-pr=false"}
	code, out, errOut := runCLI(t, t.TempDir(), args...)
	if code != 0 {
		t.Fatalf("worker exit = %d\nstdout=%s\nstderr=%s", code, out, errOut)
	}
	if !strings.Contains(out, "delivery "+deliveryID) || !strings.Contains(out, "outcome=incomplete/unknown") || !strings.Contains(out, "status=advisory_check:") {
		t.Fatalf("partial output missing incomplete/status evidence:\n%s\nstderr=%s", out, errOut)
	}
	snapID, runID := workerIDsForDelivery(t, out, deliveryID)
	snap, err := pgStore.GetSnapshot(ctx, snapID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Complete {
		t.Fatalf("partial snapshot marked complete: %+v", snap)
	}
	patchText := string(snap.Patch)
	if !strings.Contains(patchText, "a.go") || strings.Contains(patchText, "logo.png") || strings.Contains(patchText, "gone.txt") {
		t.Fatalf("partial snapshot patch content = %q", patchText)
	}
	joinedSnapReasons := strings.Join(snap.IncompleteReasons, " ")
	for _, want := range []string{"missing patch", "logo.png", "reason=binary", "gone.txt", "reason=unavailable"} {
		if !strings.Contains(joinedSnapReasons, want) {
			t.Fatalf("snapshot incomplete reasons %q missing %q", joinedSnapReasons, want)
		}
	}
	run, err := pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if run.State != review.StateIncomplete || run.Verdict != review.VerdictUnknown || run.CompletedAt == nil {
		t.Fatalf("partial run = %+v, want terminal incomplete/unknown", run)
	}
	joinedRunReasons := strings.Join(run.IncompleteReasons, " ")
	if !strings.Contains(joinedRunReasons, "missing patch") || !strings.Contains(joinedRunReasons, "review for head "+headSHA) || !strings.Contains(joinedRunReasons, "rerun") {
		t.Fatalf("run reasons missing explicit head readiness: %q", joinedRunReasons)
	}
	if run.Coverage == nil || run.Coverage.FilesSeen != 3 || run.Coverage.FilesAnalyzed != 1 || len(run.Coverage.Skipped) != 2 {
		t.Fatalf("run coverage = %+v, want 3 seen/1 analyzed/2 skipped", run.Coverage)
	}
	skippedReasons := map[string]string{}
	for _, sk := range run.Coverage.Skipped {
		skippedReasons[sk.Path] = sk.Reason
	}
	if !strings.Contains(skippedReasons["logo.png"], "binary") || !strings.Contains(skippedReasons["gone.txt"], "unavailable") {
		t.Fatalf("skipped reasons = %+v", skippedReasons)
	}
	findings, err := pgStore.ListFindings(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].Category != "merge-conflict" || findings[0].Evidence[0].Path != "a.go" {
		t.Fatalf("local partial findings = %+v", findings)
	}
	mu.Lock()
	if len(checkRuns) != 1 || checkRuns[0].Conclusion != "neutral" || checkRuns[0].HeadSHA != headSHA || checkRuns[0].ExternalID != string(runID) {
		t.Fatalf("status check runs = %+v", checkRuns)
	}
	if !strings.Contains(checkRuns[0].Output.Title, "incomplete") || !strings.Contains(checkRuns[0].Output.Title, headSHA[:12]) {
		t.Fatalf("status title = %q", checkRuns[0].Output.Title)
	}
	summary := checkRuns[0].Output.Summary
	for _, want := range []string{headSHA, "does not approve", "logo.png", "gone.txt", github.PublishMarker(string(runID), headSHA)} {
		if !strings.Contains(summary, want) {
			t.Fatalf("status summary missing %q:\n%s", want, summary)
		}
	}
	if reviewPosts != 0 || fixCalls != 0 || len(unexpected) != 0 {
		t.Fatalf("unexpected writes reviews=%d fixCalls=%d unexpected=%v", reviewPosts, fixCalls, unexpected)
	}
	mu.Unlock()
	intents, err := pgStore.ListPublishIntents(ctx, runID)
	if err != nil || len(intents) != 1 || intents[0].Mode != "advisory_check" || intents[0].State != store.PublishStatePublished {
		t.Fatalf("publish intents = %+v err=%v", intents, err)
	}
	// The complete-run gate for normal publication remains closed.
	coordinator := publish.New(pgStore, &github.Client{BaseURL: srv.URL, Token: func(context.Context, int64) (string, error) { return "fake-token", nil }})
	if _, err := coordinator.Publish(ctx, publish.Request{RunID: runID, Mode: "advisory_check", GlobalEnabled: true, Actor: "operator"}); err == nil || !strings.Contains(err.Error(), "not publishable") {
		t.Fatalf("complete-run gate err = %v, want not publishable", err)
	}
	// Redelivery of the same pull request does not duplicate the run, status
	// check or review.
	delivery2 := fmt.Sprintf("partial-review-redelivery-%d", nano)
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: delivery2, Body: prPullPayload(99, repoID, 42, baseSHA, headSHA)}); err != nil {
		t.Fatal(err)
	}
	code, out2, errOut2 := runCLI(t, t.TempDir(), args...)
	if code != 0 {
		t.Fatalf("worker redelivery exit = %d\nstdout=%s\nstderr=%s", code, out2, errOut2)
	}
	runs, err := pgStore.ListRunsBySnapshot(ctx, snapID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].ID != runID {
		t.Fatalf("runs after redelivery = %+v, want exactly one run", runs)
	}
	mu.Lock()
	if len(checkRuns) != 1 || reviewPosts != 0 || fixCalls != 0 {
		t.Fatalf("redelivery duplicated external state checks=%d reviews=%d fixCalls=%d", len(checkRuns), reviewPosts, fixCalls)
	}
	mu.Unlock()
}

func TestWorkerPostgresProviderDeadlineFinalizesRunFailed(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	repoID := int64(830000000 + nano%10000000)
	const baseSHA = "1111111111111111111111111111111111111111"
	const headSHA = "4444444444444444444444444444444444444444"
	var (
		mu        sync.Mutex
		checkRuns []github.CheckRun
		nextID    int64 = 700
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/7":
			_, _ = fmt.Fprintf(w, `{"number":7,"state":"open","draft":false,"head":{"sha":%q,"ref":"feature"},"base":{"sha":%q,"ref":"main"}}`, headSHA, baseSHA)
		case r.Method == http.MethodGet && r.URL.Path == fmt.Sprintf("/repos/octo/example/commits/%s/check-runs", headSHA):
			_ = json.NewEncoder(w).Encode(map[string]any{"check_runs": checkRuns})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/check-runs":
			var req github.CheckRunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode check run: %v", err)
			}
			nextID++
			cr := github.CheckRun{
				ID: nextID, Name: req.Name, HeadSHA: req.HeadSHA, Status: req.Status,
				Conclusion: req.Conclusion, ExternalID: req.ExternalID, Output: req.Output,
				HTMLURL: fmt.Sprintf("https://github.com/octo/example/runs/%d", nextID),
			}
			checkRuns = append(checkRuns, cr)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(cr)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ws := &store.Workspace{Name: fmt.Sprintf("deadline-ws-%d", nano)}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	inst := &store.Installation{
		ID: 991234, AccountLogin: "octo", AccountType: "Organization",
		RepositorySelection: "selected", AccessState: store.InstallationActive,
		Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "write", "checks": "write"},
	}
	if err := pgStore.UpsertInstallation(ctx, inst); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: inst.ID,
		ProviderRepository: store.ID(fmt.Sprint(repoID)),
		Owner:              "octo", Name: "example", FullName: "octo/example",
		RepositorySelection: "selected", AccessState: store.RepositoryActive, PublishEnabled: true,
	}
	if err := pgStore.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	snap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 7, Mode: "base",
		Base: baseSHA, Head: headSHA, PatchDigest: "sha256:test", Complete: true,
		Patch: []byte("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -0,0 +1 @@\n+safe\n"),
	}
	if err := pgStore.CreateSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	run := &store.Run{SnapshotID: snap.ID, PolicyRevision: "built-in", PolicySource: "built-in", State: review.StatePending, Verdict: review.VerdictUnknown}
	if err := pgStore.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	provider := &blockingProvider{}
	worker := &postgresWorker{
		store:    pgStore,
		forge:    &github.Client{BaseURL: srv.URL, Token: func(context.Context, int64) (string, error) { return "fake-token", nil }},
		provider: provider, policySource: "built-in",
		publishGloballyEnabled: true, autoPublishMode: "advisory_check",
	}
	deadlineCtx, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	suffix, completed, err := worker.executePendingRun(deadlineCtx, repo, inst, snap, run)
	if err != nil || !completed {
		t.Fatalf("executePendingRun deadline: completed=%v err=%v suffix=%q", completed, err, suffix)
	}
	if provider.calls != 1 || !strings.Contains(suffix, "outcome=failed/unknown") || !strings.Contains(suffix, "status=advisory_check:") {
		t.Fatalf("deadline suffix/calls = %q calls=%d", suffix, provider.calls)
	}
	stored, err := pgStore.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.State != review.StateFailed || stored.Verdict != review.VerdictUnknown || stored.CompletedAt == nil {
		t.Fatalf("run after deadline = %+v, want terminal failed/unknown", stored)
	}
	reasons := strings.Join(stored.IncompleteReasons, " ")
	if !strings.Contains(reasons, "provider review failed") || !strings.Contains(reasons, "review for head "+headSHA) || !strings.Contains(reasons, "rerun") {
		t.Fatalf("failed run reasons = %q", reasons)
	}
	mu.Lock()
	if len(checkRuns) != 1 || checkRuns[0].Conclusion != "neutral" || checkRuns[0].HeadSHA != headSHA || !strings.Contains(checkRuns[0].Output.Title, "failed") {
		t.Fatalf("failed status check = %+v", checkRuns)
	}
	summary := checkRuns[0].Output.Summary
	if !strings.Contains(summary, headSHA) || !strings.Contains(summary, "does not approve") {
		t.Fatalf("failed status summary = %s", summary)
	}
	mu.Unlock()
	// The same execution under the real Postgres DSN is now terminal, so a
	// second execution does nothing and leaves one run record.
	if _, completed2, err := worker.executePendingRun(ctx, repo, inst, snap, stored); err != nil || completed2 {
		t.Fatalf("second execution = completed %t err %v, want no-op", completed2, err)
	}
	_ = testDSN
}

func TestWorkerPostgresCompleteSnapshotNotDowngradedByPartialRedelivery(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	repoID := int64(850000000 + nano%10000000)
	const baseSHA = "1111111111111111111111111111111111111111"
	const headSHA = "5555555555555555555555555555555555555555"
	completePatch := []byte("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -0,0 +1 @@\n+safe\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/42":
			_, _ = fmt.Fprintf(w, `{"number":42,"title":"complete","body":"","state":"open","draft":false,"head":{"sha":%q,"ref":"feature"},"base":{"sha":%q,"ref":"main"},"user":{"login":"alice"},"html_url":"https://github.com/octo/example/pull/42"}`, headSHA, baseSHA)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/42/files":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"filename": "a.go", "status": "modified", "patch": "@@ -0,0 +1 @@\n+safe"},
				{"filename": "logo.png", "status": "modified"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/contents/logo.png":
			_, _ = w.Write([]byte{0x00, 0x01})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)
	ws := &store.Workspace{Name: fmt.Sprintf("downgrade-ws-%d", nano)}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	inst := &store.Installation{
		ID: 993456, AccountLogin: "octo", AccountType: "Organization",
		RepositorySelection: "selected", AccessState: store.InstallationActive,
		Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read"},
	}
	if err := pgStore.UpsertInstallation(ctx, inst); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: inst.ID,
		ProviderRepository: store.ID(fmt.Sprint(repoID)),
		Owner:              "octo", Name: "example", FullName: "octo/example",
		RepositorySelection: "selected", AccessState: store.RepositoryActive,
	}
	if err := pgStore.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	snap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 42, Mode: "base",
		Base: baseSHA, Head: headSHA, PatchDigest: "sha256:complete", Patch: completePatch, Complete: true,
	}
	if err := pgStore.CreateSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	run := &store.Run{SnapshotID: snap.ID, PolicyRevision: "built-in", PolicySource: "built-in", State: review.StateCompleted, Verdict: review.VerdictClean}
	if err := pgStore.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	deliveryID := fmt.Sprintf("complete-redelivery-%d", nano)
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: prPullPayload(inst.ID, repoID, 42, baseSHA, headSHA)}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("worker exit=%d stdout=%s stderr=%s", code, out, errOut)
	}
	if !strings.Contains(out, "delivery "+deliveryID) {
		t.Fatalf("delivery missing from output: %s", out)
	}
	storedSnap, err := pgStore.GetSnapshot(ctx, snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !storedSnap.Complete || string(storedSnap.Patch) != string(completePatch) || len(storedSnap.IncompleteReasons) != 0 {
		t.Fatalf("complete snapshot downgraded by partial redelivery: %+v patch=%q reasons=%v", storedSnap, storedSnap.Patch, storedSnap.IncompleteReasons)
	}
	runs, err := pgStore.ListRunsBySnapshot(ctx, snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].State != review.StateCompleted || runs[0].Verdict != review.VerdictClean {
		t.Fatalf("runs after partial redelivery = %+v, want original completed clean run only", runs)
	}
}

func TestWorkerFinalizeStalePendingRunsExactlyOnceWithAudit(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	ws := &store.Workspace{Name: fmt.Sprintf("stale-ws-%d", nano)}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	inst := &store.Installation{
		ID: 992345, AccountLogin: "octo", AccountType: "Organization",
		RepositorySelection: "selected", AccessState: store.InstallationActive,
		Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read"},
	}
	if err := pgStore.UpsertInstallation(ctx, inst); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: inst.ID,
		ProviderRepository: store.ID(fmt.Sprintf("%d", 840000000+nano%10000000)),
		Owner:              "octo", Name: "example", FullName: "octo/example",
		RepositorySelection: "selected", AccessState: store.RepositoryActive,
	}
	if err := pgStore.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	snap := &store.Snapshot{RepositoryID: repo.ID, PullRequestNumber: 9, Mode: "base", Base: "1111111111111111111111111111111111111111", Head: "2222222222222222222222222222222222222222", PatchDigest: "sha256:test", Complete: true}
	if err := pgStore.CreateSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	oldPending := &store.Run{SnapshotID: snap.ID, PolicyRevision: "built-in", PolicySource: "built-in", State: review.StatePending, Verdict: review.VerdictUnknown}
	recentPending := &store.Run{SnapshotID: snap.ID, PolicyRevision: "built-in", PolicySource: "built-in", State: review.StatePending, Verdict: review.VerdictUnknown}
	superseded := &store.Run{SnapshotID: snap.ID, PolicyRevision: "built-in", PolicySource: "built-in", State: review.StatePending, Verdict: review.VerdictUnknown}
	canceled := &store.Run{SnapshotID: snap.ID, PolicyRevision: "built-in", PolicySource: "built-in", State: review.StatePending, Verdict: review.VerdictUnknown}
	for _, r := range []*store.Run{oldPending, recentPending, superseded, canceled} {
		if err := pgStore.CreateRun(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("pgx", testDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, update := range []struct {
		id    store.ID
		state string
		age   string
	}{
		{oldPending.ID, "pending", "2 hours"},
		{superseded.ID, "superseded", "2 hours"},
		{canceled.ID, "canceled", "2 hours"},
	} {
		if _, err := db.Exec(`UPDATE runs SET state=$2, created_at=now()-($3::interval) WHERE id=$1`, update.id, update.state, update.age); err != nil {
			t.Fatalf("update run %s: %v", update.id, err)
		}
	}
	worker := &postgresWorker{store: pgStore}
	worker.finalizeStalePendingRuns(ctx)
	got, err := pgStore.GetRun(ctx, oldPending.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != review.StateFailed || got.Verdict != review.VerdictUnknown || got.CompletedAt == nil {
		t.Fatalf("old pending run = %+v, want failed/unknown terminal", got)
	}
	if len(got.IncompleteReasons) != 1 || got.IncompleteReasons[0] != "pending review expired before completion" {
		t.Fatalf("old pending reasons = %v", got.IncompleteReasons)
	}
	recent, _ := pgStore.GetRun(ctx, recentPending.ID)
	sup, _ := pgStore.GetRun(ctx, superseded.ID)
	can, _ := pgStore.GetRun(ctx, canceled.ID)
	if recent.State != review.StatePending || sup.State != review.StateSuperseded || can.State != review.StateCanceled {
		t.Fatalf("other run states changed: recent=%s superseded=%s canceled=%s", recent.State, sup.State, can.State)
	}
	page, err := pgStore.ListAuditEvents(ctx, store.AuditEventFilter{Action: "run.finalize", WorkspaceID: ws.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 1 || page.Events[0].TargetID != string(oldPending.ID) || page.Events[0].Outcome != store.AuditOutcomeFailure {
		t.Fatalf("finalize audit events = %+v", page.Events)
	}
	worker.finalizeStalePendingRuns(ctx)
	page2, err := pgStore.ListAuditEvents(ctx, store.AuditEventFilter{Action: "run.finalize", WorkspaceID: ws.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Events) != 1 {
		t.Fatalf("second cleanup duplicated audit events: %d", len(page2.Events))
	}
	again, _ := pgStore.GetRun(ctx, oldPending.ID)
	if again.State != review.StateFailed || again.CompletedAt == nil || !again.CompletedAt.Equal(*got.CompletedAt) {
		t.Fatalf("second cleanup altered terminal run: %+v", again)
	}
}

func TestPatchResultStatusSkipsKnownReasonsWithoutBlocking(t *testing.T) {
	skippedResult := &forge.PatchResult{
		Complete: true,
		Skipped: []forge.PatchFileOutcome{
			{Path: "logo.png", Reason: forge.PatchReasonBinary, Detail: "binary content detected at exact SHA"},
			{Path: "big.xsd", Reason: forge.PatchReasonTooLarge, Detail: "file exceeds recovery cap 262144 bytes"},
		},
	}
	complete, incomplete, skipped := patchResultStatus(skippedResult)
	if !complete || len(incomplete) != 0 || len(skipped) != 2 {
		t.Fatalf("skippable result complete=%t incomplete=%v skipped=%v, want complete with only skipped files", complete, incomplete, skipped)
	}
	for _, want := range []string{"logo.png", "big.xsd", "reason=binary", "reason=too_large"} {
		joined := strings.Join(skipped, " ")
		if !strings.Contains(joined, want) {
			t.Fatalf("skipped files %q missing %q", joined, want)
		}
	}

	blockedResult := &forge.PatchResult{
		Complete: false,
		Missing:  []forge.PatchFileOutcome{{Path: "gone.txt", Reason: forge.PatchReasonUnavailable, Detail: "404"}},
		Skipped:  skippedResult.Skipped,
	}
	complete, incomplete, skipped = patchResultStatus(blockedResult)
	if complete {
		t.Fatal("blocking gap reported complete")
	}
	joinedIncomplete := strings.Join(incomplete, " ")
	for _, want := range []string{"gone.txt", "reason=unavailable", "logo.png", "big.xsd"} {
		if !strings.Contains(joinedIncomplete, want) {
			t.Fatalf("incomplete reasons %q missing %q", joinedIncomplete, want)
		}
	}
	if len(skipped) != 2 {
		t.Fatalf("skipped files = %v, want all skipped outcomes preserved", skipped)
	}
}

func TestWorkerPostgresSkippableBinaryFilesAllowCompletedReview(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	repoID := int64(820000000 + nano%10000000)
	const baseSHA = "1111111111111111111111111111111111111111"
	const headSHA = "2222222222222222222222222222222222222222"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/43":
			_, _ = fmt.Fprintf(w, `{"number":43,"title":"binary asset plus code","body":"","state":"open","draft":false,"head":{"sha":%q,"ref":"feature"},"base":{"sha":%q,"ref":"main"},"user":{"login":"alice"},"html_url":"https://github.com/octo/example/pull/43"}`, headSHA, baseSHA)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/43/files":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"filename": "a.go", "status": "added", "patch": "@@ -0,0 +1 @@\n+package a"},
				{"filename": "logo.png", "status": "modified"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/contents/logo.png":
			_, _ = w.Write([]byte{0x00, 0x01, 0x02, 'x'})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)
	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("skip-install-%d", nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
	if out, code := runWorkerCLI(t, testDSN); code != 0 || !strings.Contains(out, "installation") {
		t.Fatalf("installation pass out=%q code=%d", out, code)
	}
	deliveryID := fmt.Sprintf("skip-review-%d", nano)
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: prPullPayload(99, repoID, 43, baseSHA, headSHA)}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("worker exit = %d\nstdout=%s\nstderr=%s", code, out, errOut)
	}
	if !strings.Contains(out, "delivery "+deliveryID) || !strings.Contains(out, "outcome=completed/clean") {
		t.Fatalf("skippable snapshot output missing completed outcome:\n%s\nstderr=%s", out, errOut)
	}
	snapID, runID := workerIDsForDelivery(t, out, deliveryID)
	snap, err := pgStore.GetSnapshot(ctx, snapID)
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Complete || len(snap.IncompleteReasons) != 0 {
		t.Fatalf("snapshot complete=%t incomplete=%v, want complete with no blocking reasons", snap.Complete, snap.IncompleteReasons)
	}
	if len(snap.SkippedFiles) != 1 || !strings.Contains(snap.SkippedFiles[0], "logo.png") || !strings.Contains(snap.SkippedFiles[0], "reason=binary") {
		t.Fatalf("snapshot skipped files = %v, want logo.png reason=binary", snap.SkippedFiles)
	}
	run, err := pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if run.State != review.StateCompleted || run.Verdict != review.VerdictClean {
		t.Fatalf("run state/verdict = %s/%s, want completed/clean", run.State, run.Verdict)
	}
	if run.Coverage == nil || run.Coverage.FilesSeen != 2 || run.Coverage.FilesAnalyzed != 1 || len(run.Coverage.Skipped) != 1 {
		t.Fatalf("run coverage = %+v, want 2 seen / 1 analyzed / 1 skipped", run.Coverage)
	}
	if run.Coverage.Skipped[0].Path != "logo.png" || !strings.Contains(run.Coverage.Skipped[0].Reason, "binary") {
		t.Fatalf("run coverage skipped = %+v", run.Coverage.Skipped)
	}
}
