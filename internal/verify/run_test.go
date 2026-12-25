package verify

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// newTestRepo creates a temporary git repository with one commit.
func newTestRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull, "GIT_TERMINAL_PROMPT=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.invalid")
	run("config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-q", "-m", "initial")
	return dir
}

func writeConfig(t *testing.T, dir string, cfg string) string {
	t.Helper()
	path := filepath.Join(dir, "verify-config.json")
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunPassScenario(t *testing.T) {
	dir := newTestRepo(t)
	configPath := writeConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [
			{"id": "hello", "title": "Say hello", "argv": ["sh", "-c", "echo hello"]}
		]
	}`)
	ev, err := Run(context.Background(), RunOptions{
		Repo:       dir,
		ConfigPath: configPath,
		ScenarioID: "hello",
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if ev.Status != StatusPass {
		t.Fatalf("status = %s, want pass (reasons: %v)", ev.Status, ev.Reasons)
	}
	if ev.ExitCode != 0 {
		t.Fatalf("exitCode = %d", ev.ExitCode)
	}
	if !strings.Contains(ev.Stdout, "hello") {
		t.Fatalf("stdout = %q", ev.Stdout)
	}
	if ev.SchemaVersion != 1 {
		t.Fatalf("schemaVersion = %d", ev.SchemaVersion)
	}
	if ev.Base == "" || ev.Head == "" {
		t.Fatal("base and head must be set")
	}
}

func TestRunFailScenario(t *testing.T) {
	dir := newTestRepo(t)
	configPath := writeConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [
			{"id": "fail", "title": "Fail", "argv": ["sh", "-c", "exit 3"]}
		]
	}`)
	ev, err := Run(context.Background(), RunOptions{
		Repo:       dir,
		ConfigPath: configPath,
		ScenarioID: "fail",
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if ev.Status != StatusFail {
		t.Fatalf("status = %s, want fail", ev.Status)
	}
	if ev.ExitCode != 3 {
		t.Fatalf("exitCode = %d, want 3", ev.ExitCode)
	}
	if code := ExitCodeForEvidence(ev); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
}

func TestRunTimeout(t *testing.T) {
	dir := newTestRepo(t)
	configPath := writeConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [
			{"id": "slow", "title": "Slow", "argv": ["sh", "-c", "sleep 10"], "timeoutSeconds": 1}
		]
	}`)
	ev, err := Run(context.Background(), RunOptions{
		Repo:       dir,
		ConfigPath: configPath,
		ScenarioID: "slow",
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if ev.Status != StatusTimeout {
		t.Fatalf("status = %s, want timeout", ev.Status)
	}
	if !ev.TimedOut {
		t.Fatal("timedOut should be true")
	}
	if code := ExitCodeForEvidence(ev); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
}

func TestRunOutputCaps(t *testing.T) {
	dir := newTestRepo(t)
	configPath := writeConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [
			{"id": "big", "title": "Big output", "argv": ["sh", "-c", "head -c 200000 /dev/zero | tr '\\0' 'a'"], "maxOutputBytes": 1024}
		]
	}`)
	ev, err := Run(context.Background(), RunOptions{
		Repo:       dir,
		ConfigPath: configPath,
		ScenarioID: "big",
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !ev.StdoutTrunc {
		t.Fatal("stdoutTruncated should be true")
	}
	if len(ev.Stdout) > 1024+len(Redacted) {
		t.Fatalf("stdout too large: %d", len(ev.Stdout))
	}
	if ev.StdoutBytes < 200000 {
		t.Fatalf("stdoutBytes = %d, want >= 200000", ev.StdoutBytes)
	}
}

func TestRunSecretRedaction(t *testing.T) {
	dir := newTestRepo(t)
	configPath := writeConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [
			{"id": "secret", "title": "Leak", "argv": ["sh", "-c", "echo 'Authorization: Bearer tok_abcdefgh12345'"]}
		]
	}`)
	ev, err := Run(context.Background(), RunOptions{
		Repo:       dir,
		ConfigPath: configPath,
		ScenarioID: "secret",
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.Contains(ev.Stdout, "tok_abcdefgh12345") {
		t.Fatalf("stdout not redacted: %q", ev.Stdout)
	}
	if !strings.Contains(ev.Stdout, Redacted) {
		t.Fatalf("stdout should contain redaction marker: %q", ev.Stdout)
	}
}

func TestRunNetworkRefusedWithoutFlag(t *testing.T) {
	dir := newTestRepo(t)
	configPath := writeConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [
			{"id": "net", "title": "Net", "argv": ["sh", "-c", "true"], "network": true}
		]
	}`)
	_, err := Run(context.Background(), RunOptions{
		Repo:       dir,
		ConfigPath: configPath,
		ScenarioID: "net",
	})
	if err == nil {
		t.Fatal("expected network refusal")
	}
	if !strings.Contains(err.Error(), "allow-network") {
		t.Fatalf("error should mention --allow-network: %v", err)
	}
}

func TestRunNetworkAllowedWithFlag(t *testing.T) {
	dir := newTestRepo(t)
	configPath := writeConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [
			{"id": "net", "title": "Net", "argv": ["sh", "-c", "true"], "network": true}
		]
	}`)
	ev, err := Run(context.Background(), RunOptions{
		Repo:         dir,
		ConfigPath:   configPath,
		ScenarioID:   "net",
		AllowNetwork: true,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if ev.Status != StatusPass {
		t.Fatalf("status = %s", ev.Status)
	}
}

func TestRunStaleHeadRefusal(t *testing.T) {
	dir := newTestRepo(t)
	configPath := writeConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [
			{"id": "ok", "title": "OK", "argv": ["sh", "-c", "true"]}
		]
	}`)
	_, err := Run(context.Background(), RunOptions{
		Repo:       dir,
		ConfigPath: configPath,
		ScenarioID: "ok",
		ExpectHead: "0000000000000000000000000000000000000000",
	})
	if err == nil {
		t.Fatal("expected stale head refusal")
	}
	if !strings.Contains(err.Error(), "stale head") {
		t.Fatalf("error should mention stale head: %v", err)
	}
}

func TestRunSnapshotHeadMismatch(t *testing.T) {
	dir := newTestRepo(t)
	configPath := writeConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [
			{"id": "ok", "title": "OK", "argv": ["sh", "-c", "true"]}
		]
	}`)
	_, err := Run(context.Background(), RunOptions{
		Repo:         dir,
		ConfigPath:   configPath,
		ScenarioID:   "ok",
		SnapshotHead: "0000000000000000000000000000000000000000",
	})
	if err == nil {
		t.Fatal("expected stale head refusal for snapshot mismatch")
	}
}

func TestRunScenarioNotFound(t *testing.T) {
	dir := newTestRepo(t)
	configPath := writeConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [
			{"id": "ok", "title": "OK", "argv": ["sh", "-c", "true"]}
		]
	}`)
	_, err := Run(context.Background(), RunOptions{
		Repo:       dir,
		ConfigPath: configPath,
		ScenarioID: "missing",
	})
	if err == nil {
		t.Fatal("expected scenario not found")
	}
}

func TestRunInvalidConfig(t *testing.T) {
	dir := newTestRepo(t)
	configPath := writeConfig(t, dir, `{"schemaVersion": 99}`)
	_, err := Run(context.Background(), RunOptions{
		Repo:       dir,
		ConfigPath: configPath,
		ScenarioID: "ok",
	})
	if err == nil {
		t.Fatal("expected invalid config error")
	}
}

func TestRunNotAGitRepo(t *testing.T) {
	dir := t.TempDir()
	configPath := writeConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [{"id": "ok", "title": "OK", "argv": ["sh", "-c", "true"]}]
	}`)
	_, err := Run(context.Background(), RunOptions{
		Repo:       dir,
		ConfigPath: configPath,
		ScenarioID: "ok",
	})
	if err == nil {
		t.Fatal("expected error for non-git directory")
	}
}

func TestRunCwdEscapeRefused(t *testing.T) {
	dir := newTestRepo(t)
	configPath := writeConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [
			{"id": "escape", "title": "Escape", "argv": ["sh", "-c", "true"], "cwd": "../../etc"}
		]
	}`)
	_, err := Run(context.Background(), RunOptions{
		Repo:       dir,
		ConfigPath: configPath,
		ScenarioID: "escape",
	})
	if err == nil {
		t.Fatal("expected cwd escape refusal")
	}
}

func TestEvidenceDeterministic(t *testing.T) {
	dir := newTestRepo(t)
	configPath := writeConfig(t, dir, `{
		"schemaVersion": 1,
		"allowedExecutables": ["sh"],
		"scenarios": [
			{"id": "det", "title": "Deterministic", "argv": ["sh", "-c", "echo fixed-output"]}
		]
	}`)
	ev1, err := Run(context.Background(), RunOptions{Repo: dir, ConfigPath: configPath, ScenarioID: "det"})
	if err != nil {
		t.Fatalf("Run 1: %v", err)
	}
	ev2, err := Run(context.Background(), RunOptions{Repo: dir, ConfigPath: configPath, ScenarioID: "det"})
	if err != nil {
		t.Fatalf("Run 2: %v", err)
	}
	j1, _ := json.Marshal(ev1)
	j2, _ := json.Marshal(ev2)
	if string(j1) != string(j2) {
		t.Fatalf("evidence not deterministic:\n%s\nvs\n%s", j1, j2)
	}
	// No wall-clock fields.
	for _, field := range []string{`"timestamp"`, `"createdAt"`, `"time"`, `"date"`, `"startedAt"`, `"completedAt"`} {
		if strings.Contains(string(j1), field) {
			t.Fatalf("evidence contains wall-clock field %s", field)
		}
	}
}

func TestRunShellMetacharactersLiteral(t *testing.T) {
	dir := newTestRepo(t)
	// argv is passed directly; shell metacharacters in arguments are literal.
	// DiffOtter never invokes a shell itself - exec.CommandContext receives
	// argv directly. This test uses printf to avoid backtick issues in the
	// raw string literal.
	configJSON := "{\n" +
		"\"schemaVersion\": 1,\n" +
		"\"allowedExecutables\": [\"sh\"],\n" +
		"\"scenarios\": [\n" +
		"  {\"id\": \"meta\", \"title\": \"Metacharacters\", \"argv\": [\"sh\", \"-c\", \"echo hello; echo world\"]}\n" +
		"]\n" +
		"}"
	configPath := writeConfig(t, dir, configJSON)
	ev, err := Run(context.Background(), RunOptions{
		Repo:       dir,
		ConfigPath: configPath,
		ScenarioID: "meta",
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if ev.Status != StatusPass {
		t.Fatalf("status = %s, reasons: %v", ev.Status, ev.Reasons)
	}
	if !strings.Contains(ev.Stdout, "hello") || !strings.Contains(ev.Stdout, "world") {
		t.Fatalf("stdout = %q", ev.Stdout)
	}
}

func TestExitCodeForEvidence(t *testing.T) {
	cases := []struct {
		status Status
		stale  bool
		want   int
	}{
		{StatusPass, false, 0},
		{StatusPass, true, 1},
		{StatusFail, false, 1},
		{StatusTimeout, false, 1},
		{StatusError, false, 1},
		{StatusIncomplete, false, 1},
	}
	for _, tc := range cases {
		ev := &Evidence{Status: tc.status, StaleHead: tc.stale}
		if got := ExitCodeForEvidence(ev); got != tc.want {
			t.Fatalf("ExitCodeForEvidence(%s, stale=%v) = %d, want %d", tc.status, tc.stale, got, tc.want)
		}
	}
	if got := ExitCodeForEvidence(nil); got != 2 {
		t.Fatalf("ExitCodeForEvidence(nil) = %d, want 2", got)
	}
}
