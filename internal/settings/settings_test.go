package settings

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestPrecedenceAndBootstrapBoundary(t *testing.T) {
	env := map[string]string{
		"DIFFOTTER_DSN":             "postgres://secret",
		"DIFFOTTER_WORK_MODE":       "triage",
		"DIFFOTTER_PUBLISH_ENABLED": "false",
		"DIFFOTTER_REVIEW_DRAFTS":   "true",
	}
	lookup := func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
	overrides := map[string]string{
		"workMode":       "overview",
		"publishEnabled": "true",
		"dsn":            "should-ignore",
	}
	fields := Resolve(overrides, lookup, map[string]string{"DIFFOTTER_WORK_MODE": "triage"})
	byKey := map[string]EffectiveField{}
	for _, f := range fields {
		byKey[f.Key] = f
	}
	if byKey["workMode"].Value != "overview" || byKey["workMode"].Source != SourceOverride || !byKey["workMode"].Drifted {
		t.Fatalf("workMode override should win over env and report drift: %+v", byKey["workMode"])
	}
	if byKey["reviewDrafts"].Value != "true" || byKey["reviewDrafts"].Source != SourceEnvironment {
		t.Fatalf("reviewDrafts should fall back to env: %+v", byKey["reviewDrafts"])
	}
	if byKey["reviewCadence"].Value != "every_push" || byKey["reviewCadence"].Source != SourceDefault {
		t.Fatalf("reviewCadence should fall back to default: %+v", byKey["reviewCadence"])
	}
	if byKey["dsn"].Source != SourceBootstrap || byKey["dsn"].Value != "" || !byKey["dsn"].KeySet {
		t.Fatalf("dsn must stay bootstrap-only and redacted: %+v", byKey["dsn"])
	}
}

func TestAtomicManagedEnvWritebackAndSafety(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "operator.env")
	initial := "# Keep this comment\nUNMANAGED_KEY=stay-here\nDIFFOTTER_WORK_MODE=triage\n"
	if err := os.WriteFile(envPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	overrides := map[string]string{
		"workMode":       "overview",
		"publishEnabled": "true",
		"apiBaseUrl":     "https://diffotter.example.com",
	}
	st := SyncManagedEnv(envPath, overrides)
	if st.State != "synced" {
		t.Fatalf("sync failed: %+v", st)
	}
	fi, err := os.Stat(envPath)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600, got %o", fi.Mode().Perm())
	}
	raw, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, "# Keep this comment") || !strings.Contains(s, "UNMANAGED_KEY=stay-here") {
		t.Fatalf("comments or unmanaged keys lost:\n%s", s)
	}
	if !strings.Contains(s, "DIFFOTTER_WORK_MODE=overview") || !strings.Contains(s, "DIFFOTTER_PUBLISH_ENABLED=true") {
		t.Fatalf("overrides missing:\n%s", s)
	}

	// Unsetting removes owned key from managed file while preserving unmanaged.
	delete(overrides, "publishEnabled")
	st = SyncManagedEnv(envPath, overrides)
	if st.State != "synced" {
		t.Fatalf("resync failed: %+v", st)
	}
	raw, _ = os.ReadFile(envPath)
	if strings.Contains(string(raw), "DIFFOTTER_PUBLISH_ENABLED") {
		t.Fatalf("unset key should be removed:\n%s", string(raw))
	}

	// Symlink refusal.
	linkPath := filepath.Join(dir, "sym.env")
	if err := os.Symlink(envPath, linkPath); err != nil {
		t.Fatal(err)
	}
	if st := SyncManagedEnv(linkPath, overrides); st.State != "error" {
		t.Fatalf("expected symlink refusal, got %+v", st)
	}

	// Concurrent writers keep file consistent and bounded backups.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = SyncManagedEnv(envPath, overrides)
		}()
	}
	wg.Wait()
	baks, _ := filepath.Glob(envPath + ".bak-*")
	if len(baks) > maxEnvBackups {
		t.Fatalf("expected <= %d backups, got %d", maxEnvBackups, len(baks))
	}
}

func TestV4SettingsSchemaDefaultsAndValidation(t *testing.T) {
	want := []struct {
		key    string
		group  string
		typ    string
		def    string
		envVar string
		secret bool
	}{
		{"reviewCategories", "review", "string", "bugs,security,performance", "DIFFOTTER_REVIEW_CATEGORIES", false},
		{"useAgentInstructions", "review", "bool", "false", "DIFFOTTER_USE_AGENT_INSTRUCTIONS", false},
		{"learnFromPastReviews", "review", "bool", "false", "DIFFOTTER_LEARN_FROM_PAST_REVIEWS", false},
		{"learnExcludedAuthors", "review", "string", "", "DIFFOTTER_LEARN_EXCLUDED_AUTHORS", false},
		{"learnWindowDays", "review", "int", "90", "DIFFOTTER_LEARN_WINDOW_DAYS", false},
		{"autoApproveEnabled", "review", "bool", "false", "DIFFOTTER_AUTO_APPROVE_ENABLED", false},
		{"autoApprovePolicy", "review", "enum", "all_clean", "DIFFOTTER_AUTO_APPROVE_POLICY", false},
		{"humanApprovalFiles", "review", "string", "", "DIFFOTTER_HUMAN_APPROVAL_FILES", false},
		{"readyForHumanLabelEnabled", "review", "bool", "false", "DIFFOTTER_READY_FOR_HUMAN_LABEL_ENABLED", false},
		{"readyForHumanLabel", "review", "string", "ready-for-human-review", "DIFFOTTER_READY_FOR_HUMAN_LABEL", false},
		{"autoCreateDebtIssues", "review", "bool", "false", "DIFFOTTER_AUTO_CREATE_DEBT_ISSUES", false},
		{"reviewEveryRepository", "projects", "bool", "false", "DIFFOTTER_REVIEW_EVERY_REPOSITORY", false},
		{"prAuthorFilterMode", "projects", "enum", "all", "DIFFOTTER_PR_AUTHOR_FILTER_MODE", false},
		{"prAuthorFilterList", "projects", "string", "", "DIFFOTTER_PR_AUTHOR_FILTER_LIST", false},
		{"gitIssuesEnabled", "integrations", "bool", "false", "DIFFOTTER_GIT_ISSUES_ENABLED", false},
		{"linearEnabled", "integrations", "bool", "false", "DIFFOTTER_LINEAR_ENABLED", false},
		{"linearApiKey", "integrations", "secret", "", "DIFFOTTER_LINEAR_API_KEY", true},
		{"linearTeamKey", "integrations", "string", "", "DIFFOTTER_LINEAR_TEAM_KEY", false},
		{"sentryEnabled", "integrations", "bool", "false", "DIFFOTTER_SENTRY_ENABLED", false},
		{"sentryUrl", "integrations", "url", "https://sentry.io", "DIFFOTTER_SENTRY_URL", false},
		{"sentryOrg", "integrations", "string", "", "DIFFOTTER_SENTRY_ORG", false},
		{"sentryProject", "integrations", "string", "", "DIFFOTTER_SENTRY_PROJECT", false},
		{"sentryAuthToken", "integrations", "secret", "", "DIFFOTTER_SENTRY_AUTH_TOKEN", true},
		{"jiraEnabled", "integrations", "bool", "false", "DIFFOTTER_JIRA_ENABLED", false},
		{"jiraUrl", "integrations", "url", "", "DIFFOTTER_JIRA_URL", false},
		{"jiraProjectKey", "integrations", "string", "", "DIFFOTTER_JIRA_PROJECT_KEY", false},
		{"jiraApiToken", "integrations", "secret", "", "DIFFOTTER_JIRA_API_TOKEN", true},
	}

	overrides := map[string]string{
		"linearApiKey":    "linear-test-token-01",
		"sentryAuthToken": "sentry-test-token-01",
		"jiraApiToken":    "jira-test-token-01",
	}
	eff := EffectiveValues(overrides, func(string) (string, bool) { return "", false })

	for _, tc := range want {
		f, ok := Lookup(tc.key)
		if !ok {
			t.Fatalf("missing setting %q", tc.key)
		}
		if f.Group != tc.group || f.Type != tc.typ || f.Default != tc.def || f.EnvVar != tc.envVar || !f.HotReload || f.Secret != tc.secret {
			t.Fatalf("setting %q mismatch: got %+v", tc.key, f)
		}
		if tc.secret {
			resolved := eff[tc.key]
			if !resolved.KeySet || resolved.Value != "" {
				t.Fatalf("secret %q must be redacted with KeySet=true: %+v", tc.key, resolved)
			}
		}
	}

	// Validation checks on int, enum, bool, url.
	if f, _ := Lookup("learnWindowDays"); ValidateValue(f, "0") == nil || ValidateValue(f, "-5") == nil || ValidateValue(f, "abc") == nil || ValidateValue(f, "30") != nil {
		t.Fatal("learnWindowDays int validation failed")
	}
	if f, _ := Lookup("autoApprovePolicy"); ValidateValue(f, "always") == nil || ValidateValue(f, "low_risk_clean") != nil {
		t.Fatal("autoApprovePolicy enum validation failed")
	}
	if f, _ := Lookup("prAuthorFilterMode"); ValidateValue(f, "block") == nil || ValidateValue(f, "exclude") != nil {
		t.Fatal("prAuthorFilterMode enum validation failed")
	}
	if f, _ := Lookup("sentryUrl"); ValidateValue(f, "ftp://sentry.local") == nil || ValidateValue(f, "https://sentry.example") != nil {
		t.Fatal("sentryUrl validation failed")
	}
	if f, _ := Lookup("useAgentInstructions"); ValidateValue(f, "maybe") == nil || ValidateValue(f, "true") != nil {
		t.Fatal("useAgentInstructions bool validation failed")
	}

	if !ParseBool("true", false) || ParseBool("false", true) || !ParseBool("", true) {
		t.Fatal("ParseBool unexpected result")
	}
	if ParseInt("45", 90) != 45 || ParseInt("0", 90) != 90 || ParseInt("bad", 90) != 90 {
		t.Fatal("ParseInt unexpected result")
	}
	csv := ParseCSV("bugs, security\nbugs, performance")
	if strings.Join(csv, ",") != "bugs,security,performance" {
		t.Fatalf("ParseCSV = %v", csv)
	}
}
