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
	reHardcodedSecret = regexp.MustCompile(`(?i)\b(?:jwt|session|secret|signing|hmac|encryption)[a-z0-9_.-]*\s*(?::=|:|=|:)\s*["']([A-Za-z0-9_+/=-]{8,})["']`)
)

func detectHardcodedSessionSecret(text string) string {
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "--") ||
		strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "/*") {
		return ""
	}
	if !containsASCIIFold(text, "secret") && !containsASCIIFold(text, "session") &&
		!containsASCIIFold(text, "jwt") && !containsASCIIFold(text, "signing") &&
		!containsASCIIFold(text, "hmac") && !containsASCIIFold(text, "encryption") {
		return ""
	}
	m := reHardcodedSecret.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	value := strings.ToLower(m[1])
	for _, placeholder := range []string{"placeholder", "changeme", "change-me", "example", "dummy", "redacted", "your-", "replace", "xxxx", "<", "${"} {
		if strings.Contains(value, placeholder) {
			return ""
		}
	}
	return "Hardcoded session, JWT, or signing secret literal was added; load it from environment or secret storage."
}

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
			if strings.Contains(text, "glpat-") && reGitLabPAT.MatchString(text) {
				return "Possible GitLab personal access token was added."
			}
			if strings.Contains(text, "npm_") && reNpmToken.MatchString(text) {
				return "Possible npm access token was added."
			}
			if strings.Contains(text, "pypi-AgEI") && rePyPIToken.MatchString(text) {
				return "Possible PyPI API token was added."
			}
			if strings.Contains(text, "://") && strings.Contains(text, "@") {
				if m := reURLWithCreds.FindStringSubmatch(text); m != nil && !isLoopbackOrPlaceholderHost(m[2], m[1]) {
					return "URL with embedded credentials was added on a non-loopback host."
				}
				if m := rePGURLWithCreds.FindStringSubmatch(text); m != nil && !isLoopbackOrPlaceholderHost(m[2], m[1]) {
					return "Postgres connection URL with embedded credentials was added on a non-loopback host."
				}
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
			if strings.Contains(text, "InsecureSkipVerify") && reInsecureSkipTLS.MatchString(text) {
				return "TLS verification is disabled via InsecureSkipVerify: true."
			}
			if strings.Contains(text, "rejectUnauthorized") && reRejectUnauth.MatchString(text) {
				return "TLS verification is disabled via rejectUnauthorized: false."
			}
			if strings.Contains(text, "verify") && rePyVerifyFalse.MatchString(text) {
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
			if strings.Contains(text, "dangerouslySetInnerHTML") && reDangerHTML.MatchString(text) {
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
			if strings.Contains(text, "777") && reChmod777.MatchString(text) {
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
			if strings.Contains(text, "debugger") && reJSDebugger.MatchString(text) {
				return "Debugger statement was left in added code."
			}
			if (strings.Contains(text, "pdb.set_trace") || strings.Contains(text, "breakpoint")) && rePyBreakpoint.MatchString(text) {
				return "Python debugger breakpoint was left in added code."
			}
			return ""
		},
	},
	{
		ID:          "builtin.secret.hardcoded-session",
		Category:    "secret",
		Severity:    review.SeverityError,
		Title:       "Hardcoded session or signing secret",
		Description: "Flags hardcoded JWT, session, HMAC, or signing secret literals assigned in source or configuration, ignoring obvious placeholders.",
		detect:      detectHardcodedSessionSecret,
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
		ID:          "builtin.py.requests-timeout",
		Category:    "reliability",
		Severity:    review.SeverityWarning,
		Scope:       "python",
		Title:       "Python requests call missing timeout",
		Description: "Flags single-line requests HTTP calls that omit an explicit timeout.",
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
	{
		ID:          "builtin.go.default-client",
		Category:    "reliability",
		Severity:    review.SeverityWarning,
		Scope:       "go-ast",
		Title:       "Go default HTTP client without timeout",
		Description: "Flags http.DefaultClient and package-level http.Get/Post/Head calls outside test files because they have no timeout.",
	},
	{
		ID:          "builtin.go.template-html",
		Category:    "security",
		Severity:    review.SeverityWarning,
		Scope:       "go-ast",
		Title:       "Go html/template unescaped conversion",
		Description: "Flags template.HTML and template.JS conversions outside test files that bypass contextual escaping.",
	},
	{
		ID:          "builtin.go.defer-close-write",
		Category:    "correctness",
		Severity:    review.SeverityWarning,
		Scope:       "go-ast",
		Title:       "Go deferred Close on write path",
		Description: "Flags defer f.Close() on files opened with os.Create/CreateTemp when the Close error is never checked.",
	},
	{
		ID:          "builtin.py.eval-exec",
		Category:    "security",
		Severity:    review.SeverityError,
		Scope:       "python",
		Title:       "Python eval/exec code execution",
		Description: "Flags built-in eval() and exec() calls in added Python code outside comments.",
	},
	{
		ID:          "builtin.py.tarfile-extractall",
		Category:    "security",
		Severity:    review.SeverityError,
		Scope:       "python",
		Title:       "Python archive extractall path traversal",
		Description: "Flags Python extractall() calls that can write archive members outside the destination directory.",
	},
	{
		ID:          "builtin.sql.add-column-not-null",
		Category:    "database",
		Severity:    review.SeverityWarning,
		Scope:       "sql",
		Title:       "SQL ADD COLUMN NOT NULL without default",
		Description: "Flags single-line ALTER TABLE ADD COLUMN NOT NULL statements missing a DEFAULT in migration up sections.",
	},
	{
		ID:          "builtin.docker.env-secret",
		Category:    "secret",
		Severity:    review.SeverityError,
		Scope:       "dockerfile",
		Title:       "Dockerfile literal secret ARG or ENV",
		Description: "Flags Dockerfile ENV/ARG secret or token names assigned non-placeholder literal values.",
	},
	{
		ID:          "builtin.docker.add-remote",
		Category:    "security",
		Severity:    review.SeverityWarning,
		Scope:       "dockerfile",
		Title:       "Dockerfile ADD from remote URL",
		Description: "Flags ADD http:// or https:// instructions that fetch remote content without checksum verification.",
	},
	{
		ID:          "builtin.gha.pull-request-target-checkout",
		Category:    "security",
		Severity:    review.SeverityError,
		Scope:       "workflow",
		Title:       "GitHub Actions pull_request_target PR checkout",
		Description: "Flags workflows triggered by pull_request_target that check out the untrusted pull request head ref.",
	},
	{
		ID:          "builtin.k8s.host-namespace",
		Category:    "security",
		Severity:    review.SeverityWarning,
		Scope:       "k8s",
		Title:       "Kubernetes host namespace enabled",
		Description: "Flags hostNetwork, hostPID, or hostIPC set to true in non-workflow YAML manifests.",
	},
	{
		ID:          "builtin.k8s.host-path",
		Category:    "security",
		Severity:    review.SeverityWarning,
		Scope:       "k8s",
		Title:       "Kubernetes hostPath volume",
		Description: "Flags hostPath volume mounts in non-workflow YAML manifests.",
	},
	{
		ID:          "builtin.js.postmessage-wildcard",
		Category:    "security",
		Severity:    review.SeverityWarning,
		Scope:       "js-ts",
		Title:       "JS/TS postMessage wildcard target origin",
		Description: `Flags postMessage calls with a wildcard "*" targetOrigin that leak messages to any frame origin.`,
	},
	{
		ID:          "builtin.js.weak-hash",
		Category:    "security",
		Severity:    review.SeverityWarning,
		Scope:       "js-ts",
		Title:       "JS/TS weak hash algorithm",
		Description: `Flags crypto createHash("md5") and createHash("sha1") calls that use broken hash algorithms.`,
	},
	{
		ID:          "builtin.rust.shell-command",
		Category:    "security",
		Severity:    review.SeverityWarning,
		Scope:       "rust",
		Title:       "Rust shell command invocation",
		Description: `Flags std::process::Command::new("sh"/"bash") shell invocations outside test files.`,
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
