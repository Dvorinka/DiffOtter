package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/engine/protocols"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func (s *Server) defaultWorkspaceID(r *http.Request) (string, *Problem) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		return "", prob
	}
	if workspace == "" {
		s.metaMu.RLock()
		defaultWS := s.meta.Workspace
		s.metaMu.RUnlock()
		workspace = s.resolveWorkspace(r.Context(), defaultWS)
	}
	return workspace, nil
}

func keyHint(secret string) string {
	t := strings.TrimSpace(secret)
	if t == "" {
		return ""
	}
	if len(t) <= 8 {
		return "..." + t[len(t)-2:]
	}
	return t[:4] + "..." + t[len(t)-4:]
}

// ProviderLegacyRouteSummary is a redacted view of one operator-configured
// fallback route node (no credentials or secrets).
type ProviderLegacyRouteSummary struct {
	ID         string `json:"id"`
	Model      string `json:"model"`
	Endpoint   string `json:"endpoint,omitempty"`
	Credential string `json:"credential,omitempty"`
}

// ProviderLegacySummary describes the effective operator ENV/config provider
// setup that older DiffOtter deployments used before the managed registry.
// It lets the Providers page show an active OpenRouter/ENV chain instead of
// pretending no provider is configured.
type ProviderLegacySummary struct {
	Configured          bool                         `json:"configured"`
	Name                string                       `json:"name,omitempty"`
	Protocol            string                       `json:"protocol,omitempty"`
	ProviderURL         string                       `json:"providerUrl,omitempty"`
	ProviderModel       string                       `json:"providerModel,omitempty"`
	Models              []string                     `json:"models"`
	FallbackModels      []string                     `json:"fallbackModels"`
	FallbackProviderURL string                       `json:"fallbackProviderUrl,omitempty"`
	Routes              []ProviderLegacyRouteSummary `json:"routes"`
	RouteCount          int                          `json:"routeCount"`
	FreeOnly            bool                         `json:"freeOnly"`
	AllowPrivateHTTP    bool                         `json:"allowPrivateHttp"`
	ProviderAPIKeySet   bool                         `json:"providerApiKeySet"`
	FallbackAPIKeySet   bool                         `json:"fallbackApiKeySet"`
	Active              bool                         `json:"active"`
	ModelCount          int                          `json:"modelCount"`
	ValidationError     string                       `json:"validationError,omitempty"`
}

func providerBrandForEndpoint(endpoint, model string) string {
	lower := strings.ToLower(strings.TrimSpace(endpoint + " " + model))
	switch {
	case strings.Contains(lower, "openrouter.ai"):
		return "OpenRouter"
	case strings.Contains(lower, "anthropic.com"):
		return "Anthropic"
	case strings.Contains(lower, "generativelanguage.googleapis.com") || strings.Contains(lower, "vertex"):
		return "Google Gemini"
	case strings.Contains(lower, "11434") || strings.Contains(lower, "ollama"):
		return "Ollama"
	case strings.Contains(lower, "1234") && (strings.Contains(lower, "localhost") || strings.Contains(lower, "127.0.0.1")):
		return "LM Studio"
	case strings.Contains(lower, "api.openai.com"):
		return "OpenAI"
	case strings.Contains(lower, "groq.com"):
		return "Groq"
	case strings.Contains(lower, "mistral.ai"):
		return "Mistral"
	case strings.Contains(lower, "deepseek.com"):
		return "DeepSeek"
	case strings.Contains(lower, "x.ai"):
		return "xAI"
	case strings.Contains(lower, "azure.com") || strings.Contains(lower, "openai.azure"):
		return "Azure OpenAI"
	case strings.Contains(lower, "amazonaws") || strings.Contains(lower, "bedrock"):
		return "Amazon Bedrock"
	case strings.Contains(lower, "googleapis.com"):
		return "Google Cloud"
	default:
		if host := endpointHost(endpoint); host != "" {
			return host
		}
		return "Custom provider"
	}
}

func endpointHost(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return parsed.Host
}

func endpointOriginKey(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
}

func providerProtocolForEndpoint(endpoint string, freeOnly bool) string {
	lower := strings.ToLower(strings.TrimSpace(endpoint))
	switch {
	case strings.Contains(lower, "11434") || strings.Contains(lower, "ollama"):
		return protocols.Ollama
	case strings.Contains(lower, "anthropic.com") || strings.Contains(lower, "/v1/messages"):
		return protocols.Anthropic
	case strings.Contains(lower, "generativelanguage.googleapis.com"):
		return protocols.Gemini
	case strings.Contains(lower, "/responses") && strings.Contains(lower, "openai"):
		return protocols.OpenAIResponses
	default:
		return protocols.OpenAIChat
	}
}

func buildLegacyProviderSummary(eff configstore.Config, registryActive bool) ProviderLegacySummary {
	summary := ProviderLegacySummary{
		Models:            []string{},
		FallbackModels:    append([]string{}, eff.FallbackModels...),
		Routes:            []ProviderLegacyRouteSummary{},
		RouteCount:        len(eff.ProviderRoutes),
		FreeOnly:          eff.ProviderFreeOnly,
		AllowPrivateHTTP:  eff.ProviderAllowPrivate,
		ProviderAPIKeySet: strings.TrimSpace(eff.ProviderAPIKey) != "",
		FallbackAPIKeySet: strings.TrimSpace(eff.FallbackAPIKey) != "",
	}
	configured := strings.TrimSpace(eff.ProviderURL) != "" ||
		strings.TrimSpace(eff.ProviderModel) != "" ||
		len(eff.FallbackModels) > 0 ||
		len(eff.ProviderRoutes) > 0
	summary.Configured = configured
	if !configured {
		return summary
	}
	summary.Active = !registryActive
	brandEndpoint := eff.ProviderURL
	brandModel := eff.ProviderModel
	summary.ProviderURL = strings.TrimSpace(eff.ProviderURL)
	summary.ProviderModel = strings.TrimSpace(eff.ProviderModel)
	summary.FallbackProviderURL = strings.TrimSpace(eff.FallbackURL)
	if len(eff.ProviderRoutes) > 0 {
		resolved, err := configstore.ResolveProviderRoutes(eff)
		if err != nil {
			// Do not leak secrets from validation text; the message is only
			// shown as a redacted operator-facing configuration issue.
			summary.ValidationError = "providerRoutes could not be resolved; check the operator configuration"
		} else {
			seenModels := map[string]struct{}{}
			for _, route := range resolved {
				summary.Routes = append(summary.Routes, ProviderLegacyRouteSummary{
					ID:         route.ID,
					Model:      route.Model,
					Endpoint:   route.Endpoint,
					Credential: route.Credential,
				})
				if _, ok := seenModels[route.Model]; !ok && route.Model != "" {
					seenModels[route.Model] = struct{}{}
					summary.Models = append(summary.Models, route.Model)
				}
				if brandEndpoint == "" && route.Endpoint != "" {
					brandEndpoint = route.Endpoint
					brandModel = route.Model
				}
			}
		}
	} else {
		if summary.ProviderModel != "" {
			summary.Models = append(summary.Models, summary.ProviderModel)
		}
		for _, model := range eff.FallbackModels {
			model = strings.TrimSpace(model)
			if model != "" {
				summary.Models = append(summary.Models, model)
			}
		}
	}
	summary.ModelCount = len(summary.Models)
	summary.Name = providerBrandForEndpoint(brandEndpoint, brandModel)
	summary.Protocol = providerProtocolForEndpoint(brandEndpoint, eff.ProviderFreeOnly)
	return summary
}

func (s *Server) effectiveLegacyConfig() (configstore.Config, error) {
	return configstore.LoadEffective(s.setupConfigPath())
}

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.defaultWorkspaceID(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ps, ok := s.store.(store.ProviderRegistryStore)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"providers": []*store.ProviderRecord{}, "count": 0, "activeSource": "none", "legacy": buildLegacyProviderSummary(configstore.Config{}, false)})
		return
	}
	list, err := ps.ListProviders(r.Context(), workspace)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list providers: %v", err)))
		return
	}
	registryActive := false
	for _, p := range list {
		if p.Enabled {
			registryActive = true
			break
		}
	}
	eff, _ := s.effectiveLegacyConfig()
	legacy := buildLegacyProviderSummary(eff, registryActive)
	activeSource := "none"
	if registryActive {
		activeSource = "registry"
	} else if legacy.Configured {
		activeSource = "environment"
	}
	for _, p := range list {
		p.SealedKey = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"providers":    list,
		"count":        len(list),
		"activeSource": activeSource,
		"legacy":       legacy,
	})
}

func (s *Server) handleSaveProvider(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.defaultWorkspaceID(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ps, ok := s.store.(store.ProviderRegistryStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support provider registry"))
		return
	}
	var req struct {
		ID               string `json:"id"`
		Name             string `json:"name"`
		Protocol         string `json:"protocol"`
		BaseURL          string `json:"baseUrl"`
		APIKey           string `json:"apiKey,omitempty"`
		AllowPrivateHTTP bool   `json:"allowPrivateHttp"`
		Enabled          *bool  `json:"enabled,omitempty"`
		Position         *int   `json:"position,omitempty"`
		FreeOnly         bool   `json:"freeOnly"`
		TimeoutSeconds   int    `json:"timeoutSeconds"`
		MaxRetries       int    `json:"maxRetries"`
		ImportLegacy     bool   `json:"importLegacy"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	if req.ImportLegacy {
		s.handleImportLegacyProviders(w, r, workspace, ps)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Protocol = strings.TrimSpace(req.Protocol)
	if req.Protocol == "" {
		req.Protocol = protocols.OpenAIChat
	}
	if !protocols.ValidProtocol(req.Protocol) {
		writeProblem(w, InvalidInput(routeOf(r), "protocol must be openai_chat, openai_responses, anthropic, gemini, ollama, or local_command"))
		return
	}
	if req.Name == "" {
		writeProblem(w, InvalidInput(routeOf(r), "provider name is required"))
		return
	}
	if req.Protocol != protocols.LocalCommand {
		if err := protocols.ValidateEndpoint(req.BaseURL, req.AllowPrivateHTTP); err != nil {
			writeProblem(w, InvalidInput(routeOf(r), err.Error()))
			return
		}
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = string(store.NewID("prov_"))
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	pos := 0
	if req.Position != nil {
		pos = *req.Position
	} else if existing, err := ps.ListProviders(r.Context(), workspace); err == nil {
		pos = len(existing)
	}
	rec := &store.ProviderRecord{
		ID:             id,
		WorkspaceID:    workspace,
		Name:           req.Name,
		Protocol:       req.Protocol,
		BaseURL:        strings.TrimSpace(req.BaseURL),
		Enabled:        enabled,
		Position:       pos,
		FreeOnly:       req.FreeOnly,
		TimeoutSeconds: req.TimeoutSeconds,
		MaxRetries:     req.MaxRetries,
	}
	if strings.TrimSpace(req.APIKey) != "" && req.APIKey != "***" {
		rec.SealedKey = strings.TrimSpace(req.APIKey)
		rec.KeyHint = keyHint(req.APIKey)
		rec.KeySet = true
	}
	if err := ps.SaveProvider(r.Context(), rec); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("save provider: %v", err)))
		return
	}
	rec.SealedKey = ""
	writeJSON(w, http.StatusOK, rec)
}

type legacyProviderCandidate struct {
	id         string
	name       string
	protocol   string
	endpoint   string
	model      string
	apiKey     string
	credential string
}

func legacyProviderID(workspace, endpoint, model, credential string) string {
	sum := sha256.Sum256([]byte(workspace + "|" + endpoint + "|" + model + "|" + credential))
	return "prov_legacy_" + hex.EncodeToString(sum[:6])
}

func legacyCandidates(cfg configstore.Config) ([]legacyProviderCandidate, error) {
	if err := configstore.ValidateProviderConfig(cfg); err != nil {
		return nil, err
	}
	if _, err := engine.BuildProviderChain(engine.ProviderChainConfig{
		Endpoint:         strings.TrimSpace(cfg.ProviderURL),
		Model:            strings.TrimSpace(cfg.ProviderModel),
		APIKey:           cfg.ProviderAPIKey,
		AllowPrivateHTTP: cfg.ProviderAllowPrivate,
		FreeOnly:         cfg.ProviderFreeOnly,
		Routes:           cfg.ProviderRoutes,
		FallbackModels:   cfg.FallbackModels,
		FallbackEndpoint: cfg.FallbackURL,
		FallbackAPIKey:   cfg.FallbackAPIKey,
	}); err != nil {
		return nil, err
	}
	primaryEndpoint := strings.TrimSpace(cfg.ProviderURL)
	fallbackEndpoint := strings.TrimSpace(cfg.FallbackURL)
	if fallbackEndpoint == "" {
		fallbackEndpoint = primaryEndpoint
	}
	primaryKey := strings.TrimSpace(cfg.ProviderAPIKey)
	fallbackKey := strings.TrimSpace(cfg.FallbackAPIKey)
	if fallbackKey == "" && endpointOriginKey(fallbackEndpoint) == endpointOriginKey(primaryEndpoint) {
		fallbackKey = primaryKey
	}
	makeCandidate := func(credential, endpoint, model, key string) legacyProviderCandidate {
		brand := providerBrandForEndpoint(endpoint, model)
		name := brand
		if strings.TrimSpace(model) != "" {
			name = fmt.Sprintf("%s (%s)", brand, model)
		}
		return legacyProviderCandidate{
			id:         legacyProviderID(cfg.ProviderURL, endpoint, model, credential),
			name:       name,
			protocol:   providerProtocolForEndpoint(endpoint, cfg.ProviderFreeOnly),
			endpoint:   endpoint,
			model:      model,
			apiKey:     key,
			credential: credential,
		}
	}
	if len(cfg.ProviderRoutes) > 0 {
		resolved, err := configstore.ResolveProviderRoutes(cfg)
		if err != nil {
			return nil, err
		}
		out := make([]legacyProviderCandidate, 0, len(resolved))
		for _, route := range resolved {
			key := ""
			switch route.Credential {
			case "primary":
				key = primaryKey
			case "fallback":
				key = fallbackKey
			}
			out = append(out, makeCandidate(route.ID+":"+route.Credential, route.Endpoint, route.Model, key))
		}
		return out, nil
	}
	if primaryEndpoint == "" || strings.TrimSpace(cfg.ProviderModel) == "" {
		return nil, errors.New("operator provider setup needs providerUrl and providerModel (or providerRoutes) to import")
	}
	out := []legacyProviderCandidate{makeCandidate("primary", primaryEndpoint, strings.TrimSpace(cfg.ProviderModel), primaryKey)}
	for _, model := range cfg.FallbackModels {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		out = append(out, makeCandidate("fallback", fallbackEndpoint, model, fallbackKey))
	}
	return out, nil
}

func (s *Server) handleImportLegacyProviders(w http.ResponseWriter, r *http.Request, workspace string, ps store.ProviderRegistryStore) {
	event := s.newAuditEvent(r, "settings.providers.import_legacy", "settings", "providers", store.AuditOutcomeFailure)
	event.Detail["interface"] = "http"
	defer func() { s.recordAudit(r, event) }()

	eff, err := s.effectiveLegacyConfig()
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("read operator provider setup: %v", err)))
		return
	}
	candidates, err := legacyCandidates(eff)
	if err != nil {
		writeProblem(w, InvalidInput(routeOf(r), err.Error()))
		return
	}
	if len(candidates) == 0 {
		writeProblem(w, InvalidInput(routeOf(r), "no operator provider setup is configured to import"))
		return
	}
	timeoutSeconds := eff.ProviderRouteTimeoutSeconds
	if timeoutSeconds <= 0 {
		timeoutSeconds = 90
	}
	imported := make([]*store.ProviderRecord, 0, len(candidates))
	created := make([]string, 0, len(candidates))
	for idx, cand := range candidates {
		rec := &store.ProviderRecord{
			ID:             cand.id,
			WorkspaceID:    workspace,
			Name:           cand.name,
			Protocol:       cand.protocol,
			BaseURL:        cand.endpoint,
			Enabled:        true,
			Position:       idx,
			FreeOnly:       eff.ProviderFreeOnly,
			TimeoutSeconds: timeoutSeconds,
			MaxRetries:     2,
		}
		if cand.apiKey != "" {
			rec.SealedKey = cand.apiKey
			rec.KeyHint = keyHint(cand.apiKey)
			rec.KeySet = true
		}
		if err := ps.SaveProvider(r.Context(), rec); err != nil {
			for _, id := range created {
				_ = ps.DeleteProvider(r.Context(), id)
			}
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("import provider: %v", err)))
			return
		}
		if cand.model != "" {
			if err := ps.UpsertProviderModel(r.Context(), &store.ProviderModelRecord{
				ProviderID:  rec.ID,
				ModelID:     cand.model,
				DisplayName: cand.model,
				PriceSource: "operator_config",
			}); err != nil {
				for _, id := range created {
					_ = ps.DeleteProvider(r.Context(), id)
				}
				writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("import provider model: %v", err)))
				return
			}
		}
		created = append(created, rec.ID)
		copyRec := *rec
		copyRec.SealedKey = ""
		imported = append(imported, &copyRec)
	}
	rule := &store.ProviderRoutingRule{
		WorkspaceID:        workspace,
		Step:               "default",
		ProviderIDs:        append([]string{}, created...),
		FailoverConditions: store.DefaultFailoverConditions(),
	}
	if rules, err := ps.ListProviderRouting(r.Context(), workspace); err == nil {
		for _, existing := range rules {
			if existing.RepositoryID == "" && existing.Step == "default" {
				rule.ID = existing.ID
				break
			}
		}
	}
	if err := ps.SaveProviderRouting(r.Context(), rule); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("import provider routing: %v", err)))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.Detail["providerCount"] = strconv.Itoa(len(imported))
	writeJSON(w, http.StatusOK, map[string]any{
		"imported":     imported,
		"count":        len(imported),
		"routing":      rule,
		"activeSource": "registry",
	})
}

func (s *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	ps, ok := s.store.(store.ProviderRegistryStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support provider registry"))
		return
	}
	id := pathValue(r, "providerId")
	if err := ps.DeleteProvider(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("provider %q not found", id)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("delete provider: %v", err)))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleReorderProviders(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.defaultWorkspaceID(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ps, ok := s.store.(store.ProviderRegistryStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support provider registry"))
		return
	}
	var req struct {
		OrderedIDs []string `json:"orderedIds"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	if err := ps.ReorderProviders(r.Context(), workspace, req.OrderedIDs); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("reorder providers: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"orderedIds": req.OrderedIDs})
}

// handleDetectProvider is strictly offline: it inspects key prefixes and URL
// hints without making any outbound network call.
func (s *Server) handleDetectProvider(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	var req struct {
		Key string `json:"key"`
		URL string `json:"url"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	k := strings.TrimSpace(req.Key)
	u := strings.ToLower(strings.TrimSpace(req.URL))
	protocol := protocols.OpenAIChat
	endpoint := ""
	name := "OpenAI-compatible"
	switch {
	case strings.HasPrefix(k, "sk-ant-"):
		protocol = protocols.Anthropic
		endpoint = "https://api.anthropic.com/v1/messages"
		name = "Anthropic"
	case strings.HasPrefix(k, "sk-or-"):
		protocol = protocols.OpenAIChat
		endpoint = "https://openrouter.ai/api/v1/chat/completions"
		name = "OpenRouter"
	case strings.HasPrefix(k, "AIza"):
		protocol = protocols.Gemini
		endpoint = "https://generativelanguage.googleapis.com/v1beta"
		name = "Google Gemini"
	case strings.HasPrefix(k, "sk-"):
		protocol = protocols.OpenAIChat
		endpoint = "https://api.openai.com/v1/chat/completions"
		name = "OpenAI"
	case strings.Contains(u, "anthropic"):
		protocol = protocols.Anthropic
		endpoint = "https://api.anthropic.com/v1/messages"
		name = "Anthropic"
	case strings.Contains(u, "11434") || strings.Contains(u, "ollama"):
		protocol = protocols.Ollama
		endpoint = "http://127.0.0.1:11434"
		name = "Ollama (local)"
	case strings.Contains(u, "generativelanguage.googleapis"):
		protocol = protocols.Gemini
		endpoint = "https://generativelanguage.googleapis.com/v1beta"
		name = "Google Gemini"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":     name,
		"protocol": protocol,
		"baseUrl":  endpoint,
		"offline":  true,
	})
}

// ProviderPreset describes one predefined provider setup catalog entry.
// No model IDs or vendor free-tier model lists are hardcoded here.
type ProviderPreset struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Protocol         string `json:"protocol"`
	BaseURL          string `json:"baseUrl"`
	RequiresKey      bool   `json:"requiresKey"`
	Local            bool   `json:"local"`
	AllowPrivateHint bool   `json:"allowPrivateHint,omitempty"`
	KeyPlaceholder   string `json:"keyPlaceholder,omitempty"`
	ModelPlaceholder string `json:"modelPlaceholder,omitempty"`
	Description      string `json:"description"`
}

func (s *Server) handleListProviderPresets(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	presets := []ProviderPreset{
		{ID: "ollama", Name: "Ollama (local)", Protocol: protocols.Ollama, BaseURL: "http://127.0.0.1:11434", RequiresKey: false, Local: true, ModelPlaceholder: "local model tag", Description: "Local open-weight models via Ollama API with zero outbound egress."},
		{ID: "lmstudio", Name: "LM Studio (local)", Protocol: protocols.OpenAIChat, BaseURL: "http://127.0.0.1:1234/v1/chat/completions", RequiresKey: false, Local: true, ModelPlaceholder: "loaded model id", Description: "Local OpenAI-compatible server bundled with LM Studio."},
		{ID: "llamacpp", Name: "llama.cpp server (local)", Protocol: protocols.OpenAIChat, BaseURL: "http://127.0.0.1:8080/v1/chat/completions", RequiresKey: false, Local: true, ModelPlaceholder: "served model name", Description: "Self-hosted llama-server speaking OpenAI chat completions."},
		{ID: "vllm", Name: "vLLM / SGLang (self-hosted)", Protocol: protocols.OpenAIChat, BaseURL: "http://127.0.0.1:8000/v1/chat/completions", RequiresKey: false, Local: true, AllowPrivateHint: true, ModelPlaceholder: "served model name", Description: "Self-hosted high-throughput OpenAI-compatible inference server."},
		{ID: "openai_chat", Name: "OpenAI (Chat Completions)", Protocol: protocols.OpenAIChat, BaseURL: "https://api.openai.com/v1/chat/completions", RequiresKey: true, KeyPlaceholder: "operator API key", ModelPlaceholder: "model id", Description: "Standard OpenAI Chat Completions wire protocol."},
		{ID: "openai_responses", Name: "OpenAI (Responses API)", Protocol: protocols.OpenAIResponses, BaseURL: "https://api.openai.com/v1/responses", RequiresKey: true, KeyPlaceholder: "operator API key", ModelPlaceholder: "model id", Description: "OpenAI Responses API wire protocol with reasoning token accounting."},
		{ID: "anthropic", Name: "Anthropic (Messages API)", Protocol: protocols.Anthropic, BaseURL: "https://api.anthropic.com/v1/messages", RequiresKey: true, KeyPlaceholder: "operator API key", ModelPlaceholder: "model id", Description: "Anthropic Messages API with prompt cache token accounting."},
		{ID: "gemini", Name: "Google Gemini", Protocol: protocols.Gemini, BaseURL: "https://generativelanguage.googleapis.com/v1beta", RequiresKey: true, KeyPlaceholder: "operator API key", ModelPlaceholder: "model id", Description: "Google Gemini generateContent endpoint."},
		{ID: "openrouter", Name: "OpenRouter", Protocol: protocols.OpenAIChat, BaseURL: "https://openrouter.ai/api/v1/chat/completions", RequiresKey: true, KeyPlaceholder: "operator API key", ModelPlaceholder: "provider/model", Description: "Bring-your-own-key router; configure any model directly from provider discovery."},
		{ID: "custom_openai", Name: "Custom OpenAI-compatible", Protocol: protocols.OpenAIChat, BaseURL: "", RequiresKey: false, AllowPrivateHint: true, ModelPlaceholder: "model id", Description: "Any HTTPS (or loopback/private-LAN opted-in) OpenAI-compatible endpoint."},
		{ID: "local_command", Name: "Local command", Protocol: protocols.LocalCommand, BaseURL: "", RequiresKey: false, Local: true, Description: "Operator-configured local executable run without shell interpolation."},
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"presets": presets,
		"count":   len(presets),
		"offline": true,
	})
}

func (s *Server) handleTestProvider(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	var req struct {
		Protocol         string `json:"protocol"`
		BaseURL          string `json:"baseUrl"`
		APIKey           string `json:"apiKey,omitempty"`
		Model            string `json:"model,omitempty"`
		AllowPrivateHTTP bool   `json:"allowPrivateHttp"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	if req.Protocol == "" {
		req.Protocol = protocols.OpenAIChat
	}
	if !protocols.ValidProtocol(req.Protocol) {
		writeProblem(w, InvalidInput(routeOf(r), "unsupported protocol"))
		return
	}
	start := time.Now()
	client, err := protocols.New(protocols.Config{
		Protocol:         req.Protocol,
		Endpoint:         req.BaseURL,
		APIKey:           req.APIKey,
		Model:            req.Model,
		Timeout:          15 * time.Second,
		AllowPrivateHTTP: req.AllowPrivateHTTP,
	})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	models, err := client.ListModels(ctx)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "durationMs": elapsed, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "durationMs": elapsed, "models": models, "count": len(models)})
}

// handleLocalDetect checks only loopback Ollama (11434) and LM Studio (1234).
func (s *Server) handleLocalDetect(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	client := &http.Client{
		Timeout: 400 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	type localFound struct {
		Name     string   `json:"name"`
		Protocol string   `json:"protocol"`
		BaseURL  string   `json:"baseUrl"`
		Models   []string `json:"models"`
	}
	found := []localFound{}
	check := func(name, protocol, base, tagsURL string, parser func([]byte) []string) {
		ctx, cancel := context.WithTimeout(r.Context(), 400*time.Millisecond)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, tagsURL, nil)
		if err != nil {
			return
		}
		resp, err := client.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			if resp != nil {
				_ = resp.Body.Close()
			}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		var buf [65536]byte
		n, _ := resp.Body.Read(buf[:])
		found = append(found, localFound{Name: name, Protocol: protocol, BaseURL: base, Models: parser(buf[:n])})
	}
	check("Ollama", protocols.Ollama, "http://127.0.0.1:11434", "http://127.0.0.1:11434/api/tags", func(b []byte) []string {
		var p struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
		}
		_ = json.Unmarshal(b, &p)
		out := make([]string, 0, len(p.Models))
		for _, m := range p.Models {
			out = append(out, m.Name)
		}
		return out
	})
	check("LM Studio", protocols.OpenAIChat, "http://127.0.0.1:1234/v1/chat/completions", "http://127.0.0.1:1234/v1/models", func(b []byte) []string {
		var p struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		_ = json.Unmarshal(b, &p)
		out := make([]string, 0, len(p.Data))
		for _, m := range p.Data {
			out = append(out, m.ID)
		}
		return out
	})
	writeJSON(w, http.StatusOK, map[string]any{"detected": found, "count": len(found)})
}

func (s *Server) handleListProviderModels(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	ps, ok := s.store.(store.ProviderRegistryStore)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"models": []*store.ProviderModelRecord{}, "count": 0})
		return
	}
	id := pathValue(r, "providerId")
	models, err := ps.ListProviderModels(r.Context(), id)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list provider models: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models, "count": len(models)})
}

func (s *Server) handleUpsertProviderModelPrice(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	ps, ok := s.store.(store.ProviderRegistryStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support provider models"))
		return
	}
	providerID := pathValue(r, "providerId")
	modelID := pathValue(r, "modelId")
	var req struct {
		DisplayName           string   `json:"displayName,omitempty"`
		ContextWindow         int      `json:"contextWindow,omitempty"`
		InputPricePer1M       *float64 `json:"inputPricePer1m,omitempty"`
		CachedInputPricePer1M *float64 `json:"cachedInputPricePer1m,omitempty"`
		OutputPricePer1M      *float64 `json:"outputPricePer1m,omitempty"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	now := time.Now().UTC()
	rec := &store.ProviderModelRecord{
		ProviderID:            providerID,
		ModelID:               modelID,
		DisplayName:           req.DisplayName,
		ContextWindow:         req.ContextWindow,
		InputPricePer1M:       req.InputPricePer1M,
		CachedInputPricePer1M: req.CachedInputPricePer1M,
		OutputPricePer1M:      req.OutputPricePer1M,
		PriceSource:           "manual",
		PriceUpdatedAt:        &now,
	}
	if err := ps.UpsertProviderModel(r.Context(), rec); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("update model price: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleListProviderRouting(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.defaultWorkspaceID(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ps, ok := s.store.(store.ProviderRegistryStore)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"rules": []*store.ProviderRoutingRule{}, "count": 0})
		return
	}
	rules, err := ps.ListProviderRouting(r.Context(), workspace)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list routing: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules, "count": len(rules)})
}

func (s *Server) handleSaveProviderRouting(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.defaultWorkspaceID(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ps, ok := s.store.(store.ProviderRegistryStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support routing"))
		return
	}
	var req store.ProviderRoutingRule
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	req.WorkspaceID = workspace
	if req.Step == "" {
		req.Step = "default"
	}
	if req.ProviderIDs == nil {
		req.ProviderIDs = []string{}
	}
	if err := ps.SaveProviderRouting(r.Context(), &req); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("save routing: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleGetUsageSummary(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.defaultWorkspaceID(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ps, ok := s.store.(store.ProviderRegistryStore)
	if !ok {
		writeJSON(w, http.StatusOK, store.BuildUsageSummary(nil, time.Now().UTC().AddDate(0, 0, -14), time.Now().UTC(), nil))
		return
	}
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -13)
	to := now.Add(24 * time.Hour)
	if raw := strings.TrimSpace(r.URL.Query().Get("from")); raw != "" {
		if t, err := time.Parse("2006-01-02", raw); err == nil {
			from = t.UTC()
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("to")); raw != "" {
		if t, err := time.Parse("2006-01-02", raw); err == nil {
			to = t.UTC().Add(24*time.Hour - time.Nanosecond)
		}
	}
	project := strings.TrimSpace(r.URL.Query().Get("project"))
	summary, err := ps.GetUsageSummary(r.Context(), workspace, from, to, project)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("usage summary: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleListBudgets(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.defaultWorkspaceID(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ps, ok := s.store.(store.ProviderRegistryStore)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"budgets": []*store.BudgetConfig{}, "count": 0})
		return
	}
	list, err := ps.ListBudgets(r.Context(), workspace)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list budgets: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"budgets": list, "count": len(list)})
}

func (s *Server) handleSaveBudget(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.defaultWorkspaceID(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ps, ok := s.store.(store.ProviderRegistryStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support budgets"))
		return
	}
	var req store.BudgetConfig
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	req.WorkspaceID = workspace
	if req.ExceededAction == "" {
		req.ExceededAction = "free_or_local"
	}
	switch req.ExceededAction {
	case "free_or_local", "deterministic_only", "alert_only":
	default:
		writeProblem(w, InvalidInput(routeOf(r), "exceededAction must be free_or_local, deterministic_only, or alert_only"))
		return
	}
	if err := ps.SaveBudget(r.Context(), &req); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("save budget: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, req)
}
