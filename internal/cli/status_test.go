package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/api"
)

func TestStatusFromAPI(t *testing.T) {
	srv := api.New(api.NewDemoStore(), api.WithMeta(api.ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	var stdout, stderr strings.Builder
	code := Run([]string{"status", "run_pr42_latest", "--api-url", ts.URL, "--format", "json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr.String())
	}
	var report statusReport
	if err := json.Unmarshal([]byte(stdout.String()), &report); err != nil {
		t.Fatalf("unmarshal status JSON: %v\n%s", err, stdout.String())
	}
	if report.Run == nil || report.Run.ID != "run_pr42_latest" || report.Run.State != api.StateCompleted {
		t.Fatalf("unexpected run: %+v", report.Run)
	}
	if report.Snapshot == nil || report.Snapshot.PullRequestNumber != 42 {
		t.Fatalf("unexpected snapshot: %+v", report.Snapshot)
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"status", "run_pr42_latest", "--api-url", ts.URL}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "state: completed") {
		t.Fatalf("text status failed: code=%d out=%s err=%s", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"status"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("expected exit 2 without run id, got %d", code)
	}
}

func TestAPIServeAndUIFlags(t *testing.T) {
	var stdout, stderr strings.Builder
	if code := Run([]string{"ui", "--help"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "Review Desk") {
		t.Fatalf("ui --help failed: code=%d out=%s err=%s", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"api", "serve", "--demo", "--local"}, &stdout, &stderr); code != 2 {
		t.Fatalf("expected exit 2 for conflicting sources, got %d", code)
	}
}
