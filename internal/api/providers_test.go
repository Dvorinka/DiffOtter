package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func clearLegacyProviderEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"DIFFOTTER_PROVIDER_URL",
		"DIFFOTTER_PROVIDER_MODEL",
		"DIFFOTTER_PROVIDER_API_KEY",
		"DIFFOTTER_PROVIDER_API_KEY_FILE",
		"DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP",
		"DIFFOTTER_PROVIDER_FREE_ONLY",
		"DIFFOTTER_PROVIDER_FALLBACK_MODELS",
		"DIFFOTTER_PROVIDER_FALLBACK_MODEL",
		"DIFFOTTER_PROVIDER_FALLBACK_URL",
		"DIFFOTTER_PROVIDER_FALLBACK_API_KEY",
		"DIFFOTTER_PROVIDER_ROUTES",
		"DIFFOTTER_PROVIDER_ROUTE_TIMEOUT",
	} {
		t.Setenv(key, "")
	}
}

func providersTestMux(t *testing.T, ms *MemStore) *http.ServeMux {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), ".diffotter.config.json")
	envPath := filepath.Join(t.TempDir(), "operator.env")
	t.Setenv("DIFFOTTER_ENV_FILE", envPath)
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", Workspace: "ws1", Version: "3.2.0"}), WithConfigPath(cfgPath))
	mux := http.NewServeMux()
	srv.Mux(mux)
	return mux
}

func providersJSON(t *testing.T, mux *http.ServeMux, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, target, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestProvidersLegacySummaryAndImportPreservesFallbackChain(t *testing.T) {
	clearLegacyProviderEnv(t)
	secret := "sk-or-test-secret-key-1234"
	t.Setenv("DIFFOTTER_PROVIDER_URL", "https://openrouter.ai/api/v1/chat/completions")
	t.Setenv("DIFFOTTER_PROVIDER_MODEL", "vendor/primary:free")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", secret)
	t.Setenv("DIFFOTTER_PROVIDER_FREE_ONLY", "true")
	t.Setenv("DIFFOTTER_PROVIDER_FALLBACK_MODELS", "vendor/fallback-a:free,vendor/fallback-b:free")

	ms := NewMemStore()
	mux := providersTestMux(t, ms)

	rec := providersJSON(t, mux, http.MethodGet, "/v1/providers?workspace=ws1", nil)
	if rec.Code != 200 {
		t.Fatalf("GET /v1/providers = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("provider list leaked API key: %s", rec.Body.String())
	}
	var list struct {
		Providers    []map[string]any `json:"providers"`
		Count        int              `json:"count"`
		ActiveSource string           `json:"activeSource"`
		Legacy       struct {
			Configured        bool     `json:"configured"`
			Name              string   `json:"name"`
			ProviderURL       string   `json:"providerUrl"`
			ProviderModel     string   `json:"providerModel"`
			Models            []string `json:"models"`
			FallbackModels    []string `json:"fallbackModels"`
			RouteCount        int      `json:"routeCount"`
			FreeOnly          bool     `json:"freeOnly"`
			ProviderAPIKeySet bool     `json:"providerApiKeySet"`
			Active            bool     `json:"active"`
			ModelCount        int      `json:"modelCount"`
		} `json:"legacy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if list.Count != 0 || list.ActiveSource != "environment" {
		t.Fatalf("list = %+v", list)
	}
	legacy := list.Legacy
	if !legacy.Configured || !legacy.Active || !legacy.FreeOnly || !legacy.ProviderAPIKeySet {
		t.Fatalf("legacy summary flags = %+v", legacy)
	}
	if legacy.Name != "OpenRouter" || legacy.ModelCount != 3 || len(legacy.Models) != 3 || len(legacy.FallbackModels) != 2 {
		t.Fatalf("legacy summary = %+v", legacy)
	}
	if legacy.ProviderModel != "vendor/primary:free" || legacy.ProviderURL != "https://openrouter.ai/api/v1/chat/completions" {
		t.Fatalf("legacy endpoint/model = %+v", legacy)
	}

	// Public meta and authenticated boot expose the active operator chain so
	// the Overview UI can render the primary model and configured fallbacks.
	metaRec := providersJSON(t, mux, http.MethodGet, "/v1/meta", nil)
	if metaRec.Code != 200 || strings.Contains(metaRec.Body.String(), secret) {
		t.Fatalf("GET /v1/meta = %d %s", metaRec.Code, metaRec.Body.String())
	}
	var meta struct {
		ProviderSource   string   `json:"providerSource"`
		ProviderName     string   `json:"providerName"`
		PrimaryModel     string   `json:"primaryModel"`
		ModelCount       int      `json:"modelCount"`
		ProviderFreeOnly bool     `json:"providerFreeOnly"`
		FallbackModels   []string `json:"fallbackModels"`
	}
	if err := json.Unmarshal(metaRec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	if meta.ProviderSource != "environment" || meta.ProviderName != "OpenRouter" || meta.PrimaryModel != "vendor/primary:free" || meta.ModelCount != 3 || !meta.ProviderFreeOnly || len(meta.FallbackModels) != 2 {
		t.Fatalf("meta provider summary = %+v", meta)
	}
	bootRec := providersJSON(t, mux, http.MethodGet, "/v1/boot", nil)
	if bootRec.Code != 200 {
		t.Fatalf("GET /v1/boot = %d %s", bootRec.Code, bootRec.Body.String())
	}
	var boot struct {
		ProvidersCount int `json:"providersCount"`
	}
	if err := json.Unmarshal(bootRec.Body.Bytes(), &boot); err != nil {
		t.Fatalf("decode boot: %v", err)
	}
	if boot.ProvidersCount != 1 {
		t.Fatalf("boot providersCount = %d, want 1 for active operator chain", boot.ProvidersCount)
	}

	// Import the operator setup into the managed registry, preserving order.
	rec = providersJSON(t, mux, http.MethodPost, "/v1/providers?workspace=ws1", map[string]any{"importLegacy": true})
	if rec.Code != 200 {
		t.Fatalf("import legacy = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("import leaked API key: %s", rec.Body.String())
	}
	var imported struct {
		Imported []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			KeySet  bool   `json:"keySet"`
			BaseURL string `json:"baseUrl"`
		} `json:"imported"`
		Count        int    `json:"count"`
		ActiveSource string `json:"activeSource"`
		Routing      struct {
			ProviderIDs        []string `json:"providerIds"`
			Step               string   `json:"step"`
			FailoverConditions struct {
				Timeout bool `json:"timeout"`
			} `json:"failoverConditions"`
		} `json:"routing"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &imported); err != nil {
		t.Fatalf("decode import: %v", err)
	}
	if imported.Count != 3 || len(imported.Imported) != 3 || imported.ActiveSource != "registry" {
		t.Fatalf("import result = %+v", imported)
	}
	if imported.Routing.Step != "default" || len(imported.Routing.ProviderIDs) != 3 || !imported.Routing.FailoverConditions.Timeout {
		t.Fatalf("import routing = %+v", imported.Routing)
	}
	seenNames := map[string]bool{}
	for i, p := range imported.Imported {
		if !p.KeySet || p.BaseURL != "https://openrouter.ai/api/v1/chat/completions" {
			t.Fatalf("imported provider %d = %+v", i, p)
		}
		if !strings.Contains(p.Name, "OpenRouter") {
			t.Fatalf("imported provider %d name = %q", i, p.Name)
		}
		if imported.Routing.ProviderIDs[i] != p.ID {
			t.Fatalf("routing order %d = %q, want %q", i, imported.Routing.ProviderIDs[i], p.ID)
		}
		seenNames[p.Name] = true
	}
	for _, want := range []string{
		"OpenRouter (vendor/primary:free)",
		"OpenRouter (vendor/fallback-a:free)",
		"OpenRouter (vendor/fallback-b:free)",
	} {
		if !seenNames[want] {
			t.Fatalf("missing imported provider %q in %+v", want, seenNames)
		}
	}

	// A second import is idempotent and the registry now takes precedence.
	rec = providersJSON(t, mux, http.MethodPost, "/v1/providers?workspace=ws1", map[string]any{"importLegacy": true})
	if rec.Code != 200 {
		t.Fatalf("second import = %d %s", rec.Code, rec.Body.String())
	}
	rec = providersJSON(t, mux, http.MethodGet, "/v1/providers?workspace=ws1", nil)
	var after struct {
		Count        int    `json:"count"`
		ActiveSource string `json:"activeSource"`
		Legacy       struct {
			Active bool `json:"active"`
		} `json:"legacy"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &after)
	if after.Count != 3 || after.ActiveSource != "registry" || after.Legacy.Active {
		t.Fatalf("after second import = %+v body=%s", after, rec.Body.String())
	}

	// Models carry the imported model id for pricing and fallback visibility.
	firstID := imported.Imported[0].ID
	rec = providersJSON(t, mux, http.MethodGet, "/v1/providers/"+firstID+"/models", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "operator_config") || !strings.Contains(rec.Body.String(), "vendor/primary:free") {
		t.Fatalf("imported models = %d %s", rec.Code, rec.Body.String())
	}
}

func TestProvidersLegacySummaryRouteTreeAndImport(t *testing.T) {
	clearLegacyProviderEnv(t)
	t.Setenv("DIFFOTTER_PROVIDER_URL", "https://openrouter.ai/api/v1/chat/completions")
	t.Setenv("DIFFOTTER_PROVIDER_MODEL", "vendor/root:free")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "sk-or-route-secret")
	t.Setenv("DIFFOTTER_PROVIDER_FREE_ONLY", "true")
	t.Setenv("DIFFOTTER_PROVIDER_ROUTES", `[{"id":"backup","parentId":"primary","model":"vendor/route:free","credential":"primary"}]`)

	ms := NewMemStore()
	mux := providersTestMux(t, ms)
	rec := providersJSON(t, mux, http.MethodGet, "/v1/providers?workspace=ws1", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"routeCount":1`) || !strings.Contains(rec.Body.String(), `"id":"backup"`) || strings.Contains(rec.Body.String(), "sk-or-route-secret") {
		t.Fatalf("route summary = %d %s", rec.Code, rec.Body.String())
	}
	rec = providersJSON(t, mux, http.MethodPost, "/v1/providers?workspace=ws1", map[string]any{"importLegacy": true})
	if rec.Code != 200 {
		t.Fatalf("route import = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Count != 2 {
		t.Fatalf("route import count = %d body=%s", out.Count, rec.Body.String())
	}
}

func TestProvidersImportLegacyWithoutSetupIsRejected(t *testing.T) {
	clearLegacyProviderEnv(t)
	ms := NewMemStore()
	mux := providersTestMux(t, ms)
	rec := providersJSON(t, mux, http.MethodPost, "/v1/providers?workspace=ws1", map[string]any{"importLegacy": true})
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid-input") {
		t.Fatalf("empty import = %d %s, want 400 invalid-input", rec.Code, rec.Body.String())
	}
}
