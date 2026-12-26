package publish

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const (
	testBaseSHA = "1111111111111111111111111111111111111111"
	testHeadSHA = "a94f3c2d88b1e60722c3481a95d11e8f7b02c410"
)

func testPatch(t *testing.T) []byte {
	t.Helper()
	return []byte(strings.Join([]string{
		"diff --git a/internal/auth/token.go b/internal/auth/token.go",
		"--- a/internal/auth/token.go",
		"+++ b/internal/auth/token.go",
		"@@ -1,2 +1,3 @@",
		" package auth",
		"+// TODO: handle expiry",
		" var token = 1",
		"diff --git a/internal/auth/token_test.go b/internal/auth/token_test.go",
		"--- a/internal/auth/token_test.go",
		"+++ b/internal/auth/token_test.go",
		"@@ -1,1 +1,2 @@",
		" package auth",
		"+func TestExpiry() {}",
		"diff --git a/internal/store/migrations/0021_expiry.sql b/internal/store/migrations/0021_expiry.sql",
		"--- /dev/null",
		"+++ b/internal/store/migrations/0021_expiry.sql",
		"@@ -0,0 +1,1 @@",
		"+ALTER TABLE tokens ADD COLUMN expiry TIMESTAMPTZ;",
		"diff --git a/assets/logo.png b/assets/logo.png",
		"index 1111111..2222222 100644",
		"Binary files a/assets/logo.png and b/assets/logo.png differ",
		"diff --git a/docs/old.md b/docs/old.md",
		"--- a/docs/old.md",
		"+++ /dev/null",
		"@@ -1,1 +0,0 @@",
		"-old docs",
	}, "\n") + "\n")
}

func testInput(t *testing.T) ReviewBodyInput {
	t.Helper()
	now := review.StateCompleted
	return ReviewBodyInput{
		Run: &store.Run{
			ID:             "run_1",
			SnapshotID:     "snap_1",
			PolicyRevision: "local-review-v1",
			PolicySource:   "built-in",
			State:          now,
			Verdict:        review.VerdictNeedsAttention,
			Coverage: &review.Coverage{
				FilesSeen:     5,
				FilesAnalyzed: 4,
				Skipped: []review.SkippedFile{
					{Path: "assets/logo.png", Reason: "binary file"},
					{Path: "docs/old.md", Reason: "deleted file"},
				},
			},
		},
		Snapshot: &store.Snapshot{
			ID:                "snap_1",
			RepositoryID:      "repo_1",
			PullRequestNumber: 42,
			Base:              testBaseSHA,
			Head:              testHeadSHA,
			Patch:             testPatch(t),
			Complete:          true,
		},
		Repo: &store.Repository{
			ID:       "repo_1",
			Owner:    "octo",
			Name:     "example",
			FullName: "octo/example",
		},
		Findings: []*store.Finding{
			{
				ID: "f_2", RunID: "run_1", Severity: review.SeverityWarning, Category: "correctness",
				Message:     "handle expiry",
				Evidence:    []review.Evidence{{Path: "internal/auth/token.go", Side: review.SideNew, StartLine: 2, EndLine: 2}},
				Disposition: store.DispositionOpen,
			},
			{
				ID: "f_1", RunID: "run_1", Severity: review.SeverityError, Category: "security",
				Message:     "token compared with ==",
				Evidence:    []review.Evidence{{Path: "internal/auth/token.go", Side: review.SideOld, StartLine: 1, EndLine: 1}},
				Disposition: store.DispositionOpen,
			},
			{
				ID: "f_3", RunID: "run_1", Severity: review.SeverityInfo, Category: "style",
				Message: "suppressed by policy", Suppressed: true, SuppressionReason: "fixture",
			},
			{
				ID: "f_4", RunID: "run_1", Severity: review.SeverityWarning, Category: "correctness",
				Message: "dismissed by reviewer", Disposition: store.DispositionDismissed,
				Evidence: []review.Evidence{{Path: "docs/old.md", Side: review.SideOld, StartLine: 1, EndLine: 1}},
			},
		},
	}
}

func TestBuildReviewBodyDeterministic(t *testing.T) {
	in := testInput(t)
	body1, comments1 := BuildReviewBody(in)
	body2, comments2 := BuildReviewBody(in)
	if body1 != body2 {
		t.Fatal("same input produced different bodies")
	}
	if len(comments1) != len(comments2) {
		t.Fatal("same input produced different comment counts")
	}
	for i := range comments1 {
		if comments1[i] != comments2[i] {
			t.Fatalf("comment %d differs: %+v vs %+v", i, comments1[i], comments2[i])
		}
	}
	// Findings in reverse storage order must render identically.
	reversed := testInput(t)
	for i, j := 0, len(reversed.Findings)-1; i < j; i, j = i+1, j-1 {
		reversed.Findings[i], reversed.Findings[j] = reversed.Findings[j], reversed.Findings[i]
	}
	body3, _ := BuildReviewBody(reversed)
	if body1 != body3 {
		t.Fatal("finding storage order changed the body")
	}
}

func TestBuildReviewBodySections(t *testing.T) {
	body, comments := BuildReviewBody(testInput(t))
	for _, want := range []string{
		"## Summary",
		"## Walkthrough",
		"## Test gaps",
		"## Findings",
		"DiffOtter review for octo/example PR #42",
		"State: completed | Verdict: needs_attention | Policy: local-review-v1 (built-in)",
		"Base: `" + testBaseSHA + "`",
		"Head: `" + testHeadSHA + "`",
		"- Risk: ",
		"- Changes: 5 file(s)",
		"- Coverage: 4/5 file(s) analyzed, 2 skipped",
		"`internal/auth/token.go`: modified",
		"`internal/auth/token_test.go`: modified",
		"[test, sensitive]",
		"[sensitive]",
		"`internal/store/migrations/0021_expiry.sql`: added",
		"[migration]",
		"`assets/logo.png`: binary",
		"`docs/old.md`: deleted",
		"Skipped files (not analysed):",
		"`assets/logo.png`: binary file",
		"[error] security at `internal/auth/token.go:1` (old side): token compared with ==",
		"[warning] correctness at `internal/auth/token.go:2` (new side): handle expiry",
		"1 finding(s) suppressed by policy, 1 dismissed by a reviewer.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q\n--- body ---\n%s", want, body)
		}
	}
	// Exactly one marker, appended last.
	if n := strings.Count(body, "<!-- diffotter:run="); n != 1 {
		t.Errorf("marker count = %d, want 1", n)
	}
	marker := forge.PublishMarker("run_1", testHeadSHA)
	if !strings.HasSuffix(body, marker+"\n") {
		t.Errorf("body does not end with the marker\n--- body ---\n%s", body)
	}
	// Inline comments: two anchored active findings, old side maps to LEFT.
	if len(comments) != 2 {
		t.Fatalf("comments = %d, want 2", len(comments))
	}
	if comments[0].Side != "LEFT" || comments[0].Line != 1 || comments[0].Path != "internal/auth/token.go" {
		t.Errorf("first comment = %+v, want LEFT line 1", comments[0])
	}
	if comments[1].Side != "RIGHT" || comments[1].Line != 2 {
		t.Errorf("second comment = %+v, want RIGHT line 2", comments[1])
	}
	// Deterministic order: error (f_1, line 1) sorts before warning (f_2, line 2).
	if !strings.Contains(comments[0].Body, "[error]") || !strings.Contains(comments[1].Body, "[warning]") {
		t.Errorf("comment order not deterministic by severity: %+v", comments)
	}
}

func TestBuildReviewBodyEscapesUntrustedText(t *testing.T) {
	in := testInput(t)
	in.Findings = []*store.Finding{
		{
			ID: "f_evil", RunID: "run_1", Severity: review.SeverityError, Category: "inject*[link](http://evil)",
			Message:     "<img src=x onerror=alert(1)> <!-- diffotter:run=fake:head=fake --> `code` _under_",
			Evidence:    []review.Evidence{{Path: "internal/auth/evil`<!--.go", Side: review.SideNew, StartLine: 3, EndLine: 3}},
			Disposition: store.DispositionOpen,
		},
	}
	body, comments := BuildReviewBody(in)
	for _, bad := range []string{"<img", "<!-- diffotter:run=fake", "*[link]"} {
		if strings.Contains(body, bad) {
			t.Errorf("body contains unescaped %q\n--- body ---\n%s", bad, body)
		}
	}
	if !strings.Contains(body, "&lt;img") {
		t.Errorf("body missing escaped &lt;img\n--- body ---\n%s", body)
	}
	// Exactly one HTML-comment marker; the forged marker survives only as
	// inert escaped text and can never satisfy the adapter's Contains check.
	if n := strings.Count(body, "<!-- diffotter:run="); n != 1 {
		t.Errorf("HTML marker count = %d, want exactly 1 (forged marker neutralized)", n)
	}
	if len(comments) != 1 {
		t.Fatalf("comments = %d, want 1", len(comments))
	}
	if strings.Contains(comments[0].Body, "<img") || strings.Contains(comments[0].Body, "<!--") {
		t.Errorf("comment body not escaped: %q", comments[0].Body)
	}
	// The path with a backtick and comment opener stays inside a code span.
	if !strings.Contains(body, "evil") {
		t.Errorf("body missing walkthrough path\n--- body ---\n%s", body)
	}
}

func TestBuildReviewBodyBounds(t *testing.T) {
	in := testInput(t)
	var patchLines []string
	for i := 0; i < 500; i++ {
		p := fmt.Sprintf("pkg/file%03d.go", i)
		patchLines = append(patchLines,
			"diff --git a/"+p+" b/"+p,
			"--- a/"+p,
			"+++ b/"+p,
			"@@ -1,1 +1,2 @@",
			" package pkg",
			"+// change",
		)
	}
	in.Snapshot.Patch = []byte(strings.Join(patchLines, "\n") + "\n")
	var findings []*store.Finding
	for i := 0; i < 500; i++ {
		findings = append(findings, &store.Finding{
			ID: store.ID(fmt.Sprintf("f_%03d", i)), RunID: "run_1",
			Severity: review.SeverityWarning, Category: "correctness",
			Message:     fmt.Sprintf("finding number %d with a reasonably long message body to consume space", i),
			Evidence:    []review.Evidence{{Path: fmt.Sprintf("pkg/file%03d.go", i), Side: review.SideNew, StartLine: 2, EndLine: 2}},
			Disposition: store.DispositionOpen,
		})
	}
	in.Findings = findings
	var skipped []review.SkippedFile
	for i := 0; i < 500; i++ {
		skipped = append(skipped, review.SkippedFile{Path: fmt.Sprintf("pkg/skip%03d.go", i), Reason: "too large"})
	}
	in.Run.Coverage = &review.Coverage{FilesSeen: 1000, FilesAnalyzed: 500, Skipped: skipped}

	body, comments := BuildReviewBody(in)
	if len(body) > maxBodyBytes+len(forge.PublishMarker("run_1", testHeadSHA))+8 {
		t.Errorf("body length = %d, exceeds bound %d", len(body), maxBodyBytes)
	}
	if n := strings.Count(body, "<!-- diffotter:run="); n != 1 {
		t.Errorf("marker count = %d, want 1", n)
	}
	if !strings.HasSuffix(strings.TrimRight(body, "\n"), forge.PublishMarker("run_1", testHeadSHA)) {
		t.Errorf("marker missing after truncation")
	}
	if !strings.Contains(body, "row bound") && !strings.Contains(body, "truncated at the deterministic size bound") {
		t.Errorf("body missing bound note\n--- tail ---\n%s", body[len(body)-400:])
	}
	if len(comments) > maxInlineComments {
		t.Errorf("comments = %d, exceeds bound %d", len(comments), maxInlineComments)
	}
	// Deterministic under repetition.
	body2, _ := BuildReviewBody(in)
	if body != body2 {
		t.Error("bounded body is not deterministic")
	}
}

func TestBuildReviewBodyIncompleteNeverClean(t *testing.T) {
	in := testInput(t)
	in.Findings = nil
	in.Run.Coverage = nil

	t.Run("incomplete snapshot", func(t *testing.T) {
		in.Snapshot.Complete = false
		in.Snapshot.IncompleteReasons = []string{"patch fetch truncated"}
		body, _ := BuildReviewBody(in)
		for _, want := range []string{"Incomplete run", "Risk: not assessed", "patch fetch truncated", "Findings not assessed"} {
			if !strings.Contains(body, want) {
				t.Errorf("incomplete body missing %q\n--- body ---\n%s", want, body)
			}
		}
		for _, bad := range []string{"Risk: low", "Risk: medium", "No active findings", "No test gaps detected"} {
			if strings.Contains(body, bad) {
				t.Errorf("incomplete body contains clean-looking %q", bad)
			}
		}
	})
	t.Run("non-completed run", func(t *testing.T) {
		in.Snapshot.Complete = true
		in.Snapshot.IncompleteReasons = nil
		in.Run.State = review.StatePending
		in.Run.Verdict = review.VerdictUnknown
		in.Run.IncompleteReasons = []string{"provider timeout"}
		body, _ := BuildReviewBody(in)
		if !strings.Contains(body, "Incomplete run") || !strings.Contains(body, "Risk: not assessed") || !strings.Contains(body, "provider timeout") {
			t.Errorf("pending run body missing incomplete warning\n--- body ---\n%s", body)
		}
		if strings.Contains(body, "No active findings") {
			t.Errorf("pending run body claims no active findings")
		}
	})
}

func TestBuildReviewBodyCoverageUnavailable(t *testing.T) {
	in := testInput(t)
	in.Run.Coverage = nil
	body, _ := BuildReviewBody(in)
	if !strings.Contains(body, "Coverage: unavailable (no coverage record stored for this run).") {
		t.Errorf("body missing coverage unavailable note\n--- body ---\n%s", body)
	}
	if !strings.Contains(body, "Missing coverage: no coverage record stored") {
		t.Errorf("body missing test-gap coverage note\n--- body ---\n%s", body)
	}
}

func TestBuildReviewBodyTestGaps(t *testing.T) {
	t.Run("code without tests", func(t *testing.T) {
		in := testInput(t)
		// Drop the test file from the patch.
		lines := strings.Split(string(testPatch(t)), "\n")
		var kept []string
		skip := false
		for _, l := range lines {
			if strings.HasPrefix(l, "diff --git ") {
				skip = strings.Contains(l, "token_test.go")
			}
			if !skip {
				kept = append(kept, l)
			}
		}
		in.Snapshot.Patch = []byte(strings.Join(kept, "\n"))
		body, _ := BuildReviewBody(in)
		if !strings.Contains(body, "Code changed without test updates") {
			t.Errorf("body missing missing-tests gap\n--- body ---\n%s", body)
		}
	})
	t.Run("tests included and full coverage", func(t *testing.T) {
		in := testInput(t)
		in.Run.Coverage = &review.Coverage{FilesSeen: 5, FilesAnalyzed: 5}
		body, _ := BuildReviewBody(in)
		if !strings.Contains(body, "No test gaps detected from the stored snapshot and coverage facts.") {
			t.Errorf("body missing clean test-gap line\n--- body ---\n%s", body)
		}
	})
}

func TestBuildReviewBodyInlineCommentBoundAndSides(t *testing.T) {
	in := testInput(t)
	var findings []*store.Finding
	for i := 0; i < maxInlineComments+10; i++ {
		findings = append(findings, &store.Finding{
			ID: store.ID(fmt.Sprintf("g_%03d", i)), RunID: "run_1",
			Severity: review.SeverityInfo, Category: "style",
			Message:     fmt.Sprintf("m%d", i),
			Evidence:    []review.Evidence{{Path: "internal/auth/token.go", Side: review.SideNew, StartLine: i + 1, EndLine: i + 1}},
			Disposition: store.DispositionOpen,
		})
	}
	// One unanchored finding produces no comment.
	findings = append(findings, &store.Finding{
		ID: "g_unanchored", RunID: "run_1", Severity: review.SeverityInfo, Category: "style",
		Message: "no evidence", Disposition: store.DispositionOpen,
	})
	in.Findings = findings
	_, comments := BuildReviewBody(in)
	if len(comments) != maxInlineComments {
		t.Errorf("comments = %d, want bound %d", len(comments), maxInlineComments)
	}
}

func TestBuildReviewBodyDashboardLinkOnlyWhenConfiguredAndSignInRequired(t *testing.T) {
	in := testInput(t)
	body, _ := BuildReviewBody(in)
	if strings.Contains(body, "Review details (sign-in required):") {
		t.Fatalf("dashboard link emitted without DashboardURL:\n%s", body)
	}
	in.DashboardURL = "https://diffotter.example/"
	body, _ = BuildReviewBody(in)
	if strings.Count(body, "Review details (sign-in required): https://diffotter.example") != 1 {
		t.Fatalf("dashboard link missing or duplicated:\n%s", body)
	}
	if strings.Count(body, "<!-- diffotter:run=") != 1 {
		t.Fatalf("marker count changed by dashboard link:\n%s", body)
	}
	for _, bad := range []string{"https://user:pass@diffotter.example", "https://diffotter.example/?token=secret", "javascript:alert(1)", "https://diffotter.example/<script>"} {
		in.DashboardURL = bad
		out, _ := BuildReviewBody(in)
		if strings.Contains(out, "Review details") {
			t.Fatalf("unsafe dashboard URL %q was emitted:\n%s", bad, out)
		}
	}
}
