package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const defaultHTTPTimeout = 30 * time.Second

func defaultHTTPClient() *http.Client {
	return forge.NoRedirectHTTPClient(nil, defaultHTTPTimeout)
}

// TokenFunc returns the GitLab API token for a project (installationID).
type TokenFunc func(ctx context.Context, installationID int64) (string, error)

// Client is a bounded GitLab REST API v4 client for shadow reads.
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
				return fmt.Errorf("gitlab token: %w", err)
			}
			req.Header.Set("PRIVATE-TOKEN", token)
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			lastErr = fmt.Errorf("gitlab request: %w", err)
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

// projectPath builds a GitLab API path scoped to a numeric project ID.
func projectPath(projectID int64, parts ...string) string {
	segs := []string{"projects", strconv.FormatInt(projectID, 10)}
	segs = append(segs, parts...)
	return "/" + strings.Join(segs, "/")
}

// mergeRequestResponse is the subset of the GitLab single-MR response the
// adapter needs, including diff_refs for exact base/head verification.
type mergeRequestResponse struct {
	IID            int    `json:"iid"`
	Title          string `json:"title"`
	Description    string `json:"description"`
	State          string `json:"state"`
	Draft          bool   `json:"draft"`
	WorkInProgress bool   `json:"work_in_progress"`
	WebURL         string `json:"web_url"`
	SourceBranch   string `json:"source_branch"`
	TargetBranch   string `json:"target_branch"`
	SHA            string `json:"sha"`
	Overflow       bool   `json:"overflow"`
	Author         struct {
		Username string `json:"username"`
	} `json:"author"`
	DiffRefs struct {
		BaseSHA  string `json:"base_sha"`
		HeadSHA  string `json:"head_sha"`
		StartSHA string `json:"start_sha"`
	} `json:"diff_refs"`
}

// FetchPull fetches the current merge request state from GitLab. The
// installationID is the GitLab project ID. BaseSHA and HeadSHA come from the
// authoritative diff_refs, not from the webhook payload.
func (c *Client) FetchPull(ctx context.Context, installationID int64, owner, repo string, number int) (*forge.PullState, error) {
	var raw mergeRequestResponse
	path := projectPath(installationID, "merge_requests", strconv.Itoa(number))
	if err := c.doGet(ctx, installationID, path, &raw); err != nil {
		return nil, err
	}
	headSHA := raw.DiffRefs.HeadSHA
	if headSHA == "" {
		headSHA = raw.SHA
	}
	if headSHA == "" {
		return nil, forge.ErrMalformedResponse
	}
	baseSHA := raw.DiffRefs.BaseSHA
	state := raw.State
	switch state {
	case "opened":
		state = "open"
	case "closed", "merged", "locked":
		state = "closed"
	}
	title := strings.TrimSpace(raw.Title)
	if len(title) > 512 {
		title = title[:512]
	}
	body := strings.TrimSpace(raw.Description)
	if len(body) > 16384 {
		body = body[:16384]
	}
	return &forge.PullState{
		Number:  raw.IID,
		Title:   title,
		Body:    body,
		Author:  strings.TrimSpace(raw.Author.Username),
		HTMLURL: strings.TrimSpace(raw.WebURL),
		State:   state,
		Draft:   raw.Draft || raw.WorkInProgress,
		HeadSHA: headSHA,
		BaseSHA: baseSHA,
		HeadRef: raw.SourceBranch,
		BaseRef: raw.TargetBranch,
	}, nil
}

// FetchIssue fetches bounded metadata for one same-project GitLab issue.
func (c *Client) FetchIssue(ctx context.Context, installationID int64, owner, repo string, number int) (*forge.IssueSummary, error) {
	if number <= 0 {
		return nil, nil
	}
	var raw struct {
		IID         int      `json:"iid"`
		Title       string   `json:"title"`
		State       string   `json:"state"`
		WebURL      string   `json:"web_url"`
		Description string   `json:"description"`
		Labels      []string `json:"labels"`
	}
	path := projectPath(installationID, "issues", strconv.Itoa(number))
	if err := c.doGet(ctx, installationID, path, &raw); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(raw.Title)
	if len(title) > 512 {
		title = title[:512]
	}
	excerpt := strings.TrimSpace(raw.Description)
	if len(excerpt) > 2048 {
		excerpt = excerpt[:2048]
	}
	labels := make([]string, 0, len(raw.Labels))
	for _, lbl := range raw.Labels {
		if name := strings.TrimSpace(lbl); name != "" {
			labels = append(labels, name)
		}
		if len(labels) >= 8 {
			break
		}
	}
	state := raw.State
	switch state {
	case "opened":
		state = "open"
	case "closed":
		state = "closed"
	}
	return &forge.IssueSummary{
		Number:      raw.IID,
		Title:       title,
		State:       state,
		HTMLURL:     strings.TrimSpace(raw.WebURL),
		Labels:      labels,
		BodyExcerpt: excerpt,
	}, nil
}

// gitlabDiff is one entry from the paginated MR diffs endpoint.
type gitlabDiff struct {
	OldPath       string `json:"old_path"`
	NewPath       string `json:"new_path"`
	Diff          string `json:"diff"`
	NewFile       bool   `json:"new_file"`
	RenamedFile   bool   `json:"renamed_file"`
	DeletedFile   bool   `json:"deleted_file"`
	TooLarge      bool   `json:"too_large"`
	Collapsed     bool   `json:"collapsed"`
	GeneratedFile bool   `json:"generated_file"`
}

// diffChunk normalizes one GitLab diff entry into a unified-diff chunk.
// GitLab returns hunk-only text in the diff field without ---/+++ file
// headers, so the file identity GitLab reports structurally is synthesized
// here. A collapsed or too-large entry is unavailable evidence and fails
// closed; a pure rename with no hunks is valid header-only evidence.
func diffChunk(d gitlabDiff) (string, error) {
	oldPath, newPath := d.OldPath, d.NewPath
	if oldPath == "" {
		oldPath = newPath
	}
	if newPath == "" {
		newPath = oldPath
	}
	oldHeader, newHeader := "a/"+oldPath, "b/"+newPath
	switch {
	case d.NewFile:
		oldHeader = "/dev/null"
	case d.DeletedFile:
		newHeader = "/dev/null"
	}
	if d.TooLarge || d.Collapsed {
		return "", fmt.Errorf("%w: %s (collapsed or too large)", forge.ErrPatchUnavailable, newPath)
	}
	if d.Diff == "" && !d.RenamedFile {
		return "", fmt.Errorf("%w: %s", forge.ErrPatchUnavailable, newPath)
	}
	chunk := "diff --git a/" + oldPath + " b/" + newPath + "\n" +
		"--- " + oldHeader + "\n" +
		"+++ " + newHeader + "\n"
	if d.Diff != "" {
		chunk += d.Diff
	}
	if !strings.HasSuffix(chunk, "\n") {
		chunk += "\n"
	}
	return chunk, nil
}

// FetchPullPatch fetches every page of MR diffs and returns the normalized
// patch. The installationID is the GitLab project ID. When expectedBase or
// expectedHead is non-empty, the MR is re-fetched after the last page and a
// diff_refs base/head change fails closed with ErrPullChanged, so the returned
// patch belongs to one exact pair. An overflow (collapsed) MR diff is
// treated as incomplete, never clean.
func (c *Client) FetchPullPatch(ctx context.Context, installationID int64, owner, repo string, number int, expectedBase, expectedHead string) ([]byte, error) {
	maxBytes := c.MaxPatchBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxWebhookBytes
	}
	// Pre-flight: reject overflow (collapsed) diffs before paginating.
	var pre mergeRequestResponse
	prePath := projectPath(installationID, "merge_requests", strconv.Itoa(number))
	if err := c.doGet(ctx, installationID, prePath, &pre); err != nil {
		return nil, err
	}
	if pre.Overflow {
		return nil, forge.ErrPatchTooLarge
	}
	var patch strings.Builder
	base := projectPath(installationID, "merge_requests", strconv.Itoa(number), "diffs")
	for page := 1; ; page++ {
		var diffs []gitlabDiff
		path := fmt.Sprintf("%s?per_page=100&page=%d", base, page)
		if err := c.doGet(ctx, installationID, path, &diffs); err != nil {
			return nil, err
		}
		for _, d := range diffs {
			chunk, err := diffChunk(d)
			if err != nil {
				return nil, err
			}
			if int64(patch.Len())+int64(len(chunk)) > maxBytes {
				return nil, forge.ErrPatchTooLarge
			}
			patch.WriteString(chunk)
		}
		if len(diffs) < 100 {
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
			return nil, forge.ErrPullChanged
		}
	}
	return []byte(patch.String()), nil
}

// FetchPullPatchDetailed implements forge.PartialPatchForge for GitLab.
// Files GitLab marks as generated (without inline diff, or collapsed/too
// large) are reported in Skipped as PatchReasonGenerated rather than failing
// the entire merge request. Non-generated collapsed/too-large entries become
// PatchReasonTooLarge skips; other missing diffs stay blocking in Missing.
func (c *Client) FetchPullPatchDetailed(ctx context.Context, installationID int64, owner, repo string, number int, expectedBase, expectedHead string) (*forge.PatchResult, error) {
	maxBytes := c.MaxPatchBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxWebhookBytes
	}
	var pre mergeRequestResponse
	prePath := projectPath(installationID, "merge_requests", strconv.Itoa(number))
	if err := c.doGet(ctx, installationID, prePath, &pre); err != nil {
		return nil, err
	}
	if pre.Overflow {
		return nil, forge.ErrPatchTooLarge
	}
	res := &forge.PatchResult{}
	var patch strings.Builder
	base := projectPath(installationID, "merge_requests", strconv.Itoa(number), "diffs")
	for page := 1; ; page++ {
		var diffs []gitlabDiff
		path := fmt.Sprintf("%s?per_page=100&page=%d", base, page)
		if err := c.doGet(ctx, installationID, path, &diffs); err != nil {
			return nil, err
		}
		for _, d := range diffs {
			oldPath, newPath := d.OldPath, d.NewPath
			if oldPath == "" {
				oldPath = newPath
			}
			if newPath == "" {
				newPath = oldPath
			}
			status := "modified"
			switch {
			case d.NewFile:
				status = "added"
			case d.DeletedFile:
				status = "deleted"
			case d.RenamedFile:
				status = "renamed"
			}
			if d.GeneratedFile && (d.Diff == "" || d.Collapsed || d.TooLarge) {
				out := forge.PatchFileOutcome{
					Path:    newPath,
					OldPath: oldPath,
					Status:  status,
					Reason:  forge.PatchReasonGenerated,
					Detail:  "gitlab marked file as generated",
				}
				res.Files = append(res.Files, out)
				res.Skipped = append(res.Skipped, out)
				continue
			}
			if d.TooLarge || d.Collapsed {
				out := forge.PatchFileOutcome{
					Path:    newPath,
					OldPath: oldPath,
					Status:  status,
					Reason:  forge.PatchReasonTooLarge,
					Detail:  "gitlab diff entry collapsed or too large",
				}
				res.Files = append(res.Files, out)
				res.Skipped = append(res.Skipped, out)
				continue
			}
			if d.Diff == "" && !d.RenamedFile {
				out := forge.PatchFileOutcome{
					Path:    newPath,
					OldPath: oldPath,
					Status:  status,
					Reason:  forge.PatchReasonUnavailable,
					Detail:  "gitlab diff entry unavailable",
				}
				res.Files = append(res.Files, out)
				res.Missing = append(res.Missing, out)
				continue
			}
			chunk, err := diffChunk(d)
			if err != nil {
				return nil, err
			}
			if int64(patch.Len())+int64(len(chunk)) > maxBytes {
				return nil, forge.ErrPatchTooLarge
			}
			patch.WriteString(chunk)
			res.Files = append(res.Files, forge.PatchFileOutcome{
				Path:    newPath,
				OldPath: oldPath,
				Status:  status,
			})
		}
		if len(diffs) < 100 {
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
			return nil, forge.ErrPullChanged
		}
	}
	res.Patch = []byte(patch.String())
	res.Complete = len(res.Missing) == 0
	return res, nil
}

// ReconcileCheckRun fails closed: GitLab shadow mode never writes check
// results. Publishing stays gated through the shared publish coordinator.
func (c *Client) ReconcileCheckRun(ctx context.Context, gate forge.PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, checkName, title, summary, conclusion string) (*forge.PublishOutcome, error) {
	return nil, forge.ErrPublishDisabled
}

// ReconcilePullReview fails closed: GitLab shadow mode never posts notes or
// reviews. Publishing stays gated through the shared publish coordinator.
func (c *Client) ReconcilePullReview(ctx context.Context, gate forge.PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, body string, comments []forge.PullReviewComment) (*forge.PublishOutcome, error) {
	return nil, forge.ErrPublishDisabled
}

// PlanDelivery classifies a verified GitLab delivery.
func (c *Client) PlanDelivery(delivery *forge.Delivery) (*forge.Plan, error) {
	return PlanDelivery(delivery)
}

var _ forge.Forge = (*Client)(nil)
var _ forge.PartialPatchForge = (*Client)(nil)
