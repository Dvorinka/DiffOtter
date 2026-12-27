package postgres

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestMigrateEmptyAndIdempotent(t *testing.T) {
	dsn := createTestDatabase(t)
	ctx := context.Background()

	applied, err := Migrate(ctx, dsn)
	if err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if len(applied) < 34 {
		t.Fatalf("applied = %d migrations, want >= 34: %v", len(applied), applied)
	}
	if applied[len(applied)-1] != "0034_snapshot_skipped_files.sql" {
		t.Fatalf("last applied = %q, want 0034_snapshot_skipped_files.sql", applied[len(applied)-1])
	}

	// Second call is a no-op.
	again, err := Migrate(ctx, dsn)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("expected 0 newly applied migrations on second run, got %v", again)
	}

	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	for _, idx := range []string{"deliveries_pending_due_idx", "deliveries_claimed_expiry_idx", "snapshots_repo_pr_created_idx"} {
		if !indexExists(ctx, s.db, idx) {
			t.Fatalf("migration 0029 index %s missing or invalid", idx)
		}
	}
	stats, err := s.DBStats(ctx)
	if err != nil {
		t.Fatalf("DBStats: %v", err)
	}
	if stats.PendingMigrations != 0 || stats.AppliedMigrations != len(applied) {
		t.Fatalf("stats = %+v", stats)
	}
}

// Concurrent --auto-migrate callers (api + webhook + worker booting together
// against a fresh database) must serialize instead of racing DDL.
func TestMigrateConcurrentCallers(t *testing.T) {
	dsn := createTestDatabase(t)
	ctx := context.Background()
	const callers = 4
	var wg sync.WaitGroup
	errs := make([]error, callers)
	appliedCounts := make([]int, callers)
	for i := range callers {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			applied, err := Migrate(ctx, dsn)
			appliedCounts[slot] = len(applied)
			errs[slot] = err
		}(i)
	}
	wg.Wait()
	total := 0
	for i := range callers {
		if errs[i] != nil {
			t.Fatalf("caller %d Migrate: %v", i, errs[i])
		}
		total += appliedCounts[i]
	}
	if total < 20 {
		t.Fatalf("total newly applied across callers = %d, want >= 20 (each migration exactly once): %v", total, appliedCounts)
	}
}

func TestMigrateBaselinesPreMigratedSchema(t *testing.T) {
	dsn := createTestDatabase(t)
	db := openRawDB(t, dsn)
	// Apply 0001..0009 via raw SQL without creating diffotter_schema_migrations.
	applyMigrationUps(t, db, 0, 9)
	if _, err := db.Exec(`INSERT INTO workspaces (id, name) VALUES ('w-pre', 'pre-existing')`); err != nil {
		_ = db.Close()
		t.Fatalf("seed workspace: %v", err)
	}
	_ = db.Close()

	applied, err := Migrate(context.Background(), dsn)
	if err != nil {
		t.Fatalf("Migrate on pre-migrated DB: %v", err)
	}
	if len(applied) != 25 || applied[0] != "0010_issue_context.sql" || applied[1] != "0011_delivery_retry.sql" || applied[2] != "0012_publish_claims.sql" || applied[3] != "0013_principals.sql" || applied[4] != "0014_actor_ids.sql" || applied[5] != "0015_forge_columns.sql" || applied[6] != "0016_oidc_principals.sql" || applied[7] != "0017_scim_provisioning.sql" || applied[8] != "0018_audit_events.sql" || applied[9] != "0019_workspace_retention.sql" || applied[10] != "0020_finding_suggestions.sql" || applied[11] != "0021_command_replies.sql" || applied[12] != "0022_run_unanchored.sql" || applied[13] != "0023_run_docstrings.sql" || applied[14] != "0024_run_prereview.sql" || applied[15] != "0025_run_finishing_touches.sql" || applied[16] != "0026_webhook_outbox.sql" || applied[17] != "0027_policy_overrides.sql" || applied[18] != "0028_queue_saved_views.sql" || applied[19] != "0029_delivery_claim_indexes.sql" || applied[20] != "0030_finding_support.sql" || applied[21] != "0031_fix_pr_intents.sql" || applied[22] != "0032_agent_tokens.sql" || applied[23] != "0033_review_looks.sql" || applied[24] != "0034_snapshot_skipped_files.sql" {
		t.Fatalf("applied = %v, want [0010_issue_context.sql 0011_delivery_retry.sql 0012_publish_claims.sql 0013_principals.sql 0014_actor_ids.sql 0015_forge_columns.sql 0016_oidc_principals.sql 0017_scim_provisioning.sql 0018_audit_events.sql 0019_workspace_retention.sql 0020_finding_suggestions.sql 0021_command_replies.sql 0022_run_unanchored.sql 0023_run_docstrings.sql 0024_run_prereview.sql 0025_run_finishing_touches.sql 0026_webhook_outbox.sql 0027_policy_overrides.sql 0028_queue_saved_views.sql 0029_delivery_claim_indexes.sql 0030_finding_support.sql 0031_fix_pr_intents.sql 0032_agent_tokens.sql 0033_review_looks.sql 0034_snapshot_skipped_files.sql]", applied)
	}

	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ws, err := s.GetWorkspace(context.Background(), "w-pre")
	if err != nil || ws.Name != "pre-existing" {
		t.Fatalf("preserved workspace = %+v, err=%v", ws, err)
	}
	if !strings.Contains(ws.Name, "pre-existing") {
		t.Fatalf("unexpected name %q", ws.Name)
	}
}

func TestMigrateOIDCPrincipalsPreserveRows(t *testing.T) {
	dsn := createTestDatabase(t)
	db := openRawDB(t, dsn)
	applyMigrationUps(t, db, 0, 15)
	if _, err := db.Exec(`INSERT INTO workspaces (id, name) VALUES ('w-pre', 'pre-existing')`); err != nil {
		_ = db.Close()
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO principals (id, name, token_hash) VALUES ('pr-pre', 'alice', 'hash-alice')`); err != nil {
		_ = db.Close()
		t.Fatalf("seed principal: %v", err)
	}
	_ = db.Close()

	applied, err := Migrate(context.Background(), dsn)
	if err != nil {
		t.Fatalf("Migrate upgrade: %v", err)
	}
	if len(applied) != 19 || applied[0] != "0016_oidc_principals.sql" || applied[1] != "0017_scim_provisioning.sql" || applied[2] != "0018_audit_events.sql" || applied[3] != "0019_workspace_retention.sql" || applied[4] != "0020_finding_suggestions.sql" || applied[5] != "0021_command_replies.sql" || applied[6] != "0022_run_unanchored.sql" || applied[7] != "0023_run_docstrings.sql" || applied[8] != "0024_run_prereview.sql" || applied[9] != "0025_run_finishing_touches.sql" || applied[10] != "0026_webhook_outbox.sql" || applied[11] != "0027_policy_overrides.sql" || applied[12] != "0028_queue_saved_views.sql" || applied[13] != "0029_delivery_claim_indexes.sql" || applied[14] != "0030_finding_support.sql" || applied[15] != "0031_fix_pr_intents.sql" || applied[16] != "0032_agent_tokens.sql" || applied[17] != "0033_review_looks.sql" || applied[18] != "0034_snapshot_skipped_files.sql" {
		t.Fatalf("upgrade applied = %v, want [0016_oidc_principals.sql 0017_scim_provisioning.sql 0018_audit_events.sql 0019_workspace_retention.sql 0020_finding_suggestions.sql 0021_command_replies.sql 0022_run_unanchored.sql 0023_run_docstrings.sql 0024_run_prereview.sql 0025_run_finishing_touches.sql 0026_webhook_outbox.sql 0027_policy_overrides.sql 0028_queue_saved_views.sql 0029_delivery_claim_indexes.sql 0030_finding_support.sql 0031_fix_pr_intents.sql 0032_agent_tokens.sql 0033_review_looks.sql 0034_snapshot_skipped_files.sql]", applied)
	}

	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()

	// Existing principal is preserved with NULL OIDC fields.
	p, err := s.GetPrincipal(ctx, "pr-pre")
	if err != nil {
		t.Fatalf("GetPrincipal: %v", err)
	}
	if p.Name != "alice" || p.OIDCIssuer != "" || p.OIDCSubject != "" {
		t.Fatalf("preserved principal = %+v", p)
	}

	// Link an OIDC identity.
	updated, err := s.SetPrincipalOIDC(ctx, "pr-pre", "https://idp.example.com", "user-123")
	if err != nil {
		t.Fatalf("SetPrincipalOIDC: %v", err)
	}
	if updated.OIDCIssuer != "https://idp.example.com" || updated.OIDCSubject != "user-123" {
		t.Fatalf("updated principal = %+v", updated)
	}

	// Lookup by OIDC identity works.
	found, err := s.GetPrincipalByOIDC(ctx, "https://idp.example.com", "user-123")
	if err != nil || found.ID != "pr-pre" {
		t.Fatalf("GetPrincipalByOIDC = %+v err=%v", found, err)
	}

	// Duplicate OIDC identity is rejected.
	if err := s.CreatePrincipal(ctx, &store.Principal{
		Name: "bob", TokenHash: "hash-bob",
		OIDCIssuer: "https://idp.example.com", OIDCSubject: "user-123",
	}); !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("CreatePrincipal duplicate OIDC = %v, want ErrDuplicate", err)
	}

	// Unlink clears the identity.
	cleared, err := s.SetPrincipalOIDC(ctx, "pr-pre", "", "")
	if err != nil {
		t.Fatalf("SetPrincipalOIDC unlink: %v", err)
	}
	if cleared.OIDCIssuer != "" || cleared.OIDCSubject != "" {
		t.Fatalf("cleared principal = %+v", cleared)
	}
	if _, err := s.GetPrincipalByOIDC(ctx, "https://idp.example.com", "user-123"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetPrincipalByOIDC after unlink = %v, want ErrNotFound", err)
	}
}

func TestMigrateForgeColumnsPreserveRowsAndAllowCrossForgeIDs(t *testing.T) {
	dsn := createTestDatabase(t)
	db := openRawDB(t, dsn)
	applyMigrationUps(t, db, 0, 14)
	if _, err := db.Exec(`INSERT INTO workspaces (id, name) VALUES ('w-pre', 'pre-existing')`); err != nil {
		_ = db.Close()
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO installations (id, account_login, repository_selection, access_state)
		VALUES (4242, 'octo-pre', 'selected', 'active')`); err != nil {
		_ = db.Close()
		t.Fatalf("seed installation: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO repositories
		(id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state)
		VALUES ('r-pre', 'w-pre', 4242, 'repo-pre', 'octo-pre', 'example', 'octo-pre/example', 'selected', 'active')`); err != nil {
		_ = db.Close()
		t.Fatalf("seed repository: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO deliveries (id, event, delivery_id, body)
		VALUES ('d-pre', 'pull_request', 'delivery-pre', '{"action":"opened"}')`); err != nil {
		_ = db.Close()
		t.Fatalf("seed delivery: %v", err)
	}
	_ = db.Close()

	applied, err := Migrate(context.Background(), dsn)
	if err != nil {
		t.Fatalf("Migrate upgrade: %v", err)
	}
	if len(applied) != 20 || applied[0] != "0015_forge_columns.sql" || applied[1] != "0016_oidc_principals.sql" || applied[2] != "0017_scim_provisioning.sql" || applied[3] != "0018_audit_events.sql" || applied[4] != "0019_workspace_retention.sql" || applied[5] != "0020_finding_suggestions.sql" || applied[6] != "0021_command_replies.sql" || applied[7] != "0022_run_unanchored.sql" || applied[8] != "0023_run_docstrings.sql" || applied[9] != "0024_run_prereview.sql" || applied[10] != "0025_run_finishing_touches.sql" || applied[11] != "0026_webhook_outbox.sql" || applied[12] != "0027_policy_overrides.sql" || applied[13] != "0028_queue_saved_views.sql" || applied[14] != "0029_delivery_claim_indexes.sql" || applied[15] != "0030_finding_support.sql" || applied[16] != "0031_fix_pr_intents.sql" || applied[17] != "0032_agent_tokens.sql" || applied[18] != "0033_review_looks.sql" || applied[19] != "0034_snapshot_skipped_files.sql" {
		t.Fatalf("upgrade applied = %v, want [0015_forge_columns.sql 0016_oidc_principals.sql 0017_scim_provisioning.sql 0018_audit_events.sql 0019_workspace_retention.sql 0020_finding_suggestions.sql 0021_command_replies.sql 0022_run_unanchored.sql 0023_run_docstrings.sql 0024_run_prereview.sql 0025_run_finishing_touches.sql 0026_webhook_outbox.sql 0027_policy_overrides.sql 0028_queue_saved_views.sql 0029_delivery_claim_indexes.sql 0030_finding_support.sql 0031_fix_pr_intents.sql 0032_agent_tokens.sql 0033_review_looks.sql 0034_snapshot_skipped_files.sql]", applied)
	}

	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()

	inst, err := s.GetInstallation(ctx, 4242)
	if err != nil || inst.Forge != store.ForgeGitHub || inst.AccountLogin != "octo-pre" {
		t.Fatalf("preserved installation = %+v, err=%v", inst, err)
	}
	repo, err := s.GetRepositoryByProvider(ctx, 4242, "repo-pre")
	if err != nil || repo.Forge != store.ForgeGitHub || repo.FullName != "octo-pre/example" {
		t.Fatalf("preserved repository = %+v, err=%v", repo, err)
	}
	deliveries, err := s.ListDeliveries(ctx)
	if err != nil || len(deliveries) != 1 || deliveries[0].Forge != store.ForgeGitHub || deliveries[0].DeliveryID != "delivery-pre" {
		t.Fatalf("preserved deliveries = %+v, err=%v", deliveries, err)
	}

	// Another forge may reuse the installation, provider repository and
	// delivery IDs without colliding with the preserved GitHub rows.
	if err := s.UpsertInstallation(ctx, &store.Installation{
		ID: 4242, Forge: "gitlab", AccountLogin: "gitlab-org", RepositorySelection: "all", AccessState: store.InstallationActive,
	}); err != nil {
		t.Fatalf("UpsertInstallation gitlab: %v", err)
	}
	if err := s.CreateRepository(ctx, &store.Repository{
		Forge: "gitlab", WorkspaceID: "w-pre", InstallationID: 4242, ProviderRepository: "repo-pre",
		Owner: "gitlab-org", Name: "example", FullName: "gitlab-org/example", RepositorySelection: "all",
		AccessState: store.RepositoryActive,
	}); err != nil {
		t.Fatalf("CreateRepository gitlab: %v", err)
	}
	dup, err := s.RecordDelivery(ctx, &store.Delivery{
		Forge: "gitlab", Event: "push", DeliveryID: "delivery-pre", Body: []byte(`{"action":"opened"}`),
	})
	if err != nil || dup {
		t.Fatalf("RecordDelivery gitlab = (%t, %v), want new row", dup, err)
	}
	dup, err = s.RecordDelivery(ctx, &store.Delivery{
		Event: "push", DeliveryID: "delivery-pre", Body: []byte(`{"action":"opened"}`),
	})
	if err != nil || !dup {
		t.Fatalf("RecordDelivery duplicate github = (%t, %v), want duplicate", dup, err)
	}
	if err := s.CreateRepository(ctx, &store.Repository{
		WorkspaceID: "w-pre", InstallationID: 4242, ProviderRepository: "repo-pre",
		Owner: "octo-pre", Name: "duplicate", FullName: "octo-pre/duplicate", RepositorySelection: "all",
	}); err == nil {
		t.Fatal("CreateRepository duplicate github key unexpectedly succeeded")
	}

	inst, err = s.GetInstallation(ctx, 4242)
	if err != nil || inst.Forge != store.ForgeGitHub || inst.AccountLogin != "octo-pre" {
		t.Fatalf("GitHub installation changed by gitlab upsert = %+v, err=%v", inst, err)
	}
	repo, err = s.GetRepositoryByProvider(ctx, 4242, "repo-pre")
	if err != nil || repo.FullName != "octo-pre/example" || repo.Forge != store.ForgeGitHub {
		t.Fatalf("GitHub repository changed by gitlab insert = %+v, err=%v", repo, err)
	}
	allRepos, err := s.ListRepositories(ctx, "w-pre")
	if err != nil || len(allRepos) != 2 {
		t.Fatalf("ListRepositories = %+v, err=%v", allRepos, err)
	}
	allDeliveries, err := s.ListDeliveries(ctx)
	if err != nil || len(allDeliveries) != 2 {
		t.Fatalf("ListDeliveries across forges = %+v, err=%v", allDeliveries, err)
	}
	forges := map[string]int{}
	for _, d := range allDeliveries {
		forges[d.Forge]++
	}
	if forges[store.ForgeGitHub] != 1 || forges["gitlab"] != 1 {
		t.Fatalf("delivery forges = %v, want one github and one gitlab", forges)
	}
}

func TestMigrateAgentTokenColumnsDefaultsAndPartialSchema(t *testing.T) {
	ctx := context.Background()
	t.Run("defaults on existing principals", func(t *testing.T) {
		dsn := createTestDatabase(t)
		db := openRawDB(t, dsn)
		// Apply 0001..0031 via raw SQL so the 0032 columns and ledger rows are absent.
		applyMigrationUps(t, db, 0, 31)
		if _, err := db.Exec(`INSERT INTO workspaces (id, name) VALUES ('w-pre', 'pre-existing')`); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO principals (id, name, token_hash) VALUES ('pr-existing', 'existing-agent', 'hash-existing')`); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
		_ = db.Close()

		applied, err := Migrate(ctx, dsn)
		if err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		if len(applied) != 3 || applied[0] != "0032_agent_tokens.sql" || applied[1] != "0033_review_looks.sql" || applied[2] != "0034_snapshot_skipped_files.sql" {
			t.Fatalf("applied = %v, want 0032_agent_tokens.sql, 0033_review_looks.sql and 0034_snapshot_skipped_files.sql", applied)
		}
		s, err := Open(dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		p, err := s.GetPrincipal(ctx, "pr-existing")
		if err != nil {
			t.Fatalf("GetPrincipal: %v", err)
		}
		if p.Name != "existing-agent" || p.Description != "" || p.LastClient != "" || p.LastConnectedAt != nil {
			t.Fatalf("existing principal metadata = %+v, want blank defaults and nil last-connected", p)
		}
	})

	for _, missing := range []string{"description", "last_client", "last_connected_at"} {
		t.Run("partial schema missing "+missing, func(t *testing.T) {
			dsn := createTestDatabase(t)
			db := openRawDB(t, dsn)
			applyMigrationUps(t, db, 0, 31)
			if _, err := db.Exec(`INSERT INTO workspaces (id, name) VALUES ('w-part', 'partial')`); err != nil {
				_ = db.Close()
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO principals (id, name, token_hash) VALUES ('pr-part', 'partial-agent', 'hash-part')`); err != nil {
				_ = db.Close()
				t.Fatal(err)
			}
			cols := map[string]string{
				"description":       "TEXT NOT NULL DEFAULT 'manual description'",
				"last_client":       "TEXT NOT NULL DEFAULT 'manual-client'",
				"last_connected_at": "TIMESTAMPTZ",
			}
			for col, ddl := range cols {
				if col == missing {
					continue
				}
				if _, err := db.Exec(`ALTER TABLE principals ADD COLUMN ` + col + ` ` + ddl); err != nil {
					_ = db.Close()
					t.Fatal(err)
				}
			}
			if missing != "last_connected_at" {
				if _, err := db.Exec(`UPDATE principals SET last_connected_at = NOW() WHERE id = 'pr-part'`); err != nil {
					_ = db.Close()
					t.Fatal(err)
				}
			}
			_ = db.Close()

			applied, err := Migrate(ctx, dsn)
			if err != nil {
				t.Fatalf("Migrate partial schema missing %s: %v", missing, err)
			}
			if len(applied) != 3 || applied[0] != "0032_agent_tokens.sql" || applied[1] != "0033_review_looks.sql" || applied[2] != "0034_snapshot_skipped_files.sql" {
				t.Fatalf("applied = %v, want 0032 to finish the incomplete schema, then 0033 and 0034", applied)
			}
			s, err := Open(dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			p, err := s.GetPrincipal(ctx, "pr-part")
			if err != nil {
				t.Fatalf("GetPrincipal: %v", err)
			}
			if p.Name != "partial-agent" {
				t.Fatalf("principal lost: %+v", p)
			}
			if missing == "description" && p.Description != "" {
				t.Fatalf("description = %q, want default empty", p.Description)
			}
			if missing == "last_client" && p.LastClient != "" {
				t.Fatalf("last_client = %q, want default empty", p.LastClient)
			}
			if missing != "description" && p.Description != "manual description" {
				t.Fatalf("existing description = %q, want preserved", p.Description)
			}
			if missing != "last_client" && p.LastClient != "manual-client" {
				t.Fatalf("existing last_client = %q, want preserved", p.LastClient)
			}
			if missing == "last_connected_at" && p.LastConnectedAt != nil {
				t.Fatalf("last_connected_at = %v, want nil", p.LastConnectedAt)
			}
			if missing != "last_connected_at" && p.LastConnectedAt == nil {
				t.Fatalf("existing last_connected_at was lost")
			}
			// A second Migrate is a no-op and records 0032 exactly once.
			again, err := Migrate(ctx, dsn)
			if err != nil || len(again) != 0 {
				t.Fatalf("second Migrate = %v err=%v", again, err)
			}
		})
	}
}
