package quality

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadEmbeddedCorpus(t *testing.T) {
	corpus, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	if corpus.SchemaVersion != CorpusSchemaVersion {
		t.Errorf("schemaVersion = %d, want %d", corpus.SchemaVersion, CorpusSchemaVersion)
	}
	if corpus.Name == "" {
		t.Error("name is empty")
	}
	if len(corpus.Cases) == 0 {
		t.Fatal("no cases loaded")
	}
	if corpus.Digest() == "" {
		t.Error("digest is empty")
	}
	if !strings.HasPrefix(corpus.Digest(), "sha256:") {
		t.Errorf("digest %q does not start with sha256:", corpus.Digest())
	}
	if corpus.Source() != "embedded" {
		t.Errorf("source = %q, want embedded", corpus.Source())
	}

	// Verify all expected case kinds are present.
	kinds := map[string]int{}
	for _, c := range corpus.Cases {
		kinds[c.Kind]++
	}
	for _, kind := range []string{KindClean, KindBug, KindNoisy, KindGenerated, KindDuplicate, KindRegression, KindUnsupported, KindIncomplete} {
		if kinds[kind] == 0 {
			t.Errorf("no case with kind %q", kind)
		}
	}
}

func TestCorpusDigestDeterministic(t *testing.T) {
	c1, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	c2, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	if c1.Digest() != c2.Digest() {
		t.Errorf("digest not deterministic: %s vs %s", c1.Digest(), c2.Digest())
	}
}

func TestCorpusCaseSnapshot(t *testing.T) {
	corpus, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	for _, cs := range corpus.Cases {
		snap := cs.Snapshot()
		if snap.Source != "synthetic-corpus" {
			t.Errorf("case %s: source = %q", cs.ID, snap.Source)
		}
		if snap.Complete != cs.Complete {
			t.Errorf("case %s: complete = %t, want %t", cs.ID, snap.Complete, cs.Complete)
		}
		if len(snap.Files) != len(cs.Files) {
			t.Errorf("case %s: files = %d, want %d", cs.ID, len(snap.Files), len(cs.Files))
		}
		if len(snap.Patch) == 0 {
			t.Errorf("case %s: empty patch", cs.ID)
		}
		if !strings.HasPrefix(snap.PatchDigest, "sha256:") {
			t.Errorf("case %s: bad patch digest %q", cs.ID, snap.PatchDigest)
		}
	}
}

// writeCorpusDir writes a corpus manifest and fixture files to a temp dir.
func writeCorpusDir(t *testing.T, manifest string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "corpus.json"), []byte(manifest), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

const validManifest = `{
  "schemaVersion": 1,
  "name": "test-corpus",
  "description": "test",
  "cases": [
    {
      "id": "test-case",
      "kind": "clean",
      "description": "test case",
      "patchFile": "patches/test.patch",
      "files": [{"path": "a.go", "status": "modified", "added": 1, "deleted": 0}],
      "complete": true,
      "expected": {"state": "completed", "verdict": "clean", "findings": []}
    }
  ]
}`

const validPatch = `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1 +1,2 @@
 line
+added
`

func TestLoadFileValid(t *testing.T) {
	dir := writeCorpusDir(t, validManifest, map[string]string{
		"patches/test.patch": validPatch,
	})
	corpus, err := LoadFile(dir)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if len(corpus.Cases) != 1 {
		t.Fatalf("cases = %d, want 1", len(corpus.Cases))
	}
	if corpus.Cases[0].ID != "test-case" {
		t.Errorf("id = %q", corpus.Cases[0].ID)
	}
}

func TestLoadFileMissingManifest(t *testing.T) {
	dir := t.TempDir()
	_, err := LoadFile(dir)
	if err == nil {
		t.Fatal("expected error for missing manifest")
	}
}

func TestLoadFileNotADirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadFile(path)
	if err == nil {
		t.Fatal("expected error for non-directory")
	}
}

func TestCorpusValidationMatrix(t *testing.T) {
	tests := []struct {
		name      string
		manifest  string
		files     map[string]string
		wantError string
	}{
		{
			name:      "malformed JSON",
			manifest:  `{not json`,
			wantError: "malformed corpus JSON",
		},
		{
			name: "unknown top-level field",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"unknownField": true,
				"cases": []
			}`,
			wantError: "unknown field",
		},
		{
			name: "wrong schema version",
			manifest: `{
				"schemaVersion": 99, "name": "x", "description": "x", "cases": []
			}`,
			wantError: "schemaVersion 99 is not supported",
		},
		{
			name: "empty cases",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x", "cases": []
			}`,
			wantError: "at least one case",
		},
		{
			name: "missing name",
			manifest: `{
				"schemaVersion": 1, "description": "x",
				"cases": [{"id":"a","kind":"clean","description":"x","patchFile":"p.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"clean","findings":[]}}]
			}`,
			files:     map[string]string{"p.patch": validPatch},
			wantError: "name is required",
		},
		{
			name: "duplicate case IDs",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [
					{"id":"dup","kind":"clean","description":"x","patchFile":"p.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"clean","findings":[]}},
					{"id":"dup","kind":"clean","description":"x","patchFile":"p.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"clean","findings":[]}}
				]
			}`,
			files:     map[string]string{"p.patch": validPatch},
			wantError: "duplicated",
		},
		{
			name: "invalid case ID format",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [{"id":"Invalid_ID","kind":"clean","description":"x","patchFile":"p.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"clean","findings":[]}}]
			}`,
			files:     map[string]string{"p.patch": validPatch},
			wantError: "lowercase alphanumeric",
		},
		{
			name: "invalid kind",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [{"id":"a","kind":"wrong","description":"x","patchFile":"p.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"clean","findings":[]}}]
			}`,
			files:     map[string]string{"p.patch": validPatch},
			wantError: "kind \"wrong\" is not supported",
		},
		{
			name: "invalid label",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [{"id":"a","kind":"clean","description":"x","labels":["not-a-label"],"patchFile":"p.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"clean","findings":[]}}]
			}`,
			files:     map[string]string{"p.patch": validPatch},
			wantError: "not a known research or value label",
		},
		{
			name: "invalid severity in expected finding",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [{"id":"a","kind":"bug","description":"x","patchFile":"p.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"needs_attention","findings":[{"severity":"critical","category":"security","path":"a.go","startLine":1}]}}]
			}`,
			files:     map[string]string{"p.patch": validPatch},
			wantError: "severity \"critical\" is not supported",
		},
		{
			name: "missing patch file",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [{"id":"a","kind":"clean","description":"x","patchFile":"missing.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"clean","findings":[]}}]
			}`,
			wantError: "missing.patch",
		},
		{
			name: "invalid patch content",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [{"id":"a","kind":"clean","description":"x","patchFile":"p.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"clean","findings":[]}}]
			}`,
			files:     map[string]string{"p.patch": "not a diff at all"},
			wantError: "does not parse as a unified diff",
		},
		{
			name: "incomplete kind with complete=true",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [{"id":"a","kind":"incomplete","description":"x","patchFile":"p.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"incomplete","verdict":"unknown","findings":[]}}]
			}`,
			files:     map[string]string{"p.patch": validPatch},
			wantError: "incomplete kind requires complete=false",
		},
		{
			name: "incomplete without reasons",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [{"id":"a","kind":"incomplete","description":"x","patchFile":"p.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":false,"expected":{"state":"incomplete","verdict":"unknown","findings":[]}}]
			}`,
			files:     map[string]string{"p.patch": validPatch},
			wantError: "at least one incompleteReason",
		},
		{
			name: "completed state with unknown verdict",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [{"id":"a","kind":"clean","description":"x","patchFile":"p.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"unknown","findings":[]}}]
			}`,
			files:     map[string]string{"p.patch": validPatch},
			wantError: "completed state requires a concrete verdict",
		},
		{
			name: "path traversal in files",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [{"id":"a","kind":"clean","description":"x","patchFile":"p.patch","files":[{"path":"../etc/passwd","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"clean","findings":[]}}]
			}`,
			files:     map[string]string{"p.patch": validPatch},
			wantError: "repository-relative without traversal",
		},
		{
			name: "invalid file status",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [{"id":"a","kind":"clean","description":"x","patchFile":"p.patch","files":[{"path":"a.go","status":"wrong","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"clean","findings":[]}}]
			}`,
			files:     map[string]string{"p.patch": validPatch},
			wantError: "status \"wrong\" is not supported",
		},
		{
			name: "trailing data after JSON",
			manifest: `{
				"schemaVersion": 1, "name": "x", "description": "x", "cases": []
			} {"extra": true}`,
			wantError: "trailing data",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeCorpusDir(t, tt.manifest, tt.files)
			_, err := LoadFile(dir)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantError) {
				t.Errorf("error %q does not contain %q", err.Error(), tt.wantError)
			}
		})
	}
}

func TestCorpusSecretRejection(t *testing.T) {
	tests := []struct {
		name      string
		patch     string
		wantError string
	}{
		{
			name: "private key block",
			patch: `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1 +1,2 @@
 line
+-----BEGIN RSA PRIVATE KEY-----
`,
			wantError: "private key material is never accepted",
		},
		{
			name: "real-looking email",
			patch: `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1 +1,2 @@
 line
+contact me at john.doe@gmail.com
`,
			wantError: "non-reserved domain",
		},
		{
			name: "high-entropy secret",
			patch: `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1 +1,2 @@
 line
+token := "ghp_aB3xK9mQ7vZ2wR8tY5uI1oP4nS6dF0gH"
`,
			wantError: "not clearly synthetic",
		},
		{
			name: "real-looking IP",
			patch: `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1 +1,2 @@
 line
+server := "8.8.8.8"
`,
			wantError: "not a reserved address",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manifest := `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [{"id":"a","kind":"clean","description":"x","patchFile":"p.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"clean","findings":[]}}]
			}`
			dir := writeCorpusDir(t, manifest, map[string]string{"p.patch": tt.patch})
			_, err := LoadFile(dir)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantError) {
				t.Errorf("error %q does not contain %q", err.Error(), tt.wantError)
			}
		})
	}
}

func TestCorpusSyntheticSecretsAccepted(t *testing.T) {
	tests := []struct {
		name  string
		patch string
	}{
		{
			name: "all-zero AWS key",
			patch: `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1 +1,2 @@
 line
+key := "AKIA0000000000000000"
`,
		},
		{
			name: "all-zero GitHub token",
			patch: `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1 +1,2 @@
 line
+token := "ghp_000000000000000000000000000000000000"
`,
		},
		{
			name: "reserved email domain",
			patch: `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1 +1,2 @@
 line
+email := "test@example.invalid"
`,
		},
		{
			name: "TEST-NET IP",
			patch: `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1 +1,2 @@
 line
+server := "192.0.2.1"
`,
		},
		{
			name: "marked synthetic token",
			patch: `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1 +1,2 @@
 line
+token := "sk-SYNTHETICFAKEVALUE000000000"
`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manifest := `{
				"schemaVersion": 1, "name": "x", "description": "x",
				"cases": [{"id":"a","kind":"clean","description":"x","patchFile":"p.patch","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"clean","findings":[]}}]
			}`
			dir := writeCorpusDir(t, manifest, map[string]string{"p.patch": tt.patch})
			if _, err := LoadFile(dir); err != nil {
				t.Errorf("expected synthetic value to be accepted: %v", err)
			}
		})
	}
}

func TestCorpusOversizedManifest(t *testing.T) {
	dir := t.TempDir()
	// Write a manifest larger than MaxCorpusBytes.
	big := strings.Repeat("x", MaxCorpusBytes+1)
	if err := os.WriteFile(filepath.Join(dir, "corpus.json"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadFile(dir)
	if err == nil {
		t.Fatal("expected error for oversized manifest")
	}
	if !strings.Contains(err.Error(), "limit") {
		t.Errorf("error %q does not mention limit", err.Error())
	}
}

func TestCorpusUnsafeFileReference(t *testing.T) {
	manifest := `{
		"schemaVersion": 1, "name": "x", "description": "x",
		"cases": [{"id":"a","kind":"clean","description":"x","patchFile":"../../../etc/passwd","files":[{"path":"a.go","status":"modified","added":1,"deleted":0}],"complete":true,"expected":{"state":"completed","verdict":"clean","findings":[]}}]
	}`
	dir := writeCorpusDir(t, manifest, nil)
	_, err := LoadFile(dir)
	if err == nil {
		t.Fatal("expected error for unsafe file reference")
	}
	if !strings.Contains(err.Error(), "unsafe") {
		t.Errorf("error %q does not mention unsafe", err.Error())
	}
}
