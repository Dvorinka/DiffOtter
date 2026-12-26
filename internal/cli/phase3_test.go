package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceRetentionPruneRemotePreviewConfirmAndFake(t *testing.T) {
	requireIsolatedCLIEnv(t)
	type captured struct {
		method string
		path   string
		body   map[string]any
	}
	var got []captured
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		got = append(got, captured{method: r.Method, path: r.URL.Path, body: body})
		w.Header().Set("Content-Type", "application/json")
		write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		if body["apply"] == true {
			write(map[string]any{"dryRun": false, "deliveriesCount": 2, "patchesCleared": 1, "cutoff": "2026-01-01T00:00:00Z", "retentionMode": "explicit", "defaultRetentionDays": 30})
			return
		}
		write(map[string]any{"dryRun": true, "deliveriesCount": 2, "patchesCleared": 1, "cutoff": "2026-01-01T00:00:00Z", "retentionMode": "explicit", "defaultRetentionDays": 30})
	}))
	defer ts.Close()
	t.Setenv("DIFFOTTER_API_TOKEN", "synthetic-retention-operator-token")
	t.Setenv("DIFFOTTER_API_URL", "")
	t.Setenv("DIFFOTTER_PROFILE", "")
	t.Setenv("DIFFOTTER_WORKSPACE", "")
	dir := t.TempDir()

	// Missing confirmation/preview never contacts the server or prunes.
	code, out, errOut := runCLI(t, dir, "workspace", "retention", "prune", "--server", ts.URL, "--json")
	if code != 2 || out != "" || !strings.Contains(errOut, "--yes") || len(got) != 0 {
		t.Fatalf("unconfirmed prune: code=%d out=%q err=%q requests=%d", code, out, errOut, len(got))
	}
	// Both preview and apply flags is rejected without a request.
	code, out, errOut = runCLI(t, dir, "workspace", "retention", "prune", "--server", ts.URL, "--yes", "--dry-run")
	if code != 2 || out != "" || !strings.Contains(errOut, "not both") || len(got) != 0 {
		t.Fatalf("ambiguous prune flags: code=%d out=%q err=%q requests=%d", code, out, errOut, len(got))
	}
	// Dry-run sends apply=false and reports preview mode, never pruning.
	code, out, errOut = runCLI(t, dir, "workspace", "retention", "prune", "--server", ts.URL, "--older-than", "7d", "--dry-run")
	if code != 0 || errOut != "" || !strings.Contains(out, "workspace retention prune (preview)") {
		t.Fatalf("prune dry-run: code=%d out=%q err=%q", code, out, errOut)
	}
	if len(got) != 1 || got[0].method != http.MethodPost || got[0].path != "/v1/admin/retention/prune" || got[0].body["apply"] != false || got[0].body["olderThan"] != "7d" {
		t.Fatalf("dry-run request = %+v", got)
	}
	// Explicit --yes sends apply=true.
	code, out, errOut = runCLI(t, dir, "workspace", "retention", "prune", "--server", ts.URL, "--yes", "--json")
	if code != 0 || errOut != "" || !strings.Contains(out, `"dryRun": false`) {
		t.Fatalf("prune apply: code=%d out=%q err=%q", code, out, errOut)
	}
	if len(got) != 2 || got[1].body["apply"] != true {
		t.Fatalf("apply request = %+v", got)
	}
	// Invalid duration is rejected before contacting the server.
	code, out, errOut = runCLI(t, dir, "workspace", "retention", "prune", "--server", ts.URL, "--older-than", "nope", "--dry-run")
	if code != 2 || out != "" || !strings.Contains(errOut, "--older-than") || len(got) != 2 {
		t.Fatalf("bad duration: code=%d out=%q err=%q requests=%d", code, out, errOut, len(got))
	}
	// The old unsupported --yes flag on the local DSN-only command stays invalid.
	code, _, errOut = runCLI(t, dir, "retention", "prune", "--dsn", "host=127.0.0.1 port=1 user=x dbname=x sslmode=disable", "--yes")
	if code != 2 || !strings.Contains(errOut, "flag provided but not defined: -yes") {
		t.Fatalf("local retention prune --yes: code=%d err=%q", code, errOut)
	}
	if len(got) != 2 {
		t.Fatalf("unexpected extra requests: %+v", got)
	}
}

func TestGroupHelpShortCircuitsBeforeProfileAndConfigRead(t *testing.T) {
	requireIsolatedCLIEnv(t)
	dir := t.TempDir()
	profiles := filepath.Join(dir, "profiles.json")
	config := filepath.Join(dir, "config.json")
	if err := os.WriteFile(profiles, []byte("{not-valid-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("{not-valid-config"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIFFOTTER_PROFILES_FILE", profiles)
	t.Setenv("DIFFOTTER_CONFIG", config)
	t.Setenv("DIFFOTTER_PROFILE", "")
	t.Setenv("DIFFOTTER_API_URL", "")
	t.Setenv("DIFFOTTER_API_TOKEN", "")
	t.Setenv("DIFFOTTER_WORKSPACE", "")

	// A real dispatch would load the malformed profiles file and fail.
	code, out, errOut := runCLI(t, dir, "connect", "list")
	if code != 2 || out != "" || !strings.Contains(errOut, "profiles file is invalid JSON") {
		t.Fatalf("connect list with malformed profiles: code=%d out=%q err=%q", code, out, errOut)
	}
	for _, group := range []string{"connect", "workspace", "runs", "findings"} {
		for _, help := range []string{"help", "-h", "--help"} {
			code, out, errOut := runCLI(t, dir, group, help)
			if code != 0 || errOut != "" || !strings.Contains(out, "Usage: diffotter "+group) {
				t.Fatalf("%s %s: code=%d out=%q err=%q", group, help, code, out, errOut)
			}
		}
	}
}

func TestMcpInstallCopiedCommandFormWithStdinTokenIsolated(t *testing.T) {
	requireIsolatedCLIEnv(t)
	home := t.TempDir()
	dir := t.TempDir()
	const syntheticToken = "dot_phase3_copied_stdin_secret"
	t.Setenv("DIFFOTTER_API_TOKEN", "")
	setStdinFile(t, syntheticToken+"\n")
	url := "http://127.0.0.1:8080/v1/mcp"
	code, out, errOut := runCLI(t, dir, "mcp", "install", "codex", "--url", url, "--home", home, "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("copied command form: code=%d out=%q err=%q", code, out, errOut)
	}
	requireNoSubstrings(t, out+"\n"+errOut, syntheticToken)
	raw, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), url) || !strings.Contains(string(raw), syntheticToken) {
		t.Fatalf("codex config missing endpoint/token:\n%s", raw)
	}
	if info, _ := os.Stat(filepath.Join(home, ".codex", "config.toml")); info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o, want 0600", info.Mode().Perm())
	}
	// The dry-run preview uses the same URL and token guidance without writing.
	dryHome := t.TempDir()
	setStdinFile(t, syntheticToken+"\n")
	code, out, errOut = runCLI(t, dir, "mcp", "install", "codex", "--url", url, "--home", dryHome, "--dry-run", "--json")
	if code != 0 || errOut != "" || strings.Contains(out, syntheticToken) {
		t.Fatalf("dry-run copied command: code=%d out=%q err=%q", code, out, errOut)
	}
	var dry map[string]any
	if err := json.Unmarshal([]byte(out), &dry); err != nil || !strings.Contains(fmt.Sprint(dry["diff"]), "<redacted>") {
		t.Fatalf("dry-run preview missing redacted diff: %s err=%v", out, err)
	}
	if _, err := os.Stat(filepath.Join(dryHome, ".codex", "config.toml")); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote codex config")
	}
}
