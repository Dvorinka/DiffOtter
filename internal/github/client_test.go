package github

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fakeGitHub(t *testing.T, headSHA string, pages [][]pullFile) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = fmt.Fprintf(w, `{"number":42,"state":"open","draft":false,"head":{"sha":%q},"base":{"sha":"1111111111111111111111111111111111111111"}}`, headSHA)
	})
	mux.HandleFunc("/repos/octo/example/pulls/42/files", func(w http.ResponseWriter, r *http.Request) {
		page, err := strconv.Atoi(r.URL.Query().Get("page"))
		if err != nil {
			page = 1
		}
		if page < 1 || page > len(pages) {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_ = json.NewEncoder(w).Encode(pages[page-1])
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func testClient(baseURL string) *Client {
	return &Client{
		BaseURL: baseURL,
		Token: func(context.Context, int64) (string, error) {
			return "test-token", nil
		},
	}
}

func TestFetchPullAndPatch(t *testing.T) {
	patch1 := "@@ -1 +1 @@\n-old\n+new"
	srv := fakeGitHub(t, "2222222222222222222222222222222222222222", [][]pullFile{
		{{Filename: "a.go", Status: "modified", Patch: &patch1}},
	})
	client := testClient(srv.URL)
	ctx := context.Background()
	pull, err := client.FetchPull(ctx, 99, "octo", "example", 42)
	if err != nil {
		t.Fatalf("FetchPull: %v", err)
	}
	if pull.Number != 42 || pull.State != "open" || pull.Draft || pull.HeadSHA != "2222222222222222222222222222222222222222" {
		t.Fatalf("pull = %+v", pull)
	}
	patch, err := client.FetchPullPatch(ctx, 99, "octo", "example", 42, "", "")
	if err != nil {
		t.Fatalf("FetchPullPatch: %v", err)
	}
	want := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n" + patch1 + "\n"
	if string(patch) != want {
		t.Fatalf("patch = %q, want %q", patch, want)
	}
}

func TestFetchPullPatchCapsAndUnavailable(t *testing.T) {
	patch1 := "@@ -1 +1 @@\n-old\n+new"
	srv := fakeGitHub(t, "2222222222222222222222222222222222222222", [][]pullFile{
		{{Filename: "a.go", Status: "modified", Patch: &patch1}},
	})
	client := testClient(srv.URL)
	client.MaxPatchBytes = 8
	if _, err := client.FetchPullPatch(context.Background(), 99, "octo", "example", 42, "", ""); !errors.Is(err, ErrPatchTooLarge) {
		t.Fatalf("err = %v, want ErrPatchTooLarge", err)
	}

	srv2 := fakeGitHub(t, "2222222222222222222222222222222222222222", [][]pullFile{
		{{Filename: "bin.dat", Status: "modified", Patch: nil}},
	})
	client2 := testClient(srv2.URL)
	if _, err := client2.FetchPullPatch(context.Background(), 99, "octo", "example", 42, "", ""); !errors.Is(err, ErrPatchUnavailable) {
		t.Fatalf("err = %v, want ErrPatchUnavailable", err)
	}
}

func TestFetchPullPatchPaginates(t *testing.T) {
	files := make([]pullFile, 100)
	for i := range files {
		p := fmt.Sprintf("@@ file %d @@", i)
		files[i] = pullFile{Filename: fmt.Sprintf("f%d.txt", i), Status: "modified", Patch: &p}
	}
	last := "@@ last @@"
	srv := fakeGitHub(t, "2222222222222222222222222222222222222222", [][]pullFile{
		files,
		{{Filename: "last.txt", Status: "added", Patch: &last}},
	})
	patch, err := testClient(srv.URL).FetchPullPatch(context.Background(), 99, "octo", "example", 42, "", "")
	if err != nil {
		t.Fatalf("FetchPullPatch: %v", err)
	}
	if !strings.Contains(string(patch), "diff --git a/last.txt b/last.txt") || !strings.Contains(string(patch), "diff --git a/f0.txt b/f0.txt") {
		t.Fatalf("patch missing pages, len=%d", len(patch))
	}
}

func TestFetchPullPatchNormalizesFileStatuses(t *testing.T) {
	mod := "@@ -1 +1 @@\n-old\n+new"
	add := "@@ -0,0 +1 @@\n+one"
	del := "@@ -1 +0,0 @@\n-gone"
	ren := "@@ -1 +1 @@\n-keep-old\n+keep-new"
	srv := fakeGitHub(t, "2222222222222222222222222222222222222222", [][]pullFile{{
		{Filename: "mod.go", Status: "modified", Patch: &mod},
		{Filename: "add.go", Status: "added", Patch: &add},
		{Filename: "del.go", Status: "removed", Patch: &del},
		{Filename: "new.go", PreviousFilename: "old.go", Status: "renamed", Patch: &ren},
		{Filename: "pure.go", PreviousFilename: "before.go", Status: "renamed", Patch: nil},
		{Filename: "empty.go", Status: "modified", Patch: strPtr("")},
	}})
	patch, err := testClient(srv.URL).FetchPullPatch(context.Background(), 99, "octo", "example", 42, "", "")
	if err != nil {
		t.Fatalf("FetchPullPatch: %v", err)
	}
	want := "diff --git a/mod.go b/mod.go\n--- a/mod.go\n+++ b/mod.go\n" + mod + "\n" +
		"diff --git a/add.go b/add.go\n--- /dev/null\n+++ b/add.go\n" + add + "\n" +
		"diff --git a/del.go b/del.go\n--- a/del.go\n+++ /dev/null\n" + del + "\n" +
		"diff --git a/old.go b/new.go\n--- a/old.go\n+++ b/new.go\n" + ren + "\n" +
		"diff --git a/before.go b/pure.go\n--- a/before.go\n+++ b/pure.go\n" +
		"diff --git a/empty.go b/empty.go\n--- a/empty.go\n+++ b/empty.go\n"
	if string(patch) != want {
		t.Fatalf("patch =\n%q\nwant\n%q", patch, want)
	}
}

func strPtr(s string) *string { return &s }

func TestFetchPullPatchEmptyFileListIsKnownEmpty(t *testing.T) {
	srv := fakeGitHub(t, "2222222222222222222222222222222222222222", [][]pullFile{{}})
	patch, err := testClient(srv.URL).FetchPullPatch(context.Background(), 99, "octo", "example", 42, "", "")
	if err != nil {
		t.Fatalf("FetchPullPatch: %v", err)
	}
	if len(patch) != 0 {
		t.Fatalf("patch = %q, want empty", patch)
	}
}

func TestFetchPullPatchDetectsRefChangeMidPagination(t *testing.T) {
	const head1, head2 = "2222222222222222222222222222222222222222", "3333333333333333333333333333333333333333"
	const base1, base2 = "1111111111111111111111111111111111111111", "9999999999999999999999999999999999999999"
	cases := []struct {
		name       string
		head, base string
	}{
		{"head moves", head2, base1},
		{"base moves only", head1, base2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var flipped atomic.Bool
			mux := http.NewServeMux()
			mux.HandleFunc("/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
				head, base := head1, base1
				if flipped.Load() {
					head, base = tc.head, tc.base
				}
				_, _ = fmt.Fprintf(w, `{"number":42,"state":"open","draft":false,"head":{"sha":%q},"base":{"sha":%q}}`, head, base)
			})
			page1 := make([]pullFile, 100)
			hunk := "@@ -1 +1 @@\n-old\n+new"
			for i := range page1 {
				page1[i] = pullFile{Filename: fmt.Sprintf("f%d.txt", i), Status: "modified", Patch: &hunk}
			}
			mux.HandleFunc("/repos/octo/example/pulls/42/files", func(w http.ResponseWriter, r *http.Request) {
				page, _ := strconv.Atoi(r.URL.Query().Get("page"))
				if page == 1 {
					flipped.Store(true)
					_ = json.NewEncoder(w).Encode(page1)
					return
				}
				_ = json.NewEncoder(w).Encode([]pullFile{{Filename: "last.txt", Status: "modified", Patch: &hunk}})
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			_, err := testClient(srv.URL).FetchPullPatch(context.Background(), 99, "octo", "example", 42, base1, head1)
			if !errors.Is(err, ErrPullChanged) {
				t.Fatalf("err = %v, want ErrPullChanged", err)
			}
		})
	}
}

func TestAppJWTAndTokenExchange(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	parsed, err := ParseAppPrivateKey(pemBytes)
	if err != nil {
		t.Fatalf("ParseAppPrivateKey: %v", err)
	}

	var sawAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/app/installations/99/access_tokens" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		sawAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"token":"inst-token","expires_at":"2999-01-01T00:00:00Z"}`))
	}))
	defer srv.Close()

	source := &AppTokenSource{BaseURL: srv.URL, AppID: "12345", PrivateKey: parsed}
	jwt, err := source.MintJWT()
	if err != nil {
		t.Fatalf("MintJWT: %v", err)
	}
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt parts = %d", len(parts))
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&parsed.PublicKey, crypto.SHA256, digest[:], sig); err != nil {
		t.Fatalf("JWT signature invalid: %v", err)
	}
	claimsRaw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims map[string]any
	if err := json.Unmarshal(claimsRaw, &claims); err != nil {
		t.Fatal(err)
	}
	if claims["iss"] != "12345" {
		t.Fatalf("iss = %v", claims["iss"])
	}

	token, err := source.Token(context.Background(), 99)
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if token != "inst-token" || sawAuth != "Bearer "+jwt {
		t.Fatalf("token=%q auth=%q", token, sawAuth)
	}
	token2, err := source.Token(context.Background(), 99)
	if err != nil || token2 != "inst-token" {
		t.Fatalf("cached Token = %q, %v", token2, err)
	}
}

func TestGitHubHTTPClientDefaults(t *testing.T) {
	c := &Client{}
	if got := c.httpClient().Timeout; got != defaultHTTPTimeout {
		t.Fatalf("default client timeout = %v, want %v", got, defaultHTTPTimeout)
	}
	custom := &http.Client{Timeout: time.Second, Transport: &http.Transport{MaxIdleConns: 7}}
	c.HTTP = custom
	got := c.httpClient()
	if got == custom || got.Transport != custom.Transport || got.Timeout != custom.Timeout || got.CheckRedirect == nil {
		t.Fatal("custom HTTP client transport/timeout were not preserved with redirect refusal")
	}
	s := &AppTokenSource{}
	if got := s.httpClient().Timeout; got != defaultHTTPTimeout {
		t.Fatalf("default app token client timeout = %v, want %v", got, defaultHTTPTimeout)
	}
	s.HTTP = custom
	gotApp := s.httpClient()
	if gotApp == custom || gotApp.Transport != custom.Transport || gotApp.Timeout != custom.Timeout || gotApp.CheckRedirect == nil {
		t.Fatal("custom app token HTTP client transport/timeout were not preserved with redirect refusal")
	}
}

func TestFetchPullPatchUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
	}))
	defer srv.Close()
	client := testClient(srv.URL)
	_, err := client.FetchPullPatch(context.Background(), 99, "octo", "example", 42, "", "")
	if err == nil || !errors.Is(err, ErrUnexpectedStatus) {
		t.Fatalf("err = %v, want ErrUnexpectedStatus (unauthorized)", err)
	}
	if !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v, want 401 status in message", err)
	}
}

func TestFetchPullPatchForbidden(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"Resource not accessible by integration"}`))
	}))
	defer srv.Close()
	client := testClient(srv.URL)
	_, err := client.FetchPullPatch(context.Background(), 99, "octo", "example", 42, "", "")
	if err == nil || !errors.Is(err, ErrUnexpectedStatus) {
		t.Fatalf("err = %v, want ErrUnexpectedStatus (forbidden)", err)
	}
	if !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v, want 403 status in message", err)
	}
}

func TestAppTokenSourceUnauthorized(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	parsed, err := ParseAppPrivateKey(pemBytes)
	if err != nil {
		t.Fatalf("ParseAppPrivateKey: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/app/installations/99/access_tokens" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
	}))
	defer srv.Close()
	source := &AppTokenSource{BaseURL: srv.URL, AppID: "12345", PrivateKey: parsed}
	_, err = source.Token(context.Background(), 99)
	if err == nil || !errors.Is(err, ErrUnexpectedStatus) {
		t.Fatalf("err = %v, want ErrUnexpectedStatus (unauthorized token request)", err)
	}
	if !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v, want 401 status in message", err)
	}
}

func TestExtractLinkedIssueNumbersAndFetchIssue(t *testing.T) {
	got := ExtractLinkedIssueNumbers("Fixes #12, closes #45, resolves #12, resolves #78 and fixes #99.", 3)
	if len(got) != 3 || got[0] != 12 || got[1] != 45 || got[2] != 78 {
		t.Fatalf("ExtractLinkedIssueNumbers = %v, want [12 45 78]", got)
	}
	if empty := ExtractLinkedIssueNumbers("no references here", 3); len(empty) != 0 {
		t.Fatalf("expected empty slice, got %v", empty)
	}

	longBody := strings.Repeat("a", 2500)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/octo/example/issues/12":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number":   12,
				"title":    "Timeout on stalled socket",
				"state":    "open",
				"html_url": "https://github.com/octo/example/issues/12",
				"body":     longBody,
				"labels": []map[string]string{
					{"name": "l1"}, {"name": "l2"}, {"name": "l3"}, {"name": "l4"},
					{"name": "l5"}, {"name": "l6"}, {"name": "l7"}, {"name": "l8"}, {"name": "l9"},
				},
			})
		case "/repos/octo/example/issues/13":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number":       13,
				"title":        "A pull request disguised as issue",
				"pull_request": map[string]string{"url": "https://api.github.com/repos/octo/example/pulls/13"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := testClient(srv.URL)
	issue, err := client.FetchIssue(context.Background(), 99, "octo", "example", 12)
	if err != nil {
		t.Fatalf("FetchIssue(12): %v", err)
	}
	if issue == nil || issue.Number != 12 || len(issue.Labels) != 8 || len(issue.BodyExcerpt) > 2048 {
		t.Fatalf("unexpected issue: %+v (bodyLen=%d)", issue, len(issue.BodyExcerpt))
	}
	prResp, err := client.FetchIssue(context.Background(), 99, "octo", "example", 13)
	if err != nil {
		t.Fatalf("FetchIssue(13): %v", err)
	}
	if prResp != nil {
		t.Fatalf("expected nil for PR response, got %+v", prResp)
	}
}

func TestGHESBasePathPaginationAndServerHostLinks(t *testing.T) {
	var srvURL string
	var fileRequests atomic.Int32
	firstPage := make([]pullFile, 100)
	for i := range firstPage {
		hunk := fmt.Sprintf("@@ -1 +1 @@\n-old %d\n+new %d", i, i)
		firstPage[i] = pullFile{Filename: fmt.Sprintf("page1-%d.go", i), Status: "modified", Patch: &hunk}
	}
	lastHunk := "@@ -1 +1 @@\n-old last\n+new last"
	lastPage := []pullFile{{Filename: "last.go", Status: "added", Patch: &lastHunk}}

	checkHeaders := func(r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("%s missing auth header: %q", r.URL.Path, r.Header.Get("Authorization"))
			return false
		}
		if r.Header.Get("X-GitHub-Api-Version") != APIVersion {
			t.Errorf("%s API version = %q, want %q", r.URL.Path, r.Header.Get("X-GitHub-Api-Version"), APIVersion)
			return false
		}
		if !strings.HasPrefix(r.URL.Path, "/api/v3/") {
			t.Errorf("request escaped GHES base path: %s", r.URL.Path)
			return false
		}
		return true
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v3/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		if !checkHeaders(r) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintf(w, `{"number":42,"title":"GHES PR","body":"Fixes #12","html_url":%q,"user":{"login":"alice"},"state":"open","draft":false,"head":{"sha":"2222222222222222222222222222222222222222","ref":"feature"},"base":{"sha":"1111111111111111111111111111111111111111","ref":"main"}}`, srvURL+"/octo/example/pull/42")
	})
	mux.HandleFunc("GET /api/v3/repos/octo/example/pulls/42/files", func(w http.ResponseWriter, r *http.Request) {
		if !checkHeaders(r) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if got := r.URL.Query().Get("per_page"); got != "100" {
			t.Errorf("per_page = %q, want 100", got)
		}
		fileRequests.Add(1)
		switch r.URL.Query().Get("page") {
		case "1":
			_ = json.NewEncoder(w).Encode(firstPage)
		case "2":
			_ = json.NewEncoder(w).Encode(lastPage)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("GET /api/v3/repos/octo/example/issues/12", func(w http.ResponseWriter, r *http.Request) {
		if !checkHeaders(r) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"number": 12, "title": "Timeout on GHES", "state": "open",
			"html_url": srvURL + "/octo/example/issues/12", "body": "bounded body",
			"labels": []map[string]string{{"name": "bug"}},
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request outside GHES API base: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL

	client := testClient(srv.URL + "/api/v3/")
	ctx := context.Background()
	pull, err := client.FetchPull(ctx, 99, "octo", "example", 42)
	if err != nil {
		t.Fatalf("FetchPull: %v", err)
	}
	if pull.HTMLURL != srvURL+"/octo/example/pull/42" || pull.Number != 42 || pull.Author != "alice" {
		t.Fatalf("pull = %+v, want server-host PR link", pull)
	}
	patch, err := client.FetchPullPatch(ctx, 99, "octo", "example", 42, "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222")
	if err != nil {
		t.Fatalf("FetchPullPatch: %v", err)
	}
	if !strings.Contains(string(patch), "diff --git a/page1-0.go b/page1-0.go") || !strings.Contains(string(patch), "diff --git a/last.go b/last.go") || fileRequests.Load() != 2 {
		t.Fatalf("pagination over GHES base path failed: requests=%d patchLen=%d", fileRequests.Load(), len(patch))
	}
	issue, err := client.FetchIssue(ctx, 99, "octo", "example", 12)
	if err != nil {
		t.Fatalf("FetchIssue: %v", err)
	}
	if issue == nil || issue.HTMLURL != srvURL+"/octo/example/issues/12" || issue.Number != 12 {
		t.Fatalf("issue = %+v, want server-host issue link", issue)
	}
}

func TestAppTokenSourceGHESBasePath(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	parsed, err := ParseAppPrivateKey(pemBytes)
	if err != nil {
		t.Fatalf("ParseAppPrivateKey: %v", err)
	}
	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v3/app/installations/99/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || len(r.Header.Get("Authorization")) <= len("Bearer ") {
			t.Errorf("Authorization = %q, want Bearer JWT", r.Header.Get("Authorization"))
		}
		if r.Header.Get("X-GitHub-Api-Version") != APIVersion {
			t.Errorf("API version = %q, want %q", r.Header.Get("X-GitHub-Api-Version"), APIVersion)
		}
		if r.Header.Get("Accept") != "application/vnd.github+json" {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		_, _ = w.Write([]byte(`{"token":"ghes-installation-token","expires_at":"2999-01-01T00:00:00Z"}`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected GHES token request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	source := &AppTokenSource{BaseURL: srv.URL + "/api/v3/", AppID: "12345", PrivateKey: parsed}
	tok, err := source.Token(context.Background(), 99)
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if tok != "ghes-installation-token" {
		t.Fatalf("token = %q", tok)
	}
	tok2, err := source.Token(context.Background(), 99)
	if err != nil || tok2 != tok {
		t.Fatalf("cached Token = %q, %v", tok2, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("token requests = %d, want 1 (cached)", calls.Load())
	}
}
