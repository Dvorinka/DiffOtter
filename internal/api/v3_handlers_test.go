package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestV3HandlersBootOverviewProvidersSettingsRules(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, ".diffotter.config.json")
	envPath := filepath.Join(dir, "operator.env")
	t.Setenv("DIFFOTTER_ENV_FILE", envPath)

	ds := NewDemoStore()
	srv := New(ds, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Workspace: "shadow", Version: "2.3.1"}), WithConfigPath(cfgPath))
	mux := http.NewServeMux()
	srv.Mux(mux)

	reqJSON := func(method, target string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, target, &buf)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Boot consolidates version, active/inactive counts, providers, and overview.
	if rec := reqJSON("GET", "/v1/boot", nil); rec.Code != 200 {
		t.Fatalf("GET /v1/boot = %d: %s", rec.Code, rec.Body.String())
	} else {
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if out["providersCount"].(float64) < 3 || out["overview"] == nil {
			t.Fatalf("unexpected boot payload: %+v", out)
		}
	}

	// Active-by-default vs ?includeInactive=true on GET /v1/repos.
	var activeRepos, allRepos RepositoryPage
	_ = json.Unmarshal(reqJSON("GET", "/v1/repos?workspace=shadow", nil).Body.Bytes(), &activeRepos)
	_ = json.Unmarshal(reqJSON("GET", "/v1/repos?workspace=shadow&includeInactive=true", nil).Body.Bytes(), &allRepos)
	if len(allRepos.Repositories) <= len(activeRepos.Repositories) {
		t.Fatalf("expected inactive repo to appear only with includeInactive=true (active=%d all=%d)", len(activeRepos.Repositories), len(allRepos.Repositories))
	}

	// Overview returns disconnected repo until dismissed.
	if rec := reqJSON("GET", "/v1/overview?workspace=shadow", nil); rec.Code != 200 {
		t.Fatalf("GET /v1/overview = %d", rec.Code)
	}
	if rec := reqJSON("POST", "/v1/repos/acme/legacy-billing/dismiss-notice", nil); rec.Code != 200 {
		t.Fatalf("dismiss-notice = %d: %s", rec.Code, rec.Body.String())
	}
	var ov map[string]any
	_ = json.Unmarshal(reqJSON("GET", "/v1/overview?workspace=shadow", nil).Body.Bytes(), &ov)
	if disc, _ := ov["disconnectedRepos"].([]any); len(disc) != 0 {
		t.Fatalf("expected 0 disconnected notices after dismiss, got %d", len(disc))
	}

	// Providers CRUD, offline detect, private HTTP guard, routing, budget, usage summary.
	if rec := reqJSON("POST", "/v1/providers/detect", map[string]string{"key": "sk-ant-test"}); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"anthropic"`) {
		t.Fatalf("detect = %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqJSON("POST", "/v1/providers", map[string]any{"name": "LAN blocked", "protocol": "openai_chat", "baseUrl": "http://10.0.0.50:8080/v1/chat/completions", "allowPrivateHttp": false}); rec.Code != 400 {
		t.Fatalf("expected 400 for private HTTP without opt-in, got %d %s", rec.Code, rec.Body.String())
	}
	fakeKey := "sk-" + strings.Repeat("x", 16)
	saveRec := reqJSON("POST", "/v1/providers", map[string]any{"id": "prov_new", "name": "Test OpenAI", "protocol": "openai_chat", "baseUrl": "https://api.openai.com/v1/chat/completions", "apiKey": fakeKey})
	if saveRec.Code != 200 || strings.Contains(saveRec.Body.String(), fakeKey) {
		t.Fatalf("save provider = %d %s (must not echo key)", saveRec.Code, saveRec.Body.String())
	}
	if rec := reqJSON("PUT", "/v1/providers/order", map[string]any{"orderedIds": []string{"prov_new", "prov_openai"}}); rec.Code != 200 {
		t.Fatalf("reorder = %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqJSON("PUT", "/v1/providers/routing", map[string]any{"step": "first_read", "providerIds": []string{"prov_new"}}); rec.Code != 200 {
		t.Fatalf("routing = %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqJSON("DELETE", "/v1/providers/prov_new", nil); rec.Code != 204 {
		t.Fatalf("delete provider = %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqJSON("GET", "/v1/usage/summary", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"unknownPriceCalls":2`) {
		t.Fatalf("usage summary = %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqJSON("PUT", "/v1/budgets", map[string]any{"monthlyLimitUsd": 42.5, "warnPercent": 75, "exceededAction": "free_or_local", "enabled": true}); rec.Code != 200 {
		t.Fatalf("save budget = %d %s", rec.Code, rec.Body.String())
	}

	// Runtime settings schema, patch, secret redaction, bootstrap refusal, drift & sync, unset.
	if rec := reqJSON("GET", "/v1/settings/schema", nil); rec.Code != 200 {
		t.Fatalf("schema = %d", rec.Code)
	}
	if rec := reqJSON("PATCH", "/v1/settings/runtime", map[string]any{"values": map[string]string{"dsn": "postgres://nope"}}); rec.Code != 400 {
		t.Fatalf("bootstrap key must be rejected, got %d %s", rec.Code, rec.Body.String())
	}
	patchRec := reqJSON("PATCH", "/v1/settings/runtime", map[string]any{"values": map[string]string{"workMode": "triage", "providerApiKey": "sk-super-secret-value"}})
	if patchRec.Code != 200 || strings.Contains(patchRec.Body.String(), "sk-super-secret-value") {
		t.Fatalf("patch runtime = %d %s", patchRec.Code, patchRec.Body.String())
	}
	if raw, err := os.ReadFile(envPath); err != nil || !strings.Contains(string(raw), "DIFFOTTER_WORK_MODE=triage") {
		t.Fatalf("managed env not written: %v %q", err, string(raw))
	}
	_ = os.WriteFile(envPath, []byte("DIFFOTTER_WORK_MODE=overview\nCUSTOM_KEEP=1\n"), 0o600)
	if rec := reqJSON("GET", "/v1/settings/runtime/diff", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"mismatch"`) {
		t.Fatalf("diff expected mismatch: %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqJSON("POST", "/v1/settings/runtime/sync", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"synced"`) {
		t.Fatalf("sync = %d %s", rec.Code, rec.Body.String())
	}
	if raw, _ := os.ReadFile(envPath); !strings.Contains(string(raw), "CUSTOM_KEEP=1") || !strings.Contains(string(raw), "DIFFOTTER_WORK_MODE=triage") {
		t.Fatalf("sync failed to preserve unmanaged key / override: %q", string(raw))
	}
	if rec := reqJSON("DELETE", "/v1/settings/runtime/workMode", nil); rec.Code != 200 {
		t.Fatalf("delete setting = %d %s", rec.Code, rec.Body.String())
	}

	// Rules CRUD + guideline import.
	if rec := reqJSON("GET", "/v1/rules", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"lib.sec.ssrf"`) {
		t.Fatalf("list rules = %d %s", rec.Code, rec.Body.String())
	}
	createRule := reqJSON("POST", "/v1/rules", map[string]any{"title": "Avoid panic", "instruction": "Return errors instead of panicking in handlers.", "category": "reliability", "severity": "warning"})
	if createRule.Code != 201 {
		t.Fatalf("create rule = %d %s", createRule.Code, createRule.Body.String())
	}
	var created map[string]any
	_ = json.Unmarshal(createRule.Body.Bytes(), &created)
	rid := created["id"].(string)
	if rec := reqJSON("PATCH", "/v1/rules/"+rid, map[string]any{"mode": "paused", "pausedReason": "manual test"}); rec.Code != 200 {
		t.Fatalf("patch rule = %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqJSON("DELETE", "/v1/rules/"+rid, nil); rec.Code != 204 {
		t.Fatalf("delete rule = %d %s", rec.Code, rec.Body.String())
	}
	impRec := reqJSON("POST", "/v1/rules/import-guidelines", map[string]any{"files": []map[string]string{{"path": "AGENTS.md", "content": "- Always verify CSRF origin headers on cookie mutations."}}})
	if impRec.Code != 200 || !strings.Contains(impRec.Body.String(), `"imported_agents"`) {
		t.Fatalf("import guidelines = %d %s", impRec.Code, impRec.Body.String())
	}
}
