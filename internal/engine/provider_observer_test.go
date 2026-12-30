package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestProviderChainAttemptObserverRecordsFailureAndFallbackUsage(t *testing.T) {
	failServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer failServer.Close()
	okServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[]}"}}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
	}))
	defer okServer.Close()

	var attempts []ProviderAttempt
	chain, err := BuildProviderChain(ProviderChainConfig{
		Endpoint:         failServer.URL,
		Model:            "vendor/primary:free",
		FallbackModels:   []string{"vendor/fallback:free"},
		FallbackEndpoint: okServer.URL,
		Timeout:          2 * time.Second,
		AttemptObserver: func(_ context.Context, attempt ProviderAttempt) {
			attempts = append(attempts, attempt)
		},
	})
	if err != nil {
		t.Fatalf("BuildProviderChain: %v", err)
	}
	resp, err := chain.Review(context.Background(), Request{})
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if resp.Usage == nil || resp.Usage.Provider == "" {
		t.Fatalf("missing winning usage: %+v", resp.Usage)
	}
	if len(attempts) != 2 {
		t.Fatalf("attempts = %d, want 2: %+v", len(attempts), attempts)
	}
	first, second := attempts[0], attempts[1]
	if first.Outcome != "failed" || first.Attempt != 1 || first.Model != "vendor/primary:free" || first.Protocol != "openai_chat" || first.Endpoint != failServer.URL {
		t.Fatalf("first attempt = %+v", first)
	}
	if first.ErrorCode != "server_error" {
		t.Fatalf("first error code = %q, want server_error", first.ErrorCode)
	}
	if second.Outcome != "ok" || second.Attempt != 2 || second.Model != "vendor/fallback:free" || second.Endpoint != okServer.URL {
		t.Fatalf("second attempt = %+v", second)
	}
	if second.Usage == nil || second.Usage.InputTokens != 10 || second.Usage.OutputTokens != 5 {
		t.Fatalf("second usage = %+v", second.Usage)
	}
	if second.Duration <= 0 || first.Duration < 0 {
		t.Fatalf("unexpected durations first=%v second=%v", first.Duration, second.Duration)
	}
}

func TestProviderChainAttemptObserverTagsRouteTimeout(t *testing.T) {
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(500 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer stalled.Close()

	var attempts []ProviderAttempt
	chain, err := BuildProviderChain(ProviderChainConfig{
		Endpoint:     stalled.URL,
		Model:        "vendor/slow",
		Timeout:      5 * time.Second,
		RouteTimeout: 25 * time.Millisecond,
		AttemptObserver: func(_ context.Context, attempt ProviderAttempt) {
			attempts = append(attempts, attempt)
		},
	})
	if err != nil {
		t.Fatalf("BuildProviderChain: %v", err)
	}
	if _, err := chain.Review(context.Background(), Request{}); err == nil {
		t.Fatal("expected timeout error")
	}
	if len(attempts) != 1 {
		t.Fatalf("attempts = %d, want 1: %+v", len(attempts), attempts)
	}
	if attempts[0].Outcome != "failed" || attempts[0].ErrorCode != "timeout" {
		t.Fatalf("timeout attempt = %+v", attempts[0])
	}
}
