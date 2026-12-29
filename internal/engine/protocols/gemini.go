package protocols

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

type geminiClient struct {
	cfg    Config
	client *http.Client
}

// NewGemini creates a Google Gemini generateContent adapter.
func NewGemini(cfg Config) (Client, error) {
	if err := ValidateEndpoint(cfg.Endpoint, cfg.AllowPrivateHTTP); err != nil {
		return nil, err
	}
	return &geminiClient{cfg: cfg, client: newHTTPClient(cfg.Timeout)}, nil
}

func (c *geminiClient) Protocol() string { return Gemini }
func (c *geminiClient) ID() string       { return endpointID(Gemini, c.cfg.Model, c.cfg.Endpoint) }

func (c *geminiClient) Review(ctx context.Context, req Request) (Response, error) {
	model := req.Model
	if model == "" {
		model = c.cfg.Model
	}
	sys := req.SystemPrompt
	if sys == "" {
		sys = DefaultSystemText
	}
	endpoint := strings.TrimRight(c.cfg.Endpoint, "/")
	if !strings.Contains(endpoint, ":generateContent") {
		endpoint = endpoint + "/models/" + url.PathEscape(model) + ":generateContent"
	}
	body := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]string{{"text": sys}},
		},
		"contents": []map[string]any{{
			"role":  "user",
			"parts": []map[string]string{{"text": req.UserPrompt}},
		}},
		"generationConfig": map[string]any{
			"temperature":      0,
			"responseMimeType": "application/json",
		},
	}
	headers := map[string]string{}
	if key := resolveAPIKey(c.cfg.APIKey, c.cfg.APIKeyFile); strings.TrimSpace(key) != "" {
		headers["x-goog-api-key"] = key
	}
	raw, dur, err := doJSONPost(ctx, c.client, endpoint, headers, body)
	if err != nil {
		return Response{}, err
	}
	var env struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		UsageMetadata *struct {
			PromptTokenCount        int64 `json:"promptTokenCount"`
			CandidatesTokenCount    int64 `json:"candidatesTokenCount"`
			CachedContentTokenCount int64 `json:"cachedContentTokenCount"`
			ThoughtsTokenCount      int64 `json:"thoughtsTokenCount"`
			TotalTokenCount         int64 `json:"totalTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || len(env.Candidates) == 0 {
		return Response{}, &ProviderError{Code: "invalid_response", Message: "invalid Gemini response"}
	}
	text := ""
	for _, p := range env.Candidates[0].Content.Parts {
		if p.Text != "" {
			text = p.Text
			break
		}
	}
	findings, err := decodeFindings(text)
	if err != nil {
		return Response{}, err
	}
	u := CallUsage{Protocol: Gemini, Model: model, DurationMs: dur, CostSource: "unknown"}
	if env.UsageMetadata != nil {
		u.InputTokens = env.UsageMetadata.PromptTokenCount
		u.CachedInputTokens = env.UsageMetadata.CachedContentTokenCount
		u.OutputTokens = env.UsageMetadata.CandidatesTokenCount
		u.ReasoningTokens = env.UsageMetadata.ThoughtsTokenCount
		u.TotalTokens = env.UsageMetadata.TotalTokenCount
		if u.TotalTokens == 0 {
			u.TotalTokens = u.InputTokens + u.OutputTokens + u.ReasoningTokens
		}
		u.UsageKnown = u.TotalTokens > 0
	} else {
		u.UnknownReason = "provider omitted usageMetadata"
	}
	return Response{Findings: findings, Usage: u}, nil
}

func (c *geminiClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	endpoint := strings.TrimRight(c.cfg.Endpoint, "/")
	if idx := strings.Index(endpoint, "/models/"); idx >= 0 {
		endpoint = endpoint[:idx]
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/models", nil)
	if err != nil {
		return nil, &ProviderError{Code: "unavailable", Message: "failed creating Gemini models request"}
	}
	if key := resolveAPIKey(c.cfg.APIKey, c.cfg.APIKeyFile); strings.TrimSpace(key) != "" {
		req.Header.Set("x-goog-api-key", key)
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
			Name            string `json:"name"`
			DisplayName     string `json:"displayName"`
			InputTokenLimit int    `json:"inputTokenLimit"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, &ProviderError{Code: "invalid_response", Message: "invalid Gemini models list"}
	}
	out := make([]ModelInfo, 0, len(payload.Models))
	for _, m := range payload.Models {
		id := strings.TrimPrefix(m.Name, "models/")
		if id != "" {
			out = append(out, ModelInfo{ID: id, DisplayName: m.DisplayName, ContextWindow: m.InputTokenLimit})
		}
	}
	return out, nil
}
