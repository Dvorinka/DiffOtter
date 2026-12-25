// Package verify implements opt-in local verification scenarios: strictly
// validated operator-supplied configuration, deterministic scenario
// suggestion from repository layout, and bounded execution of explicitly
// allowlisted commands with timeout, output caps, secret redaction, and
// deterministic pass/fail evidence tied to exact base/head Git SHAs.
//
// DiffOtter never auto-loads scenario configuration from repository policy:
// the config file must be passed explicitly via --config so pull requests
// cannot inject commands. Commands execute locally under operator control
// with argv passed directly to exec (no shell interpretation). DiffOtter
// itself performs no network calls; a scenario with network=true requires
// the explicit --allow-network flag or is refused.
package verify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// SchemaVersion is the verify config and evidence JSON schema version.
const SchemaVersion = 1

const (
	// MaxConfigBytes bounds the scenario config file size.
	MaxConfigBytes = 64 * 1024
	// MaxScenarios bounds the number of scenarios in one config.
	MaxScenarios = 64
	// MaxArgv bounds the number of argv entries per scenario.
	MaxArgv = 32
	// MaxArgBytes bounds each argv entry size.
	MaxArgBytes = 2048
	// MaxTitleBytes bounds a scenario title.
	MaxTitleBytes = 256
	// DefaultTimeoutSeconds is the default scenario timeout.
	DefaultTimeoutSeconds = 60
	// MaxTimeoutSeconds bounds the scenario timeout.
	MaxTimeoutSeconds = 300
	// DefaultMaxOutputBytes is the default per-stream output cap.
	DefaultMaxOutputBytes = 65536
	// MaxMaxOutputBytes bounds the per-stream output cap.
	MaxMaxOutputBytes = 1048576
	// MaxAllowedExecutables bounds the allowlist size.
	MaxAllowedExecutables = 64
	// MaxExecutableBytes bounds each allowlist entry.
	MaxExecutableBytes = 512
)

// ErrInvalidConfig marks refusals caused by an invalid or missing config.
var ErrInvalidConfig = errors.New("invalid config")

// ErrScenarioNotFound marks a request for a scenario id not in the config.
var ErrScenarioNotFound = errors.New("scenario not found")

// ErrNotAllowed marks a refusal because the executable is not allowlisted
// or network access was not explicitly permitted.
var ErrNotAllowed = errors.New("not allowed")

// ErrStaleHead marks a refusal because the checkout head moved or does not
// match the expected or stored head.
var ErrStaleHead = errors.New("stale head")

var scenarioIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Config is the strict schemaVersion 1 scenario configuration. Unknown keys
// are rejected during load. The file must be passed explicitly; it is never
// auto-loaded from repository policy.
type Config struct {
	SchemaVersion      int        `json:"schemaVersion"`
	AllowedExecutables []string   `json:"allowedExecutables"`
	Scenarios          []Scenario `json:"scenarios"`
}

// Scenario is one named, bounded local command.
type Scenario struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Argv           []string `json:"argv"`
	Cwd            string   `json:"cwd,omitempty"`
	TimeoutSeconds int      `json:"timeoutSeconds,omitempty"`
	MaxOutputBytes int      `json:"maxOutputBytes,omitempty"`
	Network        bool     `json:"network,omitempty"`
}

// Effective returns the scenario with defaults applied.
func (s Scenario) Effective() Scenario {
	out := s
	if out.TimeoutSeconds <= 0 {
		out.TimeoutSeconds = DefaultTimeoutSeconds
	}
	if out.MaxOutputBytes <= 0 {
		out.MaxOutputBytes = DefaultMaxOutputBytes
	}
	if out.Cwd == "" {
		out.Cwd = "."
	}
	return out
}

// LoadConfig reads and strictly validates a scenario config file. The file
// must be at most MaxConfigBytes, decode as strict JSON (unknown keys
// rejected), carry schemaVersion 1, and pass all bound and allowlist checks.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: read %s: %v", ErrInvalidConfig, path, err)
	}
	if len(data) > MaxConfigBytes {
		return nil, fmt.Errorf("%w: config exceeds %d bytes", ErrInvalidConfig, MaxConfigBytes)
	}
	cfg, err := ParseConfig(data)
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

// ParseConfig strictly decodes and validates config bytes.
func ParseConfig(data []byte) (*Config, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var raw Config
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%w: trailing data after config object", ErrInvalidConfig)
	}
	if err := ValidateConfig(&raw); err != nil {
		return nil, err
	}
	return &raw, nil
}

// ValidateConfig enforces every bound and the executable allowlist.
func ValidateConfig(cfg *Config) error {
	if cfg.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: schemaVersion must be %d", ErrInvalidConfig, SchemaVersion)
	}
	if len(cfg.AllowedExecutables) > MaxAllowedExecutables {
		return fmt.Errorf("%w: allowedExecutables exceeds %d entries", ErrInvalidConfig, MaxAllowedExecutables)
	}
	allowed := make(map[string]struct{}, len(cfg.AllowedExecutables))
	for _, exe := range cfg.AllowedExecutables {
		trimmed := strings.TrimSpace(exe)
		if trimmed == "" {
			return fmt.Errorf("%w: allowedExecutables contains an empty entry", ErrInvalidConfig)
		}
		if len(trimmed) > MaxExecutableBytes {
			return fmt.Errorf("%w: allowedExecutables entry exceeds %d bytes", ErrInvalidConfig, MaxExecutableBytes)
		}
		if strings.ContainsAny(trimmed, "\n\r\x00") {
			return fmt.Errorf("%w: allowedExecutables entry contains control characters", ErrInvalidConfig)
		}
		allowed[trimmed] = struct{}{}
	}
	if len(cfg.Scenarios) > MaxScenarios {
		return fmt.Errorf("%w: scenarios exceeds %d entries", ErrInvalidConfig, MaxScenarios)
	}
	seen := make(map[string]struct{}, len(cfg.Scenarios))
	for i, sc := range cfg.Scenarios {
		if err := validateScenario(&sc, allowed, seen); err != nil {
			return fmt.Errorf("%w: scenario %d: %v", ErrInvalidConfig, i, err)
		}
		seen[sc.ID] = struct{}{}
		cfg.Scenarios[i] = sc
	}
	return nil
}

func validateScenario(sc *Scenario, allowed map[string]struct{}, seen map[string]struct{}) error {
	id := strings.TrimSpace(sc.ID)
	if !scenarioIDPattern.MatchString(id) {
		return fmt.Errorf("id %q must match ^[a-z0-9][a-z0-9_-]{0,63}$", sc.ID)
	}
	if _, dup := seen[id]; dup {
		return fmt.Errorf("duplicate id %q", id)
	}
	sc.ID = id
	if len(sc.Title) > MaxTitleBytes {
		return fmt.Errorf("title exceeds %d bytes", MaxTitleBytes)
	}
	if len(sc.Argv) == 0 {
		return fmt.Errorf("argv is required")
	}
	if len(sc.Argv) > MaxArgv {
		return fmt.Errorf("argv exceeds %d entries", MaxArgv)
	}
	for j, arg := range sc.Argv {
		if len(arg) > MaxArgBytes {
			return fmt.Errorf("argv[%d] exceeds %d bytes", j, MaxArgBytes)
		}
		if strings.ContainsAny(arg, "\x00") {
			return fmt.Errorf("argv[%d] contains a NUL byte", j)
		}
	}
	exe := sc.Argv[0]
	if _, ok := allowed[exe]; !ok {
		if _, ok := allowed[filepath.Base(exe)]; !ok {
			return fmt.Errorf("executable %q is not in allowedExecutables", exe)
		}
	}
	if sc.TimeoutSeconds < 0 || sc.TimeoutSeconds > MaxTimeoutSeconds {
		return fmt.Errorf("timeoutSeconds must be 0 (default %d) or 1..%d", DefaultTimeoutSeconds, MaxTimeoutSeconds)
	}
	if sc.MaxOutputBytes < 0 || sc.MaxOutputBytes > MaxMaxOutputBytes {
		return fmt.Errorf("maxOutputBytes must be 0 (default %d) or 1..%d", DefaultMaxOutputBytes, MaxMaxOutputBytes)
	}
	if sc.Cwd != "" {
		if err := ValidateCwd(sc.Cwd); err != nil {
			return err
		}
	}
	return nil
}

// ValidateCwd rejects absolute paths, parent traversal, and control
// characters in a scenario working directory. Symlink escape is checked at
// run time against the resolved repository root.
func ValidateCwd(cwd string) error {
	trimmed := strings.TrimSpace(cwd)
	if trimmed == "" {
		return nil
	}
	if filepath.IsAbs(trimmed) {
		return fmt.Errorf("cwd %q must be repository-relative", cwd)
	}
	clean := filepath.Clean(trimmed)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("cwd %q escapes the repository", cwd)
	}
	if strings.ContainsAny(trimmed, "\n\r\x00") {
		return fmt.Errorf("cwd contains control characters")
	}
	return nil
}

// FindScenario returns the scenario with the given id or ErrScenarioNotFound.
func (c *Config) FindScenario(id string) (*Scenario, error) {
	for i := range c.Scenarios {
		if c.Scenarios[i].ID == id {
			sc := c.Scenarios[i].Effective()
			return &sc, nil
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrScenarioNotFound, id)
}
