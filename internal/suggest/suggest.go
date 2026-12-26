// Package suggest generates and validates deterministic, line-anchored fix
// suggestions for supported review findings. Suggestions are data only: the
// package never writes files, runs Git, or applies anything. A human copies
// the emitted unified diff hunk and applies it manually.
package suggest

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

// contextLines is the number of surrounding new-side lines included on each
// side of the changed line in the emitted hunk, so standard patch tools can
// locate the target without zero-context flags.
const contextLines = 3

// Secret patterns reused from the engine's credential detection so a
// suggestion never embeds credential material.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})\b`),
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
	regexp.MustCompile(`\b(?:sk|rk)_live_[0-9A-Za-z]{16,}\b`),
	regexp.MustCompile(`\bsk-(?:proj-|ant-)?[A-Za-z0-9_-]{20,}\b`),
	regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`),
	regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
}

// rule describes one deterministic transformation. match reports whether the
// rule applies to the finding anchored at the given added line, and replace
// returns the replacement line text, or nil to delete the line.
type rule struct {
	id      string
	title   string
	summary string
	match   func(category, message, lineText string) bool
	replace func(lineText string) (newText *string, ok bool)
}

var rules = []rule{
	{
		id:      "debug-leftover",
		title:   "Remove debugger statement",
		summary: "Delete the leftover debugger breakpoint line.",
		match: func(category, message, lineText string) bool {
			if category != "debug-leftover" {
				return false
			}
			trimmed := strings.TrimSpace(lineText)
			return trimmed == "debugger;" || trimmed == "debugger" ||
				trimmed == "pdb.set_trace()" || trimmed == "breakpoint()"
		},
		replace: func(lineText string) (*string, bool) {
			return nil, true // delete the line
		},
	},
	{
		id:      "tls-bypass",
		title:   "Re-enable TLS certificate verification",
		summary: "Flip the TLS verification bypass back to the secure default, preserving formatting.",
		match: func(category, message, lineText string) bool {
			if category != "security" {
				return false
			}
			return reInsecureSkipVerify.MatchString(lineText) ||
				reRejectUnauthorized.MatchString(lineText) ||
				rePyVerifyFalse.MatchString(lineText)
		},
		replace: func(lineText string) (*string, bool) {
			switch {
			case reInsecureSkipVerify.MatchString(lineText):
				out := reInsecureSkipVerify.ReplaceAllString(lineText, "InsecureSkipVerify: false")
				return &out, true
			case reRejectUnauthorized.MatchString(lineText):
				out := reRejectUnauthorized.ReplaceAllString(lineText, "rejectUnauthorized: true")
				return &out, true
			case rePyVerifyFalse.MatchString(lineText):
				out := rePyVerifyFalse.ReplaceAllString(lineText, "verify=True")
				return &out, true
			}
			return nil, false
		},
	},
	{
		id:      "py-bare-except",
		title:   "Catch a specific exception type",
		summary: "Replace the bare except: with except Exception: so KeyboardInterrupt and SystemExit propagate.",
		match: func(category, message, lineText string) bool {
			if category != "correctness" {
				return false
			}
			return rePyBareExcept.MatchString(lineText)
		},
		replace: func(lineText string) (*string, bool) {
			if !rePyBareExcept.MatchString(lineText) {
				return nil, false
			}
			out := rePyBareExcept.ReplaceAllString(lineText, "${1}except Exception:")
			return &out, true
		},
	},
	{
		id:      "world-writable",
		title:   "Tighten world-writable permission",
		summary: "Replace the 0777 permission literal with 0755 so other users cannot modify the file.",
		match: func(category, message, lineText string) bool {
			return category == "security" && strings.Contains(message, "World-writable") && reWorldWritable.MatchString(lineText)
		},
		replace: func(lineText string) (*string, bool) {
			if !reWorldWritable.MatchString(lineText) {
				return nil, false
			}
			out := reWorldWritable.ReplaceAllStringFunc(lineText, func(match string) string {
				if match == "0o777" {
					return "0o755"
				}
				return "0755"
			})
			return &out, true
		},
	},
	{
		id:      "k8s-privileged",
		title:   "Disable privileged container settings",
		summary: "Set privileged/allowPrivilegeEscalation to false.",
		match: func(category, message, lineText string) bool {
			return category == "security" && strings.Contains(message, "privileged or allowPrivilegeEscalation") && reK8sTrue.MatchString(lineText)
		},
		replace: func(lineText string) (*string, bool) {
			if !reK8sTrue.MatchString(lineText) {
				return nil, false
			}
			out := reK8sTrue.ReplaceAllString(lineText, "${1}false")
			return &out, true
		},
	},
	{
		id:      "gha-write-all",
		title:   "Restrict workflow permissions",
		summary: "Replace permissions: write-all with read-all and grant only needed scopes explicitly.",
		match: func(category, message, lineText string) bool {
			return category == "security" && strings.Contains(message, "write-all") && reGHAWriteAllLine.MatchString(lineText)
		},
		replace: func(lineText string) (*string, bool) {
			if !reGHAWriteAllLine.MatchString(lineText) {
				return nil, false
			}
			out := reGHAWriteAllLine.ReplaceAllString(lineText, "${1}read-all")
			return &out, true
		},
	},
	{
		id:      "py-yaml-safe-load",
		title:   "Use yaml.safe_load",
		summary: "Replace yaml.load() with yaml.safe_load() to avoid arbitrary object construction.",
		match: func(category, message, lineText string) bool {
			if category != "security" || !strings.Contains(message, "yaml.load") {
				return false
			}
			return strings.Contains(lineText, "yaml.load") && !strings.Contains(lineText, "Loader") && rePyYAMLLoad.MatchString(lineText)
		},
		replace: func(lineText string) (*string, bool) {
			if strings.Contains(lineText, "Loader") || !rePyYAMLLoad.MatchString(lineText) {
				return nil, false
			}
			out := rePyYAMLLoad.ReplaceAllString(lineText, "yaml.safe_load(")
			return &out, true
		},
	},
	{
		id:      "go-tls-min-version",
		title:   "Raise Go TLS minimum version",
		summary: "Replace weak TLS MinVersion constants with tls.VersionTLS12.",
		match: func(category, message, lineText string) bool {
			return category == "security" && strings.Contains(message, "Weak TLS MinVersion") && reGoWeakTLS.MatchString(lineText)
		},
		replace: func(lineText string) (*string, bool) {
			if !reGoWeakTLS.MatchString(lineText) {
				return nil, false
			}
			out := reGoWeakTLS.ReplaceAllString(lineText, "tls.VersionTLS12")
			return &out, true
		},
	},
	{
		id:      "js-postmessage-origin",
		title:   "Use an explicit postMessage target origin",
		summary: "Replace the wildcard targetOrigin with window.location.origin.",
		match: func(category, message, lineText string) bool {
			return category == "security" && strings.Contains(message, "postMessage uses a wildcard target origin") &&
				(rePostMessageDouble.MatchString(lineText) || rePostMessageSingle.MatchString(lineText))
		},
		replace: func(lineText string) (*string, bool) {
			switch {
			case rePostMessageDouble.MatchString(lineText):
				out := rePostMessageDouble.ReplaceAllString(lineText, `${1}window.location.origin${2}`)
				return &out, true
			case rePostMessageSingle.MatchString(lineText):
				out := rePostMessageSingle.ReplaceAllString(lineText, `${1}window.location.origin${2}`)
				return &out, true
			}
			return nil, false
		},
	},
	{
		id:      "js-weak-hash",
		title:   "Use SHA-256 for hashing",
		summary: "Replace md5/sha1 in createHash() with sha256.",
		match: func(category, message, lineText string) bool {
			return category == "security" && strings.Contains(message, "Weak hash algorithm") && reJSWeakHashLine.MatchString(lineText)
		},
		replace: func(lineText string) (*string, bool) {
			if !reJSWeakHashLine.MatchString(lineText) {
				return nil, false
			}
			out := reJSWeakHashLine.ReplaceAllString(lineText, "${1}sha256${2}")
			return &out, true
		},
	},
	{
		id:      "k8s-host-namespace",
		title:   "Disable Kubernetes host namespace",
		summary: "Set hostNetwork/hostPID/hostIPC to false to keep the workload isolated.",
		match: func(category, message, lineText string) bool {
			return category == "security" && strings.Contains(message, "host namespace") && reK8sHostNamespaceTrue.MatchString(lineText)
		},
		replace: func(lineText string) (*string, bool) {
			if !reK8sHostNamespaceTrue.MatchString(lineText) {
				return nil, false
			}
			out := reK8sHostNamespaceTrue.ReplaceAllString(lineText, "${1}false")
			return &out, true
		},
	},
	{
		id:      "gha-pr-target-ref",
		title:   "Check out trusted base commit",
		summary: "Replace the untrusted pull_request_target head ref with the pull request base SHA.",
		match: func(category, message, lineText string) bool {
			return category == "security" && strings.Contains(message, "pull_request_target workflow checks out untrusted") && reGHAPRTargetRefCheckout.MatchString(lineText)
		},
		replace: func(lineText string) (*string, bool) {
			loc := reGHAPRTargetRefCheckout.FindStringSubmatchIndex(lineText)
			if loc == nil {
				return nil, false
			}
			out := lineText[loc[2]:loc[3]] + `${{ github.event.pull_request.base.sha }}`
			return &out, true
		},
	},
	{
		id:      "py-requests-timeout",
		title:   "Add a requests timeout",
		summary: "Pass timeout=10 to the requests call so it cannot hang indefinitely.",
		match: func(category, message, lineText string) bool {
			if category != "reliability" || !strings.Contains(message, "requests call omits timeout") {
				return false
			}
			loc := rePyRequestsTimeout.FindStringSubmatchIndex(lineText)
			if loc == nil {
				return false
			}
			args := lineText[loc[4]:loc[5]]
			return !strings.Contains(args, "timeout") && !strings.Contains(args, "**")
		},
		replace: func(lineText string) (*string, bool) {
			loc := rePyRequestsTimeout.FindStringSubmatchIndex(lineText)
			if loc == nil {
				return nil, false
			}
			args := strings.TrimSpace(lineText[loc[4]:loc[5]])
			if strings.Contains(args, "timeout") || strings.Contains(args, "**") {
				return nil, false
			}
			newArgs := "timeout=10"
			if args != "" {
				newArgs = args + ", timeout=10"
			}
			out := lineText[:loc[4]] + newArgs + lineText[loc[5]:]
			return &out, true
		},
	},
	{
		id:      "sql-drop-if-exists",
		title:   "Make DROP TABLE idempotent",
		summary: "Add IF EXISTS to DROP TABLE so a missing table does not abort the migration.",
		match: func(category, message, lineText string) bool {
			if category != "database" || !strings.Contains(message, "DROP TABLE without IF EXISTS") {
				return false
			}
			return reSQLDropTable.MatchString(lineText) && !strings.Contains(strings.ToUpper(lineText), "IF EXISTS")
		},
		replace: func(lineText string) (*string, bool) {
			if strings.Contains(strings.ToUpper(lineText), "IF EXISTS") {
				return nil, false
			}
			loc := reSQLDropTable.FindStringSubmatchIndex(lineText)
			if loc == nil {
				return nil, false
			}
			out := lineText[:loc[1]] + "IF EXISTS " + lineText[loc[1]:]
			return &out, true
		},
	},
}

var (
	reInsecureSkipVerify     = regexp.MustCompile(`\bInsecureSkipVerify\s*:\s*true\b`)
	reRejectUnauthorized     = regexp.MustCompile(`\brejectUnauthorized\s*:\s*false\b`)
	rePyVerifyFalse          = regexp.MustCompile(`\bverify\s*=\s*False\b`)
	rePyBareExcept           = regexp.MustCompile(`^(\s*)except\s*:\s*(?:#.*)?$`)
	reWorldWritable          = regexp.MustCompile(`\b(?:0o?777)\b`)
	reK8sTrue                = regexp.MustCompile(`(\b(?:privileged|allowPrivilegeEscalation)\s*:\s*)true\b`)
	reGHAWriteAllLine        = regexp.MustCompile(`(?i)^(\s*permissions\s*:\s*)write-all\b`)
	rePyYAMLLoad             = regexp.MustCompile(`\byaml\.load\s*\(`)
	reGoWeakTLS              = regexp.MustCompile(`\btls\.Version(?:SSL30|TLS10|TLS11)\b`)
	rePostMessageDouble      = regexp.MustCompile(`(postMessage\s*\(.*,\s*)"\*"(\s*\))`)
	rePostMessageSingle      = regexp.MustCompile(`(postMessage\s*\(.*,\s*)'\*'(\s*\))`)
	reJSWeakHashLine         = regexp.MustCompile(`(createHash\s*\(\s*["'])(?:md5|sha1)(["']\s*\))`)
	reSQLDropTable           = regexp.MustCompile(`(?i)^\s*DROP\s+TABLE\s+`)
	reK8sHostNamespaceTrue   = regexp.MustCompile(`^(\s*(?:hostNetwork|hostPID|hostIPC)\s*:\s*)true\b`)
	reGHAPRTargetRefCheckout = regexp.MustCompile(`^(\s*ref\s*:\s*).*\bgithub\.(?:event\.pull_request\.head\.(?:sha|ref)|head_ref)\b.*$`)
	rePyRequestsTimeout      = regexp.MustCompile(`(\brequests\.(?:get|post|put|patch|delete|head|options)\s*\()([^()]*)(\))`)
)

// Generate produces validated suggestions for the given findings against the
// parsed patch. Only findings whose first evidence anchor is a new-side added
// line inside a visible hunk are considered. Each suggestion is validated
// against the patch before it is returned; invalid suggestions are dropped.
// The output is deterministic: findings are processed in order and at most
// one suggestion is emitted per finding.
func Generate(findings []review.Finding, parsed []patch.File) []review.Finding {
	if len(findings) == 0 || len(parsed) == 0 {
		return findings
	}
	byPath := make(map[string]patch.File, len(parsed))
	for _, f := range parsed {
		if f.Path != "" {
			byPath[f.Path] = f
		}
	}
	out := make([]review.Finding, len(findings))
	for i, finding := range findings {
		out[i] = finding
		if len(finding.Evidence) == 0 {
			continue
		}
		anchor := finding.Evidence[0]
		if anchor.Side != review.SideNew {
			continue
		}
		file, ok := byPath[anchor.Path]
		if !ok {
			continue
		}
		suggestion, ok := suggestForFinding(finding, file, anchor)
		if !ok {
			continue
		}
		if err := Validate(suggestion, finding, file); err != nil {
			continue
		}
		out[i].Suggestions = []review.Suggestion{suggestion}
	}
	return out
}

// suggestForFinding finds the added line matching the anchor and applies the
// first matching rule. It returns the suggestion and whether one was produced.
func suggestForFinding(finding review.Finding, file patch.File, anchor review.Evidence) (review.Suggestion, bool) {
	if anchor.StartLine != anchor.EndLine {
		return review.Suggestion{}, false
	}
	lineText, ok := addedLineText(file, anchor.StartLine)
	if !ok {
		return review.Suggestion{}, false
	}
	for _, r := range rules {
		if !r.match(finding.Category, finding.Message, lineText) {
			continue
		}
		newText, ok := r.replace(lineText)
		if !ok {
			return review.Suggestion{}, false
		}
		diff, err := buildHunk(file, anchor.Path, anchor.StartLine, lineText, newText)
		if err != nil {
			return review.Suggestion{}, false
		}
		endLine := anchor.StartLine
		if newText == nil {
			// Deletion: the suggestion spans only the removed line.
			endLine = anchor.StartLine
		}
		return review.Suggestion{
			Title:     r.title,
			Summary:   r.summary,
			Path:      anchor.Path,
			Side:      review.SideNew,
			StartLine: anchor.StartLine,
			EndLine:   endLine,
			Diff:      diff,
		}, true
	}
	return review.Suggestion{}, false
}

// addedLineText returns the text of the added line at newLine in the parsed
// file, and whether such a line exists.
func addedLineText(file patch.File, newLine int) (string, bool) {
	for _, line := range file.Added {
		if line.Number == newLine {
			return line.Text, true
		}
	}
	return "", false
}

// buildHunk constructs a single unified diff hunk (with ---/+++ headers) that
// transforms the head (new-side) file at newLine. When newText is nil the line
// is deleted; otherwise it is replaced. Up to contextLines surrounding
// new-side lines are included as context so standard patch tools can locate
// the target.
func buildHunk(file patch.File, path string, newLine int, oldText string, newText *string) (string, error) {
	// Collect the new-side lines (context + add) of the hunk containing
	// newLine, in order, with their new-side line numbers.
	type numberedLine struct {
		number int
		text   string
	}
	var hunkLines []numberedLine
	found := false
	for _, h := range file.Hunks {
		if h.NewCount == 0 || newLine < h.NewStart || newLine >= h.NewStart+h.NewCount {
			continue
		}
		for _, hl := range h.Lines {
			if hl.Kind == "delete" {
				continue
			}
			hunkLines = append(hunkLines, numberedLine{number: hl.NewLine, text: hl.Text})
			if hl.NewLine == newLine {
				found = true
			}
		}
		break
	}
	if !found {
		return "", fmt.Errorf("line %d is not a visible new-side line in any hunk", newLine)
	}

	// Locate the target index and the context window around it.
	target := -1
	for i, l := range hunkLines {
		if l.number == newLine {
			target = i
			break
		}
	}
	if target < 0 {
		return "", fmt.Errorf("line %d not found among new-side hunk lines", newLine)
	}
	lo := target - contextLines
	if lo < 0 {
		lo = 0
	}
	hi := target + contextLines + 1
	if hi > len(hunkLines) {
		hi = len(hunkLines)
	}
	window := hunkLines[lo:hi]

	// Compute hunk header counts. Old side is the head file (pre-fix), new
	// side is the fixed file. Context lines appear on both sides.
	oldStart := window[0].number
	newStart := window[0].number
	oldCount := 0
	newCount := 0
	for _, l := range window {
		if l.number == newLine {
			oldCount++ // the removed line exists on the old side
			if newText != nil {
				newCount++ // replaced by one new line
			}
			continue
		}
		oldCount++
		newCount++
	}

	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n", path)
	fmt.Fprintf(&b, "+++ b/%s\n", path)
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
	for _, l := range window {
		if l.number == newLine {
			fmt.Fprintf(&b, "-%s\n", oldText)
			if newText != nil {
				fmt.Fprintf(&b, "+%s\n", *newText)
			}
			continue
		}
		fmt.Fprintf(&b, " %s\n", l.text)
	}
	return b.String(), nil
}

// Validate checks that a suggestion is structurally sound and anchored inside
// the visible changed-line range of the parsed patch file. It rejects path
// mismatches, old-side or out-of-range anchors, malformed or multi-hunk diffs,
// diff header injection, absolute or parent-traversal paths, oversized diffs,
// and embedded secrets.
func Validate(s review.Suggestion, finding review.Finding, file patch.File) error {
	if err := s.Validate(); err != nil {
		return err
	}
	// Path must match the finding evidence path and the parsed file path.
	if len(finding.Evidence) == 0 || s.Path != finding.Evidence[0].Path {
		return fmt.Errorf("suggestion path %q does not match finding evidence path", s.Path)
	}
	if file.Path != "" && s.Path != file.Path {
		return fmt.Errorf("suggestion path %q does not match parsed file path %q", s.Path, file.Path)
	}
	// Range must be a single new-side line inside a visible hunk.
	if s.Side != review.SideNew {
		return fmt.Errorf("suggestion side must be new")
	}
	if s.StartLine != s.EndLine {
		return fmt.Errorf("suggestion must anchor exactly one line")
	}
	if !file.HasNewRange(s.StartLine, s.EndLine) {
		return fmt.Errorf("suggestion range %d-%d is not visible in a new-side hunk", s.StartLine, s.EndLine)
	}
	if _, ok := addedLineText(file, s.StartLine); !ok {
		return fmt.Errorf("suggestion line %d is not an added line in the patch", s.StartLine)
	}
	// Diff must be a single well-formed unified diff hunk for this path.
	if err := validateDiff(s.Diff, s.Path); err != nil {
		return err
	}
	// No secrets in any suggestion field.
	for _, field := range []string{s.Title, s.Summary, s.Diff} {
		if ContainsCredential(field) {
			return fmt.Errorf("suggestion contains credential material")
		}
	}
	return nil
}

// ContainsCredential reports whether text holds a recognizable credential.
func ContainsCredential(text string) bool {
	for _, re := range secretPatterns {
		if re.MatchString(text) {
			return true
		}
	}
	return false
}

// validateDiff checks that diff is exactly one unified diff hunk with ---/+++
// headers for the given repository-relative path, and nothing else.
func validateDiff(diff, path string) error {
	lines := strings.Split(strings.TrimRight(diff, "\n"), "\n")
	if len(lines) < 3 {
		return fmt.Errorf("diff is too short to be a unified diff hunk")
	}
	// Reject anything that looks like a full multi-file diff or header injection.
	for _, line := range lines {
		if strings.HasPrefix(line, "diff --git") {
			return fmt.Errorf("diff must not contain diff --git headers")
		}
		if strings.HasPrefix(line, "rename from") || strings.HasPrefix(line, "rename to") ||
			strings.HasPrefix(line, "new file mode") || strings.HasPrefix(line, "deleted file mode") {
			return fmt.Errorf("diff must not contain file mode or rename headers")
		}
		if strings.HasPrefix(line, "Binary files") || strings.HasPrefix(line, "GIT binary patch") {
			return fmt.Errorf("diff must not contain binary content")
		}
	}
	// Header lines must reference the exact path with a/ and b/ prefixes.
	wantOld := "--- a/" + path
	wantNew := "+++ b/" + path
	if lines[0] != wantOld {
		return fmt.Errorf("diff old header %q does not match %q", lines[0], wantOld)
	}
	if lines[1] != wantNew {
		return fmt.Errorf("diff new header %q does not match %q", lines[1], wantNew)
	}
	// Path safety: repository-relative, no absolute, no parent traversal.
	if strings.HasPrefix(path, "/") || strings.Contains(path, "..") || strings.Contains(path, "\\") {
		return fmt.Errorf("suggestion path %q is not a safe repository-relative path", path)
	}
	// Exactly one hunk header.
	hunkHeaders := 0
	for _, line := range lines[2:] {
		if strings.HasPrefix(line, "@@") {
			hunkHeaders++
		}
	}
	if hunkHeaders != 1 {
		return fmt.Errorf("diff must contain exactly one hunk header, found %d", hunkHeaders)
	}
	if !strings.HasPrefix(lines[2], "@@ -") {
		return fmt.Errorf("diff line 3 is not a hunk header: %q", lines[2])
	}
	// Every remaining line must be a context, add, or delete line.
	for _, line := range lines[3:] {
		if line == "" {
			continue
		}
		switch line[0] {
		case ' ', '+', '-':
		default:
			return fmt.Errorf("diff contains a malformed line: %q", line)
		}
	}
	return nil
}
