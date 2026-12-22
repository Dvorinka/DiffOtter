// Package configstore reads and writes DiffOtter's operator configuration file.
// This file holds execution settings and secrets (provider keys, GitHub App
// credentials, webhook secret, DSN) and is operator-owned: it is intentionally
// excluded from the repository policy file (.diffotter.json) and should not be
// committed to version control. Env vars take precedence over config file
// values; the setup command writes this file interactively.
package configstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FileName is the default operator config file name. It lives next to the
// repository and must be gitignored by the operator (it contains secrets).
const FileName = ".diffotter.config.json"

// DefaultPath resolves the config file path: DIFFOTTER_CONFIG env var wins,
// otherwise .diffotter.config.json in the current working directory.
func DefaultPath() string {
	if v := strings.TrimSpace(os.Getenv("DIFFOTTER_CONFIG")); v != "" {
		return v
	}
	return FileName
}

// Config is the operator-facing configuration. All fields are optional; unset
// values fall back to env vars then defaults elsewhere in the codebase.
type Config struct {
	// Provider
	ProviderURL          string   `json:"providerUrl,omitempty"`
	ProviderModel        string   `json:"providerModel,omitempty"`
	ProviderAPIKey       string   `json:"providerApiKey,omitempty"`
	ProviderAllowPrivate bool     `json:"providerAllowPrivateHttp,omitempty"`
	FallbackModels       []string `json:"fallbackModels,omitempty"`
	FallbackURL          string   `json:"fallbackProviderUrl,omitempty"`
	FallbackAPIKey       string   `json:"fallbackProviderApiKey,omitempty"`
	// GitHub App
	GitHubAppID          string `json:"githubAppId,omitempty"`
	GitHubAppPrivateKey  string `json:"githubAppPrivateKey,omitempty"`
	GitHubWebhookSecret  string `json:"githubWebhookSecret,omitempty"`
	GitHubAPIBaseURL     string `json:"githubApiBaseUrl,omitempty"`
	GitHubInstallationID int64  `json:"githubInstallationId,omitempty"`
	// Database
	DSN string `json:"dsn,omitempty"`
	// Publishing
	PublishEnabled   bool   `json:"publishEnabled,omitempty"`
	AutoPublishMode  string `json:"autoPublishMode,omitempty"`
}

// Read loads and decodes the config file at path. A missing file is not an
// error; it returns a zero Config.
func Read(path string) (Config, error) {
	if path == "" {
		path = DefaultPath()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, nil
		}
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	return cfg, nil
}

// Write persists cfg to path as formatted JSON with restrictive permissions
// (0o600) because it may contain secrets.
func Write(path string, cfg Config) error {
	if path == "" {
		path = DefaultPath()
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create config dir: %w", err)
		}
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	return nil
}

// Redacted returns a copy of cfg with secrets blanked for safe display.
func Redacted(cfg Config) Config {
	out := cfg
	if out.ProviderAPIKey != "" {
		out.ProviderAPIKey = "***"
	}
	if out.FallbackAPIKey != "" {
		out.FallbackAPIKey = "***"
	}
	if out.GitHubAppPrivateKey != "" {
		out.GitHubAppPrivateKey = "***"
	}
	if out.GitHubWebhookSecret != "" {
		out.GitHubWebhookSecret = "***"
	}
	return out
}
