package protocols

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

type ollamaClient struct {
	cfg    Config
	client *http.Client
}

// NewOllama creates a native Ollama (/api/chat + /api/tags) adapter.
func NewOllama(cfg Config) (Client, error) {
	if err := ValidateEndpoint(cfg.Endpoint, cfg.AllowPrivateHTTP); err != nil {
		return nil, err
	}
	return &ollamaClient{cfg: cfg, client: newHTTPClient(cfg.Timeout)}, nil
}

func (c *ollamaClient) Protocol() string { return Ollama }
func (c *ollamaClient) ID() string       { return endpointID(Ollama, c.cfg.Model, c.cfg.Endpoint) }

func (c *ollamaClient) Review(ctx context.Context, req Request) (Response, error) {
	model := req.Model
	if model == "" {
		model = c.cfg.Model
	}
	sys := req.SystemPrompt
	if sys == "" {
		sys = DefaultSystemText
	}
	endpoint := strings.TrimRight(c.cfg.Endpoint, "/")
	if !strings.HasSuffix(endpoint, "/api/chat") {
		endpoint += "/api/chat"
	}
	body := map[string]any{
		"model":  model,
		"stream": false,
		"format": "json",
		"options": map[string]any{
			"temperature": 0,
		},
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": req.UserPrompt},
		},
	}
	raw, dur, err := doJSONPost(ctx, c.client, endpoint, nil, body)
	if err != nil {
		return Response{}, err
	}
	var env struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		PromptEvalCount int64 `json:"prompt_eval_count"`
		EvalCount       int64 `json:"eval_count"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return Response{}, &ProviderError{Code: "invalid_response", Message: "invalid Ollama response"}
	}
	findings, err := decodeFindings(env.Message.Content)
	if err != nil {
		return Response{}, err
	}
	u := CallUsage{
		Protocol:     Ollama,
		Model:        model,
		InputTokens:  env.PromptEvalCount,
		OutputTokens: env.EvalCount,
		TotalTokens:  env.PromptEvalCount + env.EvalCount,
		DurationMs:   dur,
		UsageKnown:   env.PromptEvalCount > 0 || env.EvalCount > 0,
		CostUSD:      0,
		CostKnown:    true,
		CostSource:   "local_free",
	}
	return Response{Findings: findings, Usage: u}, nil
}

func (c *ollamaClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	u := modelsURLFromEndpoint(c.cfg.Endpoint, "/api/tags")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, &ProviderError{Code: "unavailable", Message: "failed creating Ollama tags request"}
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
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, &ProviderError{Code: "invalid_response", Message: "invalid Ollama tags response"}
	}
	out := make([]ModelInfo, 0, len(payload.Models))
	for _, m := range payload.Models {
		if m.Name != "" {
			out = append(out, ModelInfo{ID: m.Name, DisplayName: m.Name})
		}
	}
	return out, nil
}
