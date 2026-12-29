package forgejo

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

func prResponseJSON(state, headSHA, baseSHA string, draft bool) string {
	draftJSON := "false"
	if draft {
		draftJSON = "true"
	}
	return fmt.Sprintf(`{
		"number": 42,
		"title": "Add feature",
		"body": "Fixes #7",
		"state": %q,
		"draft": %s,
		"html_url": "https://forgejo.example.com/owner/repo/pulls/42",
		"merge_base": %q,
		"user": {"login": "alice"},
		"head": {"sha": %q, "ref": "feature"},
		"base": {"sha": %q, "ref": "main"}
	}`, state, draftJSON, baseSHA, headSHA, baseSHA)
}

func TestFetchPull(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/repos/owner/repo/pulls/42" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "token test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, prResponseJSON("open", testHeadSHA, testBaseSHA, false))
	}))
	defer srv.Close()

	client := &Client{
		BaseURL: srv.URL + "/api/v1",
		Token: func(context.Context, int64) (string, error) {
			return "test-token", nil
		},
	}
	pull, err := client.FetchPull(context.Background(), 99, "owner", "repo", 42)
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
		t.Errorf("BaseSHA = %q, want %q", pull.BaseSHA, testBaseSHA)
	}
	if pull.Draft {
		t.Error("Draft = true, want false")
	}
	if pull.Author != "alice" {
		t.Errorf("Author = %q, want %q", pull.Author, "alice")
	}
	if pull.HeadRef != "feature" {
		t.Errorf("HeadRef = %q, want %q", pull.HeadRef, "feature")
	}
	if pull.BaseRef != "main" {
		t.Errorf("BaseRef = %q, want %q", pull.BaseRef, "main")
	}
}

func TestFetchPullClosedState(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, prResponseJSON("closed", testHeadSHA, testBaseSHA, false))
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/api/v1"}
	pull, err := client.FetchPull(context.Background(), 99, "owner", "repo", 42)
	if err != nil {
		t.Fatalf("FetchPull() error = %v", err)
	}
	if pull.State != "closed" {
		t.Errorf("State = %q, want %q", pull.State, "closed")
	}
}

func TestFetchPullInvalidState(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, prResponseJSON("merged", testHeadSHA, testBaseSHA, false))
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/api/v1"}
	if _, err := client.FetchPull(context.Background(), 99, "owner", "repo", 42); err == nil {
		t.Fatal("FetchPull() expected error for invalid state")
	}
}

func TestFetchPullMissingHeadSHA(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"number":42,"state":"open","head":{"sha":"","ref":"feature"},"base":{"sha":"`+testBaseSHA+`","ref":"main"}}`)
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/api/v1"}
	if _, err := client.FetchPull(context.Background(), 99, "owner", "repo", 42); err == nil {
		t.Fatal("FetchPull() expected error for missing head SHA")
	}
}

func TestFetchPullRetryOnTransientError(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		n := attempts
		mu.Unlock()
		if n < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, prResponseJSON("open", testHeadSHA, testBaseSHA, false))
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/api/v1"}
	pull, err := client.FetchPull(context.Background(), 99, "owner", "repo", 42)
	if err != nil {
		t.Fatalf("FetchPull() error = %v", err)
	}
	if pull.HeadSHA != testHeadSHA {
		t.Errorf("HeadSHA = %q, want %q", pull.HeadSHA, testHeadSHA)
	}
	mu.Lock()
	if attempts != 3 {
		t.Errorf("attempts = %d, want 3", attempts)
	}
	mu.Unlock()
}

func TestFetchPullPermanentError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/api/v1"}
	_, err := client.FetchPull(context.Background(), 99, "owner", "repo", 42)
	if err == nil {
		t.Fatal("FetchPull() expected error for 404")
	}
	if code, ok := forge.StatusCode(err); !ok || code != http.StatusNotFound {
		t.Errorf("StatusCode = %d, %v; want 404, true", code, ok)
	}
}

func TestFetchIssue(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/repos/owner/repo/issues/7" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{
			"number": 7,
			"title": "Bug report",
			"state": "open",
			"html_url": "https://forgejo.example.com/owner/repo/issues/7",
			"body": "Something is broken",
			"labels": [{"name": "bug"}, {"name": "urgent"}]
		}`)
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/api/v1"}
	issue, err := client.FetchIssue(context.Background(), 99, "owner", "repo", 7)
	if err != nil {
		t.Fatalf("FetchIssue() error = %v", err)
	}
	if issue == nil {
		t.Fatal("FetchIssue() returned nil")
	}
	if issue.Number != 7 {
		t.Errorf("Number = %d, want 7", issue.Number)
	}
	if issue.State != "open" {
		t.Errorf("State = %q, want %q", issue.State, "open")
	}
	if len(issue.Labels) != 2 {
		t.Errorf("Labels = %d, want 2", len(issue.Labels))
	}
}

func TestFetchIssueIsPullRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"number":7,"title":"PR","state":"open","pull_request":{"html_url":"https://example.com/pr/7"}}`)
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/api/v1"}
	issue, err := client.FetchIssue(context.Background(), 99, "owner", "repo", 7)
	if err != nil {
		t.Fatalf("FetchIssue() error = %v", err)
	}
	if issue != nil {
		t.Error("FetchIssue() should return nil for a pull request")
	}
}

func TestFetchPullPatchSuccess(t *testing.T) {
	testDiff := "diff --git a/file.txt b/file.txt\n--- a/file.txt\n+++ b/file.txt\n@@ -1 +1 @@\n-old\n+new\n"
	var mu sync.Mutex
	filesPages := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/pulls/42/files"):
			mu.Lock()
			filesPages++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `[{"filename":"file.txt","status":"modified","additions":1,"deletions":1}]`)
		case strings.HasSuffix(r.URL.Path, "/pulls/42.diff"):
			w.Header().Set("Content-Type", "text/plain")
			_, _ = fmt.Fprint(w, testDiff)
		case strings.HasSuffix(r.URL.Path, "/pulls/42"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, prResponseJSON("open", testHeadSHA, testBaseSHA, false))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/api/v1"}
	patch, err := client.FetchPullPatch(context.Background(), 99, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err != nil {
		t.Fatalf("FetchPullPatch() error = %v", err)
	}
	if string(patch) != testDiff {
		t.Errorf("patch = %q, want %q", string(patch), testDiff)
	}
}

func TestFetchPullPatchStaleHead(t *testing.T) {
	testDiff := "diff --git a/file.txt b/file.txt\n--- a/file.txt\n+++ b/file.txt\n@@ -1 +1 @@\n-old\n+new\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/pulls/42/files"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `[{"filename":"file.txt","status":"modified"}]`)
		case strings.HasSuffix(r.URL.Path, "/pulls/42.diff"):
			w.Header().Set("Content-Type", "text/plain")
			_, _ = fmt.Fprint(w, testDiff)
		case strings.HasSuffix(r.URL.Path, "/pulls/42"):
			// The PR head has moved to testNewHead; the caller expects testHeadSHA.
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, prResponseJSON("open", testNewHead, testBaseSHA, false))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/api/v1"}
	_, err := client.FetchPullPatch(context.Background(), 99, "owner", "repo", 42, testBaseSHA, testHeadSHA)
	if err != forge.ErrPullChanged {
		t.Fatalf("FetchPullPatch() error = %v, want %v", err, forge.ErrPullChanged)
	}
}

func TestFetchPullPatchTooLarge(t *testing.T) {
	largeDiff := strings.Repeat("x", 200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/pulls/42/files"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `[{"filename":"file.txt","status":"modified"}]`)
		case strings.HasSuffix(r.URL.Path, "/pulls/42.diff"):
			w.Header().Set("Content-Type", "text/plain")
			_, _ = fmt.Fprint(w, largeDiff)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/api/v1", MaxPatchBytes: 100}
	_, err := client.FetchPullPatch(context.Background(), 99, "owner", "repo", 42, "", "")
	if err != forge.ErrPatchTooLarge {
		t.Fatalf("FetchPullPatch() error = %v, want %v", err, forge.ErrPatchTooLarge)
	}
}

func TestFetchPullPatchEmptyDiffWithFiles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/pulls/42/files"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `[{"filename":"file.txt","status":"modified"}]`)
		case strings.HasSuffix(r.URL.Path, "/pulls/42.diff"):
			w.Header().Set("Content-Type", "text/plain")
			_, _ = fmt.Fprint(w, "")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/api/v1"}
	_, err := client.FetchPullPatch(context.Background(), 99, "owner", "repo", 42, "", "")
	if err == nil {
		t.Fatal("FetchPullPatch() expected error for empty diff with files")
	}
}

func TestFetchPullPatchFilesPagination(t *testing.T) {
	testDiff := "diff --git a/f.txt b/f.txt\n--- a/f.txt\n+++ b/f.txt\n@@ -1 +1 @@\n-a\n+b\n"
	var mu sync.Mutex
	pages := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/pulls/42/files"):
			page := r.URL.Query().Get("page")
			mu.Lock()
			pages[page]++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if page == "1" {
				// Return 50 items to trigger page 2.
				items := make([]string, 50)
				for i := range items {
					items[i] = fmt.Sprintf(`{"filename":"f%d.txt","status":"modified"}`, i)
				}
				_, _ = fmt.Fprint(w, "["+strings.Join(items, ",")+"]")
			} else {
				_, _ = fmt.Fprint(w, `[{"filename":"last.txt","status":"modified"}]`)
			}
		case strings.HasSuffix(r.URL.Path, "/pulls/42.diff"):
			w.Header().Set("Content-Type", "text/plain")
			_, _ = fmt.Fprint(w, testDiff)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/api/v1"}
	_, err := client.FetchPullPatch(context.Background(), 99, "owner", "repo", 42, "", "")
	if err != nil {
		t.Fatalf("FetchPullPatch() error = %v", err)
	}
	mu.Lock()
	if pages["1"] != 1 || pages["2"] != 1 {
		t.Errorf("pages = %v, want page 1 and 2 each requested once", pages)
	}
	mu.Unlock()
}

func TestReconcileCheckRunPublishDisabled(t *testing.T) {
	client := &Client{}
	_, err := client.ReconcileCheckRun(context.Background(), forge.PublishGate{}, 1, "o", "r", 1, "run", "head", "check", "title", "summary", "conclusion")
	if err != forge.ErrPublishDisabled {
		t.Fatalf("ReconcileCheckRun() error = %v, want %v", err, forge.ErrPublishDisabled)
	}
}

func TestReconcilePullReviewPublishDisabled(t *testing.T) {
	client := &Client{}
	_, err := client.ReconcilePullReview(context.Background(), forge.PublishGate{}, 1, "o", "r", 1, "run", "head", "body", nil)
	if err != forge.ErrPublishDisabled {
		t.Fatalf("ReconcilePullReview() error = %v, want %v", err, forge.ErrPublishDisabled)
	}
}

func TestForgejoRejectsHTMLAndGuardsNonArrayPages(t *testing.T) {
	mode := "html"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, "<html>sign in</html>")
		case "null_files":
			w.Header().Set("Content-Type", "application/json")
			if strings.HasSuffix(r.URL.Path, ".diff") {
				_, _ = fmt.Fprint(w, "")
				return
			}
			_, _ = fmt.Fprint(w, "null")
		case "bad_obj":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"message":"not an array"}`)
		}
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL}
	if _, err := client.FetchPull(context.Background(), 1, "o", "r", 1); err == nil || !strings.Contains(err.Error(), forge.ErrMalformedResponse.Error()) {
		t.Fatalf("expected ErrMalformedResponse for HTML, got %v", err)
	}

	mode = "null_files"
	diff, err := client.FetchPullPatch(context.Background(), 1, "o", "r", 1, "", "")
	if err != nil || len(diff) != 0 {
		t.Fatalf("expected clean break on null files page, got diff=%q err=%v", diff, err)
	}

	mode = "bad_obj"
	if _, err := client.FetchPullPatch(context.Background(), 1, "o", "r", 1, "", ""); err == nil || !strings.Contains(err.Error(), forge.ErrMalformedResponse.Error()) {
		t.Fatalf("expected ErrMalformedResponse on non-array page 1, got %v", err)
	}
}
