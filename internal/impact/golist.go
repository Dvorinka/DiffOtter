package impact

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// ErrGoUnavailable marks a missing go toolchain.
var ErrGoUnavailable = errors.New("go toolchain unavailable")

// packageInfo is one Go package as listed by go list.
type packageInfo struct {
	ImportPath string
	Dir        string // repo-relative directory, "." for the module root
	Imports    []string
}

// packageGraph maps repo-relative directories to packages and import paths
// to their import lists.
type packageGraph struct {
	byDir      map[string]*packageInfo
	byImport   map[string]*packageInfo
	importPath map[string][]string
}

const (
	maxArchiveEntries = 200000
	maxArchiveBytes   = 1 << 30
)

// buildGraph extracts the tree at sha into a temporary directory with
// git archive (the worktree and index are never touched) and runs
// go list -e -json ./... there with network and toolchain downloads disabled.
func buildGraph(g Git, sha string) (*packageGraph, error) {
	tmpDir, err := os.MkdirTemp("", "diffotter-impact-")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	if err := extractArchive(g, sha, tmpDir); err != nil {
		return nil, err
	}
	return runGoList(tmpDir)
}

// extractArchive streams git archive output into dir, rejecting unsafe
// member paths. Symlinks and other non-regular members are skipped.
func extractArchive(g Git, sha, dir string) error {
	cmd := exec.Command("git", "archive", "--format=tar", sha)
	cmd.Dir = g.Dir
	cmd.Env = gitEnv()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("git archive: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("git archive: %w", err)
	}
	tr := tar.NewReader(stdout)
	entries, total := 0, int64(0)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			_ = cmd.Wait()
			return fmt.Errorf("git archive: read tar: %w", err)
		}
		entries++
		if entries > maxArchiveEntries {
			_ = cmd.Wait()
			return fmt.Errorf("git archive: too many entries (over %d)", maxArchiveEntries)
		}
		name := hdr.Name
		if name == "" || strings.HasPrefix(name, "/") || hasDotDotElement(name) {
			_ = cmd.Wait()
			return fmt.Errorf("git archive: unsafe member path %q", name)
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				_ = cmd.Wait()
				return fmt.Errorf("git archive: mkdir: %w", err)
			}
		case tar.TypeReg:
			total += hdr.Size
			if total > maxArchiveBytes {
				_ = cmd.Wait()
				return fmt.Errorf("git archive: too large (over %d bytes)", maxArchiveBytes)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				_ = cmd.Wait()
				return fmt.Errorf("git archive: mkdir: %w", err)
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				_ = cmd.Wait()
				return fmt.Errorf("git archive: create: %w", err)
			}
			if _, err := io.Copy(f, tr); err != nil {
				_ = f.Close()
				_ = cmd.Wait()
				return fmt.Errorf("git archive: write: %w", err)
			}
			if err := f.Close(); err != nil {
				_ = cmd.Wait()
				return fmt.Errorf("git archive: close: %w", err)
			}
		default:
			// Symlinks, devices and other members are skipped.
		}
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("git archive: %s", strings.TrimSpace(stderr.String()))
	}
	return nil
}

// hasDotDotElement reports whether a slash-separated path contains a ".."
// element.
func hasDotDotElement(name string) bool {
	for _, elem := range strings.Split(name, "/") {
		if elem == ".." {
			return true
		}
	}
	return false
}

// goListPackage mirrors the fields of go list -json that the analysis uses.
type goListPackage struct {
	ImportPath   string
	Dir          string
	Imports      []string
	TestImports  []string
	XTestImports []string
}

// runGoList runs go list -e -json ./... in dir with module downloads and
// toolchain switching disabled, so the analysis never touches the network.
func runGoList(dir string) (*packageGraph, error) {
	cmd := exec.Command("go", "list", "-e", "-json", "./...")
	cmd.Dir = dir
	cmd.Env = goListEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, ErrGoUnavailable
		}
		return nil, fmt.Errorf("go list: %w", err)
	}
	graph := &packageGraph{
		byDir:      map[string]*packageInfo{},
		byImport:   map[string]*packageInfo{},
		importPath: map[string][]string{},
	}
	dec := json.NewDecoder(stdout)
	for {
		var pkg goListPackage
		if err := dec.Decode(&pkg); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			_ = cmd.Wait()
			return nil, fmt.Errorf("go list: decode: %w", err)
		}
		if pkg.ImportPath == "" || pkg.Dir == "" {
			continue
		}
		rel, err := filepath.Rel(dir, pkg.Dir)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		rel = filepath.ToSlash(rel)
		imports := make([]string, 0, len(pkg.Imports)+len(pkg.TestImports)+len(pkg.XTestImports))
		seen := map[string]bool{}
		for _, list := range [][]string{pkg.Imports, pkg.TestImports, pkg.XTestImports} {
			for _, imp := range list {
				if !seen[imp] {
					seen[imp] = true
					imports = append(imports, imp)
				}
			}
		}
		info := &packageInfo{ImportPath: pkg.ImportPath, Dir: rel, Imports: imports}
		graph.byDir[rel] = info
		graph.byImport[pkg.ImportPath] = info
		graph.importPath[pkg.ImportPath] = imports
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("go list: %s", msg)
	}
	return graph, nil
}

// goListEnv returns the environment for go list with network access and
// toolchain downloads disabled.
func goListEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+4)
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "GOPROXY", "GOFLAGS", "GOTOOLCHAIN", "GIT_OPTIONAL_LOCKS", "GIT_TERMINAL_PROMPT":
			continue
		}
		out = append(out, kv)
	}
	return append(out,
		"GOPROXY=off",
		"GOFLAGS=-mod=mod",
		"GOTOOLCHAIN=local",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_TERMINAL_PROMPT=0",
	)
}

// dependentsOf returns the direct and transitive importers of the changed
// import paths within one graph, excluding the changed packages themselves.
// The result is sorted by import path and capped at limit entries.
func (gr *packageGraph) dependentsOf(changed map[string]bool, limit int) ([]Dependent, bool) {
	reverse := map[string][]string{}
	for importer, imports := range gr.importPath {
		for _, imp := range imports {
			reverse[imp] = append(reverse[imp], importer)
		}
	}
	direct := map[string]bool{}
	queue := []string{}
	for imp := range changed {
		for _, importer := range reverse[imp] {
			if !changed[importer] {
				direct[importer] = true
				queue = append(queue, importer)
			}
		}
	}
	reached := map[string]bool{}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		if reached[next] {
			continue
		}
		reached[next] = true
		for _, importer := range reverse[next] {
			if !changed[importer] && !reached[importer] {
				queue = append(queue, importer)
			}
		}
	}
	out := make([]Dependent, 0, len(reached))
	for imp := range reached {
		out = append(out, Dependent{ImportPath: imp, Direct: direct[imp]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ImportPath < out[j].ImportPath })
	truncated := false
	if len(out) > limit {
		out = out[:limit]
		truncated = true
	}
	return out, truncated
}

// dirOf returns the slash-separated directory of a repo-relative file path,
// or "." for root-level files.
func dirOf(filePath string) string {
	dir := path.Dir(filePath)
	if dir == "/" || dir == "" {
		return "."
	}
	return dir
}
