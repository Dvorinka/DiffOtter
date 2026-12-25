package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

const prereviewFixturePatch = `diff --git a/auth/login.go b/auth/login.go
new file mode 100644
--- /dev/null
+++ b/auth/login.go
@@ -0,0 +1,3 @@
+package auth
+
+func Login() {}
`

func prereviewSnapshot() *snapshot.Snapshot {
	return testSnapshot(prereviewFixturePatch, snapshot.File{Path: "auth/login.go", Status: snapshot.FileAdded, Added: 3})
}

func TestRunMergeRiskAlwaysPresent(t *testing.T) {
	result := Run(context.Background(), prereviewSnapshot(), Options{})
	validateResult(t, result)
	if result.MergeRisk == nil {
		t.Fatal("merge risk must always be present")
	}
	if result.MergeRisk.Level < 1 || result.MergeRisk.Level > 5 {
		t.Fatalf("level = %d", result.MergeRisk.Level)
	}
	// The fixture touches a sensitive auth path with no tests: at least Low.
	if result.MergeRisk.Level < review.MergeRiskLevelLow {
		t.Fatalf("level = %d, want >= 2 for a sensitive path without tests", result.MergeRisk.Level)
	}
	if len(result.PreMergeChecks) != 0 {
		t.Fatalf("unconfigured run produced checks: %+v", result.PreMergeChecks)
	}
}

func TestRunMergeRiskIncompleteNeverLow(t *testing.T) {
	snap := prereviewSnapshot()
	snap.Complete = false
	snap.IncompleteReasons = []string{"patch unavailable"}
	result := Run(context.Background(), snap, Options{})
	validateResult(t, result)
	if result.State != review.StateIncomplete {
		t.Fatalf("state = %s", result.State)
	}
	if result.MergeRisk == nil || result.MergeRisk.Level < review.MergeRiskLevelHigh {
		t.Fatalf("incomplete merge risk = %+v, want level >= 4", result.MergeRisk)
	}
	joined := strings.Join(result.MergeRisk.Reasons, " ")
	if !strings.Contains(joined, "incomplete") {
		t.Fatalf("reasons must name incompleteness: %v", result.MergeRisk.Reasons)
	}
}

func TestRunPreMergeChecksConfigured(t *testing.T) {
	p := &policy.Policy{
		SchemaVersion: policy.SchemaVersion,
		PreMergeChecks: &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
			{ID: "tests", Kind: policy.PreMergeCheckKindTestsUpdated, Mode: "error"},
			{ID: "title", Kind: policy.PreMergeCheckKindPRTitle, Mode: "warning", MinLength: 10},
		}},
	}
	// Local run without PR metadata: tests check violates (code, no tests),
	// title check is skipped with an explicit reason.
	result := Run(context.Background(), prereviewSnapshot(), Options{Policy: p})
	validateResult(t, result)
	if len(result.PreMergeChecks) != 2 {
		t.Fatalf("checks = %+v", result.PreMergeChecks)
	}
	byID := map[string]review.PreMergeCheckResult{}
	for _, c := range result.PreMergeChecks {
		byID[c.ID] = c
	}
	if byID["tests"].Status != review.PreMergeCheckStatusError {
		t.Fatalf("tests status = %q, want error (%s)", byID["tests"].Status, byID["tests"].Detail)
	}
	if byID["title"].Status != review.PreMergeCheckStatusSkipped {
		t.Fatalf("title status = %q, want skipped without PR metadata", byID["title"].Status)
	}
	if !strings.Contains(byID["title"].Detail, "no pull request metadata") {
		t.Fatalf("title detail = %q", byID["title"].Detail)
	}

	// With PR metadata the title check evaluates for real.
	withPR := Run(context.Background(), prereviewSnapshot(), Options{
		Policy: p, PRTitle: "add login", HasPRMetadata: true, LinkedIssueCount: 1,
	})
	validateResult(t, withPR)
	for _, c := range withPR.PreMergeChecks {
		if c.ID == "title" && c.Status != review.PreMergeCheckStatusWarning {
			t.Fatalf("title status = %q, want warning for short title (%s)", c.Status, c.Detail)
		}
	}
}

func TestRunPreMergeChecksIncompleteAllUnknown(t *testing.T) {
	p := &policy.Policy{
		SchemaVersion: policy.SchemaVersion,
		PreMergeChecks: &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
			{ID: "tests", Kind: policy.PreMergeCheckKindTestsUpdated, Mode: "error"},
		}},
	}
	snap := prereviewSnapshot()
	snap.Complete = false
	snap.IncompleteReasons = []string{"capture failed"}
	result := Run(context.Background(), snap, Options{Policy: p})
	validateResult(t, result)
	if len(result.PreMergeChecks) != 1 {
		t.Fatalf("checks = %+v", result.PreMergeChecks)
	}
	if result.PreMergeChecks[0].Status != review.PreMergeCheckStatusUnknown {
		t.Fatalf("status = %q, want unknown; incomplete runs never report clean checks", result.PreMergeChecks[0].Status)
	}
}

func TestRunMergeRiskDeterministicAndRunIDStable(t *testing.T) {
	first := Run(context.Background(), prereviewSnapshot(), Options{})
	second := Run(context.Background(), prereviewSnapshot(), Options{})
	if first.RunID != second.RunID {
		t.Fatalf("run IDs differ: %s vs %s", first.RunID, second.RunID)
	}
	if first.MergeRisk.Level != second.MergeRisk.Level || first.MergeRisk.Score != second.MergeRisk.Score {
		t.Fatalf("merge risk differs: %+v vs %+v", first.MergeRisk, second.MergeRisk)
	}
	// PR metadata never changes the derived run ID.
	withPR := Run(context.Background(), prereviewSnapshot(), Options{PRTitle: "x", PRBody: "y", HasPRMetadata: true, LinkedIssueCount: 3})
	if withPR.RunID != first.RunID {
		t.Fatalf("PR metadata changed run ID: %s vs %s", withPR.RunID, first.RunID)
	}
}
