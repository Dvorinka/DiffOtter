package azuredevops

import (
	"context"
	"encoding/base64"
	"errors"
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

func azureAuthOK(t *testing.T, r *http.Request) bool {
	t.Helper()
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(":pat-token"))
	if r.Header.Get("Authorization") != want {
		t.Errorf("%s Authorization = %q, want Basic PAT", r.URL.Path, r.Header.Get("Authorization"))
		return false
	}
	if r.URL.Query().Get("api-version") != APIVersion {
		t.Errorf("%s api-version = %q, want %s", r.URL.Path, r.URL.Query().Get("api-version"), APIVersion)
		return false
	}
	return true
}

func prJSON(status string, draft bool, head string) string {
	return fmt.Sprintf(`{"pullRequestId":5,"title":"Azure DevOps PR","description":"Fixes #7","status":%q,"isDraft":%t,"createdBy":{"displayName":"Alice"},"sourceRefName":"refs/heads/feature","targetRefName":"refs/heads/main","lastMergeSourceCommit":{"commitId":%q},"lastMergeTargetCommit":{"commitId":%q},"_links":{"web":{"href":"https://dev.azure.com/org/project/_git/repo/pullrequest/5"}}}`,
		status, draft, head, testBaseSHA)
}

func TestFetchPullPatchDiffIssueAndFile(t *testing.T) {
	const basePath = "/org/project/_apis/git/repositories/repo"
	var mu sync.Mutex
	pullCalls := 0
	head := testHeadSHA
	changeAfterDiff := false

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+basePath+"/pullrequests/5", func(w http.ResponseWriter, r *http.Request) {
		if !azureAuthOK(t, r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		pullCalls++
		h := head
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, prJSON("active", false, h))
	})
	mux.HandleFunc("GET "+basePath+"/diffs/commits", func(w http.ResponseWriter, r *http.Request) {
		if !azureAuthOK(t, r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		if q.Get("baseVersion") != testBaseSHA || q.Get("baseVersionType") != "commit" ||
			q.Get("targetVersion") != testHeadSHA || q.Get("targetVersionType") != "commit" {
			t.Errorf("diffs query = %v", q)
		}
		mu.Lock()
		if changeAfterDiff {
			head = "4444444444444444444444444444444444444444"
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"changes":[
			{"changeType":"edit","item":{"path":"/src/app.go","isFolder":false},"originalPath":"/src/app.go"},
			{"changeType":"add","item":{"path":"/new.txt","isFolder":false}},
			{"changeType":"delete","item":{"path":"/old.txt","isFolder":false},"originalPath":"/old.txt"},
			{"changeType":"rename, edit","item":{"path":"/newname.txt","isFolder":false},"originalPath":"/oldname.txt"},
			{"changeType":"edit","item":{"path":"/folder","isFolder":true}}
		]}`)
	})
	items := map[string]string{
		testBaseSHA + ":/src/app.go":  "package app\n\nfunc A() {}\n",
		testHeadSHA + ":/src/app.go":  "package app\n\nfunc A() { return }\n",
		testHeadSHA + ":/new.txt":     "hello\nworld\n",
		testBaseSHA + ":/old.txt":     "gone\n",
		testBaseSHA + ":/oldname.txt": "old name\n",
		testHeadSHA + ":/newname.txt": "new name\n",
		"main:/README.md":             "readme\n",
	}
	mux.HandleFunc("GET "+basePath+"/items", func(w http.ResponseWriter, r *http.Request) {
		if !azureAuthOK(t, r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		key := q.Get("versionDescriptor.version") + ":" + q.Get("path")
		mu.Lock()
		value, ok := items[key]
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = fmt.Fprint(w, value)
	})
	mux.HandleFunc("GET "+basePath, func(w http.ResponseWriter, r *http.Request) {
		if !azureAuthOK(t, r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = fmt.Fprint(w, `{"defaultBranch":"refs/heads/main"}`)
	})
	mux.HandleFunc("GET /org/project/_apis/wit/workitems/7", func(w http.ResponseWriter, r *http.Request) {
		if !azureAuthOK(t, r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = fmt.Fprint(w, `{"id":7,"fields":{"System.Title":"Track timeout","System.State":"Active","System.Description":"bounded work item"},"_links":{"html":{"href":"https://dev.azure.com/org/project/_workitems/edit/7"}}}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := &Client{
		BaseURL:       srv.URL + "/org",
		MaxPatchBytes: 1 << 20,
		Token:         func(context.Context, int64) (string, error) { return "pat-token", nil },
	}

	pull, err := client.FetchPull(context.Background(), 1, "project", "repo", 5)
	if err != nil {
		t.Fatalf("FetchPull: %v", err)
	}
	if pull.BaseSHA != testBaseSHA || pull.HeadSHA != testHeadSHA || pull.State != "open" || pull.Draft ||
		pull.Title != "Azure DevOps PR" || pull.Author != "Alice" || pull.HTMLURL != "https://dev.azure.com/org/project/_git/repo/pullrequest/5" ||
		pull.HeadRef != "feature" || pull.BaseRef != "main" {
		t.Fatalf("pull = %+v", pull)
	}
	mu.Lock()
	pullCalls = 0
	mu.Unlock()

	patch, err := client.FetchPullPatch(context.Background(), 1, "project", "repo", 5, testBaseSHA, testHeadSHA)
	if err != nil {
		t.Fatalf("FetchPullPatch: %v", err)
	}
	ps := string(patch)
	for _, want := range []string{
		"diff --git a/src/app.go b/src/app.go",
		"-func A() {}",
		"+func A() { return }",
		"new file mode 100644",
		"+hello",
		"deleted file mode 100644",
		"-gone",
		"rename from oldname.txt",
		"rename to newname.txt",
		"-old name",
		"+new name",
	} {
		if !strings.Contains(ps, want) {
			t.Errorf("patch missing %q:\n%s", want, ps)
		}
	}
	if strings.Contains(ps, "folder") {
		t.Errorf("folder entry leaked into patch:\n%s", ps)
	}
	mu.Lock()
	calls := pullCalls
	mu.Unlock()
	if calls != 2 {
		t.Fatalf("FetchPull called %d times, want 2 (initial + post-diff verification)", calls)
	}

	// Expected base/head mismatch fails closed before diff fetches.
	if _, err := client.FetchPullPatch(context.Background(), 1, "project", "repo", 5, testBaseSHA, "3333333333333333333333333333333333333333"); !errors.Is(err, forge.ErrPullChanged) {
		t.Fatalf("expected mismatch err = %v, want ErrPullChanged", err)
	}

	// Head moving after the diff fails closed.
	mu.Lock()
	changeAfterDiff = true
	mu.Unlock()
	if _, err := client.FetchPullPatch(context.Background(), 1, "project", "repo", 5, "", ""); !errors.Is(err, forge.ErrPullChanged) {
		t.Fatalf("stale during fetch err = %v, want ErrPullChanged", err)
	}
	mu.Lock()
	changeAfterDiff = false
	head = testHeadSHA
	mu.Unlock()

	issue, err := client.FetchIssue(context.Background(), 1, "project", "repo", 7)
	if err != nil || issue.Number != 7 || issue.Title != "Track timeout" || issue.State != "open" || issue.BodyExcerpt != "bounded work item" {
		t.Fatalf("issue = %+v err=%v", issue, err)
	}
	issue, err = client.FetchIssue(context.Background(), 1, "project", "repo", 0)
	if err != nil || issue != nil {
		t.Fatalf("zero issue = %+v err=%v", issue, err)
	}

	file, err := client.FetchFile(context.Background(), 1, "project", "repo", "README.md", 1024)
	if err != nil || string(file.Content) != "readme\n" || file.Digest == "" {
		t.Fatalf("file = %+v err=%v", file, err)
	}
	if _, err := client.FetchFile(context.Background(), 1, "project", "repo", "../secret", 1024); err == nil {
		t.Fatal("traversal path was not rejected")
	}
	if _, err := client.FetchFile(context.Background(), 1, "project", "repo", "README.md", 3); !errors.Is(err, forge.ErrFileTooLarge) {
		t.Fatalf("file over cap err = %v, want ErrFileTooLarge", err)
	}

	if _, err := client.ReconcileCheckRun(context.Background(), forge.PublishGate{}, 1, "project", "repo", 5, "run", testHeadSHA, "check", "title", "summary", "success"); !errors.Is(err, forge.ErrPublishDisabled) {
		t.Fatalf("ReconcileCheckRun err = %v, want ErrPublishDisabled", err)
	}
	if _, err := client.ReconcilePullReview(context.Background(), forge.PublishGate{}, 1, "project", "repo", 5, "run", testHeadSHA, "body", nil); !errors.Is(err, forge.ErrPublishDisabled) {
		t.Fatalf("ReconcilePullReview err = %v, want ErrPublishDisabled", err)
	}
}

func TestFetchPullPatchBinaryAndNoChanges(t *testing.T) {
	const basePath = "/org/project/_apis/git/repositories/repo"
	mode := "binary"
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+basePath+"/pullrequests/5", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, prJSON("active", false, testHeadSHA))
	})
	mux.HandleFunc("GET "+basePath+"/diffs/commits", func(w http.ResponseWriter, r *http.Request) {
		if mode == "empty" {
			_, _ = fmt.Fprint(w, `{"changes":[]}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"changes":[{"changeType":"add","item":{"path":"/img.bin"}}]}`)
	})
	mux.HandleFunc("GET "+basePath+"/items", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G', 0x00, 0x01})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := &Client{BaseURL: srv.URL + "/org", Token: func(context.Context, int64) (string, error) { return "pat-token", nil }}
	if _, err := client.FetchPullPatch(context.Background(), 1, "project", "repo", 5, "", ""); !errors.Is(err, forge.ErrPatchUnavailable) {
		t.Fatalf("binary err = %v, want ErrPatchUnavailable", err)
	}
	mode = "empty"
	patch, err := client.FetchPullPatch(context.Background(), 1, "project", "repo", 5, "", "")
	if err != nil || len(patch) != 0 {
		t.Fatalf("empty patch = %q err=%v", patch, err)
	}
}

func TestFetchPullSHA256CanonicalURLAndRejectsHTML(t *testing.T) {
	sha256Base := strings.Repeat("a", 64)
	sha256Head := strings.Repeat("b", 64)
	mode := "json"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mode == "html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprint(w, "<html><body>Sign in</body></html>")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"pullRequestId":5,"title":"SHA256 PR","status":"active","isDraft":false,"sourceRefName":"refs/heads/feat","targetRefName":"refs/heads/main","lastMergeSourceCommit":{"commitId":%q},"lastMergeTargetCommit":{"commitId":%q},"_links":{"web":{"href":"https://dev.azure.com/org/project/_git/repo/pullrequest/5?_a=overview#top"}}}`, sha256Head, sha256Base)
	}))
	defer srv.Close()

	client := &Client{BaseURL: srv.URL + "/org"}
	pull, err := client.FetchPull(context.Background(), 1, "project", "repo", 5)
	if err != nil {
		t.Fatalf("FetchPull SHA-256: %v", err)
	}
	if pull.BaseSHA != sha256Base || pull.HeadSHA != sha256Head {
		t.Fatalf("SHA-256 mismatch: %+v", pull)
	}
	if pull.HTMLURL != "https://dev.azure.com/org/project/_git/repo/pullrequest/5" {
		t.Fatalf("HTMLURL kept query/fragment: %q", pull.HTMLURL)
	}

	mode = "html"
	if _, err := client.FetchPull(context.Background(), 1, "project", "repo", 5); !errors.Is(err, forge.ErrMalformedResponse) {
		t.Fatalf("expected ErrMalformedResponse for HTML login page, got %v", err)
	}
}
