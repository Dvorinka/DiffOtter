package github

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
