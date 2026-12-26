package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func TestProviderTreeDFSOrderFailureInheritanceAndInvalidOutput(t *testing.T) {
	var mu sync.Mutex
	var rootAuth, otherAuth []string
	var rootModels, otherModels []string
	var rootHits, otherHits int
	s1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		rootHits++
		hit := rootHits
		rootAuth = append(rootAuth, r.Header.Get("Authorization"))
		var body chatRequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		rootModels = append(rootModels, body.Model)
		mu.Unlock()
		if hit == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[]}"}}]}`))
	}))
	defer s1.Close()
	s2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		otherHits++
		otherAuth = append(otherAuth, r.Header.Get("Authorization"))
		var body chatRequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		otherModels = append(otherModels, body.Model)
		mu.Unlock()
		// Valid HTTP envelope but malformed findings JSON: must be a provider
		// failure, never accepted as a clean result.
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"not json"}}]}`))
	}))
	defer s2.Close()

	provider, err := BuildProviderChain(ProviderChainConfig{
		Endpoint: s1.URL,
		Model:    "root-model",
		APIKey:   "primary-secret",
		Timeout:  time.Second,
		Routes: []configstore.ProviderRoute{
			{ID: "child-a", ParentID: "primary", Model: "child-a", Endpoint: s2.URL},
			{ID: "child-b", ParentID: "primary", Model: "child-b"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := provider.Review(context.Background(), Request{})
	if err != nil {
		t.Fatalf("tree review failed: %v", err)
	}
	if len(resp.Findings) != 0 {
		t.Fatalf("findings = %+v", resp.Findings)
	}
	if rootHits != 2 || otherHits != 1 {
		t.Fatalf("hits root=%d other=%d, want 2/1", rootHits, otherHits)
	}
	if len(rootAuth) != 2 || rootAuth[0] != "Bearer primary-secret" || rootAuth[1] != "Bearer primary-secret" {
		t.Fatalf("root auth = %#v", rootAuth)
	}
	if len(otherAuth) != 1 || otherAuth[0] != "" {
		t.Fatalf("off-origin child received credential: %#v", otherAuth)
	}
	if len(rootModels) != 2 || rootModels[0] != "root-model" || rootModels[1] != "child-b" {
		t.Fatalf("root models = %#v", rootModels)
	}
	if len(otherModels) != 1 || otherModels[0] != "child-a" {
		t.Fatalf("other models = %#v", otherModels)
	}
	if resp.Usage == nil || !strings.Contains(resp.Usage.Provider, "child-b") {
		t.Fatalf("winning usage provider = %+v", resp.Usage)
	}
}

func TestProviderTreeExplicitFallbackCredential(t *testing.T) {
	var mu sync.Mutex
	var otherAuth []string
	s1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer s1.Close()
	s2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		otherAuth = append(otherAuth, r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[]}"}}]}`))
	}))
	defer s2.Close()

	provider, err := BuildProviderChain(ProviderChainConfig{
		Endpoint:         s1.URL,
		Model:            "root-model",
		APIKey:           "primary-secret",
		FallbackEndpoint: s2.URL,
		FallbackAPIKey:   "fallback-secret",
		Timeout:          time.Second,
		Routes: []configstore.ProviderRoute{
			{ID: "fb", ParentID: "primary", Model: "fb-model", Endpoint: s2.URL, Credential: "fallback"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Review(context.Background(), Request{}); err != nil {
		t.Fatalf("fallback credential review failed: %v", err)
	}
	if len(otherAuth) != 1 || otherAuth[0] != "Bearer fallback-secret" {
		t.Fatalf("fallback auth = %#v", otherAuth)
	}
}

func TestProviderTreeAllFailRedactsSecretsAndBounds(t *testing.T) {
	s1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer s1.Close()
	s2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer s2.Close()

	provider, err := BuildProviderChain(ProviderChainConfig{
		Endpoint:         s1.URL,
		Model:            "root-model",
		APIKey:           "primary-top-secret",
		FallbackEndpoint: s2.URL,
		FallbackAPIKey:   "fallback-top-secret",
		Timeout:          time.Second,
		Routes: []configstore.ProviderRoute{
			{ID: "fb", ParentID: "primary", Model: "fb-model", Endpoint: s2.URL, Credential: "fallback"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = provider.Review(context.Background(), Request{})
	if err == nil || !strings.Contains(err.Error(), "all 2 providers failed") {
		t.Fatalf("all-fail error = %v", err)
	}
	for _, secret := range []string{"primary-top-secret", "fallback-top-secret"} {
		if strings.Contains(err.Error(), secret) || strings.Contains(provider.ID(), secret) {
			t.Fatalf("provider failure leaked secret %q: %v", secret, err)
		}
	}

	// Huge explicit chains are rejected before any call.
	providers := make([]Provider, 1+configstore.MaxProviderRoutes+1)
	for i := range providers {
		providers[i] = &OpenAIProvider{id: "p"}
	}
	if _, err := NewFallbackProvider(providers...); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("oversized chain error = %v", err)
	}
}

func TestProviderTreeCancellationStopsFurtherNodes(t *testing.T) {
	hit := make(chan struct{}, 1)
	release := make(chan struct{})
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			select {
			case hit <- struct{}{}:
			default:
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-release:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	provider, err := BuildProviderChain(ProviderChainConfig{
		Endpoint: server.URL,
		Model:    "root-model",
		Timeout:  time.Second,
		Routes: []configstore.ProviderRoute{
			{ID: "second", ParentID: "primary", Model: "second-model"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := provider.Review(ctx, Request{})
		done <- err
	}()
	select {
	case <-hit:
	case <-time.After(2 * time.Second):
		t.Fatal("provider request did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("provider Review did not stop after cancellation")
	}
	close(release)
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want only the first node attempted", hits.Load())
	}

	// Already-cancelled context sends nothing.
	before := hits.Load()
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if _, err := provider.Review(ctx2, Request{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancel error = %v", err)
	}
	if hits.Load() != before {
		t.Fatalf("pre-cancelled context sent a request")
	}
}

func TestProviderInvalidOutputFailsRunNotClean(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[oops]}"}}]}`))
	}))
	defer server.Close()
	provider, err := BuildProviderChain(ProviderChainConfig{Endpoint: server.URL, Model: "malformed-model", Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	snap := testSnapshot(
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n line\n+added safe line\n",
		snapshot.File{Path: "a.go", Status: snapshot.FileModified, Added: 1},
	)
	res := Run(context.Background(), snap, Options{Provider: provider})
	validateResult(t, res)
	if res.State != review.StateFailed || res.Verdict != review.VerdictUnknown {
		t.Fatalf("malformed provider output state/verdict = %s/%s", res.State, res.Verdict)
	}
	if len(res.IncompleteReasons) == 0 || !strings.Contains(strings.Join(res.IncompleteReasons, " "), "provider review failed") {
		t.Fatalf("incomplete reasons = %#v", res.IncompleteReasons)
	}
}

func TestProviderTreeRouteHealthDeprioritizesRecentFailure(t *testing.T) {
	var rootHits, childHits atomic.Int32
	var rootHealthy atomic.Bool
	root := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rootHits.Add(1)
		if !rootHealthy.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[]}"}}]}`))
	}))
	defer root.Close()
	child := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		childHits.Add(1)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[]}"}}]}`))
	}))
	defer child.Close()

	provider, err := BuildProviderChain(ProviderChainConfig{
		Endpoint: root.URL,
		Model:    "primary-model",
		Timeout:  time.Second,
		Routes: []configstore.ProviderRoute{
			{ID: "child", ParentID: "primary", Model: "child-model", Endpoint: child.URL},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	fp, ok := provider.(*FallbackProvider)
	if !ok {
		t.Fatalf("provider type = %T, want *FallbackProvider", provider)
	}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	fp.now = func() time.Time { return now }

	// First call: root fails, healthy child succeeds and root is marked cooling.
	if _, err := provider.Review(context.Background(), Request{}); err != nil {
		t.Fatalf("first review: %v", err)
	}
	if rootHits.Load() != 1 || childHits.Load() != 1 {
		t.Fatalf("first hits root=%d child=%d, want 1/1", rootHits.Load(), childHits.Load())
	}
	// Second call within cooldown: healthy child takes precedence, root is skipped.
	if _, err := provider.Review(context.Background(), Request{}); err != nil {
		t.Fatalf("second review: %v", err)
	}
	if rootHits.Load() != 1 || childHits.Load() != 2 {
		t.Fatalf("second hits root=%d child=%d, want 1/2", rootHits.Load(), childHits.Load())
	}
	// After cooldown root is tried again; success clears its cooling state.
	rootHealthy.Store(true)
	now = now.Add(3 * time.Minute)
	if _, err := provider.Review(context.Background(), Request{}); err != nil {
		t.Fatalf("recovered review: %v", err)
	}
	if rootHits.Load() != 2 || childHits.Load() != 2 {
		t.Fatalf("recovered hits root=%d child=%d, want 2/2", rootHits.Load(), childHits.Load())
	}
	// Root stays first on the next call after recovery.
	if _, err := provider.Review(context.Background(), Request{}); err != nil {
		t.Fatalf("steady review: %v", err)
	}
	if rootHits.Load() != 3 || childHits.Load() != 2 {
		t.Fatalf("steady hits root=%d child=%d, want 3/2", rootHits.Load(), childHits.Load())
	}
}

func TestProviderTreeRouteTimeoutBoundsStalledRoute(t *testing.T) {
	var stalledHits, fastHits atomic.Int32
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stalledHits.Add(1)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer stalled.Close()
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fastHits.Add(1)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[]}"}}]}`))
	}))
	defer fast.Close()

	provider, err := BuildProviderChain(ProviderChainConfig{
		Endpoint:     stalled.URL,
		Model:        "slow-primary",
		Timeout:      5 * time.Second,
		RouteTimeout: 80 * time.Millisecond,
		Routes: []configstore.ProviderRoute{
			{ID: "fast", ParentID: "primary", Model: "fast-child", Endpoint: fast.URL},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := provider.Review(context.Background(), Request{}); err != nil {
		t.Fatalf("review with bounded slow route: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("route timeout did not bound stalled provider; elapsed=%s", elapsed)
	}
	if stalledHits.Load() != 1 {
		t.Fatalf("stalled route hits = %d, want 1 (route timeout must stop internal retries)", stalledHits.Load())
	}
	if fastHits.Load() != 1 {
		t.Fatalf("fast route hits = %d, want 1", fastHits.Load())
	}
	if _, err := BuildProviderChain(ProviderChainConfig{
		Endpoint:     fast.URL,
		Model:        "m",
		Timeout:      time.Second,
		RouteTimeout: -time.Second,
	}); err == nil || !strings.Contains(err.Error(), "route timeout") {
		t.Fatalf("negative route timeout error = %v", err)
	}
}

func TestProviderFreeOnlyValidationAndRequestPolicy(t *testing.T) {
	exact := configstore.FreeOnlyProviderEndpoint
	if _, err := NewOpenAICompatible(OpenAIConfig{Endpoint: exact, Model: "vendor/a:free", FreeOnly: true}); err != nil {
		t.Fatalf("free-only exact provider rejected: %v", err)
	}
	for _, cfg := range []OpenAIConfig{
		{Endpoint: exact + "/", Model: "vendor/a:free", FreeOnly: true},
		{Endpoint: "https://openrouter.ai/api/v1/chat/completions?x=1", Model: "vendor/a:free", FreeOnly: true},
		{Endpoint: exact, Model: "vendor/a", FreeOnly: true},
		{Endpoint: exact, Model: ":free", FreeOnly: true},
	} {
		if _, err := NewOpenAICompatible(cfg); err == nil {
			t.Fatalf("invalid free-only provider accepted: %+v", cfg)
		}
	}
	if _, err := BuildProviderChain(ProviderChainConfig{Endpoint: exact, Model: "vendor/a:free", FreeOnly: true, AllowPrivateHTTP: true}); err == nil {
		t.Fatal("free-only private HTTP override accepted")
	}
	if _, err := BuildProviderChain(ProviderChainConfig{Endpoint: exact, Model: "vendor/a:free", FreeOnly: true, FallbackModels: []string{"vendor/b"}}); err == nil {
		t.Fatal("free-only paid fallback model accepted")
	}
	if _, err := BuildProviderChain(ProviderChainConfig{Endpoint: exact, Model: "vendor/a:free", FreeOnly: true, FallbackEndpoint: "https://openrouter.ai/api/v1/chat/completions/"}); err == nil {
		t.Fatal("free-only fallback endpoint override accepted")
	}
	valid, err := BuildProviderChain(ProviderChainConfig{
		Endpoint: exact,
		Model:    "vendor/root:free",
		APIKey:   "free-key",
		FreeOnly: true,
		Routes: []configstore.ProviderRoute{
			{ID: "a", ParentID: "primary", Model: "vendor/a:free"},
			{ID: "b", ParentID: "a", Model: "vendor/b:free", Endpoint: exact, Credential: "primary"},
		},
	})
	if err != nil {
		t.Fatalf("valid free-only tree rejected: %v", err)
	}
	if strings.Contains(valid.ID(), "free-key") {
		t.Fatalf("provider ID leaked key: %q", valid.ID())
	}
	if _, err := BuildProviderChain(ProviderChainConfig{
		Endpoint: exact,
		Model:    "vendor/root:free",
		FreeOnly: true,
		Routes: []configstore.ProviderRoute{
			{ID: "a", ParentID: "primary", Model: "vendor/paid"},
		},
	}); err == nil {
		t.Fatal("free-only paid route model accepted")
	}
	if _, err := BuildProviderChain(ProviderChainConfig{
		Endpoint: exact,
		Model:    "vendor/root:free",
		FreeOnly: true,
		Routes: []configstore.ProviderRoute{
			{ID: "a", ParentID: "primary", Model: "vendor/a:free", Endpoint: "https://openrouter.ai/api/v1/chat/completions/"},
		},
	}); err == nil {
		t.Fatal("free-only route endpoint override accepted")
	}

	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		bodies = append(bodies, body)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[]}"}}]}`))
	}))
	defer server.Close()

	// Direct provider construction lets the loopback server observe the exact
	// free-only request policy while public constructors enforce the endpoint.
	p := &OpenAIProvider{endpoint: server.URL, model: "vendor/a:free", apiKey: "k", client: server.Client(), id: "free-test", freeOnly: true}
	if _, err := p.Review(context.Background(), Request{}); err != nil {
		t.Fatalf("free-only review: %v", err)
	}
	if len(bodies) != 1 {
		t.Fatalf("bodies = %d", len(bodies))
	}
	prefs, ok := bodies[0]["provider"].(map[string]any)
	if !ok {
		t.Fatalf("missing provider preferences: %#v", bodies[0])
	}
	if _, present := prefs["data_collection"]; present {
		t.Fatalf("data_collection must be omitted so OpenRouter account privacy settings apply, got %#v", prefs["data_collection"])
	}
	maxPrice, ok := prefs["max_price"].(map[string]any)
	if !ok {
		t.Fatalf("max_price = %#v", prefs["max_price"])
	}
	for _, key := range []string{"prompt", "completion", "request"} {
		value, present := maxPrice[key]
		if !present || value != float64(0) {
			t.Fatalf("max_price.%s = %#v present=%t, want explicit 0", key, value, present)
		}
	}
	if len(maxPrice) != 3 {
		t.Fatalf("max_price keys = %#v", maxPrice)
	}

	// Normal providers do not emit the paid/free routing block.
	normal, err := NewOpenAICompatible(OpenAIConfig{Endpoint: server.URL, Model: "vendor/a:free"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := normal.Review(context.Background(), Request{}); err != nil {
		t.Fatal(err)
	}
	if _, present := bodies[1]["provider"]; present {
		t.Fatalf("normal provider unexpectedly sent provider preferences: %#v", bodies[1])
	}
}
