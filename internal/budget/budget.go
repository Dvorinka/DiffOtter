// Package budget implements atomic monthly and per-PR spend reservation and
// settlement backed by store.BudgetStore (R50-07). Parallel workers reserve an
// estimated amount before calling a provider and settle after the call, so
// concurrent reviews cannot exceed monthly_limit_usd plus one in-flight call.
package budget

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

// Decisions returned by CheckAndReserve.
const (
	ActionAllow             = "allow"
	ActionUseFreeOrLocal    = "free_or_local"
	ActionDeterministicOnly = "deterministic_only"
	ActionAlertOnly         = "alert_only"
)

// Result describes the outcome of checking and optionally reserving budget.
type Result struct {
	Allowed        bool    `json:"allowed"`
	Action         string  `json:"action"`
	ReservationID  string  `json:"reservationId,omitempty"`
	SpentUSD       float64 `json:"spentUsd"`
	ReservedUSD    float64 `json:"reservedUsd"`
	LimitUSD       float64 `json:"limitUsd,omitempty"`
	PercentUsed    float64 `json:"percentUsed"`
	WarningReached bool    `json:"warningReached"`
	Exceeded       bool    `json:"exceeded"`
	Reason         string  `json:"reason,omitempty"`
}

// Store is the atomic reservation contract satisfied by postgres.Store and
// MemStore.
type Store interface {
	ReserveBudget(ctx context.Context, workspaceID, repoID, runID store.ID, estimatedUSD float64, expiresAt time.Time) (*store.BudgetReservationResult, error)
	SettleBudget(ctx context.Context, reservationID string, actualUSD float64, release bool) error
}

// EstimateReviewCost computes a conservative upper bound in USD for a call.
// If pricing is unknown, returns 0 so unknown-priced calls are tracked without
// fabricating fake dollars.
func EstimateReviewCost(inputChars int, inputPricePer1M, outputPricePer1M *float64) float64 {
	if inputPricePer1M == nil || outputPricePer1M == nil {
		return 0
	}
	estInputTok := float64(inputChars) / 3.5
	estOutputTok := 1500.0
	est := (estInputTok*(*inputPricePer1M) + estOutputTok*(*outputPricePer1M)) / 1_000_000.0
	if est < 0 {
		return 0
	}
	return est
}

// Reserve attempts to reserve estimatedUSD against the matching workspace or
// repository budget. When no budget is configured or enabled, returns Allow.
func Reserve(ctx context.Context, bs Store, workspaceID, repoID, runID store.ID, estimatedUSD float64) (Result, error) {
	if bs == nil {
		return Result{Allowed: true, Action: ActionAllow}, nil
	}
	res, err := bs.ReserveBudget(ctx, workspaceID, repoID, runID, estimatedUSD, time.Now().UTC().Add(15*time.Minute))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Result{Allowed: true, Action: ActionAllow}, nil
		}
		return Result{}, fmt.Errorf("reserve budget: %w", err)
	}
	out := Result{
		Allowed:        res.Allowed,
		Action:         res.Action,
		ReservationID:  res.ReservationID,
		SpentUSD:       res.SpentUSD,
		ReservedUSD:    res.ReservedUSD,
		LimitUSD:       res.LimitUSD,
		PercentUsed:    res.PercentUsed,
		WarningReached: res.WarningReached,
		Exceeded:       res.Exceeded,
		Reason:         res.Reason,
	}
	if out.Action == "" {
		if out.Allowed {
			out.Action = ActionAllow
		} else {
			out.Action = ActionDeterministicOnly
		}
	}
	return out, nil
}

// Settle finalizes a reservation with the actual reported/calculated USD cost.
func Settle(ctx context.Context, bs Store, reservationID string, actualUSD float64, release bool) error {
	if bs == nil || reservationID == "" {
		return nil
	}
	return bs.SettleBudget(ctx, reservationID, actualUSD, release)
}
