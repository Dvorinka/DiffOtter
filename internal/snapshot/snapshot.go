// Package snapshot captures read-only, coherent Git snapshots of local changes.
package snapshot

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Mode selects which local Git scope a snapshot captures.
type Mode string

const (
	ModeWorkingTree Mode = "working_tree"
	ModeStaged      Mode = "staged"
	ModeBase        Mode = "base"
)

// FileStatus is the normalized change kind for a snapshot file.
type FileStatus string

const (
	FileAdded       FileStatus = "added"
	FileModified    FileStatus = "modified"
	FileDeleted     FileStatus = "deleted"
	FileRenamed     FileStatus = "renamed"
	FileCopied      FileStatus = "copied"
	FileTypeChanged FileStatus = "type_changed"
	FileUnmerged    FileStatus = "unmerged"
	FileUnknown     FileStatus = "unknown"
)

// InputError marks a request that can be fixed by changing arguments or the checkout.
type InputError struct {
	Msg string
}

func (e *InputError) Error() string { return e.Msg }

func inputErrorf(format string, args ...any) error {
	return &InputError{Msg: fmt.Sprintf(format, args...)}
}

// Options selects the scope to capture. Mode is required.
type Options struct {
	Dir     string
	Mode    Mode
	BaseRef string
	Paths   []string

	// afterPatch is a test seam for mutating the checkout during capture.
	afterPatch func()
}

// Ref identifies a captured snapshot in review results.
type Ref struct {
	Source      string `json:"source"`
	Mode        Mode   `json:"mode,omitempty"`
	Base        string `json:"base"`
	Head        string `json:"head"`
	Unborn      bool   `json:"unborn,omitempty"`
	PatchDigest string `json:"patchDigest,omitempty"`
}

// File describes one path in the snapshot's patch.
type File struct {
	Path       string     `json:"path"`
	OldPath    string     `json:"oldPath,omitempty"`
	Status     FileStatus `json:"status"`
	Added      int        `json:"added"`
	Deleted    int        `json:"deleted"`
	Binary     bool       `json:"binary"`
	Skipped    bool       `json:"skipped"`
	SkipReason string     `json:"skipReason,omitempty"`
}

// Snapshot is an immutable capture of one diff scope.
type Snapshot struct {
	Source            string   `json:"source"`
	Mode              Mode     `json:"mode"`
	RepoRoot          string   `json:"repoRoot"`
	Base              string   `json:"base"`
	Head              string   `json:"head"`
	BaseRef           string   `json:"baseRef,omitempty"`
	PatchDigest       string   `json:"patchDigest"`
	Complete          bool     `json:"complete"`
	IncompleteReasons []string `json:"incompleteReasons,omitempty"`
	Patch             []byte   `json:"-"`
	Files             []File   `json:"files"`
}

// Ref returns the stable identity of the captured snapshot.
func (s *Snapshot) Ref() Ref {
	return Ref{
		Source:      s.Source,
		Mode:        s.Mode,
		Base:        s.Base,
		Head:        s.Head,
		Unborn:      s.Head == "",
		PatchDigest: s.PatchDigest,
	}
}

// diffFlags keep patch output independent of user diff configuration.
var diffFlags = []string{
	"--no-color",
	"--no-ext-diff",
	"--no-textconv",
	"--no-relative",
	"--full-index",
	"--submodule=short",
	"--ignore-submodules=none",
	"--find-renames",
	"--diff-algorithm=myers",
	"--src-prefix=a/",
	"--dst-prefix=b/",
}

var patchFlags = []string{"--patch", "--unified=3", "--indent-heuristic"}

type selectorState struct {
	head string
	base string
}

type nameStatusEntry struct {
	status  FileStatus
	oldPath string
	path    string
}

type lineStats struct {
	added   int
	deleted int
	binary  bool
}

type gitRunner struct {
	dir string
}

// RepoRoot returns the absolute top-level directory of the Git work tree containing dir.
func RepoRoot(dir string) (string, error) {
	if dir == "" {
		dir = "."
	}
	if _, err := exec.LookPath("git"); err != nil {
		return "", fmt.Errorf("git is required: %w", err)
	}
	rootOut, err := (gitRunner{dir: dir}).run("rev-parse", "--show-toplevel")
	if err != nil {
		return "", inputErrorf("not a git work tree: %s", dir)
	}
	return strings.TrimSpace(string(rootOut)), nil
}

// Capture reads the selected Git scope and verifies it stayed unchanged while reading.
func Capture(opts Options) (*Snapshot, error) {
	if !validMode(opts.Mode) {
		return nil, inputErrorf("unknown snapshot mode %q", opts.Mode)
	}
	if _, err := exec.LookPath("git"); err != nil {
		return nil, fmt.Errorf("git is required: %w", err)
	}
	dir := opts.Dir
	if dir == "" {
		dir = "."
	}
	g := gitRunner{dir: dir}

	repoRoot, err := RepoRoot(dir)
	if err != nil {
		return nil, err
	}

	initial, err := g.resolve(opts)
	if err != nil {
		return nil, err
	}

	patch, err := g.run(diffArgs(initial, opts, patchFlags)...)
	if err != nil {
		return nil, err
	}
	if opts.afterPatch != nil {
		opts.afterPatch()
	}

	files, err := g.captureFiles(initial, opts)
	if err != nil {
		return nil, err
	}

	patchAfter, err := g.run(diffArgs(initial, opts, patchFlags)...)
	if err != nil {
		return nil, err
	}

	reasons := make([]string, 0, 2)
	if !bytes.Equal(patch, patchAfter) {
		switch opts.Mode {
		case ModeWorkingTree:
			reasons = appendUnique(reasons, "working tree or index changed during capture")
		case ModeStaged:
			reasons = appendUnique(reasons, "index or HEAD changed during capture")
		case ModeBase:
			reasons = appendUnique(reasons, "repository history changed during capture")
		}
	}

	finalState, finalErr := g.resolve(opts)
	if finalErr != nil {
		reasons = appendUnique(reasons, "repository state changed during capture")
	} else {
		if finalState.head != initial.head {
			reasons = appendUnique(reasons, "HEAD changed during capture")
		}
		if opts.Mode == ModeBase && finalState.base != initial.base {
			reasons = appendUnique(reasons, "base ref or merge base changed during capture")
		}
	}

	return &Snapshot{
		Source:            "git",
		Mode:              opts.Mode,
		RepoRoot:          repoRoot,
		Base:              initial.base,
		Head:              initial.head,
		BaseRef:           opts.BaseRef,
		PatchDigest:       patchDigest(patch),
		Complete:          len(reasons) == 0,
		IncompleteReasons: reasons,
		Patch:             patch,
		Files:             files,
	}, nil
}

func validMode(mode Mode) bool {
	switch mode {
	case ModeWorkingTree, ModeStaged, ModeBase:
		return true
	default:
		return false
	}
}

// Valid reports whether the mode is working_tree, staged, or base.
func (m Mode) Valid() bool {
	return validMode(m)
}

func diffArgs(st selectorState, opts Options, format []string) []string {
	args := []string{"diff"}
	args = append(args, format...)
	args = append(args, diffFlags...)
	if opts.Mode == ModeStaged {
		args = append(args, "--cached")
	}
	if opts.Mode == ModeBase {
		args = append(args, st.base, st.head)
	}
	args = append(args, "--")
	args = append(args, opts.Paths...)
	return args
}

func (g gitRunner) resolve(opts Options) (selectorState, error) {
	var st selectorState

	headOut, err := g.run("rev-parse", "--verify", "--quiet", "--end-of-options", "HEAD^{commit}")
	if err == nil {
		st.head = strings.TrimSpace(string(headOut))
	}

	switch opts.Mode {
	case ModeWorkingTree, ModeStaged:
		if st.head != "" {
			st.base = st.head
			return st, nil
		}
		empty, err := g.emptyTree()
		if err != nil {
			return st, err
		}
		st.base = empty
		return st, nil
	case ModeBase:
		if st.head == "" {
			return st, inputErrorf("cannot compare base %q: HEAD has no commits yet", opts.BaseRef)
		}
		ref := strings.TrimSpace(opts.BaseRef)
		if ref == "" {
			return st, inputErrorf("base ref is required")
		}
		if strings.HasPrefix(ref, "-") {
			return st, inputErrorf("invalid base ref %q", opts.BaseRef)
		}
		refOut, err := g.run("rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
		if err != nil {
			return st, inputErrorf("base ref %q is not available locally; fetch it first (for example: git fetch origin %s)", opts.BaseRef, opts.BaseRef)
		}
		refSHA := strings.TrimSpace(string(refOut))
		mergeOut, err := g.run("merge-base", refSHA, st.head)
		if err != nil {
			return st, inputErrorf("base ref %q shares no history with HEAD", opts.BaseRef)
		}
		st.base = strings.TrimSpace(string(mergeOut))
		if st.base == "" {
			return st, inputErrorf("base ref %q shares no history with HEAD", opts.BaseRef)
		}
		return st, nil
	default:
		return st, inputErrorf("unknown snapshot mode %q", opts.Mode)
	}
}

func (g gitRunner) emptyTree() (string, error) {
	out, err := g.runInput([]byte{}, "hash-object", "-t", "tree", "--stdin")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(out))
	if id == "" {
		return "", fmt.Errorf("git hash-object returned an empty tree id")
	}
	return id, nil
}

func (g gitRunner) captureFiles(st selectorState, opts Options) ([]File, error) {
	statusOut, err := g.run(diffArgs(st, opts, []string{"--name-status", "-z"})...)
	if err != nil {
		return nil, err
	}
	entries, err := parseNameStatus(statusOut)
	if err != nil {
		return nil, err
	}

	numstatOut, err := g.run(diffArgs(st, opts, []string{"--numstat", "-z"})...)
	if err != nil {
		return nil, err
	}
	stats, err := parseNumstat(numstatOut)
	if err != nil {
		return nil, err
	}
	if len(stats) != len(entries) {
		return nil, fmt.Errorf("inconsistent git diff output: %d name-status entries, %d numstat entries", len(entries), len(stats))
	}

	files := make([]File, 0, len(entries))
	for _, entry := range entries {
		stat, ok := stats[entry.path]
		if !ok {
			return nil, fmt.Errorf("inconsistent git diff output: missing numstat for %q", entry.path)
		}
		file := File{
			Path:    entry.path,
			OldPath: entry.oldPath,
			Status:  entry.status,
			Added:   stat.added,
			Deleted: stat.deleted,
			Binary:  stat.binary,
		}
		if stat.binary {
			file.Skipped = true
			file.SkipReason = "binary"
		}
		files = append(files, file)
	}
	return files, nil
}

func (g gitRunner) run(args ...string) ([]byte, error) {
	return g.exec(nil, args...)
}

func (g gitRunner) runInput(input []byte, args ...string) ([]byte, error) {
	return g.exec(input, args...)
}

func (g gitRunner) exec(input []byte, args ...string) ([]byte, error) {
	global := []string{
		"--no-pager",
		"--no-optional-locks",
		"-C", g.dir,
		"-c", "core.quotepath=false",
		"-c", "core.fsmonitor=false",
		"-c", "diff.noprefix=false",
		"-c", "diff.mnemonicPrefix=false",
		"-c", "diff.renames=true",
	}
	cmd := exec.Command("git", append(global, args...)...)
	cmd.Env = commandEnv("GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = err.Error()
		}
		return nil, fmt.Errorf("git %s: %s", strings.Join(args, " "), detail)
	}
	return stdout.Bytes(), nil
}

func commandEnv(overrides ...string) []string {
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

func parseNameStatus(data []byte) ([]nameStatusEntry, error) {
	parts := splitNUL(data)
	entries := make([]nameStatusEntry, 0, len(parts)/2)
	for i := 0; i < len(parts); {
		code := parts[i]
		i++
		if code == "" {
			return nil, fmt.Errorf("invalid git name-status output: empty status")
		}
		status := parseFileStatus(code)
		if code[0] == 'R' || code[0] == 'C' {
			if i+1 >= len(parts) {
				return nil, fmt.Errorf("invalid git name-status output: truncated rename")
			}
			oldPath, newPath := parts[i], parts[i+1]
			i += 2
			if oldPath == "" || newPath == "" {
				return nil, fmt.Errorf("invalid git name-status output: empty rename path")
			}
			entries = append(entries, nameStatusEntry{status: status, oldPath: oldPath, path: newPath})
			continue
		}
		if i >= len(parts) {
			return nil, fmt.Errorf("invalid git name-status output: missing path")
		}
		path := parts[i]
		i++
		if path == "" {
			return nil, fmt.Errorf("invalid git name-status output: empty path")
		}
		entries = append(entries, nameStatusEntry{status: status, path: path})
	}
	return entries, nil
}

func parseFileStatus(code string) FileStatus {
	switch code[0] {
	case 'A':
		return FileAdded
	case 'M':
		return FileModified
	case 'D':
		return FileDeleted
	case 'R':
		return FileRenamed
	case 'C':
		return FileCopied
	case 'T':
		return FileTypeChanged
	case 'U':
		return FileUnmerged
	default:
		return FileUnknown
	}
}

func parseNumstat(data []byte) (map[string]lineStats, error) {
	parts := splitNUL(data)
	stats := make(map[string]lineStats, len(parts)/2)
	for i := 0; i < len(parts); {
		record := parts[i]
		i++
		fields := strings.SplitN(record, "\t", 3)
		if len(fields) != 3 {
			return nil, fmt.Errorf("invalid git numstat output: %q", record)
		}
		addedField, deletedField, pathField := fields[0], fields[1], fields[2]
		path := pathField
		if pathField == "" {
			if i+1 >= len(parts) {
				return nil, fmt.Errorf("invalid git numstat output: truncated rename")
			}
			// Rename/copy records emit the old path then the new path as separate fields.
			oldPath, newPath := parts[i], parts[i+1]
			i += 2
			if oldPath == "" || newPath == "" {
				return nil, fmt.Errorf("invalid git numstat output: empty rename path")
			}
			path = newPath
		}
		if path == "" {
			return nil, fmt.Errorf("invalid git numstat output: empty path")
		}

		var stat lineStats
		if addedField == "-" || deletedField == "-" {
			stat.binary = true
		} else {
			added, err := strconv.Atoi(addedField)
			if err != nil || added < 0 {
				return nil, fmt.Errorf("invalid git numstat output: bad added count %q", addedField)
			}
			deleted, err := strconv.Atoi(deletedField)
			if err != nil || deleted < 0 {
				return nil, fmt.Errorf("invalid git numstat output: bad deleted count %q", deletedField)
			}
			stat.added, stat.deleted = added, deleted
		}
		if _, exists := stats[path]; exists {
			return nil, fmt.Errorf("invalid git numstat output: duplicate path %q", path)
		}
		stats[path] = stat
	}
	return stats, nil
}

func splitNUL(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	parts := strings.Split(string(data), "\x00")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func patchDigest(patch []byte) string {
	sum := sha256.Sum256(patch)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func appendUnique(items []string, item string) []string {
	for _, existing := range items {
		if existing == item {
			return items
		}
	}
	return append(items, item)
}
