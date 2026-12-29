package protocols

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

type openAIResponsesClient struct {
	cfg    Config
	client *http.Client
}

// NewOpenAIResponses creates an OpenAI Responses API (/v1/responses) adapter.
func NewOpenAIResponses(cfg Config) (Client, error) {
	if err := ValidateEndpoint(cfg.Endpoint, cfg.AllowPrivateHTTP); err != nil {
		return nil, err
	}
	return &openAIResponsesClient{cfg: cfg, client: newHTTPClient(cfg.Timeout)}, nil
}

func (c *openAIResponsesClient) Protocol() string { return OpenAIResponses }
func (c *openAIResponsesClient) ID() string {
	return endpointID(OpenAIResponses, c.cfg.Model, c.cfg.Endpoint)
}

func (c *openAIResponsesClient) Review(ctx context.Context, req Request) (Response, error) {
	model := req.Model
	if model == "" {
		model = c.cfg.Model
	}
	sys := req.SystemPrompt
	if sys == "" {
		sys = DefaultSystemText
	}
	body := map[string]any{
		"model":        model,
		"instructions": sys,
		"input":        req.UserPrompt,
	}
	if req.StructuredOutput || c.cfg.StructuredOutput {
		body["text"] = map[string]any{
			"format": map[string]any{
				"type":   "json_schema",
				"name":   "diffotter_findings",
				"strict": true,
				"schema": FindingsJSONSchema(),
			},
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
		OutputText string `json:"output_text"`
		Output     []struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Usage *struct {
			InputTokens        int64 `json:"input_tokens"`
			OutputTokens       int64 `json:"output_tokens"`
			TotalTokens        int64 `json:"total_tokens"`
			InputTokensDetails *struct {
				CachedTokens int64 `json:"cached_tokens"`
			} `json:"input_tokens_details"`
			OutputTokensDetails *struct {
				ReasoningTokens int64 `json:"reasoning_tokens"`
			} `json:"output_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return Response{}, &ProviderError{Code: "invalid_response", Message: "invalid responses API payload"}
	}
	text := env.OutputText
	if text == "" {
		for _, item := range env.Output {
			for _, part := range item.Content {
				if part.Text != "" {
					text = part.Text
					break
				}
			}
			if text != "" {
				break
			}
		}
	}
	findings, err := decodeFindings(text)
	if err != nil {
		return Response{}, err
	}
	u := CallUsage{Protocol: OpenAIResponses, Model: model, DurationMs: dur, CostSource: "unknown"}
	if env.Usage != nil {
		u.InputTokens = env.Usage.InputTokens
		u.OutputTokens = env.Usage.OutputTokens
		u.TotalTokens = env.Usage.TotalTokens
		if u.TotalTokens == 0 {
			u.TotalTokens = u.InputTokens + u.OutputTokens
		}
		if env.Usage.InputTokensDetails != nil {
			u.CachedInputTokens = env.Usage.InputTokensDetails.CachedTokens
		}
		if env.Usage.OutputTokensDetails != nil {
			u.ReasoningTokens = env.Usage.OutputTokensDetails.ReasoningTokens
		}
		u.UsageKnown = u.TotalTokens > 0 || u.InputTokens > 0 || u.OutputTokens > 0
	} else {
		u.UnknownReason = "provider omitted usage object"
	}
	return Response{Findings: findings, Usage: u}, nil
}

func (c *openAIResponsesClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	chat := &openAIChatClient{cfg: c.cfg, client: c.client}
	return chat.ListModels(ctx)
}
