package recipes_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoApplyOrWritePathInRecipes scans all non-test Go source files in the
// recipes package for patterns that would indicate an automatic apply, write,
// commit, push, exec, or network path. Recipes are data only; a human copies
// and applies them manually. This test fails if any product code in the
// package writes files, runs git apply/commit/push, executes shell commands,
// or makes network calls.
func TestNoApplyOrWritePathInRecipes(t *testing.T) {
	root := findRepoRoot(t)
	pkgDir := filepath.Join(root, "internal", "recipes")

	forbidden := []struct {
		pattern string
		why     string
	}{
		{"os.WriteFile", "writing files"},
		{"os.Create(", "creating files"},
		{"exec.Command", "executing external commands"},
		{"git apply", "applying patches via git"},
		{"git commit", "committing via git"},
		{"git push", "pushing via git"},
		{"http.Get", "making network requests"},
		{"http.Post", "making network requests"},
		{"http.NewRequest", "making network requests"},
		{"net.Dial", "making network connections"},
		{"applyRecipe", "applying recipes"},
		{"ApplyRecipe", "applying recipes"},
		{"autoApply", "auto-applying recipes"},
		{"AutoApply", "auto-applying recipes"},
	}

	err := filepath.Walk(pkgDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		content := string(data)
		rel, _ := filepath.Rel(root, path)
		for _, f := range forbidden {
			if strings.Contains(content, f.pattern) {
				t.Errorf("%s contains %q (%s): recipes must be data only", rel, f.pattern, f.why)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find repo root (no go.mod found)")
		}
		dir = parent
	}
}
