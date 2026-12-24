package forgejo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

func TestFetchFileLoopback(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		gotAuth = r.Header.Get("Authorization")
		if r.URL.EscapedPath() != "/api/v1/repos/octo/lib/raw/docs/my%20file.txt" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, "raw content\n")
	}))
	defer srv.Close()

	client := &Client{
		BaseURL: srv.URL + "/api/v1",
		Token: func(context.Context, int64) (string, error) {
			return "fj-token", nil
		},
	}
	fc, err := client.FetchFile(context.Background(), 7, "octo", "lib", "docs/my file.txt", 1024)
	if err != nil {
		t.Fatalf("FetchFile() error = %v", err)
	}
	if string(fc.Content) != "raw content\n" {
		t.Fatalf("Content = %q", fc.Content)
	}
	if gotPath != "/api/v1/repos/octo/lib/raw/docs/my%20file.txt" {
		t.Fatalf("path = %q, want encoded raw endpoint path", gotPath)
	}
	if gotAuth != "token fj-token" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
}

func TestFetchFileRejectsTraversalWithoutRequest(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.NotFound(w, r)
	}))
	defer srv.Close()
	client := &Client{BaseURL: srv.URL + "/api/v1"}
	for _, path := range []string{"../secret", "/etc/passwd", "a/../../b", "docs/*.md", "a\\b", ""} {
		if _, err := client.FetchFile(context.Background(), 7, "o", "r", path, 1024); err == nil {
			t.Fatalf("FetchFile(%q) = nil error, want rejection", path)
		}
	}
	if requests != 0 {
		t.Fatalf("rejected paths made %d requests, want 0", requests)
	}
}

func TestFetchFileSizeCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, strings.Repeat("x", 2048))
	}))
	defer srv.Close()
	client := &Client{BaseURL: srv.URL + "/api/v1"}
	_, err := client.FetchFile(context.Background(), 7, "o", "r", "big.txt", 100)
	if !errors.Is(err, forge.ErrFileTooLarge) {
		t.Fatalf("FetchFile() error = %v, want ErrFileTooLarge", err)
	}
}

func TestFetchFileNotFoundStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	client := &Client{BaseURL: srv.URL + "/api/v1"}
	_, err := client.FetchFile(context.Background(), 7, "o", "r", "missing.txt", 1024)
	if err == nil {
		t.Fatal("FetchFile() = nil error, want status error")
	}
	code, ok := forge.StatusCode(err)
	if !ok || code != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, %t; want 404", code, ok)
	}
}
