package azuredevops

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const (
	defaultHTTPTimeout = 30 * time.Second
	maxFileLines       = 5000
	maxDiffCells       = 4_000_000
	maxPatchFiles      = 5000
)

// TokenFunc returns the Azure DevOps Personal Access Token for a repository
// installation identity. Azure DevOps PATs authenticate with HTTP Basic auth
// using an empty username and the PAT as the password.
type TokenFunc func(ctx context.Context, installationID int64) (string, error)

// Client is a bounded Azure DevOps Repositories REST API client (API version
// 7.1) for shadow reads. BaseURL is the organization or collection root, for
// example https://dev.azure.com/org or https://server/tfs/Collection.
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

func (c *Client) authHeader(ctx context.Context, installationID int64) (string, error) {
	if c.Token == nil {
		return "", nil
	}
	token, err := c.Token(ctx, installationID)
	if err != nil {
		return "", fmt.Errorf("azuredevops token: %w", err)
	}
	if token == "" {
		return "", nil
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(":"+token)), nil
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
		auth, err := c.authHeader(ctx, installationID)
		if err != nil {
			return err
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			lastErr = fmt.Errorf("azuredevops request: %w", err)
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

func (c *Client) doGetRaw(ctx context.Context, installationID int64, path string, maxBytes int64) ([]byte, bool, error) {
	const maxAttempts = 3
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL()+path, nil)
		if err != nil {
			return nil, false, err
		}
		auth, err := c.authHeader(ctx, installationID)
		if err != nil {
			return nil, false, err
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			lastErr = fmt.Errorf("azuredevops request: %w", err)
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
			return nil, false, fmt.Errorf("azuredevops read: %w", err)
		}
		truncated := int64(len(body)) > maxBytes
		if truncated {
			body = body[:maxBytes]
		}
		return body, truncated, nil
	}
	return nil, false, lastErr
}

func (c *Client) gitRepoPath(project, repo string) string {
	return "/" + url.PathEscape(project) + "/_apis/git/repositories/" + url.PathEscape(repo)
}

type pullResponse struct {
	PullRequestID int    `json:"pullRequestId"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	Status        string `json:"status"`
	IsDraft       bool   `json:"isDraft"`
	CreatedBy     struct {
		DisplayName string `json:"displayName"`
		UniqueName  string `json:"uniqueName"`
	} `json:"createdBy"`
	SourceRefName         string `json:"sourceRefName"`
	TargetRefName         string `json:"targetRefName"`
	LastMergeSourceCommit *struct {
		CommitID string `json:"commitId"`
	} `json:"lastMergeSourceCommit"`
	LastMergeTargetCommit *struct {
		CommitID string `json:"commitId"`
	} `json:"lastMergeTargetCommit"`
	Links struct {
		Web struct {
			Href string `json:"href"`
		} `json:"web"`
	} `json:"_links"`
}

// FetchPull fetches the current pull request state from Azure DevOps.
func (c *Client) FetchPull(ctx context.Context, installationID int64, owner, repo string, number int) (*forge.PullState, error) {
	if number <= 0 {
		return nil, fmt.Errorf("%w: pull request number must be positive", forge.ErrMalformedResponse)
	}
	var raw pullResponse
	path := c.gitRepoPath(owner, repo) + "/pullrequests/" + strconv.Itoa(number) + "?api-version=" + APIVersion
	if err := c.doGet(ctx, installationID, path, &raw); err != nil {
		return nil, err
	}
	state, ok := statusMap[strings.ToLower(strings.TrimSpace(raw.Status))]
	if !ok {
		return nil, fmt.Errorf("%w: unexpected pull request status %q", forge.ErrMalformedResponse, raw.Status)
	}
	if raw.LastMergeSourceCommit == nil || raw.LastMergeTargetCommit == nil {
		return nil, fmt.Errorf("%w: missing merge commit ids", forge.ErrMalformedResponse)
	}
	headSHA := strings.ToLower(strings.TrimSpace(raw.LastMergeSourceCommit.CommitID))
	baseSHA := strings.ToLower(strings.TrimSpace(raw.LastMergeTargetCommit.CommitID))
	if !commitSHARe.MatchString(headSHA) || !commitSHARe.MatchString(baseSHA) {
		return nil, fmt.Errorf("%w: invalid merge commit id", forge.ErrMalformedResponse)
	}
	title := strings.TrimSpace(raw.Title)
	if len(title) > maxTitleLength {
		title = title[:maxTitleLength]
	}
	body := strings.TrimSpace(raw.Description)
	if len(body) > 16384 {
		body = body[:16384]
	}
	htmlURL := strings.TrimSpace(raw.Links.Web.Href)
	if parsed, err := url.Parse(htmlURL); err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" {
		parsed.RawQuery = ""
		parsed.Fragment = ""
		htmlURL = parsed.String()
	}
	return &forge.PullState{
		Number:  raw.PullRequestID,
		Title:   title,
		Body:    body,
		Author:  firstNonEmpty(raw.CreatedBy.DisplayName, raw.CreatedBy.UniqueName),
		HTMLURL: htmlURL,
		State:   state,
		Draft:   raw.IsDraft,
		HeadSHA: headSHA,
		BaseSHA: baseSHA,
		HeadRef: strings.TrimPrefix(strings.TrimSpace(raw.SourceRefName), "refs/heads/"),
		BaseRef: strings.TrimPrefix(strings.TrimSpace(raw.TargetRefName), "refs/heads/"),
	}, nil
}

// FetchIssue fetches bounded metadata for one Azure DevOps work item.
func (c *Client) FetchIssue(ctx context.Context, installationID int64, owner, repo string, number int) (*forge.IssueSummary, error) {
	if number <= 0 {
		return nil, nil
	}
	var raw struct {
		ID     int            `json:"id"`
		Fields map[string]any `json:"fields"`
		Links  struct {
			HTML struct {
				Href string `json:"href"`
			} `json:"html"`
		} `json:"_links"`
	}
	path := "/" + url.PathEscape(owner) + "/_apis/wit/workitems/" + strconv.Itoa(number) + "?api-version=" + APIVersion
	if err := c.doGet(ctx, installationID, path, &raw); err != nil {
		return nil, err
	}
	field := func(key string) string {
		if v, ok := raw.Fields[key].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	title := field("System.Title")
	if len(title) > 512 {
		title = title[:512]
	}
	excerpt := field("System.Description")
	if len(excerpt) > 2048 {
		excerpt = excerpt[:2048]
	}
	state := strings.ToLower(field("System.State"))
	switch state {
	case "new", "active", "open", "approved", "committed":
		state = "open"
	default:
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

type prChange struct {
	changeType   string
	originalPath string
	path         string
	isFolder     bool
}

func (c *Client) fetchPullChanges(ctx context.Context, installationID int64, project, repo, baseSHA, headSHA string) ([]prChange, error) {
	var all []prChange
	const pageSize = 100
	for page := 0; page < 50; page++ {
		skip := page * pageSize
		path := c.gitRepoPath(project, repo) + "/diffs/commits?api-version=" + APIVersion +
			"&baseVersion=" + url.QueryEscape(baseSHA) + "&baseVersionType=commit" +
			"&targetVersion=" + url.QueryEscape(headSHA) + "&targetVersionType=commit" +
			"&$top=" + strconv.Itoa(pageSize) + "&$skip=" + strconv.Itoa(skip)
		var raw struct {
			Changes []struct {
				ChangeType   string `json:"changeType"`
				OriginalPath string `json:"originalPath"`
				Item         struct {
					Path     string `json:"path"`
					IsFolder bool   `json:"isFolder"`
				} `json:"item"`
			} `json:"changes"`
		}
		if err := c.doGet(ctx, installationID, path, &raw); err != nil {
			return nil, err
		}
		for _, ch := range raw.Changes {
			all = append(all, prChange{
				changeType:   strings.ToLower(strings.TrimSpace(ch.ChangeType)),
				originalPath: strings.TrimSpace(ch.OriginalPath),
				path:         strings.TrimSpace(ch.Item.Path),
				isFolder:     ch.Item.IsFolder,
			})
			if len(all) > maxPatchFiles {
				return nil, forge.ErrPatchTooLarge
			}
		}
		if len(raw.Changes) < pageSize {
			break
		}
		if page == 49 {
			return nil, forge.ErrPatchTooLarge
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		pi := strings.TrimPrefix(all[i].path, "/")
		pj := strings.TrimPrefix(all[j].path, "/")
		if pi != pj {
			return pi < pj
		}
		return all[i].changeType < all[j].changeType
	})
	return all, nil
}

func (c *Client) getItemContent(ctx context.Context, installationID int64, project, repo, contentPath, commit string, maxBytes int64) ([]byte, error) {
	q := url.Values{}
	q.Set("path", "/"+strings.TrimPrefix(contentPath, "/"))
	q.Set("versionDescriptor.version", commit)
	q.Set("versionDescriptor.versionType", "commit")
	q.Set("api-version", APIVersion)
	path := c.gitRepoPath(project, repo) + "/items?" + q.Encode()
	body, truncated, err := c.doGetRaw(ctx, installationID, path, maxBytes)
	if err != nil {
		return nil, err
	}
	if truncated {
		return nil, forge.ErrPatchTooLarge
	}
	return body, nil
}

func isBinaryContent(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return true
	}
	return !utf8.Valid(data)
}

// FetchPullPatch fetches the current pull request state, enumerates changed
// files for the exact base/head commits, fetches both file versions
// read-only, renders a deterministic unified diff, and rechecks the pull
// request base/head/state afterwards. A mismatch fails closed with
// ErrPullChanged; binary files and oversized inputs fail with explicit errors
// rather than truncating a review into a clean result.
func (c *Client) FetchPullPatch(ctx context.Context, installationID int64, owner, repo string, number int, expectedBase, expectedHead string) ([]byte, error) {
	maxBytes := c.MaxPatchBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxWebhookBytes
	}
	initial, err := c.FetchPull(ctx, installationID, owner, repo, number)
	if err != nil {
		return nil, err
	}
	if (expectedHead != "" && initial.HeadSHA != strings.ToLower(expectedHead)) ||
		(expectedBase != "" && initial.BaseSHA != strings.ToLower(expectedBase)) ||
		initial.State != "open" || initial.Draft {
		return nil, forge.ErrPullChanged
	}
	changes, err := c.fetchPullChanges(ctx, installationID, owner, repo, initial.BaseSHA, initial.HeadSHA)
	if err != nil {
		return nil, err
	}
	var patch bytes.Buffer
	files := 0
	for _, ch := range changes {
		if ch.isFolder {
			continue
		}
		newPath := strings.TrimPrefix(ch.path, "/")
		oldPath := strings.TrimPrefix(ch.originalPath, "/")
		if newPath == "" {
			continue
		}
		if oldPath == "" {
			oldPath = newPath
		}
		if err := forge.ValidateFilePath(newPath); err != nil {
			return nil, fmt.Errorf("%w: %v", forge.ErrPatchUnavailable, err)
		}
		if err := forge.ValidateFilePath(oldPath); err != nil {
			return nil, fmt.Errorf("%w: %v", forge.ErrPatchUnavailable, err)
		}
		isAdd := strings.Contains(ch.changeType, "add")
		isDelete := strings.Contains(ch.changeType, "delete")
		isRename := strings.Contains(ch.changeType, "rename") || oldPath != newPath
		if isAdd && isDelete {
			continue
		}
		var oldContent, newContent []byte
		if !isAdd {
			oldContent, err = c.getItemContent(ctx, installationID, owner, repo, oldPath, initial.BaseSHA, maxBytes)
			if err != nil {
				return nil, err
			}
		}
		if !isDelete {
			newContent, err = c.getItemContent(ctx, installationID, owner, repo, newPath, initial.HeadSHA, maxBytes)
			if err != nil {
				return nil, err
			}
		}
		if isBinaryContent(oldContent) || isBinaryContent(newContent) {
			return nil, fmt.Errorf("%w: binary file %s", forge.ErrPatchUnavailable, newPath)
		}
		diff, err := renderFileDiff(oldPath, newPath, oldContent, newContent, isAdd, isDelete, isRename)
		if err != nil {
			return nil, err
		}
		files++
		if int64(patch.Len()+len(diff)) > maxBytes {
			return nil, forge.ErrPatchTooLarge
		}
		patch.Write(diff)
	}
	if files > 0 && patch.Len() == 0 {
		return nil, fmt.Errorf("%w: changed files produced no textual diff", forge.ErrPatchUnavailable)
	}
	final, err := c.FetchPull(ctx, installationID, owner, repo, number)
	if err != nil {
		return nil, err
	}
	if final.BaseSHA != initial.BaseSHA || final.HeadSHA != initial.HeadSHA ||
		final.State != "open" || final.Draft {
		return nil, forge.ErrPullChanged
	}
	return patch.Bytes(), nil
}

// FetchFile fetches one bounded file from the repository's default branch.
func (c *Client) FetchFile(ctx context.Context, installationID int64, owner, repo, path string, maxBytes int64) (*forge.FileContent, error) {
	if err := forge.ValidateFilePath(path); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = forge.DefaultMaxFileBytes
	}
	var meta struct {
		DefaultBranch string `json:"defaultBranch"`
	}
	if err := c.doGet(ctx, installationID, c.gitRepoPath(owner, repo)+"?api-version="+APIVersion, &meta); err != nil {
		return nil, err
	}
	branch := strings.TrimPrefix(strings.TrimSpace(meta.DefaultBranch), "refs/heads/")
	if branch == "" {
		return nil, fmt.Errorf("%w: repository %s/%s has no default branch", forge.ErrMalformedResponse, owner, repo)
	}
	q := url.Values{}
	q.Set("path", "/"+strings.TrimPrefix(path, "/"))
	q.Set("versionDescriptor.version", branch)
	q.Set("versionDescriptor.versionType", "branch")
	q.Set("api-version", APIVersion)
	body, truncated, err := c.doGetRaw(ctx, installationID, c.gitRepoPath(owner, repo)+"/items?"+q.Encode(), maxBytes)
	if err != nil {
		return nil, err
	}
	if truncated {
		return nil, fmt.Errorf("%w: %s is over %d bytes", forge.ErrFileTooLarge, path, maxBytes)
	}
	return forge.NewFileContent(path, body), nil
}

// ReconcileCheckRun fails closed: shadow mode never writes check results.
func (c *Client) ReconcileCheckRun(ctx context.Context, gate forge.PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, checkName, title, summary, conclusion string) (*forge.PublishOutcome, error) {
	return nil, forge.ErrPublishDisabled
}

// ReconcilePullReview fails closed: shadow mode never posts review comments.
func (c *Client) ReconcilePullReview(ctx context.Context, gate forge.PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, body string, comments []forge.PullReviewComment) (*forge.PublishOutcome, error) {
	return nil, forge.ErrPublishDisabled
}

// PlanDelivery classifies a verified Azure DevOps delivery.
func (c *Client) PlanDelivery(delivery *forge.Delivery) (*forge.Plan, error) {
	return PlanDelivery(delivery)
}

var _ forge.Forge = (*Client)(nil)
var _ forge.FileFetcher = (*Client)(nil)

type diffEdit struct {
	kind byte // ' ', '-', '+'
	text string
}

func splitContentLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	text := string(data)
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}

func diffLineEdits(oldLines, newLines []string) ([]diffEdit, error) {
	if len(oldLines) > maxFileLines || len(newLines) > maxFileLines {
		return nil, forge.ErrPatchTooLarge
	}
	if len(oldLines)*len(newLines) > maxDiffCells {
		return nil, forge.ErrPatchTooLarge
	}
	n, m := len(oldLines), len(newLines)
	lcs := make([][]int32, n+1)
	for i := range lcs {
		lcs[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else if lcs[i+1][j] >= lcs[i][j+1] {
				lcs[i][j] = lcs[i+1][j]
			} else {
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	edits := make([]diffEdit, 0, n+m)
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case oldLines[i] == newLines[j]:
			edits = append(edits, diffEdit{kind: ' ', text: oldLines[i]})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			edits = append(edits, diffEdit{kind: '-', text: oldLines[i]})
			i++
		default:
			edits = append(edits, diffEdit{kind: '+', text: newLines[j]})
			j++
		}
	}
	for ; i < n; i++ {
		edits = append(edits, diffEdit{kind: '-', text: oldLines[i]})
	}
	for ; j < m; j++ {
		edits = append(edits, diffEdit{kind: '+', text: newLines[j]})
	}
	return edits, nil
}

func renderFileDiff(oldPath, newPath string, oldContent, newContent []byte, isAdd, isDelete, isRename bool) ([]byte, error) {
	oldLines := splitContentLines(oldContent)
	newLines := splitContentLines(newContent)
	edits, err := diffLineEdits(oldLines, newLines)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if isAdd {
		fmt.Fprintf(&b, "diff --git a/%s b/%s\nnew file mode 100644\n", newPath, newPath)
	} else if isDelete {
		fmt.Fprintf(&b, "diff --git a/%s b/%s\ndeleted file mode 100644\n", oldPath, oldPath)
	} else if isRename {
		fmt.Fprintf(&b, "diff --git a/%s b/%s\nrename from %s\nrename to %s\n", oldPath, newPath, oldPath, newPath)
	} else {
		fmt.Fprintf(&b, "diff --git a/%s b/%s\n", newPath, newPath)
	}
	if isAdd {
		b.WriteString("--- /dev/null\n")
	} else {
		fmt.Fprintf(&b, "--- a/%s\n", oldPath)
	}
	if isDelete {
		b.WriteString("+++ /dev/null\n")
	} else {
		fmt.Fprintf(&b, "+++ b/%s\n", newPath)
	}
	// Find changed edit indices.
	var changes []int
	for idx, e := range edits {
		if e.kind != ' ' {
			changes = append(changes, idx)
		}
	}
	if len(changes) == 0 {
		return b.Bytes(), nil
	}
	type span struct{ lo, hi int }
	var spans []span
	for _, idx := range changes {
		lo := idx - 3
		if lo < 0 {
			lo = 0
		}
		hi := idx + 4
		if hi > len(edits) {
			hi = len(edits)
		}
		if len(spans) > 0 && lo <= spans[len(spans)-1].hi {
			if hi > spans[len(spans)-1].hi {
				spans[len(spans)-1].hi = hi
			}
		} else {
			spans = append(spans, span{lo: lo, hi: hi})
		}
	}
	for _, sp := range spans {
		oldBefore, newBefore := 0, 0
		for _, e := range edits[:sp.lo] {
			if e.kind != '+' {
				oldBefore++
			}
			if e.kind != '-' {
				newBefore++
			}
		}
		oldCount, newCount := 0, 0
		for _, e := range edits[sp.lo:sp.hi] {
			if e.kind != '+' {
				oldCount++
			}
			if e.kind != '-' {
				newCount++
			}
		}
		oldStart, newStart := oldBefore+1, newBefore+1
		if oldCount == 0 {
			oldStart = oldBefore
		}
		if newCount == 0 {
			newStart = newBefore
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for _, e := range edits[sp.lo:sp.hi] {
			b.WriteByte(e.kind)
			b.WriteString(e.text)
			b.WriteByte('\n')
		}
	}
	return b.Bytes(), nil
}
