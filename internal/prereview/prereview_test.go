package prereview

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

func baseFacts() Facts {
	return Facts{
		Complete:      true,
		Paths:         []string{"internal/a/a.go"},
		Added:         10,
		Deleted:       2,
		CodeFiles:     1,
		TestFiles:     1,
		FilesSeen:     1,
		FilesAnalyzed: 1,
	}
}

func TestEvaluateRiskLevelBoundaries(t *testing.T) {
	cases := []struct {
		name      string
		mutate    func(*Facts)
		wantLevel int
	}{
		{"minimal", func(f *Facts) {}, 1},
		{"low single warning", func(f *Facts) { f.WarningFindings = 1 }, 2},
		{"low churn", func(f *Facts) { f.Added = 400 }, 2},
		{"low missing tests", func(f *Facts) { f.TestFiles = 0 }, 2},
		{"low sensitive", func(f *Facts) { f.SensitivePaths = []string{"internal/auth/a.go"} }, 2},
		{"moderate combined", func(f *Facts) {
			f.TestFiles = 0
			f.WarningFindings = 1
		}, 3},
		{"high combined", func(f *Facts) {
			f.TestFiles = 0
			f.SensitivePaths = []string{"internal/auth/a.go"}
			f.WarningFindings = 1
		}, 4},
		{"critical many errors", func(f *Facts) {
			f.ErrorFindings = 3
			f.TestFiles = 0
			f.SensitivePaths = []string{"internal/auth/a.go"}
			f.MigrationPaths = []string{"migrations/0001.sql"}
			f.Added = 2000
		}, 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := baseFacts()
			tc.mutate(&f)
			risk := EvaluateRisk(f)
			if risk.Level != tc.wantLevel {
				t.Fatalf("level = %d, want %d (score %d, reasons %v)", risk.Level, tc.wantLevel, risk.Score, risk.Reasons)
			}
			if risk.LevelName != review.MergeRiskLevelName(tc.wantLevel) {
				t.Fatalf("levelName = %q, want %q", risk.LevelName, review.MergeRiskLevelName(tc.wantLevel))
			}
			if err := review.ValidateMergeRisk(&risk); err != nil {
				t.Fatalf("validate: %v", err)
			}
		})
	}
}

func TestEvaluateRiskIncompleteNeverLow(t *testing.T) {
	f := baseFacts()
	f.Complete = false
	f.IncompleteReasons = []string{"patch too large"}
	risk := EvaluateRisk(f)
	if risk.Level < review.MergeRiskLevelHigh {
		t.Fatalf("incomplete risk level = %d, want >= %d", risk.Level, review.MergeRiskLevelHigh)
	}
	joined := strings.Join(risk.Reasons, " ")
	if !strings.Contains(joined, "incomplete") {
		t.Fatalf("reasons must name the incompleteness: %v", risk.Reasons)
	}
	// Even a otherwise pristine incomplete snapshot never rates minimal.
	pristine := Facts{Complete: false}
	if got := EvaluateRisk(pristine).Level; got < review.MergeRiskLevelHigh {
		t.Fatalf("pristine incomplete level = %d, want >= 4", got)
	}
}

func TestEvaluateRiskDeterministic(t *testing.T) {
	f := baseFacts()
	f.ErrorFindings = 2
	f.SensitivePaths = []string{"b.go", "a.go"}
	first := EvaluateRisk(f)
	for i := 0; i < 5; i++ {
		again := EvaluateRisk(f)
		if again.Level != first.Level || again.Score != first.Score || strings.Join(again.Reasons, "|") != strings.Join(first.Reasons, "|") {
			t.Fatalf("run %d differs: %+v vs %+v", i, again, first)
		}
	}
}

func TestEvaluateRiskNoFactorsReason(t *testing.T) {
	risk := EvaluateRisk(baseFacts())
	if risk.Level != review.MergeRiskLevelMinimal {
		t.Fatalf("level = %d, want 1", risk.Level)
	}
	if len(risk.Reasons) == 0 {
		t.Fatal("minimal risk still carries an explicit reason")
	}
}

func checkCfg(id, kind, mode string) policy.PreMergeCheckConfig {
	return policy.PreMergeCheckConfig{ID: id, Kind: kind, Mode: mode}
}

func TestEvaluateChecksModes(t *testing.T) {
	f := baseFacts()
	f.TestFiles = 0 // tests_updated violates
	cfg := &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
		checkCfg("t_off", policy.PreMergeCheckKindTestsUpdated, "off"),
		checkCfg("t_warn", policy.PreMergeCheckKindTestsUpdated, "warning"),
		checkCfg("t_err", policy.PreMergeCheckKindTestsUpdated, "error"),
	}}
	results := EvaluateChecks(cfg, f)
	if len(results) != 3 {
		t.Fatalf("results = %d, want 3", len(results))
	}
	want := map[string]string{
		"t_off":  review.PreMergeCheckStatusSkipped,
		"t_warn": review.PreMergeCheckStatusWarning,
		"t_err":  review.PreMergeCheckStatusError,
	}
	for _, r := range results {
		if r.Status != want[r.ID] {
			t.Errorf("check %s status = %q, want %q (detail %q)", r.ID, r.Status, want[r.ID], r.Detail)
		}
		if err := review.ValidatePreMergeCheckResult(r); err != nil {
			t.Errorf("check %s invalid: %v", r.ID, err)
		}
	}
}

func TestEvaluateChecksPass(t *testing.T) {
	f := baseFacts()
	cfg := &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
		checkCfg("t1", policy.PreMergeCheckKindTestsUpdated, "error"),
	}}
	results := EvaluateChecks(cfg, f)
	if len(results) != 1 || results[0].Status != review.PreMergeCheckStatusPass {
		t.Fatalf("results = %+v, want one pass", results)
	}
}

func TestEvaluateChecksIncompleteAllUnknown(t *testing.T) {
	f := baseFacts()
	f.Complete = false
	f.IncompleteReasons = []string{"snapshot incomplete"}
	cfg := &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
		checkCfg("t1", policy.PreMergeCheckKindTestsUpdated, "error"),
		checkCfg("t2", policy.PreMergeCheckKindPRTitle, "warning"),
		checkCfg("t3", policy.PreMergeCheckKindLinkedIssue, "error"),
	}}
	results := EvaluateChecks(cfg, f)
	if len(results) != 3 {
		t.Fatalf("results = %d, want 3", len(results))
	}
	for _, r := range results {
		if r.Status != review.PreMergeCheckStatusUnknown {
			t.Errorf("check %s status = %q, want unknown; incomplete runs never report clean checks", r.ID, r.Status)
		}
		if !strings.Contains(r.Detail, "incomplete") {
			t.Errorf("check %s detail %q must name incompleteness", r.ID, r.Detail)
		}
	}
}

func TestEvaluateChecksNoPRMetadataSkipped(t *testing.T) {
	f := baseFacts() // HasPRMetadata false
	cfg := &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
		checkCfg("title", policy.PreMergeCheckKindPRTitle, "error"),
		checkCfg("desc", policy.PreMergeCheckKindPRDescription, "error"),
		checkCfg("issue", policy.PreMergeCheckKindLinkedIssue, "error"),
	}}
	results := EvaluateChecks(cfg, f)
	for _, r := range results {
		if r.Status != review.PreMergeCheckStatusSkipped {
			t.Errorf("check %s status = %q, want skipped without PR metadata", r.ID, r.Status)
		}
		if !strings.Contains(r.Detail, "no pull request metadata") {
			t.Errorf("check %s detail %q must give the explicit reason", r.ID, r.Detail)
		}
	}
}

func TestEvaluateChecksPRTitle(t *testing.T) {
	f := baseFacts()
	f.HasPRMetadata = true
	f.PRTitle = "feat: add thing"
	cfg := &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
		{ID: "len", Kind: policy.PreMergeCheckKindPRTitle, Mode: "error", MinLength: 100},
		{ID: "pat", Kind: policy.PreMergeCheckKindPRTitle, Mode: "warning", Pattern: "fix:*"},
		{ID: "tpl", Kind: policy.PreMergeCheckKindPRTitle, Mode: "error", Template: "feat:"},
		{ID: "ok", Kind: policy.PreMergeCheckKindPRTitle, Mode: "error", Pattern: "feat:*", MinLength: 5},
	}}
	results := EvaluateChecks(cfg, f)
	want := map[string]string{"len": "error", "pat": "warning", "tpl": "pass", "ok": "pass"}
	for _, r := range results {
		if r.Status != want[r.ID] {
			t.Errorf("check %s status = %q, want %q (%s)", r.ID, r.Status, want[r.ID], r.Detail)
		}
	}
}

func TestEvaluateChecksPRDescription(t *testing.T) {
	f := baseFacts()
	f.HasPRMetadata = true
	f.PRBody = "## Summary\nsome text\n"
	cfg := &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
		{ID: "sect_ok", Kind: policy.PreMergeCheckKindPRDescription, Mode: "error", RequiredSections: []string{"## Summary"}},
		{ID: "sect_missing", Kind: policy.PreMergeCheckKindPRDescription, Mode: "warning", RequiredSections: []string{"## Test plan"}},
		{ID: "min", Kind: policy.PreMergeCheckKindPRDescription, Mode: "error", MinLength: 1000},
	}}
	results := EvaluateChecks(cfg, f)
	want := map[string]string{"sect_ok": "pass", "sect_missing": "warning", "min": "error"}
	for _, r := range results {
		if r.Status != want[r.ID] {
			t.Errorf("check %s status = %q, want %q (%s)", r.ID, r.Status, want[r.ID], r.Detail)
		}
	}
}

func TestEvaluateChecksLinkedIssue(t *testing.T) {
	f := baseFacts()
	f.HasPRMetadata = true
	cfg := &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
		checkCfg("issue", policy.PreMergeCheckKindLinkedIssue, "error"),
	}}
	if got := EvaluateChecks(cfg, f); got[0].Status != review.PreMergeCheckStatusError {
		t.Fatalf("no linked issue status = %q, want error", got[0].Status)
	}
	f.LinkedIssueCount = 2
	if got := EvaluateChecks(cfg, f); got[0].Status != review.PreMergeCheckStatusPass {
		t.Fatalf("linked issue status = %q, want pass (%s)", got[0].Status, got[0].Detail)
	}
}

func TestEvaluateChecksTestsUpdatedNotApplicable(t *testing.T) {
	f := baseFacts()
	f.CodeFiles = 0
	f.TestFiles = 0
	f.Paths = []string{"README.md"}
	cfg := &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
		checkCfg("t", policy.PreMergeCheckKindTestsUpdated, "error"),
	}}
	if got := EvaluateChecks(cfg, f); got[0].Status != review.PreMergeCheckStatusNotApplicable {
		t.Fatalf("status = %q, want not_applicable", got[0].Status)
	}
}

func TestEvaluateChecksCompanionKinds(t *testing.T) {
	f := baseFacts()
	f.Paths = []string{"internal/a/a.go", "internal/auth/login.go"}
	f.CodeFiles = 2
	f.SensitivePaths = []string{"internal/auth/login.go"}
	f.MigrationPaths = []string{"migrations/0001_x.sql"}
	cfg := &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
		{ID: "changelog", Kind: policy.PreMergeCheckKindChangelogDocs, Mode: "warning",
			CompanionPaths: []string{"CHANGELOG*", "docs/*"}},
		{ID: "migration", Kind: policy.PreMergeCheckKindMigrationSafety, Mode: "error",
			CompanionPaths: []string{"docs/*"}},
		{ID: "security", Kind: policy.PreMergeCheckKindSecuritySensitive, Mode: "error",
			CompanionPaths: []string{"internal/auth/*_test.go"}},
		{ID: "custom", Kind: policy.PreMergeCheckKindCustomPaths, Mode: "warning",
			Paths: []string{"internal/auth/*"}, CompanionPaths: []string{"docs/*"}},
	}}
	results := EvaluateChecks(cfg, f)
	want := map[string]string{
		"changelog": "warning", // no CHANGELOG or docs changed
		"migration": "error",   // no docs companion
		"security":  "error",   // no auth test companion
		"custom":    "warning", // no docs companion
	}
	for _, r := range results {
		if r.Status != want[r.ID] {
			t.Errorf("check %s status = %q, want %q (%s)", r.ID, r.Status, want[r.ID], r.Detail)
		}
	}
	// Adding the companion files turns every check into a pass.
	f.Paths = append(f.Paths, "CHANGELOG.md", "docs/migration.md", "internal/auth/login_test.go")
	results = EvaluateChecks(cfg, f)
	for _, r := range results {
		if r.Status != review.PreMergeCheckStatusPass {
			t.Errorf("check %s status = %q, want pass with companions (%s)", r.ID, r.Status, r.Detail)
		}
	}
}

func TestEvaluateChecksMigrationNoneChanged(t *testing.T) {
	f := baseFacts()
	cfg := &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
		{ID: "m", Kind: policy.PreMergeCheckKindMigrationSafety, Mode: "error", CompanionPaths: []string{"docs/*"}},
		{ID: "s", Kind: policy.PreMergeCheckKindSecuritySensitive, Mode: "error", CompanionPaths: []string{"docs/*"}},
	}}
	results := EvaluateChecks(cfg, f)
	for _, r := range results {
		if r.Status != review.PreMergeCheckStatusPass {
			t.Errorf("check %s status = %q, want pass when nothing relevant changed", r.ID, r.Status)
		}
	}
}

func TestEvaluateChecksCustomPathsNotApplicable(t *testing.T) {
	f := baseFacts()
	cfg := &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
		{ID: "c", Kind: policy.PreMergeCheckKindCustomPaths, Mode: "error",
			Paths: []string{"deploy/*"}, CompanionPaths: []string{"docs/*"}},
	}}
	if got := EvaluateChecks(cfg, f); got[0].Status != review.PreMergeCheckStatusNotApplicable {
		t.Fatalf("status = %q, want not_applicable", got[0].Status)
	}
}

func TestEvaluateChecksNilConfig(t *testing.T) {
	if got := EvaluateChecks(nil, baseFacts()); got != nil {
		t.Fatalf("nil config results = %v, want nil", got)
	}
	if got := EvaluateChecks(&policy.PreMergeChecksPolicy{}, baseFacts()); got != nil {
		t.Fatalf("empty config results = %v, want nil", got)
	}
}

func TestEvaluateChecksDeterministicAndBounded(t *testing.T) {
	f := baseFacts()
	f.HasPRMetadata = true
	f.PRTitle = strings.Repeat("x", 500)
	cfg := &policy.PreMergeChecksPolicy{Checks: []policy.PreMergeCheckConfig{
		{ID: "t", Kind: policy.PreMergeCheckKindPRTitle, Mode: "error", MinLength: 10000, Template: strings.Repeat("y", 400)},
	}}
	first := EvaluateChecks(cfg, f)
	for i := 0; i < 3; i++ {
		again := EvaluateChecks(cfg, f)
		if len(again) != len(first) || again[0].Status != first[0].Status || again[0].Detail != first[0].Detail {
			t.Fatalf("run %d differs", i)
		}
	}
	if len(first[0].Detail) > review.MaxPreMergeCheckDetailBytes {
		t.Fatalf("detail exceeds bound: %d", len(first[0].Detail))
	}
}

func TestFactsFromPartsIncompleteSnapshot(t *testing.T) {
	facts := FactsFromParts(nil, false, []string{"capture failed"}, review.StateIncomplete, review.Coverage{}, nil, nil, "", "", 0, false)
	if facts.Complete {
		t.Fatal("incomplete snapshot must not produce complete facts")
	}
	risk := EvaluateRisk(facts)
	if risk.Level < review.MergeRiskLevelHigh {
		t.Fatalf("level = %d, want >= 4", risk.Level)
	}
}
