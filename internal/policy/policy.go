// Package policy loads and validates DiffOtter's local review policy file.
package policy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	// FileName is the policy file discovered in a repository.
	FileName = ".diffotter.json"
	// SchemaVersion is the policy schema this build accepts.
	SchemaVersion = 1
	// MaxFileBytes bounds a policy file read.
	MaxFileBytes = 64 * 1024
	// MaxContextRepositories bounds the related repositories one policy may name.
	MaxContextRepositories = 3
	// MaxContextFilesPerRepository bounds the explicitly requested files per
	// related repository.
	MaxContextFilesPerRepository = 8
	// MaxContextNameBytes bounds one repository name or file path in policy.
	MaxContextNameBytes = 512
)

// Policy is the repository policy file. Only review policy keys are accepted;
// execution settings and secrets stay operator-owned.
type Policy struct {
	SchemaVersion    int                     `json:"schemaVersion"`
	Profile          string                  `json:"profile,omitempty"`
	FailOn           string                  `json:"failOn,omitempty"`
	MinSeverity      string                  `json:"minSeverity,omitempty"`
	Suppressions     []Suppression           `json:"suppressions,omitempty"`
	Context          *ContextPolicy          `json:"context,omitempty"`
	Suggestions      *SuggestionsPolicy      `json:"suggestions,omitempty"`
	Docstrings       *DocstringsPolicy       `json:"docstrings,omitempty"`
	Output           *OutputPolicy           `json:"output,omitempty"`
	PreMergeChecks   *PreMergeChecksPolicy   `json:"preMergeChecks,omitempty"`
	FinishingTouches *FinishingTouchesPolicy `json:"finishingTouches,omitempty"`
}

// DocstringsPolicy opts into deterministic Go docstring suggestions for
// changed functions. It is off by default. Suggestions are data for human
// review only: DiffOtter never edits files, commits, or pushes them.
type DocstringsPolicy struct {
	Enabled bool `json:"enabled,omitempty"`
}

// Named review profiles. Profiles are opt-in defaults layered through policy
// precedence: an explicit failOn or minSeverity in the same layer overrides
// the profile default, and higher-precedence layers override lower ones.
const (
	ProfileQuiet     = "quiet"
	ProfileChill     = "chill"
	ProfileAssertive = "assertive"
)

// ProfileSpec describes one named review profile's deterministic thresholds.
// MinSeverity is the lowest finding severity kept active; lower-severity
// findings move to suppressed with an explicit reason so nothing is hidden.
type ProfileSpec struct {
	Name        string `json:"name"`
	FailOn      string `json:"failOn"`
	MinSeverity string `json:"minSeverity"`
	Summary     string `json:"summary"`
}

var profileOrder = []string{ProfileQuiet, ProfileChill, ProfileAssertive}

var profileSpecs = map[string]ProfileSpec{
	ProfileQuiet: {
		Name:        ProfileQuiet,
		FailOn:      "error",
		MinSeverity: "error",
		Summary:     "Only error findings stay active and fail the review; warnings and info are suppressed with an explicit reason.",
	},
	ProfileChill: {
		Name:        ProfileChill,
		FailOn:      "warning",
		MinSeverity: "warning",
		Summary:     "Warning and error findings stay active and warnings fail the review; info is suppressed with an explicit reason.",
	},
	ProfileAssertive: {
		Name:        ProfileAssertive,
		FailOn:      "info",
		MinSeverity: "info",
		Summary:     "All findings stay active and any finding (including info) fails the review.",
	},
}

// Profile returns the named profile specification.
func Profile(name string) (ProfileSpec, bool) {
	spec, ok := profileSpecs[strings.TrimSpace(name)]
	return spec, ok
}

// Profiles returns the supported profile specifications in deterministic order.
func Profiles() []ProfileSpec {
	out := make([]ProfileSpec, 0, len(profileOrder))
	for _, name := range profileOrder {
		out = append(out, profileSpecs[name])
	}
	return out
}

// SuggestionsPolicy opts into deterministic fix suggestions. It is off by
// default: an absent suggestions section means no suggestions are generated
// and existing policy files are unchanged. When enabled, the engine attaches
// validated, line-anchored unified diff hunks to supported findings. The
// suggestions are data for a human to copy and apply manually; DiffOtter
// never applies, commits, or pushes them.
type SuggestionsPolicy struct {
	Enabled bool `json:"enabled,omitempty"`
}

// ContextPolicy names bounded cross-repository context for provider reviews.
// It is off by default: an absent context means the worker makes no
// related-repository requests. Named repositories must sit in the same
// workspace and installation as the reviewed repository; the worker refuses
// anything else without fetching.
type ContextPolicy struct {
	Repositories []RelatedRepository `json:"repositories,omitempty"`
}

// RelatedRepository names one related repository and the exact
// repository-relative files to fetch from it. Files are exact paths, not
// glob patterns: the bounded selection policy never lists or indexes
// repository contents.
type RelatedRepository struct {
	Repository string   `json:"repository"`
	Files      []string `json:"files"`
}

// Suppression withholds matching findings and records why.
type Suppression struct {
	Category string `json:"category"`
	Path     string `json:"path,omitempty"`
	Reason   string `json:"reason"`
}

// ValidationError reports every problem found in a policy file.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return "invalid policy: " + strings.Join(e.Problems, "; ")
}

// Validate checks the policy and returns every problem found.
func (p *Policy) Validate() error {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	if p.SchemaVersion != SchemaVersion {
		add("schemaVersion %d is not supported (want %d)", p.SchemaVersion, SchemaVersion)
	}
	if p.Profile != "" {
		if _, ok := Profile(p.Profile); !ok {
			add("profile %q is not supported (want quiet, chill, or assertive)", p.Profile)
		}
	}
	switch p.FailOn {
	case "", "none", "info", "warning", "error":
	default:
		add("failOn %q is not supported (want none, info, warning, or error)", p.FailOn)
	}
	switch p.MinSeverity {
	case "", "info", "warning", "error":
	default:
		add("minSeverity %q is not supported (want info, warning, or error)", p.MinSeverity)
	}
	for i, s := range p.Suppressions {
		if strings.TrimSpace(s.Category) == "" {
			add("suppressions[%d].category is required", i)
		}
		if strings.TrimSpace(s.Reason) == "" {
			add("suppressions[%d].reason is required", i)
		}
		if s.Path != "" {
			if strings.HasPrefix(s.Path, "/") || hasParentSegment(s.Path) {
				add("suppressions[%d].path %q must be a repository-relative pattern without ..", i, s.Path)
			} else if _, err := path.Match(s.Path, ""); err != nil {
				add("suppressions[%d].path %q is not a valid pattern: %v", i, s.Path, err)
			}
		}
	}
	if p.Context != nil {
		validateContext(p.Context, add)
	}
	if p.Output != nil {
		if err := p.Output.Validate(); err != nil {
			if ve, ok := err.(*ValidationError); ok {
				problems = append(problems, ve.Problems...)
			} else {
				add("%v", err)
			}
		}
	}
	if p.PreMergeChecks != nil {
		if err := p.PreMergeChecks.Validate(); err != nil {
			if ve, ok := err.(*ValidationError); ok {
				problems = append(problems, ve.Problems...)
			} else {
				add("%v", err)
			}
		}
	}
	if p.FinishingTouches != nil {
		if err := p.FinishingTouches.Validate(); err != nil {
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

func hasParentSegment(p string) bool {
	for _, segment := range strings.Split(p, "/") {
		if segment == ".." {
			return true
		}
	}
	return false
}

// validateContext checks the additive cross-repository context section.
func validateContext(c *ContextPolicy, add func(format string, args ...any)) {
	if len(c.Repositories) > MaxContextRepositories {
		add("context.repositories has %d entries (limit %d)", len(c.Repositories), MaxContextRepositories)
	}
	seenRepos := make(map[string]struct{}, len(c.Repositories))
	for i, repo := range c.Repositories {
		prefix := fmt.Sprintf("context.repositories[%d]", i)
		name := strings.TrimSpace(repo.Repository)
		if problem := contextRepositoryNameProblem(name); problem != "" {
			add("%s.repository %q %s", prefix, repo.Repository, problem)
		} else if _, dup := seenRepos[name]; dup {
			add("%s.repository %q is duplicated", prefix, name)
		} else {
			seenRepos[name] = struct{}{}
		}
		if len(repo.Files) == 0 {
			add("%s.files is required (at least one exact repository-relative path)", prefix)
		}
		if len(repo.Files) > MaxContextFilesPerRepository {
			add("%s.files has %d entries (limit %d)", prefix, len(repo.Files), MaxContextFilesPerRepository)
		}
		seenFiles := make(map[string]struct{}, len(repo.Files))
		for j, file := range repo.Files {
			if problem := contextFilePathProblem(file); problem != "" {
				add("%s.files[%d] %q %s", prefix, j, file, problem)
			} else if _, dup := seenFiles[file]; dup {
				add("%s.files[%d] %q is duplicated", prefix, j, file)
			} else {
				seenFiles[file] = struct{}{}
			}
		}
	}
}

// contextRepositoryNameProblem returns a description of why a related
// repository name is invalid, or an empty string when it is acceptable.
// Names are slash-separated namespace paths (owner/name, or nested group
// paths for GitLab) without empty, dot, or parent segments.
func contextRepositoryNameProblem(name string) string {
	if name == "" {
		return "is required"
	}
	if len(name) > MaxContextNameBytes {
		return fmt.Sprintf("exceeds %d bytes", MaxContextNameBytes)
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") {
		return "must not start or end with /"
	}
	for _, segment := range strings.Split(name, "/") {
		switch segment {
		case "", ".", "..":
			return "must not contain empty, . or .. segments"
		}
		if strings.ContainsAny(segment, "\\ \t\r\n") {
			return "must not contain backslashes or whitespace"
		}
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "must not contain control characters"
		}
	}
	return ""
}

// contextFilePathProblem returns a description of why a requested file path
// is invalid, or an empty string when it is acceptable. Files are exact
// repository-relative paths: no absolute paths, parent or dot segments,
// backslashes, control characters, or glob metacharacters, so fetching
// never needs to list or index repository contents.
func contextFilePathProblem(file string) string {
	if file == "" {
		return "is required"
	}
	if len(file) > MaxContextNameBytes {
		return fmt.Sprintf("exceeds %d bytes", MaxContextNameBytes)
	}
	if strings.HasPrefix(file, "/") {
		return "must be repository-relative, not absolute"
	}
	if strings.HasSuffix(file, "/") {
		return "must name a file, not a directory"
	}
	if strings.ContainsAny(file, "*?[") {
		return "must be an exact path, not a glob pattern"
	}
	for _, segment := range strings.Split(file, "/") {
		switch segment {
		case "", ".", "..":
			return "must not contain empty, . or .. segments"
		}
	}
	if strings.ContainsAny(file, "\\") {
		return "must not contain backslashes"
	}
	for _, r := range file {
		if r < 0x20 || r == 0x7f {
			return "must not contain control characters"
		}
	}
	return ""
}

// Parse decodes and validates policy JSON. Unknown keys are rejected so
// execution settings and secrets cannot be smuggled into repository policy.
func Parse(data []byte) (*Policy, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var p Policy
	if err := dec.Decode(&p); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, &ValidationError{Problems: []string{"policy file is empty"}}
		}
		if strings.Contains(err.Error(), "unknown field") {
			return nil, &ValidationError{Problems: []string{
				err.Error() + " (allowed keys: schemaVersion, profile, failOn, minSeverity, suppressions with category, path, reason, context with repositories, suggestions with enabled, docstrings with enabled, output with sections/tone/language/formattingNotes/prMessageTemplate/inlineCommentTemplate/pathInstructions/appearance with look/heroImageBaseUrl/artwork/charts/scorecard/labels/codeContext/applySuggestions/changeMap/agentView/findings/findingsShown/note, preMergeChecks with checks, finishingTouches with enabled/recipes/instructions)",
			}}
		}
		return nil, &ValidationError{Problems: []string{"malformed policy JSON: " + err.Error()}}
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, &ValidationError{Problems: []string{"policy file has trailing data after the JSON object"}}
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

// Load reads, decodes, and validates one policy file.
func Load(file string) (*Policy, error) {
	info, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if info.Size() > MaxFileBytes {
		return nil, &ValidationError{Problems: []string{
			fmt.Sprintf("policy file is %d bytes (limit %d)", info.Size(), MaxFileBytes),
		}}
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Discover walks from dir up to repoRoot inclusive and returns the first
// policy file path, or an empty string when none exists.
func Discover(dir, repoRoot string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", err
	}
	for {
		candidate := filepath.Join(dir, FileName)
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			return candidate, nil
		}
		if dir == root {
			return "", nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil
		}
		dir = parent
	}
}

// Revision identifies the effective policy content deterministically.
func (p *Policy) Revision() string {
	if p == nil {
		return ""
	}
	encoded, _ := json.Marshal(p)
	sum := sha256.Sum256(encoded)
	return "policy_" + hex.EncodeToString(sum[:8])
}

// EffectiveFailOn returns the configured fail-on threshold, the profile
// default when a profile is selected without an explicit failOn, or "none".
func (p *Policy) EffectiveFailOn() string {
	if p == nil {
		return "none"
	}
	if p.FailOn != "" {
		return p.FailOn
	}
	if spec, ok := Profile(p.Profile); ok {
		return spec.FailOn
	}
	return "none"
}

// EffectiveMinSeverity returns the lowest finding severity kept active: an
// explicit minSeverity, the profile default when selected, or "info" when
// unconfigured (all findings stay active).
func (p *Policy) EffectiveMinSeverity() string {
	if p == nil {
		return "info"
	}
	if p.MinSeverity != "" {
		return p.MinSeverity
	}
	if spec, ok := Profile(p.Profile); ok {
		return spec.MinSeverity
	}
	return "info"
}

// Match returns the first suppression matching the category and path.
func (p *Policy) Match(category, filePath string) (Suppression, bool) {
	if p == nil {
		return Suppression{}, false
	}
	for _, s := range p.Suppressions {
		if s.Category != category {
			continue
		}
		if s.Path == "" {
			return s, true
		}
		if matched, err := path.Match(s.Path, filePath); err == nil && matched {
			return s, true
		}
	}
	return Suppression{}, false
}
