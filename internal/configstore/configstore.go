// Package configstore reads and writes DiffOtter's operator configuration file.
// This file holds execution settings and secrets (provider keys, GitHub App
// credentials, webhook secret, DSN, API token) and is operator-owned: it is
// intentionally excluded from the repository policy file (.diffotter.json) and
// should not be committed to version control. Env vars take precedence over
// config file values; CLI flags take precedence over both.
package configstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// FileName is the default operator config file name. It lives next to the
// repository and must be gitignored by the operator (it contains secrets).
const FileName = ".diffotter.config.json"

// RedactedPlaceholder masks secret values when returning config over API or UI.
const RedactedPlaceholder = "***"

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
	// Database & API
	DSN        string `json:"dsn,omitempty"`
	APIToken   string `json:"apiToken,omitempty"`
	APIBaseURL string `json:"apiBaseUrl,omitempty"`
	// Publishing
	PublishEnabled  bool   `json:"publishEnabled,omitempty"`
	AutoPublishMode string `json:"autoPublishMode,omitempty"`
}

// SecretStatus reports whether each secret field is populated without exposing values.
type SecretStatus struct {
	ProviderAPIKeySet      bool `json:"providerApiKeySet"`
	FallbackAPIKeySet      bool `json:"fallbackProviderApiKeySet"`
	GitHubAppPrivateKeySet bool `json:"githubAppPrivateKeySet"`
	GitHubWebhookSecretSet bool `json:"githubWebhookSecretSet"`
	APITokenSet            bool `json:"apiTokenSet"`
	DSNSet                 bool `json:"dsnSet"`
}

// ClearSecrets marks secret fields to explicitly remove during MergeUpdate.
type ClearSecrets struct {
	ProviderAPIKey      bool `json:"providerApiKey,omitempty"`
	FallbackAPIKey      bool `json:"fallbackProviderApiKey,omitempty"`
	GitHubAppPrivateKey bool `json:"githubAppPrivateKey,omitempty"`
	GitHubWebhookSecret bool `json:"githubWebhookSecret,omitempty"`
	APIToken            bool `json:"apiToken,omitempty"`
	DSN                 bool `json:"dsn,omitempty"`
}

var (
	reLibPQQuotedPassword   = regexp.MustCompile(`(?i)(\bpassword\s*=\s*)'(?:\\'|[^'])*'`)
	reLibPQUnquotedPassword = regexp.MustCompile(`(?i)(\bpassword\s*=\s*)[^\s']+`)
	reURLPassword           = regexp.MustCompile(`(?i)(postgres(?:ql)?://[^:/\s@]+:)([^@\s]+)(@)`)
)

// RedactDSN masks passwords in libpq keyword/value DSNs and postgres URLs while
// keeping host, port, user, and database visible for diagnostics.
func RedactDSN(dsn string) string {
	if strings.TrimSpace(dsn) == "" {
		return ""
	}
	out := dsn
	out = reURLPassword.ReplaceAllString(out, "${1}"+RedactedPlaceholder+"${3}")
	out = reLibPQQuotedPassword.ReplaceAllString(out, "${1}'"+RedactedPlaceholder+"'")
	// Only replace unquoted password= when it wasn't just replaced as quoted.
	if out == dsn {
		out = reLibPQUnquotedPassword.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	}
	return out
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

// Redacted returns a copy of cfg with secrets and DSN passwords masked for safe display.
func Redacted(cfg Config) Config {
	out := cfg
	if out.ProviderAPIKey != "" {
		out.ProviderAPIKey = RedactedPlaceholder
	}
	if out.FallbackAPIKey != "" {
		out.FallbackAPIKey = RedactedPlaceholder
	}
	if out.GitHubAppPrivateKey != "" {
		out.GitHubAppPrivateKey = RedactedPlaceholder
	}
	if out.GitHubWebhookSecret != "" {
		out.GitHubWebhookSecret = RedactedPlaceholder
	}
	if out.APIToken != "" {
		out.APIToken = RedactedPlaceholder
	}
	if out.DSN != "" {
		out.DSN = RedactDSN(out.DSN)
	}
	return out
}

// StatusOf reports presence of each secret field without revealing contents.
func StatusOf(cfg Config) SecretStatus {
	return SecretStatus{
		ProviderAPIKeySet:      strings.TrimSpace(cfg.ProviderAPIKey) != "",
		FallbackAPIKeySet:      strings.TrimSpace(cfg.FallbackAPIKey) != "",
		GitHubAppPrivateKeySet: strings.TrimSpace(cfg.GitHubAppPrivateKey) != "",
		GitHubWebhookSecretSet: strings.TrimSpace(cfg.GitHubWebhookSecret) != "",
		APITokenSet:            strings.TrimSpace(cfg.APIToken) != "",
		DSNSet:                 strings.TrimSpace(cfg.DSN) != "",
	}
}

func mergeSecret(existing, incoming string, clear bool) string {
	if clear {
		return ""
	}
	trimmed := strings.TrimSpace(incoming)
	if trimmed == "" || trimmed == RedactedPlaceholder {
		return existing
	}
	return incoming
}

// MergeUpdate applies incoming config changes over existing while preserving
// stored secrets whenever incoming leaves them blank or sends the redacted
// placeholder, unless the matching clear flag is set.
func MergeUpdate(existing, incoming Config, clear ClearSecrets) Config {
	out := incoming
	out.ProviderURL = strings.TrimSpace(incoming.ProviderURL)
	out.ProviderModel = strings.TrimSpace(incoming.ProviderModel)
	out.FallbackURL = strings.TrimSpace(incoming.FallbackURL)
	out.GitHubAppID = strings.TrimSpace(incoming.GitHubAppID)
	out.GitHubAPIBaseURL = strings.TrimSpace(incoming.GitHubAPIBaseURL)
	out.APIBaseURL = strings.TrimSpace(incoming.APIBaseURL)
	out.AutoPublishMode = strings.ToLower(strings.TrimSpace(incoming.AutoPublishMode))
	if out.AutoPublishMode == "" {
		out.AutoPublishMode = "off"
	}
	if len(incoming.FallbackModels) > 0 {
		cleaned := make([]string, 0, len(incoming.FallbackModels))
		for _, m := range incoming.FallbackModels {
			if t := strings.TrimSpace(m); t != "" {
				cleaned = append(cleaned, t)
			}
		}
		out.FallbackModels = cleaned
	} else {
		out.FallbackModels = nil
	}

	out.ProviderAPIKey = mergeSecret(existing.ProviderAPIKey, incoming.ProviderAPIKey, clear.ProviderAPIKey)
	out.FallbackAPIKey = mergeSecret(existing.FallbackAPIKey, incoming.FallbackAPIKey, clear.FallbackAPIKey)
	out.GitHubAppPrivateKey = mergeSecret(existing.GitHubAppPrivateKey, incoming.GitHubAppPrivateKey, clear.GitHubAppPrivateKey)
	out.GitHubWebhookSecret = mergeSecret(existing.GitHubWebhookSecret, incoming.GitHubWebhookSecret, clear.GitHubWebhookSecret)
	out.APIToken = mergeSecret(existing.APIToken, incoming.APIToken, clear.APIToken)

	if clear.DSN {
		out.DSN = ""
	} else {
		dsnTrim := strings.TrimSpace(incoming.DSN)
		if dsnTrim == "" || dsnTrim == RedactedPlaceholder || (existing.DSN != "" && dsnTrim == RedactDSN(existing.DSN)) {
			out.DSN = existing.DSN
		} else {
			out.DSN = dsnTrim
		}
	}
	return out
}

// ResolveEnv merges environment variables over fileCfg with strict env > file
// precedence for every field.
func ResolveEnv(fileCfg Config) Config {
	out := fileCfg
	out.ProviderURL = firstNonEmpty(os.Getenv("DIFFOTTER_PROVIDER_URL"), fileCfg.ProviderURL)
	out.ProviderModel = firstNonEmpty(os.Getenv("DIFFOTTER_PROVIDER_MODEL"), fileCfg.ProviderModel)
	out.ProviderAPIKey = firstNonEmpty(os.Getenv("DIFFOTTER_PROVIDER_API_KEY"), fileCfg.ProviderAPIKey)
	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP")); raw != "" {
		out.ProviderAllowPrivate = strings.EqualFold(raw, "true")
	}
	if raw := firstNonEmpty(os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_MODELS"), os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_MODEL")); raw != "" {
		out.FallbackModels = splitCSV(raw)
	}
	out.FallbackURL = firstNonEmpty(os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_URL"), fileCfg.FallbackURL)
	out.FallbackAPIKey = firstNonEmpty(os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_API_KEY"), fileCfg.FallbackAPIKey)

	out.GitHubAppID = firstNonEmpty(os.Getenv("DIFFOTTER_GITHUB_APP_ID"), fileCfg.GitHubAppID)
	out.GitHubAppPrivateKey = resolveEnvPrivateKey(fileCfg.GitHubAppPrivateKey)
	out.GitHubWebhookSecret = firstNonEmpty(os.Getenv("DIFFOTTER_GITHUB_WEBHOOK_SECRET"), fileCfg.GitHubWebhookSecret)
	out.GitHubAPIBaseURL = firstNonEmpty(os.Getenv("DIFFOTTER_GITHUB_API_URL"), fileCfg.GitHubAPIBaseURL)
	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_GITHUB_INSTALLATION_ID")); raw != "" {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			out.GitHubInstallationID = id
		}
	}

	out.DSN = firstNonEmpty(os.Getenv("DIFFOTTER_DSN"), fileCfg.DSN)
	out.APIToken = firstNonEmpty(os.Getenv("DIFFOTTER_API_TOKEN"), fileCfg.APIToken)
	out.APIBaseURL = firstNonEmpty(os.Getenv("DIFFOTTER_API_URL"), fileCfg.APIBaseURL)

	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_PUBLISH_ENABLED")); raw != "" {
		out.PublishEnabled = strings.EqualFold(raw, "true")
	}
	mode := strings.ToLower(firstNonEmpty(os.Getenv("DIFFOTTER_AUTO_PUBLISH_MODE"), fileCfg.AutoPublishMode))
	if mode == "" {
		mode = "off"
	}
	out.AutoPublishMode = mode
	return out
}

// LoadEffective reads the config file at path and merges environment variables
// on top (env > file).
func LoadEffective(path string) (Config, error) {
	fileCfg, err := Read(path)
	if err != nil {
		return Config{}, err
	}
	return ResolveEnv(fileCfg), nil
}

// Validate checks operator configuration invariants and blocks unsafe URLs
// (SSRF guard on GitHub API base URL and API base URL).
func Validate(cfg Config) error {
	mode := strings.ToLower(strings.TrimSpace(cfg.AutoPublishMode))
	switch mode {
	case "", "off", "advisory_check", "review_comment", "both":
	default:
		return fmt.Errorf("unsupported autoPublishMode %q (want off, advisory_check, review_comment, or both)", cfg.AutoPublishMode)
	}
	if cfg.GitHubInstallationID < 0 {
		return errors.New("githubInstallationId must be positive or zero")
	}
	if strings.TrimSpace(cfg.GitHubAPIBaseURL) != "" {
		if err := validateEndpointURL("githubApiBaseUrl", cfg.GitHubAPIBaseURL, false); err != nil {
			return err
		}
	}
	if strings.TrimSpace(cfg.APIBaseURL) != "" {
		if err := validateEndpointURL("apiBaseUrl", cfg.APIBaseURL, true); err != nil {
			return err
		}
	}
	return nil
}

func validateEndpointURL(field, raw string, allowPrivateHTTP bool) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("%s is not a valid URL", field)
	}
	if parsed.User != nil {
		return fmt.Errorf("%s must not contain credentials", field)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" {
		return fmt.Errorf("%s must be a plain URL without query, fragment, or opaque parts", field)
	}
	if parsed.Host == "" {
		return fmt.Errorf("%s requires a host", field)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return nil
	case "http":
		host := parsed.Hostname()
		ip := net.ParseIP(host)
		isLoopback := strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback())
		isPrivate := allowPrivateHTTP && ip != nil && ip.IsPrivate() && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsUnspecified() && !ip.IsMulticast()
		if isLoopback || isPrivate {
			return nil
		}
		if allowPrivateHTTP {
			return fmt.Errorf("%s allows plain HTTP only on loopback or private IP hosts", field)
		}
		return fmt.Errorf("%s allows plain HTTP only on loopback hosts", field)
	default:
		return fmt.Errorf("%s must use https (or http on loopback)", field)
	}
}

func resolveEnvPrivateKey(fileKey string) string {
	if direct := os.Getenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY"); strings.TrimSpace(direct) != "" {
		return direct
	}
	if keyFile := strings.TrimSpace(os.Getenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE")); keyFile != "" {
		if data, err := os.ReadFile(keyFile); err == nil {
			return string(data)
		}
	}
	return fileKey
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}
