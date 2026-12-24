package github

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
	var gotPath, gotAccept, gotAuth, gotVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		gotAccept = r.Header.Get("Accept")
		gotAuth = r.Header.Get("Authorization")
		gotVersion = r.Header.Get("X-GitHub-Api-Version")
		if r.URL.EscapedPath() != "/repos/octo/lib/contents/docs/my%20file.txt" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, "# Shared lib\n")
	}))
	defer srv.Close()

	client := &Client{
		BaseURL: srv.URL,
		Token: func(context.Context, int64) (string, error) {
			return "fake-token", nil
		},
	}
	fc, err := client.FetchFile(context.Background(), 99, "octo", "lib", "docs/my file.txt", 1024)
	if err != nil {
		t.Fatalf("FetchFile() error = %v", err)
	}
	if string(fc.Content) != "# Shared lib\n" {
		t.Fatalf("Content = %q", fc.Content)
	}
	if !strings.HasPrefix(fc.Digest, "sha256:") {
		t.Fatalf("Digest = %q", fc.Digest)
	}
	if gotPath != "/repos/octo/lib/contents/docs/my%20file.txt" {
		t.Fatalf("path = %q, want encoded segment", gotPath)
	}
	if gotAccept != "application/vnd.github.raw+json" {
		t.Fatalf("Accept = %q", gotAccept)
	}
	if gotAuth != "Bearer fake-token" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotVersion != APIVersion {
		t.Fatalf("X-GitHub-Api-Version = %q", gotVersion)
	}
}

func TestFetchFileRejectsTraversalWithoutRequest(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.NotFound(w, r)
	}))
	defer srv.Close()
	client := &Client{BaseURL: srv.URL}
	for _, path := range []string{"../secret", "/etc/passwd", "a/../../b", "docs/*.md", "a\\b", ""} {
		if _, err := client.FetchFile(context.Background(), 1, "o", "r", path, 1024); err == nil {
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
	client := &Client{BaseURL: srv.URL}
	_, err := client.FetchFile(context.Background(), 1, "o", "r", "big.txt", 100)
	if !errors.Is(err, forge.ErrFileTooLarge) {
		t.Fatalf("FetchFile() error = %v, want ErrFileTooLarge", err)
	}
}

func TestFetchFileNotFoundStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	client := &Client{BaseURL: srv.URL}
	_, err := client.FetchFile(context.Background(), 1, "o", "r", "missing.txt", 1024)
	if err == nil {
		t.Fatal("FetchFile() = nil error, want status error")
	}
	code, ok := forge.StatusCode(err)
	if !ok || code != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, %t; want 404", code, ok)
	}
}

func TestFetchFileDefaultMaxBytes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, strings.Repeat("y", forge.DefaultMaxFileBytes+1))
	}))
	defer srv.Close()
	client := &Client{BaseURL: srv.URL}
	_, err := client.FetchFile(context.Background(), 1, "o", "r", "big.txt", 0)
	if !errors.Is(err, forge.ErrFileTooLarge) {
		t.Fatalf("FetchFile() error = %v, want ErrFileTooLarge with default cap", err)
	}
}
