package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxAgentInstructionFileBytes  = 16 * 1024
	MaxAgentInstructionTotalBytes = 48 * 1024
	MaxAgentInstructionFiles      = 12
)

// AgentInstruction holds one bounded, sanitized coding-agent instruction file
// discovered inside a repository. It is always treated as untrusted data.
type AgentInstruction struct {
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	Content   string `json:"content"`
	Digest    string `json:"digest"`
	Truncated bool   `json:"truncated,omitempty"`
}

var (
	htmlCommentRe     = regexp.MustCompile(`(?s)<!--.*?-->`)
	hostileMarkupRepl = strings.NewReplacer(
		"<script", "[removed]",
		"</script", "[removed]",
		"<iframe", "[removed]",
		"</iframe", "[removed]",
		"<object", "[removed]",
		"</object", "[removed]",
		"<embed", "[removed]",
		"javascript:", "[removed]",
		"vbscript:", "[removed]",
		"data:text/html", "[removed]",
	)
)

// DiscoverAgentInstructions reads AGENTS.md, CLAUDE.md, .cursor/rules/*,
// .cursorrules, and .github/copilot-instructions.md covering changedPaths
// when enabled is true. When enabled is false it returns nil with zero I/O.
func DiscoverAgentInstructions(repoRoot string, changedPaths []string, enabled bool) []AgentInstruction {
	if !enabled || strings.TrimSpace(repoRoot) == "" {
		return nil
	}
	absRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return nil
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil
	}
	info, err := os.Stat(realRoot)
	if err != nil || !info.IsDir() {
		return nil
	}

	candidates := collectInstructionCandidates(realRoot, changedPaths)
	if len(candidates) == 0 {
		return nil
	}
	var out []AgentInstruction
	totalBytes := 0
	for _, rel := range candidates {
		if len(out) >= MaxAgentInstructionFiles || totalBytes >= MaxAgentInstructionTotalBytes {
			break
		}
		inst, ok := readSafeInstruction(realRoot, rel, MaxAgentInstructionTotalBytes-totalBytes)
		if !ok {
			continue
		}
		totalBytes += len(inst.Content)
		out = append(out, inst)
	}
	return out
}

func collectInstructionCandidates(realRoot string, changedPaths []string) []string {
	seen := map[string]bool{}
	var order []string
	add := func(rel string) {
		clean := filepath.ToSlash(filepath.Clean(rel))
		if clean == "." || clean == "" || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "..") || strings.Contains(clean, "\\") {
			return
		}
		if !seen[clean] {
			seen[clean] = true
			order = append(order, clean)
		}
	}

	// Root instruction files in fixed deterministic order.
	for _, name := range []string{"AGENTS.md", "CLAUDE.md", ".cursorrules", ".github/copilot-instructions.md"} {
		add(name)
	}
	// .cursor/rules/* regular non-symlink entries sorted lexically.
	rulesDir := filepath.Join(realRoot, ".cursor", "rules")
	if noSymlinkChain(realRoot, ".cursor/rules") {
		if entries, err := os.ReadDir(rulesDir); err == nil {
			var names []string
			for _, e := range entries {
				if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
					continue
				}
				names = append(names, e.Name())
			}
			sort.Strings(names)
			for _, name := range names {
				add(".cursor/rules/" + name)
			}
		}
	}

	// Nested AGENTS.md and CLAUDE.md along ancestor directories of changed paths.
	dirSet := map[string]bool{}
	for _, p := range changedPaths {
		if strings.TrimSpace(p) == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.Contains(p, "..") {
			continue
		}
		dir := filepath.ToSlash(filepath.Dir(filepath.Clean(p)))
		for dir != "." && dir != "" && dir != "/" {
			dirSet[dir] = true
			next := filepath.ToSlash(filepath.Dir(dir))
			if next == dir {
				break
			}
			dir = next
		}
	}
	dirs := make([]string, 0, len(dirSet))
	for d := range dirSet {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		add(d + "/AGENTS.md")
		add(d + "/CLAUDE.md")
	}
	return order
}

func noSymlinkChain(realRoot, rel string) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	cur := realRoot
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return false
		}
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			return false
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

func readSafeInstruction(realRoot, rel string, remainingBudget int) (AgentInstruction, bool) {
	if !noSymlinkChain(realRoot, rel) {
		return AgentInstruction{}, false
	}
	full := filepath.Join(realRoot, filepath.FromSlash(rel))
	fi, err := os.Lstat(full)
	if err != nil || !fi.Mode().IsRegular() {
		return AgentInstruction{}, false
	}
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil {
		return AgentInstruction{}, false
	}
	within, err := filepath.Rel(realRoot, resolved)
	if err != nil || strings.HasPrefix(within, "..") || filepath.IsAbs(within) {
		return AgentInstruction{}, false
	}
	f, err := os.Open(full)
	if err != nil {
		return AgentInstruction{}, false
	}
	defer func() { _ = f.Close() }()

	capBytes := MaxAgentInstructionFileBytes
	if remainingBudget < capBytes {
		capBytes = remainingBudget
	}
	if capBytes <= 0 {
		return AgentInstruction{}, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(capBytes)+1))
	if err != nil || !utf8.Valid(raw) {
		return AgentInstruction{}, false
	}
	truncated := false
	if len(raw) > capBytes {
		raw = truncateUTF8(raw, capBytes)
		truncated = true
	}
	sanitized := SanitizeAgentInstruction(string(raw))
	if strings.TrimSpace(sanitized) == "" {
		return AgentInstruction{}, false
	}
	sum := sha256.Sum256([]byte(sanitized))
	return AgentInstruction{
		Path:      rel,
		Kind:      instructionKind(rel),
		Content:   sanitized,
		Digest:    "sha256:" + hex.EncodeToString(sum[:]),
		Truncated: truncated,
	}, true
}

func truncateUTF8(b []byte, limit int) []byte {
	if len(b) <= limit {
		return b
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(b[cut]) {
		cut--
	}
	return b[:cut]
}

func instructionKind(rel string) string {
	lower := strings.ToLower(rel)
	switch {
	case strings.HasSuffix(lower, "claude.md"):
		return "claude"
	case strings.HasSuffix(lower, "agents.md"):
		return "agents"
	case strings.Contains(lower, "cursor"):
		return "cursor"
	case strings.Contains(lower, "copilot-instructions"):
		return "copilot"
	default:
		return "instruction"
	}
}

// SanitizeAgentInstruction strips HTML comments, residual comment markers,
// hostile/executable markup, bidi/zero-width/tag/control runes, and DiffOtter
// prompt delimiter tokens.
func SanitizeAgentInstruction(raw string) string {
	s := htmlCommentRe.ReplaceAllString(raw, "")
	s = strings.NewReplacer("<!--", "", "-->", "").Replace(s)
	s = neutralizeHostileMarkupCaseInsensitive(s)
	s = defusePromptMarkers(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if isUnsafeRune(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func neutralizeHostileMarkupCaseInsensitive(s string) string {
	lower := strings.ToLower(s)
	tokens := []string{
		"<script", "</script", "<iframe", "</iframe",
		"<object", "</object", "<embed",
		"javascript:", "vbscript:", "data:text/html",
	}
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		matched := 0
		for _, tok := range tokens {
			if strings.HasPrefix(lower[i:], tok) {
				matched = len(tok)
				break
			}
		}
		if matched > 0 {
			b.WriteString("[removed]")
			i += matched
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	// Run standard replacer as a safeguard for exact lowercase remnants.
	return hostileMarkupRepl.Replace(b.String())
}

func isUnsafeRune(r rune) bool {
	if r == '\n' || r == '\t' {
		return false
	}
	if r < 0x20 || r == 0x7f {
		return true
	}
	// Zero-width, Unicode bidi override controls, Unicode tags, and invisible format runes.
	if (r >= 0x200B && r <= 0x200F) ||
		(r >= 0x202A && r <= 0x202E) ||
		(r >= 0x2066 && r <= 0x2069) ||
		(r >= 0xE0000 && r <= 0xE007F) ||
		r == 0xFEFF ||
		unicode.Is(unicode.Cf, r) {
		return true
	}
	return false
}
