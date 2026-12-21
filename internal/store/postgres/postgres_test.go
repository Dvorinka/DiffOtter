package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func testDSN() string {
	return "host=127.0.0.1 port=5434 user=diffotter password=diffotter dbname=diffotter sslmode=disable"
}

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(testDSN())
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestStoreWorkspaceLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	w := &store.Workspace{Name: "test-ws"}
	if err := s.CreateWorkspace(ctx, w); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if w.ID == "" || w.CreatedAt.IsZero() {
		t.Fatalf("workspace not populated: %+v", w)
	}

	got, err := s.GetWorkspace(ctx, w.ID)
	if err != nil {
		t.Fatalf("GetWorkspace: %v", err)
	}
	if got.Name != "test-ws" {
		t.Fatalf("name = %q", got.Name)
	}

	list, err := s.ListWorkspaces(ctx)
	if err != nil {
		t.Fatalf("ListWorkspaces: %v", err)
	}
	found := false
	for _, lw := range list {
		if lw.ID == w.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("created workspace missing from list: %d workspaces", len(list))
	}

	if _, err := s.GetWorkspace(ctx, store.ID("nope")); err != store.ErrNotFound {
		t.Fatalf("missing workspace err = %v, want ErrNotFound", err)
	}
}

func TestStoreRepositoryLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	w := &store.Workspace{Name: "ws-repo"}
	if err := s.CreateWorkspace(ctx, w); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	providerRepo := store.NewID("repo")
	r := &store.Repository{
		WorkspaceID:         w.ID,
		InstallationID:      42,
		ProviderRepository:  providerRepo,
		Owner:               "octocat",
		Name:                "hello-world",
		FullName:            "octocat/hello-world",
		RepositorySelection: "all",
	}
	if err := s.CreateRepository(ctx, r); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	got, err := s.GetRepository(ctx, r.ID)
	if err != nil {
		t.Fatalf("GetRepository: %v", err)
	}
	if got.FullName != "octocat/hello-world" {
		t.Fatalf("full_name = %q", got.FullName)
	}

	byProv, err := s.GetRepositoryByProvider(ctx, 42, providerRepo)
	if err != nil {
		t.Fatalf("GetRepositoryByProvider: %v", err)
	}
	if byProv.ID != r.ID {
		t.Fatalf("by provider id = %q, want %q", byProv.ID, r.ID)
	}

	list, err := s.ListRepositories(ctx, w.ID)
	if err != nil {
		t.Fatalf("ListRepositories: %v", err)
	}
	if len(list) == 0 {
		t.Fatal("expected at least one repository")
	}

	if _, err := s.GetRepository(ctx, store.ID("nope")); err != store.ErrNotFound {
		t.Fatalf("missing repo err = %v, want ErrNotFound", err)
	}
	if _, err := s.GetRepositoryByProvider(ctx, 999, "nope"); err != store.ErrNotFound {
		t.Fatalf("missing by-provider err = %v, want ErrNotFound", err)
	}
}

func TestStoreDeliveryLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	deliveryID := store.ID(fmt.Sprintf("dlv-%d", time.Now().UnixNano()))
	d := &store.Delivery{
		Event:      "pull_request",
		DeliveryID: string(deliveryID),
		Body:       []byte(`{"action":"opened"}`),
	}
	already, err := s.RecordDelivery(ctx, d)
	if err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	if already {
		t.Fatal("first delivery reported as already existed")
	}
	if d.ID == "" || d.CreatedAt.IsZero() {
		t.Fatalf("delivery not populated: %+v", d)
	}

	// Duplicate delivery_id should be a no-op and report already existed.
	already, err = s.RecordDelivery(ctx, &store.Delivery{Event: "x", DeliveryID: string(deliveryID), Body: []byte("y")})
	if err != nil {
		t.Fatalf("RecordDelivery duplicate: %v", err)
	}
	if !already {
		t.Fatal("duplicate delivery not reported as already existed")
	}

	got, err := s.GetDelivery(ctx, d.ID)
	if err != nil {
		t.Fatalf("GetDelivery: %v", err)
	}
	if got.Event != "pull_request" {
		t.Fatalf("event = %q", got.Event)
	}

	list, err := s.ListDeliveries(ctx)
	if err != nil {
		t.Fatalf("ListDeliveries: %v", err)
	}
	found := false
	for _, ld := range list {
		if ld.ID == d.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("created delivery missing from list")
	}

	if _, err := s.GetDelivery(ctx, store.ID("nope")); err != store.ErrNotFound {
		t.Fatalf("missing delivery err = %v, want ErrNotFound", err)
	}
}

func TestStoreSnapshotRunFindingLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	w := &store.Workspace{Name: "ws-srf"}
	if err := s.CreateWorkspace(ctx, w); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	r := &store.Repository{
		WorkspaceID:         w.ID,
		InstallationID:      7,
		ProviderRepository:  store.NewID("repo"),
		Owner:               "o",
		Name:                "n",
		FullName:            "o/n",
		RepositorySelection: "all",
	}
	if err := s.CreateRepository(ctx, r); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	sn := &store.Snapshot{
		RepositoryID:      r.ID,
		Mode:              snapshot.ModeWorkingTree,
		Base:              "main",
		Head:              "feature",
		PatchDigest:       "sha256:abc",
		Complete:          true,
		IncompleteReasons: nil,
	}
	if err := s.CreateSnapshot(ctx, sn); err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	gotSn, err := s.GetSnapshot(ctx, sn.ID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if gotSn.Mode != snapshot.ModeWorkingTree || gotSn.PatchDigest != "sha256:abc" {
		t.Fatalf("snapshot = %+v", gotSn)
	}

	listSn, err := s.ListSnapshots(ctx, r.ID)
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if len(listSn) == 0 {
		t.Fatal("expected at least one snapshot")
	}

	run := &store.Run{
		SnapshotID:     sn.ID,
		PolicyRevision: "pol-1",
		State:          review.StateCompleted,
		Verdict:        review.VerdictClean,
	}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	gotRun, err := s.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if gotRun.State != review.StateCompleted || gotRun.Verdict != review.VerdictClean {
		t.Fatalf("run = %+v", gotRun)
	}

	runsBySnapshot, err := s.ListRunsBySnapshot(ctx, sn.ID)
	if err != nil {
		t.Fatalf("ListRunsBySnapshot: %v", err)
	}
	if len(runsBySnapshot) != 1 || runsBySnapshot[0].ID != run.ID {
		t.Fatalf("runs by snapshot = %+v, want the created run", runsBySnapshot)
	}

	if err := s.UpdateRunState(ctx, run.ID, review.StateIncomplete, review.VerdictUnknown); err != nil {
		t.Fatalf("UpdateRunState: %v", err)
	}
	gotRun, err = s.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRun after update: %v", err)
	}
	if gotRun.State != review.StateIncomplete || gotRun.Verdict != review.VerdictUnknown || gotRun.CompletedAt == nil {
		t.Fatalf("run after update = %+v", gotRun)
	}

	f := &store.Finding{
		RunID:      run.ID,
		Severity:   review.SeverityWarning,
		Category:   "correctness",
		Message:    "handle the empty case",
		Evidence:   []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 2, EndLine: 2}},
		Suppressed: false,
	}
	if err := s.RecordFinding(ctx, f); err != nil {
		t.Fatalf("RecordFinding: %v", err)
	}
	findings, err := s.ListFindings(ctx, run.ID)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("findings = %d, want 1", len(findings))
	}
	gotF := findings[0]
	if gotF.Message != "handle the empty case" || gotF.Severity != review.SeverityWarning {
		t.Fatalf("finding = %+v", gotF)
	}
	if len(gotF.Evidence) != 1 || gotF.Evidence[0].Path != "a.go" || gotF.Evidence[0].Side != review.SideNew {
		t.Fatalf("evidence = %+v", gotF.Evidence)
	}

	if _, err := s.GetRun(ctx, store.ID("nope")); err != store.ErrNotFound {
		t.Fatalf("missing run err = %v, want ErrNotFound", err)
	}

	// Incomplete snapshot with reasons round-trips.
	sn2 := &store.Snapshot{
		RepositoryID:      r.ID,
		Mode:              snapshot.ModeStaged,
		Base:              "",
		Head:              "",
		PatchDigest:       "sha256:def",
		Complete:          false,
		IncompleteReasons: []string{"working tree changed"},
	}
	if err := s.CreateSnapshot(ctx, sn2); err != nil {
		t.Fatalf("CreateSnapshot incomplete: %v", err)
	}
	gotSn2, err := s.GetSnapshot(ctx, sn2.ID)
	if err != nil {
		t.Fatalf("GetSnapshot incomplete: %v", err)
	}
	if gotSn2.Complete || len(gotSn2.IncompleteReasons) != 1 || gotSn2.IncompleteReasons[0] != "working tree changed" {
		t.Fatalf("incomplete snapshot = %+v", gotSn2)
	}
}
