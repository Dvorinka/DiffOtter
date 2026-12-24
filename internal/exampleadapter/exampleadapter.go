// Package exampleadapter is a minimal, illustrative community adapter
// example for DiffOtter contributors. It shows how a forge adapter and a
// review provider implement the shared boundaries in internal/forge and
// internal/engine using only synthetic in-memory fixtures.
//
// The package is deliberately NOT wired into runtime dispatch: no worker
// forge map entry, no webhook route, no configuration keys and no plugin
// loading exist for it. Adapters compile into the single Go binary behind
// the forge/provider boundary; DiffOtter has no runtime plugin mechanism.
// Copy this package as a starting point, replace the fixtures with real
// API calls, and follow docs/ADAPTERS.md for the required tests, redaction
// rules and the live verification gate.
package exampleadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// ForgeID is the forge identifier this example would register once an
// operator approves wiring it in. It is intentionally unused at runtime.
const ForgeID = "example"

// DefaultMaxPatchBytes bounds the synthetic patch fetch when no explicit
// cap is configured, mirroring the caps real adapters enforce.
const DefaultMaxPatchBytes = 1024 * 1024

// errPullNotFound is returned when a fixture has no matching pull request.
// Real adapters map the forge's 404 to a StatusError instead.
var errPullNotFound = errors.New("example pull request not found")

// pullRequestPayload is the synthetic webhook payload shape this example
// parses. Real adapters parse their forge's documented payload instead and
// link the official documentation page in the parsing code.
type pullRequestPayload struct {
	Action         string            `json:"action"`
	InstallationID int64             `json:"installation_id"`
	Repository     forge.Repository  `json:"repository"`
	PullRequest    forge.PullRequest `json:"pull_request"`
}

// Client is a synthetic in-memory forge adapter. Every method reads only
// the fixture maps below, so the example makes no external calls and needs
// no credentials. A real adapter replaces the maps with bounded HTTP calls
// that paginate, retry transient statuses, cap response sizes, re-check the
// base/head pair after fetching, and never log secrets, tokens or bodies.
type Client struct {
	// Pulls holds synthetic pull request state keyed by "owner/repo#number".
	Pulls map[string]forge.PullState
	// Patches holds synthetic unified diffs keyed by "owner/repo#number".
	Patches map[string][]byte
	// Issues holds synthetic issue summaries keyed by "owner/repo#number".
	Issues map[string]forge.IssueSummary
	// Files holds synthetic file contents keyed by "owner/repo/path".
	Files map[string][]byte
	// MaxPatchBytes caps one patch fetch; zero uses DefaultMaxPatchBytes.
	MaxPatchBytes int64

	mu sync.Mutex
}

// NewClient returns an empty synthetic adapter with the default patch cap.
func NewClient() *Client {
	return &Client{
		Pulls:   map[string]forge.PullState{},
		Patches: map[string][]byte{},
		Issues:  map[string]forge.IssueSummary{},
		Files:   map[string][]byte{},
	}
}

func pullKey(owner, repo string, number int) string {
	return fmt.Sprintf("%s/%s#%d", owner, repo, number)
}

func (c *Client) maxPatchBytes() int64 {
	if c.MaxPatchBytes > 0 {
		return c.MaxPatchBytes
	}
	return DefaultMaxPatchBytes
}

// PlanDelivery classifies a verified delivery. It validates the envelope
// first, parses only the supported event, and delegates the lifecycle
// decision to the shared forge.PlanPullRequest helper so every adapter
// agrees on what triggers a review.
func (c *Client) PlanDelivery(delivery *forge.Delivery) (*forge.Plan, error) {
	if delivery == nil {
		return nil, forge.ErrInvalidEventPayload
	}
	if strings.TrimSpace(delivery.Event) == "" || strings.TrimSpace(delivery.DeliveryID) == "" || len(delivery.Body) == 0 {
		return nil, forge.ErrInvalidEventPayload
	}
	switch delivery.Event {
	case "pull_request":
		var payload pullRequestPayload
		if err := json.Unmarshal(delivery.Body, &payload); err != nil {
			return nil, forge.ErrInvalidEventPayload
		}
		event := &forge.PullRequestEvent{
			Action:         payload.Action,
			InstallationID: payload.InstallationID,
			Repository:     payload.Repository,
			PullRequest:    payload.PullRequest,
		}
		return forge.PlanPullRequest(event), nil
	default:
		return &forge.Plan{
			Action: forge.ActionIgnore,
			Reason: "unsupported event " + delivery.Event,
		}, nil
	}
}

// FetchPull returns the synthetic pull request state for the exact
// owner/repo/number tuple.
func (c *Client) FetchPull(ctx context.Context, installationID int64, owner, repo string, number int) (*forge.PullState, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	state, ok := c.Pulls[pullKey(owner, repo, number)]
	if !ok {
		return nil, errPullNotFound
	}
	copy := state
	return &copy, nil
}

// FetchPullPatch returns the synthetic patch, enforcing the size cap and
// failing closed with forge.ErrPullChanged when the expected base/head pair
// no longer matches, the way real adapters re-check after paginating.
func (c *Client) FetchPullPatch(ctx context.Context, installationID int64, owner, repo string, number int, expectedBase, expectedHead string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	patch, ok := c.Patches[pullKey(owner, repo, number)]
	c.mu.Unlock()
	if !ok {
		return nil, errPullNotFound
	}
	if int64(len(patch)) > c.maxPatchBytes() {
		return nil, forge.ErrPatchTooLarge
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
	out := make([]byte, len(patch))
	copy(out, patch)
	return out, nil
}

// FetchIssue returns bounded synthetic same-repo issue context.
func (c *Client) FetchIssue(ctx context.Context, installationID int64, owner, repo string, number int) (*forge.IssueSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	summary, ok := c.Issues[pullKey(owner, repo, number)]
	if !ok {
		return nil, errPullNotFound
	}
	copy := summary
	return &copy, nil
}

// ReconcileCheckRun fails closed: the example never writes to a forge.
// Publishing stays disabled unless an operator explicitly approves it
// through the shared publish gate and coordinator.
func (c *Client) ReconcileCheckRun(ctx context.Context, gate forge.PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, checkName, title, summary, conclusion string) (*forge.PublishOutcome, error) {
	return nil, forge.ErrPublishDisabled
}

// ReconcilePullReview fails closed: the example never posts reviews.
func (c *Client) ReconcilePullReview(ctx context.Context, gate forge.PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, body string, comments []forge.PullReviewComment) (*forge.PublishOutcome, error) {
	return nil, forge.ErrPublishDisabled
}

// FetchFile implements the optional forge.FileFetcher capability with the
// same defense real adapters use: validate the repository-relative path
// before any lookup (refusing traversal and absolute paths), then enforce
// the caller's byte cap. It performs read-only lookups only.
func (c *Client) FetchFile(ctx context.Context, installationID int64, owner, repo, path string, maxBytes int64) (*forge.FileContent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := forge.ValidateFilePath(path); err != nil {
		return nil, err
	}
	c.mu.Lock()
	content, ok := c.Files[owner+"/"+repo+"/"+path]
	c.mu.Unlock()
	if !ok {
		return nil, errPullNotFound
	}
	if maxBytes > 0 && int64(len(content)) > maxBytes {
		return nil, forge.ErrFileTooLarge
	}
	out := make([]byte, len(content))
	copy(out, content)
	return forge.NewFileContent(path, out), nil
}

// Compile-time assertions: the example satisfies the shared boundaries.
var (
	_ forge.Forge       = (*Client)(nil)
	_ forge.FileFetcher = (*Client)(nil)
)
