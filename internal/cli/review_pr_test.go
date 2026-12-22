package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

func TestParsePRTarget(t *testing.T) {
	valid := []struct {
		raw    string
		owner  string
		repo   string
		number int
	}{
		{"octo/payments-api#42", "octo", "payments-api", 42},
		{"https://github.com/octo/payments-api/pull/42", "octo", "payments-api", 42},
		{"github.com/octo/payments-api/pull/42/files", "octo", "payments-api", 42},
	}
	for _, tc := range valid {
		got, err := parsePRTarget(tc.raw)
		if err != nil {
			t.Fatalf("parsePRTarget(%q) error: %v", tc.raw, err)
		}
		if got.Owner != tc.owner || got.Repo != tc.repo || got.Number != tc.number {
			t.Fatalf("parsePRTarget(%q) = %+v, want %s/%s#%d", tc.raw, got, tc.owner, tc.repo, tc.number)
		}
	}
	for _, bad := range []string{"", "octo/repo", "octo/repo#abc", "octo/repo#0", "https://github.com/octo/repo/issues/42"} {
		if _, err := parsePRTarget(bad); err == nil {
			t.Fatalf("parsePRTarget(%q) expected error", bad)
		}
	}
}

func TestReviewPRViaAPIShowsAndReruns(t *testing.T) {
	isolateConfigFile(t)
	t.Setenv("DIFFOTTER_API_TOKEN", "pr-test-token")
	srv := api.New(api.NewDemoStore(), api.WithMeta(api.ServerMeta{
		Mode: "demo", SampleData: true, ShadowOnly: true, Version: Version, Workspace: "shadow",
	}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// JSON output + fail-on warning returns exit 1 for PR #42.
	var out, errOut strings.Builder
	code := Run([]string{
		"review", "--pr", "https://github.com/octo/payments-api/pull/42",
		"--api-url", ts.URL, "--workspace", "shadow",
		"--format", "json", "--fail-on", "warning", "--quiet",
	}, &out, &errOut)
	if code != 1 {
		t.Fatalf("review --pr exit=%d, want 1; stdout=%s stderr=%s", code, out.String(), errOut.String())
	}
	if errOut.String() != "" {
		t.Fatalf("expected --quiet to silence stderr notices, got %q", errOut.String())
	}
	var res review.Result
	if err := json.Unmarshal([]byte(out.String()), &res); err != nil {
		t.Fatalf("invalid json stdout: %v\n%s", err, out.String())
	}
	if res.Verdict != review.VerdictNeedsAttention || len(res.Findings) == 0 {
		t.Fatalf("unexpected result: %+v", res)
	}

	// Prompt format via shorthand target + --rerun.
	out.Reset()
	errOut.Reset()
	code = Run([]string{
		"review", "--pr", "octo/payments-api#42",
		"--api-url", ts.URL, "--workspace", "shadow",
		"--rerun", "--format", "prompt",
	}, &out, &errOut)
	if code != 0 && code != 1 {
		t.Fatalf("review --pr --rerun exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "# DiffOtter Remediation Brief") {
		t.Fatalf("prompt output missing brief heading: %s", out.String())
	}

	// Mutually exclusive flags rejected with exit 2.
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"review", "--pr", "octo/payments-api#42", "--staged"}, &out, &errOut); code != 2 {
		t.Fatalf("--pr + --staged exit=%d, want 2", code)
	}
}
