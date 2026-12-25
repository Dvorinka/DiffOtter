package quality

import (
	"context"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

func TestGenerateReportEmbedded(t *testing.T) {
	corpus, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	report, err := GenerateReport(context.Background(), corpus, false)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}

	if report.SchemaVersion != ReportSchemaVersion {
		t.Errorf("schemaVersion = %d, want %d", report.SchemaVersion, ReportSchemaVersion)
	}
	if report.CorpusDigest != corpus.Digest() {
		t.Errorf("corpusDigest = %q, want %q", report.CorpusDigest, corpus.Digest())
	}
	if len(report.Cases) != len(corpus.Cases) {
		t.Errorf("cases = %d, want %d", len(report.Cases), len(corpus.Cases))
	}
	if len(report.Gates) == 0 {
		t.Fatal("no gates evaluated")
	}

	// All cases should pass on the embedded corpus.
	for _, c := range report.Cases {
		if c.Status != "pass" {
			t.Errorf("case %s status = %s, differences: %v", c.ID, c.Status, c.Differences)
		}
	}

	// All gates should pass on the embedded corpus.
	for _, g := range report.Gates {
		if !g.Passed {
			t.Errorf("gate %s failed: threshold=%s actual=%s details=%s",
				g.ID, g.Threshold, g.Actual, g.Details)
		}
	}
	if !report.Summary.AllGatesPass {
		t.Error("AllGatesPass = false, want true")
	}
}

func TestReportDeterministic(t *testing.T) {
	corpus, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	r1, err := GenerateReport(context.Background(), corpus, false)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	r2, err := GenerateReport(context.Background(), corpus, false)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}

	d1, err := r1.DeterministicJSON()
	if err != nil {
		t.Fatalf("DeterministicJSON: %v", err)
	}
	d2, err := r2.DeterministicJSON()
	if err != nil {
		t.Fatalf("DeterministicJSON: %v", err)
	}
	if string(d1) != string(d2) {
		t.Error("deterministic JSON differs between runs")
	}
	if r1.Digest() != r2.Digest() {
		t.Errorf("report digest differs: %s vs %s", r1.Digest(), r2.Digest())
	}
}

func TestReportMeasuredExcludedFromDeterministic(t *testing.T) {
	corpus, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	r1, err := GenerateReport(context.Background(), corpus, false)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	r2, err := GenerateReport(context.Background(), corpus, true)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	if r2.Measured == nil {
		t.Fatal("Measured is nil when measureLatency=true")
	}

	d1, _ := r1.DeterministicJSON()
	d2, _ := r2.DeterministicJSON()
	if string(d1) != string(d2) {
		t.Error("deterministic JSON differs when Measured is present (should be excluded)")
	}
}

func TestMetricsDefinitions(t *testing.T) {
	corpus, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	report, err := GenerateReport(context.Background(), corpus, false)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	m := report.Metrics

	// Precision: matched / (matched + unexpected) over actionable cases.
	if m.PrecisionDenominator == 0 {
		t.Error("precision denominator is zero")
	}
	if m.PrecisionNumerator > m.PrecisionDenominator {
		t.Errorf("precision numerator %d > denominator %d", m.PrecisionNumerator, m.PrecisionDenominator)
	}

	// Recall: matched / total expected over bug cases.
	if m.RecallDenominator == 0 {
		t.Error("recall denominator is zero (no bug cases?)")
	}

	// Citation accuracy: valid / total anchors.
	if m.CitationDenominator == 0 {
		t.Error("citation denominator is zero (no findings?)")
	}
	if m.CitationNumerator > m.CitationDenominator {
		t.Errorf("citation numerator %d > denominator %d", m.CitationNumerator, m.CitationDenominator)
	}

	// Token cost must be explicitly unknown.
	if m.TokenCostKnown {
		t.Error("TokenCostKnown = true, want false for offline run")
	}
	if m.TokenUnknownReason == "" {
		t.Error("TokenUnknownReason is empty")
	}

	// No-actionable cases exist and have zero violations.
	if m.NoActionableCases == 0 {
		t.Error("no no-actionable cases counted")
	}
	if m.NoActionableViolations != 0 {
		t.Errorf("no-actionable violations = %d, want 0", m.NoActionableViolations)
	}

	// Unsupported cases exist and are not_analysed.
	if m.UnsupportedCases == 0 {
		t.Error("no unsupported cases counted")
	}
	if m.UnsupportedNotAnalysed != m.UnsupportedCases {
		t.Errorf("unsupported not_analysed = %d/%d", m.UnsupportedNotAnalysed, m.UnsupportedCases)
	}

	// Incomplete cases exist and are never clean.
	if m.IncompleteCases == 0 {
		t.Error("no incomplete cases counted")
	}
	if m.IncompleteNeverClean != m.IncompleteCases {
		t.Errorf("incomplete never-clean = %d/%d", m.IncompleteNeverClean, m.IncompleteCases)
	}

	// Prompt checks all pass.
	if m.PromptChecksTotal == 0 {
		t.Error("no prompt checks ran")
	}
	if m.PromptChecksPassed != m.PromptChecksTotal {
		t.Errorf("prompt checks = %d/%d", m.PromptChecksPassed, m.PromptChecksTotal)
	}
}

func TestGateFailureDetection(t *testing.T) {
	// Build a synthetic metrics struct that should fail gates.
	m := &Metrics{
		PrecisionNumerator:          5,
		PrecisionDenominator:        10,
		Precision:                   0.5,
		FalsePositives:              5,
		RecallNumerator:             3,
		RecallDenominator:           10,
		Recall:                      0.3,
		DuplicateFindings:           2,
		SeverityAccuracyNumerator:   5,
		SeverityAccuracyDenominator: 10,
		SeverityAccuracy:            0.5,
		CategoryAccuracyNumerator:   5,
		CategoryAccuracyDenominator: 10,
		CategoryAccuracy:            0.5,
		CitationNumerator:           5,
		CitationDenominator:         10,
		CitationAccuracy:            0.5,
		NoActionableCases:           4,
		NoActionableViolations:      3,
		UnsupportedCases:            2,
		UnsupportedNotAnalysed:      1,
		IncompleteCases:             2,
		IncompleteNeverClean:        1,
		TokenCostKnown:              true, // dishonest
		TokenUnknownReason:          "",
		PromptChecksPassed:          5,
		PromptChecksTotal:           10,
	}

	gates := evaluateGates(m, nil)

	// Every gate should fail with these metrics.
	for _, g := range gates {
		if g.Passed {
			t.Errorf("gate %s passed but should fail (actual=%s)", g.ID, g.Actual)
		}
	}
}

func TestGatePassDetection(t *testing.T) {
	m := &Metrics{
		PrecisionNumerator:          10,
		PrecisionDenominator:        10,
		Precision:                   1.0,
		FalsePositives:              0,
		RecallNumerator:             10,
		RecallDenominator:           10,
		Recall:                      1.0,
		DuplicateFindings:           0,
		SeverityAccuracyNumerator:   10,
		SeverityAccuracyDenominator: 10,
		SeverityAccuracy:            1.0,
		CategoryAccuracyNumerator:   10,
		CategoryAccuracyDenominator: 10,
		CategoryAccuracy:            1.0,
		CitationNumerator:           10,
		CitationDenominator:         10,
		CitationAccuracy:            1.0,
		NoActionableCases:           4,
		NoActionableViolations:      0,
		UnsupportedCases:            1,
		UnsupportedNotAnalysed:      1,
		IncompleteCases:             1,
		IncompleteNeverClean:        1,
		TokenCostKnown:              false,
		TokenUnknownReason:          "offline deterministic run",
		PromptChecksPassed:          10,
		PromptChecksTotal:           10,
	}

	gates := evaluateGates(m, nil)
	for _, g := range gates {
		if !g.Passed {
			t.Errorf("gate %s failed but should pass (actual=%s)", g.ID, g.Actual)
		}
	}
}

func TestIncompleteNeverClean(t *testing.T) {
	corpus, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	report, err := GenerateReport(context.Background(), corpus, false)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}

	for _, c := range report.Cases {
		if c.Kind == KindIncomplete {
			if c.State != "incomplete" {
				t.Errorf("incomplete case %s state = %s, want incomplete", c.ID, c.State)
			}
			if c.Verdict != "unknown" {
				t.Errorf("incomplete case %s verdict = %s, want unknown", c.ID, c.Verdict)
			}
			if !c.IncompleteHonest {
				t.Errorf("incomplete case %s not honest", c.ID)
			}
		}
	}
}

func TestUnsupportedNotAnalysed(t *testing.T) {
	corpus, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	report, err := GenerateReport(context.Background(), corpus, false)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}

	found := false
	for _, c := range report.Cases {
		if c.Kind == KindUnsupported {
			found = true
			if len(c.NotAnalysed) == 0 {
				t.Errorf("unsupported case %s has no not_analysed extensions", c.ID)
			}
		}
	}
	if !found {
		t.Error("no unsupported case found in report")
	}
}

func TestCitationAccuracyPerfect(t *testing.T) {
	corpus, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	report, err := GenerateReport(context.Background(), corpus, false)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}

	for _, c := range report.Cases {
		if len(c.CitationErrors) > 0 {
			t.Errorf("case %s has %d citation errors: %+v", c.ID, len(c.CitationErrors), c.CitationErrors)
		}
	}
	if report.Metrics.CitationAccuracy < 1.0 {
		t.Errorf("citation accuracy = %f, want 1.0", report.Metrics.CitationAccuracy)
	}
}

func TestDuplicateSuppression(t *testing.T) {
	corpus, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	report, err := GenerateReport(context.Background(), corpus, false)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}

	// The SARIF merge case should produce exactly 1 finding (duplicates collapsed).
	for _, c := range report.Cases {
		if c.ID == "duplicate-sarif-merge" {
			if c.Matched != 1 {
				t.Errorf("duplicate-sarif-merge matched = %d, want 1 (duplicates should be collapsed)", c.Matched)
			}
			if len(c.Unexpected) > 0 {
				t.Errorf("duplicate-sarif-merge has %d unexpected findings", len(c.Unexpected))
			}
		}
	}
	if report.Metrics.DuplicateFindings != 0 {
		t.Errorf("duplicate findings = %d, want 0", report.Metrics.DuplicateFindings)
	}
}

func TestNoNetworkNoProvider(t *testing.T) {
	// The quality package must not import network or provider packages.
	// This is verified by the package's import list at compile time;
	// this test documents the contract.
	corpus, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	report, err := GenerateReport(context.Background(), corpus, false)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	// Token cost must be unknown (no provider was called).
	if report.Metrics.TokenCostKnown {
		t.Error("TokenCostKnown = true; offline run must not claim known token cost")
	}
	if !strings.Contains(report.Metrics.TokenUnknownReason, "offline") {
		t.Errorf("TokenUnknownReason %q does not mention offline", report.Metrics.TokenUnknownReason)
	}
}

func TestMatchFindingsBoundaries(t *testing.T) {
	ev := func(path string, side review.Side, start, end int) []review.Evidence {
		return []review.Evidence{{Path: path, Side: side, StartLine: start, EndLine: end}}
	}
	tests := []struct {
		name     string
		expected []ExpectedFinding
		observed []ObservedFinding
		matched  int
		missed   int
		unexpect int
	}{
		{
			name:     "exact match",
			expected: []ExpectedFinding{{Severity: "warning", Category: "security", Path: "a.go", Side: "new", StartLine: 1, EndLine: 1}},
			observed: []ObservedFinding{{Severity: "warning", Category: "security", Message: "msg", Evidence: ev("a.go", review.SideNew, 1, 1)}},
			matched:  1,
		},
		{
			name:     "wrong line",
			expected: []ExpectedFinding{{Severity: "warning", Category: "security", Path: "a.go", Side: "new", StartLine: 1, EndLine: 1}},
			observed: []ObservedFinding{{Severity: "warning", Category: "security", Message: "msg", Evidence: ev("a.go", review.SideNew, 2, 2)}},
			missed:   1,
			unexpect: 1,
		},
		{
			name:     "wrong category",
			expected: []ExpectedFinding{{Severity: "warning", Category: "security", Path: "a.go", Side: "new", StartLine: 1, EndLine: 1}},
			observed: []ObservedFinding{{Severity: "warning", Category: "correctness", Message: "msg", Evidence: ev("a.go", review.SideNew, 1, 1)}},
			missed:   1,
			unexpect: 1,
		},
		{
			name:     "message contains filter",
			expected: []ExpectedFinding{{Severity: "warning", Category: "security", Path: "a.go", Side: "new", StartLine: 1, EndLine: 1, MessageContains: "TLS"}},
			observed: []ObservedFinding{{Severity: "warning", Category: "security", Message: "TLS verification disabled", Evidence: ev("a.go", review.SideNew, 1, 1)}},
			matched:  1,
		},
		{
			name:     "message contains filter mismatch",
			expected: []ExpectedFinding{{Severity: "warning", Category: "security", Path: "a.go", Side: "new", StartLine: 1, EndLine: 1, MessageContains: "TLS"}},
			observed: []ObservedFinding{{Severity: "warning", Category: "security", Message: "something else", Evidence: ev("a.go", review.SideNew, 1, 1)}},
			missed:   1,
			unexpect: 1,
		},
		{
			name: "no double matching",
			expected: []ExpectedFinding{
				{Severity: "warning", Category: "security", Path: "a.go", Side: "new", StartLine: 1, EndLine: 1},
				{Severity: "warning", Category: "security", Path: "a.go", Side: "new", StartLine: 1, EndLine: 1},
			},
			observed: []ObservedFinding{
				{Severity: "warning", Category: "security", Message: "msg", Evidence: ev("a.go", review.SideNew, 1, 1)},
			},
			matched: 1,
			missed:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matched, missed, unexpected := matchFindings(tt.expected, tt.observed)
			if matched != tt.matched {
				t.Errorf("matched = %d, want %d", matched, tt.matched)
			}
			if len(missed) != tt.missed {
				t.Errorf("missed = %d, want %d", len(missed), tt.missed)
			}
			if len(unexpected) != tt.unexpect {
				t.Errorf("unexpected = %d, want %d", len(unexpected), tt.unexpect)
			}
		})
	}
}
