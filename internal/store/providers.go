package store

import (
	"context"
	"sort"
	"strings"
	"time"
)

// ProviderRecord represents one configured AI provider row (R50-02).
// SealedKey is never serialized into JSON responses.
type ProviderRecord struct {
	ID             string     `json:"id"`
	WorkspaceID    string     `json:"workspaceId"`
	Name           string     `json:"name"`
	Protocol       string     `json:"protocol"`
	BaseURL        string     `json:"baseUrl"`
	SealedKey      string     `json:"-"`
	KeySet         bool       `json:"keySet"`
	KeyHint        string     `json:"keyHint,omitempty"`
	Enabled        bool       `json:"enabled"`
	Position       int        `json:"position"`
	FreeOnly       bool       `json:"freeOnly"`
	TimeoutSeconds int        `json:"timeoutSeconds"`
	MaxRetries     int        `json:"maxRetries"`
	CooldownUntil  *time.Time `json:"cooldownUntil,omitempty"`
	LastCheckAt    *time.Time `json:"lastCheckAt,omitempty"`
	LastCheckMs    *int       `json:"lastCheckMs,omitempty"`
	LastError      string     `json:"lastError,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

// ProviderModelRecord stores catalog/pricing facts for a provider model.
type ProviderModelRecord struct {
	ProviderID            string     `json:"providerId"`
	ModelID               string     `json:"modelId"`
	DisplayName           string     `json:"displayName,omitempty"`
	ContextWindow         int        `json:"contextWindow,omitempty"`
	InputPricePer1M       *float64   `json:"inputPricePer1m,omitempty"`
	CachedInputPricePer1M *float64   `json:"cachedInputPricePer1m,omitempty"`
	OutputPricePer1M      *float64   `json:"outputPricePer1m,omitempty"`
	PriceSource           string     `json:"priceSource,omitempty"`
	PriceUpdatedAt        *time.Time `json:"priceUpdatedAt,omitempty"`
}

// FailoverConditions controls which errors advance to the next provider.
type FailoverConditions struct {
	Timeout         bool `json:"timeout"`
	RateLimit       bool `json:"rateLimit"`
	ServerError     bool `json:"serverError"`
	AuthRefused     bool `json:"authRefused"`
	InvalidResponse bool `json:"invalidResponse"`
	ContextTooSmall bool `json:"contextTooSmall"`
	BudgetSpent     bool `json:"budgetSpent"`
}

// DefaultFailoverConditions returns all standard failover conditions enabled.
func DefaultFailoverConditions() FailoverConditions {
	return FailoverConditions{
		Timeout:         true,
		RateLimit:       true,
		ServerError:     true,
		AuthRefused:     true,
		InvalidResponse: true,
		ContextTooSmall: true,
		BudgetSpent:     true,
	}
}

// ProviderRoutingRule defines an ordered provider list for a scope and step.
type ProviderRoutingRule struct {
	ID                 string             `json:"id"`
	WorkspaceID        string             `json:"workspaceId"`
	RepositoryID       string             `json:"repositoryId,omitempty"`
	Step               string             `json:"step"` // default | first_read | second_look | summary | comment_reply
	ProviderIDs        []string           `json:"providerIds"`
	FailoverConditions FailoverConditions `json:"failoverConditions"`
	UpdatedAt          time.Time          `json:"updatedAt"`
}

// ProviderCall records one individual LLM call attempt (R50-05).
type ProviderCall struct {
	ID                string    `json:"id"`
	WorkspaceID       string    `json:"workspaceId"`
	RepositoryID      string    `json:"repositoryId,omitempty"`
	SnapshotID        string    `json:"snapshotId,omitempty"`
	RunID             string    `json:"runId,omitempty"`
	Step              string    `json:"step"`
	Attempt           int       `json:"attempt"`
	ProviderID        string    `json:"providerId,omitempty"`
	ProviderName      string    `json:"providerName,omitempty"`
	Protocol          string    `json:"protocol"`
	Model             string    `json:"model"`
	InputTokens       int64     `json:"inputTokens"`
	CachedInputTokens int64     `json:"cachedInputTokens"`
	CacheWriteTokens  int64     `json:"cacheWriteTokens"`
	OutputTokens      int64     `json:"outputTokens"`
	ReasoningTokens   int64     `json:"reasoningTokens"`
	DurationMs        int64     `json:"durationMs"`
	Outcome           string    `json:"outcome"` // ok | failed | skipped
	ErrorCode         string    `json:"errorCode,omitempty"`
	CostUSD           *float64  `json:"costUsd,omitempty"`
	CostKnown         bool      `json:"costKnown"`
	CostSource        string    `json:"costSource"` // reported | price_list | local_free | free_only | unknown
	CreatedAt         time.Time `json:"createdAt"`
}

// BudgetConfig defines monthly and per-PR spend limits and enforcement action.
type BudgetConfig struct {
	ID              string    `json:"id"`
	WorkspaceID     string    `json:"workspaceId"`
	RepositoryID    string    `json:"repositoryId,omitempty"`
	MonthlyLimitUSD *float64  `json:"monthlyLimitUsd,omitempty"`
	PerPRLimitUSD   *float64  `json:"perPrLimitUsd,omitempty"`
	WarnPercent     int       `json:"warnPercent"`
	ExceededAction  string    `json:"exceededAction"` // free_or_local | deterministic_only | alert_only
	Enabled         bool      `json:"enabled"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// BudgetReservationResult captures the outcome of an atomic budget check.
type BudgetReservationResult struct {
	Allowed        bool
	Action         string
	ReservationID  string
	SpentUSD       float64
	ReservedUSD    float64
	LimitUSD       float64
	PercentUsed    float64
	WarningReached bool
	Exceeded       bool
	Reason         string
}

// UsageSummary is returned by GET /v1/usage/summary (R50-06).
type UsageSummary struct {
	From                 string              `json:"from"`
	To                   string              `json:"to"`
	TotalCostUSD         float64             `json:"totalCostUsd"`
	ProjectedMonthUSD    float64             `json:"projectedMonthUsd"`
	AvgCostPerPRUSD      float64             `json:"avgCostPerPrUsd"`
	TotalCalls           int                 `json:"totalCalls"`
	FailedCalls          int                 `json:"failedCalls"`
	SuccessRate          float64             `json:"successRate"`
	AvgLatencyMs         float64             `json:"avgLatencyMs"`
	TotalDurationMs      int64               `json:"totalDurationMs"`
	CostKnownCalls       int                 `json:"costKnownCalls"`
	UnknownPriceCalls    int                 `json:"unknownPriceCalls"`
	TotalTokens          int64               `json:"totalTokens"`
	TotalInputTokens     int64               `json:"totalInputTokens"`
	TotalCachedTokens    int64               `json:"totalCachedTokens"`
	TotalCacheWriteToks  int64               `json:"totalCacheWriteTokens"`
	TotalOutputTokens    int64               `json:"totalOutputTokens"`
	TotalReasoningTokens int64               `json:"totalReasoningTokens"`
	CacheHitRate         float64             `json:"cacheHitRate"`
	BudgetLimitUSD       *float64            `json:"budgetLimitUsd,omitempty"`
	BudgetPercentUsed    float64             `json:"budgetPercentUsed"`
	BudgetRemainingUSD   *float64            `json:"budgetRemainingUsd,omitempty"`
	Daily                []UsageDailyBucket  `json:"daily"`
	ByModel              []UsageBreakdownRow `json:"byModel"`
	ByProject            []UsageBreakdownRow `json:"byProject"`
	ByProvider           []UsageBreakdownRow `json:"byProvider"`
	ByStep               []UsageBreakdownRow `json:"byStep"`
	ExpensivePRs         []UsageExpensivePR  `json:"expensivePrs"`
}

// UsageDailyBucket represents one UTC day in the stacked usage chart.
type UsageDailyBucket struct {
	Day          string  `json:"day"`
	InputTokens  int64   `json:"inputTokens"`
	CachedTokens int64   `json:"cachedTokens"`
	OutputTokens int64   `json:"outputTokens"`
	ReasoningTok int64   `json:"reasoningTokens"`
	CostUSD      float64 `json:"costUsd"`
	Calls        int     `json:"calls"`
}

// UsageBreakdownRow summarizes tokens/cost for a model, project, or step.
type UsageBreakdownRow struct {
	Key             string  `json:"key"`
	Calls           int     `json:"calls"`
	FailedCalls     int     `json:"failedCalls"`
	InputTokens     int64   `json:"inputTokens"`
	CachedTokens    int64   `json:"cachedTokens"`
	OutputTokens    int64   `json:"outputTokens"`
	ReasoningTokens int64   `json:"reasoningTokens"`
	TotalDurationMs int64   `json:"totalDurationMs"`
	AvgLatencyMs    float64 `json:"avgLatencyMs"`
	CostUSD         float64 `json:"costUsd"`
	UnknownPrice    int     `json:"unknownPriceCalls"`
}

// UsageExpensivePR highlights a costly PR with plain-English explanation.
type UsageExpensivePR struct {
	Repository string  `json:"repository"`
	SnapshotID string  `json:"snapshotId,omitempty"`
	Calls      int     `json:"calls"`
	CostUSD    float64 `json:"costUsd"`
	Tokens     int64   `json:"tokens"`
	Reason     string  `json:"reason"`
}

// ProviderRegistryStore is the optional additive interface implemented by
// postgres.Store and MemStore for R50-02..R50-07.
type ProviderRegistryStore interface {
	ListProviders(ctx context.Context, workspaceID string) ([]*ProviderRecord, error)
	SaveProvider(ctx context.Context, p *ProviderRecord) error
	DeleteProvider(ctx context.Context, id string) error
	ReorderProviders(ctx context.Context, workspaceID string, orderedIDs []string) error
	ListProviderModels(ctx context.Context, providerID string) ([]*ProviderModelRecord, error)
	UpsertProviderModel(ctx context.Context, m *ProviderModelRecord) error
	ListProviderRouting(ctx context.Context, workspaceID string) ([]*ProviderRoutingRule, error)
	SaveProviderRouting(ctx context.Context, rule *ProviderRoutingRule) error
	RecordProviderCall(ctx context.Context, call *ProviderCall) error
	ListProviderCalls(ctx context.Context, workspaceID string, from, to time.Time, project string) ([]*ProviderCall, error)
	GetUsageSummary(ctx context.Context, workspaceID string, from, to time.Time, project string) (*UsageSummary, error)
	ListBudgets(ctx context.Context, workspaceID string) ([]*BudgetConfig, error)
	SaveBudget(ctx context.Context, b *BudgetConfig) error
	ReserveBudget(ctx context.Context, workspaceID, repoID, runID ID, estimatedUSD float64, expiresAt time.Time) (*BudgetReservationResult, error)
	SettleBudget(ctx context.Context, reservationID string, actualUSD float64, release bool) error
}

// BuildUsageSummary aggregates raw provider_calls into the UsageSummary payload.
func BuildUsageSummary(calls []*ProviderCall, from, to time.Time, budgetLimit *float64) *UsageSummary {
	out := &UsageSummary{
		From:           from.UTC().Format("2006-01-02"),
		To:             to.UTC().Format("2006-01-02"),
		BudgetLimitUSD: budgetLimit,
		Daily:          []UsageDailyBucket{},
		ByModel:        []UsageBreakdownRow{},
		ByProject:      []UsageBreakdownRow{},
		ByProvider:     []UsageBreakdownRow{},
		ByStep:         []UsageBreakdownRow{},
		ExpensivePRs:   []UsageExpensivePR{},
	}
	daily := map[string]*UsageDailyBucket{}
	byModel := map[string]*UsageBreakdownRow{}
	byProject := map[string]*UsageBreakdownRow{}
	byProvider := map[string]*UsageBreakdownRow{}
	byStep := map[string]*UsageBreakdownRow{}
	type prAgg struct {
		repo, snapID string
		calls        int
		failed       int
		cost         float64
		tokens       int64
	}
	byPR := map[string]*prAgg{}

	addRow := func(m map[string]*UsageBreakdownRow, key string, c *ProviderCall, cost float64) {
		r := m[key]
		if r == nil {
			r = &UsageBreakdownRow{Key: key}
			m[key] = r
		}
		r.Calls++
		if c.Outcome != "ok" {
			r.FailedCalls++
		}
		r.InputTokens += c.InputTokens
		r.CachedTokens += c.CachedInputTokens
		r.OutputTokens += c.OutputTokens
		r.ReasoningTokens += c.ReasoningTokens
		r.TotalDurationMs += c.DurationMs
		r.CostUSD += cost
		if !c.CostKnown && c.Outcome == "ok" {
			r.UnknownPrice++
		}
	}

	for _, c := range calls {
		cost := 0.0
		if c.CostKnown && c.CostUSD != nil {
			cost = *c.CostUSD
		}
		out.TotalCalls++
		out.TotalCostUSD += cost
		out.TotalDurationMs += c.DurationMs
		if c.Outcome != "ok" {
			out.FailedCalls++
		}
		if c.CostKnown {
			out.CostKnownCalls++
		}
		out.TotalInputTokens += c.InputTokens
		out.TotalCachedTokens += c.CachedInputTokens
		out.TotalCacheWriteToks += c.CacheWriteTokens
		out.TotalOutputTokens += c.OutputTokens
		out.TotalReasoningTokens += c.ReasoningTokens
		if !c.CostKnown && c.Outcome == "ok" {
			out.UnknownPriceCalls++
		}

		day := c.CreatedAt.UTC().Format("2006-01-02")
		d := daily[day]
		if d == nil {
			d = &UsageDailyBucket{Day: day}
			daily[day] = d
		}
		d.InputTokens += c.InputTokens
		d.CachedTokens += c.CachedInputTokens
		d.OutputTokens += c.OutputTokens
		d.ReasoningTok += c.ReasoningTokens
		d.CostUSD += cost
		d.Calls++

		addRow(byModel, c.Model, c, cost)
		projKey := c.RepositoryID
		if projKey == "" {
			projKey = "unscoped"
		}
		addRow(byProject, projKey, c, cost)
		providerKey := strings.TrimSpace(c.ProviderName)
		if providerKey == "" {
			providerKey = strings.TrimSpace(c.ProviderID)
		}
		if providerKey == "" {
			providerKey = strings.TrimSpace(c.Protocol)
		}
		if providerKey == "" {
			providerKey = "unknown"
		}
		addRow(byProvider, providerKey, c, cost)
		stepKey := c.Step
		if stepKey == "" {
			stepKey = "first_read"
		}
		addRow(byStep, stepKey, c, cost)

		if c.SnapshotID != "" || c.RepositoryID != "" {
			pk := c.RepositoryID + "|" + c.SnapshotID
			p := byPR[pk]
			if p == nil {
				p = &prAgg{repo: c.RepositoryID, snapID: c.SnapshotID}
				byPR[pk] = p
			}
			p.calls++
			if c.Outcome != "ok" {
				p.failed++
			}
			p.cost += cost
			p.tokens += c.InputTokens + c.CachedInputTokens + c.OutputTokens + c.ReasoningTokens
		}
	}

	if totalIn := out.TotalInputTokens + out.TotalCachedTokens; totalIn > 0 {
		out.CacheHitRate = float64(out.TotalCachedTokens) * 100 / float64(totalIn)
	}
	out.TotalTokens = out.TotalInputTokens + out.TotalCachedTokens + out.TotalOutputTokens + out.TotalReasoningTokens
	if out.TotalCalls > 0 {
		out.SuccessRate = float64(out.TotalCalls-out.FailedCalls) * 100 / float64(out.TotalCalls)
		out.AvgLatencyMs = float64(out.TotalDurationMs) / float64(out.TotalCalls)
	}
	if len(byPR) > 0 {
		out.AvgCostPerPRUSD = out.TotalCostUSD / float64(len(byPR))
	}
	days := int(to.Sub(from).Hours()/24) + 1
	if days > 0 {
		out.ProjectedMonthUSD = (out.TotalCostUSD / float64(days)) * 30.0
	}
	if budgetLimit != nil && *budgetLimit > 0 {
		out.BudgetPercentUsed = (out.TotalCostUSD / *budgetLimit) * 100.0
		remaining := *budgetLimit - out.TotalCostUSD
		if remaining < 0 {
			remaining = 0
		}
		out.BudgetRemainingUSD = &remaining
	}

	for _, d := range daily {
		out.Daily = append(out.Daily, *d)
	}
	sort.Slice(out.Daily, func(i, j int) bool { return out.Daily[i].Day < out.Daily[j].Day })

	sortRows := func(m map[string]*UsageBreakdownRow) []UsageBreakdownRow {
		res := make([]UsageBreakdownRow, 0, len(m))
		for _, r := range m {
			if r.Calls > 0 {
				r.AvgLatencyMs = float64(r.TotalDurationMs) / float64(r.Calls)
			}
			res = append(res, *r)
		}
		sort.Slice(res, func(i, j int) bool {
			if res[i].CostUSD != res[j].CostUSD {
				return res[i].CostUSD > res[j].CostUSD
			}
			if res[i].Calls != res[j].Calls {
				return res[i].Calls > res[j].Calls
			}
			return res[i].Key < res[j].Key
		})
		return res
	}
	out.ByModel = sortRows(byModel)
	out.ByProject = sortRows(byProject)
	out.ByProvider = sortRows(byProvider)
	out.ByStep = sortRows(byStep)

	for _, p := range byPR {
		reason := "single read"
		switch {
		case p.failed > 0 && p.calls > 1:
			reason = "fallback after failed provider call"
		case p.calls > 2:
			reason = "read multiple times across pushes"
		case p.tokens > 100000:
			reason = "large diff token volume"
		}
		out.ExpensivePRs = append(out.ExpensivePRs, UsageExpensivePR{
			Repository: p.repo,
			SnapshotID: p.snapID,
			Calls:      p.calls,
			CostUSD:    p.cost,
			Tokens:     p.tokens,
			Reason:     reason,
		})
	}
	sort.Slice(out.ExpensivePRs, func(i, j int) bool {
		if out.ExpensivePRs[i].CostUSD != out.ExpensivePRs[j].CostUSD {
			return out.ExpensivePRs[i].CostUSD > out.ExpensivePRs[j].CostUSD
		}
		return out.ExpensivePRs[i].Tokens > out.ExpensivePRs[j].Tokens
	})
	if len(out.ExpensivePRs) > 20 {
		out.ExpensivePRs = out.ExpensivePRs[:20]
	}
	return out
}
