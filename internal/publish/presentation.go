package publish

import (
	"bytes"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/suggest"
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
	maxCompactVisibleRows = 5
	maxCompactSkippedShow = 3
	maxRiskReasons        = 8
	maxIncompleteReasons  = 10
	maxCodeContexts       = 3
	codeContextLines      = 2
	maxCodeLineBytes      = 160
	meterCells            = 10
	maxSizeBarCells       = 8
)

// heroState picks the static artwork for a review. It repeats what the heading
// says and never carries information of its own.
type heroState string

const (
	heroClean      heroState = ""
	heroAttention  heroState = "attention-"
	heroIncomplete heroState = "incomplete-"
)

func (h heroState) asset(theme string) string {
	return "review-hero-" + string(h) + theme + ".png"
}

func heroStateFor(complete, coverageFull bool, openFindings int) heroState {
	switch {
	case !complete:
		return heroIncomplete
	case openFindings > 0:
		return heroAttention
	case !coverageFull:
		return heroIncomplete
	default:
		return heroClean
	}
}

// credentialHintRe matches findings and code lines that may involve a literal
// credential. Matching code is never quoted into a comment, because a comment
// outlives a force push.
var credentialHintRe = regexp.MustCompile(`(?i)secret|credential|passw|private.?key|api.?key|hard-?coded|leak|(token|auth)\w*["']?\s*[:=]+\s*["'][^"']+["']`)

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
	if !isGitHub(repo) {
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

// isGitHub reports whether the repository lives on GitHub, the default forge.
// Alerts and suggestion blocks are GitHub extensions that other forges render
// as literal text.
func isGitHub(repo *store.Repository) bool {
	return repo == nil || strings.TrimSpace(repo.Forge) == "" || repo.Forge == store.ForgeGitHub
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

func evidenceAnchorText(ev review.Evidence, path string) string {
	loc := fmt.Sprintf("%s:%d", path, ev.StartLine)
	if ev.EndLine > ev.StartLine {
		loc += fmt.Sprintf("-%d", ev.EndLine)
	}
	return safeCodeSpan(loc, maxFieldPathBytes+24)
}

// linkedAnchor links a compact path and line to the exact reviewed commit, or
// prints the whole path when no safe link exists.
func linkedAnchor(repo *store.Repository, snap *store.Snapshot, ev review.Evidence) string {
	link := sourceLink(repo, snap, ev)
	if link == "" {
		return evidenceAnchorText(ev, ev.Path)
	}
	return fmt.Sprintf("[%s](<%s>)", evidenceAnchorText(ev, shortenPath(ev.Path, maxTablePathBytes)), link)
}

// alsoCited lists evidence beyond the primary anchor.
func alsoCited(repo *store.Repository, snap *store.Snapshot, f *store.Finding) string {
	if len(f.Evidence) < 2 {
		return ""
	}
	rest := f.Evidence[1:]
	shown := rest[:min(len(rest), 2)]
	parts := make([]string, 0, len(shown))
	for _, ev := range shown {
		parts = append(parts, linkedAnchor(repo, snap, ev))
	}
	line := "Also cited: " + strings.Join(parts, ", ")
	if len(rest) > len(shown) {
		line += fmt.Sprintf(" and %s", countWord(len(rest)-len(shown), "more anchor"))
	}
	return line + "."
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

func isOpen(f *store.Finding) bool {
	return f.Disposition == "" || f.Disposition == store.DispositionOpen
}

// calloutKind maps the review state to a GitHub alert type.
func calloutKind(complete, coverageFull bool, worst review.Severity) string {
	switch {
	case complete && worst == review.SeverityError:
		return "CAUTION"
	case complete && coverageFull && worst == review.SeverityInfo:
		return "NOTE"
	default:
		return "WARNING"
	}
}

// renderCallout renders the non-empty notes as one blockquote. On GitHub the
// first line turns it into a native alert with an icon, word and color.
func renderCallout(kind string, native bool, notes []string) string {
	var kept []string
	for _, note := range notes {
		if note != "" {
			kept = append(kept, strings.ReplaceAll(note, "\n", "\n> "))
		}
	}
	if len(kept) == 0 {
		return ""
	}
	out := "> " + strings.Join(kept, "\n>\n> ")
	if native {
		out = "> [!" + kind + "]\n" + out
	}
	return out
}

func coverageGapNote(cov *review.Coverage, skippedSorted []review.SkippedFile) string {
	if cov == nil {
		return "**Coverage unavailable.** No coverage record is stored for this run; the analyzed file set is unknown, so findings and risk cannot be treated as a full review or approval."
	}
	note := strings.TrimSpace(coverageMeter(cov)+" **Coverage incomplete.**") + fmt.Sprintf(" %d of %d files analyzed, %d skipped", cov.FilesAnalyzed, cov.FilesSeen, len(cov.Skipped))
	if unexplained := cov.FilesSeen - cov.FilesAnalyzed - len(cov.Skipped); unexplained > 0 {
		note += fmt.Sprintf(" (%s without a recorded skip reason)", countWord(unexplained, "file"))
	}
	note += "."
	if len(skippedSorted) == 0 {
		return note
	}
	shown := skippedSorted[:min(len(skippedSorted), maxCompactSkippedShow)]
	parts := make([]string, 0, len(shown))
	for _, sf := range shown {
		parts = append(parts, fmt.Sprintf("%s (%s)", safeCodeSpan(sf.Path, maxFieldPathBytes), clippingEscaped(sf.Reason, maxFieldReasonBytes)))
	}
	note += " Skipped: " + strings.Join(parts, "; ")
	if hidden := len(skippedSorted) - len(shown); hidden > 0 {
		return note + fmt.Sprintf("; and %d more, listed under Skipped files.", hidden)
	}
	return note + "."
}

func incompleteNote(snap *store.Snapshot, run *store.Run, storedFindings int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**Review incomplete.** Snapshot complete=%t, run state=%s. Findings not assessed because the run is incomplete.", snap.Complete, escapeMarkdownText(string(run.State)))
	if storedFindings > 0 {
		verb := "are"
		if storedFindings == 1 {
			verb = "is"
		}
		fmt.Fprintf(&b, " %s %s not treated as actionable.", countWord(storedFindings, "stored finding record"), verb)
	}
	reasons := make([]string, 0, len(snap.IncompleteReasons)+len(run.IncompleteReasons))
	for _, reason := range snap.IncompleteReasons {
		reasons = append(reasons, "Snapshot: "+reason)
	}
	for _, reason := range run.IncompleteReasons {
		reasons = append(reasons, "Run: "+reason)
	}
	shown := reasons[:min(len(reasons), maxIncompleteReasons)]
	for i, reason := range shown {
		if i == 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "\n- %s", clippingEscaped(reason, maxFieldReasonBytes))
	}
	if len(reasons) > len(shown) {
		fmt.Fprintf(&b, "\n- %s not listed.", countWord(len(reasons)-len(shown), "more incomplete reason"))
	}
	return b.String()
}

func renderPreMergeChecks(checks []review.PreMergeCheckResult) string {
	rank := map[string]int{
		review.PreMergeCheckStatusError: 0, review.PreMergeCheckStatusWarning: 1, review.PreMergeCheckStatusUnknown: 2,
		review.PreMergeCheckStatusSkipped: 3, review.PreMergeCheckStatusNotApplicable: 4, review.PreMergeCheckStatusPass: 5,
	}
	sorted := append([]review.PreMergeCheckResult(nil), checks...)
	sort.SliceStable(sorted, func(i, j int) bool { return rank[sorted[i].Status] < rank[sorted[j].Status] })
	var b strings.Builder
	b.WriteString("## Pre-merge checks\n")
	for i, c := range sorted {
		if i >= maxPreMergeRows {
			fmt.Fprintf(&b, "\n- ... and %s not listed (row bound %d).", countWord(len(sorted)-i, "more check"), maxPreMergeRows)
			break
		}
		shape := map[string]string{review.PreMergeCheckStatusError: "◆ ", review.PreMergeCheckStatusWarning: "▲ "}[c.Status]
		fmt.Fprintf(&b, "\n- **%s%s:** %s", shape, clippingEscaped(capitalizeFirst(strings.ReplaceAll(c.Status, "_", " ")), 40), clippingEscaped(naturalizeCounts(c.Title), 160))
		if detail := strings.TrimRight(clippingEscaped(naturalizeCounts(c.Detail), maxFieldReasonBytes), "."); detail != "" {
			fmt.Fprintf(&b, ". %s", detail)
		}
		if c.Ignored != nil {
			fmt.Fprintf(&b, " (ignored by %s: %s)", clippingEscaped(c.Ignored.Actor, 120), clippingEscaped(c.Ignored.Reason, maxFieldReasonBytes))
		}
		b.WriteString(".")
	}
	return b.String()
}

// hunkAt returns the visible hunk lines of the file holding the anchor and the
// index of the anchored line, or -1.
func hunkAt(parsed []patch.File, ev review.Evidence) ([]patch.HunkLine, int) {
	old := ev.Side == review.SideOld
	for _, file := range parsed {
		if (old && file.OldPath != ev.Path) || (!old && file.Path != ev.Path) {
			continue
		}
		for _, h := range file.Hunks {
			for i, l := range h.Lines {
				if (old && l.Kind != "add" && l.OldLine == ev.StartLine) || (!old && l.Kind != "delete" && l.NewLine == ev.StartLine) {
					return h.Lines, i
				}
			}
		}
	}
	return nil, -1
}

// codeContext quotes the cited line and its neighbours from the stored patch.
// It fails closed to no excerpt when a credential may be involved.
func codeContext(parsed []patch.File, f *store.Finding) string {
	if len(f.Evidence) == 0 || credentialHintRe.MatchString(f.Category+" "+f.Message) {
		return ""
	}
	lines, at := hunkAt(parsed, f.Evidence[0])
	if at < 0 {
		return ""
	}
	prefix := map[string]string{"add": "+", "delete": "-", "context": " "}
	var b strings.Builder
	for _, l := range lines[max(0, at-codeContextLines):min(len(lines), at+codeContextLines+1)] {
		if credentialHintRe.MatchString(l.Text) || suggest.ContainsCredential(l.Text) {
			return ""
		}
		b.WriteString(prefix[l.Kind] + clipText(l.Text, maxCodeLineBytes) + "\n")
	}
	return fencedCodeBlock("diff", b.String(), maxFieldDiffBytes)
}

// exactLineFix returns the lines that replace a finding's primary anchor. It
// succeeds only when the stored fix changes exactly that line, still matches
// the reviewed head, and needs no escaping. No lines means delete the anchor.
func exactLineFix(in ReviewBodyInput, parsed []patch.File, f *store.Finding) ([]string, bool) {
	if !isOpen(f) || len(f.Suggestions) == 0 || len(f.Evidence) == 0 || bytes.ContainsRune(in.Snapshot.Patch, '\r') {
		return nil, false
	}
	ev, s := f.Evidence[0], f.Suggestions[0]
	if ev.Side == review.SideOld || s.Side == review.SideOld || s.Path != ev.Path || s.StartLine != ev.StartLine || s.EndLine != s.StartLine {
		return nil, false
	}
	lines, at := hunkAt(parsed, ev)
	fix := patch.Parse([]byte(s.Diff))
	if at < 0 || len(fix) != 1 || len(fix[0].Hunks) != 1 || fix[0].Deleted != 1 {
		return nil, false
	}
	// The replacement is the run of added lines touching the deleted line.
	hunk := fix[0].Hunks[0].Lines
	replacement := []string{}
	first, last := -1, -1
	for i, l := range hunk {
		if l.Kind == "context" {
			continue
		}
		if first < 0 {
			first = i
		}
		last = i
		switch {
		case l.Kind == "add":
			replacement = append(replacement, l.Text)
		case l.OldLine != ev.StartLine || l.Text != lines[at].Text:
			return nil, false
		}
	}
	if last-first != len(replacement) {
		return nil, false
	}
	text := strings.Join(replacement, "\n")
	if strings.Contains(text, "<!--") || strings.ContainsFunc(text, func(r rune) bool { return r != '\n' && r != '\t' && unicode.IsControl(r) }) || suggest.ContainsCredential(text) {
		return nil, false
	}
	if len(text) > maxFieldDiffBytes {
		return nil, false
	}
	return replacement, true
}

// inlineFix renders the exact fix as a one-click GitHub suggestion block, or
// returns an empty string. GitHub replaces the commented line verbatim.
func inlineFix(in ReviewBodyInput, parsed []patch.File, f *store.Finding) string {
	if out := in.Output; out != nil && (!out.Appearance.AllowApplySuggestions() || !out.EffectiveSections().Suggestions) {
		return ""
	}
	replacement, ok := exactLineFix(in, parsed, f)
	if !ok || !isGitHub(in.Repo) {
		return ""
	}
	text := strings.Join(replacement, "\n")
	label := "**Suggested fix:** " + clippingEscaped(f.Suggestions[0].Summary, maxFieldReasonBytes)
	if len(replacement) == 0 {
		return label + "\n\n```suggestion\n```"
	}
	fence := strings.Repeat("`", max(3, longestBacktickRun(text)+1))
	return label + "\n\n" + fence + "suggestion\n" + text + "\n" + fence
}

func longestBacktickRun(s string) int {
	longest, current := 0, 0
	for _, r := range s {
		if r != '`' {
			current = 0
			continue
		}
		current++
		longest = max(longest, current)
	}
	return longest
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

// severityLabel pairs the severity word with its Review Desk shape, so severity
// never depends on color.
func severityLabel(s review.Severity) string {
	return severityShape(s) + " " + severityWord(s)
}

func severityShape(s review.Severity) string {
	return []string{"◆", "▲", "●"}[severityRank(s)]
}

// severityCounts holds open findings indexed by severityRank.
type severityCounts [3]int

// words spells the counts out, for example "1 error, 2 warnings".
func (c severityCounts) words() string {
	var parts []string
	for i, noun := range []string{"error", "warning", "info finding"} {
		if c[i] > 0 {
			parts = append(parts, countWord(c[i], noun))
		}
	}
	return strings.Join(parts, ", ")
}

// shapes is the compact table form. The heading and findings spell it out.
func (c severityCounts) shapes() string {
	var parts []string
	for i, sev := range []review.Severity{review.SeverityError, review.SeverityWarning, review.SeverityInfo} {
		if c[i] > 0 {
			parts = append(parts, fmt.Sprintf("%s\u00a0%d", severityShape(sev), c[i]))
		}
	}
	return strings.Join(parts, " ")
}

// meter draws part of whole as a fixed-width text bar. Only a complete whole
// fills every cell and only zero leaves none filled. The caller always prints
// the numbers next to it.
func meter(part, whole int, filled, empty string) string {
	if whole <= 0 {
		return ""
	}
	part = min(max(part, 0), whole)
	cells := part * meterCells / whole
	if part > 0 {
		cells = max(cells, 1)
	}
	return "`" + strings.Repeat(filled, cells) + strings.Repeat(empty, meterCells-cells) + "`"
}

func coverageMeter(cov *review.Coverage) string {
	return meter(cov.FilesAnalyzed, cov.FilesSeen, "█", "░")
}

// sizeBar scales lines against the largest area.
func sizeBar(lines, largest int, cell string) string {
	if lines <= 0 || largest <= 0 {
		return ""
	}
	return "`" + strings.Repeat(cell, max(1, lines*maxSizeBarCells/largest)) + "`"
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
	fence := strings.Repeat("`", max(3, longestBacktickRun(text)+1))
	return fence + language + "\n" + text + "\n" + fence
}

func heroImageBlock(baseURL string, state heroState) string {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" || policy.ValidateHeroImageBaseURL(baseURL) != nil {
		return ""
	}
	base := html.EscapeString(baseURL) + "/"
	return fmt.Sprintf("<picture>\n<source media=\"(prefers-color-scheme: dark)\" srcset=\"%s\">\n<img src=\"%s\" alt=\"\" width=\"360\">\n</picture>",
		base+state.asset("dark"), base+state.asset("light"))
}

func heroBlockFromOutput(out *policy.OutputPolicy, state heroState) string {
	if out == nil || out.Appearance == nil {
		return ""
	}
	return heroImageBlock(out.Appearance.SafeBaseURL(), state)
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
