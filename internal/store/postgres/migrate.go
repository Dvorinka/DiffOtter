package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store/migrations"
)

// migrateLockKey serializes concurrent --auto-migrate callers (api, webhook,
// and worker commonly start at the same time against a fresh database).
const migrateLockKey = 727272727

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

const createMigrationsTableSQL = `CREATE TABLE IF NOT EXISTS diffotter_schema_migrations (
    version    TEXT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
)`

// Migrate applies any unapplied embedded SQL migrations in filename order and
// returns the list of newly applied migration filenames. Existing databases
// that were provisioned via raw SQL before diffotter_schema_migrations existed
// are baselined automatically by inspecting present schema columns/tables.
func Migrate(ctx context.Context, dsn string) ([]string, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("open migrate db: %w", err)
	}
	defer func() { _ = db.Close() }()
	if err := db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("ping migrate db: %w", err)
	}
	// Serialize migrate callers on one dedicated connection: session-level
	// advisory locks are per-connection, so every statement below (including
	// per-migration transactions) must run on this conn.
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("migrate conn: %w", err)
	}
	defer func() { _ = conn.Close() }()
	// Poll pg_try_advisory_lock instead of blocking in pg_advisory_lock:
	// a waiting session would hold an old snapshot open, which can deadlock
	// with CREATE INDEX CONCURRENTLY waiting for all snapshots to drain.
	locked := false
	for !locked {
		if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, migrateLockKey).Scan(&locked); err != nil {
			return nil, fmt.Errorf("acquire migration lock: %w", err)
		}
		if locked {
			break
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("acquire migration lock: %w", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, migrateLockKey)
	}()
	if _, err := conn.ExecContext(ctx, createMigrationsTableSQL); err != nil {
		return nil, fmt.Errorf("ensure migrations table: %w", err)
	}
	files, err := migrations.Files()
	if err != nil {
		return nil, err
	}
	applied := make(map[string]bool, len(files))
	rows, err := conn.QueryContext(ctx, `SELECT version FROM diffotter_schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("read applied migrations: %w", err)
	}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scan migration version: %w", err)
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("iterate applied migrations: %w", err)
	}
	_ = rows.Close()

	// Baseline databases prepared manually before the ledger table existed.
	if len(applied) == 0 && tableExists(ctx, conn, "workspaces") {
		if err := baselineExistingSchema(ctx, conn, files, applied); err != nil {
			return nil, err
		}
	}

	var newlyApplied []string
	for _, file := range files {
		if applied[file] {
			continue
		}
		stmts, err := migrations.UpStatements(file)
		if err != nil {
			return newlyApplied, err
		}
		if hasConcurrentStatement(stmts) {
			// CREATE INDEX CONCURRENTLY cannot run in a transaction block.
			// Run these statements without one so writes stay available while
			// the indexes build, then record the migration row.
			if err := dropInvalidIndexes(ctx, conn); err != nil {
				return newlyApplied, fmt.Errorf("prepare migration %s: %w", file, err)
			}
			for _, stmt := range stmts {
				if _, err := conn.ExecContext(ctx, stmt); err != nil {
					return newlyApplied, fmt.Errorf("apply migration %s: %w", file, err)
				}
			}
			if _, err := conn.ExecContext(ctx,
				`INSERT INTO diffotter_schema_migrations (version) VALUES ($1)`, file); err != nil {
				return newlyApplied, fmt.Errorf("record migration %s: %w", file, err)
			}
			newlyApplied = append(newlyApplied, file)
			continue
		}
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return newlyApplied, fmt.Errorf("begin migration %s: %w", file, err)
		}
		for _, stmt := range stmts {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				_ = tx.Rollback()
				return newlyApplied, fmt.Errorf("apply migration %s: %w", file, err)
			}
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO diffotter_schema_migrations (version) VALUES ($1)`, file); err != nil {
			_ = tx.Rollback()
			return newlyApplied, fmt.Errorf("record migration %s: %w", file, err)
		}
		if err := tx.Commit(); err != nil {
			return newlyApplied, fmt.Errorf("commit migration %s: %w", file, err)
		}
		newlyApplied = append(newlyApplied, file)
	}
	return newlyApplied, nil
}

func baselineExistingSchema(ctx context.Context, db rowQuerier, files []string, applied map[string]bool) error {
	// Checks ordered from 0001..0031; stop once a migration is not yet present.
	present := map[string]bool{
		"0001_initial.sql":                     tableExists(ctx, db, "workspaces"),
		"0002_run_states_and_pr.sql":           columnExists(ctx, db, "snapshots", "pull_request_number"),
		"0003_snapshot_patch.sql":              columnExists(ctx, db, "snapshots", "patch"),
		"0004_delivery_work.sql":               columnExists(ctx, db, "deliveries", "work_state"),
		"0005_installation_reconciliation.sql": tableExists(ctx, db, "installations"),
		"0006_run_metadata.sql":                columnExists(ctx, db, "runs", "policy_source"),
		"0007_review_workspace.sql":            tableExists(ctx, db, "publish_intents"),
		"0008_team_workflows.sql":              columnExists(ctx, db, "repositories", "publish_enabled") && tableExists(ctx, db, "learned_rules"),
		"0009_pr_metadata_and_indexes.sql":     columnExists(ctx, db, "snapshots", "pr_title"),
		"0010_issue_context.sql":               columnExists(ctx, db, "snapshots", "issue_context"),
		"0011_delivery_retry.sql":              columnExists(ctx, db, "deliveries", "next_attempt_at"),
		"0012_publish_claims.sql":              columnExists(ctx, db, "publish_intents", "idempotency_key"),
		"0013_principals.sql":                  tableExists(ctx, db, "principals"),
		"0014_actor_ids.sql":                   columnExists(ctx, db, "finding_audits", "actor_id"),
		"0015_forge_columns.sql":               columnExists(ctx, db, "deliveries", "forge"),
		"0016_oidc_principals.sql":             columnExists(ctx, db, "principals", "oidc_issuer"),
		"0017_scim_provisioning.sql":           columnExists(ctx, db, "principals", "external_id"),
		"0018_audit_events.sql":                tableExists(ctx, db, "audit_events"),
		"0019_workspace_retention.sql":         columnExists(ctx, db, "workspaces", "retention_days"),
		"0020_finding_suggestions.sql":         columnExists(ctx, db, "findings", "suggestions"),
		"0021_command_replies.sql":             tableExists(ctx, db, "command_replies"),
		"0022_run_unanchored.sql":              columnExists(ctx, db, "runs", "unanchored_results"),
		"0023_run_docstrings.sql":              columnExists(ctx, db, "runs", "docstring_suggestions"),
		"0024_run_prereview.sql":               columnExists(ctx, db, "runs", "merge_risk"),
		"0025_run_finishing_touches.sql":       columnExists(ctx, db, "runs", "finishing_touches"),
		"0026_webhook_outbox.sql":              tableExists(ctx, db, "webhook_outbox"),
		"0027_policy_overrides.sql":            tableExists(ctx, db, "policy_overrides"),
		"0028_queue_saved_views.sql":           tableExists(ctx, db, "queue_saved_views"),
		"0029_delivery_claim_indexes.sql":      indexExists(ctx, db, "deliveries_pending_due_idx") && indexExists(ctx, db, "deliveries_claimed_expiry_idx") && indexExists(ctx, db, "snapshots_repo_pr_created_idx"),
		"0030_finding_support.sql":             columnExists(ctx, db, "findings", "support") && columnExists(ctx, db, "runs", "support_summary"),
		"0031_fix_pr_intents.sql":              constraintDefinitionContains(ctx, db, "publish_intents", "publish_intents_mode_check", "'fix_pr'"),
		"0033_review_looks.sql":                tableExists(ctx, db, "review_looks"),
		"0032_agent_tokens.sql":                columnExists(ctx, db, "principals", "last_connected_at") && columnExists(ctx, db, "principals", "last_client") && columnExists(ctx, db, "principals", "description"),
		"0034_snapshot_skipped_files.sql":      columnExists(ctx, db, "snapshots", "skipped_files"),
		"0035_providers_usage_budgets.sql":     tableExists(ctx, db, "providers") && tableExists(ctx, db, "provider_models") && tableExists(ctx, db, "provider_routing") && tableExists(ctx, db, "provider_calls") && tableExists(ctx, db, "budgets") && tableExists(ctx, db, "budget_reservations"),
		"0036_finding_lifecycle_and_rules.sql": columnExists(ctx, db, "findings", "lifecycle_state") && tableExists(ctx, db, "custom_rules") && tableExists(ctx, db, "rule_stats") && tableExists(ctx, db, "runtime_settings") && columnExists(ctx, db, "repositories", "notice_dismissed_at"),
	}
	for _, file := range files {
		if !present[file] {
			break
		}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO diffotter_schema_migrations (version) VALUES ($1) ON CONFLICT (version) DO NOTHING`,
			file); err != nil {
			return fmt.Errorf("baseline migration %s: %w", file, err)
		}
		applied[file] = true
	}
	return nil
}

func tableExists(ctx context.Context, db rowQuerier, table string) bool {
	var ok bool
	_ = db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema='public' AND table_name=$1)`,
		table).Scan(&ok)
	return ok
}

func columnExists(ctx context.Context, db rowQuerier, table, column string) bool {
	var ok bool
	_ = db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name=$1 AND column_name=$2)`,
		table, column).Scan(&ok)
	return ok
}

func hasConcurrentStatement(stmts []string) bool {
	for _, stmt := range stmts {
		if strings.Contains(strings.ToUpper(stmt), "CONCURRENTLY") {
			return true
		}
	}
	return false
}

// dropInvalidIndexes removes invalid indexes left by a failed concurrent build
// so a retried CREATE INDEX CONCURRENTLY IF NOT EXISTS can complete.
func dropInvalidIndexes(ctx context.Context, db *sql.Conn) error {
	rows, err := db.QueryContext(ctx,
		`SELECT c.relname
		   FROM pg_index i
		   JOIN pg_class c ON c.oid = i.indexrelid
		   JOIN pg_namespace n ON n.oid = c.relnamespace
		  WHERE NOT i.indisvalid AND n.nspname = 'public'`)
	if err != nil {
		return err
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return err
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	for _, name := range names {
		if _, err := db.ExecContext(ctx, `DROP INDEX CONCURRENTLY IF EXISTS "`+strings.ReplaceAll(name, `"`, `""`)+`"`); err != nil {
			return err
		}
	}
	return nil
}

func indexExists(ctx context.Context, db rowQuerier, index string) bool {
	var ok bool
	_ = db.QueryRowContext(ctx,
		`SELECT EXISTS (
		   SELECT 1
		     FROM pg_index i
		     JOIN pg_class c ON c.oid = i.indexrelid
		     JOIN pg_namespace n ON n.oid = c.relnamespace
		    WHERE n.nspname = 'public' AND c.relname = $1 AND i.indisvalid)`,
		index).Scan(&ok)
	return ok
}

func constraintDefinitionContains(ctx context.Context, db rowQuerier, table, constraint, needle string) bool {
	var ok bool
	_ = db.QueryRowContext(ctx,
		`SELECT EXISTS (
		   SELECT 1
		     FROM pg_constraint c
		     JOIN pg_class t ON t.oid = c.conrelid
		     JOIN pg_namespace n ON n.oid = t.relnamespace
		    WHERE n.nspname = 'public' AND t.relname = $1
		      AND c.conname = $2
		      AND pg_get_constraintdef(c.oid) LIKE '%' || $3 || '%')`,
		table, constraint, needle).Scan(&ok)
	return ok
}
