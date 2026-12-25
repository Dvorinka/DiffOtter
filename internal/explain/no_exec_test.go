package explain_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoExecOrNetworkPathInExplain scans all non-test Go source files in the
// explain package for patterns that would indicate command execution, file
// writes or network access. The grounded answer engine is pure and offline:
// it reads stored facts, renders text and returns structured citations. This
// test fails if any product code in the package executes commands, writes
// files or makes network calls.
func TestNoExecOrNetworkPathInExplain(t *testing.T) {
	root := findRepoRoot(t)
	pkgDir := filepath.Join(root, "internal", "explain")

	forbidden := []struct {
		pattern string
		why     string
	}{
		{"os.WriteFile", "writing files"},
		{"os.Create(", "creating files"},
		{"exec.Command", "executing external commands"},
		{"os/exec", "importing the exec package"},
		{"http.Get", "making network requests"},
		{"http.Post", "making network requests"},
		{"http.NewRequest", "making network requests"},
		{"net.Dial", "making network connections"},
		{"net/http", "importing the http package"},
		{"git apply", "applying patches via git"},
		{"git commit", "committing via git"},
		{"git push", "pushing via git"},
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
				t.Errorf("%s contains %q (%s): the explain engine must be pure and offline", rel, f.pattern, f.why)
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
