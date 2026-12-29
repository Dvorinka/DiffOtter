// Package integrations provides opt-in, SSRF-guarded, strictly read-only
// issue and error context connectors (Git Issues, Linear, Sentry, Jira) and
// deterministic issue-vs-PR acceptance evaluation.
package integrations

import "time"

// IssueContext is bounded, untrusted issue metadata returned by a connector.
type IssueContext struct {
	Provider    string   `json:"provider"` // git_issues | linear | jira
	Key         string   `json:"key"`
	Title       string   `json:"title"`
	State       string   `json:"state,omitempty"`
	URL         string   `json:"url,omitempty"`
	Labels      []string `json:"labels,omitempty"`
	Description string   `json:"description,omitempty"`
	Criteria    []string `json:"criteria,omitempty"`
}

// ErrorContext is bounded, untrusted error telemetry fetched read-only from Sentry.
type ErrorContext struct {
	Provider  string    `json:"provider"` // sentry
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Culprit   string    `json:"culprit,omitempty"`
	Level     string    `json:"level,omitempty"`
	Count     int       `json:"count,omitempty"`
	URL       string    `json:"url,omitempty"`
	LastSeen  time.Time `json:"lastSeen,omitempty"`
	MatchedOn []string  `json:"matchedOn,omitempty"`
}

// CriterionCheck records the evaluation of one acceptance criterion.
type CriterionCheck struct {
	Criterion string `json:"criterion"`
	Passed    bool   `json:"passed"`
	Evidence  string `json:"evidence,omitempty"`
}

// AcceptanceInput holds the bounded PR evidence compared against an issue.
type AcceptanceInput struct {
	Issue        IssueContext
	PRTitle      string
	PRBody       string
	ChangedFiles []string
	PatchText    string
}

// AcceptanceResult is the deterministic deliveredAsAsked evaluation summary.
type AcceptanceResult struct {
	IssueKey string           `json:"issueKey"`
	Provider string           `json:"provider"`
	Status   string           `json:"status"` // met | partial | missing | no_criteria
	Checked  int              `json:"checked"`
	Passed   int              `json:"passed"`
	Summary  string           `json:"summary"`
	Checks   []CriterionCheck `json:"checks,omitempty"`
}
