package settings

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Source identifies where a setting's effective value came from (R51-01).
const (
	SourceOverride    = "override"
	SourceEnvironment = "environment"
	SourceDefault     = "default"
	SourceBootstrap   = "bootstrap_only"
)

// FieldSchema describes one setting in the single authoritative registry.
type FieldSchema struct {
	Key           string   `json:"key"`
	Group         string   `json:"group"` // providers | review | budget | projects | integrations | server | auth_oidc | retention | forges
	Label         string   `json:"label"`
	Description   string   `json:"description"`
	Type          string   `json:"type"` // string | bool | int | enum | secret | url | duration
	EnvVar        string   `json:"envVar"`
	Default       string   `json:"default"`
	Options       []string `json:"options,omitempty"`
	Secret        bool     `json:"secret,omitempty"`
	HotReload     bool     `json:"hotReload"`
	BootstrapOnly bool     `json:"bootstrapOnly,omitempty"`
}

// EffectiveField pairs a schema entry with its resolved value and source.
// Secret values are never populated in Value; KeySet indicates presence.
type EffectiveField struct {
	FieldSchema
	Value     string `json:"value,omitempty"`
	KeySet    bool   `json:"keySet,omitempty"`
	Source    string `json:"source"`
	Drifted   bool   `json:"drifted,omitempty"`
	EnvValue  string `json:"envValue,omitempty"`
	Override  bool   `json:"hasOverride"`
	Restarted bool   `json:"restartRequired,omitempty"`
}

// Registry returns the canonical ordered list of all DiffOtter settings.
func Registry() []FieldSchema {
	return []FieldSchema{
		// Bootstrap-only (read-only in runtime settings surfaces).
		{Key: "configPath", Group: "server", Label: "Config file path", Description: "Location of the operator JSON config file.", Type: "string", EnvVar: "DIFFOTTER_CONFIG", Default: ".diffotter.config.json", BootstrapOnly: true},
		{Key: "dsn", Group: "server", Label: "Database DSN", Description: "PostgreSQL connection string used at startup before settings load.", Type: "secret", EnvVar: "DIFFOTTER_DSN", Secret: true, BootstrapOnly: true},
		{Key: "apiToken", Group: "server", Label: "Bootstrap API token", Description: "Initial operator token fallback accepted at startup.", Type: "secret", EnvVar: "DIFFOTTER_API_TOKEN", Secret: true, BootstrapOnly: true},

		// Server / General.
		{Key: "apiBaseUrl", Group: "server", Label: "Dashboard URL", Description: "Public base URL for sign-in links in published PR comments.", Type: "url", EnvVar: "DIFFOTTER_API_BASE_URL", HotReload: true},
		{Key: "workspace", Group: "server", Label: "Default workspace", Description: "Workspace name used for incoming webhooks and local reviews.", Type: "string", EnvVar: "DIFFOTTER_WORKSPACE", Default: "shadow", HotReload: false},
		{Key: "workMode", Group: "review", Label: "How do you work?", Description: "Overview keeps reading calm without asking for triage decisions. Triage enables accept, dismiss, and resolve.", Type: "enum", EnvVar: "DIFFOTTER_WORK_MODE", Default: "overview", Options: []string{"overview", "triage"}, HotReload: true},
		{Key: "logProbes", Group: "server", Label: "Log health probes", Description: "Emit HTTP logs for 200 OK /v1/health and /v1/readyz requests.", Type: "bool", EnvVar: "DIFFOTTER_LOG_PROBES", Default: "false", HotReload: false},
		{Key: "envFile", Group: "server", Label: "Managed ENV file", Description: "Path projected atomically when runtime settings change.", Type: "string", EnvVar: "DIFFOTTER_ENV_FILE", Default: "", HotReload: false},
		{Key: "teamMode", Group: "auth_oidc", Label: "Team mode", Description: "Enforce per-principal RBAC and workspace/repository scoping.", Type: "bool", EnvVar: "DIFFOTTER_TEAM_MODE", Default: "false", HotReload: false},

		// Review behavior.
		{Key: "publishEnabled", Group: "review", Label: "Global publishing", Description: "Allow publishing checks and reviews on repositories that opt in.", Type: "bool", EnvVar: "DIFFOTTER_PUBLISH_ENABLED", Default: "false", HotReload: true},
		{Key: "autoPublishMode", Group: "review", Label: "Auto-publish mode", Description: "What the worker posts automatically after a completed review.", Type: "enum", EnvVar: "DIFFOTTER_AUTO_PUBLISH_MODE", Default: "off", Options: []string{"off", "advisory_check", "review_comment", "both"}, HotReload: true},
		{Key: "autoFixPr", Group: "review", Label: "Automatic fix pull requests", Description: "Open an idempotent PR for deterministic line-anchored fixes when publishing is enabled.", Type: "bool", EnvVar: "DIFFOTTER_AUTO_FIX_PR", Default: "true", HotReload: true},
		{Key: "reviewCadence", Group: "review", Label: "Review cadence", Description: "When DiffOtter automatically reviews a pull request.", Type: "enum", EnvVar: "DIFFOTTER_REVIEW_CADENCE", Default: "every_push", Options: []string{"every_push", "first_push", "manual"}, HotReload: true},
		{Key: "reviewDrafts", Group: "review", Label: "Review draft pull requests", Description: "Run reviews on draft pull requests before they are marked ready.", Type: "bool", EnvVar: "DIFFOTTER_REVIEW_DRAFTS", Default: "false", HotReload: true},
		{Key: "autoPauseNoisyRules", Group: "review", Label: "Auto-pause noisy rules", Description: "Automatically pause rules with >=30 findings and under 10% fix rate.", Type: "bool", EnvVar: "DIFFOTTER_AUTO_PAUSE_NOISY_RULES", Default: "false", HotReload: true},

		// Providers.
		{Key: "providerUrl", Group: "providers", Label: "Primary provider URL", Description: "Fallback endpoint used when no Postgres provider registry rows exist.", Type: "url", EnvVar: "DIFFOTTER_PROVIDER_URL", HotReload: true},
		{Key: "providerModel", Group: "providers", Label: "Primary model", Description: "Default model identifier for the legacy single-provider path.", Type: "string", EnvVar: "DIFFOTTER_PROVIDER_MODEL", HotReload: true},
		{Key: "providerApiKey", Group: "providers", Label: "Primary provider API key", Description: "Bearer key attached only to the matching provider origin.", Type: "secret", EnvVar: "DIFFOTTER_PROVIDER_API_KEY", Secret: true, HotReload: true},
		{Key: "providerAllowPrivateHttp", Group: "providers", Label: "Allow private-LAN HTTP", Description: "Permit plain HTTP to RFC1918 private addresses (metadata/link-local remain blocked).", Type: "bool", EnvVar: "DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP", Default: "false", HotReload: true},
		{Key: "providerFreeOnly", Group: "providers", Label: "Zero-price models only", Description: "Skip models with a known price above zero.", Type: "bool", EnvVar: "DIFFOTTER_PROVIDER_FREE_ONLY", Default: "false", HotReload: true},
		{Key: "providerRouteTimeout", Group: "providers", Label: "Route timeout", Description: "Per-route timeout duration (for example 90s).", Type: "duration", EnvVar: "DIFFOTTER_PROVIDER_ROUTE_TIMEOUT", Default: "90s", HotReload: true},
		{Key: "supportModel", Group: "providers", Label: "Supporting decision model", Description: "Optional advisory-only verifier model. Never suppresses findings.", Type: "string", EnvVar: "DIFFOTTER_SUPPORT_MODEL", HotReload: true},
		{Key: "supportUrl", Group: "providers", Label: "Supporting model URL", Description: "Decisions-compatible endpoint for the advisory verifier.", Type: "url", EnvVar: "DIFFOTTER_SUPPORT_URL", HotReload: true},

		// Forges.
		{Key: "githubAppId", Group: "forges", Label: "GitHub App ID", Description: "Numeric GitHub App identifier.", Type: "string", EnvVar: "DIFFOTTER_GITHUB_APP_ID", HotReload: false},
		{Key: "githubApiUrl", Group: "forges", Label: "GitHub API URL", Description: "Override for GitHub Enterprise Server (e.g. https://ghes.example.com/api/v3).", Type: "url", EnvVar: "DIFFOTTER_GITHUB_API_URL", Default: "https://api.github.com", HotReload: false},
		{Key: "githubWebhookSecret", Group: "forges", Label: "GitHub webhook secret", Description: "HMAC-SHA256 secret verifying GitHub webhooks.", Type: "secret", EnvVar: "DIFFOTTER_GITHUB_WEBHOOK_SECRET", Secret: true, HotReload: false},
		{Key: "gitlabApiUrl", Group: "forges", Label: "GitLab API URL", Description: "GitLab API v4 base URL (supports self-managed).", Type: "url", EnvVar: "DIFFOTTER_GITLAB_API_URL", HotReload: false},
		{Key: "gitlabWebhookSecret", Group: "forges", Label: "GitLab webhook token", Description: "Secret checked against X-Gitlab-Token.", Type: "secret", EnvVar: "DIFFOTTER_GITLAB_WEBHOOK_SECRET", Secret: true, HotReload: false},
		{Key: "gitlabToken", Group: "forges", Label: "GitLab access token", Description: "Read-only API token for merge request diffs.", Type: "secret", EnvVar: "DIFFOTTER_GITLAB_TOKEN", Secret: true, HotReload: false},
		{Key: "forgejoApiUrl", Group: "forges", Label: "Forgejo API URL", Description: "Self-hosted Forgejo/Gitea API base URL.", Type: "url", EnvVar: "DIFFOTTER_FORGEJO_API_URL", HotReload: false},
		{Key: "forgejoWebhookSecret", Group: "forges", Label: "Forgejo webhook secret", Description: "HMAC secret for Forgejo webhooks.", Type: "secret", EnvVar: "DIFFOTTER_FORGEJO_WEBHOOK_SECRET", Secret: true, HotReload: false},
		{Key: "forgejoToken", Group: "forges", Label: "Forgejo access token", Description: "API token for pull request reads.", Type: "secret", EnvVar: "DIFFOTTER_FORGEJO_TOKEN", Secret: true, HotReload: false},
		{Key: "bitbucketApiUrl", Group: "forges", Label: "Bitbucket API URL", Description: "Bitbucket Cloud API base URL.", Type: "url", EnvVar: "DIFFOTTER_BITBUCKET_API_URL", HotReload: false},
		{Key: "bitbucketWebhookSecret", Group: "forges", Label: "Bitbucket webhook secret", Description: "HMAC secret for Bitbucket webhooks.", Type: "secret", EnvVar: "DIFFOTTER_BITBUCKET_WEBHOOK_SECRET", Secret: true, HotReload: false},
		{Key: "azureDevopsApiUrl", Group: "forges", Label: "Azure DevOps API URL", Description: "Azure DevOps organization/project API URL.", Type: "url", EnvVar: "DIFFOTTER_AZUREDEVOPS_API_URL", HotReload: false},
		{Key: "azureDevopsWebhookSecret", Group: "forges", Label: "Azure DevOps webhook secret", Description: "Basic/HMAC secret for Azure DevOps service hooks.", Type: "secret", EnvVar: "DIFFOTTER_AZUREDEVOPS_WEBHOOK_SECRET", Secret: true, HotReload: false},

		// Integrations.
		{Key: "parcelotUrl", Group: "integrations", Label: "Parcelot URL", Description: "Optional self-hosted Parcelot HTTPS API for dependency/SARIF import.", Type: "url", EnvVar: "DIFFOTTER_PARCELOT_URL", HotReload: true},
		{Key: "parcelotProject", Group: "integrations", Label: "Parcelot project", Description: "Project identifier imported by the worker.", Type: "string", EnvVar: "DIFFOTTER_PARCELOT_PROJECT", HotReload: true},
		{Key: "parcelotToken", Group: "integrations", Label: "Parcelot token", Description: "Bearer token sent only to the pinned Parcelot URL.", Type: "secret", EnvVar: "DIFFOTTER_PARCELOT_TOKEN", Secret: true, HotReload: true},

		// Auth / OIDC / SCIM.
		{Key: "oidcIssuer", Group: "auth_oidc", Label: "OIDC issuer URL", Description: "OpenID Connect discovery issuer URL.", Type: "url", EnvVar: "DIFFOTTER_OIDC_ISSUER", HotReload: false},
		{Key: "oidcClientId", Group: "auth_oidc", Label: "OIDC client ID", Description: "Public client identifier registered with your IdP.", Type: "string", EnvVar: "DIFFOTTER_OIDC_CLIENT_ID", HotReload: false},
		{Key: "oidcClientSecret", Group: "auth_oidc", Label: "OIDC client secret", Description: "Confidential client secret for token exchange.", Type: "secret", EnvVar: "DIFFOTTER_OIDC_CLIENT_SECRET", Secret: true, HotReload: false},
		{Key: "oidcRedirectUrl", Group: "auth_oidc", Label: "OIDC redirect URL", Description: "Exact callback URL (never derived from Host headers).", Type: "url", EnvVar: "DIFFOTTER_OIDC_REDIRECT_URL", HotReload: false},
		{Key: "scimToken", Group: "auth_oidc", Label: "SCIM bearer token", Description: "Separate credential for /scim/v2 provisioning.", Type: "secret", EnvVar: "DIFFOTTER_SCIM_TOKEN", Secret: true, HotReload: false},

		// Retention.
		{Key: "defaultRetentionDays", Group: "retention", Label: "Global retention days", Description: "Default snapshot patch and delivery retention window.", Type: "int", EnvVar: "DIFFOTTER_RETENTION_DAYS", Default: "30", HotReload: true},
	}
}

// Lookup returns the schema entry for key.
func Lookup(key string) (FieldSchema, bool) {
	for _, f := range Registry() {
		if f.Key == key {
			return f, true
		}
	}
	return FieldSchema{}, false
}

// Resolve evaluates effective values with R51-01 precedence:
// persisted override > environment / managed ENV > typed default.
func Resolve(overrides map[string]string, envLookup func(string) (string, bool), managedEnv map[string]string) []EffectiveField {
	if envLookup == nil {
		envLookup = os.LookupEnv
	}
	reg := Registry()
	out := make([]EffectiveField, 0, len(reg))
	for _, f := range reg {
		ef := EffectiveField{
			FieldSchema: f,
			Source:      SourceDefault,
			Restarted:   !f.HotReload && !f.BootstrapOnly,
		}
		envVal, hasEnv := envLookup(f.EnvVar)
		if f.BootstrapOnly {
			ef.Source = SourceBootstrap
			if hasEnv && envVal != "" {
				ef.KeySet = true
				if !f.Secret {
					ef.Value = envVal
				}
			} else if f.Default != "" && !f.Secret {
				ef.Value = f.Default
			}
			out = append(out, ef)
			continue
		}
		if ov, hasOv := overrides[f.Key]; hasOv {
			ef.Override = true
			ef.Source = SourceOverride
			ef.KeySet = ov != ""
			if !f.Secret {
				ef.Value = ov
			}
			// Detect manual drift in managed ENV file or process ENV.
			if mv, ok := managedEnv[f.EnvVar]; ok && mv != ov {
				ef.Drifted = true
				if !f.Secret {
					ef.EnvValue = mv
				}
			} else if !ok && managedEnv != nil && ov != "" {
				ef.Drifted = true
			}
			out = append(out, ef)
			continue
		}
		if hasEnv && envVal != "" {
			ef.Source = SourceEnvironment
			ef.KeySet = true
			if !f.Secret {
				ef.Value = envVal
			}
			out = append(out, ef)
			continue
		}
		if f.Default != "" {
			ef.KeySet = true
			if !f.Secret {
				ef.Value = f.Default
			}
		}
		out = append(out, ef)
	}
	return out
}

// ValidateValue validates a candidate value against its schema entry.
func ValidateValue(f FieldSchema, value string) error {
	if f.BootstrapOnly {
		return fmt.Errorf("setting %q is bootstrap-only (ENV %s)", f.Key, f.EnvVar)
	}
	v := strings.TrimSpace(value)
	if v == "" {
		return nil
	}
	switch f.Type {
	case "bool":
		lv := strings.ToLower(v)
		if lv != "true" && lv != "false" && lv != "1" && lv != "0" {
			return fmt.Errorf("%q must be true or false", f.Key)
		}
	case "enum":
		ok := false
		for _, opt := range f.Options {
			if v == opt {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Errorf("%q must be one of: %s", f.Key, strings.Join(f.Options, ", "))
		}
	case "url":
		if !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
			return fmt.Errorf("%q must start with http:// or https://", f.Key)
		}
	}
	if strings.ContainsAny(v, "\r\n") {
		return fmt.Errorf("%q must not contain newlines", f.Key)
	}
	return nil
}

// DefaultEnvFilePath resolves the managed ENV projection path.
func DefaultEnvFilePath(configPath string) string {
	if p := strings.TrimSpace(os.Getenv("DIFFOTTER_ENV_FILE")); p != "" {
		return p
	}
	if configPath != "" {
		return filepath.Join(filepath.Dir(configPath), "operator.env")
	}
	return ""
}
