package cli

import (
	"context"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

type captureProviderRegistry struct {
	store.ProviderRegistryStore
	calls []*store.ProviderCall
}

func (c *captureProviderRegistry) RecordProviderCall(_ context.Context, call *store.ProviderCall) error {
	if call == nil {
		return nil
	}
	cp := *call
	c.calls = append(c.calls, &cp)
	return nil
}

func TestLegacyProviderAttemptObserverRecordsCalls(t *testing.T) {
	capture := &captureProviderRegistry{}
	observer := legacyProviderAttemptObserver(capture, true)
	if observer == nil {
		t.Fatal("expected observer for non-nil registry")
	}
	ctx := context.WithValue(context.Background(), providerRunContextKey{}, providerRunMeta{
		workspace: "ws1",
		repo:      "repo1",
		snapshot:  "snap1",
		run:       "run1",
	})
	observer(ctx, engine.ProviderAttempt{
		ProviderID: "openai-compatible:nvidia/nemotron-3.5-lightning:free:5c1332d5",
		Endpoint:   "https://openrouter.ai/api/v1/chat/completions",
		Model:      "nvidia/nemotron-3.5-lightning:free",
		Protocol:   "openai_chat",
		Attempt:    1,
		Outcome:    "ok",
		Duration:   1500 * time.Millisecond,
		Usage: &review.Usage{
			InputTokens:  120,
			OutputTokens: 30,
		},
		FreeOnly: true,
	})
	observer(ctx, engine.ProviderAttempt{
		ProviderID: "openai-compatible:vendor/fallback:free:5c1332d5",
		Endpoint:   "https://openrouter.ai/api/v1/chat/completions",
		Protocol:   "openai_chat",
		Attempt:    2,
		Outcome:    "failed",
		ErrorCode:  "timeout",
		Duration:   2500 * time.Millisecond,
	})
	observer(context.Background(), engine.ProviderAttempt{ProviderID: "ignored"})

	if len(capture.calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(capture.calls))
	}
	okCall := capture.calls[0]
	if okCall.WorkspaceID != "ws1" || okCall.RepositoryID != "repo1" || okCall.SnapshotID != "snap1" || okCall.RunID != "run1" {
		t.Fatalf("call scope = %+v", okCall)
	}
	if okCall.Step != "review" || okCall.Attempt != 1 || okCall.ProviderName != "OpenRouter" || okCall.Model != "nvidia/nemotron-3.5-lightning:free" {
		t.Fatalf("ok call metadata = %+v", okCall)
	}
	if okCall.Outcome != "ok" || okCall.InputTokens != 120 || okCall.OutputTokens != 30 || okCall.DurationMs != 1500 {
		t.Fatalf("ok call usage = %+v", okCall)
	}
	if !okCall.CostKnown || okCall.CostUSD == nil || *okCall.CostUSD != 0 || okCall.CostSource != "free_only" {
		t.Fatalf("ok call cost = %+v", okCall)
	}
	failCall := capture.calls[1]
	if failCall.Model != "vendor/fallback:free" || failCall.Outcome != "failed" || failCall.ErrorCode != "timeout" || failCall.CostSource != "unknown" || failCall.CostKnown {
		t.Fatalf("failed call = %+v", failCall)
	}
}

func TestModelFromProviderIDAndEndpointDisplayName(t *testing.T) {
	cases := map[string]string{
		"openai-compatible:nvidia/nemotron-3.5-lightning:free:5c1332d5":          "nvidia/nemotron-3.5-lightning:free",
		"openai-compatible:recursive/flint-v1.1:free:5c1332d5+fallback(other)":   "recursive/flint-v1.1:free",
		"openai-compatible:z-ai/glm-latest:free:5c1332d5+fallback(other, anoth)": "z-ai/glm-latest:free",
	}
	for in, want := range cases {
		if got := modelFromProviderID(in); got != want {
			t.Fatalf("modelFromProviderID(%q) = %q, want %q", in, got, want)
		}
	}
	if got := providerDisplayNameForEndpoint("https://openrouter.ai/api/v1/chat/completions"); got != "OpenRouter" {
		t.Fatalf("provider display name = %q", got)
	}
	if got := providerDisplayNameForEndpoint("https://gateway.example.com/v1/chat"); got != "gateway.example.com" {
		t.Fatalf("fallback display name = %q", got)
	}
}
