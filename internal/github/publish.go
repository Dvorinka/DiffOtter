package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

var (
	// ErrPublishDisabled fails closed when global or repository-level
	// publishing opt-in is not explicitly enabled (shadow mode invariant).
	ErrPublishDisabled = errors.New("github publish is disabled (shadow mode)")
	// ErrMissingWritePermission fails closed when the installation lacks the
	// required write permission for the requested publication mode.
	ErrMissingWritePermission = errors.New("github installation lacks required write permission")
	// ErrHeadSuperseded fails closed when the pull request head changed or
	// the pull request is no longer open and ready for review.
	ErrHeadSuperseded = errors.New("pull request head superseded or not open")
)

// PublishMarker embeds an idempotent reconciliation identifier in published
// GitHub check summaries and pull request reviews so ambiguous timeouts never
// produce duplicate external objects.
func PublishMarker(runID, headSHA string) string {
	return fmt.Sprintf("<!-- diffotter:run=%s:head=%s -->", runID, headSHA)
}

// PublishGate controls explicit opt-in for external GitHub writes.
type PublishGate struct {
	GlobalEnabled bool
	RepoEnabled   bool
	Permissions   map[string]string
}

func (g PublishGate) check(permission string) error {
	if !g.GlobalEnabled || !g.RepoEnabled {
		return ErrPublishDisabled
	}
	if g.Permissions == nil || g.Permissions[permission] != "write" {
		return fmt.Errorf("%w: %s=write required", ErrMissingWritePermission, permission)
	}
	return nil
}

// CheckRunOutput is the bounded summary payload attached to a GitHub check run.
type CheckRunOutput struct {
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Text    string `json:"text,omitempty"`
}

// CheckRunRequest creates or updates a GitHub check run.
type CheckRunRequest struct {
	Name       string         `json:"name,omitempty"`
	HeadSHA    string         `json:"head_sha,omitempty"`
	Status     string         `json:"status,omitempty"`
	Conclusion string         `json:"conclusion,omitempty"`
	ExternalID string         `json:"external_id,omitempty"`
	Output     CheckRunOutput `json:"output"`
}

// CheckRun is the subset of a GitHub check run returned by the REST API.
type CheckRun struct {
	ID         int64          `json:"id"`
	Name       string         `json:"name"`
	HeadSHA    string         `json:"head_sha"`
	Status     string         `json:"status"`
	Conclusion string         `json:"conclusion"`
	ExternalID string         `json:"external_id"`
	HTMLURL    string         `json:"html_url"`
	Output     CheckRunOutput `json:"output"`
}

// PullReviewComment is a single inline review comment attached to a PR review.
type PullReviewComment struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Side string `json:"side,omitempty"`
	Body string `json:"body"`
}

// PullReviewRequest creates a GitHub pull request review.
type PullReviewRequest struct {
	CommitID string              `json:"commit_id,omitempty"`
	Body     string              `json:"body"`
	Event    string              `json:"event"` // COMMENT, APPROVE, REQUEST_CHANGES
	Comments []PullReviewComment `json:"comments,omitempty"`
}

// PullReview is the subset of a GitHub pull request review returned by REST.
type PullReview struct {
	ID       int64  `json:"id"`
	CommitID string `json:"commit_id"`
	Body     string `json:"body"`
	State    string `json:"state"`
	HTMLURL  string `json:"html_url"`
}

// PublishOutcome records the reconciled external GitHub object reference.
type PublishOutcome struct {
	ExternalID string
	URL        string
	Reconciled bool
	Marker     string
}

func (c *Client) doJSON(ctx context.Context, installationID int64, method, path string, reqBody, respOut any, wantStatuses ...int) error {
	var bodyReader io.Reader
	if reqBody != nil {
		encoded, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("encode github request: %w", err)
		}
		bodyReader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL()+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != nil {
		token, err := c.Token(ctx, installationID)
		if err != nil {
			return fmt.Errorf("github token: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("github request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	ok := false
	for _, want := range wantStatuses {
		if resp.StatusCode == want {
			ok = true
			break
		}
	}
	if !ok {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%w: %d", ErrUnexpectedStatus, resp.StatusCode)
	}
	if respOut == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8*1024*1024)).Decode(respOut); err != nil {
		return fmt.Errorf("%w: %v", ErrMalformedResponse, err)
	}
	return nil
}

// ListCheckRuns fetches check runs recorded for one commit SHA.
func (c *Client) ListCheckRuns(ctx context.Context, installationID int64, owner, repo, headSHA string) ([]CheckRun, error) {
	var raw struct {
		CheckRuns []CheckRun `json:"check_runs"`
	}
	path := repoPath(owner, repo, "commits", url.PathEscape(headSHA), "check-runs") + "?per_page=100"
	if err := c.doJSON(ctx, installationID, http.MethodGet, path, nil, &raw, http.StatusOK); err != nil {
		return nil, err
	}
	return raw.CheckRuns, nil
}

// CreateCheckRun creates one check run for a commit SHA.
func (c *Client) CreateCheckRun(ctx context.Context, installationID int64, owner, repo string, req CheckRunRequest) (*CheckRun, error) {
	var out CheckRun
	path := repoPath(owner, repo, "check-runs")
	if err := c.doJSON(ctx, installationID, http.MethodPost, path, req, &out, http.StatusOK, http.StatusCreated); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateCheckRun updates an existing check run by external ID.
func (c *Client) UpdateCheckRun(ctx context.Context, installationID int64, owner, repo string, checkRunID int64, req CheckRunRequest) (*CheckRun, error) {
	var out CheckRun
	path := repoPath(owner, repo, "check-runs", strconv.FormatInt(checkRunID, 10))
	if err := c.doJSON(ctx, installationID, http.MethodPatch, path, req, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListPullReviews fetches existing reviews on a pull request.
func (c *Client) ListPullReviews(ctx context.Context, installationID int64, owner, repo string, number int) ([]PullReview, error) {
	var out []PullReview
	path := repoPath(owner, repo, "pulls", strconv.Itoa(number), "reviews") + "?per_page=100"
	if err := c.doJSON(ctx, installationID, http.MethodGet, path, nil, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return out, nil
}

// CreatePullReview posts one pull request review.
func (c *Client) CreatePullReview(ctx context.Context, installationID int64, owner, repo string, number int, req PullReviewRequest) (*PullReview, error) {
	var out PullReview
	path := repoPath(owner, repo, "pulls", strconv.Itoa(number), "reviews")
	if err := c.doJSON(ctx, installationID, http.MethodPost, path, req, &out, http.StatusOK, http.StatusCreated); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) preflightOpenHead(ctx context.Context, installationID int64, owner, repo string, prNumber int, headSHA string) error {
	pull, err := c.FetchPull(ctx, installationID, owner, repo, prNumber)
	if err != nil {
		return err
	}
	if pull.HeadSHA != headSHA || pull.State != "open" || pull.Draft {
		return fmt.Errorf("%w: got head=%s state=%s draft=%t", ErrHeadSuperseded, pull.HeadSHA, pull.State, pull.Draft)
	}
	return nil
}

// ReconcileCheckRun publishes or updates a single advisory check run tied to
// (runID, headSHA). It fails closed when publishing is disabled, write scope
// is absent, or the PR head has moved. If a check run with the same marker or
// external ID already exists, it updates that object instead of creating a
// duplicate.
func (c *Client) ReconcileCheckRun(
	ctx context.Context,
	gate PublishGate,
	installationID int64,
	owner, repo string,
	prNumber int,
	runID, headSHA, checkName, title, summary, conclusion string,
) (*PublishOutcome, error) {
	if err := gate.check("checks"); err != nil {
		return nil, err
	}
	if err := c.preflightOpenHead(ctx, installationID, owner, repo, prNumber, headSHA); err != nil {
		return nil, err
	}
	marker := PublishMarker(runID, headSHA)
	if !strings.Contains(summary, marker) {
		summary = strings.TrimSpace(summary) + "\n\n" + marker
	}
	existing, err := c.ListCheckRuns(ctx, installationID, owner, repo, headSHA)
	if err != nil {
		return nil, err
	}
	req := CheckRunRequest{
		Name:       checkName,
		HeadSHA:    headSHA,
		Status:     "completed",
		Conclusion: conclusion,
		ExternalID: runID,
		Output: CheckRunOutput{
			Title:   title,
			Summary: summary,
		},
	}
	for _, cr := range existing {
		if cr.ExternalID == runID || strings.Contains(cr.Output.Summary, marker) {
			updated, err := c.UpdateCheckRun(ctx, installationID, owner, repo, cr.ID, CheckRunRequest{
				Status:     req.Status,
				Conclusion: req.Conclusion,
				ExternalID: req.ExternalID,
				Output:     req.Output,
			})
			if err != nil {
				return nil, err
			}
			return &PublishOutcome{
				ExternalID: strconv.FormatInt(updated.ID, 10),
				URL:        updated.HTMLURL,
				Reconciled: true,
				Marker:     marker,
			}, nil
		}
	}
	created, err := c.CreateCheckRun(ctx, installationID, owner, repo, req)
	if err != nil {
		return nil, err
	}
	return &PublishOutcome{
		ExternalID: strconv.FormatInt(created.ID, 10),
		URL:        created.HTMLURL,
		Reconciled: false,
		Marker:     marker,
	}, nil
}

// ReconcilePullReview posts one COMMENT pull request review for (runID,
// headSHA), reusing any existing review carrying the matching DiffOtter marker
// so retries after ambiguous network failures never duplicate review posts.
func (c *Client) ReconcilePullReview(
	ctx context.Context,
	gate PublishGate,
	installationID int64,
	owner, repo string,
	prNumber int,
	runID, headSHA, body string,
	comments []PullReviewComment,
) (*PublishOutcome, error) {
	if err := gate.check("pull_requests"); err != nil {
		return nil, err
	}
	if err := c.preflightOpenHead(ctx, installationID, owner, repo, prNumber, headSHA); err != nil {
		return nil, err
	}
	marker := PublishMarker(runID, headSHA)
	if !strings.Contains(body, marker) {
		body = strings.TrimSpace(body) + "\n\n" + marker
	}
	existing, err := c.ListPullReviews(ctx, installationID, owner, repo, prNumber)
	if err != nil {
		return nil, err
	}
	for _, rev := range existing {
		if rev.CommitID == headSHA && strings.Contains(rev.Body, marker) {
			return &PublishOutcome{
				ExternalID: strconv.FormatInt(rev.ID, 10),
				URL:        rev.HTMLURL,
				Reconciled: true,
				Marker:     marker,
			}, nil
		}
	}
	created, err := c.CreatePullReview(ctx, installationID, owner, repo, prNumber, PullReviewRequest{
		CommitID: headSHA,
		Body:     body,
		Event:    "COMMENT",
		Comments: comments,
	})
	if err != nil {
		return nil, err
	}
	return &PublishOutcome{
		ExternalID: strconv.FormatInt(created.ID, 10),
		URL:        created.HTMLURL,
		Reconciled: false,
		Marker:     marker,
	}, nil
}
