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

// maxFixFileBytes bounds one file read for applying a deterministic fix.
const maxFixFileBytes = 1024 * 1024

// FetchFileAtRef fetches one bounded file at an exact commit or branch ref
// via the contents API. It never lists or indexes repository contents.
func (c *Client) FetchFileAtRef(ctx context.Context, installationID int64, owner, repo, path, ref string, maxBytes int64) (*forge.FileContent, error) {
	if err := forge.ValidateFilePath(path); err != nil {
		return nil, err
	}
	if strings.TrimSpace(ref) == "" {
		return nil, errors.New("file ref is required")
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

// CreateFixPull creates a deterministic branch at HeadSHA, commits the given
// complete file bodies, and opens a pull request against the original PR
// branch. It is idempotent: an existing open fix PR for the same branch is
// returned as reconciled, and an existing branch is reused for remaining file
// commits.
func (c *Client) CreateFixPull(ctx context.Context, gate forge.PublishGate, installationID int64, owner, repo string, prNumber int, req forge.FixPullRequest) (*forge.PublishOutcome, error) {
	if err := gate.Check("contents"); err != nil {
		return nil, err
	}
	if err := gate.Check("pull_requests"); err != nil {
		return nil, err
	}
	if len(req.Files) == 0 {
		return nil, errors.New("fix pull request has no files")
	}
	branch := strings.TrimSpace(req.Branch)
	if branch == "" || strings.ContainsAny(branch, " ~^:?*[\\") {
		return nil, errors.New("fix branch name is invalid")
	}
	headSHA := strings.TrimSpace(req.HeadSHA)
	if err := c.preflightOpenHead(ctx, installationID, owner, repo, prNumber, headSHA); err != nil {
		return nil, err
	}
	baseRef := strings.TrimSpace(req.HeadRef)
	if baseRef == "" {
		pull, err := c.FetchPull(ctx, installationID, owner, repo, prNumber)
		if err != nil {
			return nil, err
		}
		baseRef = pull.HeadRef
	}
	if baseRef == "" {
		return nil, errors.New("original pull request head branch is empty")
	}

	// Existing open fix PR for the deterministic branch: reconcile, never duplicate.
	var existing []githubPullRef
	prsPath := repoPath(owner, repo, "pulls") + "?state=open&head=" + url.QueryEscape(owner+":"+branch)
	if err := c.doGet(ctx, installationID, prsPath, "application/vnd.github+json", &existing); err != nil {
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
	err := c.doJSON(ctx, installationID, http.MethodPost, createPath, map[string]any{
		"ref": "refs/heads/" + branch,
		"sha": headSHA,
	}, nil, http.StatusCreated)
	if err != nil && !isStatus(err, http.StatusUnprocessableEntity) {
		return nil, writeOutcomeError(err)
	}
	if err != nil {
		var ref gitRef
		getPath := repoPath(owner, repo, "git", "ref", "heads", branch)
		if getErr := c.doGet(ctx, installationID, getPath, "application/vnd.github+json", &ref); getErr != nil {
			return nil, writeOutcomeError(getErr)
		}
		if ref.Object.SHA == "" {
			return nil, errors.New("fix branch exists without a commit")
		}
	}

	committed := 0
	for _, file := range req.Files {
		if err := forge.ValidateFilePath(file.Path); err != nil {
			return nil, err
		}
		contentPath := repoPath(owner, repo, "contents", forge.EscapePathSegments(file.Path))
		var meta contentMeta
		metaErr := c.doGet(ctx, installationID, contentPath+"?ref="+url.QueryEscape(branch), "application/vnd.github+json", &meta)
		if metaErr != nil && !isStatus(metaErr, http.StatusNotFound) {
			return nil, writeOutcomeError(metaErr)
		}
		if metaErr == nil {
			if meta.Encoding == "base64" {
				decoded, decErr := base64.StdEncoding.DecodeString(strings.ReplaceAll(meta.Content, "\n", ""))
				if decErr == nil && string(decoded) == string(file.Content) {
					continue // already applied on this branch
				}
			}
		}
		body := map[string]any{
			"message": "fix: apply DiffOtter suggestion to " + file.Path,
			"content": base64.StdEncoding.EncodeToString(file.Content),
			"branch":  branch,
		}
		if metaErr == nil && meta.SHA != "" {
			body["sha"] = meta.SHA
		}
		if err := c.doJSON(ctx, installationID, http.MethodPut, contentPath, body, nil, http.StatusOK, http.StatusCreated); err != nil {
			return nil, writeOutcomeError(err)
		}
		committed++
	}
	if committed == 0 {
		return nil, errors.New("no fix changes to commit")
	}

	prReq := map[string]any{
		"title": req.Title,
		"head":  branch,
		"base":  baseRef,
		"body":  req.Body,
	}
	var created githubPullRef
	if err := c.doJSON(ctx, installationID, http.MethodPost, repoPath(owner, repo, "pulls"), prReq, &created, http.StatusCreated); err != nil {
		return nil, writeOutcomeError(err)
	}
	return &forge.PublishOutcome{
		ExternalID: fmt.Sprintf("%d", created.Number),
		URL:        created.HTMLURL,
		Reconciled: false,
	}, nil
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
