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
	"io"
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

// MaxOutboxDestinations bounds the signed outbound webhook destinations an
// operator can configure. Zero destinations (the default) means the outbox
// never enqueues and never makes a network call.
const MaxOutboxDestinations = 4

// Signed outbound webhook outbox event types. Destinations subscribe to an
// explicit subset; anything else is rejected at validation time.
const (
	OutboxEventReviewSummary = "review_summary"
	OutboxEventFindings      = "findings"
	OutboxEventSARIF         = "sarif"
	OutboxEventHandoff       = "handoff"
)

// validOutboxEvents is the closed set of outbox event types.
var validOutboxEvents = map[string]struct{}{
	OutboxEventReviewSummary: {},
	OutboxEventFindings:      {},
	OutboxEventSARIF:         {},
	OutboxEventHandoff:       {},
}

// OutboxDestination is one opt-in signed outbound webhook destination. The
// secret signs every delivery with HMAC-SHA256 and is never logged, echoed or
// returned unredacted. URL must satisfy the shared outbound URL policy
// (HTTPS except loopback, no credentials, no link-local or metadata hosts).
type OutboxDestination struct {
	ID     string   `json:"id"`
	URL    string   `json:"url"`
	Events []string `json:"events,omitempty"`
	Secret string   `json:"secret,omitempty"`
}

var reOutboxDestinationID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ValidateOutboxDestinations checks a destination list: bounded count, unique
// well-formed IDs, SSRF-safe URLs, a non-empty subset of known events and a
// bounded secret per destination.
func ValidateOutboxDestinations(dests []OutboxDestination) error {
	if len(dests) > MaxOutboxDestinations {
		return fmt.Errorf("outboxDestinations has %d entries (limit %d)", len(dests), MaxOutboxDestinations)
	}
	seen := map[string]struct{}{}
	for i, d := range dests {
		field := fmt.Sprintf("outboxDestinations[%d]", i)
		id := strings.TrimSpace(d.ID)
		if !reOutboxDestinationID.MatchString(id) {
			return fmt.Errorf("%s.id must match ^[a-z0-9][a-z0-9_-]{0,63}$", field)
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("%s.id %q is duplicated", field, id)
		}
		seen[id] = struct{}{}
		if err := validateEndpointURL(field+".url", d.URL, false); err != nil {
			return err
		}
		if len(d.Events) == 0 {
			return fmt.Errorf("%s.events must name at least one event", field)
		}
		eventSeen := map[string]struct{}{}
		for _, e := range d.Events {
			e = strings.TrimSpace(e)
			if _, ok := validOutboxEvents[e]; !ok {
				return fmt.Errorf("%s.events has unsupported event %q (want review_summary, findings, sarif or handoff)", field, e)
			}
			if _, dup := eventSeen[e]; dup {
				return fmt.Errorf("%s.events duplicates %q", field, e)
			}
			eventSeen[e] = struct{}{}
		}
		secret := d.Secret
		if len(secret) < 8 || len(secret) > 512 {
			return fmt.Errorf("%s.secret must be between 8 and 512 bytes", field)
		}
		for _, r := range secret {
			if r <= 0x20 || r == 0x7f {
				return fmt.Errorf("%s.secret must contain only visible non-space characters", field)
			}
		}
	}
	return nil
}

// ParseOutboxDestinations strictly decodes and validates the JSON array form
// of the outbox destinations (used by the DIFFOTTER_OUTBOX_DESTINATIONS env
// var). Unknown fields, malformed JSON, trailing data and over-limit lists
// are errors.
func ParseOutboxDestinations(raw string) ([]OutboxDestination, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if len(raw) > 64*1024 {
		return nil, fmt.Errorf("outbox destinations JSON is %d bytes (limit %d)", len(raw), 64*1024)
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	var dests []OutboxDestination
	if err := dec.Decode(&dests); err != nil {
		return nil, fmt.Errorf("parse outbox destinations: %w", err)
	}
	if dec.More() {
		return nil, errors.New("outbox destinations JSON has trailing data")
	}
	if err := ValidateOutboxDestinations(dests); err != nil {
		return nil, err
	}
	return dests, nil
}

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
	ProviderURL          string          `json:"providerUrl,omitempty"`
	ProviderModel        string          `json:"providerModel,omitempty"`
	ProviderAPIKey       string          `json:"providerApiKey,omitempty"`
	ProviderAllowPrivate bool            `json:"providerAllowPrivateHttp,omitempty"`
	ProviderFreeOnly     bool            `json:"providerFreeOnly,omitempty"`
	ProviderRoutes       []ProviderRoute `json:"providerRoutes,omitempty"`
	ProviderRoutesErr    string          `json:"-"`
	// ProviderRouteTimeoutSeconds bounds each complete provider route attempt
	// (including its internal retries). Zero inherits the worker provider
	// timeout. Env DIFFOTTER_PROVIDER_ROUTE_TIMEOUT accepts a duration or seconds.
	ProviderRouteTimeoutSeconds int      `json:"providerRouteTimeoutSeconds,omitempty"`
	ProviderRouteTimeoutErr     string   `json:"-"`
	FallbackModels              []string `json:"fallbackModels,omitempty"`
	FallbackURL                 string   `json:"fallbackProviderUrl,omitempty"`
	FallbackAPIKey              string   `json:"fallbackProviderApiKey,omitempty"`
	// GitHub App
	GitHubAppID          string `json:"githubAppId,omitempty"`
	GitHubAppPrivateKey  string `json:"githubAppPrivateKey,omitempty"`
	GitHubWebhookSecret  string `json:"githubWebhookSecret,omitempty"`
	GitHubAPIBaseURL     string `json:"githubApiBaseUrl,omitempty"`
	GitHubInstallationID int64  `json:"githubInstallationId,omitempty"`
	// GitLab
	GitLabWebhookSecret string `json:"gitlabWebhookSecret,omitempty"`
	GitLabAPIBaseURL    string `json:"gitlabApiBaseUrl,omitempty"`
	GitLabToken         string `json:"gitlabToken,omitempty"`
	// Forgejo
	ForgejoWebhookSecret string `json:"forgejoWebhookSecret,omitempty"`
	ForgejoAPIBaseURL    string `json:"forgejoApiBaseUrl,omitempty"`
	ForgejoToken         string `json:"forgejoToken,omitempty"`
	// Bitbucket Cloud
	BitbucketWebhookSecret string `json:"bitbucketWebhookSecret,omitempty"`
	BitbucketAPIBaseURL    string `json:"bitbucketApiBaseUrl,omitempty"`
	BitbucketToken         string `json:"bitbucketToken,omitempty"`
	// Azure DevOps
	AzureDevOpsWebhookSecret string `json:"azureDevOpsWebhookSecret,omitempty"`
	AzureDevOpsAPIBaseURL    string `json:"azureDevOpsApiBaseUrl,omitempty"`
	AzureDevOpsToken         string `json:"azureDevOpsToken,omitempty"`
	// Parcelot tool bridge (opt-in; unset means zero network calls)
	ParcelotURL     string `json:"parcelotUrl,omitempty"`
	ParcelotToken   string `json:"parcelotToken,omitempty"`
	ParcelotProject string `json:"parcelotProject,omitempty"`
	ParcelotFile    string `json:"parcelotFile,omitempty"`
	// Signed outbound webhook outbox destinations (opt-in; default none)
	OutboxDestinations []OutboxDestination `json:"outboxDestinations,omitempty"`
	// OutboxDestinationsErr records a malformed DIFFOTTER_OUTBOX_DESTINATIONS
	// env value so validation and consumers fail explicitly instead of
	// silently ignoring the operator's intent. Never serialized.
	OutboxDestinationsErr string `json:"-"`
	// Supporting decision model (opt-in; advisory-only, never suppresses
	// findings or changes verdicts). Unset means zero network calls.
	SupportProvider     string   `json:"supportProvider,omitempty"`
	SupportURL          string   `json:"supportUrl,omitempty"`
	SupportModel        string   `json:"supportModel,omitempty"`
	SupportAPIKey       string   `json:"supportApiKey,omitempty"`
	SupportAllowPrivate bool     `json:"supportAllowPrivateHttp,omitempty"`
	SupportZDR          *bool    `json:"supportZdr,omitempty"`
	SupportProviderOnly []string `json:"supportProviderOnly,omitempty"`
	// Database & API
	DSN        string `json:"dsn,omitempty"`
	APIToken   string `json:"apiToken,omitempty"`
	APIBaseURL string `json:"apiBaseUrl,omitempty"`
	// SCIMToken is env-only and excluded from setup API JSON so the separate
	// provisioning credential never appears in the normal operator contract.
	SCIMToken string `json:"-"`
	// OpenID Connect single sign-on (team mode only)
	OIDCIssuer           string `json:"oidcIssuer,omitempty"`
	OIDCClientID         string `json:"oidcClientId,omitempty"`
	OIDCClientSecret     string `json:"oidcClientSecret,omitempty"`
	OIDCRedirectURL      string `json:"oidcRedirectUrl,omitempty"`
	OIDCSessionTTLSecond int    `json:"oidcSessionTtlSeconds,omitempty"`
	OIDCSessionSecret    string `json:"oidcSessionSecret,omitempty"`
	// Publishing
	PublishEnabled  bool   `json:"publishEnabled,omitempty"`
	AutoPublishMode string `json:"autoPublishMode,omitempty"`
	// AutoFixPR files a fix pull request with deterministic suggestions when
	// publishing is enabled. Nil defaults to on.
	AutoFixPR *bool `json:"autoFixPr,omitempty"`
}

// AutoFixPRAllowed reports whether automatic fix pull requests are enabled.
// An unset value defaults to true so publishing is fully automatic.
func (c Config) AutoFixPRAllowed() bool {
	return c.AutoFixPR == nil || *c.AutoFixPR
}

// SecretStatus reports whether each secret field is populated without exposing values.
type SecretStatus struct {
	ProviderAPIKeySet           bool `json:"providerApiKeySet"`
	FallbackAPIKeySet           bool `json:"fallbackProviderApiKeySet"`
	GitHubAppPrivateKeySet      bool `json:"githubAppPrivateKeySet"`
	GitHubWebhookSecretSet      bool `json:"githubWebhookSecretSet"`
	GitLabWebhookSecretSet      bool `json:"gitlabWebhookSecretSet"`
	GitLabTokenSet              bool `json:"gitlabTokenSet"`
	ForgejoWebhookSecretSet     bool `json:"forgejoWebhookSecretSet"`
	ForgejoTokenSet             bool `json:"forgejoTokenSet"`
	BitbucketWebhookSecretSet   bool `json:"bitbucketWebhookSecretSet"`
	BitbucketTokenSet           bool `json:"bitbucketTokenSet"`
	AzureDevOpsWebhookSecretSet bool `json:"azureDevOpsWebhookSecretSet"`
	AzureDevOpsTokenSet         bool `json:"azureDevOpsTokenSet"`
	ParcelotTokenSet            bool `json:"parcelotTokenSet"`
	OutboxDestinationsSet       bool `json:"outboxDestinationsSet"`
	APITokenSet                 bool `json:"apiTokenSet"`
	SCIMTokenSet                bool `json:"-"`
	DSNSet                      bool `json:"dsnSet"`
	OIDCClientSecretSet         bool `json:"oidcClientSecretSet"`
	OIDCSessionSecretSet        bool `json:"oidcSessionSecretSet"`
	SupportAPIKeySet            bool `json:"supportApiKeySet"`
}

// ClearSecrets marks secret fields to explicitly remove during MergeUpdate.
type ClearSecrets struct {
	ProviderAPIKey           bool `json:"providerApiKey,omitempty"`
	FallbackAPIKey           bool `json:"fallbackProviderApiKey,omitempty"`
	GitHubAppPrivateKey      bool `json:"githubAppPrivateKey,omitempty"`
	GitHubWebhookSecret      bool `json:"githubWebhookSecret,omitempty"`
	GitLabWebhookSecret      bool `json:"gitlabWebhookSecret,omitempty"`
	GitLabToken              bool `json:"gitlabToken,omitempty"`
	ForgejoWebhookSecret     bool `json:"forgejoWebhookSecret,omitempty"`
	ForgejoToken             bool `json:"forgejoToken,omitempty"`
	BitbucketWebhookSecret   bool `json:"bitbucketWebhookSecret,omitempty"`
	BitbucketToken           bool `json:"bitbucketToken,omitempty"`
	AzureDevOpsWebhookSecret bool `json:"azureDevOpsWebhookSecret,omitempty"`
	AzureDevOpsToken         bool `json:"azureDevOpsToken,omitempty"`
	ParcelotToken            bool `json:"parcelotToken,omitempty"`
	OutboxDestinations       bool `json:"outboxDestinations,omitempty"`
	APIToken                 bool `json:"apiToken,omitempty"`
	SCIMToken                bool `json:"-"`
	DSN                      bool `json:"dsn,omitempty"`
	OIDCClientSecret         bool `json:"oidcClientSecret,omitempty"`
	OIDCSessionSecret        bool `json:"oidcSessionSecret,omitempty"`
	SupportAPIKey            bool `json:"supportApiKey,omitempty"`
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
	out.ProviderRoutes = append([]ProviderRoute(nil), cfg.ProviderRoutes...)
	if out.GitHubAppPrivateKey != "" {
		out.GitHubAppPrivateKey = RedactedPlaceholder
	}
	if out.GitHubWebhookSecret != "" {
		out.GitHubWebhookSecret = RedactedPlaceholder
	}
	if out.GitLabWebhookSecret != "" {
		out.GitLabWebhookSecret = RedactedPlaceholder
	}
	if out.GitLabToken != "" {
		out.GitLabToken = RedactedPlaceholder
	}
	if out.ForgejoWebhookSecret != "" {
		out.ForgejoWebhookSecret = RedactedPlaceholder
	}
	if out.ForgejoToken != "" {
		out.ForgejoToken = RedactedPlaceholder
	}
	if out.BitbucketWebhookSecret != "" {
		out.BitbucketWebhookSecret = RedactedPlaceholder
	}
	if out.BitbucketToken != "" {
		out.BitbucketToken = RedactedPlaceholder
	}
	if out.AzureDevOpsWebhookSecret != "" {
		out.AzureDevOpsWebhookSecret = RedactedPlaceholder
	}
	if out.AzureDevOpsToken != "" {
		out.AzureDevOpsToken = RedactedPlaceholder
	}
	if out.ParcelotToken != "" {
		out.ParcelotToken = RedactedPlaceholder
	}
	// Deep-copy the destinations slice before masking so redaction never
	// mutates the caller's config through the shared backing array.
	out.OutboxDestinations = append([]OutboxDestination(nil), cfg.OutboxDestinations...)
	// Deep-copy the destinations slice before masking so redaction never
	// mutates the caller's config through the shared backing array.
	out.OutboxDestinations = append([]OutboxDestination(nil), cfg.OutboxDestinations...)
	if out.OutboxDestinations != nil {
		for i := range out.OutboxDestinations {
			if out.OutboxDestinations[i].Secret != "" {
				out.OutboxDestinations[i].Secret = RedactedPlaceholder
			}
		}
	}
	if out.SupportAPIKey != "" {
		out.SupportAPIKey = RedactedPlaceholder
	}
	if out.APIToken != "" {
		out.APIToken = RedactedPlaceholder
	}
	if out.SCIMToken != "" {
		out.SCIMToken = RedactedPlaceholder
	}
	if out.OIDCClientSecret != "" {
		out.OIDCClientSecret = RedactedPlaceholder
	}
	if out.OIDCSessionSecret != "" {
		out.OIDCSessionSecret = RedactedPlaceholder
	}
	if out.DSN != "" {
		out.DSN = RedactDSN(out.DSN)
	}
	return out
}

// StatusOf reports presence of each secret field without revealing contents.
func StatusOf(cfg Config) SecretStatus {
	return SecretStatus{
		ProviderAPIKeySet:           strings.TrimSpace(cfg.ProviderAPIKey) != "",
		FallbackAPIKeySet:           strings.TrimSpace(cfg.FallbackAPIKey) != "",
		GitHubAppPrivateKeySet:      strings.TrimSpace(cfg.GitHubAppPrivateKey) != "",
		GitHubWebhookSecretSet:      strings.TrimSpace(cfg.GitHubWebhookSecret) != "",
		GitLabWebhookSecretSet:      strings.TrimSpace(cfg.GitLabWebhookSecret) != "",
		GitLabTokenSet:              strings.TrimSpace(cfg.GitLabToken) != "",
		ForgejoWebhookSecretSet:     strings.TrimSpace(cfg.ForgejoWebhookSecret) != "",
		ForgejoTokenSet:             strings.TrimSpace(cfg.ForgejoToken) != "",
		BitbucketWebhookSecretSet:   strings.TrimSpace(cfg.BitbucketWebhookSecret) != "",
		BitbucketTokenSet:           strings.TrimSpace(cfg.BitbucketToken) != "",
		AzureDevOpsWebhookSecretSet: strings.TrimSpace(cfg.AzureDevOpsWebhookSecret) != "",
		AzureDevOpsTokenSet:         strings.TrimSpace(cfg.AzureDevOpsToken) != "",
		ParcelotTokenSet:            strings.TrimSpace(cfg.ParcelotToken) != "",
		OutboxDestinationsSet:       len(cfg.OutboxDestinations) > 0 || strings.TrimSpace(os.Getenv("DIFFOTTER_OUTBOX_DESTINATIONS")) != "",
		APITokenSet:                 strings.TrimSpace(cfg.APIToken) != "",
		SCIMTokenSet:                strings.TrimSpace(cfg.SCIMToken) != "",
		DSNSet:                      strings.TrimSpace(cfg.DSN) != "",

		OIDCClientSecretSet:  strings.TrimSpace(cfg.OIDCClientSecret) != "",
		OIDCSessionSecretSet: strings.TrimSpace(cfg.OIDCSessionSecret) != "",
		SupportAPIKeySet:     strings.TrimSpace(cfg.SupportAPIKey) != "",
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

// mergeOutboxDestinations applies an incoming destination list over the
// existing one. A cleared list removes all destinations; an empty incoming
// list preserves the existing one; otherwise the incoming list replaces it
// while preserving each matching destination's stored secret when the
// incoming entry leaves it blank or sends the redacted placeholder.
func mergeOutboxDestinations(existing, incoming []OutboxDestination, clear bool) []OutboxDestination {
	if clear {
		return nil
	}
	if len(incoming) == 0 {
		return existing
	}
	seen := make(map[string]string, len(existing))
	for _, d := range existing {
		seen[strings.TrimSpace(d.ID)] = d.Secret
	}
	out := make([]OutboxDestination, 0, len(incoming))
	for _, d := range incoming {
		d.ID = strings.TrimSpace(d.ID)
		d.URL = strings.TrimSpace(d.URL)
		if secret := strings.TrimSpace(d.Secret); secret == "" || secret == RedactedPlaceholder {
			d.Secret = seen[d.ID]
		}
		cleaned := make([]string, 0, len(d.Events))
		for _, e := range d.Events {
			if t := strings.TrimSpace(e); t != "" {
				cleaned = append(cleaned, t)
			}
		}
		d.Events = cleaned
		out = append(out, d)
	}
	return out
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
	out.GitLabAPIBaseURL = strings.TrimSpace(incoming.GitLabAPIBaseURL)
	out.ForgejoAPIBaseURL = strings.TrimSpace(incoming.ForgejoAPIBaseURL)
	out.BitbucketAPIBaseURL = strings.TrimSpace(incoming.BitbucketAPIBaseURL)
	out.AzureDevOpsAPIBaseURL = strings.TrimSpace(incoming.AzureDevOpsAPIBaseURL)
	out.ParcelotURL = strings.TrimSpace(incoming.ParcelotURL)
	out.ParcelotProject = strings.TrimSpace(incoming.ParcelotProject)
	out.ParcelotFile = strings.TrimSpace(incoming.ParcelotFile)
	out.SupportProvider = strings.ToLower(strings.TrimSpace(incoming.SupportProvider))
	out.SupportURL = strings.TrimSpace(incoming.SupportURL)
	out.SupportModel = strings.TrimSpace(incoming.SupportModel)
	if incoming.SupportZDR != nil {
		zdr := *incoming.SupportZDR
		out.SupportZDR = &zdr
	} else if existing.SupportZDR != nil {
		zdr := *existing.SupportZDR
		out.SupportZDR = &zdr
	} else {
		out.SupportZDR = nil
	}
	if len(incoming.SupportProviderOnly) > 0 {
		cleaned := make([]string, 0, len(incoming.SupportProviderOnly))
		for _, p := range incoming.SupportProviderOnly {
			if t := strings.TrimSpace(p); t != "" {
				cleaned = append(cleaned, t)
			}
		}
		out.SupportProviderOnly = cleaned
	} else {
		out.SupportProviderOnly = nil
	}
	out.APIBaseURL = strings.TrimSpace(incoming.APIBaseURL)
	out.OIDCIssuer = strings.TrimSpace(incoming.OIDCIssuer)
	out.OIDCClientID = strings.TrimSpace(incoming.OIDCClientID)
	out.OIDCRedirectURL = strings.TrimSpace(incoming.OIDCRedirectURL)
	out.OIDCSessionTTLSecond = incoming.OIDCSessionTTLSecond
	out.AutoPublishMode = strings.ToLower(strings.TrimSpace(incoming.AutoPublishMode))
	if out.AutoPublishMode == "" {
		out.AutoPublishMode = "off"
	}
	if incoming.AutoFixPR != nil {
		v := *incoming.AutoFixPR
		out.AutoFixPR = &v
	}
	out.ProviderFreeOnly = incoming.ProviderFreeOnly
	out.ProviderRoutes = normalizedProviderRoutes(incoming.ProviderRoutes)
	if incoming.ProviderRouteTimeoutSeconds > 0 {
		out.ProviderRouteTimeoutSeconds = incoming.ProviderRouteTimeoutSeconds
	} else if existing.ProviderRouteTimeoutSeconds > 0 {
		// Setup API payloads predate this field; preserve a manually configured
		// route timeout until a caller explicitly provides a value.
		out.ProviderRouteTimeoutSeconds = existing.ProviderRouteTimeoutSeconds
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
	out.GitLabWebhookSecret = mergeSecret(existing.GitLabWebhookSecret, incoming.GitLabWebhookSecret, clear.GitLabWebhookSecret)
	out.GitLabToken = mergeSecret(existing.GitLabToken, incoming.GitLabToken, clear.GitLabToken)
	out.ForgejoWebhookSecret = mergeSecret(existing.ForgejoWebhookSecret, incoming.ForgejoWebhookSecret, clear.ForgejoWebhookSecret)
	out.ForgejoToken = mergeSecret(existing.ForgejoToken, incoming.ForgejoToken, clear.ForgejoToken)
	out.BitbucketWebhookSecret = mergeSecret(existing.BitbucketWebhookSecret, incoming.BitbucketWebhookSecret, clear.BitbucketWebhookSecret)
	out.BitbucketToken = mergeSecret(existing.BitbucketToken, incoming.BitbucketToken, clear.BitbucketToken)
	out.AzureDevOpsWebhookSecret = mergeSecret(existing.AzureDevOpsWebhookSecret, incoming.AzureDevOpsWebhookSecret, clear.AzureDevOpsWebhookSecret)
	out.AzureDevOpsToken = mergeSecret(existing.AzureDevOpsToken, incoming.AzureDevOpsToken, clear.AzureDevOpsToken)
	out.ParcelotToken = mergeSecret(existing.ParcelotToken, incoming.ParcelotToken, clear.ParcelotToken)
	out.OutboxDestinations = mergeOutboxDestinations(existing.OutboxDestinations, incoming.OutboxDestinations, clear.OutboxDestinations)
	out.APIToken = mergeSecret(existing.APIToken, incoming.APIToken, clear.APIToken)
	out.SCIMToken = mergeSecret(existing.SCIMToken, incoming.SCIMToken, clear.SCIMToken)
	out.OIDCClientSecret = mergeSecret(existing.OIDCClientSecret, incoming.OIDCClientSecret, clear.OIDCClientSecret)
	out.OIDCSessionSecret = mergeSecret(existing.OIDCSessionSecret, incoming.OIDCSessionSecret, clear.OIDCSessionSecret)
	out.SupportAPIKey = mergeSecret(existing.SupportAPIKey, incoming.SupportAPIKey, clear.SupportAPIKey)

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
	out.ProviderAPIKey = resolveEnvSecret("DIFFOTTER_PROVIDER_API_KEY", "DIFFOTTER_PROVIDER_API_KEY_FILE", fileCfg.ProviderAPIKey)
	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP")); raw != "" {
		out.ProviderAllowPrivate = strings.EqualFold(raw, "true")
	}
	if raw := firstNonEmpty(os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_MODELS"), os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_MODEL")); raw != "" {
		out.FallbackModels = splitCSV(raw)
	}
	out.FallbackURL = firstNonEmpty(os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_URL"), fileCfg.FallbackURL)
	out.FallbackAPIKey = resolveEnvSecret("DIFFOTTER_PROVIDER_FALLBACK_API_KEY", "DIFFOTTER_PROVIDER_FALLBACK_API_KEY_FILE", fileCfg.FallbackAPIKey)
	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_FREE_ONLY")); raw != "" {
		out.ProviderFreeOnly = strings.EqualFold(raw, "true")
	}
	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_ROUTES")); raw != "" {
		routes, err := ParseProviderRoutes(raw)
		if err != nil {
			out.ProviderRoutesErr = err.Error()
		} else {
			out.ProviderRoutes = routes
			out.ProviderRoutesErr = ""
		}
	}
	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_ROUTE_TIMEOUT")); raw != "" {
		if secs, err := parseRouteTimeoutSeconds(raw); err != nil {
			out.ProviderRouteTimeoutErr = err.Error()
		} else {
			out.ProviderRouteTimeoutSeconds = secs
			out.ProviderRouteTimeoutErr = ""
		}
	}

	out.GitHubAppID = firstNonEmpty(os.Getenv("DIFFOTTER_GITHUB_APP_ID"), fileCfg.GitHubAppID)
	out.GitHubAppPrivateKey = resolveEnvPrivateKey(fileCfg.GitHubAppPrivateKey)
	out.GitHubWebhookSecret = firstNonEmpty(os.Getenv("DIFFOTTER_GITHUB_WEBHOOK_SECRET"), fileCfg.GitHubWebhookSecret)
	out.GitHubAPIBaseURL = firstNonEmpty(os.Getenv("DIFFOTTER_GITHUB_API_URL"), fileCfg.GitHubAPIBaseURL)
	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_GITHUB_INSTALLATION_ID")); raw != "" {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			out.GitHubInstallationID = id
		}
	}

	out.GitLabWebhookSecret = firstNonEmpty(os.Getenv("DIFFOTTER_GITLAB_WEBHOOK_SECRET"), fileCfg.GitLabWebhookSecret)
	out.GitLabAPIBaseURL = firstNonEmpty(os.Getenv("DIFFOTTER_GITLAB_API_URL"), fileCfg.GitLabAPIBaseURL)
	out.GitLabToken = firstNonEmpty(os.Getenv("DIFFOTTER_GITLAB_TOKEN"), fileCfg.GitLabToken)

	out.ForgejoWebhookSecret = firstNonEmpty(os.Getenv("DIFFOTTER_FORGEJO_WEBHOOK_SECRET"), fileCfg.ForgejoWebhookSecret)
	out.ForgejoAPIBaseURL = firstNonEmpty(os.Getenv("DIFFOTTER_FORGEJO_API_URL"), fileCfg.ForgejoAPIBaseURL)
	out.ForgejoToken = firstNonEmpty(os.Getenv("DIFFOTTER_FORGEJO_TOKEN"), fileCfg.ForgejoToken)

	out.BitbucketWebhookSecret = firstNonEmpty(os.Getenv("DIFFOTTER_BITBUCKET_WEBHOOK_SECRET"), fileCfg.BitbucketWebhookSecret)
	out.BitbucketAPIBaseURL = firstNonEmpty(os.Getenv("DIFFOTTER_BITBUCKET_API_URL"), fileCfg.BitbucketAPIBaseURL)
	out.BitbucketToken = firstNonEmpty(os.Getenv("DIFFOTTER_BITBUCKET_TOKEN"), fileCfg.BitbucketToken)

	out.AzureDevOpsWebhookSecret = firstNonEmpty(os.Getenv("DIFFOTTER_AZUREDEVOPS_WEBHOOK_SECRET"), fileCfg.AzureDevOpsWebhookSecret)
	out.AzureDevOpsAPIBaseURL = firstNonEmpty(os.Getenv("DIFFOTTER_AZUREDEVOPS_API_URL"), fileCfg.AzureDevOpsAPIBaseURL)
	out.AzureDevOpsToken = firstNonEmpty(os.Getenv("DIFFOTTER_AZUREDEVOPS_TOKEN"), fileCfg.AzureDevOpsToken)

	out.ParcelotURL = firstNonEmpty(os.Getenv("DIFFOTTER_PARCELOT_URL"), fileCfg.ParcelotURL)
	out.ParcelotToken = firstNonEmpty(os.Getenv("DIFFOTTER_PARCELOT_TOKEN"), fileCfg.ParcelotToken)
	out.ParcelotProject = firstNonEmpty(os.Getenv("DIFFOTTER_PARCELOT_PROJECT"), fileCfg.ParcelotProject)
	out.ParcelotFile = firstNonEmpty(os.Getenv("DIFFOTTER_PARCELOT_FILE"), fileCfg.ParcelotFile)
	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_OUTBOX_DESTINATIONS")); raw != "" {
		dests, err := ParseOutboxDestinations(raw)
		if err != nil {
			// Keep the file value but record the failure so Validate and every
			// consumer fail explicitly instead of silently ignoring it.
			out.OutboxDestinationsErr = err.Error()
		} else {
			out.OutboxDestinations = dests
			out.OutboxDestinationsErr = ""
		}
	}

	out.SupportProvider = firstNonEmpty(os.Getenv("DIFFOTTER_SUPPORT_PROVIDER"), fileCfg.SupportProvider)
	out.SupportURL = firstNonEmpty(os.Getenv("DIFFOTTER_SUPPORT_URL"), fileCfg.SupportURL)
	out.SupportModel = firstNonEmpty(os.Getenv("DIFFOTTER_SUPPORT_MODEL"), fileCfg.SupportModel)
	out.SupportAPIKey = resolveEnvSecret("DIFFOTTER_SUPPORT_API_KEY", "DIFFOTTER_SUPPORT_API_KEY_FILE", fileCfg.SupportAPIKey)
	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_SUPPORT_ALLOW_PRIVATE_HTTP")); raw != "" {
		out.SupportAllowPrivate = strings.EqualFold(raw, "true")
	}
	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_SUPPORT_ZDR")); raw != "" {
		zdr := strings.EqualFold(raw, "true")
		out.SupportZDR = &zdr
	}
	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_SUPPORT_PROVIDER_ONLY")); raw != "" {
		out.SupportProviderOnly = splitCSV(raw)
	}

	out.DSN = firstNonEmpty(os.Getenv("DIFFOTTER_DSN"), fileCfg.DSN)
	out.APIToken = firstNonEmpty(os.Getenv("DIFFOTTER_API_TOKEN"), fileCfg.APIToken)
	out.APIBaseURL = firstNonEmpty(os.Getenv("DIFFOTTER_API_URL"), fileCfg.APIBaseURL)
	out.SCIMToken = firstNonEmpty(os.Getenv("DIFFOTTER_SCIM_TOKEN"), fileCfg.SCIMToken)

	out.OIDCIssuer = firstNonEmpty(os.Getenv("DIFFOTTER_OIDC_ISSUER"), fileCfg.OIDCIssuer)
	out.OIDCClientID = firstNonEmpty(os.Getenv("DIFFOTTER_OIDC_CLIENT_ID"), fileCfg.OIDCClientID)
	out.OIDCClientSecret = firstNonEmpty(os.Getenv("DIFFOTTER_OIDC_CLIENT_SECRET"), fileCfg.OIDCClientSecret)
	out.OIDCRedirectURL = firstNonEmpty(os.Getenv("DIFFOTTER_OIDC_REDIRECT_URL"), fileCfg.OIDCRedirectURL)
	out.OIDCSessionSecret = firstNonEmpty(os.Getenv("DIFFOTTER_OIDC_SESSION_SECRET"), fileCfg.OIDCSessionSecret)
	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_OIDC_SESSION_TTL_SECONDS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			out.OIDCSessionTTLSecond = n
		}
	}

	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_PUBLISH_ENABLED")); raw != "" {
		out.PublishEnabled = strings.EqualFold(raw, "true")
	}
	mode := strings.ToLower(firstNonEmpty(os.Getenv("DIFFOTTER_AUTO_PUBLISH_MODE"), fileCfg.AutoPublishMode))
	if mode == "" {
		mode = "off"
	}
	out.AutoPublishMode = mode
	if raw := strings.TrimSpace(os.Getenv("DIFFOTTER_AUTO_FIX_PR")); raw != "" {
		v := strings.EqualFold(raw, "true")
		out.AutoFixPR = &v
	}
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
	if err := ValidateProviderConfig(cfg); err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(cfg.SupportProvider)) {
	case "", "jev", "decisions":
	default:
		return fmt.Errorf("unsupported supportProvider %q (want jev or decisions)", cfg.SupportProvider)
	}
	if strings.TrimSpace(cfg.SupportURL) != "" {
		if err := validateEndpointURL("supportUrl", cfg.SupportURL, cfg.SupportAllowPrivate); err != nil {
			return err
		}
	}
	if strings.TrimSpace(cfg.GitHubAPIBaseURL) != "" {
		if err := validateEndpointURL("githubApiBaseUrl", cfg.GitHubAPIBaseURL, false); err != nil {
			return err
		}
	}
	if strings.TrimSpace(cfg.GitLabAPIBaseURL) != "" {
		if err := validateEndpointURL("gitlabApiBaseUrl", cfg.GitLabAPIBaseURL, false); err != nil {
			return err
		}
	}
	if strings.TrimSpace(cfg.ForgejoAPIBaseURL) != "" {
		if err := validateEndpointURL("forgejoApiBaseUrl", cfg.ForgejoAPIBaseURL, false); err != nil {
			return err
		}
	}
	if strings.TrimSpace(cfg.BitbucketAPIBaseURL) != "" {
		if err := validateEndpointURL("bitbucketApiBaseUrl", cfg.BitbucketAPIBaseURL, false); err != nil {
			return err
		}
	}
	if strings.TrimSpace(cfg.AzureDevOpsAPIBaseURL) != "" {
		if err := validateEndpointURL("azureDevOpsApiBaseUrl", cfg.AzureDevOpsAPIBaseURL, false); err != nil {
			return err
		}
	}
	if strings.TrimSpace(cfg.ParcelotURL) != "" {
		if err := validateEndpointURL("parcelotUrl", cfg.ParcelotURL, false); err != nil {
			return err
		}
	}
	if strings.TrimSpace(cfg.ParcelotURL) != "" && strings.TrimSpace(cfg.ParcelotFile) != "" {
		return errors.New("parcelotUrl and parcelotFile are mutually exclusive (configure one Parcelot source)")
	}
	if strings.TrimSpace(cfg.ParcelotURL) != "" && strings.TrimSpace(cfg.ParcelotProject) == "" {
		return errors.New("parcelotProject is required when parcelotUrl is configured")
	}
	if cfg.OutboxDestinationsErr != "" {
		return fmt.Errorf("DIFFOTTER_OUTBOX_DESTINATIONS: %s", cfg.OutboxDestinationsErr)
	}
	if err := ValidateOutboxDestinations(cfg.OutboxDestinations); err != nil {
		return err
	}
	if strings.TrimSpace(cfg.APIBaseURL) != "" {
		if err := validateEndpointURL("apiBaseUrl", cfg.APIBaseURL, true); err != nil {
			return err
		}
	}
	// OIDC issuer and client ID must be set together; the issuer URL must be
	// HTTPS except on loopback and must not target link-local or metadata hosts.
	oidcIssuer := strings.TrimSpace(cfg.OIDCIssuer)
	oidcClientID := strings.TrimSpace(cfg.OIDCClientID)
	if (oidcIssuer == "") != (oidcClientID == "") {
		return errors.New("oidcIssuer and oidcClientId must both be set or both be empty")
	}
	if oidcIssuer != "" {
		if err := validateEndpointURL("oidcIssuer", oidcIssuer, false); err != nil {
			return err
		}
		if strings.TrimSpace(cfg.OIDCRedirectURL) == "" {
			return errors.New("oidcRedirectUrl is required when OIDC is configured")
		}
	}
	if strings.TrimSpace(cfg.OIDCRedirectURL) != "" {
		if err := validateEndpointURL("oidcRedirectUrl", cfg.OIDCRedirectURL, true); err != nil {
			return err
		}
	}
	if cfg.OIDCSessionTTLSecond < 0 {
		return errors.New("oidcSessionTtlSeconds must be positive or zero")
	}
	return validateSCIMTokenConfig(cfg)
}

func validateSCIMTokenConfig(cfg Config) error {
	token := strings.TrimSpace(cfg.SCIMToken)
	if token == "" {
		return nil
	}
	if len(token) < 32 || len(token) > 512 {
		return errors.New("scimToken must be between 32 and 512 bytes")
	}
	for _, r := range token {
		if r <= 0x20 || r == 0x7f {
			return errors.New("scimToken must contain only visible non-space characters")
		}
	}
	if token == strings.TrimSpace(cfg.APIToken) {
		return errors.New("scimToken must differ from apiToken")
	}
	return nil
}

// ValidateSCIM checks the additional startup invariants for provisioning.
// The credential is useless and refused unless team mode and Postgres are active.
func ValidateSCIM(cfg Config, teamMode, postgres bool) error {
	if strings.TrimSpace(cfg.SCIMToken) == "" {
		return nil
	}
	if !teamMode {
		return errors.New("SCIM provisioning requires DIFFOTTER_TEAM_MODE=true")
	}
	if !postgres {
		return errors.New("SCIM provisioning requires Postgres (--dsn)")
	}
	return validateSCIMTokenConfig(cfg)
}

var metadataHostnames = map[string]struct{}{
	"metadata":                   {},
	"metadata.google.internal":   {},
	"metadata.goog":              {},
	"instance-data":              {},
	"instance-data.ec2.internal": {},
}

var metadataIPs = []net.IP{
	net.ParseIP("100.100.100.200"), // Alibaba Cloud metadata
	net.ParseIP("fd00:ec2::254"),   // AWS IMDS IPv6
	net.ParseIP("192.0.0.192"),     // Oracle Cloud metadata
	net.ParseIP("168.63.129.16"),   // Azure wire server
}

// IsBlockedEndpointHost reports whether a host is a blocked cloud metadata
// name/IP, link-local, unspecified, or multicast address. It is shared with
// callers that validate operator-configured outbound endpoints.
func IsBlockedEndpointHost(host string) bool {
	return isBlockedEndpointHost(host)
}

func isBlockedEndpointHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" {
		return false
	}
	if _, blocked := metadataHostnames[h]; blocked {
		return true
	}
	ipHost := h
	if i := strings.IndexByte(ipHost, '%'); i >= 0 {
		ipHost = ipHost[:i]
	}
	ip := net.ParseIP(ipHost)
	if ip == nil {
		return false
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	for _, blocked := range metadataIPs {
		if blocked != nil && ip.Equal(blocked) {
			return true
		}
	}
	return false
}

// ValidateEndpointURL applies the shared outbound URL policy to an
// operator-configured endpoint: HTTPS required except on loopback (plain HTTP
// additionally allowed to private IPs only when allowPrivateHTTP is set),
// no credentials in the URL, no query/fragment/opaque parts, and no literal
// link-local, multicast, unspecified or cloud-metadata hosts. DNS names are
// not resolved here; operator-configured endpoints must not resolve to
// link-local or metadata addresses at dial time. Packages that make outbound
// calls (Parcelot bridge, signed outbox) use this gate before any network I/O.
func ValidateEndpointURL(field, raw string, allowPrivateHTTP bool) error {
	return validateEndpointURL(field, raw, allowPrivateHTTP)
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
	host := parsed.Hostname()
	if parsed.Host == "" || host == "" {
		return fmt.Errorf("%s requires a host", field)
	}
	if isBlockedEndpointHost(host) {
		return fmt.Errorf("%s must not use a link-local or cloud metadata address", field)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return nil
	case "http":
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

const maxSecretFileBytes = 16 * 1024

func readBoundedSecretFile(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxSecretFileBytes))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func resolveEnvSecret(directEnv, fileEnv, fallback string) string {
	if direct := os.Getenv(directEnv); strings.TrimSpace(direct) != "" {
		return direct
	}
	if keyFile := os.Getenv(fileEnv); strings.TrimSpace(keyFile) != "" {
		if val := readBoundedSecretFile(keyFile); val != "" {
			return val
		}
	}
	return fallback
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
