package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const (
	maxEventConnections   = 32
	eventSubscriberBuffer = 32
)

var errEventConnectionLimit = errors.New("event stream connection limit reached")

// EventStreamEvent is the bounded JSON payload carried in each SSE data frame.
type EventStreamEvent struct {
	Type         string `json:"type"`
	WorkspaceID  string `json:"workspaceId,omitempty"`
	RepositoryID string `json:"repositoryId,omitempty"`
	SnapshotID   string `json:"snapshotId,omitempty"`
	RunID        string `json:"runId,omitempty"`
	FindingID    string `json:"findingId,omitempty"`
}

type eventSubscriber struct {
	ch         chan []byte
	workspace  string
	caller     *caller
	capability capability
}

// EventBroker fans out bounded invalidation frames to workspace-scoped
// subscribers. Publishing never blocks: a full subscriber buffer drops the new
// frame (the client reconnects/refetches on error or visibility change).
type EventBroker struct {
	mu      sync.Mutex
	subs    map[*eventSubscriber]struct{}
	closed  bool
	done    chan struct{}
	dropped atomic.Uint64
}

func newEventBroker() *EventBroker {
	return &EventBroker{
		subs: make(map[*eventSubscriber]struct{}),
		done: make(chan struct{}),
	}
}

func (b *EventBroker) Subscribe(workspace string, c *caller, cap capability) (*eventSubscriber, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, errEventConnectionLimit
	}
	if len(b.subs) >= maxEventConnections {
		return nil, errEventConnectionLimit
	}
	sub := &eventSubscriber{
		ch:         make(chan []byte, eventSubscriberBuffer),
		workspace:  workspace,
		caller:     c,
		capability: cap,
	}
	b.subs[sub] = struct{}{}
	return sub, nil
}

func (b *EventBroker) Unsubscribe(sub *eventSubscriber) {
	if sub == nil {
		return
	}
	b.mu.Lock()
	delete(b.subs, sub)
	b.mu.Unlock()
}

func (b *EventBroker) Close() {
	b.mu.Lock()
	if !b.closed {
		b.closed = true
		close(b.done)
	}
	b.subs = make(map[*eventSubscriber]struct{})
	b.mu.Unlock()
}

func (b *EventBroker) SubscriberCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}

func (b *EventBroker) Dropped() uint64 { return b.dropped.Load() }

func (b *EventBroker) allows(sub *eventSubscriber, ev store.ChangeEvent) bool {
	if sub.caller != nil {
		if !sub.caller.allows(sub.capability, ev.WorkspaceID, ev.RepositoryID) {
			return false
		}
		if sub.workspace != "" && string(ev.WorkspaceID) != sub.workspace {
			return false
		}
		return true
	}
	if sub.workspace != "" && string(ev.WorkspaceID) != sub.workspace {
		return false
	}
	return true
}

// Publish encodes one event (never secrets or source) and enqueues it for
// matching subscribers without blocking.
func (b *EventBroker) Publish(ev store.ChangeEvent) {
	if ev.Type == "" {
		return
	}
	payload, err := json.Marshal(EventStreamEvent{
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
	frame := append([]byte("data: "), payload...)
	frame = append(frame, '\n', '\n')

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	for sub := range b.subs {
		if !b.allows(sub, ev) {
			continue
		}
		select {
		case sub.ch <- frame:
		default:
			b.dropped.Add(1)
		}
	}
	b.mu.Unlock()
}

// handleEventStream serves GET /v1/events/stream as a Server-Sent Events
// stream of bounded invalidation events scoped by the existing route
// capability and team/workspace authorization.
func (s *Server) handleEventStream(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "streaming is not supported by this response writer"))
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	sub, err := s.events.Subscribe(workspace, callerFromContext(r.Context()), routeCapabilityFromContext(r.Context()))
	if err != nil {
		w.Header().Set("Retry-After", "5")
		writeProblem(w, &Problem{
			Type:     "https://diffotter.example.com/problems/service-unavailable",
			Title:    "Service Unavailable",
			Status:   http.StatusServiceUnavailable,
			Detail:   "event stream connection limit reached",
			Instance: routeOf(r),
		})
		return
	}
	defer s.events.Unsubscribe(sub)

	if r.URL.Query().Get("watch") == "1" {
		if release := s.acquireLocalWatch(); release != nil {
			defer release()
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Content-Encoding", "identity")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, ": connected\n\n"); err != nil {
		return
	}
	flusher.Flush()

	heartbeat := s.eventHeartbeat
	if heartbeat <= 0 {
		heartbeat = 15 * time.Second
	}
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.events.done:
			return
		case frame := <-sub.ch:
			if _, err := w.Write(frame); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// acquireLocalWatch starts one shared opt-in local checkout watcher when the
// first watch=1 SSE subscriber connects and stops it after the last leaves.
func (s *Server) acquireLocalWatch() func() {
	s.metaMu.RLock()
	isLocal := s.meta.Mode == "local"
	s.metaMu.RUnlock()
	if !isLocal {
		return nil
	}
	mem, ok := s.store.(*MemStore)
	if !ok {
		return nil
	}
	mem.mu.RLock()
	enabled := mem.localEnabled
	mem.mu.RUnlock()
	if !enabled {
		return nil
	}
	s.watchMu.Lock()
	if s.watchUsers == 0 {
		ctx, cancel := context.WithCancel(context.Background())
		s.watchCancel = cancel
		go s.runLocalWatcher(ctx, mem)
	}
	s.watchUsers++
	s.watchMu.Unlock()
	return func() {
		s.watchMu.Lock()
		s.watchUsers--
		if s.watchUsers <= 0 {
			s.watchUsers = 0
			if s.watchCancel != nil {
				s.watchCancel()
				s.watchCancel = nil
			}
		}
		s.watchMu.Unlock()
	}
}

func (s *Server) runLocalWatcher(ctx context.Context, mem *MemStore) {
	const pollInterval = 1500 * time.Millisecond
	const debounce = 500 * time.Millisecond
	lastKey, lastDigest := "", ""
	// Capture the baseline immediately so edits right after enabling the
	// watcher are not folded into the initial state.
	mem.mu.RLock()
	initDir, initMode, initBase := mem.localOpts.Dir, mem.localOpts.Mode, mem.localOpts.BaseRef
	mem.mu.RUnlock()
	if snap, err := snapshot.Capture(snapshot.Options{Dir: initDir, Mode: initMode, BaseRef: initBase}); err == nil {
		lastKey = string(initMode) + "|" + initBase
		lastDigest = snap.PatchDigest
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(pollInterval):
		}
		mem.mu.RLock()
		dir, mode, baseRef := mem.localOpts.Dir, mem.localOpts.Mode, mem.localOpts.BaseRef
		mem.mu.RUnlock()
		key := string(mode) + "|" + baseRef
		snap, err := snapshot.Capture(snapshot.Options{Dir: dir, Mode: mode, BaseRef: baseRef})
		if err != nil {
			continue
		}
		digest := snap.PatchDigest
		if lastKey != key || lastDigest == "" {
			lastKey, lastDigest = key, digest
			continue
		}
		if digest == lastDigest {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(debounce):
		}
		// Recheck that the checkout settled before recapturing into the store.
		settled, err := snapshot.Capture(snapshot.Options{Dir: dir, Mode: mode, BaseRef: baseRef})
		if err != nil || settled.PatchDigest != digest {
			continue
		}
		freshSnap, freshRun, err := mem.RefreshLocalWithOpts(mode, baseRef)
		if err != nil {
			continue
		}
		lastDigest = freshSnap.PatchDigest
		s.events.Publish(store.ChangeEvent{
			Type:         store.EventLocalCheckoutChanged,
			WorkspaceID:  "local",
			RepositoryID: "repo_local",
			SnapshotID:   freshSnap.ID,
			RunID:        freshRun.ID,
		})
	}
}
