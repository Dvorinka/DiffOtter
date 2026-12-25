package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/impact"
)

func TestImpactCommandInputValidation(t *testing.T) {
	dir := newTestRepo(t)
	writeFile(t, dir, "a.txt", "a\n")
	commitAll(t, dir, "feat: base")
	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{"help", []string{"impact", "--help"}, 0},
		{"help topic", []string{"help", "impact"}, 0},
		{"missing base", []string{"impact"}, 2},
		{"bad format", []string{"impact", "--base", "HEAD", "--format", "xml"}, 2},
		{"extra arg", []string{"impact", "--base", "HEAD", "extra"}, 2},
		{"dash ref", []string{"impact", "--base", "--help"}, 2},
		{"unknown ref", []string{"impact", "--base", "refs/does-not-exist", "--repo", dir}, 2},
		{"not a repo", []string{"impact", "--base", "HEAD", "--repo", t.TempDir()}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut strings.Builder
			if code := Run(tc.args, &out, &errOut); code != tc.want {
				t.Fatalf("Run(%v) exit = %d, want %d (stderr: %s)", tc.args, code, tc.want, errOut.String())
			}
		})
	}
}

// buildCLIImpactFixture creates a two-commit Go fixture with an OpenAPI
// change, a migration and an unsupported file.
func buildCLIImpactFixture(t *testing.T) string {
	t.Helper()
	dir := newTestRepo(t)
	writeFile(t, dir, "go.mod", "module example.com/clifixture\n\ngo 1.21\n")
	writeFile(t, dir, "pkg/a/a.go", "package a\n\nfunc A() int { return 1 }\n")
	writeFile(t, dir, "pkg/b/b.go", "package b\n\nimport \"example.com/clifixture/pkg/a\"\n\nfunc B() int { return a.A() }\n")
	writeFile(t, dir, "api/openapi.yaml", "openapi: 3.0.3\npaths:\n  /v1/x:\n    get:\n      summary: X\n")
	writeFile(t, dir, "internal/store/migrations/0001_init.sql", "-- +goose Up\nSELECT 1;\n-- +goose Down\nSELECT 1;\n")
	writeFile(t, dir, "notes.md", "# notes\n")
	commitAll(t, dir, "feat: base")
	git(t, dir, "tag", "cli-base")

	writeFile(t, dir, "pkg/a/a.go", "package a\n\nfunc A() int { return 2 }\n")
	writeFile(t, dir, "api/openapi.yaml", "openapi: 3.0.3\npaths:\n  /v1/x:\n    get:\n      summary: X2\n  /v1/y:\n    get:\n      summary: Y\n")
	writeFile(t, dir, "internal/store/migrations/0002_second.sql", "-- +goose Up\nSELECT 1;\n-- +goose Down\nSELECT 1;\n")
	writeFile(t, dir, "notes.md", "# notes\n\nmore\n")
	commitAll(t, dir, "feat: head")
	return dir
}

func TestImpactCommandEndToEnd(t *testing.T) {
	dir := buildCLIImpactFixture(t)
	args := []string{"impact", "--base", "cli-base", "--head", "HEAD", "--repo", dir, "--format", "json"}
	var out1, errOut1 strings.Builder
	if code := Run(args, &out1, &errOut1); code != 0 {
		t.Fatalf("impact exit = %d, stderr: %s", code, errOut1.String())
	}
	var report impact.Report
	if err := json.Unmarshal([]byte(out1.String()), &report); err != nil {
		t.Fatalf("parse json: %v\n%s", err, out1.String())
	}
	if report.SchemaVersion != 1 {
		t.Fatalf("schemaVersion = %d", report.SchemaVersion)
	}
	if report.GoPackages.Status != "ok" {
		t.Fatalf("goPackages.status = %q (reason %q)", report.GoPackages.Status, report.GoPackages.Reason)
	}
	foundA := false
	for _, c := range report.GoPackages.Changed {
		if c.ImportPath == "example.com/clifixture/pkg/a" && c.Status == "modified" {
			foundA = true
		}
	}
	if !foundA {
		t.Fatalf("changed packages = %+v, want pkg/a modified", report.GoPackages.Changed)
	}
	foundDep := false
	for _, d := range report.GoPackages.Dependents {
		if d.ImportPath == "example.com/clifixture/pkg/b" && d.Direct {
			foundDep = true
		}
	}
	if !foundDep {
		t.Fatalf("dependents = %+v, want direct pkg/b", report.GoPackages.Dependents)
	}
	if report.APIOperations.Status != "ok" || len(report.APIOperations.Added) != 1 ||
		report.APIOperations.Added[0].Path != "/v1/y" || len(report.APIOperations.Changed) != 1 {
		t.Fatalf("apiOperations = %+v", report.APIOperations)
	}
	if len(report.Migrations.Changed) != 1 || report.Migrations.Changed[0].Name != "0002_second.sql" {
		t.Fatalf("migrations = %+v", report.Migrations)
	}
	foundMD := false
	for _, g := range report.NotAnalysed {
		if g.Extension == ".md" {
			foundMD = true
		}
	}
	if !foundMD {
		t.Fatalf("notAnalysed = %+v, want a .md group", report.NotAnalysed)
	}

	// Deterministic repeated output.
	var out2, errOut2 strings.Builder
	if code := Run(args, &out2, &errOut2); code != 0 {
		t.Fatalf("second impact exit = %d", code)
	}
	if out1.String() != out2.String() {
		t.Fatalf("json output differs between runs")
	}

	// Text format renders the same report.
	var out3, errOut3 strings.Builder
	if code := Run([]string{"impact", "--base", "cli-base", "--repo", dir}, &out3, &errOut3); code != 0 {
		t.Fatalf("text impact exit = %d, stderr: %s", code, errOut3.String())
	}
	for _, want := range []string{"go packages [ok]:", "api operations [ok]:", "migrations:", "not analysed:"} {
		if !strings.Contains(out3.String(), want) {
			t.Fatalf("text output missing %q:\n%s", want, out3.String())
		}
	}
}

func TestImpactCommandDefaultHeadAndRepo(t *testing.T) {
	dir := buildCLIImpactFixture(t)
	// Default --head is HEAD and default --repo is the working directory.
	code, out, errOut := runCLI(t, dir, "impact", "--base", "cli-base", "--format", "json")
	if code != 0 {
		t.Fatalf("impact exit = %d, stderr: %s", code, errOut)
	}
	var report impact.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("parse json: %v", err)
	}
	if report.Head.Ref != "HEAD" {
		t.Fatalf("head ref = %q, want HEAD", report.Head.Ref)
	}
}
