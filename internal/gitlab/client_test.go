package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const (
	testBaseSHA = "1111111111111111111111111111111111111111"
	testHeadSHA = "2222222222222222222222222222222222222222"
	testNewHead = "3333333333333333333333333333333333333333"
)

func mrResponseJSON(state, headSHA, baseSHA string, draft, overflow bool) string {
	draftJSON := "false"
	if draft {
		draftJSON = "true"
	}
	overflowJSON := "false"
	if overflow {
		overflowJSON = "true"
	}
	return fmt.Sprintf(`{
		"iid": 42,
		"title": "Add feature",
		"description": "Fixes #7",
		"state": %q,
		"draft": %s,
		"work_in_progress": false,
		"web_url": "https://gitlab.com/owner/repo/-/merge_requests/42",
		"source_branch": "feature",
		"target_branch": "main",
		"sha": %q,
		"overflow": %s,
		"author": {"username": "jsmith"},
		"diff_refs": {"base_sha": %q, "head_sha": %q, "start_sha": %q}
	}`, state, draftJSON, headSHA, overflowJSON, baseSHA, headSHA, baseSHA)
}

func TestFetchPull(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/projects/15/merge_requests/42" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("PRIVATE-TOKEN") != "test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
	}))
	defer srv.Close()

	client := &Client{
		BaseURL: srv.URL,
		Token: func(context.Context, int64) (string, error) {
			return "test-token", nil
		},
	}
	pull, err := client.FetchPull(context.Background(), 15, "owner", "repo", 42)
	if err != nil {
		t.Fatalf("FetchPull() error = %v", err)
	}
	if pull.Number != 42 {
		t.Errorf("Number = %d, want 42", pull.Number)
	}
	if pull.State != "open" {
		t.Errorf("State = %q, want %q", pull.State, "open")
	}
	if pull.HeadSHA != testHeadSHA {
		t.Errorf("HeadSHA = %q, want %q", pull.HeadSHA, testHeadSHA)
	}
	if pull.BaseSHA != testBaseSHA {
		t.Errorf("BaseSHA = %q, want %q (from diff_refs)", pull.BaseSHA, testBaseSHA)
	}
	if pull.Draft {
		t.Error("Draft = true, want false")
	}
	if pull.Author != "jsmith" {
		t.Errorf("Author = %q, want %q", pull.Author, "jsmith")
	}
	if pull.HeadRef != "feature" {
		t.Errorf("HeadRef = %q, want %q", pull.HeadRef, "feature")
	}
	if pull.BaseRef != "main" {
		t.Errorf("BaseRef = %q, want %q", pull.BaseRef, "main")
	}
}

func TestFetchPullStateMapping(t *testing.T) {
	cases := []struct {
		gitlabState string
		wantState   string
	}{
		{"opened", "open"},
		{"closed", "closed"},
		{"merged", "closed"},
		{"locked", "closed"},
	}
	for _, tc := range cases {
		t.Run(tc.gitlabState, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, mrResponseJSON(tc.gitlabState, testHeadSHA, testBaseSHA, false, false))
			}))
			defer srv.Close()
			client := &Client{BaseURL: srv.URL}
			pull, err := client.FetchPull(context.Background(), 15, "owner", "repo", 42)
			if err != nil {
				t.Fatalf("FetchPull() error = %v", err)
			}
			if pull.State != tc.wantState {
				t.Errorf("State = %q, want %q", pull.State, tc.wantState)
			}
		})
	}
}

func TestFetchPullDraft(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, true, false))
	}))
	defer srv.Close()
	client := &Client{BaseURL: srv.URL}
	pull, err := client.FetchPull(context.Background(), 15, "owner", "repo", 42)
	if err != nil {
		t.Fatalf("FetchPull() error = %v", err)
	}
	if !pull.Draft {
		t.Error("Draft = false, want true")
	}
}

func TestFetchPullPatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/projects/15/merge_requests/42":
			_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
		case "/projects/15/merge_requests/42/diffs":
			_, _ = fmt.Fprint(w, `[
				{"old_path":"a.go","new_path":"a.go","diff":"@@ -1 +1,2 @@\n one\n+two","new_file":false,"renamed_file":false,"deleted_file":false},
				{"old_path":"b.go","new_path":"b.go","diff":"@@ -1 +1 @@\n-old\n+new","new_file":false,"renamed_file":false,"deleted_file":false}
			]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	patch, err := client.FetchPullPatch(context.Background(), 15, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err != nil {
		t.Fatalf("FetchPullPatch() error = %v", err)
	}
	patchStr := string(patch)
	if !strings.Contains(patchStr, "diff --git a/a.go b/a.go") {
		t.Errorf("patch missing diff --git header for a.go:\n%s", patchStr)
	}
	if !strings.Contains(patchStr, "--- a/a.go") {
		t.Errorf("patch missing --- header for a.go:\n%s", patchStr)
	}
	if !strings.Contains(patchStr, "+++ b/a.go") {
		t.Errorf("patch missing +++ header for a.go:\n%s", patchStr)
	}
	if !strings.Contains(patchStr, "@@ -1 +1,2 @@") {
		t.Errorf("patch missing hunk for a.go:\n%s", patchStr)
	}
	if !strings.Contains(patchStr, "diff --git a/b.go b/b.go") {
		t.Errorf("patch missing diff --git header for b.go:\n%s", patchStr)
	}
}

func TestFetchPullPatchNewFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/projects/15/merge_requests/42":
			_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
		case "/projects/15/merge_requests/42/diffs":
			_, _ = fmt.Fprint(w, `[{"old_path":"new.go","new_path":"new.go","diff":"@@ -0,0 +1 @@\n+package main","new_file":true,"renamed_file":false,"deleted_file":false}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	patch, err := client.FetchPullPatch(context.Background(), 15, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err != nil {
		t.Fatalf("FetchPullPatch() error = %v", err)
	}
	if !strings.Contains(string(patch), "--- /dev/null") {
		t.Errorf("patch missing /dev/null for new file:\n%s", string(patch))
	}
}

func TestFetchPullPatchDeletedFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/projects/15/merge_requests/42":
			_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
		case "/projects/15/merge_requests/42/diffs":
			_, _ = fmt.Fprint(w, `[{"old_path":"old.go","new_path":"old.go","diff":"@@ -1 +0,0 @@\n-package main","new_file":false,"renamed_file":false,"deleted_file":true}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	patch, err := client.FetchPullPatch(context.Background(), 15, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err != nil {
		t.Fatalf("FetchPullPatch() error = %v", err)
	}
	if !strings.Contains(string(patch), "+++ /dev/null") {
		t.Errorf("patch missing /dev/null for deleted file:\n%s", string(patch))
	}
}

func TestFetchPullPatchRenamedFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/projects/15/merge_requests/42":
			_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
		case "/projects/15/merge_requests/42/diffs":
			_, _ = fmt.Fprint(w, `[{"old_path":"old_name.go","new_path":"new_name.go","diff":"","new_file":false,"renamed_file":true,"deleted_file":false}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	patch, err := client.FetchPullPatch(context.Background(), 15, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err != nil {
		t.Fatalf("FetchPullPatch() error = %v", err)
	}
	patchStr := string(patch)
	if !strings.Contains(patchStr, "diff --git a/old_name.go b/new_name.go") {
		t.Errorf("patch missing rename header:\n%s", patchStr)
	}
	if !strings.Contains(patchStr, "--- a/old_name.go") {
		t.Errorf("patch missing old path header:\n%s", patchStr)
	}
	if !strings.Contains(patchStr, "+++ b/new_name.go") {
		t.Errorf("patch missing new path header:\n%s", patchStr)
	}
}

func TestFetchPullPatchCollapsed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/projects/15/merge_requests/42":
			_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
		case "/projects/15/merge_requests/42/diffs":
			_, _ = fmt.Fprint(w, `[{"old_path":"big.go","new_path":"big.go","diff":"","new_file":false,"renamed_file":false,"deleted_file":false,"collapsed":true}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	_, err := client.FetchPullPatch(context.Background(), 15, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err == nil {
		t.Fatal("FetchPullPatch() = nil error, want ErrPatchUnavailable")
	}
	if !strings.Contains(err.Error(), forge.ErrPatchUnavailable.Error()) {
		t.Errorf("error = %v, want wrapping ErrPatchUnavailable", err)
	}
}

func TestFetchPullPatchTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/projects/15/merge_requests/42":
			_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
		case "/projects/15/merge_requests/42/diffs":
			_, _ = fmt.Fprint(w, `[{"old_path":"big.go","new_path":"big.go","diff":"","new_file":false,"renamed_file":false,"deleted_file":false,"too_large":true}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	_, err := client.FetchPullPatch(context.Background(), 15, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err == nil {
		t.Fatal("FetchPullPatch() = nil error, want ErrPatchUnavailable")
	}
	if !strings.Contains(err.Error(), forge.ErrPatchUnavailable.Error()) {
		t.Errorf("error = %v, want wrapping ErrPatchUnavailable", err)
	}
}

func TestFetchPullPatchOverflow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/projects/15/merge_requests/42" {
			_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, true))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	_, err := client.FetchPullPatch(context.Background(), 15, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err == nil {
		t.Fatal("FetchPullPatch() = nil error, want ErrPatchTooLarge")
	}
	if !strings.Contains(err.Error(), forge.ErrPatchTooLarge.Error()) {
		t.Errorf("error = %v, want wrapping ErrPatchTooLarge", err)
	}
}

func TestFetchPullPatchStaleHead(t *testing.T) {
	// The MR head moves between the diff fetch and the verification re-fetch.
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/projects/15/merge_requests/42":
			callCount++
			if callCount <= 1 {
				// Pre-flight: original head.
				_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
			} else {
				// Verification re-fetch: head moved.
				_, _ = fmt.Fprint(w, mrResponseJSON("opened", testNewHead, testBaseSHA, false, false))
			}
		case "/projects/15/merge_requests/42/diffs":
			_, _ = fmt.Fprint(w, `[{"old_path":"a.go","new_path":"a.go","diff":"@@ -1 +1,2 @@\n one\n+two","new_file":false,"renamed_file":false,"deleted_file":false}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	_, err := client.FetchPullPatch(context.Background(), 15, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err == nil {
		t.Fatal("FetchPullPatch() = nil error, want ErrPullChanged")
	}
	if !strings.Contains(err.Error(), forge.ErrPullChanged.Error()) {
		t.Errorf("error = %v, want wrapping ErrPullChanged", err)
	}
}

func TestFetchPullPatchPagination(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/projects/15/merge_requests/42":
			_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
		case "/projects/15/merge_requests/42/diffs":
			page := r.URL.Query().Get("page")
			if page == "1" {
				// First page: 100 items to trigger pagination.
				items := make([]string, 100)
				for i := 0; i < 100; i++ {
					items[i] = fmt.Sprintf(`{"old_path":"f%d.go","new_path":"f%d.go","diff":"@@ -1 +1 @@\n-a\n+b","new_file":false,"renamed_file":false,"deleted_file":false}`, i, i)
				}
				_, _ = fmt.Fprintf(w, "[%s]", strings.Join(items, ","))
			} else {
				// Second page: fewer than 100 items ends pagination.
				_, _ = fmt.Fprint(w, `[{"old_path":"last.go","new_path":"last.go","diff":"@@ -1 +1 @@\n-x\n+y","new_file":false,"renamed_file":false,"deleted_file":false}]`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	patch, err := client.FetchPullPatch(context.Background(), 15, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err != nil {
		t.Fatalf("FetchPullPatch() error = %v", err)
	}
	patchStr := string(patch)
	if !strings.Contains(patchStr, "f0.go") {
		t.Errorf("patch missing first page content")
	}
	if !strings.Contains(patchStr, "f99.go") {
		t.Errorf("patch missing last item of first page")
	}
	if !strings.Contains(patchStr, "last.go") {
		t.Errorf("patch missing second page content")
	}
}

func TestFetchPullPatchExceedsByteCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/projects/15/merge_requests/42":
			_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
		case "/projects/15/merge_requests/42/diffs":
			_, _ = fmt.Fprint(w, `[{"old_path":"a.go","new_path":"a.go","diff":"@@ -1 +1,2 @@\n one\n+two","new_file":false,"renamed_file":false,"deleted_file":false}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL, MaxPatchBytes: 10}
	_, err := client.FetchPullPatch(context.Background(), 15, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err == nil {
		t.Fatal("FetchPullPatch() = nil error, want ErrPatchTooLarge")
	}
	if !strings.Contains(err.Error(), forge.ErrPatchTooLarge.Error()) {
		t.Errorf("error = %v, want wrapping ErrPatchTooLarge", err)
	}
}

func TestFetchIssue(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/projects/15/issues/7" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{
			"iid": 7,
			"title": "Bug report",
			"state": "opened",
			"web_url": "https://gitlab.com/owner/repo/-/issues/7",
			"description": "Something is broken",
			"labels": ["bug", "critical"]
		}`)
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	issue, err := client.FetchIssue(context.Background(), 15, "owner", "repo", 7)
	if err != nil {
		t.Fatalf("FetchIssue() error = %v", err)
	}
	if issue.Number != 7 {
		t.Errorf("Number = %d, want 7", issue.Number)
	}
	if issue.State != "open" {
		t.Errorf("State = %q, want %q", issue.State, "open")
	}
	if len(issue.Labels) != 2 {
		t.Errorf("Labels = %v, want 2 items", issue.Labels)
	}
}

func TestFetchIssueNonPositive(t *testing.T) {
	client := &Client{}
	issue, err := client.FetchIssue(context.Background(), 15, "owner", "repo", 0)
	if err != nil {
		t.Fatalf("FetchIssue() error = %v", err)
	}
	if issue != nil {
		t.Errorf("issue = %v, want nil", issue)
	}
}

func TestReconcileCheckRunDisabled(t *testing.T) {
	client := &Client{}
	_, err := client.ReconcileCheckRun(context.Background(), forge.PublishGate{}, 15, "owner", "repo", 42, "run1", testHeadSHA, "DiffOtter", "title", "summary", "success")
	if err == nil {
		t.Fatal("ReconcileCheckRun() = nil error, want ErrPublishDisabled")
	}
	if !strings.Contains(err.Error(), forge.ErrPublishDisabled.Error()) {
		t.Errorf("error = %v, want wrapping ErrPublishDisabled", err)
	}
}

func TestReconcilePullReviewDisabled(t *testing.T) {
	client := &Client{}
	_, err := client.ReconcilePullReview(context.Background(), forge.PublishGate{}, 15, "owner", "repo", 42, "run1", testHeadSHA, "body", nil)
	if err == nil {
		t.Fatal("ReconcilePullReview() = nil error, want ErrPublishDisabled")
	}
	if !strings.Contains(err.Error(), forge.ErrPublishDisabled.Error()) {
		t.Errorf("error = %v, want wrapping ErrPublishDisabled", err)
	}
}

func TestClientSelfManagedBaseURL(t *testing.T) {
	// Self-managed GitLab uses a custom base URL with a path prefix.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/15/merge_requests/42" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/api/v4"}
	pull, err := client.FetchPull(context.Background(), 15, "owner", "repo", 42)
	if err != nil {
		t.Fatalf("FetchPull() with self-managed base URL error = %v", err)
	}
	if pull.HeadSHA != testHeadSHA {
		t.Errorf("HeadSHA = %q, want %q", pull.HeadSHA, testHeadSHA)
	}
}

func TestClientRetryOnTransientError(t *testing.T) {
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount <= 2 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	pull, err := client.FetchPull(context.Background(), 15, "owner", "repo", 42)
	if err != nil {
		t.Fatalf("FetchPull() error = %v after retries", err)
	}
	if pull.HeadSHA != testHeadSHA {
		t.Errorf("HeadSHA = %q, want %q", pull.HeadSHA, testHeadSHA)
	}
	if callCount != 3 {
		t.Errorf("callCount = %d, want 3 (2 retries + success)", callCount)
	}
}

func TestFetchPullPatchDetailedGeneratedAndHTMLRejection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/projects/15/merge_requests/42":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
		case strings.HasPrefix(r.URL.Path, "/projects/15/merge_requests/42/diffs"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `[
				{"old_path":"a.go","new_path":"a.go","diff":"@@ -1 +1 @@\n-old\n+new\n"},
				{"old_path":"gen.pb.go","new_path":"gen.pb.go","diff":"","generated_file":true,"collapsed":true},
				{"old_path":"big.txt","new_path":"big.txt","diff":"","too_large":true}
			]`)
		case r.URL.Path == "/projects/15/merge_requests/99":
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, "<html>login</html>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	res, err := client.FetchPullPatchDetailed(context.Background(), 15, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err != nil {
		t.Fatalf("FetchPullPatchDetailed error = %v", err)
	}
	if !res.Complete || len(res.Missing) != 0 || len(res.Skipped) != 2 {
		t.Fatalf("unexpected result: complete=%v missing=%+v skipped=%+v", res.Complete, res.Missing, res.Skipped)
	}
	if res.Skipped[0].Reason != forge.PatchReasonGenerated || res.Skipped[1].Reason != forge.PatchReasonTooLarge {
		t.Fatalf("unexpected skip reasons: %+v", res.Skipped)
	}
	if !strings.Contains(string(res.Patch), "diff --git a/a.go b/a.go") {
		t.Fatalf("expected normal file diff preserved, got %q", string(res.Patch))
	}

	// HTML login page on HTTP 200 fails closed as ErrMalformedResponse.
	if _, err := client.FetchPull(context.Background(), 15, "owner", "repo", 99); err == nil || !strings.Contains(err.Error(), forge.ErrMalformedResponse.Error()) {
		t.Fatalf("expected ErrMalformedResponse on HTML login page, got %v", err)
	}
}

func TestFetchPullPatchDetailedMissingNonGeneratedIsIncomplete(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/projects/15/merge_requests/42" {
			_, _ = fmt.Fprint(w, mrResponseJSON("opened", testHeadSHA, testBaseSHA, false, false))
			return
		}
		_, _ = fmt.Fprint(w, `[{"old_path":"x.go","new_path":"x.go","diff":""}]`)
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	res, err := client.FetchPullPatchDetailed(context.Background(), 15, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Complete || len(res.Missing) != 1 || res.Missing[0].Reason != forge.PatchReasonUnavailable {
		t.Fatalf("expected incomplete with unavailable missing entry, got %+v", res)
	}
}
