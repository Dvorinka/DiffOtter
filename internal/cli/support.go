package cli

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/jev"
)

// supportBuildConfig carries the resolved operator support model settings.
type supportBuildConfig struct {
	Provider         string
	URL              string
	Model            string
	APIKey           string
	ProviderAPIKey   string
	ProviderURL      string
	Timeout          time.Duration
	MaxFindings      int
	AllowPrivateHTTP bool
	ZDR              *bool
	ProviderOnly     []string
}

// supportHostKey reduces a URL to lowercase scheme://host for key-reuse checks.
func supportHostKey(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return strings.TrimSpace(raw)
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
}

// supportSettingsConfigured reports whether any active supporting decision
// model setting is present (provider flags alone do not enable egress).
func supportSettingsConfigured(cfg configstore.Config) bool {
	return strings.TrimSpace(cfg.SupportProvider) != "" ||
		strings.TrimSpace(cfg.SupportURL) != "" ||
		strings.TrimSpace(cfg.SupportModel) != "" ||
		strings.TrimSpace(cfg.SupportAPIKey) != "" ||
		cfg.SupportAllowPrivate ||
		len(cfg.SupportProviderOnly) > 0
}

// buildSupportVerifier constructs the optional advisory supporting decision
// client. Unconfigured support settings return (nil, nil) so default review
// behavior has zero egress. The shorthand provider "jev" expands to the
// default TypeSafe model and OpenRouter Decisions endpoint when unset. A
// primary provider API key is reused only when the support endpoint has the
// same scheme://host as the primary provider endpoint.
func buildSupportVerifier(sc supportBuildConfig) (engine.SupportVerifier, error) {
	provider := strings.ToLower(strings.TrimSpace(sc.Provider))
	model := strings.TrimSpace(sc.Model)
	endpoint := strings.TrimSpace(sc.URL)
	apiKey := strings.TrimSpace(sc.APIKey)
	if strings.EqualFold(model, "jev") {
		provider = "jev"
		model = ""
	}
	if provider == "" && model == "" && endpoint == "" && apiKey == "" {
		return nil, nil
	}
	switch provider {
	case "jev":
		if endpoint == "" {
			endpoint = jev.DefaultEndpoint
		}
		if model == "" {
			model = jev.DefaultModel
		}
	case "decisions", "":
		if endpoint == "" {
			return nil, errors.New("support endpoint is required: set --support-url or DIFFOTTER_SUPPORT_URL")
		}
		if model == "" {
			return nil, errors.New("support model is required: set --support-model or DIFFOTTER_SUPPORT_MODEL")
		}
	default:
		return nil, fmt.Errorf("unsupported support provider %q (want jev or decisions)", sc.Provider)
	}
	timeout := sc.Timeout
	if timeout == 0 {
		timeout = jev.DefaultTimeout
	}
	if timeout < 0 {
		return nil, errors.New("support timeout must be positive")
	}
	maxFindings := sc.MaxFindings
	if maxFindings == 0 {
		maxFindings = jev.DefaultMaxFindings
	}
	if maxFindings < 0 {
		return nil, errors.New("support max findings must be positive")
	}
	key := apiKey
	if key == "" && strings.TrimSpace(sc.ProviderAPIKey) != "" && supportHostKey(endpoint) == supportHostKey(sc.ProviderURL) {
		key = strings.TrimSpace(sc.ProviderAPIKey)
	}
	return jev.NewClient(jev.Config{
		Endpoint:         endpoint,
		Model:            model,
		APIKey:           key,
		Timeout:          timeout,
		AllowPrivateHTTP: sc.AllowPrivateHTTP,
		ProviderOnly:     sc.ProviderOnly,
		ZDR:              sc.ZDR,
		MaxFindings:      maxFindings,
	})
}

// supportBuildConfigFromOperator resolves support settings from either the
// operator config alone or with explicit CLI overrides.
func supportBuildConfigFromOperator(cfg configstore.Config, provider, endpoint, model string, timeout time.Duration, maxFindings int, allowPrivateHTTP bool) supportBuildConfig {
	return supportBuildConfig{
		Provider:         provider,
		URL:              endpoint,
		Model:            model,
		APIKey:           cfg.SupportAPIKey,
		ProviderAPIKey:   cfg.ProviderAPIKey,
		ProviderURL:      cfg.ProviderURL,
		Timeout:          timeout,
		MaxFindings:      maxFindings,
		AllowPrivateHTTP: allowPrivateHTTP,
		ZDR:              cfg.SupportZDR,
		ProviderOnly:     cfg.SupportProviderOnly,
	}
}
