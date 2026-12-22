package engine

import (
	"regexp"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

type credentialPattern struct {
	name string
	re   *regexp.Regexp
}

var credentialPatterns = []credentialPattern{
	{
		name: "GitHub token",
		re:   regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})\b`),
	},
	{
		name: "AWS access key ID",
		re:   regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
	},
	{
		name: "Google API key",
		re:   regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	},
	{
		name: "Slack token",
		re:   regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
	},
	{
		name: "Stripe live secret key",
		re:   regexp.MustCompile(`\b(?:sk|rk)_live_[0-9A-Za-z]{16,}\b`),
	},
	{
		name: "API key",
		re:   regexp.MustCompile(`\bsk-(?:proj-|ant-)?[A-Za-z0-9_-]{20,}\b`),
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

func deterministicFindings(parsed []patch.File, validator *anchorValidator) ([]review.Finding, []string) {
	findings := make([]review.Finding, 0)
	var issues []string
	seen := map[string]struct{}{}

	for _, file := range parsed {
		if file.Path == "" {
			continue
		}
		for _, line := range file.Added {
			checks := deterministicLineChecks(line.Text)
			for _, check := range checks {
				anchor := review.Evidence{
					Path:      file.Path,
					Side:      review.SideNew,
					StartLine: line.Number,
					EndLine:   line.Number,
				}
				if !validator.valid(anchor) {
					issues = appendReason(issues, "local check evidence could not be anchored in the snapshot")
					continue
				}
				finding := review.Finding{
					Severity: check.severity,
					Category: check.category,
					Message:  check.message,
					Evidence: []review.Evidence{anchor},
				}
				finding.ID = findingID("local_", finding)
				signature := findingSignature(finding)
				if _, duplicate := seen[signature]; duplicate {
					continue
				}
				seen[signature] = struct{}{}
				findings = append(findings, finding)
			}
		}

		// File-aware and Go AST analyzers anchored strictly to added lines.
		extra := append(goASTFindings(file), filePatchFindings(file)...)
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
	checks := make([]lineCheck, 0, len(builtinAnalyzerRegistry))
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
		if pattern.re.MatchString(text) {
			return "Possible " + pattern.name + " credential was added."
		}
	}
	return ""
}
