package verify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSuggestGoRepo(t *testing.T) {
	dir := newTestRepo(t)
	// Add Go module files.
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := Suggest(SuggestOptions{Repo: dir})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if report.SchemaVersion != 1 {
		t.Fatalf("schemaVersion = %d", report.SchemaVersion)
	}
	found := false
	for _, s := range report.Suggestions {
		if s.ID == "go-test" {
			found = true
			if s.Executable != "go" {
				t.Fatalf("go-test executable = %q", s.Executable)
			}
		}
	}
	if !found {
		t.Fatal("go-test suggestion not found")
	}
	// Allowlist should include go.
	foundGo := false
	for _, exe := range report.AllowedExecutables {
		if exe == "go" {
			foundGo = true
		}
	}
	if !foundGo {
		t.Fatal("go not in allowedExecutables")
	}
}

func TestSuggestJustfile(t *testing.T) {
	dir := newTestRepo(t)
	justfile := "check:\n    go test ./...\n\nbuild:\n    go build ./...\n"
	if err := os.WriteFile(filepath.Join(dir, "justfile"), []byte(justfile), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := Suggest(SuggestOptions{Repo: dir})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	found := false
	for _, s := range report.Suggestions {
		if strings.HasPrefix(s.ID, "just-") {
			found = true
		}
	}
	if !found {
		t.Fatal("no just recipe suggestions found")
	}
}

func TestSuggestMakefile(t *testing.T) {
	dir := newTestRepo(t)
	makefile := "test:\n\tgo test ./...\n\nlint:\n\tgolangci-lint run\n"
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte(makefile), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := Suggest(SuggestOptions{Repo: dir})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	found := false
	for _, s := range report.Suggestions {
		if strings.HasPrefix(s.ID, "make-") {
			found = true
		}
	}
	if !found {
		t.Fatal("no make target suggestions found")
	}
}

func TestSuggestPackageJSON(t *testing.T) {
	dir := newTestRepo(t)
	pkg := `{"name": "test", "scripts": {"test": "jest", "build": "tsc", "lint": "eslint ."}}`
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(pkg), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := Suggest(SuggestOptions{Repo: dir})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	found := false
	for _, s := range report.Suggestions {
		if strings.HasPrefix(s.ID, "npm-") {
			found = true
		}
	}
	if !found {
		t.Fatal("no npm script suggestions found")
	}
}

func TestSuggestQAScripts(t *testing.T) {
	dir := newTestRepo(t)
	scriptDir := filepath.Join(dir, "web", "scripts")
	if err := os.MkdirAll(scriptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scriptDir, "qa_local_mode.sh"), []byte("#!/bin/bash\necho qa\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	report, err := Suggest(SuggestOptions{Repo: dir})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	found := false
	for _, s := range report.Suggestions {
		if s.ID == "qa-local" {
			found = true
		}
	}
	if !found {
		t.Fatal("qa-local suggestion not found")
	}
}

func TestSuggestDeterministic(t *testing.T) {
	dir := newTestRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r1, err := Suggest(SuggestOptions{Repo: dir})
	if err != nil {
		t.Fatalf("Suggest 1: %v", err)
	}
	r2, err := Suggest(SuggestOptions{Repo: dir})
	if err != nil {
		t.Fatalf("Suggest 2: %v", err)
	}
	if len(r1.Suggestions) != len(r2.Suggestions) {
		t.Fatal("suggestion count differs between runs")
	}
	for i := range r1.Suggestions {
		if r1.Suggestions[i].ID != r2.Suggestions[i].ID {
			t.Fatalf("suggestion %d differs: %q vs %q", i, r1.Suggestions[i].ID, r2.Suggestions[i].ID)
		}
	}
}

func TestSuggestNotAGitRepo(t *testing.T) {
	dir := t.TempDir()
	if _, err := Suggest(SuggestOptions{Repo: dir}); err == nil {
		t.Fatal("expected error for non-git directory")
	}
}

func TestSuggestWithChangedFiles(t *testing.T) {
	dir := newTestRepo(t)
	report, err := Suggest(SuggestOptions{
		Repo:         dir,
		SnapshotID:   "snap-123",
		ChangedFiles: []string{"internal/foo/bar.go", "web/src/App.tsx", "README.md"},
	})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if report.SnapshotID != "snap-123" {
		t.Fatalf("snapshotId = %q", report.SnapshotID)
	}
	if len(report.ChangedFiles) != 3 {
		t.Fatalf("changedFiles = %d", len(report.ChangedFiles))
	}
	if len(report.Notes) == 0 {
		t.Fatal("expected notes about detected languages")
	}
}

func TestSuggestEmptyRepo(t *testing.T) {
	dir := newTestRepo(t)
	report, err := Suggest(SuggestOptions{Repo: dir})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(report.Suggestions) != 0 {
		t.Fatalf("expected no suggestions for empty repo, got %d", len(report.Suggestions))
	}
	text := RenderSuggestText(report)
	if !strings.Contains(text, "No scenario candidates") {
		t.Fatal("text output should mention no candidates")
	}
}

func TestSanitizeID(t *testing.T) {
	cases := []struct {
		input string
		valid bool
	}{
		{"go-test", true},
		{"Make Test", true},
		{"UPPER_case", true},
		{"123start", true},
		{"", true},
		{strings.Repeat("a", 100), true},
	}
	for _, tc := range cases {
		id := sanitizeID(tc.input)
		if !scenarioIDPattern.MatchString(id) {
			t.Fatalf("sanitizeID(%q) = %q does not match pattern", tc.input, id)
		}
	}
}
