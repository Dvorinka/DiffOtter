package forgejo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const defaultHTTPTimeout = 30 * time.Second

func defaultHTTPClient() *http.Client {
	return forge.NoRedirectHTTPClient(nil, defaultHTTPTimeout)
}

// TokenFunc returns the Forgejo API token for a repository (installationID).
type TokenFunc func(ctx context.Context, installationID int64) (string, error)

// Client is a bounded Forgejo REST API v1 client for shadow reads. Forgejo is
// always self-managed; the operator configures the base URL (scheme, host and
// optional path prefix) via DIFFOTTER_FORGEJO_API_URL.
type Client struct {
	BaseURL       string
	HTTP          *http.Client
	Token         TokenFunc
	MaxPatchBytes int64
}

func (c *Client) httpClient() *http.Client {
	return forge.NoRedirectHTTPClient(c.HTTP, defaultHTTPTimeout)
}

func (c *Client) baseURL() string {
	return strings.TrimRight(c.BaseURL, "/")
}

func shouldRetryStatus(status int, retryAfter string) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	case http.StatusForbidden:
		return strings.TrimSpace(retryAfter) != ""
	default:
		return false
	}
}

func retryDelay(attempt int, retryAfter string) time.Duration {
	if secs, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && secs > 0 {
		d := time.Duration(secs) * time.Second
		if d > 5*time.Second {
			return 5 * time.Second
		}
		return d
	}
	d := time.Duration(1<<attempt) * 150 * time.Millisecond
	if d > 2*time.Second {
		return 2 * time.Second
	}
	return d
}

func (c *Client) doGet(ctx context.Context, installationID int64, path string, out any) error {
	const maxAttempts = 3
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL()+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "application/json")
		if c.Token != nil {
			token, err := c.Token(ctx, installationID)
			if err != nil {
				return fmt.Errorf("forgejo token: %w", err)
			}
			req.Header.Set("Authorization", "token "+token)
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			lastErr = fmt.Errorf("forgejo request: %w", err)
			if ctx.Err() != nil || attempt == maxAttempts-1 {
				return lastErr
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(retryDelay(attempt, "")):
				continue
			}
		}
		if resp.StatusCode != http.StatusOK {
			retryAfter := resp.Header.Get("Retry-After")
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			lastErr = &forge.StatusError{Code: resp.StatusCode}
			if !shouldRetryStatus(resp.StatusCode, retryAfter) || attempt == maxAttempts-1 {
				return lastErr
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(retryDelay(attempt, retryAfter)):
				continue
			}
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
		_ = resp.Body.Close()
		if readErr != nil {
			return fmt.Errorf("%w: %v", forge.ErrMalformedResponse, readErr)
		}
		if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") || bytes.HasPrefix(bytes.TrimSpace(raw), []byte("<")) {
			return fmt.Errorf("%w: received HTML instead of JSON (check auth token or API base URL)", forge.ErrMalformedResponse)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("%w: %v", forge.ErrMalformedResponse, err)
		}
		return nil
	}
	return lastErr
}

// doGetRaw fetches a raw (non-JSON) response body with a hard size cap. It
// returns the body bytes and whether the cap was hit (truncated).
func (c *Client) doGetRaw(ctx context.Context, installationID int64, path string, maxBytes int64) ([]byte, bool, error) {
	const maxAttempts = 3
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL()+path, nil)
		if err != nil {
			return nil, false, err
		}
		if c.Token != nil {
			token, err := c.Token(ctx, installationID)
			if err != nil {
				return nil, false, fmt.Errorf("forgejo token: %w", err)
			}
			req.Header.Set("Authorization", "token "+token)
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			lastErr = fmt.Errorf("forgejo request: %w", err)
			if ctx.Err() != nil || attempt == maxAttempts-1 {
				return nil, false, lastErr
			}
			select {
			case <-ctx.Done():
				return nil, false, ctx.Err()
			case <-time.After(retryDelay(attempt, "")):
				continue
			}
		}
		if resp.StatusCode != http.StatusOK {
			retryAfter := resp.Header.Get("Retry-After")
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			lastErr = &forge.StatusError{Code: resp.StatusCode}
			if !shouldRetryStatus(resp.StatusCode, retryAfter) || attempt == maxAttempts-1 {
				return nil, false, lastErr
			}
			select {
			case <-ctx.Done():
				return nil, false, ctx.Err()
			case <-time.After(retryDelay(attempt, retryAfter)):
				continue
			}
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
		_ = resp.Body.Close()
		if err != nil {
			return nil, false, fmt.Errorf("forgejo read: %w", err)
		}
		truncated := int64(len(body)) > maxBytes
		if truncated {
			body = body[:maxBytes]
		}
		return body, truncated, nil
	}
	return nil, false, lastErr
}

// repoPath builds a Forgejo API path scoped to owner/repo.
func repoPath(owner, repo string, parts ...string) string {
	segs := []string{"repos", url.PathEscape(owner), url.PathEscape(repo)}
	segs = append(segs, parts...)
	return "/" + strings.Join(segs, "/")
}

// pullResponse is the subset of the Forgejo single-PR response the adapter
// needs. Forgejo (like Gitea) returns head.sha, base.sha and merge_base.
type pullResponse struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	State     string `json:"state"`
	Draft     bool   `json:"draft"`
	HTMLURL   string `json:"html_url"`
	MergeBase string `json:"merge_base"`
	User      struct {
		Login string `json:"login"`
	} `json:"user"`
	Head struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"base"`
}

// FetchPull fetches the current pull request state from Forgejo. The
// installationID is the Forgejo repository ID (Forgejo has no installation
// concept; the repo ID scopes the token lookup). BaseSHA and HeadSHA come
// from the API response, not from the webhook payload.
func (c *Client) FetchPull(ctx context.Context, installationID int64, owner, repo string, number int) (*forge.PullState, error) {
	var raw pullResponse
	path := repoPath(owner, repo, "pulls", strconv.Itoa(number))
	if err := c.doGet(ctx, installationID, path, &raw); err != nil {
		return nil, err
	}
	if raw.Head.SHA == "" {
		return nil, forge.ErrMalformedResponse
	}
	state := raw.State
	switch state {
	case "open":
		state = "open"
	case "closed":
		state = "closed"
	default:
		return nil, fmt.Errorf("%w: unexpected pull state %q", forge.ErrMalformedResponse, raw.State)
	}
	title := strings.TrimSpace(raw.Title)
	if len(title) > 512 {
		title = title[:512]
	}
	body := strings.TrimSpace(raw.Body)
	if len(body) > 16384 {
		body = body[:16384]
	}
	return &forge.PullState{
		Number:  raw.Number,
		Title:   title,
		Body:    body,
		Author:  strings.TrimSpace(raw.User.Login),
		HTMLURL: strings.TrimSpace(raw.HTMLURL),
		State:   state,
		Draft:   raw.Draft,
		HeadSHA: raw.Head.SHA,
		BaseSHA: raw.Base.SHA,
		HeadRef: raw.Head.Ref,
		BaseRef: raw.Base.Ref,
	}, nil
}

// FetchIssue fetches bounded metadata for one same-repo Forgejo issue.
func (c *Client) FetchIssue(ctx context.Context, installationID int64, owner, repo string, number int) (*forge.IssueSummary, error) {
	if number <= 0 {
		return nil, nil
	}
	var raw struct {
		Number      int    `json:"number"`
		Title       string `json:"title"`
		State       string `json:"state"`
		HTMLURL     string `json:"html_url"`
		Body        string `json:"body"`
		PullRequest *struct {
			HTMLURL string `json:"html_url"`
		} `json:"pull_request"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	path := repoPath(owner, repo, "issues", strconv.Itoa(number))
	if err := c.doGet(ctx, installationID, path, &raw); err != nil {
		return nil, err
	}
	if raw.PullRequest != nil {
		return nil, nil
	}
	title := strings.TrimSpace(raw.Title)
	if len(title) > 512 {
		title = title[:512]
	}
	excerpt := strings.TrimSpace(raw.Body)
	if len(excerpt) > 2048 {
		excerpt = excerpt[:2048]
	}
	labels := make([]string, 0, len(raw.Labels))
	for _, lbl := range raw.Labels {
		if name := strings.TrimSpace(lbl.Name); name != "" {
			labels = append(labels, name)
		}
		if len(labels) >= 8 {
			break
		}
	}
	state := raw.State
	switch state {
	case "open":
		state = "open"
	case "closed":
		state = "closed"
	}
	return &forge.IssueSummary{
		Number:      raw.Number,
		Title:       title,
		State:       state,
		HTMLURL:     strings.TrimSpace(raw.HTMLURL),
		Labels:      labels,
		BodyExcerpt: excerpt,
	}, nil
}

// forgejoFile is one entry from the paginated PR files endpoint. Forgejo (like
// Gitea) returns file metadata without inline patch content; the actual diff
// comes from the .diff endpoint.
type forgejoFile struct {
	Filename         string `json:"filename"`
	PreviousFilename string `json:"previous_filename"`
	Status           string `json:"status"`
	Additions        int    `json:"additions"`
	Deletions        int    `json:"deletions"`
}

// FetchPullPatch fetches the pull request diff from Forgejo. It first
// paginates the files endpoint to enumerate changed files and detect
// too-large conditions early, then fetches the full unified diff from the
// .diff endpoint with a hard size cap. When expectedBase or expectedHead is
// non-empty, the pull is re-fetched after the diff and a base/head/open/draft
// change fails closed with ErrPullChanged, so the returned patch belongs to
// one exact pair. A truncated (too-large) diff is treated as incomplete,
// never clean.
func (c *Client) FetchPullPatch(ctx context.Context, installationID int64, owner, repo string, number int, expectedBase, expectedHead string) ([]byte, error) {
	maxBytes := c.MaxPatchBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxWebhookBytes
	}
	// Paginate the files endpoint to enumerate changed files. This detects
	// too-large conditions (too many files) before fetching the full diff and
	// provides a bounded cross-check on the diff scope.
	filesPath := repoPath(owner, repo, "pulls", strconv.Itoa(number), "files")
	totalFiles := 0
	for page := 1; ; page++ {
		var rawPage json.RawMessage
		path := fmt.Sprintf("%s?page=%d&limit=50", filesPath, page)
		if err := c.doGet(ctx, installationID, path, &rawPage); err != nil {
			return nil, err
		}
		trimmed := bytes.TrimSpace(rawPage)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("[]")) {
			break
		}
		if trimmed[0] != '[' {
			if page > 1 && bytes.Equal(trimmed, []byte("{}")) {
				break
			}
			return nil, fmt.Errorf("%w: expected JSON array of pull files", forge.ErrMalformedResponse)
		}
		var files []forgejoFile
		if err := json.Unmarshal(trimmed, &files); err != nil {
			return nil, fmt.Errorf("%w: %v", forge.ErrMalformedResponse, err)
		}
		totalFiles += len(files)
		if len(files) < 50 {
			break
		}
		if totalFiles > 5000 {
			return nil, forge.ErrPatchTooLarge
		}
	}
	// Fetch the full unified diff from the .diff endpoint with a hard cap.
	diffPath := repoPath(owner, repo, "pulls", strconv.Itoa(number)) + ".diff"
	diff, truncated, err := c.doGetRaw(ctx, installationID, diffPath, maxBytes)
	if err != nil {
		return nil, err
	}
	if truncated {
		return nil, forge.ErrPatchTooLarge
	}
	if len(diff) == 0 && totalFiles > 0 {
		return nil, fmt.Errorf("%w: empty diff for %d changed files", forge.ErrPatchUnavailable, totalFiles)
	}
	if expectedBase != "" || expectedHead != "" {
		current, err := c.FetchPull(ctx, installationID, owner, repo, number)
		if err != nil {
			return nil, err
		}
		if (expectedHead != "" && current.HeadSHA != expectedHead) ||
			(expectedBase != "" && current.BaseSHA != expectedBase) ||
			current.State != "open" || current.Draft {
			return nil, forge.ErrPullChanged
		}
	}
	return diff, nil
}

// ReconcileCheckRun fails closed: Forgejo shadow mode never writes check
// results. Publishing stays gated through the shared publish coordinator.
func (c *Client) ReconcileCheckRun(ctx context.Context, gate forge.PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, checkName, title, summary, conclusion string) (*forge.PublishOutcome, error) {
	return nil, forge.ErrPublishDisabled
}

// ReconcilePullReview fails closed: Forgejo shadow mode never posts notes or
// reviews. Publishing stays gated through the shared publish coordinator.
func (c *Client) ReconcilePullReview(ctx context.Context, gate forge.PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, body string, comments []forge.PullReviewComment) (*forge.PublishOutcome, error) {
	return nil, forge.ErrPublishDisabled
}

// PlanDelivery classifies a verified Forgejo delivery.
func (c *Client) PlanDelivery(delivery *forge.Delivery) (*forge.Plan, error) {
	return PlanDelivery(delivery)
}

var _ forge.Forge = (*Client)(nil)
