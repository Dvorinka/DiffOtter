package store

import (
	"strings"
	"testing"
	"time"
)

func usageFact(repo string, created time.Time, usage *RunUsage) UsageFact {
	return UsageFact{Repository: repo, CreatedAt: created, Usage: usage}
}

func TestAggregateUsageGroupsAndUnknownColumns(t *testing.T) {
	day1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	known := &RunUsage{Provider: "acme:model-x", Basis: "provider", UsageKnown: true, InputTokens: 100, OutputTokens: 50, CostKnown: true, CostUSD: 0.25}
	known2 := &RunUsage{Provider: "acme:model-x", Basis: "provider", UsageKnown: true, InputTokens: 300, OutputTokens: 150, CostKnown: true, CostUSD: 0.75}
	unknownUsage := &RunUsage{Provider: "acme:model-x", Basis: "provider", UsageKnown: false, UnknownReason: "timeout", CostKnown: false, UnknownCostReason: "timeout"}
	noRecord := (*RunUsage)(nil)
	local := &RunUsage{Basis: "deterministic-local", UsageKnown: true, CostKnown: false, UnknownCostReason: "no provider spend"}

	rows := AggregateUsage([]UsageFact{
		usageFact("octo/one", day1, known),
		usageFact("octo/one", day1, known2),
		usageFact("octo/one", day1, unknownUsage),
		usageFact("octo/one", day2, noRecord),
		usageFact("octo/two", day1, local),
	})

	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3: %+v", len(rows), rows)
	}
	// Deterministic order: day, then repository, then provider.
	wantOrder := [][3]string{
		{"2026-12-20", "octo/one", "acme:model-x"},
		{"2026-12-20", "octo/two", "deterministic-local"},
		{"2026-12-21", "octo/one", "(unknown)"},
	}
	for i, want := range wantOrder {
		got := [3]string{rows[i].Day, rows[i].Repository, rows[i].Provider}
		if got != want {
			t.Fatalf("row %d = %v, want %v", i, got, want)
		}
	}

	merged := rows[0]
	if merged.Runs != 3 || merged.UsageKnownRuns != 2 || merged.UnknownUsageRuns != 1 {
		t.Fatalf("merged counts = %+v", merged)
	}
	if merged.InputTokens != 400 || merged.OutputTokens != 200 {
		t.Fatalf("merged tokens = %d/%d, want 400/200 (unknown run must not add tokens)", merged.InputTokens, merged.OutputTokens)
	}
	if merged.CostKnownRuns != 2 || merged.UnknownCostRuns != 1 || merged.CostUSD != 1.0 {
		t.Fatalf("merged cost = %+v, want known=2 unknown=1 cost=1.0", merged)
	}

	localRow := rows[1]
	if localRow.Runs != 1 || localRow.UsageKnownRuns != 1 || localRow.InputTokens != 0 || localRow.CostKnownRuns != 0 || localRow.UnknownCostRuns != 1 {
		t.Fatalf("local row = %+v", localRow)
	}

	unknownRow := rows[2]
	if unknownRow.Runs != 1 || unknownRow.UsageKnownRuns != 0 || unknownRow.UnknownUsageRuns != 1 || unknownRow.CostKnownRuns != 0 || unknownRow.UnknownCostRuns != 1 {
		t.Fatalf("unknown row = %+v, want all-unknown counts", unknownRow)
	}
	if unknownRow.InputTokens != 0 || unknownRow.CostUSD != 0 {
		t.Fatalf("unknown row sums must stay zero-known, got %+v", unknownRow)
	}

	totals := SumUsageRows(rows)
	if totals.Runs != 5 || totals.UsageKnownRuns != 3 || totals.UnknownUsageRuns != 2 || totals.CostKnownRuns != 2 || totals.UnknownCostRuns != 3 {
		t.Fatalf("totals = %+v", totals)
	}
	if totals.InputTokens != 400 || totals.CostUSD != 1.0 {
		t.Fatalf("totals sums = %+v", totals)
	}
}

func TestAggregateUsageDeterministicOrder(t *testing.T) {
	day := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	usage := &RunUsage{Provider: "p", Basis: "provider", UsageKnown: true, CostKnown: true}
	var facts []UsageFact
	for _, repo := range []string{"b/repo", "a/repo", "c/repo"} {
		for _, provider := range []string{"z", "a", "m"} {
			u := *usage
			u.Provider = provider
			facts = append(facts, usageFact(repo, day, &u))
		}
	}
	first := AggregateUsage(facts)
	second := AggregateUsage(facts)
	if len(first) != 9 || len(second) != 9 {
		t.Fatalf("rows = %d/%d, want 9", len(first), len(second))
	}
	for i := range first {
		if *first[i] != *second[i] {
			t.Fatalf("row %d differs between runs: %+v vs %+v", i, first[i], second[i])
		}
		if i > 0 {
			prev, cur := first[i-1], first[i]
			if cur.Day < prev.Day ||
				(cur.Day == prev.Day && cur.Repository < prev.Repository) ||
				(cur.Day == prev.Day && cur.Repository == prev.Repository && cur.Provider < prev.Provider) {
				t.Fatalf("rows not sorted at %d: %+v after %+v", i, cur, prev)
			}
		}
	}
}

func TestUsageProviderLabel(t *testing.T) {
	if got := UsageProviderLabel(nil); got != UnknownProviderLabel {
		t.Fatalf("nil usage label = %q", got)
	}
	if got := UsageProviderLabel(&RunUsage{Provider: "  acme:model  ", Basis: "provider"}); got != "acme:model" {
		t.Fatalf("provider label = %q", got)
	}
	if got := UsageProviderLabel(&RunUsage{Basis: "deterministic-local"}); got != "deterministic-local" {
		t.Fatalf("basis label = %q", got)
	}
	if got := UsageProviderLabel(&RunUsage{}); got != UnknownProviderLabel {
		t.Fatalf("empty usage label = %q", got)
	}
}

func TestUsageDayUsesUTC(t *testing.T) {
	// 2026-12-21T00:30:00+01:00 is still 2026-12-20 in UTC.
	loc := time.FixedZone("CET", 3600)
	got := UsageDay(time.Date(2026, 12, 21, 0, 30, 0, 0, loc))
	if got != "2026-12-20" {
		t.Fatalf("UsageDay = %q, want 2026-12-20", got)
	}
}

func TestParseUsageRange(t *testing.T) {
	now := time.Date(2026, 12, 24, 15, 4, 5, 0, time.UTC)

	t.Run("defaults to last 30 UTC days", func(t *testing.T) {
		r, err := ParseUsageRange("", "", now)
		if err != nil {
			t.Fatal(err)
		}
		if r.From != time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC) {
			t.Fatalf("from = %s", r.From)
		}
		if r.To != time.Date(2026, 12, 24, 23, 59, 59, 999999999, time.UTC) {
			t.Fatalf("to = %s", r.To)
		}
	})

	t.Run("date-only bounds cover whole UTC days inclusively", func(t *testing.T) {
		r, err := ParseUsageRange("2026-12-01", "2026-12-02", now)
		if err != nil {
			t.Fatal(err)
		}
		if r.From != time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) {
			t.Fatalf("from = %s", r.From)
		}
		if r.To != time.Date(2026, 12, 2, 23, 59, 59, 999999999, time.UTC) {
			t.Fatalf("to = %s", r.To)
		}
		if !r.Contains(time.Date(2026, 12, 2, 23, 59, 59, 0, time.UTC)) {
			t.Fatal("end of to day must be included")
		}
		if r.Contains(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)) {
			t.Fatal("next day must be excluded")
		}
		if !r.Contains(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
			t.Fatal("from instant must be included")
		}
	})

	t.Run("RFC3339 timestamps with offsets convert to UTC", func(t *testing.T) {
		r, err := ParseUsageRange("2026-12-01T10:00:00+02:00", "2026-12-01T12:00:00Z", now)
		if err != nil {
			t.Fatal(err)
		}
		if r.From != time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC) {
			t.Fatalf("from = %s", r.From)
		}
		if r.To != time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) {
			t.Fatalf("to = %s", r.To)
		}
	})

	t.Run("from only defaults to to end of today", func(t *testing.T) {
		r, err := ParseUsageRange("2026-12-20", "", now)
		if err != nil {
			t.Fatal(err)
		}
		if r.To != time.Date(2026, 12, 24, 23, 59, 59, 999999999, time.UTC) {
			t.Fatalf("to = %s", r.To)
		}
	})

	t.Run("to only defaults from 29 days before to day", func(t *testing.T) {
		r, err := ParseUsageRange("", "2026-12-10", now)
		if err != nil {
			t.Fatal(err)
		}
		if r.From != time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC) {
			t.Fatalf("from = %s", r.From)
		}
	})

	t.Run("invalid inputs", func(t *testing.T) {
		for _, tc := range [][2]string{
			{"not-a-date", ""},
			{"", "2026-13-01"},
			{"2026-12-01T25:00:00Z", ""},
			{"12/01/2026", ""},
		} {
			if _, err := ParseUsageRange(tc[0], tc[1], now); err == nil {
				t.Fatalf("expected error for from=%q to=%q", tc[0], tc[1])
			}
		}
	})

	t.Run("reversed range", func(t *testing.T) {
		if _, err := ParseUsageRange("2026-12-10", "2026-12-01", now); err == nil || !strings.Contains(err.Error(), "reversed") {
			t.Fatalf("expected reversed range error, got %v", err)
		}
		if _, err := ParseUsageRange("2026-12-25", "", now); err == nil {
			t.Fatal("expected reversed range error for future from with default to")
		}
	})
}
