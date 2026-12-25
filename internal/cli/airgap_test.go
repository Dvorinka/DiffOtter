package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/webui"
)

// egressGuardTransport fails any HTTP request whose target host is not
// loopback and records each blocked attempt. It stands in for a blocked
// outbound network: with the guard installed, any non-loopback egress attempt
// fails the test instead of leaving the machine.
type egressGuardTransport struct {
	base       http.RoundTripper
	violations *atomic.Int32
	mu         sync.Mutex
	hosts      []string
}

func (g *egressGuardTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := req.URL.Hostname()
	if !airgapHostIsLoopback(host) {
		g.violations.Add(1)
		g.mu.Lock()
		g.hosts = append(g.hosts, host)
		g.mu.Unlock()
		return nil, fmt.Errorf("airgap guard: blocked non-loopback request to %q", host)
	}
	return g.base.RoundTrip(req)
}

func airgapHostIsLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// installEgressGuard replaces http.DefaultTransport for the duration of the
// test and returns the violation counter. Clients that do not set an explicit
// Transport (the provider, forge, OIDC and setup clients) all dial through
// http.DefaultTransport, so the guard covers every HTTP egress path in the
// binary.
func installEgressGuard(t *testing.T) *atomic.Int32 {
	t.Helper()
	violations := &atomic.Int32{}
	original := http.DefaultTransport
	http.DefaultTransport = &egressGuardTransport{base: original, violations: violations}
	t.Cleanup(func() { http.DefaultTransport = original })
	return violations
}

// TestAirgapCaptureReviewAPIAndUIWithEgressGuard proves that capture
// (diff/snapshot), deterministic review, the local API and the embedded UI all
// work with zero non-loopback egress: a guard fails any non-loopback HTTP
// request, a negative control proves the guard fires, and the whole workflow
// then runs with the counter at zero. It needs no database and no network and
// runs in CI with `go test ./internal/cli -run TestAirgap`.
func TestAirgapCaptureReviewAPIAndUIWithEgressGuard(t *testing.T) {
	clearEgressEnv(t)
	violations := installEgressGuard(t)

	// Negative control: the guard must block a non-loopback request.
	if _, err := http.Get("http://192.0.2.1:9/probe"); err == nil {
		t.Fatal("guard did not block a non-loopback request")
	}
	if violations.Load() != 1 {
		t.Fatalf("guard violations = %d, want 1 after negative control", violations.Load())
	}
	violations.Store(0)

	// Capture and deterministic review on a local Git fixture.
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "two\n")

	code, out, errOut := runCLI(t, repo, "diff")
	if code != 0 || errOut != "" || !strings.Contains(out, "diff --git a/a.txt b/a.txt") {
		t.Fatalf("diff: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	code, out, errOut = runCLI(t, repo, "review", "--format", "json")
	if code == 2 || code == 3 || errOut != "" {
		t.Fatalf("review: code=%d stderr=%q", code, errOut)
	}
	var result struct {
		SchemaVersion int    `json:"schemaVersion"`
		State         string `json:"state"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("review output is not a result JSON: %v\n%s", err, out)
	}
	if result.SchemaVersion != 1 || result.State != "completed" {
		t.Fatalf("review result = %+v", result)
	}

	// The offline audit confirms no egress is configured for this workflow.
	code, out, errOut = runCLI(t, repo, "doctor", "--offline")
	if code != 0 || errOut != "" || !strings.Contains(out, "[ok] egress:") {
		t.Fatalf("doctor --offline: code=%d stderr=%q stdout=%q", code, errOut, out)
	}

	// Local API and embedded UI over loopback only.
	server := api.New(api.NewDemoStore(), api.WithMeta(api.ServerMeta{Mode: "demo", Version: "test"}))
	mux := http.NewServeMux()
	server.Mux(mux)
	uiHandler, err := webui.Handler()
	if err != nil {
		t.Fatalf("webui handler: %v", err)
	}
	mux.Handle("/", uiHandler)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	for _, path := range []string{"/v1/health", "/v1/readyz", "/v1/meta", "/"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		var sb strings.Builder
		_, _ = io.Copy(&sb, io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d", path, resp.StatusCode)
		}
		if path == "/" && !strings.Contains(sb.String(), "<title>DiffOtter") {
			t.Fatalf("UI index did not serve the embedded SPA: %q", sb.String()[:200])
		}
	}

	if violations.Load() != 0 {
		t.Fatalf("airgap guard recorded %d non-loopback egress attempt(s)", violations.Load())
	}
}
