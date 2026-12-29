package store

import (
	"testing"
	"time"
)

func TestBuildUsageSummaryProviderStatsAndBudgetRemaining(t *testing.T) {
	from := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 21, 23, 59, 0, 0, time.UTC)
	known := 1.25
	unknown := 0.0
	calls := []*ProviderCall{
		{
			ID: "c1", WorkspaceID: "ws1", RepositoryID: "repo1", SnapshotID: "snap1", RunID: "run1",
			Step: "first_read", ProviderID: "prov_1", ProviderName: "OpenRouter (model-a)", Protocol: "openai_chat",
			Model: "model-a", InputTokens: 1000, CachedInputTokens: 400, OutputTokens: 200, ReasoningTokens: 50,
			DurationMs: 1200, Outcome: "ok", CostKnown: true, CostUSD: &known, CostSource: "reported",
			CreatedAt: from.Add(2 * time.Hour),
		},
		{
			ID: "c2", WorkspaceID: "ws1", RepositoryID: "repo1", SnapshotID: "snap1", RunID: "run1",
			Step: "first_read", ProviderID: "prov_1", ProviderName: "OpenRouter (model-a)", Protocol: "openai_chat",
			Model: "model-a", DurationMs: 800, Outcome: "failed", ErrorCode: "rate_limited",
			CostKnown: false, CostSource: "unknown", CreatedAt: from.Add(3 * time.Hour),
		},
		{
			ID: "c3", WorkspaceID: "ws1", RepositoryID: "repo2", SnapshotID: "snap2", RunID: "run2",
			Step: "first_read", ProviderID: "prov_2", ProviderName: "Ollama", Protocol: "ollama",
			Model: "llama3", InputTokens: 500, OutputTokens: 100, DurationMs: 400, Outcome: "ok",
			CostKnown: true, CostUSD: &unknown, CostSource: "local_free", CreatedAt: to.Add(-time.Hour),
		},
	}
	limit := 2.0
	summary := BuildUsageSummary(calls, from, to, &limit)

	if summary.TotalCalls != 3 || summary.FailedCalls != 1 {
		t.Fatalf("call counts = %+v", summary)
	}
	if summary.SuccessRate < 66.6 || summary.SuccessRate > 66.7 {
		t.Fatalf("success rate = %v", summary.SuccessRate)
	}
	if summary.TotalDurationMs != 2400 || summary.AvgLatencyMs != 800 {
		t.Fatalf("latency = total %d avg %v", summary.TotalDurationMs, summary.AvgLatencyMs)
	}
	if summary.CostKnownCalls != 2 || summary.UnknownPriceCalls != 0 {
		t.Fatalf("cost known calls = %d unknown price = %d", summary.CostKnownCalls, summary.UnknownPriceCalls)
	}
	if summary.TotalTokens != 2250 {
		t.Fatalf("total tokens = %d, want 2250", summary.TotalTokens)
	}
	if summary.BudgetRemainingUSD == nil || *summary.BudgetRemainingUSD != 0.75 {
		t.Fatalf("budget remaining = %v, want 0.75", summary.BudgetRemainingUSD)
	}
	if len(summary.ByProvider) != 2 {
		t.Fatalf("byProvider = %+v", summary.ByProvider)
	}
	var openrouter, ollama *UsageBreakdownRow
	for i := range summary.ByProvider {
		switch summary.ByProvider[i].Key {
		case "OpenRouter (model-a)":
			openrouter = &summary.ByProvider[i]
		case "Ollama":
			ollama = &summary.ByProvider[i]
		}
	}
	if openrouter == nil || ollama == nil {
		t.Fatalf("provider rows = %+v", summary.ByProvider)
	}
	if openrouter.Calls != 2 || openrouter.FailedCalls != 1 || openrouter.CostUSD != 1.25 {
		t.Fatalf("openrouter row = %+v", openrouter)
	}
	if openrouter.ReasoningTokens != 50 || openrouter.TotalDurationMs != 2000 || openrouter.AvgLatencyMs != 1000 {
		t.Fatalf("openrouter detail = %+v", openrouter)
	}
	if ollama.Calls != 1 || ollama.CostUSD != 0 || ollama.AvgLatencyMs != 400 {
		t.Fatalf("ollama row = %+v", ollama)
	}
}
