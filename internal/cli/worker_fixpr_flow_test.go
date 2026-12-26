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
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/fixpr"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestWorkerAutoFixPRFilesIdempotentFixPull(t *testing.T) {
	pgStore, _ := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	installID := int64(910000 + nano%100000)
	repoID := int64(710000 + nano%100000)
	const headSHA = "2222222222222222222222222222222222222222"
	const baseSHA = "1111111111111111111111111111111111111111"
	var (
		mu            sync.Mutex
		posts         []map[string]any
		putBody       map[string]any
		pullOpen      = false
		branchContent = "package main\n\tdebugger;\n"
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
			content := "package main\n\tdebugger;\n"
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
			_ = json.NewDecoder(r.Body).Decode(&putBody)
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
		publishGloballyEnabled: true, autoPublishMode: "both", autoFixPR: true,
		dashboardURL: "https://diffotter.example/",
	}
	findings := []*store.Finding{{
		ID: "f1", Severity: review.SeverityWarning, Category: "debug-leftover",
		Suggestions: []review.Suggestion{{
			Title: "Remove debugger statement", Path: "app.go", Side: review.SideNew, StartLine: 2, EndLine: 2,
			Diff: "--- a/app.go\n+++ b/app.go\n@@ -1,2 +1,1 @@\n package main\n-\tdebugger;\n",
		}},
	}}

	file, err := ghClient.FetchFileAtRef(ctx, installID, "octo", "example", "app.go", headSHA, 1<<20)
	if err != nil {
		t.Fatalf("fetch file at head: %v", err)
	}
	if _, err := fixpr.Apply(file.Content, findings[0].Suggestions[0].Diff); err != nil {
		t.Fatalf("apply suggestion to %q: %v", file.Content, err)
	}
	note := worker.runAutoFixPR(ctx, repo, snap, run, findings)
	if !strings.Contains(note, "fix_pr=published:https://github.com/octo/example/pull/42") {
		t.Fatalf("note = %q", note)
	}
	if len(posts) != 1 {
		t.Fatalf("posts = %d", len(posts))
	}
	title, _ := posts[0]["title"].(string)
	body, _ := posts[0]["body"].(string)
	if title != "fix: apply 1 DiffOtter suggestion(s) for #7" || !strings.Contains(body, "https://github.com/octo/example/pull/7") || !strings.Contains(body, "https://diffotter.example") {
		t.Fatalf("post title=%q body=%q", title, body)
	}
	if posts[0]["base"] != "feature" || posts[0]["head"] != fixBranchName(7, run.ID) {
		t.Fatalf("post refs = %v", posts[0])
	}
	if puts, _ := putBody["content"].(string); puts != "" {
		decoded, _ := base64.StdEncoding.DecodeString(puts)
		if string(decoded) != "package main\n" {
			t.Fatalf("committed content = %q", decoded)
		}
	} else {
		t.Fatal("missing PUT content")
	}

	// Replay: existing open fix PR is reconciled, never duplicated.
	again := worker.runAutoFixPR(ctx, repo, snap, run, findings)
	if !strings.Contains(again, "fix_pr=reconciled:https://github.com/octo/example/pull/42") {
		t.Fatalf("replay note = %q", again)
	}
	if len(posts) != 1 {
		t.Fatalf("replay created duplicate PRs: %d", len(posts))
	}
}
