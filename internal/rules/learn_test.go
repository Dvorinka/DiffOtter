package rules

import (
	"strings"
	"testing"
	"time"
)

func TestLearnFromReviewsWindowExclusionsAndShadowMode(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	findings := []PastFinding{
		// Old finding outside 30-day window -> ignored.
		{ID: "f_old", PullNumber: 1, Category: "style", Path: "a.go", Disposition: "dismissed", DispositionNote: "too old", CreatedAt: now.AddDate(0, 0, -45)},
		// Excluded author finding -> ignored and counted.
		{ID: "f_bot", PullNumber: 2, PRAuthor: "dependabot[bot]", Category: "security", Path: "go.mod", Disposition: "dismissed", DispositionNote: "bot noise", CreatedAt: now.AddDate(0, 0, -2)},
		// Excluded disposition actor -> ignored and counted.
		{ID: "f_ex_actor", PullNumber: 3, DispositionBy: "ignored-user", Category: "security", Path: "a.go", Disposition: "dismissed", DispositionNote: "skip", CreatedAt: now.AddDate(0, 0, -3)},
		// Valid dismissed group with rationale.
		{ID: "f_dis_1", Repository: "octo/api", PullNumber: 10, PRAuthor: "alice", Category: "debug-leftover", Severity: "warning", Path: "scripts/dev.ts", Disposition: "dismissed", DispositionNote: "Debugger statements are allowed in local dev scripts.", DispositionBy: "bob", CreatedAt: now.AddDate(0, 0, -5)},
		{ID: "f_dis_2", Repository: "octo/api", PullNumber: 11, PRAuthor: "alice", Category: "debug-leftover", Severity: "warning", Path: "scripts/tool.ts", Disposition: "dismissed", DispositionBy: "carol", CreatedAt: now.AddDate(0, 0, -4)},
		// Valid reinforced accepted/fixed group.
		{ID: "f_fix_1", Repository: "octo/api", PullNumber: 12, PRAuthor: "alice", Category: "timeout", Severity: "warning", Path: "internal/net/client.go", LifecycleState: "fixed", CreatedAt: now.AddDate(0, 0, -6)},
		{ID: "f_fix_2", Repository: "octo/api", PullNumber: 13, PRAuthor: "bob", Category: "timeout", Severity: "warning", Path: "internal/net/dial.go", Disposition: "accepted", DispositionBy: "alice", CreatedAt: now.AddDate(0, 0, -2)},
	}
	notes := []PastNote{
		{ID: "n_bot", PullNumber: 2, Author: "dependabot[bot]", Path: "go.mod", Body: "Always verify dependency hashes before bumping.", CreatedAt: now.AddDate(0, 0, -1)},
		{ID: "n_short", PullNumber: 4, Author: "alice", Path: "a.go", Body: "Looks good", CreatedAt: now.AddDate(0, 0, -1)},
		{ID: "n_valid", Repository: "octo/api", PullNumber: 14, PRAuthor: "alice", Author: "lead", Path: "internal/auth/token.go", Body: "Always verify clock skew tolerance before changing token expiry checks.", CreatedAt: now.AddDate(0, 0, -1)},
	}

	cands, sum := LearnFromReviews(findings, notes, LearnOptions{
		WindowDays:      30,
		ExcludedAuthors: []string{"@dependabot[bot]", "ignored-user"},
		Now:             now,
	})
	if sum.WindowDays != 30 || sum.ExcludedSkipped != 3 || sum.DraftedCount != 3 || len(cands) != 3 {
		t.Fatalf("unexpected learn result: sum=%+v cands=%+v", sum, cands)
	}
	for _, c := range cands {
		if c.Mode != "shadow_only" || c.Source != "learned_reviews" || !strings.HasPrefix(c.RuleKey, "learned.") {
			t.Fatalf("candidate violated shadow_only/source/key invariant: %+v", c)
		}
		if c.Attribution == "" {
			t.Fatalf("candidate missing attribution: %+v", c)
		}
	}

	// Deterministic idempotency: passing existing keys skips duplicates.
	existing := map[string]bool{cands[0].RuleKey: true}
	cands2, sum2 := LearnFromReviews(findings, notes, LearnOptions{
		WindowDays:       30,
		ExcludedAuthors:  []string{"dependabot[bot]", "ignored-user"},
		ExistingRuleKeys: existing,
		Now:              now,
	})
	if sum2.ExistingSkipped != 1 || len(cands2) != 2 {
		t.Fatalf("expected 1 existing skipped and 2 remaining, got sum=%+v len=%d", sum2, len(cands2))
	}
}
