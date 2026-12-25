package engine

import (
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

func TestSummarizeSnapshotRiskAndSubsystems(t *testing.T) {
	raw := "diff --git a/internal/auth/webhook.go b/internal/auth/webhook.go\n" +
		"--- a/internal/auth/webhook.go\n" +
		"+++ b/internal/auth/webhook.go\n" +
		"@@ -1 +1,3 @@\n" +
		" package auth\n" +
		"+var a = 1\n" +
		"+var b = 2\n" +
		"diff --git a/internal/store/migrations/0009.sql b/internal/store/migrations/0009.sql\n" +
		"--- /dev/null\n" +
		"+++ b/internal/store/migrations/0009.sql\n" +
		"@@ -0,0 +1 @@\n" +
		"+CREATE TABLE t (id text);\n"
	parsed := patch.Parse([]byte(raw))
	findings := []SummaryFinding{
		{Severity: review.SeverityError, Category: "security", Path: "internal/auth/webhook.go"},
		{Severity: review.SeverityWarning, Category: "database", Path: "internal/store/migrations/0009.sql", Suppressed: true},
	}
	s := SummarizeSnapshot("snap_1", true, nil, parsed, findings)
	if s.RiskLevel != "high" {
		t.Fatalf("riskLevel = %q, want high (score=%d)", s.RiskLevel, s.RiskScore)
	}
	if len(s.Subsystems) != 2 || s.Subsystems[0].Name != "internal/auth" || s.Subsystems[0].FindingCount != 1 {
		t.Fatalf("unexpected subsystems: %+v", s.Subsystems)
	}
	if s.CodeFilesChanged != 2 || s.TestFilesChanged != 0 {
		t.Fatalf("code=%d test=%d, want 2/0", s.CodeFilesChanged, s.TestFilesChanged)
	}
	if len(s.Walkthrough) < 3 {
		t.Fatalf("expected >= 3 walkthrough bullets, got %+v", s.Walkthrough)
	}
	// Clean snapshot with tests and no findings is low risk.
	cleanRaw := "diff --git a/docs/readme.md b/docs/readme.md\n--- a/docs/readme.md\n+++ b/docs/readme.md\n@@ -1 +1 @@\n-old\n+new\n"
	clean := SummarizeSnapshot("snap_2", true, nil, patch.Parse([]byte(cleanRaw)), nil)
	if clean.RiskLevel != "low" {
		t.Fatalf("clean riskLevel = %q, want low (score=%d)", clean.RiskLevel, clean.RiskScore)
	}
}
