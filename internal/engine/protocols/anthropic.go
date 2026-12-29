package protocols

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

type anthropicClient struct {
	cfg    Config
	client *http.Client
}

// NewAnthropic creates an Anthropic Messages API (/v1/messages) adapter.
func NewAnthropic(cfg Config) (Client, error) {
	if err := ValidateEndpoint(cfg.Endpoint, cfg.AllowPrivateHTTP); err != nil {
		return nil, err
	}
	return &anthropicClient{cfg: cfg, client: newHTTPClient(cfg.Timeout)}, nil
}

func (c *anthropicClient) Protocol() string { return Anthropic }
func (c *anthropicClient) ID() string       { return endpointID(Anthropic, c.cfg.Model, c.cfg.Endpoint) }

func (c *anthropicClient) Review(ctx context.Context, req Request) (Response, error) {
	model := req.Model
	if model == "" {
		model = c.cfg.Model
	}
	sys := req.SystemPrompt
	if sys == "" {
		sys = DefaultSystemText
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 8192
	}
	body := map[string]any{
		"model":      model,
		"max_tokens": maxTokens,
		"system":     sys,
		"messages": []map[string]string{
			{"role": "user", "content": req.UserPrompt},
		},
	}
	headers := map[string]string{
		"anthropic-version": "2023-06-01",
	}
	if key := resolveAPIKey(c.cfg.APIKey, c.cfg.APIKeyFile); strings.TrimSpace(key) != "" {
		headers["x-api-key"] = key
	}
	raw, dur, err := doJSONPost(ctx, c.client, c.cfg.Endpoint, headers, body)
	if err != nil {
		return Response{}, err
	}
	var env struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage *struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return Response{}, &ProviderError{Code: "invalid_response", Message: "invalid Anthropic messages response"}
	}
	text := ""
	for _, part := range env.Content {
		if part.Type == "text" && part.Text != "" {
			text = part.Text
			break
		}
	}
	findings, err := decodeFindings(text)
	if err != nil {
		return Response{}, err
	}
	u := CallUsage{Protocol: Anthropic, Model: model, DurationMs: dur, CostSource: "unknown"}
	if env.Usage != nil {
		u.InputTokens = env.Usage.InputTokens
		u.CachedInputTokens = env.Usage.CacheReadInputTokens
		u.CacheWriteTokens = env.Usage.CacheCreationInputTokens
		u.OutputTokens = env.Usage.OutputTokens
		u.TotalTokens = u.InputTokens + u.CachedInputTokens + u.CacheWriteTokens + u.OutputTokens
		u.UsageKnown = u.TotalTokens > 0
	} else {
		u.UnknownReason = "provider omitted usage object"
	}
	return Response{Findings: findings, Usage: u}, nil
}

func (c *anthropicClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	u := modelsURLFromEndpoint(c.cfg.Endpoint, "/models")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, &ProviderError{Code: "unavailable", Message: "failed creating models request"}
	}
	req.Header.Set("anthropic-version", "2023-06-01")
	if key := resolveAPIKey(c.cfg.APIKey, c.cfg.APIKeyFile); strings.TrimSpace(key) != "" {
		req.Header.Set("x-api-key", key)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, classifyTransportError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, classifyHTTPStatus(resp.StatusCode)
	}
	raw, err := readBounded(resp.Body)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data []struct {
			ID             string `json:"id"`
			DisplayName    string `json:"display_name"`
			ContextWindow  int    `json:"context_window"`
			MaxInputTokens int    `json:"max_input_tokens"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, &ProviderError{Code: "invalid_response", Message: "invalid Anthropic models list"}
	}
	out := make([]ModelInfo, 0, len(payload.Data))
	for _, m := range payload.Data {
		if m.ID != "" {
			out = append(out, ModelInfo{
				ID:            m.ID,
				DisplayName:   m.DisplayName,
				ContextWindow: firstPositiveInt(m.ContextWindow, m.MaxInputTokens),
			})
		}
	}
	return out, nil
}
