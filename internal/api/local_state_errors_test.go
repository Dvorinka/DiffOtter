package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestLocalStateCorruptQuarantine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	corrupt := []byte("{not-json")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewMemStore()
	if err := m.AttachLocalStateFile(path); err == nil {
		t.Fatal("expected corrupt state file error without quarantine")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("strict attach must not move corrupt file: %v", err)
	}
	quarantined, err := m.AttachLocalStateFileWithOptions(path, true)
	if err != nil || !quarantined {
		t.Fatalf("quarantine attach = quarantined %v, err %v", quarantined, err)
	}
	if !m.LocalStatePersisted() {
		t.Fatal("store should be attached after quarantine")
	}
	backup, err := os.ReadFile(path + ".bak")
	if err != nil {
		t.Fatalf("read .bak: %v", err)
	}
	if string(backup) != string(corrupt) {
		t.Fatalf("backup content = %q", string(backup))
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("corrupt path still exists: %v", err)
	}

	// A second corrupt file must not overwrite an existing .bak.
	if err := os.WriteFile(path, []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	m2 := NewMemStore()
	if _, err := m2.AttachLocalStateFileWithOptions(path, true); err == nil {
		t.Fatal("expected refusal when .bak already exists")
	}
	if got, _ := os.ReadFile(path); string(got) != "bad" {
		t.Fatalf("corrupt file modified on backup collision: %q", string(got))
	}
}

func TestLocalStatePersistenceFailureSurfaced(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	m := NewMemStore()
	if err := m.AttachLocalStateFile(path); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	snap := &store.Snapshot{ID: "snap_local_err", RepositoryID: "repo_local", Mode: snapshot.ModeWorkingTree, Complete: true}
	m.snapshots[snap.ID] = snap
	if _, err := m.UpsertFileReview(ctx, &store.FileReview{SnapshotID: snap.ID, Path: "a.go", Reviewed: true}); err != nil {
		t.Fatal(err)
	}
	if got := m.LocalStatePersistError(); got != "" {
		t.Fatalf("unexpected persist error after good write: %q", got)
	}

	// Replace the state file with a symlink so the atomic writer refuses it.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "victim.json")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpsertFileReview(ctx, &store.FileReview{SnapshotID: snap.ID, Path: "b.go", Reviewed: true}); err != nil {
		t.Fatalf("mutation should still succeed in memory: %v", err)
	}
	persistErr := m.LocalStatePersistError()
	if persistErr == "" {
		t.Fatal("expected persistence failure to be reported")
	}
	if strings.Contains(persistErr, dir) || len(persistErr) > 200 {
		t.Fatalf("persistence error must be bounded and redacted: %q", persistErr)
	}
	if data, _ := os.ReadFile(target); string(data) != "keep" {
		t.Fatalf("symlink target was modified: %q", string(data))
	}

	// The failure is exposed through /v1/meta on loopback local mode only.
	srv := New(m, WithMeta(ServerMeta{Mode: "local", Workspace: "local", Version: "test", LocalStatePersisted: true}))
	getMeta := func(remote string) ServerMeta {
		req := httptest.NewRequest(http.MethodGet, "/v1/meta", nil)
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		srv.handleMeta(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("meta status = %d", rec.Code)
		}
		var meta ServerMeta
		if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
			t.Fatal(err)
		}
		return meta
	}
	if meta := getMeta("127.0.0.1:1234"); meta.LocalStatePersistError != persistErr {
		t.Fatalf("loopback meta error = %q, want %q", meta.LocalStatePersistError, persistErr)
	}
	if meta := getMeta("203.0.113.5:1234"); meta.LocalStatePersistError != "" {
		t.Fatalf("non-loopback meta leaked error: %q", meta.LocalStatePersistError)
	}

	// A successful write clears the error.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpsertFileReview(ctx, &store.FileReview{SnapshotID: snap.ID, Path: "c.go", Reviewed: true}); err != nil {
		t.Fatal(err)
	}
	if got := m.LocalStatePersistError(); got != "" {
		t.Fatalf("persist error not cleared after success: %q", got)
	}
}
