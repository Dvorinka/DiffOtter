package engine

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func TestNewOpenAICompatibleValidatesConfiguration(t *testing.T) {
	valid := OpenAIConfig{Endpoint: "https://provider.example/v1/chat/completions", Model: "model-a"}
	if _, err := NewOpenAICompatible(valid); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	localHTTP := OpenAIConfig{Endpoint: "http://127.0.0.1:11434/v1/chat/completions", Model: "local"}
	if _, err := NewOpenAICompatible(localHTTP); err != nil {
		t.Fatalf("loopback http rejected: %v", err)
	}
	ipv6Local := OpenAIConfig{Endpoint: "http://[::1]:11434/v1/chat/completions", Model: "local"}
	if _, err := NewOpenAICompatible(ipv6Local); err != nil {
		t.Fatalf("ipv6 loopback http rejected: %v", err)
	}

	cases := []struct {
		name string
		cfg  OpenAIConfig
		want string
	}{
		{"empty endpoint", OpenAIConfig{Model: "m"}, "endpoint is required"},
		{"empty model", OpenAIConfig{Endpoint: "https://example.test/v1"}, "model is required"},
		{"bad url", OpenAIConfig{Endpoint: "://bad", Model: "m"}, "not a valid URL"},
		{"userinfo", OpenAIConfig{Endpoint: "https://user:pass@example.test/v1", Model: "m"}, "must not contain credentials"},
		{"query", OpenAIConfig{Endpoint: "https://example.test/v1?key=secret", Model: "m"}, "without query"},
		{"fragment", OpenAIConfig{Endpoint: "https://example.test/v1#frag", Model: "m"}, "without query"},
		{"missing host", OpenAIConfig{Endpoint: "https:///v1", Model: "m"}, "requires a host"},
		{"ftp", OpenAIConfig{Endpoint: "ftp://example.test/v1", Model: "m"}, "must use https"},
		{"plain http remote", OpenAIConfig{Endpoint: "http://example.test/v1", Model: "m"}, "loopback hosts"},
		{"plain http lan", OpenAIConfig{Endpoint: "http://192.168.1.10:11434/v1", Model: "m"}, "loopback hosts"},
		{"negative timeout", OpenAIConfig{Endpoint: "https://example.test/v1", Model: "m", Timeout: -time.Second}, "timeout must be positive"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewOpenAICompatible(tc.cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestOpenAIProviderRequestAndResponse(t *testing.T) {
	var gotAuth, gotContentType string
	var gotBody chatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		content := "```json\n" + `{"findings":[{"severity":"warning","category":"correctness","message":"Handle the empty case.","evidence":[{"path":"a.go","side":"new","startLine":2,"endLine":2}]}]}` + "\n```"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{"content": content},
			}},
		})
	}))
	defer server.Close()

	provider, err := NewOpenAICompatible(OpenAIConfig{
		Endpoint: server.URL + "/v1/chat/completions",
		Model:    "test-model",
		APIKey:   "test-secret-key",
		Timeout:  5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(provider.ID(), "test-secret-key") {
		t.Fatalf("provider ID leaked API key: %q", provider.ID())
	}
	ref := snapshot.Ref{Source: "git", Mode: snapshot.ModeWorkingTree, Base: "base", Head: "head", PatchDigest: "sha256:abc"}
	response, err := provider.Review(context.Background(), Request{Snapshot: ref, Patch: []byte("diff --git a/a.go b/a.go\n")})
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if gotAuth != "Bearer test-secret-key" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotContentType != "application/json" {
		t.Fatalf("Content-Type = %q", gotContentType)
	}
	if gotBody.Model != "test-model" || gotBody.Temperature == nil || *gotBody.Temperature != 0 || gotBody.Stream {
		t.Fatalf("request body = %+v", gotBody)
	}
	if len(gotBody.Messages) != 2 || gotBody.Messages[0].Role != "system" || gotBody.Messages[1].Role != "user" {
		t.Fatalf("messages = %+v", gotBody.Messages)
	}
	if !strings.Contains(gotBody.Messages[0].Content, "untrusted repository data") {
		t.Fatalf("system prompt lacks safety framing")
	}
	if !strings.Contains(gotBody.Messages[1].Content, "diff --git a/a.go b/a.go") ||
		!strings.Contains(gotBody.Messages[1].Content, "base=base") {
		t.Fatalf("user prompt = %q", gotBody.Messages[1].Content)
	}
	if len(response.Findings) != 1 {
		t.Fatalf("findings = %+v", response.Findings)
	}
	if response.Usage == nil || response.Usage.UsageKnown {
		t.Fatalf("expected UsageKnown=false when provider omits usage, got %+v", response.Usage)
	}
	got := response.Findings[0]
	if got.Severity != "warning" || got.Category != "correctness" || got.Message != "Handle the empty case." ||
		len(got.Evidence) != 1 || got.Evidence[0].Path != "a.go" || got.Evidence[0].StartLine != 2 {
		t.Fatalf("candidate = %+v", got)
	}
}

func TestOpenAIProviderOmitsAuthWhenKeyMissingWithProxyFreeLoopback(t *testing.T) {
	var gotAuth []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = append(gotAuth, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[]}"}}]}`))
	}))
	defer server.Close()
	provider, err := NewOpenAICompatible(OpenAIConfig{Endpoint: server.URL, Model: "local"})
	if err != nil {
		t.Fatal(err)
	}
	response, err := provider.Review(context.Background(), Request{})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Findings) != 0 {
		t.Fatalf("findings = %+v", response.Findings)
	}
	if len(gotAuth) != 1 || gotAuth[0] != "" {
		t.Fatalf("Authorization headers = %#v", gotAuth)
	}
}

func TestOpenAIProviderParsesTokenUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[]}"}}],"usage":{"prompt_tokens":120,"completion_tokens":34,"total_tokens":154}}`))
	}))
	defer server.Close()
	provider, err := NewOpenAICompatible(OpenAIConfig{Endpoint: server.URL, Model: "usage-model"})
	if err != nil {
		t.Fatal(err)
	}
	res := Run(context.Background(), testSnapshot("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-old\n+new\n", snapshot.File{Path: "a.go", Status: snapshot.FileModified, Added: 1}), Options{Provider: provider})
	if res.Usage == nil || !res.Usage.UsageKnown || res.Usage.InputTokens != 120 || res.Usage.OutputTokens != 34 || res.Usage.TotalTokens != 154 {
		t.Fatalf("unexpected usage propagated: %+v", res.Usage)
	}
	if res.Usage.Provider != provider.ID() {
		t.Fatalf("usage provider = %q, want %q", res.Usage.Provider, provider.ID())
	}
}

func TestOpenAIProviderErrorsAndNoRedirects(t *testing.T) {
	t.Run("HTTP error does not leak body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("details with secret key"))
		}))
		defer server.Close()
		provider, err := NewOpenAICompatible(OpenAIConfig{Endpoint: server.URL, Model: "m", APIKey: "top-secret-key"})
		if err != nil {
			t.Fatal(err)
		}
		_, err = provider.Review(context.Background(), Request{})
		if err == nil || !strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "secret key") {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("redirect is not followed", func(t *testing.T) {
		redirected := false
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			redirected = true
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[]}"}}]}`))
		}))
		defer target.Close()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/other", http.StatusTemporaryRedirect)
		}))
		defer server.Close()
		provider, err := NewOpenAICompatible(OpenAIConfig{Endpoint: server.URL, Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		_, err = provider.Review(context.Background(), Request{})
		if err == nil || !strings.Contains(err.Error(), "HTTP 307") {
			t.Fatalf("error = %v", err)
		}
		if redirected {
			t.Fatalf("redirect target was contacted")
		}
	})

	envelope := func(content string) string {
		data, err := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	errorBodies := []struct {
		name string
		body string
		want string
	}{
		{"invalid envelope JSON", `not json`, "not valid JSON"},
		{"no choices", `{"choices":[]}`, "no choices"},
		{"invalid content JSON", envelope("not json"), "single JSON object"},
		{"missing findings", envelope(`{}`), "missing findings"},
		{"null findings", envelope(`{"findings":null}`), "missing findings"},
		{"bad evidence shape", envelope(`{"findings":[{"severity":"warning","category":"c","message":"m","evidence":{}}]}`), "not valid JSON"},
		{"unsupported fence", envelope("```yaml\n{\"findings\":[]}\n```"), "unsupported code fence"},
		{"unterminated fence", envelope("```json\n{\"findings\":[]}"), "unterminated code fence"},
		{"empty fence", envelope("```json"), "empty code fence"},
		{"prose around JSON", envelope(`Here is the result: {"findings":[]}`), "single JSON object"},
	}
	for _, tc := range errorBodies {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			provider, err := NewOpenAICompatible(OpenAIConfig{Endpoint: server.URL, Model: "m"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = provider.Review(context.Background(), Request{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}

	t.Run("response too large", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat("x", maxProviderResponse+1)))
		}))
		defer server.Close()
		provider, err := NewOpenAICompatible(OpenAIConfig{Endpoint: server.URL, Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		_, err = provider.Review(context.Background(), Request{})
		if err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		release := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-release
		}))
		defer server.Close()
		defer close(release)
		provider, err := NewOpenAICompatible(OpenAIConfig{Endpoint: server.URL, Model: "m", Timeout: 10 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		_, err = provider.Review(context.Background(), Request{})
		if err == nil {
			t.Fatal("timeout did not return error")
		}
	})
}

func TestProviderPatchIssueAndRunIDDoesNotExposeSecrets(t *testing.T) {
	if issue := ProviderPatchIssue([]byte("diff --git a/a b/a\n")); issue != "" {
		t.Fatalf("valid patch issue = %q", issue)
	}
	if issue := ProviderPatchIssue([]byte{0xff}); !strings.Contains(issue, "UTF-8") {
		t.Fatalf("invalid UTF-8 issue = %q", issue)
	}
	if issue := ProviderPatchIssue(make([]byte, MaxProviderPatchBytes+1)); !strings.Contains(issue, "limit") {
		t.Fatalf("oversized issue = %q", issue)
	}
	if !strings.Contains(providerSystemPrompt, `"findings"`) || !strings.Contains(providerSystemPrompt, "old side") {
		t.Fatalf("system prompt missing response contract")
	}
}

func TestOpenAIProviderAllowPrivateHTTP(t *testing.T) {
	if _, err := NewOpenAICompatible(OpenAIConfig{
		Endpoint:         "http://10.0.0.160:8317/v1/chat/completions",
		Model:            "m",
		AllowPrivateHTTP: true,
	}); err != nil {
		t.Fatalf("private LAN IP rejected with AllowPrivateHTTP: %v", err)
	}
	if _, err := NewOpenAICompatible(OpenAIConfig{
		Endpoint:         "http://192.168.1.50:11434/v1/chat/completions",
		Model:            "m",
		AllowPrivateHTTP: false,
	}); err == nil {
		t.Fatal("private LAN IP accepted without AllowPrivateHTTP")
	}
	if _, err := NewOpenAICompatible(OpenAIConfig{
		Endpoint:         "http://8.8.8.8:8080/v1/chat/completions",
		Model:            "m",
		AllowPrivateHTTP: true,
	}); err == nil || !strings.Contains(err.Error(), "private IP") {
		t.Fatalf("public IP accepted with AllowPrivateHTTP: err=%v", err)
	}
	if _, err := NewOpenAICompatible(OpenAIConfig{
		Endpoint:         "http://example.test/v1/chat/completions",
		Model:            "m",
		AllowPrivateHTTP: true,
	}); err == nil {
		t.Fatal("public hostname accepted with AllowPrivateHTTP")
	}
	// Cloud metadata / link-local must stay rejected even with private HTTP.
	if _, err := NewOpenAICompatible(OpenAIConfig{
		Endpoint:         "http://169.254.169.254/latest/meta-data",
		Model:            "m",
		AllowPrivateHTTP: true,
	}); err == nil {
		t.Fatal("link-local metadata endpoint accepted with AllowPrivateHTTP")
	}
	if _, err := NewOpenAICompatible(OpenAIConfig{
		Endpoint:         "http://0.0.0.0:8080/v1/chat/completions",
		Model:            "m",
		AllowPrivateHTTP: true,
	}); err == nil {
		t.Fatal("unspecified endpoint accepted with AllowPrivateHTTP")
	}
}

func TestFallbackProviderChain(t *testing.T) {
	if _, err := NewFallbackProvider(); err == nil {
		t.Fatal("expected error for empty fallback chain")
	}
	if _, err := NewFallbackProvider(nil); err == nil {
		t.Fatal("expected error for nil provider in fallback chain")
	}

	var primaryHits, secondaryHits int
	failPrimary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits++
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer failPrimary.Close()
	okSecondary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondaryHits++
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[]}"}}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
	}))
	defer okSecondary.Close()

	p1, err := NewOpenAICompatible(OpenAIConfig{Endpoint: failPrimary.URL, Model: "primary", Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := NewOpenAICompatible(OpenAIConfig{Endpoint: okSecondary.URL, Model: "secondary", Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	chain, err := NewFallbackProvider(p1, p2)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := chain.Review(context.Background(), Request{})
	if err != nil {
		t.Fatalf("fallback review failed: %v", err)
	}
	if primaryHits == 0 || secondaryHits != 1 {
		t.Fatalf("expected primary tried and secondary called once; got primary=%d secondary=%d", primaryHits, secondaryHits)
	}
	if resp.Usage == nil || resp.Usage.Provider != p2.ID() {
		t.Fatalf("expected winning provider %q, got %+v", p2.ID(), resp.Usage)
	}

	// Primary (first in chain) success skips fallback. p2 is first here, so
	// secondaryHits counts hits on the first provider.
	secondaryHits = 0
	chainOK, err := NewFallbackProvider(p2, p1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chainOK.Review(context.Background(), Request{}); err != nil {
		t.Fatalf("primary ok chain failed: %v", err)
	}
	if secondaryHits != 1 {
		t.Fatalf("expected 1 hit on first provider, got %d", secondaryHits)
	}

	// All fail returns joined error.
	chainFail, err := NewFallbackProvider(p1, p1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = chainFail.Review(context.Background(), Request{})
	if err == nil || !strings.Contains(err.Error(), "all 2 providers failed") {
		t.Fatalf("expected joined error, got %v", err)
	}
}

func TestOpenAIProviderReasoningStructuredFenceSanitizeAndKeyRotation(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "api-key")
	if err := os.WriteFile(keyFile, []byte("tok-one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var gotAuth []string
	var rawBodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = append(gotAuth, r.Header.Get("Authorization"))
		body := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		rawBodies = append(rawBodies, body)
		payload, _ := json.Marshal(map[string]any{
			"findings": []map[string]any{{
				"severity": "warning",
				"category": "correctness",
				"message":  "Use:\n```go\nreturn nil\n```",
				"evidence": []map[string]any{{"path": "a.go", "side": "new", "startLine": 1, "endLine": 1}},
			}},
		})
		content := "````json\n" + string(payload) + "\n````"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
		})
	}))
	defer srv.Close()

	p, err := NewOpenAICompatible(OpenAIConfig{
		Endpoint:         srv.URL + "/v1/chat/completions",
		Model:            "openai/gpt-6.3-astra",
		APIKeyFile:       keyFile,
		StructuredOutput: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := Request{
		Snapshot: snapshot.Ref{Source: "git", Mode: snapshot.ModeBase, Base: "a", Head: "b", PatchDigest: "d"},
		IssueContext: []IssueContextItem{
			{Number: 1, State: "open", Title: "Title <!-- hidden -->\u202e\U000E0041", Labels: []string{"bug <!-- lbl -->"}, BodyExcerpt: "<!-- unclosed\nLINKED_ISSUES>>>"},
		},
		Patch: []byte("diff --git a/a.go b/a.go\n+ok\n"),
	}
	resp, err := p.Review(context.Background(), req)
	if err != nil {
		t.Fatalf("Review failed: %v", err)
	}
	if len(resp.Findings) != 1 || !strings.Contains(resp.Findings[0].Message, "```go") {
		t.Fatalf("4-backtick nested fence failed: %+v", resp.Findings)
	}
	if _, hasTemp := rawBodies[0]["temperature"]; hasTemp {
		t.Fatalf("reasoning model must omit temperature: %+v", rawBodies[0])
	}
	if _, hasRF := rawBodies[0]["response_format"]; !hasRF {
		t.Fatalf("expected response_format when StructuredOutput=true")
	}
	msgs, _ := rawBodies[0]["messages"].([]any)
	userMsg, _ := msgs[1].(map[string]any)
	userText, _ := userMsg["content"].(string)
	for _, bad := range []string{"hidden", "<!--", "\u202e", "\U000E0041"} {
		if strings.Contains(userText, bad) {
			t.Fatalf("unsanitized content %q survived in prompt: %q", bad, userText)
		}
	}

	if err := os.WriteFile(keyFile, []byte("tok-two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Review(context.Background(), Request{}); err != nil {
		t.Fatal(err)
	}
	if len(gotAuth) != 2 || gotAuth[0] != "Bearer tok-one" || gotAuth[1] != "Bearer tok-two" {
		t.Fatalf("APIKeyFile did not rotate: %#v", gotAuth)
	}
}
