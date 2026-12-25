package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestPolicyOverridesWorkspaceAndRepositoryScopes(t *testing.T) {
	dsn := createTestDatabase(t)
	if _, err := Migrate(context.Background(), dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()

	ws := &store.Workspace{Name: "pol-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	wsID := ws.ID

	// Missing override reads as ErrNotFound for both scopes.
	if _, err := s.GetPolicyOverride(ctx, wsID, ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("get missing workspace override = %v, want ErrNotFound", err)
	}
	if _, err := s.GetPolicyOverride(ctx, wsID, "r-pol"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("get missing repository override = %v, want ErrNotFound", err)
	}

	wsPolicy := []byte(`{"schemaVersion":1,"profile":"chill"}`)
	saved, err := s.SetPolicyOverride(ctx, &store.PolicyOverride{
		WorkspaceID: wsID,
		Policy:      wsPolicy,
		UpdatedBy:   "alice",
	})
	if err != nil {
		t.Fatalf("set workspace override: %v", err)
	}
	if saved.Scope() != "workspace" || saved.UpdatedBy != "alice" || saved.UpdatedAt.IsZero() {
		t.Fatalf("saved workspace override = %+v", saved)
	}
	// JSONB normalizes key order and spacing; compare semantically.
	var savedDoc, wantDoc map[string]any
	if err := json.Unmarshal(saved.Policy, &savedDoc); err != nil {
		t.Fatalf("saved policy is not an object: %v", err)
	}
	if err := json.Unmarshal(wsPolicy, &wantDoc); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(savedDoc, wantDoc) {
		t.Fatalf("saved policy = %s, want %s", saved.Policy, wsPolicy)
	}

	// Upsert replaces the workspace-scoped row instead of duplicating it.
	updated, err := s.SetPolicyOverride(ctx, &store.PolicyOverride{
		WorkspaceID: wsID,
		Policy:      []byte(`{"schemaVersion":1,"profile":"quiet"}`),
		UpdatedBy:   "bob",
	})
	if err != nil {
		t.Fatalf("upsert workspace override: %v", err)
	}
	if updated.UpdatedBy != "bob" || !strings.Contains(string(updated.Policy), "quiet") {
		t.Fatalf("upserted override = %+v", updated)
	}

	// Repository scope is independent from the workspace scope.
	repoSaved, err := s.SetPolicyOverride(ctx, &store.PolicyOverride{
		WorkspaceID:  wsID,
		RepositoryID: "r-pol",
		Policy:       []byte(`{"schemaVersion":1,"failOn":"error"}`),
		UpdatedBy:    "alice",
	})
	if err != nil {
		t.Fatalf("set repository override: %v", err)
	}
	if repoSaved.Scope() != "repository" || repoSaved.RepositoryID != "r-pol" {
		t.Fatalf("saved repository override = %+v", repoSaved)
	}

	// The verified actor comes from the context, never the payload.
	actorCtx := store.WithActorID(ctx, "pr-1")
	if _, err := s.SetPolicyOverride(actorCtx, &store.PolicyOverride{
		WorkspaceID: wsID,
		Policy:      []byte(`{"schemaVersion":1,"minSeverity":"warning"}`),
		UpdatedBy:   "alice",
		ActorID:     "pr-forged",
	}); err != nil {
		t.Fatalf("set override with actor context: %v", err)
	}
	got, err := s.GetPolicyOverride(ctx, wsID, "")
	if err != nil {
		t.Fatalf("get override: %v", err)
	}
	if got.ActorID != "pr-1" {
		t.Fatalf("actor_id = %q, want context actor pr-1 (payload value must be ignored)", got.ActorID)
	}

	// List returns workspace scope first, then repository scopes ordered.
	if _, err := s.SetPolicyOverride(ctx, &store.PolicyOverride{
		WorkspaceID:  wsID,
		RepositoryID: "r-aaa",
		Policy:       []byte(`{"schemaVersion":1}`),
		UpdatedBy:    "alice",
	}); err != nil {
		t.Fatalf("set second repository override: %v", err)
	}
	list, err := s.ListPolicyOverrides(ctx, wsID)
	if err != nil {
		t.Fatalf("list overrides: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("list = %d overrides, want 3", len(list))
	}
	if list[0].RepositoryID != "" || list[1].RepositoryID != "r-aaa" || list[2].RepositoryID != "r-pol" {
		t.Fatalf("list order = %+v", list)
	}

	// Delete removes exactly one scope.
	if err := s.DeletePolicyOverride(ctx, wsID, "r-pol"); err != nil {
		t.Fatalf("delete repository override: %v", err)
	}
	if _, err := s.GetPolicyOverride(ctx, wsID, "r-pol"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("get deleted repository override = %v, want ErrNotFound", err)
	}
	if _, err := s.GetPolicyOverride(ctx, wsID, ""); err != nil {
		t.Fatalf("workspace override survived repository delete: %v", err)
	}
	if err := s.DeletePolicyOverride(ctx, wsID, "r-pol"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("delete missing override = %v, want ErrNotFound", err)
	}
}

func TestPolicyOverridesBoundsAndValidation(t *testing.T) {
	dsn := createTestDatabase(t)
	if _, err := Migrate(context.Background(), dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()
	ws := &store.Workspace{Name: "bounds-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	wsID := ws.ID

	cases := []struct {
		name     string
		override *store.PolicyOverride
	}{
		{"missing workspace", &store.PolicyOverride{Policy: []byte(`{"schemaVersion":1}`), UpdatedBy: "a"}},
		{"empty policy", &store.PolicyOverride{WorkspaceID: wsID, UpdatedBy: "a"}},
		{"non-object policy", &store.PolicyOverride{WorkspaceID: wsID, Policy: []byte(`[1,2]`), UpdatedBy: "a"}},
		{"malformed policy", &store.PolicyOverride{WorkspaceID: wsID, Policy: []byte(`{"schemaVersion":`), UpdatedBy: "a"}},
		{"missing actor", &store.PolicyOverride{WorkspaceID: wsID, Policy: []byte(`{"schemaVersion":1}`)}},
		{"oversized policy", &store.PolicyOverride{WorkspaceID: wsID, Policy: []byte(`{"schemaVersion":1,"pad":"` + strings.Repeat("x", store.MaxPolicyOverrideBytes) + `"}`), UpdatedBy: "a"}},
		{"oversized actor", &store.PolicyOverride{WorkspaceID: wsID, Policy: []byte(`{"schemaVersion":1}`), UpdatedBy: strings.Repeat("a", store.MaxPolicyOverrideActorBytes+1)}},
	}
	for _, tc := range cases {
		if _, err := s.SetPolicyOverride(ctx, tc.override); !errors.Is(err, store.ErrInvalidInput) {
			t.Errorf("%s: SetPolicyOverride = %v, want ErrInvalidInput", tc.name, err)
		}
	}

	// The database check constraints also reject invalid documents written
	// outside the store validation path.
	raw := openRawDB(t, dsn)
	defer func() { _ = raw.Close() }()
	if _, err := raw.Exec(`INSERT INTO policy_overrides (workspace_id, repository_id, policy, updated_by) VALUES ($1, NULL, '[1,2]'::jsonb, 'a')`, wsID); err == nil {
		t.Fatal("raw insert of non-object policy unexpectedly succeeded")
	}
	if _, err := raw.Exec(`INSERT INTO policy_overrides (workspace_id, repository_id, policy, updated_by) VALUES ($1, NULL, $2::jsonb, 'a')`, wsID, `{"pad":"`+strings.Repeat("x", store.MaxPolicyOverrideBytes)+`"}`); err == nil {
		t.Fatal("raw insert of oversized policy unexpectedly succeeded")
	}
}
