package publish

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// Presentation bounds. Every untrusted field is clipped before it enters
// Markdown so a single oversized value cannot unbalance a table, list, or code
// block, and whole blocks are dropped at safe boundaries when the overall body
// bound is reached.
const (
	maxFieldMessageBytes  = 1200
	maxFieldCategoryBytes = 160
	maxFieldPathBytes     = 260
	maxFieldReasonBytes   = 400
	maxFieldDiffBytes     = 2400
	maxFieldIDBytes       = 128
	maxTablePathBytes     = 52
	maxTableFilesPerRow   = 2
	maxCompactFileCount   = 12
	maxCompactFindingRows = 6
	maxCompactVisibleRows = 8
	maxCompactSkippedShow = 3

	heroLightAsset = "review-hero-light.png"
	heroDarkAsset  = "review-hero-dark.png"
)

// escapeMarkdownText escapes untrusted inline text for safe GFM rendering.
// HTML, Markdown formatting, table delimiters, mentions, and autolink triggers
// are neutralized while the human-readable text remains recognizable.
func escapeMarkdownText(s string) string {
	clean := review.CleanText(s)
	var b strings.Builder
	b.Grow(len(clean) + 16)
	for i := 0; i < len(clean); {
		r, size := utf8.DecodeRuneInString(clean[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteString("?")
			i++
			continue
		}
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '@':
			b.WriteString("&#64;")
		case r == ':' && i+2 < len(clean) && clean[i+1] == '/' && clean[i+2] == '/':
			b.WriteString("&#58;")
		case r == '.' && i >= 3 && strings.EqualFold(clean[i-3:i], "www"):
			b.WriteString("&#46;")
		case strings.ContainsRune("\\`*_[]|~!", r):
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}

var countPluralRe = regexp.MustCompile(`\b([0-9]+) ((?:[A-Za-z][A-Za-z/-]* )*[A-Za-z][A-Za-z/-]*)\(s\)`)

// naturalizeCounts turns stored phrases such as "2 file(s)" into natural
// singular/plural wording for the body copy without changing the facts.
func naturalizeCounts(s string) string {
	return countPluralRe.ReplaceAllStringFunc(s, func(match string) string {
		groups := countPluralRe.FindStringSubmatch(match)
		if len(groups) != 3 {
			return match
		}
		word := groups[2]
		if groups[1] == "1" {
			return groups[1] + " " + word
		}
		return groups[1] + " " + word + "s"
	})
}

func clipText(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 3 {
		return truncateUTF8(s, maxBytes)
	}
	return truncateUTF8(s, maxBytes-3) + "..."
}

func clippingEscaped(s string, maxBytes int) string {
	return escapeMarkdownText(clipText(s, maxBytes))
}

// safeCodeSpan wraps untrusted text in a Markdown code span bounded by its
// content, with HTML comment openers neutralized so content can never forge a
// reconciliation marker.
func safeCodeSpan(s string, maxBytes int) string {
	return review.MDCode(neutralizeComments(review.CleanText(clipText(s, maxBytes))))
}

// shortenPath keeps the leading context and the filename while bounding long
// paths for compact table cells.
func safeTableCodeSpan(s string, maxBytes int) string {
	return strings.ReplaceAll(safeCodeSpan(s, maxBytes), "|", "\\|")
}

func shortenPath(p string, maxBytes int) string {
	if len(p) <= maxBytes {
		return p
	}
	base := p
	if idx := strings.LastIndex(p, "/"); idx >= 0 {
		base = p[idx+1:]
	}
	if len(base)+10 >= maxBytes {
		return clipText(base, maxBytes)
	}
	head := truncateUTF8(p, maxBytes-len(base)-7)
	return strings.TrimRight(head, "/") + "/.../" + base
}

func safeRepoPath(p string) bool {
	if p == "" || len(p) > 1000 || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\") {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func validCommitSHA(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			continue
		}
		return false
	}
	return true
}

func escapeURLPath(p string) string {
	segments := strings.Split(p, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	return strings.Join(segments, "/")
}

// githubOrigin derives a safe web origin for source links. GitHub.com is the
// default for github repositories with no recorded PR URL; a recorded PR URL
// is used only when it is an http(s) origin with the expected repository/pull
// path shape. Other forges get no guessed source URL.
func githubOrigin(repo *store.Repository, snap *store.Snapshot) string {
	forgeName := "github"
	if repo != nil && strings.TrimSpace(repo.Forge) != "" {
		forgeName = repo.Forge
	}
	if forgeName != "github" {
		return ""
	}
	if snap == nil || strings.TrimSpace(snap.PRURL) == "" {
		return "https://github.com"
	}
	raw := strings.TrimSpace(snap.PRURL)
	if raw == "" || strings.ContainsAny(raw, " \t\r\n<>\"`") {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ""
	}
	if parsed.Scheme != "https" && (parsed.Scheme != "http" || !isLoopbackURLHost(parsed.Hostname())) {
		return ""
	}
	if repo == nil || repo.Owner == "" || repo.Name == "" {
		return ""
	}
	wantPrefix := "/" + repo.Owner + "/" + repo.Name + "/pull/" + fmt.Sprintf("%d", snap.PullRequestNumber)
	if parsed.Path != wantPrefix && !strings.HasPrefix(parsed.Path, wantPrefix+"/") {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

func isLoopbackURLHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

// sourceLink returns a repository source URL pinned to the exact reviewed
// base or head commit and line when the facts are safe to link. Unsafe paths,
// non-commit fixture SHAs, and non-GitHub forges return an empty string.
func sourceLink(repo *store.Repository, snap *store.Snapshot, ev review.Evidence) string {
	if repo == nil || snap == nil || ev.Path == "" || ev.StartLine <= 0 {
		return ""
	}
	if !safeRepoPath(ev.Path) || !safeRepoPath(repo.Owner) || !safeRepoPath(repo.Name) {
		return ""
	}
	origin := githubOrigin(repo, snap)
	if origin == "" {
		return ""
	}
	sha := snap.Head
	if ev.Side == review.SideOld {
		sha = snap.Base
	}
	if !validCommitSHA(sha) {
		return ""
	}
	return fmt.Sprintf("%s/%s/%s/blob/%s/%s#L%d",
		origin, escapeURLPath(repo.Owner), escapeURLPath(repo.Name), sha, escapeURLPath(ev.Path), ev.StartLine)
}

func evidenceAnchorText(ev review.Evidence, maxBytes int) string {
	loc := fmt.Sprintf("%s:%d", ev.Path, ev.StartLine)
	if ev.EndLine > ev.StartLine {
		loc = fmt.Sprintf("%s:%d-%d", ev.Path, ev.StartLine, ev.EndLine)
	}
	return safeCodeSpan(loc, maxBytes)
}

func evidenceSideLabel(ev review.Evidence) string {
	if ev.Side == review.SideOld {
		return "old side, base"
	}
	return "new side, reviewed head"
}

func sourceSentence(repo *store.Repository, snap *store.Snapshot, ev review.Evidence) string {
	anchor := evidenceAnchorText(ev, maxFieldPathBytes+24)
	side := evidenceSideLabel(ev)
	if link := sourceLink(repo, snap, ev); link != "" {
		target := "reviewed head"
		if ev.Side == review.SideOld {
			target = "reviewed base"
		}
		return fmt.Sprintf("%s (%s). [Open at %s](<%s>).", anchor, side, target, link)
	}
	return fmt.Sprintf("%s (%s).", anchor, side)
}

// safeFindingID returns a finding ID only when it matches the bounded command
// token shape the `/diffotter explain` parser accepts.
func safeFindingID(id store.ID) string {
	s := string(id)
	if s == "" || len(s) > maxFieldIDBytes {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return ""
	}
	return s
}

// nextActionShort returns one concise, finding-specific next action. Shared
// command and advisory flow are stated once in the Findings intro; inline
// comments append the supported command because they have no shared intro.
func nextActionShort(f *store.Finding) string {
	if f.Disposition != "" && f.Disposition != store.DispositionOpen {
		return "Check whether the recorded reviewer decision still applies."
	}
	if len(f.Suggestions) > 0 {
		return "Review the stored suggestion in the Review Desk; apply it manually only if it fits."
	}
	return "Review the cited line."
}

func dispositionLine(f *store.Finding) string {
	if f.Disposition == "" || f.Disposition == store.DispositionOpen {
		return ""
	}
	line := fmt.Sprintf("Recorded decision: %s", clippingEscaped(string(f.Disposition), 40))
	if f.DispositionBy != "" {
		line += " by " + clippingEscaped(f.DispositionBy, 120)
	}
	if f.DispositionNote != "" {
		line += " (" + clippingEscaped(f.DispositionNote, maxFieldReasonBytes) + ")"
	}
	return line + "."
}

func severityWord(s review.Severity) string {
	switch s {
	case review.SeverityError:
		return "Error"
	case review.SeverityWarning:
		return "Warning"
	default:
		return "Info"
	}
}

// fencedCodeBlock renders a safe fenced code block with a fence longer than
// any backtick run in the content and HTML comment openers neutralized.
func fencedCodeBlock(language, content string, maxBytes int) string {
	content = clipText(strings.TrimRight(content, "\n"), maxBytes)
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	var cleaned strings.Builder
	for _, r := range content {
		switch {
		case r == '\n' || r == '\t':
			cleaned.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			cleaned.WriteByte('?')
		default:
			cleaned.WriteRune(r)
		}
	}
	text := neutralizeComments(cleaned.String())
	longest, current := 0, 0
	for _, r := range text {
		if r == '`' {
			current++
			if current > longest {
				longest = current
			}
		} else {
			current = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fence + language + "\n" + text + "\n" + fence
}

func heroImageBlock(baseURL string) string {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" || policy.ValidateHeroImageBaseURL(baseURL) != nil {
		return ""
	}
	light := html.EscapeString(baseURL+"/"+heroLightAsset) + "#gh-light-mode-only"
	dark := html.EscapeString(baseURL+"/"+heroDarkAsset) + "#gh-dark-mode-only"
	return fmt.Sprintf("<img src=\"%s\" alt=\"\" width=\"360\">\n<img src=\"%s\" alt=\"\" width=\"360\">", light, dark)
}

func heroBlockFromOutput(out *policy.OutputPolicy) string {
	if out == nil || out.Appearance == nil {
		return ""
	}
	return heroImageBlock(out.Appearance.SafeBaseURL())
}

func hasCustomRenderer(out *policy.OutputPolicy) bool {
	if out == nil {
		return false
	}
	if out.Appearance != nil && out.Sections == nil && out.Tone == "" && out.Language == "" &&
		out.FormattingNotes == "" && out.PRMessageTemplate == "" && out.InlineCommentTemplate == "" &&
		len(out.PathInstructions) == 0 {
		return false
	}
	return true
}

func removeHeroImages(body string) string {
	lines := strings.Split(body, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.HasPrefix(line, "<img src=\"") && strings.Contains(line, "#gh-light-mode-only\"") {
			continue
		}
		if strings.HasPrefix(line, "<img src=\"") && strings.Contains(line, "#gh-dark-mode-only\"") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimPrefix(strings.Join(kept, "\n"), "\n")
}

type blockBuilder struct {
	blocks []string
}

func (b *blockBuilder) add(block string) {
	block = strings.Trim(block, "\n")
	if strings.TrimSpace(block) == "" {
		return
	}
	b.blocks = append(b.blocks, block)
}

// assembleBlocks joins complete Markdown blocks and drops whole trailing
// blocks when the byte bound is reached, so tables, details, code fences,
// and the final reconciliation marker always remain balanced.
func assembleBlocks(blocks []string, marker string, maxBytes int) string {
	full := strings.Join(blocks, "\n\n")
	full = strings.TrimRight(full, "\n")
	fullOut := full + "\n\n" + marker + "\n"
	if len(fullOut) <= maxBytes {
		return fullOut
	}
	allowedBody := maxBytes - len(marker) - 3 // "\n\n" + marker + "\n"
	if allowedBody < len(truncationNote) {
		allowedBody = len(truncationNote)
	}
	keepLimit := allowedBody - len(truncationNote)
	var kept []string
	length := 0
	for _, block := range blocks {
		addLen := len(block)
		if len(kept) > 0 {
			addLen += 2
		}
		if length+addLen > keepLimit {
			break
		}
		kept = append(kept, block)
		length += addLen
	}
	body := strings.Join(kept, "\n\n")
	body = strings.TrimRight(body, "\n") + truncationNote
	// Defensive guarantee: the reserved accounting already fits, but never
	// return an over-bound body with a cut marker.
	out := strings.TrimRight(body, "\n") + "\n\n" + marker + "\n"
	if len(out) > maxBytes {
		budget := maxBytes - len(marker) - 3 - len(truncationNote)
		if budget < 0 {
			budget = 0
		}
		body = truncateMarkdownSafe(strings.Join(blocks, "\n\n"), budget) + truncationNote
		out = strings.TrimRight(body, "\n") + "\n\n" + marker + "\n"
	}
	return out
}

// truncateMarkdownSafe truncates Markdown at a line boundary outside fenced
// code blocks and <details> sections. If no such boundary exists it closes any
// open fence or details container before returning.
func truncateMarkdownSafe(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 0 {
		return ""
	}
	lines := strings.SplitAfter(s, "\n")
	fence := ""
	details := 0
	offset := 0
	best := 0
	update := func(line string) {
		trimmed := strings.TrimLeft(line, " \t")
		lineIsFence := false
		if fence == "" {
			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				ch := trimmed[0]
				n := 0
				for n < len(trimmed) && trimmed[n] == ch {
					n++
				}
				if n >= 3 {
					fence = strings.Repeat(string(ch), n)
					lineIsFence = true
				}
			}
		} else {
			ch := fence[0]
			n := 0
			for n < len(trimmed) && trimmed[n] == ch {
				n++
			}
			if n >= len(fence) && strings.TrimSpace(trimmed[n:]) == "" {
				fence = ""
				lineIsFence = true
			}
		}
		if fence != "" || lineIsFence {
			return
		}
		lower := strings.ToLower(line)
		details += strings.Count(lower, "<details")
		details -= strings.Count(lower, "</details")
		if details < 0 {
			details = 0
		}
	}
	for _, line := range lines {
		offset += len(line)
		update(line)
		if offset <= maxBytes && fence == "" && details == 0 {
			best = offset
		}
	}
	if best > 0 {
		return strings.TrimRight(s[:best], "\n")
	}
	// No balanced line boundary fit. Cut rune-safe at the last newline and
	// close any open fence/details so the result still renders.
	cut := maxBytes
	if idx := strings.LastIndex(s[:min(maxBytes, len(s))], "\n"); idx > 0 {
		cut = idx + 1
	}
	prefix := truncateUTF8(s, cut)
	// Recompute state over the kept lines so open containers can be closed.
	fence = ""
	details = 0
	offset = 0
	for _, line := range strings.SplitAfter(prefix, "\n") {
		offset += len(line)
		update(line)
	}
	out := strings.TrimRight(prefix, "\n")
	if details > 0 {
		out += strings.Repeat("\n</details>", details)
	}
	if fence != "" {
		out += "\n" + fence
	}
	return out
}

func capitalizeFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}
