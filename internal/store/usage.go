package store

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// UnknownProviderLabel groups recorded usage that cannot be attributed to a
// provider: runs with no usage record at all, or a usage record with neither
// a provider nor a basis.
const UnknownProviderLabel = "(unknown)"

// UsageFact attributes one run's recorded usage to a repository and instant.
// Provider label and UTC day are derived during aggregation so every store
// and export path shares one labeling rule.
type UsageFact struct {
	Repository string
	CreatedAt  time.Time
	Usage      *RunUsage
}

// UsageRow is one aggregated usage group: a repository, provider label and
// UTC day. Unknown usage and cost are counted in their own columns and never
// added to the known token or cost sums, so an all-unknown group reads as
// zero known runs plus N unknown runs rather than as zero usage.
type UsageRow struct {
	Repository       string  `json:"repository"`
	Provider         string  `json:"provider"`
	Day              string  `json:"day"`
	Runs             int64   `json:"runs"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CostUSD          float64 `json:"costUsd"`
	UsageKnownRuns   int64   `json:"usageKnownRuns"`
	UnknownUsageRuns int64   `json:"unknownUsageRuns"`
	CostKnownRuns    int64   `json:"costKnownRuns"`
	UnknownCostRuns  int64   `json:"unknownCostRuns"`
}

// UsageTotals sums every group of a usage export.
type UsageTotals struct {
	Runs             int64   `json:"runs"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CostUSD          float64 `json:"costUsd"`
	UsageKnownRuns   int64   `json:"usageKnownRuns"`
	UnknownUsageRuns int64   `json:"unknownUsageRuns"`
	CostKnownRuns    int64   `json:"costKnownRuns"`
	UnknownCostRuns  int64   `json:"unknownCostRuns"`
}

// UsageProviderLabel resolves the provider group label for one run's usage.
// The recorded provider wins; otherwise the basis (for example
// "deterministic-local") labels the group; otherwise the usage is
// unattributable and lands in the explicit unknown group.
func UsageProviderLabel(usage *RunUsage) string {
	if usage == nil {
		return UnknownProviderLabel
	}
	if p := strings.TrimSpace(usage.Provider); p != "" {
		return p
	}
	if b := strings.TrimSpace(usage.Basis); b != "" {
		return b
	}
	return UnknownProviderLabel
}

// UsageDay returns the UTC day bucket (YYYY-MM-DD) for an instant.
func UsageDay(t time.Time) string {
	return t.UTC().Format("2006-01-02")
}

// AggregateUsage groups facts by repository, provider label and UTC day and
// returns rows sorted by day, then repository, then provider, so every
// export is deterministic. Token and cost sums include known values only.
func AggregateUsage(facts []UsageFact) []*UsageRow {
	type groupKey struct {
		repository string
		provider   string
		day        string
	}
	groups := make(map[groupKey]*UsageRow)
	for _, f := range facts {
		key := groupKey{f.Repository, UsageProviderLabel(f.Usage), UsageDay(f.CreatedAt)}
		row, ok := groups[key]
		if !ok {
			row = &UsageRow{Repository: key.repository, Provider: key.provider, Day: key.day}
			groups[key] = row
		}
		row.Runs++
		usage := f.Usage
		if usage != nil && usage.UsageKnown {
			row.UsageKnownRuns++
			row.InputTokens += usage.InputTokens
			row.OutputTokens += usage.OutputTokens
		} else {
			row.UnknownUsageRuns++
		}
		if usage != nil && usage.CostKnown {
			row.CostKnownRuns++
			row.CostUSD += usage.CostUSD
		} else {
			row.UnknownCostRuns++
		}
	}
	rows := make([]*UsageRow, 0, len(groups))
	for _, row := range groups {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Day != rows[j].Day {
			return rows[i].Day < rows[j].Day
		}
		if rows[i].Repository != rows[j].Repository {
			return rows[i].Repository < rows[j].Repository
		}
		return rows[i].Provider < rows[j].Provider
	})
	return rows
}

// SumUsageRows totals aggregated rows into one UsageTotals.
func SumUsageRows(rows []*UsageRow) UsageTotals {
	var totals UsageTotals
	for _, row := range rows {
		totals.Runs += row.Runs
		totals.InputTokens += row.InputTokens
		totals.OutputTokens += row.OutputTokens
		totals.CostUSD += row.CostUSD
		totals.UsageKnownRuns += row.UsageKnownRuns
		totals.UnknownUsageRuns += row.UnknownUsageRuns
		totals.CostKnownRuns += row.CostKnownRuns
		totals.UnknownCostRuns += row.UnknownCostRuns
	}
	return totals
}

// UsageRange is an inclusive UTC window for usage aggregation.
type UsageRange struct {
	From time.Time
	To   time.Time
}

// Contains reports whether t falls inside the inclusive window.
func (r UsageRange) Contains(t time.Time) bool {
	return !t.Before(r.From) && !t.After(r.To)
}

// ParseUsageRange resolves optional from/to inputs into an inclusive UTC
// window. Each input accepts an RFC3339 timestamp or a YYYY-MM-DD date. A
// date-only from means 00:00:00Z that day; a date-only to means
// 23:59:59.999999999Z that day, so the whole UTC day is included. When to is
// omitted it defaults to the end of the current UTC day; when from is
// omitted it defaults to 00:00:00Z on the UTC day 29 days before the to day,
// giving a 30-day window. Malformed inputs and reversed ranges return an
// error.
func ParseUsageRange(fromRaw, toRaw string, now time.Time) (UsageRange, error) {
	now = now.UTC()
	fromRaw = strings.TrimSpace(fromRaw)
	toRaw = strings.TrimSpace(toRaw)

	var to time.Time
	if toRaw == "" {
		to = endOfUTCDay(now)
	} else {
		parsed, err := parseUsageBound(toRaw, false)
		if err != nil {
			return UsageRange{}, fmt.Errorf("invalid to: %w", err)
		}
		to = parsed
	}

	var from time.Time
	if fromRaw == "" {
		toDay := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, time.UTC)
		from = toDay.AddDate(0, 0, -29)
	} else {
		parsed, err := parseUsageBound(fromRaw, true)
		if err != nil {
			return UsageRange{}, fmt.Errorf("invalid from: %w", err)
		}
		from = parsed
	}

	if from.After(to) {
		return UsageRange{}, fmt.Errorf("reversed range: from %s is after to %s",
			from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339))
	}
	return UsageRange{From: from.UTC(), To: to.UTC()}, nil
}

// parseUsageBound parses one bound. Date-only values expand to the start
// (from) or end (to) of that UTC day; RFC3339 timestamps are used as given.
func parseUsageBound(raw string, isFrom bool) (time.Time, error) {
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		if isFrom {
			return t, nil
		}
		return endOfUTCDay(t), nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not an RFC3339 timestamp or YYYY-MM-DD date", raw)
	}
	return t.UTC(), nil
}

func endOfUTCDay(t time.Time) time.Time {
	utc := t.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day(), 23, 59, 59, 999999999, time.UTC)
}
