package policy

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

const (
	MaxOutputToneBytes           = 240
	MaxOutputLanguageBytes       = 32
	MaxOutputFormattingNoteBytes = 800
	MaxOutputPRTemplateBytes     = 2000
	MaxOutputInlineTemplateBytes = 1000
	MaxOutputPathInstructions    = 20
	MaxOutputPathPatternBytes    = 200
	MaxOutputInstructionBytes    = 500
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
	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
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
