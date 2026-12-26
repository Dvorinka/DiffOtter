package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestWorkerAutoFixPRFilesAtomicIdempotentFixPull(t *testing.T) {
	pgStore, _ := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	installID := int64(910000 + nano%100000)
	repoID := int64(710000 + nano%100000)
	const headSHA = "2222222222222222222222222222222222222222"
	const baseSHA = "1111111111111111111111111111111111111111"
	const headContent = "package main\n\tdebugger;\n\tdebugger;\n"
	var (
		mu            sync.Mutex
		posts         []map[string]any
		putBodies     []map[string]any
		pullOpen      = false
		branchContent = headContent
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/7":
			_, _ = fmt.Fprintf(w, `{"number":7,"state":"open","draft":false,"head":{"sha":%q,"ref":"feature"},"base":{"sha":%q}}`, headSHA, baseSHA)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls":
			if pullOpen {
				_, _ = w.Write([]byte(`[{"number":42,"html_url":"https://github.com/octo/example/pull/42"}]`))
			} else {
				_, _ = w.Write([]byte(`[]`))
			}
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/git/refs":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"ref":"refs/heads/fix"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/contents/app.go":
			ref := r.URL.Query().Get("ref")
			content := headContent
			if ref != headSHA && strings.HasPrefix(ref, "diffotter/fix-") {
				content = branchContent
			}
			if strings.Contains(r.Header.Get("Accept"), "raw") {
				_, _ = w.Write([]byte(content))
				return
			}
			enc := base64.StdEncoding.EncodeToString([]byte(content))
			_, _ = fmt.Fprintf(w, `{"sha":"blob1","encoding":"base64","content":%q}`, enc)
		case r.Method == http.MethodPut && r.URL.Path == "/repos/octo/example/contents/app.go":
			var putBody map[string]any
			_ = json.NewDecoder(r.Body).Decode(&putBody)
			putBodies = append(putBodies, putBody)
			if enc, ok := putBody["content"].(string); ok {
				if decoded, err := base64.StdEncoding.DecodeString(enc); err == nil {
					branchContent = string(decoded)
				}
			}
			_, _ = w.Write([]byte(`{"content":{"sha":"blob2"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/pulls":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			posts = append(posts, body)
			pullOpen = true
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"number":42,"html_url":"https://github.com/octo/example/pull/42"}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ws := &store.Workspace{Name: "fixpr-" + fmt.Sprint(nano)}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	inst := &store.Installation{
		ID: installID, AccountLogin: "octo", AccountType: "Organization",
		RepositorySelection: "selected", AccessState: store.InstallationActive,
		Permissions: map[string]string{"metadata": "read", "contents": "write", "pull_requests": "write"},
	}
	if err := pgStore.UpsertInstallation(ctx, inst); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: installID,
		ProviderRepository: store.ID(fmt.Sprintf("%d", repoID)),
		Owner:              "octo", Name: "example", FullName: "octo/example",
		RepositorySelection: "selected", AccessState: store.RepositoryActive, PublishEnabled: true,
	}
	if _, err := pgStore.UpsertRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	snap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 7, Mode: "base",
		Base: baseSHA, Head: headSHA, HeadRef: "feature", PRURL: "https://github.com/octo/example/pull/7",
		PRTitle: "add handler", PatchDigest: "sha256:test", Patch: []byte("diff"), Complete: true,
	}
	if err := pgStore.CreateSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	run := &store.Run{SnapshotID: snap.ID, PolicyRevision: "built-in", PolicySource: "built-in", State: review.StateCompleted, Verdict: review.VerdictClean}
	if err := pgStore.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	ghClient := &github.Client{BaseURL: srv.URL, Token: func(context.Context, int64) (string, error) { return "tok", nil }}
	worker := &postgresWorker{
		store: pgStore, forge: ghClient, policySource: "built-in",
		publishGloballyEnabled: true, autoPublishMode: "off", autoFixPR: true,
		dashboardURL: "https://diffotter.example/",
	}
	diffFirst := "--- a/app.go\n+++ b/app.go\n@@ -1,2 +1,1 @@\n package main\n-\tdebugger;\n"
	diffSecond := "--- a/app.go\n+++ b/app.go\n@@ -2,2 +2,1 @@\n \tdebugger;\n-\tdebugger;\n"
	diffConflict := "--- a/app.go\n+++ b/app.go\n@@ -1,2 +1,2 @@\n package main\n-\tdebugger;\n+\tprintln(\"conflict\")\n"
	findings := []*store.Finding{
		{
			ID: "f1", Severity: review.SeverityWarning, Category: "debug-leftover",
			Suggestions: []review.Suggestion{{
				Title: "Remove first debugger statement", Path: "app.go", Side: review.SideNew, StartLine: 2, EndLine: 2, Diff: diffFirst,
			}},
		},
		{
			ID: "f2", Severity: review.SeverityWarning, Category: "debug-leftover",
			Suggestions: []review.Suggestion{{
				Title: "Remove second debugger statement", Path: "app.go", Side: review.SideNew, StartLine: 3, EndLine: 3, Diff: diffSecond,
			}},
		},
		{
			ID: "f3", Severity: review.SeverityWarning, Category: "debug-leftover",
			Suggestions: []review.Suggestion{{
				Title: "Z conflicting debugger replacement", Path: "app.go", Side: review.SideNew, StartLine: 2, EndLine: 2, Diff: diffConflict,
			}},
		},
	}

	note := worker.runAutoFixPR(ctx, repo, snap, run, findings)
	if !strings.Contains(note, "fix_pr=published:https://github.com/octo/example/pull/42") {
		t.Fatalf("note = %q", note)
	}
	if len(posts) != 1 || len(putBodies) != 1 {
		t.Fatalf("posts=%d puts=%d, want 1/1", len(posts), len(putBodies))
	}
	title, _ := posts[0]["title"].(string)
	body, _ := posts[0]["body"].(string)
	for _, want := range []string{
		"2 deterministic fix(es) on #7",
		"https://github.com/octo/example/pull/7",
		"Review details (sign-in required): https://diffotter.example",
		"## Applied",
		"`app.go:2` Remove first debugger statement",
		"`app.go:3` Remove second debugger statement",
		"## Conflicts",
		"Z conflicting debugger replacement (`app.go`): conflicts with another suggestion near line 2",
		"never merges",
	} {
		if !strings.Contains(title+"\n"+body, want) {
			t.Fatalf("PR title/body missing %q:\ntitle: %s\nbody:\n%s", want, title, body)
		}
	}
	if title != "fix: apply 2 DiffOtter suggestion(s) for #7" {
		t.Fatalf("post title = %q", title)
	}
	if posts[0]["base"] != "feature" || posts[0]["head"] != fixBranchName(7, run.ID) {
		t.Fatalf("post refs = %v", posts[0])
	}
	puts, _ := putBodies[0]["content"].(string)
	decoded, _ := base64.StdEncoding.DecodeString(puts)
	if string(decoded) != "package main\n" {
		t.Fatalf("committed content = %q, want both debugger lines removed", decoded)
	}

	intents, err := pgStore.ListPublishIntents(ctx, run.ID)
	if err != nil || len(intents) != 1 {
		t.Fatalf("publish intents = %+v err=%v, want 1 fix_pr intent", intents, err)
	}
	pi := intents[0]
	if pi.Mode != "fix_pr" || pi.State != store.PublishStatePublished || pi.ExternalID != "42" ||
		pi.ExternalURL != "https://github.com/octo/example/pull/42" || pi.IdempotencyKey == "" {
		t.Fatalf("fix_pr intent = %+v", pi)
	}

	// Replay: durable intent reconciles without another forge write.
	again := worker.runAutoFixPR(ctx, repo, snap, run, findings)
	if !strings.Contains(again, "fix_pr=reconciled:https://github.com/octo/example/pull/42") {
		t.Fatalf("replay note = %q", again)
	}
	if len(posts) != 1 || len(putBodies) != 1 {
		t.Fatalf("replay wrote to forge: posts=%d puts=%d", len(posts), len(putBodies))
	}
	intents, err = pgStore.ListPublishIntents(ctx, run.ID)
	if err != nil || len(intents) != 1 {
		t.Fatalf("replay intents = %+v err=%v, want still 1", intents, err)
	}
}

func TestWorkerAutoFixPRIndependentOfAutoPublishAndFailureStaysCompleted(t *testing.T) {
	pgStore, _ := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	installID := int64(920000 + nano%100000)
	repoID := int64(720000 + nano%100000)
	const headSHA = "3333333333333333333333333333333333333333"
	const baseSHA = "1111111111111111111111111111111111111111"
	const headContent = "package main\n\tdebugger;\n"
	var (
		mu            sync.Mutex
		branchContent = map[string]string{}
		failPRCreate  atomic.Bool
		createdPRs    int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/octo/example/pulls/"):
			_, _ = fmt.Fprintf(w, `{"number":7,"state":"open","draft":false,"head":{"sha":%q,"ref":"feature"},"base":{"sha":%q}}`, headSHA, baseSHA)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/git/refs":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"ref":"refs/heads/fix"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/contents/app.go":
			ref := r.URL.Query().Get("ref")
			content := headContent
			if strings.HasPrefix(ref, "diffotter/fix-") {
				if saved, ok := branchContent[ref]; ok {
					content = saved
				}
			}
			if strings.Contains(r.Header.Get("Accept"), "raw") {
				_, _ = w.Write([]byte(content))
				return
			}
			enc := base64.StdEncoding.EncodeToString([]byte(content))
			_, _ = fmt.Fprintf(w, `{"sha":"blob1","encoding":"base64","content":%q}`, enc)
		case r.Method == http.MethodPut && r.URL.Path == "/repos/octo/example/contents/app.go":
			var putBody map[string]any
			_ = json.NewDecoder(r.Body).Decode(&putBody)
			branch, _ := putBody["branch"].(string)
			enc, _ := putBody["content"].(string)
			if decoded, err := base64.StdEncoding.DecodeString(enc); err == nil {
				branchContent[branch] = string(decoded)
			}
			_, _ = w.Write([]byte(`{"content":{"sha":"blob2"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/pulls":
			if failPRCreate.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			createdPRs++
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"number":%d,"html_url":"https://github.com/octo/example/pull/%d"}`, 90+createdPRs, 90+createdPRs)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ws := &store.Workspace{Name: "fixpr-ind-" + fmt.Sprint(nano)}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	inst := &store.Installation{
		ID: installID, AccountLogin: "octo", AccountType: "Organization",
		RepositorySelection: "selected", AccessState: store.InstallationActive,
		Permissions: map[string]string{"metadata": "read", "contents": "write", "pull_requests": "write"},
	}
	if err := pgStore.UpsertInstallation(ctx, inst); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: installID,
		ProviderRepository: store.ID(fmt.Sprintf("%d", repoID)),
		Owner:              "octo", Name: "example", FullName: "octo/example",
		RepositorySelection: "selected", AccessState: store.RepositoryActive, PublishEnabled: true,
	}
	if _, err := pgStore.UpsertRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	patchBytes := []byte("diff --git a/app.go b/app.go\n--- a/app.go\n+++ b/app.go\n@@ -1,1 +1,2 @@\n package main\n+\tdebugger;\n")
	makeSnapshot := func(pr int64) (*store.Snapshot, *store.Run) {
		snap := &store.Snapshot{
			RepositoryID: repo.ID, PullRequestNumber: pr, Mode: "base",
			Base: baseSHA, Head: headSHA, HeadRef: "feature", PRURL: fmt.Sprintf("https://github.com/octo/example/pull/%d", pr),
			PRTitle: "add handler", PatchDigest: "sha256:test", Patch: patchBytes, Complete: true,
		}
		if err := pgStore.CreateSnapshot(ctx, snap); err != nil {
			t.Fatal(err)
		}
		run := &store.Run{SnapshotID: snap.ID, PolicyRevision: "built-in", PolicySource: "built-in", State: review.StatePending, Verdict: review.VerdictUnknown}
		if err := pgStore.CreateRun(ctx, run); err != nil {
			t.Fatal(err)
		}
		return snap, run
	}
	ghClient := &github.Client{BaseURL: srv.URL, Token: func(context.Context, int64) (string, error) { return "tok", nil }}
	worker := &postgresWorker{
		store: pgStore, forge: ghClient, policySource: "built-in",
		publishGloballyEnabled: true, autoPublishMode: "off", autoFixPR: true,
	}

	// Success path: fix PR is created even when auto-publish mode is off.
	snap1, run1 := makeSnapshot(7)
	suffix, completed, err := worker.executePendingRun(ctx, repo, inst, snap1, run1)
	if err != nil || !completed {
		t.Fatalf("executePendingRun success: completed=%v err=%v", completed, err)
	}
	if !strings.Contains(suffix, "outcome=completed/") || !strings.Contains(suffix, "fix_pr=published:https://github.com/octo/example/pull/91") {
		t.Fatalf("suffix = %q, want completed outcome and fix_pr published", suffix)
	}
	if strings.Contains(suffix, "publish=") {
		t.Fatalf("auto-publish ran while mode is off: %q", suffix)
	}
	run1Stored, err := pgStore.GetRun(ctx, run1.ID)
	if err != nil || run1Stored.State != review.StateCompleted {
		t.Fatalf("run1 state=%q err=%v, want completed", run1Stored.State, err)
	}
	intents1, err := pgStore.ListPublishIntents(ctx, run1.ID)
	if err != nil || len(intents1) != 1 || intents1[0].Mode != "fix_pr" || intents1[0].State != store.PublishStatePublished {
		t.Fatalf("run1 intents = %+v err=%v", intents1, err)
	}
	if created := branchContent[fixBranchName(7, run1.ID)]; created != "package main\n" {
		t.Fatalf("branch content = %q", created)
	}

	// Failure path: a fix PR write failure records the intent and a delivery
	// note but leaves the review run completed.
	failPRCreate.Store(true)
	snap2, run2 := makeSnapshot(8)
	suffix, completed, err = worker.executePendingRun(ctx, repo, inst, snap2, run2)
	if err != nil || !completed {
		t.Fatalf("executePendingRun failure: completed=%v err=%v (fix failure must not fail review)", completed, err)
	}
	if !strings.Contains(suffix, "outcome=completed/") || !strings.Contains(suffix, "fix_pr_err=") {
		t.Fatalf("failure suffix = %q", suffix)
	}
	run2Stored, err := pgStore.GetRun(ctx, run2.ID)
	if err != nil || run2Stored.State != review.StateCompleted {
		t.Fatalf("run2 state=%q err=%v, want completed", run2Stored.State, err)
	}
	intents2, err := pgStore.ListPublishIntents(ctx, run2.ID)
	if err != nil || len(intents2) != 1 || intents2[0].Mode != "fix_pr" || intents2[0].State != store.PublishStateUnknown {
		t.Fatalf("run2 intents = %+v err=%v, want unknown fix_pr intent", intents2, err)
	}

	// Shadow path: a repository without publish opt-in makes no fix PR write
	// and does not gain forced suggestions from the auto-fix toggle.
	shadowRepo := *repo
	shadowRepo.PublishEnabled = false
	shadowSnap, shadowRun := makeSnapshot(9)
	suffix, completed, err = worker.executePendingRun(ctx, &shadowRepo, inst, shadowSnap, shadowRun)
	if err != nil || !completed {
		t.Fatalf("shadow executePendingRun: completed=%v err=%v", completed, err)
	}
	if strings.Contains(suffix, "fix_pr=") || strings.Contains(suffix, "fix_pr_err=") {
		t.Fatalf("shadow repo attempted fix PR: %q", suffix)
	}
	shadowFindings, err := pgStore.ListFindings(ctx, shadowRun.ID)
	if err != nil || len(shadowFindings) == 0 {
		t.Fatalf("shadow findings err=%v len=%d", err, len(shadowFindings))
	}
	for _, f := range shadowFindings {
		if len(f.Suggestions) != 0 {
			t.Fatalf("shadow repo without publish opt-in got forced suggestions: %+v", f.Suggestions)
		}
	}
	shadowIntents, err := pgStore.ListPublishIntents(ctx, shadowRun.ID)
	if err != nil || len(shadowIntents) != 0 {
		t.Fatalf("shadow repo intents = %+v err=%v, want none", shadowIntents, err)
	}
}
