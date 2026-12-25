package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestMemStoreLocalStateFilePersistenceAndSymlinkRefusal(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")

	// Reject symlink target paths.
	realTarget := filepath.Join(dir, "real.json")
	if err := os.WriteFile(realTarget, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	symPath := filepath.Join(dir, "sym.json")
	if err := os.Symlink(realTarget, symPath); err != nil {
		t.Fatal(err)
	}
	mSym := NewMemStore()
	if err := mSym.AttachLocalStateFile(symPath); err == nil {
		t.Fatal("expected symlink state file to be rejected")
	}

	ctx := context.Background()
	m1 := NewMemStore()
	if err := m1.AttachLocalStateFile(statePath); err != nil {
		t.Fatalf("AttachLocalStateFile: %v", err)
	}
	if !m1.LocalStatePersisted() {
		t.Fatal("expected LocalStatePersisted() = true")
	}

	snap := &store.Snapshot{
		ID:           "snap_local_1",
		RepositoryID: "repo_local",
		Mode:         snapshot.ModeWorkingTree,
		Base:         strings.Repeat("a", 40),
		Head:         strings.Repeat("b", 40),
		Complete:     true,
	}
	m1.snapshots[snap.ID] = snap
	f := &store.Finding{
		ID:          "f_local_1",
		RunID:       "run_local_1",
		Severity:    review.SeverityWarning,
		Category:    "security",
		Message:     "TLS verification disabled",
		Evidence:    []review.Evidence{{Path: "client.go", Side: review.SideNew, StartLine: 12, EndLine: 12}},
		Disposition: store.DispositionOpen,
		Version:     1,
	}
	m1.findings[f.ID] = f

	if _, err := m1.UpsertFileReview(ctx, &store.FileReview{
		SnapshotID:    snap.ID,
		Path:          "client.go",
		ContentDigest: "sha256:abc",
		Reviewed:      true,
		Reviewer:      "local",
	}); err != nil {
		t.Fatalf("UpsertFileReview: %v", err)
	}
	if _, err := m1.UpsertFileReview(ctx, &store.FileReview{
		SnapshotID: snap.ID,
		Path:       "README.md",
		Reviewed:   true,
		Reviewer:   "local",
	}); err != nil {
		t.Fatalf("UpsertFileReview without digest: %v", err)
	}
	if _, err := m1.UpdateFindingDisposition(ctx, f.ID, 1, store.DispositionAccepted, "fix before merge", "local"); err != nil {
		t.Fatalf("UpdateFindingDisposition: %v", err)
	}
	if _, err := m1.CreateReviewNote(ctx, &store.ReviewNote{
		SnapshotID: snap.ID,
		Path:       "client.go",
		Side:       review.SideNew,
		StartLine:  12,
		EndLine:    12,
		Author:     "local",
		Body:       "verify timeout too",
	}); err != nil {
		t.Fatalf("CreateReviewNote: %v", err)
	}
	if _, err := m1.CreateLearnedRule(ctx, &store.LearnedRule{
		WorkspaceID: "local",
		Category:    "debug-leftover",
		PathPattern: "scripts/*.ts",
		Reason:      "dev script",
	}); err != nil {
		t.Fatalf("CreateLearnedRule: %v", err)
	}

	info, err := os.Stat(statePath)
	if err != nil {
		t.Fatalf("stat state file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state file perms = %o, want 0600", info.Mode().Perm())
	}

	// Simulate restart with fresh snapshot and finding IDs.
	m2 := NewMemStore()
	snap2 := &store.Snapshot{
		ID:           "snap_local_2",
		RepositoryID: "repo_local",
		Mode:         snapshot.ModeWorkingTree,
		Base:         strings.Repeat("a", 40),
		Head:         strings.Repeat("b", 40),
		Complete:     true,
	}
	m2.snapshots[snap2.ID] = snap2
	f2 := &store.Finding{
		ID:          "f_local_2",
		RunID:       "run_local_2",
		Severity:    review.SeverityWarning,
		Category:    "security",
		Message:     "TLS verification disabled",
		Evidence:    []review.Evidence{{Path: "client.go", Side: review.SideNew, StartLine: 12, EndLine: 12}},
		Disposition: store.DispositionOpen,
		Version:     1,
	}
	m2.findings[f2.ID] = f2
	if err := m2.AttachLocalStateFile(statePath); err != nil {
		t.Fatalf("reload AttachLocalStateFile: %v", err)
	}

	reviews, err := m2.ListFileReviews(ctx, snap2.ID)
	if err != nil || len(reviews) != 2 {
		t.Fatalf("rehydrated fileReviews = %+v, err=%v", reviews, err)
	}
	byPath := map[string]bool{}
	for _, r := range reviews {
		byPath[r.Path] = r.Reviewed
	}
	if !byPath["client.go"] || !byPath["README.md"] {
		t.Fatalf("expected both client.go and README.md reviewed, got %+v", byPath)
	}
	gotFinding, err := m2.GetFinding(ctx, f2.ID)
	if err != nil || gotFinding.Disposition != store.DispositionAccepted || gotFinding.DispositionNote != "fix before merge" {
		t.Fatalf("rehydrated finding = %+v, err=%v", gotFinding, err)
	}
	audits, err := m2.ListFindingAudits(ctx, f2.ID)
	if err != nil || len(audits) != 1 || audits[0].NewDisposition != store.DispositionAccepted {
		t.Fatalf("rehydrated audits = %+v, err=%v", audits, err)
	}
	notes, err := m2.ListReviewNotes(ctx, snap2.ID)
	if err != nil || len(notes) != 1 || notes[0].Body != "verify timeout too" {
		t.Fatalf("rehydrated notes = %+v, err=%v", notes, err)
	}
	rules, err := m2.ListLearnedRules(ctx, "local")
	if err != nil || len(rules) != 1 || rules[0].Category != "debug-leftover" {
		t.Fatalf("rehydrated learnedRules = %+v, err=%v", rules, err)
	}
}
