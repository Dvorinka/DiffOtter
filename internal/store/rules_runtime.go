package store

import (
	"bytes"
	"context"
	"time"
)

// CustomRule is a user-managed, library-enabled, or guideline-imported review rule.
type CustomRule struct {
	ID           string    `json:"id"`
	WorkspaceID  string    `json:"workspaceId"`
	RepositoryID string    `json:"repositoryId,omitempty"`
	RuleKey      string    `json:"ruleKey,omitempty"`
	Title        string    `json:"title"`
	Category     string    `json:"category"`
	Severity     string    `json:"severity"`
	PathPattern  string    `json:"pathPattern,omitempty"`
	Instruction  string    `json:"instruction"`
	Mode         string    `json:"mode"` // active | shadow_only | paused
	Source       string    `json:"source"`
	PausedReason string    `json:"pausedReason,omitempty"`
	Enabled      bool      `json:"enabled"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// RuleStat summarizes historical noise/fix outcomes for one rule key.
type RuleStat struct {
	WorkspaceID     string    `json:"workspaceId"`
	RuleKey         string    `json:"ruleKey"`
	TotalFindings   int       `json:"totalFindings"`
	FixedCount      int       `json:"fixedCount"`
	DismissedCount  int       `json:"dismissedCount"`
	MergedOpenCount int       `json:"mergedOpenCount"`
	SuggestedPause  bool      `json:"suggestedPause"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// RuntimeSetting is one persisted runtime override in runtime_settings.
type RuntimeSetting struct {
	Key       string    `json:"key"`
	Value     string    `json:"value"`
	Secret    bool      `json:"secret"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ProjectLane summarizes one repository on the Overview river strip.
type ProjectLane struct {
	RepositoryID    string    `json:"repositoryId"`
	FullName        string    `json:"fullName"`
	Owner           string    `json:"owner"`
	Name            string    `json:"name"`
	AccessState     string    `json:"accessState"`
	NoticeDismissed bool      `json:"noticeDismissed"`
	LastError       string    `json:"lastError,omitempty"`
	OpenPRs         int       `json:"openPrs"`
	AttentionPRs    int       `json:"attentionPrs"`
	CleanPRs        int       `json:"cleanPrs"`
	IncompletePRs   int       `json:"incompletePrs"`
	FailedPRs       int       `json:"failedPrs"`
	OpenFindings    int       `json:"openFindings"`
	FixedFindings   int       `json:"fixedFindings"`
	LastActivityAt  time.Time `json:"lastActivityAt,omitempty"`
	Active          bool      `json:"active"`
}

// OverviewPRRow is one deduplicated PR row on Overview (1 row per PR).
type OverviewPRRow struct {
	RepositoryID  string     `json:"repositoryId"`
	FullName      string     `json:"fullName"`
	Owner         string     `json:"owner"`
	Repo          string     `json:"repo"`
	PullNumber    int64      `json:"pullNumber"`
	Title         string     `json:"title"`
	Author        string     `json:"author,omitempty"`
	SnapshotID    string     `json:"snapshotId"`
	RunID         string     `json:"runId,omitempty"`
	State         string     `json:"state"`
	Verdict       string     `json:"verdict"`
	Source        string     `json:"source,omitempty"`
	PRState       string     `json:"prState,omitempty"`
	Skipped       bool       `json:"skipped,omitempty"`
	LinesChanged  int        `json:"linesChanged,omitempty"`
	ReviewedToday bool       `json:"reviewedToday,omitempty"`
	RiskLevel     int        `json:"riskLevel,omitempty"`
	RiskName      string     `json:"riskName,omitempty"`
	OpenFindings  int        `json:"openFindings"`
	FixedFindings int        `json:"fixedFindings"`
	Stack         *StackInfo `json:"stack,omitempty"`
	UpdatedAt     time.Time  `json:"updatedAt"`
}

// OverviewPayload is returned by GET /v1/overview (zero raw patch bytes).
type OverviewPayload struct {
	Workspace           string            `json:"workspace"`
	Project             string            `json:"project,omitempty"`
	Lanes               []ProjectLane     `json:"lanes"`
	QuietLanes          int               `json:"quietLanes"`
	DisconnectedRepos   []ProjectLane     `json:"disconnectedRepos"`
	PRs                 []OverviewPRRow   `json:"prs"`
	CLIRuns             []OverviewPRRow   `json:"cliRuns"`
	ReviewedTodayCount  int               `json:"reviewedTodayCount"`
	SkippedCount        int               `json:"skippedCount"`
	NeedsAttentionCount int               `json:"needsAttentionCount"`
	Health              *CompletionHealth `json:"health"`
	OpenFindings        int               `json:"openFindings"`
	FixedFindings       int               `json:"fixedFindings"`
	NoisyRuleAlerts     int               `json:"noisyRuleAlerts"`
	MonthSpendUSD       float64           `json:"monthSpendUsd"`
	MonthBudgetUSD      *float64          `json:"monthBudgetUsd,omitempty"`
}

// CountPatchLinesChanged counts added and removed lines in a unified diff
// without allocating per-line slices or failing on binary bytes.
func CountPatchLinesChanged(patch []byte) int {
	if len(patch) == 0 {
		return 0
	}
	count := 0
	for _, line := range bytes.Split(patch, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		if (line[0] == '+' && !bytes.HasPrefix(line, []byte("+++"))) ||
			(line[0] == '-' && !bytes.HasPrefix(line, []byte("---"))) {
			count++
		}
	}
	return count
}

// BootPayload consolidates startup facts for the web UI in a single request.
type BootPayload struct {
	Version            string           `json:"version"`
	Mode               string           `json:"mode"`
	SampleData         bool             `json:"sampleData"`
	ShadowOnly         bool             `json:"shadowOnly"`
	AuthRequired       bool             `json:"authRequired"`
	Workspace          string           `json:"workspace"`
	PublishGlobally    bool             `json:"publishGloballyEnabled"`
	OIDCEnabled        bool             `json:"oidcEnabled"`
	OIDCLoginURL       string           `json:"oidcLoginUrl,omitempty"`
	Operator           bool             `json:"operator"`
	Capabilities       []string         `json:"capabilities"`
	ActiveReposCount   int              `json:"activeReposCount"`
	InactiveReposCount int              `json:"inactiveReposCount"`
	ProvidersCount     int              `json:"providersCount"`
	NoisyRuleAlerts    int              `json:"noisyRuleAlerts"`
	MonthSpendUSD      float64          `json:"monthSpendUsd"`
	MonthBudgetUSD     *float64         `json:"monthBudgetUsd,omitempty"`
	Overview           *OverviewPayload `json:"overview,omitempty"`
}

// RulesAndRuntimeStore is the optional additive interface for R50-11, R50-12,
// R50-14, R50-18, and R51-02 implemented by postgres.Store and MemStore.
type RulesAndRuntimeStore interface {
	ListCustomRules(ctx context.Context, workspaceID string) ([]*CustomRule, error)
	SaveCustomRule(ctx context.Context, rule *CustomRule) error
	DeleteCustomRule(ctx context.Context, id string) error
	ListRuleStats(ctx context.Context, workspaceID string) ([]*RuleStat, error)
	RecordRuleOutcome(ctx context.Context, workspaceID, ruleKey string, deltaTotal, deltaFixed, deltaDismissed, deltaMergedOpen int) error
	ListRuntimeSettings(ctx context.Context) ([]*RuntimeSetting, error)
	UpsertRuntimeSetting(ctx context.Context, s *RuntimeSetting) error
	DeleteRuntimeSetting(ctx context.Context, key string) error
	DismissRepositoryNotice(ctx context.Context, repoID ID) error
	MarkFindingsFixedByFingerprint(ctx context.Context, repoID ID, pullNumber int64, newSnapshotID ID, currentFingerprints map[string]bool) (int, []string, error)
	ListDeliveriesMeta(ctx context.Context, limit int) ([]*Delivery, error)
	GetOverview(ctx context.Context, workspaceID string, project string, includeInactive bool) (*OverviewPayload, error)
}
