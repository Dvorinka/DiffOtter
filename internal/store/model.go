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

// NewID returns a new collision-resistant ID prefixed with prefix.
func NewID(prefix string) ID {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ID(fmt.Sprintf("%s%d", prefix, time.Now().UTC().UnixNano()))
	}
	return ID(prefix + time.Now().UTC().Format("20060102150405") + "_" + hex.EncodeToString(b[:]))
}

// Workspace is an operator-scoped container for repositories and runs.
type Workspace struct {
	ID        ID        `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

// Repository is a forge repository tracked by DiffOtter, tied to a workspace.
type Repository struct {
	ID                  ID         `json:"id"`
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
	ID         ID         `json:"id"`
	Event      string     `json:"event"`
	DeliveryID string     `json:"deliveryId"`
	Body       []byte     `json:"body"`
	CreatedAt  time.Time  `json:"createdAt"`
	WorkState  WorkState  `json:"workState"`
	Attempts   int        `json:"attempts"`
	ClaimedAt  *time.Time `json:"claimedAt,omitempty"`
	LastError  string     `json:"lastError,omitempty"`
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
	ID                ID            `json:"id"`
	RepositoryID      ID            `json:"repositoryId"`
	PullRequestNumber int64         `json:"pullRequestNumber,omitempty"`
	PRTitle           string        `json:"prTitle,omitempty"`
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
	CreatedAt         time.Time     `json:"createdAt"`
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
	ID                ID               `json:"id"`
	SnapshotID        ID               `json:"snapshotId"`
	PolicyRevision    string           `json:"policyRevision"`
	PolicySource      string           `json:"policySource,omitempty"`
	State             review.State     `json:"state"`
	Verdict           review.Verdict   `json:"verdict"`
	Coverage          *review.Coverage `json:"coverage,omitempty"`
	IncompleteReasons []string         `json:"incompleteReasons,omitempty"`
	Usage             *RunUsage        `json:"usage,omitempty"`
	CreatedAt         time.Time        `json:"createdAt"`
	CompletedAt       *time.Time       `json:"completedAt,omitempty"`
}

// RunUsage records provider usage and cost for a run. Unknown values are
// explicit rather than zero: a run whose provider did not report usage is
// never represented as zero tokens or zero cost. Basis distinguishes a
// deterministic local run (no provider) from a provider run.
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
	ID                ID                `json:"id"`
	RunID             ID                `json:"runId"`
	Severity          review.Severity   `json:"severity"`
	Category          string            `json:"category"`
	Message           string            `json:"message"`
	Evidence          []review.Evidence `json:"evidence"`
	Suppressed        bool              `json:"suppressed,omitempty"`
	SuppressionReason string            `json:"suppressionReason,omitempty"`
	Disposition       string            `json:"disposition,omitempty"`
	DispositionNote   string            `json:"dispositionNote,omitempty"`
	DispositionBy     string            `json:"dispositionBy,omitempty"`
	DispositionAt     *time.Time        `json:"dispositionAt,omitempty"`
	Version           int               `json:"version,omitempty"`
	CreatedAt         time.Time         `json:"createdAt"`
}

// FindingAudit records an immutable transition of a finding's human disposition.
type FindingAudit struct {
	ID                  ID        `json:"id"`
	FindingID           ID        `json:"findingId"`
	Actor               string    `json:"actor"`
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
	Body       string      `json:"body"`
	Resolved   bool        `json:"resolved"`
	CreatedAt  time.Time   `json:"createdAt"`
	UpdatedAt  time.Time   `json:"updatedAt"`
}

// PublishIntent records a previewed or requested external GitHub publication
// bound to a specific run and commit SHA.
type PublishIntent struct {
	ID          ID        `json:"id"`
	RunID       ID        `json:"runId"`
	SnapshotID  ID        `json:"snapshotId"`
	HeadSHA     string    `json:"headSha"`
	Mode        string    `json:"mode"`  // preview, advisory_check, review_comment
	State       string    `json:"state"` // previewed, pending, published, failed, superseded
	SummaryBody string    `json:"summaryBody"`
	InlineCount int       `json:"inlineCount"`
	Actor       string    `json:"actor"`
	ExternalID  string    `json:"externalId,omitempty"`
	ExternalURL string    `json:"externalUrl,omitempty"`
	Reconciled  bool      `json:"reconciled,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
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
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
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
)

// Store is the persistence interface for the 0.2 GitHub shadow service. A
// Postgres implementation satisfies this interface using pgx; no Postgres
// dependency is imported here so the package compiles offline.
type Store interface {
	// Workspaces
	CreateWorkspace(ctx Context, w *Workspace) error
	GetWorkspace(ctx Context, id ID) (*Workspace, error)
	ListWorkspaces(ctx Context) ([]*Workspace, error)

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
	// ClaimDeliveries atomically moves up to limit pending deliveries (or
	// claims expired after staleAfter) to claimed, incrementing attempts.
	ClaimDeliveries(ctx Context, limit int, staleAfter time.Duration) ([]*Delivery, error)
	MarkDeliveryDone(ctx Context, id ID) error
	// MarkDeliveryFailed returns the delivery to pending for retry, or to
	// dead once its attempts reach maxAttempts.
	MarkDeliveryFailed(ctx Context, id ID, cause string, maxAttempts int) error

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
	// pending run replaces findings instead of duplicating them.
	CompleteRun(ctx Context, runID ID, state review.State, verdict review.Verdict, coverage review.Coverage, incompleteReasons []string, findings []*Finding) error
	UpdateRunUsage(ctx Context, runID ID, usage *RunUsage) error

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
	CreateLearnedRule(ctx Context, rule *LearnedRule) (*LearnedRule, error)
	GetLearnedRule(ctx Context, id ID) (*LearnedRule, error)
	ListLearnedRules(ctx Context, workspaceID ID) ([]*LearnedRule, error)
	UpdateLearnedRuleStatus(ctx Context, id ID, status, reviewedBy string) (*LearnedRule, error)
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
	return nil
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
