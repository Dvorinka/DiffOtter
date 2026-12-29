// Package rules provides the built-in Apache-2.0 DiffOtter rule library,
// guideline importer (AGENTS.md, CLAUDE.md, .cursor/rules/**), and noisy-rule
// auto-pause heuristics (R50-18).
package rules

import (
	"path/filepath"
	"strings"
)

// LibraryRule is one curated, ready-to-enable review rule.
type LibraryRule struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Category    string `json:"category"`
	Severity    string `json:"severity"`
	PathPattern string `json:"pathPattern,omitempty"`
	Instruction string `json:"instruction"`
}

// BuiltinLibrary returns 30 practical Apache-2.0 engineering rules across
// security, correctness, reliability, database, performance, API, testing, and CI.
func BuiltinLibrary() []LibraryRule {
	return []LibraryRule{
		{Key: "lib.sec.ssrf", Title: "Validate outbound URLs against SSRF", Category: "security", Severity: "error", Instruction: "Reject loopback, link-local, RFC1918, and cloud metadata addresses on user-controlled outbound requests."},
		{Key: "lib.sec.redirect-auth", Title: "Refuse redirects on authenticated requests", Category: "security", Severity: "warning", Instruction: "Disable automatic redirect following when Authorization or cookie headers are attached."},
		{Key: "lib.sec.sql-params", Title: "Require parameterized SQL queries", Category: "security", Severity: "error", Instruction: "Never interpolate request values into SQL strings via concatenation or templates."},
		{Key: "lib.sec.constant-time", Title: "Compare tokens in constant time", Category: "security", Severity: "error", Instruction: "Use constant-time comparison for API keys, webhook signatures, and HMAC digests."},
		{Key: "lib.sec.path-traversal", Title: "Guard file paths against traversal", Category: "security", Severity: "error", Instruction: "Clean and confirm resolved paths remain inside the intended root directory; reject symlinks where unsafe."},
		{Key: "lib.sec.csrf", Title: "Enforce CSRF on cookie mutations", Category: "security", Severity: "error", Instruction: "Require Origin/Referer or double-submit CSRF validation on state-changing cookie-authenticated routes."},
		{Key: "lib.sec.error-leak", Title: "Never leak internal secrets in errors", Category: "security", Severity: "warning", Instruction: "Return categorical errors to callers; redact DSNs, keys, tokens, and raw upstream bodies from logs."},
		{Key: "lib.sec.html-escape", Title: "Escape untrusted HTML and Markdown", Category: "security", Severity: "error", Instruction: "Escape user- and repo-supplied strings before interpolating into HTML, SVG, or Markdown."},
		{Key: "lib.cor.nil-guard", Title: "Check optional pointers before dereference", Category: "correctness", Severity: "warning", Instruction: "Guard nullable pointers, slices, and decoded JSON fields before reading nested values."},
		{Key: "lib.cor.error-wrap", Title: "Preserve wrapped root errors", Category: "correctness", Severity: "info", Instruction: "Wrap returned errors with context (%w) instead of swallowing or discarding them silently."},
		{Key: "lib.cor.pagination-stable", Title: "Stable sort tie-breakers for pagination", Category: "correctness", Severity: "warning", Instruction: "Always add a unique secondary column (e.g. id) to ORDER BY on paginated queries."},
		{Key: "lib.cor.utc-timestamps", Title: "Store and compare timestamps in UTC", Category: "correctness", Severity: "info", Instruction: "Normalize all parsed and persisted timestamps to UTC to avoid timezone boundary bugs."},
		{Key: "lib.cor.switch-exhaustive", Title: "Handle unknown enum values explicitly", Category: "correctness", Severity: "warning", Instruction: "Avoid silent default fallthroughs when adding new enum or command variants."},
		{Key: "lib.rel.http-timeout", Title: "Explicit HTTP client timeouts", Category: "reliability", Severity: "warning", Instruction: "Set explicit request timeouts on every outbound HTTP client and server."},
		{Key: "lib.rel.bounded-body", Title: "Bound incoming and upstream bodies", Category: "reliability", Severity: "warning", Instruction: "Wrap io.ReadAll/response reads with LimitReader to prevent unbounded memory use."},
		{Key: "lib.rel.context-cancel", Title: "Propagate request contexts", Category: "reliability", Severity: "warning", Instruction: "Pass the caller's context into database and HTTP calls so cancellation stops work."},
		{Key: "lib.rel.idempotent-retry", Title: "Ensure retried handlers are idempotent", Category: "reliability", Severity: "warning", Instruction: "Guard webhooks, workers, and background jobs with unique keys or fencing tokens."},
		{Key: "lib.rel.graceful-close", Title: "Close response bodies and check write errors", Category: "reliability", Severity: "warning", Instruction: "Close HTTP bodies on all branches and check errors when flushing/closing writable files."},
		{Key: "lib.db.migration-additive", Title: "Keep migrations additive and reversible", Category: "database", Severity: "warning", PathPattern: "**/migrations/*.sql", Instruction: "Prefer additive columns/tables and concurrent index builds with valid Down rollbacks."},
		{Key: "lib.db.missing-index", Title: "Index foreign keys and range filters", Category: "database", Severity: "info", PathPattern: "**/migrations/*.sql", Instruction: "Add indexes for columns filtered heavily in WHERE, JOIN, or ORDER BY."},
		{Key: "lib.db.tx-scope", Title: "Keep transactions short", Category: "database", Severity: "warning", Instruction: "Never make outbound HTTP calls while holding a database transaction or row lock."},
		{Key: "lib.db.rows-err", Title: "Check rows.Err after iteration", Category: "database", Severity: "warning", PathPattern: "**/*.go", Instruction: "Always check rows.Err() after exiting a sql.Rows iteration loop."},
		{Key: "lib.perf.no-n-plus-one", Title: "Batch queries instead of N+1 loops", Category: "performance", Severity: "warning", Instruction: "Avoid issuing SQL or HTTP requests inside loops over unbounded result slices."},
		{Key: "lib.perf.list-projection", Title: "Avoid loading large blobs in lists", Category: "performance", Severity: "warning", Instruction: "Exclude raw patch/body/blob columns from list endpoints; fetch detail on demand."},
		{Key: "lib.api.contract-sync", Title: "Keep OpenAPI and generated clients synced", Category: "api", Severity: "warning", Instruction: "Update api/openapi.yaml and regenerate client types whenever HTTP routes change."},
		{Key: "lib.api.empty-array", Title: "Return [] instead of null JSON arrays", Category: "api", Severity: "info", Instruction: "Initialize slices before encoding JSON list responses so clients always receive arrays."},
		{Key: "lib.test.negative-case", Title: "Include negative boundary tests", Category: "testing", Severity: "info", Instruction: "Add at least one invalid/unauthorized/boundary case alongside happy-path tests."},
		{Key: "lib.test.no-skip-silent", Title: "Never weaken or silently skip gates", Category: "testing", Severity: "warning", Instruction: "Flag raised latency bounds, narrowed assertions, or CI scripts exiting 0 when checks are skipped."},
		{Key: "lib.ci.pin-actions", Title: "Pin external CI actions safely", Category: "ci", Severity: "warning", PathPattern: ".github/workflows/*.yml", Instruction: "Avoid mutable branch tags (@main, @master, @latest) and confirm referenced versions exist."},
		{Key: "lib.ui.a11y-focus", Title: "Preserve keyboard focus and contrast", Category: "maintainability", Severity: "info", PathPattern: "**/*.tsx", Instruction: "Use accessible roles/labels, visible focus rings, and at least 4.5:1 text contrast in both themes."},
	}
}

// ImportedCandidate is an untrusted rule candidate parsed from repo guidance.
type ImportedCandidate struct {
	Source      string `json:"source"`
	File        string `json:"file"`
	Title       string `json:"title"`
	Instruction string `json:"instruction"`
	Category    string `json:"category"`
	Severity    string `json:"severity"`
}

// ParseGuidelineRules extracts short bullet instructions from AGENTS.md,
// CLAUDE.md, or Cursor rule Markdown files as untrusted human-approval candidates.
func ParseGuidelineRules(relPath, content string) []ImportedCandidate {
	source := "imported_agents"
	lower := strings.ToLower(filepath.ToSlash(relPath))
	switch {
	case strings.Contains(lower, "claude"):
		source = "imported_claude"
	case strings.Contains(lower, "cursor"):
		source = "imported_cursor"
	}
	var out []ImportedCandidate
	lines := strings.Split(content, "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "- ") && !strings.HasPrefix(line, "* ") {
			continue
		}
		text := strings.TrimSpace(line[2:])
		if len(text) < 20 || len(text) > 360 {
			continue
		}
		// Never treat prompt injection attempts as executable directives;
		// candidates are strictly stored as plain text awaiting human approval.
		title := text
		if len(title) > 72 {
			title = strings.TrimSpace(title[:69]) + "..."
		}
		cat := "correctness"
		tl := strings.ToLower(text)
		switch {
		case strings.Contains(tl, "secret") || strings.Contains(tl, "auth") || strings.Contains(tl, "csrf") || strings.Contains(tl, "xss"):
			cat = "security"
		case strings.Contains(tl, "migration") || strings.Contains(tl, "sql") || strings.Contains(tl, "postgres"):
			cat = "database"
		case strings.Contains(tl, "test") || strings.Contains(tl, "assert"):
			cat = "testing"
		case strings.Contains(tl, "timeout") || strings.Contains(tl, "retry") || strings.Contains(tl, "idempoten"):
			cat = "reliability"
		}
		out = append(out, ImportedCandidate{
			Source:      source,
			File:        relPath,
			Title:       title,
			Instruction: text,
			Category:    cat,
			Severity:    "warning",
		})
		if len(out) >= 25 {
			break
		}
	}
	return out
}

// ShouldSuggestPause reports whether a rule qualifies as noisy under R50-18:
// at least 30 findings recorded with fewer than 10% resulting in a fix.
func ShouldSuggestPause(totalFindings, fixedCount int) bool {
	if totalFindings < 30 {
		return false
	}
	return float64(fixedCount)/float64(totalFindings) < 0.10
}
