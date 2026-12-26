package publish

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

func TestBuildReviewBodyMergeRiskAndChecks(t *testing.T) {
	in := testInput(t)
	in.Run.MergeRisk = &review.MergeRisk{
		Level:     4,
		LevelName: "High",
		Score:     8,
		Reasons:   []string{"1 security-sensitive path(s) touched", "code changed without tests"},
	}
	in.Run.PreMergeChecks = []review.PreMergeCheckResult{
		{ID: "tests", Title: "Tests updated", Kind: "tests_updated", Mode: "error", Status: "error", Detail: "1 code file(s) changed with no test file updates"},
		{ID: "title", Title: "PR title requirements", Kind: "pr_title", Mode: "warning", Status: "skipped", Detail: "Skipped: no pull request metadata is available for this local run; the check is neither passed nor failed"},
	}
	body, _ := BuildReviewBody(in)
	if !strings.Contains(body, "`■■■■■■■■□□` **Risk: High (Level 4, score 8).** 1 security-sensitive path touched; code changed without tests.") {
		t.Fatalf("body missing merge risk explanation:\n%s", body)
	}
	if strings.Count(body, "**Risk:") != 1 || strings.Contains(body, "Merge risk") {
		t.Fatalf("body must have one unified risk explanation:\n%s", body)
	}
	if !strings.Contains(body, "## Pre-merge checks") {
		t.Fatalf("body missing pre-merge checks section:\n%s", body)
	}
	if !strings.Contains(body, "- **◆ Error:** Tests updated. ") {
		t.Fatalf("body missing check result:\n%s", body)
	}
	if !strings.Contains(body, "- **Skipped:** PR title requirements. ") {
		t.Fatalf("body missing skipped check:\n%s", body)
	}
	// Exactly one marker survives.
	if strings.Count(body, "<!-- diffotter:") != 1 {
		t.Fatalf("marker count = %d", strings.Count(body, "<!-- diffotter:"))
	}
}

func TestBuildReviewBodyDefaultUnchangedWithoutPreReview(t *testing.T) {
	// A run stored before migration 0024 has no merge risk and no checks:
	// the default body must not gain new sections.
	in := testInput(t)
	body, _ := BuildReviewBody(in)
	if strings.Contains(body, "Merge risk: Level") {
		t.Fatalf("default body gained a merge risk line:\n%s", body)
	}
	if strings.Contains(body, "## Pre-merge checks") {
		t.Fatalf("default body gained a pre-merge checks section:\n%s", body)
	}
}

func TestBuildReviewBodyIgnoredCheckKeepsStatus(t *testing.T) {
	in := testInput(t)
	in.Run.PreMergeChecks = []review.PreMergeCheckResult{
		{
			ID: "tests", Title: "Tests updated", Kind: "tests_updated", Mode: "error",
			Status: "error", Detail: "violation",
			Ignored: &review.PreMergeCheckIgnore{Reason: "accepted risk", Actor: "alice"},
		},
	}
	body, _ := BuildReviewBody(in)
	if !strings.Contains(body, "- **◆ Error:** Tests updated. ") {
		t.Fatalf("ignored check must keep its error status:\n%s", body)
	}
	if !strings.Contains(body, "(ignored by alice: accepted risk)") {
		t.Fatalf("body missing ignore info:\n%s", body)
	}
}

func TestCustomBodyRealChecksReplacePlaceholder(t *testing.T) {
	in := testInput(t)
	in.Output = &policy.OutputPolicy{}
	in.Run.MergeRisk = &review.MergeRisk{Level: 2, LevelName: "Low", Score: 2, Reasons: []string{"one warning"}}
	in.Run.PreMergeChecks = []review.PreMergeCheckResult{
		{ID: "issue", Title: "Linked issue", Kind: "linked_issue", Mode: "error", Status: "pass", Detail: "Pull request links 1 issue(s)"},
	}
	body, _ := BuildReviewBody(in)
	if !strings.Contains(body, "- Level: 2 (Low) (score 2)") {
		t.Fatalf("custom body missing real merge risk:\n%s", body)
	}
	if strings.Contains(body, "No configured pre-merge checks for this run.") {
		t.Fatalf("custom body kept the placeholder despite configured checks:\n%s", body)
	}
	if !strings.Contains(body, "[pass] Linked issue (mode error): Pull request links 1 issue(s)") {
		t.Fatalf("custom body missing real check:\n%s", body)
	}
}

func TestCustomBodyPlaceholderKeptWhenUnconfigured(t *testing.T) {
	in := testInput(t)
	in.Output = &policy.OutputPolicy{}
	body, _ := BuildReviewBody(in)
	if !strings.Contains(body, "No configured pre-merge checks for this run.") {
		t.Fatalf("custom body must keep the placeholder when no checks are configured:\n%s", body)
	}
}
