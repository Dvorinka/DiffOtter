package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func initEvalRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "config", "user.name", "DiffOtter Test")
	git(t, dir, "config", "user.email", "diffotter@example.invalid")
	git(t, dir, "config", "commit.gpgsign", "false")
	git(t, dir, "config", "core.autocrlf", "false")
}

func TestEvalManifestPassingCases(t *testing.T) {
	clearProviderEnv(t)
	workspace := t.TempDir()
	conflictRepo := filepath.Join(workspace, "conflict")
	initEvalRepo(t, conflictRepo)
	writeFile(t, conflictRepo, "a.txt", "one\n")
	commitAll(t, conflictRepo, "initial")
	writeFile(t, conflictRepo, "a.txt", "one\n<<<<<<< HEAD\n")

	cleanRepo := filepath.Join(workspace, "clean")
	initEvalRepo(t, cleanRepo)
	writeFile(t, cleanRepo, "b.txt", "one\n")
	commitAll(t, cleanRepo, "initial")
	writeFile(t, cleanRepo, "b.txt", "one\ntwo\n")

	baseRepo := filepath.Join(workspace, "base")
	initEvalRepo(t, baseRepo)
	writeFile(t, baseRepo, "c.txt", "one\n")
	commitAll(t, baseRepo, "initial")
	git(t, baseRepo, "checkout", "-q", "-b", "feature")
	writeFile(t, baseRepo, "c.txt", "one\n<<<<<<< HEAD\n")
	commitAll(t, baseRepo, "conflict on branch")

	manifest := filepath.Join(workspace, "manifest.json")
	writeFile(t, workspace, "manifest.json", `{
		"schemaVersion": 1,
		"name": "local-smoke",
		"cases": [
			{
				"id": "conflict",
				"repo": "conflict",
				"expect": {
					"state": "completed",
					"verdict": "needs_attention",
					"findings": [
						{"severity": "error", "category": "merge-conflict", "path": "a.txt", "side": "new", "startLine": 2}
					]
				}
			},
			{
				"id": "clean",
				"repo": "clean",
				"expect": {"verdict": "clean", "findings": []}
			},
			{
				"id": "branch-conflict",
				"repo": "base",
				"mode": "base",
				"base": "main",
				"expect": {
					"verdict": "needs_attention",
					"findings": [
						{"severity": "error", "category": "merge-conflict", "path": "c.txt", "startLine": 2, "endLine": 2}
					]
				}
			}
		]
	}`)

	code, out, errOut := runCLI(t, workspace, "eval", "--manifest", manifest, "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("eval json: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var report evalReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("eval report invalid: %v\n%s", err, out)
	}
	if !report.OK || report.Name != "local-smoke" || report.Summary != (evalSummary{
		Cases: 3, Passed: 3, Matched: 2,
	}) {
		t.Fatalf("eval report = %+v", report)
	}
	if len(report.Cases) != 3 {
		t.Fatalf("cases = %+v", report.Cases)
	}
	for i, c := range report.Cases {
		if c.Status != "pass" || c.RunID == "" || len(c.Differences) != 0 ||
			c.Missed == nil || c.Unexpected == nil || len(c.Missed) != 0 || len(c.Unexpected) != 0 {
			t.Fatalf("case[%d] = %+v", i, c)
		}
	}
	if report.Cases[0].Matched != 1 || report.Cases[1].Matched != 0 || report.Cases[2].Matched != 1 {
		t.Fatalf("matched counts = %+v", report.Cases)
	}

	code, out, errOut = runCLI(t, workspace, "eval", "--manifest", manifest)
	if code != 0 || errOut != "" {
		t.Fatalf("eval text: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{
		"DiffOtter eval: local-smoke",
		"cases: 3 (passed 3, failed 0, errors 0)",
		"findings: matched 2, missed 0, unexpected 0",
		"PASS conflict (state completed, verdict needs_attention)",
		"result: passed",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("eval text missing %q:\n%s", want, out)
		}
	}
}

func TestEvalManifestFailuresAndErrorsAreExplicit(t *testing.T) {
	clearProviderEnv(t)
	workspace := t.TempDir()
	repo := filepath.Join(workspace, "repo")
	initEvalRepo(t, repo)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "one\n<<<<<<< HEAD\n")

	writeFile(t, workspace, "manifest.json", `{
		"schemaVersion": 1,
		"name": "mixed",
		"cases": [
			{
				"id": "wrong-expectation",
				"repo": "repo",
				"expect": {
					"verdict": "clean",
					"findings": [
						{"severity": "error", "category": "merge-conflict", "path": "a.txt", "startLine": 3}
					]
				}
			},
			{
				"id": "missing-repo",
				"repo": "does-not-exist",
				"expect": {"findings": []}
			}
		]
	}`)
	code, out, errOut := runCLI(t, workspace, "eval", "--manifest", "manifest.json", "--format", "json")
	if code != 1 || errOut != "" {
		t.Fatalf("eval mismatch: code=%d stderr=%q", code, errOut)
	}
	var report evalReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("eval report invalid: %v\n%s", err, out)
	}
	if report.OK || report.Summary != (evalSummary{
		Cases: 2, Failed: 1, Errors: 1, Missed: 1, Unexpected: 1,
	}) {
		t.Fatalf("summary = %+v ok=%v", report.Summary, report.OK)
	}
	failed := report.Cases[0]
	if failed.Status != "fail" || len(failed.Missed) != 1 || len(failed.Unexpected) != 1 {
		t.Fatalf("failed case = %+v", failed)
	}
	joined := strings.Join(failed.Differences, " | ")
	for _, want := range []string{
		"verdict: expected clean, got needs_attention",
		"missing finding: [error] merge-conflict a.txt (new) line 3",
		"unexpected finding: [error] merge-conflict a.txt (new) line 2",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("differences %q missing %q", joined, want)
		}
	}
	errored := report.Cases[1]
	if errored.Status != "error" || errored.RunID != "" || len(errored.Differences) != 1 ||
		!strings.Contains(errored.Differences[0], "capture failed") {
		t.Fatalf("errored case = %+v", errored)
	}

	code, out, errOut = runCLI(t, workspace, "eval", "--manifest", "manifest.json")
	if code != 1 || errOut != "" || !strings.Contains(out, "FAIL wrong-expectation") ||
		!strings.Contains(out, "ERROR missing-repo") || !strings.Contains(out, "result: failed") {
		t.Fatalf("eval text failure: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestEvalManifestPolicyDiscoveryAndExplicitConfig(t *testing.T) {
	clearProviderEnv(t)
	workspace := t.TempDir()
	repo := filepath.Join(workspace, "repo")
	initEvalRepo(t, repo)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "one\n<<<<<<< HEAD\n")
	writeFile(t, repo, ".diffotter.json", `{
		"schemaVersion": 1,
		"suppressions": [{"category": "merge-conflict", "reason": "fixture"}]
	}`)
	writeFile(t, workspace, "manifest.json", `{
		"schemaVersion": 1,
		"cases": [
			{
				"id": "suppressed",
				"repo": "repo",
				"expect": {"verdict": "clean", "findings": []}
			}
		]
	}`)

	code, out, errOut := runCLI(t, workspace, "eval", "--manifest", "manifest.json", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("eval with repo policy: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var report evalReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("eval report invalid: %v", err)
	}
	if !report.OK || report.Summary.Passed != 1 {
		t.Fatalf("repo policy report = %+v", report)
	}

	// An explicit policy replaces discovery, so the finding becomes active again.
	explicit := filepath.Join(workspace, "explicit.json")
	writeFile(t, workspace, "explicit.json", `{"schemaVersion": 1}`)
	code, out, errOut = runCLI(
		t, workspace, "eval", "--manifest", "manifest.json", "--config", explicit, "--format", "json",
	)
	if code != 1 || errOut != "" {
		t.Fatalf("eval with explicit policy: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("eval report invalid: %v", err)
	}
	if report.OK || report.Summary.Unexpected != 1 {
		t.Fatalf("explicit policy report = %+v", report)
	}
}

func TestEvalManifestValidationAndInputErrors(t *testing.T) {
	clearProviderEnv(t)
	workspace := t.TempDir()
	writeFile(t, workspace, "valid.json", `{"schemaVersion":1,"cases":[{"id":"x","repo":".","expect":{"findings":[]}}]}`)

	cases := []struct {
		name string
		data string
		want string
	}{
		{"empty", "", "file is empty"},
		{"malformed", "{", "invalid eval manifest"},
		{"unknown field", `{"schemaVersion":1,"cases":[{"id":"x","repo":".","extra":true}]}`, "unknown field"},
		{"trailing", `{"schemaVersion":1,"cases":[]} {}`, "trailing data"},
		{"missing schema", `{"cases":[{"id":"x","repo":"."}]}`, "schemaVersion 0"},
		{"no cases", `{"schemaVersion":1,"cases":[]}`, "at least one case"},
		{"missing id", `{"schemaVersion":1,"cases":[{"repo":"."}]}`, "id is required"},
		{"duplicate id", `{"schemaVersion":1,"cases":[{"id":"x","repo":"."},{"id":"x","repo":"."}]}`, "duplicated"},
		{"missing repo", `{"schemaVersion":1,"cases":[{"id":"x"}]}`, "repo is required"},
		{"bad mode", `{"schemaVersion":1,"cases":[{"id":"x","repo":".","mode":"tree"}]}`, "mode"},
		{"base on working tree", `{"schemaVersion":1,"cases":[{"id":"x","repo":".","base":"main"}]}`, "base is only valid"},
		{"missing base", `{"schemaVersion":1,"cases":[{"id":"x","repo":".","mode":"base"}]}`, "base is required"},
		{"bad state", `{"schemaVersion":1,"cases":[{"id":"x","repo":".","expect":{"state":"stale"}}]}`, "expect.state"},
		{"bad verdict", `{"schemaVersion":1,"cases":[{"id":"x","repo":".","expect":{"verdict":"ok"}}]}`, "expect.verdict"},
		{"bad severity", `{"schemaVersion":1,"cases":[{"id":"x","repo":".","expect":{"findings":[{"severity":"fatal","category":"c","path":"a","startLine":1}]}}]}`, "severity"},
		{"missing category", `{"schemaVersion":1,"cases":[{"id":"x","repo":".","expect":{"findings":[{"severity":"error","path":"a","startLine":1}]}}]}`, "category is required"},
		{"missing path", `{"schemaVersion":1,"cases":[{"id":"x","repo":".","expect":{"findings":[{"severity":"error","category":"c","startLine":1}]}}]}`, "path is required"},
		{"bad side", `{"schemaVersion":1,"cases":[{"id":"x","repo":".","expect":{"findings":[{"severity":"error","category":"c","path":"a","side":"left","startLine":1}]}}]}`, "side"},
		{"bad start line", `{"schemaVersion":1,"cases":[{"id":"x","repo":".","expect":{"findings":[{"severity":"error","category":"c","path":"a","startLine":0}]}}]}`, "startLine"},
		{"bad end line", `{"schemaVersion":1,"cases":[{"id":"x","repo":".","expect":{"findings":[{"severity":"error","category":"c","path":"a","startLine":2,"endLine":1}]}}]}`, "endLine"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeFile(t, workspace, "bad.json", tc.data)
			code, out, errOut := runCLI(t, workspace, "eval", "--manifest", "bad.json")
			if code != 2 || out != "" || !strings.Contains(errOut, tc.want) {
				t.Fatalf("eval bad manifest: code=%d stdout=%q stderr=%q, want %q", code, out, errOut, tc.want)
			}
		})
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"eval"}, "--manifest is required"},
		{[]string{"eval", "--manifest="}, "--manifest requires a non-empty path"},
		{[]string{"eval", "--manifest", "valid.json", "extra"}, "unexpected argument"},
		{[]string{"eval", "--manifest", "valid.json", "--format", "xml"}, "unsupported format"},
		{[]string{"eval", "--manifest", "valid.json", "--config="}, "--config requires a non-empty path"},
		{[]string{"eval", "--manifest", "missing.json"}, "eval manifest"},
		{[]string{"eval", "--manifest", "valid.json", "--config", "missing-policy.json"}, "policy"},
	} {
		code, _, errOut := runCLI(t, workspace, tc.args...)
		if code != 2 || !strings.Contains(errOut, tc.want) {
			t.Fatalf("args %v: code=%d stderr=%q, want %q", tc.args, code, errOut, tc.want)
		}
	}
	code, out, errOut := runCLI(t, workspace, "help", "eval")
	if code != 0 || errOut != "" || !strings.Contains(out, "Usage: diffotter eval") {
		t.Fatalf("help eval: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestEvalEdgeCases(t *testing.T) {
	clearProviderEnv(t)
	workspace := t.TempDir()

	// Binary file: should be skipped, clean verdict, no findings.
	binaryRepo := filepath.Join(workspace, "binary")
	initEvalRepo(t, binaryRepo)
	writeFile(t, binaryRepo, "a.txt", "one\n")
	commitAll(t, binaryRepo, "initial")
	writeFile(t, binaryRepo, "image.png", "\x89PNG\r\n\x1a\nbinary-payload")

	// Empty diff: no changes at all, clean verdict.
	emptyRepo := filepath.Join(workspace, "empty")
	initEvalRepo(t, emptyRepo)
	writeFile(t, emptyRepo, "a.txt", "one\n")
	commitAll(t, emptyRepo, "initial")

	// Deleted lines only: deterministic checks inspect added lines only, so
	// removing lines produces no findings; clean verdict.
	deletedRepo := filepath.Join(workspace, "deleted")
	initEvalRepo(t, deletedRepo)
	writeFile(t, deletedRepo, "a.txt", "one\ntwo\nthree\n")
	commitAll(t, deletedRepo, "initial")
	writeFile(t, deletedRepo, "a.txt", "one\nthree\n")

	// Secret: an AWS access key added on a new line produces a secret error.
	secretRepo := filepath.Join(workspace, "secret")
	initEvalRepo(t, secretRepo)
	writeFile(t, secretRepo, "a.txt", "one\n")
	commitAll(t, secretRepo, "initial")
	writeFile(t, secretRepo, "a.txt", "one\nAKIAIOSFODNN7EXAMPLE\n")

	// Staged mode: change is staged, review staged scope.
	stagedRepo := filepath.Join(workspace, "staged")
	initEvalRepo(t, stagedRepo)
	writeFile(t, stagedRepo, "a.txt", "one\n")
	commitAll(t, stagedRepo, "initial")
	writeFile(t, stagedRepo, "a.txt", "one\n<<<<<<< HEAD\n")
	git(t, stagedRepo, "add", "a.txt")

	manifest := filepath.Join(workspace, "manifest.json")
	writeFile(t, workspace, "manifest.json", `{
		"schemaVersion": 1,
		"name": "edge-cases",
		"cases": [
			{
				"id": "binary-file",
				"repo": "binary",
				"expect": {"state": "completed", "verdict": "clean", "findings": []}
			},
			{
				"id": "empty-diff",
				"repo": "empty",
				"expect": {"state": "completed", "verdict": "clean", "findings": []}
			},
			{
				"id": "deleted-lines",
				"repo": "deleted",
				"expect": {"state": "completed", "verdict": "clean", "findings": []}
			},
			{
				"id": "secret-detected",
				"repo": "secret",
				"expect": {
					"state": "completed",
					"verdict": "needs_attention",
					"findings": [
						{"severity": "error", "category": "secret", "path": "a.txt", "side": "new", "startLine": 2}
					]
				}
			},
			{
				"id": "staged-conflict",
				"repo": "staged",
				"mode": "staged",
				"expect": {
					"state": "completed",
					"verdict": "needs_attention",
					"findings": [
						{"severity": "error", "category": "merge-conflict", "path": "a.txt", "side": "new", "startLine": 2}
					]
				}
			}
		]
	}`)

	code, out, errOut := runCLI(t, workspace, "eval", "--manifest", manifest, "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("eval edge cases: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var report evalReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("eval report invalid: %v\n%s", err, out)
	}
	if !report.OK || report.Summary != (evalSummary{
		Cases: 5, Passed: 5, Matched: 2,
	}) {
		t.Fatalf("summary = %+v ok=%v", report.Summary, report.OK)
	}
	if len(report.Cases) != 5 {
		t.Fatalf("cases = %+v", report.Cases)
	}
	for i, c := range report.Cases {
		if c.Status != "pass" || c.RunID == "" || len(c.Differences) != 0 ||
			c.Missed == nil || c.Unexpected == nil || len(c.Missed) != 0 || len(c.Unexpected) != 0 {
			t.Fatalf("case[%d] %q = %+v", i, c.ID, c)
		}
	}
	matched := map[string]int{}
	for _, c := range report.Cases {
		matched[c.ID] = c.Matched
	}
	if matched["binary-file"] != 0 || matched["empty-diff"] != 0 || matched["deleted-lines"] != 0 ||
		matched["secret-detected"] != 1 || matched["staged-conflict"] != 1 {
		t.Fatalf("matched counts = %+v", matched)
	}
}

func TestEvalMultipleFindingCategoriesInOneFile(t *testing.T) {
	clearProviderEnv(t)
	workspace := t.TempDir()
	repo := filepath.Join(workspace, "repo")
	initEvalRepo(t, repo)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "one\n<<<<<<< HEAD\nAKIAIOSFODNN7EXAMPLE\n=======\n>>>>>>>\n")

	manifest := filepath.Join(workspace, "manifest.json")
	writeFile(t, workspace, "manifest.json", `{
		"schemaVersion": 1,
		"name": "multi-category",
		"cases": [
			{
				"id": "conflict-and-secret",
				"repo": "repo",
				"expect": {
					"state": "completed",
					"verdict": "needs_attention",
					"findings": [
						{"severity": "error", "category": "merge-conflict", "path": "a.txt", "side": "new", "startLine": 2},
						{"severity": "error", "category": "secret", "path": "a.txt", "side": "new", "startLine": 3},
						{"severity": "error", "category": "merge-conflict", "path": "a.txt", "side": "new", "startLine": 5}
					]
				}
			}
		]
	}`)

	code, out, errOut := runCLI(t, workspace, "eval", "--manifest", manifest, "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("eval multi-category: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var report evalReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("eval report invalid: %v\n%s", err, out)
	}
	if !report.OK || report.Summary != (evalSummary{Cases: 1, Passed: 1, Matched: 3}) {
		t.Fatalf("summary = %+v ok=%v", report.Summary, report.OK)
	}
	if len(report.Cases) != 1 || report.Cases[0].Status != "pass" {
		t.Fatalf("case = %+v", report.Cases)
	}
}

func TestEvalSubdirectoryChange(t *testing.T) {
	clearProviderEnv(t)
	workspace := t.TempDir()
	repo := filepath.Join(workspace, "repo")
	initEvalRepo(t, repo)
	if err := os.MkdirAll(filepath.Join(repo, "sub", "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, repo, "sub/dir/a.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "sub/dir/a.txt", "one\n<<<<<<< HEAD\n")

	manifest := filepath.Join(workspace, "manifest.json")
	writeFile(t, workspace, "manifest.json", `{
		"schemaVersion": 1,
		"name": "subdirectory",
		"cases": [
			{
				"id": "nested-conflict",
				"repo": "repo",
				"expect": {
					"state": "completed",
					"verdict": "needs_attention",
					"findings": [
						{"severity": "error", "category": "merge-conflict", "path": "sub/dir/a.txt", "side": "new", "startLine": 2}
					]
				}
			}
		]
	}`)

	code, out, errOut := runCLI(t, workspace, "eval", "--manifest", manifest, "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("eval subdirectory: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var report evalReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("eval report invalid: %v\n%s", err, out)
	}
	if !report.OK || report.Summary != (evalSummary{Cases: 1, Passed: 1, Matched: 1}) {
		t.Fatalf("summary = %+v ok=%v", report.Summary, report.OK)
	}
	if len(report.Cases) != 1 || report.Cases[0].Status != "pass" {
		t.Fatalf("case = %+v", report.Cases)
	}
}
