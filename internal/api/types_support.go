package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

// Problem is a RFC 7807 problem detail for API errors.
type Problem struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail"`
	Instance string `json:"instance,omitempty"`
}

// Error implements the error interface for Problem.
func (p *Problem) Error() string {
	return fmt.Sprintf("%s: %s (status %d)", p.Title, p.Detail, p.Status)
}

// Unwrap returns the sentinel error corresponding to the problem's status code,
// so errors.Is works with api sentinel errors.
func (p *Problem) Unwrap() error {
	switch p.Status {
	case 404:
		return ErrNotFound
	case 403:
		return ErrForbidden
	case 401:
		return ErrUnauthorized
	case 400:
		return ErrInvalidInput
	case 409:
		return ErrConflict
	default:
		return nil
	}
}

// ErrNotFound means a requested API resource does not exist.
var ErrNotFound = errors.New("api: record not found")

// ErrForbidden means the caller lacks workspace/repository authorization.
var ErrForbidden = errors.New("api: forbidden")

// ErrUnauthorized means the request lacks valid authentication.
var ErrUnauthorized = errors.New("api: unauthorized")

// ErrInvalidInput means the caller supplied invalid input.
var ErrInvalidInput = errors.New("api: invalid input")

// ErrConflict means an optimistic concurrency check or state precondition failed.
var ErrConflict = errors.New("api: conflict")

// Conflict returns a 409 Problem detail.
func Conflict(instance, detail string) *Problem {
	return &Problem{
		Type:     "https://diffotter.example.com/problems/conflict",
		Title:    "Conflict",
		Status:   409,
		Detail:   detail,
		Instance: instance,
	}
}

// NotFound returns a Problem for a missing resource.
func NotFound(instance, detail string) *Problem {
	return &Problem{
		Type:     "https://diffotter.example.com/problems/not-found",
		Title:    "Not Found",
		Status:   404,
		Detail:   detail,
		Instance: instance,
	}
}

// Forbidden returns a Problem for an authorization failure.
func Forbidden(instance, detail string) *Problem {
	return &Problem{
		Type:     "https://diffotter.example.com/problems/forbidden",
		Title:    "Forbidden",
		Status:   403,
		Detail:   detail,
		Instance: instance,
	}
}

// Unauthorized returns a Problem for a missing or invalid authentication.
func Unauthorized(instance, detail string) *Problem {
	return &Problem{
		Type:     "https://diffotter.example.com/problems/unauthorized",
		Title:    "Unauthorized",
		Status:   401,
		Detail:   detail,
		Instance: instance,
	}
}

// InvalidInput returns a Problem for invalid caller input.
func InvalidInput(instance, detail string) *Problem {
	return &Problem{
		Type:     "https://diffotter.example.com/problems/invalid-input",
		Title:    "Invalid Input",
		Status:   400,
		Detail:   detail,
		Instance: instance,
	}
}

// Validate checks the installation invariants required by the API contract.
func (i *Installation) Validate() error {
	var problems []string
	if i.ID <= 0 {
		problems = append(problems, "id is required")
	}
	if strings.TrimSpace(i.AccountLogin) == "" {
		problems = append(problems, "accountLogin is required")
	}
	if !i.RepositorySelection.Valid() {
		problems = append(problems, fmt.Sprintf("repositorySelection %q is not supported", i.RepositorySelection))
	}
	if !i.AccessState.Valid() {
		problems = append(problems, fmt.Sprintf("accessState %q is not supported", i.AccessState))
	}
	for name, value := range i.Permissions {
		if value != "read" && value != "write" {
			problems = append(problems, fmt.Sprintf("permissions.%s must be read or write, got %q", name, value))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// Validate checks the repository invariants required by the API contract.
func (r *Repository) Validate() error {
	var problems []string
	if strings.TrimSpace(string(r.ID)) == "" {
		problems = append(problems, "id is required")
	}
	if strings.TrimSpace(r.WorkspaceID) == "" {
		problems = append(problems, "workspaceId is required")
	}
	if r.InstallationID <= 0 {
		problems = append(problems, "installationId is required")
	}
	if strings.TrimSpace(string(r.ProviderRepositoryID)) == "" {
		problems = append(problems, "providerRepositoryId is required")
	}
	if strings.TrimSpace(r.Owner) == "" || strings.TrimSpace(r.Name) == "" {
		problems = append(problems, "owner and name are required")
	}
	if !r.RepositorySelection.Valid() {
		problems = append(problems, fmt.Sprintf("repositorySelection %q is not supported", r.RepositorySelection))
	}
	if !r.AccessState.Valid() {
		problems = append(problems, fmt.Sprintf("accessState %q is not supported", r.AccessState))
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// Validate checks the snapshot invariants required by the API contract.
func (s *Snapshot) Validate() error {
	var problems []string
	if strings.TrimSpace(string(s.ID)) == "" {
		problems = append(problems, "id is required")
	}
	if strings.TrimSpace(string(s.RepositoryID)) == "" {
		problems = append(problems, "repositoryId is required")
	}
	if !s.Mode.Valid() {
		problems = append(problems, fmt.Sprintf("mode %q is not supported", s.Mode))
	}
	if strings.TrimSpace(s.Base) == "" {
		problems = append(problems, "base is required")
	}
	if strings.TrimSpace(s.Head) == "" {
		problems = append(problems, "head is required")
	}
	if strings.TrimSpace(s.PatchDigest) == "" {
		problems = append(problems, "patchDigest is required")
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// Validate checks the run invariants required by the API contract.
func (r *Run) Validate() error {
	var problems []string
	if strings.TrimSpace(string(r.ID)) == "" {
		problems = append(problems, "id is required")
	}
	if strings.TrimSpace(string(r.SnapshotID)) == "" {
		problems = append(problems, "snapshotId is required")
	}
	if strings.TrimSpace(r.PolicyRevision) == "" {
		problems = append(problems, "policyRevision is required")
	}
	if !r.State.Valid() {
		problems = append(problems, fmt.Sprintf("state %q is not supported", r.State))
	}
	if !r.Verdict.Valid() {
		problems = append(problems, fmt.Sprintf("verdict %q is not supported", r.Verdict))
	}
	if r.State == StateCompleted {
		if r.Verdict == VerdictUnknown {
			problems = append(problems, "completed run requires a concrete verdict")
		}
		if len(r.IncompleteReasons) != 0 {
			problems = append(problems, "completed run must not include incompleteReasons")
		}
	} else if r.Verdict != VerdictUnknown {
		problems = append(problems, fmt.Sprintf("state %q requires verdict %q", r.State, VerdictUnknown))
	} else if r.State != StatePending && len(r.IncompleteReasons) == 0 {
		// A queued/pending run has not executed yet, so it carries no reasons
		// or coverage. Terminal non-completed states must explain why there is
		// no result. This keeps the API representable for runs the worker has
		// claimed but not completed, matching how the store creates them.
		problems = append(problems, fmt.Sprintf("state %q requires at least one incomplete reason", r.State))
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	if r.Support != nil {
		if err := review.ValidateSupportSummary(*r.Support); err != nil {
			return fmt.Errorf("support: %w", err)
		}
	}
	return nil
}

// Validate checks the finding invariants required by the API contract.
func (f *Finding) Validate() error {
	var problems []string
	if strings.TrimSpace(string(f.ID)) == "" {
		problems = append(problems, "id is required")
	}
	if strings.TrimSpace(string(f.RunID)) == "" {
		problems = append(problems, "runId is required")
	}
	if !f.Severity.Valid() {
		problems = append(problems, fmt.Sprintf("severity %q is not supported", f.Severity))
	}
	if strings.TrimSpace(f.Category) == "" {
		problems = append(problems, "category is required")
	}
	if strings.TrimSpace(f.Message) == "" {
		problems = append(problems, "message is required")
	}
	if len(f.Evidence) == 0 {
		problems = append(problems, "evidence requires at least one anchor")
	}
	for j, anchor := range f.Evidence {
		if strings.TrimSpace(anchor.Path) == "" {
			problems = append(problems, fmt.Sprintf("evidence[%d].path is required", j))
		}
		if !anchor.Side.Valid() {
			problems = append(problems, fmt.Sprintf("evidence[%d].side %q must be %q or %q", j, anchor.Side, SideOld, SideNew))
		}
		if anchor.StartLine < 1 {
			problems = append(problems, fmt.Sprintf("evidence[%d].startLine must be >= 1", j))
		}
		if anchor.EndLine < anchor.StartLine {
			problems = append(problems, fmt.Sprintf("evidence[%d].endLine %d is before startLine %d", j, anchor.EndLine, anchor.StartLine))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	if f.Support != nil {
		if err := review.ValidateFindingSupport(*f.Support); err != nil {
			return fmt.Errorf("support: %w", err)
		}
	}
	return nil
}

// Validate checks the coverage invariants required by the API contract.
func (c *Coverage) Validate() error {
	var problems []string
	if c.FilesSeen < 0 {
		problems = append(problems, "filesSeen must not be negative")
	}
	if c.FilesAnalyzed < 0 {
		problems = append(problems, "filesAnalyzed must not be negative")
	}
	if c.FilesAnalyzed > c.FilesSeen {
		problems = append(problems, fmt.Sprintf("filesAnalyzed (%d) exceeds filesSeen (%d)", c.FilesAnalyzed, c.FilesSeen))
	}
	if len(c.Skipped) > c.FilesSeen {
		problems = append(problems, fmt.Sprintf("skipped (%d) exceeds filesSeen (%d)", len(c.Skipped), c.FilesSeen))
	}
	seen := make(map[string]struct{}, len(c.Skipped))
	for i, sk := range c.Skipped {
		if strings.TrimSpace(sk.Path) == "" {
			problems = append(problems, fmt.Sprintf("skipped[%d].path is required", i))
		} else if _, ok := seen[sk.Path]; ok {
			problems = append(problems, fmt.Sprintf("skipped has duplicate path %q", sk.Path))
		} else {
			seen[sk.Path] = struct{}{}
		}
		if strings.TrimSpace(sk.Reason) == "" {
			problems = append(problems, fmt.Sprintf("skipped[%d].reason is required", i))
		}
	}
	for i, rf := range c.RelatedFiles {
		if strings.TrimSpace(rf.Repository) == "" {
			problems = append(problems, fmt.Sprintf("relatedFiles[%d].repository is required", i))
		}
		if strings.TrimSpace(rf.Path) == "" {
			problems = append(problems, fmt.Sprintf("relatedFiles[%d].path is required", i))
		}
		switch rf.Status {
		case review.RelatedFileFetched:
			if strings.TrimSpace(rf.Digest) == "" {
				problems = append(problems, fmt.Sprintf("relatedFiles[%d].digest is required for a fetched file", i))
			}
			if rf.Bytes < 0 {
				problems = append(problems, fmt.Sprintf("relatedFiles[%d].bytes must not be negative", i))
			}
		case review.RelatedFileSkipped:
			if strings.TrimSpace(rf.Reason) == "" {
				problems = append(problems, fmt.Sprintf("relatedFiles[%d].reason is required for a skipped file", i))
			}
		default:
			problems = append(problems, fmt.Sprintf("relatedFiles[%d].status %q is not supported", i, rf.Status))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// ToReviewCoverage converts an api.Coverage to a review.Coverage.
func ToReviewCoverage(c *Coverage) review.Coverage {
	skipped := make([]review.SkippedFile, 0, len(c.Skipped))
	for _, sk := range c.Skipped {
		skipped = append(skipped, review.SkippedFile{Path: sk.Path, Reason: sk.Reason})
	}
	related := make([]review.RelatedFileRecord, 0, len(c.RelatedFiles))
	for _, rf := range c.RelatedFiles {
		related = append(related, review.RelatedFileRecord{
			Repository: rf.Repository,
			Path:       rf.Path,
			Status:     rf.Status,
			Bytes:      rf.Bytes,
			Digest:     rf.Digest,
			Reason:     rf.Reason,
		})
	}
	return review.Coverage{
		FilesSeen:     c.FilesSeen,
		FilesAnalyzed: c.FilesAnalyzed,
		Skipped:       skipped,
		RelatedFiles:  related,
	}
}

// FromReviewCoverage converts a review.Coverage to an api.Coverage.
func FromReviewCoverage(c review.Coverage) Coverage {
	skipped := make([]SkippedFile, 0, len(c.Skipped))
	for _, sk := range c.Skipped {
		skipped = append(skipped, SkippedFile{Path: sk.Path, Reason: sk.Reason})
	}
	related := make([]RelatedFileRecord, 0, len(c.RelatedFiles))
	for _, rf := range c.RelatedFiles {
		related = append(related, RelatedFileRecord{
			Repository: rf.Repository,
			Path:       rf.Path,
			Status:     rf.Status,
			Bytes:      rf.Bytes,
			Digest:     rf.Digest,
			Reason:     rf.Reason,
		})
	}
	return Coverage{
		FilesSeen:     c.FilesSeen,
		FilesAnalyzed: c.FilesAnalyzed,
		Skipped:       skipped,
		RelatedFiles:  related,
	}
}

// MarshalJSON writes deterministic indented JSON for the Installation.
func (i *Installation) MarshalJSON() ([]byte, error) {
	type Alias Installation
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(i),
	})
}

// MarshalJSON writes deterministic indented JSON for the Repository.
func (r *Repository) MarshalJSON() ([]byte, error) {
	type Alias Repository
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(r),
	})
}

// MarshalJSON writes deterministic indented JSON for the Snapshot.
func (s *Snapshot) MarshalJSON() ([]byte, error) {
	type Alias Snapshot
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(s),
	})
}

// MarshalJSON writes deterministic indented JSON for the Run.
func (r *Run) MarshalJSON() ([]byte, error) {
	type Alias Run
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(r),
	})
}

// MarshalJSON writes deterministic indented JSON for the Finding.
func (f *Finding) MarshalJSON() ([]byte, error) {
	type Alias Finding
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(f),
	})
}

// MarshalJSON writes deterministic indented JSON for the Problem.
func (p *Problem) MarshalJSON() ([]byte, error) {
	type Alias Problem
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(p),
	})
}

// IsNotFound reports whether err is an api not-found error.
func IsNotFound(err error) bool {
	return errors.Is(err, ErrNotFound)
}

// IsForbidden reports whether err is an api forbidden error.
func IsForbidden(err error) bool {
	return errors.Is(err, ErrForbidden)
}

// IsUnauthorized reports whether err is an api unauthorized error.
func IsUnauthorized(err error) bool {
	return errors.Is(err, ErrUnauthorized)
}

// ToAPIState converts an engine review state to its API representation. The
// two share the same six values, so this is a total mapping for valid states.
func ToAPIState(s review.State) State {
	return State(s)
}

// FromAPIState converts an API state back to the engine review state,
// rejecting values the engine does not produce.
func FromAPIState(s State) (review.State, error) {
	if !s.Valid() {
		return "", fmt.Errorf("api: unknown run state %q", s)
	}
	return review.State(s), nil
}
