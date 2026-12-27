package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestMigrateSCIMProvisioningPreserveRows(t *testing.T) {
	dsn := createTestDatabase(t)
	db := openRawDB(t, dsn)
	applyMigrationUps(t, db, 0, 16)
	if _, err := db.Exec(`INSERT INTO workspaces (id, name) VALUES ('w-pre', 'pre-existing')`); err != nil {
		_ = db.Close()
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO principals (id, name, token_hash) VALUES ('pr-pre', 'alice', 'hash-alice')`); err != nil {
		_ = db.Close()
		t.Fatalf("seed principal: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close raw DB: %v", err)
	}

	applied, err := Migrate(context.Background(), dsn)
	if err != nil {
		t.Fatalf("Migrate SCIM upgrade: %v", err)
	}
	if len(applied) != 18 || applied[0] != "0017_scim_provisioning.sql" || applied[1] != "0018_audit_events.sql" || applied[2] != "0019_workspace_retention.sql" || applied[3] != "0020_finding_suggestions.sql" || applied[4] != "0021_command_replies.sql" || applied[5] != "0022_run_unanchored.sql" || applied[6] != "0023_run_docstrings.sql" || applied[7] != "0024_run_prereview.sql" || applied[8] != "0025_run_finishing_touches.sql" || applied[9] != "0026_webhook_outbox.sql" || applied[10] != "0027_policy_overrides.sql" || applied[11] != "0028_queue_saved_views.sql" || applied[12] != "0029_delivery_claim_indexes.sql" || applied[13] != "0030_finding_support.sql" || applied[14] != "0031_fix_pr_intents.sql" || applied[15] != "0032_agent_tokens.sql" || applied[16] != "0033_review_looks.sql" || applied[17] != "0034_snapshot_skipped_files.sql" {
		t.Fatalf("upgrade applied = %v, want [0017_scim_provisioning.sql 0018_audit_events.sql 0019_workspace_retention.sql 0020_finding_suggestions.sql 0021_command_replies.sql 0022_run_unanchored.sql 0023_run_docstrings.sql 0024_run_prereview.sql 0025_run_finishing_touches.sql 0026_webhook_outbox.sql 0027_policy_overrides.sql 0028_queue_saved_views.sql 0029_delivery_claim_indexes.sql 0030_finding_support.sql 0031_fix_pr_intents.sql 0032_agent_tokens.sql 0033_review_looks.sql 0034_snapshot_skipped_files.sql]", applied)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	principal, err := s.GetPrincipal(context.Background(), "pr-pre")
	if err != nil {
		t.Fatalf("GetPrincipal after SCIM migration: %v", err)
	}
	if principal.Name != "alice" || principal.ExternalID != "" || principal.DisplayName != "" || principal.UpdatedAt.IsZero() {
		t.Fatalf("preserved principal = %+v", principal)
	}
}

func TestPostgresSCIMStorePersistenceAndRevocation(t *testing.T) {
	dsn := createTestDatabase(t)
	ctx := context.Background()
	if _, err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	workspace := &store.Workspace{Name: "scim-workspace"}
	if err := s.CreateWorkspace(ctx, workspace); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	repository := &store.Repository{
		WorkspaceID: workspace.ID, InstallationID: 1, ProviderRepository: "repo-1",
		Owner: "octo", Name: "one", FullName: "octo/one", RepositorySelection: "selected",
		AccessState: store.RepositoryActive,
	}
	if err := s.CreateRepository(ctx, repository); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	principal := &store.Principal{
		Name: "alice", DisplayName: "Alice", ExternalID: "ext-alice", TokenHash: "hash-alice",
	}
	if err := s.CreatePrincipal(ctx, principal); err != nil {
		t.Fatalf("CreatePrincipal: %v", err)
	}
	found, err := s.GetPrincipalByExternalID(ctx, "ext-alice")
	if err != nil || found.ID != principal.ID {
		t.Fatalf("GetPrincipalByExternalID = %+v, %v", found, err)
	}
	updated, err := s.UpdatePrincipalSCIM(ctx, principal.ID, "alice-updated", "Alice Updated", "ext-alice-updated", nil)
	if err != nil || updated.Name != "alice-updated" || updated.DisplayName != "Alice Updated" || updated.ExternalID != "ext-alice-updated" {
		t.Fatalf("UpdatePrincipalSCIM = %+v, %v", updated, err)
	}
	if _, err := s.UpdatePrincipalSCIM(ctx, principal.ID, "alice-updated", "Alice Updated", "ext-alice-updated", nil); err != nil {
		t.Fatalf("idempotent UpdatePrincipalSCIM: %v", err)
	}
	if err := s.CreatePrincipal(ctx, &store.Principal{Name: "bob", ExternalID: "ext-alice-updated", TokenHash: "hash-bob"}); !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("duplicate external ID = %v, want ErrDuplicate", err)
	}

	group := &store.SCIMGroup{
		DisplayName: "Reviewers", ExternalID: "group-ext", WorkspaceID: workspace.ID,
		RepositoryID: repository.ID, Capability: "review",
	}
	if err := s.CreateSCIMGroup(ctx, group, []store.ID{principal.ID, principal.ID}); err != nil {
		t.Fatalf("CreateSCIMGroup: %v", err)
	}
	members, err := s.ListSCIMGroupMembers(ctx, group.ID)
	if err != nil || len(members) != 1 || members[0].ID != principal.ID {
		t.Fatalf("ListSCIMGroupMembers = %+v, %v", members, err)
	}
	effective, err := s.ListEffectiveMemberships(ctx, principal.ID)
	if err != nil || len(effective) != 1 || effective[0].WorkspaceID != workspace.ID || effective[0].RepositoryID != repository.ID || effective[0].Capability != "review" {
		t.Fatalf("ListEffectiveMemberships = %+v, %v", effective, err)
	}
	direct, err := s.ListMemberships(ctx, principal.ID)
	if err != nil || len(direct) != 0 {
		t.Fatalf("direct memberships changed by SCIM group = %+v, %v", direct, err)
	}
	revoked := true
	if _, err := s.UpdatePrincipalSCIM(ctx, principal.ID, "alice-updated", "Alice Updated", "ext-alice-updated", &revoked); err != nil {
		t.Fatalf("UpdatePrincipalSCIM with revocation: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	s, err = Open(dsn)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer func() { _ = s.Close() }()
	persisted, err := s.GetPrincipalByExternalID(ctx, "ext-alice-updated")
	if err != nil || persisted.RevokedAt == nil || persisted.DisplayName != "Alice Updated" {
		t.Fatalf("persisted principal = %+v, %v", persisted, err)
	}
	persistedGroup, err := s.GetSCIMGroup(ctx, group.ID)
	if err != nil || persistedGroup.DisplayName != "Reviewers" || persistedGroup.Capability != "review" {
		t.Fatalf("persisted group = %+v, %v", persistedGroup, err)
	}
	effective, err = s.ListEffectiveMemberships(ctx, principal.ID)
	if err != nil || len(effective) != 1 {
		t.Fatalf("effective memberships after reopen = %+v, %v", effective, err)
	}
	reactivated, err := s.SetPrincipalRevoked(ctx, principal.ID, false)
	if err != nil || reactivated.RevokedAt != nil {
		t.Fatalf("reactivated principal = %+v, %v", reactivated, err)
	}

	persistedGroup.DisplayName = "Operators"
	persistedGroup.Capability = "operate"
	if err := s.UpdateSCIMGroup(ctx, persistedGroup, []store.ID{principal.ID}); err != nil {
		t.Fatalf("UpdateSCIMGroup: %v", err)
	}
	effective, err = s.ListEffectiveMemberships(ctx, principal.ID)
	if err != nil || len(effective) != 1 || effective[0].Capability != "operate" {
		t.Fatalf("effective memberships after group update = %+v, %v", effective, err)
	}
	rolledBack := *persistedGroup
	rolledBack.DisplayName = "Must Roll Back"
	if err := s.UpdateSCIMGroup(ctx, &rolledBack, []store.ID{"missing-principal"}); err == nil {
		t.Fatal("group update with missing principal unexpectedly succeeded")
	}
	afterRollback, err := s.GetSCIMGroup(ctx, group.ID)
	if err != nil || afterRollback.DisplayName != "Operators" {
		t.Fatalf("group update was not atomic: %+v, %v", afterRollback, err)
	}
	effective, err = s.ListEffectiveMemberships(ctx, principal.ID)
	if err != nil || len(effective) != 1 {
		t.Fatalf("memberships after rolled back update = %+v, %v", effective, err)
	}
	if err := s.SetSCIMGroupMembers(ctx, group.ID, nil); err != nil {
		t.Fatalf("clear group members: %v", err)
	}
	effective, err = s.ListEffectiveMemberships(ctx, principal.ID)
	if err != nil || len(effective) != 0 {
		t.Fatalf("effective memberships after clear = %+v, %v", effective, err)
	}
	if err := s.SetSCIMGroupMembers(ctx, group.ID, []store.ID{principal.ID}); err != nil {
		t.Fatalf("restore group member: %v", err)
	}
	if err := s.DeleteSCIMGroup(ctx, group.ID); err != nil {
		t.Fatalf("DeleteSCIMGroup: %v", err)
	}
	if _, err := s.GetSCIMGroup(ctx, group.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetSCIMGroup after delete = %v", err)
	}
	effective, err = s.ListEffectiveMemberships(ctx, principal.ID)
	if err != nil || len(effective) != 0 {
		t.Fatalf("effective memberships after group delete = %+v, %v", effective, err)
	}
}
