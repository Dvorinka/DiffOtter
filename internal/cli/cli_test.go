package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func newTestRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatalf("git is required for CLI tests: %v", err)
	}
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "config", "user.name", "DiffOtter Test")
	git(t, dir, "config", "user.email", "diffotter@example.invalid")
	git(t, dir, "config", "commit.gpgsign", "false")
	git(t, dir, "config", "core.autocrlf", "false")
	return dir
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = filteredEnv(
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func filteredEnv(overrides ...string) []string {
	keys := make(map[string]struct{}, len(overrides))
	for _, kv := range overrides {
		key, _, _ := strings.Cut(kv, "=")
		keys[key] = struct{}{}
	}
	env := os.Environ()
	out := make([]string, 0, len(env)+len(overrides))
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if _, ok := keys[key]; ok {
			continue
		}
		out = append(out, kv)
	}
	return append(out, overrides...)
}

func writeFile(t *testing.T, dir, rel, data string) {
	t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitAll(t *testing.T, dir, message string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", message)
}

func runCLI(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	t.Chdir(dir)
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestDiffDefaultAndPathFilter(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "one\n")
	writeFile(t, repo, "b.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "two\n")
	writeFile(t, repo, "b.txt", "two\n")
	writeFile(t, repo, "untracked.txt", "new\n")

	code, out, errOut := runCLI(t, repo, "diff")
	if code != 0 || errOut != "" {
		t.Fatalf("diff: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "diff --git a/a.txt b/a.txt") || !strings.Contains(out, "diff --git a/b.txt b/b.txt") {
		t.Fatalf("diff missing tracked changes:\n%s", out)
	}
	if strings.Contains(out, "untracked.txt") {
		t.Fatalf("diff leaked untracked file:\n%s", out)
	}

	code, filtered, errOut := runCLI(t, repo, "diff", "--", "a.txt")
	if code != 0 || errOut != "" {
		t.Fatalf("filtered diff: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(filtered, "a/a.txt") || strings.Contains(filtered, "b/b.txt") {
		t.Fatalf("path filter output:\n%s", filtered)
	}

	t.Chdir(repo)
	outFile := filepath.Join(t.TempDir(), "patch.diff")
	f, err := os.Create(outFile)
	if err != nil {
		t.Fatal(err)
	}
	var errBuf bytes.Buffer
	code = Run([]string{"diff"}, f, &errBuf)
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if code != 0 || errBuf.Len() != 0 {
		t.Fatalf("redirected diff: code=%d stderr=%q", code, errBuf.String())
	}
	written, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(written) != out {
		t.Fatalf("redirected output differs from buffer output")
	}
}

func TestDiffEmptyOutput(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")

	code, out, errOut := runCLI(t, repo, "diff")
	if code != 0 || out != "" || errOut != "" {
		t.Fatalf("diff on clean tree: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestDiffStagedAndUnborn(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "keep.txt", "one\n")
	writeFile(t, repo, "other.txt", "base\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "keep.txt", "one\ntwo\n")
	writeFile(t, repo, "new.txt", "new\n")
	git(t, repo, "add", "keep.txt", "new.txt")
	writeFile(t, repo, "other.txt", "unstaged\n")

	code, out, errOut := runCLI(t, repo, "diff", "--staged")
	if code != 0 || errOut != "" {
		t.Fatalf("staged diff: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "a/keep.txt") || !strings.Contains(out, "a/new.txt") {
		t.Fatalf("staged diff missing changes:\n%s", out)
	}
	if strings.Contains(out, "other.txt") {
		t.Fatalf("staged diff leaked unstaged change:\n%s", out)
	}

	unborn := newTestRepo(t)
	writeFile(t, unborn, "first.txt", "hello\n")
	git(t, unborn, "add", "first.txt")
	code, out, errOut = runCLI(t, unborn, "diff", "--staged")
	if code != 0 || errOut != "" {
		t.Fatalf("unborn staged diff: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "new file mode 100644") || !strings.Contains(out, "+hello") {
		t.Fatalf("unborn staged diff output:\n%s", out)
	}
}

func TestDiffBaseAndValidation(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "base.txt", "base\n")
	commitAll(t, repo, "base")
	git(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, repo, "feature.txt", "feature\n")
	commitAll(t, repo, "feature")

	code, out, errOut := runCLI(t, repo, "diff", "--base", "main")
	if code != 0 || errOut != "" {
		t.Fatalf("base diff: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "a/feature.txt") || strings.Contains(out, "base.txt") {
		t.Fatalf("base diff output:\n%s", out)
	}

	code, out, errOut = runCLI(t, repo, "diff", "--staged", "--base", "main")
	if code != 2 || out != "" || !strings.Contains(errOut, "--staged and --base are mutually exclusive") {
		t.Fatalf("mutually exclusive: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	code, out, errOut = runCLI(t, repo, "diff", "--base=")
	if code != 2 || out != "" || !strings.Contains(errOut, "base ref is required") {
		t.Fatalf("empty base: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	code, out, errOut = runCLI(t, repo, "diff", "--base", "missing")
	if code != 2 || out != "" || !strings.Contains(errOut, "not available locally") || !strings.Contains(errOut, "git fetch") {
		t.Fatalf("missing base: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestDiffNotARepoAndUnbornBase(t *testing.T) {
	plain := t.TempDir()
	code, out, errOut := runCLI(t, plain, "diff")
	if code != 2 || out != "" || !strings.Contains(errOut, "not a git work tree") {
		t.Fatalf("not a repo: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	unborn := newTestRepo(t)
	code, out, errOut = runCLI(t, unborn, "diff", "--base", "main")
	if code != 2 || out != "" || !strings.Contains(errOut, "HEAD has no commits yet") {
		t.Fatalf("unborn base: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestDiffLargePatch(t *testing.T) {
	repo := newTestRepo(t)
	var before, after strings.Builder
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&before, "line %04d\n", i)
		fmt.Fprintf(&after, "changed %04d\n", i)
	}
	writeFile(t, repo, "big.txt", before.String())
	commitAll(t, repo, "initial")
	writeFile(t, repo, "big.txt", after.String())

	code, out, errOut := runCLI(t, repo, "diff")
	if code != 0 || errOut != "" {
		t.Fatalf("large diff: code=%d stderr=%q", code, errOut)
	}
	if len(out) < 50000 {
		t.Fatalf("large diff output truncated: %d bytes", len(out))
	}
	if !strings.Contains(out, "-line 0000\n") || !strings.Contains(out, "+changed 1999\n") {
		t.Fatalf("large diff missing boundary lines")
	}
}

func TestDiffIncompleteSnapshotWritesNoPatch(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "initial")

	original := captureSnapshot
	t.Cleanup(func() { captureSnapshot = original })
	captureSnapshot = func(snapshot.Options) (*snapshot.Snapshot, error) {
		return &snapshot.Snapshot{
			Complete:          false,
			IncompleteReasons: []string{"working tree or index changed during capture"},
			Patch:             []byte("partial patch must not be emitted\n"),
		}, nil
	}

	code, out, errOut := runCLI(t, repo, "diff")
	if code != 1 {
		t.Fatalf("incomplete snapshot exit code = %d, want 1", code)
	}
	if out != "" {
		t.Fatalf("incomplete snapshot wrote stdout: %q", out)
	}
	for _, want := range []string{"snapshot incomplete", "working tree or index changed during capture"} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("incomplete stderr = %q, want substring %q", errOut, want)
		}
	}
}

func TestDiffBinaryOutput(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "bin.dat", string([]byte{0, 1, 2}))
	commitAll(t, repo, "binary")
	writeFile(t, repo, "bin.dat", string([]byte{0, 1, 3}))

	code, out, errOut := runCLI(t, repo, "diff")
	if code != 0 || errOut != "" {
		t.Fatalf("binary diff: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "Binary files a/bin.dat and b/bin.dat differ") {
		t.Fatalf("binary diff output:\n%s", out)
	}
}

func TestVersion(t *testing.T) {
	dir := t.TempDir()
	code, out, errOut := runCLI(t, dir, "version")
	if code != 0 || errOut != "" {
		t.Fatalf("version: code=%d stderr=%q", code, errOut)
	}
	want := fmt.Sprintf("diffotter %s\nresult schema: %d\n", Version, review.SchemaVersion)
	if out != want {
		t.Fatalf("version output = %q, want %q", out, want)
	}

	code, out, errOut = runCLI(t, dir, "version", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("version json: code=%d stderr=%q", code, errOut)
	}
	var got struct {
		Version              string `json:"version"`
		ResultSchemaVersions []int  `json:"resultSchemaVersions"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("version json is invalid: %v\n%s", err, out)
	}
	if got.Version != Version || len(got.ResultSchemaVersions) != 1 || got.ResultSchemaVersions[0] != review.SchemaVersion {
		t.Fatalf("version json = %+v", got)
	}

	code, out, errOut = runCLI(t, dir, "version", "--format", "yaml")
	if code != 2 || out != "" || !strings.Contains(errOut, "unsupported format") {
		t.Fatalf("bad format: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, dir, "version", "extra")
	if code != 2 || out != "" || !strings.Contains(errOut, "unexpected argument") {
		t.Fatalf("extra arg: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	for _, alias := range []string{"--version", "-V"} {
		code, out, errOut = runCLI(t, dir, alias)
		if code != 0 || errOut != "" || out != want {
			t.Fatalf("%s: code=%d stdout=%q stderr=%q", alias, code, out, errOut)
		}
	}
	code, out, errOut = runCLI(t, dir, "version", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("version --json: code=%d stderr=%q", code, errOut)
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Version != Version {
		t.Fatalf("version --json: %v output=%q got=%+v", err, out, got)
	}
}

func TestHelpAndUnknownCommand(t *testing.T) {
	dir := t.TempDir()
	code, out, errOut := runCLI(t, dir, "help")
	if code != 0 || errOut != "" || !strings.Contains(out, "Usage: diffotter <command>") || !strings.Contains(out, "version") {
		t.Fatalf("help: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	code, out, errOut = runCLI(t, dir, "help", "diff")
	if code != 0 || errOut != "" || !strings.Contains(out, "Usage: diffotter diff") {
		t.Fatalf("help diff: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	code, out, errOut = runCLI(t, dir)
	if code != 2 || out != "" || !strings.Contains(errOut, "Usage: diffotter <command>") {
		t.Fatalf("no args: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	code, out, errOut = runCLI(t, dir, "unknown")
	if code != 2 || out != "" || !strings.Contains(errOut, `unknown command "unknown"`) {
		t.Fatalf("unknown command: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	code, out, errOut = runCLI(t, dir, "diff", "--help")
	if code != 0 || out != "" || !strings.Contains(errOut, "Usage: diffotter diff") {
		t.Fatalf("diff help: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	code, out, errOut = runCLI(t, dir, "help", "unknown")
	if code != 2 || out != "" || !strings.Contains(errOut, "unknown help topic") {
		t.Fatalf("unknown help topic: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}
