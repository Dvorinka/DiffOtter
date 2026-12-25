package postgres

import (
	"context"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestRunDocstringsPersistAndRestore(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	ws := &store.Workspace{Name: "docstrings-ws"}
	if err := s.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	inst := &store.Installation{ID: 78123, AccountLogin: "octo", AccountType: "Organization", RepositorySelection: "all", AccessState: store.InstallationActive}
	if err := s.UpsertInstallation(ctx, inst); err != nil {
		t.Fatal(err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: inst.ID, ProviderRepository: "docstrings-repo",
		Owner: "octo", Name: "docstrings-app", FullName: "octo/docstrings-app",
		RepositorySelection: "all", AccessState: store.RepositoryActive,
	}
	if err := s.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	snap := &store.Snapshot{RepositoryID: repo.ID, PullRequestNumber: 3, Mode: "base", Base: "b", Head: "h", PatchDigest: "sha256:doc", Patch: []byte("diff --git a/a.go b/a.go\n"), Complete: true}
	if err := s.CreateSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	run := &store.Run{SnapshotID: snap.ID, PolicyRevision: "p", State: review.StatePending, Verdict: review.VerdictUnknown}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	docstrings := []review.DocstringSuggestion{{
		Title:     "Add Go doc comment for Add",
		Summary:   "Changed Go function Add has no visible doc comment.",
		Path:      "calc.go",
		Side:      review.SideNew,
		StartLine: 3,
		EndLine:   3,
		Symbol:    "Add",
		Language:  "go",
		Signature: "func Add(a, b int) int",
		Docstring: "// Add documents the function with signature: func Add(a, b int) int.",
		Diff:      "--- a/calc.go\n+++ b/calc.go\n@@ -1,2 +1,3 @@\n package calc\n+// Add documents the function with signature: func Add(a, b int) int.\n func Add(a, b int) int {\n",
	}}
	if err := s.CompleteRun(ctx, run.ID, review.StateCompleted, review.VerdictClean, review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, nil, docstrings, nil, nil, nil, nil); err != nil {
		t.Fatalf("CompleteRun docstrings: %v", err)
	}
	stored, err := s.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Docstrings) != 1 || stored.Docstrings[0].Symbol != "Add" || stored.Docstrings[0].Docstring != docstrings[0].Docstring {
		t.Fatalf("stored docstrings = %+v", stored.Docstrings)
	}
	// Runs created without docstrings read back as an empty list, never null.
	plain := &store.Run{SnapshotID: snap.ID, PolicyRevision: "p", State: review.StatePending, Verdict: review.VerdictUnknown}
	if err := s.CreateRun(ctx, plain); err != nil {
		t.Fatal(err)
	}
	gotPlain, err := s.GetRun(ctx, plain.ID)
	if err != nil || gotPlain.Docstrings == nil || len(gotPlain.Docstrings) != 0 {
		t.Fatalf("plain docstrings = %+v err=%v", gotPlain, err)
	}
}
