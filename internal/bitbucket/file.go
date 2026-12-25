package bitbucket

import (
	"context"
	"fmt"
	"net/url"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// FetchFile fetches one bounded file at the repository's default branch via
// the Bitbucket Cloud src endpoint. The src endpoint requires an explicit
// node, so the adapter first reads the repository's mainbranch name (one
// bounded metadata GET) and then fetches src/{mainbranch}/{path}. It is
// read-only (GET only) and never lists or indexes repository contents. A
// response over maxBytes fails with forge.ErrFileTooLarge instead of being
// truncated into context.
// See https://developer.atlassian.com/cloud/bitbucket/rest/api-group-source/
func (c *Client) FetchFile(ctx context.Context, installationID int64, owner, repo, path string, maxBytes int64) (*forge.FileContent, error) {
	if err := forge.ValidateFilePath(path); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = forge.DefaultMaxFileBytes
	}
	var meta struct {
		Mainbranch struct {
			Name string `json:"name"`
		} `json:"mainbranch"`
	}
	if err := c.doGet(ctx, installationID, repoPath(owner, repo), &meta); err != nil {
		return nil, err
	}
	branch := meta.Mainbranch.Name
	if branch == "" {
		return nil, fmt.Errorf("%w: repository %s/%s has no mainbranch", forge.ErrMalformedResponse, owner, repo)
	}
	srcPath := repoPath(owner, repo, "src", url.PathEscape(branch), forge.EscapePathSegments(path))
	body, truncated, err := c.doGetRaw(ctx, installationID, srcPath, maxBytes)
	if err != nil {
		return nil, err
	}
	if truncated {
		return nil, fmt.Errorf("%w: %s is over %d bytes", forge.ErrFileTooLarge, path, maxBytes)
	}
	return forge.NewFileContent(path, body), nil
}

var _ forge.FileFetcher = (*Client)(nil)
