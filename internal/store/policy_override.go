package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// MaxPolicyOverrideBytes bounds one stored policy override document (64 KiB),
// matching the migration check constraint and the policy file bound.
const MaxPolicyOverrideBytes = 64 * 1024

// MaxPolicyOverrideActorBytes bounds the updated_by actor name.
const MaxPolicyOverrideActorBytes = 200

// PolicyOverride is one persisted scoped review policy override. An empty
// RepositoryID means the override applies to the whole workspace; a
// non-empty RepositoryID scopes it to one repository in the workspace.
// Policy is the strict policy JSON document (validated with policy.Parse
// before storage); it is never a secret and never carries execution
// settings. UpdatedBy is the verified actor name from the auth context,
// never a request-body value.
type PolicyOverride struct {
	WorkspaceID  ID              `json:"workspaceId"`
	RepositoryID ID              `json:"repositoryId,omitempty"`
	Policy       json.RawMessage `json:"policy"`
	UpdatedBy    string          `json:"updatedBy"`
	ActorID      ID              `json:"actorId,omitempty"`
	UpdatedAt    time.Time       `json:"updatedAt"`
}

// Scope returns "repository" when the override is repository-scoped and
// "workspace" otherwise.
func (o *PolicyOverride) Scope() string {
	if o != nil && strings.TrimSpace(string(o.RepositoryID)) != "" {
		return "repository"
	}
	return "workspace"
}

// Validate ensures the override fields are populated and bounded.
func (o *PolicyOverride) Validate() error {
	if o == nil {
		return ErrInvalidInput
	}
	if strings.TrimSpace(string(o.WorkspaceID)) == "" {
		return ErrInvalidInput
	}
	if len(o.Policy) == 0 || len(o.Policy) > MaxPolicyOverrideBytes {
		return ErrInvalidInput
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(o.Policy, &obj); err != nil || obj == nil {
		return ErrInvalidInput
	}
	if strings.TrimSpace(o.UpdatedBy) == "" || len(o.UpdatedBy) > MaxPolicyOverrideActorBytes {
		return ErrInvalidInput
	}
	return nil
}

// PolicyOverrideStore is the persistence surface for scoped review policy
// overrides (R30-18 review settings studio). The methods are also part of
// the main Store interface; this named interface lets the API server and
// worker detect support with a type assertion on narrower stores.
type PolicyOverrideStore interface {
	// GetPolicyOverride returns the override for one scope. An empty
	// repositoryID selects the workspace-scoped override. It returns
	// ErrNotFound when no override exists for the scope.
	GetPolicyOverride(ctx context.Context, workspaceID, repositoryID ID) (*PolicyOverride, error)
	// SetPolicyOverride inserts or replaces the override for one scope and
	// returns the stored row with its updated timestamp.
	SetPolicyOverride(ctx context.Context, override *PolicyOverride) (*PolicyOverride, error)
	// DeletePolicyOverride removes the override for one scope. It returns
	// ErrNotFound when no override exists for the scope.
	DeletePolicyOverride(ctx context.Context, workspaceID, repositoryID ID) error
	// ListPolicyOverrides returns every override stored for one workspace,
	// workspace scope first, then repository scopes ordered by repository ID.
	ListPolicyOverrides(ctx context.Context, workspaceID ID) ([]*PolicyOverride, error)
}
