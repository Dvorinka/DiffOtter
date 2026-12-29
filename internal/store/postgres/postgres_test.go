package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// testAdminDSN returns the control DSN used to create isolated test
// databases. DIFFOTTER_TEST_DSN overrides the local development default;
// when it is set explicitly, connection failures fail instead of skipping.
func testAdminDSN() string {
	if v := strings.TrimSpace(os.Getenv("DIFFOTTER_TEST_DSN")); v != "" {
		return v
	}
	return "host=127.0.0.1 port=5434 user=diffotter password=diffotter dbname=diffotter sslmode=disable"
}

var testDBCounter atomic.Int64

func withDBName(dsn, name string) string {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		if u, err := url.Parse(dsn); err == nil {
			u.Path = "/" + name
			return u.String()
		}
	}
	fields := strings.Fields(dsn)
	for i, f := range fields {
		if strings.HasPrefix(f, "dbname=") {
			fields[i] = "dbname=" + name
			return strings.Join(fields, " ")
		}
	}
	return dsn + " dbname=" + name
}

// createTestDatabase creates a fresh database from the control DSN, applies
// no schema, and drops it at cleanup. The returned DSN targets it.
func createTestDatabase(t *testing.T) string {
	t.Helper()
	adminDSN := testAdminDSN()
	admin, err := sql.Open("pgx", adminDSN)
	if err != nil {
		t.Fatalf("open test admin db: %v", err)
	}
	defer func() { _ = admin.Close() }()
	if err := admin.Ping(); err != nil {
		if os.Getenv("DIFFOTTER_TEST_DSN") != "" {
			t.Fatalf("postgres unavailable at DIFFOTTER_TEST_DSN: %v", err)
		}
		t.Skipf("postgres unavailable: %v", err)
	}
	name := fmt.Sprintf("diffotter_test_%d_%d", time.Now().UnixNano(), testDBCounter.Add(1))
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		cleanup, err := sql.Open("pgx", adminDSN)
		if err != nil {
			return
		}
		defer func() { _ = cleanup.Close() }()
		_, _ = cleanup.Exec("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1", name)
		_, _ = cleanup.Exec("DROP DATABASE IF EXISTS " + name)
	})
	return withDBName(adminDSN, name)
}

func openRawDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Ping(); err != nil {
		t.Fatalf("ping db: %v", err)
	}
	return db
}

// applyMigrationUps applies the Up sections of migrations[start:] (capped
// at start+limit files when limit > 0) in filename order.
func applyMigrationUps(t *testing.T, db *sql.DB, start, limit int) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "migrations", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("list migrations: %v (%d files)", err, len(files))
	}
	sort.Strings(files)
	files = files[start:]
	if limit > 0 && limit < len(files) {
		files = files[:limit]
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read migration %s: %v", file, err)
		}
		text := string(data)
		start := strings.Index(text, "-- +goose Up")
		if start < 0 {
			t.Fatalf("migration %s has no Up section", file)
		}
		text = text[start+len("-- +goose Up"):]
		if end := strings.Index(text, "-- +goose Down"); end >= 0 {
			text = text[:end]
		}
		for _, stmt := range strings.Split(text, ";") {
			var kept []string
			for _, line := range strings.Split(stmt, "\n") {
				if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "--") {
					kept = append(kept, line)
				}
			}
			if len(kept) == 0 {
				continue
			}
			if _, err := db.Exec(strings.Join(kept, "\n")); err != nil {
				t.Fatalf("apply migration %s: %v", file, err)
			}
		}
	}
}

func openTestStore(t *testing.T) *Store {
	t.Helper()
	dsn := createTestDatabase(t)
	mig := openRawDB(t, dsn)
	applyMigrationUps(t, mig, 0, 0)
	_ = mig.Close()
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestStoreWorkspaceLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	w := &store.Workspace{Name: "test-ws"}
	if err := s.CreateWorkspace(ctx, w); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if w.ID == "" || w.CreatedAt.IsZero() {
		t.Fatalf("workspace not populated: %+v", w)
	}

	got, err := s.GetWorkspace(ctx, w.ID)
	if err != nil {
		t.Fatalf("GetWorkspace: %v", err)
	}
	if got.Name != "test-ws" {
		t.Fatalf("name = %q", got.Name)
	}

	list, err := s.ListWorkspaces(ctx)
	if err != nil {
		t.Fatalf("ListWorkspaces: %v", err)
	}
	found := false
	for _, lw := range list {
		if lw.ID == w.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("created workspace missing from list: %d workspaces", len(list))
	}

	if _, err := s.GetWorkspace(ctx, store.ID("nope")); err != store.ErrNotFound {
		t.Fatalf("missing workspace err = %v, want ErrNotFound", err)
	}
}

func TestStoreRepositoryLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	w := &store.Workspace{Name: "ws-repo"}
	if err := s.CreateWorkspace(ctx, w); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	providerRepo := store.NewID("repo")
	r := &store.Repository{
		WorkspaceID:         w.ID,
		InstallationID:      42,
		ProviderRepository:  providerRepo,
		Owner:               "octocat",
		Name:                "hello-world",
		FullName:            "octocat/hello-world",
		RepositorySelection: "all",
	}
	if err := s.CreateRepository(ctx, r); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	got, err := s.GetRepository(ctx, r.ID)
	if err != nil {
		t.Fatalf("GetRepository: %v", err)
	}
	if got.FullName != "octocat/hello-world" {
		t.Fatalf("full_name = %q", got.FullName)
	}

	byProv, err := s.GetRepositoryByProvider(ctx, 42, providerRepo)
	if err != nil {
		t.Fatalf("GetRepositoryByProvider: %v", err)
	}
	if byProv.ID != r.ID {
		t.Fatalf("by provider id = %q, want %q", byProv.ID, r.ID)
	}

	list, err := s.ListRepositories(ctx, w.ID)
	if err != nil {
		t.Fatalf("ListRepositories: %v", err)
	}
	if len(list) == 0 {
		t.Fatal("expected at least one repository")
	}

	if _, err := s.GetRepository(ctx, store.ID("nope")); err != store.ErrNotFound {
		t.Fatalf("missing repo err = %v, want ErrNotFound", err)
	}
	if _, err := s.GetRepositoryByProvider(ctx, 999, "nope"); err != store.ErrNotFound {
		t.Fatalf("missing by-provider err = %v, want ErrNotFound", err)
	}
}

func TestStoreDeliveryLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	deliveryID := store.ID(fmt.Sprintf("dlv-%d", time.Now().UnixNano()))
	d := &store.Delivery{
		Event:      "pull_request",
		DeliveryID: string(deliveryID),
		Body:       []byte(`{"action":"opened"}`),
	}
	already, err := s.RecordDelivery(ctx, d)
	if err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	if already {
		t.Fatal("first delivery reported as already existed")
	}
	if d.ID == "" || d.CreatedAt.IsZero() {
		t.Fatalf("delivery not populated: %+v", d)
	}

	// Duplicate delivery_id should be a no-op and report already existed.
	already, err = s.RecordDelivery(ctx, &store.Delivery{Event: "x", DeliveryID: string(deliveryID), Body: []byte("y")})
	if err != nil {
		t.Fatalf("RecordDelivery duplicate: %v", err)
	}
	if !already {
		t.Fatal("duplicate delivery not reported as already existed")
	}

	got, err := s.GetDelivery(ctx, d.ID)
	if err != nil {
		t.Fatalf("GetDelivery: %v", err)
	}
	if got.Event != "pull_request" {
		t.Fatalf("event = %q", got.Event)
	}

	list, err := s.ListDeliveries(ctx)
	if err != nil {
		t.Fatalf("ListDeliveries: %v", err)
	}
	found := false
	for _, ld := range list {
		if ld.ID == d.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("created delivery missing from list")
	}

	if _, err := s.GetDelivery(ctx, store.ID("nope")); err != store.ErrNotFound {
		t.Fatalf("missing delivery err = %v, want ErrNotFound", err)
	}
}

func TestStoreSnapshotRunFindingLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	w := &store.Workspace{Name: "ws-srf"}
	if err := s.CreateWorkspace(ctx, w); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	r := &store.Repository{
		WorkspaceID:         w.ID,
		InstallationID:      7,
		ProviderRepository:  store.NewID("repo"),
		Owner:               "o",
		Name:                "n",
		FullName:            "o/n",
		RepositorySelection: "all",
	}
	if err := s.CreateRepository(ctx, r); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	sn := &store.Snapshot{
		RepositoryID:      r.ID,
		Mode:              snapshot.ModeWorkingTree,
		Base:              "main",
		Head:              "feature",
		PatchDigest:       "sha256:abc",
		Complete:          true,
		IncompleteReasons: nil,
	}
	if err := s.CreateSnapshot(ctx, sn); err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	gotSn, err := s.GetSnapshot(ctx, sn.ID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if gotSn.Mode != snapshot.ModeWorkingTree || gotSn.PatchDigest != "sha256:abc" {
		t.Fatalf("snapshot = %+v", gotSn)
	}

	listSn, err := s.ListSnapshots(ctx, r.ID)
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if len(listSn) == 0 {
		t.Fatal("expected at least one snapshot")
	}

	run := &store.Run{
		SnapshotID:     sn.ID,
		PolicyRevision: "pol-1",
		State:          review.StateCompleted,
		Verdict:        review.VerdictClean,
	}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	gotRun, err := s.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if gotRun.State != review.StateCompleted || gotRun.Verdict != review.VerdictClean {
		t.Fatalf("run = %+v", gotRun)
	}

	runsBySnapshot, err := s.ListRunsBySnapshot(ctx, sn.ID)
	if err != nil {
		t.Fatalf("ListRunsBySnapshot: %v", err)
	}
	if len(runsBySnapshot) != 1 || runsBySnapshot[0].ID != run.ID {
		t.Fatalf("runs by snapshot = %+v, want the created run", runsBySnapshot)
	}

	if err := s.UpdateRunState(ctx, run.ID, review.StateIncomplete, review.VerdictUnknown); err != nil {
		t.Fatalf("UpdateRunState: %v", err)
	}
	gotRun, err = s.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRun after update: %v", err)
	}
	if gotRun.State != review.StateIncomplete || gotRun.Verdict != review.VerdictUnknown || gotRun.CompletedAt == nil {
		t.Fatalf("run after update = %+v", gotRun)
	}

	f := &store.Finding{
		RunID:      run.ID,
		Severity:   review.SeverityWarning,
		Category:   "correctness",
		Message:    "handle the empty case",
		Evidence:   []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 2, EndLine: 2}},
		Suppressed: false,
	}
	if err := s.RecordFinding(ctx, f); err != nil {
		t.Fatalf("RecordFinding: %v", err)
	}
	findings, err := s.ListFindings(ctx, run.ID)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("findings = %d, want 1", len(findings))
	}
	gotF := findings[0]
	if gotF.Message != "handle the empty case" || gotF.Severity != review.SeverityWarning {
		t.Fatalf("finding = %+v", gotF)
	}
	if len(gotF.Evidence) != 1 || gotF.Evidence[0].Path != "a.go" || gotF.Evidence[0].Side != review.SideNew {
		t.Fatalf("evidence = %+v", gotF.Evidence)
	}

	if _, err := s.GetRun(ctx, store.ID("nope")); err != store.ErrNotFound {
		t.Fatalf("missing run err = %v, want ErrNotFound", err)
	}

	// Incomplete snapshot with reasons round-trips.
	sn2 := &store.Snapshot{
		RepositoryID:      r.ID,
		Mode:              snapshot.ModeStaged,
		Base:              "",
		Head:              "",
		PatchDigest:       "sha256:def",
		Complete:          false,
		IncompleteReasons: []string{"working tree changed"},
	}
	if err := s.CreateSnapshot(ctx, sn2); err != nil {
		t.Fatalf("CreateSnapshot incomplete: %v", err)
	}
	gotSn2, err := s.GetSnapshot(ctx, sn2.ID)
	if err != nil {
		t.Fatalf("GetSnapshot incomplete: %v", err)
	}
	if gotSn2.Complete || len(gotSn2.IncompleteReasons) != 1 || gotSn2.IncompleteReasons[0] != "working tree changed" {
		t.Fatalf("incomplete snapshot = %+v", gotSn2)
	}
}

func TestMigrationsEmptySchemaAndUpgrade(t *testing.T) {
	dsn := createTestDatabase(t)
	db := openRawDB(t, dsn)
	defer func() { _ = db.Close() }()

	// Empty schema: first two migrations only, no snapshot patch column yet.
	applyMigrationUps(t, db, 0, 2)
	var patchCol int
	if err := db.QueryRow(`SELECT COUNT(*) FROM information_schema.columns
		WHERE table_name = 'snapshots' AND column_name = 'patch'`).Scan(&patchCol); err != nil {
		t.Fatalf("count patch column: %v", err)
	}
	if patchCol != 0 {
		t.Fatalf("patch column exists before 0003")
	}
	if _, err := db.Exec(`INSERT INTO workspaces (id, name) VALUES ('w-upgrade', 'upgrade-ws')`); err != nil {
		t.Fatalf("insert pre-upgrade row: %v", err)
	}

	// Upgrade: applying 0003 preserves existing rows and adds the column.
	applyMigrationUps(t, db, 2, 0)
	if err := db.QueryRow(`SELECT COUNT(*) FROM information_schema.columns
		WHERE table_name = 'snapshots' AND column_name = 'patch'`).Scan(&patchCol); err != nil {
		t.Fatalf("count patch column after upgrade: %v", err)
	}
	if patchCol != 1 {
		t.Fatalf("patch column count = %d after 0003, want 1", patchCol)
	}
	var wsName string
	if err := db.QueryRow(`SELECT name FROM workspaces WHERE id = 'w-upgrade'`).Scan(&wsName); err != nil {
		t.Fatalf("read pre-upgrade row after upgrade: %v", err)
	}
	if wsName != "upgrade-ws" {
		t.Fatalf("workspace name = %q, want upgrade-ws", wsName)
	}
	rows, err := db.Query(`SELECT table_name FROM information_schema.tables
		WHERE table_schema = 'public' AND table_type = 'BASE TABLE' ORDER BY table_name`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table: %v", err)
		}
		tables = append(tables, name)
	}
	want := "audit_events,budget_reservations,budgets,command_replies,custom_rules,deliveries,file_reviews,finding_audits,findings,installations,learned_rules,memberships,policy_overrides,premerge_check_ignores,principals,provider_calls,provider_models,provider_routing,providers,publish_intents,queue_saved_views,repositories,review_looks,review_notes,rule_stats,runs,runtime_settings,scim_group_members,scim_groups,snapshots,webhook_outbox,workspaces"
	if got := strings.Join(tables, ","); got != want {
		t.Fatalf("tables = %s, want %s", got, want)
	}
}

func TestStoreLearnedRulesAndPublishMetadata(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	ws := &store.Workspace{Name: "team-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: 7, ProviderRepository: "prov-7",
		Owner: "octo", Name: "svc", FullName: "octo/svc", AccessState: store.RepositoryActive,
	}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if repo.PublishEnabled {
		t.Fatal("expected publishEnabled to default false in shadow mode")
	}
	snap := &store.Snapshot{RepositoryID: repo.ID, PullRequestNumber: 1, Mode: snapshot.ModeBase, Base: "a", Head: "b", PatchDigest: "sha256:x", Complete: true}
	if err := s.CreateSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	run := &store.Run{SnapshotID: snap.ID, PolicyRevision: "v1", State: review.StatePending, Verdict: review.VerdictUnknown}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRunUsage(ctx, run.ID, &store.RunUsage{Provider: "openai", InputTokens: 50, OutputTokens: 12, UsageKnown: true, CostKnown: false, Basis: "provider", UnknownCostReason: "no rate"}); err != nil {
		t.Fatalf("UpdateRunUsage: %v", err)
	}
	gotRun, err := s.GetRun(ctx, run.ID)
	if err != nil || gotRun.Usage == nil || !gotRun.Usage.UsageKnown || gotRun.Usage.InputTokens != 50 {
		t.Fatalf("gotRun usage = %+v, err = %v", gotRun, err)
	}
	pi, err := s.CreatePublishIntent(ctx, &store.PublishIntent{
		RunID: run.ID, SnapshotID: snap.ID, HeadSHA: "b", Mode: "advisory_check", State: "published",
		SummaryBody: "ok", ExternalID: "700", ExternalURL: "https://github.com/octo/svc/runs/700", Reconciled: true,
	})
	if err != nil || pi.ExternalID != "700" || !pi.Reconciled {
		t.Fatalf("CreatePublishIntent = %+v, err = %v", pi, err)
	}
	lr, err := s.CreateLearnedRule(ctx, &store.LearnedRule{
		WorkspaceID: ws.ID, RepositoryID: repo.ID, Category: "security", PathPattern: "docs/*",
		Reason: "synthetic example", SourceFindingID: "f_1", ProposedBy: "alice",
	})
	if err != nil || lr.Status != store.LearnedRuleProposed {
		t.Fatalf("CreateLearnedRule = %+v, err = %v", lr, err)
	}
	updated, err := s.UpdateLearnedRuleStatus(ctx, lr.ID, store.LearnedRuleApproved, "bob")
	if err != nil || updated.Status != store.LearnedRuleApproved || updated.ReviewedBy != "bob" {
		t.Fatalf("UpdateLearnedRuleStatus = %+v, err = %v", updated, err)
	}
	list, err := s.ListLearnedRules(ctx, ws.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListLearnedRules = %+v, err = %v", list, err)
	}
}

func TestStoreRecordDeliveryConcurrentDuplicate(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const goroutines = 8
	type result struct {
		duplicate bool
		err       error
	}
	results := make(chan result, goroutines)
	for i := 0; i < goroutines; i++ {
		go func() {
			d := &store.Delivery{Event: "pull_request", DeliveryID: "concurrent-delivery", Body: []byte(`{"action":"opened"}`)}
			dup, err := s.RecordDelivery(ctx, d)
			results <- result{dup, err}
		}()
	}
	inserted, duplicates := 0, 0
	for i := 0; i < goroutines; i++ {
		r := <-results
		if r.err != nil {
			t.Fatalf("concurrent RecordDelivery: %v", r.err)
		}
		if r.duplicate {
			duplicates++
		} else {
			inserted++
		}
	}
	if inserted != 1 || duplicates != goroutines-1 {
		t.Fatalf("inserted=%d duplicates=%d, want 1 and %d", inserted, duplicates, goroutines-1)
	}
	deliveries, err := s.ListDeliveries(ctx)
	if err != nil {
		t.Fatalf("ListDeliveries: %v", err)
	}
	if len(deliveries) != 1 {
		t.Fatalf("persisted deliveries = %d, want 1", len(deliveries))
	}
}

func TestStoreWorkspaceReviewEntities(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	ws := &store.Workspace{Name: "review-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	repo := &store.Repository{
		WorkspaceID:         ws.ID,
		InstallationID:      1,
		ProviderRepository:  "repo-1",
		Owner:               "octo",
		Name:                "demo",
		FullName:            "octo/demo",
		RepositorySelection: "selected",
		AccessState:         store.RepositoryActive,
	}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	snap := &store.Snapshot{
		RepositoryID:      repo.ID,
		PullRequestNumber: 12,
		Mode:              snapshot.ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "2222222222222222222222222222222222222222",
		PatchDigest:       "sha256:abc",
		Complete:          true,
	}
	if err := s.CreateSnapshot(ctx, snap); err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	run := &store.Run{
		SnapshotID:     snap.ID,
		PolicyRevision: "local-review-v1",
		State:          review.StateCompleted,
		Verdict:        review.VerdictNeedsAttention,
	}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	finding := &store.Finding{
		RunID:             run.ID,
		Severity:          review.SeverityWarning,
		Category:          "security",
		Message:           "test warning",
		Suppressed:        false,
		SuppressionReason: "",
		Evidence:          []review.Evidence{{Path: "main.go", Side: review.SideNew, StartLine: 10, EndLine: 10}},
	}
	if err := s.RecordFinding(ctx, finding); err != nil {
		t.Fatalf("RecordFinding: %v", err)
	}
	if finding.Version != 1 || finding.Disposition != store.DispositionOpen {
		t.Fatalf("default finding disposition/version = %q/%d", finding.Disposition, finding.Version)
	}

	// Optimistic lock mismatch must fail with ErrConflict.
	if _, err := s.UpdateFindingDisposition(ctx, finding.ID, 99, store.DispositionAccepted, "stale", "alice"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}

	// Matching version succeeds, bumps version, and writes audit record.
	updated, err := s.UpdateFindingDisposition(ctx, finding.ID, 1, store.DispositionAccepted, "confirmed bug", "alice")
	if err != nil {
		t.Fatalf("UpdateFindingDisposition: %v", err)
	}
	if updated.Version != 2 || updated.Disposition != store.DispositionAccepted || updated.DispositionBy != "alice" {
		t.Fatalf("updated finding = %+v", updated)
	}
	audits, err := s.ListFindingAudits(ctx, finding.ID)
	if err != nil {
		t.Fatalf("ListFindingAudits: %v", err)
	}
	if len(audits) != 1 || audits[0].PreviousDisposition != store.DispositionOpen || audits[0].NewDisposition != store.DispositionAccepted {
		t.Fatalf("audits = %+v", audits)
	}

	// File review upsert is idempotent per (snapshot_id, path).
	fr, err := s.UpsertFileReview(ctx, &store.FileReview{SnapshotID: snap.ID, Path: "main.go", ContentDigest: "d1", Reviewed: true, Reviewer: "alice"})
	if err != nil {
		t.Fatalf("UpsertFileReview: %v", err)
	}
	if !fr.Reviewed {
		t.Fatal("expected reviewed=true")
	}
	if _, err := s.UpsertFileReview(ctx, &store.FileReview{SnapshotID: snap.ID, Path: "main.go", ContentDigest: "d1", Reviewed: false, Reviewer: "alice"}); err != nil {
		t.Fatalf("UpsertFileReview toggle: %v", err)
	}
	frs, err := s.ListFileReviews(ctx, snap.ID)
	if err != nil || len(frs) != 1 || frs[0].Reviewed {
		t.Fatalf("ListFileReviews = %+v, err=%v", frs, err)
	}

	// Review note create + update + list.
	note, err := s.CreateReviewNote(ctx, &store.ReviewNote{
		SnapshotID: snap.ID, Path: "main.go", Side: review.SideNew, StartLine: 10, EndLine: 12, Author: "bob", Body: "Check error return",
	})
	if err != nil {
		t.Fatalf("CreateReviewNote: %v", err)
	}
	updatedNote, err := s.UpdateReviewNote(ctx, note.ID, "Checked and resolved", true)
	if err != nil || !updatedNote.Resolved {
		t.Fatalf("UpdateReviewNote = %+v, err=%v", updatedNote, err)
	}
	notes, err := s.ListReviewNotes(ctx, snap.ID)
	if err != nil || len(notes) != 1 || !notes[0].Resolved {
		t.Fatalf("ListReviewNotes = %+v, err=%v", notes, err)
	}

	// Publish preview intent create + list.
	intent, err := s.CreatePublishIntent(ctx, &store.PublishIntent{
		RunID: run.ID, SnapshotID: snap.ID, HeadSHA: snap.Head, Mode: "preview", State: "previewed",
		SummaryBody: "Dry run summary", InlineCount: 1, Actor: "alice",
	})
	if err != nil {
		t.Fatalf("CreatePublishIntent: %v", err)
	}
	intents, err := s.ListPublishIntents(ctx, run.ID)
	if err != nil || len(intents) != 1 || intents[0].ID != intent.ID {
		t.Fatalf("ListPublishIntents = %+v, err=%v", intents, err)
	}
}

func TestIssueContextBatchQueriesAndDeleteRepositoryData(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	ws := &store.Workspace{Name: "batch-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	inst := &store.Installation{ID: 707, AccountLogin: "octo", AccountType: "Organization", RepositorySelection: "all", AccessState: store.InstallationActive}
	if err := s.UpsertInstallation(ctx, inst); err != nil {
		t.Fatalf("UpsertInstallation: %v", err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: inst.ID, ProviderRepository: "repo-batch-1",
		Owner: "octo", Name: "batch-app", FullName: "octo/batch-app",
		RepositorySelection: "all", AccessState: store.RepositoryActive,
	}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	issues := []store.IssueRef{{
		Number: 42, Title: "Fix timeout handling", State: "open",
		HTMLURL: "https://github.com/octo/batch-app/issues/42",
		Labels:  []string{"bug", "p1"}, BodyExcerpt: "Enforce explicit HTTP timeout.",
	}}
	snap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 12, PRTitle: "Add timeout",
		Mode: snapshot.ModeBase, Base: "aaa", Head: "bbb", PatchDigest: "sha256:batch1",
		Patch: []byte("diff --git a/a.go b/a.go\n"), Complete: true, IssueContext: issues,
	}
	if err := s.CreateSnapshot(ctx, snap); err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	gotSnap, err := s.GetSnapshot(ctx, snap.ID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if len(gotSnap.IssueContext) != 1 || gotSnap.IssueContext[0].Number != 42 || gotSnap.IssueContext[0].Labels[0] != "bug" {
		t.Fatalf("IssueContext round-trip mismatch: %+v", gotSnap.IssueContext)
	}
	metaSnaps, err := s.ListSnapshotsMeta(ctx, repo.ID)
	if err != nil || len(metaSnaps) != 1 || len(metaSnaps[0].IssueContext) != 1 {
		t.Fatalf("ListSnapshotsMeta issue_context mismatch: %+v, err=%v", metaSnaps, err)
	}

	r1 := &store.Run{SnapshotID: snap.ID, PolicyRevision: "v1", State: review.StateSuperseded, Verdict: review.VerdictUnknown}
	if err := s.CreateRun(ctx, r1); err != nil {
		t.Fatalf("CreateRun r1: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	r2 := &store.Run{SnapshotID: snap.ID, PolicyRevision: "v1", State: review.StateCompleted, Verdict: review.VerdictNeedsAttention}
	if err := s.CreateRun(ctx, r2); err != nil {
		t.Fatalf("CreateRun r2: %v", err)
	}
	f1 := &store.Finding{
		RunID: r2.ID, Severity: review.SeverityWarning, Category: "timeout", Message: "missing timeout",
		Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
	}
	if err := s.RecordFinding(ctx, f1); err != nil {
		t.Fatalf("RecordFinding: %v", err)
	}
	if _, err := s.UpsertFileReview(ctx, &store.FileReview{SnapshotID: snap.ID, Path: "a.go", ContentDigest: "d1", Reviewed: true, Reviewer: "dev"}); err != nil {
		t.Fatalf("UpsertFileReview: %v", err)
	}
	if _, err := s.CreateLearnedRule(ctx, &store.LearnedRule{WorkspaceID: ws.ID, RepositoryID: repo.ID, Category: "timeout", Reason: "test rule", Status: store.LearnedRuleProposed, ProposedBy: "dev"}); err != nil {
		t.Fatalf("CreateLearnedRule: %v", err)
	}

	latestRuns, err := s.ListLatestRunsBySnapshots(ctx, []store.ID{snap.ID})
	if err != nil || latestRuns[snap.ID] == nil || latestRuns[snap.ID].ID != r2.ID {
		t.Fatalf("ListLatestRunsBySnapshots = %+v, err=%v", latestRuns, err)
	}
	byRun, err := s.ListFindingsByRuns(ctx, []store.ID{r2.ID})
	if err != nil || len(byRun[r2.ID]) != 1 || byRun[r2.ID][0].ID != f1.ID {
		t.Fatalf("ListFindingsByRuns = %+v, err=%v", byRun, err)
	}
	reviewsBySnap, err := s.ListFileReviewsBySnapshots(ctx, []store.ID{snap.ID})
	if err != nil || len(reviewsBySnap[snap.ID]) != 1 || !reviewsBySnap[snap.ID][0].Reviewed {
		t.Fatalf("ListFileReviewsBySnapshots = %+v, err=%v", reviewsBySnap, err)
	}
	instStats, err := s.ListInstallationStatsBatch(ctx)
	if err != nil {
		t.Fatalf("ListInstallationStatsBatch: %v", err)
	}
	if st := instStats[inst.ID]; st.ActiveRepos != 1 || st.Snapshots != 1 || st.RunsTerminal != 1 || st.RunsPending != 0 {
		t.Fatalf("installation stats = %+v", st)
	}
	digest, err := s.GetWorkspaceDigestStats(ctx, ws.ID, store.DigestRange{})
	if err != nil {
		t.Fatalf("GetWorkspaceDigestStats: %v", err)
	}
	if digest.TotalRepositories != 1 || digest.TotalSnapshots != 1 || digest.TotalRuns != 2 || digest.TotalFindings != 1 || digest.OpenFindings != 1 || digest.LearnedRulesProposed != 1 {
		t.Fatalf("digest stats = %+v", digest)
	}

	rep, err := s.DeleteRepositoryData(ctx, repo.ID)
	if err != nil {
		t.Fatalf("DeleteRepositoryData: %v", err)
	}
	if rep.SnapshotsDeleted != 1 || rep.LearnedRulesDeleted != 1 || rep.DeletedAt == "" {
		t.Fatalf("DeleteRepositoryData report = %+v", rep)
	}
	if afterSnaps, err := s.ListSnapshotsMeta(ctx, repo.ID); err != nil || len(afterSnaps) != 0 {
		t.Fatalf("expected 0 snapshots after delete, got %d (err=%v)", len(afterSnaps), err)
	}
	if _, err := s.GetRepository(ctx, repo.ID); err != nil {
		t.Fatalf("repository row should remain after DeleteRepositoryData: %v", err)
	}
}

func TestListSnapshotsMetaByPullRequest(t *testing.T) {
	dsn := createTestDatabase(t)
	ctx := context.Background()
	if _, err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()

	ws := &store.Workspace{Name: "pr-meta-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	inst := &store.Installation{ID: 71, AccountLogin: "octo", AccountType: "Organization", AccessState: store.InstallationActive}
	if err := s.UpsertInstallation(ctx, inst); err != nil {
		t.Fatalf("UpsertInstallation: %v", err)
	}
	repo := &store.Repository{WorkspaceID: ws.ID, InstallationID: inst.ID, ProviderRepository: "710", Owner: "octo", Name: "svc", FullName: "octo/svc", AccessState: store.RepositoryActive}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	s1 := &store.Snapshot{RepositoryID: repo.ID, PullRequestNumber: 10, Mode: snapshot.ModeBase, Base: strings.Repeat("a", 40), Head: strings.Repeat("1", 40), PatchDigest: "sha256:p1", Patch: []byte("diff --git a/x b/x\n"), Complete: true}
	s2 := &store.Snapshot{RepositoryID: repo.ID, PullRequestNumber: 20, Mode: snapshot.ModeBase, Base: strings.Repeat("a", 40), Head: strings.Repeat("2", 40), PatchDigest: "sha256:p2", Patch: []byte("diff --git a/y b/y\n"), Complete: true}
	s3 := &store.Snapshot{RepositoryID: repo.ID, PullRequestNumber: 10, Mode: snapshot.ModeBase, Base: strings.Repeat("a", 40), Head: strings.Repeat("3", 40), PatchDigest: "sha256:p3", Patch: []byte("diff --git a/z b/z\n"), Complete: true}
	for _, sn := range []*store.Snapshot{s1, s2, s3} {
		if err := s.CreateSnapshot(ctx, sn); err != nil {
			t.Fatalf("CreateSnapshot: %v", err)
		}
	}

	got, err := s.ListSnapshotsMetaByPullRequest(ctx, repo.ID, 10)
	if err != nil {
		t.Fatalf("ListSnapshotsMetaByPullRequest: %v", err)
	}
	if len(got) != 2 || got[0].ID != s1.ID || got[1].ID != s3.ID {
		t.Fatalf("ListSnapshotsMetaByPullRequest(10) = %+v, want [%s %s]", got, s1.ID, s3.ID)
	}
	if len(got[0].Patch) != 0 || len(got[1].Patch) != 0 {
		t.Fatalf("expected metadata rows without patch bytes, got lengths %d and %d", len(got[0].Patch), len(got[1].Patch))
	}
	empty, err := s.ListSnapshotsMetaByPullRequest(ctx, repo.ID, 999)
	if err != nil || len(empty) != 0 {
		t.Fatalf("ListSnapshotsMetaByPullRequest(999) = %+v, err=%v", empty, err)
	}
}
