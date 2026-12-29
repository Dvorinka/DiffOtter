package protocols

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

type openAIChatClient struct {
	cfg    Config
	client *http.Client
}

// NewOpenAIChat creates an OpenAI Chat Completions (and compatible) adapter.
func NewOpenAIChat(cfg Config) (Client, error) {
	if err := ValidateEndpoint(cfg.Endpoint, cfg.AllowPrivateHTTP); err != nil {
		return nil, err
	}
	return &openAIChatClient{cfg: cfg, client: newHTTPClient(cfg.Timeout)}, nil
}

func (c *openAIChatClient) Protocol() string { return OpenAIChat }
func (c *openAIChatClient) ID() string       { return endpointID(OpenAIChat, c.cfg.Model, c.cfg.Endpoint) }

func (c *openAIChatClient) Review(ctx context.Context, req Request) (Response, error) {
	model := req.Model
	if model == "" {
		model = c.cfg.Model
	}
	sys := req.SystemPrompt
	if sys == "" {
		sys = DefaultSystemText
	}
	body := map[string]any{
		"model":  model,
		"stream": false,
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": req.UserPrompt},
		},
	}
	if SupportsTemperature(model) {
		body["temperature"] = 0
	}
	if req.StructuredOutput || c.cfg.StructuredOutput {
		body["response_format"] = map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "diffotter_findings",
				"strict": true,
				"schema": FindingsJSONSchema(),
			},
		}
	}
	if req.FreeOnly || c.cfg.FreeOnly {
		body["provider"] = map[string]any{
			"max_price": map[string]float64{"prompt": 0, "completion": 0, "request": 0},
		}
	}
	headers := map[string]string{}
	if key := resolveAPIKey(c.cfg.APIKey, c.cfg.APIKeyFile); strings.TrimSpace(key) != "" {
		headers["Authorization"] = "Bearer " + key
	}
	raw, dur, err := doJSONPost(ctx, c.client, c.cfg.Endpoint, headers, body)
	if err != nil {
		return Response{}, err
	}
	var env struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens        int64 `json:"prompt_tokens"`
			CompletionTokens    int64 `json:"completion_tokens"`
			TotalTokens         int64 `json:"total_tokens"`
			PromptTokensDetails *struct {
				CachedTokens int64 `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
			CompletionTokensDetails *struct {
				ReasoningTokens int64 `json:"reasoning_tokens"`
			} `json:"completion_tokens_details"`
			Cost *float64 `json:"cost"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || len(env.Choices) == 0 {
		return Response{}, &ProviderError{Code: "invalid_response", Message: "invalid chat completions response"}
	}
	findings, err := decodeFindings(env.Choices[0].Message.Content)
	if err != nil {
		return Response{}, err
	}
	u := CallUsage{Protocol: OpenAIChat, Model: model, DurationMs: dur, CostSource: "unknown"}
	if env.Usage != nil {
		u.InputTokens = env.Usage.PromptTokens
		u.OutputTokens = env.Usage.CompletionTokens
		u.TotalTokens = env.Usage.TotalTokens
		if u.TotalTokens == 0 {
			u.TotalTokens = u.InputTokens + u.OutputTokens
		}
		if env.Usage.PromptTokensDetails != nil {
			u.CachedInputTokens = env.Usage.PromptTokensDetails.CachedTokens
		}
		if env.Usage.CompletionTokensDetails != nil {
			u.ReasoningTokens = env.Usage.CompletionTokensDetails.ReasoningTokens
		}
		u.UsageKnown = u.TotalTokens > 0 || u.InputTokens > 0 || u.OutputTokens > 0
		if cost, ok := validCost(env.Usage.Cost); ok {
			u.CostUSD = cost
			u.CostKnown = true
			u.CostSource = "reported"
		}
	} else {
		u.UnknownReason = "provider omitted usage object"
	}
	return Response{Findings: findings, Usage: u}, nil
}

func (c *openAIChatClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	u := modelsURLFromEndpoint(c.cfg.Endpoint, "/models")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, &ProviderError{Code: "unavailable", Message: "failed creating models request"}
	}
	req.Header.Set("Accept", "application/json")
	if key := resolveAPIKey(c.cfg.APIKey, c.cfg.APIKeyFile); strings.TrimSpace(key) != "" {
		req.Header.Set("Authorization", "Bearer "+key)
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
			ID            string `json:"id"`
			Name          string `json:"name"`
			ContextLength int    `json:"context_length"`
			ContextWindow int    `json:"context_window"`
			MaxModelLen   int    `json:"max_model_len"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, &ProviderError{Code: "invalid_response", Message: "invalid models list"}
	}
	out := make([]ModelInfo, 0, len(payload.Data))
	for _, m := range payload.Data {
		if m.ID != "" {
			out = append(out, ModelInfo{
				ID:            m.ID,
				DisplayName:   m.Name,
				ContextWindow: firstPositiveInt(m.ContextLength, m.ContextWindow, m.MaxModelLen),
			})
		}
	}
	return out, nil
}
