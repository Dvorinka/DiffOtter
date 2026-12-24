package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/impact"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestReleaseNotesCommandInputValidation(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "a.txt", "a\n")
	commitAll(t, dir, "feat: base")
	git(t, dir, "tag", "v1.0.0")
	writeFile(t, dir, "a.txt", "b\n")
	commitAll(t, dir, "fix: head")
	git(t, dir, "tag", "v1.1.0")
	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{"help", []string{"release-notes", "--help"}, 0},
		{"help topic", []string{"help", "release-notes"}, 0},
		{"missing both", []string{"release-notes"}, 2},
		{"missing to", []string{"release-notes", "--from", "v1.0.0"}, 2},
		{"bad format", []string{"release-notes", "--from", "v1.0.0", "--to", "v1.1.0", "--format", "xml"}, 2},
		{"extra arg", []string{"release-notes", "--from", "v1.0.0", "--to", "v1.1.0", "extra"}, 2},
		{"unknown from", []string{"release-notes", "--from", "v9.9.9", "--to", "v1.1.0", "--repo", dir}, 2},
		{"unknown to", []string{"release-notes", "--from", "v1.0.0", "--to", "v9.9.9", "--repo", dir}, 2},
		{"reversed range", []string{"release-notes", "--from", "v1.1.0", "--to", "v1.0.0", "--repo", dir}, 2},
		{"not a repo", []string{"release-notes", "--from", "v1.0.0", "--to", "v1.1.0", "--repo", t.TempDir()}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut strings.Builder
			if code := Run(tc.args, &out, &errOut); code != tc.want {
				t.Fatalf("Run(%v) exit = %d, want %d (stderr: %s)", tc.args, code, tc.want, errOut.String())
			}
		})
	}
}

// buildCLIReleaseFixture creates a tagged history with conventional commits
// and a migration-touching commit.
func buildCLIReleaseFixture(t *testing.T) (dir string, featSHA string) {
	t.Helper()
	dir = newTestRepo(t)
	writeFile(t, dir, "README.md", "# Fixture\n")
	commitAll(t, dir, "chore: initial commit")
	git(t, dir, "tag", "v0.1.0")

	writeFile(t, dir, "internal/store/migrations/0001_init.sql", "-- +goose Up\nSELECT 1;\n-- +goose Down\nSELECT 1;\n")
	writeFile(t, dir, "feature.txt", "x\n")
	commitAll(t, dir, "feat: add feature x")
	featSHA = strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))

	writeFile(t, dir, "fix.txt", "y\n")
	commitAll(t, dir, "fix(core): repair y")

	writeFile(t, dir, "README.md", "# Fixture\n\nMore.\n")
	commitAll(t, dir, "docs: update readme")

	writeFile(t, dir, "misc.txt", "z\n")
	commitAll(t, dir, "random message here")
	git(t, dir, "tag", "v0.2.0")
	return dir, featSHA
}

func TestReleaseNotesCommandEndToEnd(t *testing.T) {
	dir, featSHA := buildCLIReleaseFixture(t)
	args := []string{"release-notes", "--from", "v0.1.0", "--to", "v0.2.0", "--repo", dir, "--format", "json"}
	var out1, errOut1 strings.Builder
	if code := Run(args, &out1, &errOut1); code != 0 {
		t.Fatalf("release-notes exit = %d, stderr: %s", code, errOut1.String())
	}
	var notes impact.ReleaseNotes
	if err := json.Unmarshal([]byte(out1.String()), &notes); err != nil {
		t.Fatalf("parse json: %v\n%s", err, out1.String())
	}
	if notes.SchemaVersion != 1 {
		t.Fatalf("schemaVersion = %d", notes.SchemaVersion)
	}
	byName := map[string]impact.Category{}
	for _, c := range notes.Categories {
		byName[c.Name] = c
	}
	if len(byName[impact.CategoryFeatures].Commits) != 1 ||
		byName[impact.CategoryFeatures].Commits[0].SHA != featSHA {
		t.Fatalf("features = %+v", byName[impact.CategoryFeatures])
	}
	if len(byName[impact.CategoryFixes].Commits) != 1 {
		t.Fatalf("fixes = %+v", byName[impact.CategoryFixes])
	}
	if len(byName[impact.CategoryDocs].Commits) != 1 {
		t.Fatalf("docs = %+v", byName[impact.CategoryDocs])
	}
	if len(byName[impact.CategoryOther].Commits) != 1 {
		t.Fatalf("other = %+v", byName[impact.CategoryOther])
	}
	if _, ok := byName[impact.CategoryRefactorsChores]; ok {
		t.Fatalf("chore at from tag must be excluded: %+v", byName)
	}
	if len(notes.Migrations) != 1 || notes.Migrations[0].Name != "0001_init.sql" ||
		len(notes.Migrations[0].Commits) != 1 || notes.Migrations[0].Commits[0].SHA != featSHA {
		t.Fatalf("migrations = %+v", notes.Migrations)
	}
	// No DSN: findings explicitly not included.
	if notes.OpenFindings.Included || notes.OpenFindings.Reason == "" {
		t.Fatalf("openFindings = %+v, want not included with a reason", notes.OpenFindings)
	}
	// No author identity anywhere in the output.
	lower := strings.ToLower(out1.String())
	for _, forbidden := range []string{"author", "committer", "developer"} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("output contains forbidden field %q", forbidden)
		}
	}

	// Deterministic repeated output.
	var out2, errOut2 strings.Builder
	if code := Run(args, &out2, &errOut2); code != 0 {
		t.Fatalf("second run exit = %d", code)
	}
	if out1.String() != out2.String() {
		t.Fatalf("json output differs between runs")
	}

	// Markdown and text formats.
	var outMd, errMd strings.Builder
	if code := Run([]string{"release-notes", "--from", "v0.1.0", "--to", "v0.2.0", "--repo", dir, "--format", "markdown"}, &outMd, &errMd); code != 0 {
		t.Fatalf("markdown exit = %d, stderr: %s", code, errMd.String())
	}
	if !strings.Contains(outMd.String(), "# Release notes: v0.1.0 to v0.2.0") ||
		!strings.Contains(outMd.String(), "## Migrations") {
		t.Fatalf("markdown output unexpected:\n%s", outMd.String())
	}
	var outTxt, errTxt strings.Builder
	if code := Run([]string{"release-notes", "--from", "v0.1.0", "--to", "v0.2.0", "--repo", dir}, &outTxt, &errTxt); code != 0 {
		t.Fatalf("text exit = %d, stderr: %s", code, errTxt.String())
	}
	if !strings.Contains(outTxt.String(), "release notes: v0.1.0") ||
		!strings.Contains(outTxt.String(), "not included:") {
		t.Fatalf("text output unexpected:\n%s", outTxt.String())
	}
}

// TestReleaseNotesCommandOpenFindingsPostgres seeds a disposable Postgres
// with findings on snapshots whose head commits are in the tag range and
// verifies the open-findings section. It skips when no test DSN is available.
func TestReleaseNotesCommandOpenFindingsPostgres(t *testing.T) {
	dir, featSHA := buildCLIReleaseFixture(t)
	headSHA := strings.TrimSpace(git(t, dir, "rev-parse", "v0.2.0"))

	pgStore, dsn := openTestPostgres(t)
	ctx := context.Background()
	ws := &store.Workspace{Name: "ws-release-notes"}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: 77, ProviderRepository: store.NewID("repo"),
		Owner: "octo", Name: "repo", FullName: "octo/repo", RepositorySelection: "all",
	}
	if err := pgStore.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	newSnapshotWithFindings := func(head string, findings []*store.Finding) {
		sn := &store.Snapshot{
			RepositoryID: repo.ID, Mode: snapshot.ModeBase,
			Base: "base", Head: head, PatchDigest: "sha256:abc", Complete: true,
		}
		if err := pgStore.CreateSnapshot(ctx, sn); err != nil {
			t.Fatalf("CreateSnapshot: %v", err)
		}
		run := &store.Run{
			SnapshotID: sn.ID, PolicyRevision: "pol-1",
			State: review.StateCompleted, Verdict: review.VerdictNeedsAttention,
		}
		if err := pgStore.CreateRun(ctx, run); err != nil {
			t.Fatalf("CreateRun: %v", err)
		}
		for _, f := range findings {
			f.RunID = run.ID
			if err := pgStore.RecordFinding(ctx, f); err != nil {
				t.Fatalf("RecordFinding: %v", err)
			}
		}
	}
	mkFinding := func(severity review.Severity, category, message, disposition string) *store.Finding {
		return &store.Finding{
			Severity: severity, Category: category, Message: message, Disposition: disposition,
			Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
		}
	}
	// Snapshot on the feat commit (in range): one open, one dismissed.
	newSnapshotWithFindings(featSHA, []*store.Finding{
		mkFinding(review.SeverityError, "correctness", "in-range open finding", ""),
		mkFinding(review.SeverityWarning, "style", "in-range dismissed finding", store.DispositionDismissed),
	})
	// Snapshot on the range head: one accepted, one resolved.
	newSnapshotWithFindings(headSHA, []*store.Finding{
		mkFinding(review.SeverityWarning, "security", "head accepted finding", store.DispositionAccepted),
		mkFinding(review.SeverityInfo, "docs", "head resolved finding", store.DispositionResolved),
	})
	// Snapshot outside the range: must not appear.
	newSnapshotWithFindings("out-of-range-sha", []*store.Finding{
		mkFinding(review.SeverityError, "correctness", "out-of-range finding", ""),
	})

	args := []string{"release-notes", "--from", "v0.1.0", "--to", "v0.2.0", "--repo", dir, "--dsn", dsn, "--format", "json"}
	var out, errOut strings.Builder
	if code := Run(args, &out, &errOut); code != 0 {
		t.Fatalf("release-notes exit = %d, stderr: %s", code, errOut.String())
	}
	var notes impact.ReleaseNotes
	if err := json.Unmarshal([]byte(out.String()), &notes); err != nil {
		t.Fatalf("parse json: %v\n%s", err, out.String())
	}
	of := notes.OpenFindings
	if !of.Included {
		t.Fatalf("open findings not included: %+v", of)
	}
	if of.Definition == "" {
		t.Fatalf("open findings definition must be stated")
	}
	gotIDs := map[string]bool{}
	for _, f := range of.Findings {
		gotIDs[f.Message] = true
		if f.Repository != "octo/repo" {
			t.Fatalf("finding repository = %q", f.Repository)
		}
	}
	for _, want := range []string{"in-range open finding", "head accepted finding"} {
		if !gotIDs[want] {
			t.Fatalf("missing open finding %q in %+v", want, of.Findings)
		}
	}
	for _, unwanted := range []string{"in-range dismissed finding", "head resolved finding", "out-of-range finding"} {
		if gotIDs[unwanted] {
			t.Fatalf("finding %q must be excluded", unwanted)
		}
	}
	if len(of.Findings) != 2 {
		t.Fatalf("findings = %+v, want exactly 2", of.Findings)
	}
}
