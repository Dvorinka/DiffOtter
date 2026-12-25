package impact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestCategorizeSubject(t *testing.T) {
	for _, tc := range []struct {
		subject string
		want    string
	}{
		{"feat: add x", CategoryFeatures},
		{"feat(api): add x", CategoryFeatures},
		{"feat!: breaking change", CategoryFeatures},
		{"feat(api)!: breaking scoped", CategoryFeatures},
		{"fix: repair y", CategoryFixes},
		{"fix(core): repair y", CategoryFixes},
		{"perf: speed z", CategoryPerformance},
		{"docs: update readme", CategoryDocs},
		{"test: add coverage", CategoryTests},
		{"refactor: cleanup", CategoryRefactorsChores},
		{"chore: bump deps", CategoryRefactorsChores},
		{"style: fmt", CategoryRefactorsChores},
		{"build: docker", CategoryRefactorsChores},
		{"ci: pipeline", CategoryRefactorsChores},
		{"random message", CategoryOther},
		{"Merge branch 'feature'", CategoryOther},
		{"feat", CategoryOther},
		{": empty type", CategoryOther},
		{"feat:", CategoryOther},
		{"FEAT: uppercase", CategoryFeatures},
	} {
		if got := CategorizeSubject(tc.subject); got != tc.want {
			t.Errorf("CategorizeSubject(%q) = %q, want %q", tc.subject, got, tc.want)
		}
	}
}

// buildReleaseFixture creates a tagged history with one commit per category
// and two migration-touching commits at fixed timestamps.
func buildReleaseFixture(t *testing.T) (dir string, heads map[string]string) {
	t.Helper()
	dir = newFixtureRepo(t)
	heads = map[string]string{}

	writeFixtureFile(t, dir, "README.md", "# Fixture\n")
	commitFixtureAt(t, dir, "chore: initial commit", "2026-01-01T10:00:00Z")
	runGit(t, dir, "tag", "v0.1.0")

	writeFixtureFile(t, dir, "internal/store/migrations/0001_init.sql", "-- +goose Up\nSELECT 1;\n-- +goose Down\nSELECT 1;\n")
	writeFixtureFile(t, dir, "feature.txt", "x\n")
	commitFixtureAt(t, dir, "feat: add feature x", "2026-01-02T10:00:00Z")
	heads["feat"] = strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	writeFixtureFile(t, dir, "fix.txt", "y\n")
	commitFixtureAt(t, dir, "fix(core): repair y", "2026-01-03T10:00:00Z")
	heads["fix"] = strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	writeFixtureFile(t, dir, "internal/store/migrations/0002_second.sql", "-- +goose Up\nSELECT 1;\n-- +goose Down\nSELECT 1;\n")
	writeFixtureFile(t, dir, "README.md", "# Fixture\n\nMore.\n")
	commitFixtureAt(t, dir, "docs: update readme", "2026-01-04T10:00:00Z")
	heads["docs"] = strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	writeFixtureFile(t, dir, "misc.txt", "z\n")
	commitFixtureAt(t, dir, "random message here", "2026-01-05T10:00:00Z")
	heads["other"] = strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	runGit(t, dir, "tag", "v0.2.0")
	return dir, heads
}

func TestBuildReleaseNotes(t *testing.T) {
	dir, heads := buildReleaseFixture(t)
	g := Git{Dir: dir}
	notes, err := BuildReleaseNotes(g, dir, "v0.1.0", "v0.2.0")
	if err != nil {
		t.Fatalf("BuildReleaseNotes: %v", err)
	}
	if notes.SchemaVersion != ReleaseNotesSchemaVersion {
		t.Fatalf("schemaVersion = %d", notes.SchemaVersion)
	}

	byName := map[string]Category{}
	for _, c := range notes.Categories {
		byName[c.Name] = c
	}
	// The chore commit is at the from tag and must be excluded.
	if _, ok := byName[CategoryRefactorsChores]; ok {
		t.Fatalf("refactors/chores must be empty (chore is at from tag): %+v", byName)
	}
	feat := byName[CategoryFeatures]
	if len(feat.Commits) != 1 || feat.Commits[0].SHA != heads["feat"] || feat.Commits[0].Subject != "feat: add feature x" {
		t.Fatalf("features = %+v", feat)
	}
	if feat.Commits[0].ShortSHA != heads["feat"][:12] {
		t.Fatalf("shortSha = %q, want %q", feat.Commits[0].ShortSHA, heads["feat"][:12])
	}
	fix := byName[CategoryFixes]
	if len(fix.Commits) != 1 || fix.Commits[0].SHA != heads["fix"] {
		t.Fatalf("fixes = %+v", fix)
	}
	docs := byName[CategoryDocs]
	if len(docs.Commits) != 1 || docs.Commits[0].SHA != heads["docs"] {
		t.Fatalf("docs = %+v", docs)
	}
	other := byName[CategoryOther]
	if len(other.Commits) != 1 || other.Commits[0].SHA != heads["other"] {
		t.Fatalf("other = %+v", other)
	}
	// Fixed category order.
	wantOrder := []string{CategoryFeatures, CategoryFixes, CategoryDocs, CategoryOther}
	if len(notes.Categories) != len(wantOrder) {
		t.Fatalf("categories = %+v", notes.Categories)
	}
	for i, name := range wantOrder {
		if notes.Categories[i].Name != name {
			t.Fatalf("category order = %+v, want %v", notes.Categories, wantOrder)
		}
	}

	// Migrations link to the commits that touched them.
	if len(notes.Migrations) != 2 {
		t.Fatalf("migrations = %+v, want 2", notes.Migrations)
	}
	m1 := notes.Migrations[0]
	if m1.Name != "0001_init.sql" || m1.Order != 1 || len(m1.Commits) != 1 ||
		m1.Commits[0].SHA != heads["feat"] || m1.Commits[0].Status != "added" {
		t.Fatalf("migration 0001 = %+v", m1)
	}
	m2 := notes.Migrations[1]
	if m2.Name != "0002_second.sql" || m2.Order != 2 || len(m2.Commits) != 1 ||
		m2.Commits[0].SHA != heads["docs"] || m2.Commits[0].Status != "added" {
		t.Fatalf("migration 0002 = %+v", m2)
	}

	// No author identity may appear anywhere in the JSON output.
	raw, err := json.Marshal(notes)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	lower := strings.ToLower(string(raw))
	for _, forbidden := range []string{"author", "committer", "developer", "rank"} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("JSON output contains forbidden field %q: %s", forbidden, raw)
		}
	}

	// Findings are not included without a DSN.
	if notes.OpenFindings.Included {
		t.Fatalf("open findings must not be included without a DSN")
	}

	// Determinism: repeated builds are byte-identical.
	again, err := BuildReleaseNotes(g, dir, "v0.1.0", "v0.2.0")
	if err != nil {
		t.Fatalf("second build: %v", err)
	}
	rawAgain, err := json.Marshal(again)
	if err != nil {
		t.Fatalf("marshal second: %v", err)
	}
	if string(raw) != string(rawAgain) {
		t.Fatalf("release notes JSON differs between runs")
	}
	if RenderNotesText(notes) != RenderNotesText(again) || RenderNotesMarkdown(notes) != RenderNotesMarkdown(again) {
		t.Fatalf("text/markdown output differs between runs")
	}
}

func TestBuildReleaseNotesInvalidRanges(t *testing.T) {
	dir, _ := buildReleaseFixture(t)
	g := Git{Dir: dir}
	for _, tc := range []struct {
		name     string
		from, to string
	}{
		{"unknown from", "v9.9.9", "v0.2.0"},
		{"unknown to", "v0.1.0", "v9.9.9"},
		{"reversed range", "v0.2.0", "v0.1.0"},
		{"empty from", "", "v0.2.0"},
		{"dash ref", "--help", "v0.2.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildReleaseNotes(g, dir, tc.from, tc.to); err == nil {
				t.Fatalf("BuildReleaseNotes(%q, %q) succeeded, want error", tc.from, tc.to)
			} else if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
		})
	}
}

// fakeFindingSource is an in-memory FindingSource for CollectOpenFindings
// tests.
type fakeFindingSource struct {
	workspaces []*store.Workspace
	repos      map[store.ID][]*store.Repository
	snaps      map[store.ID][]*store.Snapshot
	runs       map[store.ID][]*store.Run
	findings   map[store.ID][]*store.Finding
}

func (f *fakeFindingSource) ListWorkspaces(ctx context.Context) ([]*store.Workspace, error) {
	return f.workspaces, nil
}

func (f *fakeFindingSource) ListRepositories(ctx context.Context, workspaceID store.ID) ([]*store.Repository, error) {
	return f.repos[workspaceID], nil
}

func (f *fakeFindingSource) ListSnapshotsMeta(ctx context.Context, repositoryID store.ID) ([]*store.Snapshot, error) {
	return f.snaps[repositoryID], nil
}

func (f *fakeFindingSource) ListRunsBySnapshot(ctx context.Context, snapshotID store.ID) ([]*store.Run, error) {
	return f.runs[snapshotID], nil
}

func (f *fakeFindingSource) ListFindings(ctx context.Context, runID store.ID) ([]*store.Finding, error) {
	return f.findings[runID], nil
}

func newFakeFindingSource() *fakeFindingSource {
	ws := &store.Workspace{ID: "w1", Name: "ws"}
	repo := &store.Repository{ID: "r1", WorkspaceID: "w1", FullName: "octo/repo"}
	snapIn := &store.Snapshot{ID: "s1", RepositoryID: "r1", Head: "aaaa"}
	snapOut := &store.Snapshot{ID: "s2", RepositoryID: "r1", Head: "bbbb"}
	runIn := &store.Run{ID: "run1", SnapshotID: "s1"}
	runOut := &store.Run{ID: "run2", SnapshotID: "s2"}
	finding := func(id, runID, severity, category, disposition, message string) *store.Finding {
		return &store.Finding{
			ID: store.ID(id), RunID: store.ID(runID), Severity: review.Severity(severity),
			Category: category, Message: message, Disposition: disposition,
			Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
		}
	}
	return &fakeFindingSource{
		workspaces: []*store.Workspace{ws},
		repos:      map[store.ID][]*store.Repository{"w1": {repo}},
		snaps:      map[store.ID][]*store.Snapshot{"r1": {snapIn, snapOut}},
		runs:       map[store.ID][]*store.Run{"s1": {runIn}, "s2": {runOut}},
		findings: map[store.ID][]*store.Finding{
			"run1": {
				finding("f1", "run1", "error", "correctness", "", "open untriaged finding"),
				finding("f2", "run1", "warning", "style", store.DispositionDismissed, "dismissed finding"),
			},
			"run2": {
				finding("f3", "run2", "info", "docs", store.DispositionResolved, "resolved finding"),
				finding("f4", "run2", "warning", "security", store.DispositionAccepted, "accepted finding"),
				finding("f5", "run2", "error", "correctness", store.DispositionOpen, strings.Repeat("x", 400)),
			},
		},
	}
}

func TestCollectOpenFindings(t *testing.T) {
	src := newFakeFindingSource()
	ctx := context.Background()

	// Only heads in range are read; dismissed and resolved are excluded.
	notes, truncated, err := CollectOpenFindings(ctx, src, map[string]bool{"aaaa": true})
	if err != nil {
		t.Fatalf("CollectOpenFindings: %v", err)
	}
	if truncated {
		t.Fatalf("unexpected truncation")
	}
	if len(notes) != 1 || notes[0].ID != "f1" {
		t.Fatalf("notes = %+v, want only f1", notes)
	}
	if notes[0].Repository != "octo/repo" || notes[0].SnapshotHead != "aaaa" || notes[0].RunID != "run1" || notes[0].Path != "a.go" {
		t.Fatalf("note fields = %+v", notes[0])
	}

	// Both heads in range: untriaged, open and accepted count; dismissed and
	// resolved do not. Sorted by severity then category then id.
	notes, _, err = CollectOpenFindings(ctx, src, map[string]bool{"aaaa": true, "bbbb": true})
	if err != nil {
		t.Fatalf("CollectOpenFindings: %v", err)
	}
	if len(notes) != 3 {
		t.Fatalf("notes = %+v, want 3 (f1, f4, f5)", notes)
	}
	wantIDs := []string{"f1", "f5", "f4"}
	for i, want := range wantIDs {
		if notes[i].ID != want {
			t.Fatalf("notes[%d].ID = %q, want %q (order %+v)", i, notes[i].ID, want, notes)
		}
	}
	// Messages are truncated and bounded.
	for _, n := range notes {
		if len([]rune(n.Message)) > maxMessageRunes+3 {
			t.Fatalf("message not truncated: %d runes", len([]rune(n.Message)))
		}
	}
	if !strings.HasSuffix(notes[1].Message, "...") {
		t.Fatalf("long message must end with ellipsis: %q", notes[1].Message)
	}
}

func TestCollectOpenFindingsBound(t *testing.T) {
	src := newFakeFindingSource()
	var many []*store.Finding
	for i := 0; i < maxOpenFindings+50; i++ {
		many = append(many, &store.Finding{
			ID: store.ID(fmt.Sprintf("f%04d", i)), RunID: "run1",
			Severity: review.SeverityWarning, Category: "c", Message: "m",
			Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
		})
	}
	src.findings["run1"] = many
	notes, truncated, err := CollectOpenFindings(context.Background(), src, map[string]bool{"aaaa": true})
	if err != nil {
		t.Fatalf("CollectOpenFindings: %v", err)
	}
	if !truncated {
		t.Fatalf("expected truncation at %d findings", maxOpenFindings)
	}
	if len(notes) != maxOpenFindings {
		t.Fatalf("len(notes) = %d, want %d", len(notes), maxOpenFindings)
	}
}

func TestRenderNotesFormats(t *testing.T) {
	dir, _ := buildReleaseFixture(t)
	notes, err := BuildReleaseNotes(Git{Dir: dir}, dir, "v0.1.0", "v0.2.0")
	if err != nil {
		t.Fatalf("BuildReleaseNotes: %v", err)
	}
	notes.OpenFindings = OpenFindings{
		Included: false, Reason: "no --dsn provided", Findings: []FindingNote{},
	}
	text := RenderNotesText(notes)
	for _, want := range []string{"release notes: v0.1.0", "changes:", "features:", "migrations:", "open findings:", "not included: no --dsn provided"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text output missing %q:\n%s", want, text)
		}
	}
	md := RenderNotesMarkdown(notes)
	for _, want := range []string{"# Release notes: v0.1.0 to v0.2.0", "## Changes", "### features", "## Migrations", "## Open findings", "Not included: no --dsn provided"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown output missing %q:\n%s", want, md)
		}
	}
}
