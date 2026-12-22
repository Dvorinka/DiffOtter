package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEvalWithProviderRecordsUsageAndRedactsKey(t *testing.T) {
	repoDir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "main.go")
	runGit("commit", "-m", "init")
	if err := os.WriteFile(filepath.Join(repoDir, "main.go"), []byte("package main\nfunc main() { println(\"hi\") }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "main.go")
	runGit("commit", "-m", "change")

	const secret = "sk-eval-test-secret-do-not-leak"
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[]}"}}],"usage":{"prompt_tokens":42,"completion_tokens":11,"total_tokens":53}}`))
	}))
	defer srv.Close()

	manifest := map[string]any{
		"schemaVersion": 1,
		"name":          "provider-eval-test",
		"cases": []map[string]any{
			{
				"id":   "clean-case",
				"repo": repoDir,
				"mode": "base",
				"base": "HEAD~1",
				"expect": map[string]any{
					"state":    "completed",
					"verdict":  "clean",
					"findings": []any{},
				},
			},
		},
	}
	workDir := t.TempDir()
	manifestPath := filepath.Join(workDir, "manifest.json")
	ledgerPath := filepath.Join(workDir, "ledger.jsonl")
	exportPath := filepath.Join(workDir, "export.json")
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", secret)
	var stdout, stderr bytes.Buffer
	code := runEval([]string{
		"--manifest", manifestPath,
		"--engine", "diffotter-openweight",
		"--model", "test-model",
		"--provider-url", srv.URL + "/v1/chat/completions",
		"--ledger", ledgerPath,
		"--export", exportPath,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("runEval exit %d: stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if gotAuth != "Bearer "+secret {
		t.Fatalf("expected Bearer auth header, got %q", gotAuth)
	}

	ledgerBytes, err := os.ReadFile(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ledgerBytes), secret) {
		t.Fatal("ledger leaked provider API key")
	}
	var row pilotRow
	if err := json.Unmarshal(bytes.TrimSpace(ledgerBytes), &row); err != nil {
		t.Fatalf("unmarshal ledger row: %v\n%s", err, ledgerBytes)
	}
	if row.Cost.TokenIn != 42 || row.Cost.TokenOut != 11 {
		t.Fatalf("expected token counts 42/11, got in=%d out=%d", row.Cost.TokenIn, row.Cost.TokenOut)
	}
	if !strings.HasPrefix(row.Cost.Basis, "provider:") {
		t.Fatalf("expected provider basis, got %q", row.Cost.Basis)
	}
	exportBytes, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(exportBytes), secret) {
		t.Fatal("export leaked provider API key")
	}
}
