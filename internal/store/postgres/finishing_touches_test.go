package postgres

import (
	"context"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestRunFinishingTouchesPersistAndRestore(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	ws := &store.Workspace{Name: "ft-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	inst := &store.Installation{ID: 78231, AccountLogin: "octo", AccountType: "Organization", RepositorySelection: "all", AccessState: store.InstallationActive}
	if err := s.UpsertInstallation(ctx, inst); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: inst.ID, ProviderRepository: "ft-repo",
		Owner: "octo", Name: "ft-app", FullName: "octo/ft-app",
		RepositorySelection: "all", AccessState: store.RepositoryActive,
	}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	snap := &store.Snapshot{RepositoryID: repo.ID, PullRequestNumber: 5, Mode: "base", Base: "b", Head: "h", PatchDigest: "sha256:ft", Patch: []byte("diff --git a/a.go b/a.go\n"), Complete: true}
	if err := s.CreateSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	run := &store.Run{SnapshotID: snap.ID, PolicyRevision: "p", State: review.StatePending, Verdict: review.VerdictUnknown}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	recipes := []review.FinishingTouchRecipe{
		{
			ID:      "recipe_format-cleanup",
			Name:    "format-cleanup",
			Title:   "Format cleanup",
			Kind:    review.FinishingTouchKindPatch,
			Status:  review.FinishingTouchStatusAvailable,
			Summary: "Trim trailing whitespace on 1 added line across 1 file. Human approval only; never applied automatically.",
			Files:   []string{"a.go"},
			PatchHunks: []review.FinishingTouchPatchHunk{{
				Path:      "a.go",
				StartLine: 3,
				EndLine:   3,
				Diff:      "--- a/a.go\n+++ b/a.go\n@@ -2,2 +2,2 @@\n context\n-old  \n+old\n",
			}},
		},
		{
			ID:         "recipe_import-cleanup",
			Name:       "import-cleanup",
			Title:      "Import cleanup",
			Kind:       review.FinishingTouchKindPrompt,
			Status:     review.FinishingTouchStatusAvailable,
			Summary:    "Review added import lines in 1 file for unused imports. Human approval only; never applied automatically.",
			Files:      []string{"a.go"},
			PromptText: "Review the following changed files for unused imports.\n\n## a.go\n- line 1: import \"fmt\"\n",
		},
		{
			ID:         "recipe_docstring-scaffold",
			Name:       "docstring-scaffold",
			Title:      "Docstring scaffold",
			Kind:       review.FinishingTouchKindPatch,
			Status:     review.FinishingTouchStatusSkipped,
			Summary:    "No docstring suggestions were generated for this run.",
			SkipReason: "no deterministic docstring suggestions are available for this run",
		},
	}
	if err := s.CompleteRun(ctx, run.ID, review.StateCompleted, review.VerdictClean, review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, nil, nil, nil, nil, recipes, nil); err != nil {
		t.Fatalf("CompleteRun finishing touches: %v", err)
	}
	stored, err := s.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.FinishingTouches) != 3 {
		t.Fatalf("stored finishing touches = %d, want 3", len(stored.FinishingTouches))
	}
	if stored.FinishingTouches[0].Name != "format-cleanup" || stored.FinishingTouches[0].Kind != review.FinishingTouchKindPatch || len(stored.FinishingTouches[0].PatchHunks) != 1 {
		t.Fatalf("stored patch recipe = %+v", stored.FinishingTouches[0])
	}
	if stored.FinishingTouches[1].Name != "import-cleanup" || stored.FinishingTouches[1].PromptText == "" {
		t.Fatalf("stored prompt recipe = %+v", stored.FinishingTouches[1])
	}
	if stored.FinishingTouches[2].Status != review.FinishingTouchStatusSkipped || stored.FinishingTouches[2].SkipReason == "" {
		t.Fatalf("stored skipped recipe = %+v", stored.FinishingTouches[2])
	}

	// Runs created without finishing touches read back as an empty list, never null.
	plain := &store.Run{SnapshotID: snap.ID, PolicyRevision: "p", State: review.StatePending, Verdict: review.VerdictUnknown}
	if err := s.CreateRun(ctx, plain); err != nil {
		t.Fatal(err)
	}
	gotPlain, err := s.GetRun(ctx, plain.ID)
	if err != nil || gotPlain.FinishingTouches == nil || len(gotPlain.FinishingTouches) != 0 {
		t.Fatalf("plain finishing touches = %+v err=%v", gotPlain.FinishingTouches, err)
	}

	// ListRunsBySnapshot also returns the persisted recipes.
	runs, err := s.ListRunsBySnapshot(ctx, snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if r.ID == run.ID && len(r.FinishingTouches) != 3 {
			t.Fatalf("ListRunsBySnapshot finishing touches = %d, want 3", len(r.FinishingTouches))
		}
	}
}
