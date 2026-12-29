package postgres

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestBudgetReserveConcurrentEightWorkers(t *testing.T) {
	dsn := createTestDatabase(t)
	ctx := context.Background()
	if _, err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = s.Close() }()
	limit := 1.00
	if err := s.SaveBudget(ctx, &store.BudgetConfig{
		ID:              "bud_conc",
		WorkspaceID:     "shadow",
		MonthlyLimitUSD: &limit,
		WarnPercent:     80,
		ExceededAction:  "deterministic_only",
		Enabled:         true,
	}); err != nil {
		t.Fatalf("save budget: %v", err)
	}
	var allowed int32
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res, err := s.ReserveBudget(ctx, "shadow", "", store.ID(fmt.Sprintf("run_%d", idx)), 0.30, time.Now().UTC().Add(10*time.Minute))
			if err != nil {
				t.Errorf("worker %d reserve error: %v", idx, err)
				return
			}
			if res.Allowed {
				atomic.AddInt32(&allowed, 1)
			}
		}(i)
	}
	wg.Wait()
	// 8 * $0.30 = $2.40 against $1.00 cap -> at most 3 reservations ($0.90) allowed!
	if allowed != 3 {
		t.Fatalf("allowed = %d, want 3 (<= $1.00 limit)", allowed)
	}
}

func TestProviderRegistryUsageAndSummary(t *testing.T) {
	dsn := createTestDatabase(t)
	ctx := context.Background()
	if _, err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = s.Close() }()
	if err := s.SaveProvider(ctx, &store.ProviderRecord{
		ID:             "p1",
		WorkspaceID:    "shadow",
		Name:           "Primary OpenAI",
		Protocol:       "openai_chat",
		BaseURL:        "https://api.example.com/v1/chat/completions",
		SealedKey:      "sk-secret",
		KeyHint:        "...cret",
		Enabled:        true,
		Position:       0,
		TimeoutSeconds: 60,
	}); err != nil {
		t.Fatalf("save provider: %v", err)
	}
	inP, outP := 1.0, 2.0
	if err := s.UpsertProviderModel(ctx, &store.ProviderModelRecord{
		ProviderID:       "p1",
		ModelID:          "m-alpha",
		DisplayName:      "Alpha",
		InputPricePer1M:  &inP,
		OutputPricePer1M: &outP,
		PriceSource:      "manual",
	}); err != nil {
		t.Fatalf("upsert model: %v", err)
	}
	cost := 0.05
	now := time.Now().UTC()
	if err := s.RecordProviderCall(ctx, &store.ProviderCall{
		WorkspaceID:       "shadow",
		RepositoryID:      "octo/demo",
		SnapshotID:        "snap_1",
		RunID:             "run_1",
		Step:              "first_read",
		Attempt:           1,
		ProviderID:        "p1",
		ProviderName:      "Primary OpenAI",
		Protocol:          "openai_chat",
		Model:             "m-alpha",
		InputTokens:       1000,
		CachedInputTokens: 400,
		OutputTokens:      250,
		ReasoningTokens:   100,
		DurationMs:        1200,
		Outcome:           "ok",
		CostUSD:           &cost,
		CostKnown:         true,
		CostSource:        "reported",
		CreatedAt:         now,
	}); err != nil {
		t.Fatalf("record call: %v", err)
	}
	sum, err := s.GetUsageSummary(ctx, "shadow", now.Add(-24*time.Hour), now.Add(time.Hour), "")
	if err != nil {
		t.Fatalf("usage summary: %v", err)
	}
	if sum.TotalCalls != 1 || sum.TotalCostUSD != 0.05 || sum.TotalCachedTokens != 400 || sum.TotalReasoningTokens != 100 {
		t.Fatalf("unexpected usage summary: %+v", sum)
	}
}
