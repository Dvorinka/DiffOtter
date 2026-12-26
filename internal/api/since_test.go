package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func getSince(t *testing.T, srv *httptest.Server, snapshotID string) (int, SnapshotSinceResponse) {
	t.Helper()
	resp, err := http.Get(srv.URL + "/v1/snapshots/" + snapshotID + "/since-last-look")
	if err != nil {
		t.Fatalf("GET since-last-look: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out SnapshotSinceResponse
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode response: %v", err)
		}
	}
	return resp.StatusCode, out
}

func TestSnapshotSinceLastLookDemoAndStates(t *testing.T) {
	srv := New(NewDemoStore(), WithMeta(ServerMeta{Mode: "demo", Version: "test"}))
	defer func() { _ = srv.Close() }()
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	status, got := getSince(t, ts, "snap_pr42_head")
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if !got.Available || got.PreviousSnapshotID != "snap_pr42_prev" {
		t.Fatalf("available=%t previous=%q reason=%q", got.Available, got.PreviousSnapshotID, got.Reason)
	}
	if got.PullRequestNumber != 42 || got.CurrentHead == "" || got.PreviousHead == "" {
		t.Fatalf("identity fields missing: %+v", got)
	}
	if got.Counts.FilesChanged == 0 || got.Counts.FilesAdded == 0 {
		t.Fatalf("expected the new push to change and add files: %+v", got.Counts)
	}
	var client *SinceFileChange
	for i := range got.Files {
		if got.Files[i].Path == "internal/webhook/client.go" {
			client = &got.Files[i]
		}
	}
	if client == nil || client.Change != "changed" || client.AddedDelta <= 0 {
		t.Fatalf("client.go delta = %+v", client)
	}
	if !got.Findings.Available || got.Findings.CurrentRunID == "" || got.Findings.AddedCount == 0 || len(got.Findings.Added) == 0 {
		t.Fatalf("findings comparison = %+v", got.Findings)
	}
	if len(got.Findings.Added[0].Evidence) == 0 || got.Findings.Added[0].Message == "" {
		t.Fatalf("added finding missing evidence/message: %+v", got.Findings.Added[0])
	}
	// Deterministic repeat.
	_, again := getSince(t, ts, "snap_pr42_head")
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(again)
	if string(a) != string(b) {
		t.Fatal("since-last-look response was not deterministic")
	}

	status, noPrev := getSince(t, ts, "snap_pr43_clean")
	if status != http.StatusOK || noPrev.Available || !strings.Contains(noPrev.Reason, "no previous snapshot") {
		t.Fatalf("no-previous status=%d response=%+v", status, noPrev)
	}
	status, incomplete := getSince(t, ts, "snap_pr45_incomplete")
	if status != http.StatusOK || incomplete.Available || !strings.Contains(incomplete.Reason, "incomplete") {
		t.Fatalf("incomplete status=%d response=%+v", status, incomplete)
	}
	status, missing := getSince(t, ts, "does-not-exist")
	if status != http.StatusNotFound {
		t.Fatalf("missing snapshot status = %d, want 404: %+v", status, missing)
	}
}

func TestCompareSnapshotFilesStatusesAndCaps(t *testing.T) {
	prev := []byte("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n line\n+old\n" +
		"diff --git a/same.go b/same.go\n--- a/same.go\n+++ b/same.go\n@@ -1 +1,2 @@\n line\n+same\n" +
		"diff --git a/gone.go b/gone.go\n--- a/gone.go\n+++ b/gone.go\n@@ -1 +1 @@\n-x\n+y\n")
	cur := []byte("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,3 @@\n line\n+new1\n+new2\n" +
		"diff --git a/same.go b/same.go\n--- a/same.go\n+++ b/same.go\n@@ -1 +1,2 @@\n line\n+same\n" +
		"diff --git a/added.go b/added.go\n--- /dev/null\n+++ b/added.go\n@@ -0,0 +1 @@\n+added\n")
	files, counts, total, truncated := compareSnapshotFiles(cur, prev)
	if truncated || total != 4 || len(files) != 4 {
		t.Fatalf("total=%d truncated=%t files=%+v", total, truncated, files)
	}
	want := map[string]string{"a.go": "changed", "same.go": "unchanged", "gone.go": "removed", "added.go": "added"}
	for _, f := range files {
		if want[f.Path] != f.Change {
			t.Fatalf("%s change = %q, want %q", f.Path, f.Change, want[f.Path])
		}
	}
	if counts.FilesAdded != 1 || counts.FilesRemoved != 1 || counts.FilesChanged != 1 || counts.FilesSame != 1 {
		t.Fatalf("counts = %+v", counts)
	}
	if counts.LinesAdded != 4 || counts.LinesDeleted != 0 {
		t.Fatalf("current line totals = %+v", counts)
	}

	var bigPrev, bigCur strings.Builder
	for i := 0; i < 205; i++ {
		fmt.Fprintf(&bigPrev, "diff --git a/f%03d.go b/f%03d.go\n--- a/f%03d.go\n+++ b/f%03d.go\n@@ -1 +1 @@\n-a\n+b%d\n", i, i, i, i, i)
		fmt.Fprintf(&bigCur, "diff --git a/f%03d.go b/f%03d.go\n--- a/f%03d.go\n+++ b/f%03d.go\n@@ -1 +1 @@\n-a\n+b%d\n", i, i, i, i, i)
	}
	files, _, total, truncated = compareSnapshotFiles([]byte(bigCur.String()), []byte(bigPrev.String()))
	if total != 205 || len(files) != maxSinceFiles || !truncated {
		t.Fatalf("cap total=%d len=%d truncated=%t", total, len(files), truncated)
	}
}
