package cli

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func clearProviderEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DIFFOTTER_PROVIDER_URL", "")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "")
}

func localJSONCommand(output string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(output))
	return "sh -c 'cat >/dev/null; printf %s " + encoded + " | base64 -d'"
}

func decodeReview(t *testing.T, out string) review.Result {
	t.Helper()
	var result review.Result
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("stdout is not a review result: %v\n%s", err, out)
	}
	if err := review.Validate(result); err != nil {
		t.Fatalf("review result failed validation: %v\n%s", err, out)
	}
	return result
}

func TestReviewWorkingTreeFormatsAndExitCodes(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.go", "package a\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.go", "package a\n<<<<<<< HEAD\n")

	code, out, errOut := runCLI(t, repo, "review", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("review json: code=%d stderr=%q", code, errOut)
	}
	result := decodeReview(t, out)
	if result.State != review.StateCompleted || result.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("state/verdict = %s/%s", result.State, result.Verdict)
	}
	if result.Snapshot.Mode != snapshot.ModeWorkingTree || result.Snapshot.Source != "git" {
		t.Fatalf("snapshot ref = %+v", result.Snapshot)
	}
	if result.Coverage.FilesSeen != 1 || result.Coverage.FilesAnalyzed != 1 || len(result.Coverage.Skipped) != 0 {
		t.Fatalf("coverage = %+v", result.Coverage)
	}
	if len(result.Findings) != 1 {
		t.Fatalf("findings = %+v", result.Findings)
	}
	finding := result.Findings[0]
	if finding.Severity != review.SeverityError || finding.Category != "merge-conflict" {
		t.Fatalf("finding = %+v", finding)
	}
	if len(finding.Evidence) != 1 || finding.Evidence[0].Path != "a.go" ||
		finding.Evidence[0].Side != review.SideNew || finding.Evidence[0].StartLine != 2 {
		t.Fatalf("evidence = %+v", finding.Evidence)
	}

	code2, out2, errOut2 := runCLI(t, repo, "review", "--format", "json")
	if code2 != 0 || errOut2 != "" {
		t.Fatalf("second review: code=%d stderr=%q", code2, errOut2)
	}
	if decodeReview(t, out2).RunID != result.RunID {
		t.Fatalf("runId changed across identical reviews")
	}

	code, out, errOut = runCLI(t, repo, "review", "--format", "markdown")
	if code != 0 || errOut != "" {
		t.Fatalf("review markdown: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{
		"# DiffOtter review",
		"- **State:** `completed`",
		"- **Verdict:** `needs_attention`",
		"### 1. `error` - `merge-conflict`",
		"- `a.go` (`new`), line 2",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("markdown output missing %q:\n%s", want, out)
		}
	}

	code, out, errOut = runCLI(t, repo, "review", "--format", "text")
	if code != 0 || errOut != "" {
		t.Fatalf("review text: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{
		"DiffOtter review",
		"state: completed",
		"verdict: needs_attention",
		"findings: 1",
		"1. [error] merge-conflict",
		"evidence: a.go (new) line 2",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("text output missing %q:\n%s", want, out)
		}
	}

	code, out, errOut = runCLI(t, repo, "review", "--format", "json", "--fail-on", "error")
	if code != 1 || errOut != "" {
		t.Fatalf("fail-on error: code=%d stderr=%q", code, errOut)
	}
	if decodeReview(t, out).State != review.StateCompleted {
		t.Fatalf("threshold run did not preserve completed JSON result")
	}
	code, _, _ = runCLI(t, repo, "review", "--format", "json", "--fail-on", "warning")
	if code != 1 {
		t.Fatalf("fail-on warning code = %d, want 1", code)
	}
	code, _, _ = runCLI(t, repo, "review", "--format", "json", "--fail-on", "none")
	if code != 0 {
		t.Fatalf("fail-on none code = %d, want 0", code)
	}
}

func TestReviewCleanTextAndHelp(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "clean.txt", "clean\n")
	commitAll(t, repo, "initial")

	code, out, errOut := runCLI(t, repo, "review")
	if code != 0 || errOut != "" {
		t.Fatalf("clean review: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{
		"state: completed", "verdict: clean", "coverage: 0 of 0 files analyzed",
		"findings: 0", "No findings.",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("clean text output missing %q:\n%s", want, out)
		}
	}

	dir := t.TempDir()
	code, out, errOut = runCLI(t, dir, "help", "review")
	if code != 0 || errOut != "" || !strings.Contains(out, "Usage: diffotter review") {
		t.Fatalf("help review: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, dir, "review", "--help")
	if code != 0 || out != "" || !strings.Contains(errOut, "Usage: diffotter review") {
		t.Fatalf("review --help: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestReviewScopesPathFiltersAndUnborn(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "base.txt", "base\n")
	writeFile(t, repo, "work.txt", "clean\n")
	commitAll(t, repo, "base")
	git(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, repo, "feature.txt", "token = \"ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789\"\n")
	commitAll(t, repo, "feature")

	// Unstaged work on a tracked file and an untracked file.
	writeFile(t, repo, "work.txt", "clean\n<<<<<<< HEAD\n")
	writeFile(t, repo, "untracked.txt", "<<<<<<< HEAD\n")

	code, out, errOut := runCLI(t, repo, "review", "--base", "main", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("base review: code=%d stderr=%q", code, errOut)
	}
	baseResult := decodeReview(t, out)
	if baseResult.Snapshot.Mode != snapshot.ModeBase {
		t.Fatalf("base snapshot mode = %q", baseResult.Snapshot.Mode)
	}
	if baseResult.Coverage.FilesSeen != 1 || len(baseResult.Findings) != 1 ||
		baseResult.Findings[0].Evidence[0].Path != "feature.txt" {
		t.Fatalf("base result = %+v", baseResult)
	}

	code, out, errOut = runCLI(t, repo, "review", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("working tree review: code=%d stderr=%q", code, errOut)
	}
	working := decodeReview(t, out)
	if working.Snapshot.Mode != snapshot.ModeWorkingTree || working.Coverage.FilesSeen != 1 ||
		len(working.Findings) != 1 || working.Findings[0].Evidence[0].Path != "work.txt" {
		t.Fatalf("working tree result = %+v", working)
	}
	if strings.Contains(out, "untracked.txt") {
		t.Fatalf("working tree review leaked untracked file:\n%s", out)
	}

	// Stage work.txt and a new file, but leave an unstaged modification to base.txt.
	writeFile(t, repo, "new.txt", "token = \"ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789\"\n")
	git(t, repo, "add", "work.txt", "new.txt")
	writeFile(t, repo, "base.txt", "unstaged change\n<<<<<<< HEAD\n")

	code, out, errOut = runCLI(t, repo, "review", "--staged", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("staged review: code=%d stderr=%q", code, errOut)
	}
	staged := decodeReview(t, out)
	if staged.Snapshot.Mode != snapshot.ModeStaged || staged.Coverage.FilesSeen != 2 ||
		len(staged.Findings) != 2 {
		t.Fatalf("staged result = %+v", staged)
	}
	for _, finding := range staged.Findings {
		if finding.Evidence[0].Path == "base.txt" {
			t.Fatalf("staged review included unstaged base.txt")
		}
	}

	code, out, errOut = runCLI(t, repo, "review", "--staged", "--format", "json", "--", "new.txt")
	if code != 0 || errOut != "" {
		t.Fatalf("staged filtered review: code=%d stderr=%q", code, errOut)
	}
	filtered := decodeReview(t, out)
	if filtered.Coverage.FilesSeen != 1 || len(filtered.Findings) != 1 ||
		filtered.Findings[0].Evidence[0].Path != "new.txt" {
		t.Fatalf("filtered result = %+v", filtered)
	}

	for _, args := range [][]string{
		{"review", "--staged", "--base", "main"},
		{"review", "--working-tree", "--staged"},
		{"review", "--working-tree", "--base", "main"},
	} {
		code, out, errOut = runCLI(t, repo, args...)
		if code != 2 || out != "" || !strings.Contains(errOut, "mutually exclusive") {
			t.Fatalf("selector conflict %v: code=%d stdout=%q stderr=%q", args, code, out, errOut)
		}
	}
	code, out, errOut = runCLI(t, repo, "review", "--base", "missing", "--format", "json")
	if code != 2 || out != "" || !strings.Contains(errOut, "git fetch") {
		t.Fatalf("missing base: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	unborn := newTestRepo(t)
	writeFile(t, unborn, "first.txt", "<<<<<<< HEAD\n")
	git(t, unborn, "add", "first.txt")
	code, out, errOut = runCLI(t, unborn, "review", "--staged", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("unborn staged review: code=%d stderr=%q", code, errOut)
	}
	unbornResult := decodeReview(t, out)
	if !unbornResult.Snapshot.Unborn || unbornResult.Snapshot.Head != "" ||
		unbornResult.Coverage.FilesSeen != 1 || len(unbornResult.Findings) != 1 {
		t.Fatalf("unborn result = %+v", unbornResult)
	}
}

func TestReviewInvalidConfigAndDiagnostics(t *testing.T) {
	clearProviderEnv(t)
	dir := t.TempDir()
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"bad format", []string{"review", "--format", "xml"}, "unsupported format"},
		{"bad fail-on", []string{"review", "--fail-on", "fatal"}, "unsupported --fail-on"},
		{"negative working tree", []string{"review", "--working-tree=false"}, "does not accept false"},
		{"empty base", []string{"review", "--base="}, "base ref is required"},
		{"missing selector value", []string{"review", "--base"}, "flag needs an argument"},
		{"empty model", []string{"review", "--model="}, "non-empty model name"},
		{"empty local command", []string{"review", "--local-command="}, "non-empty command"},
		{"local command timeout without command", []string{"review", "--local-command-timeout", "5s"}, "requires --local-command"},
		{"local command timeout zero", []string{"review", "--local-command", "cat", "--local-command-timeout", "0s"}, "must be positive"},
		{"local command timeout negative", []string{"review", "--local-command", "cat", "--local-command-timeout", "-1s"}, "must be positive"},
		{"local command and model", []string{"review", "--local-command", "cat", "--model", "m"}, "mutually exclusive"},
		{"local command with provider url", []string{"review", "--local-command", "cat", "--provider-url", "http://127.0.0.1:9/v1"}, "requires --model"},
		{"pr with local command", []string{"review", "--pr", "octo/repo#1", "--local-command", "cat"}, "cannot be combined"},
		{"pr with local command timeout", []string{"review", "--pr", "octo/repo#1", "--local-command-timeout", "5s"}, "cannot be combined"},
		{"url without model", []string{"review", "--provider-url", "http://127.0.0.1:9/v1"}, "requires --model"},
		{"model without endpoint", []string{"review", "--model", "m"}, "provider endpoint is required"},
		{"invalid provider url", []string{"review", "--model", "m", "--provider-url", "http://example.test/v1"}, "invalid provider config"},
		{"bad timeout", []string{"review", "--model", "m", "--provider-url", "https://example.test/v1", "--provider-timeout", "0s"}, "timeout must be positive"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := runCLI(t, dir, tc.args...)
			if code != 2 || out != "" || !strings.Contains(errOut, tc.want) {
				t.Fatalf("code=%d stdout=%q stderr=%q, want code 2 and %q", code, out, errOut, tc.want)
			}
		})
	}
}

func TestReviewIncompleteSnapshotAndCaptureErrors(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	original := captureSnapshot
	t.Cleanup(func() { captureSnapshot = original })

	captureSnapshot = func(snapshot.Options) (*snapshot.Snapshot, error) {
		return &snapshot.Snapshot{
			Source:            "git",
			Mode:              snapshot.ModeWorkingTree,
			Base:              "base-commit",
			Head:              "head-commit",
			PatchDigest:       "sha256:partial",
			Complete:          false,
			IncompleteReasons: []string{"working tree or index changed during capture"},
			Files:             []snapshot.File{{Path: "a.txt", Status: snapshot.FileModified}},
		}, nil
	}
	code, out, errOut := runCLI(t, repo, "review", "--format", "json")
	if code != 3 || errOut != "" {
		t.Fatalf("incomplete review: code=%d stderr=%q", code, errOut)
	}
	result := decodeReview(t, out)
	if result.State != review.StateIncomplete || result.Verdict != review.VerdictUnknown ||
		len(result.IncompleteReasons) != 1 || result.IncompleteReasons[0] != "working tree or index changed during capture" {
		t.Fatalf("incomplete result = %+v", result)
	}
	if result.Coverage.FilesAnalyzed != 0 || len(result.Coverage.Skipped) != 1 ||
		result.Coverage.Skipped[0].Reason != "snapshot_incomplete" {
		t.Fatalf("incomplete coverage = %+v", result.Coverage)
	}

	captureSnapshot = func(snapshot.Options) (*snapshot.Snapshot, error) {
		return nil, errors.New("git unavailable")
	}
	code, out, errOut = runCLI(t, repo, "review", "--format", "json")
	if code != 3 || out != "" || !strings.Contains(errOut, "git unavailable") {
		t.Fatalf("capture failure: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	captureSnapshot = func(snapshot.Options) (*snapshot.Snapshot, error) {
		return nil, &snapshot.InputError{Msg: "not a git work tree"}
	}
	code, out, errOut = runCLI(t, repo, "review", "--format", "json")
	if code != 2 || out != "" || !strings.Contains(errOut, "not a git work tree") {
		t.Fatalf("capture input error: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

type failingWriter struct {
	written int
	err     error
}

func (w *failingWriter) Write(p []byte) (int, error) {
	w.written += len(p)
	return 0, w.err
}

func TestReviewOutputFailureAndRendererSanitization(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "a\n")
	commitAll(t, repo, "initial")

	original := captureSnapshot
	t.Cleanup(func() { captureSnapshot = original })
	captureSnapshot = func(snapshot.Options) (*snapshot.Snapshot, error) {
		return &snapshot.Snapshot{
			Source:      "git",
			Mode:        snapshot.ModeWorkingTree,
			Base:        "base",
			Head:        "head",
			PatchDigest: "sha256:test",
			Complete:    true,
			Patch:       []byte(""),
			Files:       []snapshot.File{},
		}, nil
	}

	t.Chdir(repo)
	failing := &failingWriter{err: errors.New("disk full")}
	var errOut strings.Builder
	code := runReview([]string{"--format", "json"}, failing, &errOut)
	if code != 3 || !strings.Contains(errOut.String(), "write review: disk full") {
		t.Fatalf("write failure: code=%d stderr=%q", code, errOut.String())
	}

	snap := &snapshot.Snapshot{
		Source: "git", Mode: snapshot.ModeBase, Base: "base", Head: "head",
		PatchDigest: "sha256:test", Complete: true,
		Files: []snapshot.File{{Path: "dir/we`ird.txt", Status: snapshot.FileModified}},
	}
	_ = snap
	result := review.Result{
		SchemaVersion: 1, RunID: "run_x",
		Snapshot: snapshot.Ref{Source: "git", Mode: snapshot.ModeBase, Base: "base", Head: "head", PatchDigest: "sha256:test"},
		State:    review.StateCompleted, Verdict: review.VerdictNeedsAttention,
		Coverage:       review.Coverage{FilesSeen: 1, FilesAnalyzed: 1, Skipped: []review.SkippedFile{}},
		PolicyRevision: "test",
		Findings: []review.Finding{{
			ID: "f1", Severity: review.SeverityWarning, Category: "cat`egory",
			Message: "bad <script>alert(1)</script>\x1b[31m [link](https://x)",
			Evidence: []review.Evidence{{
				Path: "dir/we`ird|name.go", Side: review.SideNew, StartLine: 2, EndLine: 4,
			}},
		}},
		Publication: review.Publication{State: review.PublicationNotRequested},
	}
	if err := review.Validate(result); err != nil {
		t.Fatal(err)
	}
	text := renderReviewText(result)
	if strings.Contains(text, "\x1b") || !strings.Contains(text, "bad <script>alert(1)</script>?[31m") {
		t.Fatalf("text sanitization failed:\n%s", text)
	}
	if !strings.Contains(text, "evidence: dir/we`ird|name.go (new) lines 2-4") {
		t.Fatalf("text evidence missing:\n%s", text)
	}
	markdown := renderReviewMarkdown(result)
	if strings.Contains(markdown, "\x1b") || strings.Contains(markdown, "<script>") ||
		!strings.Contains(markdown, "&lt;script&gt;") {
		t.Fatalf("markdown sanitization failed:\n%s", markdown)
	}
	if !strings.Contains(markdown, "`` dir/we`ird|name.go `` (`new`), lines 2-4") {
		t.Fatalf("markdown path code fence missing:\n%s", markdown)
	}
	if !strings.Contains(markdown, `\[link\](https://x)`) {
		t.Fatalf("markdown escaping missing:\n%s", markdown)
	}
}

func TestReviewExplicitProviderEndToEnd(t *testing.T) {
	clearProviderEnv(t)
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "provider-secret-key")

	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "one\ntwo\n")

	var calls int
	var gotAuth string
	var gotModel string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotAuth = r.Header.Get("Authorization")
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode provider request: %v", err)
		}
		gotModel = body.Model
		if len(body.Messages) != 2 || !strings.Contains(body.Messages[1].Content, "+two") {
			t.Errorf("provider prompt missing patch: %+v", body.Messages)
		}
		content := `{"findings":[{"severity":"warning","category":"correctness","message":"Check the new value.","evidence":[{"path":"a.txt","side":"new","startLine":2,"endLine":2}]}]}`
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
		})
	}))
	defer server.Close()

	// Provider URL comes from the environment; --model explicitly opts in.
	t.Setenv("DIFFOTTER_PROVIDER_URL", server.URL)
	code, out, errOut := runCLI(t, repo, "review", "--format", "json", "--model", "env-model", "--fail-on", "warning")
	if code != 1 {
		t.Fatalf("provider review code = %d, stderr = %q", code, errOut)
	}
	for _, want := range []string{
		"provider request: POST " + server.URL,
		"model env-model",
		"API key from DIFFOTTER_PROVIDER_API_KEY attached",
	} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("provider notice %q missing %q", errOut, want)
		}
	}
	if strings.Contains(errOut, "provider-secret-key") {
		t.Fatalf("stderr leaked API key: %q", errOut)
	}
	result := decodeReview(t, out)
	if result.State != review.StateCompleted || result.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("provider result = %+v", result)
	}
	if len(result.Findings) != 1 {
		t.Fatalf("findings = %+v", result.Findings)
	}
	finding := result.Findings[0]
	if !strings.HasPrefix(finding.ID, "provider_") || finding.Severity != review.SeverityWarning ||
		finding.Message != "Check the new value." || finding.Evidence[0].Path != "a.txt" ||
		finding.Evidence[0].Side != review.SideNew || finding.Evidence[0].StartLine != 2 {
		t.Fatalf("provider finding = %+v", finding)
	}
	if calls != 1 || gotAuth != "Bearer provider-secret-key" || gotModel != "env-model" {
		t.Fatalf("provider request: calls=%d auth=%q model=%q", calls, gotAuth, gotModel)
	}

	// A higher threshold does not fail the run, and stdout remains valid JSON.
	code, out, errOut = runCLI(t, repo, "review", "--format", "json", "--model", "env-model", "--fail-on", "error")
	if code != 0 || !strings.Contains(errOut, "provider request:") {
		t.Fatalf("provider error threshold: code=%d stderr=%q", code, errOut)
	}
	if decodeReview(t, out).Verdict != review.VerdictNeedsAttention {
		t.Fatalf("provider threshold result missing finding")
	}

	// An ambient endpoint alone never enables a provider.
	t.Setenv("DIFFOTTER_PROVIDER_URL", "")
	before := calls
	code, out, errOut = runCLI(t, repo, "review", "--format", "json")
	if code != 0 || errOut != "" || calls != before {
		t.Fatalf("offline review: code=%d stderr=%q calls=%d/%d", code, errOut, calls, before)
	}
	if decodeReview(t, out).State != review.StateCompleted {
		t.Fatalf("offline result not completed")
	}

	t.Setenv("DIFFOTTER_PROVIDER_URL", server.URL)
	code, out, errOut = runCLI(t, repo, "review", "--format", "json", "--model", "env-model")
	if code != 0 || !strings.Contains(errOut, "provider request:") {
		t.Fatalf("provider success with default threshold: code=%d stderr=%q", code, errOut)
	}
	if result := decodeReview(t, out); result.State != review.StateCompleted || result.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("provider default threshold result = %+v", result)
	}
}

func TestReviewLocalCommandProviderEndToEnd(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "one\ntwo\n")

	output := `{
		"schemaVersion": 1,
		"status": "completed",
		"findings": [
			{
				"severity": "warning",
				"category": "correctness",
				"message": "Check the new value.",
				"file": "a.txt",
				"side": "new",
				"startLine": 2,
				"endLine": 2
			}
		],
		"coverage": {"filesSeen": 1, "filesAnalyzed": 1, "skipped": []},
		"incompleteReasons": []
	}`
	command := localJSONCommand(output)
	code, out, errOut := runCLI(t, repo, "review", "--format", "json",
		"--local-command", command, "--local-command-timeout", "5s", "--fail-on", "warning")
	if code != 1 {
		t.Fatalf("local-command review code = %d, stdout=%q stderr=%q", code, out, errOut)
	}
	for _, want := range []string{
		"provider request: local-command:",
		"(timeout 5s)",
		"sends snapshot identifiers and the",
	} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("local-command notice %q missing %q", errOut, want)
		}
	}
	result := decodeReview(t, out)
	if result.State != review.StateCompleted || result.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("local-command result = %+v", result)
	}
	if len(result.Findings) != 1 {
		t.Fatalf("findings = %+v", result.Findings)
	}
	finding := result.Findings[0]
	if !strings.HasPrefix(finding.ID, "provider_") || finding.Severity != review.SeverityWarning ||
		finding.Message != "Check the new value." || finding.Evidence[0].Path != "a.txt" ||
		finding.Evidence[0].Side != review.SideNew || finding.Evidence[0].StartLine != 2 {
		t.Fatalf("local-command finding = %+v", finding)
	}

	// The default timeout is reported when --local-command-timeout is omitted.
	code, out, errOut = runCLI(t, repo, "review", "--format", "json", "--local-command", command)
	if code != 0 || !strings.Contains(errOut, "(timeout 1m0s)") {
		t.Fatalf("local-command default timeout: code=%d stderr=%q out=%q", code, errOut, out)
	}
	if decodeReview(t, out).State != review.StateCompleted {
		t.Fatalf("local-command default timeout result not completed")
	}

	// A failing local command fails the review result without leaking stderr to stdout.
	failing := "sh -c 'echo boom >&2; exit 1'"
	code, out, errOut = runCLI(t, repo, "review", "--format", "json", "--local-command", failing)
	if code != 3 || !strings.Contains(errOut, "provider request: local-command:") {
		t.Fatalf("failing local command: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	failed := decodeReview(t, out)
	if failed.State != review.StateFailed || len(failed.IncompleteReasons) != 1 ||
		!strings.Contains(failed.IncompleteReasons[0], "local-command command failed") {
		t.Fatalf("failed local-command result = %+v", failed)
	}

	// status "failed" fails closed even on exit 0 with empty incompleteReasons.
	statusFailed := localJSONCommand(`{"schemaVersion":1,"status":"failed","findings":[],"coverage":{"filesSeen":1,"filesAnalyzed":0,"skipped":[]},"incompleteReasons":[]}`)
	code, out, _ = runCLI(t, repo, "review", "--format", "json", "--local-command", statusFailed)
	if code != 3 {
		t.Fatalf("status failed: code=%d out=%q", code, out)
	}
	failedStatusRes := decodeReview(t, out)
	if failedStatusRes.State != review.StateFailed || failedStatusRes.Verdict != review.VerdictUnknown {
		t.Fatalf("status failed result = %+v", failedStatusRes)
	}

	// status "incomplete" with empty reasons still produces incomplete/unknown.
	statusIncomplete := localJSONCommand(`{"schemaVersion":1,"status":"incomplete","findings":[],"coverage":{"filesSeen":1,"filesAnalyzed":1,"skipped":[]},"incompleteReasons":[]}`)
	code, out, _ = runCLI(t, repo, "review", "--format", "json", "--local-command", statusIncomplete)
	if code != 3 {
		t.Fatalf("status incomplete: code=%d out=%q", code, out)
	}
	incStatusRes := decodeReview(t, out)
	if incStatusRes.State != review.StateIncomplete || incStatusRes.Verdict != review.VerdictUnknown || len(incStatusRes.IncompleteReasons) == 0 {
		t.Fatalf("status incomplete result = %+v", incStatusRes)
	}
}

func TestReviewProviderFailureReturnsFailedResult(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "one\ntwo\n")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("upstream error with internal details"))
	}))
	defer server.Close()

	code, out, errOut := runCLI(
		t, repo, "review", "--format", "json",
		"--model", "m", "--provider-url", server.URL, "--fail-on", "warning",
	)
	if code != 3 {
		t.Fatalf("provider failure code = %d, stderr=%q", code, errOut)
	}
	if !strings.Contains(errOut, "provider request:") || strings.Contains(errOut, "internal details") {
		t.Fatalf("unexpected provider stderr: %q", errOut)
	}
	result := decodeReview(t, out)
	if result.State != review.StateFailed || result.Verdict != review.VerdictUnknown ||
		len(result.IncompleteReasons) != 1 || !strings.Contains(result.IncompleteReasons[0], "HTTP 502") {
		t.Fatalf("failed result = %+v", result)
	}
	if strings.Contains(out, "internal details") {
		t.Fatalf("provider error body leaked into result")
	}
}

func TestReviewProviderEvidenceLossIsIncomplete(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "one\ntwo\n")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content := `{"findings":[{"severity":"warning","category":"correctness","message":"Unanchored.","evidence":[{"path":"a.txt","side":"new","startLine":99,"endLine":99}]}]}`
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
		})
	}))
	defer server.Close()

	code, out, errOut := runCLI(t, repo, "review", "--format", "json", "--model", "m", "--provider-url", server.URL)
	if code != 3 || !strings.Contains(errOut, "provider request:") {
		t.Fatalf("evidence loss: code=%d stderr=%q", code, errOut)
	}
	result := decodeReview(t, out)
	if result.State != review.StateIncomplete || result.Verdict != review.VerdictUnknown {
		t.Fatalf("evidence loss result = %+v", result)
	}
	if len(result.Findings) != 0 || len(result.IncompleteReasons) != 1 ||
		!strings.Contains(result.IncompleteReasons[0], "unresolved evidence") {
		t.Fatalf("evidence loss details = %+v", result)
	}
}

func TestReviewSARIFOutput(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "clean.txt", "clean\n")
	writeFile(t, repo, "dir with space/secret.txt", "placeholder\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "clean.txt", "clean\n<<<<<<< HEAD\n")
	writeFile(t, repo, "dir with space/secret.txt", "key=ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789\n")

	code, out, errOut := runCLI(t, repo, "review", "--format", "sarif")
	if code != 0 || errOut != "" {
		t.Fatalf("review sarif: code=%d stderr=%q", code, errOut)
	}
	var log struct {
		Version string `json:"version"`
		Schema  string `json:"$schema"`
		Runs    []struct {
			Tool struct {
				Driver struct {
					Name  string `json:"name"`
					Rules []struct {
						ID                   string `json:"id"`
						DefaultConfiguration struct {
							Level string `json:"level"`
						} `json:"defaultConfiguration"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Invocations []struct {
				ExecutionSuccessful        bool `json:"executionSuccessful"`
				ToolExecutionNotifications []struct {
					Level   string `json:"level"`
					Message struct {
						Text string `json:"text"`
					} `json:"message"`
				} `json:"toolExecutionNotifications"`
			} `json:"invocations"`
			Results []struct {
				RuleID  string `json:"ruleId"`
				Level   string `json:"level"`
				Message struct {
					Text string `json:"text"`
				} `json:"message"`
				Locations []struct {
					PhysicalLocation struct {
						ArtifactLocation struct {
							URI string `json:"uri"`
						} `json:"artifactLocation"`
						Region struct {
							StartLine int `json:"startLine"`
							EndLine   int `json:"endLine"`
						} `json:"region"`
						Properties map[string]string `json:"properties"`
					} `json:"physicalLocation"`
				} `json:"locations"`
				PartialFingerprints map[string]string `json:"partialFingerprints"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(out), &log); err != nil {
		t.Fatalf("sarif is not valid JSON: %v\n%s", err, out)
	}
	if log.Version != "2.1.0" || log.Schema != sarifSchemaURL || len(log.Runs) != 1 {
		t.Fatalf("sarif header = %+v", log)
	}
	run := log.Runs[0]
	if run.Tool.Driver.Name != "DiffOtter" || len(run.Invocations) != 1 || !run.Invocations[0].ExecutionSuccessful {
		t.Fatalf("sarif tool/invocation = %+v", run)
	}
	if len(run.Tool.Driver.Rules) != 2 || run.Tool.Driver.Rules[0].ID != "merge-conflict" ||
		run.Tool.Driver.Rules[0].DefaultConfiguration.Level != "error" ||
		run.Tool.Driver.Rules[1].ID != "secret" {
		t.Fatalf("sarif rules = %+v", run.Tool.Driver.Rules)
	}
	if len(run.Results) != 2 {
		t.Fatalf("sarif results = %+v", run.Results)
	}
	first := run.Results[0]
	if first.RuleID != "merge-conflict" || first.Level != "error" || len(first.Locations) != 1 {
		t.Fatalf("first sarif result = %+v", first)
	}
	loc := first.Locations[0].PhysicalLocation
	if loc.ArtifactLocation.URI != "clean.txt" || loc.Region.StartLine != 2 || loc.Region.EndLine != 2 ||
		loc.Properties["diffotterSide"] != "new" {
		t.Fatalf("first sarif location = %+v", loc)
	}
	second := run.Results[1]
	if second.RuleID != "secret" || second.Locations[0].PhysicalLocation.ArtifactLocation.URI != "dir%20with%20space/secret.txt" {
		t.Fatalf("second sarif result = %+v", second)
	}
	if !strings.HasPrefix(second.PartialFingerprints["diffotterFinding/v1"], "local_") {
		t.Fatalf("sarif fingerprint = %+v", second.PartialFingerprints)
	}

	// A clean review emits an empty results array, not null.
	writeFile(t, repo, "clean.txt", "clean\n")
	if err := os.Remove(filepath.Join(repo, "dir with space/secret.txt")); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, repo, "review", "--format", "sarif")
	if code != 0 || errOut != "" {
		t.Fatalf("clean sarif: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, `"results": []`) || !strings.Contains(out, `"rules": []`) {
		t.Fatalf("clean sarif should emit empty arrays:\n%s", out)
	}

	// A non-completed result is marked unsuccessful and carries the reasons.
	original := captureSnapshot
	t.Cleanup(func() { captureSnapshot = original })
	captureSnapshot = func(snapshot.Options) (*snapshot.Snapshot, error) {
		return &snapshot.Snapshot{
			Source:            "git",
			Mode:              snapshot.ModeWorkingTree,
			Base:              "base-commit",
			Head:              "head-commit",
			Complete:          false,
			IncompleteReasons: []string{"working tree or index changed during capture"},
			Files:             []snapshot.File{{Path: "a.txt", Status: snapshot.FileModified}},
		}, nil
	}
	code, out, errOut = runCLI(t, repo, "review", "--format", "sarif")
	if code != 3 || errOut != "" {
		t.Fatalf("incomplete sarif: code=%d stderr=%q", code, errOut)
	}
	var incomplete sarifLog
	if err := json.Unmarshal([]byte(out), &incomplete); err != nil {
		t.Fatalf("incomplete sarif is not valid JSON: %v", err)
	}
	invocation := incomplete.Runs[0].Invocations[0]
	if invocation.ExecutionSuccessful || len(invocation.ToolExecutionNotifications) != 1 ||
		!strings.Contains(invocation.ToolExecutionNotifications[0].Message.Text, "changed during capture") {
		t.Fatalf("incomplete sarif invocation = %+v", invocation)
	}
	if len(incomplete.Runs[0].Results) != 0 {
		t.Fatalf("incomplete sarif results = %+v", incomplete.Runs[0].Results)
	}
}

func TestReviewBudgets(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "one\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "one\ntwo\nthree\n")

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		content := `{"findings":[` +
			`{"severity":"warning","category":"correctness","message":"First.","evidence":[{"path":"a.txt","side":"new","startLine":2,"endLine":2}]},` +
			`{"severity":"warning","category":"correctness","message":"Second.","evidence":[{"path":"a.txt","side":"new","startLine":3,"endLine":3}]}` +
			`]}`
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
		})
	}))
	defer server.Close()

	code, out, errOut := runCLI(t, repo, "review", "--format", "json",
		"--model", "m", "--provider-url", server.URL, "--max-findings", "1")
	if code != 3 || !strings.Contains(errOut, "provider request:") {
		t.Fatalf("finding budget: code=%d stderr=%q", code, errOut)
	}
	result := decodeReview(t, out)
	if result.State != review.StateIncomplete || result.Verdict != review.VerdictUnknown ||
		len(result.Findings) != 1 || !strings.Contains(strings.Join(result.IncompleteReasons, " "), "limit 1") {
		t.Fatalf("finding budget result = %+v", result)
	}

	before := calls.Load()
	code, out, errOut = runCLI(t, repo, "review", "--format", "json",
		"--model", "m", "--provider-url", server.URL, "--max-patch-bytes", "16")
	if code != 3 || strings.Contains(errOut, "provider request:") {
		t.Fatalf("patch budget: code=%d stderr=%q", code, errOut)
	}
	if calls.Load() != before {
		t.Fatalf("provider called despite patch budget")
	}
	result = decodeReview(t, out)
	if result.State != review.StateIncomplete || len(result.Findings) != 0 ||
		!strings.Contains(strings.Join(result.IncompleteReasons, " "), "limit 16") {
		t.Fatalf("patch budget result = %+v", result)
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"review", "--max-findings", "0"}, "--max-findings must be positive"},
		{[]string{"review", "--max-patch-bytes", "-1"}, "--max-patch-bytes must be positive"},
		{[]string{"review", "--max-findings", "abc"}, "invalid value"},
	} {
		code, _, errOut := runCLI(t, repo, tc.args...)
		if code != 2 || !strings.Contains(errOut, tc.want) {
			t.Fatalf("args %v: code=%d stderr=%q, want %q", tc.args, code, errOut, tc.want)
		}
	}
}
