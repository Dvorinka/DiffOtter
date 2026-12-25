// Package parcelot implements the opt-in Parcelot/HEXU tool bridge. When an
// operator explicitly configures a pinned local or self-hosted Parcelot
// HTTPS API URL (or an exported file path), the bridge reads bounded project
// scan findings and dependency context and normalizes them into a SARIF
// 2.1.0 document compatible with internal/sarifingest, so the results flow
// through the existing R30-04 ingestion into runs and the R30-13 security
// posture. Unset configuration means zero network calls and zero behavior
// change. DiffOtter never executes tools named in Parcelot data; it only
// reads untrusted result data. The configured token is sent only to the
// pinned URL and is never logged, echoed or included in errors.
package parcelot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
)

const (
	// SchemaVersion is the bounded Parcelot export/API response schema
	// version this bridge reads.
	SchemaVersion = 1
	// MaxExportBytes bounds one export file or one API page response.
	MaxExportBytes = 4 * 1024 * 1024
	// MaxTotalBytes bounds the sum of all fetched API pages.
	MaxTotalBytes = 16 * 1024 * 1024
	// MaxPages bounds API pagination.
	MaxPages = 20
	// MaxFindings bounds scan findings accepted across all pages.
	MaxFindings = 500
	// MaxDependencies bounds dependency entries accepted across all pages.
	MaxDependencies = 500
	// MaxVulnsPerDependency bounds vulnerability records per dependency.
	MaxVulnsPerDependency = 100
	// MaxTextBytes bounds a normalized message, title or summary.
	MaxTextBytes = 2000
	// MaxPathBytes bounds a repository-relative path or manifest path.
	MaxPathBytes = 1024
	// MaxRuleIDBytes bounds a rule identifier.
	MaxRuleIDBytes = 96
	// MaxProjectBytes bounds the project identifier.
	MaxProjectBytes = 128
	// MaxTokenBytes bounds the configured API token.
	MaxTokenBytes = 512
)

// Config is the resolved opt-in Parcelot bridge configuration. URL and File
// are mutually exclusive sources; unset means disabled.
type Config struct {
	URL     string
	Token   string
	Project string
	File    string
}

// Enabled reports whether the bridge is explicitly configured.
func (c Config) Enabled() bool {
	return strings.TrimSpace(c.URL) != "" || strings.TrimSpace(c.File) != ""
}

// Validate checks the bridge configuration without any network I/O.
func (c Config) Validate() error {
	url := strings.TrimSpace(c.URL)
	file := strings.TrimSpace(c.File)
	if url != "" && file != "" {
		return errors.New("parcelot URL and file are mutually exclusive (configure one source)")
	}
	if url != "" {
		if err := configstore.ValidateEndpointURL("parcelotUrl", url, false); err != nil {
			return err
		}
		if strings.TrimSpace(c.Project) == "" {
			return errors.New("parcelot project is required when the API URL is configured")
		}
	}
	if project := strings.TrimSpace(c.Project); len(project) > MaxProjectBytes {
		return fmt.Errorf("parcelot project is %d bytes (limit %d)", len(project), MaxProjectBytes)
	}
	if token := c.Token; token != "" {
		if len(token) > MaxTokenBytes {
			return fmt.Errorf("parcelot token is %d bytes (limit %d)", len(token), MaxTokenBytes)
		}
		for _, r := range token {
			if r <= 0x20 || r == 0x7f {
				return errors.New("parcelot token must contain only visible non-space characters")
			}
		}
	}
	return nil
}

// Export is the bounded Parcelot export/API response schema (schemaVersion
// 1). Unknown fields, malformed JSON, trailing data and over-limit counts
// fail explicitly, never clean.
type Export struct {
	SchemaVersion int          `json:"schemaVersion"`
	Project       string       `json:"project,omitempty"`
	Findings      []Finding    `json:"findings,omitempty"`
	Dependencies  []Dependency `json:"dependencies,omitempty"`
	// Page and TotalPages carry API pagination metadata. Page responses
	// repeat the schema fields above per page.
	Page       int `json:"page,omitempty"`
	TotalPages int `json:"totalPages,omitempty"`
}

// Finding is one project scan finding.
type Finding struct {
	RuleID    string `json:"ruleId"`
	Title     string `json:"title,omitempty"`
	Severity  string `json:"severity,omitempty"`
	Message   string `json:"message,omitempty"`
	Path      string `json:"path,omitempty"`
	StartLine int    `json:"startLine,omitempty"`
	EndLine   int    `json:"endLine,omitempty"`
}

// Dependency is one dependency context entry with optional known
// vulnerabilities.
type Dependency struct {
	Name            string `json:"name"`
	Version         string `json:"version,omitempty"`
	Ecosystem       string `json:"ecosystem,omitempty"`
	ManifestPath    string `json:"manifestPath,omitempty"`
	Vulnerabilities []Vuln `json:"vulnerabilities,omitempty"`
}

// Vuln is one known vulnerability affecting a dependency.
type Vuln struct {
	ID       string `json:"id"`
	Severity string `json:"severity,omitempty"`
	Summary  string `json:"summary,omitempty"`
}

// ParseExport strictly decodes and bounds one export document or API page.
func ParseExport(data []byte) (*Export, error) {
	if len(data) == 0 {
		return nil, errors.New("parcelot export is empty")
	}
	if len(data) > MaxExportBytes {
		return nil, fmt.Errorf("parcelot export is %d bytes (limit %d)", len(data), MaxExportBytes)
	}
	if !utf8.Valid(data) {
		return nil, errors.New("parcelot export is not valid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var exp Export
	if err := dec.Decode(&exp); err != nil {
		return nil, fmt.Errorf("malformed parcelot export JSON: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("parcelot export has trailing data after the JSON document")
	}
	if exp.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("unsupported parcelot schemaVersion %d (want %d)", exp.SchemaVersion, SchemaVersion)
	}
	if exp.Page < 0 || exp.TotalPages < 0 {
		return nil, errors.New("parcelot export has negative pagination fields")
	}
	if exp.TotalPages > MaxPages {
		return nil, fmt.Errorf("parcelot export reports %d pages (limit %d)", exp.TotalPages, MaxPages)
	}
	if len(exp.Findings) > MaxFindings {
		return nil, fmt.Errorf("parcelot export has %d findings (limit %d)", len(exp.Findings), MaxFindings)
	}
	if len(exp.Dependencies) > MaxDependencies {
		return nil, fmt.Errorf("parcelot export has %d dependencies (limit %d)", len(exp.Dependencies), MaxDependencies)
	}
	for i, f := range exp.Findings {
		if strings.TrimSpace(f.RuleID) == "" {
			return nil, fmt.Errorf("parcelot finding %d has an empty ruleId", i)
		}
		if len(f.RuleID) > MaxRuleIDBytes {
			return nil, fmt.Errorf("parcelot finding %d ruleId is %d bytes (limit %d)", i, len(f.RuleID), MaxRuleIDBytes)
		}
		if f.StartLine < 0 || f.EndLine < 0 {
			return nil, fmt.Errorf("parcelot finding %d has negative line numbers", i)
		}
	}
	for i, d := range exp.Dependencies {
		if strings.TrimSpace(d.Name) == "" {
			return nil, fmt.Errorf("parcelot dependency %d has an empty name", i)
		}
		if len(d.Vulnerabilities) > MaxVulnsPerDependency {
			return nil, fmt.Errorf("parcelot dependency %d has %d vulnerabilities (limit %d)", i, len(d.Vulnerabilities), MaxVulnsPerDependency)
		}
	}
	return &exp, nil
}

// MergePage appends one fetched API page into the accumulated export,
// enforcing the total caps across pages.
func (e *Export) MergePage(page *Export) error {
	if len(e.Findings)+len(page.Findings) > MaxFindings {
		return fmt.Errorf("parcelot pages exceed %d findings (limit %d)", len(e.Findings)+len(page.Findings), MaxFindings)
	}
	if len(e.Dependencies)+len(page.Dependencies) > MaxDependencies {
		return fmt.Errorf("parcelot pages exceed %d dependencies (limit %d)", len(e.Dependencies)+len(page.Dependencies), MaxDependencies)
	}
	e.Findings = append(e.Findings, page.Findings...)
	e.Dependencies = append(e.Dependencies, page.Dependencies...)
	if e.Project == "" {
		e.Project = page.Project
	}
	return nil
}
