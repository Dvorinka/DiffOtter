// Package forge defines the provider-neutral boundary for git forges used by
// DiffOtter's ingest worker. Adapters such as internal/github implement Forge.
package forge

import (
	"context"
	"errors"
	"fmt"
)

// GitHub is the forge identifier for GitHub and GitHub Enterprise Server.
const GitHub = "github"

// GitLab is the forge identifier for GitLab.com and self-managed GitLab.
const GitLab = "gitlab"

// Forgejo is the forge identifier for self-managed Forgejo instances.
const Forgejo = "forgejo"

// Bitbucket is the forge identifier for Bitbucket Cloud.
const Bitbucket = "bitbucket"

// AzureDevOps is the forge identifier for Azure DevOps Repositories.
const AzureDevOps = "azuredevops"

// Errors shared across forge adapters and the worker boundary.
var (
	// ErrPatchTooLarge means a normalized patch would exceed its size cap.
	ErrPatchTooLarge = errors.New("patch exceeds size cap")
	// ErrPatchUnavailable means a changed file has no textual patch.
	ErrPatchUnavailable = errors.New("patch unavailable for a changed file")
	// ErrPullChanged means the pull request base/head changed during patch fetch.
	ErrPullChanged = errors.New("pull request base/head changed during patch fetch")
	// ErrUnexpectedStatus means a forge API returned an unexpected status.
	ErrUnexpectedStatus = errors.New("unexpected GitHub API status")
	// ErrMalformedResponse means a forge API response could not be decoded.
	ErrMalformedResponse = errors.New("malformed GitHub API response")
	// ErrInvalidEventPayload means a delivery payload is malformed or invalid.
	ErrInvalidEventPayload = errors.New("invalid GitHub event payload")
	// ErrPublishDisabled fails closed when global or repository-level
	// publishing opt-in is not explicitly enabled (shadow mode invariant).
	ErrPublishDisabled = errors.New("github publish is disabled (shadow mode)")
	// ErrMissingWritePermission fails closed when the installation lacks the
	// required write permission for the requested publication mode.
	ErrMissingWritePermission = errors.New("github installation lacks required write permission")
	// ErrHeadSuperseded fails closed when the pull request head changed or
	// the pull request is no longer open and ready for review.
	ErrHeadSuperseded = errors.New("pull request head superseded or not open")
	// ErrWriteOutcomeUnknown marks a failure after a create or update request
	// was sent, where the external object may exist despite the error.
	ErrWriteOutcomeUnknown = errors.New("github write outcome unknown")
)

// StatusError preserves the HTTP status code while matching ErrUnexpectedStatus.
type StatusError struct {
	Code int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s: %d", ErrUnexpectedStatus, e.Code)
}

// Unwrap makes StatusError match ErrUnexpectedStatus.
func (e *StatusError) Unwrap() error {
	return ErrUnexpectedStatus
}

// StatusCode extracts an HTTP status code from a StatusError.
func StatusCode(err error) (int, bool) {
	var statusErr *StatusError
	if errors.As(err, &statusErr) {
		return statusErr.Code, true
	}
	return 0, false
}

// PublishMarker embeds an idempotent reconciliation identifier in published
// check summaries and pull request reviews so ambiguous timeouts never
// produce duplicate external objects.
func PublishMarker(runID, headSHA string) string {
	return fmt.Sprintf("<!-- diffotter:run=%s:head=%s -->", runID, headSHA)
}

// PublishGate controls explicit opt-in for external forge writes.
type PublishGate struct {
	GlobalEnabled bool
	RepoEnabled   bool
	Permissions   map[string]string
}

// Check returns nil when publishing is explicitly enabled and permission is
// recorded as write. It fails closed otherwise.
func (g PublishGate) Check(permission string) error {
	if !g.GlobalEnabled || !g.RepoEnabled {
		return ErrPublishDisabled
	}
	if g.Permissions == nil || g.Permissions[permission] != "write" {
		return fmt.Errorf("%w: %s=write required", ErrMissingWritePermission, permission)
	}
	return nil
}

// PullReviewComment is a single inline review comment attached to a PR review.
type PullReviewComment struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Side string `json:"side,omitempty"`
	Body string `json:"body"`
}

// PublishOutcome records the reconciled external object reference.
type PublishOutcome struct {
	ExternalID string
	URL        string
	Reconciled bool
	Marker     string
}

// PullState is the bounded pull request state fetched from a forge.
type PullState struct {
	Number  int
	Title   string
	Body    string
	Author  string
	HTMLURL string
	State   string
	Draft   bool
	HeadSHA string
	BaseSHA string
	HeadRef string
	BaseRef string
}

// IssueSummary holds bounded same-repo issue context fetched from a forge.
type IssueSummary struct {
	Number      int
	Title       string
	State       string
	HTMLURL     string
	Labels      []string
	BodyExcerpt string
}

// Forge is the smallest forge boundary the ingest worker needs: plan a
// verified delivery, fetch pull request state and patch, fetch linked issue
// context, and reconcile a check or review publication.
type Forge interface {
	PlanDelivery(delivery *Delivery) (*Plan, error)
	FetchPull(ctx context.Context, installationID int64, owner, repo string, number int) (*PullState, error)
	FetchPullPatch(ctx context.Context, installationID int64, owner, repo string, number int, expectedBase, expectedHead string) ([]byte, error)
	FetchIssue(ctx context.Context, installationID int64, owner, repo string, number int) (*IssueSummary, error)
	ReconcileCheckRun(ctx context.Context, gate PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, checkName, title, summary, conclusion string) (*PublishOutcome, error)
	ReconcilePullReview(ctx context.Context, gate PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, body string, comments []PullReviewComment) (*PublishOutcome, error)
}

// FixFileEdit is one complete post-fix file body committed to a fix branch.
type FixFileEdit struct {
	Path    string
	Content []byte
}

// FixPullRequest creates a branch and pull request carrying deterministic
// fixes. HeadRef is the original PR branch used as the new PR base, HeadSHA
// is the exact reviewed commit the fix branch starts from, and Branch is the
// deterministic idempotency key for the fix branch.
type FixPullRequest struct {
	HeadRef string
	HeadSHA string
	Branch  string
	Title   string
	Body    string
	Files   []FixFileEdit
}

// FixPullForge is the optional write capability behind automatic fix pull
// requests. Only adapters that implement it can file fix PRs.
type FixPullForge interface {
	FetchFileAtRef(ctx context.Context, installationID int64, owner, repo, path, ref string, maxBytes int64) (*FileContent, error)
	CreateFixPull(ctx context.Context, gate PublishGate, installationID int64, owner, repo string, prNumber int, req FixPullRequest) (*PublishOutcome, error)
}

// AsFixPullForge returns the FixPullForge capability of f, or nil when the
// adapter cannot create fix pull requests.
func AsFixPullForge(f Forge) FixPullForge {
	if f == nil {
		return nil
	}
	fp, _ := f.(FixPullForge)
	return fp
}
