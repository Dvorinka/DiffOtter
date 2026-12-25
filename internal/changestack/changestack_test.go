package changestack

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

// multiFilePatch is a realistic multi-layer diff used across the tests.
const multiFilePatch = `diff --git a/internal/store/migrations/0009.sql b/internal/store/migrations/0009.sql
new file mode 100644
--- /dev/null
+++ b/internal/store/migrations/0009.sql
@@ -0,0 +1 @@
+CREATE TABLE t (id text);
diff --git a/api/openapi.yaml b/api/openapi.yaml
--- a/api/openapi.yaml
+++ b/api/openapi.yaml
@@ -10,6 +10,10 @@ paths:
   /v1/snapshots:
     get:
       summary: List snapshots
+  /v1/snapshots/{id}/summary:
+    get:
+      summary: Get snapshot summary
+    post:
+      summary: Recompute summary
diff --git a/web/src/components/Banner.tsx b/web/src/components/Banner.tsx
new file mode 100644
--- /dev/null
+++ b/web/src/components/Banner.tsx
@@ -0,0 +1,3 @@
+export function Banner() {
+  return <div>hi</div>;
+}
diff --git a/internal/engine/run.go b/internal/engine/run.go
--- a/internal/engine/run.go
+++ b/internal/engine/run.go
@@ -1,6 +1,10 @@
 package engine
 
+// Run reviews one snapshot.
+func Run() error {
+	return nil
+}
+
 func helper() {}
diff --git a/internal/engine/run_test.go b/internal/engine/run_test.go
--- a/internal/engine/run_test.go
+++ b/internal/engine/run_test.go
@@ -1,4 +1,6 @@
 package engine
 
+func TestRun(t *testing.T) {}
+
 func helperTest() {}
diff --git a/docs/CLI.md b/docs/CLI.md
--- a/docs/CLI.md
+++ b/docs/CLI.md
@@ -1 +1 @@
-old docs
+new docs
diff --git a/go.mod b/go.mod
--- a/go.mod
+++ b/go.mod
@@ -1,3 +1,4 @@
 module example.com/app
 
 go 1.27
+require example.com/dep v1.0.0
diff --git a/scripts/deploy.py b/scripts/deploy.py
--- a/scripts/deploy.py
+++ b/scripts/deploy.py
@@ -1 +1 @@
-print("old")
+print("new")
`

func computeForTest(t *testing.T, raw string, counts map[string]int, repoRoot string) review.ChangeStack {
	t.Helper()
	stack := Compute(context.Background(), Input{
		Parsed:        patch.Parse([]byte(raw)),
		FindingCounts: counts,
		Complete:      true,
		RepoRoot:      repoRoot,
	})
	if err := review.ValidateChangeStack(&stack); err != nil {
		t.Fatalf("ValidateChangeStack: %v", err)
	}
	return stack
}

func TestComputeDeterministicGroupingEveryFileOnce(t *testing.T) {
	counts := map[string]int{"internal/engine/run.go": 2}
	first := computeForTest(t, multiFilePatch, counts, "")
	second := computeForTest(t, multiFilePatch, counts, "")

	// Determinism: identical JSON across runs.
	a, _ := json.Marshal(first)
	b, _ := json.Marshal(second)
	if string(a) != string(b) {
		t.Fatalf("non-deterministic output:\n%s\n%s", a, b)
	}

	// Every changed file appears exactly once across layers.
	wantPaths := []string{
		"api/openapi.yaml",
		"docs/CLI.md",
		"go.mod",
		"internal/engine/run.go",
		"internal/engine/run_test.go",
		"internal/store/migrations/0009.sql",
		"scripts/deploy.py",
		"web/src/components/Banner.tsx",
	}
	seen := map[string]int{}
	for _, layer := range first.Layers {
		for _, f := range layer.Files {
			seen[f.Path]++
		}
	}
	if len(seen) != len(wantPaths) {
		t.Fatalf("grouped %d files, want %d: %v", len(seen), len(wantPaths), seen)
	}
	for _, p := range wantPaths {
		if seen[p] != 1 {
			t.Errorf("path %q grouped %d times, want exactly 1", p, seen[p])
		}
	}

	// Fixed layer order and lexical files within layers.
	wantLayerOrder := []string{review.ChangeLayerData, review.ChangeLayerAPI, review.ChangeLayerUI, review.ChangeLayerRuntime, review.ChangeLayerTests, review.ChangeLayerDocs}
	var gotOrder []string
	lastOrder := 0
	for _, layer := range first.Layers {
		gotOrder = append(gotOrder, layer.ID)
		if layer.Order <= lastOrder {
			t.Errorf("layer %q order %d not increasing", layer.ID, layer.Order)
		}
		lastOrder = layer.Order
		for i := 1; i < len(layer.Files); i++ {
			if layer.Files[i-1].Path > layer.Files[i].Path {
				t.Errorf("layer %q files not lexical: %q before %q", layer.ID, layer.Files[i-1].Path, layer.Files[i].Path)
			}
		}
	}
	if !reflect.DeepEqual(gotOrder, wantLayerOrder) {
		t.Errorf("layer order = %v, want %v", gotOrder, wantLayerOrder)
	}

	// Layer classification boundaries.
	layerOf := map[string]string{}
	for _, layer := range first.Layers {
		for _, f := range layer.Files {
			layerOf[f.Path] = layer.ID
		}
	}
	wantLayer := map[string]string{
		"internal/store/migrations/0009.sql": review.ChangeLayerData,
		"api/openapi.yaml":                   review.ChangeLayerAPI,
		"web/src/components/Banner.tsx":      review.ChangeLayerUI,
		"internal/engine/run.go":             review.ChangeLayerRuntime,
		"internal/engine/run_test.go":        review.ChangeLayerTests,
		"docs/CLI.md":                        review.ChangeLayerDocs,
		"go.mod":                             review.ChangeLayerDocs,
		"scripts/deploy.py":                  review.ChangeLayerRuntime,
	}
	for p, want := range wantLayer {
		if got := layerOf[p]; got != want {
			t.Errorf("path %q layer = %q, want %q", p, got, want)
		}
	}

	// Finding counts flow into the layer file and aggregate.
	for _, layer := range first.Layers {
		if layer.ID != review.ChangeLayerRuntime {
			continue
		}
		for _, f := range layer.Files {
			if f.Path == "internal/engine/run.go" && f.FindingCount != 2 {
				t.Errorf("run.go findingCount = %d, want 2", f.FindingCount)
			}
		}
		if layer.FindingCount != 2 {
			t.Errorf("runtime layer FindingCount = %d, want 2", layer.FindingCount)
		}
	}

	// Markers.
	for _, layer := range first.Layers {
		for _, f := range layer.Files {
			switch f.Path {
			case "internal/store/migrations/0009.sql":
				if !f.Migration {
					t.Errorf("migration marker missing on %q", f.Path)
				}
			case "internal/engine/run_test.go":
				if !f.Test {
					t.Errorf("test marker missing on %q", f.Path)
				}
			}
		}
	}
}

func TestComputeLayerClassificationBoundaries(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"internal/foo/bar_test.go", review.ChangeLayerTests},
		{"web/src/app.test.ts", review.ChangeLayerTests},
		{"tests/e2e/spec.js", review.ChangeLayerTests},
		{"db/migrations/0001_init.sql", review.ChangeLayerData},
		{"internal/models/user.go", review.ChangeLayerData},
		{"schema/graph.sql", review.ChangeLayerData},
		{"api/openapi.yaml", review.ChangeLayerAPI},
		{"internal/api/handlers.go", review.ChangeLayerAPI},
		{"internal/forge/github/client.go", review.ChangeLayerAPI},
		{"contracts/v1.proto", review.ChangeLayerAPI},
		{"web/src/pages/Home.tsx", review.ChangeLayerUI},
		{"frontend/app.jsx", review.ChangeLayerUI},
		{"styles/site.css", review.ChangeLayerUI},
		{"cmd/app/main.go", review.ChangeLayerRuntime},
		{"internal/engine/run.go", review.ChangeLayerRuntime},
		{"lib/util.py", review.ChangeLayerRuntime},
		{"README.md", review.ChangeLayerDocs},
		{"docs/ARCHITECTURE.md", review.ChangeLayerDocs},
		{".github/workflows/ci.yml", review.ChangeLayerDocs},
		{"Dockerfile", review.ChangeLayerDocs},
		{"package.json", review.ChangeLayerDocs},
		{"Cargo.lock", review.ChangeLayerDocs},
		{"assets/logo.png", review.ChangeLayerDocs},
		{"config/app.yaml", review.ChangeLayerDocs},
	}
	for _, tc := range cases {
		got := classifyLayer(strings.ToLower(tc.path), false)
		if got != tc.want {
			t.Errorf("classifyLayer(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
	// Binary files group under docs/config/assets regardless of extension.
	if got := classifyLayer("blob/weird.xyz", true); got != review.ChangeLayerDocs {
		t.Errorf("binary classifyLayer = %q, want docs", got)
	}
}

func TestComputeGoSymbols(t *testing.T) {
	raw := `diff --git a/internal/foo/foo.go b/internal/foo/foo.go
--- a/internal/foo/foo.go
+++ b/internal/foo/foo.go
@@ -1,4 +1,12 @@
 package foo
 
+// ExportedFunc is new.
+func ExportedFunc() {}
+
+func (s *Service) Method() {}
+
+type NewType struct{}
+
+var NewVar = 1
+const NewConst = 2
+func unexported() {}
 `
	stack := computeForTest(t, raw, nil, "")
	gs := stack.Impact.GoSymbols
	if gs.Status != review.ChangeAnalysisOK {
		t.Fatalf("goSymbols status = %q (%s), want ok", gs.Status, gs.Reason)
	}
	want := map[string]review.ChangeGoSymbol{}
	for _, s := range gs.Symbols {
		want[s.Name] = s
	}
	for _, name := range []string{"ExportedFunc", "Method", "NewType", "NewVar", "NewConst", "unexported"} {
		if _, ok := want[name]; !ok {
			t.Errorf("symbol %q not detected; got %v", name, gs.Symbols)
		}
	}
	if s := want["ExportedFunc"]; s.Kind != "func" || !s.Exported || s.Source != "ast" {
		t.Errorf("ExportedFunc = %+v", s)
	}
	if s := want["Method"]; s.Kind != "method" || s.Receiver != "*Service" {
		t.Errorf("Method = %+v, want method with receiver *Service", s)
	}
	if s := want["NewType"]; s.Kind != "type" || !s.Exported {
		t.Errorf("NewType = %+v", s)
	}
	if s := want["NewVar"]; s.Kind != "var" {
		t.Errorf("NewVar = %+v", s)
	}
	if s := want["NewConst"]; s.Kind != "const" {
		t.Errorf("NewConst = %+v", s)
	}
	if s := want["unexported"]; s.Exported {
		t.Errorf("unexported marked exported: %+v", s)
	}
	// Lines anchor to the new side.
	for _, s := range gs.Symbols {
		if s.Line < 1 {
			t.Errorf("symbol %q has no new-side line: %+v", s.Name, s)
		}
	}
}

func TestComputeGoSymbolsUnparseableHunkExplicit(t *testing.T) {
	// A hunk whose new-side lines are not valid Go in any wrapping and match
	// no declaration pattern must be recorded explicitly, not guessed.
	raw := `diff --git a/internal/foo/foo.go b/internal/foo/foo.go
--- a/internal/foo/foo.go
+++ b/internal/foo/foo.go
@@ -10,3 +10,5 @@
 	if x {
 		y = ))(((
+		z = >>>>>
+		w = }}}\n`
	stack := computeForTest(t, raw, nil, "")
	gs := stack.Impact.GoSymbols
	if len(gs.Unparseable) == 0 {
		t.Fatalf("expected explicit unparseable record, got symbols=%v status=%q", gs.Symbols, gs.Status)
	}
	if gs.Unparseable[0].Reason == "" || gs.Unparseable[0].Path != "internal/foo/foo.go" {
		t.Errorf("unparseable record incomplete: %+v", gs.Unparseable[0])
	}
	if gs.Status != review.ChangeAnalysisPartial {
		t.Errorf("status = %q, want partial", gs.Status)
	}
}

func TestComputeGoSymbolsTrailingCloserRecovery(t *testing.T) {
	// A hunk showing the end of an enclosing function has a trailing context
	// closer that unbalances the function-body wrapper; the bounded recovery
	// (dropping trailing context-only closers, never added lines) must parse
	// it instead of reporting the hunk unparseable.
	raw := `diff --git a/internal/auth/token_cache.go b/internal/auth/token_cache.go
--- a/internal/auth/token_cache.go
+++ b/internal/auth/token_cache.go
@@ -42,6 +42,9 @@ func (c *Cache) Get(key string, now time.Time) (string, bool) {
 	entry, ok := c.entries[key]
 	if !ok {
 		return "", false
 	}
+	// Boundary check: exact expiry stays valid unless strictly before.
+	if entry.ExpiresAt.Before(now) {
+		return "", false
+	}
 	return entry.Value, true
 }
`
	stack := computeForTest(t, raw, nil, "")
	gs := stack.Impact.GoSymbols
	if len(gs.Unparseable) != 0 {
		t.Errorf("trailing-closer hunk must parse via recovery, got unparseable: %+v", gs.Unparseable)
	}
	if gs.Status != review.ChangeAnalysisOK {
		t.Errorf("status = %q (%s), want ok", gs.Status, gs.Reason)
	}
	// No declarations on the added lines: nothing to extract, nothing faked.
	if len(gs.Symbols) != 0 {
		t.Errorf("symbols = %v, want none (added lines are statements)", gs.Symbols)
	}
}

func TestComputeGoSymbolsDeletedFileSkipped(t *testing.T) {
	raw := `diff --git a/internal/foo/old.go b/internal/foo/old.go
deleted file mode 100644
--- a/internal/foo/old.go
+++ /dev/null
@@ -1,3 +0,0 @@
-package foo
-
-func Gone() {}
`
	stack := computeForTest(t, raw, nil, "")
	gs := stack.Impact.GoSymbols
	if gs.DeletedFilesSkipped != 1 {
		t.Errorf("DeletedFilesSkipped = %d, want 1", gs.DeletedFilesSkipped)
	}
	if len(gs.Symbols) != 0 {
		t.Errorf("deleted file produced symbols: %v", gs.Symbols)
	}
}

func TestComputeGoSymbolsNoGoFiles(t *testing.T) {
	stack := computeForTest(t, "diff --git a/docs/a.md b/docs/a.md\n--- a/docs/a.md\n+++ b/docs/a.md\n@@ -1 +1 @@\n-old\n+new\n", nil, "")
	gs := stack.Impact.GoSymbols
	if gs.Status != review.ChangeAnalysisOK {
		t.Errorf("status = %q, want ok", gs.Status)
	}
	if gs.Reason == "" {
		t.Errorf("expected explicit reason for no Go files")
	}
}

func TestComputeAPIOperations(t *testing.T) {
	raw := `diff --git a/api/openapi.yaml b/api/openapi.yaml
--- a/api/openapi.yaml
+++ b/api/openapi.yaml
@@ -1,12 +1,16 @@
 paths:
   /v1/a:
     get:
       summary: A
-  /v1/b:
-    post:
-      summary: B
+  /v1/b:
+    put:
+      summary: B2
+  /v1/c:
+    get:
+      summary: C
 `
	stack := computeForTest(t, raw, nil, "")
	api := stack.Impact.APIOperations
	if api.Status != review.ChangeAnalysisOK {
		t.Fatalf("apiOperations status = %q (%s)", api.Status, api.Reason)
	}
	if len(api.SpecFiles) != 1 || api.SpecFiles[0] != "api/openapi.yaml" {
		t.Fatalf("specFiles = %v", api.SpecFiles)
	}
	got := map[string]string{}
	for _, op := range api.Operations {
		got[op.Method+" "+op.OperationPath] = op.Change
		if op.SpecFile != "api/openapi.yaml" {
			t.Errorf("op specFile = %q", op.SpecFile)
		}
	}
	want := map[string]string{
		"post /v1/b": "removed",
		"put /v1/b":  "added",
		"get /v1/c":  "added",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("operations = %v, want %v", got, want)
	}
}

func TestComputeAPIOperationsModifiedOnBothSides(t *testing.T) {
	raw := `diff --git a/api/openapi.yaml b/api/openapi.yaml
--- a/api/openapi.yaml
+++ b/api/openapi.yaml
@@ -1,6 +1,6 @@
 paths:
   /v1/a:
     get:
-      summary: Old
+      summary: New
 `
	stack := computeForTest(t, raw, nil, "")
	api := stack.Impact.APIOperations
	if len(api.Operations) != 1 {
		t.Fatalf("operations = %v, want 1", api.Operations)
	}
	if api.Operations[0].Change != "modified" || api.Operations[0].Method != "get" || api.Operations[0].OperationPath != "/v1/a" {
		t.Errorf("operation = %+v, want modified get /v1/a", api.Operations[0])
	}
}

func TestComputeAPIOperationsMissingPathKeyExplicit(t *testing.T) {
	// A method key with no preceding path key in the visible hunks must be
	// reported explicitly with an undetermined path.
	raw := `diff --git a/api/openapi.yaml b/api/openapi.yaml
--- a/api/openapi.yaml
+++ b/api/openapi.yaml
@@ -40,3 +40,5 @@
       description: something
+    delete:
+      summary: Orphan
 `
	stack := computeForTest(t, raw, nil, "")
	api := stack.Impact.APIOperations
	if len(api.Unparseable) == 0 {
		t.Fatalf("expected explicit unparseable record, got %+v", api)
	}
	found := false
	for _, u := range api.Unparseable {
		if strings.Contains(u.Reason, "without a preceding path key") {
			found = true
		}
	}
	if !found {
		t.Errorf("unparseable records do not explain the missing path key: %+v", api.Unparseable)
	}
	if api.Status != review.ChangeAnalysisPartial {
		t.Errorf("status = %q, want partial", api.Status)
	}
}

func TestComputeAPIOperationsNoSpecFiles(t *testing.T) {
	stack := computeForTest(t, multiFilePatch, nil, "")
	// multiFilePatch has api/openapi.yaml, so use a docs-only diff instead.
	_ = stack
	docsOnly := computeForTest(t, "diff --git a/docs/a.md b/docs/a.md\n--- a/docs/a.md\n+++ b/docs/a.md\n@@ -1 +1 @@\n-old\n+new\n", nil, "")
	api := docsOnly.Impact.APIOperations
	if api.Status != review.ChangeAnalysisOK {
		t.Errorf("status = %q, want ok", api.Status)
	}
	if !strings.Contains(api.Reason, "no OpenAPI specification files") {
		t.Errorf("reason = %q", api.Reason)
	}
	if len(api.Operations) != 0 {
		t.Errorf("operations = %v, want none", api.Operations)
	}
}

func TestComputeMigrationsConfigSecurityBlastRadius(t *testing.T) {
	raw := `diff --git a/internal/store/migrations/0009.sql b/internal/store/migrations/0009.sql
new file mode 100644
--- /dev/null
+++ b/internal/store/migrations/0009.sql
@@ -0,0 +1 @@
+CREATE TABLE t (id text);
diff --git a/internal/auth/token.go b/internal/auth/token.go
--- a/internal/auth/token.go
+++ b/internal/auth/token.go
@@ -1 +1 @@
-package auth
+package auth2
diff --git a/.github/workflows/ci.yml b/.github/workflows/ci.yml
--- a/.github/workflows/ci.yml
+++ b/.github/workflows/ci.yml
@@ -1 +1 @@
-name: old
+name: new
diff --git a/go.sum b/go.sum
--- a/go.sum
+++ b/go.sum
@@ -1 +1 @@
-old
+new
`
	stack := computeForTest(t, raw, nil, "")

	mig := stack.Impact.Migrations
	if mig.Count != 1 || len(mig.Paths) != 1 || mig.Paths[0] != "internal/store/migrations/0009.sql" {
		t.Errorf("migrations = %+v", mig)
	}

	cs := stack.Impact.ConfigSecurity
	if len(cs.SecurityPaths) != 1 || cs.SecurityPaths[0] != "internal/auth/token.go" {
		t.Errorf("securityPaths = %v", cs.SecurityPaths)
	}
	if len(cs.WorkflowPaths) != 1 || cs.WorkflowPaths[0] != ".github/workflows/ci.yml" {
		t.Errorf("workflowPaths = %v", cs.WorkflowPaths)
	}
	foundConfig := false
	for _, p := range cs.ConfigPaths {
		if p == ".github/workflows/ci.yml" || p == "go.sum" {
			foundConfig = true
		}
	}
	if !foundConfig {
		t.Errorf("configPaths = %v, want workflow or go.sum", cs.ConfigPaths)
	}

	br := stack.Impact.BlastRadius
	if br.DependencyFileCount < 2 {
		t.Errorf("dependencyFileCount = %d, want >= 2 (go.sum, workflow)", br.DependencyFileCount)
	}
	kinds := map[string]bool{}
	for _, d := range br.DependencyFiles {
		kinds[d.Kind] = true
	}
	if !kinds["go_sum"] || !kinds["workflow"] {
		t.Errorf("dependency kinds = %v", kinds)
	}
	if br.SecuritySensitiveCount != 1 || br.WorkflowCount != 1 {
		t.Errorf("blast counts = %+v", br)
	}
	if br.Summary == "" {
		t.Errorf("blast radius summary is empty")
	}
}

func TestComputeUnsupportedLanguages(t *testing.T) {
	stack := computeForTest(t, multiFilePatch, nil, "")
	if len(stack.Unsupported) == 0 {
		t.Fatalf("expected unsupported language records for .py and .tsx")
	}
	langs := map[string]int{}
	for _, u := range stack.Unsupported {
		langs[u.Language] = u.Files
		if u.Reason == "" {
			t.Errorf("unsupported %q has no reason", u.Language)
		}
	}
	if langs[".py"] != 1 {
		t.Errorf(".py count = %d, want 1", langs[".py"])
	}
	if langs[".tsx"] != 1 {
		t.Errorf(".tsx count = %d, want 1", langs[".tsx"])
	}
	// Go files are analysed, never listed as unsupported.
	if _, ok := langs[".go"]; ok {
		t.Errorf(".go must not be listed as unsupported")
	}
}

func TestComputeDirectDependentsNoLocalCheckout(t *testing.T) {
	stack := computeForTest(t, multiFilePatch, nil, "")
	dd := stack.Impact.DirectDependents
	if dd.Status != review.ChangeAnalysisNotAnalysed {
		t.Errorf("status = %q, want not_analysed", dd.Status)
	}
	if dd.Reason == "" {
		t.Errorf("not_analysed requires an explicit reason")
	}
	if len(dd.GoDependents) != 0 || len(dd.APIConsumers) != 0 {
		t.Errorf("no-local run must not invent dependents: %+v", dd)
	}
	if dd.Caps.MaxFiles <= 0 || dd.Caps.MaxBytes <= 0 {
		t.Errorf("caps must be recorded: %+v", dd.Caps)
	}
}

func TestComputeDirectDependentsLocalRepo(t *testing.T) {
	root := t.TempDir()
	writeFile := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("go.mod", "module example.com/app\n\ngo 1.27\n")
	writeFile("internal/engine/run.go", "package engine\n\nfunc Run() {}\n")
	writeFile("internal/api/handlers.go", `package api

import (
	"example.com/app/internal/engine"
)

func Handle() { engine.Run() }
`)
	writeFile("internal/other/other.go", "package other\n\nfunc Other() {}\n")
	writeFile("web/src/client.ts", `export async function loadSummary(id: string) {
  return fetch("/v1/snapshots/" + id + "/summary");
}
`)
	// Skipped directories must not be scanned.
	writeFile("node_modules/dep/index.go", "package dep\n")
	writeFile("vendor/v/v.go", "package v\n")

	raw := `diff --git a/internal/engine/run.go b/internal/engine/run.go
--- a/internal/engine/run.go
+++ b/internal/engine/run.go
@@ -1,2 +1,4 @@
 package engine
 
+// Run reviews.
+func Run() {}
diff --git a/api/openapi.yaml b/api/openapi.yaml
--- a/api/openapi.yaml
+++ b/api/openapi.yaml
@@ -1,4 +1,6 @@
 paths:
   /v1/snapshots/{id}/summary:
     get:
       summary: Old
+      description: New
 `
	stack := computeForTest(t, raw, nil, root)
	dd := stack.Impact.DirectDependents
	if dd.Status != review.ChangeAnalysisOK && dd.Status != review.ChangeAnalysisPartial {
		t.Fatalf("status = %q (%s)", dd.Status, dd.Reason)
	}
	if dd.GoStatus != review.ChangeAnalysisOK {
		t.Errorf("goStatus = %q (%s)", dd.GoStatus, dd.GoReason)
	}
	if len(dd.GoDependents) != 1 {
		t.Fatalf("goDependents = %+v, want exactly the api handler", dd.GoDependents)
	}
	dep := dd.GoDependents[0]
	if dep.File != "internal/api/handlers.go" || dep.Imports != "example.com/app/internal/engine" {
		t.Errorf("dependent = %+v", dep)
	}
	// The unchanged package and skipped dirs must not appear.
	for _, d := range dd.GoDependents {
		if strings.Contains(d.File, "node_modules") || strings.Contains(d.File, "vendor") || d.File == "internal/other/other.go" {
			t.Errorf("unexpected dependent %+v", d)
		}
	}
	// API consumer: the parameterized path {id} matches the client template.
	if dd.APIStatus != review.ChangeAnalysisOK {
		t.Errorf("apiStatus = %q (%s)", dd.APIStatus, dd.APIReason)
	}
	if len(dd.APIConsumers) != 1 {
		t.Fatalf("apiConsumers = %+v, want the web client reference", dd.APIConsumers)
	}
	consumer := dd.APIConsumers[0]
	if consumer.File != "web/src/client.ts" || consumer.OperationPath != "/v1/snapshots/{id}/summary" || consumer.Line != 2 {
		t.Errorf("consumer = %+v", consumer)
	}
	if consumer.Evidence == "" {
		t.Errorf("consumer evidence is empty")
	}
	if dd.FilesScanned == 0 {
		t.Errorf("filesScanned = 0")
	}
}

func TestComputeDirectDependentsScanCaps(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.go", "b.go", "c.go"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("package x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-package x\n+package y\n"
	stack := Compute(context.Background(), Input{
		Parsed:       patch.Parse([]byte(raw)),
		Complete:     true,
		RepoRoot:     root,
		MaxScanFiles: 1,
		MaxScanBytes: 1 << 20,
	})
	dd := stack.Impact.DirectDependents
	if !dd.Truncated {
		t.Errorf("expected truncation with MaxScanFiles=1 over 4 files")
	}
	if dd.Status != review.ChangeAnalysisPartial {
		t.Errorf("status = %q, want partial", dd.Status)
	}
	if !stack.Truncated || len(stack.TruncationReasons) == 0 {
		t.Errorf("stack truncation not recorded: %+v", stack)
	}
}

func TestComputeIncompleteCaveat(t *testing.T) {
	stack := Compute(context.Background(), Input{
		Parsed:            patch.Parse([]byte(multiFilePatch)),
		Complete:          false,
		IncompleteReasons: []string{"patch too large"},
	})
	if stack.Complete {
		t.Errorf("Complete = true, want false")
	}
	found := false
	for _, line := range stack.Explain {
		if strings.Contains(line.Text, "Caveat") && strings.Contains(line.Text, "incomplete") {
			found = true
		}
	}
	if !found {
		t.Errorf("explain lines lack the incomplete caveat: %v", stack.Explain)
	}
	if err := review.ValidateChangeStack(&stack); err != nil {
		t.Fatalf("ValidateChangeStack: %v", err)
	}
}

func TestComputeExplainGroundedCitations(t *testing.T) {
	stack := computeForTest(t, multiFilePatch, map[string]int{"internal/engine/run.go": 1}, "")
	if len(stack.Explain) == 0 {
		t.Fatalf("no explain lines")
	}
	// Every citation references a real changed path.
	changed := map[string]bool{}
	for _, layer := range stack.Layers {
		for _, f := range layer.Files {
			changed[f.Path] = true
		}
	}
	for _, line := range stack.Explain {
		if strings.TrimSpace(line.Text) == "" {
			t.Errorf("empty explain line")
		}
		for _, c := range line.Citations {
			if !changed[c.Path] {
				t.Errorf("citation %q is not a changed path", c.Path)
			}
		}
	}
	// The explain mentions layers, symbols and the not-analysed dependents.
	joined := ""
	for _, line := range stack.Explain {
		joined += line.Text + "\n"
	}
	for _, want := range []string{"review layer", "Go symbol impact", "Direct dependents not analysed"} {
		if !strings.Contains(joined, want) {
			t.Errorf("explain missing %q:\n%s", want, joined)
		}
	}
}

func TestComputeEmptyPatch(t *testing.T) {
	stack := computeForTest(t, "", nil, "")
	if len(stack.Layers) != 0 {
		t.Errorf("layers = %v, want none", stack.Layers)
	}
	if len(stack.Explain) == 0 {
		t.Errorf("expected an explain line for the empty stack")
	}
	if err := review.ValidateChangeStack(&stack); err != nil {
		t.Fatalf("ValidateChangeStack: %v", err)
	}
}

func TestComputeDuplicatePatchEntriesGroupedOnce(t *testing.T) {
	raw := `diff --git a/internal/a.go b/internal/a.go
--- a/internal/a.go
+++ b/internal/a.go
@@ -1 +1 @@
-package a
+package a2
diff --git a/internal/a.go b/internal/a.go
--- a/internal/a.go
+++ b/internal/a.go
@@ -1 +1 @@
-package a
+package a3
`
	stack := computeForTest(t, raw, nil, "")
	count := 0
	for _, layer := range stack.Layers {
		for _, f := range layer.Files {
			if f.Path == "internal/a.go" {
				count++
			}
		}
	}
	if count != 1 {
		t.Errorf("duplicate patch entry grouped %d times, want 1", count)
	}
	if !stack.Truncated {
		t.Errorf("duplicate entry must record an explicit reason")
	}
}
