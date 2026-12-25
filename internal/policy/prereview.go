package policy

import (
	"fmt"
	"path"
	"strings"
)

// Bounds for the additive opt-in pre-merge checks policy section.
const (
	// MaxPreMergeChecks bounds the configured checks in one policy.
	MaxPreMergeChecks = 20
	// MaxPreMergeCheckIDBytes bounds one check identifier.
	MaxPreMergeCheckIDBytes = 64
	// MaxPreMergeCheckTitleBytes bounds one check title.
	MaxPreMergeCheckTitleBytes = 200
	// MaxPreMergePatternBytes bounds one glob pattern.
	MaxPreMergePatternBytes = 200
	// MaxPreMergeTemplateBytes bounds one required template substring.
	MaxPreMergeTemplateBytes = 500
	// MaxPreMergeMinLength bounds a configured minimum length.
	MaxPreMergeMinLength = 100000
	// MaxPreMergeSections bounds the required description sections.
	MaxPreMergeSections = 10
	// MaxPreMergeSectionBytes bounds one required section name.
	MaxPreMergeSectionBytes = 100
	// MaxPreMergePaths bounds the path globs on one check.
	MaxPreMergePaths = 20
)

// Pre-merge check kinds supported by the deterministic evaluator.
const (
	PreMergeCheckKindPRTitle           = "pr_title"
	PreMergeCheckKindPRDescription     = "pr_description"
	PreMergeCheckKindLinkedIssue       = "linked_issue"
	PreMergeCheckKindTestsUpdated      = "tests_updated"
	PreMergeCheckKindChangelogDocs     = "changelog_docs"
	PreMergeCheckKindMigrationSafety   = "migration_safety"
	PreMergeCheckKindSecuritySensitive = "security_sensitive"
	PreMergeCheckKindCustomPaths       = "custom_paths"
)

// PreMergeChecksPolicy is the additive opt-in pre-merge checks section. It
// is off by default: an absent section means no checks are configured and
// existing output is unchanged. Checks are deterministic evaluations over
// stored snapshot and run facts only; no command execution is ever
// configured or performed.
type PreMergeChecksPolicy struct {
	Checks []PreMergeCheckConfig `json:"checks,omitempty"`
}

// PreMergeCheckConfig configures one deterministic pre-merge check.
// Kind selects the evaluation; Mode off|warning|error controls the result
// on violation. Pattern, MinLength, Template and RequiredSections apply to
// the PR title/description kinds; Paths and CompanionPaths apply to the
// path-based kinds. Unknown keys are rejected by the strict policy parser.
type PreMergeCheckConfig struct {
	ID               string   `json:"id"`
	Title            string   `json:"title,omitempty"`
	Kind             string   `json:"kind"`
	Mode             string   `json:"mode"`
	Pattern          string   `json:"pattern,omitempty"`
	MinLength        int      `json:"minLength,omitempty"`
	Template         string   `json:"template,omitempty"`
	RequiredSections []string `json:"requiredSections,omitempty"`
	Paths            []string `json:"paths,omitempty"`
	CompanionPaths   []string `json:"companionPaths,omitempty"`
}

// Validate checks the pre-merge checks section and returns every problem.
func (p *PreMergeChecksPolicy) Validate() error {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	if len(p.Checks) > MaxPreMergeChecks {
		add("preMergeChecks.checks has %d entries (limit %d)", len(p.Checks), MaxPreMergeChecks)
	}
	seen := make(map[string]struct{}, len(p.Checks))
	for i, c := range p.Checks {
		prefix := fmt.Sprintf("preMergeChecks.checks[%d]", i)
		id := strings.TrimSpace(c.ID)
		if id == "" {
			add("%s.id is required", prefix)
		} else if len(id) > MaxPreMergeCheckIDBytes {
			add("%s.id exceeds %d bytes", prefix, MaxPreMergeCheckIDBytes)
		} else if !validPreMergeCheckID(id) {
			add("%s.id %q must match ^[a-z0-9][a-z0-9_-]{0,63}$", prefix, id)
		} else if _, dup := seen[id]; dup {
			add("%s.id %q is duplicated", prefix, id)
		} else {
			seen[id] = struct{}{}
		}
		if len(c.Title) > MaxPreMergeCheckTitleBytes {
			add("%s.title exceeds %d bytes", prefix, MaxPreMergeCheckTitleBytes)
		}
		switch c.Kind {
		case PreMergeCheckKindPRTitle, PreMergeCheckKindPRDescription, PreMergeCheckKindLinkedIssue,
			PreMergeCheckKindTestsUpdated, PreMergeCheckKindChangelogDocs, PreMergeCheckKindMigrationSafety,
			PreMergeCheckKindSecuritySensitive, PreMergeCheckKindCustomPaths:
		default:
			add("%s.kind %q is not supported", prefix, c.Kind)
		}
		switch c.Mode {
		case "off", "warning", "error":
		default:
			add("%s.mode %q is not supported (want off, warning, or error)", prefix, c.Mode)
		}
		if c.MinLength < 0 || c.MinLength > MaxPreMergeMinLength {
			add("%s.minLength %d is out of range (0..%d)", prefix, c.MinLength, MaxPreMergeMinLength)
		}
		if len(c.Pattern) > MaxPreMergePatternBytes {
			add("%s.pattern exceeds %d bytes", prefix, MaxPreMergePatternBytes)
		} else if c.Pattern != "" {
			if problem := preMergeGlobProblem(c.Pattern); problem != "" {
				add("%s.pattern %q %s", prefix, c.Pattern, problem)
			}
		}
		if len(c.Template) > MaxPreMergeTemplateBytes {
			add("%s.template exceeds %d bytes", prefix, MaxPreMergeTemplateBytes)
		}
		if len(c.RequiredSections) > MaxPreMergeSections {
			add("%s.requiredSections has %d entries (limit %d)", prefix, len(c.RequiredSections), MaxPreMergeSections)
		}
		for j, section := range c.RequiredSections {
			if strings.TrimSpace(section) == "" {
				add("%s.requiredSections[%d] is empty", prefix, j)
			} else if len(section) > MaxPreMergeSectionBytes {
				add("%s.requiredSections[%d] exceeds %d bytes", prefix, j, MaxPreMergeSectionBytes)
			}
		}
		if len(c.Paths) > MaxPreMergePaths {
			add("%s.paths has %d entries (limit %d)", prefix, len(c.Paths), MaxPreMergePaths)
		}
		for j, glob := range c.Paths {
			if problem := preMergeGlobProblem(glob); problem != "" {
				add("%s.paths[%d] %q %s", prefix, j, glob, problem)
			}
		}
		if len(c.CompanionPaths) > MaxPreMergePaths {
			add("%s.companionPaths has %d entries (limit %d)", prefix, len(c.CompanionPaths), MaxPreMergePaths)
		}
		for j, glob := range c.CompanionPaths {
			if problem := preMergeGlobProblem(glob); problem != "" {
				add("%s.companionPaths[%d] %q %s", prefix, j, glob, problem)
			}
		}
		// Kind-specific requirements keep every check deterministic and
		// explicit: path-based kinds name the companion evidence that
		// satisfies them, and the PR metadata kinds reject path fields
		// that could never apply.
		switch c.Kind {
		case PreMergeCheckKindChangelogDocs, PreMergeCheckKindMigrationSafety,
			PreMergeCheckKindSecuritySensitive, PreMergeCheckKindCustomPaths:
			if len(c.CompanionPaths) == 0 {
				add("%s.companionPaths is required for kind %q", prefix, c.Kind)
			}
			if c.Kind == PreMergeCheckKindCustomPaths && len(c.Paths) == 0 {
				add("%s.paths is required for kind %q", prefix, c.Kind)
			}
		case PreMergeCheckKindPRTitle, PreMergeCheckKindPRDescription, PreMergeCheckKindLinkedIssue,
			PreMergeCheckKindTestsUpdated:
			if len(c.Paths) > 0 || len(c.CompanionPaths) > 0 {
				add("%s.paths/companionPaths are not supported for kind %q", prefix, c.Kind)
			}
		}
	}
	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
}

func validPreMergeCheckID(id string) bool {
	if len(id) > MaxPreMergeCheckIDBytes {
		return false
	}
	for i, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '_' || r == '-':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return len(id) > 0
}

// preMergeGlobProblem returns why a configured glob is unsafe or invalid,
// or an empty string when it is acceptable. Globs are repository-relative
// path.Match patterns: no absolute paths, parent segments, backslashes or
// control characters, and they must compile.
func preMergeGlobProblem(glob string) string {
	if glob == "" {
		return "is required"
	}
	if len(glob) > MaxPreMergePatternBytes {
		return fmt.Sprintf("exceeds %d bytes", MaxPreMergePatternBytes)
	}
	if strings.HasPrefix(glob, "/") {
		return "must be repository-relative, not absolute"
	}
	for _, segment := range strings.Split(glob, "/") {
		if segment == ".." {
			return "must not contain .. segments"
		}
	}
	if strings.ContainsAny(glob, "\\") {
		return "must not contain backslashes"
	}
	for _, r := range glob {
		if r < 0x20 || r == 0x7f {
			return "must not contain control characters"
		}
	}
	if _, err := path.Match(glob, ""); err != nil {
		return fmt.Sprintf("is not a valid pattern: %v", err)
	}
	return ""
}
