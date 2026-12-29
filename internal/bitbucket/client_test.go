package bitbucket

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

const (
	testBaseSHA = "1111111111111111111111111111111111111111"
	testHeadSHA = "2222222222222222222222222222222222222222"
)

func testPRResponseJSON(state, baseSHA, headSHA string) string {
	return fmt.Sprintf(`{
		"id": 5,
		"title": "Test PR",
		"description": "Fixes #9",
		"state": %q,
		"author": {"username": "alice", "display_name": "Alice"},
		"source": {"branch": {"name": "feature"}, "commit": {"hash": %q}},
		"destination": {"branch": {"name": "main"}, "commit": {"hash": %q}},
		"links": {"html": {"href": "https://bitbucket.org/workspace/repo/pull-requests/5"}}
	}`, state, headSHA, baseSHA)
}

func TestClientFetchPull(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("Authorization = %q, want Bearer test-token", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, testPRResponseJSON("OPEN", testBaseSHA, testHeadSHA))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := &Client{
		BaseURL: srv.URL + "/2.0",
		Token:   func(context.Context, int64) (string, error) { return "test-token", nil },
	}
	pull, err := client.FetchPull(context.Background(), 12345, "workspace", "repo", 5)
	if err != nil {
		t.Fatalf("FetchPull() error = %v", err)
	}
	if pull.Number != 5 {
		t.Errorf("Number = %d, want 5", pull.Number)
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
	if pull.HeadRef != "feature" {
		t.Errorf("HeadRef = %q, want %q", pull.HeadRef, "feature")
	}
	if pull.BaseRef != "main" {
		t.Errorf("BaseRef = %q, want %q", pull.BaseRef, "main")
	}
	if pull.Author != "alice" {
		t.Errorf("Author = %q, want %q", pull.Author, "alice")
	}
	if pull.Draft {
		t.Error("Draft = true, want false")
	}
}

func TestClientFetchPullMerged(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, testPRResponseJSON("MERGED", testBaseSHA, testHeadSHA))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/2.0"}
	pull, err := client.FetchPull(context.Background(), 12345, "workspace", "repo", 5)
	if err != nil {
		t.Fatalf("FetchPull() error = %v", err)
	}
	if pull.State != "closed" {
		t.Errorf("State = %q, want %q", pull.State, "closed")
	}
}

func TestClientFetchPullPatchWithDiffstatPagination(t *testing.T) {
	var mu sync.Mutex
	diffstatCalls := 0
	testDiff := "diff --git a/file.txt b/file.txt\n--- a/file.txt\n+++ b/file.txt\n@@ -1 +1 @@\n-old\n+new\n"

	mux := http.NewServeMux()
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, testPRResponseJSON("OPEN", testBaseSHA, testHeadSHA))
	})
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5/diffstat", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		diffstatCalls++
		call := diffstatCalls
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if call == 1 {
			// First page: 100 entries + next link
			entries := make([]string, 100)
			for i := range entries {
				entries[i] = fmt.Sprintf(`{"status":"modified","lines_added":1,"lines_removed":1,"old":{"path":"file%d.txt"},"new":{"path":"file%d.txt"}}`, i, i)
			}
			_, _ = fmt.Fprintf(w, `{"values":[%s],"next":%q}`, strings.Join(entries, ","), "http://"+r.Host+"/2.0/repositories/workspace/repo/pullrequests/5/diffstat?page=2")
			return
		}
		// Second page: 1 entry, no next
		_, _ = fmt.Fprint(w, `{"values":[{"status":"added","lines_added":1,"lines_removed":0,"old":null,"new":{"path":"last.txt"}}]}`)
	})
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5/diff", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = fmt.Fprint(w, testDiff)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/2.0"}
	patch, err := client.FetchPullPatch(context.Background(), 12345, "workspace", "repo", 5, testBaseSHA, testHeadSHA)
	if err != nil {
		t.Fatalf("FetchPullPatch() error = %v", err)
	}
	if !strings.Contains(string(patch), "diff --git a/file.txt b/file.txt") {
		t.Errorf("patch missing diff content: %q", string(patch))
	}
	mu.Lock()
	calls := diffstatCalls
	mu.Unlock()
	if calls < 2 {
		t.Errorf("diffstat calls = %d, want >= 2 (pagination)", calls)
	}
}

func TestClientFetchPullPatchStaleHead(t *testing.T) {
	staleHead := "3333333333333333333333333333333333333333"
	testDiff := "diff --git a/file.txt b/file.txt\n--- a/file.txt\n+++ b/file.txt\n@@ -1 +1 @@\n-old\n+new\n"

	mux := http.NewServeMux()
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5", func(w http.ResponseWriter, r *http.Request) {
		// The re-fetch after the diff returns a different head than expected.
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, testPRResponseJSON("OPEN", testBaseSHA, staleHead))
	})
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5/diffstat", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"values":[{"status":"modified","lines_added":1,"lines_removed":1,"old":{"path":"file.txt"},"new":{"path":"file.txt"}}]}`)
	})
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5/diff", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = fmt.Fprint(w, testDiff)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/2.0"}
	_, err := client.FetchPullPatch(context.Background(), 12345, "workspace", "repo", 5, testBaseSHA, testHeadSHA)
	if err != forge.ErrPullChanged {
		t.Fatalf("FetchPullPatch() error = %v, want %v", err, forge.ErrPullChanged)
	}
}

func TestClientFetchPullPatchEmptyDiffWithFiles(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5/diffstat", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"values":[{"status":"modified","lines_added":1,"lines_removed":1,"old":{"path":"file.txt"},"new":{"path":"file.txt"}}]}`)
	})
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5/diff", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = fmt.Fprint(w, "")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/2.0"}
	_, err := client.FetchPullPatch(context.Background(), 12345, "workspace", "repo", 5, "", "")
	if err == nil {
		t.Fatal("FetchPullPatch() succeeded, want error for empty diff with files")
	}
}

func TestClientFetchPullPatchTooLarge(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5/diffstat", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"values":[{"status":"modified","lines_added":1,"lines_removed":1,"old":{"path":"file.txt"},"new":{"path":"file.txt"}}]}`)
	})
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5/diff", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = fmt.Fprint(w, strings.Repeat("x", 200))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/2.0", MaxPatchBytes: 100}
	_, err := client.FetchPullPatch(context.Background(), 12345, "workspace", "repo", 5, "", "")
	if err != forge.ErrPatchTooLarge {
		t.Fatalf("FetchPullPatch() error = %v, want %v", err, forge.ErrPatchTooLarge)
	}
}

func TestClientRetryTransientErrors(t *testing.T) {
	attempts := 0
	var mu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		n := attempts
		mu.Unlock()
		if n < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, testPRResponseJSON("OPEN", testBaseSHA, testHeadSHA))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/2.0"}
	pull, err := client.FetchPull(context.Background(), 12345, "workspace", "repo", 5)
	if err != nil {
		t.Fatalf("FetchPull() error = %v", err)
	}
	if pull.State != "open" {
		t.Errorf("State = %q, want open", pull.State)
	}
	mu.Lock()
	n := attempts
	mu.Unlock()
	if n != 3 {
		t.Errorf("attempts = %d, want 3", n)
	}
}

func TestClientFetchIssue(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/issues/9", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{
			"id": 9,
			"title": "Track timeout",
			"state": "new",
			"content": {"raw": "bounded issue body"},
			"links": {"html": {"href": "https://bitbucket.org/workspace/repo/issues/9"}}
		}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/2.0"}
	issue, err := client.FetchIssue(context.Background(), 12345, "workspace", "repo", 9)
	if err != nil {
		t.Fatalf("FetchIssue() error = %v", err)
	}
	if issue == nil {
		t.Fatal("FetchIssue() returned nil")
	}
	if issue.Number != 9 {
		t.Errorf("Number = %d, want 9", issue.Number)
	}
	if issue.State != "open" {
		t.Errorf("State = %q, want %q", issue.State, "open")
	}
	if issue.Title != "Track timeout" {
		t.Errorf("Title = %q", issue.Title)
	}
}

func TestClientPublishDisabled(t *testing.T) {
	client := &Client{}
	_, err := client.ReconcileCheckRun(context.Background(), forge.PublishGate{}, 1, "o", "r", 1, "run", "head", "check", "title", "summary", "conclusion")
	if err != forge.ErrPublishDisabled {
		t.Errorf("ReconcileCheckRun() error = %v, want %v", err, forge.ErrPublishDisabled)
	}
	_, err = client.ReconcilePullReview(context.Background(), forge.PublishGate{}, 1, "o", "r", 1, "run", "head", "body", nil)
	if err != forge.ErrPublishDisabled {
		t.Errorf("ReconcilePullReview() error = %v, want %v", err, forge.ErrPublishDisabled)
	}
}

func TestClientDefaultBaseURL(t *testing.T) {
	client := &Client{}
	if client.baseURL() != DefaultAPIBaseURL {
		t.Errorf("baseURL() = %q, want %q", client.baseURL(), DefaultAPIBaseURL)
	}
}

func TestClientBaseURLOverride(t *testing.T) {
	client := &Client{BaseURL: "https://proxy.example.com/bitbucket/2.0/"}
	if client.baseURL() != "https://proxy.example.com/bitbucket/2.0" {
		t.Errorf("baseURL() = %q, want trailing slash trimmed", client.baseURL())
	}
}

func TestBitbucketRejectsHTMLSignInPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, "<html>login</html>")
	}))
	defer srv.Close()
	client := &Client{BaseURL: srv.URL}
	if _, err := client.FetchPull(context.Background(), 1, "ws", "repo", 1); err == nil || !strings.Contains(err.Error(), forge.ErrMalformedResponse.Error()) {
		t.Fatalf("expected ErrMalformedResponse for HTML, got %v", err)
	}
}

var _ forge.Forge = (*Client)(nil)
