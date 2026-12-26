package publish

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/policy"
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
				FilesAnalyzed: 3,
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

func cleanInput(t *testing.T) ReviewBodyInput {
	t.Helper()
	in := testInput(t)
	in.Findings = nil
	in.Run.Verdict = review.VerdictClean
	in.Run.Coverage = &review.Coverage{FilesSeen: 2, FilesAnalyzed: 2}
	in.Snapshot.Patch = []byte(strings.Join([]string{
		"diff --git a/internal/auth/token.go b/internal/auth/token.go",
		"--- a/internal/auth/token.go",
		"+++ b/internal/auth/token.go",
		"@@ -1,2 +1,3 @@",
		" package auth",
		"+// refreshed expiry check",
		" var token = 1",
		"diff --git a/internal/auth/token_test.go b/internal/auth/token_test.go",
		"--- a/internal/auth/token_test.go",
		"+++ b/internal/auth/token_test.go",
		"@@ -1,1 +1,2 @@",
		" package auth",
		"+func TestExpiry() {}",
	}, "\n") + "\n")
	in.Run.MergeRisk = &review.MergeRisk{
		Level: 1, LevelName: "Minimal", Score: 0,
		Reasons: []string{"Small focused change."},
	}
	return in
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
		"## Needs attention: 1 error, 1 warning",
		"**octo/example PR #42** at `" + testHeadSHA[:12] + "`.",
		"**Risk: High, score 11.**",
		"**Coverage incomplete.** 3 of 5 files analyzed, 2 skipped.",
		"`assets/logo.png` (binary file)",
		"`docs/old.md` (deleted file)",
		"## What changed",
		"**5 files changed, +3 / -1 across 4 areas.**",
		"| Area | Lines changed | Open findings | Files |",
		"| Data and migrations | `████████` +1 | - | `0021_expiry.sql` |",
		"| Runtime and core | `████████` +1 | ◆\u00a01 ▲\u00a01 | `token.go` |",
		"| Tests | `████████` +1 | - | `token_test.go` |",
		"| Docs, config and assets | `░░░░░░░░` -1, 2 not analyzed | - | `logo.png`, `old.md` |",
		"<summary>Files and review scope (5 files)</summary>",
		"<summary>Review identity and policy</summary>",
		"- Base: `" + testBaseSHA + "`",
		"- Head: `" + testHeadSHA + "` (reviewed)",
		"## Findings",
		"> [!CAUTION]\n> **Risk: High, score 11.**",
		"### ◆ Error in security at [`internal/auth/token.go:1`](<https://github.com/octo/example/blob/" + testBaseSHA + "/internal/auth/token.go#L1>)\n\ntoken compared with == (`f_1`, old side)\n\n```diff\n package auth\n+// TODO: handle expiry\n var token = 1\n```",
		"Run `/diffotter explain <id>` for the stored evidence. Findings are advisory; DiffOtter never approves or merges.",
		"### ▲ Warning in correctness at [`internal/auth/token.go:2`](<https://github.com/octo/example/blob/" + testHeadSHA + "/internal/auth/token.go#L2>)\n\nhandle expiry (`f_2`)",
		"1 finding suppressed by policy; 1 finding dismissed by a reviewer.",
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
	if !strings.Contains(comments[0].Body, "**◆ Error in security:**") || !strings.Contains(comments[1].Body, "**▲ Warning in correctness:**") {
		t.Errorf("comment order or labels not deterministic: %+v", comments)
	}
	// The comment sits on the cited line, so it carries only the message, the
	// real command and the advisory boundary.
	if want := "**◆ Error in security:** token compared with ==\n\nRun `/diffotter explain f_1` for the stored evidence. Advisory only. DiffOtter does not approve or merge."; comments[0].Body != want {
		t.Errorf("first inline comment = %q, want %q", comments[0].Body, want)
	}
	// Findings precede checks and the change map.
	if strings.Index(body, "## Findings") > strings.Index(body, "## What changed") {
		t.Errorf("findings must come before the change map\n%s", body)
	}
}

func TestBuildReviewBodyCleanCompact(t *testing.T) {
	in := cleanInput(t)
	body, comments := BuildReviewBody(in)
	if len(comments) != 0 {
		t.Fatalf("clean review produced %d inline comments", len(comments))
	}
	if !strings.HasPrefix(body, "## No actionable findings in this review\n") {
		t.Fatalf("clean body must start with the human conclusion\n--- body ---\n%s", body)
	}
	for _, want := range []string{
		"**octo/example PR #42** at `" + testHeadSHA[:12] + "`",
		"Advisory only. DiffOtter does not approve or merge.",
		"**Risk: Minimal (Level 1, score 0).** Small focused change.",
		"**Coverage:** 2 of 2 files analyzed; 1 test file updated.",
		"## What changed",
		"<details>\n<summary>Review identity and policy</summary>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("clean body missing %q\n--- body ---\n%s", want, body)
		}
	}
	for _, absent := range []string{
		"## Findings", "Merge risk", "No risk signals", "0 findings", "No active findings",
		"Score:", "approved", "tests pass", "model",
	} {
		if strings.Contains(body, absent) {
			t.Errorf("clean compact body contains unwanted %q\n--- body ---\n%s", absent, body)
		}
	}
	// The busy top keeps only the short reviewed SHA; full hashes live in the
	// collapsed identity details.
	top := body
	if idx := strings.Index(top, "<details>"); idx >= 0 {
		top = top[:idx]
	}
	if strings.Contains(top, testHeadSHA) || strings.Contains(top, testBaseSHA) {
		t.Errorf("full commit SHA leaked into the compact top\n--- top ---\n%s", top)
	}
	if strings.Count(body, "**Risk:") != 1 {
		t.Errorf("risk should appear exactly once\n%s", body)
	}
	if n := strings.Count(body, "<!-- diffotter:run="); n != 1 {
		t.Errorf("marker count = %d, want 1", n)
	}
}

func TestBuildReviewBodyActionableFindingGuidance(t *testing.T) {
	in := testInput(t)
	in.Findings = []*store.Finding{
		{
			ID: "f_1", RunID: "run_1", Severity: review.SeverityError, Category: "security",
			Message:  "TLS verification is disabled",
			Evidence: []review.Evidence{{Path: "internal/auth/token.go", Side: review.SideNew, StartLine: 2, EndLine: 2}},
			Suggestions: []review.Suggestion{{
				Title: "Re-enable TLS", Summary: "Restore certificate verification.",
				Path: "internal/auth/token.go", Side: review.SideNew, StartLine: 2, EndLine: 2,
				Diff: "--- a/internal/auth/token.go\n+++ b/internal/auth/token.go\n@@ -1,2 +1,2 @@\n-old ``` and <!-- diffotter:run=fake:head=fake -->\n+new\n",
			}},
			Disposition: store.DispositionAccepted, DispositionBy: "alice", DispositionNote: "known risk",
		},
	}
	body, comments := BuildReviewBody(in)
	for _, want := range []string{
		"## No open findings; 1 recorded finding already decided",
		"### ◆ Error in security at [`internal/auth/token.go:2`](<https://github.com/octo/example/blob/" + testHeadSHA + "/internal/auth/token.go#L2>)",
		"TLS verification is disabled (`f_1`)",
		"Recorded decision: accepted by alice (known risk).",
		"Run `/diffotter explain <id>` for the stored evidence.",
		"<summary>Suggested fix: Re-enable TLS</summary>",
		"````diff",
		"Restore certificate verification.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("finding body missing %q\n--- body ---\n%s", want, body)
		}
	}
	if n := strings.Count(body, "<!-- diffotter:run="); n != 1 {
		t.Fatalf("marker count = %d, want 1", n)
	}
	if strings.Contains(body, "<!-- diffotter:run=fake") {
		t.Fatalf("suggestion comment opener forged a marker")
	}
	for _, absent := range []string{"approved", "tests pass", "model confirmed", "auto-merge"} {
		if strings.Contains(body, absent) {
			t.Errorf("finding body invented or claimed %q", absent)
		}
	}
	if strings.Contains(comments[0].Body, "```suggestion") {
		t.Errorf("decided finding must not offer a one-click fix: %q", comments[0].Body)
	}
	if len(comments) != 1 || !strings.Contains(comments[0].Body, "Recorded decision: accepted by alice (known risk).") || !strings.Contains(comments[0].Body, "Run `/diffotter explain f_1` for the stored evidence.") {
		t.Fatalf("inline comment missing recorded-decision guidance or command: %+v", comments)
	}
}

func TestBuildReviewBodyPartialAndIncompleteNeverClean(t *testing.T) {
	t.Run("partial coverage with no findings", func(t *testing.T) {
		in := cleanInput(t)
		in.Run.Coverage = &review.Coverage{
			FilesSeen: 2, FilesAnalyzed: 1,
			Skipped: []review.SkippedFile{{Path: "internal/auth/token_test.go", Reason: "skipped for fixture"}},
		}
		body, _ := BuildReviewBody(in)
		if !strings.HasPrefix(body, "## Coverage incomplete: no actionable findings in analyzed files\n") {
			t.Fatalf("partial coverage must not start as clean\n%s", body)
		}
		for _, want := range []string{
			"Partial coverage is not a clean review or approval.",
			"> `█████░░░░░` **Coverage incomplete.** 1 of 2 files analyzed, 1 skipped. Skipped: `internal/auth/token_test.go` (skipped for fixture).",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("partial body missing %q\n%s", want, body)
			}
		}
		if strings.Contains(body, "## No actionable findings in this review") || strings.Contains(body, "## Findings") {
			t.Errorf("partial body rendered as fully clean\n%s", body)
		}
		for _, bad := range []string{"verdict clean", "verdict `clean`", "verdict \\`clean\\`"} {
			if strings.Contains(body, bad) {
				t.Errorf("partial body shows unqualified clean verdict %q\n%s", bad, body)
			}
		}
	})
	t.Run("coverage unavailable with no findings", func(t *testing.T) {
		in := cleanInput(t)
		in.Run.Coverage = nil
		body, _ := BuildReviewBody(in)
		if !strings.HasPrefix(body, "## Coverage unavailable: not a clean review\n") {
			t.Fatalf("unavailable coverage must not start as clean\n%s", body)
		}
		if !strings.Contains(body, "> **Coverage unavailable.**") || !strings.Contains(body, "cannot be treated as a full review or approval") {
			t.Errorf("missing unavailable coverage callout\n%s", body)
		}
		if strings.Contains(body, "verdict clean") || strings.Contains(body, "verdict `clean`") {
			t.Errorf("unavailable coverage shows an unqualified clean verdict\n%s", body)
		}
	})
	t.Run("incomplete stale snapshot", func(t *testing.T) {
		in := testInput(t)
		in.Snapshot.Complete = false
		in.Snapshot.IncompleteReasons = []string{"pull request head moved during fetch; patch capture is stale"}
		body, comments := BuildReviewBody(in)
		for _, want := range []string{
			"## Review incomplete: findings and risk not assessed",
			"**Risk: not assessed.**",
			"**Review incomplete.**",
			"pull request head moved during fetch; patch capture is stale",
			"Findings not assessed because the run is incomplete.",
			"2 stored finding records are not treated as actionable.",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("incomplete body missing %q\n--- body ---\n%s", want, body)
			}
		}
		for _, bad := range []string{"No actionable findings", "No open findings", "### ", "> **Test gap.** 0"} {
			if strings.Contains(body, bad) {
				t.Errorf("incomplete body contains clean-looking %q", bad)
			}
		}
		if len(comments) != 0 {
			t.Errorf("incomplete run produced %d inline comments, want 0", len(comments))
		}
		if strings.Contains(body, "verdict clean") || strings.Contains(body, "verdict `clean`") {
			t.Errorf("incomplete run shows an unqualified clean verdict\n%s", body)
		}
	})
	t.Run("non-completed run", func(t *testing.T) {
		in := testInput(t)
		in.Run.State = review.StatePending
		in.Run.Verdict = review.VerdictUnknown
		in.Run.IncompleteReasons = []string{"provider timeout"}
		body, _ := BuildReviewBody(in)
		if !strings.Contains(body, "Review incomplete") || !strings.Contains(body, "Risk: not assessed") || !strings.Contains(body, "provider timeout") {
			t.Errorf("pending run body missing incomplete warning\n--- body ---\n%s", body)
		}
		if strings.Contains(body, "No active findings") || strings.Contains(body, "### ") {
			t.Errorf("pending run body claims assessed findings\n%s", body)
		}
	})
	t.Run("never green when partial coverage has findings", func(t *testing.T) {
		in := testInput(t)
		body, _ := BuildReviewBody(in)
		if !strings.Contains(body, "## Needs attention: 1 error, 1 warning") {
			t.Fatalf("expected attention heading\n%s", body)
		}
		if !strings.Contains(body, " **Coverage incomplete.** ") || strings.Contains(body, "## No actionable findings in this review") {
			t.Errorf("findings on partial coverage were not marked partial\n%s", body)
		}
	})
}

func TestBuildReviewBodySuppressionAndDecidedFindings(t *testing.T) {
	t.Run("suppressed and dismissed only", func(t *testing.T) {
		in := cleanInput(t)
		in.Findings = []*store.Finding{
			{ID: "f_s", RunID: "run_1", Severity: review.SeverityWarning, Category: "style", Message: "secret suppressed message", Suppressed: true, SuppressionReason: "policy"},
			{ID: "f_d", RunID: "run_1", Severity: review.SeverityWarning, Category: "style", Message: "dismissed message", Disposition: store.DispositionDismissed},
		}
		body, comments := BuildReviewBody(in)
		if !strings.HasPrefix(body, "## No actionable findings in this review\n") {
			t.Fatalf("suppressed-only review should read as no actionable findings\n%s", body)
		}
		if !strings.Contains(body, "1 finding suppressed by policy; 1 finding dismissed by a reviewer.") {
			t.Errorf("suppression counts missing\n%s", body)
		}
		for _, hidden := range []string{"secret suppressed message", "dismissed message"} {
			if strings.Contains(body, hidden) {
				t.Errorf("non-actionable finding text leaked: %q", hidden)
			}
		}
		if len(comments) != 0 {
			t.Errorf("non-actionable findings produced inline comments: %+v", comments)
		}
	})
	t.Run("already decided findings are not open", func(t *testing.T) {
		in := testInput(t)
		in.Findings = []*store.Finding{
			{
				ID: "f_a", RunID: "run_1", Severity: review.SeverityWarning, Category: "correctness",
				Message: "accepted issue", Disposition: store.DispositionAccepted, DispositionBy: "alice",
				Evidence: []review.Evidence{{Path: "internal/auth/token.go", Side: review.SideNew, StartLine: 2, EndLine: 2}},
			},
			{
				ID: "f_r", RunID: "run_1", Severity: review.SeverityInfo, Category: "style",
				Message: "resolved issue", Disposition: store.DispositionResolved, DispositionBy: "bob",
				Evidence: []review.Evidence{{Path: "internal/auth/token.go", Side: review.SideNew, StartLine: 2, EndLine: 2}},
			},
		}
		body, _ := BuildReviewBody(in)
		if !strings.HasPrefix(body, "## No open findings; 2 recorded findings already decided\n") {
			t.Fatalf("decided heading mismatch\n%s", body)
		}
		for _, want := range []string{
			"Recorded decision: accepted by alice.",
			"Recorded decision: resolved by bob.",
			"## Findings",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("decided body missing %q\n%s", want, body)
			}
		}
		if strings.Contains(body, "Needs attention") || strings.Contains(body, "open finding(s)") {
			t.Errorf("decided findings counted as open\n%s", body)
		}
	})
}

func TestBuildReviewBodyEscapesUntrustedText(t *testing.T) {
	in := testInput(t)
	in.Findings = []*store.Finding{
		{
			ID: "f_evil", RunID: "run_1", Severity: review.SeverityError, Category: "inject*[link](http://evil) @user | x",
			Message:     "<img src=x onerror=alert(1)> <!-- diffotter:run=fake:head=fake --> `code` _under_ @octocat https://evil.example www.evil.example </details> | pipe",
			Evidence:    []review.Evidence{{Path: "internal/auth/evil`<!--|.go", Side: review.SideNew, StartLine: 3, EndLine: 3}},
			Disposition: store.DispositionOpen,
		},
	}
	body, comments := BuildReviewBody(in)
	// The agent view is a code block, where Markdown and mentions are inert.
	human, _, _ := strings.Cut(body, "<summary>Agent view (JSON)</summary>")
	for _, bad := range []string{"<img", "<!-- diffotter:run=fake", "</details> | pipe"} {
		if strings.Contains(body, bad) {
			t.Errorf("body contains unescaped %q\n--- body ---\n%s", bad, body)
		}
	}
	for _, bad := range []string{
		"*[link]", "@user", "@octocat",
		"https://evil.example", "www.evil.example",
	} {
		if strings.Contains(human, bad) {
			t.Errorf("body contains unescaped %q\n--- body ---\n%s", bad, body)
		}
	}
	for _, want := range []string{"&lt;img", "&#64;octocat", "https&#58;//evil.example", "www&#46;evil.example", "&lt;/details&gt;", "\\| pipe"} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing escaped %q\n--- body ---\n%s", want, body)
		}
	}
	if n := strings.Count(body, "<!-- diffotter:run="); n != 1 {
		t.Errorf("HTML marker count = %d, want exactly 1 (forged marker neutralized)", n)
	}
	assertBalancedMarkdown(t, body)
	if len(comments) != 1 {
		t.Fatalf("comments = %d, want 1", len(comments))
	}
	for _, bad := range []string{"<img", "<!--", "@octocat", "https://evil.example", "www.evil.example"} {
		if strings.Contains(comments[0].Body, bad) {
			t.Errorf("comment body not escaped %q: %q", bad, comments[0].Body)
		}
	}
	for _, want := range []string{"&#64;octocat", "https&#58;//evil.example"} {
		if !strings.Contains(comments[0].Body, want) {
			t.Errorf("comment missing escaped %q: %q", want, comments[0].Body)
		}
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
	for i := 0; i < 250; i++ {
		skipped = append(skipped, review.SkippedFile{Path: fmt.Sprintf("pkg/skip%03d.go", i), Reason: "too large"})
	}
	in.Run.Coverage = &review.Coverage{FilesSeen: 500, FilesAnalyzed: 250, Skipped: skipped}

	body, comments := BuildReviewBody(in)
	if len(body) > maxBodyBytes+len(forge.PublishMarker("run_1", testHeadSHA))+8 {
		t.Errorf("body length = %d, exceeds bound %d", len(body), maxBodyBytes)
	}
	if len(body) > maxBodyBytes {
		t.Errorf("body length = %d, exceeds hard bound %d", len(body), maxBodyBytes)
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
	assertBalancedMarkdown(t, body)
	if len(comments) > maxInlineComments {
		t.Errorf("comments = %d, exceeds bound %d", len(comments), maxInlineComments)
	}
	// Deterministic under repetition.
	body2, _ := BuildReviewBody(in)
	if body != body2 {
		t.Error("bounded body is not deterministic")
	}
}

func TestBuildReviewBodyTruncationClosesMarkupAndKeepsMarker(t *testing.T) {
	in := testInput(t)
	in.Findings = nil
	var findings []*store.Finding
	long := strings.Repeat("hostile `path` <tag> @mention ", 60)
	for i := 0; i < 80; i++ {
		findings = append(findings, &store.Finding{
			ID: store.ID(fmt.Sprintf("f_long_%03d", i)), RunID: "run_1",
			Severity: review.SeverityError, Category: "security " + strings.Repeat("c", 120),
			Message: long,
			Evidence: []review.Evidence{{
				Path: fmt.Sprintf("internal/%s/%03d/file.go", strings.Repeat("deep/", 20), i),
				Side: review.SideNew, StartLine: i + 1, EndLine: i + 1,
			}},
			Suggestions: []review.Suggestion{{
				Title: strings.Repeat("Suggestion ", 10), Summary: long,
				Path: "internal/auth/token.go", StartLine: 2, EndLine: 2,
				Diff: "--- a/x\n+++ b/x\n@@ -1 +1 @@\n-" + strings.Repeat("```", 10) + "\n+" + strings.Repeat("x", 900) + "\n",
			}},
			Disposition: store.DispositionOpen,
		})
	}
	in.Findings = findings
	in.Run.Coverage = &review.Coverage{FilesSeen: 5, FilesAnalyzed: 5}
	body, comments := BuildReviewBody(in)
	if len(body) > maxBodyBytes {
		t.Fatalf("body length = %d exceeds hard bound %d", len(body), maxBodyBytes)
	}
	marker := forge.PublishMarker("run_1", testHeadSHA)
	if strings.Count(body, "<!-- diffotter:run=") != 1 || !strings.HasSuffix(body, marker+"\n") {
		t.Fatalf("marker not unique and last\n--- tail ---\n%s", body[len(body)-300:])
	}
	if !strings.Contains(body, "truncated at the deterministic size bound") {
		t.Errorf("expected deterministic truncation note")
	}
	assertBalancedMarkdown(t, body)
	for i, c := range comments {
		if len(c.Body) > maxInlineBodyBytes {
			t.Errorf("inline comment %d length = %d exceeds %d", i, len(c.Body), maxInlineBodyBytes)
		}
		if strings.Count(c.Body, "<!--") > 0 {
			t.Errorf("inline comment %d contains marker opener", i)
		}
	}
	if len(comments) != maxInlineComments {
		t.Errorf("comments = %d, want %d", len(comments), maxInlineComments)
	}
}

func TestBuildReviewBodyMobileReadability(t *testing.T) {
	body, _ := BuildReviewBody(testInput(t))
	lines := strings.Split(body, "\n")
	firstDetails := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "<details>") {
			firstDetails = i
			break
		}
	}
	if firstDetails < 0 {
		t.Fatal("expected collapsible details for identity/scope")
	}
	// Conclusion and reviewed short SHA are at the very top.
	if len(lines) < 3 || !strings.HasPrefix(lines[0], "## Needs attention") || !strings.Contains(lines[2], testHeadSHA[:12]) {
		t.Fatalf("conclusion or short SHA not at top: %q", lines[:min(4, len(lines))])
	}
	for i, line := range lines {
		if i < firstDetails && len(line) > 220 {
			t.Errorf("top line %d is %d bytes, too wide for mobile: %q", i, len(line), line)
		}
		if strings.HasPrefix(line, "|") {
			if strings.Count(line, "|") != 5 {
				t.Errorf("table row %d has unexpected column count: %q", i, line)
			}
			if len(line) > 230 {
				t.Errorf("table row %d is %d bytes, too wide for mobile: %q", i, len(line), line)
			}
		}
		if strings.HasPrefix(line, "- ") && len(line) > 320 {
			t.Errorf("list line %d is %d bytes, too wide for mobile: %q", i, len(line), line)
		}
	}
	// Full commit hashes stay inside the collapsed identity details rather than
	// the first screen.
	prefix := regexp.MustCompile(`\(<https://[^>]+>\)`).ReplaceAllString(strings.Join(lines[:firstDetails], "\n"), "")
	if strings.Contains(prefix, testHeadSHA) || strings.Contains(prefix, testBaseSHA) {
		t.Errorf("40-char hashes leak into the top screen\n%s", prefix)
	}
	// Top conclusion and evidence links are visible; exactly one risk line.
	if strings.Count(body, "**Risk:") != 1 {
		t.Errorf("risk lines = %d, want 1", strings.Count(body, "**Risk:"))
	}
	// Native details and summary only; no scripts/styles or external badges.
	for _, bad := range []string{"<script", "<style", "shields.io", "badge", "style="} {
		if strings.Contains(strings.ToLower(body), bad) {
			t.Errorf("body contains disallowed markup %q", bad)
		}
	}
}

func TestBuildReviewBodyHeroImageAppearance(t *testing.T) {
	in := testInput(t)
	without, _ := BuildReviewBody(in)
	withOutput := testInput(t)
	withOutput.Output = &policy.OutputPolicy{Appearance: &policy.OutputAppearance{
		HeroImageBaseURL: "https://static.example.com/diffotter/review/", Charts: boolPtr(false),
	}}
	with, _ := BuildReviewBody(withOutput)
	heroLines := `<picture>
<source media="(prefers-color-scheme: dark)" srcset="https://static.example.com/diffotter/review/review-hero-attention-dark.png">
<img src="https://static.example.com/diffotter/review/review-hero-attention-light.png" alt="" width="360">
</picture>`
	if !strings.HasPrefix(with, heroLines+"\n\n") {
		t.Fatalf("hero image markup missing at top\n--- body ---\n%s", with[:min(260, len(with))])
	}
	if strings.Contains(heroLines, "run_1") || strings.Contains(heroLines, testHeadSHA) || strings.Contains(heroLines, "?") || strings.Contains(heroLines, "octo") {
		t.Errorf("hero URLs carry per-PR data: %s", heroLines)
	}
	// Turning images off yields exactly the text-first default output.
	if got := strings.TrimPrefix(with, heroLines+"\n\n"); got != without {
		t.Errorf("image-off fallback differs from default text body\n--- got ---\n%s\n--- want ---\n%s", got, without)
	}
	// Invalid appearance constructed directly fails closed to text-only.
	bad := testInput(t)
	bad.Output = &policy.OutputPolicy{Appearance: &policy.OutputAppearance{HeroImageBaseURL: "javascript:alert(1)"}}
	badBody, _ := BuildReviewBody(bad)
	if strings.Contains(badBody, "<img") || badBody != without {
		t.Errorf("invalid hero URL was emitted\n%s", badBody)
	}
}

func TestBuildReviewBodyCoverageUnavailable(t *testing.T) {
	in := testInput(t)
	in.Run.Coverage = nil
	body, _ := BuildReviewBody(in)
	if !strings.Contains(body, "> **Coverage unavailable.** No coverage record is stored for this run; the analyzed file set is unknown") {
		t.Errorf("body missing coverage unavailable callout\n--- body ---\n%s", body)
	}
	if strings.Contains(body, "**Coverage:**") {
		t.Errorf("body rendered unavailable coverage as a clean fact\n%s", body)
	}
}

func TestBuildReviewBodyTestGaps(t *testing.T) {
	t.Run("code without tests", func(t *testing.T) {
		in := testInput(t)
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
		if !strings.Contains(body, "> **Test gap.**") || !strings.Contains(body, "code files changed with no test file updates in this snapshot") {
			t.Errorf("body missing missing-tests gap\n--- body ---\n%s", body)
		}
	})
	t.Run("tests included and full coverage", func(t *testing.T) {
		in := cleanInput(t)
		body, _ := BuildReviewBody(in)
		if !strings.Contains(body, "**Coverage:** 2 of 2 files analyzed; 1 test file updated.") {
			t.Errorf("body missing clean coverage/test facts\n--- body ---\n%s", body)
		}
		if strings.Contains(body, "Test gap") {
			t.Errorf("clean body reported a test gap\n%s", body)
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
	findings = append(findings, &store.Finding{
		ID: "g_unanchored", RunID: "run_1", Severity: review.SeverityInfo, Category: "style",
		Message: "no evidence", Disposition: store.DispositionOpen,
	})
	in.Findings = findings
	_, comments := BuildReviewBody(in)
	if len(comments) != maxInlineComments {
		t.Errorf("comments = %d, want bound %d", len(comments), maxInlineComments)
	}
	for i, c := range comments {
		if c.Body == "" || len(c.Body) > maxInlineBodyBytes {
			t.Errorf("comment %d invalid length %d", i, len(c.Body))
		}
		if c.Side != "RIGHT" {
			t.Errorf("comment %d side = %q, want RIGHT", i, c.Side)
		}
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

func assertBalancedMarkdown(t *testing.T, body string) {
	t.Helper()
	withoutMarker := body
	if idx := strings.LastIndex(withoutMarker, "\n\n<!-- diffotter:run="); idx >= 0 {
		withoutMarker = withoutMarker[:idx]
	}
	lower := strings.ToLower(withoutMarker)
	if opens, closes := strings.Count(lower, "<details"), strings.Count(lower, "</details"); opens != closes {
		t.Errorf("unbalanced details markup: %d opens, %d closes", opens, closes)
	}
	inFence := false
	for _, line := range strings.Split(withoutMarker, "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, "```") {
			if !inFence {
				inFence = true
			} else {
				inFence = false
			}
		}
	}
	if inFence {
		t.Errorf("unclosed code fence in truncated body")
	}
}

func TestSourceLinksFailClosedForUnsafeOrNonGitHubData(t *testing.T) {
	repo := &store.Repository{Owner: "octo", Name: "example", FullName: "octo/example"}
	snap := &store.Snapshot{Base: testBaseSHA, Head: testHeadSHA, PullRequestNumber: 42}
	ev := review.Evidence{Path: "internal/auth/token.go", Side: review.SideNew, StartLine: 2}
	if got := sourceLink(repo, snap, ev); got != "https://github.com/octo/example/blob/"+testHeadSHA+"/internal/auth/token.go#L2" {
		t.Fatalf("github source link = %q", got)
	}
	// A recorded PR URL with the expected repo/pull shape supplies its origin
	// (for GitHub Enterprise Server), while a mismatched or credentialed URL
	// is refused.
	snap.PRURL = "https://ghes.example.test/octo/example/pull/42"
	if got := sourceLink(repo, snap, ev); got != "https://ghes.example.test/octo/example/blob/"+testHeadSHA+"/internal/auth/token.go#L2" {
		t.Fatalf("GHES source link = %q", got)
	}
	for _, bad := range []string{
		"https://evil.example/other/repo/pull/42",
		"https://user:pass@ghes.example.test/octo/example/pull/42",
		"https://ghes.example.test/octo/example/pull/42?token=secret",
		"http://ghes.example.test/octo/example/pull/42",
	} {
		snap.PRURL = bad
		if got := sourceLink(repo, snap, ev); got != "" {
			t.Errorf("unsafe PR URL %q produced source link %q", bad, got)
		}
	}
	snap.PRURL = ""
	for _, badPath := range []string{"../secret.go", "/abs.go", "a\\b.go", "a/./b.go", "a//b.go"} {
		badEv := ev
		badEv.Path = badPath
		if got := sourceLink(repo, snap, badEv); got != "" {
			t.Errorf("unsafe path %q produced source link %q", badPath, got)
		}
	}
	badSnap := *snap
	badSnap.Head = "workbench-head"
	if got := sourceLink(repo, &badSnap, ev); got != "" {
		t.Errorf("non-commit fixture SHA produced source link %q", got)
	}
	gitlab := *repo
	gitlab.Forge = store.ForgeGitLab
	if got := sourceLink(&gitlab, snap, ev); got != "" {
		t.Errorf("non-GitHub forge produced guessed source link %q", got)
	}
}

func TestCustomTemplateWithAppearanceKeepsTemplateAndEscapesValues(t *testing.T) {
	in := customInput(t)
	in.Output = &policy.OutputPolicy{
		PRMessageTemplate:     "Custom review for {{repo}} PR #{{pull_number}} at {{head_sha}} ({{finding_count}} findings).",
		InlineCommentTemplate: "[{{severity}}] {{category}} at {{path}}:{{line}} - {{message}}",
		Appearance:            &policy.OutputAppearance{HeroImageBaseURL: "https://static.example.com/review"},
	}
	for i := range in.Findings {
		in.Findings[i].Message = "ping @octocat see https://evil.example"
	}
	body, comments := BuildReviewBody(in)
	if !strings.HasPrefix(body, "<picture>\n") || !strings.Contains(body, `<img src="https://static.example.com/review/review-hero-attention-light.png"`) {
		t.Fatalf("appearance hero missing with custom template\n%s", body)
	}
	if !strings.Contains(body, "Custom review for octo/example PR #42 at "+testHeadSHA+" (2 findings).") {
		t.Fatalf("custom template not honored\n%s", body)
	}
	if strings.Count(body, "<!-- diffotter:run=") != 1 {
		t.Fatalf("marker count changed with custom template")
	}
	if strings.Contains(body, "@octocat") || strings.Contains(body, "https://evil.example") {
		t.Fatalf("template values not escaped\n%s", body)
	}
	for _, cm := range comments {
		if strings.Contains(cm.Body, "@octocat") || strings.Contains(cm.Body, "https://evil.example") {
			t.Fatalf("custom inline template did not escape values: %q", cm.Body)
		}
	}
}
