package forge

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestNoRedirectHTTPClientRefusesRedirect(t *testing.T) {
	var targetHits atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Errorf("Authorization leaked to redirect target: %q", r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/next", http.StatusFound)
	}))
	defer redirect.Close()

	custom := &http.Client{Timeout: 5 * time.Second}
	for name, client := range map[string]*http.Client{
		"default": NoRedirectHTTPClient(nil, 5*time.Second),
		"custom":  NoRedirectHTTPClient(custom, time.Second),
	} {
		req, err := http.NewRequest(http.MethodGet, redirect.URL, nil)
		if err != nil {
			t.Fatalf("%s: request: %v", name, err)
		}
		req.Header.Set("Authorization", "Bearer secret-token")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s: Do: %v", name, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("%s: status = %d, want 302 from original response", name, resp.StatusCode)
		}
	}
	if targetHits.Load() != 0 {
		t.Fatalf("redirect target was reached %d times", targetHits.Load())
	}
	if got := NoRedirectHTTPClient(nil, 7*time.Second).Timeout; got != 7*time.Second {
		t.Fatalf("default timeout = %v, want 7s", got)
	}
	if got := NoRedirectHTTPClient(custom, 7*time.Second).Timeout; got != 5*time.Second {
		t.Fatalf("custom timeout = %v, want preserved 5s", got)
	}
}
