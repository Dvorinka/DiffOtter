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
}
