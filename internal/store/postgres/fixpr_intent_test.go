package postgres

import (
	"context"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/store/migrations"
)

func TestMigration0031AllowsFixPRModeAndDownRemovesIt(t *testing.T) {
	dsn := createTestDatabase(t)
	db := openRawDB(t, dsn)
	applyMigrationUps(t, db, 0, 30)
	if _, err := db.Exec(`INSERT INTO workspaces (id, name) VALUES ('w-fix', 'fix-pr')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO installations (id, account_login, repository_selection, access_state) VALUES (31, 'octo', 'all', 'active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO repositories (id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state) VALUES ('r-fix', 'w-fix', 31, 'p-fix', 'octo', 'pre', 'octo/pre', 'all', 'active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO snapshots (id, repository_id, mode, base, head, patch_digest, complete) VALUES ('s-fix', 'r-fix', 'base', 'b', 'h', 'sha256:fix', true)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO runs (id, snapshot_id, policy_revision, state, verdict) VALUES ('run-fix', 's-fix', 'local-review-v1', 'completed', 'clean')`); err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO publish_intents (id, run_id, snapshot_id, head_sha, mode, state, summary_body, inline_count, actor)
		VALUES ($1, 'run-fix', 's-fix', 'head', $2, 'published', 'body', 0, 'worker')`
	// The pre-0031 constraint rejects fix_pr.
	if _, err := db.Exec(insert, "pi-old", "fix_pr"); err == nil {
		t.Fatal("fix_pr mode accepted before migration 0031")
	}
	_ = db.Close()
	applied, err := Migrate(context.Background(), dsn)
	if err != nil {
		t.Fatalf("Migrate 0031: %v", err)
	}
	if len(applied) != 6 || applied[0] != "0031_fix_pr_intents.sql" || applied[1] != "0032_agent_tokens.sql" || applied[2] != "0033_review_looks.sql" || applied[3] != "0034_snapshot_skipped_files.sql" || applied[4] != "0035_providers_usage_budgets.sql" || applied[5] != "0036_finding_lifecycle_and_rules.sql" {
		t.Fatalf("applied = %v, want 0031..0036", applied)
	}
	db = openRawDB(t, dsn)
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(insert, "pi-fix", "fix_pr"); err != nil {
		t.Fatalf("fix_pr mode rejected after migration 0031: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO publish_intents (id, run_id, snapshot_id, head_sha, mode, state, summary_body, inline_count, actor)
		VALUES ('pi-bogus', 'run-fix', 's-fix', 'head', 'bogus_mode', 'published', 'body', 0, 'worker')`); err == nil {
		t.Fatal("invalid publish mode accepted after migration 0031")
	}
	raw, err := migrations.FS.ReadFile("0031_fix_pr_intents.sql")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	downIdx := strings.Index(text, "-- +goose Down")
	if downIdx < 0 {
		t.Fatal("migration 0031 missing Down section")
	}
	for _, stmt := range strings.Split(text[downIdx+len("-- +goose Down"):], ";") {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("down statement %q: %v", stmt, err)
		}
	}
	var exists bool
	if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM publish_intents WHERE id='pi-fix')`).Scan(&exists); err != nil || exists {
		t.Fatalf("fix_pr intent survived down: exists=%t err=%v", exists, err)
	}
	if _, err := db.Exec(insert, "pi-fix-after-down", "fix_pr"); err == nil {
		t.Fatal("fix_pr mode accepted after down restored old constraint")
	}
}
