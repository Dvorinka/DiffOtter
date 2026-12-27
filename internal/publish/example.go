package publish

import (
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/prereview"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/suggest"
)

// Example names for previews without a stored run.
const (
	ExampleFindings = "findings"
	ExampleClean    = "clean"
	ExamplePartial  = "partial"
)

const exampleCode = `diff --git a/internal/webhook/client.go b/internal/webhook/client.go
--- a/internal/webhook/client.go
+++ b/internal/webhook/client.go
@@ -14,4 +14,6 @@ func newTransport() *http.Transport {
 	return &http.Transport{
 		TLSClientConfig: &tls.Config{
+			InsecureSkipVerify: true,
+			MinVersion: tls.VersionTLS10,
 		},
 	}
diff --git a/web/src/checkout.js b/web/src/checkout.js
--- a/web/src/checkout.js
+++ b/web/src/checkout.js
@@ -30,2 +30,3 @@
 export function total(items) {
+  debugger;
   return items.reduce((sum, item) => sum + item.price, 0);
`

const exampleTest = `diff --git a/internal/webhook/client_test.go b/internal/webhook/client_test.go
--- a/internal/webhook/client_test.go
+++ b/internal/webhook/client_test.go
@@ -8,1 +8,2 @@
 func TestDeliver(t *testing.T) {
+	t.Parallel()
`

const exampleImage = `diff --git a/assets/banner.png b/assets/banner.png
index 1f2e3d4..5a6b7c8 100644
Binary files a/assets/banner.png and b/assets/banner.png differ
`

// ExampleInput returns an invented review for showing a look before any pull
// request was reviewed. Suggestions and risk come from the real generators.
// ok is false for an unknown name.
func ExampleInput(name string) (ReviewBodyInput, bool) {
	in := ReviewBodyInput{
		Repo: &store.Repository{ID: "repo_example", Owner: "acme", Name: "shop", FullName: "acme/shop"},
		Snapshot: &store.Snapshot{
			ID: "snap_example", RepositoryID: "repo_example", PullRequestNumber: 128, Complete: true,
			Base: "4b1d0c7e9a2f35d8c6b7a1e0f9d8c7b6a5948372", Head: "a3f9c2e71b5d4860fe2d9c8b7a6051423f1e0d9c",
			Patch: []byte(exampleCode + exampleTest),
		},
		Run: &store.Run{
			ID: "run_example", SnapshotID: "snap_example", State: review.StateCompleted,
			PolicyRevision: "example", PolicySource: "example", Verdict: review.VerdictNeedsAttention,
			Coverage: &review.Coverage{FilesSeen: 3, FilesAnalyzed: 3},
			PreMergeChecks: []review.PreMergeCheckResult{
				{ID: "tests", Title: "Tests updated", Kind: "tests_updated", Mode: "warning", Status: review.PreMergeCheckStatusPass, Detail: "1 test file changed"},
				{ID: "issue", Title: "Linked issue", Kind: "linked_issue", Mode: "warning", Status: review.PreMergeCheckStatusPass, Detail: "Issue #97 is linked"},
			},
		},
	}
	facts := prereview.Facts{Complete: true, CodeFiles: 2, TestFiles: 1, FilesSeen: 3, FilesAnalyzed: 3, Added: 4}
	switch name {
	case ExampleFindings:
		line := func(path string, n int) []review.Evidence {
			return []review.Evidence{{Path: path, Side: review.SideNew, StartLine: n, EndLine: n}}
		}
		raw := suggest.Generate([]review.Finding{
			{Severity: review.SeverityError, Category: "security", Message: "TLS certificate verification is disabled for webhook delivery.", Evidence: line("internal/webhook/client.go", 16)},
			{Severity: review.SeverityWarning, Category: "security", Message: "Weak TLS MinVersion allows TLS 1.0 connections.", Evidence: line("internal/webhook/client.go", 17)},
			{Severity: review.SeverityWarning, Category: "debug-leftover", Message: "Debugger statement was added.", Evidence: line("web/src/checkout.js", 31)},
		}, patch.Parse(in.Snapshot.Patch))
		for i, f := range raw {
			in.Findings = append(in.Findings, &store.Finding{
				ID: store.ID("f_example_" + string(rune('1'+i))), RunID: in.Run.ID, Severity: f.Severity, Category: f.Category,
				Message: f.Message, Evidence: f.Evidence, Suggestions: f.Suggestions, Disposition: store.DispositionOpen,
			})
		}
		facts.ErrorFindings, facts.WarningFindings, facts.SensitivePaths = 1, 2, []string{"internal/webhook/client.go"}
	case ExampleClean:
		in.Snapshot.Patch = []byte(strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(exampleCode,
			"InsecureSkipVerify: true", "ServerName: endpoint.Host"), "tls.VersionTLS10", "tls.VersionTLS13"),
			"  debugger;", "  if (!items.length) return 0;") + exampleTest)
		in.Run.Verdict = review.VerdictClean
	case ExamplePartial:
		in.Snapshot.Patch = []byte(exampleCode[strings.Index(exampleCode, "diff --git a/web"):] + exampleImage)
		in.Snapshot.Patch = []byte(strings.ReplaceAll(string(in.Snapshot.Patch), "  debugger;", "  if (!items.length) return 0;"))
		in.Run.Verdict = review.VerdictClean
		in.Run.Coverage = &review.Coverage{FilesSeen: 2, FilesAnalyzed: 1, Skipped: []review.SkippedFile{{Path: "assets/banner.png", Reason: "binary file"}}}
		in.Run.PreMergeChecks = nil
		facts = prereview.Facts{Complete: true, CodeFiles: 1, FilesSeen: 2, FilesAnalyzed: 1, Added: 1}
	default:
		return ReviewBodyInput{}, false
	}
	risk := prereview.EvaluateRisk(facts)
	in.Run.MergeRisk = &risk
	return in, true
}
