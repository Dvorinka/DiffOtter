package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/jev"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

// SetupConfigResponse is returned by GET /v1/setup with redacted secrets,
// presence booleans, and only the basename of the operator config file.
type SetupConfigResponse struct {
	ProviderURL            string                      `json:"providerUrl"`
	ProviderModel          string                      `json:"providerModel"`
	ProviderAPIKey         string                      `json:"providerApiKey,omitempty"`
	ProviderAllowPrivate   bool                        `json:"providerAllowPrivateHttp"`
	ProviderFreeOnly       bool                        `json:"providerFreeOnly"`
	ProviderRoutes         []configstore.ProviderRoute `json:"providerRoutes"`
	FallbackModels         []string                    `json:"fallbackModels"`
	FallbackURL            string                      `json:"fallbackProviderUrl"`
	FallbackAPIKey         string                      `json:"fallbackProviderApiKey,omitempty"`
	SupportProvider        string                      `json:"supportProvider"`
	SupportURL             string                      `json:"supportUrl"`
	SupportModel           string                      `json:"supportModel"`
	SupportAPIKey          string                      `json:"supportApiKey,omitempty"`
	SupportAllowPrivate    bool                        `json:"supportAllowPrivateHttp"`
	SupportZDR             bool                        `json:"supportZdr"`
	SupportProviderOnly    []string                    `json:"supportProviderOnly"`
	GitHubAppID            string                      `json:"githubAppId"`
	GitHubAppPrivateKey    string                      `json:"githubAppPrivateKey,omitempty"`
	GitHubWebhookSecret    string                      `json:"githubWebhookSecret,omitempty"`
	GitHubAPIBaseURL       string                      `json:"githubApiBaseUrl"`
	GitHubInstallationID   int64                       `json:"githubInstallationId"`
	DSN                    string                      `json:"dsn"`
	APIToken               string                      `json:"apiToken,omitempty"`
	APIBaseURL             string                      `json:"apiBaseUrl"`
	PublishEnabled         bool                        `json:"publishEnabled"`
	AutoPublishMode        string                      `json:"autoPublishMode"`
	AutoFixPR              bool                        `json:"autoFixPr"`
	ProviderAPIKeySet      bool                        `json:"providerApiKeySet"`
	FallbackAPIKeySet      bool                        `json:"fallbackProviderApiKeySet"`
	SupportAPIKeySet       bool                        `json:"supportApiKeySet"`
	GitHubAppPrivateKeySet bool                        `json:"githubAppPrivateKeySet"`
	GitHubWebhookSecretSet bool                        `json:"githubWebhookSecretSet"`
	APITokenSet            bool                        `json:"apiTokenSet"`
	DSNSet                 bool                        `json:"dsnSet"`
	ConfigFile             string                      `json:"configFile"`
}

// SetupConfigUpdateRequest is accepted by POST /v1/setup. Leaving a secret
// blank or sending the redacted placeholder preserves the existing value
// unless the matching clearSecrets flag is true.
type SetupConfigUpdateRequest struct {
	ProviderURL          string                      `json:"providerUrl"`
	ProviderModel        string                      `json:"providerModel"`
	ProviderAPIKey       string                      `json:"providerApiKey,omitempty"`
	ProviderAllowPrivate bool                        `json:"providerAllowPrivateHttp"`
	ProviderFreeOnly     bool                        `json:"providerFreeOnly"`
	ProviderRoutes       []configstore.ProviderRoute `json:"providerRoutes"`
	FallbackModels       []string                    `json:"fallbackModels"`
	FallbackURL          string                      `json:"fallbackProviderUrl"`
	FallbackAPIKey       string                      `json:"fallbackProviderApiKey,omitempty"`
	SupportProvider      string                      `json:"supportProvider"`
	SupportURL           string                      `json:"supportUrl"`
	SupportModel         string                      `json:"supportModel"`
	SupportAPIKey        string                      `json:"supportApiKey,omitempty"`
	SupportAllowPrivate  bool                        `json:"supportAllowPrivateHttp"`
	SupportZDR           *bool                       `json:"supportZdr,omitempty"`
	SupportProviderOnly  []string                    `json:"supportProviderOnly"`
	GitHubAppID          string                      `json:"githubAppId"`
	GitHubAppPrivateKey  string                      `json:"githubAppPrivateKey,omitempty"`
	GitHubWebhookSecret  string                      `json:"githubWebhookSecret,omitempty"`
	GitHubAPIBaseURL     string                      `json:"githubApiBaseUrl"`
	GitHubInstallationID int64                       `json:"githubInstallationId"`
	DSN                  string                      `json:"dsn"`
	APIToken             string                      `json:"apiToken,omitempty"`
	APIBaseURL           string                      `json:"apiBaseUrl"`
	PublishEnabled       bool                        `json:"publishEnabled"`
	AutoPublishMode      string                      `json:"autoPublishMode"`
	AutoFixPR            *bool                       `json:"autoFixPr,omitempty"`
	ClearSecrets         configstore.ClearSecrets    `json:"clearSecrets,omitempty"`
}

type setupVerifyResponse struct {
	Healthy bool         `json:"healthy"`
	Checks  []setupCheck `json:"checks"`
}

type setupCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

func (s *Server) setupConfigPath() string {
	if s.configPath != "" {
		return s.configPath
	}
	return configstore.DefaultPath()
}

// dashboardURL returns the validated operator-configured API/dashboard base URL
// used for sign-in-required links in published bodies. Unset or invalid
// configuration yields no link; request headers are never consulted.
func (s *Server) dashboardURL() string {
	cfg, err := configstore.LoadEffective(s.setupConfigPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(cfg.APIBaseURL)
}

func (s *Server) handleGetSetup(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	path := s.setupConfigPath()
	cfg, err := configstore.Read(path)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("read config: %v", err)))
		return
	}
	red := configstore.Redacted(cfg)
	status := configstore.StatusOf(cfg)
	fallbacks := red.FallbackModels
	if fallbacks == nil {
		fallbacks = []string{}
	}
	routes := red.ProviderRoutes
	if routes == nil {
		routes = []configstore.ProviderRoute{}
	}
	providerOnly := red.SupportProviderOnly
	if providerOnly == nil {
		providerOnly = []string{}
	}
	supportZDR := true
	if red.SupportZDR != nil {
		supportZDR = *red.SupportZDR
	}
	autoMode := red.AutoPublishMode
	if autoMode == "" {
		autoMode = "off"
	}
	writeJSON(w, http.StatusOK, SetupConfigResponse{
		ProviderURL:            red.ProviderURL,
		ProviderModel:          red.ProviderModel,
		ProviderAPIKey:         red.ProviderAPIKey,
		ProviderAllowPrivate:   red.ProviderAllowPrivate,
		ProviderFreeOnly:       red.ProviderFreeOnly,
		ProviderRoutes:         routes,
		FallbackModels:         fallbacks,
		FallbackURL:            red.FallbackURL,
		FallbackAPIKey:         red.FallbackAPIKey,
		SupportProvider:        red.SupportProvider,
		SupportURL:             red.SupportURL,
		SupportModel:           red.SupportModel,
		SupportAPIKey:          red.SupportAPIKey,
		SupportAllowPrivate:    red.SupportAllowPrivate,
		SupportZDR:             supportZDR,
		SupportProviderOnly:    providerOnly,
		GitHubAppID:            red.GitHubAppID,
		GitHubAppPrivateKey:    red.GitHubAppPrivateKey,
		GitHubWebhookSecret:    red.GitHubWebhookSecret,
		GitHubAPIBaseURL:       red.GitHubAPIBaseURL,
		GitHubInstallationID:   red.GitHubInstallationID,
		DSN:                    red.DSN,
		APIToken:               red.APIToken,
		APIBaseURL:             red.APIBaseURL,
		PublishEnabled:         red.PublishEnabled,
		AutoPublishMode:        autoMode,
		AutoFixPR:              red.AutoFixPRAllowed(),
		ProviderAPIKeySet:      status.ProviderAPIKeySet,
		FallbackAPIKeySet:      status.FallbackAPIKeySet,
		SupportAPIKeySet:       status.SupportAPIKeySet,
		GitHubAppPrivateKeySet: status.GitHubAppPrivateKeySet,
		GitHubWebhookSecretSet: status.GitHubWebhookSecretSet,
		APITokenSet:            status.APITokenSet,
		DSNSet:                 status.DSNSet,
		ConfigFile:             filepath.Base(path),
	})
}

func (s *Server) handlePutSetup(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	event := s.newAuditEvent(r, "settings.setup.update", "settings", "operator-config", store.AuditOutcomeFailure)
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()
	defer func() { _ = r.Body.Close() }()
	var payload SetupConfigUpdateRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("invalid config JSON: %v", err)))
		return
	}
	// Reject local filesystem paths over HTTP (LFI guard); require inline PEM text.
	if pk := strings.TrimSpace(payload.GitHubAppPrivateKey); pk != "" && pk != configstore.RedactedPlaceholder && !strings.Contains(pk, "-----BEGIN") {
		writeProblem(w, InvalidInput(routeOf(r), "githubAppPrivateKey must contain inline PEM text (file paths are not accepted over HTTP)"))
		return
	}
	path := s.setupConfigPath()
	existing, err := configstore.Read(path)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("read config: %v", err)))
		return
	}
	incoming := configstore.Config{
		ProviderURL:          payload.ProviderURL,
		ProviderModel:        payload.ProviderModel,
		ProviderAPIKey:       payload.ProviderAPIKey,
		ProviderAllowPrivate: payload.ProviderAllowPrivate,
		ProviderFreeOnly:     payload.ProviderFreeOnly,
		ProviderRoutes:       payload.ProviderRoutes,
		FallbackModels:       payload.FallbackModels,
		FallbackURL:          payload.FallbackURL,
		FallbackAPIKey:       payload.FallbackAPIKey,
		SupportProvider:      payload.SupportProvider,
		SupportURL:           payload.SupportURL,
		SupportModel:         payload.SupportModel,
		SupportAPIKey:        payload.SupportAPIKey,
		SupportAllowPrivate:  payload.SupportAllowPrivate,
		SupportZDR:           payload.SupportZDR,
		SupportProviderOnly:  payload.SupportProviderOnly,
		GitHubAppID:          payload.GitHubAppID,
		GitHubAppPrivateKey:  payload.GitHubAppPrivateKey,
		GitHubWebhookSecret:  payload.GitHubWebhookSecret,
		GitHubAPIBaseURL:     payload.GitHubAPIBaseURL,
		GitHubInstallationID: payload.GitHubInstallationID,
		DSN:                  payload.DSN,
		APIToken:             payload.APIToken,
		APIBaseURL:           payload.APIBaseURL,
		PublishEnabled:       payload.PublishEnabled,
		AutoPublishMode:      payload.AutoPublishMode,
		AutoFixPR:            payload.AutoFixPR,
	}
	merged := configstore.MergeUpdate(existing, incoming, payload.ClearSecrets)
	if err := configstore.Validate(merged); err != nil {
		writeProblem(w, InvalidInput(routeOf(r), err.Error()))
		return
	}
	if err := configstore.Write(path, merged); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("write config: %v", err)))
		return
	}
	// Hot-reload safe runtime fields from effective config (env > file).
	eff := configstore.ResolveEnv(merged)
	var nextGH *github.Client
	if eff.GitHubAppID != "" && eff.GitHubAppPrivateKey != "" {
		if key, err := github.ParseAppPrivateKey([]byte(eff.GitHubAppPrivateKey)); err == nil {
			baseURL := eff.GitHubAPIBaseURL
			if baseURL == "" {
				baseURL = github.DefaultAPIBaseURL
			}
			baseURL = strings.TrimRight(baseURL, "/")
			source := &github.AppTokenSource{BaseURL: baseURL, AppID: eff.GitHubAppID, PrivateKey: key}
			nextGH = &github.Client{
				BaseURL: baseURL,
				Token:   source.Token,
			}
		}
	}
	s.metaMu.Lock()
	s.publishGloballyEnabled = eff.PublishEnabled
	s.meta.PublishGloballyEnabled = eff.PublishEnabled
	s.meta.ShadowOnly = !eff.PublishEnabled
	s.meta.AutoPublishMode = eff.AutoPublishMode
	s.meta.FallbackModels = append([]string(nil), eff.FallbackModels...)
	if nextGH == nil {
		s.forge = nil
	} else {
		s.forge = nextGH
	}
	s.metaMu.Unlock()

	event.Outcome = store.AuditOutcomeSuccess
	writeJSON(w, http.StatusOK, setupVerifyResponse{
		Healthy: true,
		Checks:  []setupCheck{{Name: "config", Status: "ok", Detail: fmt.Sprintf("saved to %s (0600)", filepath.Base(path))}},
	})
}

func (s *Server) handleVerifySetup(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	path := s.setupConfigPath()
	fileCfg, err := configstore.Read(path)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("read config: %v", err)))
		return
	}
	eff := configstore.ResolveEnv(fileCfg)
	s.metaMu.RLock()
	ver := s.meta.Version
	s.metaMu.RUnlock()

	var checks []setupCheck
	add := func(name, status, detail string) {
		checks = append(checks, setupCheck{Name: name, Status: status, Detail: detail})
	}
	add("version", "ok", fmt.Sprintf("%s (result schema v1)", ver))

	// Validate config invariants (incl. SSRF endpoint guards) before dialing anything.
	cfgErr := configstore.Validate(eff)

	// Provider check: validate by constructing the provider chain (no request sent).
	if eff.ProviderURL == "" && eff.ProviderModel == "" && len(eff.FallbackModels) == 0 && len(eff.ProviderRoutes) == 0 && !eff.ProviderFreeOnly {
		add("provider", "warn", "not configured (offline deterministic review only); configure in Setup")
	} else {
		_, err := engine.BuildProviderChain(engine.ProviderChainConfig{
			Endpoint:         eff.ProviderURL,
			Model:            eff.ProviderModel,
			APIKey:           eff.ProviderAPIKey,
			Timeout:          defaultProviderTimeout,
			AllowPrivateHTTP: eff.ProviderAllowPrivate,
			FreeOnly:         eff.ProviderFreeOnly,
			Routes:           eff.ProviderRoutes,
			FallbackModels:   eff.FallbackModels,
			FallbackEndpoint: eff.FallbackURL,
			FallbackAPIKey:   eff.FallbackAPIKey,
		})
		if err != nil {
			add("provider", "fail", err.Error())
		} else {
			detail := "endpoint configured; primary key never sent to a different endpoint"
			if len(eff.ProviderRoutes) > 0 {
				detail = fmt.Sprintf("endpoint configured with %d route node(s)", len(eff.ProviderRoutes))
			} else if len(eff.FallbackModels) > 0 {
				detail = fmt.Sprintf("endpoint configured with %d fallback model(s)", len(eff.FallbackModels))
			}
			if eff.ProviderFreeOnly {
				detail += "; free-only zero-price policy enforced"
			}
			if eff.ProviderAllowPrivate {
				detail += "; private-LAN HTTP enabled"
			}
			add("provider", "ok", detail)
		}
	}

	// Supporting decision model check: offline validation only (no HTTP call).
	if eff.SupportProvider == "" && eff.SupportURL == "" && eff.SupportModel == "" && eff.SupportAPIKey == "" {
		add("support-model", "warn", "not configured (optional advisory-only; deterministic review unchanged)")
	} else if cfgErr != nil && (strings.Contains(cfgErr.Error(), "supportUrl") || strings.Contains(cfgErr.Error(), "supportProvider")) {
		add("support-model", "fail", cfgErr.Error())
	} else {
		provider := strings.ToLower(strings.TrimSpace(eff.SupportProvider))
		endpoint := strings.TrimSpace(eff.SupportURL)
		model := strings.TrimSpace(eff.SupportModel)
		if strings.EqualFold(model, "jev") {
			provider = "jev"
			model = ""
		}
		var reqErr string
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
				reqErr = "support endpoint is required: set supportUrl or DIFFOTTER_SUPPORT_URL"
			} else if model == "" {
				reqErr = "support model is required: set supportModel or DIFFOTTER_SUPPORT_MODEL"
			}
		default:
			reqErr = fmt.Sprintf("unsupported support provider %q (want jev or decisions)", eff.SupportProvider)
		}
		if reqErr != "" {
			add("support-model", "fail", reqErr)
		} else if _, err := jev.NewClient(jev.Config{
			Endpoint:         endpoint,
			Model:            model,
			APIKey:           eff.SupportAPIKey,
			AllowPrivateHTTP: eff.SupportAllowPrivate,
			ProviderOnly:     eff.SupportProviderOnly,
			ZDR:              eff.SupportZDR,
		}); err != nil {
			add("support-model", "fail", err.Error())
		} else {
			add("support-model", "ok", "advisory-only support model validated (endpoint and provider policy accepted; no request sent)")
		}
	}

	// GitHub App check: validate URL first, then mint JWT and call GET /app.
	if cfgErr != nil && strings.Contains(cfgErr.Error(), "githubApiBaseUrl") {
		add("github-app", "fail", cfgErr.Error())
	} else if eff.GitHubAppID == "" {
		add("github-app", "warn", "not configured; configure in Setup")
	} else if eff.GitHubAppPrivateKey == "" {
		add("github-app", "fail", "GitHub App ID set but no private key")
	} else {
		key, err := github.ParseAppPrivateKey([]byte(eff.GitHubAppPrivateKey))
		if err != nil {
			add("github-app", "fail", err.Error())
		} else {
			baseURL := eff.GitHubAPIBaseURL
			if baseURL == "" {
				baseURL = github.DefaultAPIBaseURL
			}
			baseURL = strings.TrimRight(baseURL, "/")
			source := &github.AppTokenSource{BaseURL: baseURL, AppID: eff.GitHubAppID, PrivateKey: key}
			jwt, err := source.MintJWT()
			if err != nil {
				add("github-app", "fail", fmt.Sprintf("mint app JWT: %v", err))
			} else {
				client := forge.NoRedirectHTTPClient(nil, setupHTTPTimeout)
				req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, baseURL+"/app", nil)
				if err != nil {
					add("github-app", "fail", fmt.Sprintf("build request: %v", err))
				} else {
					req.Header.Set("Authorization", "Bearer "+jwt)
					req.Header.Set("Accept", "application/vnd.github+json")
					req.Header.Set("X-GitHub-Api-Version", github.APIVersion)
					resp, err := client.Do(req)
					if err != nil {
						add("github-app", "fail", fmt.Sprintf("GET /app: %v", err))
					} else {
						defer func() { _ = resp.Body.Close() }()
						if resp.StatusCode != http.StatusOK {
							add("github-app", "fail", fmt.Sprintf("GET /app returned HTTP %d", resp.StatusCode))
						} else {
							add("github-app", "ok", fmt.Sprintf("GitHub accepted JWT for app %s", eff.GitHubAppID))
							if eff.GitHubInstallationID > 0 {
								tok, err := source.Token(r.Context(), eff.GitHubInstallationID)
								if err != nil {
									add("github-installation", "fail", fmt.Sprintf("exchange installation token: %v", err))
								} else {
									req2, err := http.NewRequestWithContext(r.Context(), http.MethodGet, baseURL+"/installation/repositories?per_page=1", nil)
									if err != nil {
										add("github-installation", "fail", fmt.Sprintf("build request: %v", err))
									} else {
										req2.Header.Set("Authorization", "Bearer "+tok)
										req2.Header.Set("Accept", "application/vnd.github+json")
										req2.Header.Set("X-GitHub-Api-Version", github.APIVersion)
										resp2, err := client.Do(req2)
										if err != nil {
											add("github-installation", "fail", fmt.Sprintf("GET /installation/repositories: %v", err))
										} else {
											defer func() { _ = resp2.Body.Close() }()
											if resp2.StatusCode != http.StatusOK {
												add("github-installation", "fail", fmt.Sprintf("installation token rejected (HTTP %d)", resp2.StatusCode))
											} else {
												add("github-installation", "ok", fmt.Sprintf("installation %d token exchange OK", eff.GitHubInstallationID))
											}
										}
									}
								}
							} else {
								add("github-installation", "warn", "no installation ID configured")
							}
						}
					}
				}
			}
		}
	}

	if strings.TrimSpace(eff.GitHubWebhookSecret) != "" {
		add("webhook-secret", "ok", "webhook HMAC secret configured")
	} else {
		add("webhook-secret", "warn", "not configured; webhook ingress requires a signing secret")
	}

	// Database check.
	if eff.DSN == "" {
		add("database", "warn", "no DSN configured; local/demo modes do not need Postgres")
	} else {
		st, err := postgres.Open(eff.DSN)
		if err != nil {
			add("database", "fail", err.Error())
		} else {
			defer func() { _ = st.Close() }()
			stats, err := st.DBStats(r.Context())
			if err != nil {
				add("database", "fail", err.Error())
			} else if stats.PendingMigrations > 0 {
				add("database", "fail", fmt.Sprintf("%d migration(s) pending", stats.PendingMigrations))
			} else {
				add("database", "ok", fmt.Sprintf("migrations current (%d applied)", stats.AppliedMigrations))
			}
		}
	}

	if cfgErr != nil && !strings.Contains(cfgErr.Error(), "githubApiBaseUrl") && !strings.Contains(cfgErr.Error(), "supportUrl") && !strings.Contains(cfgErr.Error(), "supportProvider") && !strings.Contains(cfgErr.Error(), "providerUrl") && !strings.Contains(cfgErr.Error(), "providerModel") && !strings.Contains(cfgErr.Error(), "providerRoutes") && !strings.Contains(cfgErr.Error(), "providerFreeOnly") && !strings.Contains(cfgErr.Error(), "fallbackProviderUrl") && !strings.Contains(cfgErr.Error(), "fallback provider") && !strings.Contains(cfgErr.Error(), "fallbackModels") && !strings.Contains(cfgErr.Error(), "providerAllowPrivate") {
		add("publishing", "fail", cfgErr.Error())
	} else if eff.PublishEnabled {
		add("publishing", "ok", fmt.Sprintf("enabled (auto-publish mode: %s; per-repo opt-in still required)", eff.AutoPublishMode))
	} else {
		add("publishing", "ok", fmt.Sprintf("shadow mode active (publishing disabled; auto-publish mode: %s)", eff.AutoPublishMode))
	}

	healthy := true
	for _, c := range checks {
		if c.Status == "fail" {
			healthy = false
		}
	}
	writeJSON(w, http.StatusOK, setupVerifyResponse{Healthy: healthy, Checks: checks})
}
