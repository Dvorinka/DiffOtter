package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/handoff"
)

func TestExportRunHandoffFormat(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// The demo store seeds findings with disposition "open". Accept one first.
	// Find an open finding on the latest PR42 run.
	resp, body := get(t, ts.URL+"/v1/runs/run_pr42_latest/findings?limit=100", nil)
	requireStatus(t, resp, 200)
	var page FindingPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal findings: %v", err)
	}
	if len(page.Findings) == 0 {
		t.Fatal("demo store has no findings on run_pr42_latest")
	}
	target := page.Findings[0]

	// Accept the finding via PATCH.
	resp, _ = doJSON(t, http.MethodPatch, ts.URL+"/v1/findings/"+target.ID, map[string]any{
		"disposition":     "accepted",
		"note":            "confirmed issue",
		"expectedVersion": target.Version,
	})
	requireStatus(t, resp, 200)

	// Export as handoff.
	resp, body = get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format=handoff", nil)
	requireStatus(t, resp, 200)
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("expected JSON content type, got %s", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "handoff") {
		t.Errorf("expected handoff in Content-Disposition, got %s", cd)
	}

	bundle, err := handoff.Decode(body)
	if err != nil {
		t.Fatalf("decode handoff bundle: %v", err)
	}
	if bundle.SchemaVersion != handoff.SchemaVersion {
		t.Errorf("schemaVersion = %d, want %d", bundle.SchemaVersion, handoff.SchemaVersion)
	}
	if bundle.Snapshot.Head == "" {
		t.Error("bundle missing snapshot.head")
	}
	if bundle.Repository.FullName == "" {
		t.Error("bundle missing repository.fullName")
	}
	if len(bundle.Findings) == 0 {
		t.Error("bundle has no findings after accepting one")
	}
	// Only the accepted finding should be present.
	found := false
	for _, f := range bundle.Findings {
		if f.ID == target.ID {
			found = true
		}
	}
	if !found {
		t.Errorf("accepted finding %s not in bundle", target.ID)
	}
	if bundle.Remediation == "" {
		t.Error("bundle missing remediation brief")
	}
	if !strings.HasPrefix(bundle.Digest, "sha256:") {
		t.Errorf("digest missing sha256: prefix: %s", bundle.Digest)
	}

	// Unknown format still 400.
	resp, _ = get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format=xml", nil)
	requireStatus(t, resp, 400)
}

func TestExportRunHandoffRefusesNoAcceptedFindings(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Demo store findings are all "open"; none are accepted. Export must refuse.
	resp, _ := get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format=handoff", nil)
	requireStatus(t, resp, 400)
}

func TestExportRunHandoffCrossWorkspaceDenied(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	resp, _ := get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format=handoff&workspace=other-ws", nil)
	requireStatus(t, resp, 403)
}
