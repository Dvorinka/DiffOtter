package verify

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Git runs read-only git commands against one repository checkout. Every
// command is a read executed with GIT_OPTIONAL_LOCKS=0; the worktree and
// index are never modified.
type Git struct {
	Dir string
}

// gitEnv returns the process environment with optional locks disabled.
func gitEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+2)
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if key == "GIT_OPTIONAL_LOCKS" || key == "GIT_TERMINAL_PROMPT" {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
}

// Output runs one git command and returns its raw stdout.
func (g Git) Output(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = g.Dir
	cmd.Env = gitEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}

// RequireRepository fails when dir is not inside a Git work tree.
func (g Git) RequireRepository() error {
	if _, err := g.Output("rev-parse", "--git-dir"); err != nil {
		return fmt.Errorf("%w: %s is not a Git work tree", ErrInvalidConfig, g.Dir)
	}
	return nil
}

// HeadSHA resolves HEAD to a commit SHA. An unborn HEAD is an error.
func (g Git) HeadSHA() (string, error) {
	out, err := g.Output("rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", fmt.Errorf("cannot resolve HEAD: %w", err)
	}
	sha := strings.TrimSpace(out)
	if sha == "" {
		return "", fmt.Errorf("cannot resolve HEAD to a commit")
	}
	return sha, nil
}

// ResolveRef resolves a ref to a commit SHA.
func (g Git) ResolveRef(ref string) (string, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return "", fmt.Errorf("%w: empty ref", ErrInvalidConfig)
	}
	if strings.HasPrefix(trimmed, "-") {
		return "", fmt.Errorf("%w: ref %q must not start with '-'", ErrInvalidConfig, trimmed)
	}
	out, err := g.Output("rev-parse", "--verify", "--quiet", trimmed+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%w: cannot resolve ref %q to a commit", ErrInvalidConfig, ref)
	}
	sha := strings.TrimSpace(out)
	if sha == "" {
		return "", fmt.Errorf("%w: cannot resolve ref %q to a commit", ErrInvalidConfig, ref)
	}
	return sha, nil
}

// MergeBase returns the merge base of two commits.
func (g Git) MergeBase(a, b string) (string, error) {
	out, err := g.Output("merge-base", a, b)
	if err != nil {
		return "", fmt.Errorf("git merge-base %s %s: %w", a, b, err)
	}
	sha := strings.TrimSpace(out)
	if sha == "" {
		return "", fmt.Errorf("git merge-base %s %s returned empty", a, b)
	}
	return sha, nil
}

// RepoRoot returns the absolute repository root path.
func (g Git) RepoRoot() (string, error) {
	out, err := g.Output("rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	root := strings.TrimSpace(out)
	if root == "" {
		return "", fmt.Errorf("empty repository root")
	}
	return root, nil
}

// ChangedFiles lists repo-relative changed paths between base and head.
func (g Git) ChangedFiles(base, head string) ([]string, error) {
	out, err := g.Output("diff", "--name-only", "-z", base, head, "--")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// ResolveCwd resolves a scenario cwd against the repository root, rejecting
// symlink escapes. The result is always inside root.
func (g Git) ResolveCwd(root, cwd string) (string, error) {
	if err := ValidateCwd(cwd); err != nil {
		return "", err
	}
	if cwd == "" || cwd == "." {
		return root, nil
	}
	joined := root + string(os.PathSeparator) + cwd
	resolved, err := filepathEvalSymlinks(joined)
	if err != nil {
		return "", fmt.Errorf("cwd %q does not resolve: %v", cwd, err)
	}
	resolvedRoot, err := filepathEvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("repository root does not resolve: %v", err)
	}
	if resolved != resolvedRoot && !strings.HasPrefix(resolved, resolvedRoot+string(os.PathSeparator)) {
		return "", fmt.Errorf("cwd %q escapes the repository via symlink", cwd)
	}
	return resolved, nil
}

// filepathEvalSymlinks is a seam for tests.
var filepathEvalSymlinks = filepath.EvalSymlinks
