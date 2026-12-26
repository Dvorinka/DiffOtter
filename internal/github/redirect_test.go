package github

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestClientsRefuseRedirectsWithoutLeakingToken(t *testing.T) {
	var targetHits atomic.Int64
	var leaked atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		if strings.Contains(r.Header.Get("Authorization"), "secret") {
			leaked.Store(true)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/next", http.StatusFound)
	}))
	defer redirect.Close()

	clients := map[string]*http.Client{
		"default": defaultHTTPClient(),
		"client":  (&Client{HTTP: &http.Client{}}).httpClient(),
		"app":     (&AppTokenSource{HTTP: &http.Client{}}).httpClient(),
	}
	for name, client := range clients {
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
			t.Fatalf("%s: status = %d, want 302", name, resp.StatusCode)
		}
	}
	if targetHits.Load() != 0 || leaked.Load() {
		t.Fatalf("targetHits=%d leaked=%t", targetHits.Load(), leaked.Load())
	}
}
