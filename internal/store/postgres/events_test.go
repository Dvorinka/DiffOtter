package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestNotifyEventsCrossConnection(t *testing.T) {
	dsn := createTestDatabase(t)
	if _, err := Migrate(context.Background(), dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	writer, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open writer: %v", err)
	}
	defer func() { _ = writer.Close() }()
	repo, snap, _ := durableWorkspaceRepoSnapshotRun(t, writer)
	writer.SetNotifyEvents(true)

	listener, err := Open(dsn)
	if err != nil {
		t.Fatalf("Open listener: %v", err)
	}
	defer func() { _ = listener.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan store.ChangeEvent, 8)
	go func() {
		_ = listener.ListenEvents(ctx, func(ev store.ChangeEvent) { events <- ev })
	}()

	var got store.ChangeEvent
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(120 * time.Millisecond)
	defer ticker.Stop()
	notes := 0
	for got.Type == "" {
		select {
		case ev := <-events:
			if ev.Type == store.EventSnapshotUpdated && ev.SnapshotID == snap.ID {
				got = ev
			}
		case <-deadline.C:
			t.Fatalf("did not receive cross-connection notify after %d notes", notes)
		case <-ticker.C:
			notes++
			_, err := writer.CreateReviewNote(context.Background(), &store.ReviewNote{
				SnapshotID: snap.ID,
				Path:       "main.go",
				Side:       review.SideNew,
				StartLine:  1,
				EndLine:    1,
				Author:     "tester",
				Body:       "notify probe",
			})
			if err != nil {
				t.Fatalf("CreateReviewNote: %v", err)
			}
		}
	}
	if got.WorkspaceID == "" || got.RepositoryID != repo.ID || got.RunID != "" || got.FindingID != "" {
		t.Fatalf("notify event = %+v, want workspace/repo/snapshot only", got)
	}
}
