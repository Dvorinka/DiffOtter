package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func setStdinFile(t *testing.T, content string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin.txt")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() {
		os.Stdin = old
		_ = f.Close()
	})
}

func requireNotContains(t *testing.T, output, secret string) {
	t.Helper()
	if strings.Contains(output, secret) {
		t.Fatalf("output leaked secret %q:\n%s", secret, output)
	}
}

func requireIsolatedCLIEnv(t *testing.T) {
	t.Helper()
	home := filepath.Clean(os.Getenv("HOME"))
	marker := "/.cache/diffotter-phase2-work/"
	if !strings.Contains(filepath.ToSlash(home), marker) {
		t.Fatalf("HOME is not isolated under private scratch %s: %q", marker, home)
	}
	scratch := filepath.Dir(home)
	info, err := os.Stat(scratch)
	if err != nil {
		t.Fatalf("stat isolated scratch %s: %v", scratch, err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("isolated scratch %s mode = %o, want private (0700)", scratch, info.Mode().Perm())
	}
	for _, key := range []string{
		"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR",
		"TMPDIR", "GNUPGHOME", "SSH_AUTH_SOCK", "DIFFOTTER_HOME",
	} {
		value := filepath.Clean(os.Getenv(key))
		if !strings.HasPrefix(value, scratch+string(os.PathSeparator)) {
			t.Fatalf("%s is not isolated under %s: %q", key, scratch, os.Getenv(key))
		}
	}
	for _, key := range []string{"DIFFOTTER_PROFILES_FILE", "DIFFOTTER_CONFIG"} {
		if raw := os.Getenv(key); raw != "" {
			value := filepath.Clean(raw)
			if !strings.HasPrefix(value, scratch+string(os.PathSeparator)) {
				t.Fatalf("%s is not isolated under %s: %q", key, scratch, raw)
			}
		}
	}
	if got := os.Getenv("DBUS_SESSION_BUS_ADDRESS"); got != "" {
		t.Fatalf("DBUS_SESSION_BUS_ADDRESS is not isolated: %q", got)
	}
}

func requireNoSubstrings(t *testing.T, output string, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		requireNotContains(t, output, secret)
	}
}

func decodeInstallResult(t *testing.T, out string) map[string]any {
	t.Helper()
	var res map[string]any
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("decode mcp install JSON: %v\n%s", err, out)
	}
	return res
}

func installPreviewMap(t *testing.T, res map[string]any) map[string]any {
	t.Helper()
	preview, ok := res["preview"].(map[string]any)
	if !ok {
		t.Fatalf("mcp install result missing preview object: %+v", res)
	}
	return preview
}

func TestLoginProfilesWhoamiAndTokenHandling(t *testing.T) {
	requireIsolatedCLIEnv(t)
	profiles := filepath.Join(t.TempDir(), "profiles.json")
	t.Setenv("DIFFOTTER_PROFILES_FILE", profiles)
	t.Setenv("DIFFOTTER_CONFIG", filepath.Join(t.TempDir(), "absent-config.json"))
	t.Setenv("DIFFOTTER_PROFILE", "")
	t.Setenv("DIFFOTTER_API_URL", "")
	t.Setenv("DIFFOTTER_WORKSPACE", "")
	t.Setenv("DIFFOTTER_API_TOKEN", "")
	ms := api.NewDemoStore()
	srv := api.New(ms, api.WithAPIToken("op-token-123"))
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux := http.NewServeMux()
		srv.Mux(mux)
		mux.ServeHTTP(w, r)
	}))
	defer ts.Close()
	dir := t.TempDir()

	// Tokens are never accepted as CLI arguments.
	code, out, errOut := runCLI(t, dir, "login", "--server", ts.URL, "--token", "op-token-123")
	if code != 2 || !strings.Contains(errOut, "never accepted as an argument") {
		t.Fatalf("login --token: code=%d out=%q err=%q", code, out, errOut)
	}
	if _, err := os.Stat(profiles); !os.IsNotExist(err) {
		t.Fatalf("profiles file created after rejected token flag: %v", err)
	}

	// Login from env token verifies and stores mode 0600.
	t.Setenv("DIFFOTTER_API_TOKEN", "op-token-123")
	code, out, errOut = runCLI(t, dir, "login", "--server", ts.URL, "--workspace", "shadow", "--json")
	if code != 0 {
		t.Fatalf("login env: code=%d err=%q", code, errOut)
	}
	requireNotContains(t, out, "op-token-123")
	var loginOut map[string]any
	if err := json.Unmarshal([]byte(out), &loginOut); err != nil {
		t.Fatalf("login json: %v\n%s", err, out)
	}
	if loginOut["profile"] != "default" || loginOut["verified"] != true || loginOut["tokenSaved"] != true || loginOut["name"] != "operator" {
		t.Fatalf("login result = %+v", loginOut)
	}
	info, err := os.Stat(profiles)
	if err != nil {
		t.Fatalf("stat profiles: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("profiles mode = %o, want 0600", info.Mode().Perm())
	}

	// Login from stdin for a second profile.
	t.Setenv("DIFFOTTER_API_TOKEN", "")
	setStdinFile(t, "op-token-123\n")
	code, out, errOut = runCLI(t, dir, "login", "--server", ts.URL, "--profile", "second", "--json")
	if code != 0 {
		t.Fatalf("login stdin: code=%d err=%q", code, errOut)
	}
	requireNotContains(t, out, "op-token-123")
	if code, _, _ := runCLI(t, dir, "login", "--server", ts.URL); code != 2 {
		t.Fatalf("login without token exit=%d, want 2", code)
	}

	// Profile commands never print tokens.
	code, out, errOut = runCLI(t, dir, "profile", "list", "--json")
	if code != 0 || !strings.Contains(out, `"count": 2`) || !strings.Contains(out, `"current": "second"`) {
		t.Fatalf("profile list: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNotContains(t, out, "op-token-123")
	code, out, errOut = runCLI(t, dir, "profile", "show", "default")
	if code != 0 || !strings.Contains(out, "token=redacted") {
		t.Fatalf("profile show: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNotContains(t, out, "op-token-123")
	if code, _, _ := runCLI(t, dir, "profile", "use", "default"); code != 0 {
		t.Fatalf("profile use failed")
	}
	code, out, errOut = runCLI(t, dir, "whoami", "--json")
	if code != 0 || !strings.Contains(out, `"name": "operator"`) || !strings.Contains(out, `"capability": "operate"`) {
		t.Fatalf("whoami: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNotContains(t, out, "op-token-123")

	// Wrong token fails verification and does not save a profile.
	setStdinFile(t, "dot_wrong_token\n")
	code, _, errOut = runCLI(t, dir, "login", "--server", ts.URL, "--profile", "bad")
	if code != 1 || !strings.Contains(errOut, "401") {
		t.Fatalf("bad token login: code=%d err=%q", code, errOut)
	}
	_, out, _ = runCLI(t, dir, "profile", "list", "--json")
	if strings.Contains(out, `"name": "bad"`) {
		t.Fatalf("failed login saved profile: %s", out)
	}

	// Logout clears token but keeps profile.
	if code, _, _ := runCLI(t, dir, "logout", "--profile", "second"); code != 0 {
		t.Fatal("logout failed")
	}
	code, out, _ = runCLI(t, dir, "profile", "show", "second")
	if code != 0 || !strings.Contains(out, "tokenStored=false") {
		t.Fatalf("logout did not clear token: %s", out)
	}

	// Profile remove previews without --yes, deletes with --yes.
	code, out, _ = runCLI(t, dir, "profile", "remove", "second")
	if code != 0 || !strings.Contains(out, "preview:") {
		t.Fatalf("profile remove preview: code=%d out=%q", code, out)
	}
	if code, _, _ := runCLI(t, dir, "profile", "remove", "second", "--yes"); code != 0 {
		t.Fatal("profile remove --yes failed")
	}
	code, out, _ = runCLI(t, dir, "profile", "list", "--json")
	if code != 0 || !strings.Contains(out, `"count": 1`) {
		t.Fatalf("profile remove did not delete: code=%d out=%s", code, out)
	}
}

func TestMcpInstallClientsPreserveConfigsAndRedactTokens(t *testing.T) {
	requireIsolatedCLIEnv(t)
	home := t.TempDir()
	dir := t.TempDir()
	clients := map[string]string{
		"claude":   filepath.Join(home, ".claude.json"),
		"cursor":   filepath.Join(home, ".cursor", "mcp.json"),
		"opencode": filepath.Join(home, ".config", "opencode", "opencode.json"),
		"vscode":   filepath.Join(home, ".config", "Code", "User", "mcp.json"),
		"codex":    filepath.Join(home, ".codex", "config.toml"),
	}
	containers := map[string]string{
		"claude": "mcpServers", "cursor": "mcpServers", "opencode": "mcp", "vscode": "servers", "codex": "mcp_servers",
	}
	// Pre-seed existing configs preserving unrelated entries.
	seed := map[string]string{
		"claude":   `{"theme":"dark","mcpServers":{"other":{"command":"other-bin","args":["x"]}}}`,
		"cursor":   `{"mcpServers":{"other":{"command":"other-bin"}}}`,
		"opencode": `{"mcp":{"other":{"type":"local","command":["other"]}},"model":"x"}`,
		"vscode":   `{"servers":{"other":{"command":"other-bin"}},"inputs":[]}`,
		"codex":    "[profile]\nmodel = \"x\"\n\n[mcp_servers.other]\ncommand = \"other-bin\"\n",
	}
	for client, path := range clients {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(seed[client]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, client := range []string{"claude", "cursor", "opencode", "vscode", "codex"} {
		code, out, errOut := runCLI(t, dir, "mcp", "install", client, "--home", home, "--json")
		if code != 0 {
			t.Fatalf("mcp install %s: code=%d err=%q out=%q", client, code, errOut, out)
		}
		res := decodeInstallResult(t, out)
		if res["changed"] != true || res["wrote"] != true {
			t.Fatalf("install %s result = %+v", client, res)
		}
		preview := installPreviewMap(t, res)
		if preview["action"] != "add" || preview["container"] != containers[client] || preview["entry"] != "diffotter" || preview["transport"] != "stdio" {
			t.Fatalf("install %s preview = %+v", client, preview)
		}
		diff, _ := res["diff"].(string)
		if !strings.Contains(diff, "+["+containers[client]+".diffotter]") || !strings.Contains(diff, "<redacted>") {
			t.Fatalf("install %s diff = %q", client, diff)
		}
		requireNoSubstrings(t, out+"\n"+errOut, "other-bin", `"other"`, "[mcp_servers.other]")
		raw, err := os.ReadFile(clients[client])
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		if !strings.Contains(text, "diffotter") || !strings.Contains(text, "other") {
			t.Fatalf("install %s did not preserve/merge config:\n%s", client, text)
		}
		if client == "codex" {
			if !strings.Contains(text, "[profile]") || !strings.Contains(text, "[mcp_servers.other]") || !strings.Contains(text, "[mcp_servers.diffotter]") {
				t.Fatalf("codex config lost sections:\n%s", text)
			}
		}
		info, _ := os.Stat(clients[client])
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode = %o, want 0600", client, info.Mode().Perm())
		}
		// Idempotent second run: no changes, no write, empty diff and no leaked config.
		code, out, errOut = runCLI(t, dir, "mcp", "install", client, "--home", home, "--json")
		if code != 0 || errOut != "" {
			t.Fatalf("second install %s failed: code=%d err=%q", client, code, errOut)
		}
		res = decodeInstallResult(t, out)
		if res["changed"] != false || res["wrote"] != false {
			t.Fatalf("second install %s not idempotent: %+v", client, res)
		}
		if diff, ok := res["diff"]; !ok || diff != "" {
			t.Fatalf("second install %s diff = %#v, want empty string field", client, res["diff"])
		}
		if preview := installPreviewMap(t, res); preview["action"] != "unchanged" {
			t.Fatalf("second install %s preview action = %v", client, preview["action"])
		}
		if res["notice"] != "client config already contains this DiffOtter entry" {
			t.Fatalf("second install %s notice = %v", client, res["notice"])
		}
		requireNoSubstrings(t, out+"\n"+errOut, "other-bin", "[mcp_servers.other]")
		after, _ := os.ReadFile(clients[client])
		if !bytes.Equal(raw, after) {
			t.Fatalf("second install %s changed file bytes", client)
		}
	}

	// Invalid JSON is refused and left untouched.
	badHome := t.TempDir()
	badPath := filepath.Join(badHome, ".claude.json")
	if err := os.WriteFile(badPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, dir, "mcp", "install", "claude", "--home", badHome)
	if code != 2 || out != "" || !strings.Contains(errOut, "not a valid JSON") {
		t.Fatalf("invalid config: code=%d err=%q", code, errOut)
	}
	raw, _ := os.ReadFile(badPath)
	if string(raw) != "{not json" {
		t.Fatalf("invalid config was modified: %q", raw)
	}

	// Dry-run shows a sanitized structured preview and writes nothing.
	dryHome := t.TempDir()
	code, out, errOut = runCLI(t, dir, "mcp", "install", "claude", "--home", dryHome, "--dry-run", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("dry-run: code=%d out=%q err=%q", code, out, errOut)
	}
	res := decodeInstallResult(t, out)
	if res["changed"] != true || res["wrote"] != false || res["dryRun"] != true {
		t.Fatalf("dry-run result = %+v", res)
	}
	preview := installPreviewMap(t, res)
	if preview["action"] != "add" || preview["container"] != "mcpServers" || preview["transport"] != "stdio" {
		t.Fatalf("dry-run preview = %+v", preview)
	}
	if !strings.Contains(res["diff"].(string), "+[mcpServers.diffotter]") || !strings.Contains(res["diff"].(string), "<redacted>") {
		t.Fatalf("dry-run diff = %q", res["diff"])
	}
	if _, err := os.Stat(filepath.Join(dryHome, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("dry-run wrote config file")
	}

	// Remote HTTP install reads token from env, redacts token, URL, header and args
	// in preview/stdout/JSON, and writes the real header.
	t.Setenv("DIFFOTTER_API_TOKEN", "dot_secret_mcp_value_999")
	remoteHome := t.TempDir()
	remoteURL := "http://127.0.0.1:8080/v1/mcp?tenant=remote-url-secret-777"
	code, out, errOut = runCLI(t, dir, "mcp", "install", "claude", "--home", remoteHome, "--url", remoteURL, "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("remote install: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, "dot_secret_mcp_value_999", remoteURL, "remote-url-secret-777")
	res = decodeInstallResult(t, out)
	if res["transport"] != "http" {
		t.Fatalf("remote install transport = %v", res["transport"])
	}
	preview = installPreviewMap(t, res)
	if preview["action"] != "add" || preview["transport"] != "http" || preview["type"] != "http" || preview["url"] != "<redacted>" {
		t.Fatalf("remote install preview = %+v", preview)
	}
	headers, _ := preview["headers"].([]any)
	if len(headers) != 1 || headers[0] != "Authorization" {
		t.Fatalf("remote install headers = %#v", preview["headers"])
	}
	requireNoSubstrings(t, res["diff"].(string), "dot_secret_mcp_value_999", remoteURL, "remote-url-secret-777")
	raw, _ = os.ReadFile(filepath.Join(remoteHome, ".claude.json"))
	if !strings.Contains(string(raw), "dot_secret_mcp_value_999") || !strings.Contains(string(raw), `"type": "http"`) || !strings.Contains(string(raw), remoteURL) {
		t.Fatalf("remote config missing http/token:\n%s", raw)
	}
	// Token as argument rejected.
	code, _, _ = runCLI(t, dir, "mcp", "install", "claude", "--home", remoteHome, "--url", remoteURL, "--token", "x")
	if code != 2 {
		t.Fatalf("mcp install --token exit=%d, want 2", code)
	}
}

func TestMcpInstallPreviewRedactsThirdPartyJSONAndTOMLAndRotatesTokens(t *testing.T) {
	requireIsolatedCLIEnv(t)
	dir := t.TempDir()

	// Synthetic third-party JSON config with existing DiffOtter credentials and
	// unrelated secrets that must be preserved but never printed.
	const (
		jsonThirdPartyArg  = "tp-json-arg-secret-7f1"
		jsonThirdPartyURL  = "https://third-party.invalid/mcp?token=tp-json-url-secret-9a2"
		jsonThirdPartyAuth = "Bearer tp-json-header-secret-3b4"
		jsonThirdPartyKey  = "tp-json-key-secret-6c5"
		jsonTopSecret      = "tp-json-top-level-secret-888"
		jsonOldToken       = "dot_old_json_token_secret_111"
		jsonOldURL         = "https://old-diffotter.invalid/v1/mcp?key=old-json-url-secret-222"
		jsonNewToken       = "dot_new_json_token_secret_333"
		jsonNewURL         = "http://127.0.0.1:8080/v1/mcp?tenant=new-json-url-secret-444"
		jsonNewerToken     = "dot_newer_json_token_secret_555"
		jsonNewerURL       = "http://127.0.0.1:8080/v1/mcp?tenant=newer-json-url-secret-666"
	)
	jsonHomeDir := t.TempDir()
	claudePath := filepath.Join(jsonHomeDir, ".claude.json")
	oldJSON := `{
  "theme": "dark",
  "apiKey": "` + jsonTopSecret + `",
  "mcpServers": {
    "other": {
      "command": "other-bin",
      "args": ["` + jsonThirdPartyArg + `"],
      "url": "` + jsonThirdPartyURL + `",
      "headers": {
        "Authorization": "` + jsonThirdPartyAuth + `",
        "X-Api-Key": "` + jsonThirdPartyKey + `"
      }
    },
    "diffotter": {
      "type": "http",
      "url": "` + jsonOldURL + `",
      "headers": {"Authorization": "Bearer ` + jsonOldToken + `"}
    }
  }
}
`
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudePath, []byte(oldJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	allJSONSecrets := []string{
		jsonThirdPartyArg, jsonThirdPartyURL, "tp-json-url-secret-9a2", jsonThirdPartyAuth, "tp-json-header-secret-3b4", jsonThirdPartyKey, jsonTopSecret,
		jsonOldToken, jsonOldURL, "old-json-url-secret-222", jsonNewToken, jsonNewURL, "new-json-url-secret-444", jsonNewerToken, jsonNewerURL, "newer-json-url-secret-666",
		"other-bin", "third-party.invalid", "old-diffotter.invalid", "X-Api-Key", `"theme"`, `"apiKey"`,
	}
	t.Setenv("DIFFOTTER_API_TOKEN", jsonNewToken)

	// Text stdout/stderr full write: preview only intended entry, no secrets.
	code, out, errOut := runCLI(t, dir, "mcp", "install", "claude", "--home", jsonHomeDir, "--url", jsonNewURL)
	if code != 0 || errOut != "" {
		t.Fatalf("json install text: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, allJSONSecrets...)
	if !strings.Contains(out, "action=update") || !strings.Contains(out, `+url = "<redacted>"`) || !strings.Contains(out, `+headers = ["Authorization"]`) {
		t.Fatalf("json install text preview missing sanitized fields:\n%s", out)
	}
	raw, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, jsonNewToken) || !strings.Contains(text, jsonNewURL) {
		t.Fatalf("json install did not write new DiffOtter entry:\n%s", text)
	}
	requireNoSubstrings(t, text, jsonOldToken, jsonOldURL)
	for _, preserved := range []string{"other-bin", jsonThirdPartyArg, jsonThirdPartyURL, jsonThirdPartyAuth, jsonThirdPartyKey, jsonTopSecret, `"theme": "dark"`} {
		if !strings.Contains(text, preserved) {
			t.Fatalf("json install lost unrelated value %q:\n%s", preserved, text)
		}
	}
	if info, _ := os.Stat(claudePath); info.Mode().Perm() != 0o600 {
		t.Fatalf("json config mode = %o, want 0600", info.Mode().Perm())
	}

	// Dry-run stdout JSON with token rotation must preview update, not write.
	beforeDryRun := append([]byte(nil), raw...)
	t.Setenv("DIFFOTTER_API_TOKEN", jsonNewerToken)
	code, out, errOut = runCLI(t, dir, "mcp", "install", "claude", "--home", jsonHomeDir, "--url", jsonNewerURL, "--dry-run", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("json dry-run rotation: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, allJSONSecrets...)
	res := decodeInstallResult(t, out)
	if res["changed"] != true || res["wrote"] != false || res["dryRun"] != true || res["transport"] != "http" {
		t.Fatalf("json dry-run result = %+v", res)
	}
	preview := installPreviewMap(t, res)
	if preview["action"] != "update" || preview["container"] != "mcpServers" || preview["entry"] != "diffotter" || preview["transport"] != "http" || preview["type"] != "http" || preview["url"] != "<redacted>" {
		t.Fatalf("json dry-run preview = %+v", preview)
	}
	diff, ok := res["diff"].(string)
	if !ok || diff == "" || !strings.Contains(diff, "<redacted>") {
		t.Fatalf("json dry-run diff = %#v", res["diff"])
	}
	requireNoSubstrings(t, diff, allJSONSecrets...)
	rawAfterDryRun, _ := os.ReadFile(claudePath)
	if !bytes.Equal(beforeDryRun, rawAfterDryRun) {
		t.Fatal("json dry-run modified config")
	}

	// JSON stdout actual rotation.
	code, out, errOut = runCLI(t, dir, "mcp", "install", "claude", "--home", jsonHomeDir, "--url", jsonNewerURL, "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("json rotation: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, allJSONSecrets...)
	res = decodeInstallResult(t, out)
	if res["changed"] != true || res["wrote"] != true || res["transport"] != "http" {
		t.Fatalf("json rotation result = %+v", res)
	}
	if p := installPreviewMap(t, res); p["action"] != "update" || p["url"] != "<redacted>" {
		t.Fatalf("json rotation preview = %+v", p)
	}
	raw, _ = os.ReadFile(claudePath)
	text = string(raw)
	if !strings.Contains(text, jsonNewerToken) || !strings.Contains(text, jsonNewerURL) || strings.Contains(text, jsonNewToken) {
		t.Fatalf("json rotation did not replace prior token/url:\n%s", text)
	}
	for _, preserved := range []string{"other-bin", jsonThirdPartyArg, jsonThirdPartyKey, jsonTopSecret} {
		if !strings.Contains(text, preserved) {
			t.Fatalf("json rotation lost unrelated value %q:\n%s", preserved, text)
		}
	}

	// Identical reinstall JSON: truthful no-op with empty diff.
	stableRaw := append([]byte(nil), raw...)
	code, out, errOut = runCLI(t, dir, "mcp", "install", "claude", "--home", jsonHomeDir, "--url", jsonNewerURL, "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("json identical reinstall: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, allJSONSecrets...)
	res = decodeInstallResult(t, out)
	if res["changed"] != false || res["wrote"] != false || res["dryRun"] != false {
		t.Fatalf("json identical result = %+v", res)
	}
	if d, present := res["diff"]; !present || d != "" {
		t.Fatalf("json identical diff = %#v, want empty string", res["diff"])
	}
	if p := installPreviewMap(t, res); p["action"] != "unchanged" {
		t.Fatalf("json identical preview = %+v", p)
	}
	raw, _ = os.ReadFile(claudePath)
	if !bytes.Equal(stableRaw, raw) {
		t.Fatal("json identical reinstall modified config")
	}

	// Identical dry-run text: no misleading "would write", no secret.
	code, out, errOut = runCLI(t, dir, "mcp", "install", "claude", "--home", jsonHomeDir, "--url", jsonNewerURL, "--dry-run")
	if code != 0 || errOut != "" {
		t.Fatalf("json identical dry-run: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, allJSONSecrets...)
	if !strings.Contains(out, "already configured for DiffOtter") || !strings.Contains(out, "dry-run: no changes to write") || strings.Contains(out, "would write") || strings.Contains(out, "--- a/") {
		t.Fatalf("json identical dry-run output not truthful:\n%s", out)
	}

	// Synthetic third-party TOML config with old DiffOtter section.
	const (
		tomlModelSecret  = "tp-toml-model-secret-111"
		tomlArgSecret    = "tp-toml-arg-secret-222"
		tomlURLSecret    = "https://third-party-toml.invalid/mcp?token=tp-toml-url-secret-333"
		tomlHeaderSecret = "Bearer tp-toml-header-secret-444"
		tomlOldToken     = "dot_old_toml_token_secret_555"
		tomlOldURL       = "https://old-toml.invalid/v1/mcp?key=old-toml-url-secret-666"
		tomlNewToken     = "dot_new_toml_token_secret_777"
		tomlNewURL       = "http://127.0.0.1:8080/v1/mcp?tenant=new-toml-url-secret-888"
		tomlNewerToken   = "dot_newer_toml_token_secret_999"
		tomlNewerURL     = "http://127.0.0.1:8080/v1/mcp?tenant=newer-toml-url-secret-aaa"
	)
	codexHome := t.TempDir()
	codexPath := filepath.Join(codexHome, ".codex", "config.toml")
	oldTOML := `[profile]
model = "` + tomlModelSecret + `"

[mcp_servers.other]
command = "other-toml-bin"
args = ["--` + tomlArgSecret + `"]
url = "` + tomlURLSecret + `"
http_headers = { Authorization = "` + tomlHeaderSecret + `" }

[mcp_servers.diffotter]
url = "` + tomlOldURL + `"
http_headers = { Authorization = "Bearer ` + tomlOldToken + `" }
`
	if err := os.MkdirAll(filepath.Dir(codexPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexPath, []byte(oldTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	allTOMLSecrets := []string{
		tomlModelSecret, tomlArgSecret, tomlURLSecret, "tp-toml-url-" + "secret-333", tomlHeaderSecret, strings.TrimPrefix(tomlHeaderSecret, "Bearer "),
		tomlOldToken, tomlOldURL, "old-toml-url-secret-666", tomlNewToken, tomlNewURL, "new-toml-url-secret-888", tomlNewerToken, tomlNewerURL, "newer-toml-url-secret-aaa",
		"other-toml-bin", "third-party-toml.invalid", "old-toml.invalid", "[profile]", "[mcp_servers.other]",
	}
	t.Setenv("DIFFOTTER_API_TOKEN", tomlNewToken)
	code, out, errOut = runCLI(t, dir, "mcp", "install", "codex", "--home", codexHome, "--url", tomlNewURL, "--dry-run")
	if code != 0 || errOut != "" {
		t.Fatalf("toml dry-run: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, allTOMLSecrets...)
	if !strings.Contains(out, "action=update") || !strings.Contains(out, "+[mcp_servers.diffotter]") || !strings.Contains(out, `+url = "<redacted>"`) {
		t.Fatalf("toml dry-run output missing sanitized preview:\n%s", out)
	}
	tomlAfterDry, _ := os.ReadFile(codexPath)
	if string(tomlAfterDry) != oldTOML {
		t.Fatal("toml dry-run modified config")
	}

	// JSON stdout actual write: preserves unrelated TOML, writes new entry.
	code, out, errOut = runCLI(t, dir, "mcp", "install", "codex", "--home", codexHome, "--url", tomlNewURL, "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("toml install: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, allTOMLSecrets...)
	res = decodeInstallResult(t, out)
	if res["changed"] != true || res["wrote"] != true || res["transport"] != "http" {
		t.Fatalf("toml install result = %+v", res)
	}
	if p := installPreviewMap(t, res); p["action"] != "update" || p["container"] != "mcp_servers" || p["url"] != "<redacted>" {
		t.Fatalf("toml install preview = %+v", p)
	}
	raw, _ = os.ReadFile(codexPath)
	text = string(raw)
	if !strings.Contains(text, tomlNewToken) || !strings.Contains(text, tomlNewURL) || strings.Contains(text, tomlOldToken) || strings.Contains(text, tomlOldURL) {
		t.Fatalf("toml install did not replace DiffOtter section:\n%s", text)
	}
	for _, preserved := range []string{"[profile]", tomlModelSecret, "[mcp_servers.other]", "other-toml-bin", tomlArgSecret, tomlURLSecret, tomlHeaderSecret} {
		if !strings.Contains(text, preserved) {
			t.Fatalf("toml install lost unrelated value %q:\n%s", preserved, text)
		}
	}
	if info, _ := os.Stat(codexPath); info.Mode().Perm() != 0o600 {
		t.Fatalf("toml config mode = %o, want 0600", info.Mode().Perm())
	}

	// TOML token rotation and identical reinstall.
	t.Setenv("DIFFOTTER_API_TOKEN", tomlNewerToken)
	code, out, errOut = runCLI(t, dir, "mcp", "install", "codex", "--home", codexHome, "--url", tomlNewerURL, "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("toml rotation: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, allTOMLSecrets...)
	raw, _ = os.ReadFile(codexPath)
	text = string(raw)
	if !strings.Contains(text, tomlNewerToken) || !strings.Contains(text, tomlNewerURL) || strings.Contains(text, tomlNewToken) {
		t.Fatalf("toml rotation did not replace prior token/url:\n%s", text)
	}
	for _, preserved := range []string{"[profile]", tomlModelSecret, "[mcp_servers.other]", "other-toml-bin"} {
		if !strings.Contains(text, preserved) {
			t.Fatalf("toml rotation lost unrelated value %q:\n%s", preserved, text)
		}
	}
	stableTOML := append([]byte(nil), raw...)
	code, out, errOut = runCLI(t, dir, "mcp", "install", "codex", "--home", codexHome, "--url", tomlNewerURL, "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("toml identical reinstall: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, allTOMLSecrets...)
	res = decodeInstallResult(t, out)
	if res["changed"] != false || res["wrote"] != false {
		t.Fatalf("toml identical result = %+v", res)
	}
	if d, present := res["diff"]; !present || d != "" {
		t.Fatalf("toml identical diff = %#v, want empty string", res["diff"])
	}
	if p := installPreviewMap(t, res); p["action"] != "unchanged" {
		t.Fatalf("toml identical preview = %+v", p)
	}
	raw, _ = os.ReadFile(codexPath)
	if !bytes.Equal(stableTOML, raw) {
		t.Fatal("toml identical reinstall modified config")
	}
}

func TestMcpInstallPreviewRedactsStdioArgsAndInvalidURLs(t *testing.T) {
	requireIsolatedCLIEnv(t)
	home := t.TempDir()
	dir := t.TempDir()
	const stateSecret = "state-file-path-secret-9f8e7d"
	statePath := filepath.Join(home, stateSecret)

	// Text dry-run with a sensitive state-file argument: args stay redacted and nothing is written.
	code, out, errOut := runCLI(t, dir, "mcp", "install", "opencode", "--home", home, "--state-file", statePath, "--dry-run")
	if code != 0 || errOut != "" {
		t.Fatalf("stdio dry-run: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, stateSecret)
	if !strings.Contains(out, "action=add") || !strings.Contains(out, `+command = "diffotter"`) || !strings.Contains(out, `+args = ["<redacted>"]`) || !strings.Contains(out, "+enabled = true") {
		t.Fatalf("stdio dry-run preview missing sanitized fields:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "opencode", "opencode.json")); !os.IsNotExist(err) {
		t.Fatal("stdio dry-run wrote config")
	}

	// JSON dry-run shape and then actual write preserves the real state-file argument.
	code, out, errOut = runCLI(t, dir, "mcp", "install", "opencode", "--home", home, "--state-file", statePath, "--dry-run", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("stdio dry-run json: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, stateSecret)
	res := decodeInstallResult(t, out)
	if res["changed"] != true || res["wrote"] != false || res["dryRun"] != true {
		t.Fatalf("stdio dry-run json result = %+v", res)
	}
	preview := installPreviewMap(t, res)
	if preview["action"] != "add" || preview["container"] != "mcp" || preview["transport"] != "stdio" || preview["type"] != "local" || preview["command"] != "diffotter" || preview["enabled"] != true {
		t.Fatalf("stdio dry-run json preview = %+v", preview)
	}
	args, _ := preview["args"].([]any)
	if len(args) != 1 || args[0] != "<redacted>" {
		t.Fatalf("stdio preview args = %#v", preview["args"])
	}
	requireNoSubstrings(t, res["diff"].(string), stateSecret)

	code, out, errOut = runCLI(t, dir, "mcp", "install", "opencode", "--home", home, "--state-file", statePath, "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("stdio install: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, stateSecret)
	raw, err := os.ReadFile(filepath.Join(home, ".config", "opencode", "opencode.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), stateSecret) || !strings.Contains(string(raw), `"diffotter"`) {
		t.Fatalf("stdio install missing intended config:\n%s", raw)
	}

	// Invalid/credentialed URLs return generic errors without echoing the URL.
	code, out, errOut = runCLI(t, dir, "mcp", "install", "claude", "--home", home, "--url", "http://user:URL_CREDENTIAL_SECRET@127.0.0.1:8080/v1/mcp?key=URL_QUERY_SECRET")
	if code != 2 || out != "" || !strings.Contains(errOut, "must not contain credentials") {
		t.Fatalf("credentialed URL error: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, "URL_CREDENTIAL_SECRET", "URL_QUERY_SECRET", "127.0.0.1")
	code, out, errOut = runCLI(t, dir, "mcp", "install", "claude", "--home", home, "--url", "://INVALID_URL_SECRET")
	if code != 2 || out != "" || !strings.Contains(errOut, "server URL is invalid") {
		t.Fatalf("invalid URL error: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, "INVALID_URL_SECRET")
}

func TestMcpInstallPreviewHandlesLargeConfigLinearly(t *testing.T) {
	requireIsolatedCLIEnv(t)
	home := t.TempDir()
	dir := t.TempDir()
	path := filepath.Join(home, ".claude.json")
	// A large pretty-printed config with many lines is the worst case for any
	// full-config diff. The sanitized entry preview must stay linear and tiny.
	const keys = 16000
	var b strings.Builder
	b.WriteString("{\n  \"mcpServers\": {\n    \"other\": {\n      \"command\": \"other-bin\"\n    },\n    \"many\": {\n")
	for i := 0; i < keys; i++ {
		if i > 0 {
			b.WriteString(",\n")
		}
		fmt.Fprintf(&b, "      \"k%05d\": \"v%05d\"", i, i)
	}
	b.WriteString("\n    }\n  },\n  \"theme\": \"dark\"\n}\n")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	code, out, errOut := runCLI(t, dir, "mcp", "install", "claude", "--home", home, "--dry-run", "--json")
	elapsed := time.Since(start)
	if code != 0 || errOut != "" {
		t.Fatalf("large config install: code=%d err=%q", code, errOut)
	}
	if elapsed > 10*time.Second {
		t.Fatalf("large config preview took %s, want linear-time handling", elapsed)
	}
	requireNoSubstrings(t, out+"\n"+errOut, "other-bin", "k00001", "v00001", `"theme"`, `"many"`)
	res := decodeInstallResult(t, out)
	if res["changed"] != true || res["wrote"] != false || res["dryRun"] != true {
		t.Fatalf("large config result = %+v", res)
	}
	preview := installPreviewMap(t, res)
	if preview["action"] != "add" || preview["container"] != "mcpServers" || preview["transport"] != "stdio" {
		t.Fatalf("large config preview = %+v", preview)
	}
	diff, _ := res["diff"].(string)
	if diff == "" || !strings.Contains(diff, "<redacted>") || len(diff) > 1024 {
		t.Fatalf("large config diff len=%d content=%q", len(diff), diff)
	}
	rawAfter, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(rawAfter) != b.String() {
		t.Fatal("large config dry-run modified config")
	}
}

func testAPIServer(t *testing.T, opts ...api.ServerOption) (*api.MemStore, *httptest.Server) {
	t.Helper()
	ms := api.NewDemoStore()
	srv := api.New(ms, opts...)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux := http.NewServeMux()
		srv.Mux(mux)
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ms, ts
}

func TestCLIRemoteCommandsAndDestructiveGuards(t *testing.T) {
	requireIsolatedCLIEnv(t)
	ms, ts := testAPIServer(t, api.WithAPIToken("op-token-abc"))
	t.Setenv("DIFFOTTER_PROFILES_FILE", filepath.Join(t.TempDir(), "profiles.json"))
	t.Setenv("DIFFOTTER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("DIFFOTTER_API_URL", "")
	t.Setenv("DIFFOTTER_API_TOKEN", "op-token-abc")
	t.Setenv("DIFFOTTER_PROFILE", "")
	t.Setenv("DIFFOTTER_WORKSPACE", "shadow")
	dir := t.TempDir()

	code, out, errOut := runCLI(t, dir, "server", "health", "--server", ts.URL, "--json")
	if code != 0 || !strings.Contains(out, `"status": "ok"`) {
		t.Fatalf("server health: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, dir, "whoami", "--server", ts.URL, "--json")
	if code != 0 || !strings.Contains(out, `"name": "operator"`) {
		t.Fatalf("whoami: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, dir, "repos", "list", "--server", ts.URL, "--json")
	if code != 0 || !strings.Contains(out, "octo/payments-api") {
		t.Fatalf("repos list: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, dir, "snapshots", "summary", "snap_pr42_head", "--server", ts.URL, "--json")
	if code != 0 || !strings.Contains(out, "riskLevel") {
		t.Fatalf("snapshots summary: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, dir, "runs", "show", "run_pr42_latest", "--server", ts.URL, "--json")
	if code != 0 || !strings.Contains(out, "run_pr42_latest") {
		t.Fatalf("runs show: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, dir, "policy", "analyzers", "--server", ts.URL, "--json")
	if code != 0 || !strings.Contains(out, "analyzers") {
		t.Fatalf("policy analyzers: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, dir, "workspace", "queue", "--server", ts.URL, "--workspace", "shadow", "--json")
	if code != 0 || !strings.Contains(out, "items") {
		t.Fatalf("workspace queue: code=%d out=%q err=%q", code, out, errOut)
	}

	// Finding triage over HTTP CLI.
	code, out, errOut = runCLI(t, dir, "findings", "triage", "f_pr42_extra", "--disposition", "accepted", "--note", "cli triage", "--server", ts.URL, "--json")
	if code != 0 || !strings.Contains(out, `"disposition": "accepted"`) {
		t.Fatalf("findings triage: code=%d out=%q err=%q", code, out, errOut)
	}
	f, _ := ms.GetFinding(context.Background(), "f_pr42_extra")
	if f.Disposition != store.DispositionAccepted {
		t.Fatalf("finding disposition after CLI triage = %q", f.Disposition)
	}

	// Destructive guard: repos set without --yes fails, dry-run previews, --yes applies.
	if code, _, errOut := runCLI(t, dir, "repos", "set", "octo/payments-api", "--publish-enabled", "true", "--server", ts.URL); code != 2 || !strings.Contains(errOut, "--yes") {
		t.Fatalf("repos set guard: code=%d err=%q", code, errOut)
	}
	repo, _ := ms.FindRepository(context.Background(), "octo", "payments-api")
	if repo.PublishEnabled {
		t.Fatal("repos set without --yes mutated repo")
	}
	code, out, errOut = runCLI(t, dir, "repos", "set", "octo/payments-api", "--publish-enabled", "true", "--dry-run", "--json", "--server", ts.URL)
	if code != 0 || !strings.Contains(out, `"dryRun": true`) {
		t.Fatalf("repos set dry-run: code=%d out=%q err=%q", code, out, errOut)
	}
	repo, _ = ms.FindRepository(context.Background(), "octo", "payments-api")
	if repo.PublishEnabled {
		t.Fatal("repos set --dry-run mutated repo")
	}
	code, out, errOut = runCLI(t, dir, "repos", "set", "octo/payments-api", "--publish-enabled", "true", "--yes", "--json", "--server", ts.URL)
	if code != 0 || !strings.Contains(out, `"publishEnabled": true`) {
		t.Fatalf("repos set --yes: code=%d out=%q err=%q", code, out, errOut)
	}

	// Queue view delete guard and workspace retention guard.
	if code, _, _ := runCLI(t, dir, "workspace", "queue-views", "delete", "qv1", "--server", ts.URL); code != 2 {
		t.Fatalf("queue-views delete without --yes exit=%d, want 2", code)
	}
	if code, _, _ := runCLI(t, dir, "workspace", "retention", "set", "--days", "7", "--server", ts.URL); code != 2 {
		t.Fatalf("retention set without --yes exit=%d, want 2", code)
	}
	if code, _, _ := runCLI(t, dir, "settings", "studio", "delete", "--server", ts.URL); code != 2 {
		t.Fatalf("studio delete without --yes exit=%d, want 2", code)
	}

	// Publish preview without --yes: confirmationRequired and no external write.
	code, out, errOut = runCLI(t, dir, "runs", "publish", "run_pr42_latest", "--mode", "review_comment", "--server", ts.URL, "--json")
	if code != 0 || !strings.Contains(out, `"confirmationRequired": true`) || !strings.Contains(out, `"published": false`) {
		t.Fatalf("runs publish preview: code=%d out=%q err=%q", code, out, errOut)
	}

	// Connect token lifecycle from CLI.
	code, out, errOut = runCLI(t, dir, "connect", "create", "cli-agent", "--workspace", "shadow", "--capability", "read", "--server", ts.URL, "--json")
	if code != 0 || !strings.Contains(out, "dot_") {
		t.Fatalf("connect create: code=%d out=%q err=%q", code, out, errOut)
	}
	var created struct {
		Agent struct {
			ID string `json:"id"`
		} `json:"agent"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(out), &created); err != nil {
		t.Fatalf("decode connect create: %v", err)
	}
	// CLI list never prints token.
	code, listOut, _ := runCLI(t, dir, "connect", "list", "--server", ts.URL, "--json")
	if code != 0 || strings.Contains(listOut, created.Token) {
		t.Fatalf("connect list leaked token: %s", listOut)
	}
	// Revoke preview then confirm.
	code, out, _ = runCLI(t, dir, "connect", "revoke", created.Agent.ID, "--server", ts.URL, "--json")
	if code != 0 || !strings.Contains(out, `"confirmationRequired": true`) || !strings.Contains(out, `"revoked": false`) {
		t.Fatalf("connect revoke preview: code=%d out=%q", code, out)
	}
	if code, _, _ := runCLI(t, dir, "connect", "revoke", created.Agent.ID, "--yes", "--server", ts.URL, "--json"); code != 0 {
		t.Fatal("connect revoke --yes failed")
	}
}

func TestCLIScopedReadTokenCannotWriteAndWorkspaceIsolation(t *testing.T) {
	requireIsolatedCLIEnv(t)
	profiles := filepath.Join(t.TempDir(), "profiles.json")
	t.Setenv("DIFFOTTER_PROFILES_FILE", profiles)
	t.Setenv("DIFFOTTER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("DIFFOTTER_API_URL", "")
	t.Setenv("DIFFOTTER_WORKSPACE", "")
	t.Setenv("DIFFOTTER_PROFILE", "")
	// Team mode is opt-in on the API; MemStore satisfies the team principal store.
	ms, ts := testAPIServer(t, api.WithAPIToken("op-token-team"), api.WithTeamMode(true), api.WithMeta(api.ServerMeta{Workspace: "shadow"}))
	readToken := "dot_cli_read_secret"
	sum := sha256.Sum256([]byte(readToken))
	p := &store.Principal{Name: "cli-read", TokenHash: hex.EncodeToString(sum[:]), Description: "CLI read token"}
	if err := ms.CreatePrincipal(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.CreateMembership(context.Background(), &store.Membership{PrincipalID: p.ID, WorkspaceID: "shadow", Capability: "read"}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("DIFFOTTER_API_TOKEN", readToken)

	// Login stores read token; whoami reports read capability.
	code, out, errOut := runCLI(t, dir, "login", "--server", ts.URL, "--workspace", "shadow", "--json")
	if code != 0 || strings.Contains(out, readToken) || !strings.Contains(out, `"capability": "read"`) {
		t.Fatalf("read login: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, dir, "repos", "list", "--json")
	if code != 0 || !strings.Contains(out, "octo/payments-api") || strings.Contains(out, "restricted/secret-core") {
		t.Fatalf("read token repos list scoped wrong: code=%d out=%q err=%q", code, out, errOut)
	}
	// Read token cannot triage via CLI.
	code, out, errOut = runCLI(t, dir, "findings", "triage", "f_pr42_extra", "--disposition", "accepted", "--json")
	if code != 1 || !strings.Contains(errOut, "403") {
		t.Fatalf("read token CLI triage: code=%d out=%q err=%q", code, out, errOut)
	}
	f, _ := ms.GetFinding(context.Background(), "f_pr42_extra")
	if f.Disposition == store.DispositionAccepted {
		t.Fatal("read token mutated finding through CLI")
	}
	// Read token cannot create a review via CLI.
	patchPath := filepath.Join(dir, "patch.diff")
	if err := os.WriteFile(patchPath, []byte("diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1,2 @@\n a\n+b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runCLI(t, dir, "review", "store", "--file", patchPath, "--repository", "local/x", "--json")
	if code != 1 || !strings.Contains(errOut, "403") {
		t.Fatalf("read token CLI review store: code=%d err=%q", code, errOut)
	}

	// Second workspace token cannot reach shadow resources.
	otherToken := "dot_cli_other_secret"
	sum2 := sha256.Sum256([]byte(otherToken))
	p2 := &store.Principal{Name: "cli-other", TokenHash: hex.EncodeToString(sum2[:])}
	if err := ms.CreatePrincipal(context.Background(), p2); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.CreateMembership(context.Background(), &store.Membership{PrincipalID: p2.ID, WorkspaceID: "other-ws", Capability: "read"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIFFOTTER_API_TOKEN", otherToken)
	code, out, errOut = runCLI(t, dir, "repos", "list", "--workspace", "other-ws", "--json")
	if code != 0 || strings.Contains(out, "octo/payments-api") {
		t.Fatalf("other workspace list: code=%d out=%q err=%q", code, out, errOut)
	}
	code, _, errOut = runCLI(t, dir, "repos", "show", "octo/payments-api", "--json")
	if code != 1 || !strings.Contains(errOut, "404") {
		t.Fatalf("cross-workspace repo via CLI: code=%d err=%q", code, errOut)
	}
}

func TestCLICompletionCoversAgentSurfaceCommands(t *testing.T) {
	requireIsolatedCLIEnv(t)
	for _, shell := range []string{"bash", "zsh", "fish"} {
		var out, errOut bytes.Buffer
		if code := Run([]string{"completion", shell}, &out, &errOut); code != 0 {
			t.Fatalf("completion %s failed", shell)
		}
		for _, want := range []string{"login", "connect", "runs", "findings", "policy", "workspace", "settings", "mcp", "allow-write"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("completion %s missing %q", shell, want)
			}
		}
	}
}
