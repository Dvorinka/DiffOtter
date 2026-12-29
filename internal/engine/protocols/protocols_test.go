package protocols

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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

func TestSupportsTemperatureAndModelDiscovery(t *testing.T) {
	noTemp := []string{
		"o1", "o1-mini", "o3", "o3-mini", "o4-mini",
		"gpt-5", "gpt-5-mini", "gpt-5.2", "openai/gpt-6.3-astra",
		"deepseek-reasoner", "deepseek/deepseek-r1", "deepseek-r1:free",
		"claude-sonnet-4-thinking", "model:thinking",
	}
	for _, m := range noTemp {
		if SupportsTemperature(m) {
			t.Errorf("expected SupportsTemperature(%q) == false", m)
		}
	}
	withTemp := []string{"gpt-4.1-mini", "gpt-4o", "claude-sonnet-4", "qwen2.5-coder:32b", "test-model"}
	for _, m := range withTemp {
		if !SupportsTemperature(m) {
			t.Errorf("expected SupportsTemperature(%q) == true", m)
		}
	}

	// OpenAI chat omits temperature on reasoning models, includes it on standard models,
	// sends response_format only when StructuredOutput=true, and parses context_window/max_model_len.
	var capturedBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "m1", "context_length": 128000},
					{"id": "m2", "context_window": 200000},
					{"id": "m3", "max_model_len": 32768},
				},
			})
			return
		}
		capturedBody = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&capturedBody)
		payload, _ := json.Marshal(map[string]any{
			"findings": []map[string]any{{
				"severity": "warning",
				"category": "correctness",
				"message":  "Example:\n```go\nfoo()\n```",
				"evidence": []map[string]any{{"path": "a.go", "side": "new", "startLine": 1, "endLine": 1}},
			}},
		})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": "````json\n" + string(payload) + "\n````"}}},
		})
	}))
	defer srv.Close()

	cReason, err := New(Config{Protocol: OpenAIChat, Endpoint: srv.URL + "/v1/chat/completions", Model: "openai/gpt-6.3-astra", StructuredOutput: true})
	if err != nil {
		t.Fatal(err)
	}
	res, err := cReason.Review(context.Background(), Request{UserPrompt: "patch"})
	if err != nil {
		t.Fatalf("reasoning review with 4-backtick nested fence: %v", err)
	}
	if _, hasTemp := capturedBody["temperature"]; hasTemp {
		t.Fatalf("reasoning model must omit temperature, got %+v", capturedBody)
	}
	if _, hasRF := capturedBody["response_format"]; !hasRF {
		t.Fatalf("expected response_format when StructuredOutput=true")
	}
	if len(res.Findings) != 1 || !strings.Contains(res.Findings[0].Message, "```go") {
		t.Fatalf("nested triple-backtick message corrupted: %+v", res.Findings)
	}
	models, err := cReason.ListModels(context.Background())
	if err != nil || len(models) != 3 || models[0].ContextWindow != 128000 || models[1].ContextWindow != 200000 || models[2].ContextWindow != 32768 {
		t.Fatalf("unexpected models discovery: %+v err=%v", models, err)
	}

	cStd, err := New(Config{Protocol: OpenAIChat, Endpoint: srv.URL + "/v1/chat/completions", Model: "gpt-4.1-mini"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cStd.Review(context.Background(), Request{UserPrompt: "patch"}); err != nil {
		t.Fatal(err)
	}
	if temp, ok := capturedBody["temperature"].(float64); !ok || temp != 0 {
		t.Fatalf("standard model must send temperature=0, got %+v", capturedBody)
	}
	if _, hasRF := capturedBody["response_format"]; hasRF {
		t.Fatalf("StructuredOutput defaults false; must omit response_format")
	}

	// OpenAI responses sends text.format when StructuredOutput=true.
	respSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBody = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&capturedBody)
		_ = json.NewEncoder(w).Encode(map[string]any{"output_text": `{"findings":[]}`})
	}))
	defer respSrv.Close()
	cResp, err := New(Config{Protocol: OpenAIResponses, Endpoint: respSrv.URL + "/v1/responses", Model: "gpt-5-mini", StructuredOutput: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cResp.Review(context.Background(), Request{UserPrompt: "patch"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := capturedBody["text"].(map[string]any); !ok {
		t.Fatalf("expected text.format on responses API with StructuredOutput=true, got %+v", capturedBody)
	}

	// Anthropic defaults max_tokens to 8192 and parses context_window / max_input_tokens.
	var antBody map[string]any
	antSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "a1", "context_window": 200000},
					{"id": "a2", "max_input_tokens": 100000},
				},
			})
			return
		}
		antBody = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&antBody)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]string{{"type": "text", "text": `{"findings":[]}`}},
		})
	}))
	defer antSrv.Close()
	cAnt, err := New(Config{Protocol: Anthropic, Endpoint: antSrv.URL + "/v1/messages", Model: "claude-test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cAnt.Review(context.Background(), Request{UserPrompt: "patch"}); err != nil {
		t.Fatal(err)
	}
	if mt, ok := antBody["max_tokens"].(float64); !ok || mt != 8192 {
		t.Fatalf("expected Anthropic default max_tokens=8192, got %+v", antBody["max_tokens"])
	}
	antModels, err := cAnt.ListModels(context.Background())
	if err != nil || len(antModels) != 2 || antModels[0].ContextWindow != 200000 || antModels[1].ContextWindow != 100000 {
		t.Fatalf("unexpected Anthropic models: %+v err=%v", antModels, err)
	}
}

func TestDoJSONPostRetryAndFastFail(t *testing.T) {
	t.Run("recovers_from_429_and_503", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := hits.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			if n == 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]string{"content": `{"findings":[]}`}}},
			})
		}))
		defer srv.Close()
		c, err := New(Config{Protocol: OpenAIChat, Endpoint: srv.URL + "/v1/chat/completions", Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Review(context.Background(), Request{UserPrompt: "p"}); err != nil {
			t.Fatalf("expected retry recovery, got %v", err)
		}
		if hits.Load() != 3 {
			t.Fatalf("hits = %d, want 3", hits.Load())
		}
	})

	for _, tc := range []struct {
		name   string
		status int
		code   string
	}{
		{"fast_fail_400", http.StatusBadRequest, "invalid_request"},
		{"fast_fail_401", http.StatusUnauthorized, "auth_refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()
			c, err := New(Config{Protocol: OpenAIChat, Endpoint: srv.URL + "/v1/chat/completions", Model: "m"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Review(context.Background(), Request{UserPrompt: "p"})
			var pe *ProviderError
			if !errors.As(err, &pe) || pe.Code != tc.code {
				t.Fatalf("expected code %q, got %v", tc.code, err)
			}
			if hits.Load() != 1 {
				t.Fatalf("non-retryable HTTP %d retried: hits=%d", tc.status, hits.Load())
			}
		})
	}

	t.Run("retry_after_respects_context_cancel", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer srv.Close()
		c, err := New(Config{Protocol: OpenAIChat, Endpoint: srv.URL + "/v1/chat/completions", Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err = c.Review(ctx, Request{UserPrompt: "p"})
		if err == nil || time.Since(start) > 600*time.Millisecond {
			t.Fatalf("Retry-After did not abort on context cancel promptly: err=%v elapsed=%s", err, time.Since(start))
		}
	})
}

func TestProtocolAPIKeyFileRotation(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "token.txt")
	if err := os.WriteFile(keyFile, []byte("first-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Authorization"))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": `{"findings":[]}`}}},
		})
	}))
	defer srv.Close()
	c, err := New(Config{Protocol: OpenAIChat, Endpoint: srv.URL + "/v1/chat/completions", Model: "m", APIKeyFile: keyFile})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Review(context.Background(), Request{UserPrompt: "p"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, []byte("rotated-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Review(context.Background(), Request{UserPrompt: "p"}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "Bearer first-token" || got[1] != "Bearer rotated-token" {
		t.Fatalf("expected rotated tokens across calls, got %#v", got)
	}
}
