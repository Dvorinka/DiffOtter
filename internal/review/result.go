// Package review defines the versioned DiffOtter review result contract.
package review

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

// SchemaVersion is the review result schema emitted and accepted by this build.
const SchemaVersion = 1

// SupportedSchemaVersions returns the result schema versions this build supports.
func SupportedSchemaVersions() []int {
	return []int{SchemaVersion}
}

// State is the outcome of a review attempt.
type State string

const (
	StatePending    State = "pending"
	StateCompleted  State = "completed"
	StateIncomplete State = "incomplete"
	StateFailed     State = "failed"
	StateSuperseded State = "superseded"
	StateCanceled   State = "canceled"
)

// Verdict is the policy conclusion of a completed review.
type Verdict string

const (
	VerdictUnknown        Verdict = "unknown"
	VerdictClean          Verdict = "clean"
	VerdictNeedsAttention Verdict = "needs_attention"
)

// Severity is a finding's priority.
type Severity string

const (
	SeverityInfo    Severity = "info"
	SeverityWarning Severity = "warning"
	SeverityError   Severity = "error"
)

// Side selects the old or new side of the snapshot for an evidence anchor.
type Side string

const (
	SideOld Side = "old"
	SideNew Side = "new"
)

// Valid reports whether the side is new or old.
func (s Side) Valid() (Side, bool) {
	switch s {
	case SideNew, SideOld:
		return s, true
	}
	return "", false
}

// PublicationState tracks external publication independently of the review result.
type PublicationState string

const (
	PublicationNotRequested PublicationState = "not_requested"
	PublicationPending      PublicationState = "pending"
	PublicationPublished    PublicationState = "published"
	PublicationFailed       PublicationState = "failed"
	PublicationPartial      PublicationState = "partial"
)

// Usage records optional token usage reported by an external review provider.
// Unknown values stay explicit (UsageKnown=false) rather than defaulting to 0.
// CostUSD is only meaningful when CostKnown is true (for example an exact USD
// usage.cost reported by OpenRouter).
type Usage struct {
	Provider      string  `json:"provider,omitempty"`
	InputTokens   int64   `json:"inputTokens,omitempty"`
	OutputTokens  int64   `json:"outputTokens,omitempty"`
	TotalTokens   int64   `json:"totalTokens,omitempty"`
	UsageKnown    bool    `json:"usageKnown"`
	UnknownReason string  `json:"unknownReason,omitempty"`
	CostUSD       float64 `json:"costUsd,omitempty"`
	CostKnown     bool    `json:"costKnown,omitempty"`
}

// Result is the machine-readable review result contract.
type Result struct {
	SchemaVersion     int                 `json:"schemaVersion"`
	RunID             string              `json:"runId"`
	Snapshot          snapshot.Ref        `json:"snapshot"`
	State             State               `json:"state"`
	Verdict           Verdict             `json:"verdict"`
	Coverage          Coverage            `json:"coverage"`
	PolicyRevision    string              `json:"policyRevision"`
	PolicySource      string              `json:"policySource,omitempty"`
	Findings          []Finding           `json:"findings"`
	Suppressed        []SuppressedFinding `json:"suppressed,omitempty"`
	Publication       Publication         `json:"publication"`
	Usage             *Usage              `json:"usage,omitempty"`
	IncompleteReasons []string            `json:"incompleteReasons,omitempty"`
	// Unanchored reports external SARIF results that could not be anchored to
	// visible changed lines, with the reason. They are evidence-only records,
	// never active findings and never silently treated as clean.
	Unanchored []UnanchoredFinding `json:"unanchored,omitempty"`
	// Docstrings carries opt-in deterministic Go docstring suggestions for
	// changed functions. They are review data only; DiffOtter never edits,
	// commits or pushes them.
	Docstrings []DocstringSuggestion `json:"docstrings,omitempty"`
	// MergeRisk is the additive deterministic merge-risk rating (Level 1
	// Minimal to Level 5 Critical) with explainable reasons. An incomplete
	// snapshot or run never reports below Level 4 High.
	MergeRisk *MergeRisk `json:"mergeRisk,omitempty"`
	// PreMergeChecks carries the evaluated configured pre-merge checks.
	// Empty when no checks are configured; an incomplete run reports every
	// configured check as unknown, never pass.
	PreMergeChecks []PreMergeCheckResult `json:"preMergeChecks,omitempty"`
	// ChangeStack is the additive deterministic change-stack and impact
	// view computed from the captured snapshot facts. It groups every
	// changed file into ordered review layers and reports bounded impact
	// analysis; unsupported or unavailable analyses are explicit.
	ChangeStack *ChangeStack `json:"changeStack,omitempty"`
	// FinishingTouches carries opt-in named finishing-touch recipe results
	// (deterministic reviewable patches or supervised agent prompts).
	// Empty when the policy section is absent or disabled; recipes are data
	// for human approval only and are never applied automatically.
	FinishingTouches []FinishingTouchRecipe `json:"finishingTouches,omitempty"`
	// Support carries the optional advisory-only supporting decision model
	// summary. Nil when no supporting model is configured; support never
	// suppresses findings, changes severity or changes the verdict.
	Support *SupportSummary `json:"support,omitempty"`
}

// UnanchoredFinding records one external result that could not be anchored to
// a visible diff line. It stays explicit instead of being dropped or forced
// onto an unrelated line.
type UnanchoredFinding struct {
	Category  string   `json:"category"`
	Tool      string   `json:"tool"`
	RuleID    string   `json:"ruleId,omitempty"`
	Severity  Severity `json:"severity"`
	Message   string   `json:"message"`
	Path      string   `json:"path,omitempty"`
	StartLine int      `json:"startLine,omitempty"`
	EndLine   int      `json:"endLine,omitempty"`
	Reason    string   `json:"reason"`
}

// Coverage accounts for every file seen in the snapshot.
type Coverage struct {
	FilesSeen     int                 `json:"filesSeen"`
	FilesAnalyzed int                 `json:"filesAnalyzed"`
	Skipped       []SkippedFile       `json:"skipped"`
	RelatedFiles  []RelatedFileRecord `json:"relatedFiles,omitempty"`
}

// Related file statuses recorded in run coverage.
const (
	// RelatedFileFetched marks a related-context file that was fetched and
	// passed to the review engine under untrusted delimiters.
	RelatedFileFetched = "fetched"
	// RelatedFileSkipped marks a related-context file that was not fetched;
	// Reason records why.
	RelatedFileSkipped = "skipped"
)

// RelatedFileRecord records one cross-repository context file requested by
// policy: what was fetched (byte count and digest) or why it was skipped.
// Raw source is never persisted, only this bounded evidence.
type RelatedFileRecord struct {
	Repository string `json:"repository"`
	Path       string `json:"path"`
	Status     string `json:"status"`
	Bytes      int    `json:"bytes,omitempty"`
	Digest     string `json:"digest,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// SkippedFile names a file that was seen but not analyzed.
type SkippedFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Finding is one anchored review observation.
type Finding struct {
	ID          string          `json:"id"`
	Severity    Severity        `json:"severity"`
	Category    string          `json:"category"`
	Message     string          `json:"message"`
	Evidence    []Evidence      `json:"evidence"`
	Suggestions []Suggestion    `json:"suggestions,omitempty"`
	Support     *FindingSupport `json:"support,omitempty"`
}

// SuppressedFinding is a finding withheld by policy with the matching reason.
type SuppressedFinding struct {
	Finding Finding `json:"finding"`
	Reason  string  `json:"reason"`
}

// Evidence anchors a finding to an inclusive 1-based line range on one side of the snapshot.
type Evidence struct {
	Path      string `json:"path"`
	Side      Side   `json:"side"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
}

// Publication records the external publishing outcome for the result.
type Publication struct {
	State PublicationState `json:"state"`
}

// Validate checks the result invariants required for schema version 1.
func Validate(r Result) error {
	var problems []error
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Errorf(format, args...))
	}

	if r.SchemaVersion != SchemaVersion {
		add("schemaVersion %d is not supported (want %d)", r.SchemaVersion, SchemaVersion)
	}
	if strings.TrimSpace(r.RunID) == "" {
		add("runId is required")
	}
	if strings.TrimSpace(r.Snapshot.Source) == "" {
		add("snapshot.source is required")
	}
	if r.Snapshot.Mode != "" && !validSnapshotMode(r.Snapshot.Mode) {
		add("snapshot.mode %q is not supported", r.Snapshot.Mode)
	}
	if strings.TrimSpace(r.Snapshot.Base) == "" {
		add("snapshot.base is required")
	}
	if strings.TrimSpace(r.Snapshot.Head) == "" {
		if !r.Snapshot.Unborn {
			add("snapshot.head is required unless snapshot.unborn is true")
		}
	} else if r.Snapshot.Unborn {
		add("snapshot.unborn true requires an empty snapshot.head")
	}
	if strings.TrimSpace(r.PolicyRevision) == "" {
		add("policyRevision is required")
	}

	stateValid := validState(r.State)
	if !stateValid {
		add("state %q is not supported", r.State)
	}
	verdictValid := validVerdict(r.Verdict)
	if !verdictValid {
		add("verdict %q is not supported", r.Verdict)
	}
	if stateValid && verdictValid {
		if r.State == StateCompleted {
			if r.Verdict == VerdictUnknown {
				add("completed result requires a concrete verdict")
			}
		} else if r.Verdict != VerdictUnknown {
			add("state %q requires verdict %q so failures never read as approval", r.State, VerdictUnknown)
		}
	}
	if stateValid {
		if r.State == StateCompleted {
			if len(r.IncompleteReasons) != 0 {
				add("completed result must not include incompleteReasons")
			}
		} else if len(r.IncompleteReasons) == 0 {
			add("state %q requires at least one incomplete reason", r.State)
		}
	}
	for i, reason := range r.IncompleteReasons {
		if strings.TrimSpace(reason) == "" {
			add("incompleteReasons[%d] is empty", i)
		}
	}

	if r.Coverage.FilesSeen < 0 {
		add("coverage.filesSeen must not be negative")
	}
	if r.Coverage.FilesAnalyzed < 0 {
		add("coverage.filesAnalyzed must not be negative")
	}
	if r.Coverage.FilesAnalyzed > r.Coverage.FilesSeen {
		add("coverage.filesAnalyzed (%d) exceeds coverage.filesSeen (%d)", r.Coverage.FilesAnalyzed, r.Coverage.FilesSeen)
	}
	if len(r.Coverage.Skipped) > r.Coverage.FilesSeen {
		add("coverage.skipped (%d) exceeds coverage.filesSeen (%d)", len(r.Coverage.Skipped), r.Coverage.FilesSeen)
	}
	skippedPaths := make(map[string]struct{}, len(r.Coverage.Skipped))
	for i, skipped := range r.Coverage.Skipped {
		if strings.TrimSpace(skipped.Path) == "" {
			add("coverage.skipped[%d].path is required", i)
		} else {
			if _, exists := skippedPaths[skipped.Path]; exists {
				add("coverage.skipped has duplicate path %q", skipped.Path)
			}
			skippedPaths[skipped.Path] = struct{}{}
		}
		if strings.TrimSpace(skipped.Reason) == "" {
			add("coverage.skipped[%d].reason is required for %q", i, skipped.Path)
		}
	}
	accounted := r.Coverage.FilesAnalyzed + len(r.Coverage.Skipped)
	if stateValid {
		if r.State == StateCompleted {
			if accounted != r.Coverage.FilesSeen {
				add(
					"completed coverage must account for every seen file: analyzed %d + skipped %d != seen %d",
					r.Coverage.FilesAnalyzed, len(r.Coverage.Skipped), r.Coverage.FilesSeen,
				)
			}
		} else if accounted > r.Coverage.FilesSeen {
			add(
				"coverage accounts for more files than seen: analyzed %d + skipped %d > seen %d",
				r.Coverage.FilesAnalyzed, len(r.Coverage.Skipped), r.Coverage.FilesSeen,
			)
		}
	}
	for i, rf := range r.Coverage.RelatedFiles {
		if strings.TrimSpace(rf.Repository) == "" {
			add("coverage.relatedFiles[%d].repository is required", i)
		}
		if strings.TrimSpace(rf.Path) == "" {
			add("coverage.relatedFiles[%d].path is required", i)
		}
		switch rf.Status {
		case RelatedFileFetched:
			if strings.TrimSpace(rf.Digest) == "" {
				add("coverage.relatedFiles[%d].digest is required for a fetched file", i)
			}
			if rf.Bytes < 0 {
				add("coverage.relatedFiles[%d].bytes must not be negative", i)
			}
		case RelatedFileSkipped:
			if strings.TrimSpace(rf.Reason) == "" {
				add("coverage.relatedFiles[%d].reason is required for a skipped file", i)
			}
		default:
			add("coverage.relatedFiles[%d].status %q is not supported (want %q or %q)", i, rf.Status, RelatedFileFetched, RelatedFileSkipped)
		}
	}

	seenFindingIDs := make(map[string]struct{}, len(r.Findings)+len(r.Suppressed))
	hasAttentionSeverity := false
	validateFinding := func(prefix string, finding Finding, active bool) {
		if strings.TrimSpace(finding.ID) == "" {
			add("%s.id is required", prefix)
		} else {
			if _, exists := seenFindingIDs[finding.ID]; exists {
				add("findings has duplicate id %q", finding.ID)
			}
			seenFindingIDs[finding.ID] = struct{}{}
		}
		if !validSeverity(finding.Severity) {
			add("%s.severity %q is not supported", prefix, finding.Severity)
		} else if active && (finding.Severity == SeverityWarning || finding.Severity == SeverityError) {
			hasAttentionSeverity = true
		}
		if strings.TrimSpace(finding.Category) == "" {
			add("%s.category is required", prefix)
		}
		if strings.TrimSpace(finding.Message) == "" {
			add("%s.message is required", prefix)
		}
		if len(finding.Evidence) == 0 {
			add("%s.evidence requires at least one anchor", prefix)
		}
		for j, anchor := range finding.Evidence {
			if strings.TrimSpace(anchor.Path) == "" {
				add("%s.evidence[%d].path is required", prefix, j)
			}
			if anchor.Side != SideOld && anchor.Side != SideNew {
				add("%s.evidence[%d].side %q must be %q or %q", prefix, j, anchor.Side, SideOld, SideNew)
			}
			if anchor.StartLine < 1 {
				add("%s.evidence[%d].startLine must be >= 1", prefix, j)
			}
			if anchor.EndLine < anchor.StartLine {
				add(
					"%s.evidence[%d].endLine %d is before startLine %d",
					prefix, j, anchor.EndLine, anchor.StartLine,
				)
			}
		}
		if finding.Support != nil {
			if err := ValidateFindingSupport(*finding.Support); err != nil {
				add("%s.support: %v", prefix, err)
			}
		}
		if len(finding.Suggestions) > MaxSuggestionsPerFinding {
			add("%s.suggestions has %d entries (limit %d)", prefix, len(finding.Suggestions), MaxSuggestionsPerFinding)
		}
		for j, suggestion := range finding.Suggestions {
			if err := suggestion.Validate(); err != nil {
				add("%s.suggestions[%d]: %v", prefix, j, err)
			}
			if len(finding.Evidence) > 0 && suggestion.Path != finding.Evidence[0].Path {
				add("%s.suggestions[%d].path %q does not match the finding evidence path %q", prefix, j, suggestion.Path, finding.Evidence[0].Path)
			}
		}
	}
	for i, finding := range r.Findings {
		validateFinding(fmt.Sprintf("findings[%d]", i), finding, true)
	}
	for i, suppressed := range r.Suppressed {
		validateFinding(fmt.Sprintf("suppressed[%d].finding", i), suppressed.Finding, false)
		if strings.TrimSpace(suppressed.Reason) == "" {
			add("suppressed[%d].reason is required", i)
		}
	}
	if stateValid && r.State == StateCompleted && verdictValid {
		if hasAttentionSeverity && r.Verdict == VerdictClean {
			add("warning or error findings cannot have verdict %q", VerdictClean)
		}
		if !hasAttentionSeverity && r.Verdict == VerdictNeedsAttention {
			add("verdict %q requires at least one warning or error finding", VerdictNeedsAttention)
		}
	}
	if !validPublicationState(r.Publication.State) {
		add("publication.state %q is not supported", r.Publication.State)
	}
	if len(r.Docstrings) > MaxDocstringSuggestions {
		add("docstrings has %d entries (limit %d)", len(r.Docstrings), MaxDocstringSuggestions)
	}
	for i, d := range r.Docstrings {
		if err := d.Validate(); err != nil {
			add("docstrings[%d]: %v", i, err)
		}
	}
	for i, u := range r.Unanchored {
		prefix := fmt.Sprintf("unanchored[%d]", i)
		if strings.TrimSpace(u.Category) == "" {
			add("%s.category is required", prefix)
		}
		if strings.TrimSpace(u.Message) == "" {
			add("%s.message is required", prefix)
		}
		if !validSeverity(u.Severity) {
			add("%s.severity %q is not supported", prefix, u.Severity)
		}
		if strings.TrimSpace(u.Reason) == "" {
			add("%s.reason is required", prefix)
		}
		if u.StartLine < 0 {
			add("%s.startLine must not be negative", prefix)
		}
		if u.EndLine < 0 {
			add("%s.endLine must not be negative", prefix)
		}
		if u.StartLine > 0 && u.EndLine > 0 && u.EndLine < u.StartLine {
			add("%s.endLine %d is before startLine %d", prefix, u.EndLine, u.StartLine)
		}
	}
	if err := ValidateMergeRisk(r.MergeRisk); err != nil {
		add("%v", err)
	}
	if len(r.PreMergeChecks) > MaxPreMergeChecks {
		add("preMergeChecks has %d entries (limit %d)", len(r.PreMergeChecks), MaxPreMergeChecks)
	}
	seenCheckIDs := make(map[string]struct{}, len(r.PreMergeChecks))
	for i, check := range r.PreMergeChecks {
		if err := ValidatePreMergeCheckResult(check); err != nil {
			add("preMergeChecks[%d]: %v", i, err)
		}
		if _, dup := seenCheckIDs[check.ID]; dup {
			add("preMergeChecks has duplicate id %q", check.ID)
		}
		seenCheckIDs[check.ID] = struct{}{}
	}
	if err := ValidateChangeStack(r.ChangeStack); err != nil {
		add("%v", err)
	}
	if err := ValidateFinishingTouches(r.FinishingTouches); err != nil {
		add("%v", err)
	}
	if r.Support != nil {
		if err := ValidateSupportSummary(*r.Support); err != nil {
			add("support: %v", err)
		}
	}

	return errors.Join(problems...)
}

// EncodeJSON validates the result and writes deterministic indented JSON with trailing newline.
func EncodeJSON(w io.Writer, r Result) error {
	if err := Validate(r); err != nil {
		return err
	}
	normalized := r
	if normalized.Findings == nil {
		normalized.Findings = []Finding{}
	}
	if normalized.Coverage.Skipped == nil {
		normalized.Coverage.Skipped = []SkippedFile{}
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(normalized)
}

func validSnapshotMode(mode snapshot.Mode) bool {
	switch mode {
	case snapshot.ModeWorkingTree, snapshot.ModeStaged, snapshot.ModeBase:
		return true
	default:
		return false
	}
}

func validState(state State) bool {
	switch state {
	case StatePending, StateCompleted, StateIncomplete, StateFailed, StateSuperseded, StateCanceled:
		return true
	default:
		return false
	}
}

// Valid reports whether the state is pending, completed, incomplete, failed, superseded, or canceled.
func (s State) Valid() bool {
	return validState(s)
}

func validVerdict(verdict Verdict) bool {
	switch verdict {
	case VerdictUnknown, VerdictClean, VerdictNeedsAttention:
		return true
	default:
		return false
	}
}

// Valid reports whether the verdict is unknown, clean, or needs_attention.
func (v Verdict) Valid() bool {
	return validVerdict(v)
}

func validSeverity(severity Severity) bool {
	switch severity {
	case SeverityInfo, SeverityWarning, SeverityError:
		return true
	default:
		return false
	}
}

// Valid reports whether the severity is info, warning, or error.
func (s Severity) Valid() bool {
	return validSeverity(s)
}

func validPublicationState(state PublicationState) bool {
	switch state {
	case PublicationNotRequested, PublicationPending, PublicationPublished, PublicationFailed, PublicationPartial:
		return true
	default:
		return false
	}
}
