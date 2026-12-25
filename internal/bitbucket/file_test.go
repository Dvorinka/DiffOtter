package bitbucket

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
	var gotPaths []string
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.URL.EscapedPath())
		gotAuth = r.Header.Get("Authorization")
		switch r.URL.EscapedPath() {
		case "/2.0/repositories/octo/lib":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"mainbranch":{"name":"main"}}`)
		case "/2.0/repositories/octo/lib/src/main/docs/usage.md":
			_, _ = fmt.Fprint(w, "bb content\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{
		BaseURL: srv.URL + "/2.0",
		Token: func(context.Context, int64) (string, error) {
			return "bb-token", nil
		},
	}
	fc, err := client.FetchFile(context.Background(), 5, "octo", "lib", "docs/usage.md", 1024)
	if err != nil {
		t.Fatalf("FetchFile() error = %v", err)
	}
	if string(fc.Content) != "bb content\n" {
		t.Fatalf("Content = %q", fc.Content)
	}
	if len(gotPaths) != 2 {
		t.Fatalf("requests = %v, want metadata then src", gotPaths)
	}
	if gotPaths[0] != "/2.0/repositories/octo/lib" || gotPaths[1] != "/2.0/repositories/octo/lib/src/main/docs/usage.md" {
		t.Fatalf("paths = %v", gotPaths)
	}
	if gotAuth != "Bearer bb-token" {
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
	client := &Client{BaseURL: srv.URL + "/2.0"}
	for _, path := range []string{"../secret", "/etc/passwd", "a/../../b", "docs/*.md", "a\\b", ""} {
		if _, err := client.FetchFile(context.Background(), 5, "o", "r", path, 1024); err == nil {
			t.Fatalf("FetchFile(%q) = nil error, want rejection", path)
		}
	}
	if requests != 0 {
		t.Fatalf("rejected paths made %d requests, want 0", requests)
	}
}

func TestFetchFileSizeCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/2.0/repositories/octo/lib":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"mainbranch":{"name":"main"}}`)
		default:
			_, _ = fmt.Fprint(w, strings.Repeat("x", 2048))
		}
	}))
	defer srv.Close()
	client := &Client{BaseURL: srv.URL + "/2.0"}
	_, err := client.FetchFile(context.Background(), 5, "octo", "lib", "big.txt", 100)
	if !errors.Is(err, forge.ErrFileTooLarge) {
		t.Fatalf("FetchFile() error = %v, want ErrFileTooLarge", err)
	}
}

func TestFetchFileMissingMainbranch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{}`)
	}))
	defer srv.Close()
	client := &Client{BaseURL: srv.URL + "/2.0"}
	_, err := client.FetchFile(context.Background(), 5, "octo", "lib", "a.txt", 1024)
	if err == nil || !strings.Contains(err.Error(), "mainbranch") {
		t.Fatalf("FetchFile() error = %v, want mainbranch error", err)
	}
}
