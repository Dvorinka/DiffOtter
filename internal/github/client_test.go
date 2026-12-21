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
	"testing"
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
	patch, err := client.FetchPullPatch(ctx, 99, "octo", "example", 42)
	if err != nil {
		t.Fatalf("FetchPullPatch: %v", err)
	}
	want := "diff --git a/a.go b/a.go\n" + patch1 + "\n"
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
	if _, err := client.FetchPullPatch(context.Background(), 99, "octo", "example", 42); !errors.Is(err, ErrPatchTooLarge) {
		t.Fatalf("err = %v, want ErrPatchTooLarge", err)
	}

	srv2 := fakeGitHub(t, "2222222222222222222222222222222222222222", [][]pullFile{
		{{Filename: "bin.dat", Status: "modified", Patch: nil}},
	})
	client2 := testClient(srv2.URL)
	if _, err := client2.FetchPullPatch(context.Background(), 99, "octo", "example", 42); !errors.Is(err, ErrPatchUnavailable) {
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
	patch, err := testClient(srv.URL).FetchPullPatch(context.Background(), 99, "octo", "example", 42)
	if err != nil {
		t.Fatalf("FetchPullPatch: %v", err)
	}
	if !strings.Contains(string(patch), "diff --git a/last.txt b/last.txt") || !strings.Contains(string(patch), "diff --git a/f0.txt b/f0.txt") {
		t.Fatalf("patch missing pages, len=%d", len(patch))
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
