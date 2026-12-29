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
	reGHAPRTargetRef    = regexp.MustCompile(`(?i)\bref\s*:\s*.*\bgithub\.(?:event\.pull_request\.head\.(?:sha|ref)|head_ref)\b`)
	reDockerEnvSecret   = regexp.MustCompile(`(?i)^\s*(?:ENV|ARG)\s+([A-Za-z0-9_]+)\s*(?:=|\s)\s*["']?([^\s"']+)`)
	reDockerAddRemote   = regexp.MustCompile(`(?i)^\s*ADD\s+https?://`)
	reSQLAddColumnNN    = regexp.MustCompile(`(?i)^\s*ALTER\s+TABLE\s+.*\bADD\s+COLUMN\b.*\bNOT\s+NULL\b`)
	reJSPostMessageStar = regexp.MustCompile(`\bpostMessage\s*\(.*,\s*["']\*["']\s*\)`)
	reJSWeakHash        = regexp.MustCompile(`\bcreateHash\s*\(\s*["'](md5|sha1)["']\s*\)`)
	reRustShellCommand  = regexp.MustCompile(`\bCommand::new\s*\(\s*["'](?:/bin/)?(?:sh|bash)["']\s*\)`)
	rePyEvalExec        = regexp.MustCompile(`\b(eval|exec)\s*\(`)
	rePyExtractAll      = regexp.MustCompile(`\bextractall\s*\(`)
	rePyRequestsCall    = regexp.MustCompile(`\brequests\.(?:get|post|put|patch|delete|head|options)\s*\(\s*([^()]*?)\s*\)`)
	reK8sHostNamespace  = regexp.MustCompile(`^\s*(?:hostNetwork|hostPID|hostIPC)\s*:\s*true\b`)
	reK8sHostPath       = regexp.MustCompile(`^\s*(?:-\s*)?hostPath\s*:`)
)

func pythonRequestsMissingTimeout(text string) bool {
	if !strings.Contains(text, "requests.") {
		return false
	}
	loc := rePyRequestsCall.FindStringSubmatchIndex(text)
	if loc == nil {
		return false
	}
	args := text[loc[2]:loc[3]]
	return !strings.Contains(args, "timeout") && !strings.Contains(args, "**")
}

func dockerEnvSecretLiteral(text string) string {
	if !containsASCIIFold(text, "env") && !containsASCIIFold(text, "arg") {
		return ""
	}
	m := reDockerEnvSecret.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	name := strings.ToUpper(m[1])
	if !strings.Contains(name, "SECRET") && !strings.Contains(name, "TOKEN") && !strings.Contains(name, "PASSWORD") &&
		!strings.Contains(name, "PASSWD") && !strings.Contains(name, "API_KEY") && !strings.Contains(name, "PRIVATE_KEY") {
		return ""
	}
	value := strings.ToLower(m[2])
	if len(value) < 6 {
		return ""
	}
	for _, placeholder := range []string{"$", "${", "<", "placeholder", "changeme", "change-me", "example", "dummy", "redacted", "xxx", "replace", "your"} {
		if strings.Contains(value, placeholder) {
			return ""
		}
	}
	return "Dockerfile ENV/ARG contains a literal secret value; pass it at build or run time instead."
}

func pythonEvalExecCall(text string) string {
	if !strings.Contains(text, "eval") && !strings.Contains(text, "exec") {
		return ""
	}
	if strings.HasPrefix(strings.TrimSpace(text), "def ") {
		return ""
	}
	for _, loc := range rePyEvalExec.FindAllStringSubmatchIndex(text, -1) {
		if loc[0] > 0 && text[loc[0]-1] == '.' {
			continue
		}
		name := text[loc[2]:loc[3]]
		return "Python " + name + "() executes dynamic code; replace with a safe parser or explicit dispatch."
	}
	return ""
}

// containsASCIIFold reports whether s contains lowercase ASCII needle without allocating.
func containsASCIIFold(s, needleLower string) bool {
	n := len(needleLower)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	first := needleLower[0]
	for i := 0; i <= len(s)-n; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			cj := s[i+j]
			if cj >= 'A' && cj <= 'Z' {
				cj += 'a' - 'A'
			}
			if cj != needleLower[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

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
		hasPRTarget := false
		for _, hunk := range file.Hunks {
			for _, hl := range hunk.Lines {
				if hl.Kind == "delete" {
					continue
				}
				trimmed := strings.TrimSpace(hl.Text)
				if strings.HasPrefix(trimmed, "#") {
					continue
				}
				if strings.Contains(trimmed, "pull_request_target") {
					hasPRTarget = true
				}
			}
		}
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
			if hasPRTarget && containsASCIIFold(line.Text, "ref") && strings.Contains(line.Text, "${{") && reGHAPRTargetRef.MatchString(line.Text) {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  "pull_request_target workflow checks out untrusted pull request head code; do not check out PR code with target-repository secrets.",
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
			if (strings.Contains(line.Text, "hostNetwork") || strings.Contains(line.Text, "hostPID") || strings.Contains(line.Text, "hostIPC")) && reK8sHostNamespace.MatchString(line.Text) {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityWarning,
					category: "security",
					message:  "Container manifest enables a host namespace (hostNetwork/hostPID/hostIPC); keep workloads isolated.",
				})
			}
			if strings.Contains(line.Text, "hostPath") && reK8sHostPath.MatchString(line.Text) {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityWarning,
					category: "security",
					message:  "hostPath volume mounts a host filesystem path into the pod; avoid host access.",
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
			if msg := dockerEnvSecretLiteral(line.Text); msg != "" {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "secret",
					message:  msg,
				})
			}
			if containsASCIIFold(line.Text, "add http") && reDockerAddRemote.MatchString(line.Text) {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityWarning,
					category: "security",
					message:  "Dockerfile ADD fetches a remote URL without checksum verification; use a verified COPY.",
				})
			}
		}
	case ext == ".sql":
		// Skip goose Down sections so reversible teardown statements do not
		// trigger false-positive migration warnings. For DELETE/UPDATE, look
		// ahead across the remaining lines of the same statement so multi-line
		// WHERE clauses do not emit false warnings.
		inDown := false
		for _, hunk := range file.Hunks {
			for i, hl := range hunk.Lines {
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
				case (reSQLDelete.MatchString(trimmed) || reSQLUpdate.MatchString(trimmed)) && !sqlStatementHasWhere(hunk.Lines, i):
					out = append(out, astCandidate{
						line:     hl.NewLine,
						severity: review.SeverityWarning,
						category: "database",
						message:  "DELETE/UPDATE statement lacks a WHERE clause; verify row scoping.",
					})
				case containsASCIIFold(trimmed, "add column") && containsASCIIFold(trimmed, "not null") && !containsASCIIFold(trimmed, "default") && reSQLAddColumnNN.MatchString(trimmed):
					out = append(out, astCandidate{
						line:     hl.NewLine,
						severity: review.SeverityWarning,
						category: "database",
						message:  "ALTER TABLE ADD COLUMN NOT NULL lacks a DEFAULT; existing rows make the migration fail.",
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
			case strings.Contains(line.Text, "postMessage") && reJSPostMessageStar.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityWarning,
					category: "security",
					message:  "postMessage uses a wildcard target origin; pass an explicit origin.",
				})
			case strings.Contains(line.Text, "createHash") && reJSWeakHash.MatchString(line.Text):
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityWarning,
					category: "security",
					message:  "Weak hash algorithm (md5/sha1) in createHash(); use sha256 or stronger.",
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
			if strings.Contains(line.Text, "Command::new") && reRustShellCommand.MatchString(line.Text) {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityWarning,
					category: "security",
					message:  "Rust Command::new invokes a shell (sh/bash); pass the program and arguments directly.",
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
			if msg := pythonEvalExecCall(line.Text); msg != "" {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  msg,
				})
			}
			if strings.Contains(line.Text, "requests.") && pythonRequestsMissingTimeout(line.Text) {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityWarning,
					category: "reliability",
					message:  "Python requests call omits timeout; pass an explicit timeout to avoid hanging.",
				})
			}
			if strings.Contains(line.Text, "extractall") && !strings.Contains(line.Text, "filter=") && rePyExtractAll.MatchString(line.Text) {
				out = append(out, astCandidate{
					line:     line.Number,
					severity: review.SeverityError,
					category: "security",
					message:  "extractall() extracts archive members without path validation; verify member paths first.",
				})
			}
		}
	}

	// Cross-line hunk check: CORS wildcard origin combined with credentials.
	for _, hunk := range file.Hunks {
		hasCreds := false
		wildcardLine := 0
		for _, hl := range hunk.Lines {
			if hl.Kind == "delete" || !containsASCIIFold(hl.Text, "access-control-allow-") {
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

// sqlStatementHasWhere scans forward from a DELETE/UPDATE line inside the same
// hunk until the terminating semicolon (or another SQL statement starts) to
// check whether a WHERE clause appears on a continuation line.
func sqlStatementHasWhere(lines []patch.HunkLine, start int) bool {
	for i := start; i < len(lines); i++ {
		hl := lines[i]
		if hl.Kind == "delete" {
			continue
		}
		trimmed := strings.TrimSpace(hl.Text)
		if trimmed == "" || strings.HasPrefix(trimmed, "--") {
			continue
		}
		// Strip trailing inline SQL comment before checking WHERE and `;`.
		if idx := strings.Index(trimmed, "--"); idx >= 0 {
			trimmed = strings.TrimSpace(trimmed[:idx])
		}
		if i > start && (reSQLDelete.MatchString(trimmed) || reSQLUpdate.MatchString(trimmed) || reSQLTruncate.MatchString(trimmed) || reSQLDropAny.MatchString(trimmed)) {
			return false
		}
		if reSQLWhere.MatchString(trimmed) {
			return true
		}
		if strings.Contains(trimmed, ";") {
			return false
		}
	}
	return false
}
