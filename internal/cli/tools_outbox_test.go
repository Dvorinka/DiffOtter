package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const cliTestExport = `{
  "schemaVersion": 1,
  "project": "demo",
  "findings": [
    {"ruleId": "rule-1", "severity": "warning", "message": "debug leftover", "path": "main.go", "startLine": 3}
  ],
  "dependencies": [
    {"name": "lib", "version": "1.0.0", "manifestPath": "go.mod",
     "vulnerabilities": [{"id": "CVE-1", "severity": "high", "summary": "overflow"}]}
  ]
}`

func writeCLITestConfig(t *testing.T, dir, extra string) string {
	t.Helper()
	path := filepath.Join(dir, "config.json")
	content := "{" + extra + "}"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestToolsParcelotFetchFromFile(t *testing.T) {
	dir := t.TempDir()
	exportPath := filepath.Join(dir, "export.json")
	if err := os.WriteFile(exportPath, []byte(cliTestExport), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := writeCLITestConfig(t, dir, `"parcelotFile": "`+exportPath+`"`)

	var out, errOut strings.Builder
	code := Run([]string{"tools", "parcelot", "fetch", "--config", cfgPath}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"version":"2.1.0"`) || !strings.Contains(out.String(), `"name":"parcelot"`) {
		t.Fatalf("sarif output missing expected content: %s", out.String())
	}
	if !strings.Contains(out.String(), "dependency:lib") {
		t.Fatalf("sarif output missing dependency rule: %s", out.String())
	}

	// JSON summary format.
	out.Reset()
	errOut.Reset()
	code = Run([]string{"tools", "parcelot", "fetch", "--config", cfgPath, "--format", "json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("json exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"findings": 1`) || !strings.Contains(out.String(), `"vulnerabilities": 1`) {
		t.Fatalf("summary output missing counts: %s", out.String())
	}

	// Explicit --output writes the file and keeps stdout clean.
	out.Reset()
	errOut.Reset()
	outPath := filepath.Join(dir, "out.sarif")
	code = Run([]string{"tools", "parcelot", "fetch", "--config", cfgPath, "--output", outPath}, &out, &errOut)
	if code != 0 {
		t.Fatalf("output exit=%d stderr=%s", code, errOut.String())
	}
	if out.String() != "" {
		t.Fatalf("stdout not clean with --output: %q", out.String())
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"version":"2.1.0"`) {
		t.Fatalf("output file missing sarif: %s", data)
	}
}

func TestToolsParcelotFetchFromAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cli-test-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(cliTestExport))
	}))
	defer server.Close()
	dir := t.TempDir()
	cfgPath := writeCLITestConfig(t, dir,
		`"parcelotUrl": "`+server.URL+`", "parcelotProject": "demo", "parcelotToken": "cli-test-token"`)

	var out, errOut strings.Builder
	code := Run([]string{"tools", "parcelot", "fetch", "--config", cfgPath}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"name":"parcelot"`) {
		t.Fatalf("missing sarif output: %s", out.String())
	}
	if strings.Contains(out.String(), "cli-test-token") || strings.Contains(errOut.String(), "cli-test-token") {
		t.Fatal("token leaked into output")
	}
}

func TestToolsParcelotFetchRefusals(t *testing.T) {
	dir := t.TempDir()
	emptyCfg := writeCLITestConfig(t, dir, "")

	// Not configured.
	var out, errOut strings.Builder
	if code := Run([]string{"tools", "parcelot", "fetch", "--config", emptyCfg}, &out, &errOut); code != 2 {
		t.Fatalf("unconfigured exit=%d, want 2 (stderr=%s)", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "not configured") {
		t.Fatalf("stderr=%q", errOut.String())
	}

	// Bad format.
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"tools", "parcelot", "fetch", "--config", emptyCfg, "--format", "yaml"}, &out, &errOut); code != 2 {
		t.Fatalf("bad format exit=%d, want 2", code)
	}

	// Missing export file.
	out.Reset()
	errOut.Reset()
	missingCfg := writeCLITestConfig(t, dir, `"parcelotFile": "`+filepath.Join(dir, "missing.json")+`"`)
	if code := Run([]string{"tools", "parcelot", "fetch", "--config", missingCfg}, &out, &errOut); code != 1 {
		t.Fatalf("missing file exit=%d, want 1 (stderr=%s)", code, errOut.String())
	}

	// Malformed export.
	out.Reset()
	errOut.Reset()
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	badCfg := writeCLITestConfig(t, dir, `"parcelotFile": "`+badPath+`"`)
	if code := Run([]string{"tools", "parcelot", "fetch", "--config", badCfg}, &out, &errOut); code != 1 {
		t.Fatalf("malformed exit=%d, want 1", code)
	}

	// Unknown subcommand and help.
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"tools", "parcelot", "bogus"}, &out, &errOut); code != 2 {
		t.Fatalf("bogus subcommand exit=%d, want 2", code)
	}
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"tools", "help"}, &out, &errOut); code != 0 {
		t.Fatalf("tools help exit=%d, want 0", code)
	}
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"help", "tools"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "parcelot") {
		t.Fatalf("help tools exit=%d out=%s", code, out.String())
	}
}

func TestOutboxCLIRefusalsWithoutDSN(t *testing.T) {
	dir := t.TempDir()
	emptyCfg := writeCLITestConfig(t, dir, "")
	t.Setenv("DIFFOTTER_CONFIG", emptyCfg)
	t.Setenv("DIFFOTTER_DSN", "")

	var out, errOut strings.Builder
	if code := Run([]string{"outbox", "list"}, &out, &errOut); code != 2 {
		t.Fatalf("list without dsn exit=%d, want 2 (stderr=%s)", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"outbox", "drain", "--config", emptyCfg}, &out, &errOut); code != 2 {
		t.Fatalf("drain without destinations exit=%d, want 2 (stderr=%s)", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "no outbox destinations") {
		t.Fatalf("stderr=%q", errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"outbox", "retry"}, &out, &errOut); code != 2 {
		t.Fatalf("retry without id exit=%d, want 2", code)
	}
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"outbox", "bogus"}, &out, &errOut); code != 2 {
		t.Fatalf("bogus subcommand exit=%d, want 2", code)
	}
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"help", "outbox"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "drain") {
		t.Fatalf("help outbox exit=%d out=%s", code, out.String())
	}
}

func TestOutboxCLIDrainWithLoopbackDestination(t *testing.T) {
	// Drain refuses cleanly when the DSN is unreachable rather than making
	// any delivery attempt.
	dir := t.TempDir()
	cfgPath := writeCLITestConfig(t, dir, `"outboxDestinations": [{"id": "d1", "url": "http://127.0.0.1:1/hook", "events": ["review_summary"], "secret": "cli-test-secret"}]`)
	var out, errOut strings.Builder
	code := Run([]string{"outbox", "drain", "--config", cfgPath, "--dsn", "host=127.0.0.1 port=1 user=x dbname=y sslmode=disable connect_timeout=1"}, &out, &errOut)
	if code == 0 {
		t.Fatal("drain against unreachable DSN must not succeed")
	}
	if strings.Contains(errOut.String(), "cli-test-secret") {
		t.Fatalf("stderr leaks the destination secret: %s", errOut.String())
	}
}

func TestCompletionIncludesToolsAndOutbox(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		var out, errOut strings.Builder
		if code := Run([]string{"completion", shell}, &out, &errOut); code != 0 {
			t.Fatalf("completion %s exit=%d", shell, code)
		}
		for _, want := range []string{"tools", "outbox"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("completion %s missing %q", shell, want)
			}
		}
	}
}

func TestUsageListsToolsAndOutbox(t *testing.T) {
	var out, errOut strings.Builder
	if code := Run([]string{"help"}, &out, &errOut); code != 0 {
		t.Fatalf("help exit=%d", code)
	}
	if !strings.Contains(out.String(), "tools") || !strings.Contains(out.String(), "outbox") {
		t.Fatalf("usage missing new commands: %s", out.String())
	}
}
