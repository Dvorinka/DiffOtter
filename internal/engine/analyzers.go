package engine

import (
	"regexp"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

// AnalyzerSpec describes one built-in deterministic check exposed by DiffOtter.
type AnalyzerSpec struct {
	ID          string          `json:"id"`
	Category    string          `json:"category"`
	Severity    review.Severity `json:"severity"`
	Scope       string          `json:"scope"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	detect      func(text string) string
}

var (
	reGitLabPAT       = regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`)
	reNpmToken        = regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`)
	rePyPIToken       = regexp.MustCompile(`\bpypi-AgEIcHlwaS5vcmc[A-Za-z0-9_-]{20,}\b`)
	reURLWithCreds    = regexp.MustCompile(`https?://[^:\s/]+:([^@\s/]{8,})@([^\s/:?#]+)`)
	rePGURLWithCreds  = regexp.MustCompile(`postgres(?:ql)?://[^:\s/]+:([^@\s/]{8,})@([^\s/:?#]+)`)
	reInsecureSkipTLS = regexp.MustCompile(`\bInsecureSkipVerify\s*:\s*true\b`)
	reRejectUnauth    = regexp.MustCompile(`\brejectUnauthorized\s*:\s*false\b`)
	rePyVerifyFalse   = regexp.MustCompile(`\bverify\s*=\s*False\b`)
	reDangerHTML      = regexp.MustCompile(`\bdangerouslySetInnerHTML\b`)
	reChmod777        = regexp.MustCompile(`\b(?:0o?777)\b`)
	reJSDebugger      = regexp.MustCompile(`^\s*debugger\s*;?\s*$`)
	rePyBreakpoint    = regexp.MustCompile(`\b(?:pdb\.set_trace|breakpoint)\s*\(\s*\)`)
)

func isLoopbackOrPlaceholderHost(host, password string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" || h == "127.0.0.1" || strings.HasSuffix(h, ".example") || strings.HasSuffix(h, ".invalid") || h == "example.com" {
		return true
	}
	p := strings.ToLower(strings.TrimSpace(password))
	for _, placeholder := range []string{"password", "changeme", "placeholder", "example", "redacted", "<", "${"} {
		if strings.Contains(p, placeholder) {
			return true
		}
	}
	return false
}

var builtinAnalyzerRegistry = []AnalyzerSpec{
	{
		ID:          "builtin.merge-conflict",
		Category:    "merge-conflict",
		Severity:    review.SeverityError,
		Title:       "Merge conflict marker",
		Description: "Detects unresolved Git conflict markers (<<<<<<<, |||||||, >>>>>>>) on added lines.",
		detect: func(text string) string {
			if hasConflictMarker(text) {
				return "A merge conflict marker is present in added code."
			}
			return ""
		},
	},
	{
		ID:          "builtin.secret.core",
		Category:    "secret",
		Severity:    review.SeverityError,
		Title:       "Credential literal or private key",
		Description: "Detects private-key PEM headers and high-confidence GitHub, AWS, Google, Slack, Stripe, and generic sk- API key literals on added lines.",
		detect:      detectCredential,
	},
	{
		ID:          "builtin.secret.extended",
		Category:    "secret",
		Severity:    review.SeverityError,
		Title:       "Extended package/VCS tokens and URL credentials",
		Description: "Detects GitLab PATs, npm tokens, PyPI tokens, HTTP(S) URLs, and Postgres URLs with embedded non-placeholder passwords on non-loopback hosts.",
		detect: func(text string) string {
			switch {
			case reGitLabPAT.MatchString(text):
				return "Possible GitLab personal access token was added."
			case reNpmToken.MatchString(text):
				return "Possible npm access token was added."
			case rePyPIToken.MatchString(text):
				return "Possible PyPI API token was added."
			}
			if m := reURLWithCreds.FindStringSubmatch(text); m != nil && !isLoopbackOrPlaceholderHost(m[2], m[1]) {
				return "URL with embedded credentials was added on a non-loopback host."
			}
			if m := rePGURLWithCreds.FindStringSubmatch(text); m != nil && !isLoopbackOrPlaceholderHost(m[2], m[1]) {
				return "Postgres connection URL with embedded credentials was added on a non-loopback host."
			}
			return ""
		},
	},
	{
		ID:          "builtin.security.tls-bypass",
		Category:    "security",
		Severity:    review.SeverityWarning,
		Title:       "TLS certificate verification disabled",
		Description: "Flags InsecureSkipVerify: true (Go), rejectUnauthorized: false (Node), and verify=False (Python requests).",
		detect: func(text string) string {
			switch {
			case reInsecureSkipTLS.MatchString(text):
				return "TLS verification is disabled via InsecureSkipVerify: true."
			case reRejectUnauth.MatchString(text):
				return "TLS verification is disabled via rejectUnauthorized: false."
			case rePyVerifyFalse.MatchString(text):
				return "TLS verification may be disabled via verify=False."
			}
			return ""
		},
	},
	{
		ID:          "builtin.security.dangerous-html",
		Category:    "security",
		Severity:    review.SeverityWarning,
		Title:       "Raw HTML injection sink",
		Description: "Flags React dangerouslySetInnerHTML usage so reviewers confirm sanitization.",
		detect: func(text string) string {
			if reDangerHTML.MatchString(text) {
				return "Raw HTML sink dangerouslySetInnerHTML was added; confirm input sanitization."
			}
			return ""
		},
	},
	{
		ID:          "builtin.security.world-writable",
		Category:    "security",
		Severity:    review.SeverityWarning,
		Title:       "World-writable file permission",
		Description: "Flags 0777 or 0o777 permission literals in added code.",
		detect: func(text string) string {
			if reChmod777.MatchString(text) {
				return "World-writable permission literal (0777) was added."
			}
			return ""
		},
	},
	{
		ID:          "builtin.debug-leftover",
		Category:    "debug-leftover",
		Severity:    review.SeverityWarning,
		Title:       "Debugger breakpoint leftover",
		Description: "Flags standalone debugger; (JS/TS) and pdb.set_trace() / breakpoint() (Python) statements.",
		detect: func(text string) string {
			switch {
			case reJSDebugger.MatchString(text):
				return "Debugger statement was left in added code."
			case rePyBreakpoint.MatchString(text):
				return "Python debugger breakpoint was left in added code."
			}
			return ""
		},
	},
}

var extendedAnalyzerSpecs = []AnalyzerSpec{
	{
		ID:          "builtin.go.defer-in-loop",
		Category:    "correctness",
		Severity:    review.SeverityWarning,
		Scope:       "go-ast",
		Title:       "Go defer inside loop",
		Description: "Uses Go AST parsing to flag defer statements inside for/range loops (ignoring closures).",
	},
	{
		ID:          "builtin.go.sql-concat",
		Category:    "security",
		Severity:    review.SeverityError,
		Scope:       "go-ast",
		Title:       "Go dynamic SQL query construction",
		Description: "Uses Go AST parsing to flag Query/Exec calls built via string concatenation or fmt.Sprintf.",
	},
	{
		ID:          "builtin.go.http-no-timeout",
		Category:    "reliability",
		Severity:    review.SeverityWarning,
		Scope:       "go-ast",
		Title:       "Go HTTP client or server missing timeout",
		Description: "Flags http.Client{} without Timeout and http.ListenAndServe calls outside test files.",
	},
	{
		ID:          "builtin.go.empty-error-branch",
		Category:    "correctness",
		Severity:    review.SeverityWarning,
		Scope:       "go-ast",
		Title:       "Go empty error branch",
		Description: "Flags empty `if err != nil {}` blocks that swallow errors silently.",
	},
	{
		ID:          "builtin.gha.unpinned-action",
		Category:    "supply-chain",
		Severity:    review.SeverityWarning,
		Scope:       "workflow",
		Title:       "Unpinned GitHub Action",
		Description: "Flags uses: references pointing at mutable branches or tags (@main, @master, @latest, @HEAD).",
	},
	{
		ID:          "builtin.gha.script-injection",
		Category:    "security",
		Severity:    review.SeverityError,
		Scope:       "workflow",
		Title:       "GitHub Actions expression injection",
		Description: "Flags untrusted PR/issue/comment event expressions interpolated directly inside workflows.",
	},
	{
		ID:          "builtin.docker.security",
		Category:    "security",
		Severity:    review.SeverityWarning,
		Scope:       "dockerfile",
		Title:       "Dockerfile hardening check",
		Description: "Flags :latest base images, USER root, and curl/wget piped directly into sh/bash.",
	},
	{
		ID:          "builtin.sql.destructive-migration",
		Category:    "database",
		Severity:    review.SeverityWarning,
		Scope:       "sql",
		Title:       "Destructive SQL migration statement",
		Description: "Flags DROP TABLE without IF EXISTS, TRUNCATE, and unscoped DELETE/UPDATE in up migrations.",
	},
	{
		ID:          "builtin.js.code-injection",
		Category:    "security",
		Severity:    review.SeverityError,
		Scope:       "js-ts",
		Title:       "JS/TS code or HTML injection sink",
		Description: "Flags eval(), new Function(), direct innerHTML assignment, and interpolated exec() templates.",
	},
	{
		ID:          "builtin.go.context-background",
		Category:    "correctness",
		Severity:    review.SeverityWarning,
		Scope:       "go-ast",
		Title:       "Go context.Background() inside request handler",
		Description: "Flags context.Background() or context.TODO() inside functions that already accept a context.Context parameter.",
	},
	{
		ID:          "builtin.go.time-after-loop",
		Category:    "reliability",
		Severity:    review.SeverityWarning,
		Scope:       "go-ast",
		Title:       "Go time.After() inside loop",
		Description: "Flags time.After calls inside for/range loops, which retain timers until they fire.",
	},
	{
		ID:          "builtin.go.unchecked-rows-err",
		Category:    "correctness",
		Severity:    review.SeverityWarning,
		Scope:       "go-ast",
		Title:       "Go SQL rows iteration missing rows.Err()",
		Description: "Flags `for rows.Next()` loops in functions that never inspect `rows.Err()`.",
	},
	{
		ID:          "builtin.py.security",
		Category:    "security",
		Severity:    review.SeverityError,
		Scope:       "python",
		Title:       "Python command, YAML, or pickle execution sink",
		Description: "Flags subprocess shell=True, unsafe yaml.load(), and pickle.load()/loads() calls.",
	},
	{
		ID:          "builtin.py.bare-except",
		Category:    "correctness",
		Severity:    review.SeverityWarning,
		Scope:       "python",
		Title:       "Python bare except block",
		Description: "Flags bare `except:` clauses that catch KeyboardInterrupt and SystemExit silently.",
	},
	{
		ID:          "builtin.http.cors-wildcard-creds",
		Category:    "security",
		Severity:    review.SeverityError,
		Scope:       "line",
		Title:       "CORS wildcard origin with credentials",
		Description: "Flags Access-Control-Allow-Origin: * combined with Access-Control-Allow-Credentials: true in the same hunk.",
	},
	{
		ID:          "builtin.go.tls-min-version",
		Category:    "security",
		Severity:    review.SeverityWarning,
		Scope:       "go-ast",
		Title:       "Go weak TLS MinVersion",
		Description: "Flags tls.VersionSSL30, tls.VersionTLS10, and tls.VersionTLS11 outside test files.",
	},
	{
		ID:          "builtin.go.exec-shell-concat",
		Category:    "security",
		Severity:    review.SeverityError,
		Scope:       "go-ast",
		Title:       "Go exec shell command concatenation",
		Description: "Flags exec.Command/CommandContext invoking sh/bash -c with string concatenation or fmt.Sprintf.",
	},
	{
		ID:          "builtin.js.sql-template",
		Category:    "security",
		Severity:    review.SeverityError,
		Scope:       "js-ts",
		Title:       "JS/TS SQL template interpolation",
		Description: "Flags SQL queries constructed via template literals with ${...} interpolation.",
	},
	{
		ID:          "builtin.rust.sql-format",
		Category:    "security",
		Severity:    review.SeverityError,
		Scope:       "rust",
		Title:       "Rust SQL format! interpolation",
		Description: "Flags SQL queries constructed with format!(...) interpolation outside test files.",
	},
	{
		ID:          "builtin.k8s.privileged-container",
		Category:    "security",
		Severity:    review.SeverityWarning,
		Scope:       "k8s",
		Title:       "Kubernetes privileged container setting",
		Description: "Flags privileged: true and allowPrivilegeEscalation: true in non-workflow YAML files.",
	},
	{
		ID:          "builtin.gha.write-all-perms",
		Category:    "security",
		Severity:    review.SeverityError,
		Scope:       "workflow",
		Title:       "GitHub Actions write-all permissions",
		Description: "Flags permissions: write-all in workflow YAML files instead of least-privilege scopes.",
	},
}

// BuiltinAnalyzers returns metadata for all native deterministic checks.
func BuiltinAnalyzers() []AnalyzerSpec {
	out := make([]AnalyzerSpec, 0, len(builtinAnalyzerRegistry)+len(extendedAnalyzerSpecs))
	for _, spec := range builtinAnalyzerRegistry {
		out = append(out, AnalyzerSpec{
			ID:          spec.ID,
			Category:    spec.Category,
			Severity:    spec.Severity,
			Scope:       "line",
			Title:       spec.Title,
			Description: spec.Description,
		})
	}
	out = append(out, extendedAnalyzerSpecs...)
	return out
}
