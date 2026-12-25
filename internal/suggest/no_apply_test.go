package suggest_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoApplyOrWritePathInProductCode scans all non-test Go source files for
// patterns that would indicate an automatic apply, write, commit, or push
// path for suggestions. Suggestions are data only; a human copies and applies
// them manually. This test fails if any product code writes files, runs git
// apply/commit/push, or executes shell commands in connection with
// suggestions.
func TestNoApplyOrWritePathInProductCode(t *testing.T) {
	// Find the repo root by walking up from this file.
	root := findRepoRoot(t)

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
		{"applySuggestion", "applying suggestions"},
		{"ApplySuggestion", "applying suggestions"},
		{"autoApply", "auto-applying suggestions"},
		{"AutoApply", "auto-applying suggestions"},
	}

	skippedDirs := map[string]bool{
		"node_modules": true,
		"dist":         true,
		"bin":          true,
		".git":         true,
		"testdata":     true,
	}

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			name := info.Name()
			if skippedDirs[name] || strings.HasPrefix(name, ".") && name != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		// Only scan files in internal/ and cmd/ (product code).
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(rel, "internal/") && !strings.HasPrefix(rel, "cmd/") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		content := string(data)
		for _, f := range forbidden {
			if strings.Contains(content, f.pattern) {
				// Allow patterns that are clearly not about applying suggestions.
				// For example, the CLI legitimately uses exec.Command for git
				// operations in the impact package (read-only) and os.WriteFile
				// for output files. We only flag these in the suggest package
				// and in review render code.
				if strings.Contains(rel, "internal/suggest/") ||
					strings.Contains(rel, "internal/review/") {
					t.Errorf("%s contains %q (%s): suggestions must be data only", rel, f.pattern, f.why)
				}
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
