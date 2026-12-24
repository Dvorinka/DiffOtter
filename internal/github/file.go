package github

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// FetchFile fetches one bounded file at the repository's default branch via
// the contents API with the raw media type. It is read-only (GET only) and
// never lists or indexes repository contents. A response over maxBytes fails
// with forge.ErrFileTooLarge instead of being truncated into context.
// See https://docs.github.com/en/rest/repos/contents#get-repository-content
func (c *Client) FetchFile(ctx context.Context, installationID int64, owner, repo, path string, maxBytes int64) (*forge.FileContent, error) {
	if err := forge.ValidateFilePath(path); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = forge.DefaultMaxFileBytes
	}
	body, err := c.doGetRawFile(ctx, installationID, repoPath(owner, repo, "contents", forge.EscapePathSegments(path)), maxBytes)
	if err != nil {
		return nil, err
	}
	return forge.NewFileContent(path, body), nil
}

// doGetRawFile performs a bounded raw GET against the GitHub API with the
// same retry and auth discipline as doGet, returning the body bytes.
func (c *Client) doGetRawFile(ctx context.Context, installationID int64, path string, maxBytes int64) ([]byte, error) {
	const maxAttempts = 3
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL()+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/vnd.github.raw+json")
		req.Header.Set("X-GitHub-Api-Version", APIVersion)
		if c.Token != nil {
			token, err := c.Token(ctx, installationID)
			if err != nil {
				return nil, fmt.Errorf("github token: %w", err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			lastErr = fmt.Errorf("github request: %w", err)
			if ctx.Err() != nil || attempt == maxAttempts-1 {
				return nil, lastErr
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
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
				return nil, lastErr
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(retryDelay(attempt, retryAfter)):
				continue
			}
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("github read: %w", err)
		}
		if int64(len(body)) > maxBytes {
			return nil, fmt.Errorf("%w: %s is over %d bytes", forge.ErrFileTooLarge, path, maxBytes)
		}
		return body, nil
	}
	return nil, lastErr
}

var _ forge.FileFetcher = (*Client)(nil)
