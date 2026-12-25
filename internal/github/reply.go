package github

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// IssueComment is the subset of a GitHub issue/PR comment returned by REST.
type IssueComment struct {
	ID      int64  `json:"id"`
	Body    string `json:"body"`
	HTMLURL string `json:"html_url"`
}

// issueCommentRequest creates one issue/PR comment.
type issueCommentRequest struct {
	Body string `json:"body"`
}

// ListIssueComments fetches all comments on an issue or pull request,
// paginating until a short page, so a reconciliation marker on any page is
// found before a reply is posted.
func (c *Client) ListIssueComments(ctx context.Context, installationID int64, owner, repo string, number int) ([]IssueComment, error) {
	var all []IssueComment
	base := repoPath(owner, repo, "issues", strconv.Itoa(number), "comments")
	for page := 1; ; page++ {
		var out []IssueComment
		path := fmt.Sprintf("%s?per_page=100&page=%d", base, page)
		if err := c.doJSON(ctx, installationID, http.MethodGet, path, nil, &out, http.StatusOK); err != nil {
			return nil, err
		}
		all = append(all, out...)
		if len(out) < 100 {
			return all, nil
		}
	}
}

// CreateIssueComment posts one comment on an issue or pull request.
func (c *Client) CreateIssueComment(ctx context.Context, installationID int64, owner, repo string, number int, body string) (*IssueComment, error) {
	var out IssueComment
	path := repoPath(owner, repo, "issues", strconv.Itoa(number), "comments")
	if err := c.doJSON(ctx, installationID, http.MethodPost, path, issueCommentRequest{Body: body}, &out, http.StatusOK, http.StatusCreated); err != nil {
		return nil, err
	}
	return &out, nil
}

// ReconcileIssueComment posts one PR comment reply carrying the DiffOtter
// command marker, reusing any existing comment with the same marker so
// redelivered commands and ambiguous network failures never duplicate
// replies. It fails closed when publishing is not explicitly enabled, when
// the installation lacks issue or pull request write permission, or when the
// pull request head moved past the reviewed head the reply answers for.
func (c *Client) ReconcileIssueComment(
	ctx context.Context,
	gate forge.PublishGate,
	installationID int64,
	owner, repo string,
	prNumber int,
	expectedHead, marker, body string,
) (*forge.PublishOutcome, error) {
	if !gate.GlobalEnabled || !gate.RepoEnabled {
		return nil, forge.ErrPublishDisabled
	}
	// GitHub accepts issue comments with either issues:write or
	// pull_requests:write on a pull request conversation.
	issuesWrite := gate.Permissions != nil && gate.Permissions["issues"] == "write"
	pullsWrite := gate.Permissions != nil && gate.Permissions["pull_requests"] == "write"
	if !issuesWrite && !pullsWrite {
		return nil, fmt.Errorf("%w: issues=write or pull_requests=write required", forge.ErrMissingWritePermission)
	}
	pull, err := c.FetchPull(ctx, installationID, owner, repo, prNumber)
	if err != nil {
		return nil, err
	}
	if pull.HeadSHA != expectedHead || pull.State != "open" || pull.Draft {
		return nil, fmt.Errorf("%w: got head=%s state=%s draft=%t", forge.ErrHeadSuperseded, pull.HeadSHA, pull.State, pull.Draft)
	}
	if !strings.Contains(body, marker) {
		body = strings.TrimSpace(body) + "\n\n" + marker
	}
	existing, err := c.ListIssueComments(ctx, installationID, owner, repo, prNumber)
	if err != nil {
		return nil, err
	}
	for _, comment := range existing {
		if strings.Contains(comment.Body, marker) {
			return &forge.PublishOutcome{
				ExternalID: strconv.FormatInt(comment.ID, 10),
				URL:        comment.HTMLURL,
				Reconciled: true,
				Marker:     marker,
			}, nil
		}
	}
	created, err := c.CreateIssueComment(ctx, installationID, owner, repo, prNumber, body)
	if err != nil {
		return nil, writeOutcomeError(err)
	}
	return &forge.PublishOutcome{
		ExternalID: strconv.FormatInt(created.ID, 10),
		URL:        created.HTMLURL,
		Reconciled: false,
		Marker:     marker,
	}, nil
}

var _ forge.IssueCommentReplier = (*Client)(nil)
