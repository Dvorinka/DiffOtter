package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
)

func clearProviderAPITestEnv(t *testing.T) {
	t.Helper()
	clearSupportAPITestEnv(t)
	t.Setenv("DIFFOTTER_PROVIDER_FREE_ONLY", "")
	t.Setenv("DIFFOTTER_PROVIDER_ROUTES", "")
	t.Setenv("DIFFOTTER_CONFIG", "")
}

func TestSetupProviderFreeOnlyAndRoutesContract(t *testing.T) {
	clearProviderAPITestEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "op.config.json")
	ms := NewDemoStore()
	srv := New(ms, WithConfigPath(cfgPath), WithMeta(ServerMeta{
		Mode: "demo", SampleData: true, ShadowOnly: true, Version: "2.0.0", Workspace: "shadow",
	}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	exact := configstore.FreeOnlyProviderEndpoint

	routes := []map[string]any{
		{"id": "child-a", "parentId": "primary", "model": "vendor/a:free"},
		{"id": "child-b", "parentId": "primary", "model": "vendor/b:free", "endpoint": exact, "credential": "none"},
		{"id": "child-a1", "parentId": "child-a", "model": "vendor/a1:free", "credential": "fallback"},
	}
	resp, raw := doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup", map[string]any{
		"providerUrl":         exact,
		"providerModel":       "vendor/root:free",
		"providerApiKey":      "or-primary-secret",
		"providerFreeOnly":    true,
		"providerRoutes":      routes,
		"fallbackModels":      []string{},
		"fallbackProviderUrl": "",
		"autoPublishMode":     "off",
	})
	requireStatus(t, resp, 200)
	if strings.Contains(string(raw), "or-primary-secret") {
		t.Fatalf("POST setup leaked provider key: %s", raw)
	}

	resp, raw = doAPIJSON(t, http.MethodGet, ts.URL+"/v1/setup", nil)
	requireStatus(t, resp, 200)
	if strings.Contains(string(raw), "or-primary-secret") {
		t.Fatalf("GET setup leaked provider key: %s", raw)
	}
	if !strings.Contains(string(raw), `"providerFreeOnly":true`) || !strings.Contains(string(raw), `"providerRoutes":[`) {
		t.Fatalf("GET setup missing providerFreeOnly/providerRoutes: %s", raw)
	}
	var got SetupConfigResponse
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !got.ProviderFreeOnly || got.ProviderAPIKey != configstore.RedactedPlaceholder || len(got.ProviderRoutes) != 3 {
		t.Fatalf("setup response = %+v", got)
	}
	wantRoutes := []configstore.ProviderRoute{
		{ID: "child-a", ParentID: "primary", Model: "vendor/a:free"},
		{ID: "child-b", ParentID: "primary", Model: "vendor/b:free", Endpoint: exact, Credential: "none"},
		{ID: "child-a1", ParentID: "child-a", Model: "vendor/a1:free", Credential: "fallback"},
	}
	for i, want := range wantRoutes {
		if got.ProviderRoutes[i] != want {
			t.Fatalf("route[%d] = %+v, want %+v", i, got.ProviderRoutes[i], want)
		}
	}

	// Verify is offline and reports the validated free-only route tree.
	resp, raw = doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup/verify", nil)
	requireStatus(t, resp, 200)
	var vr setupVerifyResponse
	if err := json.Unmarshal(raw, &vr); err != nil {
		t.Fatal(err)
	}
	if !vr.Healthy {
		t.Fatalf("valid free-only setup unhealthy: %+v", vr)
	}
	foundProvider := false
	for _, c := range vr.Checks {
		if c.Name == "provider" {
			foundProvider = true
			if c.Status != "ok" || !strings.Contains(c.Detail, "3 route node(s)") || !strings.Contains(c.Detail, "free-only") {
				t.Fatalf("provider check = %+v", c)
			}
		}
	}
	if !foundProvider {
		t.Fatalf("missing provider check: %+v", vr)
	}
	if strings.Contains(string(raw), "or-primary-secret") {
		t.Fatalf("verify leaked provider key: %s", raw)
	}

	huge := make([]map[string]any, configstore.MaxProviderRoutes+1)
	for i := range huge {
		huge[i] = map[string]any{"id": fmt.Sprintf("r%d", i), "parentId": "primary", "model": "vendor/m:free"}
	}
	invalidPayloads := []struct {
		name string
		body map[string]any
	}{
		{"duplicate id", map[string]any{"providerUrl": exact, "providerModel": "vendor/root:free", "providerFreeOnly": true, "providerRoutes": []map[string]any{
			{"id": "a", "parentId": "primary", "model": "vendor/a:free"},
			{"id": "a", "parentId": "primary", "model": "vendor/b:free"},
		}}},
		{"cycle", map[string]any{"providerUrl": exact, "providerModel": "vendor/root:free", "providerFreeOnly": true, "providerRoutes": []map[string]any{
			{"id": "a", "parentId": "b", "model": "vendor/a:free"},
			{"id": "b", "parentId": "a", "model": "vendor/b:free"},
		}}},
		{"orphan", map[string]any{"providerUrl": exact, "providerModel": "vendor/root:free", "providerFreeOnly": true, "providerRoutes": []map[string]any{
			{"id": "a", "parentId": "missing", "model": "vendor/a:free"},
		}}},
		{"reserved id", map[string]any{"providerUrl": exact, "providerModel": "vendor/root:free", "providerFreeOnly": true, "providerRoutes": []map[string]any{
			{"id": "primary", "parentId": "primary", "model": "vendor/a:free"},
		}}},
		{"huge routes", map[string]any{"providerUrl": exact, "providerModel": "vendor/root:free", "providerFreeOnly": true, "providerRoutes": huge}},
		{"invalid credential", map[string]any{"providerUrl": exact, "providerModel": "vendor/root:free", "providerFreeOnly": true, "providerRoutes": []map[string]any{
			{"id": "a", "parentId": "primary", "model": "vendor/a:free", "credential": "owner"},
		}}},
		{"paid route in free-only", map[string]any{"providerUrl": exact, "providerModel": "vendor/root:free", "providerFreeOnly": true, "providerRoutes": []map[string]any{
			{"id": "a", "parentId": "primary", "model": "vendor/a"},
		}}},
		{"route endpoint override in free-only", map[string]any{"providerUrl": exact, "providerModel": "vendor/root:free", "providerFreeOnly": true, "providerRoutes": []map[string]any{
			{"id": "a", "parentId": "primary", "model": "vendor/a:free", "endpoint": "https://other.example.test/v1/chat/completions"},
		}}},
		{"paid primary in free-only", map[string]any{"providerUrl": exact, "providerModel": "vendor/root", "providerFreeOnly": true}},
		{"wrong endpoint in free-only", map[string]any{"providerUrl": "https://openrouter.ai/api/v1/chat/completions/", "providerModel": "vendor/root:free", "providerFreeOnly": true}},
		{"paid fallback in free-only", map[string]any{"providerUrl": exact, "providerModel": "vendor/root:free", "providerFreeOnly": true, "fallbackModels": []string{"vendor/paid"}}},
		{"fallback url override in free-only", map[string]any{"providerUrl": exact, "providerModel": "vendor/root:free", "providerFreeOnly": true, "fallbackProviderUrl": "https://other.example.test/v1/chat/completions"}},
		{"private http override in free-only", map[string]any{"providerUrl": exact, "providerModel": "vendor/root:free", "providerFreeOnly": true, "providerAllowPrivateHttp": true}},
		{"support model in free-only", map[string]any{"providerUrl": exact, "providerModel": "vendor/root:free", "providerFreeOnly": true, "supportProvider": "jev"}},
	}
	for _, tc := range invalidPayloads {
		t.Run(tc.name, func(t *testing.T) {
			resp, raw := doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup", tc.body)
			requireStatus(t, resp, 400)
			if strings.Contains(string(raw), "or-primary-secret") {
				t.Fatalf("error leaked provider key: %s", raw)
			}
		})
	}

	// Failed writes must not alter the saved valid config.
	saved, err := configstore.Read(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.ProviderFreeOnly || len(saved.ProviderRoutes) != 3 || saved.ProviderAPIKey != "or-primary-secret" {
		t.Fatalf("invalid POST mutated config: %+v", configstore.Redacted(saved))
	}

	// A manually edited free-only config with paid support is unhealthy and
	// explicitly fails support-model verification (no support request dialed).
	if err := configstore.Write(cfgPath, configstore.Config{
		ProviderURL: exact, ProviderModel: "vendor/root:free", ProviderFreeOnly: true, SupportProvider: "jev",
	}); err != nil {
		t.Fatal(err)
	}
	resp, raw = doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup/verify", nil)
	requireStatus(t, resp, 200)
	vr = setupVerifyResponse{}
	if err := json.Unmarshal(raw, &vr); err != nil {
		t.Fatal(err)
	}
	if vr.Healthy {
		t.Fatalf("free-only config with support model reported healthy: %+v", vr)
	}
	foundSupportFail := false
	for _, c := range vr.Checks {
		if c.Name == "support-model" && c.Status == "fail" && strings.Contains(c.Detail, "support") {
			foundSupportFail = true
		}
	}
	if !foundSupportFail {
		t.Fatalf("expected support-model fail under free-only, got %+v", vr)
	}

	// Empty route tree is returned as an empty array, never null, and legacy
	// fallbackModels stay available when no tree is configured.
	if err := configstore.Write(cfgPath, configstore.Config{
		ProviderURL: "http://127.0.0.1:11434/v1/chat/completions", ProviderModel: "root", FallbackModels: []string{"legacy-fb"},
	}); err != nil {
		t.Fatal(err)
	}
	resp, raw = doAPIJSON(t, http.MethodGet, ts.URL+"/v1/setup", nil)
	requireStatus(t, resp, 200)
	if strings.Contains(string(raw), `"providerRoutes":null`) || !strings.Contains(string(raw), `"providerRoutes":[]`) || !strings.Contains(string(raw), `"fallbackModels":["legacy-fb"]`) {
		t.Fatalf("legacy/empty setup JSON = %s", raw)
	}
	resp, raw = doAPIJSON(t, http.MethodPost, ts.URL+"/v1/setup/verify", nil)
	requireStatus(t, resp, 200)
	vr = setupVerifyResponse{}
	if err := json.Unmarshal(raw, &vr); err != nil {
		t.Fatal(err)
	}
	if !vr.Healthy {
		t.Fatalf("legacy fallbackModels config unhealthy: %+v", vr)
	}
	foundLegacy := false
	for _, c := range vr.Checks {
		if c.Name == "provider" && c.Status == "ok" && strings.Contains(c.Detail, "1 fallback model(s)") {
			foundLegacy = true
		}
	}
	if !foundLegacy {
		t.Fatalf("legacy fallback model check missing: %+v", vr)
	}
}
