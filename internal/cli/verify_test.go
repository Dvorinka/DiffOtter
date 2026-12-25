package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/verify"
)

func writeVerifyConfig(t *testing.T, dir, content string) string {
	t.Helper()
	path := filepath.Join(dir, "verify-config.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestVerifyCommandInputValidation(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "a.txt", "a\n")
	commitAll(t, dir, "feat: base")
	configPath := writeVerifyConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [{"id": "ok", "title": "OK", "argv": ["sh", "-c", "true"]}]
	}`)
	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{"help", []string{"verify", "--help"}, 0},
		{"help topic", []string{"help", "verify"}, 0},
		{"no subcommand", []string{"verify"}, 2},
		{"unknown subcommand", []string{"verify", "bogus"}, 2},
		{"suggest help", []string{"verify", "suggest", "--help"}, 0},
		{"run help", []string{"verify", "run", "--help"}, 0},
		{"run missing scenario", []string{"verify", "run", "--config", configPath, "--repo", dir}, 2},
		{"run missing config", []string{"verify", "run", "--scenario", "ok", "--repo", dir}, 2},
		{"run bad format", []string{"verify", "run", "--scenario", "ok", "--config", configPath, "--repo", dir, "--format", "xml"}, 2},
		{"run extra arg", []string{"verify", "run", "--scenario", "ok", "--config", configPath, "--repo", dir, "extra"}, 2},
		{"run unknown scenario", []string{"verify", "run", "--scenario", "missing", "--config", configPath, "--repo", dir}, 2},
		{"run missing config file", []string{"verify", "run", "--scenario", "ok", "--config", "/nonexistent.json", "--repo", dir}, 2},
		{"run not a repo", []string{"verify", "run", "--scenario", "ok", "--config", configPath, "--repo", t.TempDir()}, 2},
		{"suggest bad format", []string{"verify", "suggest", "--repo", dir, "--format", "xml"}, 2},
		{"suggest extra arg", []string{"verify", "suggest", "--repo", dir, "extra"}, 2},
		{"suggest not a repo", []string{"verify", "suggest", "--repo", t.TempDir()}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut strings.Builder
			if code := Run(tc.args, &out, &errOut); code != tc.want {
				t.Fatalf("Run(%v) exit = %d, want %d (stderr: %s)", tc.args, code, tc.want, errOut.String())
			}
		})
	}
}

func TestVerifyRunPass(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "a.txt", "a\n")
	commitAll(t, dir, "feat: base")
	configPath := writeVerifyConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [{"id": "hello", "title": "Say hello", "argv": ["sh", "-c", "echo hello-from-verify"]}]
	}`)
	var out, errOut strings.Builder
	code := Run([]string{"verify", "run", "--scenario", "hello", "--config", configPath, "--repo", dir, "--format", "json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut.String())
	}
	var ev verify.Evidence
	if err := json.Unmarshal([]byte(out.String()), &ev); err != nil {
		t.Fatalf("parse json: %v\n%s", err, out.String())
	}
	if ev.Status != verify.StatusPass {
		t.Fatalf("status = %s", ev.Status)
	}
	if ev.SchemaVersion != 1 {
		t.Fatalf("schemaVersion = %d", ev.SchemaVersion)
	}
	if !strings.Contains(ev.Stdout, "hello-from-verify") {
		t.Fatalf("stdout = %q", ev.Stdout)
	}
	if ev.Base == "" || ev.Head == "" {
		t.Fatal("base and head must be set")
	}
}

func TestVerifyRunFail(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "a.txt", "a\n")
	commitAll(t, dir, "feat: base")
	configPath := writeVerifyConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [{"id": "fail", "title": "Fail", "argv": ["sh", "-c", "exit 1"]}]
	}`)
	var out, errOut strings.Builder
	code := Run([]string{"verify", "run", "--scenario", "fail", "--config", configPath, "--repo", dir, "--format", "json"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stderr: %s)", code, errOut.String())
	}
	var ev verify.Evidence
	if err := json.Unmarshal([]byte(out.String()), &ev); err != nil {
		t.Fatalf("parse json: %v", err)
	}
	if ev.Status != verify.StatusFail {
		t.Fatalf("status = %s", ev.Status)
	}
}

func TestVerifyRunTextFormat(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "a.txt", "a\n")
	commitAll(t, dir, "feat: base")
	configPath := writeVerifyConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [{"id": "hello", "title": "Say hello", "argv": ["sh", "-c", "echo hi"]}]
	}`)
	var out, errOut strings.Builder
	code := Run([]string{"verify", "run", "--scenario", "hello", "--config", configPath, "--repo", dir}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut.String())
	}
	text := out.String()
	if !strings.Contains(text, "scenario: hello") {
		t.Fatalf("text missing scenario line: %s", text)
	}
	if !strings.Contains(text, "status: pass") {
		t.Fatalf("text missing status line: %s", text)
	}
}

func TestVerifyRunOutputFile(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "a.txt", "a\n")
	commitAll(t, dir, "feat: base")
	configPath := writeVerifyConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [{"id": "hello", "title": "Say hello", "argv": ["sh", "-c", "echo hi"]}]
	}`)
	outPath := filepath.Join(dir, "evidence.json")
	var out, errOut strings.Builder
	code := Run([]string{"verify", "run", "--scenario", "hello", "--config", configPath, "--repo", dir, "--format", "json", "--output", outPath}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut.String())
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	var ev verify.Evidence
	if err := json.Unmarshal(data, &ev); err != nil {
		t.Fatalf("parse output file: %v", err)
	}
	if ev.Status != verify.StatusPass {
		t.Fatalf("status = %s", ev.Status)
	}
	// stdout should also have the JSON.
	if !strings.Contains(out.String(), "schemaVersion") {
		t.Fatal("stdout should also contain JSON evidence")
	}
}

func TestVerifyRunExpectHeadMismatch(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "a.txt", "a\n")
	commitAll(t, dir, "feat: base")
	configPath := writeVerifyConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [{"id": "ok", "title": "OK", "argv": ["sh", "-c", "true"]}]
	}`)
	var out, errOut strings.Builder
	code := Run([]string{"verify", "run", "--scenario", "ok", "--config", configPath, "--repo", dir, "--expect-head", "0000000000000000000000000000000000000000"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stderr: %s)", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "stale head") {
		t.Fatalf("stderr should mention stale head: %s", errOut.String())
	}
}

func TestVerifyRunNetworkRefused(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "a.txt", "a\n")
	commitAll(t, dir, "feat: base")
	configPath := writeVerifyConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [{"id": "net", "title": "Net", "argv": ["sh", "-c", "true"], "network": true}]
	}`)
	var out, errOut strings.Builder
	code := Run([]string{"verify", "run", "--scenario", "net", "--config", configPath, "--repo", dir}, &out, &errOut)
	if code != 2 {
		t.Fatalf("exit = %d, want 2 (stderr: %s)", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "allow-network") {
		t.Fatalf("stderr should mention --allow-network: %s", errOut.String())
	}
}

func TestVerifyRunNetworkAllowed(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "a.txt", "a\n")
	commitAll(t, dir, "feat: base")
	configPath := writeVerifyConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [{"id": "net", "title": "Net", "argv": ["sh", "-c", "true"], "network": true}]
	}`)
	var out, errOut strings.Builder
	code := Run([]string{"verify", "run", "--scenario", "net", "--config", configPath, "--repo", dir, "--allow-network"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut.String())
	}
}

func TestVerifySuggestText(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "go.mod", "module example.com/test\n\ngo 1.21\n")
	writeFile(t, dir, "a.go", "package main\n")
	commitAll(t, dir, "feat: base")
	var out, errOut strings.Builder
	code := Run([]string{"verify", "suggest", "--repo", dir}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut.String())
	}
	text := out.String()
	if !strings.Contains(text, "human approval") {
		t.Fatalf("text should mention human approval: %s", text)
	}
	if !strings.Contains(text, "go-test") {
		t.Fatalf("text should mention go-test: %s", text)
	}
	// stderr should note preview only.
	if !strings.Contains(errOut.String(), "preview only") {
		t.Fatalf("stderr should note preview only: %s", errOut.String())
	}
}

func TestVerifySuggestJSON(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "go.mod", "module example.com/test\n\ngo 1.21\n")
	commitAll(t, dir, "feat: base")
	var out, errOut strings.Builder
	code := Run([]string{"verify", "suggest", "--repo", dir, "--format", "json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut.String())
	}
	var report verify.SuggestReport
	if err := json.Unmarshal([]byte(out.String()), &report); err != nil {
		t.Fatalf("parse json: %v\n%s", err, out.String())
	}
	if report.SchemaVersion != 1 {
		t.Fatalf("schemaVersion = %d", report.SchemaVersion)
	}
	found := false
	for _, s := range report.Suggestions {
		if s.ID == "go-test" {
			found = true
		}
	}
	if !found {
		t.Fatal("go-test suggestion not found in JSON")
	}
}

func TestVerifySuggestOutputFile(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "go.mod", "module example.com/test\n\ngo 1.21\n")
	commitAll(t, dir, "feat: base")
	outPath := filepath.Join(dir, "suggestions.json")
	var out, errOut strings.Builder
	code := Run([]string{"verify", "suggest", "--repo", dir, "--format", "json", "--output", outPath}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut.String())
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	var report verify.SuggestReport
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatalf("parse output file: %v", err)
	}
	if len(report.Suggestions) == 0 {
		t.Fatal("expected suggestions in output file")
	}
}

func TestVerifyCompletionScripts(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		var out, errOut strings.Builder
		code := Run([]string{"completion", shell}, &out, &errOut)
		if code != 0 {
			t.Fatalf("completion %s exit = %d", shell, code)
		}
		if !strings.Contains(out.String(), "verify") {
			t.Fatalf("completion %s missing verify command", shell)
		}
	}
}
