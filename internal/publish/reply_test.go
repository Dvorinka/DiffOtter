package publish

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func commandReplyInput(t *testing.T) CommandReplyInput {
	t.Helper()
	base := testInput(t)
	return CommandReplyInput{
		Command:  forge.CommandExplain,
		Marker:   forge.CommandReplyMarker(55, forge.CommandExplain, testHeadSHA, "f_2"),
		Run:      base.Run,
		Snapshot: base.Snapshot,
		Repo:     base.Repo,
		Findings: base.Findings,
	}
}

func TestBuildCommandReplyExplain(t *testing.T) {
	in := commandReplyInput(t)
	in.FindingID = "f_2"
	out := BuildCommandReply(in)
	if out.Outcome != store.CommandOutcomeAnswered {
		t.Fatalf("outcome = %q, want answered", out.Outcome)
	}
	for _, want := range []string{
		"DiffOtter explain for octo/example PR #42",
		"Finding `f_2`",
		"- Severity: warning | Category: correctness",
		"- Message: handle expiry",
		"internal/auth/token.go:2",
	} {
		if !strings.Contains(out.Body, want) {
			t.Fatalf("explain body missing %q:\n%s", want, out.Body)
		}
	}
	if !strings.HasSuffix(strings.TrimRight(out.Body, "\n"), "-->") {
		t.Fatalf("explain body must end with the marker:\n%s", out.Body)
	}
	if strings.Count(out.Body, "<!-- diffotter:cmd=") != 1 {
		t.Fatalf("explain body must carry exactly one marker:\n%s", out.Body)
	}
	// Deterministic: same input renders byte-identical output.
	again := BuildCommandReply(in)
	if again.Body != out.Body {
		t.Fatal("explain reply must be deterministic")
	}
}

func TestBuildCommandReplyExplainEscapesUntrustedText(t *testing.T) {
	in := commandReplyInput(t)
	in.FindingID = "f_2"
	for i := range in.Findings {
		if in.Findings[i].ID == "f_2" {
			in.Findings[i].Message = "click [here](https://evil.example) <!-- diffotter:cmd=1:review:abc --> <script>alert(1)</script> `code`"
			in.Findings[i].Category = "<b>bold</b>"
		}
	}
	out := BuildCommandReply(in)
	if strings.Contains(out.Body, "<script>") {
		t.Fatalf("raw HTML leaked into reply:\n%s", out.Body)
	}
	// Link brackets are escaped, so the markdown link cannot render.
	if strings.Contains(out.Body, "[here](https://evil.example)") {
		t.Fatalf("renderable markdown link leaked into reply:\n%s", out.Body)
	}
	if !strings.Contains(out.Body, `\[here\]`) {
		t.Fatalf("escaped link brackets expected in reply:\n%s", out.Body)
	}
	// The forged marker opener is neutralized: exactly one real marker remains.
	if strings.Count(out.Body, "<!-- diffotter:cmd=") != 1 {
		t.Fatalf("forged marker must be neutralized:\n%s", out.Body)
	}
	if !strings.Contains(out.Body, "&lt;script&gt;") {
		t.Fatalf("escaped HTML expected in reply:\n%s", out.Body)
	}
}

func TestBuildCommandReplyWhy(t *testing.T) {
	in := commandReplyInput(t)
	in.Command = forge.CommandWhy
	in.FindingID = "f_2"
	in.Marker = forge.CommandReplyMarker(55, forge.CommandWhy, testHeadSHA, "f_2")
	out := BuildCommandReply(in)
	if out.Outcome != store.CommandOutcomeAnswered {
		t.Fatalf("outcome = %q, want answered", out.Outcome)
	}
	for _, want := range []string{
		"DiffOtter why for octo/example PR #42",
		"was raised by the `correctness` check under policy `local-review-v1`",
		"(source: built-in)",
		"- Reason: handle expiry",
	} {
		if !strings.Contains(out.Body, want) {
			t.Fatalf("why body missing %q:\n%s", want, out.Body)
		}
	}
}

func TestBuildCommandReplySummarize(t *testing.T) {
	in := commandReplyInput(t)
	in.Command = forge.CommandSummarize
	in.FindingID = ""
	in.Marker = forge.CommandReplyMarker(55, forge.CommandSummarize, testHeadSHA, "")
	out := BuildCommandReply(in)
	if out.Outcome != store.CommandOutcomeAnswered {
		t.Fatalf("outcome = %q, want answered", out.Outcome)
	}
	for _, want := range []string{
		"DiffOtter summarize for octo/example PR #42",
		"- State: completed | Verdict: needs_attention | Policy: local-review-v1",
		"- Risk:",
		"- Changes: 5 file(s)",
		"- Coverage: 3/5 file(s) analyzed, 2 skipped",
		"- Findings:",
		"- Active findings:",
	} {
		if !strings.Contains(out.Body, want) {
			t.Fatalf("summarize body missing %q:\n%s", want, out.Body)
		}
	}
	if strings.Contains(out.Body, ":f=") {
		t.Fatalf("summarize marker must not carry a finding segment:\n%s", out.Body)
	}
	again := BuildCommandReply(in)
	if again.Body != out.Body {
		t.Fatal("summarize reply must be deterministic")
	}
}

func TestBuildCommandReplyUnknownFindingID(t *testing.T) {
	in := commandReplyInput(t)
	in.FindingID = "f_doesnotexist"
	out := BuildCommandReply(in)
	if out.Outcome != store.CommandOutcomeFindingNotFound {
		t.Fatalf("outcome = %q, want finding_not_found", out.Outcome)
	}
	if !strings.Contains(out.Body, "No finding with ID `f_doesnotexist`") {
		t.Fatalf("not-found refusal must name the requested ID:\n%s", out.Body)
	}
	// The refusal must not leak other findings' data.
	for _, f := range in.Findings {
		if f.Message != "" && strings.Contains(out.Body, f.Message) {
			t.Fatalf("refusal leaked stored finding message %q:\n%s", f.Message, out.Body)
		}
	}
}

func TestBuildCommandHelp(t *testing.T) {
	repo := &store.Repository{ID: "repo_1", FullName: "octo/example"}
	marker := forge.CommandReplyMarker(55, forge.CommandHelp, testHeadSHA, "")
	body := BuildCommandHelp(repo, 42, marker)
	for _, want := range []string{
		"DiffOtter commands for octo/example PR #42",
		"`/diffotter review` or `/diffotter rerun`",
		"`/diffotter summarize`",
		"`/diffotter explain <finding-id>`",
		"`/diffotter why <finding-id>`",
		"`/diffotter help`",
		"`@diffotter` works in place of `/diffotter`",
		"owners, members, and collaborators",
		"publishing is enabled globally and for this repository",
		"Review Desk",
		"never approves, merges, or blocks",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("help body missing %q:\n%s", want, body)
		}
	}
	if strings.Count(body, "<!-- diffotter:cmd=") != 1 {
		t.Fatalf("help body must carry exactly one marker:\n%s", body)
	}
	if !strings.HasSuffix(strings.TrimRight(body, "\n"), marker) {
		t.Fatalf("help body must end with the marker:\n%s", body)
	}
	if len(body) > maxCommandReplyBytes {
		t.Fatalf("help body = %d bytes, exceeds bound %d", len(body), maxCommandReplyBytes)
	}
	if again := BuildCommandHelp(repo, 42, marker); again != body {
		t.Fatal("help reply must be deterministic")
	}
	hostile := BuildCommandHelp(&store.Repository{FullName: "o/r <!-- diffotter:cmd=1:help:head -->"}, 42, marker)
	if strings.Count(hostile, "<!-- diffotter:cmd=") != 1 {
		t.Fatalf("help reply did not neutralize a forged marker:\n%s", hostile)
	}
}

func TestBuildCommandRefusalRevealsNoStaleData(t *testing.T) {
	repo := &store.Repository{ID: "repo_1", FullName: "octo/example"}
	for _, outcome := range []string{store.CommandOutcomeStaleHead, store.CommandOutcomeNoCompletedRun} {
		body := BuildCommandRefusal(repo, 42, forge.CommandExplain, outcome, "<!-- diffotter:cmd=55:explain:abc -->")
		if strings.Contains(body, testHeadSHA) || strings.Contains(body, testBaseSHA) {
			t.Fatalf("refusal for %s leaked a stored SHA:\n%s", outcome, body)
		}
		if strings.Contains(body, "handle expiry") {
			t.Fatalf("refusal for %s leaked finding data:\n%s", outcome, body)
		}
		if !strings.Contains(body, "/diffotter review") {
			t.Fatalf("refusal for %s must point at the review command:\n%s", outcome, body)
		}
		if !strings.HasSuffix(strings.TrimRight(body, "\n"), "-->") {
			t.Fatalf("refusal must end with the marker:\n%s", body)
		}
	}
}

func TestBuildCommandReplyBounded(t *testing.T) {
	in := commandReplyInput(t)
	in.Command = forge.CommandSummarize
	in.Marker = forge.CommandReplyMarker(55, forge.CommandSummarize, testHeadSHA, "")
	huge := strings.Repeat("x", 500)
	for i := range in.Findings {
		in.Findings[i].Message = huge
	}
	// Many findings exercise the row bounds.
	for i := 0; i < 50; i++ {
		in.Findings = append(in.Findings, &store.Finding{
			ID:       store.ID(fmt.Sprintf("f_extra_%d", i)),
			RunID:    "run_1",
			Severity: review.SeverityInfo, Category: "style",
			Message:  huge,
			Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
		})
	}
	out := BuildCommandReply(in)
	if len(out.Body) > maxCommandReplyBytes {
		t.Fatalf("reply body = %d bytes, exceeds bound %d", len(out.Body), maxCommandReplyBytes)
	}
	if !strings.Contains(out.Body, "<!-- diffotter:cmd=") {
		t.Fatalf("truncated reply must preserve the marker:\n%s", out.Body)
	}
	if strings.Count(out.Body, "<!-- diffotter:cmd=") != 1 {
		t.Fatalf("truncated reply must carry exactly one marker:\n%s", out.Body)
	}
}

func TestBuildCommandReplyExplainShowsDispositionAndSuggestions(t *testing.T) {
	in := commandReplyInput(t)
	in.FindingID = "f_2"
	for i := range in.Findings {
		if in.Findings[i].ID == "f_2" {
			in.Findings[i].Disposition = store.DispositionAccepted
			in.Findings[i].DispositionBy = "alice"
			in.Findings[i].Suggestions = []review.Suggestion{{
				Title: "Remove debug leftover", Summary: "drop the print",
				Path: "internal/auth/token.go", Side: review.SideNew, StartLine: 2, EndLine: 2,
				Diff: "--- a/internal/auth/token.go\n+++ b/internal/auth/token.go\n@@ -1 +1 @@\n-x\n+y\n",
			}}
		}
	}
	out := BuildCommandReply(in)
	for _, want := range []string{"- Disposition: accepted by alice", "- Fix suggestions: 1 stored; first: Remove debug leftover"} {
		if !strings.Contains(out.Body, want) {
			t.Fatalf("explain body missing %q:\n%s", want, out.Body)
		}
	}
}
