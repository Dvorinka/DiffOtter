package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandleGetSovereigntyAirGappedAndRedacted(t *testing.T) {
	for _, key := range []string{
		"DIFFOTTER_PROVIDER_URL", "DIFFOTTER_PROVIDER_API_KEY",
		"DIFFOTTER_PROVIDER_FALLBACK_MODELS", "DIFFOTTER_PROVIDER_FALLBACK_URL", "DIFFOTTER_PROVIDER_FALLBACK_API_KEY",
		"DIFFOTTER_GITHUB_APP_ID", "DIFFOTTER_GITHUB_APP_PRIVATE_KEY", "DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE",
		"DIFFOTTER_GITHUB_TOKEN", "DIFFOTTER_GITHUB_API_URL",
		"DIFFOTTER_GITLAB_TOKEN", "DIFFOTTER_GITLAB_API_URL",
		"DIFFOTTER_FORGEJO_TOKEN", "DIFFOTTER_FORGEJO_API_URL",
		"DIFFOTTER_BITBUCKET_TOKEN", "DIFFOTTER_BITBUCKET_API_URL",
		"DIFFOTTER_AZUREDEVOPS_TOKEN", "DIFFOTTER_AZUREDEVOPS_API_URL",
		"DIFFOTTER_PARCELOT_URL", "DIFFOTTER_PARCELOT_TOKEN",
		"DIFFOTTER_SUPPORT_PROVIDER", "DIFFOTTER_SUPPORT_URL", "DIFFOTTER_SUPPORT_MODEL",
		"DIFFOTTER_SUPPORT_API_KEY", "DIFFOTTER_SUPPORT_ALLOW_PRIVATE_HTTP",
		"DIFFOTTER_SUPPORT_ZDR", "DIFFOTTER_SUPPORT_PROVIDER_ONLY",
		"DIFFOTTER_OUTBOX_DESTINATIONS",
		"DIFFOTTER_OIDC_ISSUER", "DIFFOTTER_OIDC_CLIENT_ID",
		"DIFFOTTER_PUBLISH_ENABLED", "DIFFOTTER_AUTO_PUBLISH_MODE",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("DIFFOTTER_CONFIG", t.TempDir()+"/missing.json")

	srv := New(NewDemoStore(), WithAPIToken(""), WithMeta(ServerMeta{
		Mode:                "local",
		ShadowOnly:          true,
		Version:             "2.0.0",
		Workspace:           "local",
		LocalStatePersisted: true,
	}))
	mux := http.NewServeMux()
	srv.Mux(mux)

	req := httptest.NewRequest(http.MethodGet, "/v1/system/sovereignty", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/system/sovereignty = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var report SovereigntyReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if !report.AirGapped || report.ActiveEgressCount != 0 {
		t.Fatalf("expected air-gapped report, got %+v", report)
	}
	if report.StorageMode != "local_file" || report.AuthMode != "loopback" {
		t.Fatalf("unexpected storage/auth modes: %+v", report)
	}
	if report.FrontendExternalOrigins != 0 || report.GoDirectDependencies != 3 || report.BuiltinAnalyzers < 20 {
		t.Fatalf("unexpected dependency/analyzer stats: %+v", report)
	}

	// Configured secrets must flip active flag without leaking values.
	secret := "super-secret-sovereignty-token-value"
	t.Setenv("DIFFOTTER_GITLAB_TOKEN", secret)
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/v1/system/sovereignty", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET /v1/system/sovereignty (egress) = %d", rec2.Code)
	}
	body := rec2.Body.String()
	if strings.Contains(body, secret) {
		t.Fatalf("sovereignty report leaked secret: %s", body)
	}
	var report2 SovereigntyReport
	if err := json.Unmarshal([]byte(body), &report2); err != nil {
		t.Fatal(err)
	}
	if report2.AirGapped || report2.ActiveEgressCount != 1 {
		t.Fatalf("expected active egress count 1, got %+v", report2)
	}

	// Supporting decision model flips only its boolean/categorical switch
	// without leaking the API key or restricted words in the JSON output.
	t.Setenv("DIFFOTTER_GITLAB_TOKEN", "")
	supportSecret := "support-secret-key-never-leak"
	t.Setenv("DIFFOTTER_SUPPORT_PROVIDER", "jev")
	t.Setenv("DIFFOTTER_SUPPORT_URL", "https://openrouter.ai/api/v1/decisions")
	t.Setenv("DIFFOTTER_SUPPORT_API_KEY", supportSecret)
	rec3 := httptest.NewRecorder()
	mux.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/v1/system/sovereignty", nil))
	if rec3.Code != http.StatusOK {
		t.Fatalf("GET /v1/system/sovereignty (support) = %d", rec3.Code)
	}
	body3 := rec3.Body.String()
	if strings.Contains(body3, supportSecret) {
		t.Fatalf("sovereignty report leaked support API key: %s", body3)
	}
	lower := strings.ToLower(body3)
	for _, forbidden := range []string{`"token"`, `"secret"`, `"dsn"`, "http://", "https://", "postgres://"} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("sovereignty JSON contains forbidden pattern %q: %s", forbidden, body3)
		}
	}
	var report3 SovereigntyReport
	if err := json.Unmarshal([]byte(body3), &report3); err != nil {
		t.Fatal(err)
	}
	foundSupport := false
	for _, sw := range report3.EgressSwitches {
		if sw.ID == "support_model" {
			foundSupport = true
			if !sw.Active || sw.Label != "Supporting decision model" || sw.Category != "model" || sw.EnvHint != "DIFFOTTER_SUPPORT_URL" {
				t.Fatalf("support_model switch = %+v", sw)
			}
		}
	}
	if !foundSupport {
		t.Fatalf("support_model switch missing from %+v", report3.EgressSwitches)
	}
	if report3.AirGapped || report3.ActiveEgressCount != 1 {
		t.Fatalf("expected active egress count 1 for support switch, got %+v", report3)
	}
}
