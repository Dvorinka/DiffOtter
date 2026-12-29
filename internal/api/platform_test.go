package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"

	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestGzipMiddlewareAndConstantTimeAuth(t *testing.T) {
	t.Setenv("DIFFOTTER_API_TOKEN", "super-secret-tok")
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(WithGzip(mux))
	defer ts.Close()

	// Unauthenticated /v1/meta is still public and reports authRequired: true.
	resp, body := get(t, ts.URL+"/v1/meta", nil)
	requireStatus(t, resp, 200)
	var meta ServerMeta
	if err := json.Unmarshal(body, &meta); err != nil {
		t.Fatal(err)
	}
	if !meta.AuthRequired {
		t.Fatalf("expected authRequired=true, got %+v", meta)
	}

	// Protected routes reject missing/wrong token.
	resp, _ = get(t, ts.URL+"/v1/deliveries", nil)
	requireStatus(t, resp, 401)
	resp, _ = get(t, ts.URL+"/v1/deliveries", map[string]string{"Authorization": "Bearer wrong"})
	requireStatus(t, resp, 401)

	// Gzip response works cleanly with valid bearer token.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/deliveries", nil)
	req.Header.Set("Authorization", "Bearer super-secret-tok")
	req.Header.Set("Accept-Encoding", "gzip")
	gResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gResp.Body.Close() }()
	if gResp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", gResp.StatusCode)
	}
	if gResp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip Content-Encoding, got %q", gResp.Header.Get("Content-Encoding"))
	}
	gr, err := gzip.NewReader(gResp.Body)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(gr)
	_ = gr.Close()
	if strings.Contains(string(raw), `"body"`) {
		t.Fatalf("deliveries endpoint leaked raw payload body: %s", raw)
	}
	var dl DeliveryList
	if err := json.Unmarshal(raw, &dl); err != nil || dl.Count == 0 {
		t.Fatalf("unexpected deliveries = %+v, err=%v", dl, err)
	}
}

func TestPerFileContinuityLearnedRuleRerunAndPromptExport(t *testing.T) {
	ms := NewMemStore()
	now := time.Now().UTC()
	ms.installations[1] = &store.Installation{
		ID: 1, AccountLogin: "org", AccountType: "Organization", RepositorySelection: "selected",
		Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read"},
		AccessState: store.InstallationActive,
	}
	ms.repositories["r1"] = &store.Repository{
		ID: "r1", WorkspaceID: "ws1", InstallationID: 1, ProviderRepository: "101",
		Owner: "org", Name: "app", FullName: "org/app", RepositorySelection: "selected",
		AccessState: store.RepositoryActive, CreatedAt: now,
	}
	patch1 := []byte(strings.Join([]string{
		"diff --git a/unchanged.go b/unchanged.go",
		"--- a/unchanged.go",
		"+++ b/unchanged.go",
		"@@ -1,2 +1,3 @@",
		" package p",
		"+var a = 1",
		"diff --git a/changed.go b/changed.go",
		"--- a/changed.go",
		"+++ b/changed.go",
		"@@ -1,2 +1,3 @@",
		" package p",
		"+debugger;",
	}, "\n") + "\n")
	patch2 := []byte(strings.Join([]string{
		"diff --git a/unchanged.go b/unchanged.go",
		"--- a/unchanged.go",
		"+++ b/unchanged.go",
		"@@ -1,2 +1,3 @@",
		" package p",
		"+var a = 1",
		"diff --git a/changed.go b/changed.go",
		"--- a/changed.go",
		"+++ b/changed.go",
		"@@ -1,2 +1,4 @@",
		" package p",
		"+debugger;",
		"+var extra = 2",
	}, "\n") + "\n")
	ms.snapshots["s1"] = &store.Snapshot{
		ID: "s1", RepositoryID: "r1", PullRequestNumber: 7, Mode: snapshot.ModeBase,
		Base: "1111111111111111111111111111111111111111", Head: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		PatchDigest: digestOf(patch1), Patch: patch1, Complete: true, CreatedAt: now.Add(-time.Hour),
	}
	ms.snapshots["s2"] = &store.Snapshot{
		ID: "s2", RepositoryID: "r1", PullRequestNumber: 7, Mode: snapshot.ModeBase,
		Base: "1111111111111111111111111111111111111111", Head: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		PatchDigest: digestOf(patch2), Patch: patch2, Complete: true, CreatedAt: now,
	}

	srv := New(ms, WithMeta(ServerMeta{Mode: "postgres", Workspace: "ws1", Version: "1.0.0"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Record per-file reviews using DiffFile.ContentDigest from s1.
	_, diff1Body := get(t, ts.URL+"/v1/snapshots/s1/diff?workspace=ws1", nil)
	var d1 SnapshotDiff
	if err := json.Unmarshal(diff1Body, &d1); err != nil {
		t.Fatal(err)
	}
	for _, f := range d1.Files {
		resp, _ := doJSON(t, http.MethodPut, ts.URL+"/v1/snapshots/s1/file-reviews?workspace=ws1", map[string]any{
			"path": f.Path, "contentDigest": f.ContentDigest, "reviewed": true, "reviewer": "alice",
		})
		requireStatus(t, resp, 200)
	}

	// On s2, unchanged.go must stay sameDigest=true while changed.go is sameDigest=false.
	_, sumBody := get(t, ts.URL+"/v1/snapshots/s2/summary?workspace=ws1", nil)
	var sum SnapshotSummaryResponse
	if err := json.Unmarshal(sumBody, &sum); err != nil {
		t.Fatal(err)
	}
	gotSame := map[string]bool{}
	for _, pf := range sum.PriorReviewedFiles {
		gotSame[pf.Path] = pf.SameDigest
	}
	if !gotSame["unchanged.go"] || gotSame["changed.go"] {
		t.Fatalf("per-file continuity wrong: %+v", gotSame)
	}

	// Approve a learned rule suppressing debug-leftover and trigger a rerun.
	lr, err := ms.CreateLearnedRule(context.Background(), &store.LearnedRule{
		WorkspaceID: "ws1", RepositoryID: "r1", Category: "debug-leftover", PathPattern: "changed.go",
		Reason: "approved test rule", Status: store.LearnedRuleApproved, ProposedBy: "alice",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = lr
	resp, runBody := doJSON(t, http.MethodPost, ts.URL+"/v1/snapshots/s2/runs?workspace=ws1", nil)
	requireStatus(t, resp, 201)
	var createdRun Run
	if err := json.Unmarshal(runBody, &createdRun); err != nil {
		t.Fatal(err)
	}
	if createdRun.PolicySource != "built-in+learned" {
		t.Fatalf("policySource = %q, want built-in+learned", createdRun.PolicySource)
	}
	if createdRun.SuppressedCount != 1 || createdRun.FindingsCount != 0 {
		t.Fatalf("expected 1 suppressed and 0 active findings, got %+v", createdRun)
	}

	// Export agent prompt.
	resp, promptBody := get(t, ts.URL+"/v1/runs/"+createdRun.ID+"/export?format=prompt&workspace=ws1", nil)
	requireStatus(t, resp, 200)
	if !strings.Contains(string(promptBody), "DiffOtter Remediation Brief") {
		t.Fatalf("unexpected prompt export: %s", promptBody)
	}

	// Inbox list includes lightweight ribbon without extra fetches.
	resp, listBody := get(t, ts.URL+"/v1/repos/org/app/pulls?workspace=ws1", nil)
	requireStatus(t, resp, 200)
	var page PullRequestRevisionPage
	if err := json.Unmarshal(listBody, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Revisions) == 0 || page.Revisions[0].Ribbon == nil || len(page.Revisions[0].Ribbon.Files) != 2 {
		t.Fatalf("expected ribbon with 2 files, got %+v", page.Revisions)
	}
}

func TestPublishRunFailClosedAndDualOptInLoopback(t *testing.T) {
	headSHA := "cccccccccccccccccccccccccccccccccccccccc"
	fakeGH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls/5"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number": 5, "state": "open", "draft": false,
				"head": map[string]any{"sha": headSHA, "ref": "feat/x"},
				"base": map[string]any{"sha": "1111111111111111111111111111111111111111", "ref": "main"},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/check-runs"):
			_ = json.NewEncoder(w).Encode(map[string]any{"check_runs": []any{}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/check-runs"):
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": 9001, "name": "DiffOtter", "head_sha": headSHA,
				"status": "completed", "conclusion": "success",
				"html_url": "https://github.com/org/app/runs/9001",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer fakeGH.Close()

	ms := NewMemStore()
	now := time.Now().UTC()
	ms.installations[1] = &store.Installation{
		ID: 1, AccountLogin: "org", AccountType: "Organization", RepositorySelection: "selected",
		Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "write", "checks": "write"},
		AccessState: store.InstallationActive,
	}
	ms.repositories["r1"] = &store.Repository{
		ID: "r1", WorkspaceID: "ws1", InstallationID: 1, ProviderRepository: "101",
		Owner: "org", Name: "app", FullName: "org/app", RepositorySelection: "selected",
		AccessState: store.RepositoryActive, PublishEnabled: false, CreatedAt: now,
	}
	ms.snapshots["s1"] = &store.Snapshot{
		ID: "s1", RepositoryID: "r1", PullRequestNumber: 5, Mode: snapshot.ModeBase,
		Base: "1111111111111111111111111111111111111111", Head: headSHA,
		PatchDigest: "sha256:abc", Complete: true, CreatedAt: now,
	}
	ms.runs["run1"] = &store.Run{
		ID: "run1", SnapshotID: "s1", PolicyRevision: "local-review-v1",
		State: review.StateCompleted, Verdict: review.VerdictClean, CreatedAt: now,
	}

	// Shadow mode server (globalEnabled=false) must ALWAYS return 409.
	shadowSrv := New(ms, WithPublisher(nil, false))
	sMux := http.NewServeMux()
	shadowSrv.Mux(sMux)
	sTS := httptest.NewServer(sMux)
	defer sTS.Close()

	resp, _ := doJSON(t, http.MethodPost, sTS.URL+"/v1/runs/run1/publish?workspace=ws1", map[string]any{
		"mode": "advisory_check", "confirmHeadSha": headSHA, "actor": "alice",
	})
	requireStatus(t, resp, 409)

	// Dual-enabled server still fails 409 while repo.PublishEnabled is false.
	ghClient := &github.Client{
		BaseURL: fakeGH.URL,
		Token:   func(context.Context, int64) (string, error) { return "tok", nil },
	}
	liveSrv := New(ms, WithPublisher(ghClient, true))
	lMux := http.NewServeMux()
	liveSrv.Mux(lMux)
	lTS := httptest.NewServer(lMux)
	defer lTS.Close()

	resp, _ = doJSON(t, http.MethodPost, lTS.URL+"/v1/runs/run1/publish?workspace=ws1", map[string]any{
		"mode": "advisory_check", "confirmHeadSha": headSHA, "actor": "alice",
	})
	requireStatus(t, resp, 409)

	// Toggle repo opt-in via PATCH /v1/repos/org/app, then verify publish succeeds.
	resp, _ = doJSON(t, http.MethodPatch, lTS.URL+"/v1/repos/org/app?workspace=ws1", map[string]any{
		"publishEnabled": true,
	})
	requireStatus(t, resp, 200)

	// Mismatched head SHA still fails closed with 409.
	resp, _ = doJSON(t, http.MethodPost, lTS.URL+"/v1/runs/run1/publish?workspace=ws1", map[string]any{
		"mode": "advisory_check", "confirmHeadSha": "0000000000000000000000000000000000000000", "actor": "alice",
	})
	requireStatus(t, resp, 409)

	// Matching SHA publishes against loopback GitHub fake.
	resp, body := doJSON(t, http.MethodPost, lTS.URL+"/v1/runs/run1/publish?workspace=ws1", map[string]any{
		"mode": "advisory_check", "confirmHeadSha": headSHA, "actor": "alice",
	})
	requireStatus(t, resp, 201)
	var intent PublishIntent
	if err := json.Unmarshal(body, &intent); err != nil {
		t.Fatal(err)
	}
	if intent.State != "published" || intent.ExternalID != "9001" {
		t.Fatalf("unexpected intent = %+v", intent)
	}
}

func TestPublishRunReturns202ForActivePendingClaim(t *testing.T) {
	headSHA := "cccccccccccccccccccccccccccccccccccccccc"
	var requests int
	fakeGH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer fakeGH.Close()
	ms := NewMemStore()
	now := time.Now().UTC()
	ms.installations[1] = &store.Installation{
		ID: 1, AccountLogin: "org", AccountType: "Organization", RepositorySelection: "selected",
		Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "write", "checks": "write"},
		AccessState: store.InstallationActive,
	}
	ms.repositories["r1"] = &store.Repository{
		ID: "r1", WorkspaceID: "ws1", InstallationID: 1, ProviderRepository: "101",
		Owner: "org", Name: "app", FullName: "org/app", RepositorySelection: "selected",
		AccessState: store.RepositoryActive, PublishEnabled: true, CreatedAt: now,
	}
	ms.snapshots["s1"] = &store.Snapshot{
		ID: "s1", RepositoryID: "r1", PullRequestNumber: 5, Mode: snapshot.ModeBase,
		Base: "1111111111111111111111111111111111111111", Head: headSHA,
		PatchDigest: "sha256:abc", Complete: true, CreatedAt: now,
	}
	ms.runs["run1"] = &store.Run{
		ID: "run1", SnapshotID: "s1", PolicyRevision: "local-review-v1",
		State: review.StateCompleted, Verdict: review.VerdictClean, CreatedAt: now,
	}
	claimed, ok, err := ms.ClaimPublishIntent(context.Background(), &store.PublishIntent{
		RunID: "run1", SnapshotID: "s1", HeadSHA: headSHA, Mode: "advisory_check",
		State: store.PublishStatePending, SummaryBody: "existing body", InlineCount: 0,
		Actor: "alice", IdempotencyKey: publish.IdempotencyKey("run1", headSHA, "advisory_check"),
	}, time.Minute)
	if err != nil || !ok || claimed.State != store.PublishStatePending {
		t.Fatalf("seed pending claim = (%+v, %v, %v)", claimed, ok, err)
	}
	ghClient := &github.Client{
		BaseURL: fakeGH.URL,
		Token:   func(context.Context, int64) (string, error) { return "tok", nil },
	}
	srv := New(ms, WithPublisher(ghClient, true))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	resp, body := doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run1/publish?workspace=ws1", map[string]any{
		"mode": "advisory_check", "confirmHeadSha": headSHA, "actor": "alice",
	})
	requireStatus(t, resp, http.StatusAccepted)
	var intent PublishIntent
	if err := json.Unmarshal(body, &intent); err != nil {
		t.Fatal(err)
	}
	if intent.ID != string(claimed.ID) || intent.State != "pending" || requests != 0 {
		t.Fatalf("pending response = %+v requests=%d, want stored pending intent and 0 requests", intent, requests)
	}
}

func TestSetupRedactionPreservationSecurityAndVerify(t *testing.T) {
	// Ensure ambient env vars do not bleed into this test.
	for _, k := range []string{
		"DIFFOTTER_PROVIDER_URL", "DIFFOTTER_PROVIDER_MODEL", "DIFFOTTER_PROVIDER_API_KEY",
		"DIFFOTTER_PROVIDER_FALLBACK_MODELS", "DIFFOTTER_PROVIDER_FALLBACK_URL", "DIFFOTTER_PROVIDER_FALLBACK_API_KEY",
		"DIFFOTTER_GITHUB_APP_ID", "DIFFOTTER_GITHUB_APP_PRIVATE_KEY", "DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE",
		"DIFFOTTER_GITHUB_WEBHOOK_SECRET", "DIFFOTTER_GITHUB_API_URL", "DIFFOTTER_GITHUB_INSTALLATION_ID",
		"DIFFOTTER_DSN", "DIFFOTTER_API_TOKEN", "DIFFOTTER_API_URL",
		"DIFFOTTER_PUBLISH_ENABLED", "DIFFOTTER_AUTO_PUBLISH_MODE",
	} {
		t.Setenv(k, "")
	}
	cfgPath := filepath.Join(t.TempDir(), "op.config.json")
	ms := NewDemoStore()
	srv := New(ms, WithConfigPath(cfgPath), WithAPIToken("setup-tok"), WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	doAuthJSON := func(method, url string, payload any) (*http.Response, []byte) {
		t.Helper()
		var body io.Reader
		if payload != nil {
			b, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			body = strings.NewReader(string(b))
		}
		req, err := http.NewRequest(method, url, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer setup-tok")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp, raw
	}

	// Unauthenticated requests fail closed with 401.
	resp, _ := get(t, ts.URL+"/v1/setup", nil)
	requireStatus(t, resp, 401)
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/admin/retention/prune", map[string]any{"olderThan": "30d", "apply": false})
	requireStatus(t, resp, 401)

	// Reject LFI path in githubAppPrivateKey.
	resp, _ = doAuthJSON(http.MethodPost, ts.URL+"/v1/setup", map[string]any{
		"githubAppPrivateKey": "/etc/passwd",
		"autoPublishMode":     "off",
	})
	requireStatus(t, resp, 400)

	// Reject SSRF metadata URL.
	resp, _ = doAuthJSON(http.MethodPost, ts.URL+"/v1/setup", map[string]any{
		"githubApiBaseUrl": "http://169.254.169.254/latest/meta-data",
		"autoPublishMode":  "off",
	})
	requireStatus(t, resp, 400)

	// Save initial config with secrets and verify redaction on GET.
	resp, _ = doAuthJSON(http.MethodPost, ts.URL+"/v1/setup", map[string]any{
		"providerUrl":         "http://127.0.0.1:11434/v1/chat/completions",
		"providerModel":       "qwen2.5-coder:32b",
		"providerApiKey":      "primary-secret-value",
		"fallbackModels":      []string{"llama3.3:70b"},
		"fallbackProviderUrl": "https://fallback.example.org/v1/chat/completions",
		"githubWebhookSecret": "whsec-initial",
		"dsn":                 "host=127.0.0.1 port=5434 user=diffotter password=supersecret dbname=diffotter sslmode=disable",
		"apiToken":            "api-initial",
		"apiBaseUrl":          "http://127.0.0.1:8080",
		"autoPublishMode":     "off",
	})
	requireStatus(t, resp, 200)
	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config perms = %o, want 0600", info.Mode().Perm())
	}

	resp, body := doAuthJSON(http.MethodGet, ts.URL+"/v1/setup", nil)
	requireStatus(t, resp, 200)
	if strings.Contains(string(body), "primary-secret-value") || strings.Contains(string(body), "supersecret") || strings.Contains(string(body), "whsec-initial") || strings.Contains(string(body), cfgPath) {
		t.Fatalf("GET /v1/setup leaked secret or full server path: %s", body)
	}
	var got SetupConfigResponse
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if !got.ProviderAPIKeySet || !got.GitHubWebhookSecretSet || !got.DSNSet || !got.APITokenSet || got.ConfigFile != "op.config.json" {
		t.Fatalf("unexpected setup response flags/basename: %+v", got)
	}

	// Blank/redacted update preserves existing secrets.
	resp, _ = doAuthJSON(http.MethodPost, ts.URL+"/v1/setup", map[string]any{
		"providerUrl":         "http://127.0.0.1:11434/v1/chat/completions",
		"providerModel":       "qwen2.5-coder:32b",
		"providerApiKey":      configstore.RedactedPlaceholder,
		"fallbackModels":      []string{"llama3.3:70b"},
		"fallbackProviderUrl": "https://fallback.example.org/v1/chat/completions",
		"dsn":                 got.DSN,
		"autoPublishMode":     "off",
	})
	requireStatus(t, resp, 200)
	saved, err := configstore.Read(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ProviderAPIKey != "primary-secret-value" || saved.GitHubWebhookSecret != "whsec-initial" || !strings.Contains(saved.DSN, "supersecret") {
		t.Fatalf("blank/redacted update wiped secrets: %+v", configstore.Redacted(saved))
	}

	// Verify rejects fallback URL on different host without a separate fallback key when primary key is set.
	resp, vBody := doAuthJSON(http.MethodPost, ts.URL+"/v1/setup/verify", nil)
	requireStatus(t, resp, 200)
	var vr setupVerifyResponse
	if err := json.Unmarshal(vBody, &vr); err != nil {
		t.Fatal(err)
	}
	foundProviderFail := false
	for _, c := range vr.Checks {
		if c.Name == "provider" && c.Status == "fail" {
			foundProviderFail = true
		}
	}
	if !foundProviderFail {
		t.Fatalf("expected provider fail for cross-host fallback missing separate key, got %+v", vr)
	}

	// Explicit clearSecrets removes webhook secret and clears fallback URL so provider check passes.
	resp, _ = doAuthJSON(http.MethodPost, ts.URL+"/v1/setup", map[string]any{
		"providerUrl":     "http://127.0.0.1:11434/v1/chat/completions",
		"providerModel":   "qwen2.5-coder:32b",
		"autoPublishMode": "off",
		"clearSecrets":    map[string]bool{"githubWebhookSecret": true, "dsn": true},
	})
	requireStatus(t, resp, 200)
	afterClear, err := configstore.Read(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if afterClear.GitHubWebhookSecret != "" || afterClear.DSN != "" || afterClear.ProviderAPIKey != "primary-secret-value" {
		t.Fatalf("clearSecrets behaved unexpectedly: %+v", configstore.StatusOf(afterClear))
	}
	resp, vBody = doAuthJSON(http.MethodPost, ts.URL+"/v1/setup/verify", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(vBody, &vr); err != nil {
		t.Fatal(err)
	}
	if !vr.Healthy {
		t.Fatalf("expected healthy verify after clearing cross-host fallback and DSN, got %+v", vr)
	}
}

func TestRepoExportDeleteAndRetentionPruneHandlers(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Cross-workspace export denied with 403.
	resp, _ := get(t, ts.URL+"/v1/repos/restricted/secret-core/export?workspace=shadow", nil)
	requireStatus(t, resp, 403)

	// Authorized export succeeds without secrets or raw webhook payloads.
	resp, body := get(t, ts.URL+"/v1/repos/octo/payments-api/export?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	if !strings.Contains(resp.Header.Get("Content-Disposition"), "diffotter-repo-export-octo-payments-api.json") {
		t.Fatalf("unexpected Content-Disposition: %q", resp.Header.Get("Content-Disposition"))
	}
	if strings.Contains(string(body), `"patch"`) {
		t.Fatalf("repo export must not include raw patch payloads")
	}
	var bundle RepoExportBundle
	if err := json.Unmarshal(body, &bundle); err != nil {
		t.Fatal(err)
	}
	if bundle.Repository == nil || bundle.Repository.FullName != "octo/payments-api" || len(bundle.Snapshots) == 0 {
		t.Fatalf("unexpected export bundle: %+v", bundle.Repository)
	}

	// Retention prune: invalid duration 400, MemStore 409.
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/admin/retention/prune", map[string]any{"olderThan": "nope", "apply": false})
	requireStatus(t, resp, 400)
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/admin/retention/prune", map[string]any{"olderThan": "30d", "apply": false})
	requireStatus(t, resp, 409)

	// Repo delete: cross-workspace 403, mismatched confirm 400, exact match 200.
	resp, _ = doJSON(t, http.MethodDelete, ts.URL+"/v1/repos/restricted/secret-core/data?workspace=shadow", map[string]any{"confirmRepo": "restricted/secret-core"})
	requireStatus(t, resp, 403)
	resp, _ = doJSON(t, http.MethodDelete, ts.URL+"/v1/repos/octo/payments-api/data?workspace=shadow", map[string]any{"confirmRepo": "wrong/repo"})
	requireStatus(t, resp, 400)
	resp, body = doJSON(t, http.MethodDelete, ts.URL+"/v1/repos/octo/payments-api/data?workspace=shadow", map[string]any{"confirmRepo": "octo/payments-api"})
	requireStatus(t, resp, 200)
	var delResp RepoDeleteResponse
	if err := json.Unmarshal(body, &delResp); err != nil {
		t.Fatal(err)
	}
	if delResp.SnapshotsDeleted == 0 || delResp.FullName != "octo/payments-api" {
		t.Fatalf("unexpected delete response: %+v", delResp)
	}
}

type fakeReadyStore struct {
	*MemStore
	stats *store.DBStats
	err   error
}

func (f *fakeReadyStore) DBStats(context.Context) (*store.DBStats, error) {
	return f.stats, f.err
}

func TestReadyMetricsSecurityHeadersAndLogger(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithAPIToken("obs-tok"), WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	var logBuf bytes.Buffer
	ts := httptest.NewServer(WithSecurityHeaders(srv.WithMetrics(WithRequestLogger(mux, "json", &logBuf))))
	defer ts.Close()

	// Readyz is unauthenticated and reports ready in demo mode with security headers.
	resp, body := get(t, ts.URL+"/v1/readyz?secret=should-not-log", nil)
	requireStatus(t, resp, 200)
	if !strings.Contains(string(body), `"status":"ready"`) || !strings.Contains(string(body), `"version":"1.0.0"`) {
		t.Fatalf("unexpected readyz body: %s", body)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing security headers: %v", resp.Header)
	}
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Fatalf("unexpected CSP header: %q", csp)
	}
	if strings.Contains(csp, "fonts.googleapis.com") || strings.Contains(csp, "fonts.gstatic.com") || !strings.Contains(csp, "font-src 'self' data:") {
		t.Fatalf("CSP must not allow external font origins: %q", csp)
	}

	// Metrics requires bearer auth when configured.
	resp, _ = get(t, ts.URL+"/v1/metrics", nil)
	requireStatus(t, resp, 401)
	resp, body = get(t, ts.URL+"/v1/metrics", map[string]string{"Authorization": "Bearer obs-tok"})
	requireStatus(t, resp, 200)
	text := string(body)
	if !strings.Contains(text, `diffotter_info{version="1.0.0",mode="demo"} 1`) || !strings.Contains(text, `diffotter_http_requests_total{status_class="2xx"} 1`) || !strings.Contains(text, `diffotter_http_requests_total{status_class="4xx"} 1`) {
		t.Fatalf("unexpected metrics output:\n%s", text)
	}

	// Logger writes valid JSON, suppresses 200 probes by default, and never
	// leaks query strings or bearer tokens.
	logs := logBuf.String()
	if strings.Contains(logs, "should-not-log") || strings.Contains(logs, "obs-tok") {
		t.Fatalf("request log leaked query param or token: %s", logs)
	}
	if strings.Contains(logs, `"path":"/v1/readyz"`) {
		t.Fatalf("expected 200 readyz probe to be suppressed by default: %s", logs)
	}
	if !strings.Contains(logs, `"path":"/v1/metrics"`) {
		t.Fatalf("missing metrics JSON log entry: %s", logs)
	}

	// Readyz returns 503 on pending migrations or DB error without leaking raw errors.
	pendingStore := &fakeReadyStore{MemStore: ms, stats: &store.DBStats{AppliedMigrations: 9, PendingMigrations: 1}}
	pSrv := New(pendingStore, WithMeta(ServerMeta{Mode: "postgres", Version: "1.0.0"}))
	pMux := http.NewServeMux()
	pSrv.Mux(pMux)
	pTS := httptest.NewServer(pMux)
	defer pTS.Close()
	resp, body = get(t, pTS.URL+"/v1/readyz", nil)
	requireStatus(t, resp, 503)
	if !strings.Contains(string(body), "1 migration(s) pending") {
		t.Fatalf("unexpected pending readyz body: %s", body)
	}

	pendingStore.err = errors.New("dial tcp password=secret123")
	resp, body = get(t, pTS.URL+"/v1/readyz", nil)
	requireStatus(t, resp, 503)
	if strings.Contains(string(body), "secret123") {
		t.Fatalf("readyz leaked raw DB error: %s", body)
	}
}
