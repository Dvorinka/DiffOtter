package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func sarifTestSnapshot() *snapshot.Snapshot {
	return testSnapshot(suggestionFixturePatch, snapshot.File{
		Path:   "app.go",
		Status: snapshot.FileModified,
		Added:  2,
	})
}

func TestRunSARIFMergesDedupsAndRecordsUnanchored(t *testing.T) {
	snap := sarifTestSnapshot()
	sarifInput := []byte(`{
  "version": "2.1.0",
  "runs": [{
    "tool": {"driver": {"name": "gosec", "rules": [{"id": "G101", "defaultConfiguration": {"level": "warning"}}]}},
    "results": [
      {"ruleId": "G101", "level": "error", "message": {"text": "Debugger statement was left in added code."}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "app.go"}, "region": {"startLine": 4, "endLine": 4}}}]},
      {"ruleId": "G101", "level": "warning", "message": {"text": "Debugger statement was left in added code."}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "app.go"}, "region": {"startLine": 4, "endLine": 4}}}]},
      {"ruleId": "G101", "level": "note", "message": {"text": "unrelated file issue"}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "other.go"}, "region": {"startLine": 7, "endLine": 7}}}]}
    ]
  }]
}`)
	result := Run(context.Background(), snap, Options{SARIFInput: sarifInput})
	validateResult(t, result)
	if result.State != review.StateCompleted || result.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("state/verdict = %s/%s", result.State, result.Verdict)
	}
	if len(result.Findings) != 1 {
		t.Fatalf("findings = %+v, want one collapsed debug-leftover", result.Findings)
	}
	f := result.Findings[0]
	if f.Category != "debug-leftover" || f.Severity != review.SeverityError {
		t.Fatalf("collapsed finding = %+v, want built-in category upgraded to error", f)
	}
	if len(result.Unanchored) != 1 || result.Unanchored[0].Reason != "path_not_in_diff" || result.Unanchored[0].Category != "sarif:gosec:G101" {
		t.Fatalf("unanchored = %+v", result.Unanchored)
	}

	// Adding SARIF input changes the derived run ID and stays deterministic.
	baseline := Run(context.Background(), snap, Options{})
	again := Run(context.Background(), snap, Options{SARIFInput: sarifInput})
	if result.RunID != again.RunID {
		t.Fatalf("SARIF run ID not deterministic: %q vs %q", result.RunID, again.RunID)
	}
	if result.RunID == baseline.RunID {
		t.Fatalf("SARIF input did not affect run ID")
	}
}

func TestRunSARIFPolicySuppressionAndFailure(t *testing.T) {
	snap := sarifTestSnapshot()
	sarifInput := []byte(`{
  "version": "2.1.0",
  "runs": [{"tool": {"driver": {"name": "gosec"}}, "results": [{"ruleId": "G101", "level": "warning", "message": {"text": "custom"}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "app.go"}, "region": {"startLine": 4, "endLine": 4}}}]}]}]
}`)
	p := &policy.Policy{
		SchemaVersion: policy.SchemaVersion,
		Suppressions:  []policy.Suppression{{Category: "sarif:gosec:G101", Reason: "accepted external rule"}},
	}
	result := Run(context.Background(), snap, Options{SARIFInput: sarifInput, Policy: p})
	validateResult(t, result)
	for _, f := range result.Findings {
		if f.Category == "sarif:gosec:G101" {
			t.Fatalf("external finding was not suppressed: %+v", result.Findings)
		}
	}
	if len(result.Suppressed) != 1 || result.Suppressed[0].Reason != "accepted external rule" {
		t.Fatalf("suppressed = %+v", result.Suppressed)
	}

	bad := Run(context.Background(), snap, Options{SARIFInput: []byte(`{"version":"1.0","runs":[]}`)})
	validateResult(t, bad)
	if bad.State != review.StateFailed || bad.Verdict != review.VerdictUnknown || len(bad.IncompleteReasons) != 1 || !strings.Contains(bad.IncompleteReasons[0], "SARIF") {
		t.Fatalf("bad sarif result = %+v", bad)
	}
}

func TestRunSARIFInputsCombinedWithSARIFInput(t *testing.T) {
	snap := sarifTestSnapshot()
	first := []byte(`{
  "version": "2.1.0",
  "runs": [{"tool": {"driver": {"name": "gosec"}}, "results": [
    {"ruleId": "G101", "level": "warning", "message": {"text": "first source finding"}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "app.go"}, "region": {"startLine": 4, "endLine": 4}}}]}
  ]}]
}`)
	second := []byte(`{
  "version": "2.1.0",
  "runs": [{"tool": {"driver": {"name": "parcelot"}}, "results": [
    {"ruleId": "rule-9", "level": "error", "message": {"text": "second source finding"}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "app.go"}, "region": {"startLine": 5, "endLine": 5}}}]},
    {"ruleId": "dependency:lib", "level": "warning", "message": {"text": "CVE-1 in lib"}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "app.go"}, "region": {"startLine": 6, "endLine": 6}}}]}
  ]}]
}`)
	combined := Run(context.Background(), snap, Options{SARIFInput: first, SARIFInputs: [][]byte{second}})
	validateResult(t, combined)
	categories := map[string]int{}
	for _, f := range combined.Findings {
		categories[f.Category]++
	}
	if categories["sarif:gosec:G101"] != 1 {
		t.Fatalf("first input findings missing: %+v", combined.Findings)
	}
	if categories["sarif:parcelot:rule-9"] != 1 {
		t.Fatalf("second input findings missing: %+v", combined.Findings)
	}
	if categories["sarif:parcelot:dependency_lib"] != 1 {
		t.Fatalf("dependency finding missing or miscategorized: %+v", combined.Findings)
	}
	// Each source alone produces a subset; combined derives a distinct,
	// deterministic run ID that differs from either single-source run.
	onlyFirst := Run(context.Background(), snap, Options{SARIFInput: first})
	onlySecond := Run(context.Background(), snap, Options{SARIFInputs: [][]byte{second}})
	again := Run(context.Background(), snap, Options{SARIFInput: first, SARIFInputs: [][]byte{second}})
	if combined.RunID != again.RunID {
		t.Fatalf("combined run ID not deterministic: %q vs %q", combined.RunID, again.RunID)
	}
	if combined.RunID == onlyFirst.RunID || combined.RunID == onlySecond.RunID {
		t.Fatalf("combined run ID collides with a single-source run")
	}
	if len(onlyFirst.Findings) >= len(combined.Findings) || len(onlySecond.Findings) >= len(combined.Findings) {
		t.Fatalf("combined findings (%d) not a superset: first=%d second=%d",
			len(combined.Findings), len(onlyFirst.Findings), len(onlySecond.Findings))
	}
	// An invalid second input fails the run explicitly, never silently clean.
	bad := Run(context.Background(), snap, Options{SARIFInputs: [][]byte{[]byte("{not json")}})
	if bad.State != review.StateFailed {
		t.Fatalf("invalid additional SARIF state = %s, want failed", bad.State)
	}
}
