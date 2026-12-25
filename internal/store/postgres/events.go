package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
	s.eventBatch = false
	s.eventSinkMu.Unlock()
	if !enabled {
		s.eventMu.Lock()
		s.pendingEvents = nil
		s.eventMu.Unlock()
	}
}

// SetNotifyBatching defers Postgres NOTIFY events into an in-process buffer
// flushed by FlushEvents. Workers enable it so a pass sends one bulk notify
// statement instead of several round-trips per delivery. In-process event
// sinks still deliver immediately.
func (s *Store) SetNotifyBatching(enabled bool) {
	s.eventSinkMu.Lock()
	s.eventBatch = enabled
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

func (s *Store) batchEventsEnabled() bool {
	s.eventSinkMu.RLock()
	defer s.eventSinkMu.RUnlock()
	return s.eventBatch && s.notifyEvents
}

func (s *Store) queueEvent(ctx context.Context, ev store.ChangeEvent) {
	s.eventMu.Lock()
	s.pendingEvents = append(s.pendingEvents, ev)
	n := len(s.pendingEvents)
	s.eventMu.Unlock()
	if n >= 64 {
		_ = s.FlushEvents(ctx)
	}
}

func (s *Store) publishSnapshotEvent(ctx context.Context, eventType string, snapshotID store.ID) {
	if s.batchEventsEnabled() {
		s.queueEvent(ctx, store.ChangeEvent{Type: eventType, SnapshotID: snapshotID})
		return
	}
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
	if s.batchEventsEnabled() {
		s.queueEvent(ctx, store.ChangeEvent{Type: eventType, RunID: runID})
		return
	}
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
	if s.batchEventsEnabled() {
		s.queueEvent(ctx, store.ChangeEvent{Type: eventType, FindingID: findingID})
		return
	}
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

func inPlaceholders(ids []string, args *[]any) string {
	var b strings.Builder
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		*args = append(*args, id)
		fmt.Fprintf(&b, "$%d", len(*args))
	}
	return b.String()
}

// FlushEvents resolves buffered events and sends one bulk Postgres NOTIFY
// statement. It is a no-op when batching is disabled or nothing is queued.
func (s *Store) FlushEvents(ctx context.Context) error {
	s.eventMu.Lock()
	evs := s.pendingEvents
	s.pendingEvents = nil
	s.eventMu.Unlock()
	if len(evs) == 0 {
		return nil
	}
	notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	snapIDs := map[string]store.ID{}
	runIDs := map[string]store.ID{}
	findIDs := map[string]store.ID{}
	add := func(m map[string]store.ID, id store.ID) {
		if id != "" {
			m[string(id)] = id
		}
	}
	for _, ev := range evs {
		switch {
		case ev.FindingID != "":
			add(findIDs, ev.FindingID)
		case ev.RunID != "":
			add(runIDs, ev.RunID)
		case ev.SnapshotID != "":
			add(snapIDs, ev.SnapshotID)
		}
	}
	toList := func(m map[string]store.ID) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		return out
	}
	type snapContext struct{ workspace, repo store.ID }
	snaps := map[store.ID]snapContext{}
	if ids := toList(snapIDs); len(ids) > 0 {
		var args []any
		rows, err := s.db.QueryContext(notifyCtx,
			`SELECT s.id, r.workspace_id, r.id FROM snapshots s JOIN repositories r ON r.id = s.repository_id WHERE s.id IN (`+inPlaceholders(ids, &args)+`)`,
			args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id store.ID
			var sc snapContext
			if err := rows.Scan(&id, &sc.workspace, &sc.repo); err != nil {
				_ = rows.Close()
				return err
			}
			snaps[id] = sc
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
	}
	type runContext struct {
		workspace, repo, snapshot store.ID
	}
	runs := map[store.ID]runContext{}
	if ids := toList(runIDs); len(ids) > 0 {
		var args []any
		rows, err := s.db.QueryContext(notifyCtx,
			`SELECT rn.id, r.workspace_id, r.id, s.id FROM runs rn JOIN snapshots s ON s.id = rn.snapshot_id JOIN repositories r ON r.id = s.repository_id WHERE rn.id IN (`+inPlaceholders(ids, &args)+`)`,
			args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id store.ID
			var rc runContext
			if err := rows.Scan(&id, &rc.workspace, &rc.repo, &rc.snapshot); err != nil {
				_ = rows.Close()
				return err
			}
			runs[id] = rc
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
	}
	type findingContext struct {
		workspace, repo, snapshot, run store.ID
	}
	findings := map[store.ID]findingContext{}
	if ids := toList(findIDs); len(ids) > 0 {
		var args []any
		rows, err := s.db.QueryContext(notifyCtx,
			`SELECT f.id, r.workspace_id, r.id, s.id, rn.id FROM findings f JOIN runs rn ON rn.id = f.run_id JOIN snapshots s ON s.id = rn.snapshot_id JOIN repositories r ON r.id = s.repository_id WHERE f.id IN (`+inPlaceholders(ids, &args)+`)`,
			args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id store.ID
			var fc findingContext
			if err := rows.Scan(&id, &fc.workspace, &fc.repo, &fc.snapshot, &fc.run); err != nil {
				_ = rows.Close()
				return err
			}
			findings[id] = fc
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
	}
	solved := make([]store.ChangeEvent, 0, len(evs))
	for _, ev := range evs {
		switch {
		case ev.FindingID != "":
			fc, ok := findings[ev.FindingID]
			if !ok {
				continue
			}
			ev.WorkspaceID, ev.RepositoryID, ev.SnapshotID, ev.RunID = fc.workspace, fc.repo, fc.snapshot, fc.run
		case ev.RunID != "":
			rc, ok := runs[ev.RunID]
			if !ok {
				continue
			}
			ev.WorkspaceID, ev.RepositoryID, ev.SnapshotID = rc.workspace, rc.repo, rc.snapshot
		case ev.SnapshotID != "":
			sc, ok := snaps[ev.SnapshotID]
			if !ok {
				continue
			}
			ev.WorkspaceID, ev.RepositoryID = sc.workspace, sc.repo
		default:
			continue
		}
		solved = append(solved, ev)
	}
	if len(solved) == 0 {
		return nil
	}
	payloads := make([]string, 0, len(solved))
	s.eventSinkMu.RLock()
	sink := s.eventSink
	s.eventSinkMu.RUnlock()
	for _, ev := range solved {
		if sink != nil {
			sink(ev)
		}
		payload, err := json.Marshal(notifyEventPayload{
			Type:         ev.Type,
			WorkspaceID:  string(ev.WorkspaceID),
			RepositoryID: string(ev.RepositoryID),
			SnapshotID:   string(ev.SnapshotID),
			RunID:        string(ev.RunID),
			FindingID:    string(ev.FindingID),
		})
		if err != nil {
			continue
		}
		payloads = append(payloads, string(payload))
	}
	if len(payloads) == 0 {
		return nil
	}
	raw, err := json.Marshal(payloads)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(notifyCtx,
		`SELECT pg_notify($1, value) FROM json_array_elements_text($2::json) AS value`, eventNotifyChannel, string(raw))
	return err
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
