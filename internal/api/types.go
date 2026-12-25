// Package api defines the DiffOtter read API contract: request/response
// types, validation, and fixtures for the authenticated, paginated,
// workspace-authorized read endpoints described in docs/ARCHITECTURE.md
// and api/openapi.yaml.
//
// These types are stdlib-only so the package compiles offline without a
// Postgres or HTTP server dependency. They are the machine contract for the
// shadow-mode read API planned for R02-01.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

// Mode is the snapshot capture mode.
type Mode string

const (
	ModeWorkingTree Mode = "working_tree"
	ModeStaged      Mode = "staged"
	ModeBase        Mode = "base"
)

// Valid reports whether m is a known snapshot mode.
func (m Mode) Valid() bool {
	switch m {
	case ModeWorkingTree, ModeStaged, ModeBase:
		return true
	}
	return false
}

// State is the durable processing state of a run.
type State string

const (
	StatePending    State = "pending"
	StateCompleted  State = "completed"
	StateIncomplete State = "incomplete"
	StateFailed     State = "failed"
	StateSuperseded State = "superseded"
	StateCanceled   State = "canceled"
)

// Valid reports whether s is a known run state.
func (s State) Valid() bool {
	switch s {
	case StatePending, StateCompleted, StateIncomplete, StateFailed, StateSuperseded, StateCanceled:
		return true
	}
	return false
}

// Verdict is the policy conclusion of a completed run.
type Verdict string

const (
	VerdictUnknown        Verdict = "unknown"
	VerdictClean          Verdict = "clean"
	VerdictNeedsAttention Verdict = "needs_attention"
)

// Valid reports whether v is a known verdict.
func (v Verdict) Valid() bool {
	switch v {
	case VerdictUnknown, VerdictClean, VerdictNeedsAttention:
		return true
	}
	return false
}

// Severity is a finding's priority.
type Severity string

const (
	SeverityInfo    Severity = "info"
	SeverityWarning Severity = "warning"
	SeverityError   Severity = "error"
)

// Valid reports whether sev is a known severity.
func (sev Severity) Valid() bool {
	switch sev {
	case SeverityInfo, SeverityWarning, SeverityError:
		return true
	}
	return false
}

// Side selects the old or new side of a snapshot for an evidence anchor.
type Side string

const (
	SideOld Side = "old"
	SideNew Side = "new"
)

// Valid reports whether side is old or new.
func (side Side) Valid() bool {
	switch side {
	case SideOld, SideNew:
		return true
	}
	return false
}

// RepositorySelection is how a GitHub App installation scopes repository access.
type RepositorySelection string

const (
	RepositorySelectionAll      RepositorySelection = "all"
	RepositorySelectionSelected RepositorySelection = "selected"
)

// Valid reports whether sel is a known repository selection.
func (sel RepositorySelection) Valid() bool {
	switch sel {
	case RepositorySelectionAll, RepositorySelectionSelected:
		return true
	}
	return false
}

// AccessState is the access state of an installation or repository.
type AccessState string

const (
	InstallationActive    AccessState = "active"
	InstallationSuspended AccessState = "suspended"
	InstallationDeleted   AccessState = "deleted"
	InstallationUnknown   AccessState = "unknown"

	RepositoryActive   AccessState = "active"
	RepositoryInactive AccessState = "inactive"
	RepositoryUnknown  AccessState = "unknown"
)

var validAccessStateStrings = []string{
	string(InstallationActive),
	string(InstallationSuspended),
	string(InstallationDeleted),
	string(RepositoryActive),
	string(RepositoryInactive),
	string(InstallationUnknown),
	string(RepositoryUnknown),
}

// Valid reports whether as is a known access state.
func (as AccessState) Valid() bool {
	s := string(as)
	for _, v := range validAccessStateStrings {
		if s == v {
			return true
		}
	}
	return false
}

// Installation is a GitHub App installation tracked by DiffOtter.
type Installation struct {
	ID                  int64               `json:"id"`
	AccountLogin        string              `json:"accountLogin"`
	AccountType         string              `json:"accountType"`
	RepositorySelection RepositorySelection `json:"repositorySelection"`
	Permissions         map[string]string   `json:"permissions"`
	AccessState         AccessState         `json:"accessState"`
	LastEventAt         *time.Time          `json:"lastEventAt,omitempty"`
	LastEventAction     string              `json:"lastEventAction,omitempty"`
	LastEventDeliveryID string              `json:"lastEventDeliveryId,omitempty"`
	LastSuccessAt       *time.Time          `json:"lastSuccessAt,omitempty"`
	LastError           string              `json:"lastError,omitempty"`
	Repositories        *RepositoryCounts   `json:"repositories"`
	Snapshots           int                 `json:"snapshots"`
	RunsPending         int                 `json:"runsPending"`
	RunsTerminal        int                 `json:"runsTerminal"`
}

// RepositoryCounts aggregates active/inactive repository counts.
type RepositoryCounts struct {
	Active   int `json:"active"`
	Inactive int `json:"inactive"`
}

// InstallationList is a page of installations.
type InstallationList struct {
	Installations []*Installation `json:"installations"`
	Count         int             `json:"count"`
}

// Repository is a forge repository tracked by DiffOtter.
type Repository struct {
	ID                   string              `json:"id"`
	WorkspaceID          string              `json:"workspaceId"`
	InstallationID       int64               `json:"installationId"`
	ProviderRepositoryID string              `json:"providerRepositoryId"`
	Owner                string              `json:"owner"`
	Name                 string              `json:"name"`
	FullName             string              `json:"fullName"`
	RepositorySelection  RepositorySelection `json:"repositorySelection"`
	AccessState          AccessState         `json:"accessState"`
	PublishEnabled       bool                `json:"publishEnabled"`
	LastEventAt          *time.Time          `json:"lastEventAt,omitempty"`
	LastEventAction      string              `json:"lastEventAction,omitempty"`
	LastEventDeliveryID  string              `json:"lastEventDeliveryId,omitempty"`
	LastSuccessAt        *time.Time          `json:"lastSuccessAt,omitempty"`
	LastError            string              `json:"lastError,omitempty"`
	CreatedAt            time.Time           `json:"createdAt"`
}

// RepositoryPage is a page of repositories.
type RepositoryPage struct {
	Repositories []*Repository `json:"repositories"`
	Count        int           `json:"count"`
	NextCursor   string        `json:"nextCursor,omitempty"`
}

// IssueRef holds authorized, bounded same-repo issue metadata linked from a PR.
type IssueRef struct {
	Number      int      `json:"number"`
	Title       string   `json:"title"`
	State       string   `json:"state"`
	HTMLURL     string   `json:"htmlUrl,omitempty"`
	Labels      []string `json:"labels,omitempty"`
	BodyExcerpt string   `json:"bodyExcerpt,omitempty"`
}

// Snapshot is an immutable capture of one diff scope.
type Snapshot struct {
	ID                string      `json:"id"`
	RepositoryID      string      `json:"repositoryId"`
	PullRequestNumber int64       `json:"pullRequestNumber"`
	PRTitle           string      `json:"prTitle,omitempty"`
	PRAuthor          string      `json:"prAuthor,omitempty"`
	PRURL             string      `json:"prUrl,omitempty"`
	BaseRef           string      `json:"baseRef,omitempty"`
	HeadRef           string      `json:"headRef,omitempty"`
	IssueContext      []IssueRef  `json:"issueContext,omitempty"`
	Mode              Mode        `json:"mode"`
	Base              string      `json:"base"`
	Head              string      `json:"head"`
	PatchDigest       string      `json:"patchDigest"`
	Complete          bool        `json:"complete"`
	IncompleteReasons []string    `json:"incompleteReasons,omitempty"`
	CreatedAt         time.Time   `json:"createdAt"`
	LatestRun         *RunSummary `json:"latestRun,omitempty"`
}

// SnapshotPage is a page of snapshots.
type SnapshotPage struct {
	Snapshots  []*Snapshot `json:"snapshots"`
	Count      int         `json:"count"`
	NextCursor string      `json:"nextCursor,omitempty"`
}

// RunSummary is a compact run reference embedded in snapshot/pull views.
type RunSummary struct {
	ID        string    `json:"id"`
	State     State     `json:"state"`
	Verdict   Verdict   `json:"verdict"`
	CreatedAt time.Time `json:"createdAt"`
}

// Run is one review execution attached to a snapshot.
type Run struct {
	ID                string                       `json:"id"`
	SnapshotID        string                       `json:"snapshotId"`
	PolicyRevision    string                       `json:"policyRevision"`
	PolicySource      string                       `json:"policySource,omitempty"`
	State             State                        `json:"state"`
	Verdict           Verdict                      `json:"verdict"`
	Coverage          *Coverage                    `json:"coverage,omitempty"`
	IncompleteReasons []string                     `json:"incompleteReasons,omitempty"`
	Unanchored        []review.UnanchoredFinding   `json:"unanchored,omitempty"`
	Docstrings        []review.DocstringSuggestion `json:"docstrings,omitempty"`
	// MergeRisk is the additive deterministic merge-risk rating persisted
	// for the run. Nil for runs stored before migration 0024.
	MergeRisk *review.MergeRisk `json:"mergeRisk,omitempty"`
	// PreMergeChecks carries the evaluated configured pre-merge checks with
	// any durable ignore information merged in.
	PreMergeChecks []PreMergeCheckResult `json:"preMergeChecks,omitempty"`
	// FinishingTouches carries the opt-in named finishing-touch recipe
	// results (deterministic reviewable patches or supervised agent prompts).
	// Empty when the policy section is absent or disabled; recipes are data
	// for human approval only and are never applied automatically.
	FinishingTouches []review.FinishingTouchRecipe `json:"finishingTouches,omitempty"`
	Usage            *RunUsage                     `json:"usage,omitempty"`
	CreatedAt        time.Time                     `json:"createdAt"`
	CompletedAt      *time.Time                    `json:"completedAt,omitempty"`
	FindingsCount    int                           `json:"findingsCount"`
	SuppressedCount  int                           `json:"suppressedCount"`
}

// RunUsage records provider usage and cost for a run. Unknown values are
// explicit rather than zero; Basis distinguishes a deterministic local run
// from a provider run.
type RunUsage struct {
	Provider          string  `json:"provider,omitempty"`
	InputTokens       int64   `json:"inputTokens"`
	OutputTokens      int64   `json:"outputTokens"`
	UsageKnown        bool    `json:"usageKnown"`
	UnknownReason     string  `json:"unknownReason,omitempty"`
	CostKnown         bool    `json:"costKnown"`
	CostUSD           float64 `json:"costUsd,omitempty"`
	UnknownCostReason string  `json:"unknownCostReason,omitempty"`
	Basis             string  `json:"basis"`
}

// RunPage is a page of runs.
type RunPage struct {
	Runs       []*Run `json:"runs"`
	Count      int    `json:"count"`
	NextCursor string `json:"nextCursor,omitempty"`
}

// PreMergeCheckResult is one evaluated pre-merge check on the API wire,
// with any durable ignore information merged in. An ignored check keeps its
// original status; it is never converted to pass.
type PreMergeCheckResult struct {
	ID       string               `json:"id"`
	Title    string               `json:"title"`
	Kind     string               `json:"kind"`
	Mode     string               `json:"mode"`
	Status   string               `json:"status"`
	Detail   string               `json:"detail"`
	Evidence []string             `json:"evidence,omitempty"`
	Ignored  *PreMergeCheckIgnore `json:"ignored,omitempty"`
}

// PreMergeCheckIgnore is the durable human ignore recorded for one check
// result, with the verified actor that recorded it.
type PreMergeCheckIgnore struct {
	Reason    string    `json:"reason"`
	Actor     string    `json:"actor"`
	ActorID   string    `json:"actorId,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// ChecksRerunRequest is the optional body for the check rerun endpoint.
// PolicyJson optionally supplies a validated policy document whose
// preMergeChecks section configures the recomputed checks; when absent no
// checks are configured.
type ChecksRerunRequest struct {
	PolicyJson string `json:"policyJson,omitempty"`
}

// ChecksRerunResponse returns the updated run with its recomputed
// deterministic merge risk and pre-merge checks.
type ChecksRerunResponse struct {
	Run            *Run                  `json:"run"`
	MergeRisk      *review.MergeRisk     `json:"mergeRisk,omitempty"`
	PreMergeChecks []PreMergeCheckResult `json:"preMergeChecks,omitempty"`
}

// CheckIgnoreRequest is the body for the check ignore endpoint. Reason is
// required and bounded; the actor always comes from the verified auth
// context, never this body.
type CheckIgnoreRequest struct {
	Reason string `json:"reason"`
}

// CheckIgnoreResponse returns the ignored check and the full updated check
// list with ignore information merged in.
type CheckIgnoreResponse struct {
	Check          *PreMergeCheckResult  `json:"check,omitempty"`
	PreMergeChecks []PreMergeCheckResult `json:"preMergeChecks"`
}

// AskHistoryEntry is one prior question turn echoed by the caller. It is
// bounded and validated but never executed or interpreted.
type AskHistoryEntry struct {
	Question string `json:"question"`
	Status   string `json:"status,omitempty"`
}

// AskRequest is the body for the grounded review Q&A endpoint. Question is
// required and bounded; history is optional and bounded; the expected* fields
// pin the exact reviewed SHA and refuse stale mismatches; provider asks for
// an explicitly configured provider answer and is refused
// provider_not_configured when none is configured.
type AskRequest struct {
	Question           string            `json:"question"`
	History            []AskHistoryEntry `json:"history,omitempty"`
	ExpectedHead       string            `json:"expectedHead,omitempty"`
	ExpectedBase       string            `json:"expectedBase,omitempty"`
	ExpectedSnapshotID string            `json:"expectedSnapshotId,omitempty"`
	Provider           bool              `json:"provider,omitempty"`
}

// AskCitation is one structured reference to the stored evidence behind an
// answer. Consumers render citations as plain data.
type AskCitation struct {
	Kind       string `json:"kind"`
	Path       string `json:"path,omitempty"`
	Side       string `json:"side,omitempty"`
	StartLine  int    `json:"startLine,omitempty"`
	EndLine    int    `json:"endLine,omitempty"`
	FindingID  string `json:"findingId,omitempty"`
	RunID      string `json:"runId,omitempty"`
	SnapshotID string `json:"snapshotId,omitempty"`
	CheckID    string `json:"checkId,omitempty"`
	RecipeID   string `json:"recipeId,omitempty"`
	Label      string `json:"label,omitempty"`
}

// AskResponse is one deterministic grounded answer or explicit refusal for
// the exact reviewed head. Status is answered|refused; a refusal carries
// refusalReason and never fabricates data. Stale-head refusals omit the
// identity fields so they leak nothing about the stored review.
type AskResponse struct {
	Status        string        `json:"status"`
	RefusalReason string        `json:"refusalReason,omitempty"`
	Answer        string        `json:"answer,omitempty"`
	Citations     []AskCitation `json:"citations,omitempty"`
	Topics        []string      `json:"topics,omitempty"`
	RunID         string        `json:"runId,omitempty"`
	SnapshotID    string        `json:"snapshotId,omitempty"`
	HeadSHA       string        `json:"headSha,omitempty"`
	BaseSHA       string        `json:"baseSha,omitempty"`
}

// Coverage accounts for every file seen in a snapshot.
type Coverage struct {
	FilesSeen     int                 `json:"filesSeen"`
	FilesAnalyzed int                 `json:"filesAnalyzed"`
	Skipped       []SkippedFile       `json:"skipped,omitempty"`
	RelatedFiles  []RelatedFileRecord `json:"relatedFiles,omitempty"`
}

// SkippedFile names a file that was seen but not analyzed.
type SkippedFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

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

// Evidence anchors a finding to an inclusive 1-based line range on one side.
type Evidence struct {
	Path      string `json:"path"`
	Side      Side   `json:"side"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
}

// Suggestion is one deterministic, line-anchored fix suggestion attached to a
// finding. It is data for a human to copy and apply manually; the API never
// applies, commits, or pushes it. Diff is a single unified diff hunk with
// ---/+++ headers that transforms the captured head file inside the visible
// changed-line range of the reviewed patch.
type Suggestion struct {
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	Path      string `json:"path"`
	Side      Side   `json:"side"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Diff      string `json:"diff"`
}

// Finding is one annotated review observation.
type Finding struct {
	ID              string       `json:"id"`
	RunID           string       `json:"runId"`
	Severity        Severity     `json:"severity"`
	Category        string       `json:"category"`
	Message         string       `json:"message"`
	Evidence        []Evidence   `json:"evidence"`
	Suggestions     []Suggestion `json:"suggestions,omitempty"`
	Suppressed      bool         `json:"suppressed"`
	Disposition     string       `json:"disposition,omitempty"`
	DispositionNote string       `json:"dispositionNote,omitempty"`
	DispositionBy   string       `json:"dispositionBy,omitempty"`
	DispositionAt   *time.Time   `json:"dispositionAt,omitempty"`
	Version         int          `json:"version,omitempty"`
	CreatedAt       time.Time    `json:"createdAt"`
}

// FindingAudit is one immutable disposition transition record.
type FindingAudit struct {
	ID                  string    `json:"id"`
	FindingID           string    `json:"findingId"`
	Actor               string    `json:"actor"`
	Verified            bool      `json:"verified"`
	PreviousDisposition string    `json:"previousDisposition"`
	NewDisposition      string    `json:"newDisposition"`
	Note                string    `json:"note,omitempty"`
	CreatedAt           time.Time `json:"createdAt"`
}

// FindingAuditList is a list of audit history records for a finding.
type FindingAuditList struct {
	Audits []*FindingAudit `json:"audits"`
	Count  int             `json:"count"`
}

// FileReview tracks human review progress for one file in a snapshot.
type FileReview struct {
	ID            string    `json:"id"`
	SnapshotID    string    `json:"snapshotId"`
	Path          string    `json:"path"`
	ContentDigest string    `json:"contentDigest,omitempty"`
	Reviewed      bool      `json:"reviewed"`
	Reviewer      string    `json:"reviewer"`
	Verified      bool      `json:"verified"`
	ReviewedAt    time.Time `json:"reviewedAt"`
}

// FileReviewList holds file review records for a snapshot.
type FileReviewList struct {
	FileReviews []*FileReview `json:"fileReviews"`
	Count       int           `json:"count"`
}

// ReviewNote is an inline human comment anchored to a diff line range.
type ReviewNote struct {
	ID         string    `json:"id"`
	SnapshotID string    `json:"snapshotId"`
	Path       string    `json:"path"`
	Side       Side      `json:"side"`
	StartLine  int       `json:"startLine"`
	EndLine    int       `json:"endLine"`
	Author     string    `json:"author"`
	Verified   bool      `json:"verified"`
	Body       string    `json:"body"`
	Resolved   bool      `json:"resolved"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// ReviewNoteList holds review notes for a snapshot.
type ReviewNoteList struct {
	Notes []*ReviewNote `json:"notes"`
	Count int           `json:"count"`
}

// MeResponse reports the authenticated caller's verified identity and highest
// granted capability.
type MeResponse struct {
	Name       string `json:"name"`
	Capability string `json:"capability"`
	Operator   bool   `json:"operator"`
	TeamMode   bool   `json:"teamMode"`
}

// PublishIntent records a previewed or requested external GitHub publication.
type PublishIntent struct {
	ID          string    `json:"id"`
	RunID       string    `json:"runId"`
	SnapshotID  string    `json:"snapshotId"`
	HeadSHA     string    `json:"headSha"`
	Mode        string    `json:"mode"`
	State       string    `json:"state"`
	SummaryBody string    `json:"summaryBody"`
	InlineCount int       `json:"inlineCount"`
	Actor       string    `json:"actor"`
	Verified    bool      `json:"verified"`
	ExternalID  string    `json:"externalId,omitempty"`
	ExternalURL string    `json:"externalUrl,omitempty"`
	Reconciled  bool      `json:"reconciled,omitempty"`
	LastError   string    `json:"lastError,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// PublishIntentList holds publish intents for a run.
type PublishIntentList struct {
	Intents []*PublishIntent `json:"intents"`
	Count   int              `json:"count"`
}

// DiffLine is one line in a parsed diff hunk.
type DiffLine struct {
	Kind    string `json:"kind"`
	OldLine int    `json:"oldLine,omitempty"`
	NewLine int    `json:"newLine,omitempty"`
	Text    string `json:"text"`
}

// DiffHunk is one parsed hunk inside a diff file.
type DiffHunk struct {
	Header   string     `json:"header,omitempty"`
	OldStart int        `json:"oldStart"`
	OldCount int        `json:"oldCount"`
	NewStart int        `json:"newStart"`
	NewCount int        `json:"newCount"`
	Lines    []DiffLine `json:"lines"`
}

// DiffFile is one file in a parsed snapshot diff.
type DiffFile struct {
	Path          string     `json:"path"`
	OldPath       string     `json:"oldPath,omitempty"`
	Status        string     `json:"status"`
	Binary        bool       `json:"binary"`
	Added         int        `json:"added"`
	Deleted       int        `json:"deleted"`
	ContentDigest string     `json:"contentDigest,omitempty"`
	Hunks         []DiffHunk `json:"hunks"`
}

// RibbonFile is a compact per-file summary used by the Inbox river ribbon.
type RibbonFile struct {
	Path          string `json:"path"`
	Status        string `json:"status"`
	Binary        bool   `json:"binary"`
	Added         int    `json:"added"`
	Deleted       int    `json:"deleted"`
	Reviewed      bool   `json:"reviewed"`
	FindingsCount int    `json:"findingsCount"`
	WorstSeverity string `json:"worstSeverity,omitempty"`
}

// RevisionRibbon carries lightweight per-file status for instant Inbox rendering.
type RevisionRibbon struct {
	Files             []RibbonFile `json:"files"`
	OpenFindingsCount int          `json:"openFindingsCount"`
	ReviewedCount     int          `json:"reviewedCount"`
}

// DeliveryInfo is a redacted webhook delivery row (never includes raw payload body).
type DeliveryInfo struct {
	ID         string     `json:"id"`
	Event      string     `json:"event"`
	DeliveryID string     `json:"deliveryId"`
	WorkState  string     `json:"workState"`
	Attempts   int        `json:"attempts"`
	LastError  string     `json:"lastError,omitempty"`
	ClaimedAt  *time.Time `json:"claimedAt,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
}

// DeliveryList holds redacted webhook deliveries.
type DeliveryList struct {
	Deliveries []*DeliveryInfo `json:"deliveries"`
	Count      int             `json:"count"`
}

// PublishRunRequest requests a gated live GitHub publication bound to headSha.
type PublishRunRequest struct {
	Mode           string `json:"mode"` // advisory_check or review_comment
	ConfirmHeadSHA string `json:"confirmHeadSha"`
	Actor          string `json:"actor,omitempty"`
	PolicyJSON     string `json:"policyJson,omitempty"`
}

// RepositoryUpdateRequest toggles repository-level publishing opt-in.
type RepositoryUpdateRequest struct {
	PublishEnabled bool `json:"publishEnabled"`
}

// SnapshotDiff is the parsed diff view for GET /v1/snapshots/{snapshotId}/diff.
type SnapshotDiff struct {
	SnapshotID        string     `json:"snapshotId"`
	Base              string     `json:"base"`
	Head              string     `json:"head"`
	PatchDigest       string     `json:"patchDigest"`
	PatchBytes        int        `json:"patchBytes"`
	Complete          bool       `json:"complete"`
	IncompleteReasons []string   `json:"incompleteReasons,omitempty"`
	Files             []DiffFile `json:"files"`
}

// AnalyzerInfo describes one built-in DiffOtter deterministic analyzer.
type AnalyzerInfo struct {
	ID          string   `json:"id"`
	Category    string   `json:"category"`
	Severity    Severity `json:"severity"`
	Scope       string   `json:"scope"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
}

// PriorReviewedFile reports a file already marked reviewed on an earlier snapshot of the same PR.
type PriorReviewedFile struct {
	Path            string    `json:"path"`
	PriorSnapshotID string    `json:"priorSnapshotId"`
	SameDigest      bool      `json:"sameDigest"`
	Reviewer        string    `json:"reviewer"`
	ReviewedAt      time.Time `json:"reviewedAt"`
}

// SnapshotSummaryResponse extends the deterministic engine summary with cross-revision continuity.
type SnapshotSummaryResponse struct {
	SnapshotID         string              `json:"snapshotId"`
	RiskLevel          string              `json:"riskLevel"`
	RiskScore          int                 `json:"riskScore"`
	RiskSignals        []RiskSignalDTO     `json:"riskSignals"`
	Subsystems         []SubsystemGroupDTO `json:"subsystems"`
	TestFilesChanged   int                 `json:"testFilesChanged"`
	CodeFilesChanged   int                 `json:"codeFilesChanged"`
	TotalAdded         int                 `json:"totalAdded"`
	TotalDeleted       int                 `json:"totalDeleted"`
	Walkthrough        []string            `json:"walkthrough"`
	PriorReviewedFiles []PriorReviewedFile `json:"priorReviewedFiles"`
	// MergeRisk is the latest stored run's deterministic merge-risk rating
	// when present, otherwise the deterministic default derived from the
	// snapshot and findings. Never fabricated.
	MergeRisk *review.MergeRisk `json:"mergeRisk,omitempty"`
	// PreMergeChecks carries the latest stored run's evaluated checks with
	// ignore information merged in.
	PreMergeChecks []PreMergeCheckResult `json:"preMergeChecks,omitempty"`
	// ChangeStack is the additive deterministic change-stack and impact
	// view computed by the shared engine function from the stored snapshot
	// and findings. Direct dependents are not_analysed because a stored
	// snapshot carries no local checkout root. Never fabricated.
	ChangeStack *review.ChangeStack `json:"changeStack,omitempty"`
}

// SnapshotSinceResponse describes what changed between a stored snapshot and
// the previous stored snapshot for the same pull request.
type SnapshotSinceResponse struct {
	SnapshotID         string            `json:"snapshotId"`
	RepositoryID       string            `json:"repositoryId"`
	PullRequestNumber  int64             `json:"pullRequestNumber"`
	PreviousSnapshotID string            `json:"previousSnapshotId,omitempty"`
	PreviousHead       string            `json:"previousHead,omitempty"`
	CurrentHead        string            `json:"currentHead,omitempty"`
	Available          bool              `json:"available"`
	Reason             string            `json:"reason,omitempty"`
	Files              []SinceFileChange `json:"files"`
	FilesTotal         int               `json:"filesTotal"`
	FilesTruncated     bool              `json:"filesTruncated,omitempty"`
	Counts             SinceCounts       `json:"counts"`
	Findings           SinceFindings     `json:"findings"`
}

// SinceFileChange compares one file between the current and previous snapshot.
type SinceFileChange struct {
	Path            string `json:"path"`
	Change          string `json:"change"`
	Added           int    `json:"added"`
	Deleted         int    `json:"deleted"`
	PreviousAdded   int    `json:"previousAdded"`
	PreviousDeleted int    `json:"previousDeleted"`
	AddedDelta      int    `json:"addedDelta"`
	DeletedDelta    int    `json:"deletedDelta"`
}

// SinceCounts summarizes the file comparison.
type SinceCounts struct {
	FilesAdded       int `json:"filesAdded"`
	FilesRemoved     int `json:"filesRemoved"`
	FilesChanged     int `json:"filesChanged"`
	FilesSame        int `json:"filesSame"`
	LinesAdded       int `json:"linesAdded"`
	LinesDeleted     int `json:"linesDeleted"`
	AddedLineDelta   int `json:"addedLineDelta"`
	DeletedLineDelta int `json:"deletedLineDelta"`
}

// SinceFindings compares active findings from the latest stored runs.
type SinceFindings struct {
	Available      bool           `json:"available"`
	Reason         string         `json:"reason,omitempty"`
	PreviousRunID  string         `json:"previousRunId,omitempty"`
	CurrentRunID   string         `json:"currentRunId,omitempty"`
	Added          []SinceFinding `json:"added"`
	Removed        []SinceFinding `json:"removed"`
	AddedCount     int            `json:"addedCount"`
	RemovedCount   int            `json:"removedCount"`
	UnchangedCount int            `json:"unchangedCount"`
	Truncated      bool           `json:"truncated,omitempty"`
}

// SinceFinding is one added or removed finding between the two snapshots.
type SinceFinding struct {
	Severity string     `json:"severity"`
	Category string     `json:"category"`
	Message  string     `json:"message"`
	Evidence []Evidence `json:"evidence"`
}

type RiskSignalDTO struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
}

type SubsystemGroupDTO struct {
	Name         string   `json:"name"`
	Files        []string `json:"files"`
	Added        int      `json:"added"`
	Deleted      int      `json:"deleted"`
	FindingCount int      `json:"findingCount"`
}

// NamedCount is a generic histogram entry returned by workspace digest aggregations.
type NamedCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// DigestCoverage summarizes run coverage in the digest range.
type DigestCoverage struct {
	FilesSeen       int `json:"filesSeen"`
	FilesAnalyzed   int `json:"filesAnalyzed"`
	SkippedFiles    int `json:"skippedFiles"`
	UnavailableRuns int `json:"unavailableRuns"`
}

// DigestTrendPoint aggregates one UTC day of runs, findings, dispositions,
// coverage and skipped files. No per-person identifiers are exposed.
type DigestTrendPoint struct {
	Day                     string `json:"day"`
	Runs                    int    `json:"runs"`
	Clean                   int    `json:"clean"`
	NeedsAttention          int    `json:"needsAttention"`
	UnknownVerdict          int    `json:"unknownVerdict"`
	Findings                int    `json:"findings"`
	Suppressed              int    `json:"suppressed"`
	Open                    int    `json:"open"`
	Accepted                int    `json:"accepted"`
	Dismissed               int    `json:"dismissed"`
	Resolved                int    `json:"resolved"`
	FilesSeen               int    `json:"filesSeen"`
	FilesAnalyzed           int    `json:"filesAnalyzed"`
	SkippedFiles            int    `json:"skippedFiles"`
	CoverageUnavailableRuns int    `json:"coverageUnavailableRuns"`
}

// WorkspaceDigest aggregates live review health across one workspace.
type WorkspaceDigest struct {
	Workspace            string             `json:"workspace"`
	GeneratedAt          time.Time          `json:"generatedAt"`
	From                 string             `json:"from,omitempty"`
	To                   string             `json:"to,omitempty"`
	TotalRepositories    int                `json:"totalRepositories"`
	TotalSnapshots       int                `json:"totalSnapshots"`
	TotalRuns            int                `json:"totalRuns"`
	TotalFindings        int                `json:"totalFindings"`
	SuppressedFindings   int                `json:"suppressedFindings"`
	OpenFindings         int                `json:"openFindings"`
	AcceptedFindings     int                `json:"acceptedFindings"`
	DismissedFindings    int                `json:"dismissedFindings"`
	ResolvedFindings     int                `json:"resolvedFindings"`
	AcceptanceRate       *float64           `json:"acceptanceRate,omitempty"`
	LearnedRulesProposed int                `json:"learnedRulesProposed"`
	LearnedRulesApproved int                `json:"learnedRulesApproved"`
	VerdictBreakdown     []NamedCount       `json:"verdictBreakdown"`
	StateBreakdown       []NamedCount       `json:"stateBreakdown"`
	TopCategories        []NamedCount       `json:"topCategories"`
	Coverage             DigestCoverage     `json:"coverage"`
	Trends               []DigestTrendPoint `json:"trends"`
	MarkdownSummary      string             `json:"markdownSummary"`
}

// PostureTopEntry is one bounded top-N row in the security posture response.
type PostureTopEntry struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// SecurityPostureResponse is the workspace/repository security posture
// dashboard payload. No per-person fields exist anywhere in this structure.
// Unscanned or incomplete scope is explicit, never presented as healthy.
type SecurityPostureResponse struct {
	Workspace         string    `json:"workspace"`
	Repository        string    `json:"repository,omitempty"`
	GeneratedAt       time.Time `json:"generatedAt"`
	From              string    `json:"from,omitempty"`
	To                string    `json:"to,omitempty"`
	TotalRepositories int       `json:"totalRepositories"`

	// Severity distribution over effective active findings.
	SeverityError   int `json:"severityError"`
	SeverityWarning int `json:"severityWarning"`
	SeverityInfo    int `json:"severityInfo"`

	// Suppressed findings and disposition counts (separate from active).
	SuppressedFindings int `json:"suppressedFindings"`
	OpenFindings       int `json:"openFindings"`
	AcceptedFindings   int `json:"acceptedFindings"`
	DismissedFindings  int `json:"dismissedFindings"`
	ResolvedFindings   int `json:"resolvedFindings"`

	// Run state and verdict distinction.
	RunsTotal             int `json:"runsTotal"`
	RunsCompleted         int `json:"runsCompleted"`
	RunsIncomplete        int `json:"runsIncomplete"`
	RunsFailed            int `json:"runsFailed"`
	RunsPending           int `json:"runsPending"`
	RunsOther             int `json:"runsOther"`
	VerdictClean          int `json:"verdictClean"`
	VerdictNeedsAttention int `json:"verdictNeedsAttention"`
	VerdictUnknown        int `json:"verdictUnknown"`

	// Scan coverage. Unscanned snapshots are explicit, never healthy.
	SnapshotsTotal      int    `json:"snapshotsTotal"`
	SnapshotsScanned    int    `json:"snapshotsScanned"`
	SnapshotsUnscanned  int    `json:"snapshotsUnscanned"`
	FilesSeen           int    `json:"filesSeen"`
	FilesAnalyzed       int    `json:"filesAnalyzed"`
	FilesSkipped        int    `json:"filesSkipped"`
	RunsWithoutCoverage int    `json:"runsWithoutCoverage"`
	UnanchoredResults   int    `json:"unanchoredResults"`
	CoverageState       string `json:"coverageState"`

	// Top rules and top files (bounded, deterministic).
	TopRules []PostureTopEntry `json:"topRules"`
	TopFiles []PostureTopEntry `json:"topFiles"`

	// Aging of open findings relative to AgingReference.
	AgingReference string `json:"agingReference"`
	Aging0To7Days  int    `json:"aging0To7Days"`
	Aging8To30Days int    `json:"aging8To30Days"`
	Aging31Plus    int    `json:"aging31PlusDays"`
	AgingUnknown   int    `json:"agingUnknown"`

	// Dependency/SBOM input summary.
	DependencyInputs int    `json:"dependencyInputs"`
	SarifInputs      int    `json:"sarifInputs"`
	SbomStatus       string `json:"sbomStatus"`

	// IsEmpty is true when the scope has no runs and no snapshots in range.
	IsEmpty bool `json:"isEmpty"`
}

// LearnedRule is an opt-in suppression proposal retaining provenance and approval actor.
type LearnedRule struct {
	ID              string    `json:"id"`
	WorkspaceID     string    `json:"workspaceId"`
	RepositoryID    string    `json:"repositoryId,omitempty"`
	Category        string    `json:"category"`
	PathPattern     string    `json:"pathPattern,omitempty"`
	Reason          string    `json:"reason"`
	Status          string    `json:"status"`
	SourceFindingID string    `json:"sourceFindingId,omitempty"`
	ProposedBy      string    `json:"proposedBy"`
	ReviewedBy      string    `json:"reviewedBy,omitempty"`
	Verified        bool      `json:"verified"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// LearnedRuleList holds learned rule records for a workspace.
type LearnedRuleList struct {
	Rules []*LearnedRule `json:"rules"`
	Count int            `json:"count"`
}

// PolicyLayerInput submits one named policy layer JSON document for hierarchy explanation.
type PolicyLayerInput struct {
	Scope      string `json:"scope"`
	Source     string `json:"source"`
	PolicyJSON string `json:"policyJson"`
}

// PolicyExplainRequest submits ordered policy layers (lowest to highest precedence).
type PolicyExplainRequest struct {
	Layers []PolicyLayerInput `json:"layers"`
}

// PolicyExplainResponse returns the merged effective policy and per-rule provenance.
type PolicyExplainResponse struct {
	Valid                 bool                    `json:"valid"`
	EffectiveRevision     string                  `json:"effectiveRevision,omitempty"`
	Profile               string                  `json:"profile"`
	ProfileSource         string                  `json:"profileSource"`
	FailOn                string                  `json:"failOn"`
	FailOnSource          string                  `json:"failOnSource"`
	MinSeverity           string                  `json:"minSeverity"`
	MinSeveritySource     string                  `json:"minSeveritySource"`
	Layers                []PolicyLayerSummaryDTO `json:"layers"`
	EffectiveSuppressions []PolicyRuleProvDTO     `json:"effectiveSuppressions"`
	Errors                []string                `json:"errors"`
}

type PolicyLayerSummaryDTO struct {
	Scope            string `json:"scope"`
	Source           string `json:"source"`
	Profile          string `json:"profile,omitempty"`
	FailOn           string `json:"failOn,omitempty"`
	MinSeverity      string `json:"minSeverity,omitempty"`
	SuppressionCount int    `json:"suppressionCount"`
	Revision         string `json:"revision"`
}

type PolicyRuleProvDTO struct {
	Category string `json:"category"`
	Path     string `json:"path,omitempty"`
	Reason   string `json:"reason"`
	Scope    string `json:"scope"`
	Source   string `json:"source"`
}

// PilotLedgerInput submits one raw JSONL ledger document to POST /v1/pilot/compare.
type PilotLedgerInput struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// PilotCompareRequest submits one or more JSONL ledgers for comparison.
type PilotCompareRequest struct {
	Ledgers []PilotLedgerInput `json:"ledgers"`
}

// LocalRefreshRequest optionally changes the capture mode when refreshing a local repo.
type LocalRefreshRequest struct {
	Mode    string `json:"mode,omitempty"`
	BaseRef string `json:"baseRef,omitempty"`
}

// LocalRefreshResponse reports the updated snapshot/run IDs after re-capturing a local repo.
type LocalRefreshResponse struct {
	SnapshotID  string `json:"snapshotId"`
	RunID       string `json:"runId"`
	PatchDigest string `json:"patchDigest"`
	Complete    bool   `json:"complete"`
	Mode        string `json:"mode,omitempty"`
	BaseRef     string `json:"baseRef,omitempty"`
}

// PatchReviewRequest submits a raw unified diff (and optional policy JSON) for stateless analysis.
type PatchReviewRequest struct {
	Patch      string `json:"patch"`
	PolicyJSON string `json:"policyJson,omitempty"`
}

// PatchReviewResponse returns parsed diff, risk walkthrough, v1 review result, SARIF, Markdown, and Agent prompt.
type PatchReviewResponse struct {
	Diff       SnapshotDiff            `json:"diff"`
	Summary    SnapshotSummaryResponse `json:"summary"`
	Result     review.Result           `json:"result"`
	SARIF      string                  `json:"sarif"`
	Markdown   string                  `json:"markdown"`
	Prompt     string                  `json:"prompt,omitempty"`
	AnalysisMs *float64                `json:"analysisMs,omitempty"`
}

// EgressSwitch describes one opt-in outbound connection switch without
// exposing secrets, tokens, or configured endpoint URLs.
type EgressSwitch struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Category string `json:"category"`
	Active   bool   `json:"active"`
	EnvHint  string `json:"envHint"`
}

// SovereigntyReport summarizes live air-gap, storage, authentication, and
// dependency posture for operators and reviewers.
type SovereigntyReport struct {
	AirGapped               bool           `json:"airGapped"`
	ActiveEgressCount       int            `json:"activeEgressCount"`
	StorageMode             string         `json:"storageMode"`
	AuthMode                string         `json:"authMode"`
	PublishingEnabled       bool           `json:"publishingEnabled"`
	AutoPublishMode         string         `json:"autoPublishMode"`
	BuiltinAnalyzers        int            `json:"builtinAnalyzers"`
	FrontendExternalOrigins int            `json:"frontendExternalOrigins"`
	GoDirectDependencies    int            `json:"goDirectDependencies"`
	EgressSwitches          []EgressSwitch `json:"egressSwitches"`
}

// AnalyzerList holds built-in analyzers.
type AnalyzerList struct {
	Analyzers []AnalyzerInfo `json:"analyzers"`
	Count     int            `json:"count"`
}

// PolicyValidateRequest validates a policy JSON document and optionally tests a finding match.
type PolicyValidateRequest struct {
	PolicyJSON   string `json:"policyJson"`
	TestCategory string `json:"testCategory,omitempty"`
	TestPath     string `json:"testPath,omitempty"`
}

// PolicyRuleInfo summarizes one validated suppression rule.
type PolicyRuleInfo struct {
	Category string `json:"category"`
	Path     string `json:"path,omitempty"`
	Reason   string `json:"reason"`
}

// PolicyMatchResult reports whether a test finding matches a suppression rule.
type PolicyMatchResult struct {
	Matched  bool   `json:"matched"`
	Category string `json:"category"`
	Path     string `json:"path,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// PolicyValidateResponse is returned by POST /v1/policy/validate.
type PolicyValidateResponse struct {
	Valid             bool               `json:"valid"`
	PolicyRevision    string             `json:"policyRevision,omitempty"`
	Profile           string             `json:"profile"`
	ProfileSource     string             `json:"profileSource"`
	FailOn            string             `json:"failOn"`
	FailOnSource      string             `json:"failOnSource"`
	MinSeverity       string             `json:"minSeverity"`
	MinSeveritySource string             `json:"minSeveritySource"`
	Suppressions      []PolicyRuleInfo   `json:"suppressions"`
	Errors            []string           `json:"errors"`
	Match             *PolicyMatchResult `json:"match,omitempty"`
}

// PolicySuggestionSetting is one suggested policy setting with its source,
// explanation, and merge status against the existing policy.
type PolicySuggestionSetting struct {
	Setting       string `json:"setting"`
	Value         string `json:"value"`
	Status        string `json:"status"`
	ExistingValue string `json:"existingValue,omitempty"`
	Source        string `json:"source"`
	Explanation   string `json:"explanation"`
}

// PolicyGuidelineFile describes one detected guideline file. Content is
// never echoed: only path, size, status, refusal reason, and digest.
type PolicyGuidelineFile struct {
	Path   string `json:"path"`
	Bytes  int    `json:"bytes"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	Digest string `json:"digest,omitempty"`
}

// PolicyLanguageShare counts files per detected language.
type PolicyLanguageShare struct {
	Language string `json:"language"`
	Files    int    `json:"files"`
}

// PolicySuggestionsResponse is the read-only suggestion preview returned by
// GET /v1/policy/suggestions. It is only served in local mode to loopback
// callers; other modes receive a 409 problem.
type PolicySuggestionsResponse struct {
	Available                  bool                      `json:"available"`
	UnavailableReason          string                    `json:"unavailableReason,omitempty"`
	SuggestedProfile           string                    `json:"suggestedProfile"`
	ProfileReason              string                    `json:"profileReason"`
	Settings                   []PolicySuggestionSetting `json:"settings"`
	Languages                  []PolicyLanguageShare     `json:"languages"`
	HasTests                   bool                      `json:"hasTests"`
	HasCI                      bool                      `json:"hasCI"`
	TestFrameworks             []string                  `json:"testFrameworks"`
	CISystems                  []string                  `json:"ciSystems"`
	GuidelineFiles             []PolicyGuidelineFile     `json:"guidelineFiles"`
	GuidelineFilesSkipped      int                       `json:"guidelineFilesSkipped"`
	ScanTruncated              bool                      `json:"scanTruncated"`
	ExistingPolicyPath         string                    `json:"existingPolicyPath,omitempty"`
	ExistingPolicyError        string                    `json:"existingPolicyError,omitempty"`
	MergedPolicyJSON           string                    `json:"mergedPolicyJson,omitempty"`
	NoOp                       bool                      `json:"noOp"`
	EffectiveProfile           string                    `json:"effectiveProfile"`
	EffectiveProfileSource     string                    `json:"effectiveProfileSource"`
	EffectiveFailOn            string                    `json:"effectiveFailOn"`
	EffectiveFailOnSource      string                    `json:"effectiveFailOnSource"`
	EffectiveMinSeverity       string                    `json:"effectiveMinSeverity"`
	EffectiveMinSeveritySource string                    `json:"effectiveMinSeveritySource"`
	Layers                     []PolicyLayerSummaryDTO   `json:"layers"`
}

// PolicySuggestionsApplyRequest confirms an apply of the suggestion preview.
type PolicySuggestionsApplyRequest struct {
	Confirm bool `json:"confirm"`
}

// PolicySuggestionsApplyResponse reports the result of
// POST /v1/policy/suggestions/apply.
type PolicySuggestionsApplyResponse struct {
	Applied          bool   `json:"applied"`
	NoOp             bool   `json:"noOp"`
	PolicyPath       string `json:"policyPath,omitempty"`
	PolicyRevision   string `json:"policyRevision,omitempty"`
	MergedPolicyJSON string `json:"mergedPolicyJson,omitempty"`
}

// ServerMeta describes the running API instance mode and safety boundaries.
type ServerMeta struct {
	Mode                   string   `json:"mode"` // "postgres", "demo", or "local"
	SampleData             bool     `json:"sampleData"`
	ShadowOnly             bool     `json:"shadowOnly"`
	AuthRequired           bool     `json:"authRequired"`
	PublishGloballyEnabled bool     `json:"publishGloballyEnabled"`
	AutoPublishMode        string   `json:"autoPublishMode,omitempty"`
	FallbackModels         []string `json:"fallbackModels,omitempty"`
	Version                string   `json:"version"`
	Workspace              string   `json:"workspace"`
	LocalMode              string   `json:"localMode,omitempty"`
	LocalBaseRef           string   `json:"localBaseRef,omitempty"`
	LocalRoot              string   `json:"localRoot,omitempty"` // absolute checkout root; local mode, loopback requests only
	LocalStatePersisted    bool     `json:"localStatePersisted,omitempty"`
	LocalStatePersistError string   `json:"localStatePersistError,omitempty"`
	RepoName               string   `json:"repoName,omitempty"`
	OIDCEnabled            bool     `json:"oidcEnabled,omitempty"`
	OIDCLoginURL           string   `json:"oidcLoginUrl,omitempty"`
}

// SuppressedFinding is a finding withheld by policy with the matching reason.
type SuppressedFinding struct {
	Finding Finding `json:"finding"`
	Reason  string  `json:"reason"`
}

// FindingPage is a page of findings for a run.
type FindingPage struct {
	Findings   []*Finding           `json:"findings"`
	Suppressed []*SuppressedFinding `json:"suppressed,omitempty"`
	Count      int                  `json:"count"`
	NextCursor string               `json:"nextCursor,omitempty"`
}

// PullRequestRevision is the latest snapshot view for a pull request.
type PullRequestRevision struct {
	SnapshotID        string          `json:"snapshotId"`
	RepositoryID      string          `json:"repositoryId"`
	PullRequestNumber int64           `json:"pullRequestNumber"`
	PRTitle           string          `json:"prTitle,omitempty"`
	PRAuthor          string          `json:"prAuthor,omitempty"`
	PRURL             string          `json:"prUrl,omitempty"`
	BaseRef           string          `json:"baseRef,omitempty"`
	HeadRef           string          `json:"headRef,omitempty"`
	IssueContext      []IssueRef      `json:"issueContext,omitempty"`
	Base              string          `json:"base"`
	Head              string          `json:"head"`
	Mode              Mode            `json:"mode"`
	PatchDigest       string          `json:"patchDigest"`
	Complete          bool            `json:"complete"`
	IncompleteReasons []string        `json:"incompleteReasons,omitempty"`
	LatestRun         *RunSummary     `json:"latestRun"`
	Coverage          *Coverage       `json:"coverage,omitempty"`
	Ribbon            *RevisionRibbon `json:"ribbon,omitempty"`
	CreatedAt         time.Time       `json:"createdAt"`
}

// PullRequestRevisionPage is a page of pull request revisions.
type PullRequestRevisionPage struct {
	Revisions  []*PullRequestRevision `json:"revisions"`
	Count      int                    `json:"count"`
	NextCursor string                 `json:"nextCursor,omitempty"`
}

// Problem is a RFC 7807 problem detail for API errors.
type Problem struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail"`
	Instance string `json:"instance,omitempty"`
}

// Error implements the error interface for Problem.
func (p *Problem) Error() string {
	return fmt.Sprintf("%s: %s (status %d)", p.Title, p.Detail, p.Status)
}

// Unwrap returns the sentinel error corresponding to the problem's status code,
// so errors.Is works with api sentinel errors.
func (p *Problem) Unwrap() error {
	switch p.Status {
	case 404:
		return ErrNotFound
	case 403:
		return ErrForbidden
	case 401:
		return ErrUnauthorized
	case 400:
		return ErrInvalidInput
	case 409:
		return ErrConflict
	default:
		return nil
	}
}

// ErrNotFound means a requested API resource does not exist.
var ErrNotFound = errors.New("api: record not found")

// ErrForbidden means the caller lacks workspace/repository authorization.
var ErrForbidden = errors.New("api: forbidden")

// ErrUnauthorized means the request lacks valid authentication.
var ErrUnauthorized = errors.New("api: unauthorized")

// ErrInvalidInput means the caller supplied invalid input.
var ErrInvalidInput = errors.New("api: invalid input")

// ErrConflict means an optimistic concurrency check or state precondition failed.
var ErrConflict = errors.New("api: conflict")

// Conflict returns a 409 Problem detail.
func Conflict(instance, detail string) *Problem {
	return &Problem{
		Type:     "https://diffotter.example.com/problems/conflict",
		Title:    "Conflict",
		Status:   409,
		Detail:   detail,
		Instance: instance,
	}
}

// NotFound returns a Problem for a missing resource.
func NotFound(instance, detail string) *Problem {
	return &Problem{
		Type:     "https://diffotter.example.com/problems/not-found",
		Title:    "Not Found",
		Status:   404,
		Detail:   detail,
		Instance: instance,
	}
}

// Forbidden returns a Problem for an authorization failure.
func Forbidden(instance, detail string) *Problem {
	return &Problem{
		Type:     "https://diffotter.example.com/problems/forbidden",
		Title:    "Forbidden",
		Status:   403,
		Detail:   detail,
		Instance: instance,
	}
}

// Unauthorized returns a Problem for a missing or invalid authentication.
func Unauthorized(instance, detail string) *Problem {
	return &Problem{
		Type:     "https://diffotter.example.com/problems/unauthorized",
		Title:    "Unauthorized",
		Status:   401,
		Detail:   detail,
		Instance: instance,
	}
}

// InvalidInput returns a Problem for invalid caller input.
func InvalidInput(instance, detail string) *Problem {
	return &Problem{
		Type:     "https://diffotter.example.com/problems/invalid-input",
		Title:    "Invalid Input",
		Status:   400,
		Detail:   detail,
		Instance: instance,
	}
}

// Validate checks the installation invariants required by the API contract.
func (i *Installation) Validate() error {
	var problems []string
	if i.ID <= 0 {
		problems = append(problems, "id is required")
	}
	if strings.TrimSpace(i.AccountLogin) == "" {
		problems = append(problems, "accountLogin is required")
	}
	if !i.RepositorySelection.Valid() {
		problems = append(problems, fmt.Sprintf("repositorySelection %q is not supported", i.RepositorySelection))
	}
	if !i.AccessState.Valid() {
		problems = append(problems, fmt.Sprintf("accessState %q is not supported", i.AccessState))
	}
	for name, value := range i.Permissions {
		if value != "read" && value != "write" {
			problems = append(problems, fmt.Sprintf("permissions.%s must be read or write, got %q", name, value))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// Validate checks the repository invariants required by the API contract.
func (r *Repository) Validate() error {
	var problems []string
	if strings.TrimSpace(string(r.ID)) == "" {
		problems = append(problems, "id is required")
	}
	if strings.TrimSpace(r.WorkspaceID) == "" {
		problems = append(problems, "workspaceId is required")
	}
	if r.InstallationID <= 0 {
		problems = append(problems, "installationId is required")
	}
	if strings.TrimSpace(string(r.ProviderRepositoryID)) == "" {
		problems = append(problems, "providerRepositoryId is required")
	}
	if strings.TrimSpace(r.Owner) == "" || strings.TrimSpace(r.Name) == "" {
		problems = append(problems, "owner and name are required")
	}
	if !r.RepositorySelection.Valid() {
		problems = append(problems, fmt.Sprintf("repositorySelection %q is not supported", r.RepositorySelection))
	}
	if !r.AccessState.Valid() {
		problems = append(problems, fmt.Sprintf("accessState %q is not supported", r.AccessState))
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// Validate checks the snapshot invariants required by the API contract.
func (s *Snapshot) Validate() error {
	var problems []string
	if strings.TrimSpace(string(s.ID)) == "" {
		problems = append(problems, "id is required")
	}
	if strings.TrimSpace(string(s.RepositoryID)) == "" {
		problems = append(problems, "repositoryId is required")
	}
	if !s.Mode.Valid() {
		problems = append(problems, fmt.Sprintf("mode %q is not supported", s.Mode))
	}
	if strings.TrimSpace(s.Base) == "" {
		problems = append(problems, "base is required")
	}
	if strings.TrimSpace(s.Head) == "" {
		problems = append(problems, "head is required")
	}
	if strings.TrimSpace(s.PatchDigest) == "" {
		problems = append(problems, "patchDigest is required")
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// Validate checks the run invariants required by the API contract.
func (r *Run) Validate() error {
	var problems []string
	if strings.TrimSpace(string(r.ID)) == "" {
		problems = append(problems, "id is required")
	}
	if strings.TrimSpace(string(r.SnapshotID)) == "" {
		problems = append(problems, "snapshotId is required")
	}
	if strings.TrimSpace(r.PolicyRevision) == "" {
		problems = append(problems, "policyRevision is required")
	}
	if !r.State.Valid() {
		problems = append(problems, fmt.Sprintf("state %q is not supported", r.State))
	}
	if !r.Verdict.Valid() {
		problems = append(problems, fmt.Sprintf("verdict %q is not supported", r.Verdict))
	}
	if r.State == StateCompleted {
		if r.Verdict == VerdictUnknown {
			problems = append(problems, "completed run requires a concrete verdict")
		}
		if len(r.IncompleteReasons) != 0 {
			problems = append(problems, "completed run must not include incompleteReasons")
		}
	} else if r.Verdict != VerdictUnknown {
		problems = append(problems, fmt.Sprintf("state %q requires verdict %q", r.State, VerdictUnknown))
	} else if r.State != StatePending && len(r.IncompleteReasons) == 0 {
		// A queued/pending run has not executed yet, so it carries no reasons
		// or coverage. Terminal non-completed states must explain why there is
		// no result. This keeps the API representable for runs the worker has
		// claimed but not completed, matching how the store creates them.
		problems = append(problems, fmt.Sprintf("state %q requires at least one incomplete reason", r.State))
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// Validate checks the finding invariants required by the API contract.
func (f *Finding) Validate() error {
	var problems []string
	if strings.TrimSpace(string(f.ID)) == "" {
		problems = append(problems, "id is required")
	}
	if strings.TrimSpace(string(f.RunID)) == "" {
		problems = append(problems, "runId is required")
	}
	if !f.Severity.Valid() {
		problems = append(problems, fmt.Sprintf("severity %q is not supported", f.Severity))
	}
	if strings.TrimSpace(f.Category) == "" {
		problems = append(problems, "category is required")
	}
	if strings.TrimSpace(f.Message) == "" {
		problems = append(problems, "message is required")
	}
	if len(f.Evidence) == 0 {
		problems = append(problems, "evidence requires at least one anchor")
	}
	for j, anchor := range f.Evidence {
		if strings.TrimSpace(anchor.Path) == "" {
			problems = append(problems, fmt.Sprintf("evidence[%d].path is required", j))
		}
		if !anchor.Side.Valid() {
			problems = append(problems, fmt.Sprintf("evidence[%d].side %q must be %q or %q", j, anchor.Side, SideOld, SideNew))
		}
		if anchor.StartLine < 1 {
			problems = append(problems, fmt.Sprintf("evidence[%d].startLine must be >= 1", j))
		}
		if anchor.EndLine < anchor.StartLine {
			problems = append(problems, fmt.Sprintf("evidence[%d].endLine %d is before startLine %d", j, anchor.EndLine, anchor.StartLine))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// Validate checks the coverage invariants required by the API contract.
func (c *Coverage) Validate() error {
	var problems []string
	if c.FilesSeen < 0 {
		problems = append(problems, "filesSeen must not be negative")
	}
	if c.FilesAnalyzed < 0 {
		problems = append(problems, "filesAnalyzed must not be negative")
	}
	if c.FilesAnalyzed > c.FilesSeen {
		problems = append(problems, fmt.Sprintf("filesAnalyzed (%d) exceeds filesSeen (%d)", c.FilesAnalyzed, c.FilesSeen))
	}
	if len(c.Skipped) > c.FilesSeen {
		problems = append(problems, fmt.Sprintf("skipped (%d) exceeds filesSeen (%d)", len(c.Skipped), c.FilesSeen))
	}
	seen := make(map[string]struct{}, len(c.Skipped))
	for i, sk := range c.Skipped {
		if strings.TrimSpace(sk.Path) == "" {
			problems = append(problems, fmt.Sprintf("skipped[%d].path is required", i))
		} else if _, ok := seen[sk.Path]; ok {
			problems = append(problems, fmt.Sprintf("skipped has duplicate path %q", sk.Path))
		} else {
			seen[sk.Path] = struct{}{}
		}
		if strings.TrimSpace(sk.Reason) == "" {
			problems = append(problems, fmt.Sprintf("skipped[%d].reason is required", i))
		}
	}
	for i, rf := range c.RelatedFiles {
		if strings.TrimSpace(rf.Repository) == "" {
			problems = append(problems, fmt.Sprintf("relatedFiles[%d].repository is required", i))
		}
		if strings.TrimSpace(rf.Path) == "" {
			problems = append(problems, fmt.Sprintf("relatedFiles[%d].path is required", i))
		}
		switch rf.Status {
		case review.RelatedFileFetched:
			if strings.TrimSpace(rf.Digest) == "" {
				problems = append(problems, fmt.Sprintf("relatedFiles[%d].digest is required for a fetched file", i))
			}
			if rf.Bytes < 0 {
				problems = append(problems, fmt.Sprintf("relatedFiles[%d].bytes must not be negative", i))
			}
		case review.RelatedFileSkipped:
			if strings.TrimSpace(rf.Reason) == "" {
				problems = append(problems, fmt.Sprintf("relatedFiles[%d].reason is required for a skipped file", i))
			}
		default:
			problems = append(problems, fmt.Sprintf("relatedFiles[%d].status %q is not supported", i, rf.Status))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// ToReviewCoverage converts an api.Coverage to a review.Coverage.
func ToReviewCoverage(c *Coverage) review.Coverage {
	skipped := make([]review.SkippedFile, 0, len(c.Skipped))
	for _, sk := range c.Skipped {
		skipped = append(skipped, review.SkippedFile{Path: sk.Path, Reason: sk.Reason})
	}
	related := make([]review.RelatedFileRecord, 0, len(c.RelatedFiles))
	for _, rf := range c.RelatedFiles {
		related = append(related, review.RelatedFileRecord{
			Repository: rf.Repository,
			Path:       rf.Path,
			Status:     rf.Status,
			Bytes:      rf.Bytes,
			Digest:     rf.Digest,
			Reason:     rf.Reason,
		})
	}
	return review.Coverage{
		FilesSeen:     c.FilesSeen,
		FilesAnalyzed: c.FilesAnalyzed,
		Skipped:       skipped,
		RelatedFiles:  related,
	}
}

// FromReviewCoverage converts a review.Coverage to an api.Coverage.
func FromReviewCoverage(c review.Coverage) Coverage {
	skipped := make([]SkippedFile, 0, len(c.Skipped))
	for _, sk := range c.Skipped {
		skipped = append(skipped, SkippedFile{Path: sk.Path, Reason: sk.Reason})
	}
	related := make([]RelatedFileRecord, 0, len(c.RelatedFiles))
	for _, rf := range c.RelatedFiles {
		related = append(related, RelatedFileRecord{
			Repository: rf.Repository,
			Path:       rf.Path,
			Status:     rf.Status,
			Bytes:      rf.Bytes,
			Digest:     rf.Digest,
			Reason:     rf.Reason,
		})
	}
	return Coverage{
		FilesSeen:     c.FilesSeen,
		FilesAnalyzed: c.FilesAnalyzed,
		Skipped:       skipped,
		RelatedFiles:  related,
	}
}

// MarshalJSON writes deterministic indented JSON for the Installation.
func (i *Installation) MarshalJSON() ([]byte, error) {
	type Alias Installation
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(i),
	})
}

// MarshalJSON writes deterministic indented JSON for the Repository.
func (r *Repository) MarshalJSON() ([]byte, error) {
	type Alias Repository
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(r),
	})
}

// MarshalJSON writes deterministic indented JSON for the Snapshot.
func (s *Snapshot) MarshalJSON() ([]byte, error) {
	type Alias Snapshot
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(s),
	})
}

// MarshalJSON writes deterministic indented JSON for the Run.
func (r *Run) MarshalJSON() ([]byte, error) {
	type Alias Run
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(r),
	})
}

// MarshalJSON writes deterministic indented JSON for the Finding.
func (f *Finding) MarshalJSON() ([]byte, error) {
	type Alias Finding
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(f),
	})
}

// MarshalJSON writes deterministic indented JSON for the Problem.
func (p *Problem) MarshalJSON() ([]byte, error) {
	type Alias Problem
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(p),
	})
}

// IsNotFound reports whether err is an api not-found error.
func IsNotFound(err error) bool {
	return errors.Is(err, ErrNotFound)
}

// IsForbidden reports whether err is an api forbidden error.
func IsForbidden(err error) bool {
	return errors.Is(err, ErrForbidden)
}

// IsUnauthorized reports whether err is an api unauthorized error.
func IsUnauthorized(err error) bool {
	return errors.Is(err, ErrUnauthorized)
}

// ToAPIState converts an engine review state to its API representation. The
// two share the same six values, so this is a total mapping for valid states.
func ToAPIState(s review.State) State {
	return State(s)
}

// FromAPIState converts an API state back to the engine review state,
// rejecting values the engine does not produce.
func FromAPIState(s State) (review.State, error) {
	if !s.Valid() {
		return "", fmt.Errorf("api: unknown run state %q", s)
	}
	return review.State(s), nil
}

// RepoExportBundle is a workspace-scoped JSON audit export for one repository.
// It excludes secrets, raw webhook bodies, and raw patch payloads.
type RepoExportBundle struct {
	ExportedAt     time.Time        `json:"exportedAt"`
	Repository     *Repository      `json:"repository"`
	Snapshots      []*Snapshot      `json:"snapshots"`
	Runs           []*Run           `json:"runs"`
	Findings       []*Finding       `json:"findings"`
	FileReviews    []*FileReview    `json:"fileReviews"`
	Notes          []*ReviewNote    `json:"notes"`
	PublishIntents []*PublishIntent `json:"publishIntents"`
	LearnedRules   []*LearnedRule   `json:"learnedRules"`
}

// RepoDeleteRequest requires exact owner/repo confirmation before deleting repo data.
type RepoDeleteRequest struct {
	ConfirmRepo string `json:"confirmRepo"`
}

// RepoDeleteResponse summarizes scoped repository data deletion.
type RepoDeleteResponse struct {
	RepositoryID        string `json:"repositoryId"`
	FullName            string `json:"fullName"`
	SnapshotsDeleted    int64  `json:"snapshotsDeleted"`
	LearnedRulesDeleted int64  `json:"learnedRulesDeleted"`
	DeletedAt           string `json:"deletedAt"`
}

// RetentionPruneRequest configures dry-run or destructive retention pruning.
// OlderThan is optional: when set it overrides every workspace retention
// setting with one global window; when empty each workspace's retention_days
// applies with the 30-day global default as fallback.
type RetentionPruneRequest struct {
	OlderThan string `json:"olderThan,omitempty"`
	Apply     bool   `json:"apply"`
}

// RetentionPruneResponse summarizes matched or removed rows from retention pruning.
type RetentionPruneResponse struct {
	DryRun               bool                   `json:"dryRun"`
	Cutoff               time.Time              `json:"cutoff"`
	DeliveriesCount      int64                  `json:"deliveriesCount"`
	PatchesCleared       int64                  `json:"patchesCleared"`
	RetentionMode        string                 `json:"retentionMode,omitempty"`
	DefaultRetentionDays int                    `json:"defaultRetentionDays,omitempty"`
	WorkspaceCutoffs     []WorkspacePruneCutoff `json:"workspaceCutoffs,omitempty"`
}

// WorkspacePruneCutoff is the API form of one workspace's effective prune cutoff.
type WorkspacePruneCutoff struct {
	WorkspaceID   string    `json:"workspaceId"`
	RetentionDays int       `json:"retentionDays"`
	Cutoff        time.Time `json:"cutoff"`
}

// WorkspaceRetentionRequest sets or clears (null) a workspace retention window.
type WorkspaceRetentionRequest struct {
	RetentionDays *int `json:"retentionDays"`
}

// WorkspaceRetentionResponse reports one workspace's effective retention.
type WorkspaceRetentionResponse struct {
	WorkspaceID   string `json:"workspaceId"`
	WorkspaceName string `json:"workspaceName"`
	RetentionDays *int   `json:"retentionDays"`
	EffectiveDays int    `json:"effectiveDays"`
	Source        string `json:"source"`
}

// AuditEvent is the operator-facing form of one sanitized append-only event.
type AuditEvent struct {
	ID            string            `json:"id"`
	OccurredAt    time.Time         `json:"occurredAt"`
	WorkspaceID   string            `json:"workspaceId,omitempty"`
	PrincipalID   string            `json:"principalId,omitempty"`
	PrincipalName string            `json:"principalName,omitempty"`
	Action        string            `json:"action"`
	TargetType    string            `json:"targetType"`
	TargetID      string            `json:"targetId,omitempty"`
	Outcome       string            `json:"outcome"`
	Detail        map[string]string `json:"detail,omitempty"`
	RequestID     string            `json:"requestId,omitempty"`
}

// AuditEventPage is a bounded descending audit list or JSON export page.
type AuditEventPage struct {
	Events     []*AuditEvent `json:"events"`
	Count      int           `json:"count"`
	Limit      int           `json:"limit"`
	NextBefore string        `json:"nextBefore,omitempty"`
	Truncated  bool          `json:"truncated"`
}

// ReadyResponse is returned by GET /v1/readyz.
type ReadyResponse struct {
	Status            string `json:"status"`
	Version           string `json:"version"`
	Reason            string `json:"reason,omitempty"`
	AppliedMigrations int    `json:"appliedMigrations,omitempty"`
	PendingMigrations int    `json:"pendingMigrations,omitempty"`
}
