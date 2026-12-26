package github

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

func TestCreateFixPullCreatesBranchCommitsAndPull(t *testing.T) {
	var (
		mu      sync.Mutex
		events  []string
		refBody map[string]any
		putBody map[string]any
		prBody  map[string]any
	)
	const headSHA = "2222222222222222222222222222222222222222"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/7":
			_, _ = fmt.Fprintf(w, `{"number":7,"state":"open","draft":false,"head":{"sha":%q,"ref":"feature"},"base":{"sha":"1111111111111111111111111111111111111111"}}`, headSHA)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls":
			if r.URL.Query().Get("head") != "octo:diffotter/fix-pr7-1234abcd" {
				t.Errorf("unexpected head filter %q", r.URL.Query().Get("head"))
			}
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/git/refs":
			events = append(events, "create-ref")
			_ = json.NewDecoder(r.Body).Decode(&refBody)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"ref":"refs/heads/diffotter/fix-pr7-1234abcd"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/contents/app.go":
			if r.URL.Query().Get("ref") != "diffotter/fix-pr7-1234abcd" {
				t.Errorf("contents ref = %q", r.URL.Query().Get("ref"))
			}
			enc := base64.StdEncoding.EncodeToString([]byte("old content\n"))
			_, _ = fmt.Fprintf(w, `{"sha":"blob1","encoding":"base64","content":%q}`, enc)
		case r.Method == http.MethodPut && r.URL.Path == "/repos/octo/example/contents/app.go":
			events = append(events, "put-content")
			_ = json.NewDecoder(r.Body).Decode(&putBody)
			_, _ = w.Write([]byte(`{"content":{"sha":"blob2"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/pulls":
			events = append(events, "create-pr")
			_ = json.NewDecoder(r.Body).Decode(&prBody)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"number":42,"html_url":"https://github.com/octo/example/pull/42"}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, Token: func(context.Context, int64) (string, error) { return "tok", nil }}
	gate := forge.PublishGate{GlobalEnabled: true, RepoEnabled: true, Permissions: map[string]string{"contents": "write", "pull_requests": "write"}}
	out, err := c.CreateFixPull(context.Background(), gate, 1, "octo", "example", 7, forge.FixPullRequest{
		HeadRef: "feature",
		HeadSHA: headSHA,
		Branch:  "diffotter/fix-pr7-1234abcd",
		Title:   "fix: apply 1 DiffOtter suggestion(s) for #7",
		Body:    "body",
		Files:   []forge.FixFileEdit{{Path: "app.go", Content: []byte("new content\n")}},
	})
	if err != nil {
		t.Fatalf("create fix pull: %v", err)
	}
	if out.ExternalID != "42" || out.URL != "https://github.com/octo/example/pull/42" || out.Reconciled {
		t.Fatalf("outcome = %+v", out)
	}
	if strings.Join(events, ",") != "create-ref,put-content,create-pr" {
		t.Fatalf("events = %v", events)
	}
	if refBody["ref"] != "refs/heads/diffotter/fix-pr7-1234abcd" || refBody["sha"] != headSHA {
		t.Fatalf("ref body = %v", refBody)
	}
	decoded, _ := base64.StdEncoding.DecodeString(putBody["content"].(string))
	if string(decoded) != "new content\n" || putBody["sha"] != "blob1" || putBody["branch"] != "diffotter/fix-pr7-1234abcd" {
		t.Fatalf("put body = %v", putBody)
	}
	if prBody["head"] != "diffotter/fix-pr7-1234abcd" || prBody["base"] != "feature" {
		t.Fatalf("pr body = %v", prBody)
	}
}

func TestCreateFixPullFailsClosedWithoutContentsWrite(t *testing.T) {
	c := &Client{BaseURL: "http://127.0.0.1:1", Token: func(context.Context, int64) (string, error) { return "tok", nil }}
	gate := forge.PublishGate{GlobalEnabled: true, RepoEnabled: true, Permissions: map[string]string{"contents": "read", "pull_requests": "write"}}
	_, err := c.CreateFixPull(context.Background(), gate, 1, "octo", "example", 7, forge.FixPullRequest{
		HeadRef: "feature", HeadSHA: "a", Branch: "diffotter/fix", Files: []forge.FixFileEdit{{Path: "a.go", Content: []byte("x")}},
	})
	if err == nil || !strings.Contains(err.Error(), "contents=write required") {
		t.Fatalf("expected contents write permission error, got %v", err)
	}
}

func TestCreateFixPullValidatesBranchAndInputsBeforeWrites(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		t.Errorf("unexpected network request for rejected input: %s %s", r.Method, r.URL.String())
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, Token: func(context.Context, int64) (string, error) { return "tok", nil }}
	gate := forge.PublishGate{GlobalEnabled: true, RepoEnabled: true, Permissions: map[string]string{"contents": "write", "pull_requests": "write"}}
	const head = "2222222222222222222222222222222222222222"
	valid := forge.FixPullRequest{
		HeadRef: "feature", HeadSHA: head, Branch: "diffotter/fix-pr7-1234abcd",
		Title: "fix: apply 1 DiffOtter suggestion(s) for #7", Body: "body",
		Files: []forge.FixFileEdit{{Path: "app.go", Content: []byte("x")}},
	}
	cases := []struct {
		name     string
		mutate   func(*forge.FixPullRequest)
		contains string
	}{
		{"main branch", func(r *forge.FixPullRequest) { r.Branch = "main" }, "diffotter/"},
		{"refs heads", func(r *forge.FixPullRequest) { r.Branch = "refs/heads/main" }, "diffotter/"},
		{"double dot", func(r *forge.FixPullRequest) { r.Branch = "diffotter/fix-pr7-bad..name" }, "ref name"},
		{"lock suffix", func(r *forge.FixPullRequest) { r.Branch = "diffotter/fix.lock" }, "ref name"},
		{"bad sha", func(r *forge.FixPullRequest) { r.HeadSHA = "not-a-sha" }, "head SHA"},
		{"traversal path", func(r *forge.FixPullRequest) { r.Files[0].Path = "../secret" }, "path"},
		{"absolute path", func(r *forge.FixPullRequest) { r.Files[0].Path = "/etc/passwd" }, "path"},
		{"duplicate path", func(r *forge.FixPullRequest) { r.Files = append(r.Files, r.Files[0]) }, "repeats path"},
		{"empty files", func(r *forge.FixPullRequest) { r.Files = nil }, "no files"},
		{"long title", func(r *forge.FixPullRequest) { r.Title = strings.Repeat("x", 300) }, "title"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := valid
			req.Files = append([]forge.FixFileEdit(nil), valid.Files...)
			tc.mutate(&req)
			if _, err := c.CreateFixPull(context.Background(), gate, 1, "octo", "example", 7, req); err == nil || !strings.Contains(err.Error(), tc.contains) {
				t.Fatalf("error = %v, want substring %q", err, tc.contains)
			}
		})
	}
	if requests.Load() != 0 {
		t.Fatalf("rejected inputs made %d network requests", requests.Load())
	}
}

func TestCreateFixPullReconcilesExistingBranchAlreadyAppliedAndPRRace(t *testing.T) {
	const headSHA = "2222222222222222222222222222222222222222"
	var (
		mu        sync.Mutex
		events    []string
		listCalls int
	)
	desired := "package main\n"
	enc := base64.StdEncoding.EncodeToString([]byte(desired))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/7":
			_, _ = fmt.Fprintf(w, `{"number":7,"state":"open","draft":false,"head":{"sha":%q,"ref":"feature"},"base":{"sha":"1111111111111111111111111111111111111111"}}`, headSHA)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls":
			events = append(events, "list-prs")
			listCalls++
			if listCalls == 1 {
				_, _ = w.Write([]byte(`[]`))
				return
			}
			_, _ = w.Write([]byte(`[{"number":77,"html_url":"https://github.com/octo/example/pull/77"}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/git/refs":
			events = append(events, "create-ref-422")
			w.WriteHeader(http.StatusUnprocessableEntity)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/git/ref/heads/diffotter/fix-pr7-1234abcd":
			events = append(events, "get-existing-ref")
			_, _ = fmt.Fprintf(w, `{"ref":"refs/heads/diffotter/fix-pr7-1234abcd","object":{"sha":%q}}`, headSHA)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/contents/app.go":
			if r.URL.Query().Get("ref") != "diffotter/fix-pr7-1234abcd" {
				t.Errorf("contents ref = %q", r.URL.Query().Get("ref"))
			}
			_, _ = fmt.Fprintf(w, `{"sha":"blob1","encoding":"base64","content":%q}`, enc)
		case r.Method == http.MethodPut && r.URL.Path == "/repos/octo/example/contents/app.go":
			events = append(events, "unexpected-put")
			t.Error("already-applied file should not be committed again")
			http.Error(w, "unexpected", http.StatusInternalServerError)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/pulls":
			events = append(events, "create-pr-422")
			w.WriteHeader(http.StatusUnprocessableEntity)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, Token: func(context.Context, int64) (string, error) { return "tok", nil }}
	gate := forge.PublishGate{GlobalEnabled: true, RepoEnabled: true, Permissions: map[string]string{"contents": "write", "pull_requests": "write"}}
	out, err := c.CreateFixPull(context.Background(), gate, 1, "octo", "example", 7, forge.FixPullRequest{
		HeadRef: "feature", HeadSHA: headSHA, Branch: "diffotter/fix-pr7-1234abcd",
		Title: "fix: apply 1 DiffOtter suggestion(s) for #7", Body: "body",
		Files: []forge.FixFileEdit{{Path: "app.go", Content: []byte(desired)}},
	})
	if err != nil {
		t.Fatalf("create fix pull: %v", err)
	}
	if out.ExternalID != "77" || out.URL != "https://github.com/octo/example/pull/77" || !out.Reconciled {
		t.Fatalf("outcome = %+v", out)
	}
	want := "list-prs,create-ref-422,get-existing-ref,create-pr-422,list-prs"
	if strings.Join(events, ",") != want {
		t.Fatalf("events = %v, want %s", events, want)
	}
}

func TestCreateFixPullMapsMissingPermissionAndContentRace(t *testing.T) {
	const headSHA = "2222222222222222222222222222222222222222"
	desired := "new content\n"
	enc := base64.StdEncoding.EncodeToString([]byte(desired))
	mode := "permission"
	var getContents int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls/7":
			_, _ = fmt.Fprintf(w, `{"number":7,"state":"open","draft":false,"head":{"sha":%q,"ref":"feature"},"base":{"sha":"1111111111111111111111111111111111111111"}}`, headSHA)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/pulls":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/git/refs":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"ref":"refs/heads/fix"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/example/contents/app.go":
			getContents++
			if got := r.URL.Query().Get("ref"); got != "diffotter/fix-pr7-1234abcd" {
				t.Errorf("contents ref = %q", got)
			}
			if mode == "race" && getContents >= 2 {
				_, _ = fmt.Fprintf(w, `{"sha":"blob2","encoding":"base64","content":%q}`, enc)
				return
			}
			oldEnc := base64.StdEncoding.EncodeToString([]byte("old content\n"))
			_, _ = fmt.Fprintf(w, `{"sha":"blob1","encoding":"base64","content":%q}`, oldEnc)
		case r.Method == http.MethodPut && r.URL.Path == "/repos/octo/example/contents/app.go":
			if mode == "permission" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"message":"sha mismatch"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/example/pulls":
			if mode == "permission" {
				t.Error("permission failure should not reach PR creation")
				http.Error(w, "unexpected", http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"number":88,"html_url":"https://github.com/octo/example/pull/88"}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, Token: func(context.Context, int64) (string, error) { return "tok", nil }}
	gate := forge.PublishGate{GlobalEnabled: true, RepoEnabled: true, Permissions: map[string]string{"contents": "write", "pull_requests": "write"}}
	req := forge.FixPullRequest{
		HeadRef: "feature", HeadSHA: headSHA, Branch: "diffotter/fix-pr7-1234abcd",
		Title: "fix: apply 1 DiffOtter suggestion(s) for #7", Body: "body",
		Files: []forge.FixFileEdit{{Path: "app.go", Content: []byte(desired)}},
	}
	if _, err := c.CreateFixPull(context.Background(), gate, 1, "octo", "example", 7, req); err == nil || !errors.Is(err, forge.ErrMissingWritePermission) {
		t.Fatalf("403 error = %v, want ErrMissingWritePermission", err)
	}
	mode = "race"
	getContents = 0
	out, err := c.CreateFixPull(context.Background(), gate, 1, "octo", "example", 7, req)
	if err != nil {
		t.Fatalf("content race reconcile failed: %v", err)
	}
	if out.ExternalID != "88" || out.Reconciled {
		t.Fatalf("outcome = %+v", out)
	}
	if getContents != 2 {
		t.Fatalf("contents GETs = %d, want 2 (initial + refetch after 409)", getContents)
	}
}
