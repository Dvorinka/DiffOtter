// Command scale_bench_seeder seeds a disposable Postgres database with
// synthetic DiffOtter deliveries for the R20-05 scale benchmark, watches
// delivery state transitions for latency measurement, and dumps database
// statistics. It is a development tool, not part of the shipped binary.
//
// Usage:
//
//	go run scripts/scale_bench_seeder.go seed    --dsn <dsn> --count <n>
//	go run scripts/scale_bench_seeder.go watch   --dsn <dsn> --interval <ms>
//	go run scripts/scale_bench_seeder.go dbstats --dsn <dsn>
//
// The seed subcommand applies embedded migrations, creates one workspace,
// one active GitHub installation with read permissions, one active
// repository, and <n> synthetic pull_request deliveries. No forge API or
// model provider is contacted: every delivery deterministically produces an
// incomplete snapshot and a pending run in shadow mode.
//
// The watch subcommand polls delivery work_state transitions and prints one
// JSON object per line with the delivery ID, new state, and observation
// timestamp, so the benchmark harness can compute per-delivery latency.
//
// The dbstats subcommand prints pg_stat_database, pg_stat_activity and
// pg_locks aggregates as one JSON object.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

const (
	benchWorkspaceName    = "scale-bench"
	benchInstallationID   = 990001
	benchRepositoryID     = 880001
	benchOwner            = "scalebench"
	benchRepoName         = "loadtest"
	benchBaseSHA          = "1111111111111111111111111111111111111111"
	benchHeadSHAPrefix    = "22222222222222222222222222222222"
	benchDeliveryIDPrefix = "scale-bench-"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: scale_bench_seeder <seed|watch|dbstats> [options]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "seed":
		err = runSeed(os.Args[2:])
	case "watch":
		err = runWatch(os.Args[2:])
	case "dbstats":
		err = runDBStats(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", os.Args[1])
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "scale_bench_seeder: %v\n", err)
		os.Exit(1)
	}
}

// syntheticPullRequestBody builds a minimal valid GitHub pull_request
// webhook payload for the benchmark repository. Each delivery gets a unique
// head SHA and pull request number so snapshots do not deduplicate.
func syntheticPullRequestBody(index int) []byte {
	headSHA := fmt.Sprintf("%s%08x", benchHeadSHAPrefix, index+1)
	body := fmt.Sprintf(`{
		"action": "opened",
		"installation": {"id": %d},
		"repository": {"id": %d, "full_name": "%s/%s"},
		"pull_request": {
			"number": %d,
			"title": "Scale benchmark delivery %d",
			"state": "open",
			"draft": false,
			"merged": false,
			"base": {"ref": "main", "sha": "%s"},
			"head": {"ref": "bench/%d", "sha": "%s"}
		}
	}`, benchInstallationID, benchRepositoryID, benchOwner, benchRepoName,
		index+1, index+1, benchBaseSHA, index+1, headSHA)
	return []byte(body)
}

func runSeed(args []string) error {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	dsn := fs.String("dsn", "", "Postgres DSN")
	count := fs.Int("count", 1000, "number of deliveries to seed")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dsn == "" {
		return fmt.Errorf("--dsn is required")
	}
	if *count <= 0 {
		return fmt.Errorf("--count must be positive")
	}
	ctx := context.Background()
	if _, err := postgres.Migrate(ctx, *dsn); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	pgStore, err := postgres.Open(*dsn)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer func() { _ = pgStore.Close() }()

	ws := &store.Workspace{Name: benchWorkspaceName}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		return fmt.Errorf("create workspace: %w", err)
	}
	now := time.Now().UTC()
	inst := &store.Installation{
		ID:                  benchInstallationID,
		Forge:               store.ForgeGitHub,
		AccountLogin:        benchOwner,
		AccountType:         "Organization",
		RepositorySelection: "selected",
		Permissions: map[string]string{
			"metadata":      "read",
			"contents":      "read",
			"pull_requests": "read",
		},
		AccessState:     store.InstallationActive,
		LastEventAt:     &now,
		LastEventAction: "created",
		LastSuccessAt:   &now,
	}
	if err := pgStore.UpsertInstallation(ctx, inst); err != nil {
		return fmt.Errorf("upsert installation: %w", err)
	}
	repo := &store.Repository{
		Forge:               store.ForgeGitHub,
		WorkspaceID:         ws.ID,
		InstallationID:      benchInstallationID,
		ProviderRepository:  store.ID(fmt.Sprintf("%d", benchRepositoryID)),
		Owner:               benchOwner,
		Name:                benchRepoName,
		FullName:            benchOwner + "/" + benchRepoName,
		RepositorySelection: "selected",
		AccessState:         store.RepositoryActive,
	}
	if _, err := pgStore.UpsertRepository(ctx, repo); err != nil {
		return fmt.Errorf("upsert repository: %w", err)
	}

	seedStart := time.Now()
	for i := 0; i < *count; i++ {
		d := &store.Delivery{
			Forge:      store.ForgeGitHub,
			Event:      "pull_request",
			DeliveryID: fmt.Sprintf("%s%06d", benchDeliveryIDPrefix, i+1),
			Body:       syntheticPullRequestBody(i),
		}
		if _, err := pgStore.RecordDelivery(ctx, d); err != nil {
			return fmt.Errorf("record delivery %d: %w", i+1, err)
		}
	}
	elapsed := time.Since(seedStart)
	out, _ := json.Marshal(map[string]any{
		"seeded":          *count,
		"seedWallSeconds": elapsed.Seconds(),
		"workspaceID":     string(ws.ID),
		"installationID":  benchInstallationID,
		"repositoryID":    string(repo.ID),
	})
	fmt.Println(string(out))
	return nil
}

// watchEntry is one observed delivery state transition.
type watchEntry struct {
	DeliveryID string `json:"deliveryId"`
	State      string `json:"state"`
	ObservedAt string `json:"observedAt"`
}

func runWatch(args []string) error {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	dsn := fs.String("dsn", "", "Postgres DSN")
	intervalMs := fs.Int("interval", 50, "poll interval in milliseconds")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dsn == "" {
		return fmt.Errorf("--dsn is required")
	}
	db, err := sql.Open("pgx", *dsn)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	seen := make(map[string]string)
	enc := json.NewEncoder(os.Stdout)
	for {
		rows, err := db.QueryContext(ctx,
			`SELECT delivery_id, work_state FROM deliveries ORDER BY created_at`)
		if err != nil {
			return fmt.Errorf("poll: %w", err)
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		for rows.Next() {
			var id, state string
			if err := rows.Scan(&id, &state); err != nil {
				_ = rows.Close()
				return fmt.Errorf("scan: %w", err)
			}
			if prev, ok := seen[id]; !ok || prev != state {
				seen[id] = state
				_ = enc.Encode(watchEntry{DeliveryID: id, State: state, ObservedAt: now})
			}
		}
		_ = rows.Close()
		time.Sleep(time.Duration(*intervalMs) * time.Millisecond)
	}
}

func runDBStats(args []string) error {
	fs := flag.NewFlagSet("dbstats", flag.ContinueOnError)
	dsn := fs.String("dsn", "", "Postgres DSN")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dsn == "" {
		return fmt.Errorf("--dsn is required")
	}
	db, err := sql.Open("pgx", *dsn)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer func() { _ = db.Close() }()
	ctx := context.Background()

	stats := map[string]any{}

	// pg_stat_database cumulative counters for the current database.
	var dbName string
	if err := db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&dbName); err != nil {
		return fmt.Errorf("current_database: %w", err)
	}
	row := db.QueryRowContext(ctx, `
		SELECT xact_commit, xact_rollback, blks_read, blks_hit,
		       tup_returned, tup_fetched, tup_inserted, tup_updated, tup_deleted,
		       conflicts, deadlocks, checksum_failures
		FROM pg_stat_database WHERE datname = $1`, dbName)
	var xactCommit, xactRollback, blksRead, blksHit, tupReturned, tupFetched,
		tupInserted, tupUpdated, tupDeleted, conflicts, deadlocks, checksumFailures int64
	if err := row.Scan(&xactCommit, &xactRollback, &blksRead, &blksHit, &tupReturned,
		&tupFetched, &tupInserted, &tupUpdated, &tupDeleted, &conflicts, &deadlocks,
		&checksumFailures); err != nil {
		return fmt.Errorf("pg_stat_database: %w", err)
	}
	stats["database"] = map[string]any{
		"datname":          dbName,
		"xactCommit":       xactCommit,
		"xactRollback":     xactRollback,
		"blksRead":         blksRead,
		"blksHit":          blksHit,
		"tupReturned":      tupReturned,
		"tupFetched":       tupFetched,
		"tupInserted":      tupInserted,
		"tupUpdated":       tupUpdated,
		"tupDeleted":       tupDeleted,
		"conflicts":        conflicts,
		"deadlocks":        deadlocks,
		"checksumFailures": checksumFailures,
	}

	// Active connection count and state breakdown.
	activityRows, err := db.QueryContext(ctx, `
		SELECT COALESCE(state, 'unknown'), count(*)
		FROM pg_stat_activity
		WHERE datname = $1 AND pid <> pg_backend_pid()
		GROUP BY state`, dbName)
	if err != nil {
		return fmt.Errorf("pg_stat_activity: %w", err)
	}
	connStates := map[string]int64{}
	var totalConns int64
	for activityRows.Next() {
		var state string
		var n int64
		if err := activityRows.Scan(&state, &n); err != nil {
			_ = activityRows.Close()
			return fmt.Errorf("scan activity: %w", err)
		}
		connStates[state] = n
		totalConns += n
	}
	_ = activityRows.Close()
	stats["connections"] = map[string]any{
		"total":  totalConns,
		"states": connStates,
	}

	// Lock count and lock modes on the current database.
	var lockCount int64
	if err := db.QueryRowContext(ctx, `
		SELECT count(*) FROM pg_locks l
		JOIN pg_database d ON l.database = d.oid
		WHERE d.datname = $1`, dbName).Scan(&lockCount); err != nil {
		return fmt.Errorf("pg_locks: %w", err)
	}
	stats["locks"] = map[string]any{"count": lockCount}

	// Delivery work_state breakdown.
	stateRows, err := db.QueryContext(ctx, `
		SELECT work_state, count(*) FROM deliveries GROUP BY work_state`)
	if err != nil {
		return fmt.Errorf("delivery states: %w", err)
	}
	deliveryStates := map[string]int64{}
	for stateRows.Next() {
		var state string
		var n int64
		if err := stateRows.Scan(&state, &n); err != nil {
			_ = stateRows.Close()
			return fmt.Errorf("scan delivery states: %w", err)
		}
		deliveryStates[state] = n
	}
	_ = stateRows.Close()
	stats["deliveries"] = deliveryStates

	out, err := json.Marshal(stats)
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	return nil
}
