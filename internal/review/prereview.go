package review

import (
	"fmt"
	"strings"
	"time"
)

// Deterministic merge-risk levels. Level 1 Minimal is the lowest risk and
// Level 5 Critical the highest. An incomplete snapshot or run never reports
// below Level 4 High.
const (
	MergeRiskLevelMinimal  = 1
	MergeRiskLevelLow      = 2
	MergeRiskLevelModerate = 3
	MergeRiskLevelHigh     = 4
	MergeRiskLevelCritical = 5
)

// Merge risk level names in level order.
var mergeRiskLevelNames = map[int]string{
	MergeRiskLevelMinimal:  "Minimal",
	MergeRiskLevelLow:      "Low",
	MergeRiskLevelModerate: "Moderate",
	MergeRiskLevelHigh:     "High",
	MergeRiskLevelCritical: "Critical",
}

// MergeRiskLevelName returns the display name for a 1-5 level, or an empty
// string for an unsupported level.
func MergeRiskLevelName(level int) string {
	return mergeRiskLevelNames[level]
}

// Bounds for merge-risk and pre-merge check payloads.
const (
	// MaxMergeRiskReasons bounds the explainable reasons on one rating.
	MaxMergeRiskReasons = 20
	// MaxMergeRiskReasonBytes bounds one reason string.
	MaxMergeRiskReasonBytes = 500
	// MaxPreMergeChecks bounds the configured check results on one run.
	MaxPreMergeChecks = 20
	// MaxPreMergeCheckDetailBytes bounds one check detail string.
	MaxPreMergeCheckDetailBytes = 1000
	// MaxPreMergeCheckEvidence bounds the evidence entries on one check.
	MaxPreMergeCheckEvidence = 20
	// MaxPreMergeCheckEvidenceBytes bounds one evidence string.
	MaxPreMergeCheckEvidenceBytes = 500
	// MaxPreMergeIgnoreReasonBytes bounds a durable ignore reason.
	MaxPreMergeIgnoreReasonBytes = 2000
)

// MergeRisk is the additive structured merge-risk rating for a review run.
// It is derived deterministically from changed paths, size, tests,
// migrations, security-sensitive files, findings and run coverage. The
// existing SnapshotSummary low/medium/high fields stay untouched.
type MergeRisk struct {
	Level     int      `json:"level"`
	LevelName string   `json:"levelName"`
	Score     int      `json:"score"`
	Reasons   []string `json:"reasons,omitempty"`
}

// Pre-merge check modes configured in policy.
const (
	PreMergeCheckModeOff     = "off"
	PreMergeCheckModeWarning = "warning"
	PreMergeCheckModeError   = "error"
)

// Pre-merge check result statuses.
const (
	PreMergeCheckStatusPass          = "pass"
	PreMergeCheckStatusWarning       = "warning"
	PreMergeCheckStatusError         = "error"
	PreMergeCheckStatusSkipped       = "skipped"
	PreMergeCheckStatusUnknown       = "unknown"
	PreMergeCheckStatusNotApplicable = "not_applicable"
)

// PreMergeCheckResult is one evaluated pre-merge check. A configured check
// in warning or error mode produces a warning or error status on violation;
// an incomplete run reports every configured check as unknown, never pass.
type PreMergeCheckResult struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Kind     string   `json:"kind"`
	Mode     string   `json:"mode"`
	Status   string   `json:"status"`
	Detail   string   `json:"detail"`
	Evidence []string `json:"evidence,omitempty"`
	// Ignored records a durable human ignore of this check result. An
	// ignored check keeps its original status; it is never converted to
	// pass.
	Ignored *PreMergeCheckIgnore `json:"ignored,omitempty"`
}

// PreMergeCheckIgnore records a durable human ignore of one check result,
// with the verified actor that recorded it.
type PreMergeCheckIgnore struct {
	Reason    string    `json:"reason"`
	Actor     string    `json:"actor"`
	ActorID   string    `json:"actorId,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// ValidateMergeRisk checks the additive merge-risk invariants.
func ValidateMergeRisk(m *MergeRisk) error {
	if m == nil {
		return nil
	}
	if m.Level < MergeRiskLevelMinimal || m.Level > MergeRiskLevelCritical {
		return fmt.Errorf("mergeRisk.level %d is not supported (want 1..5)", m.Level)
	}
	if name := MergeRiskLevelName(m.Level); m.LevelName != name {
		return fmt.Errorf("mergeRisk.levelName %q does not match level %d (%q)", m.LevelName, m.Level, name)
	}
	if m.Score < 0 {
		return fmt.Errorf("mergeRisk.score must not be negative")
	}
	if len(m.Reasons) > MaxMergeRiskReasons {
		return fmt.Errorf("mergeRisk.reasons has %d entries (limit %d)", len(m.Reasons), MaxMergeRiskReasons)
	}
	for i, reason := range m.Reasons {
		if strings.TrimSpace(reason) == "" {
			return fmt.Errorf("mergeRisk.reasons[%d] is empty", i)
		}
		if len(reason) > MaxMergeRiskReasonBytes {
			return fmt.Errorf("mergeRisk.reasons[%d] exceeds %d bytes", i, MaxMergeRiskReasonBytes)
		}
	}
	return nil
}

// ValidatePreMergeCheckResult checks one additive pre-merge check result.
func ValidatePreMergeCheckResult(c PreMergeCheckResult) error {
	if strings.TrimSpace(c.ID) == "" {
		return fmt.Errorf("preMergeChecks id is required")
	}
	if strings.TrimSpace(c.Title) == "" {
		return fmt.Errorf("preMergeChecks[%s].title is required", c.ID)
	}
	if strings.TrimSpace(c.Kind) == "" {
		return fmt.Errorf("preMergeChecks[%s].kind is required", c.ID)
	}
	switch c.Mode {
	case PreMergeCheckModeOff, PreMergeCheckModeWarning, PreMergeCheckModeError:
	default:
		return fmt.Errorf("preMergeChecks[%s].mode %q is not supported", c.ID, c.Mode)
	}
	switch c.Status {
	case PreMergeCheckStatusPass, PreMergeCheckStatusWarning, PreMergeCheckStatusError,
		PreMergeCheckStatusSkipped, PreMergeCheckStatusUnknown, PreMergeCheckStatusNotApplicable:
	default:
		return fmt.Errorf("preMergeChecks[%s].status %q is not supported", c.ID, c.Status)
	}
	if strings.TrimSpace(c.Detail) == "" {
		return fmt.Errorf("preMergeChecks[%s].detail is required", c.ID)
	}
	if len(c.Detail) > MaxPreMergeCheckDetailBytes {
		return fmt.Errorf("preMergeChecks[%s].detail exceeds %d bytes", c.ID, MaxPreMergeCheckDetailBytes)
	}
	if len(c.Evidence) > MaxPreMergeCheckEvidence {
		return fmt.Errorf("preMergeChecks[%s].evidence has %d entries (limit %d)", c.ID, len(c.Evidence), MaxPreMergeCheckEvidence)
	}
	for i, ev := range c.Evidence {
		if len(ev) > MaxPreMergeCheckEvidenceBytes {
			return fmt.Errorf("preMergeChecks[%s].evidence[%d] exceeds %d bytes", c.ID, i, MaxPreMergeCheckEvidenceBytes)
		}
	}
	if c.Ignored != nil {
		if strings.TrimSpace(c.Ignored.Reason) == "" {
			return fmt.Errorf("preMergeChecks[%s].ignored.reason is required", c.ID)
		}
		if len(c.Ignored.Reason) > MaxPreMergeIgnoreReasonBytes {
			return fmt.Errorf("preMergeChecks[%s].ignored.reason exceeds %d bytes", c.ID, MaxPreMergeIgnoreReasonBytes)
		}
		if strings.TrimSpace(c.Ignored.Actor) == "" {
			return fmt.Errorf("preMergeChecks[%s].ignored.actor is required", c.ID)
		}
	}
	return nil
}
