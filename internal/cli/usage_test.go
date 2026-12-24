package cli

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func TestUsageCommandInputValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{"help", []string{"usage", "--help"}, 0},
		{"help topic", []string{"help", "usage"}, 0},
		{"unsupported format", []string{"usage", "--dsn", "x", "--format", "xml"}, 2},
		{"invalid from", []string{"usage", "--dsn", "x", "--from", "not-a-date"}, 2},
		{"invalid to", []string{"usage", "--dsn", "x", "--to", "2026-13-01"}, 2},
		{"reversed range", []string{"usage", "--dsn", "x", "--from", "2026-12-10", "--to", "2026-12-01"}, 2},
		{"unexpected arg", []string{"usage", "--dsn", "x", "extra"}, 2},
		{"missing dsn", []string{"usage"}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut strings.Builder
			if code := Run(tc.args, &out, &errOut); code != tc.want {
				t.Fatalf("Run(%v) exit = %d, want %d (stderr: %s)", tc.args, code, tc.want, errOut.String())
			}
		})
	}
}

// seedCLIUsageStore creates a workspace with runs carrying known, unknown and
// missing usage, plus a formula-leading repository name for CSV checks.
func seedCLIUsageStore(t *testing.T, s *postgres.Store, raw *sql.DB) (workspaceID store.ID, from, to time.Time) {
	t.Helper()
	ctx := context.Background()
	ws := &store.Workspace{Name: "ws-usage-cli"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	newRepo := func(fullName string, installationID int64) *store.Repository {
		r := &store.Repository{
			WorkspaceID:         ws.ID,
			InstallationID:      installationID,
			ProviderRepository:  store.NewID("repo"),
			Owner:               "octo",
			Name:                fullName,
			FullName:            fullName,
			RepositorySelection: "all",
		}
		if err := s.CreateRepository(ctx, r); err != nil {
			t.Fatalf("CreateRepository %s: %v", fullName, err)
		}
		return r
	}
	repoOne := newRepo("octo/one", 21)
	repoTwo := newRepo("octo/two", 21)
	repoFormula := newRepo("=2+5", 21)

	day1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	addRun := func(repoID store.ID, createdAt time.Time, usage *store.RunUsage) {
		sn := &store.Snapshot{
			RepositoryID: repoID, Mode: snapshot.ModeWorkingTree,
			Base: "main", Head: "feature", PatchDigest: "sha256:abc", Complete: true,
		}
		if err := s.CreateSnapshot(ctx, sn); err != nil {
			t.Fatalf("CreateSnapshot: %v", err)
		}
		run := &store.Run{
			SnapshotID: sn.ID, PolicyRevision: "pol-1",
			State: review.StateCompleted, Verdict: review.VerdictClean, Usage: usage,
		}
		if err := s.CreateRun(ctx, run); err != nil {
			t.Fatalf("CreateRun: %v", err)
		}
		if _, err := raw.Exec("UPDATE runs SET created_at=$1 WHERE id=$2", createdAt.UTC(), run.ID); err != nil {
			t.Fatalf("adjust run created_at: %v", err)
		}
	}
	known := &store.RunUsage{Provider: "acme:model-x", Basis: "provider", UsageKnown: true, InputTokens: 100, OutputTokens: 50, CostKnown: true, CostUSD: 0.25}
	known2 := &store.RunUsage{Provider: "acme:model-x", Basis: "provider", UsageKnown: true, InputTokens: 300, OutputTokens: 150, CostKnown: true, CostUSD: 0.75}
	unknownUsage := &store.RunUsage{Provider: "acme:model-x", Basis: "provider", UsageKnown: false, UnknownReason: "timeout", CostKnown: false, UnknownCostReason: "timeout"}
	local := &store.RunUsage{Basis: "deterministic-local", UsageKnown: true, CostKnown: false, UnknownCostReason: "no provider spend"}
	formula := &store.RunUsage{Provider: "+cmd", Basis: "provider", UsageKnown: true, InputTokens: 1, OutputTokens: 1, CostKnown: true, CostUSD: 1.5}

	addRun(repoOne.ID, day1, known)
	addRun(repoOne.ID, day1, known2)
	addRun(repoOne.ID, day1, unknownUsage)
	addRun(repoOne.ID, day2, nil)
	addRun(repoTwo.ID, day1, local)
	addRun(repoFormula.ID, day1, formula)

	return ws.ID, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
}

func TestUsageCommandPostgresJSONAndCSV(t *testing.T) {
	pgStore, dsn := openTestPostgres(t)
	raw, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	defer func() { _ = raw.Close() }()
	workspaceID, from, to := seedCLIUsageStore(t, pgStore, raw)

	run := func(args ...string) (int, string, string) {
		var out, errOut strings.Builder
		code := Run(args, &out, &errOut)
		return code, out.String(), errOut.String()
	}

	// JSON export matches the shared API wire form exactly.
	code, out, errOut := run("usage", "--dsn", dsn, "--workspace", "ws-usage-cli",
		"--from", from.Format(time.RFC3339), "--to", to.Format(time.RFC3339))
	if code != 0 {
		t.Fatalf("json exit = %d stderr = %s", code, errOut)
	}
	var export api.UsageExport
	if err := json.Unmarshal([]byte(out), &export); err != nil {
		t.Fatalf("unmarshal cli json: %v\n%s", err, out)
	}
	if export.Workspace != "ws-usage-cli" {
		t.Fatalf("workspace = %q", export.Workspace)
	}
	if len(export.Rows) != 4 {
		t.Fatalf("rows = %d, want 4: %+v", len(export.Rows), export.Rows)
	}
	merged := export.Rows[1]
	if merged.Repository != "octo/one" || merged.Runs != 3 || merged.UsageKnownRuns != 2 ||
		merged.UnknownUsageRuns != 1 || merged.InputTokens != 400 || merged.OutputTokens != 200 ||
		merged.CostKnownRuns != 2 || merged.UnknownCostRuns != 1 || merged.CostUSD != 1.0 {
		t.Fatalf("merged row = %+v", merged)
	}
	unknownRow := export.Rows[3]
	if unknownRow.Day != "2026-12-21" || unknownRow.UsageKnownRuns != 0 || unknownRow.UnknownUsageRuns != 1 ||
		unknownRow.InputTokens != 0 || unknownRow.CostUSD != 0 {
		t.Fatalf("unknown row = %+v", unknownRow)
	}
	if export.Totals.Runs != 6 || export.Totals.UnknownUsageRuns != 2 || export.Totals.UnknownCostRuns != 3 {
		t.Fatalf("totals = %+v", export.Totals)
	}

	// The CLI JSON is byte-identical to the shared export built from the same
	// store rows, which is what the API handler returns for Postgres.
	ctx := context.Background()
	rng, err := store.ParseUsageRange(from.Format(time.RFC3339), to.Format(time.RFC3339), time.Now())
	if err != nil {
		t.Fatalf("ParseUsageRange: %v", err)
	}
	rows, err := pgStore.AggregateRunUsage(ctx, workspaceID, rng.From, rng.To)
	if err != nil {
		t.Fatalf("AggregateRunUsage: %v", err)
	}
	want := api.NewUsageExport("ws-usage-cli", rng, rows)
	wantJSON, err := json.MarshalIndent(want, "", "  ")
	if err != nil {
		t.Fatalf("marshal want: %v", err)
	}
	if strings.TrimSpace(out) != strings.TrimSpace(string(wantJSON)) {
		t.Fatalf("cli json differs from shared export:\n%s\nwant:\n%s", out, wantJSON)
	}

	// Date filtering narrows to one day.
	code, out, errOut = run("usage", "--dsn", dsn, "--workspace", "ws-usage-cli",
		"--from", "2026-12-21", "--to", "2026-12-21")
	if code != 0 {
		t.Fatalf("filtered exit = %d stderr = %s", code, errOut)
	}
	export = api.UsageExport{}
	if err := json.Unmarshal([]byte(out), &export); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(export.Rows) != 1 || export.Rows[0].Day != "2026-12-21" || export.Rows[0].Runs != 1 {
		t.Fatalf("filtered rows = %+v", export.Rows)
	}

	// CSV export: header, CRLF, TOTAL row, formula neutralisation.
	code, out, errOut = run("usage", "--dsn", dsn, "--workspace", "ws-usage-cli",
		"--from", "2026-12-01", "--to", "2026-12-31", "--format", "csv")
	if code != 0 {
		t.Fatalf("csv exit = %d stderr = %s", code, errOut)
	}
	if !strings.Contains(out, "\r\n") {
		t.Fatal("csv must use CRLF line endings")
	}
	lines := strings.Split(strings.TrimRight(out, "\r\n"), "\r\n")
	if len(lines) != 6 {
		t.Fatalf("csv lines = %d, want 6:\n%s", len(lines), out)
	}
	if !strings.HasPrefix(lines[0], "repository,provider,day,runs,") {
		t.Fatalf("csv header = %q", lines[0])
	}
	if !strings.Contains(out, "'=2+5") || !strings.Contains(out, "'+cmd") {
		t.Fatalf("csv formula cells not neutralised:\n%s", out)
	}
	if !strings.HasPrefix(lines[len(lines)-1], "TOTAL,,") {
		t.Fatalf("csv last line = %q", lines[len(lines)-1])
	}

	// Omitting --workspace aggregates all workspaces with an explicit label.
	code, out, errOut = run("usage", "--dsn", dsn, "--from", "2026-12-01", "--to", "2026-12-31")
	if code != 0 {
		t.Fatalf("all-workspaces exit = %d stderr = %s", code, errOut)
	}
	export = api.UsageExport{}
	if err := json.Unmarshal([]byte(out), &export); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if export.Workspace != "(all workspaces)" {
		t.Fatalf("workspace label = %q", export.Workspace)
	}
	if export.Totals.Runs != 6 {
		t.Fatalf("all-workspaces totals = %+v", export.Totals)
	}

	// Unknown workspace exits 1 with a clear error.
	code, _, errOut = run("usage", "--dsn", dsn, "--workspace", "no-such-workspace")
	if code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("unknown workspace exit = %d stderr = %q", code, errOut)
	}
}
