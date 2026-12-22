package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const DefaultAPIBaseURL = "https://api.github.com"

const defaultHTTPTimeout = 30 * time.Second

func defaultHTTPClient() *http.Client {
	return &http.Client{Timeout: defaultHTTPTimeout}
}

var (
	ErrPatchTooLarge     = errors.New("patch exceeds size cap")
	ErrPatchUnavailable  = errors.New("patch unavailable for a changed file")
	ErrPullChanged       = errors.New("pull request base/head changed during patch fetch")
	ErrUnexpectedStatus  = errors.New("unexpected GitHub API status")
	ErrMalformedResponse = errors.New("malformed GitHub API response")
)

type TokenFunc func(ctx context.Context, installationID int64) (string, error)

type Client struct {
	BaseURL       string
	HTTP          *http.Client
	Token         TokenFunc
	MaxPatchBytes int64
}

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

// IssueSummary holds bounded same-repo issue context fetched via GitHub REST.
type IssueSummary struct {
	Number      int
	Title       string
	State       string
	HTMLURL     string
	Labels      []string
	BodyExcerpt string
}

var reLinkedIssueRef = regexp.MustCompile(`(?i)\b(?:fix(?:e[sd])?|close[sd]?|resolve[sd]?)\s+#([1-9][0-9]*)\b`)

// ExtractLinkedIssueNumbers parses unique same-repo issue references such as
// "Fixes #42" or "Closes #17" from PR text, capped at maxCount.
func ExtractLinkedIssueNumbers(text string, maxCount int) []int {
	if maxCount <= 0 {
		maxCount = 3
	}
	matches := reLinkedIssueRef.FindAllStringSubmatch(text, -1)
	seen := make(map[int]bool, len(matches))
	out := make([]int, 0, min(len(matches), maxCount))
	for _, m := range matches {
		n, err := strconv.Atoi(m[1])
		if err != nil || n <= 0 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
		if len(out) >= maxCount {
			break
		}
	}
	return out
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return defaultHTTPClient()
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

func (c *Client) doGet(ctx context.Context, installationID int64, path string, accept string, out any) error {
	const maxAttempts = 3
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL()+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", accept)
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		if c.Token != nil {
			token, err := c.Token(ctx, installationID)
			if err != nil {
				return fmt.Errorf("github token: %w", err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			lastErr = fmt.Errorf("github request: %w", err)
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
			lastErr = fmt.Errorf("%w: %d", ErrUnexpectedStatus, resp.StatusCode)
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
		err = json.NewDecoder(io.LimitReader(resp.Body, 16*1024*1024)).Decode(out)
		_ = resp.Body.Close()
		if err != nil {
			return fmt.Errorf("%w: %v", ErrMalformedResponse, err)
		}
		return nil
	}
	return lastErr
}

func repoPath(owner, repo string, parts ...string) string {
	segs := []string{"repos", url.PathEscape(owner), url.PathEscape(repo)}
	segs = append(segs, parts...)
	return "/" + strings.Join(segs, "/")
}

func (c *Client) FetchPull(ctx context.Context, installationID int64, owner, repo string, number int) (*PullState, error) {
	var raw struct {
		Number  int    `json:"number"`
		Title   string `json:"title"`
		Body    string `json:"body"`
		HTMLURL string `json:"html_url"`
		User    struct {
			Login string `json:"login"`
		} `json:"user"`
		State string `json:"state"`
		Draft bool   `json:"draft"`
		Head  struct {
			SHA string `json:"sha"`
			Ref string `json:"ref"`
		} `json:"head"`
		Base struct {
			SHA string `json:"sha"`
			Ref string `json:"ref"`
		} `json:"base"`
	}
	path := repoPath(owner, repo, "pulls", strconv.Itoa(number))
	if err := c.doGet(ctx, installationID, path, "application/vnd.github+json", &raw); err != nil {
		return nil, err
	}
	if raw.Head.SHA == "" {
		return nil, ErrMalformedResponse
	}
	title := strings.TrimSpace(raw.Title)
	if len(title) > 512 {
		title = title[:512]
	}
	body := strings.TrimSpace(raw.Body)
	if len(body) > 16384 {
		body = body[:16384]
	}
	return &PullState{
		Number:  raw.Number,
		Title:   title,
		Body:    body,
		Author:  strings.TrimSpace(raw.User.Login),
		HTMLURL: strings.TrimSpace(raw.HTMLURL),
		State:   raw.State,
		Draft:   raw.Draft,
		HeadSHA: raw.Head.SHA,
		BaseSHA: raw.Base.SHA,
		HeadRef: raw.Head.Ref,
		BaseRef: raw.Base.Ref,
	}, nil
}

// FetchIssue fetches bounded metadata for one same-repo issue. If the issue
// number refers to a pull request (pull_request object present), it returns nil, nil.
func (c *Client) FetchIssue(ctx context.Context, installationID int64, owner, repo string, number int) (*IssueSummary, error) {
	if number <= 0 {
		return nil, nil
	}
	var raw struct {
		Number      int             `json:"number"`
		Title       string          `json:"title"`
		State       string          `json:"state"`
		HTMLURL     string          `json:"html_url"`
		Body        string          `json:"body"`
		PullRequest json.RawMessage `json:"pull_request"`
		Labels      []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	path := repoPath(owner, repo, "issues", strconv.Itoa(number))
	if err := c.doGet(ctx, installationID, path, "application/vnd.github+json", &raw); err != nil {
		return nil, err
	}
	if len(raw.PullRequest) > 0 && string(raw.PullRequest) != "null" {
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
	return &IssueSummary{
		Number:      raw.Number,
		Title:       title,
		State:       strings.TrimSpace(raw.State),
		HTMLURL:     strings.TrimSpace(raw.HTMLURL),
		Labels:      labels,
		BodyExcerpt: excerpt,
	}, nil
}

type pullFile struct {
	Filename         string  `json:"filename"`
	PreviousFilename string  `json:"previous_filename"`
	Status           string  `json:"status"`
	Patch            *string `json:"patch"`
}

// fileChunk normalizes one PR file entry into a unified-diff chunk. GitHub
// documents the patch field as hunk-only text without ---/+++ file headers,
// so the file identity GitHub reports structurally is synthesized here:
// status selects the /dev/null side for additions and removals, and
// previous_filename is the old side for renames and copies. A nil patch is
// unavailable (binary or too large) except for a pure rename/copy, which
// GitHub may report with no hunks; that entry is valid header-only evidence.
func fileChunk(f pullFile) (string, error) {
	oldPath, newPath := f.Filename, f.Filename
	oldHeader, newHeader := "a/"+f.Filename, "b/"+f.Filename
	switch f.Status {
	case "added":
		oldHeader = "/dev/null"
	case "removed", "deleted":
		newHeader = "/dev/null"
	case "renamed", "copied":
		if f.PreviousFilename != "" {
			oldPath = f.PreviousFilename
			oldHeader = "a/" + f.PreviousFilename
		}
	}
	if f.Patch == nil && f.Status != "renamed" && f.Status != "copied" {
		return "", fmt.Errorf("%w: %s", ErrPatchUnavailable, f.Filename)
	}
	chunk := "diff --git a/" + oldPath + " b/" + newPath + "\n" +
		"--- " + oldHeader + "\n" +
		"+++ " + newHeader + "\n"
	if f.Patch != nil {
		chunk += *f.Patch
	}
	if !strings.HasSuffix(chunk, "\n") {
		chunk += "\n"
	}
	return chunk, nil
}

// FetchPullPatch fetches every page of PR files and returns the normalized
// patch. When expectedBase or expectedHead is non-empty, the pull is
// re-fetched after the last page and a base/head/open/draft change fails
// closed with ErrPullChanged, so the returned patch belongs to one pair.
func (c *Client) FetchPullPatch(ctx context.Context, installationID int64, owner, repo string, number int, expectedBase, expectedHead string) ([]byte, error) {
	maxBytes := c.MaxPatchBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxWebhookBytes
	}
	var patch strings.Builder
	base := repoPath(owner, repo, "pulls", strconv.Itoa(number), "files")
	for page := 1; ; page++ {
		var files []pullFile
		path := fmt.Sprintf("%s?per_page=100&page=%d", base, page)
		if err := c.doGet(ctx, installationID, path, "application/vnd.github+json", &files); err != nil {
			return nil, err
		}
		for _, f := range files {
			chunk, err := fileChunk(f)
			if err != nil {
				return nil, err
			}
			if int64(patch.Len())+int64(len(chunk)) > maxBytes {
				return nil, ErrPatchTooLarge
			}
			patch.WriteString(chunk)
		}
		if len(files) < 100 {
			break
		}
	}
	if expectedBase != "" || expectedHead != "" {
		current, err := c.FetchPull(ctx, installationID, owner, repo, number)
		if err != nil {
			return nil, err
		}
		if (expectedHead != "" && current.HeadSHA != expectedHead) ||
			(expectedBase != "" && current.BaseSHA != expectedBase) ||
			current.State != "open" || current.Draft {
			return nil, ErrPullChanged
		}
	}
	return []byte(patch.String()), nil
}
