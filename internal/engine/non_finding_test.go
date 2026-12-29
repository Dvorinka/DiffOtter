package engine

import (
	"context"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

type fixedCandidatesProvider struct {
	candidates []Candidate
}

func (p *fixedCandidatesProvider) ID() string { return "fixed-candidates" }
func (p *fixedCandidatesProvider) Review(_ context.Context, _ Request) (Response, error) {
	return Response{Findings: p.candidates}, nil
}

func TestIsNonFindingMessageDropsChatterAndPreservesRealDefects(t *testing.T) {
	dropped := []string{
		"No violations.",
		"no violation",
		"No issues found.",
		"No actionable findings",
		"LGTM!",
		"Looks good to me.",
		"Nothing to report",
		"All clear.",
		"Earlier finding is now resolved.",
		"Previous finding is now resolved - handled by the guard clause.",
		"This issue is already resolved in the current patch.",
		"No security issues found in the changed code.",
	}
	for _, msg := range dropped {
		if !isNonFindingMessage(msg) {
			t.Errorf("expected chatter %q to be dropped", msg)
		}
	}

	preserved := []string{
		"No validation on user input before building the SQL query.",
		"No timeout set on http.Client; requests can hang indefinitely.",
		"No error check on rows.Err() after iteration completes.",
		"No authentication middleware protects this handler.",
		"No violations check is bypassed when admin is true.",
	}
	for _, msg := range preserved {
		if isNonFindingMessage(msg) {
			t.Errorf("real defect %q was falsely dropped as non-finding", msg)
		}
	}
}

func TestRunDropsLLMChatterWithoutIncompleteOrDroppedCount(t *testing.T) {
	patchText := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n package a\n+var x = 1\n"
	snap := testSnapshot(patchText, snapshot.File{Path: "a.go", Status: snapshot.FileModified, Added: 1})
	prov := &fixedCandidatesProvider{
		candidates: []Candidate{
			{
				Severity: "info",
				Category: "correctness",
				Message:  "No violations.",
				Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 2, EndLine: 2}},
			},
			{
				Severity: "info",
				Category: "correctness",
				Message:  "Earlier finding is now resolved.",
			},
		},
	}
	res := Run(context.Background(), snap, Options{Provider: prov})
	if res.State != review.StateCompleted || res.Verdict != review.VerdictClean {
		t.Fatalf("expected completed/clean, got %s/%s reasons=%v findings=%+v", res.State, res.Verdict, res.IncompleteReasons, res.Findings)
	}
	if len(res.Findings) != 0 {
		t.Fatalf("expected 0 findings after dropping chatter, got %+v", res.Findings)
	}
}

func TestRunPreservesRealNoPrefixFinding(t *testing.T) {
	patchText := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n package a\n+var x = input\n"
	snap := testSnapshot(patchText, snapshot.File{Path: "a.go", Status: snapshot.FileModified, Added: 1})
	prov := &fixedCandidatesProvider{
		candidates: []Candidate{
			{
				Severity: "warning",
				Category: "security",
				Message:  "No validation on user input before passing it downstream.",
				Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 2, EndLine: 2}},
			},
		},
	}
	res := Run(context.Background(), snap, Options{Provider: prov})
	if res.State != review.StateCompleted || len(res.Findings) != 1 {
		t.Fatalf("expected real 'No ...' finding preserved, got state=%s findings=%+v", res.State, res.Findings)
	}
}
