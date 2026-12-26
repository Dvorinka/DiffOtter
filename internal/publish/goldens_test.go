package publish

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const goldenHeroBase = "https://static.diffotter.example/review"

func partialInput(t *testing.T) ReviewBodyInput {
	t.Helper()
	in := testInput(t)
	in.Findings = nil
	in.Run.Verdict = review.VerdictClean
	// Drop the test file so the 4 remaining files carry a real test gap.
	parts := strings.Split(string(testPatch(t)), "diff --git ")
	var kept []string
	for _, part := range parts {
		if part == "" || strings.Contains(part, "token_test.go") {
			continue
		}
		kept = append(kept, "diff --git "+part)
	}
	in.Snapshot.Patch = []byte(strings.Join(kept, ""))
	in.Run.Coverage = &review.Coverage{
		FilesSeen: 4, FilesAnalyzed: 2,
		Skipped: []review.SkippedFile{
			{Path: "assets/logo.png", Reason: "binary file"},
			{Path: "docs/old.md", Reason: "deleted file"},
		},
	}
	in.Run.MergeRisk = &review.MergeRisk{
		Level: 2, LevelName: "Low", Score: 2,
		Reasons: []string{"2 code files changed with 0 test files in this snapshot."},
	}
	return in
}

func largeInput(t *testing.T) ReviewBodyInput {
	t.Helper()
	in := testInput(t)
	in.Repo = &store.Repository{ID: "repo_large", Owner: "acme", Name: "platform", FullName: "acme/platform"}
	in.Snapshot.PullRequestNumber = 86
	in.Snapshot.Head = "9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6"
	in.Run.Verdict = review.VerdictNeedsAttention
	in.Run.MergeRisk = &review.MergeRisk{
		Level: 5, LevelName: "Critical", Score: 14,
		Reasons: []string{
			"6 error findings",
			"6 warning findings",
			"5 sensitive paths touched",
			"1 database/SQL file",
		},
	}
	in.Run.PreMergeChecks = []review.PreMergeCheckResult{
		{ID: "tests", Title: "Tests updated", Kind: "tests_updated", Mode: "warning", Status: "pass", Detail: "2 test file(s) changed"},
		{ID: "issue", Title: "Linked issue", Kind: "linked_issue", Mode: "error", Status: "error", Detail: "No linked issue found"},
		{ID: "title", Title: "PR title requirements", Kind: "pr_title", Mode: "warning", Status: "skipped", Detail: "No pull request metadata is available for this local run"},
	}
	var patchLines []string
	files := make([]string, 0, 24)
	for i := 0; i < 20; i++ {
		p := fmt.Sprintf("internal/%s/service%02d.go", []string{"runtime", "api", "auth", "store"}[i%4], i)
		files = append(files, p)
		patchLines = append(patchLines,
			"diff --git a/"+p+" b/"+p,
			"--- a/"+p,
			"+++ b/"+p,
			"@@ -10,2 +10,3 @@",
			" package service",
			"+// bounded change "+fmt.Sprintf("%02d", i),
			" var ready = true",
		)
	}
	for i := 0; i < 2; i++ {
		p := fmt.Sprintf("internal/runtime/service%02d_test.go", i)
		files = append(files, p)
		patchLines = append(patchLines,
			"diff --git a/"+p+" b/"+p,
			"--- a/"+p,
			"+++ b/"+p,
			"@@ -1,1 +1,2 @@",
			" package runtime",
			"+func TestServiceChange() {}",
		)
	}
	migration := "internal/store/migrations/0042_review_scope.sql"
	files = append(files, migration)
	patchLines = append(patchLines,
		"diff --git a/"+migration+" b/"+migration,
		"--- /dev/null",
		"+++ b/"+migration,
		"@@ -0,0 +1,1 @@",
		"+ALTER TABLE review_scope ADD COLUMN checked BOOLEAN;",
	)
	docs := "docs/review-presentation.md"
	files = append(files, docs)
	patchLines = append(patchLines,
		"diff --git a/"+docs+" b/"+docs,
		"--- /dev/null",
		"+++ b/"+docs,
		"@@ -0,0 +1,2 @@",
		"+# Review presentation",
		"+Synthetic documentation change.",
	)
	patchLines = append(patchLines, "")
	in.Snapshot.Patch = []byte(strings.Join(patchLines, "\n"))
	in.Run.Coverage = &review.Coverage{FilesSeen: len(files), FilesAnalyzed: len(files)}
	var findings []*store.Finding
	for i := 0; i < 12; i++ {
		sev := review.SeverityWarning
		if i < 6 {
			sev = review.SeverityError
		}
		path := files[i%20]
		cat := []string{"security", "correctness", "reliability"}[i%3]
		msg := fmt.Sprintf("Synthetic finding %d: verify error handling before merging.", i+1)
		finding := &store.Finding{
			ID: store.ID(fmt.Sprintf("f_large_%d", i+1)), RunID: "run_1", Severity: sev, Category: cat,
			Message: msg, Disposition: store.DispositionOpen,
			Evidence: []review.Evidence{{Path: path, Side: review.SideNew, StartLine: 11, EndLine: 11}},
		}
		if i == 0 {
			finding.Suggestions = []review.Suggestion{{
				Title: "Guard the index", Summary: "Check the index before reading the service state.",
				Path: path, Side: review.SideNew, StartLine: 11, EndLine: 11,
				Diff: "--- a/" + path + "\n+++ b/" + path + "\n@@ -10,2 +10,3 @@\n package service\n+if idx < len(items) {\n var ready = true\n",
			}}
		}
		findings = append(findings, finding)
	}
	in.Findings = findings
	return in
}

func goldenScenarios(t *testing.T) []struct {
	name string
	in   ReviewBodyInput
} {
	t.Helper()
	return []struct {
		name string
		in   ReviewBodyInput
	}{
		{"clean", cleanInput(t)},
		{"actionable", testInput(t)},
		{"partial", partialInput(t)},
		{"large", largeInput(t)},
	}
}

func TestReviewBodyGoldens(t *testing.T) {
	dir := filepath.Join("testdata", "goldens")
	update := os.Getenv("UPDATE_GOLDEN") == "1"
	for _, sc := range goldenScenarios(t) {
		body, comments := BuildReviewBody(sc.in)
		if comments == nil {
			comments = []forge.PullReviewComment{}
		}
		checkGoldenFile(t, filepath.Join(dir, sc.name+".md"), []byte(body), update)
		commentJSON, err := json.MarshalIndent(comments, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		commentJSON = append(commentJSON, '\n')
		checkGoldenFile(t, filepath.Join(dir, sc.name+".comments.json"), commentJSON, update)

		withImage := sc.in
		withImage.Output = &policy.OutputPolicy{Appearance: &policy.OutputAppearance{HeroImageBaseURL: goldenHeroBase}}
		imageBody, imageComments := BuildReviewBody(withImage)
		if len(imageComments) != len(comments) {
			t.Fatalf("%s image-on comment count changed", sc.name)
		}
		for i := range comments {
			if imageComments[i] != comments[i] {
				t.Fatalf("%s image-on inline comment %d changed", sc.name, i)
			}
		}
		if got := removeHeroImages(imageBody); got != body {
			t.Fatalf("%s image-off fallback must match text-only body", sc.name)
		}
		if sc.name == "partial" {
			for _, bad := range []string{"verdict clean", "verdict `clean`"} {
				if strings.Contains(body, bad) {
					t.Fatalf("partial golden shows unqualified clean verdict %q", bad)
				}
			}
		}
		if !strings.HasPrefix(imageBody, `<img src="`+goldenHeroBase+`/review-hero-light.png#gh-light-mode-only"`) {
			t.Fatalf("%s missing light hero asset URL", sc.name)
		}
		checkGoldenFile(t, filepath.Join(dir, sc.name+".image-on.md"), []byte(imageBody), update)
	}
}

func checkGoldenFile(t *testing.T, path string, got []byte, update bool) {
	t.Helper()
	if update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (run UPDATE_GOLDEN=1 to regenerate)", path, err)
	}
	if string(want) != string(got) {
		t.Errorf("golden %s differs from renderer output\n--- want ---\n%s\n--- got ---\n%s", path, want, got)
	}
}

func TestLargeCaseWorstFirstDrilldownEvidence(t *testing.T) {
	in := largeInput(t)
	body, comments := BuildReviewBody(in)
	if len(body) > maxBodyBytes {
		t.Fatalf("large body = %d bytes, exceeds %d", len(body), maxBodyBytes)
	}
	// Errors sort before warnings; the first six detailed entries are errors.
	firstError := strings.Index(body, "### 1. Error in")
	lastError := strings.Index(body, "### 6. Error in")
	firstWarning := strings.Index(body, "### 7. Warning in")
	if firstError < 0 || lastError < 0 || firstWarning < 0 || firstError >= lastError || lastError >= firstWarning {
		t.Fatalf("findings are not worst-first: error=%d lastError=%d warning=%d", firstError, lastError, firstWarning)
	}
	if !strings.Contains(body, "<summary>More findings (4)</summary>") {
		t.Fatalf("large finding drilldown missing")
	}
	if !strings.Contains(body, "**Warning in correctness (`f_large_11`):**") || !strings.Contains(body, "[open line](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/") {
		t.Fatalf("compact remainder row missing preserved ID/anchor/link")
	}
	if !strings.Contains(body, "| Runtime and core | 15 files, +15 | 9 findings, 5 sensitive paths |") {
		t.Fatalf("large change map summary missing")
	}
	if !strings.Contains(body, "<summary>Files and review scope (24 files, grouped by responsibility)</summary>") {
		t.Fatalf("large file drilldown missing")
	}
	if len(comments) != 12 {
		t.Fatalf("large inline comments = %d, want 12", len(comments))
	}
	for i, cm := range comments {
		want := "**Error in "
		if i >= 6 {
			want = "**Warning in "
		}
		if !strings.HasPrefix(cm.Body, want) {
			t.Errorf("comment %d not worst-first: %q", i, cm.Body[:min(40, len(cm.Body))])
		}
	}
	top := body
	if idx := strings.Index(top, "<details>"); idx >= 0 {
		top = top[:idx]
	}
	if len(top) > 2600 {
		t.Errorf("large top screen = %d bytes, want scannable <= 2600", len(top))
	}
	if strings.Count(body, "## Findings") != 1 || strings.Count(body, "Use `/diffotter explain <id>`") != 1 {
		t.Errorf("shared findings intro should appear once")
	}
}
