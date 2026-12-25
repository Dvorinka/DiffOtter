package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/jackc/pgx/v5"
)

const eventNotifyChannel = "diffotter_events"

// notifyEventPayload is the JSON body carried by pg_notify. It contains only
// entity identifiers and an event type, matching the SSE payload contract.
type notifyEventPayload struct {
	Type         string `json:"type"`
	WorkspaceID  string `json:"workspaceId,omitempty"`
	RepositoryID string `json:"repositoryId,omitempty"`
	SnapshotID   string `json:"snapshotId,omitempty"`
	RunID        string `json:"runId,omitempty"`
	FindingID    string `json:"findingId,omitempty"`
}

// SetEventSink registers the optional in-process invalidation listener.
func (s *Store) SetEventSink(sink store.EventSink) {
	s.eventSinkMu.Lock()
	s.eventSink = sink
	s.eventSinkMu.Unlock()
}

// SetNotifyEvents enables cross-process invalidation notifications through
// Postgres LISTEN/NOTIFY. The worker process enables this so the API process
// can forward completed runs to browser SSE subscribers.
func (s *Store) SetNotifyEvents(enabled bool) {
	s.eventSinkMu.Lock()
	s.notifyEvents = enabled
	s.eventSinkMu.Unlock()
}

func (s *Store) eventsEnabled() bool {
	s.eventSinkMu.RLock()
	defer s.eventSinkMu.RUnlock()
	return s.eventSink != nil || s.notifyEvents
}

func (s *Store) publishEvent(ctx context.Context, ev store.ChangeEvent) {
	s.eventSinkMu.RLock()
	sink := s.eventSink
	notify := s.notifyEvents
	s.eventSinkMu.RUnlock()
	if sink != nil {
		sink(ev)
	}
	if notify {
		payload, err := json.Marshal(notifyEventPayload{
			Type:         ev.Type,
			WorkspaceID:  string(ev.WorkspaceID),
			RepositoryID: string(ev.RepositoryID),
			SnapshotID:   string(ev.SnapshotID),
			RunID:        string(ev.RunID),
			FindingID:    string(ev.FindingID),
		})
		if err != nil {
			return
		}
		notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_, _ = s.db.ExecContext(notifyCtx, `SELECT pg_notify($1, $2)`, eventNotifyChannel, string(payload))
	}
}

func (s *Store) contextForSnapshot(ctx context.Context, snapshotID store.ID) (workspaceID, repositoryID store.ID, ok bool) {
	err := s.db.QueryRowContext(ctx,
		`SELECT r.workspace_id, r.id FROM snapshots s JOIN repositories r ON r.id = s.repository_id WHERE s.id=$1`,
		snapshotID).Scan(&workspaceID, &repositoryID)
	return workspaceID, repositoryID, err == nil
}

func (s *Store) contextForRun(ctx context.Context, runID store.ID) (workspaceID, repositoryID, snapshotID store.ID, ok bool) {
	err := s.db.QueryRowContext(ctx,
		`SELECT r.workspace_id, r.id, s.id FROM runs rn JOIN snapshots s ON s.id = rn.snapshot_id JOIN repositories r ON r.id = s.repository_id WHERE rn.id=$1`,
		runID).Scan(&workspaceID, &repositoryID, &snapshotID)
	return workspaceID, repositoryID, snapshotID, err == nil
}

func (s *Store) contextForFinding(ctx context.Context, findingID store.ID) (workspaceID, repositoryID, snapshotID, runID store.ID, ok bool) {
	err := s.db.QueryRowContext(ctx,
		`SELECT r.workspace_id, r.id, s.id, rn.id FROM findings f JOIN runs rn ON rn.id = f.run_id JOIN snapshots s ON s.id = rn.snapshot_id JOIN repositories r ON r.id = s.repository_id WHERE f.id=$1`,
		findingID).Scan(&workspaceID, &repositoryID, &snapshotID, &runID)
	return workspaceID, repositoryID, snapshotID, runID, err == nil
}

func (s *Store) publishSnapshotEvent(ctx context.Context, eventType string, snapshotID store.ID) {
	if !s.eventsEnabled() {
		return
	}
	ws, repo, ok := s.contextForSnapshot(ctx, snapshotID)
	if !ok {
		return
	}
	s.publishEvent(ctx, store.ChangeEvent{Type: eventType, WorkspaceID: ws, RepositoryID: repo, SnapshotID: snapshotID})
}

func (s *Store) publishRunEvent(ctx context.Context, eventType string, runID store.ID) {
	if !s.eventsEnabled() {
		return
	}
	ws, repo, snap, ok := s.contextForRun(ctx, runID)
	if !ok {
		return
	}
	s.publishEvent(ctx, store.ChangeEvent{Type: eventType, WorkspaceID: ws, RepositoryID: repo, SnapshotID: snap, RunID: runID})
}

func (s *Store) publishFindingEvent(ctx context.Context, eventType string, findingID store.ID) {
	if !s.eventsEnabled() {
		return
	}
	ws, repo, snap, run, ok := s.contextForFinding(ctx, findingID)
	if !ok {
		return
	}
	s.publishEvent(ctx, store.ChangeEvent{
		Type:         eventType,
		WorkspaceID:  ws,
		RepositoryID: repo,
		SnapshotID:   snap,
		RunID:        run,
		FindingID:    findingID,
	})
}

// ListenEvents subscribes to cross-process Postgres notifications and forwards
// them to handler until ctx is cancelled. Reconnects with bounded backoff.
func (s *Store) ListenEvents(ctx context.Context, handler func(store.ChangeEvent)) error {
	if handler == nil {
		return nil
	}
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := s.listenOnce(ctx, handler)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = err
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (s *Store) listenOnce(ctx context.Context, handler func(store.ChangeEvent)) error {
	cfg, err := pgx.ParseConfig(s.dsn)
	if err != nil {
		return err
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(ctx, `LISTEN `+eventNotifyChannel); err != nil {
		return err
	}
	for {
		notification, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		var payload notifyEventPayload
		if json.Unmarshal([]byte(notification.Payload), &payload) != nil || payload.Type == "" {
			continue
		}
		handler(store.ChangeEvent{
			Type:         payload.Type,
			WorkspaceID:  store.ID(payload.WorkspaceID),
			RepositoryID: store.ID(payload.RepositoryID),
			SnapshotID:   store.ID(payload.SnapshotID),
			RunID:        store.ID(payload.RunID),
			FindingID:    store.ID(payload.FindingID),
		})
	}
}
