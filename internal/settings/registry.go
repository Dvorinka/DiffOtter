package settings

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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
		{Key: "reviewCategories", Group: "review", Label: "Review categories", Description: "Comma-separated finding categories enabled during reviews.", Type: "string", EnvVar: "DIFFOTTER_REVIEW_CATEGORIES", Default: "bugs,security,performance", HotReload: true},
		{Key: "useAgentInstructions", Group: "review", Label: "Use coding-agent instructions", Description: "Discover AGENTS.md, CLAUDE.md, .cursor/rules/*, .cursorrules, and copilot instructions as untrusted bounded data.", Type: "bool", EnvVar: "DIFFOTTER_USE_AGENT_INSTRUCTIONS", Default: "false", HotReload: true},
		{Key: "learnFromPastReviews", Group: "review", Label: "Learn from past reviews", Description: "Draft shadow-only rule candidates from stored dispositions and notes.", Type: "bool", EnvVar: "DIFFOTTER_LEARN_FROM_PAST_REVIEWS", Default: "false", HotReload: true},
		{Key: "learnExcludedAuthors", Group: "review", Label: "Learning excluded authors", Description: "Comma-separated authors excluded when learning from past reviews.", Type: "string", EnvVar: "DIFFOTTER_LEARN_EXCLUDED_AUTHORS", Default: "", HotReload: true},
		{Key: "learnWindowDays", Group: "review", Label: "Learning window days", Description: "Lookback window in days when scanning past reviews for rule candidates.", Type: "int", EnvVar: "DIFFOTTER_LEARN_WINDOW_DAYS", Default: "90", HotReload: true},
		{Key: "autoApproveEnabled", Group: "review", Label: "Auto-approve enabled", Description: "Allow automated approval evaluation when publishing is also enabled.", Type: "bool", EnvVar: "DIFFOTTER_AUTO_APPROVE_ENABLED", Default: "false", HotReload: true},
		{Key: "autoApprovePolicy", Group: "review", Label: "Auto-approve policy", Description: "Eligibility rule for automated approvals when enabled.", Type: "enum", EnvVar: "DIFFOTTER_AUTO_APPROVE_POLICY", Default: "all_clean", Options: []string{"all_clean", "low_risk_clean"}, HotReload: true},
		{Key: "humanApprovalFiles", Group: "review", Label: "Human approval file globs", Description: "Comma-separated repository-relative globs that always require human approval.", Type: "string", EnvVar: "DIFFOTTER_HUMAN_APPROVAL_FILES", Default: "", HotReload: true},
		{Key: "readyForHumanLabelEnabled", Group: "review", Label: "Ready-for-human label enabled", Description: "Emit a label intent on clean reviews that still require human approval.", Type: "bool", EnvVar: "DIFFOTTER_READY_FOR_HUMAN_LABEL_ENABLED", Default: "false", HotReload: true},
		{Key: "readyForHumanLabel", Group: "review", Label: "Ready-for-human label", Description: "Label name emitted when a clean review requires human approval.", Type: "string", EnvVar: "DIFFOTTER_READY_FOR_HUMAN_LABEL", Default: "ready-for-human-review", HotReload: true},
		{Key: "autoCreateDebtIssues", Group: "review", Label: "Auto-create debt issues", Description: "Opt-in flag to track unaddressed debt findings as follow-up issues.", Type: "bool", EnvVar: "DIFFOTTER_AUTO_CREATE_DEBT_ISSUES", Default: "false", HotReload: true},

		// Projects.
		{Key: "reviewEveryRepository", Group: "projects", Label: "Review every repository", Description: "Include active repositories even when not individually selected.", Type: "bool", EnvVar: "DIFFOTTER_REVIEW_EVERY_REPOSITORY", Default: "false", HotReload: true},
		{Key: "prAuthorFilterMode", Group: "projects", Label: "PR author filter mode", Description: "Filter pull requests by author using all, exclude, or include mode.", Type: "enum", EnvVar: "DIFFOTTER_PR_AUTHOR_FILTER_MODE", Default: "all", Options: []string{"all", "exclude", "include"}, HotReload: true},
		{Key: "prAuthorFilterList", Group: "projects", Label: "PR author filter list", Description: "Comma-separated author handles or globs matched by prAuthorFilterMode.", Type: "string", EnvVar: "DIFFOTTER_PR_AUTHOR_FILTER_LIST", Default: "", HotReload: true},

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
		{Key: "gitIssuesEnabled", Group: "integrations", Label: "Git issues context enabled", Description: "Fetch linked forge issues read-only during review.", Type: "bool", EnvVar: "DIFFOTTER_GIT_ISSUES_ENABLED", Default: "false", HotReload: true},
		{Key: "linearEnabled", Group: "integrations", Label: "Linear integration enabled", Description: "Fetch linked Linear issues read-only via GraphQL.", Type: "bool", EnvVar: "DIFFOTTER_LINEAR_ENABLED", Default: "false", HotReload: true},
		{Key: "linearApiKey", Group: "integrations", Label: "Linear API key", Description: "Write-only API key sent to the configured Linear GraphQL endpoint.", Type: "secret", EnvVar: "DIFFOTTER_LINEAR_API_KEY", Secret: true, HotReload: true},
		{Key: "linearTeamKey", Group: "integrations", Label: "Linear team key", Description: "Team key prefix (for example ENG) used to match issue IDs in PR text.", Type: "string", EnvVar: "DIFFOTTER_LINEAR_TEAM_KEY", Default: "", HotReload: true},
		{Key: "sentryEnabled", Group: "integrations", Label: "Sentry integration enabled", Description: "Fetch unresolved Sentry issues read-only for changed paths.", Type: "bool", EnvVar: "DIFFOTTER_SENTRY_ENABLED", Default: "false", HotReload: true},
		{Key: "sentryUrl", Group: "integrations", Label: "Sentry URL", Description: "Base URL for the Sentry REST API.", Type: "url", EnvVar: "DIFFOTTER_SENTRY_URL", Default: "https://sentry.io", HotReload: true},
		{Key: "sentryOrg", Group: "integrations", Label: "Sentry organization", Description: "Sentry organization slug.", Type: "string", EnvVar: "DIFFOTTER_SENTRY_ORG", Default: "", HotReload: true},
		{Key: "sentryProject", Group: "integrations", Label: "Sentry project", Description: "Sentry project slug.", Type: "string", EnvVar: "DIFFOTTER_SENTRY_PROJECT", Default: "", HotReload: true},
		{Key: "sentryAuthToken", Group: "integrations", Label: "Sentry auth token", Description: "Write-only bearer token sent to the configured Sentry URL.", Type: "secret", EnvVar: "DIFFOTTER_SENTRY_AUTH_TOKEN", Secret: true, HotReload: true},
		{Key: "jiraEnabled", Group: "integrations", Label: "Jira integration enabled", Description: "Fetch linked Jira issues read-only via REST.", Type: "bool", EnvVar: "DIFFOTTER_JIRA_ENABLED", Default: "false", HotReload: true},
		{Key: "jiraUrl", Group: "integrations", Label: "Jira URL", Description: "Base URL for the Jira REST API.", Type: "url", EnvVar: "DIFFOTTER_JIRA_URL", Default: "", HotReload: true},
		{Key: "jiraProjectKey", Group: "integrations", Label: "Jira project key", Description: "Project key prefix (for example PROJ) used to match issue IDs in PR text.", Type: "string", EnvVar: "DIFFOTTER_JIRA_PROJECT_KEY", Default: "", HotReload: true},
		{Key: "jiraApiToken", Group: "integrations", Label: "Jira API token", Description: "Write-only bearer token sent to the configured Jira URL.", Type: "secret", EnvVar: "DIFFOTTER_JIRA_API_TOKEN", Secret: true, HotReload: true},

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
	case "int":
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return fmt.Errorf("%q must be a positive integer", f.Key)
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

// EffectiveValues returns resolved settings indexed by registry key.
func EffectiveValues(overrides map[string]string, envLookup func(string) (string, bool)) map[string]EffectiveField {
	fields := Resolve(overrides, envLookup, nil)
	out := make(map[string]EffectiveField, len(fields))
	for _, f := range fields {
		out[f.Key] = f
	}
	return out
}

// ParseBool parses a setting bool value, falling back on empty/invalid input.
func ParseBool(val string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "true", "1":
		return true
	case "false", "0":
		return false
	default:
		return fallback
	}
}

// ParseInt parses a positive integer setting value, falling back otherwise.
func ParseInt(val string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(val))
	if err != nil || n < 1 {
		return fallback
	}
	return n
}

// ParseCSV splits a comma- or newline-delimited setting into trimmed items.
func ParseCSV(val string) []string {
	parts := strings.FieldsFunc(val, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r'
	})
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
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
