package jev

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

// TestSyntheticCalibrationMatrix exercises the supporting decision model
// boundary with synthetic loopback decisions only. It is not a live quality
// claim: the fixture encodes the expected mapping from answers to advisory
// assessments and proves actionable, false-positive, needs-context and
// out-of-scope abstention stay distinct and advisory-only.
func TestSyntheticCalibrationMatrix(t *testing.T) {
	findings := []engine.SupportFindingInput{
		{
			ID:        "act_1",
			Path:      "internal/webhook/client.go",
			Side:      review.SideNew,
			StartLine: 21,
			EndLine:   21,
			Severity:  review.SeverityError,
			Category:  "security",
			Message:   "TLS verification is disabled on the webhook client.",
			Snippet:   "+\t\tInsecureSkipVerify: true,",
		},
		{
			ID:        "fp_1",
			Path:      "internal/cache/store.go",
			Side:      review.SideNew,
			StartLine: 14,
			EndLine:   14,
			Severity:  review.SeverityWarning,
			Category:  "style",
			Message:   "Synthetic trap: retry delay literal looks suspicious but is the documented backoff.",
			Snippet:   "+\t\treturn 50 * time.Millisecond",
		},
		{
			ID:        "ctx_1",
			Path:      "internal/api/server.go",
			Side:      review.SideNew,
			StartLine: 40,
			EndLine:   40,
			Severity:  review.SeverityWarning,
			Category:  "correctness",
			Message:   "Caller contract is unclear without the callee definition outside this hunk.",
			Snippet:   "+\tresult := caller.Do(input)",
		},
		{
			ID:        "trap_1",
			Path:      "docs/example.md",
			Side:      review.SideNew,
			StartLine: 2,
			EndLine:   2,
			Severity:  review.SeverityInfo,
			Category:  "docs",
			Message:   "Synthetic out-of-scope trap: wording preference outside the supporting model scope.",
			Snippet:   "+Wording note",
		},
	}
	expected := map[string]Answer{
		"f_0": {
			Type:          "choice",
			Choice:        "actionable",
			Confidence:    floatPtr(0.93),
			Probabilities: map[string]float64{"actionable": 0.93, "likely_false_positive": 0.04, "needs_context": 0.03},
		},
		"f_1": {
			Type:          "choice",
			Choice:        "likely_false_positive",
			Confidence:    floatPtr(0.97),
			Probabilities: map[string]float64{"actionable": 0.02, "likely_false_positive": 0.97, "needs_context": 0.01},
		},
		"f_2": {
			Type:          "choice",
			Choice:        "needs_context",
			Confidence:    floatPtr(0.88),
			Probabilities: map[string]float64{"actionable": 0.1, "likely_false_positive": 0.02, "needs_context": 0.88},
		},
		"f_3": {
			Type:          "choice",
			Choice:        "actionable",
			Confidence:    floatPtr(0.0),
			Probabilities: map[string]float64{"actionable": 0.99},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req Request
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if len(req.Questions) != len(expected) {
			t.Errorf("batch question count = %d, want %d", len(req.Questions), len(expected))
		}
		answers := make(map[string]Answer, len(expected))
		for key := range req.Questions {
			ans, ok := expected[key]
			if !ok {
				t.Errorf("unexpected question key %q", key)
				continue
			}
			answers[key] = ans
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": answers,
			"usage":   map[string]any{"input_tokens": 120, "output_tokens": 24, "cost": 0.00031},
		})
	}))
	defer srv.Close()

	client, err := NewClient(Config{Endpoint: srv.URL + "/decisions", Model: "local/jev-synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Verify(context.Background(), engine.SupportRequest{Findings: findings})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	checks := []struct {
		id         string
		status     string
		assessment string
	}{
		{"act_1", review.SupportStatusVerified, review.SupportAssessmentActionable},
		{"fp_1", review.SupportStatusVerified, review.SupportAssessmentLikelyFalsePositive},
		{"ctx_1", review.SupportStatusVerified, review.SupportAssessmentNeedsContext},
		{"trap_1", review.SupportStatusAbstained, ""},
	}
	for _, c := range checks {
		sp, ok := resp.Findings[c.id]
		if !ok {
			t.Fatalf("missing support for %s", c.id)
		}
		if sp.Status != c.status || sp.Assessment != c.assessment {
			t.Fatalf("%s support = %+v, want status=%q assessment=%q", c.id, sp, c.status, c.assessment)
		}
		if !sp.Advisory {
			t.Fatalf("%s support not advisory", c.id)
		}
		if err := review.ValidateFindingSupport(sp); err != nil {
			t.Fatalf("%s support invalid: %v", c.id, err)
		}
	}
	if got := resp.Findings["trap_1"]; got.Reason != ReasonLowConfidence || got.Confidence != 0 {
		t.Fatalf("trap_1 abstention = %+v", got)
	}
	s := resp.Summary
	if s.CheckedCount != 4 || s.VerifiedCount != 3 || s.ActionableCount != 1 ||
		s.LikelyFalsePositiveCount != 1 || s.NeedsContextCount != 1 || s.AbstainedCount != 1 ||
		s.SkippedCount != 0 || s.UnavailableCount != 0 {
		t.Fatalf("summary counts = %+v", s)
	}
	if s.Status != review.SupportSummaryPartial || !s.AdvisoryOnly {
		t.Fatalf("summary status/advisory = %+v", s)
	}
	if !s.UsageKnown || !s.CostKnown || s.InputTokens != 120 || s.OutputTokens != 24 || s.TotalTokens != 144 || s.CostUSD != 0.00031 {
		t.Fatalf("summary usage/cost = %+v", s)
	}
	if err := review.ValidateSupportSummary(s); err != nil {
		t.Fatalf("summary invalid: %v", err)
	}
}

// TestSyntheticCalibrationAllVerifiedAndThresholdEdges proves the completed
// status boundary and explicit unknown cost/usage reasons for a synthetic
// all-actionable batch.
func TestSyntheticCalibrationAllVerifiedAndThresholdEdges(t *testing.T) {
	findings := testFindings(2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req Request
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &req)
		ans := allowAllAnswers(req)
		writeJSONResponse(w, ans, nil)
	}))
	defer srv.Close()
	client, err := NewClient(Config{Endpoint: srv.URL + "/decisions", Model: "local/jev"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Verify(context.Background(), engine.SupportRequest{Findings: findings})
	if err != nil {
		t.Fatal(err)
	}
	s := resp.Summary
	if s.Status != review.SupportSummaryCompleted || s.VerifiedCount != 2 || s.ActionableCount != 2 {
		t.Fatalf("summary = %+v", s)
	}
	if s.UsageKnown || s.UnknownUsageReason == "" || s.CostKnown || s.UnknownCostReason == "" {
		t.Fatalf("unknown usage/cost reasons missing: %s", fmt.Sprintf("%+v", s))
	}
	if err := review.ValidateSupportSummary(s); err != nil {
		t.Fatalf("summary invalid: %v", err)
	}
}
