package cli

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
)

// isolateDoctorProfileEnv prevents an operator's real profiles file or
// environment from leaking into doctor tests and returns the isolated path.
func isolateDoctorProfileEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "xdg", "diffotter", "profiles.json")
	t.Setenv("DIFFOTTER_PROFILES_FILE", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	return path
}

func doctorChecksByName(report doctorReport) map[string]doctorCheck {
	out := make(map[string]doctorCheck, len(report.Checks))
	for _, check := range report.Checks {
		out[check.Name] = check
	}
	return out
}

func requireDoctorCheck(t *testing.T, report doctorReport, name, status, detailContains string) {
	t.Helper()
	check, ok := doctorChecksByName(report)[name]
	if !ok {
		t.Fatalf("doctor report missing check %q: %+v", name, report.Checks)
	}
	if check.Status != status || (detailContains != "" && !strings.Contains(check.Detail, detailContains)) {
		t.Fatalf("doctor check %q = %+v, want status=%s detail containing %q", name, check, status, detailContains)
	}
}

func TestDoctorHealthyLocalReport(t *testing.T) {
	t.Setenv("DIFFOTTER_PROVIDER_URL", "")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "")
	isolateDoctorProfileEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")

	code, out, errOut := runCLI(t, repo, "doctor")
	if code != 0 || errOut != "" {
		t.Fatalf("doctor: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{
		"DiffOtter doctor", "[ok] git: ", "[ok] worktree: ", "[ok] policy: none (built-in defaults)",
		"[ok] provider: not configured", "API key not attached", "result: healthy",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("doctor text missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "[online]") || strings.Contains(out, "online:") {
		t.Fatalf("doctor must stay offline by default:\n%s", out)
	}

	code, out, errOut = runCLI(t, repo, "doctor", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("doctor json: code=%d stderr=%q", code, errOut)
	}
	var report doctorReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("doctor report invalid: %v\n%s", err, out)
	}
	if !report.Healthy || len(report.Checks) != 5 || report.PolicyRevision != "local-review-v1" {
		t.Fatalf("doctor report = %+v", report)
	}
	for _, name := range []string{"git", "worktree", "policy", "provider", "support-model"} {
		requireDoctorCheck(t, report, name, "ok", "")
	}
	if _, present := doctorChecksByName(report)["profiles"]; present {
		t.Fatalf("unexpected profiles check when profiles are absent and unconfigured: %+v", report.Checks)
	}
}

func TestDoctorProfilesPresentAndMissingAreIsolated(t *testing.T) {
	t.Setenv("DIFFOTTER_PROVIDER_URL", "")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "")
	profilesPath := isolateDoctorProfileEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")

	// A configured but missing profiles file reports a named warn check.
	t.Setenv("DIFFOTTER_PROFILES_FILE", profilesPath)
	code, out, errOut := runCLI(t, repo, "doctor", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("doctor missing profiles: code=%d stderr=%q out=%s", code, errOut, out)
	}
	var missing doctorReport
	if err := json.Unmarshal([]byte(out), &missing); err != nil {
		t.Fatalf("decode missing profiles report: %v\n%s", err, out)
	}
	requireDoctorCheck(t, missing, "profiles", "warn", "no server profiles configured")
	requireDoctorCheck(t, missing, "git", "ok", "")
	requireDoctorCheck(t, missing, "provider", "ok", "not configured")

	// A present healthy profiles file reports ok without printing tokens.
	if err := os.MkdirAll(filepath.Dir(profilesPath), 0o700); err != nil {
		t.Fatal(err)
	}
	const syntheticToken = "dot_doctor_profile_secret_never_print"
	profilesJSON := `{"current":"default","profiles":{"default":{"server":"http://127.0.0.1:8080","token":"` + syntheticToken + `"}}}`
	if err := os.WriteFile(profilesPath, []byte(profilesJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, repo, "doctor", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("doctor present profiles: code=%d stderr=%q out=%s", code, errOut, out)
	}
	if strings.Contains(out, syntheticToken) {
		t.Fatalf("doctor leaked profiles token: %s", out)
	}
	var present doctorReport
	if err := json.Unmarshal([]byte(out), &present); err != nil {
		t.Fatalf("decode present profiles report: %v\n%s", err, out)
	}
	requireDoctorCheck(t, present, "profiles", "ok", "1 profile(s), current=default, tokensStored=1")
	requireDoctorCheck(t, present, "worktree", "ok", "")
	requireDoctorCheck(t, present, "policy", "ok", "none (built-in defaults)")
}

func TestDoctorFindsPolicyAndProviderProblems(t *testing.T) {
	t.Setenv("DIFFOTTER_PROVIDER_URL", "")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "")
	isolateDoctorProfileEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, ".diffotter.json", `{"schemaVersion": 1, "apiKey": "x"}`)

	code, out, errOut := runCLI(t, repo, "doctor")
	if code != 1 || errOut != "" || !strings.Contains(out, "[fail] policy:") ||
		!strings.Contains(out, "unknown field") || !strings.Contains(out, "result: problems found") {
		t.Fatalf("doctor invalid policy: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	// A valid policy reports ok and its effective revision.
	writeFile(t, repo, ".diffotter.json", `{"schemaVersion": 1}`)
	t.Setenv("DIFFOTTER_PROVIDER_URL", "http://example.test/v1")
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "super-secret-key-value")
	code, out, errOut = runCLI(t, repo, "doctor", "--format", "json")
	if code != 1 || errOut != "" {
		t.Fatalf("doctor invalid provider: code=%d stderr=%q", code, errOut)
	}
	var report doctorReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("doctor report invalid: %v\n%s", err, out)
	}
	if report.Healthy || !strings.HasPrefix(report.PolicyRevision, "local-review-v1+policy_") {
		t.Fatalf("doctor report = %+v", report)
	}
	requireDoctorCheck(t, report, "policy", "ok", "valid policy loaded")
	requireDoctorCheck(t, report, "provider", "fail", "loopback")
	requireDoctorCheck(t, report, "provider", "fail", "API key attached")
	if strings.Contains(out, "super-secret-key-value") {
		t.Fatalf("doctor leaked API key:\n%s", out)
	}

	outside := t.TempDir()
	code, out, errOut = runCLI(t, outside, "doctor")
	if code != 1 || errOut != "" || !strings.Contains(out, "[fail] worktree:") {
		t.Fatalf("doctor outside repo: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestDoctorOnlineCheckIsOptInAndSendsNothing(t *testing.T) {
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "")
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	t.Setenv("DIFFOTTER_PROVIDER_URL", server.URL+"/v1/chat/completions")

	code, out, errOut := runCLI(t, repo, "doctor", "--online")
	if code != 0 || errOut != "" {
		t.Fatalf("doctor online: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "[ok] online: reachable at ") || !strings.Contains(out, "no request sent") {
		t.Fatalf("doctor online output:\n%s", out)
	}
	if requests.Load() != 0 {
		t.Fatalf("doctor --online sent %d HTTP requests; it must only dial", requests.Load())
	}

	// Without --online the configured provider is reported but not dialed.
	code, out, errOut = runCLI(t, repo, "doctor")
	if code != 0 || errOut != "" || strings.Contains(out, "online:") {
		t.Fatalf("doctor offline with provider: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := listener.Addr().String()
	_ = listener.Close()
	t.Setenv("DIFFOTTER_PROVIDER_URL", "http://"+closedAddr+"/v1")
	code, out, errOut = runCLI(t, repo, "doctor", "--online")
	if code != 1 || errOut != "" || !strings.Contains(out, "[fail] online:") {
		t.Fatalf("doctor online unreachable: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestDoctorInputValidationAndHelp(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"doctor", "extra"}, "unexpected argument"},
		{[]string{"doctor", "--format", "xml"}, "unsupported format"},
		{[]string{"doctor", "--config="}, "--config requires a non-empty path"},
		{[]string{"doctor", "--online", "--offline"}, "mutually exclusive"},
	} {
		code, _, errOut := runCLI(t, repo, tc.args...)
		if code != 2 || !strings.Contains(errOut, tc.want) {
			t.Fatalf("args %v: code=%d stderr=%q, want %q", tc.args, code, errOut, tc.want)
		}
	}
	code, out, errOut := runCLI(t, repo, "help", "doctor")
	if code != 0 || errOut != "" || !strings.Contains(out, "Usage: diffotter doctor") {
		t.Fatalf("help doctor: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

// clearEgressEnv unsets every environment variable that configures outbound
// egress so doctor --offline tests start from a clean slate.
func clearEgressEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"DIFFOTTER_PROVIDER_URL", "DIFFOTTER_PROVIDER_MODEL", "DIFFOTTER_PROVIDER_API_KEY",
		"DIFFOTTER_PROVIDER_FALLBACK_MODELS", "DIFFOTTER_PROVIDER_FALLBACK_MODEL",
		"DIFFOTTER_PROVIDER_FALLBACK_URL", "DIFFOTTER_PROVIDER_FALLBACK_API_KEY",
		"DIFFOTTER_GITHUB_APP_ID", "DIFFOTTER_GITHUB_APP_PRIVATE_KEY", "DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE",
		"DIFFOTTER_GITHUB_TOKEN", "DIFFOTTER_GITHUB_API_URL",
		"DIFFOTTER_GITLAB_TOKEN", "DIFFOTTER_GITLAB_API_URL",
		"DIFFOTTER_FORGEJO_TOKEN", "DIFFOTTER_FORGEJO_API_URL",
		"DIFFOTTER_BITBUCKET_TOKEN", "DIFFOTTER_BITBUCKET_API_URL",
		"DIFFOTTER_AZUREDEVOPS_TOKEN", "DIFFOTTER_AZUREDEVOPS_API_URL", "DIFFOTTER_AZUREDEVOPS_WEBHOOK_SECRET",
		"DIFFOTTER_PARCELOT_URL", "DIFFOTTER_PARCELOT_TOKEN", "DIFFOTTER_PARCELOT_PROJECT", "DIFFOTTER_PARCELOT_FILE",
		"DIFFOTTER_SUPPORT_PROVIDER", "DIFFOTTER_SUPPORT_URL", "DIFFOTTER_SUPPORT_MODEL",
		"DIFFOTTER_SUPPORT_API_KEY", "DIFFOTTER_SUPPORT_ALLOW_PRIVATE_HTTP",
		"DIFFOTTER_SUPPORT_ZDR", "DIFFOTTER_SUPPORT_PROVIDER_ONLY",
		"DIFFOTTER_OUTBOX_DESTINATIONS",
		"DIFFOTTER_OIDC_ISSUER", "DIFFOTTER_OIDC_CLIENT_ID", "DIFFOTTER_OIDC_CLIENT_SECRET",
		"DIFFOTTER_PUBLISH_ENABLED", "DIFFOTTER_AUTO_PUBLISH_MODE",
		"DIFFOTTER_DSN", "DIFFOTTER_API_URL",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("DIFFOTTER_CONFIG", t.TempDir()+"/absent-config.json")
}

func TestDoctorOfflineSucceedsWithZeroEgress(t *testing.T) {
	clearEgressEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")

	code, out, errOut := runCLI(t, repo, "doctor", "--offline")
	if code != 0 || errOut != "" {
		t.Fatalf("doctor --offline: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "[ok] egress: no outbound connection configured") || !strings.Contains(out, "result: healthy") {
		t.Fatalf("doctor --offline output:\n%s", out)
	}

	code, out, errOut = runCLI(t, repo, "doctor", "--offline", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("doctor --offline json: code=%d stderr=%q", code, errOut)
	}
	var report doctorReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if !report.Healthy {
		t.Fatalf("report = %+v", report)
	}
	found := false
	for _, check := range report.Checks {
		if check.Name == "egress" && check.Status == "ok" {
			found = true
		}
	}
	if !found {
		t.Fatalf("egress check missing from report: %+v", report.Checks)
	}
}

func TestDoctorOfflineFailsOnConfiguredEgress(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  [2]string
		want string
	}{
		{"provider endpoint", [2]string{"DIFFOTTER_PROVIDER_URL", "https://models.example.com/v1"}, "provider endpoint configured"},
		{"provider key", [2]string{"DIFFOTTER_PROVIDER_API_KEY", "secret-key-value"}, "provider API key set"},
		{"fallback chain", [2]string{"DIFFOTTER_PROVIDER_FALLBACK_MODELS", "a,b"}, "fallback models configured"},
		{"github app", [2]string{"DIFFOTTER_GITHUB_APP_ID", "12345"}, "GitHub App credentials configured"},
		{"github token", [2]string{"DIFFOTTER_GITHUB_TOKEN", "ghp_secret"}, "GitHub static token set"},
		{"github api override", [2]string{"DIFFOTTER_GITHUB_API_URL", "https://ghes.example.com/api/v3"}, "GitHub API base URL override configured"},
		{"gitlab token", [2]string{"DIFFOTTER_GITLAB_TOKEN", "glpat-secret"}, "GitLab token set"},
		{"forgejo api override", [2]string{"DIFFOTTER_FORGEJO_API_URL", "https://forgejo.example.com"}, "Forgejo API base URL override configured"},
		{"bitbucket token", [2]string{"DIFFOTTER_BITBUCKET_TOKEN", "bb-secret"}, "Bitbucket token set"},
		{"azuredevops token", [2]string{"DIFFOTTER_AZUREDEVOPS_TOKEN", "az-secret"}, "Azure DevOps token set"},
		{"parcelot url", [2]string{"DIFFOTTER_PARCELOT_URL", "https://parcelot.example.com"}, "parcelot API URL configured"},
		{"parcelot token", [2]string{"DIFFOTTER_PARCELOT_TOKEN", "parcelot-secret"}, "parcelot token set"},
		{"outbox destinations", [2]string{"DIFFOTTER_OUTBOX_DESTINATIONS", `[{"id":"d1","url":"https://hooks.example.com/x","events":["findings"],"secret":"outbox-secret-value"}]`}, "outbox webhook destinations configured"},
		{"oidc issuer", [2]string{"DIFFOTTER_OIDC_ISSUER", "https://idp.example.com"}, "OIDC issuer or client configured"},
		{"publishing", [2]string{"DIFFOTTER_PUBLISH_ENABLED", "true"}, "publishing enabled"},
		{"auto publish", [2]string{"DIFFOTTER_AUTO_PUBLISH_MODE", "advisory_check"}, "worker auto-publish enabled"},
		{"remote dsn", [2]string{"DIFFOTTER_DSN", "host=db.example.com port=5432 user=diffotter dbname=diffotter"}, "non-loopback database DSN configured"},
		{"remote api url", [2]string{"DIFFOTTER_API_URL", "https://diffotter.example.com"}, "non-loopback API base URL configured"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearEgressEnv(t)
			t.Setenv(tc.env[0], tc.env[1])
			repo := newTestRepo(t)
			writeFile(t, repo, "a.txt", "clean\n")
			commitAll(t, repo, "initial")

			code, out, errOut := runCLI(t, repo, "doctor", "--offline")
			if code != 1 || errOut != "" {
				t.Fatalf("doctor --offline: code=%d stderr=%q", code, errOut)
			}
			if !strings.Contains(out, "[fail] egress:") || !strings.Contains(out, tc.want) || !strings.Contains(out, "result: problems found") {
				t.Fatalf("doctor --offline output missing %q:\n%s", tc.want, out)
			}
			// Secret values must never appear; endpoint URLs are shown by the
			// pre-existing provider check and are not secrets.
			if strings.Contains(tc.env[0], "KEY") || strings.Contains(tc.env[0], "TOKEN") {
				if strings.Contains(out, tc.env[1]) {
					t.Fatalf("doctor --offline leaked the secret %q:\n%s", tc.env[1], out)
				}
			}
		})
	}
}

func TestDoctorOfflineOutboxSecretNeverLeaks(t *testing.T) {
	clearEgressEnv(t)
	t.Setenv("DIFFOTTER_OUTBOX_DESTINATIONS", `[{"id":"d1","url":"https://hooks.example.com/x","events":["findings"],"secret":"outbox-secret-value"}]`)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")

	code, out, errOut := runCLI(t, repo, "doctor", "--offline")
	if code != 1 {
		t.Fatalf("doctor --offline: code=%d stderr=%q", code, errOut)
	}
	if strings.Contains(out, "outbox-secret-value") || strings.Contains(errOut, "outbox-secret-value") {
		t.Fatalf("doctor --offline leaked the outbox secret:\n%s\n%s", out, errOut)
	}
	if !strings.Contains(out, "outbox webhook destinations configured") {
		t.Fatalf("missing egress finding:\n%s", out)
	}
}

func TestDoctorEgressFindingsLoopbackAndSocketAreLocal(t *testing.T) {
	clearEgressEnv(t)
	for _, dsn := range []string{
		"",
		"host=127.0.0.1 port=5432 user=diffotter dbname=diffotter",
		"host=localhost port=5432 user=diffotter dbname=diffotter",
		"host=/tmp/dopg.sock port=15450 user=diffotter dbname=postgres sslmode=disable",
		"host=::1 port=5432 user=diffotter dbname=diffotter",
		"postgres://diffotter@127.0.0.1:5432/diffotter",
		"postgres://diffotter@localhost/diffotter",
	} {
		if findings := doctorEgressFindings(configstore.Config{DSN: dsn}, ""); len(findings) != 0 {
			t.Fatalf("dsn %q produced findings %v", dsn, findings)
		}
	}
	for _, dsn := range []string{
		"host=db.internal.example.com port=5432 user=diffotter dbname=diffotter",
		"host=10.0.0.5 port=5432 user=diffotter dbname=diffotter",
		"postgres://diffotter@db.example.com:5432/diffotter",
	} {
		findings := doctorEgressFindings(configstore.Config{DSN: dsn}, "")
		if len(findings) != 1 || findings[0] != "non-loopback database DSN configured" {
			t.Fatalf("dsn %q findings = %v", dsn, findings)
		}
	}
	// The explicit --dsn flag overrides the config file DSN for the audit.
	if findings := doctorEgressFindings(configstore.Config{}, "host=db.example.com dbname=x"); len(findings) != 1 {
		t.Fatalf("flag dsn findings = %v", findings)
	}
	// Inbound-only credentials are not egress.
	if findings := doctorEgressFindings(configstore.Config{GitHubWebhookSecret: "whsec", GitLabWebhookSecret: "whsec", SCIMToken: "scim-token-value"}, ""); len(findings) != 0 {
		t.Fatalf("inbound-only secrets produced findings %v", findings)
	}
}

func TestDoctorOfflineSkipsRemoteDatabaseConnection(t *testing.T) {
	clearEgressEnv(t)
	t.Setenv("DIFFOTTER_DSN", "postgres://user:super-secret-db-pass@192.0.2.1:5432/diffotter")
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")

	start := time.Now()
	code, out, errOut := runCLI(t, repo, "doctor", "--offline", "--format", "json")
	elapsed := time.Since(start)
	if code != 1 || errOut != "" {
		t.Fatalf("doctor --offline remote dsn: code=%d stderr=%q", code, errOut)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("doctor --offline remote dsn took %v; expected <2s with no live dial", elapsed)
	}
	if strings.Contains(out, "super-secret-db-pass") {
		t.Fatalf("doctor --offline leaked database credential:\n%s", out)
	}
	var report doctorReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	var dbCheck, egressCheck *doctorCheck
	for i := range report.Checks {
		switch report.Checks[i].Name {
		case "database":
			dbCheck = &report.Checks[i]
		case "egress":
			egressCheck = &report.Checks[i]
		}
	}
	if dbCheck == nil || dbCheck.Status != "fail" || !strings.Contains(dbCheck.Detail, "skipped live connection") {
		t.Fatalf("expected skipped remote database check, got %+v", dbCheck)
	}
	if egressCheck == nil || egressCheck.Status != "fail" || !strings.Contains(egressCheck.Detail, "non-loopback database DSN configured") {
		t.Fatalf("expected failing egress check, got %+v", egressCheck)
	}
}
