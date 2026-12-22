package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestGzipMiddlewareAndConstantTimeAuth(t *testing.T) {
	t.Setenv("DIFFOTTER_API_TOKEN", "super-secret-tok")
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "0.8.0", Workspace: "shadow"}))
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

	srv := New(ms, WithMeta(ServerMeta{Mode: "postgres", Workspace: "ws1", Version: "0.8.0"}))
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
