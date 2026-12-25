package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// getMetaForRemote calls handleMeta directly with a chosen RemoteAddr so the
// loopback gating of the local checkout root can be tested without binding a
// real listener.
func getMetaForRemote(t *testing.T, srv *Server, remoteAddr string) ServerMeta {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/v1/meta", nil)
	req.RemoteAddr = remoteAddr
	rec := httptest.NewRecorder()
	srv.handleMeta(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("handleMeta status = %d, want 200", rec.Code)
	}
	var meta ServerMeta
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	return meta
}

func TestMetaLocalRootOnlyLocalModeLoopback(t *testing.T) {
	const root = "/home/operator/checkout"
	newServer := func(mode string) *Server {
		return New(NewMemStore(), WithMeta(ServerMeta{
			Mode:      mode,
			Version:   "1.0.0",
			Workspace: "w",
			LocalRoot: root,
		}))
	}

	// Local mode over loopback exposes the checkout root for editor links.
	meta := getMetaForRemote(t, newServer("local"), "127.0.0.1:43210")
	if meta.LocalRoot != root {
		t.Fatalf("local loopback meta.LocalRoot = %q, want %q", meta.LocalRoot, root)
	}
	meta = getMetaForRemote(t, newServer("local"), "[::1]:43210")
	if meta.LocalRoot != root {
		t.Fatalf("local IPv6 loopback meta.LocalRoot = %q, want %q", meta.LocalRoot, root)
	}

	// Local mode bound to a public interface must not leak the root to
	// non-loopback callers.
	for _, remote := range []string{"203.0.113.9:43210", "192.168.1.20:43210", "[2001:db8::1]:43210"} {
		meta = getMetaForRemote(t, newServer("local"), remote)
		if meta.LocalRoot != "" {
			t.Fatalf("local non-loopback (%s) meta.LocalRoot = %q, want empty", remote, meta.LocalRoot)
		}
	}

	// Demo and postgres modes never expose a root, even on loopback and even
	// if a caller mistakenly set one in the metadata.
	for _, mode := range []string{"demo", "postgres"} {
		meta = getMetaForRemote(t, newServer(mode), "127.0.0.1:43210")
		if meta.LocalRoot != "" {
			t.Fatalf("mode %s meta.LocalRoot = %q, want empty", mode, meta.LocalRoot)
		}
	}
}

func TestIsLoopbackRemote(t *testing.T) {
	cases := []struct {
		remote string
		want   bool
	}{
		{"127.0.0.1:8080", true},
		{"127.0.0.1", true},
		{"[::1]:8080", true},
		{"::1", true},
		{"10.0.0.5:8080", false},
		{"203.0.113.9:8080", false},
		{"[2001:db8::1]:8080", false},
		{"localhost:8080", false}, // hostnames are not resolved; fail closed
		{"", false},
		{"garbage", false},
	}
	for _, c := range cases {
		if got := isLoopbackRemote(c.remote); got != c.want {
			t.Errorf("isLoopbackRemote(%q) = %v, want %v", c.remote, got, c.want)
		}
	}
}
