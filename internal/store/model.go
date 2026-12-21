// Package store defines the DiffOtter data model and the storage interface
// used by the 0.2 GitHub shadow service. The types are stdlib-only so they can
// be compiled and unit-tested without a running Postgres instance; a Postgres
// implementation (pgx/goose) wires them up once a database is available.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

// ID is a stable opaque identifier for any stored record.
type ID string

// NewID returns a new random ID. Callers may replace this with a UUID generator
// when a Postgres backend is wired up; the store interface does not require it.
func NewID(prefix string) ID {
	return ID(prefix + time.Now().UTC().Format("20060102150405.999999"))
}

// Workspace is an operator-scoped container for repositories and runs.
type Workspace struct {
	ID        ID        `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

// Repository is a forge repository tracked by DiffOtter, tied to a workspace.
type Repository struct {
	ID                  ID        `json:"id"`
	WorkspaceID         ID        `json:"workspaceId"`
	InstallationID      int64     `json:"installationId"`
	ProviderRepository  ID        `json:"providerRepositoryId"` // immutable forge repository ID
	Owner               string    `json:"owner"`
	Name                string    `json:"name"`
	FullName            string    `json:"fullName"`
	RepositorySelection string    `json:"repositorySelection"` // "all" or "selected"
	CreatedAt           time.Time `json:"createdAt"`
}

// Delivery is a persisted, verified GitHub webhook delivery awaiting processing.
type Delivery struct {
	ID         ID        `json:"id"`
	Event      string    `json:"event"`
	DeliveryID string    `json:"deliveryId"`
	Body       []byte    `json:"body"`
	CreatedAt  time.Time `json:"createdAt"`
}

// Snapshot is an immutable capture of one diff scope, tied to a repository.
type Snapshot struct {
	ID                ID            `json:"id"`
	RepositoryID      ID            `json:"repositoryId"`
	PullRequestNumber int64         `json:"pullRequestNumber,omitempty"`
	Mode              snapshot.Mode `json:"mode"`
	Base              string        `json:"base"`
	Head              string        `json:"head"`
	PatchDigest       string        `json:"patchDigest"`
	Patch             []byte        `json:"-"`
	Complete          bool          `json:"complete"`
	IncompleteReasons []string      `json:"incompleteReasons,omitempty"`
	CreatedAt         time.Time     `json:"createdAt"`
}

// Run is one review execution attached to a snapshot under an effective policy.
type Run struct {
	ID             ID             `json:"id"`
	SnapshotID     ID             `json:"snapshotId"`
	PolicyRevision string         `json:"policyRevision"`
	State          review.State   `json:"state"`
	Verdict        review.Verdict `json:"verdict"`
	CreatedAt      time.Time      `json:"createdAt"`
	CompletedAt    *time.Time     `json:"completedAt,omitempty"`
}

// Finding is one review result finding with validated evidence anchors.
type Finding struct {
	ID         ID                `json:"id"`
	RunID      ID                `json:"runId"`
	Severity   review.Severity   `json:"severity"`
	Category   string            `json:"category"`
	Message    string            `json:"message"`
	Evidence   []review.Evidence `json:"evidence"`
	Suppressed bool              `json:"suppressed,omitempty"`
	CreatedAt  time.Time         `json:"createdAt"`
}

var (
	// ErrNotFound means a requested record does not exist.
	ErrNotFound = errors.New("store: record not found")
	// ErrDuplicate means a record with the same identity already exists.
	ErrDuplicate = errors.New("store: duplicate record")
	// ErrInvalidInput means the caller supplied invalid input.
	ErrInvalidInput = errors.New("store: invalid input")
)

// Store is the persistence interface for the 0.2 GitHub shadow service. A
// Postgres implementation satisfies this interface using pgx; no Postgres
// dependency is imported here so the package compiles offline.
type Store interface {
	// Workspaces
	CreateWorkspace(ctx Context, w *Workspace) error
	GetWorkspace(ctx Context, id ID) (*Workspace, error)
	ListWorkspaces(ctx Context) ([]*Workspace, error)

	// Repositories
	CreateRepository(ctx Context, r *Repository) error
	GetRepository(ctx Context, id ID) (*Repository, error)
	GetRepositoryByProvider(ctx Context, installationID int64, providerRepository ID) (*Repository, error)
	ListRepositories(ctx Context, workspaceID ID) ([]*Repository, error)

	// Deliveries
	RecordDelivery(ctx Context, d *Delivery) (bool, error) // bool = already existed
	ListDeliveries(ctx Context) ([]*Delivery, error)
	GetDelivery(ctx Context, id ID) (*Delivery, error)

	// Snapshots
	CreateSnapshot(ctx Context, s *Snapshot) error
	UpdateSnapshot(ctx Context, s *Snapshot) error
	GetSnapshot(ctx Context, id ID) (*Snapshot, error)
	ListSnapshots(ctx Context, repositoryID ID) ([]*Snapshot, error)

	// Runs
	CreateRun(ctx Context, r *Run) error
	GetRun(ctx Context, id ID) (*Run, error)
	ListRunsBySnapshot(ctx Context, snapshotID ID) ([]*Run, error)
	UpdateRunState(ctx Context, id ID, state review.State, verdict review.Verdict) error

	// Findings
	RecordFinding(ctx Context, f *Finding) error
	ListFindings(ctx Context, runID ID) ([]*Finding, error)
}

// Context is the context carried through store operations. It is the standard
// library context.Context so Postgres/sql implementations can apply
// cancellation, deadlines, and timeouts directly. It remains stdlib-only so the
// store package compiles offline without a Postgres driver.
type Context = context.Context

// Validate ensures the model fields are populated and well-formed.
func (w *Workspace) Validate() error {
	if strings.TrimSpace(string(w.ID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(w.Name) == "" {
		return ErrInvalidInput
	}
	return nil
}

func (r *Repository) Validate() error {
	if strings.TrimSpace(string(r.ID)) == "" {
		return ErrInvalidInput
	}
	if r.InstallationID <= 0 {
		return ErrInvalidInput
	}
	if strings.TrimSpace(string(r.ProviderRepository)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(r.Owner) == "" || strings.TrimSpace(r.Name) == "" {
		return ErrInvalidInput
	}
	switch r.RepositorySelection {
	case "", "all", "selected":
	default:
		return ErrInvalidInput
	}
	return nil
}

func (d *Delivery) Validate() error {
	if strings.TrimSpace(string(d.ID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(d.Event) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(d.DeliveryID) == "" {
		return ErrInvalidInput
	}
	if len(d.Body) == 0 {
		return ErrInvalidInput
	}
	return nil
}

func (s *Snapshot) Validate() error {
	if strings.TrimSpace(string(s.ID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(string(s.RepositoryID)) == "" {
		return ErrInvalidInput
	}
	if !s.Mode.Valid() {
		return ErrInvalidInput
	}
	if strings.TrimSpace(s.PatchDigest) == "" {
		return ErrInvalidInput
	}
	return nil
}

func (r *Run) Validate() error {
	if strings.TrimSpace(string(r.ID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(string(r.SnapshotID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(r.PolicyRevision) == "" {
		return ErrInvalidInput
	}
	if !r.State.Valid() {
		return ErrInvalidInput
	}
	if !r.Verdict.Valid() {
		return ErrInvalidInput
	}
	return nil
}

func (f *Finding) Validate() error {
	if strings.TrimSpace(string(f.ID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(string(f.RunID)) == "" {
		return ErrInvalidInput
	}
	if !f.Severity.Valid() {
		return ErrInvalidInput
	}
	if strings.TrimSpace(f.Category) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(f.Message) == "" {
		return ErrInvalidInput
	}
	if len(f.Evidence) == 0 {
		return ErrInvalidInput
	}
	return nil
}

// MarshalEvidence serializes review evidence to JSON-compatible bytes.
func MarshalEvidence(e []review.Evidence) ([]byte, error) {
	out := make([]struct {
		Path      string `json:"path"`
		Side      string `json:"side"`
		StartLine int    `json:"startLine"`
		EndLine   int    `json:"endLine"`
	}, 0, len(e))
	for _, a := range e {
		out = append(out, struct {
			Path      string `json:"path"`
			Side      string `json:"side"`
			StartLine int    `json:"startLine"`
			EndLine   int    `json:"endLine"`
		}{
			Path:      a.Path,
			Side:      string(a.Side),
			StartLine: a.StartLine,
			EndLine:   a.EndLine,
		})
	}
	return json.Marshal(out)
}

// UnmarshalEvidence deserializes evidence from JSON bytes.
func UnmarshalEvidence(data []byte) ([]review.Evidence, error) {
	var raw []struct {
		Path      string `json:"path"`
		Side      string `json:"side"`
		StartLine int    `json:"startLine"`
		EndLine   int    `json:"endLine"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	result := make([]review.Evidence, 0, len(raw))
	for _, a := range raw {
		side, ok := review.Side(a.Side).Valid()
		if !ok {
			return nil, fmt.Errorf("invalid evidence side %q", a.Side)
		}
		result = append(result, review.Evidence{
			Path:      a.Path,
			Side:      side,
			StartLine: a.StartLine,
			EndLine:   a.EndLine,
		})
	}
	return result, nil
}
