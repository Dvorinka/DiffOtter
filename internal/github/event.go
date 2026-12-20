package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	maxActionLength     = 64
	maxRefLength        = 255
	maxRepoNameLength   = 200
	maxRepositoryLength = 5000
)

var (
	// ErrInvalidEventPayload means a delivery payload is missing required
	// fields or has invalid field values.
	ErrInvalidEventPayload = errors.New("invalid GitHub event payload")
)

// Repository identifies a GitHub repository in a webhook payload.
type Repository struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
}

// PullRequest is the bounded pull request state extracted from a delivery.
type PullRequest struct {
	Number  int    `json:"number"`
	State   string `json:"state"`
	Draft   bool   `json:"draft"`
	Merged  bool   `json:"merged"`
	BaseRef string `json:"baseRef"`
	BaseSHA string `json:"baseSha"`
	HeadRef string `json:"headRef"`
	HeadSHA string `json:"headSha"`
}

// PullRequestEvent is the normalized subset of a pull_request delivery.
type PullRequestEvent struct {
	Action         string
	InstallationID int64
	Repository     Repository
	PullRequest    PullRequest
}

// ShouldAutoReview reports whether the event should create a review run under
// the default lifecycle: opened, reopened, ready for review, or synchronize
// for an open, non-draft pull request.
func (e *PullRequestEvent) ShouldAutoReview() bool {
	if e == nil || e.PullRequest.Draft || e.PullRequest.State != "open" {
		return false
	}
	switch e.Action {
	case "opened", "reopened", "ready_for_review", "synchronize":
		return true
	default:
		return false
	}
}

// InstallationEvent is the normalized subset of an installation delivery.
type InstallationEvent struct {
	Action              string
	InstallationID      int64
	RepositorySelection string
	Repositories        []Repository
}

// ShouldCancelWork reports whether the installation event removes access to
// the installation and requires pending work to stop.
func (e *InstallationEvent) ShouldCancelWork() bool {
	return e != nil && (e.Action == "deleted" || e.Action == "suspend")
}

// ParsePullRequestEvent parses and validates a pull_request delivery body.
// Unknown fields are ignored because GitHub payloads carry much more state
// than DiffOtter uses; the event is only a trigger to fetch current state.
func ParsePullRequestEvent(body []byte) (*PullRequestEvent, error) {
	var raw struct {
		Action       string `json:"action"`
		Installation *struct {
			ID int64 `json:"id"`
		} `json:"installation"`
		Repository  *Repository `json:"repository"`
		PullRequest *struct {
			Number int    `json:"number"`
			State  string `json:"state"`
			Draft  bool   `json:"draft"`
			Merged bool   `json:"merged"`
			Base   *struct {
				Ref string `json:"ref"`
				SHA string `json:"sha"`
			} `json:"base"`
			Head *struct {
				Ref string `json:"ref"`
				SHA string `json:"sha"`
			} `json:"head"`
		} `json:"pull_request"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, invalidEvent("payload is not valid JSON")
	}
	if err := validateAction(raw.Action); err != nil {
		return nil, err
	}
	if raw.Installation == nil || raw.Installation.ID <= 0 {
		return nil, invalidEvent("installation.id is required")
	}
	if raw.Repository == nil {
		return nil, invalidEvent("repository is required")
	}
	if err := validateRepository(*raw.Repository, "repository"); err != nil {
		return nil, err
	}
	if raw.PullRequest == nil {
		return nil, invalidEvent("pull_request is required")
	}
	if raw.PullRequest.Number <= 0 {
		return nil, invalidEvent("pull_request.number must be positive")
	}
	if raw.PullRequest.State != "open" && raw.PullRequest.State != "closed" {
		return nil, invalidEvent("pull_request.state must be open or closed")
	}
	if raw.PullRequest.Base == nil || raw.PullRequest.Head == nil {
		return nil, invalidEvent("pull_request base and head are required")
	}
	if err := validateRef(raw.PullRequest.Base.Ref, "pull_request.base.ref"); err != nil {
		return nil, err
	}
	if err := validateRef(raw.PullRequest.Head.Ref, "pull_request.head.ref"); err != nil {
		return nil, err
	}
	if err := validateCommitSHA(raw.PullRequest.Base.SHA, "pull_request.base.sha"); err != nil {
		return nil, err
	}
	if err := validateCommitSHA(raw.PullRequest.Head.SHA, "pull_request.head.sha"); err != nil {
		return nil, err
	}
	return &PullRequestEvent{
		Action:         raw.Action,
		InstallationID: raw.Installation.ID,
		Repository:     *raw.Repository,
		PullRequest: PullRequest{
			Number:  raw.PullRequest.Number,
			State:   raw.PullRequest.State,
			Draft:   raw.PullRequest.Draft,
			Merged:  raw.PullRequest.Merged,
			BaseRef: raw.PullRequest.Base.Ref,
			BaseSHA: raw.PullRequest.Base.SHA,
			HeadRef: raw.PullRequest.Head.Ref,
			HeadSHA: raw.PullRequest.Head.SHA,
		},
	}, nil
}

// ParseInstallationEvent parses and validates an installation delivery body.
func ParseInstallationEvent(body []byte) (*InstallationEvent, error) {
	var raw struct {
		Action       string `json:"action"`
		Installation *struct {
			ID int64 `json:"id"`
		} `json:"installation"`
		RepositorySelection string       `json:"repository_selection"`
		Repositories        []Repository `json:"repositories"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, invalidEvent("payload is not valid JSON")
	}
	if err := validateAction(raw.Action); err != nil {
		return nil, err
	}
	if raw.Installation == nil || raw.Installation.ID <= 0 {
		return nil, invalidEvent("installation.id is required")
	}
	switch raw.RepositorySelection {
	case "", "all", "selected":
	default:
		return nil, invalidEvent("repository_selection must be all or selected")
	}
	if len(raw.Repositories) > maxRepositoryLength {
		return nil, invalidEvent("repositories exceeds %d entries", maxRepositoryLength)
	}
	seen := make(map[int64]struct{}, len(raw.Repositories))
	for i, repo := range raw.Repositories {
		if err := validateRepository(repo, fmt.Sprintf("repositories[%d]", i)); err != nil {
			return nil, err
		}
		if _, exists := seen[repo.ID]; exists {
			return nil, invalidEvent("repositories[%d].id %d is duplicated", i, repo.ID)
		}
		seen[repo.ID] = struct{}{}
	}
	return &InstallationEvent{
		Action:              raw.Action,
		InstallationID:      raw.Installation.ID,
		RepositorySelection: raw.RepositorySelection,
		Repositories:        raw.Repositories,
	}, nil
}

func invalidEvent(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidEventPayload, fmt.Sprintf(format, args...))
}

func validateAction(action string) error {
	if action == "" || len(action) > maxActionLength {
		return invalidEvent("action must be 1-%d characters", maxActionLength)
	}
	for i := 0; i < len(action); i++ {
		c := action[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
			continue
		}
		return invalidEvent("action %q is not a valid token", action)
	}
	return nil
}

func validateRepository(repo Repository, field string) error {
	if repo.ID <= 0 {
		return invalidEvent("%s.id must be positive", field)
	}
	name := repo.FullName
	if name == "" || len(name) > maxRepoNameLength {
		return invalidEvent("%s.full_name must be 1-%d characters", field, maxRepoNameLength)
	}
	owner, repoName, ok := strings.Cut(name, "/")
	if !ok || strings.Contains(repoName, "/") || !validRepoPart(owner) || !validRepoPart(repoName) {
		return invalidEvent("%s.full_name %q is not owner/name", field, name)
	}
	return nil
}

func validRepoPart(part string) bool {
	if part == "" || len(part) > 100 || part == "." || part == ".." {
		return false
	}
	for i := 0; i < len(part); i++ {
		c := part[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func validateRef(ref, field string) error {
	if ref == "" || len(ref) > maxRefLength {
		return invalidEvent("%s must be 1-%d characters", field, maxRefLength)
	}
	for i := 0; i < len(ref); i++ {
		if ref[i] <= ' ' || ref[i] == 0x7f {
			return invalidEvent("%s contains whitespace or control characters", field)
		}
	}
	return nil
}

func validateCommitSHA(sha, field string) error {
	if len(sha) != 40 && len(sha) != 64 {
		return invalidEvent("%s must be a 40 or 64 character hex commit SHA", field)
	}
	for i := 0; i < len(sha); i++ {
		c := sha[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			continue
		}
		return invalidEvent("%s must be a lowercase hex commit SHA", field)
	}
	return nil
}
