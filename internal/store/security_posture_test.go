package store

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

func TestBuildSecurityPostureSeverityAndDispositions(t *testing.T) {
	day1 := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	in := SecurityPostureInput{
		TotalRepositories: 1,
		Snapshots: []PostureSnapshotFact{
			{ID: "snap1", CreatedAt: day1, Complete: true},
		},
		Runs: []PostureRunFact{
			{SnapshotID: "snap1", CreatedAt: day1, State: "completed", Verdict: "needs_attention",
				Coverage: &review.Coverage{FilesSeen: 5, FilesAnalyzed: 4, Skipped: []review.SkippedFile{{Path: "a.bin", Reason: "binary"}}}},
		},
		Findings: []PostureFindingFact{
			// Active error
			{RunCreatedAt: day1, CreatedAt: day1, Severity: "error", Category: "security", Disposition: DispositionOpen, Path: "auth.go"},
			// Active warning
			{RunCreatedAt: day1, CreatedAt: day1, Severity: "warning", Category: "correctness", Disposition: DispositionOpen, Path: "auth.go"},
			// Active info
			{RunCreatedAt: day1, CreatedAt: day1, Severity: "info", Category: "style", Disposition: DispositionAccepted, Path: "util.go"},
			// Suppressed - never active
			{RunCreatedAt: day1, CreatedAt: day1, Severity: "error", Category: "security", Suppressed: true, Disposition: DispositionOpen},
			// Dismissed - never active
			{RunCreatedAt: day1, CreatedAt: day1, Severity: "error", Category: "security", Disposition: DispositionDismissed},
			// Resolved - never active
			{RunCreatedAt: day1, CreatedAt: day1, Severity: "warning", Category: "correctness", Disposition: DispositionResolved},
		},
	}
	got := BuildSecurityPosture(in)

	// Active severity: only open + accepted, not suppressed/dismissed/resolved
	if got.SeverityError != 1 || got.SeverityWarning != 1 || got.SeverityInfo != 1 {
		t.Fatalf("severity = %d/%d/%d, want 1/1/1", got.SeverityError, got.SeverityWarning, got.SeverityInfo)
	}
	// Suppressed separate
	if got.SuppressedFindings != 1 {
		t.Fatalf("suppressed = %d, want 1", got.SuppressedFindings)
	}
	// Dispositions across all non-suppressed
	if got.OpenFindings != 2 || got.AcceptedFindings != 1 || got.DismissedFindings != 1 || got.ResolvedFindings != 1 {
		t.Fatalf("dispositions = open:%d accepted:%d dismissed:%d resolved:%d, want 2/1/1/1",
			got.OpenFindings, got.AcceptedFindings, got.DismissedFindings, got.ResolvedFindings)
	}
}

func TestBuildSecurityPostureRunStatesAndCoverage(t *testing.T) {
	day1 := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	in := SecurityPostureInput{
		TotalRepositories: 1,
		Snapshots: []PostureSnapshotFact{
			{ID: "snap1", CreatedAt: day1, Complete: true},
			{ID: "snap2", CreatedAt: day2, Complete: true},
			{ID: "snap3", CreatedAt: day2, Complete: false},
		},
		Runs: []PostureRunFact{
			{SnapshotID: "snap1", CreatedAt: day1, State: "completed", Verdict: "clean",
				Coverage: &review.Coverage{FilesSeen: 3, FilesAnalyzed: 3}},
			{SnapshotID: "snap2", CreatedAt: day2, State: "incomplete", Verdict: "unknown"},
			{SnapshotID: "snap2", CreatedAt: day2, State: "failed", Verdict: "unknown"},
			{SnapshotID: "snap2", CreatedAt: day2, State: "pending", Verdict: "unknown"},
			// snap3 has no runs at all -> unscanned
		},
	}
	got := BuildSecurityPosture(in)

	if got.RunsTotal != 4 || got.RunsCompleted != 1 || got.RunsIncomplete != 1 || got.RunsFailed != 1 || got.RunsPending != 1 {
		t.Fatalf("run states = total:%d completed:%d incomplete:%d failed:%d pending:%d",
			got.RunsTotal, got.RunsCompleted, got.RunsIncomplete, got.RunsFailed, got.RunsPending)
	}
	if got.VerdictClean != 1 || got.VerdictUnknown != 3 {
		t.Fatalf("verdicts = clean:%d unknown:%d, want 1/3", got.VerdictClean, got.VerdictUnknown)
	}
	// snap1 has a completed run -> scanned; snap2 has no completed run -> unscanned; snap3 has no runs -> unscanned
	if got.SnapshotsTotal != 3 || got.SnapshotsScanned != 1 || got.SnapshotsUnscanned != 2 {
		t.Fatalf("snapshots = total:%d scanned:%d unscanned:%d, want 3/1/2",
			got.SnapshotsTotal, got.SnapshotsScanned, got.SnapshotsUnscanned)
	}
	// Coverage: one run with coverage, three without
	if got.FilesSeen != 3 || got.FilesAnalyzed != 3 || got.RunsWithoutCoverage != 3 {
		t.Fatalf("coverage = seen:%d analyzed:%d without:%d, want 3/3/3",
			got.FilesSeen, got.FilesAnalyzed, got.RunsWithoutCoverage)
	}
	// Partial coverage state (unscanned snapshots + incomplete/failed runs)
	if got.CoverageState != PostureCoveragePartial {
		t.Fatalf("coverageState = %q, want %q", got.CoverageState, PostureCoveragePartial)
	}
}

func TestBuildSecurityPostureEmptyState(t *testing.T) {
	got := BuildSecurityPosture(SecurityPostureInput{})
	if !got.IsEmpty {
		t.Fatal("expected IsEmpty=true for empty input")
	}
	if got.CoverageState != PostureCoverageNone {
		t.Fatalf("coverageState = %q, want %q", got.CoverageState, PostureCoverageNone)
	}
	if got.SbomStatus != PostureSbomUnavailable {
		t.Fatalf("sbomStatus = %q, want %q", got.SbomStatus, PostureSbomUnavailable)
	}
	if got.RunsTotal != 0 || got.SnapshotsTotal != 0 || got.SeverityError != 0 {
		t.Fatal("expected all zero counts for empty input")
	}
	if len(got.TopRules) != 0 || len(got.TopFiles) != 0 {
		t.Fatal("expected empty top lists for empty input")
	}
}

func TestBuildSecurityPostureTopRulesAndFiles(t *testing.T) {
	day1 := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	var findings []PostureFindingFact
	// 12 findings across 12 distinct categories to test the top-10 bound
	for i := 0; i < 12; i++ {
		findings = append(findings, PostureFindingFact{
			RunCreatedAt: day1, CreatedAt: day1,
			Severity: "warning", Category: "cat-" + string(rune('a'+i)),
			Disposition: DispositionOpen, Path: "file-" + string(rune('a'+i)) + ".go",
		})
	}
	// Add extra findings for the top categories
	for i := 0; i < 5; i++ {
		findings = append(findings, PostureFindingFact{
			RunCreatedAt: day1, CreatedAt: day1,
			Severity: "error", Category: "sarif:trivy:CVE-2026-0001",
			Disposition: DispositionOpen, Path: "go.mod",
		})
	}
	for i := 0; i < 3; i++ {
		findings = append(findings, PostureFindingFact{
			RunCreatedAt: day1, CreatedAt: day1,
			Severity: "warning", Category: "sarif:gosec:G101",
			Disposition: DispositionOpen, Path: "auth.go",
		})
	}
	in := SecurityPostureInput{
		TotalRepositories: 1,
		Snapshots:         []PostureSnapshotFact{{ID: "s1", CreatedAt: day1, Complete: true}},
		Runs:              []PostureRunFact{{SnapshotID: "s1", CreatedAt: day1, State: "completed", Verdict: "needs_attention"}},
		Findings:          findings,
	}
	got := BuildSecurityPosture(in)

	// Top rules bounded to 10
	if len(got.TopRules) > MaxPostureTopEntries {
		t.Fatalf("topRules len = %d, want <= %d", len(got.TopRules), MaxPostureTopEntries)
	}
	// First entry should be the highest count (trivy/CVE-2026-0001 with 5)
	if len(got.TopRules) == 0 || got.TopRules[0].Count != 5 {
		t.Fatalf("topRules[0] = %+v, want count 5", got.TopRules[0])
	}
	// SARIF category parsing: sarif:trivy:CVE-2026-0001 -> trivy/CVE-2026-0001
	if !strings.Contains(got.TopRules[0].Name, "trivy/CVE-2026-0001") {
		t.Fatalf("topRules[0].Name = %q, want to contain trivy/CVE-2026-0001", got.TopRules[0].Name)
	}
	// Top files bounded
	if len(got.TopFiles) > MaxPostureTopEntries {
		t.Fatalf("topFiles len = %d, want <= %d", len(got.TopFiles), MaxPostureTopEntries)
	}
	// go.mod has 5 findings -> should be first
	if len(got.TopFiles) == 0 || got.TopFiles[0].Name != "go.mod" || got.TopFiles[0].Count != 5 {
		t.Fatalf("topFiles[0] = %+v, want go.mod:5", got.TopFiles[0])
	}
	// Deterministic sort: count desc, then name asc
	for i := 1; i < len(got.TopRules); i++ {
		if got.TopRules[i-1].Count < got.TopRules[i].Count {
			t.Fatalf("topRules not sorted by count desc at %d", i)
		}
		if got.TopRules[i-1].Count == got.TopRules[i].Count && got.TopRules[i-1].Name > got.TopRules[i].Name {
			t.Fatalf("topRules not sorted by name asc at %d", i)
		}
	}
}

func TestBuildSecurityPostureAging(t *testing.T) {
	ref := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	in := SecurityPostureInput{
		TotalRepositories: 1,
		Snapshots:         []PostureSnapshotFact{{ID: "s1", CreatedAt: ref.Add(-40 * 24 * time.Hour), Complete: true}},
		Runs:              []PostureRunFact{{SnapshotID: "s1", CreatedAt: ref.Add(-40 * 24 * time.Hour), State: "completed", Verdict: "needs_attention"}},
		Findings: []PostureFindingFact{
			// 3 days old -> 0-7d bucket
			{RunCreatedAt: ref.Add(-3 * 24 * time.Hour), CreatedAt: ref.Add(-3 * 24 * time.Hour), Severity: "error", Category: "security", Disposition: DispositionOpen},
			// 15 days old -> 8-30d bucket
			{RunCreatedAt: ref.Add(-15 * 24 * time.Hour), CreatedAt: ref.Add(-15 * 24 * time.Hour), Severity: "warning", Category: "security", Disposition: DispositionOpen},
			// 45 days old -> 31+d bucket
			{RunCreatedAt: ref.Add(-45 * 24 * time.Hour), CreatedAt: ref.Add(-45 * 24 * time.Hour), Severity: "info", Category: "style", Disposition: DispositionOpen},
			// Accepted - not open, excluded from aging
			{RunCreatedAt: ref.Add(-3 * 24 * time.Hour), CreatedAt: ref.Add(-3 * 24 * time.Hour), Severity: "error", Category: "security", Disposition: DispositionAccepted},
			// Suppressed - excluded from aging
			{RunCreatedAt: ref.Add(-3 * 24 * time.Hour), CreatedAt: ref.Add(-3 * 24 * time.Hour), Severity: "error", Category: "security", Suppressed: true, Disposition: DispositionOpen},
		},
		Range: DigestRange{To: &ref},
	}
	got := BuildSecurityPosture(in)

	if got.AgingReference != ref.Format(time.RFC3339) {
		t.Fatalf("agingReference = %q, want %q", got.AgingReference, ref.Format(time.RFC3339))
	}
	if got.Aging0To7Days != 1 || got.Aging8To30Days != 1 || got.Aging31Plus != 1 || got.AgingUnknown != 0 {
		t.Fatalf("aging = 0-7:%d 8-30:%d 31+:%d unknown:%d, want 1/1/1/0",
			got.Aging0To7Days, got.Aging8To30Days, got.Aging31Plus, got.AgingUnknown)
	}
}

func TestBuildSecurityPostureAgingFallbackToLatestTimestamp(t *testing.T) {
	latest := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	in := SecurityPostureInput{
		TotalRepositories: 1,
		Snapshots:         []PostureSnapshotFact{{ID: "s1", CreatedAt: latest.Add(-10 * 24 * time.Hour), Complete: true}},
		Runs:              []PostureRunFact{{SnapshotID: "s1", CreatedAt: latest, State: "completed", Verdict: "needs_attention"}},
		Findings: []PostureFindingFact{
			{RunCreatedAt: latest.Add(-5 * 24 * time.Hour), CreatedAt: latest.Add(-5 * 24 * time.Hour), Severity: "error", Category: "security", Disposition: DispositionOpen},
		},
		// No explicit Range.To - should fall back to latest timestamp
	}
	got := BuildSecurityPosture(in)

	if got.AgingReference != latest.Format(time.RFC3339) {
		t.Fatalf("agingReference = %q, want latest %q", got.AgingReference, latest.Format(time.RFC3339))
	}
	// Finding is 5 days before the latest run -> 0-7d bucket
	if got.Aging0To7Days != 1 {
		t.Fatalf("aging0To7Days = %d, want 1", got.Aging0To7Days)
	}
}

func TestBuildSecurityPostureAgingUnknownTimestamp(t *testing.T) {
	ref := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	in := SecurityPostureInput{
		TotalRepositories: 1,
		Snapshots:         []PostureSnapshotFact{{ID: "s1", CreatedAt: ref, Complete: true}},
		Runs:              []PostureRunFact{{SnapshotID: "s1", CreatedAt: ref, State: "completed", Verdict: "needs_attention"}},
		Findings: []PostureFindingFact{
			// Zero timestamps -> unknown bucket
			{Severity: "error", Category: "security", Disposition: DispositionOpen},
		},
		Range: DigestRange{To: &ref},
	}
	got := BuildSecurityPosture(in)
	if got.AgingUnknown != 1 {
		t.Fatalf("agingUnknown = %d, want 1", got.AgingUnknown)
	}
}

func TestBuildSecurityPostureSbomStatus(t *testing.T) {
	day1 := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)

	// With dependency findings -> available
	withDep := BuildSecurityPosture(SecurityPostureInput{
		TotalRepositories: 1,
		Snapshots:         []PostureSnapshotFact{{ID: "s1", CreatedAt: day1, Complete: true}},
		Runs:              []PostureRunFact{{SnapshotID: "s1", CreatedAt: day1, State: "completed", Verdict: "needs_attention"}},
		Findings: []PostureFindingFact{
			{RunCreatedAt: day1, CreatedAt: day1, Severity: "error", Category: "sarif:trivy:CVE-2026-0001", Disposition: DispositionOpen},
			{RunCreatedAt: day1, CreatedAt: day1, Severity: "warning", Category: "dependency-check", Disposition: DispositionOpen},
		},
	})
	if withDep.SbomStatus != PostureSbomAvailable {
		t.Fatalf("sbomStatus = %q, want %q", withDep.SbomStatus, PostureSbomAvailable)
	}
	if withDep.DependencyInputs != 2 {
		t.Fatalf("dependencyInputs = %d, want 2", withDep.DependencyInputs)
	}
	if withDep.SarifInputs != 1 {
		t.Fatalf("sarifInputs = %d, want 1", withDep.SarifInputs)
	}

	// Without dependency findings but with runs -> not_configured
	withoutDep := BuildSecurityPosture(SecurityPostureInput{
		TotalRepositories: 1,
		Snapshots:         []PostureSnapshotFact{{ID: "s1", CreatedAt: day1, Complete: true}},
		Runs:              []PostureRunFact{{SnapshotID: "s1", CreatedAt: day1, State: "completed", Verdict: "clean"}},
		Findings: []PostureFindingFact{
			{RunCreatedAt: day1, CreatedAt: day1, Severity: "info", Category: "style", Disposition: DispositionOpen},
		},
	})
	if withoutDep.SbomStatus != PostureSbomNotConfigured {
		t.Fatalf("sbomStatus = %q, want %q", withoutDep.SbomStatus, PostureSbomNotConfigured)
	}

	// Empty scope -> unavailable
	empty := BuildSecurityPosture(SecurityPostureInput{})
	if empty.SbomStatus != PostureSbomUnavailable {
		t.Fatalf("sbomStatus = %q, want %q", empty.SbomStatus, PostureSbomUnavailable)
	}
}

func TestBuildSecurityPostureSarifCategoryParsing(t *testing.T) {
	day1 := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	in := SecurityPostureInput{
		TotalRepositories: 1,
		Snapshots:         []PostureSnapshotFact{{ID: "s1", CreatedAt: day1, Complete: true}},
		Runs:              []PostureRunFact{{SnapshotID: "s1", CreatedAt: day1, State: "completed", Verdict: "needs_attention"}},
		Findings: []PostureFindingFact{
			{RunCreatedAt: day1, CreatedAt: day1, Severity: "error", Category: "sarif:trivy:CVE-2026-0001", Disposition: DispositionOpen, Path: "go.mod"},
			{RunCreatedAt: day1, CreatedAt: day1, Severity: "warning", Category: "sarif:gosec", Disposition: DispositionOpen, Path: "auth.go"},
			{RunCreatedAt: day1, CreatedAt: day1, Severity: "info", Category: "builtin:debug-leftover", Disposition: DispositionOpen, Path: "main.go"},
		},
	}
	got := BuildSecurityPosture(in)

	// SARIF inputs counted
	if got.SarifInputs != 2 {
		t.Fatalf("sarifInputs = %d, want 2", got.SarifInputs)
	}

	// Rule names parsed correctly
	ruleNames := map[string]bool{}
	for _, r := range got.TopRules {
		ruleNames[r.Name] = true
	}
	if !ruleNames["trivy/CVE-2026-0001"] {
		t.Fatalf("expected trivy/CVE-2026-0001 in topRules, got %v", ruleNames)
	}
	if !ruleNames["gosec"] {
		t.Fatalf("expected gosec in topRules, got %v", ruleNames)
	}
	if !ruleNames["builtin:debug-leftover"] {
		t.Fatalf("expected builtin:debug-leftover in topRules, got %v", ruleNames)
	}
}

func TestBuildSecurityPostureUnanchoredResults(t *testing.T) {
	day1 := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	in := SecurityPostureInput{
		TotalRepositories: 1,
		Snapshots:         []PostureSnapshotFact{{ID: "s1", CreatedAt: day1, Complete: true}},
		Runs: []PostureRunFact{
			{SnapshotID: "s1", CreatedAt: day1, State: "completed", Verdict: "needs_attention",
				Unanchored: []review.UnanchoredFinding{
					{Category: "sarif:trivy:CVE-1", Tool: "trivy", Severity: "error", Message: "m1", Reason: "path_not_in_diff"},
					{Category: "sarif:trivy:CVE-2", Tool: "trivy", Severity: "warning", Message: "m2", Reason: "lines_not_visible"},
				},
			},
			{SnapshotID: "s1", CreatedAt: day1, State: "completed", Verdict: "clean",
				Unanchored: []review.UnanchoredFinding{
					{Category: "sarif:gosec:G101", Tool: "gosec", Severity: "info", Message: "m3", Reason: "missing_location"},
				},
			},
		},
	}
	got := BuildSecurityPosture(in)
	if got.UnanchoredResults != 3 {
		t.Fatalf("unanchoredResults = %d, want 3", got.UnanchoredResults)
	}
}

func TestBuildSecurityPostureCoverageStateComplete(t *testing.T) {
	day1 := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	in := SecurityPostureInput{
		TotalRepositories: 1,
		Snapshots:         []PostureSnapshotFact{{ID: "s1", CreatedAt: day1, Complete: true}},
		Runs: []PostureRunFact{
			{SnapshotID: "s1", CreatedAt: day1, State: "completed", Verdict: "clean",
				Coverage: &review.Coverage{FilesSeen: 3, FilesAnalyzed: 3}},
		},
	}
	got := BuildSecurityPosture(in)
	if got.CoverageState != PostureCoverageComplete {
		t.Fatalf("coverageState = %q, want %q", got.CoverageState, PostureCoverageComplete)
	}
	if got.SnapshotsUnscanned != 0 {
		t.Fatalf("snapshotsUnscanned = %d, want 0", got.SnapshotsUnscanned)
	}
}

func TestBuildSecurityPostureNoPerPersonFields(t *testing.T) {
	// This test verifies the SecurityPosture struct has no author/email/person fields.
	// It uses reflection to check field names.
	day1 := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	in := SecurityPostureInput{
		TotalRepositories: 1,
		Snapshots:         []PostureSnapshotFact{{ID: "s1", CreatedAt: day1, Complete: true}},
		Runs:              []PostureRunFact{{SnapshotID: "s1", CreatedAt: day1, State: "completed", Verdict: "needs_attention"}},
		Findings: []PostureFindingFact{
			{RunCreatedAt: day1, CreatedAt: day1, Severity: "error", Category: "security", Disposition: DispositionOpen, Path: "auth.go"},
		},
	}
	got := BuildSecurityPosture(in)

	// Marshal to JSON and check no per-person field names appear
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	json := string(data)
	for _, forbidden := range []string{"author", "email", "person", "developer", "user", "actor", "reviewer", "dispositionBy"} {
		if strings.Contains(strings.ToLower(json), `"`+forbidden+`"`) {
			t.Fatalf("JSON contains forbidden per-person field %q: %s", forbidden, json)
		}
	}
}
