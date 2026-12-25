package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/jev"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func clearSupportTestEnv(t *testing.T) {
	t.Helper()
	clearEgressEnv(t)
}

func TestBuildSupportVerifierShorthandAndValidation(t *testing.T) {
	clearSupportTestEnv(t)
	v, err := buildSupportVerifier(supportBuildConfig{})
	if err != nil || v != nil {
		t.Fatalf("unconfigured support = (%v, %v), want (nil, nil)", v, err)
	}

	// Provider shorthand "jev" expands model and OpenRouter Decisions endpoint.
	v, err = buildSupportVerifier(supportBuildConfig{Provider: "jev"})
	if err != nil || v == nil {
		t.Fatalf("jev shorthand = (%v, %v)", v, err)
	}
	if v.ID() != "jev:"+jev.DefaultModel+":"+v.ID()[len("jev:"+jev.DefaultModel+":"):] || !strings.HasPrefix(v.ID(), "jev:"+jev.DefaultModel+":") {
		t.Fatalf("jev shorthand ID = %q", v.ID())
	}
	if ident, ok := v.(engine.SupportIdentity); !ok || ident.SupportProvider() != "jev" || ident.SupportModel() != jev.DefaultModel {
		t.Fatalf("jev shorthand identity = %#v", v)
	}
	// Model value "jev" also expands.
	v2, err := buildSupportVerifier(supportBuildConfig{Model: "jev"})
	if err != nil || v2 == nil || !strings.HasPrefix(v2.ID(), "jev:"+jev.DefaultModel+":") {
		t.Fatalf("model shorthand = (%v, %v)", v2, err)
	}

	if _, err := buildSupportVerifier(supportBuildConfig{Provider: "decisions"}); err == nil || !strings.Contains(err.Error(), "support endpoint is required") {
		t.Fatalf("missing endpoint err = %v", err)
	}
	if _, err := buildSupportVerifier(supportBuildConfig{Provider: "decisions", URL: "http://127.0.0.1:9/decisions"}); err == nil || !strings.Contains(err.Error(), "support model is required") {
		t.Fatalf("missing model err = %v", err)
	}
	if _, err := buildSupportVerifier(supportBuildConfig{Provider: "bogus", URL: "https://example.test/d", Model: "m"}); err == nil || !strings.Contains(err.Error(), "unsupported support provider") {
		t.Fatalf("bad provider err = %v", err)
	}
	if _, err := buildSupportVerifier(supportBuildConfig{Provider: "decisions", URL: "https://metadata.google.internal/d", Model: "m"}); err == nil {
		t.Fatal("metadata support URL accepted")
	}
	if _, err := buildSupportVerifier(supportBuildConfig{Provider: "jev", URL: "http://127.0.0.1:9000/d", Model: "typesafe/jev-1.14", ProviderOnly: []string{"google"}}); !errors.Is(err, jev.ErrProviderDisallowed) {
		t.Fatalf("disallowed provider err = %v, want ErrProviderDisallowed", err)
	}
	if _, err := buildSupportVerifier(supportBuildConfig{Provider: "jev", Timeout: -time.Second}); err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("negative timeout err = %v", err)
	}
	if _, err := buildSupportVerifier(supportBuildConfig{Provider: "jev", MaxFindings: -1}); err == nil || !strings.Contains(err.Error(), "max findings") {
		t.Fatalf("negative max findings err = %v", err)
	}
}

func supportDecisionServer(t *testing.T, authSeen *atomic.Value) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authSeen != nil {
			authSeen.Store(r.Header.Get("Authorization"))
		}
		var req jev.Request
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &req)
		answers := make(map[string]jev.Answer, len(req.Questions))
		for key := range req.Questions {
			conf := 0.92
			answers[key] = jev.Answer{
				Type:          "choice",
				Choice:        "actionable",
				Confidence:    &conf,
				Probabilities: map[string]float64{"actionable": 0.92, "likely_false_positive": 0.05, "needs_context": 0.03},
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": answers,
			"usage":   map[string]any{"input_tokens": 50, "output_tokens": 12, "cost": 0.00025},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestBuildSupportVerifierAPIKeyHostIsolation(t *testing.T) {
	clearSupportTestEnv(t)
	var auth atomic.Value
	srv := supportDecisionServer(t, &auth)
	// Same scheme://host: support key absent, primary provider key reused.
	v, err := buildSupportVerifier(supportBuildConfig{
		Provider:       "decisions",
		URL:            srv.URL + "/decisions",
		Model:          "local/model",
		ProviderAPIKey: "primary-provider-key",
		ProviderURL:    srv.URL + "/v1/chat/completions",
	})
	if err != nil || v == nil {
		t.Fatalf("same-host build = (%v, %v)", v, err)
	}
	if _, err := v.Verify(context.Background(), engine.SupportRequest{Findings: []engine.SupportFindingInput{{
		ID: "f1", Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1, Severity: review.SeverityWarning, Category: "c", Message: "m",
	}}}); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got, _ := auth.Load().(string); got != "Bearer primary-provider-key" {
		t.Fatalf("same-host Authorization = %q, want reused primary key", got)
	}

	// SupportAPIKey takes priority even on the same host.
	var auth2 atomic.Value
	srv2 := supportDecisionServer(t, &auth2)
	v, err = buildSupportVerifier(supportBuildConfig{
		Provider:       "decisions",
		URL:            srv2.URL + "/decisions",
		Model:          "local/model",
		APIKey:         "dedicated-support-key",
		ProviderAPIKey: "primary-provider-key",
		ProviderURL:    srv2.URL + "/v1/chat/completions",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = v.Verify(context.Background(), engine.SupportRequest{Findings: []engine.SupportFindingInput{{
		ID: "f1", Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1, Severity: review.SeverityWarning, Category: "c", Message: "m",
	}}})
	if got, _ := auth2.Load().(string); got != "Bearer dedicated-support-key" {
		t.Fatalf("explicit support key Authorization = %q", got)
	}

	// Different host (here a different loopback port) never receives the
	// primary provider key.
	var auth3 atomic.Value
	other := supportDecisionServer(t, &auth3)
	v, err = buildSupportVerifier(supportBuildConfig{
		Provider:       "decisions",
		URL:            other.URL + "/decisions",
		Model:          "local/model",
		ProviderAPIKey: "primary-provider-key",
		ProviderURL:    srv.URL + "/v1/chat/completions",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = v.Verify(context.Background(), engine.SupportRequest{Findings: []engine.SupportFindingInput{{
		ID: "f1", Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1, Severity: review.SeverityWarning, Category: "c", Message: "m",
	}}})
	if got, _ := auth3.Load().(string); got != "" {
		t.Fatalf("cross-host Authorization = %q, want no primary key reuse", got)
	}
}

func TestReviewSupportFlagsAdvisoryOutputAndRejections(t *testing.T) {
	clearSupportTestEnv(t)
	srv := supportDecisionServer(t, nil)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.go", "package a\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.go", "package a\n<<<<<<< HEAD\n")

	code, out, errOut := runCLI(t, repo, "review", "--format", "json",
		"--support-model", "jev", "--support-url", srv.URL,
		"--support-timeout", "2s", "--support-max-findings", "5")
	if code != 0 || !strings.Contains(errOut, "support model:") {
		t.Fatalf("review support: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	result := decodeReview(t, out)
	if result.Support == nil || result.Support.Status != review.SupportSummaryCompleted ||
		result.Support.CheckedCount != 1 || result.Support.VerifiedCount != 1 ||
		result.Support.ActionableCount != 1 || !result.Support.CostKnown || result.Support.CostUSD != 0.00025 ||
		!result.Support.AdvisoryOnly {
		t.Fatalf("result support = %+v", result.Support)
	}
	if len(result.Findings) != 1 || result.Findings[0].Support == nil ||
		result.Findings[0].Support.Assessment != review.SupportAssessmentActionable ||
		result.Findings[0].Support.Confidence != 0.92 || !result.Findings[0].Support.Advisory {
		t.Fatalf("finding support = %+v", result.Findings)
	}
	if result.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("verdict = %q", result.Verdict)
	}

	// Markdown and text render advisory support sections.
	code, out, errOut = runCLI(t, repo, "review", "--format", "markdown",
		"--support-model", "jev", "--support-url", srv.URL)
	if code != 0 || !strings.Contains(out, "Support (advisory only)") || !strings.Contains(out, "Supporting decision model (advisory only)") {
		t.Fatalf("markdown support render: code=%d stderr=%q out=%q", code, errOut, out)
	}

	// Reject --support-url without --support-model.
	code, _, errOut = runCLI(t, repo, "review", "--support-url", srv.URL)
	if code != 2 || !strings.Contains(errOut, "--support-url requires --support-model") {
		t.Fatalf("url without model: code=%d stderr=%q", code, errOut)
	}
	// Reject combining support flags with --pr.
	code, _, errOut = runCLI(t, repo, "review", "--pr", "octo/repo#1", "--support-model", "jev")
	if code != 2 || !strings.Contains(errOut, "--pr cannot be combined") {
		t.Fatalf("pr + support: code=%d stderr=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, repo, "review", "--pr", "octo/repo#1", "--support-url", srv.URL, "--support-model", "jev")
	if code != 2 || !strings.Contains(errOut, "--pr cannot be combined") {
		t.Fatalf("pr + support url: code=%d stderr=%q", code, errOut)
	}
	// Validate empty/non-positive support flag values.
	for _, args := range [][]string{
		{"review", "--support-model", ""},
		{"review", "--support-model", "jev", "--support-url", ""},
		{"review", "--support-model", "jev", "--support-timeout", "0s"},
		{"review", "--support-model", "jev", "--support-max-findings", "0"},
	} {
		code, _, errOut = runCLI(t, repo, args...)
		if code != 2 || errOut == "" {
			t.Fatalf("args %v: code=%d stderr=%q, want validation exit 2", args, code, errOut)
		}
	}
}

func TestReviewSupportOutageStaysAdvisoryAndRedacted(t *testing.T) {
	clearSupportTestEnv(t)
	secret := "support-api-key-never-log"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("upstream-secret-body-never-log"))
	}))
	defer srv.Close()
	t.Setenv("DIFFOTTER_SUPPORT_API_KEY", secret)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.go", "package a\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.go", "package a\n<<<<<<< HEAD\n")

	code, out, errOut := runCLI(t, repo, "review", "--format", "json",
		"--support-model", "jev", "--support-url", srv.URL)
	if code != 0 {
		t.Fatalf("outage review code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	result := decodeReview(t, out)
	if result.State != review.StateCompleted || result.Verdict != review.VerdictNeedsAttention || len(result.Findings) != 1 {
		t.Fatalf("outage changed result: %+v", result)
	}
	if result.Support == nil || result.Support.Status != review.SupportSummaryUnavailable ||
		result.Support.UnavailableCount != 1 || len(result.Support.Errors) != 1 || result.Support.Errors[0] != "http_error" {
		t.Fatalf("outage support = %+v", result.Support)
	}
	if result.Findings[0].Support == nil || result.Findings[0].Support.Status != review.SupportStatusUnavailable || result.Findings[0].Support.Reason != "http_error" {
		t.Fatalf("outage finding support = %+v", result.Findings[0].Support)
	}
	for _, leak := range []string{secret, "upstream-secret-body-never-log"} {
		if strings.Contains(out, leak) || strings.Contains(errOut, leak) {
			t.Fatalf("support secret leaked in output: %s / %s", out, errOut)
		}
	}
}

func TestWorkerSupportFlagsParsingAndValidation(t *testing.T) {
	clearSupportTestEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "ops.json")
	if err := configstore.Write(cfgPath, configstore.Config{
		SupportProvider: "jev",
		SupportZDR:      func() *bool { v := false; return &v }(),
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIFFOTTER_CONFIG", cfgPath)
	var stderr bytes.Buffer
	cfg, code := parseWorkerConfig([]string{
		"--dsn", "host=127.0.0.1 dbname=x",
		"--support-model", "jev",
		"--support-url", "https://support.example.com/decisions",
		"--support-timeout", "2s",
		"--support-max-findings", "5",
		"--support-allow-private-http",
	}, &stderr)
	if code != 0 || cfg == nil {
		t.Fatalf("parseWorkerConfig: code=%d stderr=%q", code, stderr.String())
	}
	if cfg.SupportProvider != "jev" || cfg.SupportModel != "jev" || cfg.SupportURL != "https://support.example.com/decisions" ||
		cfg.SupportTimeout != 2*time.Second || cfg.SupportMaxFindings != 5 || !cfg.SupportAllowPrivate || cfg.SupportZDR == nil || *cfg.SupportZDR {
		t.Fatalf("worker support config = %+v", cfg)
	}
	// Configured support provider auto-enables without flags.
	stderr.Reset()
	cfg2, code := parseWorkerConfig([]string{"--dsn", "host=127.0.0.1 dbname=x"}, &stderr)
	if code != 0 || cfg2 == nil {
		t.Fatalf("config-only support: code=%d stderr=%q", code, stderr.String())
	}
	if cfg2.SupportProvider != "jev" {
		t.Fatalf("config-only SupportProvider = %q", cfg2.SupportProvider)
	}
	// --support-url requires a support model or configured provider.
	t.Setenv("DIFFOTTER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	stderr.Reset()
	_, code = parseWorkerConfig([]string{"--dsn", "host=127.0.0.1 dbname=x", "--support-url", "https://support.example.com/decisions"}, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "--support-url requires --support-model") {
		t.Fatalf("url without model: code=%d stderr=%q", code, stderr.String())
	}
	for _, args := range [][]string{
		{"--dsn", "host=127.0.0.1 dbname=x", "--support-model", ""},
		{"--dsn", "host=127.0.0.1 dbname=x", "--support-model", "jev", "--support-timeout", "0s"},
		{"--dsn", "host=127.0.0.1 dbname=x", "--support-model", "jev", "--support-max-findings", "0"},
		{"--dsn", "host=127.0.0.1 dbname=x", "--support-model", "jev", "--support-url", ""},
	} {
		stderr.Reset()
		if _, code := parseWorkerConfig(args, &stderr); code != 2 {
			t.Fatalf("args %v: code=%d stderr=%q, want 2", args, code, stderr.String())
		}
	}
}

func TestDoctorSupportModelChecksAndEgress(t *testing.T) {
	clearSupportTestEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")

	// Zero support config stays healthy and air-gapped.
	code, out, errOut := runCLI(t, repo, "doctor", "--offline")
	if code != 0 || errOut != "" || !strings.Contains(out, "[ok] support-model: not configured") {
		t.Fatalf("doctor clean: code=%d stderr=%q out=%q", code, errOut, out)
	}

	// Default Setup UI save sets supportZdr:true with no support model configured;
	// non-egress modifiers must not fail doctor --offline.
	zdrTrue := true
	defaultCfgPath := filepath.Join(t.TempDir(), "default-setup.json")
	if err := configstore.Write(defaultCfgPath, configstore.Config{
		SupportZDR:          &zdrTrue,
		SupportProviderOnly: []string{"typesafe/zdr"},
		SupportAllowPrivate: true,
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIFFOTTER_CONFIG", defaultCfgPath)
	code, out, errOut = runCLI(t, repo, "doctor", "--offline")
	if code != 0 || errOut != "" || !strings.Contains(out, "[ok] egress:") || !strings.Contains(out, "[ok] support-model: not configured") {
		t.Fatalf("doctor default setup modifiers: code=%d stderr=%q out=%q", code, errOut, out)
	}
	t.Setenv("DIFFOTTER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))

	// Configured support flips egress without sending a request or leaking secret.
	secret := "doctor-support-secret"
	t.Setenv("DIFFOTTER_SUPPORT_PROVIDER", "jev")
	t.Setenv("DIFFOTTER_SUPPORT_API_KEY", secret)
	code, out, errOut = runCLI(t, repo, "doctor", "--offline")
	if code != 1 || errOut != "" {
		t.Fatalf("doctor support egress: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "[fail] egress:") || !strings.Contains(out, "support provider configured") ||
		!strings.Contains(out, "support API key set") || !strings.Contains(out, "[ok] support-model:") {
		t.Fatalf("doctor support output:\n%s", out)
	}
	if strings.Contains(out, secret) {
		t.Fatalf("doctor leaked support secret:\n%s", out)
	}

	// Invalid configured support model fails the support-model check.
	t.Setenv("DIFFOTTER_SUPPORT_PROVIDER", "decisions")
	t.Setenv("DIFFOTTER_SUPPORT_URL", "https://decisions.example.com/decisions")
	t.Setenv("DIFFOTTER_SUPPORT_MODEL", "")
	code, out, errOut = runCLI(t, repo, "doctor", "--offline")
	if code != 1 || errOut != "" || !strings.Contains(out, "[fail] support-model:") {
		t.Fatalf("doctor invalid support: code=%d stderr=%q out=%q", code, errOut, out)
	}
}

func TestSetupSupportModelCheckAndInteractiveCopy(t *testing.T) {
	clearSupportTestEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "ops.json")
	t.Setenv("DIFFOTTER_CONFIG", cfgPath)
	t.Setenv("DIFFOTTER_SUPPORT_PROVIDER", "jev")
	t.Setenv("DIFFOTTER_SUPPORT_API_KEY", "setup-support-secret")
	var out, errOut bytes.Buffer
	code := runSetup([]string{"--format", "json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("setup support configured: code=%d stderr=%q stdout=%q", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), `"name":"support-model","status":"ok"`) {
		t.Fatalf("setup missing support-model ok check: %s", out.String())
	}
	if strings.Contains(out.String(), "setup-support-secret") {
		t.Fatalf("setup leaked support secret: %s", out.String())
	}

	// Provider allowlist omission fails setup offline.
	t.Setenv("DIFFOTTER_SUPPORT_PROVIDER_ONLY", "google")
	out.Reset()
	errOut.Reset()
	code = runSetup([]string{"--format", "json"}, &out, &errOut)
	if code != 1 || !strings.Contains(out.String(), `"name":"support-model","status":"fail"`) || !strings.Contains(out.String(), "provider_not_allowed") {
		t.Fatalf("setup disallowed support: code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}

	// Help mentions the support model flags.
	code, helpOut, helpErr := runCLICapture("review", "--help")
	if code != 0 || helpErr == "" || !strings.Contains(helpOut+helpErr, "--support-model") || !strings.Contains(helpOut+helpErr, "--support-url") {
		t.Fatalf("review help: code=%d stderr=%q out=%q", code, helpErr, helpOut)
	}
	code, workerHelp, workerErr := runCLICapture("worker", "--help")
	if code != 0 || workerErr == "" || !strings.Contains(workerHelp+workerErr, "--support-model") || !strings.Contains(workerHelp+workerErr, "--support-max-findings") {
		t.Fatalf("worker help: code=%d stderr=%q out=%q", code, workerErr, workerHelp)
	}
}

func TestCompletionScriptsIncludeSupportFlags(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		code, out, errOut := runCLICapture("completion", shell)
		if code != 0 || errOut != "" {
			t.Fatalf("completion %s: code=%d stderr=%q", shell, code, errOut)
		}
		flags := []string{"--support-model", "--support-url", "--support-timeout", "--support-max-findings", "--support-allow-private-http"}
		if shell == "fish" {
			flags = []string{"-l support-model", "-l support-url", "-l support-timeout", "-l support-max-findings", "-l support-allow-private-http"}
		}
		for _, flag := range flags {
			if !strings.Contains(out, flag) {
				t.Fatalf("completion %s missing %s", shell, flag)
			}
		}
	}
}

// fakeCostProvider returns fixed usage with exact OpenRouter-style cost.
type fakeCostProvider struct{}

func (fakeCostProvider) ID() string { return "fake-cost-provider" }
func (fakeCostProvider) Review(context.Context, engine.Request) (engine.Response, error) {
	return engine.Response{Findings: nil, Usage: &review.Usage{
		Provider:     "fake-cost-provider",
		UsageKnown:   true,
		InputTokens:  10,
		OutputTokens: 5,
		TotalTokens:  15,
		CostKnown:    true,
		CostUSD:      0.123,
	}}, nil
}

// TestWorkerSupportAndDirectUsageCostPersist exercises executePendingRun with a
// real Postgres store, loopback support endpoint, and direct USD usage cost.
func TestWorkerSupportAndDirectUsageCostPersist(t *testing.T) {
	clearSupportTestEnv(t)
	pgStore, _ := openTestPostgres(t)
	ctx := context.Background()

	// Build a small patch with one deterministic finding (debug-leftover).
	patchText := "diff --git a/app.go b/app.go\n--- a/app.go\n+++ b/app.go\n@@ -1,4 +1,6 @@\n package main\n \n func main() {\n+\tdebugger;\n \tprintln(\"hi\")\n }\n"
	// Create workspace/installation/repository/snapshot/run through the store.
	ws := &store.Workspace{Name: "support-worker-ws"}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	inst := &store.Installation{ID: 999001, AccountLogin: "octo", AccountType: "Organization", RepositorySelection: "all", AccessState: store.InstallationActive}
	if err := pgStore.UpsertInstallation(ctx, inst); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: inst.ID, ProviderRepository: "support-worker-repo",
		Owner: "octo", Name: "support-worker", FullName: "octo/support-worker",
		RepositorySelection: "all", AccessState: store.RepositoryActive,
	}
	if err := pgStore.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	snap := &store.Snapshot{
		RepositoryID: repo.ID, Mode: snapshot.ModeBase,
		Base: "1111111111111111111111111111111111111111", Head: "2222222222222222222222222222222222222222",
		PatchDigest: "sha256:support-worker", Patch: []byte(patchText), Complete: true,
		CreatedAt: time.Now().UTC(),
	}
	if err := pgStore.CreateSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	run := &store.Run{SnapshotID: snap.ID, PolicyRevision: "local-review-v1", PolicySource: "built-in", State: review.StatePending, Verdict: review.VerdictUnknown}
	if err := pgStore.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}

	srv := supportDecisionServer(t, nil)
	verifier, err := buildSupportVerifier(supportBuildConfig{
		Provider: "decisions", URL: srv.URL + "/decisions", Model: "local/jev",
	})
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	_ = out
	worker := &postgresWorker{
		store:           pgStore,
		provider:        fakeCostProvider{},
		supportVerifier: verifier,
		policySource:    "built-in",
	}
	// executePendingRun needs operator Cost env unset to prove CostKnown direct use.
	t.Setenv("DIFFOTTER_PROVIDER_INPUT_COST_PER_1M", "")
	t.Setenv("DIFFOTTER_PROVIDER_OUTPUT_COST_PER_1M", "")
	suffix, ok, err := worker.executePendingRun(ctx, repo, inst, snap, run)
	if err != nil || !ok {
		t.Fatalf("executePendingRun: ok=%v err=%v suffix=%q", ok, err, suffix)
	}
	if !strings.Contains(suffix, "outcome=completed/needs_attention") || !strings.Contains(suffix, "support=completed/1") {
		t.Fatalf("worker suffix = %q", suffix)
	}
	storedRun, err := pgStore.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedRun.State != review.StateCompleted || storedRun.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("stored run state/verdict = %s/%s", storedRun.State, storedRun.Verdict)
	}
	if storedRun.Support == nil || storedRun.Support.Status != review.SupportSummaryCompleted || storedRun.Support.CheckedCount != 1 || storedRun.Support.ActionableCount != 1 {
		t.Fatalf("stored run support = %+v", storedRun.Support)
	}
	if storedRun.Usage == nil || !storedRun.Usage.CostKnown || storedRun.Usage.CostUSD != 0.123 || !storedRun.Usage.UsageKnown {
		t.Fatalf("stored run usage = %+v", storedRun.Usage)
	}
	findings, err := pgStore.ListFindings(ctx, run.ID)
	if err != nil || len(findings) != 1 {
		t.Fatalf("stored findings = %+v err=%v", findings, err)
	}
	if findings[0].Support == nil || findings[0].Support.Status != review.SupportStatusVerified ||
		findings[0].Support.Assessment != review.SupportAssessmentActionable || !findings[0].Support.Advisory {
		t.Fatalf("stored finding support = %+v", findings[0].Support)
	}
	_ = errOut
}
