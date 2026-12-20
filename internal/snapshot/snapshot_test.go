package snapshot

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func newTestRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatalf("git is required for snapshot tests: %v", err)
	}
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.name", "DiffOtter Test")
	runGit(t, dir, "config", "user.email", "diffotter@example.invalid")
	runGit(t, dir, "config", "commit.gpgsign", "false")
	runGit(t, dir, "config", "core.autocrlf", "false")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = commandEnv(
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

func commitAll(t *testing.T, dir, message string) string {
	t.Helper()
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", message)
	return strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
}

func captureOK(t *testing.T, opts Options) *Snapshot {
	t.Helper()
	snap, err := Capture(opts)
	if err != nil {
		t.Fatalf("Capture(%+v): %v", opts, err)
	}
	if snap == nil {
		t.Fatalf("Capture(%+v) returned nil snapshot", opts)
	}
	return snap
}

func requireInputError(t *testing.T, err error, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var inputErr *InputError
	if !errors.As(err, &inputErr) {
		t.Fatalf("error %v is not an *InputError", err)
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not contain %q", err, want)
		}
	}
}

func filesByPath(files []File) map[string]File {
	out := make(map[string]File, len(files))
	for _, file := range files {
		out[file.Path] = file
	}
	return out
}

func TestCaptureWorkingTree(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "line1\nline2\n")
	head := commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "line2\nline3\n")
	writeFile(t, repo, "untracked.txt", "ignored\n")

	snap := captureOK(t, Options{Dir: repo, Mode: ModeWorkingTree})
	if !snap.Complete {
		t.Fatalf("snapshot incomplete: %v", snap.IncompleteReasons)
	}
	if snap.Source != "git" || snap.Mode != ModeWorkingTree {
		t.Fatalf("source/mode = %q/%q", snap.Source, snap.Mode)
	}
	if snap.Base != head || snap.Head != head {
		t.Fatalf("base/head = %q/%q, want %q", snap.Base, snap.Head, head)
	}
	wantRoot := strings.TrimSpace(runGit(t, repo, "rev-parse", "--show-toplevel"))
	if snap.RepoRoot != wantRoot {
		t.Fatalf("repo root = %q, want %q", snap.RepoRoot, wantRoot)
	}

	patch := string(snap.Patch)
	for _, want := range []string{"diff --git a/a.txt b/a.txt", "-line1", "+line3"} {
		if !strings.Contains(patch, want) {
			t.Fatalf("patch missing %q:\n%s", want, patch)
		}
	}
	if strings.Contains(patch, "untracked.txt") {
		t.Fatalf("untracked file leaked into patch:\n%s", patch)
	}
	if len(snap.Files) != 1 {
		t.Fatalf("files = %+v, want one entry", snap.Files)
	}
	wantFile := File{Path: "a.txt", Status: FileModified, Added: 1, Deleted: 1}
	if snap.Files[0] != wantFile {
		t.Fatalf("file = %+v, want %+v", snap.Files[0], wantFile)
	}

	sum := sha256.Sum256(snap.Patch)
	wantDigest := "sha256:" + hex.EncodeToString(sum[:])
	if snap.PatchDigest != wantDigest {
		t.Fatalf("patch digest = %q, want %q", snap.PatchDigest, wantDigest)
	}
	wantRef := Ref{Source: "git", Mode: ModeWorkingTree, Base: head, Head: head, PatchDigest: wantDigest}
	if snap.Ref() != wantRef {
		t.Fatalf("ref = %+v, want %+v", snap.Ref(), wantRef)
	}
}

func TestCaptureEmptyWorkingTree(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	head := commitAll(t, repo, "initial")

	snap := captureOK(t, Options{Dir: repo, Mode: ModeWorkingTree})
	if !snap.Complete {
		t.Fatalf("snapshot incomplete: %v", snap.IncompleteReasons)
	}
	if len(snap.Patch) != 0 {
		t.Fatalf("patch = %q, want empty", snap.Patch)
	}
	if snap.Files == nil || len(snap.Files) != 0 {
		t.Fatalf("files = %#v, want non-nil empty slice", snap.Files)
	}
	if snap.Head != head {
		t.Fatalf("head = %q, want %q", snap.Head, head)
	}
	emptySum := sha256.Sum256(nil)
	if want := "sha256:" + hex.EncodeToString(emptySum[:]); snap.PatchDigest != want {
		t.Fatalf("patch digest = %q, want %q", snap.PatchDigest, want)
	}
}

func TestCaptureStaged(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "keep.txt", "one\n")
	writeFile(t, repo, "other.txt", "base\n")
	head := commitAll(t, repo, "initial")

	writeFile(t, repo, "keep.txt", "one\ntwo\n")
	writeFile(t, repo, "new.txt", "brand new\n")
	runGit(t, repo, "add", "keep.txt", "new.txt")
	writeFile(t, repo, "other.txt", "unstaged change\n")

	snap := captureOK(t, Options{Dir: repo, Mode: ModeStaged})
	if !snap.Complete {
		t.Fatalf("snapshot incomplete: %v", snap.IncompleteReasons)
	}
	if snap.Base != head || snap.Head != head {
		t.Fatalf("base/head = %q/%q, want %q", snap.Base, snap.Head, head)
	}
	patch := string(snap.Patch)
	if !strings.Contains(patch, "diff --git a/keep.txt b/keep.txt") {
		t.Fatalf("patch missing staged keep.txt:\n%s", patch)
	}
	if !strings.Contains(patch, "diff --git a/new.txt b/new.txt") {
		t.Fatalf("patch missing staged new.txt:\n%s", patch)
	}
	if strings.Contains(patch, "other.txt") {
		t.Fatalf("unstaged change leaked into staged patch:\n%s", patch)
	}

	files := filesByPath(snap.Files)
	if len(files) != 2 {
		t.Fatalf("files = %+v, want 2 entries", snap.Files)
	}
	if want := (File{Path: "keep.txt", Status: FileModified, Added: 1}); files["keep.txt"] != want {
		t.Fatalf("keep.txt = %+v, want %+v", files["keep.txt"], want)
	}
	if want := (File{Path: "new.txt", Status: FileAdded, Added: 1}); files["new.txt"] != want {
		t.Fatalf("new.txt = %+v, want %+v", files["new.txt"], want)
	}
}

func TestCaptureStagedUnbornBranch(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "first.txt", "hello\n")
	runGit(t, repo, "add", "first.txt")

	snap := captureOK(t, Options{Dir: repo, Mode: ModeStaged})
	if !snap.Complete {
		t.Fatalf("snapshot incomplete: %v", snap.IncompleteReasons)
	}
	emptyTree := strings.TrimSpace(runGit(t, repo, "hash-object", "-t", "tree", "--stdin"))
	if snap.Base != emptyTree {
		t.Fatalf("base = %q, want empty tree %q", snap.Base, emptyTree)
	}
	if snap.Head != "" {
		t.Fatalf("head = %q, want empty for unborn branch", snap.Head)
	}
	patch := string(snap.Patch)
	if !strings.Contains(patch, "new file mode 100644") || !strings.Contains(patch, "+hello") {
		t.Fatalf("unexpected unborn patch:\n%s", patch)
	}
	wantFile := File{Path: "first.txt", Status: FileAdded, Added: 1}
	if len(snap.Files) != 1 || snap.Files[0] != wantFile {
		t.Fatalf("files = %+v, want [%+v]", snap.Files, wantFile)
	}
}

func TestCaptureBaseUsesMergeBase(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "base.txt", "base\n")
	baseCommit := commitAll(t, repo, "base")

	runGit(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, repo, "feature.txt", "feature\n")
	featureCommit := commitAll(t, repo, "feature")

	runGit(t, repo, "checkout", "-q", "main")
	writeFile(t, repo, "main.txt", "main\n")
	commitAll(t, repo, "main advance")

	runGit(t, repo, "checkout", "-q", "feature")
	writeFile(t, repo, "feature.txt", "feature\nuncommitted\n")

	snap := captureOK(t, Options{Dir: repo, Mode: ModeBase, BaseRef: "main"})
	if !snap.Complete {
		t.Fatalf("snapshot incomplete: %v", snap.IncompleteReasons)
	}
	if snap.Base != baseCommit || snap.Head != featureCommit {
		t.Fatalf("base/head = %q/%q, want merge base %q and head %q", snap.Base, snap.Head, baseCommit, featureCommit)
	}
	if snap.BaseRef != "main" {
		t.Fatalf("base ref = %q, want main", snap.BaseRef)
	}
	patch := string(snap.Patch)
	if !strings.Contains(patch, "diff --git a/feature.txt b/feature.txt") || !strings.Contains(patch, "+feature") {
		t.Fatalf("patch missing committed feature change:\n%s", patch)
	}
	for _, unwanted := range []string{"main.txt", "uncommitted"} {
		if strings.Contains(patch, unwanted) {
			t.Fatalf("patch contains %q:\n%s", unwanted, patch)
		}
	}
	wantFile := File{Path: "feature.txt", Status: FileAdded, Added: 1}
	if len(snap.Files) != 1 || snap.Files[0] != wantFile {
		t.Fatalf("files = %+v, want [%+v]", snap.Files, wantFile)
	}
}

func TestCaptureBaseValidation(t *testing.T) {
	t.Run("missing ref", func(t *testing.T) {
		repo := newTestRepo(t)
		writeFile(t, repo, "a.txt", "one\n")
		commitAll(t, repo, "initial")
		_, err := Capture(Options{Dir: repo, Mode: ModeBase, BaseRef: "missing"})
		requireInputError(t, err, "not available locally", "git fetch")
	})

	t.Run("empty ref", func(t *testing.T) {
		repo := newTestRepo(t)
		writeFile(t, repo, "a.txt", "one\n")
		commitAll(t, repo, "initial")
		_, err := Capture(Options{Dir: repo, Mode: ModeBase, BaseRef: "   "})
		requireInputError(t, err, "base ref is required")
	})

	t.Run("option-like ref", func(t *testing.T) {
		repo := newTestRepo(t)
		writeFile(t, repo, "a.txt", "one\n")
		commitAll(t, repo, "initial")
		_, err := Capture(Options{Dir: repo, Mode: ModeBase, BaseRef: "--all"})
		requireInputError(t, err, "invalid base ref")
	})

	t.Run("unborn HEAD", func(t *testing.T) {
		repo := newTestRepo(t)
		_, err := Capture(Options{Dir: repo, Mode: ModeBase, BaseRef: "main"})
		requireInputError(t, err, "HEAD has no commits yet")
	})

	t.Run("unrelated history", func(t *testing.T) {
		repo := newTestRepo(t)
		writeFile(t, repo, "a.txt", "one\n")
		commitAll(t, repo, "main")
		runGit(t, repo, "checkout", "-q", "--orphan", "other")
		writeFile(t, repo, "other.txt", "other\n")
		commitAll(t, repo, "other root")
		_, err := Capture(Options{Dir: repo, Mode: ModeBase, BaseRef: "main"})
		requireInputError(t, err, "shares no history")
	})

	t.Run("unknown mode", func(t *testing.T) {
		repo := newTestRepo(t)
		_, err := Capture(Options{Dir: repo, Mode: Mode("bogus")})
		requireInputError(t, err, "unknown snapshot mode")
	})

	t.Run("not a git work tree", func(t *testing.T) {
		_, err := Capture(Options{Dir: t.TempDir(), Mode: ModeWorkingTree})
		requireInputError(t, err, "not a git work tree")
	})
}

func TestCaptureDetachedHead(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "base.txt", "base\n")
	baseCommit := commitAll(t, repo, "base")
	runGit(t, repo, "checkout", "-q", "-b", "topic")
	writeFile(t, repo, "topic.txt", "topic\n")
	topicCommit := commitAll(t, repo, "topic")
	runGit(t, repo, "checkout", "-q", "--detach", topicCommit)

	snap := captureOK(t, Options{Dir: repo, Mode: ModeBase, BaseRef: "main"})
	if snap.Base != baseCommit || snap.Head != topicCommit {
		t.Fatalf("base/head = %q/%q, want %q/%q", snap.Base, snap.Head, baseCommit, topicCommit)
	}
	wantFile := File{Path: "topic.txt", Status: FileAdded, Added: 1}
	if len(snap.Files) != 1 || snap.Files[0] != wantFile {
		t.Fatalf("files = %+v, want [%+v]", snap.Files, wantFile)
	}
}

func TestCaptureDetectsWorkingTreeChange(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "two\n")

	snap, err := Capture(Options{
		Dir:  repo,
		Mode: ModeWorkingTree,
		afterPatch: func() {
			writeFile(t, repo, "a.txt", "three\n")
		},
	})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if snap.Complete {
		t.Fatal("expected incomplete snapshot for concurrent working tree edit")
	}
	if reason := strings.Join(snap.IncompleteReasons, "; "); !strings.Contains(reason, "working tree") {
		t.Fatalf("reasons = %q, want working tree reason", reason)
	}
	if !strings.Contains(string(snap.Patch), "+two") {
		t.Fatalf("snapshot patch should preserve first capture:\n%s", snap.Patch)
	}
}

func TestCaptureDetectsStagedChange(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "two\n")
	runGit(t, repo, "add", "a.txt")

	snap, err := Capture(Options{
		Dir:  repo,
		Mode: ModeStaged,
		afterPatch: func() {
			writeFile(t, repo, "a.txt", "three\n")
			runGit(t, repo, "add", "a.txt")
		},
	})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if snap.Complete {
		t.Fatal("expected incomplete snapshot for concurrent index edit")
	}
	if reason := strings.Join(snap.IncompleteReasons, "; "); !strings.Contains(reason, "index or HEAD") {
		t.Fatalf("reasons = %q, want index change reason", reason)
	}
}

func TestCaptureDetectsHeadChange(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "two\n")
	runGit(t, repo, "add", "a.txt")

	snap, err := Capture(Options{
		Dir:  repo,
		Mode: ModeStaged,
		afterPatch: func() {
			runGit(t, repo, "commit", "-q", "-m", "concurrent commit")
		},
	})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if snap.Complete {
		t.Fatal("expected incomplete snapshot for concurrent HEAD change")
	}
	if reason := strings.Join(snap.IncompleteReasons, "; "); !strings.Contains(reason, "HEAD changed during capture") {
		t.Fatalf("reasons = %q, want HEAD change reason", reason)
	}
}

func TestCaptureDetectsBaseRefChange(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "base.txt", "base\n")
	commitAll(t, repo, "base")
	runGit(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, repo, "feature.txt", "feature\n")
	featureCommit := commitAll(t, repo, "feature")

	snap, err := Capture(Options{
		Dir:     repo,
		Mode:    ModeBase,
		BaseRef: "main",
		afterPatch: func() {
			runGit(t, repo, "branch", "-f", "main", featureCommit)
		},
	})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if snap.Complete {
		t.Fatal("expected incomplete snapshot for concurrent base ref move")
	}
	if reason := strings.Join(snap.IncompleteReasons, "; "); !strings.Contains(reason, "base ref or merge base changed during capture") {
		t.Fatalf("reasons = %q, want base ref change reason", reason)
	}
}

func TestCapturePathFilterAndSubdir(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "a\n")
	writeFile(t, repo, "sub/b.txt", "b\n")
	writeFile(t, repo, "top.txt", "t\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "a2\n")
	writeFile(t, repo, "sub/b.txt", "b2\n")
	writeFile(t, repo, "top.txt", "t2\n")

	filtered := captureOK(t, Options{Dir: repo, Mode: ModeWorkingTree, Paths: []string{"a.txt"}})
	if len(filtered.Files) != 1 || filtered.Files[0].Path != "a.txt" {
		t.Fatalf("filtered files = %+v, want only a.txt", filtered.Files)
	}
	if strings.Contains(string(filtered.Patch), "b.txt") || strings.Contains(string(filtered.Patch), "top.txt") {
		t.Fatalf("path filter leaked other files:\n%s", filtered.Patch)
	}

	subFiltered := captureOK(t, Options{
		Dir:   filepath.Join(repo, "sub"),
		Mode:  ModeWorkingTree,
		Paths: []string{"b.txt"},
	})
	if len(subFiltered.Files) != 1 || subFiltered.Files[0].Path != "sub/b.txt" {
		t.Fatalf("subdir filtered files = %+v, want only sub/b.txt", subFiltered.Files)
	}
	if !strings.Contains(string(subFiltered.Patch), "diff --git a/sub/b.txt b/sub/b.txt") {
		t.Fatalf("subdir patch paths not repo-relative:\n%s", subFiltered.Patch)
	}

	allFromSubdir := captureOK(t, Options{Dir: filepath.Join(repo, "sub"), Mode: ModeWorkingTree})
	if len(allFromSubdir.Files) != 3 {
		t.Fatalf("all-from-subdir files = %+v, want 3 root-relative files", allFromSubdir.Files)
	}
	for _, path := range []string{"a.txt", "sub/b.txt", "top.txt"} {
		if _, ok := filesByPath(allFromSubdir.Files)[path]; !ok {
			t.Fatalf("all-from-subdir files missing %q: %+v", path, allFromSubdir.Files)
		}
	}
}

func TestCaptureBinaryMarkedSkipped(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "bin.dat", string([]byte{0, 1, 2, 3}))
	commitAll(t, repo, "binary")
	writeFile(t, repo, "bin.dat", string([]byte{0, 1, 2, 4}))

	snap := captureOK(t, Options{Dir: repo, Mode: ModeWorkingTree})
	wantFile := File{
		Path:       "bin.dat",
		Status:     FileModified,
		Binary:     true,
		Skipped:    true,
		SkipReason: "binary",
	}
	if len(snap.Files) != 1 || snap.Files[0] != wantFile {
		t.Fatalf("files = %+v, want [%+v]", snap.Files, wantFile)
	}
	if !strings.Contains(string(snap.Patch), "Binary files a/bin.dat and b/bin.dat differ") {
		t.Fatalf("unexpected binary patch:\n%s", snap.Patch)
	}
}

func TestCapturePreservesCRLF(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "crlf.txt", "one\r\ntwo\r\n")
	commitAll(t, repo, "crlf")
	writeFile(t, repo, "crlf.txt", "one\r\ntwo\r\nthree\r\n")

	snap := captureOK(t, Options{Dir: repo, Mode: ModeWorkingTree})
	if !bytes.Contains(snap.Patch, []byte("+three\r\n")) {
		t.Fatalf("patch did not preserve CRLF line ending: %q", snap.Patch)
	}
	wantFile := File{Path: "crlf.txt", Status: FileModified, Added: 1}
	if len(snap.Files) != 1 || snap.Files[0] != wantFile {
		t.Fatalf("files = %+v, want [%+v]", snap.Files, wantFile)
	}
}

func TestCaptureDeletedFile(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "gone.txt", "one\ntwo\n")
	commitAll(t, repo, "initial")
	if err := os.Remove(filepath.Join(repo, "gone.txt")); err != nil {
		t.Fatal(err)
	}

	snap := captureOK(t, Options{Dir: repo, Mode: ModeWorkingTree})
	wantFile := File{Path: "gone.txt", Status: FileDeleted, Deleted: 2}
	if len(snap.Files) != 1 || snap.Files[0] != wantFile {
		t.Fatalf("files = %+v, want [%+v]", snap.Files, wantFile)
	}
	patch := string(snap.Patch)
	if !strings.Contains(patch, "deleted file mode 100644") || !strings.Contains(patch, "--- a/gone.txt") || !strings.Contains(patch, "-one") {
		t.Fatalf("unexpected delete patch:\n%s", patch)
	}
}

func TestCaptureRename(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "old name.txt", "line1\nline2\nline3\n")
	commitAll(t, repo, "initial")
	runGit(t, repo, "mv", "old name.txt", "new name.txt")

	snap := captureOK(t, Options{Dir: repo, Mode: ModeStaged})
	wantFile := File{
		Path:    "new name.txt",
		OldPath: "old name.txt",
		Status:  FileRenamed,
	}
	if len(snap.Files) != 1 || snap.Files[0] != wantFile {
		t.Fatalf("files = %+v, want [%+v]", snap.Files, wantFile)
	}
	patch := string(snap.Patch)
	if !strings.Contains(patch, "rename from old name.txt") || !strings.Contains(patch, "rename to new name.txt") {
		t.Fatalf("unexpected rename patch:\n%s", patch)
	}
}

func TestCaptureLargePatch(t *testing.T) {
	repo := newTestRepo(t)
	var before, after strings.Builder
	for i := 0; i < 1500; i++ {
		fmt.Fprintf(&before, "line %04d\n", i)
		fmt.Fprintf(&after, "changed %04d\n", i)
	}
	writeFile(t, repo, "big.txt", before.String())
	commitAll(t, repo, "initial")
	writeFile(t, repo, "big.txt", after.String())

	snap := captureOK(t, Options{Dir: repo, Mode: ModeWorkingTree})
	wantFile := File{Path: "big.txt", Status: FileModified, Added: 1500, Deleted: 1500}
	if len(snap.Files) != 1 || snap.Files[0] != wantFile {
		t.Fatalf("files = %+v, want [%+v]", snap.Files, wantFile)
	}
	if !bytes.Contains(snap.Patch, []byte("+changed 1499\n")) || !bytes.Contains(snap.Patch, []byte("-line 0000\n")) {
		t.Fatalf("large patch missing expected boundary lines")
	}
}

func TestCaptureDoesNotMutateCheckout(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "one\n")
	writeFile(t, repo, "b.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "two\n")
	writeFile(t, repo, "b.txt", "two\n")
	runGit(t, repo, "add", "b.txt")
	writeFile(t, repo, "untracked.txt", "new\n")

	indexPath := filepath.Join(repo, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	aBefore, err := os.ReadFile(filepath.Join(repo, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	bBefore, err := os.ReadFile(filepath.Join(repo, "b.txt"))
	if err != nil {
		t.Fatal(err)
	}
	statusBefore := runGit(t, repo, "status", "--porcelain=v1")

	captureOK(t, Options{Dir: repo, Mode: ModeWorkingTree})
	captureOK(t, Options{Dir: repo, Mode: ModeStaged})
	captureOK(t, Options{Dir: repo, Mode: ModeBase, BaseRef: "main"})

	indexAfter, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(indexBefore, indexAfter) {
		t.Fatal("git index bytes changed during capture")
	}
	for name, want := range map[string][]byte{"a.txt": aBefore, "b.txt": bBefore} {
		got, err := os.ReadFile(filepath.Join(repo, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("working tree file %s changed during capture", name)
		}
	}
	if statusAfter := runGit(t, repo, "status", "--porcelain=v1"); statusAfter != statusBefore {
		t.Fatalf("git status changed during capture:\nbefore:\n%s\nafter:\n%s", statusBefore, statusAfter)
	}
	if _, err := os.Stat(filepath.Join(repo, ".git", "index.lock")); !os.IsNotExist(err) {
		t.Fatalf("index.lock left behind after capture: %v", err)
	}
}

func TestParseNameStatus(t *testing.T) {
	data := []byte("M\x00dir/a b\tc.txt\x00R100\x00old name.txt\x00new name.txt\x00C75\x00src.go\x00copy.go\x00D\x00gone.txt\x00")
	got, err := parseNameStatus(data)
	if err != nil {
		t.Fatalf("parseNameStatus: %v", err)
	}
	want := []nameStatusEntry{
		{status: FileModified, path: "dir/a b\tc.txt"},
		{status: FileRenamed, oldPath: "old name.txt", path: "new name.txt"},
		{status: FileCopied, oldPath: "src.go", path: "copy.go"},
		{status: FileDeleted, path: "gone.txt"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseNameStatus = %+v, want %+v", got, want)
	}

	for _, bad := range [][]byte{
		[]byte("\x00"),
		[]byte("M\x00"),
		[]byte("R100\x00old\x00"),
		[]byte("R100\x00\x00new\x00"),
	} {
		if _, err := parseNameStatus(bad); err == nil {
			t.Fatalf("parseNameStatus(%q) succeeded, want error", bad)
		}
	}
}

func TestParseNumstat(t *testing.T) {
	data := []byte("1\t2\tdir/a b\tc.txt\x001\t0\t\x00old name.txt\x00new name.txt\x00-\t-\tbin.dat\x00")
	got, err := parseNumstat(data)
	if err != nil {
		t.Fatalf("parseNumstat: %v", err)
	}
	want := map[string]lineStats{
		"dir/a b\tc.txt": {added: 1, deleted: 2},
		"new name.txt":   {added: 1, deleted: 0},
		"bin.dat":        {binary: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseNumstat = %+v, want %+v", got, want)
	}

	for _, bad := range [][]byte{
		[]byte("not-a-record\x00"),
		[]byte("1\t0\t\x00old\x00"),
		[]byte("x\t0\ta.txt\x00"),
		[]byte("-1\t0\ta.txt\x00"),
		[]byte("1\t0\ta.txt\x001\t0\ta.txt\x00"),
		[]byte("1\t0\t\x00\x00new.txt\x00"),
	} {
		if _, err := parseNumstat(bad); err == nil {
			t.Fatalf("parseNumstat(%q) succeeded, want error", bad)
		}
	}
}
