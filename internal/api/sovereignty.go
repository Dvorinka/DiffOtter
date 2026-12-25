package api

import (
	"context"
	"net/http"
	"os"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
)

// buildSovereigntyReport reports live self-hosting and outbound egress posture
// using boolean flags and category names only. Secret values, credentials,
// tokens, DSNs, and private endpoint URLs are never returned.
func (s *Server) buildSovereigntyReport(ctx context.Context) SovereigntyReport {
	cfg, _ := configstore.LoadEffective(s.configPath)

	s.metaMu.RLock()
	meta := s.meta
	s.metaMu.RUnlock()

	switches := []EgressSwitch{
		{
			ID:       "provider_endpoint",
			Label:    "Model provider endpoint",
			Category: "model",
			Active:   cfg.ProviderURL != "" || cfg.ProviderAPIKey != "",
			EnvHint:  "DIFFOTTER_PROVIDER_URL",
		},
		{
			ID:       "provider_fallback",
			Label:    "Model fallback chain",
			Category: "model",
			Active:   cfg.FallbackURL != "" || cfg.FallbackAPIKey != "" || len(cfg.FallbackModels) > 0,
			EnvHint:  "DIFFOTTER_PROVIDER_FALLBACK_MODELS",
		},
		{
			ID:       "support_model",
			Label:    "Supporting decision model",
			Category: "model",
			Active:   cfg.SupportProvider != "" || cfg.SupportURL != "" || cfg.SupportModel != "" || cfg.SupportAPIKey != "",
			EnvHint:  "DIFFOTTER_SUPPORT_URL",
		},
		{
			ID:       "github_api",
			Label:    "GitHub or GHES API",
			Category: "forge",
			Active:   cfg.GitHubAppID != "" || cfg.GitHubAppPrivateKey != "" || os.Getenv("DIFFOTTER_GITHUB_TOKEN") != "" || cfg.GitHubAPIBaseURL != "",
			EnvHint:  "DIFFOTTER_GITHUB_APP_ID",
		},
		{
			ID:       "gitlab_api",
			Label:    "GitLab API",
			Category: "forge",
			Active:   cfg.GitLabToken != "" || cfg.GitLabAPIBaseURL != "",
			EnvHint:  "DIFFOTTER_GITLAB_TOKEN",
		},
		{
			ID:       "forgejo_api",
			Label:    "Forgejo API",
			Category: "forge",
			Active:   cfg.ForgejoToken != "" || cfg.ForgejoAPIBaseURL != "",
			EnvHint:  "DIFFOTTER_FORGEJO_API_URL",
		},
		{
			ID:       "bitbucket_api",
			Label:    "Bitbucket Cloud API",
			Category: "forge",
			Active:   cfg.BitbucketToken != "" || cfg.BitbucketAPIBaseURL != "",
			EnvHint:  "DIFFOTTER_BITBUCKET_TOKEN",
		},
		{
			ID:       "azuredevops_api",
			Label:    "Azure DevOps API",
			Category: "forge",
			Active:   cfg.AzureDevOpsToken != "" || cfg.AzureDevOpsAPIBaseURL != "",
			EnvHint:  "DIFFOTTER_AZUREDEVOPS_API_URL",
		},
		{
			ID:       "oidc_sso",
			Label:    "OpenID Connect SSO",
			Category: "identity",
			Active:   s.oidcProvider != nil || cfg.OIDCIssuer != "" || cfg.OIDCClientID != "",
			EnvHint:  "DIFFOTTER_OIDC_ISSUER",
		},
		{
			ID:       "parcelot_bridge",
			Label:    "Parcelot scan import",
			Category: "scanner",
			Active:   cfg.ParcelotURL != "" || cfg.ParcelotToken != "",
			EnvHint:  "DIFFOTTER_PARCELOT_URL",
		},
		{
			ID:       "webhook_outbox",
			Label:    "Signed outbound webhook outbox",
			Category: "webhook",
			Active:   len(cfg.OutboxDestinations) > 0 || strings.TrimSpace(os.Getenv("DIFFOTTER_OUTBOX_DESTINATIONS")) != "" || cfg.OutboxDestinationsErr != "",
			EnvHint:  "DIFFOTTER_OUTBOX_DESTINATIONS",
		},
		{
			ID:       "publishing",
			Label:    "Forge publishing writes",
			Category: "publishing",
			Active:   s.publishGloballyEnabled || cfg.PublishEnabled || (cfg.AutoPublishMode != "" && cfg.AutoPublishMode != "off"),
			EnvHint:  "DIFFOTTER_PUBLISH_ENABLED",
		},
	}

	activeCount := 0
	for _, sw := range switches {
		if sw.Active {
			activeCount++
		}
	}

	storageMode := "memory"
	if meta.Mode == "postgres" {
		storageMode = "postgres"
	} else if meta.LocalStatePersisted {
		storageMode = "local_file"
	}

	authMode := "loopback"
	switch {
	case s.teamMode && s.oidcProvider != nil:
		authMode = "team_oidc"
	case s.teamMode:
		authMode = "team"
	case s.token != "":
		authMode = "token"
	}

	autoPublishMode := meta.AutoPublishMode
	if autoPublishMode == "" {
		autoPublishMode = "off"
	}

	// Touch ctx cleanly in case future checks inspect request scope.
	_ = ctx

	return SovereigntyReport{
		AirGapped:               activeCount == 0,
		ActiveEgressCount:       activeCount,
		StorageMode:             storageMode,
		AuthMode:                authMode,
		PublishingEnabled:       s.publishGloballyEnabled,
		AutoPublishMode:         autoPublishMode,
		BuiltinAnalyzers:        len(engine.BuiltinAnalyzers()),
		FrontendExternalOrigins: 0,
		GoDirectDependencies:    3,
		EgressSwitches:          switches,
	}
}

func (s *Server) handleGetSovereignty(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	writeJSON(w, http.StatusOK, s.buildSovereigntyReport(r.Context()))
}
