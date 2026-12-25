package verify

import (
	"os"
	"regexp"
	"strings"
)

// Redacted is the placeholder substituted for secret-like content.
const Redacted = "[redacted]"

// secretPatterns matches common secret shapes in command output. Each match
// is replaced with Redacted. Patterns use capture groups to preserve
// non-secret context (like "Authorization: ") while replacing only the
// secret value.
var secretPatterns = []*regexp.Regexp{
	// Authorization / Bearer / Basic headers and tokens.
	regexp.MustCompile(`(?i)(authorization\s*[:=]\s*(?:bearer|basic|token)\s+)[A-Za-z0-9._~+/-]+`),
	regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/-]{8,}`),
	// AWS access key IDs and secret keys.
	regexp.MustCompile(`\b(?:AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{16}\b`),
	regexp.MustCompile(`(?i)((?:aws_secret_access_key|aws_access_key_id)\s*[:=]\s*)\S+`),
	// GitHub tokens.
	regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`),
	// Generic API keys and tokens assigned in output.
	regexp.MustCompile(`(?i)\b((?:api[_-]?key|apikey|access[_-]?token|auth[_-]?token|secret[_-]?key|client[_-]?secret)\s*[:=]\s*["']?)[^\s"']{8,}["']?`),
	// JWT-like three-segment base64url tokens.
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\b`),
	// password / secret / token assignments.
	regexp.MustCompile(`(?i)\b((?:password|passwd|secret|token|api_key|apikey)\s*[:=]\s*["']?)[^\s"']{4,}["']?`),
	// PEM private key blocks.
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`),
}

// sensitiveEnvSuffixes marks environment variable names whose values must
// never appear in evidence even when the child process echoes them.
var sensitiveEnvSuffixes = []string{
	"TOKEN", "KEY", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL", "API_KEY", "APIKEY",
}

// sensitiveEnvPrefixes marks environment variable prefixes whose values are
// always treated as sensitive.
var sensitiveEnvPrefixes = []string{
	"DIFFOTTER_", "GITHUB_", "GH_", "AWS_", "AZURE_", "GOOGLE_", "GCP_",
}

// Redactor replaces secret-like content with [redacted].
type Redactor struct {
	envValues []string
}

// NewRedactor builds a Redactor that also replaces the current values of
// sensitive environment variables (DIFFOTTER_*, *_TOKEN, *_KEY, *_SECRET,
// etc.) so a child process that echoes its environment cannot leak secrets
// into evidence.
func NewRedactor() *Redactor {
	return &Redactor{envValues: sensitiveEnvValues()}
}

// sensitiveEnvValues returns the values of environment variables whose names
// look sensitive, longest first so longer secrets are replaced before their
// substrings.
func sensitiveEnvValues() []string {
	var values []string
	for _, kv := range environ() {
		key, value, ok := strings.Cut(kv, "=")
		if !ok || value == "" || len(value) < 4 {
			continue
		}
		upper := strings.ToUpper(key)
		sensitive := false
		for _, prefix := range sensitiveEnvPrefixes {
			if strings.HasPrefix(upper, prefix) {
				sensitive = true
				break
			}
		}
		if !sensitive {
			for _, suffix := range sensitiveEnvSuffixes {
				if strings.HasSuffix(upper, suffix) {
					sensitive = true
					break
				}
			}
		}
		if sensitive {
			values = append(values, value)
		}
	}
	// Longest first so overlapping secrets are fully replaced.
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && len(values[j]) > len(values[j-1]); j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
	return values
}

// environ is a seam for tests.
var environ = os.Environ

// Redact returns text with every secret-like pattern and sensitive
// environment value replaced by [redacted]. Patterns with a capture group
// preserve the group-1 prefix (e.g. "Authorization: ") and replace only the
// secret value; patterns without groups are replaced entirely.
func (r *Redactor) Redact(text string) string {
	out := text
	for _, value := range r.envValues {
		out = strings.ReplaceAll(out, value, Redacted)
	}
	for _, pattern := range secretPatterns {
		if pattern.NumSubexp() > 0 {
			out = pattern.ReplaceAllString(out, "${1}"+Redacted)
		} else {
			out = pattern.ReplaceAllString(out, Redacted)
		}
	}
	return out
}

// RedactBytes returns data with secrets replaced, bounded to maxBytes.
func (r *Redactor) RedactBytes(data []byte, maxBytes int) string {
	text := string(data)
	if len(text) > maxBytes {
		text = text[:maxBytes]
	}
	return r.Redact(text)
}
