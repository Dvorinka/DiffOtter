package review

import (
	"strings"
	"testing"
	"time"
)

func validResultWithPreReview() Result {
	r := validResult()
	r.Verdict = VerdictNeedsAttention
	r.MergeRisk = nil
	r.PreMergeChecks = nil
	return r
}

func validPreReviewResult() Result {
	r := validResultWithPreReview()
	r.MergeRisk = &MergeRisk{
		Level:     3,
		LevelName: "Moderate",
		Score:     5,
		Reasons:   []string{"code changed without tests"},
	}
	r.PreMergeChecks = []PreMergeCheckResult{
		{ID: "tests", Title: "Tests updated", Kind: "tests_updated", Mode: "error", Status: "pass", Detail: "Test files were updated alongside code changes"},
	}
	return r
}

func TestValidateMergeRisk(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*MergeRisk)
		wantErr string
	}{
		{"valid", func(m *MergeRisk) {}, ""},
		{"level zero", func(m *MergeRisk) { m.Level = 0 }, "not supported"},
		{"level six", func(m *MergeRisk) { m.Level = 6 }, "not supported"},
		{"name mismatch", func(m *MergeRisk) { m.LevelName = "High" }, "does not match"},
		{"negative score", func(m *MergeRisk) { m.Score = -1 }, "must not be negative"},
		{"empty reason", func(m *MergeRisk) { m.Reasons = []string{""} }, "is empty"},
		{"oversized reason", func(m *MergeRisk) { m.Reasons = []string{strings.Repeat("a", MaxMergeRiskReasonBytes+1)} }, "exceeds"},
		{"too many reasons", func(m *MergeRisk) {
			m.Reasons = make([]string, MaxMergeRiskReasons+1)
			for i := range m.Reasons {
				m.Reasons[i] = "r"
			}
		}, "limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &MergeRisk{Level: 3, LevelName: "Moderate", Score: 5, Reasons: []string{"r"}}
			tc.mutate(m)
			err := ValidateMergeRisk(m)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestValidatePreMergeCheckResult(t *testing.T) {
	base := PreMergeCheckResult{ID: "c", Title: "t", Kind: "tests_updated", Mode: "error", Status: "pass", Detail: "d"}
	cases := []struct {
		name    string
		mutate  func(*PreMergeCheckResult)
		wantErr string
	}{
		{"valid", func(c *PreMergeCheckResult) {}, ""},
		{"missing id", func(c *PreMergeCheckResult) { c.ID = "" }, "id is required"},
		{"bad mode", func(c *PreMergeCheckResult) { c.Mode = "block" }, "mode"},
		{"bad status", func(c *PreMergeCheckResult) { c.Status = "green" }, "status"},
		{"empty detail", func(c *PreMergeCheckResult) { c.Detail = "" }, "detail is required"},
		{"oversized detail", func(c *PreMergeCheckResult) { c.Detail = strings.Repeat("a", MaxPreMergeCheckDetailBytes+1) }, "exceeds"},
		{"too much evidence", func(c *PreMergeCheckResult) {
			c.Evidence = make([]string, MaxPreMergeCheckEvidence+1)
			for i := range c.Evidence {
				c.Evidence[i] = "e"
			}
		}, "limit"},
		{"ignore without reason", func(c *PreMergeCheckResult) { c.Ignored = &PreMergeCheckIgnore{Actor: "a"} }, "ignored.reason is required"},
		{"ignore without actor", func(c *PreMergeCheckResult) { c.Ignored = &PreMergeCheckIgnore{Reason: "r"} }, "ignored.actor is required"},
		{"oversized ignore reason", func(c *PreMergeCheckResult) {
			c.Ignored = &PreMergeCheckIgnore{Reason: strings.Repeat("a", MaxPreMergeIgnoreReasonBytes+1), Actor: "a"}
		}, "exceeds"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.mutate(&c)
			err := ValidatePreMergeCheckResult(c)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestResultValidateAdditiveFields(t *testing.T) {
	r := validPreReviewResult()
	if err := Validate(r); err != nil {
		t.Fatalf("valid result rejected: %v", err)
	}
	bad := r
	bad.MergeRisk = &MergeRisk{Level: 9, LevelName: "Moderate", Score: 1}
	if err := Validate(bad); err == nil {
		t.Fatal("invalid merge risk must fail result validation")
	}
	dup := r
	dup.PreMergeChecks = []PreMergeCheckResult{
		{ID: "x", Title: "t", Kind: "k", Mode: "off", Status: "skipped", Detail: "d"},
		{ID: "x", Title: "t", Kind: "k", Mode: "off", Status: "skipped", Detail: "d"},
	}
	if err := Validate(dup); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate check ids must fail: %v", err)
	}
}

func TestRenderTextMergeRiskAndChecks(t *testing.T) {
	r := validPreReviewResult()
	r.PreMergeChecks[0].Status = PreMergeCheckStatusError
	r.PreMergeChecks[0].Ignored = &PreMergeCheckIgnore{Reason: "accepted", Actor: "alice", CreatedAt: time.Unix(0, 0).UTC()}
	text := RenderText(r)
	if !strings.Contains(text, "merge risk: Level 3 (Moderate) score=5") {
		t.Fatalf("text missing merge risk:\n%s", text)
	}
	if !strings.Contains(text, "[error] Tests updated (mode error)") {
		t.Fatalf("text missing check:\n%s", text)
	}
	if !strings.Contains(text, "[ignored by alice: accepted]") {
		t.Fatalf("text missing ignore info:\n%s", text)
	}
	md := RenderMarkdown(r)
	if !strings.Contains(md, "## Merge risk") || !strings.Contains(md, "**Level:** 3 (Moderate), score 5") {
		t.Fatalf("markdown missing merge risk:\n%s", md)
	}
	if !strings.Contains(md, "## Pre-merge checks") {
		t.Fatalf("markdown missing checks:\n%s", md)
	}
	prompt := RenderAgentPrompt(r, nil)
	if !strings.Contains(prompt, "## Merge Risk") || !strings.Contains(prompt, "Level 3 (Moderate)") {
		t.Fatalf("prompt missing merge risk:\n%s", prompt)
	}
	if !strings.Contains(prompt, "## Pre-merge Checks") {
		t.Fatalf("prompt missing checks:\n%s", prompt)
	}
	// An ignored check is never rendered as a pass anywhere.
	if strings.Contains(text, "[pass] Tests updated") {
		t.Fatalf("ignored error check rendered as pass:\n%s", text)
	}
}

func TestRenderWithoutPreReviewUnchanged(t *testing.T) {
	r := validPreReviewResult()
	r.MergeRisk = nil
	r.PreMergeChecks = nil
	text := RenderText(r)
	if strings.Contains(text, "merge risk:") || strings.Contains(text, "pre-merge checks:") {
		t.Fatalf("render gained sections without pre-review data:\n%s", text)
	}
	md := RenderMarkdown(r)
	if strings.Contains(md, "## Merge risk") || strings.Contains(md, "## Pre-merge checks") {
		t.Fatalf("markdown gained sections without pre-review data:\n%s", md)
	}
}
