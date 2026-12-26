package suggest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

func addedPatchFor(path string, lines []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n", path, path, path, len(lines))
	for _, l := range lines {
		b.WriteString("+" + l + "\n")
	}
	return b.String()
}

func TestR40SuggestionRulesGitApply(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	cases := []struct {
		name     string
		path     string
		lines    []string
		line     int
		category string
		message  string
		wantText string
	}{
		{
			name:     "world-writable",
			path:     "internal/a.go",
			lines:    []string{"package a", "func f(path string) {", "\tos.Chmod(path, 0o777)", "}"},
			line:     3,
			category: "security",
			message:  "World-writable permission literal (0777) was added.",
			wantText: "os.Chmod(path, 0o755)",
		},
		{
			name:     "k8s-privileged",
			path:     "deploy/k8s/app.yaml",
			lines:    []string{"apiVersion: v1", "kind: Pod", "spec:", "  privileged: true", "  restartPolicy: Always"},
			line:     4,
			category: "security",
			message:  "Container manifest enables privileged or allowPrivilegeEscalation; drop unnecessary privileges.",
			wantText: "privileged: false",
		},
		{
			name:     "gha-write-all",
			path:     ".github/workflows/ci.yml",
			lines:    []string{"name: ci", "on: push", "permissions: write-all", "jobs: {}"},
			line:     3,
			category: "security",
			message:  "Workflow grants permissions: write-all; restrict to least-privilege explicit scopes.",
			wantText: "permissions: read-all",
		},
		{
			name:     "py-yaml-load",
			path:     "scripts/a.py",
			lines:    []string{"def load(raw):", "    data = yaml.load(raw)", "    return data"},
			line:     2,
			category: "security",
			message:  "Unsafe yaml.load() without SafeLoader; use yaml.safe_load() instead.",
			wantText: "yaml.safe_load(raw)",
		},
		{
			name:     "go-tls-min",
			path:     "internal/a.go",
			lines:    []string{"package a", "func f() {", "\tcfg := &tls.Config{MinVersion: tls.VersionTLS10}", "}"},
			line:     3,
			category: "security",
			message:  "Weak TLS MinVersion (SSLv3/TLS 1.0/TLS 1.1) allows downgrade attacks; use tls.VersionTLS12 or newer.",
			wantText: "tls.VersionTLS12",
		},
		{
			name:     "js-postmessage",
			path:     "web/src/frame.ts",
			lines:    []string{"export function send(data: unknown) {", `  window.postMessage(data, "*")`, "}"},
			line:     2,
			category: "security",
			message:  "postMessage uses a wildcard target origin; pass an explicit origin.",
			wantText: "window.postMessage(data, window.location.origin)",
		},
		{
			name:     "js-weak-hash",
			path:     "web/src/h.ts",
			lines:    []string{`import { createHash } from "node:crypto"`, `const h = createHash("md5")`, "export default h"},
			line:     2,
			category: "security",
			message:  "Weak hash algorithm (md5/sha1) in createHash(); use sha256 or stronger.",
			wantText: `createHash("sha256")`,
		},
		{
			name:     "sql-drop-if-exists",
			path:     "migrations/0001.sql",
			lines:    []string{"-- +goose Up", "DROP TABLE users;", "-- +goose Down", "-- noop"},
			line:     2,
			category: "database",
			message:  "DROP TABLE without IF EXISTS in migration up section.",
			wantText: "DROP TABLE IF EXISTS users;",
		},
		{
			name:     "k8s-host-namespace",
			path:     "deploy/k8s/app.yaml",
			lines:    []string{"apiVersion: v1", "kind: Pod", "spec:", "  hostNetwork: true"},
			line:     4,
			category: "security",
			message:  "Container manifest enables a host namespace (hostNetwork/hostPID/hostIPC); keep workloads isolated.",
			wantText: "hostNetwork: false",
		},
		{
			name: "gha-pr-target-ref",
			path: ".github/workflows/ci.yml",
			lines: []string{
				"on:", "  pull_request_target:", "jobs:", "  build:", "    steps:",
				"      - uses: actions/checkout@v4", "        with:",
				"          ref: ${{ github.event.pull_request.head.sha }}",
			},
			line:     8,
			category: "security",
			message:  "pull_request_target workflow checks out untrusted pull request head code; do not check out PR code with target-repository secrets.",
			wantText: "ref: ${{ github.event.pull_request.base.sha }}",
		},
		{
			name:     "py-requests-timeout",
			path:     "scripts/fetch.py",
			lines:    []string{"import requests", "response = requests.get(url)"},
			line:     2,
			category: "reliability",
			message:  "Python requests call omits timeout; pass an explicit timeout to avoid hanging.",
			wantText: "requests.get(url, timeout=10)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed := patch.Parse([]byte(addedPatchFor(tc.path, tc.lines)))
			if len(parsed) != 1 {
				t.Fatalf("parsed %d files, want 1", len(parsed))
			}
			finding := review.Finding{
				ID:       "f_" + tc.name,
				Severity: review.SeverityWarning,
				Category: tc.category,
				Message:  tc.message,
				Evidence: []review.Evidence{{
					Path: tc.path, Side: review.SideNew, StartLine: tc.line, EndLine: tc.line,
				}},
			}
			out := Generate([]review.Finding{finding}, parsed)
			if len(out[0].Suggestions) != 1 {
				t.Fatalf("got %d suggestions, want 1", len(out[0].Suggestions))
			}
			sug := out[0].Suggestions[0]

			dir := t.TempDir()
			run := func(args ...string) string {
				cmd := exec.Command("git", args...)
				cmd.Dir = dir
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
				return string(out)
			}
			run("init", "-q", "-b", "main")
			run("config", "user.email", "test@example.com")
			run("config", "user.name", "Test")
			full := filepath.Join(dir, tc.path)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(strings.Join(tc.lines, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			run("add", tc.path)
			run("commit", "-q", "-m", "fixture")

			apply := exec.Command("git", "apply", "--check", "-")
			apply.Dir = dir
			apply.Stdin = strings.NewReader(sug.Diff)
			if out, err := apply.CombinedOutput(); err != nil {
				t.Fatalf("git apply --check: %v\n%s\ndiff:\n%s", err, out, sug.Diff)
			}
			apply = exec.Command("git", "apply", "-")
			apply.Dir = dir
			apply.Stdin = strings.NewReader(sug.Diff)
			if out, err := apply.CombinedOutput(); err != nil {
				t.Fatalf("git apply: %v\n%s", err, out)
			}
			got, err := os.ReadFile(full)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(got), tc.wantText) {
				t.Fatalf("applied content = %q, want substring %q", string(got), tc.wantText)
			}
		})
	}
}
