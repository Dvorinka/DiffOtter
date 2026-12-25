package review

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func supportFixtureResult() Result {
	r := validResult()
	r.RunID = "run_support"
	r.Findings[0].Message = "Synthetic finding."
	return r
}

func TestValidateFindingSupport(t *testing.T) {
	valid := FindingSupport{
		Provider:    "jev",
		Model:       "typesafe/jev-1.14",
		Status:      SupportStatusVerified,
		Assessment:  SupportAssessmentActionable,
		Confidence:  0.91,
		Probability: 0.9,
		Probabilities: map[string]float64{
			"actionable": 0.9,
		},
		Advisory: true,
	}
	if err := ValidateFindingSupport(valid); err != nil {
		t.Fatalf("valid support rejected: %v", err)
	}
	validAbstained := FindingSupport{Status: SupportStatusAbstained, Reason: "low_confidence", Advisory: true}
	if err := ValidateFindingSupport(validAbstained); err != nil {
		t.Fatalf("valid abstained support rejected: %v", err)
	}
	validSkipped := FindingSupport{Status: SupportStatusSkipped, Reason: "finding_limit_exceeded", Advisory: true}
	if err := ValidateFindingSupport(validSkipped); err != nil {
		t.Fatalf("valid skipped support rejected: %v", err)
	}

	cases := []struct {
		name    string
		mutate  func(*FindingSupport)
		wantSub string
	}{
		{"invalid status", func(s *FindingSupport) { s.Status = "maybe" }, "status"},
		{"verified requires assessment", func(s *FindingSupport) { s.Assessment = "" }, "assessment"},
		{"unknown assessment", func(s *FindingSupport) { s.Assessment = "neutral" }, "assessment"},
		{"verified rejects reason", func(s *FindingSupport) { s.Reason = "low_confidence" }, "reason"},
		{"abstained rejects assessment", func(s *FindingSupport) {
			s.Status = SupportStatusAbstained
			s.Reason = "refused"
		}, "assessment"},
		{"abstained requires reason", func(s *FindingSupport) {
			s.Status = SupportStatusAbstained
			s.Assessment = ""
		}, "reason"},
		{"confidence below zero", func(s *FindingSupport) { s.Confidence = -0.1 }, "confidence"},
		{"confidence above one", func(s *FindingSupport) { s.Confidence = 1.1 }, "confidence"},
		{"confidence nan", func(s *FindingSupport) { s.Confidence = math.NaN() }, "confidence"},
		{"confidence inf", func(s *FindingSupport) { s.Confidence = math.Inf(1) }, "confidence"},
		{"probability out of range", func(s *FindingSupport) { s.Probability = 2 }, "probability"},
		{"probabilities invalid value", func(s *FindingSupport) { s.Probabilities["actionable"] = 1.5 }, "probabilities"},
		{"probabilities nan value", func(s *FindingSupport) { s.Probabilities["actionable"] = math.NaN() }, "probabilities"},
		{"probabilities empty key", func(s *FindingSupport) { s.Probabilities[""] = 0.1 }, "probabilities key"},
		{"advisory false", func(s *FindingSupport) { s.Advisory = false }, "advisory"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cp := valid
			cp.Probabilities = map[string]float64{"actionable": 0.9}
			tc.mutate(&cp)
			err := ValidateFindingSupport(cp)
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantSub)
			}
		})
	}
}

func TestValidateSupportSummary(t *testing.T) {
	valid := SupportSummary{
		Provider:                 "jev",
		Model:                    "typesafe/jev-1.14",
		Status:                   SupportSummaryCompleted,
		CheckedCount:             2,
		VerifiedCount:            2,
		ActionableCount:          1,
		LikelyFalsePositiveCount: 1,
		UsageKnown:               true,
		InputTokens:              100,
		OutputTokens:             20,
		TotalTokens:              120,
		CostKnown:                false,
		UnknownCostReason:        "cost not reported",
		AdvisoryOnly:             true,
	}
	if err := ValidateSupportSummary(valid); err != nil {
		t.Fatalf("valid summary rejected: %v", err)
	}
	partial := SupportSummary{
		Status:             SupportSummaryPartial,
		CheckedCount:       3,
		VerifiedCount:      1,
		ActionableCount:    1,
		AbstainedCount:     1,
		SkippedCount:       1,
		UsageKnown:         false,
		UnknownUsageReason: "batch failed",
		CostKnown:          false,
		UnknownCostReason:  "batch failed",
		AdvisoryOnly:       true,
		Errors:             []string{"timeout"},
	}
	if err := ValidateSupportSummary(partial); err != nil {
		t.Fatalf("valid partial summary rejected: %v", err)
	}
	unavailable := SupportSummary{
		Status:             SupportSummaryUnavailable,
		CheckedCount:       1,
		UnavailableCount:   1,
		UsageKnown:         false,
		UnknownUsageReason: "failed",
		CostKnown:          false,
		UnknownCostReason:  "failed",
		AdvisoryOnly:       true,
	}
	if err := ValidateSupportSummary(unavailable); err != nil {
		t.Fatalf("valid unavailable summary rejected: %v", err)
	}
	zero := SupportSummary{
		Status:             SupportSummaryCompleted,
		UsageKnown:         false,
		UnknownUsageReason: "no findings",
		CostKnown:          false,
		UnknownCostReason:  "no findings",
		AdvisoryOnly:       true,
	}
	if err := ValidateSupportSummary(zero); err != nil {
		t.Fatalf("valid zero summary rejected: %v", err)
	}

	cases := []struct {
		name    string
		mutate  func(*SupportSummary)
		wantSub string
	}{
		{"invalid status", func(s *SupportSummary) { s.Status = "done" }, "status"},
		{"negative count", func(s *SupportSummary) { s.CheckedCount = -1 }, "checkedCount"},
		{"checked mismatch", func(s *SupportSummary) { s.CheckedCount = 3 }, "checkedCount"},
		{"verified mismatch", func(s *SupportSummary) { s.ActionableCount = 0 }, "verifiedCount"},
		{"completed with abstained", func(s *SupportSummary) {
			s.CheckedCount = 3
			s.VerifiedCount = 2
			s.AbstainedCount = 1
		}, "completed"},
		{"partial zero checked", func(s *SupportSummary) {
			s.Status = SupportSummaryPartial
			s.CheckedCount = 0
			s.VerifiedCount = 0
			s.ActionableCount = 0
			s.LikelyFalsePositiveCount = 0
		}, "partial"},
		{"unavailable without unavailable count", func(s *SupportSummary) {
			s.Status = SupportSummaryUnavailable
		}, "unavailable"},
		{"negative tokens", func(s *SupportSummary) { s.InputTokens = -1 }, "token counts"},
		{"usage known with reason", func(s *SupportSummary) { s.UnknownUsageReason = "x" }, "unknownUsageReason"},
		{"unknown usage missing reason", func(s *SupportSummary) { s.UsageKnown = false }, "unknownUsageReason"},
		{"known cost with reason", func(s *SupportSummary) {
			s.CostKnown = true
			s.CostUSD = 0.1
			s.UnknownCostReason = "x"
		}, "unknownCostReason"},
		{"unknown cost missing reason", func(s *SupportSummary) { s.UnknownCostReason = "" }, "unknownCostReason"},
		{"negative cost", func(s *SupportSummary) {
			s.CostKnown = true
			s.CostUSD = -0.1
			s.UnknownCostReason = ""
		}, "costUsd"},
		{"nan cost", func(s *SupportSummary) {
			s.CostKnown = true
			s.CostUSD = math.NaN()
			s.UnknownCostReason = ""
		}, "costUsd"},
		{"advisoryOnly false", func(s *SupportSummary) { s.AdvisoryOnly = false }, "advisoryOnly"},
		{"empty error", func(s *SupportSummary) { s.Errors = []string{" "} }, "errors"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cp := valid
			tc.mutate(&cp)
			err := ValidateSupportSummary(cp)
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantSub)
			}
		})
	}
}

func TestValidateAcceptsSupportAndRejectsInvalidSupport(t *testing.T) {
	r := supportFixtureResult()
	if err := Validate(r); err != nil {
		t.Fatalf("baseline invalid: %v", err)
	}
	r.Findings[0].Support = &FindingSupport{
		Provider:    "jev",
		Model:       "typesafe/jev-1.14",
		Status:      SupportStatusVerified,
		Assessment:  SupportAssessmentNeedsContext,
		Confidence:  0.8,
		Probability: 0.8,
		Advisory:    true,
	}
	r.Support = &SupportSummary{
		Provider:           "jev",
		Model:              "typesafe/jev-1.14",
		Status:             SupportSummaryCompleted,
		CheckedCount:       1,
		VerifiedCount:      1,
		NeedsContextCount:  1,
		UsageKnown:         false,
		UnknownUsageReason: "synthetic",
		CostKnown:          false,
		UnknownCostReason:  "synthetic",
		AdvisoryOnly:       true,
	}
	if err := Validate(r); err != nil {
		t.Fatalf("supported result rejected: %v", err)
	}
	bad := r
	bad.Support = &SupportSummary{Status: SupportSummaryCompleted, AdvisoryOnly: true}
	if err := Validate(bad); err == nil {
		t.Fatal("invalid support summary accepted in result")
	}
	bad2 := r
	badFinding := r.Findings[0]
	badFinding.Support = &FindingSupport{Status: "bogus", Advisory: true}
	bad2.Findings = []Finding{badFinding}
	if err := Validate(bad2); err == nil {
		t.Fatal("invalid finding support accepted in result")
	}
}

func TestRenderersStayByteIdenticalWithoutSupportAndAnnotateWithSupport(t *testing.T) {
	base := supportFixtureResult()
	textNil := RenderText(base)
	mdNil := RenderMarkdown(base)
	promptNil := RenderAgentPrompt(base, nil)
	sarifNil, err := RenderSARIF(base, "2.0.0")
	if err != nil {
		t.Fatal(err)
	}
	var jsonNil bytes.Buffer
	if err := EncodeJSON(&jsonNil, base); err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{
		"text":     textNil,
		"markdown": mdNil,
		"prompt":   promptNil,
		"sarif":    string(sarifNil),
		"json":     jsonNil.String(),
	} {
		if strings.Contains(out, "diffotterSupport") || strings.Contains(out, "Advisory only") || strings.Contains(out, `"support"`) {
			t.Fatalf("%s output contains support annotations when Support is nil", name)
		}
	}
	// Deterministic repeated renders stay identical.
	if RenderText(base) != textNil || RenderMarkdown(base) != mdNil || RenderAgentPrompt(base, nil) != promptNil {
		t.Fatal("nil-support renders are not deterministic")
	}

	withSupport := base
	withSupport.Findings = append([]Finding(nil), base.Findings...)
	withSupport.Findings[0].Support = &FindingSupport{
		Provider:    "jev",
		Model:       "typesafe/jev-1.14",
		Status:      SupportStatusVerified,
		Assessment:  SupportAssessmentActionable,
		Confidence:  0.91,
		Probability: 0.91,
		Advisory:    true,
	}
	withSupport.Support = &SupportSummary{
		Provider:        "jev",
		Model:           "typesafe/jev-1.14",
		Status:          SupportSummaryCompleted,
		CheckedCount:    1,
		VerifiedCount:   1,
		ActionableCount: 1,
		UsageKnown:      true,
		InputTokens:     100,
		OutputTokens:    20,
		TotalTokens:     120,
		CostKnown:       true,
		CostUSD:         0.00042,
		AdvisoryOnly:    true,
	}
	text := RenderText(withSupport)
	if !strings.Contains(text, "support: completed (advisory only; 1 checked, 1 verified)") || !strings.Contains(text, "support (advisory only): actionable confidence 91%") || !strings.Contains(text, "0.000420 USD") {
		t.Fatalf("text support annotations missing:\n%s", text)
	}
	md := RenderMarkdown(withSupport)
	if !strings.Contains(md, "Support (advisory only)") || !strings.Contains(md, "Supporting decision model (advisory only)") || !strings.Contains(md, "0.000420 USD") {
		t.Fatalf("markdown support annotations missing:\n%s", md)
	}
	prompt := RenderAgentPrompt(withSupport, nil)
	if !strings.Contains(prompt, "Supporting Decision Model (advisory only)") || !strings.Contains(prompt, "never suppress findings") {
		t.Fatalf("prompt support annotations missing:\n%s", prompt)
	}
	var jsonWith bytes.Buffer
	if err := EncodeJSON(&jsonWith, withSupport); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(jsonWith.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["support"] == nil {
		t.Fatal("json output missing support summary")
	}

	sarifWith, err := RenderSARIF(withSupport, "2.0.0")
	if err != nil {
		t.Fatal(err)
	}
	var log SARIFLog
	if err := json.Unmarshal(sarifWith, &log); err != nil {
		t.Fatal(err)
	}
	result := log.Runs[0].Results[0]
	if result.RuleID != "correctness" || result.Level != "warning" {
		t.Fatalf("support changed SARIF ruleId/level: %+v", result)
	}
	if result.Properties["diffotterSupportAssessment"] != "actionable" || result.Properties["diffotterSupportStatus"] != "verified" || result.Properties["diffotterSupportAdvisory"] != "true" {
		t.Fatalf("SARIF result support properties = %+v", result.Properties)
	}
	if log.Runs[0].Properties["diffotterSupportAdvisory"] != "true" || log.Runs[0].Properties["diffotterSupportStatus"] != "completed" {
		t.Fatalf("SARIF run support properties = %+v", log.Runs[0].Properties)
	}
	// Rule id and level in the SARIF rule table stay identical to nil-support output.
	var logNil SARIFLog
	if err := json.Unmarshal(sarifNil, &logNil); err != nil {
		t.Fatal(err)
	}
	if logNil.Runs[0].Results[0].RuleID != result.RuleID || logNil.Runs[0].Results[0].Level != result.Level {
		t.Fatal("SARIF rule id/level changed when support present")
	}
}
