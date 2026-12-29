package store

import (
	"testing"
	"time"
)

func TestBuildCockpitEmptyAndPopulated(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	empty := BuildCockpit(CockpitInput{Workspace: "empty", Days: 15, Now: now})
	if empty.PRsProcessed != 0 || empty.SuggestionsSent != 0 || empty.NegativeVoteRate != nil {
		t.Fatalf("empty cockpit should have zero counts and nil negativeVoteRate: %+v", empty)
	}
	if empty.Productivity.DeployFreqTier != "Needs data" || empty.Productivity.CycleTimeTier != "Needs data" ||
		empty.Productivity.BugRatioTier != "Needs data" || empty.Productivity.PRSizeTier != "Needs data" {
		t.Fatalf("empty productivity must report Needs data: %+v", empty.Productivity)
	}
	if empty.WeeklyTrend == nil || empty.ByCategory == nil || empty.BySeverity == nil ||
		empty.NegativeByCategory == nil || empty.Hotspots == nil || empty.DebtItems == nil ||
		empty.DeliveredAsAsked == nil || empty.LearningStatus.ExcludedAuthors == nil {
		t.Fatal("empty cockpit slices must be non-nil empty slices")
	}

	done := now.Add(-2 * time.Hour)
	pop := BuildCockpit(CockpitInput{
		Workspace: "shadow",
		Days:      15,
		Now:       now,
		Snapshots: []CockpitSnapshotFact{
			{
				SnapshotID: "s1", Repository: "octo/api", PullNumber: 10, PRTitle: "Add 30s webhook timeout",
				Patch:        []byte("diff --git a/c.go b/c.go\n+++ b/c.go\n+Timeout: 30 * time.Second\n"),
				IssueContext: []IssueRef{{Number: 9, Title: "Webhook timeout", BodyExcerpt: "- [ ] Add 30s timeout"}},
				CreatedAt:    now.Add(-4 * time.Hour),
			},
			{
				SnapshotID: "s_prev", Repository: "octo/api", PullNumber: 5, CreatedAt: now.Add(-20 * 24 * time.Hour),
			},
		},
		Runs: []CockpitRunFact{
			{RunID: "r1", SnapshotID: "s1", Repository: "octo/api", PullNumber: 10, State: "completed", Verdict: "needs_attention", CreatedAt: now.Add(-3 * time.Hour), CompletedAt: &done},
		},
		Findings: []CockpitFindingFact{
			{ID: "f1", Repository: "octo/api", PullNumber: 10, SnapshotID: "s1", Severity: "error", Category: "security", Message: "TLS disabled", Path: "c.go", Disposition: "open", CreatedAt: now.Add(-3 * time.Hour)},
			{ID: "f2", Repository: "octo/api", PullNumber: 10, SnapshotID: "s1", Severity: "warning", Category: "timeout", Message: "Missing timeout", Path: "c.go", LifecycleState: "fixed", CreatedAt: now.Add(-3 * time.Hour)},
			{ID: "f3", Repository: "octo/api", PullNumber: 10, SnapshotID: "s1", Severity: "info", Category: "style", Message: "Comment style", Path: "c.go", Disposition: "dismissed", CreatedAt: now.Add(-3 * time.Hour)},
		},
		Learning: CockpitLearningStatus{Enabled: true, WindowDays: 90, DraftedCount: 2},
	})
	if pop.PRsProcessed != 1 || pop.PrevPRsProcessed != 1 || pop.SuggestionsSent != 3 || pop.SuggestionsImplemented != 1 || pop.NegativeVotes != 1 || pop.CriticalUnaddressed != 1 {
		t.Fatalf("unexpected populated metrics: %+v", pop)
	}
	if pop.NegativeVoteRate == nil || *pop.NegativeVoteRate != 50 {
		t.Fatalf("expected negativeVoteRate 50, got %v", pop.NegativeVoteRate)
	}
	if len(pop.Hotspots) != 1 || pop.Hotspots[0].Findings != 3 || len(pop.DebtItems) != 1 || len(pop.DeliveredAsAsked) != 1 || pop.DeliveredAsAsked[0].Status != "met" {
		t.Fatalf("unexpected hotspots/debt/delivered: hotspots=%+v debt=%+v delivered=%+v", pop.Hotspots, pop.DebtItems, pop.DeliveredAsAsked)
	}
}
