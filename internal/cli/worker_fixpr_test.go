package cli

import (
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestCollectSuggestionGroupsSkipsSuppressedAndSortsPaths(t *testing.T) {
	findings := []*store.Finding{
		{ID: "f2", Suggestions: []review.Suggestion{{Path: "z.go", Title: "z", Diff: "--- a/z.go\n+++ b/z.go\n@@ -1,1 +1,1 @@\n-a\n+b\n"}}},
		{ID: "f1", Suggestions: []review.Suggestion{
			{Path: "a.go", Title: "a2", Diff: "d2"},
			{Path: "a.go", Title: "a1", Diff: "d1"},
		}},
		{ID: "f3", Suppressed: true, Suggestions: []review.Suggestion{{Path: "b.go", Title: "b", Diff: "d"}}},
		{ID: "f4"},
	}
	groups := collectSuggestionGroups(findings)
	if len(groups) != 2 || groups[0].path != "a.go" || len(groups[0].suggestions) != 2 || groups[1].path != "z.go" {
		t.Fatalf("groups = %+v", groups)
	}
	if groups[0].suggestions[0].suggestion.Title != "a1" || groups[0].suggestions[0].findingID != "f1" {
		t.Fatalf("sorted suggestion item = %+v", groups[0].suggestions[0])
	}
	if branch := fixBranchName(7, store.ID("run-abcd1234")); branch != "diffotter/fix-pr7-abcd1234" {
		t.Fatalf("branch = %q", branch)
	}
	if branch := fixBranchName(12, store.ID("run20261226010533_1d70fc421957b630")); branch != "diffotter/fix-pr12-1957b630" {
		t.Fatalf("long branch = %q", branch)
	}
}
