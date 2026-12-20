package cli

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDoctorHealthyLocalReport(t *testing.T) {
	t.Setenv("DIFFOTTER_PROVIDER_URL", "")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "")
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")

	code, out, errOut := runCLI(t, repo, "doctor")
	if code != 0 || errOut != "" {
		t.Fatalf("doctor: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{
		"DiffOtter doctor", "[ok] git: ", "[ok] worktree: ", "[ok] policy: none (built-in defaults)",
		"[ok] provider: not configured", "API key not attached", "result: healthy",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("doctor text missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "[online]") || strings.Contains(out, "online:") {
		t.Fatalf("doctor must stay offline by default:\n%s", out)
	}

	code, out, errOut = runCLI(t, repo, "doctor", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("doctor json: code=%d stderr=%q", code, errOut)
	}
	var report doctorReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("doctor report invalid: %v\n%s", err, out)
	}
	if !report.Healthy || len(report.Checks) != 4 || report.PolicyRevision != "local-review-v1" {
		t.Fatalf("doctor report = %+v", report)
	}
	names := []string{"git", "worktree", "policy", "provider"}
	for i, check := range report.Checks {
		if check.Name != names[i] || check.Status != "ok" {
			t.Fatalf("check[%d] = %+v", i, check)
		}
	}
}

func TestDoctorFindsPolicyAndProviderProblems(t *testing.T) {
	t.Setenv("DIFFOTTER_PROVIDER_URL", "")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "")
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, ".diffotter.json", `{"schemaVersion": 1, "apiKey": "x"}`)

	code, out, errOut := runCLI(t, repo, "doctor")
	if code != 1 || errOut != "" || !strings.Contains(out, "[fail] policy:") ||
		!strings.Contains(out, "unknown field") || !strings.Contains(out, "result: problems found") {
		t.Fatalf("doctor invalid policy: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	// A valid policy reports ok and its effective revision.
	writeFile(t, repo, ".diffotter.json", `{"schemaVersion": 1}`)
	t.Setenv("DIFFOTTER_PROVIDER_URL", "http://example.test/v1")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "super-secret-key-value")
	code, out, errOut = runCLI(t, repo, "doctor", "--format", "json")
	if code != 1 || errOut != "" {
		t.Fatalf("doctor invalid provider: code=%d stderr=%q", code, errOut)
	}
	var report doctorReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("doctor report invalid: %v\n%s", err, out)
	}
	if report.Healthy || !strings.HasPrefix(report.PolicyRevision, "local-review-v1+policy_") {
		t.Fatalf("doctor report = %+v", report)
	}
	provider := report.Checks[3]
	if provider.Name != "provider" || provider.Status != "fail" ||
		!strings.Contains(provider.Detail, "loopback") ||
		!strings.Contains(provider.Detail, "API key attached") {
		t.Fatalf("provider check = %+v", provider)
	}
	if strings.Contains(out, "super-secret-key-value") {
		t.Fatalf("doctor leaked API key:\n%s", out)
	}

	outside := t.TempDir()
	code, out, errOut = runCLI(t, outside, "doctor")
	if code != 1 || errOut != "" || !strings.Contains(out, "[fail] worktree:") {
		t.Fatalf("doctor outside repo: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestDoctorOnlineCheckIsOptInAndSendsNothing(t *testing.T) {
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "")
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	t.Setenv("DIFFOTTER_PROVIDER_URL", server.URL+"/v1/chat/completions")

	code, out, errOut := runCLI(t, repo, "doctor", "--online")
	if code != 0 || errOut != "" {
		t.Fatalf("doctor online: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "[ok] online: reachable at ") || !strings.Contains(out, "no request sent") {
		t.Fatalf("doctor online output:\n%s", out)
	}
	if requests.Load() != 0 {
		t.Fatalf("doctor --online sent %d HTTP requests; it must only dial", requests.Load())
	}

	// Without --online the configured provider is reported but not dialed.
	code, out, errOut = runCLI(t, repo, "doctor")
	if code != 0 || errOut != "" || strings.Contains(out, "online:") {
		t.Fatalf("doctor offline with provider: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := listener.Addr().String()
	_ = listener.Close()
	t.Setenv("DIFFOTTER_PROVIDER_URL", "http://"+closedAddr+"/v1")
	code, out, errOut = runCLI(t, repo, "doctor", "--online")
	if code != 1 || errOut != "" || !strings.Contains(out, "[fail] online:") {
		t.Fatalf("doctor online unreachable: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestDoctorInputValidationAndHelp(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"doctor", "extra"}, "unexpected argument"},
		{[]string{"doctor", "--format", "xml"}, "unsupported format"},
		{[]string{"doctor", "--config="}, "--config requires a non-empty path"},
	} {
		code, _, errOut := runCLI(t, repo, tc.args...)
		if code != 2 || !strings.Contains(errOut, tc.want) {
			t.Fatalf("args %v: code=%d stderr=%q, want %q", tc.args, code, errOut, tc.want)
		}
	}
	code, out, errOut := runCLI(t, repo, "help", "doctor")
	if code != 0 || errOut != "" || !strings.Contains(out, "Usage: diffotter doctor") {
		t.Fatalf("help doctor: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}
