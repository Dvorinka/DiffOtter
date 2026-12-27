package policy

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"
)

const (
	MaxOutputToneBytes             = 240
	MaxOutputLanguageBytes         = 32
	MaxOutputFormattingNoteBytes   = 800
	MaxOutputPRTemplateBytes       = 2000
	MaxOutputInlineTemplateBytes   = 1000
	MaxOutputPathInstructions      = 20
	MaxOutputPathPatternBytes      = 200
	MaxOutputInstructionBytes      = 500
	MaxOutputHeroImageBaseURLBytes = 300
	MaxOutputNoteBytes             = 200
	MaxOutputFindingsShown         = 20
)

// OutputPolicy controls opt-in customization of the PR review body and inline
// comments. An absent output section leaves the default published output
// byte-for-byte unchanged. Templates use only documented {{placeholder}}
// tokens and are never executed as code.
type OutputPolicy struct {
	Sections              *OutputSections   `json:"sections,omitempty"`
	Tone                  string            `json:"tone,omitempty"`
	Language              string            `json:"language,omitempty"`
	FormattingNotes       string            `json:"formattingNotes,omitempty"`
	PRMessageTemplate     string            `json:"prMessageTemplate,omitempty"`
	InlineCommentTemplate string            `json:"inlineCommentTemplate,omitempty"`
	PathInstructions      []PathInstruction `json:"pathInstructions,omitempty"`
	// Appearance controls bounded presentation assets. It never changes the
	// findings, verdict, or publication gates.
	Appearance *OutputAppearance `json:"appearance,omitempty"`
}

// OutputAppearance configures presentation of the review. The hero base URL
// is operator-controlled and must point at a public static directory that
// serves the fixed, per-release asset names; DiffOtter appends no per-PR data,
// query string, token, or tracking parameter.
type OutputAppearance struct {
	// Look names a built-in look. It fills every field left out here, and any
	// field that is set wins over it.
	Look             string `json:"look,omitempty"`
	HeroImageBaseURL string `json:"heroImageBaseUrl,omitempty"`
	// CodeContext quotes the reviewed diff under the worst open errors.
	// Omitted means on.
	CodeContext *bool `json:"codeContext,omitempty"`
	// ApplySuggestions emits GitHub one-click suggestion blocks for stored
	// fixes that match the commented line exactly. Omitted means on.
	ApplySuggestions *bool `json:"applySuggestions,omitempty"`
	// AgentView adds a collapsed JSON copy of the review for coding agents to
	// the default layout. Omitted means on.
	AgentView *bool `json:"agentView,omitempty"`
	// Charts draws risk, coverage and change size from the static pieces in
	// the charts folder under HeroImageBaseURL. Omitted means on; without a
	// base URL the default layout keeps its text bars.
	Charts *bool `json:"charts,omitempty"`
	// Artwork shows the one picture at the top. Omitted means on; it needs
	// HeroImageBaseURL.
	Artwork *bool `json:"artwork,omitempty"`
	// Scorecard shows the table of round number charts. Omitted means on; it
	// needs Charts.
	Scorecard *bool `json:"scorecard,omitempty"`
	// Labels adds small two-part frames (severity, area, fix) to findings and
	// inline comments. They repeat the text, never replace it. Omitted means
	// off; it needs HeroImageBaseURL.
	Labels *bool `json:"labels,omitempty"`
	// ChangeMap shows the "What changed" table and file list. Omitted means on.
	// Files that were not analyzed are reported either way.
	ChangeMap *bool `json:"changeMap,omitempty"`
	// Findings is "full" (default) or "short", one line per finding.
	Findings string `json:"findings,omitempty"`
	// FindingsShown is how many findings show before "More findings". Zero
	// means the default of 5.
	FindingsShown int `json:"findingsShown,omitempty"`
	// Note is one line of the team's own text under the conclusion.
	Note string `json:"note,omitempty"`
}

// ShowCodeContext resolves an omitted codeContext to true.
func (a *OutputAppearance) ShowCodeContext() bool {
	return isOn(a.Resolved().CodeContext, true)
}

// AllowApplySuggestions resolves an omitted applySuggestions to true.
func (a *OutputAppearance) AllowApplySuggestions() bool {
	return isOn(a.Resolved().ApplySuggestions, true)
}

// ShowCharts resolves an omitted charts to true. Charts still need a base URL.
func (a *OutputAppearance) ShowCharts() bool {
	return a != nil && isOn(a.Resolved().Charts, true)
}

// ShowAgentView resolves an omitted agentView to true.
func (a *OutputAppearance) ShowAgentView() bool {
	return isOn(a.Resolved().AgentView, true)
}

// ShowArtwork resolves an omitted artwork to true. It still needs a base URL.
func (a *OutputAppearance) ShowArtwork() bool {
	return a != nil && isOn(a.Resolved().Artwork, true)
}

// ShowScorecard resolves an omitted scorecard to true. It still needs charts.
func (a *OutputAppearance) ShowScorecard() bool { return isOn(a.Resolved().Scorecard, true) }

// ShowLabels resolves an omitted labels to false.
func (a *OutputAppearance) ShowLabels() bool { return isOn(a.Resolved().Labels, false) }

// ShowChangeMap resolves an omitted changeMap to true.
func (a *OutputAppearance) ShowChangeMap() bool { return isOn(a.Resolved().ChangeMap, true) }

// ShortFindings reports whether findings render as one line each.
func (a *OutputAppearance) ShortFindings() bool { return a.Resolved().Findings == FindingsShort }

// VisibleFindings is the number of findings shown before "More findings".
func (a *OutputAppearance) VisibleFindings(fallback int) int {
	if n := a.Resolved().FindingsShown; n > 0 {
		return min(n, MaxOutputFindingsShown)
	}
	return fallback
}

// TeamNote returns the team's own line, or an empty string.
func (a *OutputAppearance) TeamNote() string {
	if a == nil {
		return ""
	}
	return strings.TrimSpace(a.Note)
}

func isOn(p *bool, fallback bool) bool {
	if p == nil {
		return fallback
	}
	return *p
}

// OutputSections toggles deterministic review body sections. Omitted fields
// default to true when output customization is configured.
type OutputSections struct {
	Summary          *bool `json:"summary,omitempty"`
	Walkthrough      *bool `json:"walkthrough,omitempty"`
	MergeRisk        *bool `json:"mergeRisk,omitempty"`
	PreMergeChecks   *bool `json:"preMergeChecks,omitempty"`
	Coverage         *bool `json:"coverage,omitempty"`
	Findings         *bool `json:"findings,omitempty"`
	Suggestions      *bool `json:"suggestions,omitempty"`
	FinishingTouches *bool `json:"finishingTouches,omitempty"`
}

// OutputSectionFlags is the resolved enabled/disabled state for every section.
type OutputSectionFlags struct {
	Summary          bool
	Walkthrough      bool
	MergeRisk        bool
	PreMergeChecks   bool
	Coverage         bool
	Findings         bool
	Suggestions      bool
	FinishingTouches bool
}

// PathInstruction pairs a repository-relative path.Match glob with a bounded
// deterministic instruction shown in the review body when changed files match.
type PathInstruction struct {
	Pattern     string `json:"pattern"`
	Instruction string `json:"instruction"`
}

// PRTemplatePlaceholderNames lists the only placeholders accepted in
// prMessageTemplate.
var PRTemplatePlaceholderNames = []string{
	"repo", "pull_number", "base_sha", "head_sha", "state", "verdict",
	"risk_level", "risk_score", "policy_revision", "finding_count", "inline_count",
}

// InlineTemplatePlaceholderNames lists the only placeholders accepted in
// inlineCommentTemplate.
var InlineTemplatePlaceholderNames = []string{
	"severity", "category", "message", "path", "line", "side", "finding_id", "suggestion_count",
}

var executableMarkupRe = regexp.MustCompile(`(?i)\bon[a-z]+\s*=`)

// EffectiveSections resolves omitted section toggles to true.
func (o *OutputPolicy) EffectiveSections() OutputSectionFlags {
	flags := OutputSectionFlags{
		Summary: true, Walkthrough: true, MergeRisk: true, PreMergeChecks: true,
		Coverage: true, Findings: true, Suggestions: true, FinishingTouches: true,
	}
	if o == nil || o.Sections == nil {
		return flags
	}
	s := o.Sections
	apply := func(p *bool, out *bool) {
		if p != nil {
			*out = *p
		}
	}
	apply(s.Summary, &flags.Summary)
	apply(s.Walkthrough, &flags.Walkthrough)
	apply(s.MergeRisk, &flags.MergeRisk)
	apply(s.PreMergeChecks, &flags.PreMergeChecks)
	apply(s.Coverage, &flags.Coverage)
	apply(s.Findings, &flags.Findings)
	apply(s.Suggestions, &flags.Suggestions)
	apply(s.FinishingTouches, &flags.FinishingTouches)
	return flags
}

// Validate checks output customization fields, templates, placeholders and
// path instructions. It rejects executable markup; nothing in output policy
// is ever evaluated as code.
func (o *OutputPolicy) Validate() error {
	if o == nil {
		return nil
	}
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	if len(o.Tone) > MaxOutputToneBytes {
		add("output.tone exceeds %d bytes", MaxOutputToneBytes)
	}
	if containsExecutableMarkup(o.Tone) {
		add("output.tone must not contain executable markup")
	}
	if len(o.Language) > MaxOutputLanguageBytes {
		add("output.language exceeds %d bytes", MaxOutputLanguageBytes)
	}
	if o.Language != "" && !validLanguageTag(o.Language) {
		add("output.language %q must contain only letters, digits, '-' or '_'", o.Language)
	}
	if len(o.FormattingNotes) > MaxOutputFormattingNoteBytes {
		add("output.formattingNotes exceeds %d bytes", MaxOutputFormattingNoteBytes)
	}
	if containsExecutableMarkup(o.FormattingNotes) {
		add("output.formattingNotes must not contain executable markup")
	}
	if len(o.PRMessageTemplate) > MaxOutputPRTemplateBytes {
		add("output.prMessageTemplate exceeds %d bytes", MaxOutputPRTemplateBytes)
	}
	if err := ValidateTemplate("output.prMessageTemplate", o.PRMessageTemplate, PRTemplatePlaceholderNames, MaxOutputPRTemplateBytes); err != nil {
		problems = append(problems, err.Error())
	}
	if len(o.InlineCommentTemplate) > MaxOutputInlineTemplateBytes {
		add("output.inlineCommentTemplate exceeds %d bytes", MaxOutputInlineTemplateBytes)
	}
	if err := ValidateTemplate("output.inlineCommentTemplate", o.InlineCommentTemplate, InlineTemplatePlaceholderNames, MaxOutputInlineTemplateBytes); err != nil {
		problems = append(problems, err.Error())
	}
	if len(o.PathInstructions) > MaxOutputPathInstructions {
		add("output.pathInstructions has %d entries (limit %d)", len(o.PathInstructions), MaxOutputPathInstructions)
	}
	for i, pi := range o.PathInstructions {
		prefix := fmt.Sprintf("output.pathInstructions[%d]", i)
		pattern := strings.TrimSpace(pi.Pattern)
		switch {
		case pattern == "":
			add("%s.pattern is required", prefix)
		case len(pattern) > MaxOutputPathPatternBytes:
			add("%s.pattern exceeds %d bytes", prefix, MaxOutputPathPatternBytes)
		case strings.HasPrefix(pattern, "/") || strings.Contains(pattern, "..") || strings.Contains(pattern, "\\"):
			add("%s.pattern %q must be repository-relative without .. or backslashes", prefix, pi.Pattern)
		default:
			if _, err := path.Match(pattern, ""); err != nil {
				add("%s.pattern %q is not a valid path pattern: %v", prefix, pi.Pattern, err)
			}
		}
		instruction := strings.TrimSpace(pi.Instruction)
		if instruction == "" {
			add("%s.instruction is required", prefix)
		} else if len(pi.Instruction) > MaxOutputInstructionBytes {
			add("%s.instruction exceeds %d bytes", prefix, MaxOutputInstructionBytes)
		} else if containsExecutableMarkup(pi.Instruction) {
			add("%s.instruction must not contain executable markup", prefix)
		}
	}
	if o.Appearance != nil {
		if err := o.Appearance.Validate(); err != nil {
			if ve, ok := err.(*ValidationError); ok {
				problems = append(problems, ve.Problems...)
			} else {
				add("%v", err)
			}
		}
	}
	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
}

// Validate checks the look, the finding settings, the team's note and the
// optional image base URL. The base URL check accepts an empty
// value (no image) or a bounded http(s) base without credentials, query string,
// fragment, whitespace, or traversal segments. Public deployment requires HTTPS;
// plain http is accepted only on loopback for local self-hosted previews.
func (a *OutputAppearance) Validate() error {
	if a == nil {
		return nil
	}
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	if _, ok := BuiltInLook(a.Look); a.Look != "" && !ok {
		add("output.appearance.look %q is unknown (use %s)", a.Look, lookIDs())
	}
	if a.Findings != "" && a.Findings != FindingsFull && a.Findings != FindingsShort {
		add("output.appearance.findings %q must be %q or %q", a.Findings, FindingsFull, FindingsShort)
	}
	if a.FindingsShown < 0 || a.FindingsShown > MaxOutputFindingsShown {
		add("output.appearance.findingsShown must be between 1 and %d", MaxOutputFindingsShown)
	}
	if len(a.Note) > MaxOutputNoteBytes {
		add("output.appearance.note exceeds %d bytes", MaxOutputNoteBytes)
	}
	if strings.ContainsFunc(a.Note, unicode.IsControl) {
		add("output.appearance.note must be one line")
	}
	if containsExecutableMarkup(a.Note) {
		add("output.appearance.note must not contain executable markup")
	}
	if a.HeroImageBaseURL != "" && strings.TrimSpace(a.HeroImageBaseURL) == "" {
		add("output.appearance.heroImageBaseUrl must not be whitespace only")
	} else if err := ValidateHeroImageBaseURL(a.HeroImageBaseURL); err != nil {
		add("%v", err)
	}
	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
}

// ValidateHeroImageBaseURL validates one operator-controlled static asset base.
func ValidateHeroImageBaseURL(raw string) error {
	if len(raw) > MaxOutputHeroImageBaseURLBytes {
		return fmt.Errorf("output.appearance.heroImageBaseUrl exceeds %d bytes", MaxOutputHeroImageBaseURLBytes)
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed != raw {
		return fmt.Errorf("output.appearance.heroImageBaseUrl must not have leading or trailing whitespace")
	}
	if raw == "" {
		return nil
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f || strings.ContainsRune("\\\"<>`", r) {
			return fmt.Errorf("output.appearance.heroImageBaseUrl contains an unsafe character")
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("output.appearance.heroImageBaseUrl is not a valid URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("output.appearance.heroImageBaseUrl must use http or https")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || strings.ContainsAny(raw, "?#") {
		return fmt.Errorf("output.appearance.heroImageBaseUrl must not include credentials, query, or fragment")
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return fmt.Errorf("output.appearance.heroImageBaseUrl requires a host")
	}
	if parsed.Scheme == "http" && !isLoopbackHost(parsed.Hostname()) {
		return fmt.Errorf("output.appearance.heroImageBaseUrl requires https except on loopback")
	}
	if parsed.Path != "" {
		for _, segment := range strings.Split(parsed.Path, "/") {
			if segment == "." || segment == ".." {
				return fmt.Errorf("output.appearance.heroImageBaseUrl must not contain dot segments")
			}
		}
	}
	return nil
}

// SafeBaseURL returns the trimmed base URL when valid, otherwise an empty
// string so callers fail closed to text-only output.
func (a *OutputAppearance) SafeBaseURL() string {
	if a == nil || a.HeroImageBaseURL == "" || ValidateHeroImageBaseURL(a.HeroImageBaseURL) != nil {
		return ""
	}
	return strings.TrimRight(a.HeroImageBaseURL, "/")
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

// ValidateTemplate validates bounded template text using only the allowed
// {{placeholder}} names. Unbalanced braces, unknown placeholders, executable
// markup and oversized templates are rejected.
func ValidateTemplate(label, template string, allowed []string, maxBytes int) error {
	if template == "" {
		return nil
	}
	if len(template) > maxBytes {
		return fmt.Errorf("%s exceeds %d bytes", label, maxBytes)
	}
	if containsExecutableMarkup(template) {
		return fmt.Errorf("%s must not contain executable markup", label)
	}
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, name := range allowed {
		allowedSet[name] = struct{}{}
	}
	rest := template
	for {
		open := strings.Index(rest, "{{")
		closeIdx := strings.Index(rest, "}}")
		if open < 0 && closeIdx < 0 {
			return nil
		}
		if open < 0 || closeIdx < 0 {
			return fmt.Errorf("%s has unbalanced template braces", label)
		}
		if closeIdx < open {
			return fmt.Errorf("%s has unbalanced template braces", label)
		}
		name := strings.TrimSpace(rest[open+2 : closeIdx])
		if name == "" {
			return fmt.Errorf("%s has an empty placeholder", label)
		}
		if _, ok := allowedSet[name]; !ok {
			return fmt.Errorf("%s has unknown placeholder {{%s}}", label, name)
		}
		rest = rest[closeIdx+2:]
	}
}

func containsExecutableMarkup(s string) bool {
	lower := strings.ToLower(s)
	for _, token := range []string{"<script", "</script", "<iframe", "</iframe", "<object", "</object", "<embed", "javascript:", "data:text/html", "vbscript:"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return executableMarkupRe.MatchString(lower)
}

func validLanguageTag(s string) bool {
	if s == "" || len(s) > MaxOutputLanguageBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}
