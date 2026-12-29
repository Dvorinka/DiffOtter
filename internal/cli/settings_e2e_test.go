package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/mcpcore"
	"github.com/Dvorinka/DiffOtter/internal/settings"
)

func TestSettingsContractEndToEndAPICLIMCP(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, ".diffotter.config.json")
	envPath := filepath.Join(dir, "operator.env")
	if err := os.WriteFile(envPath, []byte("# Operator managed env\nUNMANAGED_KEY=preserve-me\nDIFFOTTER_WORK_MODE=overview\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIFFOTTER_CONFIG", cfgPath)
	t.Setenv("DIFFOTTER_ENV_FILE", envPath)
	t.Setenv("DIFFOTTER_WORK_MODE", "overview")

	ds := api.NewDemoStore()
	srv := api.New(ds, api.WithConfigPath(cfgPath), api.WithMeta(api.ServerMeta{Mode: "demo", Workspace: "shadow", Version: "2.3.1"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// 1. Fresh start: ENV value wins over default -> source is "environment".
	var outBuf, errBuf bytes.Buffer
	if code := Run([]string{"settings", "get", "workMode", "--api-url", ts.URL, "--json"}, &outBuf, &errBuf); code != 0 {
		t.Fatalf("settings get initial failed (%d): %s", code, errBuf.String())
	}
	var ef settings.EffectiveField
	if err := json.Unmarshal(outBuf.Bytes(), &ef); err != nil {
		t.Fatal(err)
	}
	if ef.Source != settings.SourceEnvironment || ef.Value != "overview" {
		t.Fatalf("initial field = %+v, want source=environment value=overview", ef)
	}

	// 2. Reject bootstrap-only write via CLI and positional secret argument.
	outBuf.Reset()
	errBuf.Reset()
	if code := Run([]string{"settings", "set", "dsn", "postgres://bad", "--api-url", ts.URL}, &outBuf, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 for bootstrap-only key, got %d", code)
	}
	if code := Run([]string{"settings", "set", "providerApiKey", "sk-leak", "--api-url", ts.URL}, &outBuf, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 for positional secret, got %d", code)
	}

	// 3. Set non-secret via CLI -> source becomes override, ENV updated mode 0600, comment & unmanaged preserved.
	outBuf.Reset()
	errBuf.Reset()
	if code := Run([]string{"settings", "set", "workMode", "triage", "--api-url", ts.URL, "--json"}, &outBuf, &errBuf); code != 0 {
		t.Fatalf("settings set workMode failed (%d): %s", code, errBuf.String())
	}
	rawEnv, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatal(err)
	}
	envStr := string(rawEnv)
	if !strings.Contains(envStr, "# Operator managed env") || !strings.Contains(envStr, "UNMANAGED_KEY=preserve-me") || !strings.Contains(envStr, "DIFFOTTER_WORK_MODE=triage") {
		t.Fatalf("managed ENV missing expected content:\n%s", envStr)
	}
	if fi, err := os.Stat(envPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("managed ENV mode = %v, want 0600 (err=%v)", fi.Mode().Perm(), err)
	}

	// 4. Set secret via API -> never echoed in API, CLI, or MCP responses.
	secret := "sk-e2e-never-leak-this-token"
	req, _ := http.NewRequest(http.MethodPatch, ts.URL+"/v1/settings/runtime", strings.NewReader(`{"values":{"providerApiKey":"`+secret+`"}}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var patchBody bytes.Buffer
	_, _ = patchBody.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || strings.Contains(patchBody.String(), secret) {
		t.Fatalf("API secret patch leaked or failed (%d): %s", resp.StatusCode, patchBody.String())
	}

	// 5. Simulated restart: new Server reading same store + ENV retains override.
	srv2 := api.New(ds, api.WithConfigPath(cfgPath))
	mux2 := http.NewServeMux()
	srv2.Mux(mux2)
	ts2 := httptest.NewServer(mux2)
	defer ts2.Close()

	outBuf.Reset()
	errBuf.Reset()
	if code := Run([]string{"settings", "get", "workMode", "--api-url", ts2.URL, "--json"}, &outBuf, &errBuf); code != 0 {
		t.Fatalf("settings get after restart failed (%d): %s", code, errBuf.String())
	}
	_ = json.Unmarshal(outBuf.Bytes(), &ef)
	if ef.Source != settings.SourceOverride || ef.Value != "triage" {
		t.Fatalf("after restart = %+v, want source=override value=triage", ef)
	}

	// 6. Manual drift in managed ENV -> diff catches mismatch, sync repairs idempotently.
	if err := os.WriteFile(envPath, []byte("# Operator managed env\nUNMANAGED_KEY=preserve-me\nDIFFOTTER_WORK_MODE=overview\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outBuf.Reset()
	errBuf.Reset()
	if code := Run([]string{"settings", "diff", "--api-url", ts2.URL, "--json"}, &outBuf, &errBuf); code != 0 || !strings.Contains(outBuf.String(), `"mismatch"`) {
		t.Fatalf("expected drift mismatch (%d): %s %s", code, outBuf.String(), errBuf.String())
	}
	outBuf.Reset()
	if code := Run([]string{"settings", "sync", "--api-url", ts2.URL, "--json"}, &outBuf, &errBuf); code != 0 || !strings.Contains(outBuf.String(), `"synced"`) {
		t.Fatalf("sync failed (%d): %s %s", code, outBuf.String(), errBuf.String())
	}
	rawEnv, _ = os.ReadFile(envPath)
	if !strings.Contains(string(rawEnv), "DIFFOTTER_WORK_MODE=triage") {
		t.Fatalf("sync did not repair override: %s", string(rawEnv))
	}

	// 7. MCP read, propose, confirm-gated write, secret redaction, schema resource.
	mcpSrv, err := mcpcore.NewServer(mcpcore.Config{Store: ds, AllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	listResp := mcpSrv.RawRequest(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"diffotter_settings_list","arguments":{}}}`))
	rawList, _ := json.Marshal(listResp)
	if strings.Contains(string(rawList), secret) {
		t.Fatal("MCP settings_list leaked secret")
	}
	applyNoConfirm := mcpSrv.RawRequest(context.Background(), []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"diffotter_settings_apply","arguments":{"key":"workMode","value":"overview"}}}`))
	rawNoConfirm, _ := json.Marshal(applyNoConfirm)
	if !strings.Contains(string(rawNoConfirm), `\"preview\":true`) && !strings.Contains(string(rawNoConfirm), `"preview":true`) {
		t.Fatalf("expected preview when confirm omitted: %s", string(rawNoConfirm))
	}
	applyConfirm := mcpSrv.RawRequest(context.Background(), []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"diffotter_settings_apply","arguments":{"key":"workMode","value":"overview","confirm":true}}}`))
	rawConfirm, _ := json.Marshal(applyConfirm)
	if !strings.Contains(string(rawConfirm), `\"applied\":true`) && !strings.Contains(string(rawConfirm), `"applied":true`) {
		t.Fatalf("expected applied=true with confirm: %s", string(rawConfirm))
	}

	// Read-only MCP caller cannot write.
	mcpRO, err := mcpcore.NewServer(mcpcore.Config{Store: ds, AllowWrites: false})
	if err != nil {
		t.Fatal(err)
	}
	roResp := mcpRO.RawRequest(context.Background(), []byte(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"diffotter_settings_apply","arguments":{"key":"workMode","value":"triage","confirm":true}}}`))
	rawRO, _ := json.Marshal(roResp)
	if !strings.Contains(string(rawRO), "write_disabled") {
		t.Fatalf("expected read-only MCP refusal: %s", string(rawRO))
	}

	// 8. Unset removes override and falls back to ENV.
	outBuf.Reset()
	if code := Run([]string{"settings", "unset", "workMode", "--yes", "--api-url", ts2.URL, "--json"}, &outBuf, &errBuf); code != 0 {
		t.Fatalf("settings unset failed (%d): %s", code, errBuf.String())
	}
	outBuf.Reset()
	if code := Run([]string{"settings", "get", "workMode", "--api-url", ts2.URL, "--json"}, &outBuf, &errBuf); code != 0 {
		t.Fatalf("settings get after unset failed (%d): %s", code, errBuf.String())
	}
	_ = json.Unmarshal(outBuf.Bytes(), &ef)
	if ef.Source != settings.SourceEnvironment {
		t.Fatalf("after unset source = %q, want environment", ef.Source)
	}

	// 9. Verify v4 settings parity across CLI (--group projects/integrations) and MCP.
	outBuf.Reset()
	errBuf.Reset()
	if code := Run([]string{"settings", "list", "--group", "projects", "--api-url", ts2.URL, "--json"}, &outBuf, &errBuf); code != 0 || !strings.Contains(outBuf.String(), `"prAuthorFilterMode"`) {
		t.Fatalf("settings list --group projects failed (%d): %s %s", code, outBuf.String(), errBuf.String())
	}
	outBuf.Reset()
	errBuf.Reset()
	if code := Run([]string{"settings", "set", "linearApiKey", "linear-test-token-01", "--api-url", ts2.URL}, &outBuf, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 for positional linearApiKey secret, got %d", code)
	}
	intSecret := "sentry-test-token-01"
	req2, _ := http.NewRequest(http.MethodPatch, ts2.URL+"/v1/settings/runtime", strings.NewReader(`{"values":{"sentryAuthToken":"`+intSecret+`","learnWindowDays":"45"}}`))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	var p2 bytes.Buffer
	_, _ = p2.ReadFrom(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != 200 || strings.Contains(p2.String(), intSecret) || !strings.Contains(p2.String(), `"sentryAuthToken"`) {
		t.Fatalf("v4 secret patch failed or leaked (%d): %s", resp2.StatusCode, p2.String())
	}
	mcpIntList := mcpSrv.RawRequest(context.Background(), []byte(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"diffotter_settings_list","arguments":{"group":"integrations"}}}`))
	rawIntList, _ := json.Marshal(mcpIntList)
	if strings.Contains(string(rawIntList), intSecret) || !strings.Contains(string(rawIntList), "jiraApiToken") {
		t.Fatalf("MCP integrations settings_list leaked secret or missed key: %s", string(rawIntList))
	}
}
