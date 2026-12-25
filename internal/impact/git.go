// Package impact implements deterministic, read-only change impact and
// release intelligence analysis over local Git history. Every Git command it
// runs is a read (rev-parse, diff, show, ls-tree, log, archive, merge-base)
// executed with GIT_OPTIONAL_LOCKS=0; the worktree and index are never
// modified.
package impact

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// ErrInvalidInput marks refusals caused by invalid refs, paths or ranges.
// Callers map it to the invalid-input exit code.
var ErrInvalidInput = errors.New("invalid input")

// Git runs read-only git commands against one repository checkout.
type Git struct {
	Dir string
}

// gitEnv returns the process environment with optional locks disabled so a
// read can never take a lock on the index or refs.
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

// Output runs one git command and returns its raw stdout. The error includes
// trimmed stderr but never environment or credential content.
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

// ValidateRef rejects empty refs and refs that could be parsed as options.
func ValidateRef(ref string) error {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return fmt.Errorf("%w: empty ref", ErrInvalidInput)
	}
	if strings.HasPrefix(trimmed, "-") {
		return fmt.Errorf("%w: ref %q must not start with '-'", ErrInvalidInput, trimmed)
	}
	if strings.ContainsAny(trimmed, "\n\r\x00") {
		return fmt.Errorf("%w: ref contains control characters", ErrInvalidInput)
	}
	return nil
}

// ResolveCommit resolves a ref to a commit SHA, rejecting anything that is
// not a commit-ish.
func (g Git) ResolveCommit(ref string) (string, error) {
	if err := ValidateRef(ref); err != nil {
		return "", err
	}
	out, err := g.Output("rev-parse", "--verify", "--quiet", trimmedRef(ref)+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%w: cannot resolve ref %q to a commit", ErrInvalidInput, ref)
	}
	sha := strings.TrimSpace(out)
	if sha == "" {
		return "", fmt.Errorf("%w: cannot resolve ref %q to a commit", ErrInvalidInput, ref)
	}
	return sha, nil
}

func trimmedRef(ref string) string { return strings.TrimSpace(ref) }

// RequireRepository fails when dir is not inside a Git work tree.
func (g Git) RequireRepository() error {
	if _, err := g.Output("rev-parse", "--git-dir"); err != nil {
		return fmt.Errorf("%w: %s is not a Git work tree", ErrInvalidInput, g.Dir)
	}
	return nil
}

// IsAncestor reports whether from is an ancestor of to.
func (g Git) IsAncestor(from, to string) (bool, error) {
	cmd := exec.Command("git", "merge-base", "--is-ancestor", from, to)
	cmd.Dir = g.Dir
	cmd.Env = gitEnv()
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("git merge-base --is-ancestor: %w", err)
}

// FileStatus is one changed path between two commits.
type FileStatus struct {
	Status  string // added, modified, deleted, renamed, copied, type-changed
	Path    string // path at head (old path for deletions)
	OldPath string // old path for renames and copies
}

// DiffNameStatus lists changed paths between base and head with rename
// detection, parsed from NUL-separated name-status output.
func (g Git) DiffNameStatus(base, head string) ([]FileStatus, error) {
	out, err := g.Output("diff", "--name-status", "-z", "-M", "--no-color", base, head, "--")
	if err != nil {
		return nil, err
	}
	fields := strings.Split(out, "\x00")
	var changes []FileStatus
	for i := 0; i < len(fields); i++ {
		status := fields[i]
		if status == "" {
			continue
		}
		code := status[0]
		switch code {
		case 'R', 'C':
			if i+2 >= len(fields) {
				return nil, fmt.Errorf("git diff --name-status: truncated rename entry")
			}
			kind := "renamed"
			if code == 'C' {
				kind = "copied"
			}
			changes = append(changes, FileStatus{Status: kind, Path: fields[i+2], OldPath: fields[i+1]})
			i += 2
		default:
			if i+1 >= len(fields) {
				return nil, fmt.Errorf("git diff --name-status: truncated entry")
			}
			kind := map[byte]string{
				'A': "added", 'M': "modified", 'D': "deleted", 'T': "type-changed",
				'U': "unmerged", 'X': "unknown",
			}[code]
			if kind == "" {
				kind = "unknown"
			}
			changes = append(changes, FileStatus{Status: kind, Path: fields[i+1]})
			i++
		}
	}
	return changes, nil
}

// ShowFile returns the blob content of path at ref.
func (g Git) ShowFile(ref, path string) ([]byte, error) {
	if strings.ContainsAny(path, "\n\r\x00") || strings.HasPrefix(path, "-") {
		return nil, fmt.Errorf("%w: invalid path %q", ErrInvalidInput, path)
	}
	out, err := g.Output("show", trimmedRef(ref)+":"+path)
	if err != nil {
		return nil, err
	}
	return []byte(out), nil
}

// PathExists reports whether path exists in the tree at ref.
func (g Git) PathExists(ref, path string) (bool, error) {
	cmd := exec.Command("git", "cat-file", "-e", trimmedRef(ref)+":"+path)
	cmd.Dir = g.Dir
	cmd.Env = gitEnv()
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return false, nil
	}
	return false, fmt.Errorf("git cat-file -e: %w", err)
}

// ListFiles returns repo-relative paths under prefix at ref, sorted as Git
// returns them (tree order, deterministic for a fixed ref).
func (g Git) ListFiles(ref, prefix string) ([]string, error) {
	args := []string{"ls-tree", "-r", "--name-only", "-z", trimmedRef(ref)}
	if prefix != "" {
		args = append(args, "--", prefix)
	}
	out, err := g.Output(args...)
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

// LogEntry is one commit in a range.
type LogEntry struct {
	SHA       string
	Timestamp int64
	Subject   string
	Files     []FileStatus
}

// LogRange lists commits in from..to oldest first, optionally restricted to
// one path prefix, with per-commit name-status when withFiles is set.
func (g Git) LogRange(from, to, prefix string, withFiles bool) ([]LogEntry, error) {
	args := []string{"log", "--reverse", "--format=%H%x1f%ct%x1f%s"}
	if withFiles {
		args = append(args, "--name-status")
	}
	args = append(args, from+".."+to)
	if prefix != "" {
		args = append(args, "--", prefix)
	}
	out, err := g.Output(args...)
	if err != nil {
		return nil, err
	}
	var entries []LogEntry
	current := -1
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		if strings.Contains(line, "\x1f") {
			parts := strings.SplitN(line, "\x1f", 3)
			if len(parts) != 3 {
				return nil, fmt.Errorf("git log: malformed record %q", line)
			}
			var ts int64
			if _, err := fmt.Sscanf(parts[1], "%d", &ts); err != nil {
				return nil, fmt.Errorf("git log: malformed timestamp %q", parts[1])
			}
			entries = append(entries, LogEntry{SHA: parts[0], Timestamp: ts, Subject: parts[2]})
			current = len(entries) - 1
			continue
		}
		if current < 0 {
			continue
		}
		status, path, ok := strings.Cut(line, "\t")
		if !ok || status == "" {
			continue
		}
		code := status[0]
		switch code {
		case 'R', 'C':
			oldPath, newPath, ok2 := strings.Cut(path, "\t")
			if !ok2 {
				continue
			}
			kind := "renamed"
			if code == 'C' {
				kind = "copied"
			}
			entries[current].Files = append(entries[current].Files, FileStatus{Status: kind, Path: newPath, OldPath: oldPath})
		default:
			kind := map[byte]string{
				'A': "added", 'M': "modified", 'D': "deleted", 'T': "type-changed",
			}[code]
			if kind == "" {
				kind = "unknown"
			}
			entries[current].Files = append(entries[current].Files, FileStatus{Status: kind, Path: path})
		}
	}
	return entries, nil
}
