package recipes

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

// fixturePatch returns a parsed patch with a Go file that has trailing
// whitespace on an added line, an import line, and a function without a doc
// comment, plus a Python file and a test file.
func fixturePatch(t *testing.T) []patch.File {
	t.Helper()
	data := `diff --git a/app.go b/app.go
index 111..222 100644
--- a/app.go
+++ b/app.go
@@ -1,6 +1,10 @@
 package main
 
 import (
+	"fmt"
+	"os"
+)
+
+func handler() {
+	fmt.Println("hello")   
+	os.Exit(0)
+}
diff --git a/script.py b/script.py
index 333..444 100644
--- a/script.py
+++ b/script.py
@@ -1,3 +1,5 @@
+import requests
+
 def fetch():
     return requests.get(url)
diff --git a/app_test.go b/app_test.go
index 555..666 100644
--- a/app_test.go
+++ b/app_test.go
@@ -1,3 +1,5 @@
 package main
 
+import "testing"
+
 func TestExisting() {}
`
	parsed := patch.Parse([]byte(data))
	if len(parsed) != 3 {
		t.Fatalf("parsed %d files, want 3", len(parsed))
	}
	return parsed
}

func enabledPolicy(recipes ...string) *policy.FinishingTouchesPolicy {
	return &policy.FinishingTouchesPolicy{
		Enabled: true,
		Recipes: recipes,
	}
}

func TestGenerateDisabledPolicyReturnsNil(t *testing.T) {
	parsed := fixturePatch(t)
	in := Input{Parsed: parsed, Complete: true, Policy: nil}
	if got := Generate(in); got != nil {
		t.Fatalf("expected nil for nil policy, got %d recipes", len(got))
	}
	in.Policy = &policy.FinishingTouchesPolicy{Enabled: false}
	if got := Generate(in); got != nil {
		t.Fatalf("expected nil for disabled policy, got %d recipes", len(got))
	}
}

func TestGenerateDeterministic(t *testing.T) {
	parsed := fixturePatch(t)
	in := Input{
		Parsed:   parsed,
		Complete: true,
		HeadSHA:  "abcdef1234567890",
		BaseSHA:  "0987654321fedcba",
		Policy:   enabledPolicy(),
	}
	first := Generate(in)
	second := Generate(in)
	if len(first) != len(second) {
		t.Fatalf("determinism: got %d then %d recipes", len(first), len(second))
	}
	for i := range first {
		if first[i].ID != second[i].ID || first[i].Status != second[i].Status || first[i].Summary != second[i].Summary {
			t.Errorf("recipe %d differs between runs", i)
		}
	}
}

func TestGenerateAllRecipesPresent(t *testing.T) {
	parsed := fixturePatch(t)
	in := Input{Parsed: parsed, Complete: true, Policy: enabledPolicy()}
	got := Generate(in)
	if len(got) != 5 {
		t.Fatalf("expected 5 recipes, got %d", len(got))
	}
	names := make(map[string]bool)
	for _, r := range got {
		names[r.Name] = true
		if err := r.Validate(); err != nil {
			t.Errorf("recipe %s failed validation: %v", r.Name, err)
		}
	}
	for _, want := range policy.FinishingTouchRecipeNames {
		if !names[want] {
			t.Errorf("missing recipe %s", want)
		}
	}
}

func TestGenerateSubsetOfRecipes(t *testing.T) {
	parsed := fixturePatch(t)
	in := Input{
		Parsed:   parsed,
		Complete: true,
		Policy:   enabledPolicy(policy.RecipeFormatCleanup, policy.RecipeChangelogEntry),
	}
	got := Generate(in)
	if len(got) != 2 {
		t.Fatalf("expected 2 recipes, got %d", len(got))
	}
	for _, r := range got {
		if r.Name != policy.RecipeFormatCleanup && r.Name != policy.RecipeChangelogEntry {
			t.Errorf("unexpected recipe %s", r.Name)
		}
	}
}

func TestFormatCleanupAvailable(t *testing.T) {
	parsed := fixturePatch(t)
	in := Input{
		Parsed:   parsed,
		Complete: true,
		Policy:   enabledPolicy(policy.RecipeFormatCleanup),
	}
	got := Generate(in)
	if len(got) != 1 {
		t.Fatalf("expected 1 recipe, got %d", len(got))
	}
	r := got[0]
	if r.Kind != review.FinishingTouchKindPatch {
		t.Errorf("expected patch kind, got %s", r.Kind)
	}
	if r.Status != review.FinishingTouchStatusAvailable {
		t.Errorf("expected available status, got %s (reason: %s)", r.Status, r.SkipReason)
	}
	if len(r.PatchHunks) == 0 {
		t.Error("expected at least one patch hunk")
	}
	for _, h := range r.PatchHunks {
		if !strings.Contains(h.Diff, "--- a/") || !strings.Contains(h.Diff, "+++ b/") {
			t.Errorf("hunk missing headers: %s", h.Diff)
		}
	}
}

func TestFormatCleanupSkippedWhenClean(t *testing.T) {
	data := `diff --git a/clean.go b/clean.go
index 111..222 100644
--- a/clean.go
+++ b/clean.go
@@ -1,3 +1,4 @@
 package main
 
+func clean() {}
`
	parsed := patch.Parse([]byte(data))
	in := Input{
		Parsed:   parsed,
		Complete: true,
		Policy:   enabledPolicy(policy.RecipeFormatCleanup),
	}
	got := Generate(in)
	if len(got) != 1 {
		t.Fatalf("expected 1 recipe, got %d", len(got))
	}
	if got[0].Status != review.FinishingTouchStatusSkipped {
		t.Errorf("expected skipped status, got %s", got[0].Status)
	}
	if got[0].SkipReason == "" {
		t.Error("expected explicit skip reason")
	}
}

func TestFormatCleanupSkippedWhenIncomplete(t *testing.T) {
	parsed := fixturePatch(t)
	in := Input{
		Parsed:            parsed,
		Complete:          false,
		IncompleteReasons: []string{"patch too large"},
		Policy:            enabledPolicy(policy.RecipeFormatCleanup),
	}
	got := Generate(in)
	if len(got) != 1 {
		t.Fatalf("expected 1 recipe, got %d", len(got))
	}
	if got[0].Status != review.FinishingTouchStatusSkipped {
		t.Errorf("expected skipped for incomplete snapshot, got %s", got[0].Status)
	}
	if !strings.Contains(got[0].SkipReason, "incomplete") {
		t.Errorf("skip reason should mention incomplete: %s", got[0].SkipReason)
	}
}

func TestImportCleanupAvailable(t *testing.T) {
	parsed := fixturePatch(t)
	in := Input{
		Parsed:   parsed,
		Complete: true,
		Policy:   enabledPolicy(policy.RecipeImportCleanup),
	}
	got := Generate(in)
	if len(got) != 1 {
		t.Fatalf("expected 1 recipe, got %d", len(got))
	}
	r := got[0]
	if r.Kind != review.FinishingTouchKindPrompt {
		t.Errorf("expected prompt kind, got %s", r.Kind)
	}
	if r.Status != review.FinishingTouchStatusAvailable {
		t.Errorf("expected available, got %s (reason: %s)", r.Status, r.SkipReason)
	}
	if r.PromptText == "" {
		t.Error("expected prompt text")
	}
	if !strings.Contains(r.PromptText, "script.py") {
		t.Error("prompt should mention script.py")
	}
}

func TestImportCleanupSkippedWhenNoImports(t *testing.T) {
	data := `diff --git a/nothing.go b/nothing.go
index 111..222 100644
--- a/nothing.go
+++ b/nothing.go
@@ -1,2 +1,3 @@
 package main
 
+var x = 1
`
	parsed := patch.Parse([]byte(data))
	in := Input{
		Parsed:   parsed,
		Complete: true,
		Policy:   enabledPolicy(policy.RecipeImportCleanup),
	}
	got := Generate(in)
	if len(got) != 1 {
		t.Fatalf("expected 1 recipe, got %d", len(got))
	}
	if got[0].Status != review.FinishingTouchStatusSkipped {
		t.Errorf("expected skipped, got %s", got[0].Status)
	}
}

func TestDocstringScaffoldSkippedWhenNoDocstrings(t *testing.T) {
	parsed := fixturePatch(t)
	in := Input{
		Parsed:     parsed,
		Complete:   true,
		Docstrings: nil,
		Policy:     enabledPolicy(policy.RecipeDocstringScaffold),
	}
	got := Generate(in)
	if len(got) != 1 {
		t.Fatalf("expected 1 recipe, got %d", len(got))
	}
	if got[0].Status != review.FinishingTouchStatusSkipped {
		t.Errorf("expected skipped when no docstrings, got %s", got[0].Status)
	}
	if got[0].SkipReason == "" {
		t.Error("expected explicit skip reason")
	}
}

func TestDocstringScaffoldAvailableWithDocstrings(t *testing.T) {
	parsed := fixturePatch(t)
	// Find the added line for the func declaration.
	var funcLine int
	for _, f := range parsed {
		if f.Path != "app.go" {
			continue
		}
		for _, added := range f.Added {
			if strings.Contains(added.Text, "func handler()") {
				funcLine = added.Number
			}
		}
	}
	if funcLine == 0 {
		t.Fatal("could not find func handler() added line")
	}
	docstrings := []review.DocstringSuggestion{
		{
			Title:     "Add Go doc comment for handler",
			Summary:   "Changed Go function handler has no visible doc comment.",
			Path:      "app.go",
			Side:      review.SideNew,
			StartLine: funcLine,
			EndLine:   funcLine,
			Symbol:    "handler",
			Language:  "go",
			Docstring: "// handler documents the function.",
			Diff:      "--- a/app.go\n+++ b/app.go\n@@ -1,1 +1,2 @@\n+// handler documents the function.\n func handler() {\n",
		},
	}
	in := Input{
		Parsed:     parsed,
		Complete:   true,
		Docstrings: docstrings,
		Policy:     enabledPolicy(policy.RecipeDocstringScaffold),
	}
	got := Generate(in)
	if len(got) != 1 {
		t.Fatalf("expected 1 recipe, got %d", len(got))
	}
	r := got[0]
	if r.Status != review.FinishingTouchStatusAvailable {
		t.Errorf("expected available, got %s (reason: %s)", r.Status, r.SkipReason)
	}
	if len(r.PatchHunks) == 0 {
		t.Error("expected patch hunks from docstring suggestions")
	}
}

func TestTestScaffoldAvailable(t *testing.T) {
	parsed := fixturePatch(t)
	in := Input{
		Parsed:   parsed,
		Complete: true,
		Policy:   enabledPolicy(policy.RecipeTestScaffold),
	}
	got := Generate(in)
	if len(got) != 1 {
		t.Fatalf("expected 1 recipe, got %d", len(got))
	}
	r := got[0]
	if r.Kind != review.FinishingTouchKindPrompt {
		t.Errorf("expected prompt kind, got %s", r.Kind)
	}
	// app.go and script.py are code files; app_test.go is a test file.
	// script.py has no matching test, so it should be listed.
	if r.Status != review.FinishingTouchStatusAvailable {
		t.Errorf("expected available, got %s (reason: %s)", r.Status, r.SkipReason)
	}
	if r.PromptText == "" {
		t.Error("expected prompt text")
	}
}

func TestTestScaffoldSkippedWhenAllTested(t *testing.T) {
	data := `diff --git a/only_test.go b/only_test.go
index 111..222 100644
--- a/only_test.go
+++ b/only_test.go
@@ -1,2 +1,3 @@
 package main
 
+func TestNew() {}
`
	parsed := patch.Parse([]byte(data))
	in := Input{
		Parsed:   parsed,
		Complete: true,
		Policy:   enabledPolicy(policy.RecipeTestScaffold),
	}
	got := Generate(in)
	if len(got) != 1 {
		t.Fatalf("expected 1 recipe, got %d", len(got))
	}
	if got[0].Status != review.FinishingTouchStatusSkipped {
		t.Errorf("expected skipped when only test files changed, got %s", got[0].Status)
	}
}

func TestChangelogEntryAvailable(t *testing.T) {
	parsed := fixturePatch(t)
	in := Input{
		Parsed:       parsed,
		Complete:     true,
		HeadSHA:      "abcdef1234567890abcdef1234567890abcdef12",
		BaseSHA:      "0987654321fedcba0987654321fedcba09876543",
		RepoFullName: "owner/repo",
		PullNumber:   42,
		PRTitle:      "Add new feature",
		Policy:       enabledPolicy(policy.RecipeChangelogEntry),
	}
	got := Generate(in)
	if len(got) != 1 {
		t.Fatalf("expected 1 recipe, got %d", len(got))
	}
	r := got[0]
	if r.Kind != review.FinishingTouchKindPrompt {
		t.Errorf("expected prompt kind, got %s", r.Kind)
	}
	if r.Status != review.FinishingTouchStatusAvailable {
		t.Errorf("expected available, got %s", r.Status)
	}
	if !strings.Contains(r.PromptText, "PR #42") {
		t.Error("prompt should reference PR number")
	}
	if !strings.Contains(r.PromptText, "Add new feature") {
		t.Error("prompt should reference PR title")
	}
}

func TestChangelogEntrySkippedWhenEmpty(t *testing.T) {
	in := Input{
		Parsed:   nil,
		Complete: true,
		Policy:   enabledPolicy(policy.RecipeChangelogEntry),
	}
	got := Generate(in)
	if len(got) != 1 {
		t.Fatalf("expected 1 recipe, got %d", len(got))
	}
	if got[0].Status != review.FinishingTouchStatusSkipped {
		t.Errorf("expected skipped for empty patch, got %s", got[0].Status)
	}
}

func TestCustomInstructionsAttached(t *testing.T) {
	parsed := fixturePatch(t)
	p := enabledPolicy(policy.RecipeFormatCleanup)
	p.Instructions = map[string]string{
		policy.RecipeFormatCleanup: "Use tabs not spaces",
	}
	in := Input{Parsed: parsed, Complete: true, Policy: p}
	got := Generate(in)
	if len(got) != 1 {
		t.Fatalf("expected 1 recipe, got %d", len(got))
	}
	if got[0].CustomInstructions != "Use tabs not spaces" {
		t.Errorf("expected custom instructions attached, got %q", got[0].CustomInstructions)
	}
}

func TestIncompleteSnapshotCaveatInSummary(t *testing.T) {
	parsed := fixturePatch(t)
	in := Input{
		Parsed:            parsed,
		Complete:          false,
		IncompleteReasons: []string{"binary file skipped"},
		Policy:            enabledPolicy(policy.RecipeChangelogEntry),
	}
	got := Generate(in)
	if len(got) != 1 {
		t.Fatalf("expected 1 recipe, got %d", len(got))
	}
	// Changelog entry is skipped for incomplete snapshots.
	if got[0].Status != review.FinishingTouchStatusSkipped {
		t.Errorf("expected skipped for incomplete, got %s", got[0].Status)
	}
}

func TestSuggestTestPath(t *testing.T) {
	cases := []struct {
		code string
		want string
	}{
		{"foo.go", "foo_test.go"},
		{"src/bar.go", "src/bar_test.go"},
		{"app.ts", "app.test.ts"},
		{"app.tsx", "app.test.tsx"},
		{"script.py", "test_script.py"},
		{"src/module.py", "src/test_module.py"},
		{"README.md", "README.md.test"},
	}
	for _, c := range cases {
		if got := suggestTestPath(c.code); got != c.want {
			t.Errorf("suggestTestPath(%q) = %q, want %q", c.code, got, c.want)
		}
	}
}

func TestValidateRecipeDiffRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		diff string
		path string
	}{
		{"too short", "--- a/x\n", "x"},
		{"wrong old header", "--- a/y\n+++ b/x\n@@ -1,1 +1,1 @@\n-a\n+b\n", "x"},
		{"wrong new header", "--- a/x\n+++ b/y\n@@ -1,1 +1,1 @@\n-a\n+b\n", "x"},
		{"absolute path", "--- a//etc/passwd\n+++ b//etc/passwd\n@@ -1,1 +1,1 @@\n-a\n+b\n", "/etc/passwd"},
		{"traversal", "--- a/../x\n+++ b/../x\n@@ -1,1 +1,1 @@\n-a\n+b\n", "../x"},
		{"multi hunk", "--- a/x\n+++ b/x\n@@ -1,1 +1,1 @@\n-a\n+b\n@@ -2,1 +2,1 @@\n-c\n+d\n", "x"},
		{"diff git header", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1,1 +1,1 @@\n-a\n+b\n", "x"},
		{"malformed line", "--- a/x\n+++ b/x\n@@ -1,1 +1,1 @@\n?bad\n", "x"},
	}
	for _, c := range cases {
		if err := validateRecipeDiff(c.diff, c.path); err == nil {
			t.Errorf("%s: expected error, got nil", c.name)
		}
	}
}

func TestValidateRecipeDiffAcceptsValid(t *testing.T) {
	diff := "--- a/app.go\n+++ b/app.go\n@@ -1,3 +1,3 @@\n context\n-old\n+new\n context\n"
	if err := validateRecipeDiff(diff, "app.go"); err != nil {
		t.Errorf("expected valid diff, got error: %v", err)
	}
}

func TestContainsSecret(t *testing.T) {
	if !containsSecret("token ghp_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA") {
		t.Error("expected secret detection for GitHub token")
	}
	if !containsSecret("-----BEGIN RSA PRIVATE KEY-----") {
		t.Error("expected secret detection for private key")
	}
	if containsSecret("just a normal line of code") {
		t.Error("unexpected secret detection for normal text")
	}
}
