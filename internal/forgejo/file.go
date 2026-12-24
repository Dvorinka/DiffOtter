package forgejo

import (
	"context"
	"fmt"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// FetchFile fetches one bounded file at the repository's default branch via
// the Forgejo raw file endpoint (GET /repos/{owner}/{repo}/raw/{filepath},
// which defaults to the default branch when no ref is given). It is read-only
// (GET only) and never lists or indexes repository contents. A response over
// maxBytes fails with forge.ErrFileTooLarge instead of being truncated into
// context.
// See https://forgejo.org/docs/latest/developer/api/ (repo-get-raw-file,
// inherited from the Gitea API).
func (c *Client) FetchFile(ctx context.Context, installationID int64, owner, repo, path string, maxBytes int64) (*forge.FileContent, error) {
	if err := forge.ValidateFilePath(path); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = forge.DefaultMaxFileBytes
	}
	rawPath := repoPath(owner, repo, "raw", forge.EscapePathSegments(path))
	body, truncated, err := c.doGetRaw(ctx, installationID, rawPath, maxBytes)
	if err != nil {
		return nil, err
	}
	if truncated {
		return nil, fmt.Errorf("%w: %s is over %d bytes", forge.ErrFileTooLarge, path, maxBytes)
	}
	return forge.NewFileContent(path, body), nil
}

var _ forge.FileFetcher = (*Client)(nil)
