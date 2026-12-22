package engine

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

var (
	reGHAUnpinned       = regexp.MustCompile(`^\s*(?:-\s*)?uses:\s*[^@\s]+@(?:main|master|latest|HEAD)\b`)
	reGHAScriptInject   = regexp.MustCompile(`\$\{\{\s*(?:github\.event\.pull_request\.(?:title|body)|github\.event\.issue\.(?:title|body)|github\.event\.comment\.body|github\.head_ref)\s*\}\}`)
	reGHAWriteAll       = regexp.MustCompile(`(?i)^\s*permissions\s*:\s*write-all\b`)
	reDockerLatest      = regexp.MustCompile(`(?i)^\s*FROM\s+[^\s]+:latest(?:\s|$)`)
	reDockerUserRoot    = regexp.MustCompile(`(?i)^\s*USER\s+(?:root|0)(?:\s|$)`)
	reDockerCurlPipe    = regexp.MustCompile(`(?i)\b(?:curl|wget)\b[^|]*\|\s*(?:sh|bash)\b`)
	reSQLDropAny        = regexp.MustCompile(`(?i)^\s*DROP\s+TABLE\b`)
	reSQLDropSafe       = regexp.MustCompile(`(?i)^\s*DROP\s+TABLE\s+IF\s+EXISTS\b`)
	reSQLTruncate       = regexp.MustCompile(`(?i)^\s*TRUNCATE\s+(?:TABLE\s+)?[A-Za-z0-9_."]+`)
	reSQLDelete         = regexp.MustCompile(`(?i)^\s*DELETE\s+FROM\s+[A-Za-z0-9_."]+`)
	reSQLUpdate         = regexp.MustCompile(`(?i)^\s*UPDATE\s+[A-Za-z0-9_."]+\s+SET\b`)
	reSQLWhere          = regexp.MustCompile(`(?i)\bWHERE\b`)
	reJSEval            = regexp.MustCompile(`\beval\s*\(`)
	reJSNewFunction     = regexp.MustCompile(`\bnew\s+Function\s*\(`)
	reJSInnerHTML       = regexp.MustCompile(`\.innerHTML\s*=`)
	reJSChildExec       = regexp.MustCompile("\\bexec\\s*\\(\\s*`[^`]*\\$\\{")
	reJSSQLTemplate     = regexp.MustCompile("(?i)\\b(?:SELECT|INSERT\\s+INTO|UPDATE|DELETE\\s+FROM)\\b[^`]*\\$\\{")
	reRustSQLFormat     = regexp.MustCompile(`(?i)\bformat!\s*\(\s*"[^"]*\b(?:SELECT|INSERT\s+INTO|UPDATE|DELETE\s+FROM)\b[^"]*\{[^}]*\}`)
	reK8sPrivileged     = regexp.MustCompile(`^\s*(?:privileged|allowPrivilegeEscalation)\s*:\s*true\b`)
	rePySubprocessShell = regexp.MustCompile(`\bsubprocess\.[A-Za-z_]+\([^)]*\bshell\s*=\s*True\b`)
	rePyYAMLLoad        = regexp.MustCompile(`\byaml\.load\s*\(`)
	rePyYAMLSafeLoader  = regexp.MustCompile(`\b(?:SafeLoader|CSafeLoader)\b`)
	rePyPickle          = regexp.MustCompile(`\bpickle\.loads?\s*\(`)
	rePyBareExcept      = regexp.MustCompile(`^\s*except\s*:\s*(?:#.*)?$`)
	reCORSWildcard      = regexp.MustCompile(`(?i)access-control-allow-origin['"\s:=,]+\*`)
	reCORSCredsTrue     = regexp.MustCompile(`(?i)access-control-allow-credentials['"\s:=,]+true`)
)

func filePatchFindings(file patch.File) []astCandidate {
	if file.Path == "" || len(file.Added) == 0 {
		return nil
	}
	lowerPath := strings.ToLower(file.Path)
	base := filepath.Base(lowerPath)
	ext := filepath.Ext(lowerPath)
	var out []astCandidate

	switch {
	case strings.Contains(lowerPath, ".github/workflows/") && (ext == ".yml" || ext == ".yaml"):
		for _, line := range file.Added {
			if reGHAUnpinned.MatchString(line.Text) {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityWarning,
					category: "supply-chain",
					message:  "GitHub Action is pinned to a mutable branch or tag; pin to a full commit SHA.",
				})
			}
			if reGHAScriptInject.MatchString(line.Text) {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  "Untrusted GitHub event expression interpolated directly; pass via an environment variable.",
				})
			}
			if reGHAWriteAll.MatchString(line.Text) {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  "Workflow grants permissions: write-all; restrict to least-privilege explicit scopes.",
				})
			}
		}
	case !strings.Contains(lowerPath, ".github/workflows/") && (ext == ".yml" || ext == ".yaml"):
		for _, line := range file.Added {
			trimmed := strings.TrimSpace(line.Text)
			if strings.HasPrefix(trimmed, "#") {
				continue
			}
			if reK8sPrivileged.MatchString(line.Text) {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityWarning,
					category: "security",
					message:  "Container manifest enables privileged or allowPrivilegeEscalation; drop unnecessary privileges.",
				})
			}
		}
	case base == "dockerfile" || strings.HasPrefix(base, "dockerfile.") || strings.HasSuffix(base, ".dockerfile"):
		for _, line := range file.Added {
			switch {
			case reDockerLatest.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityWarning,
					category: "security",
					message:  "Dockerfile base image uses mutable :latest tag; pin a specific version or digest.",
				})
			case reDockerUserRoot.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityWarning,
					category: "security",
					message:  "Container switches to USER root; prefer a dedicated non-root user.",
				})
			case reDockerCurlPipe.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityWarning,
					category: "security",
					message:  "Remote script piped directly into a shell; download and verify checksum before running.",
				})
			}
		}
	case ext == ".sql":
		// Skip goose Down sections so reversible teardown statements do not
		// trigger false-positive migration warnings.
		inDown := false
		for _, hunk := range file.Hunks {
			for _, hl := range hunk.Lines {
				trimmed := strings.TrimSpace(hl.Text)
				if strings.HasPrefix(trimmed, "-- +goose Down") {
					inDown = true
					continue
				}
				if strings.HasPrefix(trimmed, "-- +goose Up") {
					inDown = false
					continue
				}
				if inDown || hl.Kind != "add" || hl.NewLine <= 0 {
					continue
				}
				if strings.HasPrefix(trimmed, "--") {
					continue
				}
				switch {
				case reSQLDropAny.MatchString(trimmed) && !reSQLDropSafe.MatchString(trimmed):
					out = append(out, astCandidate{
						line:     hl.NewLine,
						severity: review.SeverityWarning,
						category: "database",
						message:  "DROP TABLE without IF EXISTS in migration up section.",
					})
				case reSQLTruncate.MatchString(trimmed):
					out = append(out, astCandidate{
						line:     hl.NewLine,
						severity: review.SeverityWarning,
						category: "database",
						message:  "TRUNCATE in migration permanently removes all table rows.",
					})
				case (reSQLDelete.MatchString(trimmed) || reSQLUpdate.MatchString(trimmed)) && !reSQLWhere.MatchString(trimmed):
					out = append(out, astCandidate{
						line:     hl.NewLine,
						severity: review.SeverityWarning,
						category: "database",
						message:  "DELETE/UPDATE statement lacks a WHERE clause on this line; verify row scoping.",
					})
				}
			}
		}
	case ext == ".js" || ext == ".jsx" || ext == ".ts" || ext == ".tsx" || ext == ".mjs" || ext == ".cjs":
		for _, line := range file.Added {
			trimmed := strings.TrimSpace(line.Text)
			if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") {
				continue
			}
			switch {
			case reJSEval.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  "Dynamic eval() execution sink was added.",
				})
			case reJSNewFunction.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  "Dynamic new Function() execution sink was added.",
				})
			case reJSInnerHTML.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  "Direct innerHTML assignment introduces XSS risk; prefer textContent or sanitized rendering.",
				})
			case reJSChildExec.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  "Shell exec() called with template interpolation; pass argument arrays instead.",
				})
			case strings.Contains(line.Text, "`") && reJSSQLTemplate.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  "SQL query constructed with template literal interpolation; use parameterized queries.",
				})
			}
		}
	case ext == ".rs" && !strings.HasSuffix(lowerPath, "_test.rs"):
		for _, line := range file.Added {
			trimmed := strings.TrimSpace(line.Text)
			if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") {
				continue
			}
			if reRustSQLFormat.MatchString(line.Text) {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  "SQL query built with format! interpolation; use bound query parameters instead.",
				})
			}
		}
	case ext == ".py":
		for _, line := range file.Added {
			trimmed := strings.TrimSpace(line.Text)
			if strings.HasPrefix(trimmed, "#") {
				continue
			}
			switch {
			case rePySubprocessShell.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  "Python subprocess invoked with shell=True; pass an argument list instead.",
				})
			case rePyYAMLLoad.MatchString(line.Text) && !rePyYAMLSafeLoader.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  "Unsafe yaml.load() without SafeLoader; use yaml.safe_load() instead.",
				})
			case rePyPickle.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  "pickle.load()/loads() deserializes arbitrary Python objects; use JSON or a safe schema.",
				})
			case rePyBareExcept.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityWarning,
					category: "correctness",
					message:  "Bare `except:` catches KeyboardInterrupt and SystemExit; catch a specific exception type.",
				})
			}
		}
	}

	// Cross-line hunk check: CORS wildcard origin combined with credentials.
	for _, hunk := range file.Hunks {
		hasCreds := false
		wildcardLine := 0
		for _, hl := range hunk.Lines {
			if hl.Kind == "delete" {
				continue
			}
			if reCORSCredsTrue.MatchString(hl.Text) {
				hasCreds = true
			}
			if hl.Kind == "add" && reCORSWildcard.MatchString(hl.Text) {
				wildcardLine = hl.NewLine
			}
		}
		if hasCreds && wildcardLine > 0 {
			out = append(out, astCandidate{
				line:     wildcardLine,
				severity: review.SeverityError,
				category: "security",
				message:  "CORS sets Access-Control-Allow-Origin to * alongside Access-Control-Allow-Credentials: true; restrict allowed origins explicitly.",
			})
		}
	}
	return out
}
