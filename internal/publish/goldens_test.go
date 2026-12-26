package publish

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/prereview"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/suggest"
)

const goldenHeroBase = "https://static.diffotter.example/review"

func partialInput(t *testing.T) ReviewBodyInput {
	t.Helper()
	in := testInput(t)
	in.Findings = nil
	in.Run.Verdict = review.VerdictClean
	// Drop the test file so the 4 remaining files carry a real test gap.
	parts := strings.Split(string(testPatch(t)), "diff --git ")
	var kept []string
	for _, part := range parts {
		if part == "" || strings.Contains(part, "token_test.go") {
			continue
		}
		kept = append(kept, "diff --git "+part)
	}
	in.Snapshot.Patch = []byte(strings.Join(kept, ""))
	in.Run.Coverage = &review.Coverage{
		FilesSeen: 4, FilesAnalyzed: 2,
		Skipped: []review.SkippedFile{
			{Path: "assets/logo.png", Reason: "binary file"},
			{Path: "docs/old.md", Reason: "deleted file"},
		},
	}
	in.Run.MergeRisk = &review.MergeRisk{
		Level: 2, LevelName: "Low", Score: 2,
		Reasons: []string{"2 code file(s) changed with no test file updates", "Coverage gap: 2 of 4 seen file(s) were not analyzed"},
	}
	return in
}

func largeInput(t *testing.T) ReviewBodyInput {
	t.Helper()
	in := testInput(t)
	in.Repo = &store.Repository{ID: "repo_large", Owner: "acme", Name: "platform", FullName: "acme/platform"}
	in.Snapshot.PullRequestNumber = 86
	in.Snapshot.Head = "9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6"
	in.Run.Verdict = review.VerdictNeedsAttention
	in.Run.MergeRisk = &review.MergeRisk{
		Level: 5, LevelName: "Critical", Score: 14,
		Reasons: []string{
			"6 error finding(s) require attention before merge",
			"6 warning finding(s) anchored in changed lines",
			"5 security-sensitive path(s) touched (auth, webhook, security, secret or publish handling)",
			"1 database migration or SQL file(s) changed; verify forward compatibility and rollback safety",
		},
	}
	in.Run.PreMergeChecks = []review.PreMergeCheckResult{
		{ID: "tests", Title: "Tests updated", Kind: "tests_updated", Mode: "warning", Status: "pass", Detail: "2 test file(s) changed"},
		{ID: "issue", Title: "Linked issue", Kind: "linked_issue", Mode: "error", Status: "error", Detail: "No linked issue found"},
		{ID: "title", Title: "PR title requirements", Kind: "pr_title", Mode: "warning", Status: "skipped", Detail: "No pull request metadata is available for this local run"},
	}
	var patchLines []string
	files := make([]string, 0, 24)
	for i := 0; i < 20; i++ {
		p := fmt.Sprintf("internal/%s/service%02d.go", []string{"runtime", "api", "auth", "store"}[i%4], i)
		files = append(files, p)
		patchLines = append(patchLines,
			"diff --git a/"+p+" b/"+p,
			"--- a/"+p,
			"+++ b/"+p,
			"@@ -10,2 +10,3 @@",
			" package service",
			"+// bounded change "+fmt.Sprintf("%02d", i),
			" var ready = true",
		)
	}
	for i := 0; i < 2; i++ {
		p := fmt.Sprintf("internal/runtime/service%02d_test.go", i)
		files = append(files, p)
		patchLines = append(patchLines,
			"diff --git a/"+p+" b/"+p,
			"--- a/"+p,
			"+++ b/"+p,
			"@@ -1,1 +1,2 @@",
			" package runtime",
			"+func TestServiceChange() {}",
		)
	}
	migration := "internal/store/migrations/0042_review_scope.sql"
	files = append(files, migration)
	patchLines = append(patchLines,
		"diff --git a/"+migration+" b/"+migration,
		"--- /dev/null",
		"+++ b/"+migration,
		"@@ -0,0 +1,1 @@",
		"+ALTER TABLE review_scope ADD COLUMN checked BOOLEAN;",
	)
	docs := "docs/review-presentation.md"
	files = append(files, docs)
	patchLines = append(patchLines,
		"diff --git a/"+docs+" b/"+docs,
		"--- /dev/null",
		"+++ b/"+docs,
		"@@ -0,0 +1,2 @@",
		"+# Review presentation",
		"+Synthetic documentation change.",
	)
	patchLines = append(patchLines, "")
	in.Snapshot.Patch = []byte(strings.Join(patchLines, "\n"))
	in.Run.Coverage = &review.Coverage{FilesSeen: len(files), FilesAnalyzed: len(files)}
	var findings []*store.Finding
	for i := 0; i < 12; i++ {
		sev := review.SeverityWarning
		if i < 6 {
			sev = review.SeverityError
		}
		path := files[i%20]
		cat := []string{"security", "correctness", "reliability"}[i%3]
		msg := fmt.Sprintf("Synthetic finding %d: verify error handling before merging.", i+1)
		finding := &store.Finding{
			ID: store.ID(fmt.Sprintf("f_large_%d", i+1)), RunID: "run_1", Severity: sev, Category: cat,
			Message: msg, Disposition: store.DispositionOpen,
			Evidence: []review.Evidence{{Path: path, Side: review.SideNew, StartLine: 11, EndLine: 11}},
		}
		if i == 0 {
			finding.Suggestions = []review.Suggestion{{
				Title: "Guard the index", Summary: "Check the index before reading the service state.",
				Path: path, Side: review.SideNew, StartLine: 11, EndLine: 11,
				Diff: "--- a/" + path + "\n+++ b/" + path + "\n@@ -10,2 +10,3 @@\n package service\n+if idx < len(items) {\n var ready = true\n",
			}}
		}
		findings = append(findings, finding)
	}
	in.Findings = findings
	return in
}

type goldenScenario struct {
	name string
	hero heroState
	in   ReviewBodyInput
}

func goldenScenarios(t *testing.T) []goldenScenario {
	t.Helper()
	return []goldenScenario{
		{"clean", heroClean, cleanInput(t)},
		{"actionable", heroAttention, testInput(t)},
		{"fixable", heroAttention, fixableInput(t)},
		{"partial", heroIncomplete, partialInput(t)},
		{"large", heroAttention, largeInput(t)},
	}
}

// fixableInput runs the real suggestion generator, so the golden shows the
// fixes a worker would store.
func fixableInput(t *testing.T) ReviewBodyInput {
	t.Helper()
	in := testInput(t)
	in.Snapshot.Patch = []byte(strings.Join([]string{
		"diff --git a/internal/webhook/client.go b/internal/webhook/client.go",
		"--- a/internal/webhook/client.go",
		"+++ b/internal/webhook/client.go",
		"@@ -14,4 +14,6 @@ func newTransport() *http.Transport {",
		" \treturn &http.Transport{",
		" \t\tTLSClientConfig: &tls.Config{",
		"+\t\t\tInsecureSkipVerify: true,",
		"+\t\t\tMinVersion: tls.VersionTLS10,",
		" \t\t},",
		" \t}",
		"diff --git a/web/src/checkout.js b/web/src/checkout.js",
		"--- a/web/src/checkout.js",
		"+++ b/web/src/checkout.js",
		"@@ -30,2 +30,3 @@",
		" export function total(items) {",
		"+  debugger;",
		"   return items.reduce((sum, item) => sum + item.price, 0);",
		"diff --git a/internal/webhook/client_test.go b/internal/webhook/client_test.go",
		"--- a/internal/webhook/client_test.go",
		"+++ b/internal/webhook/client_test.go",
		"@@ -8,1 +8,2 @@",
		" func TestDeliver(t *testing.T) {",
		"+\tt.Parallel()",
	}, "\n") + "\n")
	in.Run.Coverage = &review.Coverage{FilesSeen: 3, FilesAnalyzed: 3}
	raw := suggest.Generate([]review.Finding{
		{Severity: review.SeverityError, Category: "security", Message: "TLS certificate verification is disabled for webhook delivery.",
			Evidence: []review.Evidence{{Path: "internal/webhook/client.go", Side: review.SideNew, StartLine: 16, EndLine: 16}}},
		{Severity: review.SeverityWarning, Category: "security", Message: "Weak TLS MinVersion allows TLS 1.0 connections.",
			Evidence: []review.Evidence{{Path: "internal/webhook/client.go", Side: review.SideNew, StartLine: 17, EndLine: 17}}},
		{Severity: review.SeverityWarning, Category: "debug-leftover", Message: "Debugger statement was added.",
			Evidence: []review.Evidence{{Path: "web/src/checkout.js", Side: review.SideNew, StartLine: 31, EndLine: 31}}},
	}, patch.Parse(in.Snapshot.Patch))
	in.Findings = nil
	for i, f := range raw {
		if len(f.Suggestions) != 1 {
			t.Fatalf("finding %d got %d generated suggestions, want 1", i, len(f.Suggestions))
		}
		in.Findings = append(in.Findings, &store.Finding{
			ID: store.ID(fmt.Sprintf("f_fix_%d", i+1)), RunID: "run_1", Severity: f.Severity, Category: f.Category, Message: f.Message,
			Evidence: f.Evidence, Suggestions: f.Suggestions, Disposition: store.DispositionOpen,
		})
	}
	risk := prereview.EvaluateRisk(prereview.Facts{
		Complete: true, ErrorFindings: 1, WarningFindings: 2, CodeFiles: 2, TestFiles: 1, FilesSeen: 3, FilesAnalyzed: 3, Added: 4,
		SensitivePaths: []string{"internal/webhook/client.go", "internal/webhook/client_test.go"},
	})
	in.Run.MergeRisk = &risk
	return in
}

func TestInlineFixOffersOnlyExactLineReplacements(t *testing.T) {
	_, comments := BuildReviewBody(fixableInput(t))
	for i, want := range []string{
		"\n\n```suggestion\n\t\t\tInsecureSkipVerify: false,\n```\n\n",
		"\n\n```suggestion\n\t\t\tMinVersion: tls.VersionTLS12,\n```\n\n",
		"\n\n```suggestion\n```\n\n",
	} {
		if !strings.Contains(comments[i].Body, want) {
			t.Errorf("comment %d missing %q\n%s", i, want, comments[i].Body)
		}
	}

	off := false
	for name, change := range map[string]func(in *ReviewBodyInput, f *store.Finding){
		"other forge": func(in *ReviewBodyInput, _ *store.Finding) { in.Repo.Forge = store.ForgeGitLab },
		"decided":     func(_ *ReviewBodyInput, f *store.Finding) { f.Disposition = store.DispositionAccepted },
		"stale line text": func(_ *ReviewBodyInput, f *store.Finding) {
			f.Suggestions[0].Diff = strings.Replace(f.Suggestions[0].Diff, "-\t\t\tInsecure", "-\t\tInsecure", 1)
		},
		"extra deletion": func(_ *ReviewBodyInput, f *store.Finding) {
			f.Suggestions[0].Diff = strings.Replace(f.Suggestions[0].Diff, " \t\t},", "-\t\t},", 1)
		},
		"detached line": func(_ *ReviewBodyInput, f *store.Finding) { f.Suggestions[0].Diff += "+\t// tail\n" },
		"other line": func(_ *ReviewBodyInput, f *store.Finding) {
			f.Suggestions[0].StartLine, f.Suggestions[0].EndLine = 17, 17
		},
		"range": func(_ *ReviewBodyInput, f *store.Finding) { f.Suggestions[0].EndLine = 17 },
		"comment opener": func(_ *ReviewBodyInput, f *store.Finding) {
			f.Suggestions[0].Diff = strings.Replace(f.Suggestions[0].Diff, "false,", "false, <!--", 1)
		},
		"oversized": func(_ *ReviewBodyInput, f *store.Finding) { f.Message = strings.Repeat("<", 1200) },
		"crlf": func(in *ReviewBodyInput, _ *store.Finding) {
			in.Snapshot.Patch = []byte(strings.ReplaceAll(string(in.Snapshot.Patch), "\n", "\r\n"))
		},
		"operator off": func(in *ReviewBodyInput, _ *store.Finding) {
			in.Output = &policy.OutputPolicy{Appearance: &policy.OutputAppearance{ApplySuggestions: &off}}
		},
		"section off": func(in *ReviewBodyInput, _ *store.Finding) {
			in.Output = &policy.OutputPolicy{Sections: &policy.OutputSections{Suggestions: &off}}
		},
	} {
		in := fixableInput(t)
		change(&in, in.Findings[0])
		_, comments := BuildReviewBody(in)
		if strings.Contains(comments[0].Body, "suggestion\n") {
			t.Errorf("%s: offered a one-click fix\n%s", name, comments[0].Body)
		}
	}
}

func TestCodeContextIsBoundedAndNeverQuotesCredentials(t *testing.T) {
	in := fixableInput(t)
	body, _ := BuildReviewBody(in)
	want := "```diff\n \treturn &http.Transport{\n \t\tTLSClientConfig: &tls.Config{\n+\t\t\tInsecureSkipVerify: true,\n+\t\t\tMinVersion: tls.VersionTLS10,\n \t\t},\n```"
	if strings.Count(body, want) != 1 {
		t.Errorf("cited lines missing\n%s", body)
	}
	if large, _ := BuildReviewBody(largeInput(t)); strings.Count(large, "(`f_large_") != 12 || strings.Count(large, ")\n\n```diff\n") != maxCodeContexts {
		t.Errorf("large review must quote exactly %d errors\n%s", maxCodeContexts, large)
	}
	off := false
	in.Output = &policy.OutputPolicy{Appearance: &policy.OutputAppearance{CodeContext: &off}}
	if quiet, _ := BuildReviewBody(in); strings.Contains(quiet, want) {
		t.Errorf("codeContext=false still quoted code")
	}

	for name, change := range map[string]func(in *ReviewBodyInput){
		"finding names a credential": func(in *ReviewBodyInput) { in.Findings[0].Message = "Stripe credential was added." },
		"neighbour holds a password": func(in *ReviewBodyInput) {
			in.Snapshot.Patch = []byte(strings.Replace(string(in.Snapshot.Patch), "MinVersion: tls.VersionTLS10", `password := "hunter2"`, 1))
		},
		"neighbour holds a known key shape": func(in *ReviewBodyInput) {
			in.Snapshot.Patch = []byte(strings.Replace(string(in.Snapshot.Patch), "MinVersion: tls.VersionTLS10", "x = "+"AK"+"IA"+strings.Repeat("Q", 16), 1))
		},
	} {
		in := fixableInput(t)
		change(&in)
		in.Findings[0].Suggestions = nil
		body, _ := BuildReviewBody(in)
		if first, _, _ := strings.Cut(body, "### ▲"); strings.Contains(first, "```") {
			t.Errorf("%s: quoted code\n%s", name, first)
		}
	}
}

func TestCalloutMatchesReviewState(t *testing.T) {
	kind := func(in ReviewBodyInput) string {
		body, _ := BuildReviewBody(in)
		if strings.Count(body, "\n> [!") > 1 {
			t.Errorf("more than one alert\n%s", body)
		}
		_, rest, ok := strings.Cut(body, "\n> [!")
		if !ok {
			return ""
		}
		name, _, _ := strings.Cut(rest, "]")
		return name
	}
	warning, info, gap, stale := fixableInput(t), fixableInput(t), cleanInput(t), testInput(t)
	warning.Findings = warning.Findings[1:]
	info.Findings = info.Findings[:1]
	info.Findings[0].Severity = review.SeverityInfo
	code, _, _ := strings.Cut(string(gap.Snapshot.Patch), "diff --git a/internal/auth/token_test.go")
	gap.Snapshot.Patch, gap.Run.Coverage = []byte(code), &review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}
	stale.Snapshot.Complete = false
	gitlab := testInput(t)
	gitlab.Repo.Forge = store.ForgeGitLab
	for _, tc := range []struct {
		name, want string
		in         ReviewBodyInput
	}{
		{"error", "CAUTION", testInput(t)}, {"warning", "WARNING", warning}, {"info", "NOTE", info}, {"partial", "WARNING", partialInput(t)},
		{"incomplete", "WARNING", stale}, {"clean with test gap", "NOTE", gap}, {"clean", "", cleanInput(t)}, {"other forge", "", gitlab},
	} {
		if got := kind(tc.in); got != tc.want {
			t.Errorf("%s: alert = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestReviewBodyGoldens(t *testing.T) {
	dir := filepath.Join("testdata", "goldens")
	update := os.Getenv("UPDATE_GOLDEN") == "1"
	for _, sc := range goldenScenarios(t) {
		body, comments := BuildReviewBody(sc.in)
		if comments == nil {
			comments = []forge.PullReviewComment{}
		}
		checkGoldenFile(t, filepath.Join(dir, sc.name+".md"), []byte(body), update)
		commentJSON, err := json.MarshalIndent(comments, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		commentJSON = append(commentJSON, '\n')
		checkGoldenFile(t, filepath.Join(dir, sc.name+".comments.json"), commentJSON, update)

		withImage := sc.in
		withImage.Output = &policy.OutputPolicy{Appearance: &policy.OutputAppearance{HeroImageBaseURL: goldenHeroBase}}
		imageBody, imageComments := BuildReviewBody(withImage)
		if len(imageComments) != len(comments) {
			t.Fatalf("%s image-on comment count changed", sc.name)
		}
		for i := range comments {
			if imageComments[i] != comments[i] {
				t.Fatalf("%s image-on inline comment %d changed", sc.name, i)
			}
		}
		_, textOnly, _ := strings.Cut(imageBody, "</picture>\n\n")
		if textOnly != body {
			t.Fatalf("%s image-off fallback must match text-only body", sc.name)
		}
		if sc.name == "partial" {
			for _, bad := range []string{"verdict clean", "verdict `clean`"} {
				if strings.Contains(body, bad) {
					t.Fatalf("partial golden shows unqualified clean verdict %q", bad)
				}
			}
		}
		if !strings.HasPrefix(imageBody, "<picture>\n") || !strings.Contains(imageBody, `<img src="`+goldenHeroBase+`/`+sc.hero.asset("light")+`"`) {
			t.Fatalf("%s missing its %q hero asset", sc.name, sc.hero)
		}
		checkGoldenFile(t, filepath.Join(dir, sc.name+".image-on.md"), []byte(imageBody), update)
	}
}

func checkGoldenFile(t *testing.T, path string, got []byte, update bool) {
	t.Helper()
	if update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (run UPDATE_GOLDEN=1 to regenerate)", path, err)
	}
	if string(want) != string(got) {
		t.Errorf("golden %s differs from renderer output\n--- want ---\n%s\n--- got ---\n%s", path, want, got)
	}
}

func TestLargeCaseWorstFirstDrilldownEvidence(t *testing.T) {
	in := largeInput(t)
	body, comments := BuildReviewBody(in)
	if len(body) > maxBodyBytes {
		t.Fatalf("large body = %d bytes, exceeds %d", len(body), maxBodyBytes)
	}
	// Errors sort before warnings; every detailed entry is an error.
	detailed, rest, _ := strings.Cut(body, "<summary>More findings (7)</summary>")
	if strings.Count(detailed, "### ◆ Error in") != maxCompactVisibleRows || strings.Contains(detailed, "### ▲") || strings.Index(rest, "**◆ Error in") > strings.Index(rest, "**▲ Warning in") {
		t.Fatalf("findings are not worst-first\n%s", body)
	}
	if !strings.Contains(body, "<summary>More findings (7)</summary>") {
		t.Fatalf("large finding drilldown missing")
	}
	if !strings.Contains(body, "**▲ Warning in correctness (`f_large_11`):**") || !strings.Contains(body, "[open line](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/") {
		t.Fatalf("compact remainder row missing preserved ID/anchor/link")
	}
	if !strings.Contains(body, "| Runtime and core | `████████` +15 | ◆\u00a04 ▲\u00a05 |") {
		t.Fatalf("large change map summary missing")
	}
	if !strings.Contains(body, "<summary>Files and review scope (24 files)</summary>") {
		t.Fatalf("large file drilldown missing")
	}
	if len(comments) != 12 {
		t.Fatalf("large inline comments = %d, want 12", len(comments))
	}
	for i, cm := range comments {
		want := "**◆ Error in "
		if i >= 6 {
			want = "**▲ Warning in "
		}
		if !strings.HasPrefix(cm.Body, want) {
			t.Errorf("comment %d not worst-first: %q", i, cm.Body[:min(40, len(cm.Body))])
		}
	}
	top := body
	if idx := strings.Index(top, "<details>"); idx >= 0 {
		top = top[:idx]
	}
	if len(top) > 2600 {
		t.Errorf("large top screen = %d bytes, want scannable <= 2600", len(top))
	}
	if strings.Count(body, "## Findings") != 1 || strings.Count(body, "Run `/diffotter explain <id>`") != 1 {
		t.Errorf("shared findings intro should appear once")
	}
}
