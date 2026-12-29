package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initHookRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("git", "-C", dir, "init", "-q")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	return dir
}

func TestHookInstallIdempotentStatusAndUninstall(t *testing.T) {
	repo := initHookRepo(t)
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"hook", "install", "--repo", repo}, &stdout, &stderr); code != 0 {
		t.Fatalf("install exit = %d stderr=%q", code, stderr.String())
	}
	for _, name := range []string{"pre-commit", "pre-push"} {
		path := filepath.Join(repo, ".git", "hooks", name)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if info.Mode().Perm()&0o100 == 0 {
			t.Fatalf("%s is not executable: %o", name, info.Mode().Perm())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if !strings.Contains(text, hookStartMarker) || !strings.Contains(text, hookEndMarker) {
			t.Fatalf("%s missing markers: %q", name, text)
		}
		if !strings.Contains(text, "diffotter review") {
			t.Fatalf("%s does not invoke diffotter review: %q", name, text)
		}
		first := text
		stderr.Reset()
		if code := Run([]string{"hook", "install", "--repo", repo, "--hook", name}, &stdout, &stderr); code != 0 {
			t.Fatalf("reinstall %s exit = %d stderr=%q", name, code, stderr.String())
		}
		again, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(again) != first {
			t.Fatalf("%s reinstall changed content:\nfirst=%q\nagain=%q", name, first, string(again))
		}
		if strings.Count(string(again), hookStartMarker) != 1 {
			t.Fatalf("%s duplicate marker after reinstall: %q", name, string(again))
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"hook", "status", "--repo", repo}, &stdout, &stderr); code != 0 {
		t.Fatalf("status exit = %d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if strings.Count(stdout.String(), ": installed") != 2 {
		t.Fatalf("status output = %q, want both installed", stdout.String())
	}

	stdout.Reset()
	if code := Run([]string{"hook", "uninstall", "--repo", repo}, &stdout, &stderr); code != 0 {
		t.Fatalf("uninstall exit = %d stderr=%q", code, stderr.String())
	}
	for _, name := range []string{"pre-commit", "pre-push"} {
		if _, err := os.Stat(filepath.Join(repo, ".git", "hooks", name)); !os.IsNotExist(err) {
			t.Fatalf("%s still exists after uninstall: %v", name, err)
		}
	}
	stdout.Reset()
	if code := Run([]string{"hook", "status", "--repo", repo}, &stdout, &stderr); code != 1 {
		t.Fatalf("status after uninstall exit = %d, want 1 (stdout=%q)", code, stdout.String())
	}
	if !strings.Contains(stdout.String(), "not installed") {
		t.Fatalf("status after uninstall = %q", stdout.String())
	}
	// Second uninstall is a no-op.
	if code := Run([]string{"hook", "uninstall", "--repo", repo}, &stdout, &stderr); code != 0 {
		t.Fatalf("second uninstall exit = %d", code)
	}
}

func TestHookRefusesForeignUnlessForcedAndPreservesContent(t *testing.T) {
	repo := initHookRepo(t)
	hooks := filepath.Join(repo, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	hookPath := filepath.Join(hooks, "pre-commit")
	foreign := "#!/bin/sh\necho custom-hook\n"
	if err := os.WriteFile(hookPath, []byte(foreign), 0o755); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := Run([]string{"hook", "install", "--repo", repo, "--hook", "pre-commit"}, &stdout, &stderr); code != 1 {
		t.Fatalf("install over foreign exit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "--force") {
		t.Fatalf("refusal should mention --force: %q", stderr.String())
	}
	data, err := os.ReadFile(hookPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != foreign {
		t.Fatalf("foreign hook changed after refusal: %q", string(data))
	}
	stdout.Reset()
	code := Run([]string{"hook", "status", "--repo", repo, "--hook", "pre-commit"}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stdout.String(), "foreign hook") {
		t.Fatalf("status foreign = code %d output %q", code, stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"hook", "install", "--repo", repo, "--hook", "pre-commit", "--force"}, &stdout, &stderr); code != 0 {
		t.Fatalf("force install exit = %d stderr=%q", code, stderr.String())
	}
	data, err = os.ReadFile(hookPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.HasPrefix(text, foreign) {
		t.Fatalf("force install did not preserve foreign body: %q", text)
	}
	if strings.Count(text, hookStartMarker) != 1 {
		t.Fatalf("force install markers = %d", strings.Count(text, hookStartMarker))
	}
	info, err := os.Stat(hookPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o100 == 0 {
		t.Fatal("forced hook lost executable bit")
	}

	stdout.Reset()
	if code := Run([]string{"hook", "uninstall", "--repo", repo, "--hook", "pre-commit"}, &stdout, &stderr); code != 0 {
		t.Fatalf("uninstall exit = %d", code)
	}
	data, err = os.ReadFile(hookPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != foreign {
		t.Fatalf("uninstall did not restore foreign body: %q", string(data))
	}
}

func TestHookValidationAndCompletions(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"hook", "install", "--hook", "post-merge"}, &stdout, &stderr); code != 2 {
		t.Fatalf("invalid hook exit = %d, want 2", code)
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"hook", "install", "--repo", filepath.Join(t.TempDir(), "missing")}, &stdout, &stderr); code != 2 {
		t.Fatalf("non-git repo exit = %d, want 2", code)
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		stdout.Reset()
		stderr.Reset()
		if code := Run([]string{"completion", shell}, &stdout, &stderr); code != 0 {
			t.Fatalf("completion %s exit = %d", shell, code)
		}
		if !strings.Contains(stdout.String(), "hook") {
			t.Errorf("%s completion missing hook", shell)
		}
	}
	stdout.Reset()
	if code := Run([]string{"help", "hook"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "pre-commit") {
		t.Fatalf("help hook exit=%d output=%q", code, stdout.String())
	}
}

func TestHookInstallFailOnAndReviewExitCodes(t *testing.T) {
	repo := initHookRepo(t)
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"hook", "install", "--repo", repo, "--fail-on", "error"}, &stdout, &stderr); code != 0 {
		t.Fatalf("install --fail-on error exit=%d stderr=%q", code, stderr.String())
	}
	for _, name := range []string{"pre-commit", "pre-push"} {
		data, err := os.ReadFile(filepath.Join(repo, ".git", "hooks", name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "--fail-on error") {
			t.Fatalf("%s missing --fail-on error: %q", name, string(data))
		}
	}
	// Reject invalid --fail-on and --fail-on on uninstall/status.
	for _, bad := range [][]string{
		{"hook", "install", "--repo", repo, "--fail-on", "critical"},
		{"hook", "status", "--repo", repo, "--fail-on", "error"},
		{"hook", "uninstall", "--repo", repo, "--fail-on", "error"},
	} {
		stdout.Reset()
		stderr.Reset()
		if code := Run(bad, &stdout, &stderr); code != 2 {
			t.Fatalf("expected exit 2 for %v, got %d", bad, code)
		}
	}

	// Verify diffotter review --fail-on error exits 0 on warning-only diff and 1 on error diff across formats.
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(cwd) }()
	for _, args := range [][]string{
		{"config", "user.name", "Test"},
		{"config", "user.email", "test@example.com"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "ui.js"), []byte("const a = 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "add", "ui.js").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v: %s", err, out)
	}
	if out, err := exec.Command("git", "commit", "--no-verify", "-q", "-m", "init").CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v: %s", err, out)
	}
	// Warning-only staged change (debugger;).
	if err := os.WriteFile(filepath.Join(repo, "ui.js"), []byte("const a = 1;\ndebugger;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "add", "ui.js").CombinedOutput(); err != nil {
		t.Fatalf("git add warn: %v: %s", err, out)
	}
	for _, format := range []string{"text", "json", "markdown", "sarif"} {
		stdout.Reset()
		stderr.Reset()
		if code := Run([]string{"review", "--staged", "--format", format, "--fail-on", "error"}, &stdout, &stderr); code != 0 {
			t.Fatalf("warning-only format=%s --fail-on error exit=%d, want 0 (stderr=%q)", format, code, stderr.String())
		}
	}
	// Error staged change (innerHTML).
	if err := os.WriteFile(filepath.Join(repo, "ui.js"), []byte("const a = 1;\nel.innerHTML = userInput;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "add", "ui.js").CombinedOutput(); err != nil {
		t.Fatalf("git add err: %v: %s", err, out)
	}
	for _, format := range []string{"text", "json", "markdown", "sarif"} {
		stdout.Reset()
		stderr.Reset()
		if code := Run([]string{"review", "--staged", "--format", format, "--fail-on", "error"}, &stdout, &stderr); code != 1 {
			t.Fatalf("error format=%s --fail-on error exit=%d, want 1 (stderr=%q)", format, code, stderr.String())
		}
	}
}
