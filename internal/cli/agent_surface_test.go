package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func TestLoginProfilesWhoamiAndTokenHandling(t *testing.T) {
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
	home := t.TempDir()
	dir := t.TempDir()
	clients := map[string]string{
		"claude":   filepath.Join(home, ".claude.json"),
		"cursor":   filepath.Join(home, ".cursor", "mcp.json"),
		"opencode": filepath.Join(home, ".config", "opencode", "opencode.json"),
		"vscode":   filepath.Join(home, ".config", "Code", "User", "mcp.json"),
		"codex":    filepath.Join(home, ".codex", "config.toml"),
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
		var res map[string]any
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatalf("install json %s: %v\n%s", client, err, out)
		}
		if res["changed"] != true || res["wrote"] != true {
			t.Fatalf("install %s result = %+v", client, res)
		}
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
		// Idempotent second run.
		code, out, _ = runCLI(t, dir, "mcp", "install", client, "--home", home, "--json")
		if code != 0 {
			t.Fatalf("second install %s failed", client)
		}
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatal(err)
		}
		if res["changed"] != false || res["wrote"] != false {
			t.Fatalf("second install %s not idempotent: %+v", client, res)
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

	// Dry-run shows preview diff and writes nothing.
	dryHome := t.TempDir()
	code, out, errOut = runCLI(t, dir, "mcp", "install", "claude", "--home", dryHome, "--dry-run", "--json")
	if code != 0 || !strings.Contains(out, `+`) || !strings.Contains(out, "--- a/") {
		t.Fatalf("dry-run: code=%d out=%q err=%q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(dryHome, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("dry-run wrote config file")
	}

	// Remote HTTP install reads token from env, redacts token in preview/stdout, writes header.
	t.Setenv("DIFFOTTER_API_TOKEN", "dot_secret_mcp_value_999")
	remoteHome := t.TempDir()
	code, out, errOut = runCLI(t, dir, "mcp", "install", "claude", "--home", remoteHome, "--url", "http://127.0.0.1:8080/v1/mcp", "--json")
	if code != 0 {
		t.Fatalf("remote install: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNotContains(t, out, "dot_secret_mcp_value_999")
	raw, _ = os.ReadFile(filepath.Join(remoteHome, ".claude.json"))
	if !strings.Contains(string(raw), "dot_secret_mcp_value_999") || !strings.Contains(string(raw), `"type": "http"`) || !strings.Contains(string(raw), "/v1/mcp") {
		t.Fatalf("remote config missing http/token:\n%s", raw)
	}
	// Token as argument rejected.
	code, _, _ = runCLI(t, dir, "mcp", "install", "claude", "--home", remoteHome, "--url", "http://127.0.0.1:8080/v1/mcp", "--token", "x")
	if code != 2 {
		t.Fatalf("mcp install --token exit=%d, want 2", code)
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
