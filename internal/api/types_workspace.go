package api

import (
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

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
	ProviderSource         string   `json:"providerSource,omitempty"` // registry, environment, or none
	ProviderName           string   `json:"providerName,omitempty"`
	PrimaryModel           string   `json:"primaryModel,omitempty"`
	ModelCount             int      `json:"modelCount,omitempty"`
	ProviderFreeOnly       bool     `json:"providerFreeOnly,omitempty"`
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
