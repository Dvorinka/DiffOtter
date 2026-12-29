package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func TestWave1ProductionNoiseFixes(t *testing.T) {
	t.Run("provider normalizes literal short-label category", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]string{
						"content": `{"findings":[{"severity":"error","category":"short-label","message":"switch falls through","evidence":[{"path":"main.go","side":"new","startLine":1,"endLine":1}]}]}`,
					},
				}},
			})
		}))
		defer srv.Close()
		p, err := NewOpenAICompatible(OpenAIConfig{Endpoint: srv.URL, Model: "test-model"})
		if err != nil {
			t.Fatal(err)
		}
		res, err := p.Review(context.Background(), Request{Patch: []byte("diff --git a/main.go b/main.go\n")})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Findings) != 1 || res.Findings[0].Category != "correctness" {
			t.Fatalf("got findings %+v, want category=correctness", res.Findings)
		}
	})

	t.Run("skips generated dist bundles and test-fixture session secret heuristics", func(t *testing.T) {
		patchText := "" +
			"diff --git a/internal/webui/dist/assets/SetupPage-abc.js b/internal/webui/dist/assets/SetupPage-abc.js\n" +
			"new file mode 100644\n" +
			"--- /dev/null\n" +
			"+++ b/internal/webui/dist/assets/SetupPage-abc.js\n" +
			"@@ -0,0 +1,1 @@\n" +
			"+const hint=\"-----BEGIN PRIVATE KEY-----\";\n" +
			"diff --git a/internal/api/auth_test.go b/internal/api/auth_test.go\n" +
			"new file mode 100644\n" +
			"--- /dev/null\n" +
			"+++ b/internal/api/auth_test.go\n" +
			"@@ -0,0 +1,1 @@\n" +
			"+const sessionSecret = \"supersecretvalue1234\";\n"
		snap := &snapshot.Snapshot{
			Source:   "git",
			Mode:     snapshot.ModeBase,
			Base:     "0000000000000000000000000000000000000001",
			Head:     "0000000000000000000000000000000000000002",
			Complete: true,
			Patch:    []byte(patchText),
			Files: []snapshot.File{
				{Path: "internal/webui/dist/assets/SetupPage-abc.js", Status: snapshot.FileAdded, Added: 1},
				{Path: "internal/api/auth_test.go", Status: snapshot.FileAdded, Added: 1},
			},
		}
		res := Run(context.Background(), snap, Options{})
		if len(res.Findings) != 0 {
			t.Fatalf("expected 0 findings on dist bundle and test fixture, got %+v", res.Findings)
		}
	})

	t.Run("multiline SQL DELETE with WHERE does not trigger false warning", func(t *testing.T) {
		patchText := "" +
			"diff --git a/migrations/0099_cleanup.sql b/migrations/0099_cleanup.sql\n" +
			"new file mode 100644\n" +
			"--- /dev/null\n" +
			"+++ b/migrations/0099_cleanup.sql\n" +
			"@@ -0,0 +1,6 @@\n" +
			"+-- +goose Up\n" +
			"+DELETE FROM temp_sessions\n" +
			"+  WHERE expires_at < NOW();\n" +
			"+UPDATE users\n" +
			"+  SET active = false\n" +
			"+  WHERE deleted_at IS NOT NULL;\n"
		snap := &snapshot.Snapshot{
			Source:   "git",
			Mode:     snapshot.ModeBase,
			Base:     "0000000000000000000000000000000000000001",
			Head:     "0000000000000000000000000000000000000002",
			Complete: true,
			Patch:    []byte(patchText),
			Files: []snapshot.File{
				{Path: "migrations/0099_cleanup.sql", Status: snapshot.FileAdded, Added: 6},
			},
		}
		res := Run(context.Background(), snap, Options{})
		if len(res.Findings) != 0 {
			t.Fatalf("expected 0 findings on scoped multiline SQL, got %+v", res.Findings)
		}
	})

	t.Run("unscoped multiline SQL DELETE still warns", func(t *testing.T) {
		patchText := "" +
			"diff --git a/migrations/0100_wipe.sql b/migrations/0100_wipe.sql\n" +
			"new file mode 100644\n" +
			"--- /dev/null\n" +
			"+++ b/migrations/0100_wipe.sql\n" +
			"@@ -0,0 +1,3 @@\n" +
			"+-- +goose Up\n" +
			"+DELETE FROM temp_sessions\n" +
			"+;\n"
		snap := &snapshot.Snapshot{
			Source:   "git",
			Mode:     snapshot.ModeBase,
			Base:     "0000000000000000000000000000000000000001",
			Head:     "0000000000000000000000000000000000000002",
			Complete: true,
			Patch:    []byte(patchText),
			Files: []snapshot.File{
				{Path: "migrations/0100_wipe.sql", Status: snapshot.FileAdded, Added: 3},
			},
		}
		res := Run(context.Background(), snap, Options{})
		if len(res.Findings) != 1 || res.Findings[0].Severity != review.SeverityWarning || res.Findings[0].Category != "database" {
			t.Fatalf("expected 1 database warning on unscoped DELETE, got %+v", res.Findings)
		}
	})
}
