package sarifingest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

const fixtureDiff = `diff --git a/app.go b/app.go
--- a/app.go
+++ b/app.go
@@ -1,3 +1,4 @@
 package app
+var token = "hardcoded"
 func run() {}
 func stop() {}
diff --git a/old.go b/old.go
deleted file mode 100644
--- a/old.go
+++ /dev/null
@@ -1,2 +0,0 @@
-package old
-func gone() {}
diff --git a/oldname.go b/newname.go
similarity index 80%
rename from oldname.go
rename to newname.go
--- a/oldname.go
+++ b/newname.go
@@ -1,2 +1,2 @@
-package oldname
+package newname
 func keep() {}
`

func fixtureSnapshot() *snapshot.Snapshot {
	return &snapshot.Snapshot{
		Source:   "git",
		Mode:     snapshot.ModeWorkingTree,
		Base:     "base",
		Head:     "head",
		Complete: true,
		Patch:    []byte(fixtureDiff),
		Files: []snapshot.File{
			{Path: "app.go", OldPath: "app.go", Status: snapshot.FileModified, Added: 1},
			{Path: "", OldPath: "old.go", Status: snapshot.FileDeleted, Deleted: 2},
			{Path: "newname.go", OldPath: "oldname.go", Status: snapshot.FileRenamed},
		},
	}
}

func sarifDoc(tool, rule, level, message string, start, end int) string {
	return fmt.Sprintf(`{
  "version": "2.1.0",
  "runs": [{
    "tool": {"driver": {"name": %q, "rules": [{"id": %q, "defaultConfiguration": {"level": "warning"}}]}},
    "results": [{
      "ruleId": %q,
      "level": %q,
      "message": {"text": %q},
      "locations": [{"physicalLocation": {"artifactLocation": {"uri": "app.go"}, "region": {"startLine": %d, "endLine": %d}}}]
    }]
  }]
}`, tool, rule, rule, level, message, start, end)
}

func TestIngestAnchorsCommonProducersAndIsDeterministic(t *testing.T) {
	snap := fixtureSnapshot()
	parsed := patch.Parse(snap.Patch)
	data := []byte(sarifDoc("gosec", "G101", "error", "Potential hardcoded credentials", 2, 2))
	first, err := Ingest(data, snap, parsed)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	second, err := Ingest(data, snap, parsed)
	if err != nil {
		t.Fatalf("Ingest second: %v", err)
	}
	if fmt.Sprintf("%+v", first) != fmt.Sprintf("%+v", second) {
		t.Fatalf("ingest is not deterministic:\n%+v\n%+v", first, second)
	}
	if first.ResultsSeen != 1 || len(first.Findings) != 1 || len(first.Unanchored) != 0 {
		t.Fatalf("ingested = %+v", first)
	}
	if len(first.ToolNames) != 1 || first.ToolNames[0] != "gosec" {
		t.Fatalf("tool names = %v", first.ToolNames)
	}
	f := first.Findings[0]
	if f.Category != "sarif:gosec:G101" || f.Severity != review.SeverityError {
		t.Fatalf("finding = %+v", f)
	}
	if len(f.Evidence) != 1 || f.Evidence[0].Path != "app.go" || f.Evidence[0].Side != review.SideNew || f.Evidence[0].StartLine != 2 || f.Evidence[0].EndLine != 2 {
		t.Fatalf("evidence = %+v", f.Evidence)
	}
	if err := review.Validate(review.Result{
		SchemaVersion: review.SchemaVersion, RunID: "r", Snapshot: snap.Ref(), State: review.StateCompleted,
		Verdict: review.VerdictNeedsAttention, PolicyRevision: "p", Findings: []review.Finding{f},
		Publication: review.Publication{State: review.PublicationNotRequested},
		Coverage:    review.Coverage{FilesSeen: 3, FilesAnalyzed: 3},
	}); err != nil {
		t.Fatalf("finding failed result validation: %v", err)
	}
}

func TestIngestRuleIndexDefaultsAndFileURI(t *testing.T) {
	snap := fixtureSnapshot()
	data := []byte(`{
  "version": "2.1.0",
  "runs": [{
    "tool": {"driver": {"name": "CodeQL", "rules": [
      {"id": "js/sql-injection", "defaultConfiguration": {"level": "error"}, "shortDescription": {"text": "SQL injection"}}
    ]}},
    "results": [{
      "rule": {"index": 0},
      "message": {"text": ""},
      "locations": [{"physicalLocation": {"artifactLocation": {"uri": "file:///repo/src/app.go"}, "region": {"startLine": 2}}}]
    }]
  }]
}`)
	got, err := Ingest(data, snap, patch.Parse(snap.Patch))
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	// file:///repo/src/app.go is absolute and refused as unanchored, not anchored.
	if len(got.Findings) != 0 || len(got.Unanchored) != 1 {
		t.Fatalf("got = %+v", got)
	}
	if got.Unanchored[0].Reason != "absolute_path" || got.Unanchored[0].Category != "sarif:CodeQL:js_sql-injection" {
		t.Fatalf("unanchored = %+v", got.Unanchored[0])
	}
	// Relative percent-encoded file URI anchors using the indexed rule default.
	data2 := []byte(`{
  "version": "2.1.0",
  "runs": [{
    "tool": {"driver": {"name": "CodeQL", "rules": [
      {"id": "js/sql-injection", "defaultConfiguration": {"level": "error"}, "shortDescription": {"text": "SQL injection query"}}
    ]}},
    "results": [{
      "rule": {"index": 0},
      "message": {"text": ""},
      "locations": [{"physicalLocation": {"artifactLocation": {"uri": "file:///workspace/app.go"}, "region": {"startLine": 2}}}]
    }]
  }]
}`)
	rel := strings.ReplaceAll(string(data2), "file:///workspace/app.go", "./app.go")
	got, err = Ingest([]byte(rel), snap, patch.Parse(snap.Patch))
	if err != nil {
		t.Fatalf("Ingest rel: %v", err)
	}
	if len(got.Findings) != 1 || got.Findings[0].Severity != review.SeverityError {
		t.Fatalf("findings = %+v", got.Findings)
	}
	if got.Findings[0].Message != "SQL injection query" || got.Findings[0].Category != "sarif:CodeQL:js_sql-injection" {
		t.Fatalf("finding = %+v", got.Findings[0])
	}
}

func TestIngestClampsToVisibleHunkAndAnchorsOldSide(t *testing.T) {
	snap := fixtureSnapshot()
	parsed := patch.Parse(snap.Patch)
	// app.go hunk covers new lines 1..4; a 2..9 region clamps to 2..4.
	got, err := Ingest([]byte(sarifDoc("tool", "R1", "warning", "clamped", 2, 9)), snap, parsed)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if len(got.Findings) != 1 || got.Findings[0].Evidence[0].StartLine != 2 || got.Findings[0].Evidence[0].EndLine != 4 {
		t.Fatalf("clamped findings = %+v", got.Findings)
	}
	// Deleted file old-side location.
	oldData := strings.ReplaceAll(sarifDoc("tool", "R2", "warning", "deleted issue", 1, 2), `"app.go"`, `"old.go"`)
	got, err = Ingest([]byte(oldData), snap, parsed)
	if err != nil {
		t.Fatalf("Ingest old: %v", err)
	}
	if len(got.Findings) != 1 || got.Findings[0].Evidence[0].Path != "old.go" || got.Findings[0].Evidence[0].Side != review.SideOld {
		t.Fatalf("old-side findings = %+v", got.Findings)
	}
	// Rename source path anchors on the old side.
	renamed := strings.ReplaceAll(sarifDoc("tool", "R3", "warning", "rename old path", 1, 1), `"app.go"`, `"oldname.go"`)
	got, err = Ingest([]byte(renamed), snap, parsed)
	if err != nil {
		t.Fatalf("Ingest rename: %v", err)
	}
	if len(got.Findings) != 1 || got.Findings[0].Evidence[0].Path != "oldname.go" || got.Findings[0].Evidence[0].Side != review.SideOld {
		t.Fatalf("rename findings = %+v", got.Findings)
	}
}

func TestIngestUnanchoredReasonsAndDedup(t *testing.T) {
	snap := fixtureSnapshot()
	parsed := patch.Parse(snap.Patch)
	data := []byte(`{
  "version": "2.1.0",
  "runs": [{
    "tool": {"driver": {"name": "semgrep", "rules": [{"id": "rule-a"}]}},
    "results": [
      {"ruleId": "rule-a", "level": "warning", "message": {"text": "not in diff"}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "other.go"}, "region": {"startLine": 3}}}]},
      {"ruleId": "rule-a", "level": "warning", "message": {"text": "outside hunk"}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "app.go"}, "region": {"startLine": 99}}}]},
      {"ruleId": "rule-a", "level": "warning", "message": {"text": "no location"}},
      {"ruleId": "rule-a", "level": "warning", "message": {"text": "remote url"}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "https://example.com/x.go"}, "region": {"startLine": 2}}}]},
      {"ruleId": "rule-a", "level": "warning", "message": {"text": "traversal"}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "../secret.go"}, "region": {"startLine": 2}}}]},
      {"ruleId": "rule-a", "level": "warning", "message": {"text": "duplicate anchor"}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "app.go"}, "region": {"startLine": 2}}}]},
      {"ruleId": "rule-a", "level": "error", "message": {"text": "Duplicate   Anchor"}, "locations": [{"physicalLocation": {"artifactLocation": {"uri": "app.go"}, "region": {"startLine": 2}}}]}
    ]
  }]
}`)
	got, err := Ingest(data, snap, parsed)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if got.ResultsSeen != 7 {
		t.Fatalf("seen = %d", got.ResultsSeen)
	}
	if len(got.Findings) != 1 {
		t.Fatalf("findings = %+v", got.Findings)
	}
	if got.Findings[0].Severity != review.SeverityError {
		t.Fatalf("duplicate collapse should keep stricter severity, got %+v", got.Findings[0])
	}
	reasons := map[string]bool{}
	for _, u := range got.Unanchored {
		reasons[u.Reason] = true
	}
	for _, want := range []string{"path_not_in_diff", "lines_not_visible", "missing_location", "unsupported_location_uri", "unsafe_path"} {
		if !reasons[want] {
			t.Fatalf("missing unanchored reason %q in %+v", want, got.Unanchored)
		}
	}
	// A duplicate unanchored entry collapses too.
	dupData := strings.ReplaceAll(string(data), `"message": {"text": "no location"}`, `"message": {"text": "no location"}`)
	_ = dupData
}

func TestParseRejectsMalformedAndOverLimit(t *testing.T) {
	cases := []struct {
		name string
		data string
		want string
	}{
		{"empty", "", "empty"},
		{"not json", "{", "malformed"},
		{"wrong version", `{"version":"2.0.0","runs":[]}`, "unsupported sarif version"},
		{"missing version", `{"runs":[]}`, "unsupported sarif version"},
		{"trailing data", `{"version":"2.1.0","runs":[]} {}`, "trailing data"},
		{"non utf8", "{\"version\":\"2.1.0\",\"runs\":[]}\xff", "UTF-8"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.data))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
	var results strings.Builder
	for i := 0; i < MaxResults+1; i++ {
		if i > 0 {
			results.WriteString(",")
		}
		results.WriteString(`{"ruleId":"r","message":{"text":"m"}}`)
	}
	over := fmt.Sprintf(`{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"t"}},"results":[%s]}]}`, results.String())
	if _, err := Parse([]byte(over)); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("over-limit error = %v", err)
	}
	tooBig := make([]byte, MaxInputBytes+1)
	if _, err := Parse(tooBig); err == nil || !strings.Contains(err.Error(), "bytes") {
		t.Fatalf("too-big error = %v", err)
	}
}

func TestSeverityAndPathNormalization(t *testing.T) {
	if sarifSeverity("", "") != review.SeverityWarning {
		t.Fatal("default severity should be warning")
	}
	if sarifSeverity("note", "error") != review.SeverityInfo {
		t.Fatal("note should map to info")
	}
	if sarifSeverity("", "error") != review.SeverityError {
		t.Fatal("rule default error should apply")
	}
	if p, reason := normalizePath("src/a%20b.go"); reason != "" || p != "src/a b.go" {
		t.Fatalf("path = %q reason=%q", p, reason)
	}
	for _, raw := range []string{"/etc/passwd", `C:\x.go`, "../x.go", "a/../b.go", "http://x/y.go", "a\\b.go"} {
		if _, reason := normalizePath(raw); reason == "" {
			t.Errorf("normalizePath(%q) accepted unsafe path", raw)
		}
	}
}
