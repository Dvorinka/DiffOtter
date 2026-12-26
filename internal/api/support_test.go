package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func clearSupportAPITestEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"DIFFOTTER_PROVIDER_URL", "DIFFOTTER_PROVIDER_MODEL", "DIFFOTTER_PROVIDER_API_KEY",
		"DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP", "DIFFOTTER_PROVIDER_FALLBACK_MODELS",
		"DIFFOTTER_PROVIDER_FALLBACK_URL", "DIFFOTTER_PROVIDER_FALLBACK_API_KEY",
		"DIFFOTTER_SUPPORT_PROVIDER", "DIFFOTTER_SUPPORT_URL", "DIFFOTTER_SUPPORT_MODEL",
		"DIFFOTTER_SUPPORT_API_KEY", "DIFFOTTER_SUPPORT_ALLOW_PRIVATE_HTTP",
		"DIFFOTTER_SUPPORT_ZDR", "DIFFOTTER_SUPPORT_PROVIDER_ONLY",
		"DIFFOTTER_GITHUB_APP_ID", "DIFFOTTER_GITHUB_APP_PRIVATE_KEY", "DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE",
		"DIFFOTTER_GITHUB_WEBHOOK_SECRET", "DIFFOTTER_GITHUB_API_URL", "DIFFOTTER_GITHUB_INSTALLATION_ID",
		"DIFFOTTER_DSN", "DIFFOTTER_API_TOKEN", "DIFFOTTER_API_URL",
		"DIFFOTTER_PUBLISH_ENABLED", "DIFFOTTER_AUTO_PUBLISH_MODE",
	} {
		t.Setenv(k, "")
	}
}

func doAPIJSON(t *testing.T, method, url string, payload any) (*http.Response, []byte) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

func TestSetupSupportFieldsRedactionValidationAndOfflineVerify(t *testing.T) {
	clearSupportAPITestEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "op.config.json")
	ms := NewDemoStore()
	srv := New(ms, WithConfigPath(cfgPath), WithMeta(ServerMeta{
		Mode: "demo", SampleData: true, ShadowOnly: true, Version: "2.0.0", Workspace: "shadow",
	}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Metadata support URL is rejected by the shared SSRF guard.
	resp, _ := doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup", map[string]any{
		"supportProvider": "decisions",
		"supportUrl":      "https://metadata.google.internal/decisions",
		"supportModel":    "local/model",
		"autoPublishMode": "off",
	})
	requireStatus(t, resp, 400)

	resp, raw := doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup", map[string]any{
		"providerUrl":             "http://127.0.0.1:11434/v1/chat/completions",
		"providerModel":           "qwen2.5-coder:32b",
		"fallbackModels":          []string{},
		"fallbackProviderUrl":     "",
		"supportProvider":         "jev",
		"supportUrl":              "http://127.0.0.1:9999/decisions",
		"supportModel":            "typesafe/jev-1.14",
		"supportApiKey":           "support-secret-value",
		"supportAllowPrivateHttp": true,
		"supportZdr":              false,
		"supportProviderOnly":     []string{"typesafe/zdr"},
		"autoPublishMode":         "off",
	})
	requireStatus(t, resp, 200)
	if strings.Contains(string(raw), "support-secret-value") {
		t.Fatalf("save response leaked support secret: %s", raw)
	}

	resp, raw = doAPIJSON(t, http.MethodGet, ts.URL+"/v1/setup", nil)
	requireStatus(t, resp, 200)
	if strings.Contains(string(raw), "support-secret-value") {
		t.Fatalf("GET /v1/setup leaked support secret: %s", raw)
	}
	var got SetupConfigResponse
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !got.SupportAPIKeySet || got.SupportProvider != "jev" || got.SupportURL != "http://127.0.0.1:9999/decisions" ||
		got.SupportModel != "typesafe/jev-1.14" || !got.SupportAllowPrivate || got.SupportZDR ||
		len(got.SupportProviderOnly) != 1 || got.SupportProviderOnly[0] != "typesafe/zdr" {
		t.Fatalf("setup response = %+v", got)
	}
	if got.SupportAPIKey != configstore.RedactedPlaceholder {
		t.Fatalf("supportApiKey = %q, want redacted placeholder", got.SupportAPIKey)
	}

	// Redacted/blank update preserves the stored secret; explicit clear removes it.
	resp, _ = doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup", map[string]any{
		"providerUrl":             "http://127.0.0.1:11434/v1/chat/completions",
		"providerModel":           "qwen2.5-coder:32b",
		"fallbackModels":          []string{},
		"fallbackProviderUrl":     "",
		"supportProvider":         "jev",
		"supportUrl":              "http://127.0.0.1:9999/decisions",
		"supportModel":            "typesafe/jev-1.14",
		"supportApiKey":           configstore.RedactedPlaceholder,
		"supportAllowPrivateHttp": true,
		"supportZdr":              false,
		"supportProviderOnly":     []string{"typesafe/zdr"},
		"autoPublishMode":         "off",
	})
	requireStatus(t, resp, 200)
	saved, err := configstore.Read(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if saved.SupportAPIKey != "support-secret-value" || saved.SupportZDR == nil || *saved.SupportZDR {
		t.Fatalf("preserved support config = %+v", saved)
	}

	// Verify is offline: the unbound loopback support endpoint is never dialed.
	resp, raw = doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup/verify", nil)
	requireStatus(t, resp, 200)
	var vr setupVerifyResponse
	if err := json.Unmarshal(raw, &vr); err != nil {
		t.Fatal(err)
	}
	foundSupportOK := false
	for _, c := range vr.Checks {
		if c.Name == "support-model" {
			if c.Status != "ok" {
				t.Fatalf("support-model check = %+v, want ok", c)
			}
			foundSupportOK = true
		}
	}
	if !foundSupportOK {
		t.Fatalf("verify response missing support-model check: %+v", vr)
	}
	if strings.Contains(string(raw), "support-secret-value") {
		t.Fatalf("verify leaked support secret: %s", raw)
	}

	// Provider allowlist omitting TypeSafe fails closed with categorical reason.
	resp, _ = doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup", map[string]any{
		"providerUrl":         "http://127.0.0.1:11434/v1/chat/completions",
		"providerModel":       "qwen2.5-coder:32b",
		"fallbackModels":      []string{},
		"fallbackProviderUrl": "",
		"supportProvider":     "jev",
		"supportUrl":          "http://127.0.0.1:9999/decisions",
		"supportModel":        "typesafe/jev-1.14",
		"supportProviderOnly": []string{"google"},
		"autoPublishMode":     "off",
		"clearSecrets":        map[string]bool{"supportApiKey": true},
	})
	requireStatus(t, resp, 200)
	saved, _ = configstore.Read(cfgPath)
	if saved.SupportAPIKey != "" {
		t.Fatalf("clearSecrets supportApiKey did not clear: %q", saved.SupportAPIKey)
	}
	resp, raw = doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup/verify", nil)
	requireStatus(t, resp, 200)
	_ = json.Unmarshal(raw, &vr)
	foundSupportFail := false
	for _, c := range vr.Checks {
		if c.Name == "support-model" && c.Status == "fail" && strings.Contains(c.Detail, "provider_not_allowed") {
			foundSupportFail = true
		}
	}
	if !foundSupportFail {
		t.Fatalf("expected support-model fail with provider_not_allowed, got %+v", vr)
	}

	// Explicit decisions provider without supportModel must fail instead of defaulting to OpenRouter.
	resp, _ = doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup", map[string]any{
		"providerUrl":         "http://127.0.0.1:11434/v1/chat/completions",
		"providerModel":       "qwen2.5-coder:32b",
		"fallbackModels":      []string{},
		"fallbackProviderUrl": "",
		"supportProvider":     "decisions",
		"supportUrl":          "http://127.0.0.1:9999/decisions",
		"supportModel":        "",
		"supportProviderOnly": []string{},
		"autoPublishMode":     "off",
	})
	requireStatus(t, resp, 200)
	resp, raw = doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup/verify", nil)
	requireStatus(t, resp, 200)
	vr = setupVerifyResponse{}
	_ = json.Unmarshal(raw, &vr)
	foundMissingModel := false
	for _, c := range vr.Checks {
		if c.Name == "support-model" && c.Status == "fail" && strings.Contains(c.Detail, "support model is required") {
			foundMissingModel = true
		}
	}
	if !foundMissingModel {
		t.Fatalf("expected support-model fail for missing decisions model, got %+v", vr)
	}

	// Shorthand supportModel="jev" expands to the default OpenRouter Jev endpoint and model.
	resp, _ = doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup", map[string]any{
		"providerUrl":         "http://127.0.0.1:11434/v1/chat/completions",
		"providerModel":       "qwen2.5-coder:32b",
		"fallbackModels":      []string{},
		"fallbackProviderUrl": "",
		"supportProvider":     "",
		"supportUrl":          "",
		"supportModel":        "jev",
		"supportProviderOnly": []string{},
		"autoPublishMode":     "off",
	})
	requireStatus(t, resp, 200)
	resp, raw = doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup/verify", nil)
	requireStatus(t, resp, 200)
	vr = setupVerifyResponse{}
	_ = json.Unmarshal(raw, &vr)
	foundShorthandOK := false
	for _, c := range vr.Checks {
		if c.Name == "support-model" && c.Status == "ok" {
			foundShorthandOK = true
		}
	}
	if !foundShorthandOK {
		t.Fatalf("expected support-model ok for jev shorthand, got %+v", vr)
	}
}

func TestDemoSupportSeedServedInAPIAndExports(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "2.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	resp, raw := doAPIJSON(t, http.MethodGet, ts.URL+"/v1/runs/run_pr42_latest?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var run Run
	if err := json.Unmarshal(raw, &run); err != nil {
		t.Fatal(err)
	}
	if run.Support == nil || run.Support.Status != review.SupportSummaryCompleted ||
		run.Support.CheckedCount != 1 || run.Support.ActionableCount != 1 ||
		!run.Support.CostKnown || run.Support.CostUSD != 0.00042 || !run.Support.AdvisoryOnly {
		t.Fatalf("demo run support = %+v", run.Support)
	}

	resp, raw = doAPIJSON(t, http.MethodGet, ts.URL+"/v1/runs/run_pr42_latest/findings?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var page FindingPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	var supported, unsupported *Finding
	for _, f := range page.Findings {
		switch f.ID {
		case "f_pr42_extra":
			supported = f
		case "f_pr42_info":
			unsupported = f
		}
	}
	if supported == nil || supported.Support == nil || supported.Support.Status != review.SupportStatusVerified ||
		supported.Support.Assessment != review.SupportAssessmentActionable || supported.Support.Confidence != 0.91 ||
		supported.Support.Model != "typesafe/jev-1.14" || !supported.Support.Advisory {
		t.Fatalf("demo finding support = %+v", supported)
	}
	if unsupported == nil || unsupported.Support != nil {
		t.Fatalf("unsupported demo finding = %+v", unsupported)
	}

	resp, raw = doAPIJSON(t, http.MethodGet, ts.URL+"/v1/runs/run_pr42_latest/export?format=json&workspace=shadow", nil)
	requireStatus(t, resp, 200)
	if !strings.Contains(string(raw), `"support"`) || !strings.Contains(string(raw), `"actionable"`) || !strings.Contains(string(raw), `"advisoryOnly": true`) {
		t.Fatalf("json export missing support: %s", raw)
	}
	resp, raw = doAPIJSON(t, http.MethodGet, ts.URL+"/v1/runs/run_pr42_latest/export?format=markdown&workspace=shadow", nil)
	requireStatus(t, resp, 200)
	md := string(raw)
	if !strings.Contains(md, "Support (advisory only)") || !strings.Contains(md, "Supporting decision model (advisory only)") || !strings.Contains(md, "Advisory only") && !strings.Contains(md, "advisory only") {
		t.Fatalf("markdown export missing advisory support: %s", md)
	}
	resp, raw = doAPIJSON(t, http.MethodGet, ts.URL+"/v1/runs/run_pr42_latest/export?format=sarif&workspace=shadow", nil)
	requireStatus(t, resp, 200)
	if !strings.Contains(string(raw), `"diffotterSupportAssessment": "actionable"`) || !strings.Contains(string(raw), `"diffotterSupportAdvisory": "true"`) {
		t.Fatalf("sarif export missing additive support properties: %s", raw)
	}
}

func TestMemStoreUpdateRunSupportAndFindingSupportClone(t *testing.T) {
	ms := NewDemoStore()
	summary := &review.SupportSummary{
		Provider:           "jev",
		Model:              "typesafe/jev-1.14",
		Status:             review.SupportSummaryPartial,
		CheckedCount:       2,
		VerifiedCount:      1,
		ActionableCount:    1,
		AbstainedCount:     1,
		UsageKnown:         false,
		UnknownUsageReason: "synthetic",
		CostKnown:          false,
		UnknownCostReason:  "synthetic",
		AdvisoryOnly:       true,
		Errors:             []string{"timeout"},
	}
	if err := ms.UpdateRunSupport(context.Background(), "run_pr43_clean", summary); err != nil {
		t.Fatalf("UpdateRunSupport: %v", err)
	}
	got, err := ms.GetRun(context.Background(), "run_pr43_clean")
	if err != nil || got.Support == nil || got.Support.Status != review.SupportSummaryPartial || len(got.Support.Errors) != 1 {
		t.Fatalf("GetRun support = %+v err=%v", got, err)
	}
	got.Support.Errors[0] = "mutated"
	again, _ := ms.GetRun(context.Background(), "run_pr43_clean")
	if again.Support.Errors[0] != "timeout" {
		t.Fatal("GetRun returned shared support summary slice")
	}
	if err := ms.UpdateRunSupport(context.Background(), "run_pr43_clean", &review.SupportSummary{Status: review.SupportSummaryCompleted, AdvisoryOnly: true}); err == nil {
		t.Fatal("invalid summary accepted by UpdateRunSupport")
	}
	if err := ms.UpdateRunSupport(context.Background(), "missing_run", summary); err != store.ErrNotFound {
		t.Fatalf("missing run err = %v, want ErrNotFound", err)
	}
	if err := ms.UpdateRunSupport(context.Background(), "run_pr43_clean", nil); err != nil {
		t.Fatalf("clear support: %v", err)
	}
	cleared, _ := ms.GetRun(context.Background(), "run_pr43_clean")
	if cleared.Support != nil {
		t.Fatalf("cleared support = %+v", cleared.Support)
	}

	// CompleteRun persists finding support and ListFindings clones it.
	run := &store.Run{ID: "run_support_mem", SnapshotID: "snap_pr43_clean", PolicyRevision: "local-review-v1", State: review.StatePending, Verdict: review.VerdictUnknown}
	if err := ms.CreateRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	finding := &store.Finding{
		RunID:    run.ID,
		Severity: review.SeverityWarning,
		Category: "correctness",
		Message:  "Synthetic support finding.",
		Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
		Support: &review.FindingSupport{
			Provider:      "jev",
			Model:         "typesafe/jev-1.14",
			Status:        review.SupportStatusVerified,
			Assessment:    review.SupportAssessmentActionable,
			Confidence:    0.9,
			Probability:   0.9,
			Probabilities: map[string]float64{"actionable": 0.9},
			Advisory:      true,
		},
	}
	if err := ms.CompleteRun(context.Background(), run.ID, review.StateCompleted, review.VerdictNeedsAttention,
		review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, nil, nil, nil, nil, nil, []*store.Finding{finding}); err != nil {
		t.Fatal(err)
	}
	findings, err := ms.ListFindings(context.Background(), run.ID)
	if err != nil || len(findings) != 1 || findings[0].Support == nil || findings[0].Support.Assessment != review.SupportAssessmentActionable {
		t.Fatalf("ListFindings support = %+v err=%v", findings, err)
	}
	findings[0].Support.Probabilities["actionable"] = 0
	findings[0].Support.Assessment = "mutated"
	againFindings, _ := ms.ListFindings(context.Background(), run.ID)
	if againFindings[0].Support.Probabilities["actionable"] != 0.9 || againFindings[0].Support.Assessment != review.SupportAssessmentActionable {
		t.Fatal("ListFindings returned shared finding support map")
	}
}
