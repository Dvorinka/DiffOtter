package changestack

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

// skipDirs are directory names the local dependent scan never descends into.
var skipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "dist": true,
	"build": true, "out": true, ".next": true, "target": true,
	"__pycache__": true, ".venv": true, "venv": true,
}

// clientExtensions are web client file extensions scanned for API references.
var clientExtensions = map[string]bool{
	".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
	".vue": true, ".svelte": true,
}

var (
	importBlockStart = regexp.MustCompile(`^import\s*\($`)
	importSingle     = regexp.MustCompile(`^import\s+(?:[A-Za-z_][A-Za-z0-9_]*\s+)?"([^"]+)"`)
	importSpec       = regexp.MustCompile(`^(?:[A-Za-z_][A-Za-z0-9_]*\s+|\.\s+|_\s+)?"([^"]+)"`)
	modulePattern    = regexp.MustCompile(`(?m)^module\s+(\S+)`)
)

// scanDirectDependents performs the bounded local scan for direct dependents
// when a local checkout root is available. Without one it reports
// not_analysed with an explicit reason; dependents are never invented.
func scanDirectDependents(ctx context.Context, in Input, goImpact review.ChangeGoSymbolImpact, apiImpact review.ChangeAPIOperationImpact, stack *review.ChangeStack) review.ChangeDirectDependents {
	maxFiles := in.MaxScanFiles
	if maxFiles <= 0 {
		maxFiles = review.DefaultDependentScanMaxFiles
	}
	maxBytes := in.MaxScanBytes
	if maxBytes <= 0 {
		maxBytes = review.DefaultDependentScanMaxBytes
	}
	result := review.ChangeDirectDependents{
		Status:       review.ChangeAnalysisNotAnalysed,
		GoStatus:     review.ChangeAnalysisNotAnalysed,
		APIStatus:    review.ChangeAnalysisNotAnalysed,
		GoDependents: []review.ChangeGoDependent{},
		APIConsumers: []review.ChangeAPIConsumer{},
		Caps:         review.ChangeScanCaps{MaxFiles: maxFiles, MaxBytes: maxBytes},
	}

	if strings.TrimSpace(in.RepoRoot) == "" {
		result.Reason = "no local checkout is available for this snapshot (stored or remote review); direct dependents are only analysed for local reviews with a repository root"
		result.GoReason = result.Reason
		result.APIReason = result.Reason
		return result
	}
	root := in.RepoRoot
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		result.Reason = fmt.Sprintf("repository root %q is not an accessible local directory; direct dependents not analysed", root)
		result.GoReason = result.Reason
		result.APIReason = result.Reason
		return result
	}

	// Changed Go package import paths, derived from the module path in
	// go.mod and the changed Go file directories.
	changedPackages := map[string]bool{}
	modulePath := readModulePath(root)
	if modulePath == "" {
		result.GoReason = "go.mod is missing or has no module directive at the repository root; changed Go packages cannot be mapped to import paths"
	} else {
		for _, pf := range in.Parsed {
			p := displayPath(pf)
			if !strings.HasSuffix(strings.ToLower(p), ".go") || pf.Binary {
				continue
			}
			for _, dir := range []string{p, pf.OldPath} {
				if dir == "" {
					continue
				}
				d := filepath.ToSlash(filepath.Dir(dir))
				if d == "." {
					changedPackages[modulePath] = true
				} else {
					changedPackages[modulePath+"/"+d] = true
				}
			}
		}
		if len(changedPackages) == 0 {
			result.GoReason = "no changed Go files to map to packages"
		}
	}

	// Changed API operation paths for the consumer scan. Parameterized
	// segments ({id}) become single-segment wildcards.
	type apiPattern struct {
		path    string
		pattern *regexp.Regexp
	}
	var apiPatterns []apiPattern
	seenAPI := map[string]bool{}
	for _, op := range apiImpact.Operations {
		if seenAPI[op.OperationPath] {
			continue
		}
		seenAPI[op.OperationPath] = true
		quoted := regexp.QuoteMeta(op.OperationPath)
		wildcard := regexp.MustCompile(`\\\{[^}]*\\\}`)
		expr := wildcard.ReplaceAllString(quoted, `[^/]+`)
		re, err := regexp.Compile(expr)
		if err != nil {
			continue
		}
		apiPatterns = append(apiPatterns, apiPattern{path: op.OperationPath, pattern: re})
	}
	if len(apiPatterns) == 0 {
		result.APIReason = "no changed API operation paths to trace consumers for"
	}

	if result.GoReason != "" && result.APIReason != "" {
		result.Reason = "nothing to trace: " + result.GoReason + "; " + result.APIReason
		return result
	}

	// Bounded deterministic walk: lexical order, entry and byte caps, no
	// wall-clock dependence. Context cancellation is reported explicitly.
	var goDeps []review.ChangeGoDependent
	var apiConsumers []review.ChangeAPIConsumer
	filesScanned := 0
	var bytesScanned int64
	truncated := false
	cancelled := false

	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable entries
		}
		if d.IsDir() {
			if p != root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if cancelled || truncated {
			return filepath.SkipAll
		}
		select {
		case <-ctx.Done():
			cancelled = true
			return filepath.SkipAll
		default:
		}
		if filesScanned >= maxFiles {
			truncated = true
			return filepath.SkipAll
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		ext := strings.ToLower(filepath.Ext(rel))
		isGo := ext == ".go"
		isClient := clientExtensions[ext]
		if !isGo && !isClient {
			return nil
		}
		fi, statErr := d.Info()
		if statErr != nil || fi.Size() > review.MaxDependentFileBytes {
			return nil
		}
		if bytesScanned+fi.Size() > maxBytes {
			truncated = true
			return filepath.SkipAll
		}
		data, readErr := os.ReadFile(p)
		if readErr != nil {
			return nil
		}
		filesScanned++
		bytesScanned += int64(len(data))

		if isGo && len(changedPackages) > 0 && len(goDeps) < review.MaxChangeDependents {
			for _, imp := range lexicalImports(string(data)) {
				if !changedPackages[imp] {
					continue
				}
				dir := filepath.ToSlash(filepath.Dir(rel))
				goDeps = append(goDeps, review.ChangeGoDependent{File: rel, Package: dir, Imports: imp})
				break // one entry per file is enough evidence
			}
		}
		if isClient && len(apiPatterns) > 0 && len(apiConsumers) < review.MaxChangeAPIConsumers {
			lines := strings.Split(string(data), "\n")
			for i, line := range lines {
				if len(apiConsumers) >= review.MaxChangeAPIConsumers {
					break
				}
				for _, ap := range apiPatterns {
					if ap.pattern.MatchString(line) {
						evidence := strings.TrimSpace(line)
						if len(evidence) > review.MaxChangeEvidenceBytes {
							evidence = evidence[:review.MaxChangeEvidenceBytes]
						}
						apiConsumers = append(apiConsumers, review.ChangeAPIConsumer{
							File: rel, Line: i + 1, OperationPath: ap.path, Evidence: evidence,
						})
						break
					}
				}
			}
		}
		if len(goDeps) >= review.MaxChangeDependents || len(apiConsumers) >= review.MaxChangeAPIConsumers {
			truncated = true
			return filepath.SkipAll
		}
		return nil
	})
	if walkErr != nil && !truncated && !cancelled {
		// Walk errors on individual entries are skipped; a root-level
		// failure means the scan could not run.
		result.Reason = fmt.Sprintf("local scan failed: %v", walkErr)
		return result
	}

	result.FilesScanned = filesScanned
	result.BytesScanned = bytesScanned
	result.GoDependents = goDeps
	result.APIConsumers = apiConsumers
	sort.Slice(result.GoDependents, func(i, j int) bool {
		if result.GoDependents[i].File != result.GoDependents[j].File {
			return result.GoDependents[i].File < result.GoDependents[j].File
		}
		return result.GoDependents[i].Imports < result.GoDependents[j].Imports
	})
	sort.Slice(result.APIConsumers, func(i, j int) bool {
		if result.APIConsumers[i].File != result.APIConsumers[j].File {
			return result.APIConsumers[i].File < result.APIConsumers[j].File
		}
		return result.APIConsumers[i].Line < result.APIConsumers[j].Line
	})

	if result.GoReason == "" {
		result.GoStatus = review.ChangeAnalysisOK
		if len(changedPackages) > 0 && len(goDeps) == 0 {
			result.GoReason = fmt.Sprintf("no local file imports the %d changed Go package(s)", len(changedPackages))
		}
	}
	if result.APIReason == "" {
		result.APIStatus = review.ChangeAnalysisOK
		if len(apiPatterns) > 0 && len(apiConsumers) == 0 {
			result.APIReason = fmt.Sprintf("no local web client file references the %d changed API operation path(s)", len(apiPatterns))
		}
	}

	switch {
	case cancelled:
		result.Status = review.ChangeAnalysisPartial
		result.Reason = "local scan cancelled before completion; results are partial"
		addTruncation(stack, "direct dependents: local scan cancelled before completion")
	case truncated:
		result.Status = review.ChangeAnalysisPartial
		result.Reason = fmt.Sprintf("local scan hit its caps (%d files, %d bytes, %d dependents, %d consumers); results are partial",
			maxFiles, maxBytes, review.MaxChangeDependents, review.MaxChangeAPIConsumers)
		addTruncation(stack, "direct dependents: "+result.Reason)
		result.Truncated = true
	default:
		result.Status = review.ChangeAnalysisOK
		if result.GoStatus == review.ChangeAnalysisNotAnalysed || result.APIStatus == review.ChangeAnalysisNotAnalysed {
			result.Status = review.ChangeAnalysisPartial
			reasons := []string{}
			if result.GoReason != "" {
				reasons = append(reasons, "go: "+result.GoReason)
			}
			if result.APIReason != "" {
				reasons = append(reasons, "api: "+result.APIReason)
			}
			result.Reason = strings.Join(reasons, "; ")
		}
	}
	return result
}

// readModulePath reads the module directive from go.mod at the root,
// bounded to 1 MiB.
func readModulePath(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil || len(data) > review.MaxDependentFileBytes {
		return ""
	}
	m := modulePattern.FindSubmatch(data)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(string(m[1]))
}

// lexicalImports extracts import paths from Go source with a line-based
// lexical scan: single-line imports and import block specs, including named,
// blank and dot imports. It is deliberately not a full Go parser.
func lexicalImports(src string) []string {
	var out []string
	inBlock := false
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if inBlock {
			if trimmed == ")" {
				inBlock = false
				continue
			}
			if m := importSpec.FindStringSubmatch(trimmed); m != nil {
				out = append(out, m[1])
			}
			continue
		}
		if importBlockStart.MatchString(trimmed) {
			inBlock = true
			continue
		}
		if m := importSingle.FindStringSubmatch(trimmed); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}
