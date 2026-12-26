package github

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// Bounds for one automatic fix pull request.
const (
	maxFixFileBytes  = 1024 * 1024
	maxFixFiles      = 100
	maxFixTotalBytes = 2 * 1024 * 1024
	maxFixBodyBytes  = 64 * 1024
	maxFixTitleBytes = 256
)

// FetchFileAtRef fetches one bounded file at an exact commit or branch ref
// via the contents API. It never lists or indexes repository contents.
func (c *Client) FetchFileAtRef(ctx context.Context, installationID int64, owner, repo, path, ref string, maxBytes int64) (*forge.FileContent, error) {
	if err := forge.ValidateFilePath(path); err != nil {
		return nil, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" || len(ref) > 256 || strings.ContainsAny(ref, "\x00\r\n") {
		return nil, errors.New("file ref is required and must be a bounded single-line ref")
	}
	if maxBytes <= 0 || maxBytes > maxFixFileBytes {
		maxBytes = maxFixFileBytes
	}
	p := repoPath(owner, repo, "contents", forge.EscapePathSegments(path)) + "?ref=" + url.QueryEscape(ref)
	body, err := c.doGetRawFile(ctx, installationID, p, maxBytes)
	if err != nil {
		return nil, err
	}
	return forge.NewFileContent(path, body), nil
}

type contentMeta struct {
	SHA      string `json:"sha"`
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
}

type gitRef struct {
	Ref    string `json:"ref"`
	Object struct {
		SHA string `json:"sha"`
	} `json:"object"`
}

type githubPullRef struct {
	Number  int    `json:"number"`
	HTMLURL string `json:"html_url"`
}

func validateFixBranchName(branch string) error {
	if branch == "" || len(branch) > 200 {
		return errors.New("fix branch name must be between 1 and 200 bytes")
	}
	if !strings.HasPrefix(branch, "diffotter/") {
		return errors.New("fix branch name must be under the diffotter/ namespace")
	}
	return validateGitRefName(branch, false)
}

func validateBaseBranchName(ref string) error {
	if ref == "" || len(ref) > 256 {
		return errors.New("original pull request head branch is empty or too long")
	}
	return validateGitRefName(ref, true)
}

func validateGitRefName(ref string, allowArbitraryPrefix bool) error {
	if strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") || strings.HasSuffix(ref, ".") {
		return errors.New("fix pull request ref name is invalid")
	}
	if strings.Contains(ref, "..") || strings.Contains(ref, "//") || strings.Contains(ref, "@{") {
		return errors.New("fix pull request ref name is invalid")
	}
	if !allowArbitraryPrefix && !strings.HasPrefix(ref, "diffotter/") {
		return errors.New("fix branch name must be under the diffotter/ namespace")
	}
	if allowArbitraryPrefix && (strings.HasPrefix(ref, "refs/") || ref == "HEAD") {
		return errors.New("base branch ref must be a branch name, not a full ref or HEAD")
	}
	for _, r := range ref {
		if r <= 0x20 || r == 0x7f || strings.ContainsRune(`~^:?*[\`, r) {
			return errors.New("fix pull request ref name is invalid")
		}
	}
	for _, segment := range strings.Split(ref, "/") {
		if segment == "" || segment == "." || segment == ".." || strings.HasSuffix(strings.ToLower(segment), ".lock") {
			return errors.New("fix pull request ref name is invalid")
		}
	}
	return nil
}

func isHexDigit(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
}

func validateFixHeadSHA(sha string) error {
	if len(sha) != 40 && len(sha) != 64 {
		return errors.New("fix pull request head SHA must be 40 or 64 hex characters")
	}
	for _, r := range sha {
		if !isHexDigit(r) {
			return errors.New("fix pull request head SHA must be hexadecimal")
		}
	}
	return nil
}

func validateFixFiles(files []forge.FixFileEdit) error {
	if len(files) == 0 {
		return errors.New("fix pull request has no files")
	}
	if len(files) > maxFixFiles {
		return fmt.Errorf("fix pull request has %d files (limit %d)", len(files), maxFixFiles)
	}
	seen := make(map[string]struct{}, len(files))
	total := 0
	for _, file := range files {
		if err := forge.ValidateFilePath(file.Path); err != nil {
			return err
		}
		if _, dup := seen[file.Path]; dup {
			return fmt.Errorf("fix pull request repeats path %q", file.Path)
		}
		seen[file.Path] = struct{}{}
		total += len(file.Content)
		if total > maxFixTotalBytes {
			return fmt.Errorf("fix pull request content exceeds %d bytes", maxFixTotalBytes)
		}
	}
	return nil
}

func (c *Client) listOpenFixPulls(ctx context.Context, installationID int64, owner, repo, branch string) ([]githubPullRef, error) {
	var existing []githubPullRef
	prsPath := repoPath(owner, repo, "pulls") + "?state=open&head=" + url.QueryEscape(owner+":"+branch)
	if err := c.doGet(ctx, installationID, prsPath, "application/vnd.github+json", &existing); err != nil {
		return nil, fixReadError(err)
	}
	return existing, nil
}

// CreateFixPull creates a deterministic branch at HeadSHA, commits the given
// complete file bodies, and opens a pull request against the original PR
// branch. It is idempotent: an existing open fix PR for the same branch is
// returned as reconciled, an existing branch is reused for remaining file
// commits, and concurrent branch/file/PR races are reconciled by re-reading
// state before returning an error.
func (c *Client) CreateFixPull(ctx context.Context, gate forge.PublishGate, installationID int64, owner, repo string, prNumber int, req forge.FixPullRequest) (*forge.PublishOutcome, error) {
	if prNumber <= 0 {
		return nil, errors.New("fix pull request number must be positive")
	}
	if err := gate.Check("contents"); err != nil {
		return nil, err
	}
	if err := gate.Check("pull_requests"); err != nil {
		return nil, err
	}
	branch := strings.TrimSpace(req.Branch)
	if err := validateFixBranchName(branch); err != nil {
		return nil, err
	}
	headSHA := strings.TrimSpace(req.HeadSHA)
	if err := validateFixHeadSHA(headSHA); err != nil {
		return nil, err
	}
	if err := validateFixFiles(req.Files); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || len(title) > maxFixTitleBytes {
		return nil, errors.New("fix pull request title is required and must be at most 256 bytes")
	}
	if len(req.Body) > maxFixBodyBytes {
		return nil, fmt.Errorf("fix pull request body is %d bytes (limit %d)", len(req.Body), maxFixBodyBytes)
	}

	pull, err := c.FetchPull(ctx, installationID, owner, repo, prNumber)
	if err != nil {
		return nil, err
	}
	if pull.HeadSHA != headSHA || pull.State != "open" || pull.Draft {
		return nil, fmt.Errorf("%w: got head=%s state=%s draft=%t", forge.ErrHeadSuperseded, pull.HeadSHA, pull.State, pull.Draft)
	}
	baseRef := pull.HeadRef
	if requested := strings.TrimSpace(req.HeadRef); requested != "" && requested != baseRef {
		return nil, fmt.Errorf("%w: original pull request head branch changed", forge.ErrHeadSuperseded)
	}
	if err := validateBaseBranchName(baseRef); err != nil {
		return nil, err
	}
	if baseRef == branch {
		return nil, errors.New("fix branch must differ from the original pull request head branch")
	}

	// Existing open fix PR for the deterministic branch: reconcile, never duplicate.
	existing, err := c.listOpenFixPulls(ctx, installationID, owner, repo, branch)
	if err != nil {
		return nil, err
	}
	if len(existing) > 0 {
		return &forge.PublishOutcome{
			ExternalID: fmt.Sprintf("%d", existing[0].Number),
			URL:        existing[0].HTMLURL,
			Reconciled: true,
		}, nil
	}

	// Create the fix branch at the reviewed commit. 422 means it may already exist.
	createPath := repoPath(owner, repo, "git", "refs")
	err = c.doJSON(ctx, installationID, http.MethodPost, createPath, map[string]any{
		"ref": "refs/heads/" + branch,
		"sha": headSHA,
	}, nil, http.StatusCreated)
	if err != nil && !isStatus(err, http.StatusUnprocessableEntity) {
		return nil, fixAPIError(err)
	}
	if err != nil {
		var ref gitRef
		getPath := repoPath(owner, repo, "git", "ref", "heads", branch)
		if getErr := c.doGet(ctx, installationID, getPath, "application/vnd.github+json", &ref); getErr != nil {
			// Preserve the original 422 status so the caller records a definite
			// failure (safe to retry) instead of an ambiguous write outcome.
			return nil, fixAPIError(err)
		}
		if ref.Object.SHA == "" {
			return nil, errors.New("fix branch exists without a commit")
		}
	}

	committed := 0
	for _, file := range req.Files {
		contentPath := repoPath(owner, repo, "contents", forge.EscapePathSegments(file.Path))
		var meta contentMeta
		metaErr := c.doGet(ctx, installationID, contentPath+"?ref="+url.QueryEscape(branch), "application/vnd.github+json", &meta)
		if metaErr != nil {
			if isStatus(metaErr, http.StatusNotFound) {
				return nil, fmt.Errorf("fix target file %s was not found on the fix branch", forge.EscapePathSegments(file.Path))
			}
			return nil, fixReadError(metaErr)
		}
		if meta.Encoding == "base64" {
			decoded, decErr := decodeBase64Content(meta.Content)
			if decErr == nil && string(decoded) == string(file.Content) {
				continue // already applied on this branch
			}
		}
		body := map[string]any{
			"message": "fix: apply DiffOtter suggestion to " + file.Path,
			"content": base64.StdEncoding.EncodeToString(file.Content),
			"branch":  branch,
		}
		if meta.SHA != "" {
			body["sha"] = meta.SHA
		}
		if err := c.doJSON(ctx, installationID, http.MethodPut, contentPath, body, nil, http.StatusOK, http.StatusCreated); err != nil {
			if isStatus(err, http.StatusConflict) || isStatus(err, http.StatusUnprocessableEntity) {
				// Concurrent writer may have committed the same fix; verify
				// before reporting a failure so one branch/commit is reused.
				var latest contentMeta
				if getErr := c.doGet(ctx, installationID, contentPath+"?ref="+url.QueryEscape(branch), "application/vnd.github+json", &latest); getErr == nil &&
					latest.Encoding == "base64" {
					if decoded, decErr := decodeBase64Content(latest.Content); decErr == nil && string(decoded) == string(file.Content) {
						continue
					}
				}
			}
			return nil, fixAPIError(err)
		}
		committed++
	}
	_ = committed

	prReq := map[string]any{
		"title": title,
		"head":  branch,
		"base":  baseRef,
		"body":  req.Body,
	}
	var created githubPullRef
	if err := c.doJSON(ctx, installationID, http.MethodPost, repoPath(owner, repo, "pulls"), prReq, &created, http.StatusCreated); err != nil {
		if isStatus(err, http.StatusUnprocessableEntity) {
			// Concurrent caller may have opened the PR between our lookup and
			// POST; reconcile by branch before returning the refusal.
			again, listErr := c.listOpenFixPulls(ctx, installationID, owner, repo, branch)
			if listErr == nil && len(again) > 0 {
				return &forge.PublishOutcome{
					ExternalID: fmt.Sprintf("%d", again[0].Number),
					URL:        again[0].HTMLURL,
					Reconciled: true,
				}, nil
			}
		}
		return nil, fixAPIError(err)
	}
	return &forge.PublishOutcome{
		ExternalID: fmt.Sprintf("%d", created.Number),
		URL:        created.HTMLURL,
		Reconciled: false,
	}, nil
}

func decodeBase64Content(s string) ([]byte, error) {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '\r', '\n', ' ', '\t':
			continue
		default:
			b.WriteRune(r)
		}
	}
	return base64.StdEncoding.DecodeString(b.String())
}

func fixReadError(err error) error {
	if err == nil {
		return nil
	}
	if code, ok := forge.StatusCode(err); ok && code == http.StatusForbidden {
		return fmt.Errorf("%w: %w", forge.ErrMissingWritePermission, err)
	}
	return err
}

func fixAPIError(err error) error {
	if err == nil {
		return nil
	}
	if code, ok := forge.StatusCode(err); ok && code == http.StatusForbidden {
		return fmt.Errorf("%w: %w", forge.ErrMissingWritePermission, err)
	}
	return writeOutcomeError(err)
}

func isStatus(err error, code int) bool {
	if err == nil {
		return false
	}
	var st *StatusError
	if errors.As(err, &st) {
		return st.Code == code
	}
	var se *forge.StatusError
	if errors.As(err, &se) {
		return se.Code == code
	}
	return false
}

var _ forge.FixPullForge = (*Client)(nil)
