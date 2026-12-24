package impact

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// newFixtureRepo creates a temporary Git repository with a deterministic
// author configuration for impact tests.
func newFixtureRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git is required for impact tests: %v", err)
	}
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.name", "DiffOtter Test")
	runGit(t, dir, "config", "user.email", "diffotter@example.invalid")
	runGit(t, dir, "config", "commit.gpgsign", "false")
	runGit(t, dir, "config", "core.autocrlf", "false")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func writeFixtureFile(t *testing.T, dir, rel, data string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitFixture(t *testing.T, dir, message string) {
	t.Helper()
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", message)
}

// commitFixtureAt commits with fixed author and committer dates so test
// ordering by timestamp is deterministic.
func commitFixtureAt(t *testing.T, dir, message, date string) {
	t.Helper()
	runGit(t, dir, "add", "-A")
	cmd := exec.Command("git", "commit", "-q", "-m", message)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_AUTHOR_DATE="+date,
		"GIT_COMMITTER_DATE="+date,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, out)
	}
}

const fixtureGoMod = "module example.com/fixture\n\ngo 1.21\n"

const fixtureOpenAPIBase = `openapi: 3.0.3
info:
  title: Fixture API
  version: 1.0.0
paths:
  /v1/x:
    get:
      summary: Operation X
      responses:
        '200':
          description: ok
  /v1/y:
    get:
      summary: Operation Y
      responses:
        '200':
          description: ok
`

const fixtureOpenAPIHead = `openapi: 3.0.3
info:
  title: Fixture API
  version: 1.0.0
paths:
  /v1/x:
    get:
      summary: Operation X renamed
      responses:
        '200':
          description: ok
  /v1/z:
    get:
      summary: Operation Z
      responses:
        '200':
          description: ok
`

// buildMainFixture creates the base..head fixture used by several tests:
// Go package modified and added with dependents, OpenAPI operations added,
// removed and changed, one migration added, and unsupported files changed.
func buildMainFixture(t *testing.T) (dir, baseRef string) {
	t.Helper()
	dir = newFixtureRepo(t)
	writeFixtureFile(t, dir, "go.mod", fixtureGoMod)
	writeFixtureFile(t, dir, "pkg/a/a.go", "package a\n\nfunc A() int { return 1 }\n")
	writeFixtureFile(t, dir, "pkg/b/b.go", "package b\n\nimport \"example.com/fixture/pkg/a\"\n\nfunc B() int { return a.A() }\n")
	writeFixtureFile(t, dir, "pkg/d/d.go", "package d\n\nimport \"example.com/fixture/pkg/b\"\n\nfunc D() int { return b.B() }\n")
	writeFixtureFile(t, dir, "api/openapi.yaml", fixtureOpenAPIBase)
	writeFixtureFile(t, dir, "internal/store/migrations/0001_init.sql", "-- +goose Up\nCREATE TABLE t1 (id int);\n-- +goose Down\nDROP TABLE t1;\n")
	writeFixtureFile(t, dir, "internal/store/migrations/0002_second.sql", "-- +goose Up\nCREATE TABLE t2 (id int);\n-- +goose Down\nDROP TABLE t2;\n")
	writeFixtureFile(t, dir, "docs/readme.md", "# Fixture\n")
	writeFixtureFile(t, dir, "web/app.ts", "export const x = 1;\n")
	commitFixture(t, dir, "feat: base commit")
	runGit(t, dir, "tag", "fixture-base")

	writeFixtureFile(t, dir, "pkg/a/a.go", "package a\n\nfunc A() int { return 2 }\n")
	writeFixtureFile(t, dir, "pkg/c/c.go", "package c\n\nimport \"example.com/fixture/pkg/a\"\n\nfunc C() int { return a.A() }\n")
	writeFixtureFile(t, dir, "api/openapi.yaml", fixtureOpenAPIHead)
	writeFixtureFile(t, dir, "internal/store/migrations/0003_third.sql", "-- +goose Up\nCREATE TABLE t3 (id int);\n-- +goose Down\nDROP TABLE t3;\n")
	writeFixtureFile(t, dir, "docs/readme.md", "# Fixture\n\nMore docs.\n")
	writeFixtureFile(t, dir, "web/app.ts", "export const x = 2;\n")
	writeFixtureFile(t, dir, "web/style.css", "body { color: black; }\n")
	commitFixture(t, dir, "feat: head commit")
	return dir, "fixture-base"
}

func findPackage(changed []GoPackageChange, importPath string) *GoPackageChange {
	for i := range changed {
		if changed[i].ImportPath == importPath {
			return &changed[i]
		}
	}
	return nil
}

func hasDependent(deps []Dependent, importPath string, direct bool, graphRef string) bool {
	for _, d := range deps {
		if d.ImportPath == importPath && d.Direct == direct && d.GraphRef == graphRef {
			return true
		}
	}
	return false
}

func hasOperation(ops []Operation, method, path string) bool {
	for _, op := range ops {
		if op.Method == method && op.Path == path {
			return true
		}
	}
	return false
}

func TestAnalyzeMainFixture(t *testing.T) {
	dir, baseRef := buildMainFixture(t)
	report, err := Analyze(Options{Repo: dir, Base: baseRef, Head: "HEAD"})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if report.SchemaVersion != SchemaVersion {
		t.Fatalf("schemaVersion = %d, want %d", report.SchemaVersion, SchemaVersion)
	}

	gp := report.GoPackages
	if gp.Status != "ok" {
		t.Fatalf("goPackages.status = %q (reason %q), want ok", gp.Status, gp.Reason)
	}
	a := findPackage(gp.Changed, "example.com/fixture/pkg/a")
	if a == nil || a.Status != "modified" || a.GraphRef != "head" {
		t.Fatalf("pkg/a = %+v, want modified at head", a)
	}
	c := findPackage(gp.Changed, "example.com/fixture/pkg/c")
	if c == nil || c.Status != "added" || c.GraphRef != "head" {
		t.Fatalf("pkg/c = %+v, want added at head", c)
	}
	if findPackage(gp.Changed, "example.com/fixture/pkg/b") != nil {
		t.Fatalf("pkg/b must not be listed as changed")
	}
	if !hasDependent(gp.Dependents, "example.com/fixture/pkg/b", true, "head") {
		t.Fatalf("dependents missing direct pkg/b: %+v", gp.Dependents)
	}
	if !hasDependent(gp.Dependents, "example.com/fixture/pkg/d", false, "head") {
		t.Fatalf("dependents missing transitive pkg/d: %+v", gp.Dependents)
	}
	if hasDependent(gp.Dependents, "example.com/fixture/pkg/c", true, "head") {
		t.Fatalf("changed package pkg/c must not appear as its own dependent")
	}
	if len(gp.Unresolved) != 0 {
		t.Fatalf("unexpected unresolved: %+v", gp.Unresolved)
	}

	api := report.APIOperations
	if api.Status != "ok" {
		t.Fatalf("apiOperations.status = %q (reason %q), want ok", api.Status, api.Reason)
	}
	if !hasOperation(api.Added, "get", "/v1/z") {
		t.Fatalf("added operations = %+v, want get /v1/z", api.Added)
	}
	if !hasOperation(api.Removed, "get", "/v1/y") {
		t.Fatalf("removed operations = %+v, want get /v1/y", api.Removed)
	}
	if !hasOperation(api.Changed, "get", "/v1/x") {
		t.Fatalf("changed operations = %+v, want get /v1/x", api.Changed)
	}

	m := report.Migrations
	if len(m.Changed) != 1 || m.Changed[0].Name != "0003_third.sql" || m.Changed[0].Status != "added" || m.Changed[0].Order != 3 {
		t.Fatalf("migration changes = %+v, want 0003_third.sql added order 3", m.Changed)
	}
	if !m.SequenceOK || len(m.Gaps) != 0 || len(m.Duplicates) != 0 {
		t.Fatalf("migration sequence = ok=%v gaps=%v duplicates=%v, want ok", m.SequenceOK, m.Gaps, m.Duplicates)
	}

	wantGroups := map[string][]string{
		".md":  {"docs/readme.md"},
		".ts":  {"web/app.ts"},
		".css": {"web/style.css"},
	}
	if len(report.NotAnalysed) != len(wantGroups) {
		t.Fatalf("notAnalysed = %+v, want %d groups", report.NotAnalysed, len(wantGroups))
	}
	for _, g := range report.NotAnalysed {
		want, ok := wantGroups[g.Extension]
		if !ok {
			t.Fatalf("unexpected notAnalysed group %q", g.Extension)
		}
		if g.Count != len(want) || strings.Join(g.Paths, ",") != strings.Join(want, ",") {
			t.Fatalf("notAnalysed group %q = %+v, want paths %v", g.Extension, g, want)
		}
	}

	// Determinism: repeated analysis is deeply equal and renders identically.
	again, err := Analyze(Options{Repo: dir, Base: baseRef, Head: "HEAD"})
	if err != nil {
		t.Fatalf("Analyze second run: %v", err)
	}
	if RenderText(report) != RenderText(again) {
		t.Fatalf("text output differs between runs")
	}
}

func TestAnalyzeDeletedPackageAndSequenceGap(t *testing.T) {
	dir := newFixtureRepo(t)
	writeFixtureFile(t, dir, "go.mod", fixtureGoMod)
	writeFixtureFile(t, dir, "pkg/a/a.go", "package a\n\nfunc A() int { return 1 }\n")
	writeFixtureFile(t, dir, "pkg/b/b.go", "package b\n\nimport \"example.com/fixture/pkg/a\"\n\nfunc B() int { return a.A() }\n")
	writeFixtureFile(t, dir, "pkg/c/c.go", "package c\n\nimport \"example.com/fixture/pkg/b\"\n\nfunc C() int { return b.B() }\n")
	writeFixtureFile(t, dir, "testdata/skip.go", "package skip\n\nfunc S() int { return 0 }\n")
	writeFixtureFile(t, dir, "internal/store/migrations/0001_init.sql", "-- +goose Up\nSELECT 1;\n-- +goose Down\nSELECT 1;\n")
	writeFixtureFile(t, dir, "internal/store/migrations/0002_second.sql", "-- +goose Up\nSELECT 1;\n-- +goose Down\nSELECT 1;\n")
	commitFixture(t, dir, "feat: base commit")
	runGit(t, dir, "tag", "fixture-base")

	runGit(t, dir, "rm", "-q", "pkg/b/b.go")
	writeFixtureFile(t, dir, "internal/store/migrations/0005_fifth.sql", "-- +goose Up\nSELECT 1;\n-- +goose Down\nSELECT 1;\n")
	writeFixtureFile(t, dir, "testdata/skip.go", "package skip\n\nfunc S() int { return 1 }\n")
	commitFixture(t, dir, "fix: remove pkg b")

	report, err := Analyze(Options{Repo: dir, Base: "fixture-base", Head: "HEAD"})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	gp := report.GoPackages
	if gp.Status != "ok" {
		t.Fatalf("goPackages.status = %q (reason %q), want ok", gp.Status, gp.Reason)
	}
	b := findPackage(gp.Changed, "example.com/fixture/pkg/b")
	if b == nil || b.Status != "deleted" || b.GraphRef != "base" {
		t.Fatalf("pkg/b = %+v, want deleted resolved from base graph", b)
	}
	if !hasDependent(gp.Dependents, "example.com/fixture/pkg/c", true, "base") {
		t.Fatalf("dependents missing direct pkg/c from base graph: %+v", gp.Dependents)
	}
	// testdata is not listed by go list ./... and must be reported unresolved.
	foundUnresolved := false
	for _, u := range gp.Unresolved {
		if u.Path == "testdata/skip.go" {
			foundUnresolved = true
		}
	}
	if !foundUnresolved {
		t.Fatalf("testdata/skip.go must be reported unresolved: %+v", gp.Unresolved)
	}

	m := report.Migrations
	if m.SequenceOK {
		t.Fatalf("sequence must not be ok with a gap")
	}
	if len(m.Gaps) != 2 || m.Gaps[0] != 3 || m.Gaps[1] != 4 {
		t.Fatalf("gaps = %v, want [3 4]", m.Gaps)
	}
	if len(m.Changed) != 1 || m.Changed[0].Name != "0005_fifth.sql" || m.Changed[0].Order != 5 {
		t.Fatalf("migration changes = %+v, want 0005_fifth.sql order 5", m.Changed)
	}
}

func TestAnalyzeOpenAPIStates(t *testing.T) {
	t.Run("missing at head", func(t *testing.T) {
		dir := newFixtureRepo(t)
		writeFixtureFile(t, dir, "api/openapi.yaml", fixtureOpenAPIBase)
		writeFixtureFile(t, dir, "docs/a.md", "a\n")
		commitFixture(t, dir, "feat: base")
		runGit(t, dir, "tag", "fixture-base")
		runGit(t, dir, "rm", "-q", "api/openapi.yaml")
		commitFixture(t, dir, "fix: remove openapi")
		report, err := Analyze(Options{Repo: dir, Base: "fixture-base", Head: "HEAD"})
		if err != nil {
			t.Fatalf("Analyze: %v", err)
		}
		if report.APIOperations.Status != "missing_at_head" {
			t.Fatalf("status = %q, want missing_at_head", report.APIOperations.Status)
		}
		if report.APIOperations.Reason == "" {
			t.Fatalf("missing_at_head must carry an explicit reason")
		}
	})

	t.Run("missing at base", func(t *testing.T) {
		dir := newFixtureRepo(t)
		writeFixtureFile(t, dir, "docs/a.md", "a\n")
		commitFixture(t, dir, "feat: base")
		runGit(t, dir, "tag", "fixture-base")
		writeFixtureFile(t, dir, "api/openapi.yaml", fixtureOpenAPIBase)
		commitFixture(t, dir, "feat: add openapi")
		report, err := Analyze(Options{Repo: dir, Base: "fixture-base", Head: "HEAD"})
		if err != nil {
			t.Fatalf("Analyze: %v", err)
		}
		if report.APIOperations.Status != "missing_at_base" {
			t.Fatalf("status = %q, want missing_at_base", report.APIOperations.Status)
		}
	})

	t.Run("unparseable at head", func(t *testing.T) {
		dir := newFixtureRepo(t)
		writeFixtureFile(t, dir, "api/openapi.yaml", fixtureOpenAPIBase)
		commitFixture(t, dir, "feat: base")
		runGit(t, dir, "tag", "fixture-base")
		writeFixtureFile(t, dir, "api/openapi.yaml", "this is not: [valid\n")
		commitFixture(t, dir, "fix: break openapi")
		report, err := Analyze(Options{Repo: dir, Base: "fixture-base", Head: "HEAD"})
		if err != nil {
			t.Fatalf("Analyze: %v", err)
		}
		if report.APIOperations.Status != "unparseable_at_head" {
			t.Fatalf("status = %q, want unparseable_at_head", report.APIOperations.Status)
		}
	})

	t.Run("not changed", func(t *testing.T) {
		dir := newFixtureRepo(t)
		writeFixtureFile(t, dir, "api/openapi.yaml", fixtureOpenAPIBase)
		writeFixtureFile(t, dir, "docs/a.md", "a\n")
		commitFixture(t, dir, "feat: base")
		runGit(t, dir, "tag", "fixture-base")
		writeFixtureFile(t, dir, "docs/a.md", "b\n")
		commitFixture(t, dir, "docs: change docs only")
		report, err := Analyze(Options{Repo: dir, Base: "fixture-base", Head: "HEAD"})
		if err != nil {
			t.Fatalf("Analyze: %v", err)
		}
		if report.APIOperations.Status != "not_changed" {
			t.Fatalf("status = %q, want not_changed", report.APIOperations.Status)
		}
		if report.GoPackages.Status != "no_go_files_changed" {
			t.Fatalf("goPackages.status = %q, want no_go_files_changed", report.GoPackages.Status)
		}
	})
}

func TestAnalyzeInvalidInput(t *testing.T) {
	dir, baseRef := buildMainFixture(t)
	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"empty base", Options{Repo: dir, Base: ""}},
		{"dash ref", Options{Repo: dir, Base: "--help"}},
		{"unknown ref", Options{Repo: dir, Base: "refs/does-not-exist"}},
		{"unknown head", Options{Repo: dir, Base: baseRef, Head: "refs/does-not-exist"}},
		{"not a repo", Options{Repo: t.TempDir(), Base: "HEAD"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Analyze(tc.opts); err == nil {
				t.Fatalf("Analyze(%+v) succeeded, want error", tc.opts)
			} else if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("Analyze(%+v) error = %v, want ErrInvalidInput", tc.opts, err)
			}
		})
	}
}

func TestAnalyzeRenameAcrossDomains(t *testing.T) {
	dir := newFixtureRepo(t)
	writeFixtureFile(t, dir, "go.mod", fixtureGoMod)
	writeFixtureFile(t, dir, "pkg/a/a.go", "package a\n\nfunc A() int { return 1 }\n")
	writeFixtureFile(t, dir, "notes.txt", "hello\n")
	commitFixture(t, dir, "feat: base")
	runGit(t, dir, "tag", "fixture-base")
	runGit(t, dir, "mv", "pkg/a/a.go", "pkg/a/a.md")
	commitFixture(t, dir, "fix: rename go to markdown")

	report, err := Analyze(Options{Repo: dir, Base: "fixture-base", Head: "HEAD"})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	// The renamed-away Go file counts as a deletion in its package, and the
	// Markdown file is reported as not analysed.
	a := findPackage(report.GoPackages.Changed, "example.com/fixture/pkg/a")
	if a == nil {
		t.Fatalf("pkg/a must appear as changed after the rename: %+v", report.GoPackages.Changed)
	}
	foundDeleted := false
	for _, f := range a.Files {
		if f.Status == "deleted" && f.Path == "pkg/a/a.go" {
			foundDeleted = true
		}
	}
	if !foundDeleted {
		t.Fatalf("pkg/a files = %+v, want a deleted pkg/a/a.go entry", a.Files)
	}
	foundMD := false
	for _, g := range report.NotAnalysed {
		if g.Extension == ".md" {
			foundMD = true
		}
	}
	if !foundMD {
		t.Fatalf("renamed Markdown file must be reported not analysed: %+v", report.NotAnalysed)
	}
}
