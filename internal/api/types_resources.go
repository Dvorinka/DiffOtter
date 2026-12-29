package api

import (
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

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
	NoticeDismissedAt    *time.Time          `json:"noticeDismissedAt,omitempty"`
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
	Support          *review.SupportSummary        `json:"support,omitempty"`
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
	CachedInputTokens int64   `json:"cachedInputTokens,omitempty"`
	CacheWriteTokens  int64   `json:"cacheWriteTokens,omitempty"`
	OutputTokens      int64   `json:"outputTokens"`
	ReasoningTokens   int64   `json:"reasoningTokens,omitempty"`
	TotalTokens       int64   `json:"totalTokens,omitempty"`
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
	ID                   string                 `json:"id"`
	RunID                string                 `json:"runId"`
	Severity             Severity               `json:"severity"`
	Category             string                 `json:"category"`
	Message              string                 `json:"message"`
	Evidence             []Evidence             `json:"evidence"`
	Suggestions          []Suggestion           `json:"suggestions,omitempty"`
	Support              *review.FindingSupport `json:"support,omitempty"`
	Suppressed           bool                   `json:"suppressed"`
	Disposition          string                 `json:"disposition,omitempty"`
	DispositionNote      string                 `json:"dispositionNote,omitempty"`
	DispositionBy        string                 `json:"dispositionBy,omitempty"`
	DispositionAt        *time.Time             `json:"dispositionAt,omitempty"`
	LifecycleState       string                 `json:"lifecycleState,omitempty"`
	Fingerprint          string                 `json:"fingerprint,omitempty"`
	ResolvedInSnapshotID string                 `json:"resolvedInSnapshotId,omitempty"`
	Version              int                    `json:"version,omitempty"`
	CreatedAt            time.Time              `json:"createdAt"`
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
