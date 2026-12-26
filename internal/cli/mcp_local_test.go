package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initLocalMCPRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "user.email", "test@example.invalid")
	run("config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "main.go")
	run("commit", "-q", "-m", "init")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {\n\tvar x = 1\n\t_ = x\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestMcpServeLocalSubprocess(t *testing.T) {
	binPath := buildDiffOtter(t)
	repo := initLocalMCPRepo(t)
	statePath := filepath.Join(t.TempDir(), "state.json")
	stdin := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"diffotter_list_reviews","arguments":{"limit":5}}}` + "\n"
	cmd := exec.Command(binPath, "mcp", "serve", "--local", "--state-file", statePath, "--staged")
	cmd.Dir = repo
	cmd.Stdin = strings.NewReader(stdin)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("mcp serve --local: %v stderr=%q", err, errBuf.String())
	}
	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses, got %d: %q", len(lines), outBuf.String())
	}
	var callResp struct {
		Result struct {
			Reviews []map[string]any `json:"reviews"`
			Count   int              `json:"count"`
		} `json:"result"`
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &callResp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if callResp.Error != nil {
		t.Fatalf("list_reviews error: %+v", callResp.Error)
	}
	if callResp.Result.Count == 0 {
		t.Fatal("expected local review data from checkout")
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("MCP server must not create or write the state file: %v", err)
	}
}

func TestMcpServeLocalCorruptStateQuarantine(t *testing.T) {
	binPath := buildDiffOtter(t)
	repo := initLocalMCPRepo(t)
	statePath := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(statePath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binPath, "mcp", "serve", "--local", "--state-file", statePath)
	cmd.Dir = repo
	cmd.Stdin = strings.NewReader("")
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
		t.Fatalf("corrupt state without quarantine err=%v stderr=%q", err, errBuf.String())
	}
	if strings.Contains(errBuf.String(), statePath) {
		t.Fatalf("stderr leaked state path: %q", errBuf.String())
	}

	cmd = exec.Command(binPath, "mcp", "serve", "--local", "--state-file", statePath, "--state-file-quarantine")
	cmd.Dir = repo
	cmd.Stdin = strings.NewReader("")
	errBuf.Reset()
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("quarantine run: %v stderr=%q", err, errBuf.String())
	}
	if _, err := os.Stat(statePath + ".bak"); err != nil {
		t.Fatalf("expected .bak quarantine: %v", err)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("state file should have been moved: %v", err)
	}
	if !strings.Contains(errBuf.String(), "quarantined") {
		t.Fatalf("expected quarantine warning, got %q", errBuf.String())
	}
}

func TestMcpServeLocalFlagValidationAndHelp(t *testing.T) {
	binPath := buildDiffOtter(t)
	for _, args := range [][]string{
		{"mcp", "serve", "--demo", "--state-file", "/tmp/x.json"},
		{"mcp", "serve", "--local", "--staged", "--base", "main"},
		{"mcp", "serve", "--local", "--state-file-quarantine"},
	} {
		cmd := exec.Command(binPath, args...)
		cmd.Stdin = strings.NewReader("")
		var errBuf bytes.Buffer
		cmd.Stderr = &errBuf
		err := cmd.Run()
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
			t.Fatalf("args %v err=%v stderr=%q, want exit 2", args, err, errBuf.String())
		}
	}
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"help", "mcp", "serve"}, &stdout, &stderr); code != 0 {
		t.Fatalf("help mcp serve exit = %d", code)
	}
	for _, want := range []string{"--local", "--state-file", "--state-file-quarantine", "--staged", "--base", "--policy"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("help mcp serve missing %q", want)
		}
	}
}
