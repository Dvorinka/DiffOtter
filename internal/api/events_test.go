package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func eventTestStore(t *testing.T, workspace string) (*MemStore, store.ID, store.ID) {
	t.Helper()
	ms := NewMemStore()
	now := time.Now().UTC()
	wsID := store.ID(workspace)
	repoID := store.ID("repo_" + workspace)
	snapID := store.ID("snap_" + workspace)
	runID := store.ID("run_" + workspace)
	findingID := store.ID("f_" + workspace)
	ms.workspaces[wsID] = &store.Workspace{ID: wsID, Name: workspace, CreatedAt: now}
	ms.repositories[repoID] = &store.Repository{
		ID: repoID, WorkspaceID: wsID, InstallationID: 1, ProviderRepository: "1",
		Owner: "synthetic", Name: workspace, FullName: "synthetic/" + workspace,
		RepositorySelection: "selected", AccessState: store.RepositoryActive, CreatedAt: now,
	}
	ms.snapshots[snapID] = &store.Snapshot{
		ID: snapID, RepositoryID: repoID, Mode: snapshot.ModeWorkingTree,
		Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40), Complete: true, CreatedAt: now,
	}
	ms.runs[runID] = &store.Run{
		ID: runID, SnapshotID: snapID, State: review.StateCompleted, Verdict: review.VerdictNeedsAttention, CreatedAt: now,
	}
	ms.findings[findingID] = &store.Finding{
		ID: findingID, RunID: runID, Severity: review.SeverityWarning, Category: "security",
		Message: "synthetic finding", Disposition: store.DispositionOpen, Version: 1, CreatedAt: now,
		Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
	}
	return ms, snapID, findingID
}

type sseClient struct {
	resp   *http.Response
	reader *bufio.Reader
	cancel context.CancelFunc
}

func openSSE(t *testing.T, url string, header map[string]string) *sseClient {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("open SSE: %v", err)
	}
	sc := &sseClient{resp: resp, reader: bufio.NewReader(resp.Body), cancel: cancel}
	t.Cleanup(func() {
		cancel()
		_ = resp.Body.Close()
	})
	return sc
}

func (c *sseClient) readLine(t *testing.T) (string, bool) {
	t.Helper()
	done := make(chan struct{})
	var line string
	var err error
	go func() {
		line, err = c.reader.ReadString('\n')
		close(done)
	}()
	select {
	case <-done:
		if err != nil {
			return "", false
		}
		return strings.TrimRight(line, "\r\n"), true
	case <-time.After(3 * time.Second):
		return "", false
	}
}

func (c *sseClient) nextEvent(t *testing.T) (map[string]any, bool) {
	t.Helper()
	for {
		line, ok := c.readLine(t)
		if !ok {
			return nil, false
		}
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &payload); err != nil {
			t.Fatalf("invalid SSE JSON %q: %v", line, err)
		}
		return payload, true
	}
}

func TestEventStreamMutationScopeAndRedaction(t *testing.T) {
	ms, _, findingID := eventTestStore(t, "ws1")
	_, _, otherFinding := eventTestStore(t, "ws2")
	// Copy ws2 entities into the same store.
	ms2, _, _ := eventTestStore(t, "ws2")
	_ = ms2
	ms.mu.Lock()
	for id, ws := range ms2.workspaces {
		ms.workspaces[id] = ws
	}
	for id, repo := range ms2.repositories {
		ms.repositories[id] = repo
	}
	for id, snap := range ms2.snapshots {
		ms.snapshots[id] = snap
	}
	for id, run := range ms2.runs {
		ms.runs[id] = run
	}
	for id, f := range ms2.findings {
		ms.findings[id] = f
	}
	ms.mu.Unlock()

	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", Workspace: "ws1", Version: "test"}))
	defer func() { _ = srv.Close() }()
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(WithGzip(mux))
	t.Cleanup(ts.Close)

	stream1 := openSSE(t, ts.URL+"/v1/events/stream?workspace=ws1", nil)
	if stream1.resp.StatusCode != http.StatusOK {
		t.Fatalf("ws1 stream status = %d", stream1.resp.StatusCode)
	}
	if ct := stream1.resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content-type = %q", ct)
	}
	if line, ok := stream1.readLine(t); !ok || !strings.Contains(line, "connected") {
		t.Fatalf("expected connected comment, got %q ok=%v", line, ok)
	}
	stream2 := openSSE(t, ts.URL+"/v1/events/stream?workspace=ws2", nil)
	if _, ok := stream2.readLine(t); !ok {
		t.Fatal("ws2 stream did not connect")
	}

	ctx := context.Background()
	if _, err := ms.UpdateFindingDisposition(ctx, findingID, 1, store.DispositionAccepted, "private note text", "alice"); err != nil {
		t.Fatalf("disposition: %v", err)
	}
	ev, ok := stream1.nextEvent(t)
	if !ok {
		t.Fatal("ws1 did not receive event")
	}
	if ev["type"] != store.EventFindingDispositionUpdated {
		t.Fatalf("event type = %v", ev["type"])
	}
	if ev["snapshotId"] != "snap_ws1" || ev["runId"] != "run_ws1" || ev["findingId"] != string(findingID) || ev["workspaceId"] != "ws1" || ev["repositoryId"] != "repo_ws1" {
		t.Fatalf("event payload = %+v", ev)
	}
	raw, _ := json.Marshal(ev)
	if strings.Contains(string(raw), "private note") || strings.Contains(string(raw), "alice") {
		t.Fatalf("event leaked note/actor content: %s", raw)
	}

	// ws2 must not receive the ws1 event; a ws2 mutation must be isolated too.
	otherEv := make(chan map[string]any, 1)
	go func() {
		if e, ok := stream2.nextEvent(t); ok {
			otherEv <- e
		}
	}()
	if _, err := ms.UpdateFindingDisposition(ctx, otherFinding, 1, store.DispositionDismissed, "", "bob"); err != nil {
		t.Fatalf("ws2 disposition: %v", err)
	}
	select {
	case e := <-otherEv:
		if e["workspaceId"] != "ws2" {
			t.Fatalf("ws2 stream got event %+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ws2 did not receive its own event")
	}

	// Clean disconnect releases the subscriber.
	stream1.cancel()
	_ = stream1.resp.Body.Close()
	deadline := time.Now().Add(2 * time.Second)
	for srv.events.SubscriberCount() > 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := srv.events.SubscriberCount(); n > 1 {
		t.Fatalf("subscriber count after disconnect = %d, want <=1", n)
	}
}

func TestEventStreamHeartbeatAndConnectionCap(t *testing.T) {
	ms, _, _ := eventTestStore(t, "ws1")
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", Workspace: "ws1", Version: "test"}))
	srv.eventHeartbeat = 20 * time.Millisecond
	defer func() { _ = srv.Close() }()
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	stream := openSSE(t, ts.URL+"/v1/events/stream?workspace=ws1", nil)
	if _, ok := stream.readLine(t); !ok {
		t.Fatal("stream did not connect")
	}
	sawHeartbeat := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		line, ok := stream.readLine(t)
		if !ok {
			break
		}
		if strings.Contains(line, "keepalive") {
			sawHeartbeat = true
			break
		}
	}
	if !sawHeartbeat {
		t.Fatal("did not observe keepalive comment")
	}

	// Fill the broker cap; the next HTTP request must be refused with 503.
	subs := make([]*eventSubscriber, 0, maxEventConnections)
	defer func() {
		for _, sub := range subs {
			srv.events.Unsubscribe(sub)
		}
	}()
	for len(subs) < maxEventConnections-1 {
		sub, err := srv.events.Subscribe("", nil, capabilityRead)
		if err != nil {
			t.Fatalf("direct subscribe %d: %v", len(subs), err)
		}
		subs = append(subs, sub)
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/events/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("over-cap stream status = %d, want 503", resp.StatusCode)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("over-cap response missing Retry-After")
	}

	// Backpressure drops without blocking the publisher.
	srv.events.Unsubscribe(subs[0])
	subs = subs[1:]
	pubSub, err := srv.events.Subscribe("", nil, capabilityRead)
	if err != nil {
		t.Fatal(err)
	}
	subs = append(subs, pubSub)
	for i := 0; i < eventSubscriberBuffer+10; i++ {
		srv.events.Publish(store.ChangeEvent{Type: store.EventRunUpdated, WorkspaceID: "ws1", RunID: "run_ws1"})
	}
	if srv.events.Dropped() == 0 {
		t.Fatal("expected backpressure drop accounting")
	}
}

func TestEventStreamAuthAndTeamScope(t *testing.T) {
	ms, _, findingID := eventTestStore(t, "ws1")
	// Add a second workspace that principal p1 cannot read.
	ms2, _, _ := eventTestStore(t, "ws2")
	ms.mu.Lock()
	for id, ws := range ms2.workspaces {
		ms.workspaces[id] = ws
	}
	for id, repo := range ms2.repositories {
		ms.repositories[id] = repo
	}
	for id, snap := range ms2.snapshots {
		ms.snapshots[id] = snap
	}
	for id, run := range ms2.runs {
		ms.runs[id] = run
	}
	for id, f := range ms2.findings {
		ms.findings[id] = f
	}
	ms.mu.Unlock()
	ctx := context.Background()
	principal := &store.Principal{Name: "p1", TokenHash: teamTokenHash("p1-token")}
	if err := ms.CreatePrincipal(ctx, principal); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.CreateMembership(ctx, &store.Membership{
		PrincipalID: principal.ID, WorkspaceID: "ws1", Capability: "read",
	}); err != nil {
		t.Fatal(err)
	}
	srv := New(ms, WithMeta(ServerMeta{Mode: "postgres", Workspace: "ws1", Version: "test"}),
		WithAPIToken("operator-token"), WithTeamMode(true))
	defer func() { _ = srv.Close() }()
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	// Without a token the stream is unauthorized.
	resp, err := http.Get(ts.URL + "/v1/events/stream?workspace=ws1")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated stream status = %d, want 401", resp.StatusCode)
	}

	stream := openSSE(t, ts.URL+"/v1/events/stream?workspace=ws1", map[string]string{"Authorization": "Bearer p1-token"})
	if stream.resp.StatusCode != http.StatusOK {
		t.Fatalf("principal stream status = %d", stream.resp.StatusCode)
	}
	if _, ok := stream.readLine(t); !ok {
		t.Fatal("principal stream did not connect")
	}
	// Operator-only workspace request by principal for ws2 is resolved but
	// must not leak ws2 events; p1 can still see ws1 events.
	if _, err := ms.UpdateFindingDisposition(ctx, findingID, 1, store.DispositionAccepted, "", "reviewer"); err != nil {
		t.Fatal(err)
	}
	if ev, ok := stream.nextEvent(t); !ok || ev["Type"] != nil || ev["type"] != store.EventFindingDispositionUpdated {
		t.Fatalf("principal event = %+v ok=%v", ev, ok)
	}
	// Operator token with explicit workspace filter connects.
	opStream := openSSE(t, ts.URL+"/v1/events/stream?workspace=ws2", map[string]string{"Authorization": "Bearer operator-token"})
	if opStream.resp.StatusCode != http.StatusOK {
		t.Fatalf("operator stream status = %d", opStream.resp.StatusCode)
	}
}

func TestLocalCheckoutWatcherEmitsRefresh(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	repo := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	runGit("init", "-q")
	runGit("config", "user.email", "test@example.invalid")
	runGit("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "main.go")
	runGit("commit", "-q", "-m", "init")

	ms, err := NewLocalStore(snapshot.Options{Dir: repo, Mode: snapshot.ModeWorkingTree}, "")
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	before, err := ms.ListSnapshots(context.Background(), "repo_local")
	if err != nil {
		t.Fatal(err)
	}
	srv := New(ms, WithMeta(ServerMeta{Mode: "local", Workspace: "local", Version: "test"}))
	defer func() { _ = srv.Close() }()
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	stream := openSSE(t, ts.URL+"/v1/events/stream?workspace=local&watch=1", nil)
	if _, ok := stream.readLine(t); !ok {
		t.Fatal("local stream did not connect")
	}
	time.Sleep(350 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"watch\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sawCheckout := false
	sawSnapshot := false
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) && (!sawCheckout || !sawSnapshot) {
		ev, ok := stream.nextEvent(t)
		if !ok {
			break
		}
		switch ev["type"] {
		case store.EventLocalCheckoutChanged:
			sawCheckout = true
		case store.EventSnapshotCaptured:
			sawSnapshot = true
		}
	}
	if !sawCheckout || !sawSnapshot {
		t.Fatalf("watcher events checkout=%v snapshot=%v", sawCheckout, sawSnapshot)
	}
	after, err := ms.ListSnapshots(context.Background(), "repo_local")
	if err != nil {
		t.Fatal(err)
	}
	if len(after) <= len(before) {
		t.Fatalf("snapshots after watch = %d, want > %d", len(after), len(before))
	}
}
