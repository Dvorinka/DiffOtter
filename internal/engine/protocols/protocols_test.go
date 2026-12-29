package protocols

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAllProtocolsLoopbackFixtures(t *testing.T) {
	findingsJSON := `{"findings":[{"severity":"error","category":"short-label","message":"SQLi","evidence":[{"path":"a.go","side":"new","startLine":3,"endLine":3}]}]}`

	t.Run("openai_chat", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/models" {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"id": "gpt-test", "context_length": 128000}}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]string{"content": findingsJSON}}},
				"usage": map[string]any{
					"prompt_tokens":             100,
					"completion_tokens":         50,
					"total_tokens":              150,
					"prompt_tokens_details":     map[string]any{"cached_tokens": 40},
					"completion_tokens_details": map[string]any{"reasoning_tokens": 20},
					"cost":                      0.0025,
				},
			})
		}))
		defer srv.Close()
		c, err := New(Config{Protocol: OpenAIChat, Endpoint: srv.URL + "/v1/chat/completions", Model: "gpt-test", APIKey: "sk-test"})
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.Review(context.Background(), Request{UserPrompt: "patch"})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Findings) != 1 || res.Findings[0].Category != "correctness" {
			t.Fatalf("unexpected findings: %+v", res.Findings)
		}
		if res.Usage.CachedInputTokens != 40 || res.Usage.ReasoningTokens != 20 || !res.Usage.CostKnown || res.Usage.CostUSD != 0.0025 {
			t.Fatalf("unexpected usage: %+v", res.Usage)
		}
		models, err := c.ListModels(context.Background())
		if err != nil || len(models) != 1 || models[0].ContextWindow != 128000 {
			t.Fatalf("unexpected models: %+v err=%v", models, err)
		}
	})

	t.Run("openai_responses", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"output_text": findingsJSON,
				"usage": map[string]any{
					"input_tokens":          120,
					"output_tokens":         30,
					"total_tokens":          150,
					"input_tokens_details":  map[string]any{"cached_tokens": 60},
					"output_tokens_details": map[string]any{"reasoning_tokens": 10},
				},
			})
		}))
		defer srv.Close()
		c, err := New(Config{Protocol: OpenAIResponses, Endpoint: srv.URL + "/v1/responses", Model: "resp-test"})
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.Review(context.Background(), Request{UserPrompt: "patch"})
		if err != nil || res.Usage.CachedInputTokens != 60 || res.Usage.ReasoningTokens != 10 {
			t.Fatalf("res=%+v err=%v", res, err)
		}
	})

	t.Run("anthropic", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("x-api-key") != "ant-key" || r.Header.Get("anthropic-version") == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"content": []map[string]string{{"type": "text", "text": findingsJSON}},
				"usage": map[string]any{
					"input_tokens":                80,
					"output_tokens":               40,
					"cache_read_input_tokens":     200,
					"cache_creation_input_tokens": 50,
				},
			})
		}))
		defer srv.Close()
		c, err := New(Config{Protocol: Anthropic, Endpoint: srv.URL + "/v1/messages", Model: "claude-test", APIKey: "ant-key"})
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.Review(context.Background(), Request{UserPrompt: "patch"})
		if err != nil || res.Usage.CachedInputTokens != 200 || res.Usage.CacheWriteTokens != 50 || res.Usage.TotalTokens != 370 {
			t.Fatalf("res=%+v err=%v", res, err)
		}
	})

	t.Run("gemini", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("x-goog-api-key") != "gem-key" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{{
					"content": map[string]any{
						"parts": []map[string]string{{"text": findingsJSON}},
					},
				}},
				"usageMetadata": map[string]any{
					"promptTokenCount":        90,
					"candidatesTokenCount":    30,
					"cachedContentTokenCount": 45,
					"thoughtsTokenCount":      15,
					"totalTokenCount":         180,
				},
			})
		}))
		defer srv.Close()
		c, err := New(Config{Protocol: Gemini, Endpoint: srv.URL + "/v1beta", Model: "gemini-test", APIKey: "gem-key"})
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.Review(context.Background(), Request{UserPrompt: "patch"})
		if err != nil || res.Usage.CachedInputTokens != 45 || res.Usage.ReasoningTokens != 15 || res.Usage.TotalTokens != 180 {
			t.Fatalf("res=%+v err=%v", res, err)
		}
	})

	t.Run("ollama", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/tags" {
				_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "qwen2.5-coder:32b"}}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message":           map[string]string{"content": findingsJSON},
				"prompt_eval_count": 300,
				"eval_count":        40,
			})
		}))
		defer srv.Close()
		c, err := New(Config{Protocol: Ollama, Endpoint: srv.URL, Model: "qwen2.5-coder:32b"})
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.Review(context.Background(), Request{UserPrompt: "patch"})
		if err != nil || res.Usage.TotalTokens != 340 || !res.Usage.CostKnown || res.Usage.CostSource != "local_free" {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		models, err := c.ListModels(context.Background())
		if err != nil || len(models) != 1 || models[0].ID != "qwen2.5-coder:32b" {
			t.Fatalf("models=%+v err=%v", models, err)
		}
	})

	t.Run("auth_refused_returns_plain_message", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()
		c, err := New(Config{Protocol: OpenAIChat, Endpoint: srv.URL + "/v1/chat/completions", Model: "m", APIKey: "bad"})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Review(context.Background(), Request{UserPrompt: "x"})
		pe, ok := err.(*ProviderError)
		if !ok || pe.Code != "auth_refused" || pe.Message != "This key was refused" {
			t.Fatalf("expected auth_refused plain error, got %v", err)
		}
	})
}

func TestValidateEndpointBlocksSSRF(t *testing.T) {
	bad := []string{
		"http://169.254.169.254/latest/meta-data",
		"https://metadata.google.internal/computeMetadata/v1",
		"http://example.com/v1/chat/completions",
		"https://user:pass@example.com/v1",
		"https://example.com/v1?key=abc",
		"ftp://example.com/v1",
	}
	for _, u := range bad {
		if err := ValidateEndpoint(u, true); err == nil {
			t.Errorf("expected %q to be rejected", u)
		}
	}
	if err := ValidateEndpoint("http://127.0.0.1:11434", false); err != nil {
		t.Errorf("loopback http must be allowed: %v", err)
	}
	if err := ValidateEndpoint("http://10.0.0.50:8000/v1/chat/completions", true); err != nil {
		t.Errorf("private http opt-in must be allowed: %v", err)
	}
}
