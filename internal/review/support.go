package review

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// Supporting decision model finding statuses.
const (
	SupportStatusVerified    = "verified"
	SupportStatusAbstained   = "abstained"
	SupportStatusSkipped     = "skipped"
	SupportStatusUnavailable = "unavailable"
)

// Supporting decision model assessments.
const (
	SupportAssessmentActionable          = "actionable"
	SupportAssessmentLikelyFalsePositive = "likely_false_positive"
	SupportAssessmentNeedsContext        = "needs_context"
)

// Supporting decision model summary statuses.
const (
	SupportSummaryCompleted   = "completed"
	SupportSummaryPartial     = "partial"
	SupportSummaryUnavailable = "unavailable"
)

// MaxSupportProbabilities bounds the probability map kept per finding.
const MaxSupportProbabilities = 32

// FindingSupport is the optional advisory-only assessment of one finding by a
// configured supporting decision model. It never suppresses findings, never
// changes severity and never changes the verdict.
type FindingSupport struct {
	Provider      string             `json:"provider,omitempty"`
	Model         string             `json:"model,omitempty"`
	Status        string             `json:"status"`
	Assessment    string             `json:"assessment,omitempty"`
	Confidence    float64            `json:"confidence,omitempty"`
	Probability   float64            `json:"probability,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Reason        string             `json:"reason,omitempty"`
	Advisory      bool               `json:"advisory"`
}

// SupportSummary aggregates the advisory support pass for one run.
type SupportSummary struct {
	Provider                 string   `json:"provider,omitempty"`
	Model                    string   `json:"model,omitempty"`
	Status                   string   `json:"status"`
	CheckedCount             int      `json:"checkedCount"`
	VerifiedCount            int      `json:"verifiedCount"`
	ActionableCount          int      `json:"actionableCount"`
	LikelyFalsePositiveCount int      `json:"likelyFalsePositiveCount"`
	NeedsContextCount        int      `json:"needsContextCount"`
	AbstainedCount           int      `json:"abstainedCount"`
	SkippedCount             int      `json:"skippedCount"`
	UnavailableCount         int      `json:"unavailableCount"`
	InputTokens              int64    `json:"inputTokens,omitempty"`
	OutputTokens             int64    `json:"outputTokens,omitempty"`
	TotalTokens              int64    `json:"totalTokens,omitempty"`
	UsageKnown               bool     `json:"usageKnown"`
	UnknownUsageReason       string   `json:"unknownUsageReason,omitempty"`
	CostUSD                  float64  `json:"costUsd,omitempty"`
	CostKnown                bool     `json:"costKnown"`
	UnknownCostReason        string   `json:"unknownCostReason,omitempty"`
	AdvisoryOnly             bool     `json:"advisoryOnly"`
	Errors                   []string `json:"errors,omitempty"`
}

func validUnitFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 1
}

// ValidateFindingSupport checks that one finding support record is bounded,
// well formed and explicitly advisory.
func ValidateFindingSupport(s FindingSupport) error {
	var problems []error
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Errorf(format, args...))
	}
	switch s.Status {
	case SupportStatusVerified, SupportStatusAbstained, SupportStatusSkipped, SupportStatusUnavailable:
	default:
		add("status %q is not supported (want verified, abstained, skipped, or unavailable)", s.Status)
	}
	if s.Status == SupportStatusVerified {
		switch s.Assessment {
		case SupportAssessmentActionable, SupportAssessmentLikelyFalsePositive, SupportAssessmentNeedsContext:
		default:
			add("assessment %q is not supported for a verified finding (want actionable, likely_false_positive, or needs_context)", s.Assessment)
		}
		if strings.TrimSpace(s.Reason) != "" {
			add("verified finding must not carry an abstention reason")
		}
	} else {
		if s.Assessment != "" {
			add("assessment must be empty when status is %q", s.Status)
		}
		if strings.TrimSpace(s.Reason) == "" {
			add("reason is required when status is %q", s.Status)
		}
	}
	if !validUnitFloat(s.Confidence) {
		add("confidence %v must be a finite value between 0 and 1", s.Confidence)
	}
	if !validUnitFloat(s.Probability) {
		add("probability %v must be a finite value between 0 and 1", s.Probability)
	}
	if len(s.Probabilities) > MaxSupportProbabilities {
		add("probabilities has %d entries (limit %d)", len(s.Probabilities), MaxSupportProbabilities)
	}
	for key, value := range s.Probabilities {
		if strings.TrimSpace(key) == "" || len(key) > 128 {
			add("probabilities key must be non-empty and at most 128 bytes")
		}
		if !validUnitFloat(value) {
			add("probabilities[%q] %v must be a finite value between 0 and 1", key, value)
		}
	}
	if len(s.Provider) > 200 {
		add("provider must be at most 200 bytes")
	}
	if len(s.Model) > 200 {
		add("model must be at most 200 bytes")
	}
	if len(s.Reason) > 120 {
		add("reason must be at most 120 bytes")
	}
	if !s.Advisory {
		add("advisory must be true: supporting assessments are advisory only")
	}
	return errors.Join(problems...)
}

// ValidateSupportSummary checks the aggregate support pass counters, usage and
// cost honesty rules and bounds.
func ValidateSupportSummary(s SupportSummary) error {
	var problems []error
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Errorf(format, args...))
	}
	switch s.Status {
	case SupportSummaryCompleted, SupportSummaryPartial, SupportSummaryUnavailable:
	default:
		add("status %q is not supported (want completed, partial, or unavailable)", s.Status)
	}
	counts := []struct {
		name  string
		value int
	}{
		{"checkedCount", s.CheckedCount},
		{"verifiedCount", s.VerifiedCount},
		{"actionableCount", s.ActionableCount},
		{"likelyFalsePositiveCount", s.LikelyFalsePositiveCount},
		{"needsContextCount", s.NeedsContextCount},
		{"abstainedCount", s.AbstainedCount},
		{"skippedCount", s.SkippedCount},
		{"unavailableCount", s.UnavailableCount},
	}
	for _, c := range counts {
		if c.value < 0 {
			add("%s must not be negative", c.name)
		}
	}
	if s.VerifiedCount != s.ActionableCount+s.LikelyFalsePositiveCount+s.NeedsContextCount {
		add("verifiedCount (%d) must equal actionableCount + likelyFalsePositiveCount + needsContextCount", s.VerifiedCount)
	}
	if s.CheckedCount != s.VerifiedCount+s.AbstainedCount+s.SkippedCount+s.UnavailableCount {
		add("checkedCount (%d) must equal verified + abstained + skipped + unavailable counts", s.CheckedCount)
	}
	switch s.Status {
	case SupportSummaryCompleted:
		if s.AbstainedCount > 0 || s.SkippedCount > 0 || s.UnavailableCount > 0 {
			add("completed support summary must not have abstained, skipped, or unavailable findings")
		}
	case SupportSummaryUnavailable:
		if s.UnavailableCount == 0 {
			add("unavailable support summary requires at least one unavailable finding")
		}
	case SupportSummaryPartial:
		if s.CheckedCount == 0 {
			add("partial support summary requires at least one checked finding")
		}
	}
	if s.InputTokens < 0 || s.OutputTokens < 0 || s.TotalTokens < 0 {
		add("token counts must not be negative")
	}
	if s.UsageKnown {
		if s.UnknownUsageReason != "" {
			add("known usage must not carry unknownUsageReason")
		}
	} else if strings.TrimSpace(s.UnknownUsageReason) == "" {
		add("unknown usage requires an explicit unknownUsageReason")
	}
	if math.IsNaN(s.CostUSD) || math.IsInf(s.CostUSD, 0) || s.CostUSD < 0 {
		add("costUsd %v must be a finite non-negative value", s.CostUSD)
	}
	if s.CostKnown {
		if s.UnknownCostReason != "" {
			add("known cost must not carry unknownCostReason")
		}
	} else if strings.TrimSpace(s.UnknownCostReason) == "" {
		add("unknown cost requires an explicit unknownCostReason")
	}
	if !s.AdvisoryOnly {
		add("advisoryOnly must be true: supporting summaries are advisory only")
	}
	if len(s.Errors) > 16 {
		add("errors has %d entries (limit 16)", len(s.Errors))
	}
	for i, e := range s.Errors {
		if strings.TrimSpace(e) == "" {
			add("errors[%d] is empty", i)
		} else if len(e) > 200 {
			add("errors[%d] must be at most 200 bytes", i)
		}
	}
	if len(s.Provider) > 200 {
		add("provider must be at most 200 bytes")
	}
	if len(s.Model) > 200 {
		add("model must be at most 200 bytes")
	}
	if len(s.UnknownUsageReason) > 200 || len(s.UnknownCostReason) > 200 {
		add("unknown reason must be at most 200 bytes")
	}
	return errors.Join(problems...)
}
