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
)

// Policy is the repository policy file. Only review policy keys are accepted;
// execution settings and secrets stay operator-owned.
type Policy struct {
	SchemaVersion int           `json:"schemaVersion"`
	FailOn        string        `json:"failOn,omitempty"`
	Suppressions  []Suppression `json:"suppressions,omitempty"`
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
	switch p.FailOn {
	case "", "none", "info", "warning", "error":
	default:
		add("failOn %q is not supported (want none, info, warning, or error)", p.FailOn)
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
				err.Error() + " (allowed keys: schemaVersion, failOn, suppressions with category, path, reason)",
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

// EffectiveFailOn returns the configured fail-on threshold or "none".
func (p *Policy) EffectiveFailOn() string {
	if p == nil || p.FailOn == "" {
		return "none"
	}
	return p.FailOn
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
