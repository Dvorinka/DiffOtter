package github

import "github.com/Dvorinka/DiffOtter/internal/forge"

// Shared forge boundary types are aliases here so existing GitHub callers and
// tests keep compiling while the worker depends on internal/forge.
type (
	Delivery                      = forge.Delivery
	Repository                    = forge.Repository
	PullRequest                   = forge.PullRequest
	PullRequestEvent              = forge.PullRequestEvent
	InstallationEvent             = forge.InstallationEvent
	InstallationRepositoriesEvent = forge.InstallationRepositoriesEvent
	RepositoryEvent               = forge.RepositoryEvent
	IssueCommentEvent             = forge.IssueCommentEvent
	Action                        = forge.Action
	Plan                          = forge.Plan
	PullState                     = forge.PullState
	IssueSummary                  = forge.IssueSummary
	PublishGate                   = forge.PublishGate
	PullReviewComment             = forge.PullReviewComment
	PublishOutcome                = forge.PublishOutcome
	StatusError                   = forge.StatusError
)

const (
	ActionReview    = forge.ActionReview
	ActionCommand   = forge.ActionCommand
	ActionIgnore    = forge.ActionIgnore
	ActionReconcile = forge.ActionReconcile
	ActionCancel    = forge.ActionCancel
)

var (
	ErrPatchTooLarge          = forge.ErrPatchTooLarge
	ErrPatchUnavailable       = forge.ErrPatchUnavailable
	ErrPullChanged            = forge.ErrPullChanged
	ErrUnexpectedStatus       = forge.ErrUnexpectedStatus
	ErrMalformedResponse      = forge.ErrMalformedResponse
	ErrInvalidEventPayload    = forge.ErrInvalidEventPayload
	ErrPublishDisabled        = forge.ErrPublishDisabled
	ErrMissingWritePermission = forge.ErrMissingWritePermission
	ErrHeadSuperseded         = forge.ErrHeadSuperseded
	ErrWriteOutcomeUnknown    = forge.ErrWriteOutcomeUnknown
)

// StatusCode extracts an HTTP status code from a StatusError.
func StatusCode(err error) (int, bool) { return forge.StatusCode(err) }

// PublishMarker embeds an idempotent reconciliation identifier in published
// check summaries and pull request reviews.
func PublishMarker(runID, headSHA string) string { return forge.PublishMarker(runID, headSHA) }

// ExtractLinkedIssueNumbers parses unique same-repo issue references from text.
func ExtractLinkedIssueNumbers(text string, maxCount int) []int {
	return forge.ExtractLinkedIssueNumbers(text, maxCount)
}

// PlanDelivery classifies a verified GitHub delivery using the default lifecycle.
func (c *Client) PlanDelivery(delivery *Delivery) (*Plan, error) {
	return PlanDelivery(delivery)
}

var _ forge.Forge = (*Client)(nil)
