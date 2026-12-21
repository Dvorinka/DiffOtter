package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const DefaultAPIBaseURL = "https://api.github.com"

var (
	ErrPatchTooLarge     = errors.New("patch exceeds size cap")
	ErrPatchUnavailable  = errors.New("patch unavailable for a changed file")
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
	State   string
	Draft   bool
	HeadSHA string
	BaseSHA string
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) baseURL() string {
	if c.BaseURL == "" {
		return DefaultAPIBaseURL
	}
	return strings.TrimRight(c.BaseURL, "/")
}

func (c *Client) doGet(ctx context.Context, installationID int64, path string, accept string, out any) error {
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
		return fmt.Errorf("github request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%w: %d", ErrUnexpectedStatus, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16*1024*1024)).Decode(out); err != nil {
		return fmt.Errorf("%w: %v", ErrMalformedResponse, err)
	}
	return nil
}

func repoPath(owner, repo string, parts ...string) string {
	segs := []string{"repos", url.PathEscape(owner), url.PathEscape(repo)}
	segs = append(segs, parts...)
	return "/" + strings.Join(segs, "/")
}

func (c *Client) FetchPull(ctx context.Context, installationID int64, owner, repo string, number int) (*PullState, error) {
	var raw struct {
		Number int    `json:"number"`
		State  string `json:"state"`
		Draft  bool   `json:"draft"`
		Head   struct {
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			SHA string `json:"sha"`
		} `json:"base"`
	}
	path := repoPath(owner, repo, "pulls", strconv.Itoa(number))
	if err := c.doGet(ctx, installationID, path, "application/vnd.github+json", &raw); err != nil {
		return nil, err
	}
	if raw.Head.SHA == "" {
		return nil, ErrMalformedResponse
	}
	return &PullState{
		Number:  raw.Number,
		State:   raw.State,
		Draft:   raw.Draft,
		HeadSHA: raw.Head.SHA,
		BaseSHA: raw.Base.SHA,
	}, nil
}

type pullFile struct {
	Filename string  `json:"filename"`
	Status   string  `json:"status"`
	Patch    *string `json:"patch"`
}

func (c *Client) FetchPullPatch(ctx context.Context, installationID int64, owner, repo string, number int) ([]byte, error) {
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
			if f.Patch == nil {
				return nil, fmt.Errorf("%w: %s", ErrPatchUnavailable, f.Filename)
			}
			chunk := "diff --git a/" + f.Filename + " b/" + f.Filename + "\n" + *f.Patch
			if !strings.HasSuffix(chunk, "\n") {
				chunk += "\n"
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
	return []byte(patch.String()), nil
}
