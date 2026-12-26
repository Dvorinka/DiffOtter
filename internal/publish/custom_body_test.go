package publish

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func boolPtr(v bool) *bool { return &v }

func customInput(t *testing.T) ReviewBodyInput {
	t.Helper()
	in := testInput(t)
	in.Findings = []*store.Finding{
		{
			ID: "f_1", Severity: "warning", Category: "security", Message: "TLS verification is disabled",
			Evidence:    []review.Evidence{{Path: "internal/auth/token.go", Side: review.SideNew, StartLine: 3, EndLine: 3}},
			Suggestions: []review.Suggestion{{Title: "Re-enable TLS", Summary: "Flip the bypass.", Path: "internal/auth/token.go", Side: review.SideNew, StartLine: 3, EndLine: 3, Diff: "--- a/internal/auth/token.go\n+++ b/internal/auth/token.go\n@@ -1,3 +1,3 @@\n line\n-old\n+new\n"}},
		},
		{
			ID: "f_2", Severity: "info", Category: "style", Message: "minor note",
			Evidence: []review.Evidence{{Path: "docs/old.md", Side: review.SideOld, StartLine: 1, EndLine: 1}},
		},
	}
	return in
}

func TestDefaultOutputUnchangedWhenUnconfigured(t *testing.T) {
	in := customInput(t)
	first, c1 := BuildReviewBody(in)
	again, c2 := BuildReviewBody(in)
	if first != again || len(c1) != len(c2) {
		t.Fatal("default output not deterministic")
	}
	for _, want := range []string{"## Needs attention: 1 warning, 1 info finding", "## What changed", "## Findings", "**Risk:", "**Coverage"} {
		if !strings.Contains(first, want) {
			t.Fatalf("default output missing %q", want)
		}
	}
	for _, absent := range []string{"## Summary", "## Walkthrough", "## Test gaps", "## Merge risk", "## Pre-merge checks", "## Coverage", "## Suggestions", "## Finishing touches", "## Review guidance"} {
		if strings.Contains(first, absent) {
			t.Fatalf("default output unexpectedly contains %q", absent)
		}
	}
}

func TestCustomOutputEverySectionToggle(t *testing.T) {
	sections := []struct {
		name    string
		heading string
		set     func(*policy.OutputSections, *bool)
	}{
		{"summary", "## Summary", func(s *policy.OutputSections, v *bool) { s.Summary = v }},
		{"walkthrough", "## Walkthrough", func(s *policy.OutputSections, v *bool) { s.Walkthrough = v }},
		{"mergeRisk", "## Merge risk", func(s *policy.OutputSections, v *bool) { s.MergeRisk = v }},
		{"preMergeChecks", "## Pre-merge checks", func(s *policy.OutputSections, v *bool) { s.PreMergeChecks = v }},
		{"coverage", "## Coverage", func(s *policy.OutputSections, v *bool) { s.Coverage = v }},
		{"findings", "## Findings", func(s *policy.OutputSections, v *bool) { s.Findings = v }},
		{"suggestions", "## Suggestions", func(s *policy.OutputSections, v *bool) { s.Suggestions = v }},
		{"finishingTouches", "## Finishing touches", func(s *policy.OutputSections, v *bool) { s.FinishingTouches = v }},
	}
	for _, tc := range sections {
		t.Run(tc.name, func(t *testing.T) {
			in := customInput(t)
			sec := &policy.OutputSections{}
			tc.set(sec, boolPtr(true))
			in.Output = &policy.OutputPolicy{Sections: sec}
			body, _ := BuildReviewBody(in)
			if !strings.Contains(body, tc.heading) {
				t.Fatalf("enabled section %q missing:\n%s", tc.heading, body)
			}
			if n := strings.Count(body, "<!-- diffotter:run="); n != 1 {
				t.Fatalf("marker count = %d, want 1", n)
			}
			sec2 := &policy.OutputSections{}
			tc.set(sec2, boolPtr(false))
			in.Output = &policy.OutputPolicy{Sections: sec2}
			bodyOff, _ := BuildReviewBody(in)
			if strings.Contains(bodyOff, tc.heading) {
				t.Fatalf("disabled section %q still present:\n%s", tc.heading, bodyOff)
			}
		})
	}
	// Findings disabled also suppresses inline comments.
	in := customInput(t)
	in.Output = &policy.OutputPolicy{Sections: &policy.OutputSections{Findings: boolPtr(false)}}
	_, comments := BuildReviewBody(in)
	if len(comments) != 0 {
		t.Fatalf("findings disabled still produced %d inline comments", len(comments))
	}
}

func TestCustomOutputTemplatesTonePathInstructionsAndBounds(t *testing.T) {
	in := customInput(t)
	in.Output = &policy.OutputPolicy{
		Tone:                  "concise and direct",
		Language:              "en-US",
		FormattingNotes:       "avoid emoji and jargon",
		PRMessageTemplate:     "Review for {{repo}} PR #{{pull_number}} at {{head_sha}} ({{finding_count}} findings, {{inline_count}} inline, risk {{risk_level}}/{{risk_score}}).",
		InlineCommentTemplate: "[{{severity}}] {{category}} {{path}}:{{line}} ({{side}}, {{finding_id}}, {{suggestion_count}} suggestions) - {{message}}",
		PathInstructions: []policy.PathInstruction{
			{Pattern: "internal/*/*.go", Instruction: "Verify TLS settings."},
			{Pattern: "other/*", Instruction: "Unmatched note should not appear."},
		},
	}
	body, comments := BuildReviewBody(in)
	for _, want := range []string{
		"Review for octo/example PR #42 at " + testHeadSHA + " (2 findings, 2 inline, risk ",
		"## Review guidance",
		"- Tone: concise and direct",
		"- Language: en-US",
		"- Formatting notes: avoid emoji and jargon",
		"## Merge risk",
		"## Pre-merge checks",
		"## Coverage",
		"## Walkthrough",
		"## Findings",
		"## Suggestions",
		"## Finishing touches",
		"## Path instructions",
		"- `internal/*/*.go`: Verify TLS settings. (matched `internal/auth/token.go, internal/auth/token_test.go`)",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("custom body missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Unmatched note should not appear") {
		t.Errorf("unmatched path instruction leaked:\n%s", body)
	}
	if len(comments) != 2 {
		t.Fatalf("comments = %+v, want 2", comments)
	}
	var tokenComment string
	for _, cm := range comments {
		if cm.Path == "internal/auth/token.go" {
			tokenComment = cm.Body
			if !strings.Contains(cm.Body, "[warning] security internal/auth/token.go:3 (RIGHT, f\\_1, 1 suggestions)") {
				t.Fatalf("custom inline comment = %q", cm.Body)
			}
			if strings.Contains(cm.Body, "<!--") {
				t.Fatalf("inline comment allowed HTML comment opener: %q", cm.Body)
			}
		}
	}
	if tokenComment == "" {
		t.Fatalf("missing token finding comment in %+v", comments)
	}
	if n := strings.Count(body, "<!-- diffotter:run="); n != 1 {
		t.Fatalf("marker count = %d, want 1", n)
	}
	if !strings.HasSuffix(body, "<!-- diffotter:run=run_1:head="+testHeadSHA+" -->\n") {
		t.Fatalf("body does not end with exactly one marker:\n%s", body)
	}

	// Template literal marker injection is neutralized so only the renderer marker exists.
	in.Output = &policy.OutputPolicy{PRMessageTemplate: "Hello <!-- diffotter:run=fake:head=x --> {{repo}}"}
	body, _ = BuildReviewBody(in)
	if strings.Count(body, "<!-- diffotter:run=") != 1 || !strings.Contains(body, "&lt;!-- diffotter:run=fake") {
		t.Fatalf("template marker forgery not neutralized:\n%s", body)
	}
}

func TestCustomOutputIncompleteRunDoesNotRenderUnassessedFindings(t *testing.T) {
	for name, markIncomplete := range map[string]func(*ReviewBodyInput){
		"incomplete snapshot": func(in *ReviewBodyInput) {
			in.Snapshot.Complete = false
			in.Snapshot.IncompleteReasons = []string{"patch capture truncated"}
		},
		"incomplete run": func(in *ReviewBodyInput) {
			in.Run.State = review.StateIncomplete
			in.Run.IncompleteReasons = []string{"provider timeout"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			in := customInput(t)
			in.Run.Verdict = review.VerdictClean
			in.Run.MergeRisk = &review.MergeRisk{Level: 5, LevelName: "Critical", Score: 14, Reasons: []string{"1 error finding"}}
			in.Findings = append(in.Findings,
				&store.Finding{ID: "f_s", Severity: review.SeverityWarning, Category: "style", Message: "hidden suppressed note", Suppressed: true, Evidence: []review.Evidence{{Path: "internal/auth/token.go", Side: review.SideNew, StartLine: 3}}},
				&store.Finding{ID: "f_d", Severity: review.SeverityWarning, Category: "style", Message: "hidden dismissed note", Disposition: store.DispositionDismissed, Evidence: []review.Evidence{{Path: "internal/auth/token.go", Side: review.SideNew, StartLine: 3}}},
			)
			markIncomplete(&in)
			in.Output = &policy.OutputPolicy{
				PRMessageTemplate: "Custom status for {{repo}} PR #{{pull_number}}: {{finding_count}} findings, {{inline_count}} inline, risk {{risk_level}}/{{risk_score}}, verdict {{verdict}}.",
			}
			body, comments := BuildReviewBody(in)
			for _, want := range []string{
				"Custom status for octo/example PR #42: 0 findings, 0 inline, risk not assessed/unavailable, verdict not assessed.",
				"| Verdict: not assessed (run incomplete) |",
				"- Risk: not assessed (incomplete snapshot or run)",
				"## Findings\n- Findings not assessed: the run is incomplete.",
				"## Suggestions\n- Suggestions not assessed: the run is incomplete.",
			} {
				if !strings.Contains(body, want) {
					t.Errorf("incomplete custom body missing %q:\n%s", want, body)
				}
			}
			for _, bad := range []string{
				"TLS verification is disabled", "minor note", "hidden suppressed note", "hidden dismissed note",
				"Re-enable TLS", "Flip the bypass.", "1 finding", "2 findings", "1 error finding", "Critical", "Level: 5",
				"verdict clean", "[warning]", "suppressed by policy", "dismissed by a reviewer",
			} {
				if strings.Contains(body, bad) {
					t.Errorf("incomplete custom body leaked unassessed data %q:\n%s", bad, body)
				}
			}
			if len(comments) != 0 {
				t.Errorf("incomplete custom run produced %d inline comments, want 0", len(comments))
			}
			if n := strings.Count(body, "<!-- diffotter:run="); n != 1 {
				t.Errorf("marker count = %d, want 1", n)
			}
		})
	}
}
