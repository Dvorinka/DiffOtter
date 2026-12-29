package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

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

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.defaultWorkspaceID(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	ps, ok := s.store.(store.ProviderRegistryStore)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"providers": []*store.ProviderRecord{}, "count": 0})
		return
	}
	list, err := ps.ListProviders(r.Context(), workspace)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list providers: %v", err)))
		return
	}
	for _, p := range list {
		p.SealedKey = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": list, "count": len(list)})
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
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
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
