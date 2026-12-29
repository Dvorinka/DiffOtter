package bitbucket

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

// TokenFunc returns the Bitbucket Cloud API token for a repository
// (installationID). Bitbucket Cloud supports Bearer token (workspace or
// repository access token) and Basic auth (app password); this adapter uses
// Bearer tokens via DIFFOTTER_BITBUCKET_TOKEN.
// See https://developer.atlassian.com/cloud/bitbucket/rest/
type TokenFunc func(ctx context.Context, installationID int64) (string, error)

// Client is a bounded Bitbucket Cloud REST API v2 client for shadow reads.
// The default base is https://api.bitbucket.org/2.0; tests and self-managed
// proxies can override it via DIFFOTTER_BITBUCKET_API_URL. Bitbucket Data
// Center is out of scope.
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
	if c.BaseURL == "" {
		return DefaultAPIBaseURL
	}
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
				return fmt.Errorf("bitbucket token: %w", err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			lastErr = fmt.Errorf("bitbucket request: %w", err)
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
				return nil, false, fmt.Errorf("bitbucket token: %w", err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			lastErr = fmt.Errorf("bitbucket request: %w", err)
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
			return nil, false, fmt.Errorf("bitbucket read: %w", err)
		}
		truncated := int64(len(body)) > maxBytes
		if truncated {
			body = body[:maxBytes]
		}
		return body, truncated, nil
	}
	return nil, false, lastErr
}

// doGetFollowNext fetches a paginated Bitbucket Cloud API resource by
// following "next" links, decoding each page's "values" array into out.
// Bitbucket Cloud pagination uses "next" links rather than page numbers; the
// client follows them up to maxPages to bound the request count.
// See https://developer.atlassian.com/cloud/bitbucket/rest/
func (c *Client) doGetFollowNext(ctx context.Context, installationID int64, path string, maxPages int, handle func(values []json.RawMessage) error) error {
	next := c.baseURL() + path
	for page := 0; page < maxPages; page++ {
		var envelope struct {
			Values []json.RawMessage `json:"values"`
			Next   string            `json:"next"`
		}
		// next links are absolute URLs on the same API base; strip the base
		// for doGet and fail closed if a link tries to escape the base host.
		rel := next
		if strings.HasPrefix(next, "http://") || strings.HasPrefix(next, "https://") {
			base := c.baseURL()
			if next != base && !strings.HasPrefix(next, base+"/") {
				return fmt.Errorf("%w: pagination next link escapes API base", forge.ErrMalformedResponse)
			}
			rel = strings.TrimPrefix(next, base)
		}
		if !strings.HasPrefix(rel, "/") {
			rel = "/" + rel
		}
		if err := c.doGet(ctx, installationID, rel, &envelope); err != nil {
			return err
		}
		if err := handle(envelope.Values); err != nil {
			return err
		}
		if envelope.Next == "" {
			return nil
		}
		next = envelope.Next
	}
	return fmt.Errorf("%w: pagination exceeded %d pages", forge.ErrPatchTooLarge, maxPages)
}

// repoPath builds a Bitbucket Cloud API path scoped to workspace/repo_slug.
func repoPath(workspace, repoSlug string, parts ...string) string {
	segs := []string{"repositories", url.PathEscape(workspace), url.PathEscape(repoSlug)}
	segs = append(segs, parts...)
	return "/" + strings.Join(segs, "/")
}

// pullResponse is the subset of the Bitbucket Cloud single-PR response the
// adapter needs. See
// https://developer.atlassian.com/cloud/bitbucket/rest/api-group-pullrequests/
type pullResponse struct {
	ID          int    `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	State       string `json:"state"`
	Author      struct {
		Username    string `json:"username"`
		Nickname    string `json:"nickname"`
		DisplayName string `json:"display_name"`
	} `json:"author"`
	Source struct {
		Branch struct {
			Name string `json:"name"`
		} `json:"branch"`
		Commit struct {
			Hash string `json:"hash"`
		} `json:"commit"`
	} `json:"source"`
	Destination struct {
		Branch struct {
			Name string `json:"name"`
		} `json:"branch"`
		Commit struct {
			Hash string `json:"hash"`
		} `json:"commit"`
	} `json:"destination"`
	Links struct {
		HTML struct {
			Href string `json:"href"`
		} `json:"html"`
	} `json:"links"`
}

// FetchPull fetches the current pull request state from Bitbucket Cloud. The
// installationID is the deterministic int64 derived from the repository UUID
// (Bitbucket Cloud has no installation concept; the repo UUID scopes the
// token lookup). BaseSHA and HeadSHA come from the API response, not from the
// webhook payload.
func (c *Client) FetchPull(ctx context.Context, installationID int64, owner, repo string, number int) (*forge.PullState, error) {
	var raw pullResponse
	path := repoPath(owner, repo, "pullrequests", strconv.Itoa(number))
	if err := c.doGet(ctx, installationID, path, &raw); err != nil {
		return nil, err
	}
	headSHA := strings.TrimSpace(raw.Source.Commit.Hash)
	if headSHA == "" {
		return nil, forge.ErrMalformedResponse
	}
	baseSHA := strings.TrimSpace(raw.Destination.Commit.Hash)
	state := strings.ToUpper(strings.TrimSpace(raw.State))
	mappedState, ok := stateMap[state]
	if !ok {
		return nil, fmt.Errorf("%w: unexpected pull state %q", forge.ErrMalformedResponse, raw.State)
	}
	title := strings.TrimSpace(raw.Title)
	if len(title) > 512 {
		title = title[:512]
	}
	body := strings.TrimSpace(raw.Description)
	if len(body) > 16384 {
		body = body[:16384]
	}
	author := firstNonEmpty(raw.Author.Username, raw.Author.Nickname, raw.Author.DisplayName)
	return &forge.PullState{
		Number:  raw.ID,
		Title:   title,
		Body:    body,
		Author:  author,
		HTMLURL: strings.TrimSpace(raw.Links.HTML.Href),
		State:   mappedState,
		Draft:   false, // Bitbucket Cloud has no draft pull request concept
		HeadSHA: headSHA,
		BaseSHA: baseSHA,
		HeadRef: raw.Source.Branch.Name,
		BaseRef: raw.Destination.Branch.Name,
	}, nil
}

// FetchIssue fetches bounded metadata for one same-repo Bitbucket Cloud issue.
// See https://developer.atlassian.com/cloud/bitbucket/rest/api-group-issues/
func (c *Client) FetchIssue(ctx context.Context, installationID int64, owner, repo string, number int) (*forge.IssueSummary, error) {
	if number <= 0 {
		return nil, nil
	}
	var raw struct {
		ID      int    `json:"id"`
		Title   string `json:"title"`
		State   string `json:"state"`
		Content *struct {
			Raw string `json:"raw"`
		} `json:"content"`
		Links struct {
			HTML struct {
				Href string `json:"href"`
			} `json:"html"`
		} `json:"links"`
	}
	path := repoPath(owner, repo, "issues", strconv.Itoa(number))
	if err := c.doGet(ctx, installationID, path, &raw); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(raw.Title)
	if len(title) > 512 {
		title = title[:512]
	}
	excerpt := ""
	if raw.Content != nil {
		excerpt = strings.TrimSpace(raw.Content.Raw)
	}
	if len(excerpt) > 2048 {
		excerpt = excerpt[:2048]
	}
	state := strings.ToLower(strings.TrimSpace(raw.State))
	switch state {
	case "new", "open":
		state = "open"
	case "resolved", "closed", "duplicate", "wontfix", "invalid", "on hold":
		state = "closed"
	}
	return &forge.IssueSummary{
		Number:      raw.ID,
		Title:       title,
		State:       state,
		HTMLURL:     strings.TrimSpace(raw.Links.HTML.Href),
		BodyExcerpt: excerpt,
	}, nil
}

// diffstatEntry is one entry from the paginated PR diffstat endpoint.
// See https://developer.atlassian.com/cloud/bitbucket/rest/api-group-pullrequests/
type diffstatEntry struct {
	Status       string `json:"status"`
	LinesAdded   int    `json:"lines_added"`
	LinesRemoved int    `json:"lines_removed"`
	Old          *struct {
		Path string `json:"path"`
	} `json:"old"`
	New *struct {
		Path string `json:"path"`
	} `json:"new"`
}

// FetchPullPatch fetches the pull request diff from Bitbucket Cloud. It first
// paginates the diffstat endpoint to enumerate changed files and detect
// too-large conditions early, then fetches the full unified diff from the
// /diff endpoint with a hard size cap. When expectedBase or expectedHead is
// non-empty, the pull is re-fetched after the diff and a base/head/state
// change fails closed with ErrPullChanged, so the returned patch belongs to
// one exact pair. A truncated (too-large) diff or an empty diff with changed
// files is treated as incomplete, never clean.
// See https://developer.atlassian.com/cloud/bitbucket/rest/api-group-pullrequests/
func (c *Client) FetchPullPatch(ctx context.Context, installationID int64, owner, repo string, number int, expectedBase, expectedHead string) ([]byte, error) {
	maxBytes := c.MaxPatchBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxWebhookBytes
	}
	// Paginate the diffstat endpoint to enumerate changed files. This detects
	// too-large conditions (too many files) before fetching the full diff and
	// provides a bounded cross-check on the diff scope. Bitbucket Cloud
	// paginates with "next" links; follow them up to a bounded page count.
	totalFiles := 0
	diffstatPath := repoPath(owner, repo, "pullrequests", strconv.Itoa(number), "diffstat") + "?pagelen=100"
	err := c.doGetFollowNext(ctx, installationID, diffstatPath, 100, func(values []json.RawMessage) error {
		for _, raw := range values {
			var entry diffstatEntry
			if err := json.Unmarshal(raw, &entry); err != nil {
				return fmt.Errorf("%w: %v", forge.ErrMalformedResponse, err)
			}
			totalFiles++
		}
		if totalFiles > 5000 {
			return forge.ErrPatchTooLarge
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Fetch the full unified diff from the /diff endpoint with a hard cap.
	diffPath := repoPath(owner, repo, "pullrequests", strconv.Itoa(number), "diff")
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

// ReconcileCheckRun fails closed: Bitbucket Cloud shadow mode never writes
// check results. Publishing stays gated through the shared publish coordinator.
func (c *Client) ReconcileCheckRun(ctx context.Context, gate forge.PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, checkName, title, summary, conclusion string) (*forge.PublishOutcome, error) {
	return nil, forge.ErrPublishDisabled
}

// ReconcilePullReview fails closed: Bitbucket Cloud shadow mode never posts
// notes or reviews. Publishing stays gated through the shared publish
// coordinator.
func (c *Client) ReconcilePullReview(ctx context.Context, gate forge.PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, body string, comments []forge.PullReviewComment) (*forge.PublishOutcome, error) {
	return nil, forge.ErrPublishDisabled
}

// PlanDelivery classifies a verified Bitbucket Cloud delivery.
func (c *Client) PlanDelivery(delivery *forge.Delivery) (*forge.Plan, error) {
	return PlanDelivery(delivery)
}

var _ forge.Forge = (*Client)(nil)
