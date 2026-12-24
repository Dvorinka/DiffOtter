package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func TestLocalServeMetaIncludesCheckoutRoot(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "app.go", "package main\n\nfunc main() {}\n")
	git(t, dir, "add", "app.go")
	git(t, dir, "commit", "-q", "-m", "initial")

	// localServeMeta resolves the checkout root from the working directory,
	// the same directory --local captures.
	previousWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previousWd) })

	meta, err := localServeMeta("1.0.0", snapshot.ModeWorkingTree, "", "octo/payments-api")
	if err != nil {
		t.Fatalf("localServeMeta: %v", err)
	}
	if meta.Mode != "local" {
		t.Fatalf("meta.Mode = %q, want local", meta.Mode)
	}
	if meta.LocalRoot == "" {
		t.Fatal("meta.LocalRoot is empty in local mode")
	}
	wantRoot, err := snapshot.RepoRoot(dir)
	if err != nil {
		t.Fatalf("RepoRoot: %v", err)
	}
	if meta.LocalRoot != wantRoot {
		t.Fatalf("meta.LocalRoot = %q, want %q", meta.LocalRoot, wantRoot)
	}
	if !filepath.IsAbs(meta.LocalRoot) {
		t.Fatalf("meta.LocalRoot = %q, want an absolute path", meta.LocalRoot)
	}
	if meta.LocalMode != string(snapshot.ModeWorkingTree) {
		t.Fatalf("meta.LocalMode = %q, want working_tree", meta.LocalMode)
	}
	if meta.RepoName != "octo/payments-api" {
		t.Fatalf("meta.RepoName = %q, want octo/payments-api", meta.RepoName)
	}
}

func TestLocalServeMetaOutsideRepoFails(t *testing.T) {
	previousWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previousWd) })

	if _, err := localServeMeta("1.0.0", snapshot.ModeWorkingTree, "", ""); err == nil {
		t.Fatal("localServeMeta outside a git work tree succeeded, want error")
	}
}
