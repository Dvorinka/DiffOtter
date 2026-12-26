package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

var (
	mcpBuildOnce sync.Once
	mcpBinPath   string
	mcpBinDir    string
	mcpBuildErr  error
)

func TestMain(m *testing.M) {
	scratch, err := isolateCLITestEnvironment()
	if err != nil {
		fmt.Fprintf(os.Stderr, "isolate CLI test environment: %v\n", err)
		os.Exit(1)
	}
	cwd, _ := os.Getwd()
	code := m.Run()
	if cwd != "" {
		_ = os.Chdir(cwd)
	}
	if mcpBinDir != "" {
		_ = os.RemoveAll(mcpBinDir)
	}
	_ = os.RemoveAll(scratch)
	os.Exit(code)
}

// isolateCLITestEnvironment keeps HOME, XDG directories, keyrings and
// credentials under a private scratch directory below ~/.cache before any CLI
// test runs. Tests never read or write the operator's real client configs.
func isolateCLITestEnvironment() (string, error) {
	realHome, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(realHome) == "" {
		return "", fmt.Errorf("home directory is empty")
	}
	base := filepath.Join(realHome, ".cache", "diffotter-phase2-work")
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(base, 0o700); err != nil {
		return "", err
	}
	scratch, err := os.MkdirTemp(base, "cli-test-")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(scratch, 0o700); err != nil {
		_ = os.RemoveAll(scratch)
		return "", err
	}
	for _, dir := range []string{"tmp", "gnupg", "runtime", "home", "xdg-config", "xdg-cache", "xdg-data", "xdg-state"} {
		if err := os.MkdirAll(filepath.Join(scratch, dir), 0o700); err != nil {
			_ = os.RemoveAll(scratch)
			return "", err
		}
	}
	isolation := map[string]string{
		"HOME":                     filepath.Join(scratch, "home"),
		"XDG_CONFIG_HOME":          filepath.Join(scratch, "xdg-config"),
		"XDG_CACHE_HOME":           filepath.Join(scratch, "xdg-cache"),
		"XDG_DATA_HOME":            filepath.Join(scratch, "xdg-data"),
		"XDG_STATE_HOME":           filepath.Join(scratch, "xdg-state"),
		"XDG_RUNTIME_DIR":          filepath.Join(scratch, "runtime"),
		"TMPDIR":                   filepath.Join(scratch, "tmp"),
		"TMP":                      filepath.Join(scratch, "tmp"),
		"TEMP":                     filepath.Join(scratch, "tmp"),
		"GNUPGHOME":                filepath.Join(scratch, "gnupg"),
		"SSH_AUTH_SOCK":            filepath.Join(scratch, "ssh-agent.sock"),
		"DBUS_SESSION_BUS_ADDRESS": "",
		"DIFFOTTER_HOME":           filepath.Join(scratch, "home"),
	}
	for _, key := range []string{
		"DIFFOTTER_CONFIG", "DIFFOTTER_PROFILES_FILE",
		"DIFFOTTER_API_TOKEN", "DIFFOTTER_API_URL", "DIFFOTTER_PROFILE", "DIFFOTTER_WORKSPACE",
		"DIFFOTTER_LOCAL_STATE_FILE", "DIFFOTTER_PROVIDER_URL", "DIFFOTTER_PROVIDER_API_KEY",
		"DIFFOTTER_SUPPORT_API_KEY", "DIFFOTTER_GITHUB_TOKEN", "DIFFOTTER_GITLAB_TOKEN",
		"DIFFOTTER_FORGEJO_TOKEN", "DIFFOTTER_BITBUCKET_TOKEN", "DIFFOTTER_AZUREDEVOPS_TOKEN",
		"GITHUB_TOKEN", "GH_TOKEN", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "OPENROUTER_API_KEY",
		"GITLAB_TOKEN", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
		"GOOGLE_APPLICATION_CREDENTIALS",
	} {
		isolation[key] = ""
	}
	for key, value := range isolation {
		if err := os.Setenv(key, value); err != nil {
			_ = os.RemoveAll(scratch)
			return "", err
		}
	}
	if got := os.Getenv("HOME"); got != isolation["HOME"] {
		_ = os.RemoveAll(scratch)
		return "", fmt.Errorf("HOME isolation failed: got %q", got)
	}
	return scratch, nil
}

// buildDiffOtter builds the diffotter binary once per test package and
// returns its path.
func buildDiffOtter(t *testing.T) string {
	t.Helper()
	mcpBuildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "diffotter-mcp-bin-*")
		if err != nil {
			mcpBuildErr = err
			return
		}
		mcpBinDir = dir
		binPath := filepath.Join(dir, "diffotter")
		cmd := exec.Command("go", "build", "-o", binPath, "github.com/Dvorinka/DiffOtter/cmd/diffotter")
		cmd.Env = os.Environ()
		out, err := cmd.CombinedOutput()
		if err != nil {
			mcpBuildErr = &buildError{err: err, out: string(out)}
			return
		}
		mcpBinPath = binPath
	})
	if mcpBuildErr != nil {
		t.Fatalf("build diffotter: %v", mcpBuildErr)
	}
	return mcpBinPath
}

type buildError struct {
	err error
	out string
}

func (e *buildError) Error() string {
	return e.err.Error() + "\n" + e.out
}

// runMcpStdio spawns `diffotter mcp serve --demo` with the given stdin and
// returns stdout, stderr, and the exit code.
func runMcpStdio(t *testing.T, binPath string, extraArgs []string, stdin string) (stdout, stderr string, exitCode int) {
	t.Helper()
	args := append([]string{"mcp", "serve", "--demo"}, extraArgs...)
	cmd := exec.Command(binPath, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	exitCode = 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			t.Fatalf("run: %v", err)
		}
	}
	return outBuf.String(), errBuf.String(), exitCode
}

func decodeCLIToolResult(t *testing.T, line, version string) json.RawMessage {
	t.Helper()
	var resp struct {
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			StructuredContent map[string]any `json:"structuredContent"`
			IsError           bool           `json:"isError"`
		} `json:"result"`
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		t.Fatalf("decode tools/call response: %v\n%s", err, line)
	}
	if resp.Error != nil {
		t.Fatalf("tools/call protocol error = %+v", resp.Error)
	}
	if len(resp.Result.Content) != 1 || resp.Result.Content[0].Type != "text" {
		t.Fatalf("CallToolResult content invalid: %s", line)
	}
	if resp.Result.IsError {
		t.Fatalf("unexpected tool error: %s", line)
	}
	if version == "2025-06-18" {
		if resp.Result.StructuredContent == nil {
			t.Fatalf("2025-06-18 missing structuredContent: %s", line)
		}
	} else if strings.Contains(line, `"structuredContent"`) {
		t.Fatalf("%s must not include structuredContent: %s", version, line)
	}
	return json.RawMessage(resp.Result.Content[0].Text)
}

func TestMcpServeSubprocessInitialize(t *testing.T) {
	binPath := buildDiffOtter(t)
	stdin := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n"
	stdout, stderr, code := runMcpStdio(t, binPath, nil, stdin)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", code, stderr)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses (initialize + tools/list; notification has none), got %d: %q", len(lines), stdout)
	}

	// First response: initialize result.
	var initResp struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Result  struct {
			ProtocolVersion string `json:"protocolVersion"`
			ServerInfo      struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatalf("decode initialize response: %v", err)
	}
	if initResp.Result.ProtocolVersion != "2025-03-26" {
		t.Errorf("protocolVersion = %q", initResp.Result.ProtocolVersion)
	}
	if initResp.Result.ServerInfo.Name != "diffotter" {
		t.Errorf("serverInfo.name = %q", initResp.Result.ServerInfo.Name)
	}

	// Second response: tools/list.
	var toolsResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &toolsResp); err != nil {
		t.Fatalf("decode tools/list response: %v", err)
	}
	if len(toolsResp.Result.Tools) == 0 {
		t.Error("expected tools in tools/list")
	}
	// Write-proposal tool must be absent by default.
	for _, tool := range toolsResp.Result.Tools {
		if tool.Name == "diffotter_propose_review_action" {
			t.Error("propose_review_action must be absent by default")
		}
	}
}

func TestMcpServeSubprocessToolsCall(t *testing.T) {
	binPath := buildDiffOtter(t)
	stdin := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"diffotter_list_reviews","arguments":{"limit":5}}}` + "\n" +
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"diffotter_list_findings","arguments":{"runId":"run_pr42_latest","limit":5}}}` + "\n"
	stdout, stderr, code := runMcpStdio(t, binPath, nil, stdin)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", code, stderr)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 responses, got %d: %q", len(lines), stdout)
	}

	// tools/call list_reviews result: CallToolResult text content, no raw payload at top level.
	var callResp struct {
		Reviews  []map[string]any `json:"reviews"`
		Count    int              `json:"count"`
		ReadOnly bool             `json:"readOnly"`
	}
	if err := json.Unmarshal(decodeCLIToolResult(t, lines[1], "2025-03-26"), &callResp); err != nil {
		t.Fatalf("decode list_reviews payload: %v", err)
	}
	if callResp.Count == 0 {
		t.Error("expected reviews from demo data")
	}
	if !callResp.ReadOnly {
		t.Error("readOnly must be true")
	}

	// tools/call list_findings result.
	var findResp struct {
		Findings []map[string]any `json:"findings"`
		Count    int              `json:"count"`
	}
	if err := json.Unmarshal(decodeCLIToolResult(t, lines[2], "2025-03-26"), &findResp); err != nil {
		t.Fatalf("decode list_findings payload: %v", err)
	}
	if findResp.Count == 0 {
		t.Error("expected findings from demo data")
	}
}

func TestMcpServeSubprocessWriteProposalsFlag(t *testing.T) {
	binPath := buildDiffOtter(t)
	stdin := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n"
	stdout, _, code := runMcpStdio(t, binPath, []string{"--allow-write-proposals"}, stdin)
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	var toolsResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &toolsResp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	found := false
	for _, tool := range toolsResp.Result.Tools {
		if tool.Name == "diffotter_propose_review_action" {
			found = true
		}
	}
	if !found {
		t.Error("propose_review_action must be present with --allow-write-proposals")
	}
}

func TestMcpServeSubprocessCleanEOF(t *testing.T) {
	binPath := buildDiffOtter(t)
	// Empty stdin: immediate EOF must exit 0 with no output.
	stdout, stderr, code := runMcpStdio(t, binPath, nil, "")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", code, stderr)
	}
	if strings.TrimSpace(stdout) != "" {
		t.Errorf("expected no stdout on EOF, got %q", stdout)
	}
}

func TestMcpServeSubprocessNoSource(t *testing.T) {
	binPath := buildDiffOtter(t)
	cmd := exec.Command(binPath, "mcp", "serve")
	cmd.Stdin = strings.NewReader("")
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	err := cmd.Run()
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("expected exit error, got %v", err)
	}
	if exitErr.ExitCode() != 2 {
		t.Errorf("exit code = %d, want 2", exitErr.ExitCode())
	}
	if !strings.Contains(errBuf.String(), "exactly one of") {
		t.Errorf("stderr should explain source requirement, got %q", errBuf.String())
	}
}

func TestMcpServeSubprocessBothSources(t *testing.T) {
	binPath := buildDiffOtter(t)
	cmd := exec.Command(binPath, "mcp", "serve", "--demo", "--dsn", "host=127.0.0.1")
	cmd.Stdin = strings.NewReader("")
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	err := cmd.Run()
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("expected exit error, got %v", err)
	}
	if exitErr.ExitCode() != 2 {
		t.Errorf("exit code = %d, want 2", exitErr.ExitCode())
	}
}

func TestMcpHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"mcp", "--help"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if !strings.Contains(stdout.String(), "mcp serve") {
		t.Error("help should mention mcp serve")
	}
}

func TestMcpServeHelp(t *testing.T) {
	// --help flag prints usage to stderr (flag package convention).
	var stdout, stderr bytes.Buffer
	code := Run([]string{"mcp", "serve", "--help"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	out := stderr.String()
	for _, want := range []string{"--dsn", "--demo", "--workspace", "--allow-write-proposals", "--config"} {
		if !strings.Contains(out, want) {
			t.Errorf("serve help missing %q", want)
		}
	}

	// help mcp serve topic prints to stdout.
	var stdout2, stderr2 bytes.Buffer
	code = Run([]string{"help", "mcp", "serve"}, &stdout2, &stderr2)
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if !strings.Contains(stdout2.String(), "--allow-write-proposals") {
		t.Error("help mcp serve should mention --allow-write-proposals")
	}
}

func TestMcpUnknownSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"mcp", "bogus"}, &stdout, &stderr)
	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
}

func TestMcpInMainUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--help"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if !strings.Contains(stdout.String(), "mcp") {
		t.Error("main usage should list mcp command")
	}
}

func TestMcpCompletionBash(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"completion", "bash"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "mcp") {
		t.Error("bash completion should include mcp")
	}
	if !strings.Contains(out, "--allow-write-proposals") {
		t.Error("bash completion should include --allow-write-proposals")
	}
}

func TestMcpCompletionZsh(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"completion", "zsh"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if !strings.Contains(stdout.String(), "mcp") {
		t.Error("zsh completion should include mcp")
	}
}

func TestMcpCompletionFish(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"completion", "fish"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "mcp") {
		t.Error("fish completion should include mcp")
	}
	if !strings.Contains(out, "--allow-write-proposals") && !strings.Contains(out, "allow-write-proposals") {
		t.Error("fish completion should include allow-write-proposals")
	}
}

// TestMcpServeDSNGated runs the subprocess against a real Postgres DSN when
// DIFFOTTER_TEST_DSN is set; otherwise it skips.
func TestMcpServeDSNGated(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("DIFFOTTER_TEST_DSN"))
	if dsn == "" {
		t.Skip("DIFFOTTER_TEST_DSN not set; skipping DB-backed MCP test")
	}
	binPath := buildDiffOtter(t)
	cmd := exec.Command(binPath, "mcp", "serve", "--dsn", dsn)
	cmd.Stdin = strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}` + "\n" +
			`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
			`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n",
	)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("mcp serve --dsn: %v\nstderr: %s", err, errBuf.String())
	}
	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses, got %d", len(lines))
	}
}
