package engine

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func addedFilePatch(path string, lines []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n", path, path, path, len(lines))
	for _, line := range lines {
		b.WriteString("+" + line + "\n")
	}
	return b.String()
}

func runAddedFile(t *testing.T, path string, lines []string) []review.Finding {
	t.Helper()
	patchText := addedFilePatch(path, lines)
	snap := testSnapshot(patchText, snapshot.File{Path: path, Status: snapshot.FileAdded, Added: len(lines)})
	res := Run(context.Background(), snap, Options{})
	validateResult(t, res)
	return res.Findings
}

func assertFindingAt(t *testing.T, findings []review.Finding, line int, want string) {
	t.Helper()
	for _, f := range findings {
		if len(f.Evidence) > 0 && f.Evidence[0].StartLine == line {
			if strings.Contains(f.Message, want) {
				return
			}
			t.Fatalf("line %d message = %q, want substring %q", line, f.Message, want)
		}
	}
	t.Fatalf("missing finding at line %d containing %q; findings=%+v", line, want, findings)
}

func TestR40NewAnalyzersPositive(t *testing.T) {
	cases := []struct {
		name  string
		path  string
		lines []string
		line  int
		want  string
	}{
		{
			name:  "hardcoded-session-secret",
			path:  "internal/config/session.go",
			lines: []string{"package config", `var JWT_SECRET = "synthetic-signing-key-000111"`},
			line:  2,
			want:  "Hardcoded session",
		},
		{
			name: "go-default-client-and-template-and-defer-close",
			path: "internal/svc/client.go",
			lines: []string{
				"package svc",
				`import ("html/template"; "net/http"; "os")`,
				"func Run(name string) {",
				"  _, _ = http.Get(name)",
				"  _, _ = http.DefaultClient.Head(name)",
				"  _ = template.HTML(name)",
				"  f, _ := os.Create(name)",
				"  defer f.Close()",
				"}",
			},
			line: 4,
			want: "http.DefaultClient",
		},
		{
			name:  "python-eval-exec",
			path:  "scripts/run.py",
			lines: []string{"def run(expr):", "    return eval(expr)"},
			line:  2,
			want:  "Python eval()",
		},
		{
			name:  "python-requests-timeout",
			path:  "scripts/fetch.py",
			lines: []string{"import requests", "response = requests.get(url)"},
			line:  2,
			want:  "requests call omits timeout",
		},
		{
			name:  "python-extractall",
			path:  "scripts/unpack.py",
			lines: []string{"import tarfile", "tar.extractall(dest)"},
			line:  2,
			want:  "extractall()",
		},
		{
			name:  "sql-add-column",
			path:  "migrations/0011_users.sql",
			lines: []string{"-- +goose Up", "ALTER TABLE users ADD COLUMN role TEXT NOT NULL;"},
			line:  2,
			want:  "ADD COLUMN NOT NULL",
		},
		{
			name:  "docker-env-secret",
			path:  "deploy/Dockerfile",
			lines: []string{"FROM alpine:3.20", "ENV API_TOKEN=synthetic-literal-token-000111"},
			line:  2,
			want:  "literal secret",
		},
		{
			name:  "docker-add-remote",
			path:  "deploy/Dockerfile",
			lines: []string{"FROM alpine:3.20", "ADD https://example.com/tool.tar.gz /tmp/tool.tar.gz"},
			line:  2,
			want:  "remote URL",
		},
		{
			name: "gha-pull-request-target",
			path: ".github/workflows/ci.yml",
			lines: []string{
				"on:",
				"  pull_request_target:",
				"jobs:",
				"  build:",
				"    steps:",
				"      - uses: actions/checkout@v4",
				"        with:",
				"          ref: ${{ github.event.pull_request.head.sha }}",
			},
			line: 8,
			want: "pull_request_target workflow",
		},
		{
			name:  "k8s-host-namespace",
			path:  "deploy/k8s/app.yaml",
			lines: []string{"apiVersion: v1", "kind: Pod", "spec:", "  hostNetwork: true"},
			line:  4,
			want:  "host namespace",
		},
		{
			name:  "k8s-host-path",
			path:  "deploy/k8s/app.yaml",
			lines: []string{"apiVersion: v1", "kind: Pod", "volumes:", "  - hostPath:", "      path: /var/run"},
			line:  4,
			want:  "hostPath",
		},
		{
			name:  "js-postmessage",
			path:  "web/src/frame.ts",
			lines: []string{"const send = (data: unknown) => {", `  window.postMessage(data, "*")`, "}"},
			line:  2,
			want:  "wildcard target origin",
		},
		{
			name:  "js-weak-hash",
			path:  "web/src/hash.ts",
			lines: []string{"import { createHash } from 'node:crypto'", "export const h = (x: string) => createHash('md5').update(x).digest('hex')"},
			line:  2,
			want:  "Weak hash algorithm",
		},
		{
			name:  "rust-shell-command",
			path:  "src/runner.rs",
			lines: []string{"use std::process::Command;", `fn run() { Command::new("sh"); }`},
			line:  2,
			want:  "Rust Command::new",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings := runAddedFile(t, tc.path, tc.lines)
			assertFindingAt(t, findings, tc.line, tc.want)
		})
	}
}

func TestR40NewGoASTAnalyzersLines(t *testing.T) {
	lines := []string{
		"package svc",
		`import ("html/template"; "net/http"; "os")`,
		"func Run(name string) {",
		"  _, _ = http.Get(name)",
		"  _, _ = template.HTML(name)",
		"  f, _ := os.Create(name)",
		"  defer f.Close()",
		"}",
	}
	findings := runAddedFile(t, "internal/svc/client.go", lines)
	assertFindingAt(t, findings, 4, "http.DefaultClient")
	assertFindingAt(t, findings, 5, "template.HTML/JS")
	assertFindingAt(t, findings, 7, "deferred f.Close()")
}

func TestR40NewAnalyzersFalsePositiveTraps(t *testing.T) {
	// Placeholder secrets, commented code, safe alternatives, tests, and
	// SQL down blocks must not produce findings.
	clean := []struct {
		path  string
		lines []string
	}{
		{"internal/config/session.go", []string{"package config", `var JWT_SECRET = "placeholder-change-me"`, `// JWT_SECRET = "synthetic-commented-000111"`}},
		{"scripts/run.py", []string{"# eval(user_input)", "result = ast.literal_eval(raw)", "model.eval()", "cursor.execute('select 1')", "requests.get(url, timeout=5)"}},
		{"migrations/0012_safe.sql", []string{"-- +goose Up", "ALTER TABLE users ADD COLUMN role TEXT NOT NULL DEFAULT 'member';", "-- +goose Down", "ALTER TABLE users DROP COLUMN role;"}},
		{"deploy/Dockerfile", []string{"FROM alpine:3.20", "ARG API_TOKEN", "ENV API_TOKEN=${API_TOKEN}", "ENV API_TOKEN=placeholder", "COPY tool.tar.gz /tmp/tool.tar.gz"}},
		{"deploy/k8s/app.yaml", []string{"apiVersion: v1", "# hostPath: /var/run", "spec:", "  hostNetwork: false", "  containers: []"}},
		{"web/src/safe.ts", []string{"window.postMessage(data, window.location.origin)", "createHash('sha256').update(x)"}},
		{"src/runner.rs", []string{`// Command::new("sh")`, `fn run() { Command::new("git"); }`}},
		{"internal/svc/client_test.go", []string{"package svc", `import ("html/template"; "net/http")`, "func TestRun() { http.Get(\"x\"); _ = template.HTML(\"x\") }"}},
		{".github/workflows/pr.yml", []string{"on:", "  pull_request:", "jobs:", "  build:", "    steps:", "      - uses: actions/checkout@v4", "        with:", "          ref: ${{ github.event.pull_request.head.sha }}"}},
	}
	for _, tc := range clean {
		t.Run(tc.path, func(t *testing.T) {
			findings := runAddedFile(t, tc.path, tc.lines)
			if len(findings) != 0 {
				t.Fatalf("unexpected findings on trap fixture %s: %+v", tc.path, findings)
			}
		})
	}
}
