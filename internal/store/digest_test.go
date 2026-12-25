package store

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

func TestParseDigestRange(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	rng, err := ParseDigestRange("2026-12-01", "2026-12-01", now)
	if err != nil {
		t.Fatal(err)
	}
	if rng.From == nil || rng.To == nil || !rng.From.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) ||
		!rng.To.Equal(time.Date(2026, 12, 1, 23, 59, 59, 999999999, time.UTC)) {
		t.Fatalf("range = %+v", rng)
	}
	if !rng.Contains(time.Date(2026, 12, 1, 23, 59, 59, 0, time.UTC)) ||
		rng.Contains(time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("inclusive bounds failed")
	}
	all, err := ParseDigestRange("", "", now)
	if err != nil || all.Bounded() || !all.Contains(time.Time{}) {
		t.Fatalf("unbounded range = %+v err=%v", all, err)
	}
	onlyFrom, err := ParseDigestRange("2026-12-01T10:00:00Z", "", now)
	if err != nil || onlyFrom.From == nil || onlyFrom.To != nil || onlyFrom.Contains(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("from-only range = %+v err=%v", onlyFrom, err)
	}
	if _, err := ParseDigestRange("2026-12-02", "2026-12-01", now); err == nil || !strings.Contains(err.Error(), "reversed") {
		t.Fatalf("reversed error = %v", err)
	}
	if _, err := ParseDigestRange("2000-01-01", "2026-12-25", now); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("span error = %v", err)
	}
	if _, err := ParseDigestRange("not-a-date", "", now); err == nil || !strings.Contains(err.Error(), "invalid from") {
		t.Fatalf("bad from error = %v", err)
	}
	if _, err := ParseDigestRange("", "not-a-date", now); err == nil || !strings.Contains(err.Error(), "invalid to") {
		t.Fatalf("bad to error = %v", err)
	}
}

func TestBuildWorkspaceDigestStatsTrendsAndCoverage(t *testing.T) {
	day1 := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	in := DigestInput{
		TotalRepositories: 2,
		Snapshots:         []DigestSnapshotFact{{CreatedAt: day1}, {CreatedAt: day2}},
		Runs: []DigestRunFact{
			{CreatedAt: day2, Verdict: "clean", State: "completed", Coverage: &review.Coverage{
				FilesSeen: 5, FilesAnalyzed: 4, Skipped: []review.SkippedFile{{Path: "a.bin", Reason: "binary"}},
			}},
			{CreatedAt: day1, Verdict: "needs_attention", State: "completed", Coverage: &review.Coverage{
				FilesSeen: 3, FilesAnalyzed: 3, Skipped: []review.SkippedFile{},
			}},
			{CreatedAt: day1, Verdict: "unknown", State: "incomplete", Coverage: nil},
		},
		Findings: []DigestFindingFact{
			{RunCreatedAt: day1, Category: "security", Disposition: DispositionAccepted},
			{RunCreatedAt: day1, Category: "correctness", Disposition: DispositionDismissed},
			{RunCreatedAt: day1, Category: "security", Disposition: DispositionResolved},
			{RunCreatedAt: day2, Category: "correctness", Disposition: DispositionOpen},
			{RunCreatedAt: day2, Category: "style", Disposition: "", Suppressed: true},
		},
		Rules: []DigestRuleFact{
			{CreatedAt: day1, Status: LearnedRuleProposed},
			{CreatedAt: day2, Status: LearnedRuleApproved},
			{CreatedAt: day2, Status: LearnedRuleRevoked},
		},
	}
	got := BuildWorkspaceDigestStats(in)
	if got.TotalRepositories != 2 || got.TotalSnapshots != 2 || got.TotalRuns != 3 ||
		got.TotalFindings != 4 || got.SuppressedFindings != 1 ||
		got.OpenFindings != 1 || got.AcceptedFindings != 1 || got.DismissedFindings != 1 || got.ResolvedFindings != 1 ||
		got.LearnedRulesProposed != 1 || got.LearnedRulesApproved != 1 {
		t.Fatalf("totals = %+v", got)
	}
	if got.CategoryCounts["security"] != 2 || got.CategoryCounts["correctness"] != 2 || len(got.CategoryCounts) != 2 {
		t.Fatalf("categories = %+v", got.CategoryCounts)
	}
	if got.Coverage != (DigestCoverageStats{FilesSeen: 8, FilesAnalyzed: 7, SkippedFiles: 1, UnavailableRuns: 1}) {
		t.Fatalf("coverage = %+v", got.Coverage)
	}
	if got.VerdictCounts["clean"] != 1 || got.VerdictCounts["needs_attention"] != 1 || got.VerdictCounts["unknown"] != 1 {
		t.Fatalf("verdict counts = %+v", got.VerdictCounts)
	}
	if len(got.Trends) != 2 || got.Trends[0].Day != "2026-12-20" || got.Trends[1].Day != "2026-12-21" {
		t.Fatalf("trends = %+v", got.Trends)
	}
	if got.Trends[0].Runs != 2 || got.Trends[0].Clean != 0 || got.Trends[0].NeedsAttention != 1 || got.Trends[0].UnknownVerdict != 1 ||
		got.Trends[0].Findings != 3 || got.Trends[0].Accepted != 1 || got.Trends[0].Dismissed != 1 || got.Trends[0].Resolved != 1 ||
		got.Trends[0].FilesSeen != 3 || got.Trends[0].FilesAnalyzed != 3 || got.Trends[0].SkippedFiles != 0 || got.Trends[0].CoverageUnavailableRuns != 1 {
		t.Fatalf("day1 trend = %+v", got.Trends[0])
	}
	if got.Trends[1].Runs != 1 || got.Trends[1].Clean != 1 || got.Trends[1].Findings != 1 || got.Trends[1].Open != 1 ||
		got.Trends[1].Suppressed != 1 || got.Trends[1].FilesSeen != 5 || got.Trends[1].FilesAnalyzed != 4 || got.Trends[1].SkippedFiles != 1 ||
		got.Trends[1].CoverageUnavailableRuns != 0 {
		t.Fatalf("day2 trend = %+v", got.Trends[1])
	}
	again := BuildWorkspaceDigestStats(in)
	if !reflect.DeepEqual(got, again) {
		t.Fatalf("digest build is not deterministic:\n%+v\n%+v", got, again)
	}
	empty := BuildWorkspaceDigestStats(DigestInput{})
	if empty.Trends == nil || len(empty.Trends) != 0 || empty.VerdictCounts == nil {
		t.Fatalf("empty digest must use non-nil empty collections: %+v", empty)
	}
}
