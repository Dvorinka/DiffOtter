package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"
)

// Review look bounds.
const (
	MaxReviewLookNameChars       = 60
	MaxReviewLookAppearanceBytes = 4096
	MaxReviewLooksPerWorkspace   = 50
)

// ReviewLook is one look a workspace saved under its own name. Appearance is
// an output.appearance JSON object without an image address.
type ReviewLook struct {
	ID          ID              `json:"id"`
	WorkspaceID ID              `json:"workspaceId"`
	Name        string          `json:"name"`
	Appearance  json.RawMessage `json:"appearance"`
	CreatedBy   string          `json:"createdBy"`
	ActorID     ID              `json:"actorId,omitempty"`
	UpdatedAt   time.Time       `json:"updatedAt"`
}

// Validate ensures the look fields are populated and bounded.
func (l *ReviewLook) Validate() error {
	if l == nil || strings.TrimSpace(string(l.ID)) == "" || strings.TrimSpace(string(l.WorkspaceID)) == "" {
		return ErrInvalidInput
	}
	if l.Name == "" || strings.TrimSpace(l.Name) != l.Name || len([]rune(l.Name)) > MaxReviewLookNameChars || strings.ContainsFunc(l.Name, unicode.IsControl) {
		return ErrInvalidInput
	}
	var obj map[string]json.RawMessage
	if len(l.Appearance) > MaxReviewLookAppearanceBytes || json.Unmarshal(l.Appearance, &obj) != nil || obj == nil {
		return ErrInvalidInput
	}
	if strings.TrimSpace(l.CreatedBy) == "" || len(l.CreatedBy) > MaxPolicyOverrideActorBytes {
		return ErrInvalidInput
	}
	return nil
}

// ReviewLookStore persists the looks a workspace saved. Like QueueViewStore it
// is separate from Store, and the API server detects it by type assertion.
type ReviewLookStore interface {
	// ListReviewLooks returns the looks of one workspace ordered by name.
	ListReviewLooks(ctx context.Context, workspaceID ID) ([]*ReviewLook, error)
	// SaveReviewLook stores a look. Saving under an existing name replaces
	// that look and keeps its ID. It returns ErrInvalidInput when the
	// workspace limit is reached.
	SaveReviewLook(ctx context.Context, look *ReviewLook) (*ReviewLook, error)
	// DeleteReviewLook removes one look, or returns ErrNotFound.
	DeleteReviewLook(ctx context.Context, workspaceID, lookID ID) error
}
