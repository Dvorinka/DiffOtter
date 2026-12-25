package gitlab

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
	var gotPath, gotQuery, gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		gotQuery = r.URL.RawQuery
		gotToken = r.Header.Get("PRIVATE-TOKEN")
		if r.URL.EscapedPath() != "/projects/15/repository/files/docs%2Fusage.md/raw" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, "usage text\n")
	}))
	defer srv.Close()

	client := &Client{
		BaseURL: srv.URL,
		Token: func(context.Context, int64) (string, error) {
			return "gl-token", nil
		},
	}
	fc, err := client.FetchFile(context.Background(), 15, "owner", "repo", "docs/usage.md", 1024)
	if err != nil {
		t.Fatalf("FetchFile() error = %v", err)
	}
	if string(fc.Content) != "usage text\n" {
		t.Fatalf("Content = %q", fc.Content)
	}
	if gotPath != "/projects/15/repository/files/docs%2Fusage.md/raw" {
		t.Fatalf("path = %q, want fully encoded file path", gotPath)
	}
	if gotQuery != "ref=head" {
		t.Fatalf("query = %q, want ref=head", gotQuery)
	}
	if gotToken != "gl-token" {
		t.Fatalf("PRIVATE-TOKEN = %q", gotToken)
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
		if _, err := client.FetchFile(context.Background(), 15, "o", "r", path, 1024); err == nil {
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
	_, err := client.FetchFile(context.Background(), 15, "o", "r", "big.txt", 100)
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
	_, err := client.FetchFile(context.Background(), 15, "o", "r", "missing.txt", 1024)
	if err == nil {
		t.Fatal("FetchFile() = nil error, want status error")
	}
	code, ok := forge.StatusCode(err)
	if !ok || code != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, %t; want 404", code, ok)
	}
}
