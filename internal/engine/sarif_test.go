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
