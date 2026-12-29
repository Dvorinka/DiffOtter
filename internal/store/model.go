// Package store defines the DiffOtter data model and the storage interface
// used by the 0.2 GitHub shadow service. The types are stdlib-only so they can
// be compiled and unit-tested without a running Postgres instance; a Postgres
// implementation (pgx/goose) wires them up once a database is available.
package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

// ID is a stable opaque identifier for any stored record.
type ID string

// ForgeGitHub is the forge identifier used by existing GitHub records.
const ForgeGitHub = "github"

// ForgeGitLab is the forge identifier used by GitLab records.
const ForgeGitLab = "gitlab"

// ForgeForgejo is the forge identifier used by Forgejo records.
const ForgeForgejo = "forgejo"

// ForgeBitbucket is the forge identifier used by Bitbucket Cloud records.
const ForgeBitbucket = "bitbucket"

// ForgeAzureDevOps is the forge identifier used by Azure DevOps records.
const ForgeAzureDevOps = "azuredevops"

// NewID returns a new collision-resistant ID prefixed with prefix.
func NewID(prefix string) ID {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ID(fmt.Sprintf("%s%d", prefix, time.Now().UTC().UnixNano()))
	}
	return ID(prefix + time.Now().UTC().Format("20060102150405") + "_" + hex.EncodeToString(b[:]))
}

// Retention bounds for the per-workspace retention_days setting.
const (
	MinRetentionDays     = 1
	MaxRetentionDays     = 3650
	DefaultRetentionDays = 30
)

// Workspace is an operator-scoped container for repositories and runs.
type Workspace struct {
	ID        ID        `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	// RetentionDays is the optional per-workspace retention window in days
	// (1..3650). Nil means the workspace inherits the global prune default.
	RetentionDays *int `json:"retentionDays,omitempty"`
}

// Repository is a forge repository tracked by DiffOtter, tied to a workspace.
type Repository struct {
	ID                  ID         `json:"id"`
	Forge               string     `json:"forge,omitempty"`
	WorkspaceID         ID         `json:"workspaceId"`
	InstallationID      int64      `json:"installationId"`
	ProviderRepository  ID         `json:"providerRepositoryId"` // immutable forge repository ID
	Owner               string     `json:"owner"`
	Name                string     `json:"name"`
	FullName            string     `json:"fullName"`
	RepositorySelection string     `json:"repositorySelection"` // "all" or "selected"
	AccessState         string     `json:"accessState"`         // active, inactive, or unknown
	PublishEnabled      bool       `json:"publishEnabled"`
	LastEventAt         *time.Time `json:"lastEventAt,omitempty"`
	LastEventAction     string     `json:"lastEventAction,omitempty"`
	LastEventDeliveryID string     `json:"lastEventDeliveryId,omitempty"`
	LastSuccessAt       *time.Time `json:"lastSuccessAt,omitempty"`
	LastError           string     `json:"lastError,omitempty"`
	NoticeDismissedAt   *time.Time `json:"noticeDismissedAt,omitempty"`
	CreatedAt           time.Time  `json:"createdAt"`
}

// Installation access states and repository access states. An installation
// becomes inactive when it is suspended or deleted; repositories stop
// accepting review work in that state.
const (
	InstallationActive    = "active"
	InstallationSuspended = "suspended"
	InstallationDeleted   = "deleted"
	InstallationUnknown   = "unknown"
	RepositoryActive      = "active"
	RepositoryInactive    = "inactive"
	RepositoryUnknown     = "unknown"
)

// Installation is a GitHub App installation tracked by DiffOtter. The
// installation account is an App/Org identity, never a human identity, and
// installation tokens are not user identities. Permissions are the scopes
// recorded from the last installation event; an empty map is unknown.
type Installation struct {
	ID                  int64             `json:"id"`
	Forge               string            `json:"forge,omitempty"`
	AccountLogin        string            `json:"accountLogin"`
	AccountType         string            `json:"accountType"`
	RepositorySelection string            `json:"repositorySelection"`
	Permissions         map[string]string `json:"permissions"`
	AccessState         string            `json:"accessState"`
	LastEventAt         *time.Time        `json:"lastEventAt,omitempty"`
	LastEventAction     string            `json:"lastEventAction,omitempty"`
	LastEventDeliveryID string            `json:"lastEventDeliveryId,omitempty"`
	LastSuccessAt       *time.Time        `json:"lastSuccessAt,omitempty"`
	LastError           string            `json:"lastError,omitempty"`
	CreatedAt           time.Time         `json:"createdAt"`
	UpdatedAt           time.Time         `json:"updatedAt"`
}

// WorkState is the durable processing state of a stored delivery. Receipt
// and work intent are one row: a newly recorded delivery starts pending.
type WorkState string

const (
	WorkPending WorkState = "pending"
	WorkClaimed WorkState = "claimed"
	WorkDone    WorkState = "done"
	WorkDead    WorkState = "dead"
)

// Delivery is a persisted, verified GitHub webhook delivery awaiting processing.
type Delivery struct {
	ID            ID         `json:"id"`
	Forge         string     `json:"forge,omitempty"`
	Event         string     `json:"event"`
	DeliveryID    string     `json:"deliveryId"`
	Body          []byte     `json:"body"`
	CreatedAt     time.Time  `json:"createdAt"`
	WorkState     WorkState  `json:"workState"`
	Attempts      int        `json:"attempts"`
	ClaimedAt     *time.Time `json:"claimedAt,omitempty"`
	NextAttemptAt *time.Time `json:"nextAttemptAt,omitempty"`
	LastError     string     `json:"lastError,omitempty"`
}

// IssueRef holds authorized, bounded same-repo issue metadata linked from a
// pull request description (for example "Fixes #42").
type IssueRef struct {
	Number      int      `json:"number"`
	Title       string   `json:"title"`
	State       string   `json:"state"`
	HTMLURL     string   `json:"htmlUrl,omitempty"`
	Labels      []string `json:"labels,omitempty"`
	BodyExcerpt string   `json:"bodyExcerpt,omitempty"`
}

// Snapshot is an immutable capture of one diff scope, tied to a repository.
type Snapshot struct {
	ID                ID     `json:"id"`
	RepositoryID      ID     `json:"repositoryId"`
	PullRequestNumber int64  `json:"pullRequestNumber,omitempty"`
	PRTitle           string `json:"prTitle,omitempty"`
	// PRBody is the bounded pull request description captured from the
	// forge, used for deterministic pre-merge check evaluation and reruns.
	PRBody            string        `json:"prBody,omitempty"`
	PRAuthor          string        `json:"prAuthor,omitempty"`
	PRURL             string        `json:"prUrl,omitempty"`
	BaseRef           string        `json:"baseRef,omitempty"`
	HeadRef           string        `json:"headRef,omitempty"`
	IssueContext      []IssueRef    `json:"issueContext,omitempty"`
	Mode              snapshot.Mode `json:"mode"`
	Base              string        `json:"base"`
	Head              string        `json:"head"`
	PatchDigest       string        `json:"patchDigest"`
	Patch             []byte        `json:"-"`
	Complete          bool          `json:"complete"`
	IncompleteReasons []string      `json:"incompleteReasons,omitempty"`
	// SkippedFiles lists changed files explicitly left unread (binary,
	// generated or too large) in the same parseable shape as missing patch
	// reasons. A snapshot can be Complete with skipped files; they become
	// partial coverage instead of blocking publication.
	SkippedFiles []string  `json:"skippedFiles,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
}

// InstallationStats aggregates repository, snapshot, and latest-run counts for one installation.
type InstallationStats struct {
	ActiveRepos   int
	InactiveRepos int
	Snapshots     int
	RunsPending   int
	RunsTerminal  int
}

// WorkspaceDigestStats aggregates workspace-wide review counts in SQL.
type WorkspaceDigestStats struct {
	TotalRepositories    int
	TotalSnapshots       int
	TotalRuns            int
	TotalFindings        int
	SuppressedFindings   int
	OpenFindings         int
	AcceptedFindings     int
	DismissedFindings    int
	ResolvedFindings     int
	LearnedRulesProposed int
	LearnedRulesApproved int
	VerdictCounts        map[string]int
	StateCounts          map[string]int
	CategoryCounts       map[string]int
	Coverage             DigestCoverageStats
	Trends               []DigestTrendPoint
}

// RepoDeleteReport summarizes scoped repository data deletion.
type RepoDeleteReport struct {
	RepositoryID        ID     `json:"repositoryId"`
	SnapshotsDeleted    int64  `json:"snapshotsDeleted"`
	LearnedRulesDeleted int64  `json:"learnedRulesDeleted"`
	DeletedAt           string `json:"deletedAt"`
}

// PruneReport summarizes records matched or removed by retention pruning.
type PruneReport struct {
	DryRun          bool      `json:"dryRun"`
	Cutoff          time.Time `json:"cutoff"`
	DeliveriesCount int64     `json:"deliveriesCount"`
	PatchesCleared  int64     `json:"patchesCleared"`
	// RetentionMode is "explicit" when one caller-supplied window overrode every
	// workspace setting, or "per-workspace" when each workspace's retention_days
	// applied with DefaultRetentionDays as the fallback.
	RetentionMode string `json:"retentionMode,omitempty"`
	// DefaultRetentionDays is the global fallback window used in per-workspace
	// mode for workspaces without their own setting.
	DefaultRetentionDays int `json:"defaultRetentionDays,omitempty"`
	// WorkspaceCutoffs lists the effective cutoff of each workspace that has
	// its own retention_days configured (bounded to 100 entries).
	WorkspaceCutoffs []WorkspacePruneCutoff `json:"workspaceCutoffs,omitempty"`
}

// WorkspacePruneCutoff records the effective prune cutoff of one workspace.
type WorkspacePruneCutoff struct {
	WorkspaceID   ID        `json:"workspaceId"`
	RetentionDays int       `json:"retentionDays"`
	Cutoff        time.Time `json:"cutoff"`
}

// PruneOptions configures one retention prune pass.
type PruneOptions struct {
	// DefaultRetentionDays is the global fallback window in days (for example
	// 30). It applies to workspaces without their own retention_days and to
	// instance-scoped deliveries in per-workspace mode.
	DefaultRetentionDays int
	// ExplicitOlderThan, when non-nil, overrides every workspace setting with
	// one global window (the pre-0019 single-cutoff behavior). Any positive
	// duration is accepted, including sub-day values.
	ExplicitOlderThan *time.Duration
	Apply             bool
}

// DBStats summarizes schema migration readiness and delivery queue depth.
type DBStats struct {
	AppliedMigrations int `json:"appliedMigrations"`
	PendingMigrations int `json:"pendingMigrations"`
	PendingDeliveries int `json:"pendingDeliveries"`
	ClaimedDeliveries int `json:"claimedDeliveries"`
	DeadDeliveries    int `json:"deadDeliveries"`
}

// Run is one review execution attached to a snapshot under an effective policy.
type Run struct {
	ID                ID                           `json:"id"`
	SnapshotID        ID                           `json:"snapshotId"`
	PolicyRevision    string                       `json:"policyRevision"`
	PolicySource      string                       `json:"policySource,omitempty"`
	State             review.State                 `json:"state"`
	Verdict           review.Verdict               `json:"verdict"`
	Coverage          *review.Coverage             `json:"coverage,omitempty"`
	IncompleteReasons []string                     `json:"incompleteReasons,omitempty"`
	Unanchored        []review.UnanchoredFinding   `json:"unanchored,omitempty"`
	Docstrings        []review.DocstringSuggestion `json:"docstrings,omitempty"`
	// MergeRisk is the additive deterministic merge-risk rating persisted
	// for the run. Nil for runs stored before migration 0024.
	MergeRisk *review.MergeRisk `json:"mergeRisk,omitempty"`
	// PreMergeChecks carries the evaluated configured pre-merge checks.
	PreMergeChecks []review.PreMergeCheckResult `json:"preMergeChecks,omitempty"`
	// FinishingTouches carries the opt-in named finishing-touch recipe
	// results (deterministic reviewable patches or supervised agent prompts).
	// Empty for runs stored before migration 0025 or when the policy section
	// is absent or disabled; recipes are data for human approval only and are
	// never applied automatically.
	FinishingTouches []review.FinishingTouchRecipe `json:"finishingTouches,omitempty"`
	// Support is the optional advisory-only supporting decision model summary.
	Support     *review.SupportSummary `json:"support,omitempty"`
	Usage       *RunUsage              `json:"usage,omitempty"`
	CreatedAt   time.Time              `json:"createdAt"`
	CompletedAt *time.Time             `json:"completedAt,omitempty"`
}

// RunUsage records provider usage and cost for a run. Unknown values are
// explicit rather than zero: a run whose provider did not report usage is
// never represented as zero tokens or zero cost. Basis distinguishes a
// deterministic local run (no provider) from a provider run.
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

// FindingDisposition records a human reviewer's triage decision on a finding.
const (
	DispositionOpen      = "open"
	DispositionAccepted  = "accepted"
	DispositionDismissed = "dismissed"
	DispositionResolved  = "resolved"
)

// ValidDisposition reports whether d is a supported finding disposition.
func ValidDisposition(d string) bool {
	switch d {
	case DispositionOpen, DispositionAccepted, DispositionDismissed, DispositionResolved:
		return true
	default:
		return false
	}
}

// Finding is one review result finding with validated evidence anchors.
type Finding struct {
	ID                   ID                     `json:"id"`
	RunID                ID                     `json:"runId"`
	Severity             review.Severity        `json:"severity"`
	Category             string                 `json:"category"`
	Message              string                 `json:"message"`
	Evidence             []review.Evidence      `json:"evidence"`
	Suggestions          []review.Suggestion    `json:"suggestions,omitempty"`
	Support              *review.FindingSupport `json:"support,omitempty"`
	Suppressed           bool                   `json:"suppressed,omitempty"`
	SuppressionReason    string                 `json:"suppressionReason,omitempty"`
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

// FindingAudit records an immutable transition of a finding's human disposition.
type FindingAudit struct {
	ID                  ID        `json:"id"`
	FindingID           ID        `json:"findingId"`
	Actor               string    `json:"actor"`
	ActorID             ID        `json:"actorId,omitempty"`
	PreviousDisposition string    `json:"previousDisposition"`
	NewDisposition      string    `json:"newDisposition"`
	Note                string    `json:"note,omitempty"`
	CreatedAt           time.Time `json:"createdAt"`
}

// FileReview tracks whether a human reviewer marked a snapshot file reviewed.
type FileReview struct {
	ID            ID        `json:"id"`
	SnapshotID    ID        `json:"snapshotId"`
	Path          string    `json:"path"`
	ContentDigest string    `json:"contentDigest,omitempty"`
	Reviewed      bool      `json:"reviewed"`
	Reviewer      string    `json:"reviewer"`
	ActorID       ID        `json:"actorId,omitempty"`
	ReviewedAt    time.Time `json:"reviewedAt"`
}

// ReviewNote is a human comment anchored to a specific line range on one side
// of a snapshot diff.
type ReviewNote struct {
	ID         ID          `json:"id"`
	SnapshotID ID          `json:"snapshotId"`
	Path       string      `json:"path"`
	Side       review.Side `json:"side"`
	StartLine  int         `json:"startLine"`
	EndLine    int         `json:"endLine"`
	Author     string      `json:"author"`
	ActorID    ID          `json:"actorId,omitempty"`
	Body       string      `json:"body"`
	Resolved   bool        `json:"resolved"`
	CreatedAt  time.Time   `json:"createdAt"`
	UpdatedAt  time.Time   `json:"updatedAt"`
}

// Publish states. Previews stay previewed; live publication claims a pending
// intent before the GitHub write and finishes it as published, failed
// (definite refusal, safe to retry), superseded (head moved, never retried) or
// unknown (ambiguous outcome after a write attempt).
const (
	PublishStatePreviewed  = "previewed"
	PublishStatePending    = "pending"
	PublishStatePublished  = "published"
	PublishStateFailed     = "failed"
	PublishStateSuperseded = "superseded"
	PublishStateUnknown    = "unknown"
)

// PublishIntent records a previewed or requested external GitHub publication
// bound to a specific run and commit SHA.
type PublishIntent struct {
	ID             ID         `json:"id"`
	RunID          ID         `json:"runId"`
	SnapshotID     ID         `json:"snapshotId"`
	HeadSHA        string     `json:"headSha"`
	Mode           string     `json:"mode"`  // preview, advisory_check, review_comment, fix_pr
	State          string     `json:"state"` // previewed, pending, published, failed, superseded, unknown
	SummaryBody    string     `json:"summaryBody"`
	InlineCount    int        `json:"inlineCount"`
	Actor          string     `json:"actor"`
	ActorID        ID         `json:"actorId,omitempty"`
	ExternalID     string     `json:"externalId,omitempty"`
	ExternalURL    string     `json:"externalUrl,omitempty"`
	Reconciled     bool       `json:"reconciled,omitempty"`
	IdempotencyKey string     `json:"idempotencyKey,omitempty"`
	Attempts       int        `json:"attempts,omitempty"`
	ClaimExpiresAt *time.Time `json:"claimExpiresAt,omitempty"`
	LastError      string     `json:"lastError,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

// Learned rule lifecycle states (always opt-in; never auto-applied).
const (
	LearnedRuleProposed = "proposed"
	LearnedRuleApproved = "approved"
	LearnedRuleRevoked  = "revoked"
)

// ValidLearnedRuleStatus reports whether s is a supported learned rule status.
func ValidLearnedRuleStatus(s string) bool {
	switch s {
	case LearnedRuleProposed, LearnedRuleApproved, LearnedRuleRevoked:
		return true
	default:
		return false
	}
}

// LearnedRule represents an opt-in suppression rule proposed from a dismissed
// finding or operator feedback, retaining provenance and approval actor.
type LearnedRule struct {
	ID              ID        `json:"id"`
	WorkspaceID     ID        `json:"workspaceId"`
	RepositoryID    ID        `json:"repositoryId,omitempty"`
	Category        string    `json:"category"`
	PathPattern     string    `json:"pathPattern,omitempty"`
	Reason          string    `json:"reason"`
	Status          string    `json:"status"`
	SourceFindingID ID        `json:"sourceFindingId,omitempty"`
	ProposedBy      string    `json:"proposedBy"`
	ReviewedBy      string    `json:"reviewedBy,omitempty"`
	ActorID         ID        `json:"actorId,omitempty"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// Principal is a named person with an opaque bearer token. Only the SHA-256
// hex digest of the token is stored. OIDCIssuer and OIDCSubject optionally link
// the principal to an external identity provider subject; the pair is unique
// and is never derived from an email address.
type Principal struct {
	ID              ID         `json:"id"`
	Name            string     `json:"name"`
	TokenHash       string     `json:"-"`
	OIDCIssuer      string     `json:"oidcIssuer,omitempty"`
	OIDCSubject     string     `json:"oidcSubject,omitempty"`
	ExternalID      string     `json:"externalId,omitempty"`
	DisplayName     string     `json:"displayName,omitempty"`
	Description     string     `json:"description,omitempty"`
	LastClient      string     `json:"lastClient,omitempty"`
	LastConnectedAt *time.Time `json:"lastConnectedAt,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
	RevokedAt       *time.Time `json:"revokedAt,omitempty"`
}

// IsAgentTokenPrincipal reports whether p is a scoped Connect agent token
// rather than a human OIDC/SCIM principal. Agent tokens are identified by the
// absence of authoritative human identity metadata, so tokens created before
// the description/last-client columns existed are still recognized.
func IsAgentTokenPrincipal(p *Principal) bool {
	if p == nil || strings.TrimSpace(p.TokenHash) == "" {
		return false
	}
	if strings.TrimSpace(p.OIDCIssuer) != "" || strings.TrimSpace(p.OIDCSubject) != "" {
		return false
	}
	if strings.TrimSpace(p.ExternalID) != "" || strings.TrimSpace(p.DisplayName) != "" {
		return false
	}
	return true
}

// Membership grants one capability on a workspace, or on one repository in it
// when RepositoryID is non-empty. operate includes review, which includes read.
type Membership struct {
	ID           ID        `json:"id"`
	PrincipalID  ID        `json:"principalId"`
	WorkspaceID  ID        `json:"workspaceId"`
	RepositoryID ID        `json:"repositoryId,omitempty"`
	Capability   string    `json:"capability"`
	CreatedAt    time.Time `json:"createdAt"`
}

// SCIMGroup maps an identity-provider group to one workspace or repository
// capability. Group members receive this access through effective memberships,
// never through the instance operator credential.
type SCIMGroup struct {
	ID           ID        `json:"id"`
	DisplayName  string    `json:"displayName"`
	ExternalID   string    `json:"externalId,omitempty"`
	WorkspaceID  ID        `json:"workspaceId"`
	RepositoryID ID        `json:"repositoryId,omitempty"`
	Capability   string    `json:"capability"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// ValidMembershipCapability reports whether c is a supported capability.
func ValidMembershipCapability(c string) bool {
	switch c {
	case "read", "review", "operate":
		return true
	default:
		return false
	}
}

type actorIDContextKey struct{}

// WithActorID carries a verified principal ID on a store operation context.
// Store implementations record it in actor_id columns only; unverified calls
// leave the column NULL.
func WithActorID(ctx context.Context, actorID ID) context.Context {
	if actorID == "" {
		return ctx
	}
	return context.WithValue(ctx, actorIDContextKey{}, actorID)
}

// ActorIDFromContext returns the verified principal ID carried by ctx.
func ActorIDFromContext(ctx context.Context) ID {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(actorIDContextKey{}).(ID)
	return id
}

type forgeContextKey struct{}

// WithForge carries the forge identifier on a store operation context so
// forge-scoped lookups (installations, repositories, deliveries) select the
// correct rows. When absent, store implementations default to ForgeGitHub.
func WithForge(ctx context.Context, forge string) context.Context {
	if strings.TrimSpace(forge) == "" {
		return ctx
	}
	return context.WithValue(ctx, forgeContextKey{}, forge)
}

// ForgeFromContext returns the forge identifier carried by ctx, defaulting to
// ForgeGitHub when absent or blank.
func ForgeFromContext(ctx context.Context) string {
	if ctx == nil {
		return ForgeGitHub
	}
	if f, ok := ctx.Value(forgeContextKey{}).(string); ok && strings.TrimSpace(f) != "" {
		return f
	}
	return ForgeGitHub
}

// NullableActorID returns the context actor as a SQL nullable value.
func NullableActorID(ctx context.Context) any {
	if id := ActorIDFromContext(ctx); id != "" {
		return string(id)
	}
	return nil
}

// ActorIDFromNull converts a scanned nullable actor ID.
func ActorIDFromNull(valid bool, value string) ID {
	if valid {
		return ID(value)
	}
	return ""
}

var (
	// ErrNotFound means a requested record does not exist.
	ErrNotFound = errors.New("store: record not found")
	// ErrDuplicate means a record with the same identity already exists.
	ErrDuplicate = errors.New("store: duplicate record")
	// ErrInvalidInput means the caller supplied invalid input.
	ErrInvalidInput = errors.New("store: invalid input")
	// ErrConflict means an optimistic concurrency version check failed.
	ErrConflict = errors.New("store: version conflict")
	// ErrClaimLost means a delivery claim no longer belongs to the caller.
	ErrClaimLost = errors.New("store: delivery claim lost")
)

// PreMergeCheckIgnore records a durable human ignore of one stored
// pre-merge check result. The actor is the verified principal from the
// auth context, never a request-body value. One ignore per run/check is
// upserted; an ignored check keeps its original status and is never
// converted to pass.
type PreMergeCheckIgnore struct {
	RunID     ID        `json:"runId"`
	CheckID   string    `json:"checkId"`
	Actor     string    `json:"actor"`
	ActorID   ID        `json:"actorId,omitempty"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"createdAt"`
}

// Validate ensures the ignore fields are populated and bounded.
func (i *PreMergeCheckIgnore) Validate() error {
	if strings.TrimSpace(string(i.RunID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(i.CheckID) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(i.Actor) == "" {
		return ErrInvalidInput
	}
	reason := strings.TrimSpace(i.Reason)
	if reason == "" || len(reason) > review.MaxPreMergeIgnoreReasonBytes {
		return ErrInvalidInput
	}
	return nil
}

// StaleRunFinalization records one pending run finalized after its bound.
type StaleRunFinalization struct {
	RunID        ID
	SnapshotID   ID
	RepositoryID ID
	WorkspaceID  ID
}

// PendingRunCleanupStore is the additive persistence surface for bounded
// finalization of expired pending runs left behind by interrupted workers.
type PendingRunCleanupStore interface {
	FinalizeStalePendingRuns(ctx Context, olderThan time.Time, reasons []string) ([]StaleRunFinalization, error)
}

// Store is the persistence interface for the 0.2 GitHub shadow service. A
// Postgres implementation satisfies this interface using pgx; no Postgres
// dependency is imported here so the package compiles offline.
type Store interface {
	AuditStore

	// Workspaces
	CreateWorkspace(ctx Context, w *Workspace) error
	GetWorkspace(ctx Context, id ID) (*Workspace, error)
	ListWorkspaces(ctx Context) ([]*Workspace, error)
	// SetWorkspaceRetention sets or clears (nil days) the per-workspace
	// retention window and returns the updated workspace.
	SetWorkspaceRetention(ctx Context, id ID, days *int) (*Workspace, error)

	// Repositories
	CreateRepository(ctx Context, r *Repository) error
	GetRepository(ctx Context, id ID) (*Repository, error)
	GetRepositoryByProvider(ctx Context, installationID int64, providerRepository ID) (*Repository, error)
	ListRepositories(ctx Context, workspaceID ID) ([]*Repository, error)
	// UpsertRepository inserts or updates one repository by
	// (installation_id, provider_repository_id) and returns the stored row.
	UpsertRepository(ctx Context, r *Repository) (*Repository, error)
	ListRepositoriesByInstallation(ctx Context, installationID int64) ([]*Repository, error)
	// DeactivateRepositories marks every installation repository not in keep
	// inactive and cancels its pending runs. It returns the deactivated rows.
	DeactivateRepositories(ctx Context, installationID int64, keep map[ID]struct{}, action, deliveryID string) ([]*Repository, error)
	// CancelInstallationWork cancels pending runs and marks all repositories
	// for the installation inactive.
	CancelInstallationWork(ctx Context, installationID int64, action, deliveryID string) (int, error)

	// Installations
	UpsertInstallation(ctx Context, i *Installation) error
	GetInstallation(ctx Context, id int64) (*Installation, error)
	ListInstallations(ctx Context) ([]*Installation, error)

	// Progress records the last event and either advances last_success_at
	// (success) or sets last_error without advancing success (failure).
	RecordRepositoryProgress(ctx Context, repositoryID ID, action, deliveryID string, success bool, cause string) error
	RecordInstallationProgress(ctx Context, installationID int64, action, deliveryID string, success bool, cause string) error
	// RecordRepositoryEvent/RecordInstallationEvent update the last event
	// without touching success or error state.
	RecordRepositoryEvent(ctx Context, repositoryID ID, action, deliveryID string) error
	RecordInstallationEvent(ctx Context, installationID int64, action, deliveryID string) error

	// Deliveries
	RecordDelivery(ctx Context, d *Delivery) (bool, error) // bool = already existed
	ListDeliveries(ctx Context) ([]*Delivery, error)
	GetDelivery(ctx Context, id ID) (*Delivery, error)
	// ClaimDeliveries atomically marks expired claims with at least
	// maxAttempts as dead, then moves up to limit pending deliveries that are
	// due (or claims expired after staleAfter) to claimed, incrementing
	// attempts.
	ClaimDeliveries(ctx Context, limit, maxAttempts int, staleAfter time.Duration) ([]*Delivery, error)
	// MarkDeliveryDone records the outcome only when attempt still matches
	// the caller's claim, returning ErrClaimLost otherwise.
	MarkDeliveryDone(ctx Context, id ID, attempt int) error
	// MarkDeliveryFailed returns the delivery to pending for retry with a
	// delay, or to dead once its attempt reaches maxAttempts. It returns
	// ErrClaimLost when attempt no longer matches the caller's claim.
	MarkDeliveryFailed(ctx Context, id ID, attempt int, cause string, maxAttempts int, retryDelay time.Duration) error
	// RetryDelivery moves one dead delivery identified by its GitHub delivery
	// ID back to pending with attempts reset. It returns ErrNotFound when the
	// delivery is missing and ErrInvalidInput for any other state.
	RetryDelivery(ctx Context, deliveryID string) error

	// Snapshots
	CreateSnapshot(ctx Context, s *Snapshot) error
	UpdateSnapshot(ctx Context, s *Snapshot) error
	GetSnapshot(ctx Context, id ID) (*Snapshot, error)
	ListSnapshots(ctx Context, repositoryID ID) ([]*Snapshot, error)

	// Runs
	CreateRun(ctx Context, r *Run) error
	GetRun(ctx Context, id ID) (*Run, error)
	ListRunsBySnapshot(ctx Context, snapshotID ID) ([]*Run, error)
	UpdateRunState(ctx Context, id ID, state review.State, verdict review.Verdict) error
	// CompleteRun atomically replaces the run's findings and moves it out of
	// pending with its coverage and incomplete reasons. Re-executing a
	// pending run replaces findings instead of duplicating them. MergeRisk
	// and PreMergeChecks persist the additive deterministic pre-review
	// results computed by the engine. FinishingTouches persists the opt-in
	// named finishing-touch recipe results computed by the engine.
	CompleteRun(ctx Context, runID ID, state review.State, verdict review.Verdict, coverage review.Coverage, incompleteReasons []string, unanchored []review.UnanchoredFinding, docstrings []review.DocstringSuggestion, mergeRisk *review.MergeRisk, premergeChecks []review.PreMergeCheckResult, finishingTouches []review.FinishingTouchRecipe, findings []*Finding) error
	UpdateRunUsage(ctx Context, runID ID, usage *RunUsage) error
	// UpdateRunPreReview persists recomputed deterministic merge-risk and
	// pre-merge check results for an existing run (safe rerun). It never
	// touches findings, state or verdict.
	UpdateRunPreReview(ctx Context, runID ID, mergeRisk *review.MergeRisk, premergeChecks []review.PreMergeCheckResult) error
	// IgnorePreMergeCheck upserts one durable ignore per run/check with the
	// verified actor and returns the stored record.
	IgnorePreMergeCheck(ctx Context, ignore *PreMergeCheckIgnore) (*PreMergeCheckIgnore, error)
	// ListPreMergeCheckIgnores returns the durable ignores recorded for one
	// run, ordered by check ID.
	ListPreMergeCheckIgnores(ctx Context, runID ID) ([]*PreMergeCheckIgnore, error)

	// Findings
	RecordFinding(ctx Context, f *Finding) error
	ListFindings(ctx Context, runID ID) ([]*Finding, error)
	UpdateFindingDisposition(ctx Context, id ID, expectedVersion int, disposition, note, actor string) (*Finding, error)
	ListFindingAudits(ctx Context, findingID ID) ([]*FindingAudit, error)

	// Human review workspace
	UpsertFileReview(ctx Context, fr *FileReview) (*FileReview, error)
	ListFileReviews(ctx Context, snapshotID ID) ([]*FileReview, error)
	CreateReviewNote(ctx Context, note *ReviewNote) (*ReviewNote, error)
	GetReviewNote(ctx Context, id ID) (*ReviewNote, error)
	UpdateReviewNote(ctx Context, id ID, body string, resolved bool) (*ReviewNote, error)
	ListReviewNotes(ctx Context, snapshotID ID) ([]*ReviewNote, error)
	CreatePublishIntent(ctx Context, intent *PublishIntent) (*PublishIntent, error)
	ListPublishIntents(ctx Context, runID ID) ([]*PublishIntent, error)
	// ClaimPublishIntent atomically inserts or reclaims the live publication
	// keyed by IdempotencyKey. It returns claimed=true when the caller owns the
	// fresh pending claim, and false for an active claim, published row, or
	// superseded row. Expired pending, unknown and failed rows are reclaimed.
	ClaimPublishIntent(ctx Context, candidate *PublishIntent, claimExpiry time.Duration) (*PublishIntent, bool, error)
	// FinishPublishIntent fences on the claimed attempt, clears the claim
	// lease and stores the terminal or retryable outcome.
	FinishPublishIntent(ctx Context, id ID, attempt int, state, externalID, externalURL, lastError string, reconciled bool) (*PublishIntent, error)
	CreateLearnedRule(ctx Context, rule *LearnedRule) (*LearnedRule, error)
	GetLearnedRule(ctx Context, id ID) (*LearnedRule, error)
	ListLearnedRules(ctx Context, workspaceID ID) ([]*LearnedRule, error)
	UpdateLearnedRuleStatus(ctx Context, id ID, status, reviewedBy string) (*LearnedRule, error)

	// Team principals and memberships.
	CreatePrincipal(ctx Context, principal *Principal) error
	GetPrincipal(ctx Context, id ID) (*Principal, error)
	GetPrincipalByName(ctx Context, name string) (*Principal, error)
	GetPrincipalByTokenHash(ctx Context, tokenHash string) (*Principal, error)
	// GetPrincipalByOIDC resolves a principal by exact (issuer, subject) pair.
	// It returns ErrNotFound when no principal is linked to that identity.
	GetPrincipalByOIDC(ctx Context, issuer, subject string) (*Principal, error)
	// SetPrincipalOIDC links or clears the OIDC identity on a principal. Both
	// issuer and subject must be non-empty to link; both empty clears the link.
	SetPrincipalOIDC(ctx Context, id ID, issuer, subject string) (*Principal, error)
	// RecordPrincipalConnection updates the last-connected timestamp and client
	// name for an authenticated scoped agent token.
	RecordPrincipalConnection(ctx Context, id ID, client string) (*Principal, error)
	ListPrincipals(ctx Context) ([]*Principal, error)
	RevokePrincipal(ctx Context, id ID) (*Principal, error)
	CreateMembership(ctx Context, membership *Membership) (*Membership, error)
	ListMemberships(ctx Context, principalID ID) ([]*Membership, error)
	DeleteMembership(ctx Context, id ID) error

	// Scoped review policy overrides (R30-18 review settings studio).
	PolicyOverrideStore
}

// EffectiveMembershipStore resolves direct and SCIM group-derived memberships.
// Authentication uses this on every request so provisioning changes apply
// immediately without changing existing sessions or tokens.
type EffectiveMembershipStore interface {
	ListEffectiveMemberships(ctx Context, principalID ID) ([]*Membership, error)
}

// SCIMStore is the additive persistence surface used by SCIM provisioning.
// It is separate from Store so existing store implementations and test fakes
// do not need to support provisioning.
type SCIMStore interface {
	CreatePrincipal(ctx Context, principal *Principal) error
	GetPrincipal(ctx Context, id ID) (*Principal, error)
	GetPrincipalByName(ctx Context, name string) (*Principal, error)
	GetPrincipalByExternalID(ctx Context, externalID string) (*Principal, error)
	ListPrincipals(ctx Context) ([]*Principal, error)
	UpdatePrincipalSCIM(ctx Context, id ID, name, displayName, externalID string, revoked *bool) (*Principal, error)
	SetPrincipalRevoked(ctx Context, id ID, revoked bool) (*Principal, error)

	CreateSCIMGroup(ctx Context, group *SCIMGroup, principalIDs []ID) error
	GetSCIMGroup(ctx Context, id ID) (*SCIMGroup, error)
	GetSCIMGroupByName(ctx Context, displayName string) (*SCIMGroup, error)
	GetSCIMGroupByExternalID(ctx Context, externalID string) (*SCIMGroup, error)
	ListSCIMGroups(ctx Context) ([]*SCIMGroup, error)
	UpdateSCIMGroup(ctx Context, group *SCIMGroup, principalIDs []ID) error
	DeleteSCIMGroup(ctx Context, id ID) error
	SetSCIMGroupMembers(ctx Context, groupID ID, principalIDs []ID) error
	ListSCIMGroupMembers(ctx Context, groupID ID) ([]*Principal, error)
}

// Context is the context carried through store operations. It is the standard
// library context.Context so Postgres/sql implementations can apply
// cancellation, deadlines, and timeouts directly. It remains stdlib-only so the
// store package compiles offline without a Postgres driver.
type Context = context.Context

// Validate ensures the model fields are populated and well-formed.
func (w *Workspace) Validate() error {
	if strings.TrimSpace(string(w.ID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(w.Name) == "" {
		return ErrInvalidInput
	}
	if w.RetentionDays != nil && (*w.RetentionDays < MinRetentionDays || *w.RetentionDays > MaxRetentionDays) {
		return ErrInvalidInput
	}
	return nil
}

func (r *Repository) Validate() error {
	if strings.TrimSpace(string(r.ID)) == "" {
		return ErrInvalidInput
	}
	if r.InstallationID <= 0 {
		return ErrInvalidInput
	}
	if strings.TrimSpace(string(r.ProviderRepository)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(r.Owner) == "" || strings.TrimSpace(r.Name) == "" {
		return ErrInvalidInput
	}
	switch r.RepositorySelection {
	case "", "all", "selected":
	default:
		return ErrInvalidInput
	}
	return nil
}

func (i *Installation) Validate() error {
	if i.ID <= 0 {
		return ErrInvalidInput
	}
	if strings.TrimSpace(i.AccountLogin) == "" {
		return ErrInvalidInput
	}
	switch i.RepositorySelection {
	case "", "all", "selected":
	default:
		return ErrInvalidInput
	}
	switch i.AccessState {
	case "", InstallationActive, InstallationSuspended, InstallationDeleted, InstallationUnknown:
	default:
		return ErrInvalidInput
	}
	return nil
}

func (d *Delivery) Validate() error {
	if strings.TrimSpace(string(d.ID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(d.Event) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(d.DeliveryID) == "" {
		return ErrInvalidInput
	}
	if len(d.Body) == 0 {
		return ErrInvalidInput
	}
	return nil
}

func (s *Snapshot) Validate() error {
	if strings.TrimSpace(string(s.ID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(string(s.RepositoryID)) == "" {
		return ErrInvalidInput
	}
	if !s.Mode.Valid() {
		return ErrInvalidInput
	}
	if strings.TrimSpace(s.PatchDigest) == "" {
		return ErrInvalidInput
	}
	return nil
}

func (r *Run) Validate() error {
	if strings.TrimSpace(string(r.ID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(string(r.SnapshotID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(r.PolicyRevision) == "" {
		return ErrInvalidInput
	}
	if !r.State.Valid() {
		return ErrInvalidInput
	}
	if !r.Verdict.Valid() {
		return ErrInvalidInput
	}
	if r.Support != nil {
		if err := review.ValidateSupportSummary(*r.Support); err != nil {
			return ErrInvalidInput
		}
	}
	return nil
}

func (f *Finding) Validate() error {
	if strings.TrimSpace(string(f.ID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(string(f.RunID)) == "" {
		return ErrInvalidInput
	}
	if !f.Severity.Valid() {
		return ErrInvalidInput
	}
	if strings.TrimSpace(f.Category) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(f.Message) == "" {
		return ErrInvalidInput
	}
	if len(f.Evidence) == 0 {
		return ErrInvalidInput
	}
	if f.Support != nil {
		if err := review.ValidateFindingSupport(*f.Support); err != nil {
			return ErrInvalidInput
		}
	}
	return nil
}

// SupportStore is the additive persistence surface for the optional advisory
// supporting decision model summary on a run. It is separate from the main
// Store interface so existing fakes do not need to implement it.
type SupportStore interface {
	// UpdateRunSupport persists or clears the advisory support summary for an
	// existing run without touching findings, state or verdict.
	UpdateRunSupport(ctx context.Context, runID ID, support *review.SupportSummary) error
}

// MarshalEvidence serializes review evidence to JSON-compatible bytes.
func MarshalEvidence(e []review.Evidence) ([]byte, error) {
	out := make([]struct {
		Path      string `json:"path"`
		Side      string `json:"side"`
		StartLine int    `json:"startLine"`
		EndLine   int    `json:"endLine"`
	}, 0, len(e))
	for _, a := range e {
		out = append(out, struct {
			Path      string `json:"path"`
			Side      string `json:"side"`
			StartLine int    `json:"startLine"`
			EndLine   int    `json:"endLine"`
		}{
			Path:      a.Path,
			Side:      string(a.Side),
			StartLine: a.StartLine,
			EndLine:   a.EndLine,
		})
	}
	return json.Marshal(out)
}

// UnmarshalEvidence deserializes evidence from JSON bytes.
func UnmarshalEvidence(data []byte) ([]review.Evidence, error) {
	var raw []struct {
		Path      string `json:"path"`
		Side      string `json:"side"`
		StartLine int    `json:"startLine"`
		EndLine   int    `json:"endLine"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	result := make([]review.Evidence, 0, len(raw))
	for _, a := range raw {
		side, ok := review.Side(a.Side).Valid()
		if !ok {
			return nil, fmt.Errorf("invalid evidence side %q", a.Side)
		}
		result = append(result, review.Evidence{
			Path:      a.Path,
			Side:      side,
			StartLine: a.StartLine,
			EndLine:   a.EndLine,
		})
	}
	return result, nil
}

// MarshalSuggestions serializes review suggestions to JSON-compatible bytes.
func MarshalSuggestions(s []review.Suggestion) ([]byte, error) {
	if len(s) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(s)
}

// UnmarshalSuggestions deserializes suggestions from JSON bytes. An empty or
// missing payload yields an empty slice, so rows written before the
// suggestions column existed read as no suggestions.
func UnmarshalSuggestions(data []byte) ([]review.Suggestion, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var raw []review.Suggestion
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}
