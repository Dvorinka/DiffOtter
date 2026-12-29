package engine

import (
	"regexp"
	"runtime"
	"strings"
	"sync"

	"github.com/Dvorinka/DiffOtter/internal/changestack"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

type credentialPattern struct {
	name  string
	hintA string
	hintB string
	re    *regexp.Regexp
}

var credentialPatterns = []credentialPattern{
	{
		name:  "GitHub token",
		hintA: "gh",
		hintB: "github_pat_",
		re:    regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})\b`),
	},
	{
		name:  "AWS access key ID",
		hintA: "AKIA",
		hintB: "ASIA",
		re:    regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
	},
	{
		name:  "Google API key",
		hintA: "AIza",
		re:    regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	},
	{
		name:  "Slack token",
		hintA: "xox",
		re:    regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
	},
	{
		name:  "Stripe live secret key",
		hintA: "_live_",
		re:    regexp.MustCompile(`\b(?:sk|rk)_live_[0-9A-Za-z]{16,}\b`),
	},
	{
		name:  "API key",
		hintA: "sk-",
		re:    regexp.MustCompile(`\bsk-(?:proj-|ant-)?[A-Za-z0-9_-]{20,}\b`),
	},
}

// anchorValidator checks that an evidence anchor resolves to a changed file on
// the named side and to lines visible in a parsed hunk.
type anchorValidator struct {
	newFiles  map[string]snapshot.File
	oldFiles  map[string]snapshot.File
	parsedNew map[string][]patch.File
	parsedOld map[string][]patch.File
}

func newAnchorValidator(snap *snapshot.Snapshot, parsed []patch.File) *anchorValidator {
	v := &anchorValidator{
		newFiles:  make(map[string]snapshot.File, len(snap.Files)),
		oldFiles:  make(map[string]snapshot.File, len(snap.Files)),
		parsedNew: make(map[string][]patch.File, len(parsed)),
		parsedOld: make(map[string][]patch.File, len(parsed)),
	}
	for _, file := range snap.Files {
		if file.Status != snapshot.FileDeleted {
			v.newFiles[file.Path] = file
		}
		if oldPath, ok := oldSidePath(file); ok {
			v.oldFiles[oldPath] = file
		}
	}
	for _, file := range parsed {
		if file.Path != "" {
			v.parsedNew[file.Path] = append(v.parsedNew[file.Path], file)
		}
		if file.OldPath != "" {
			v.parsedOld[file.OldPath] = append(v.parsedOld[file.OldPath], file)
		}
	}
	return v
}

func oldSidePath(file snapshot.File) (string, bool) {
	switch file.Status {
	case snapshot.FileAdded:
		return "", false
	case snapshot.FileRenamed, snapshot.FileCopied:
		if file.OldPath != "" {
			return file.OldPath, true
		}
		return file.Path, true
	default:
		return file.Path, true
	}
}

func (v *anchorValidator) valid(anchor review.Evidence) bool {
	if strings.TrimSpace(anchor.Path) == "" || anchor.StartLine < 1 || anchor.EndLine < anchor.StartLine {
		return false
	}
	switch anchor.Side {
	case review.SideNew:
		file, ok := v.newFiles[anchor.Path]
		if !ok || file.Skipped || file.Binary {
			return false
		}
		for _, candidate := range v.parsedNew[anchor.Path] {
			if candidate.HasNewRange(anchor.StartLine, anchor.EndLine) {
				return true
			}
		}
	case review.SideOld:
		file, ok := v.oldFiles[anchor.Path]
		if !ok || file.Skipped || file.Binary {
			return false
		}
		for _, candidate := range v.parsedOld[anchor.Path] {
			if candidate.HasOldRange(anchor.StartLine, anchor.EndLine) {
				return true
			}
		}
	}
	return false
}

type fileCheckOutput struct {
	findings []review.Finding
	issues   []string
}

func isGeneratedBundlePath(filePath string) bool {
	lower := strings.ToLower(strings.ReplaceAll(filePath, "\\", "/"))
	if strings.Contains(lower, "/dist/") || strings.HasPrefix(lower, "dist/") ||
		strings.Contains(lower, "/build/assets/") || strings.Contains(lower, "/node_modules/") {
		return true
	}
	return strings.HasSuffix(lower, ".min.js") || strings.HasSuffix(lower, ".min.css") ||
		strings.HasSuffix(lower, ".bundle.js") || strings.HasSuffix(lower, ".js.map")
}

func isTestFixturePath(filePath string) bool {
	lower := strings.ToLower(strings.ReplaceAll(filePath, "\\", "/"))
	return strings.HasSuffix(lower, "_test.go") ||
		strings.Contains(lower, ".test.") ||
		strings.Contains(lower, ".spec.") ||
		strings.Contains(lower, "/testdata/") ||
		strings.HasPrefix(lower, "testdata/") ||
		strings.Contains(lower, "/__tests__/")
}

func analyzeSingleFile(file patch.File, validator *anchorValidator, cache *changestack.GoParseCache) fileCheckOutput {
	var out fileCheckOutput
	if file.Path == "" || isGeneratedBundlePath(file.Path) {
		return out
	}
	isTestFile := isTestFixturePath(file.Path)
	for _, line := range file.Added {
		checks := deterministicLineChecks(line.Text)
		for _, check := range checks {
			// Avoid noisy heuristic secret warnings on synthetic test fixtures
			// while still catching high-confidence provider/PEM credentials.
			if isTestFile && check.category == "secret" && strings.Contains(check.message, "Hardcoded session, JWT, or signing secret") {
				continue
			}
			anchor := review.Evidence{
				Path:      file.Path,
				Side:      review.SideNew,
				StartLine: line.Number,
				EndLine:   line.Number,
			}
			if !validator.valid(anchor) {
				out.issues = appendReason(out.issues, "local check evidence could not be anchored in the snapshot")
				continue
			}
			finding := review.Finding{
				Severity: check.severity,
				Category: check.category,
				Message:  check.message,
				Evidence: []review.Evidence{anchor},
			}
			finding.ID = findingID("local_", finding)
			out.findings = append(out.findings, finding)
		}
	}

	// File-aware and Go AST analyzers anchored strictly to added lines.
	extra := append(goASTFindings(file, cache), filePatchFindings(file)...)
	for _, cand := range extra {
		anchor := review.Evidence{
			Path:      file.Path,
			Side:      review.SideNew,
			StartLine: cand.line,
			EndLine:   cand.line,
		}
		if !validator.valid(anchor) {
			continue
		}
		finding := review.Finding{
			Severity: cand.severity,
			Category: cand.category,
			Message:  cand.message,
			Evidence: []review.Evidence{anchor},
		}
		finding.ID = findingID("local_", finding)
		out.findings = append(out.findings, finding)
	}
	return out
}

func deterministicFindings(parsed []patch.File, validator *anchorValidator, cache *changestack.GoParseCache) ([]review.Finding, []string) {
	perFile := make([]fileCheckOutput, len(parsed))
	workers := runtime.GOMAXPROCS(0)
	if len(parsed) >= 8 && workers > 1 {
		if workers > len(parsed) {
			workers = len(parsed)
		}
		ch := make(chan int, len(parsed))
		for i := range parsed {
			ch <- i
		}
		close(ch)
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for i := range ch {
					perFile[i] = analyzeSingleFile(parsed[i], validator, cache)
				}
			}()
		}
		wg.Wait()
	} else {
		for i := range parsed {
			perFile[i] = analyzeSingleFile(parsed[i], validator, cache)
		}
	}

	findings := make([]review.Finding, 0)
	var issues []string
	seen := map[string]struct{}{}
	for i := range perFile {
		for _, issue := range perFile[i].issues {
			issues = appendReason(issues, issue)
		}
		for _, finding := range perFile[i].findings {
			signature := findingSignature(finding)
			if _, duplicate := seen[signature]; duplicate {
				continue
			}
			seen[signature] = struct{}{}
			findings = append(findings, finding)
		}
	}
	sortFindings(findings)
	return findings, issues
}

type lineCheck struct {
	severity review.Severity
	category string
	message  string
}

func deterministicLineChecks(text string) []lineCheck {
	var checks []lineCheck
	for _, spec := range builtinAnalyzerRegistry {
		if msg := spec.detect(text); msg != "" {
			checks = append(checks, lineCheck{
				severity: spec.Severity,
				category: spec.Category,
				message:  msg,
			})
		}
	}
	return checks
}

func hasConflictMarker(text string) bool {
	if len(text) < 7 {
		return false
	}
	switch text[0] {
	case '<', '|', '>':
	default:
		return false
	}
	for _, marker := range []string{"<<<<<<<", "|||||||", ">>>>>>>"} {
		if strings.HasPrefix(text, marker) && (len(text) == len(marker) || text[len(marker)] == ' ') {
			return true
		}
	}
	return false
}

func detectCredential(text string) string {
	if strings.Contains(text, "-----BEGIN ") && strings.Contains(text, "PRIVATE KEY-----") {
		return "Private key material was added."
	}
	for _, pattern := range credentialPatterns {
		if !strings.Contains(text, pattern.hintA) && (pattern.hintB == "" || !strings.Contains(text, pattern.hintB)) {
			continue
		}
		if pattern.re.MatchString(text) {
			return "Possible " + pattern.name + " credential was added."
		}
	}
	return ""
}
