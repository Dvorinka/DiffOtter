package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Dvorinka/DiffOtter/internal/store/migrations"
)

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
	if _, err := db.ExecContext(ctx, createMigrationsTableSQL); err != nil {
		return nil, fmt.Errorf("ensure migrations table: %w", err)
	}
	files, err := migrations.Files()
	if err != nil {
		return nil, err
	}
	applied := make(map[string]bool, len(files))
	rows, err := db.QueryContext(ctx, `SELECT version FROM diffotter_schema_migrations`)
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
	if len(applied) == 0 && tableExists(ctx, db, "workspaces") {
		if err := baselineExistingSchema(ctx, db, files, applied); err != nil {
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
		tx, err := db.BeginTx(ctx, nil)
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

func baselineExistingSchema(ctx context.Context, db *sql.DB, files []string, applied map[string]bool) error {
	// Checks ordered from 0001..0009; stop once a migration is not yet present.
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

func tableExists(ctx context.Context, db *sql.DB, table string) bool {
	var ok bool
	_ = db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema='public' AND table_name=$1)`,
		table).Scan(&ok)
	return ok
}

func columnExists(ctx context.Context, db *sql.DB, table, column string) bool {
	var ok bool
	_ = db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name=$1 AND column_name=$2)`,
		table, column).Scan(&ok)
	return ok
}
