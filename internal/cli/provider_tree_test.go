package cli

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
)

type cliCheck struct {
	name, status, detail string
}

func collectCLIChecks(t *testing.T, fn func(add func(name, status, detail string))) []cliCheck {
	t.Helper()
	var checks []cliCheck
	fn(func(name, status, detail string) { checks = append(checks, cliCheck{name, status, detail}) })
	return checks
}

func TestCLISetupCheckProviderTreeAndFreeOnly(t *testing.T) {
	exact := configstore.FreeOnlyProviderEndpoint
	valid := configstore.Config{
		ProviderURL:      exact,
		ProviderModel:    "vendor/root:free",
		ProviderFreeOnly: true,
		ProviderRoutes: []configstore.ProviderRoute{
			{ID: "a", ParentID: "primary", Model: "vendor/a:free"},
		},
	}
	checks := collectCLIChecks(t, func(add func(string, string, string)) { checkProviderSetup(valid, add) })
	if len(checks) != 1 || checks[0].status != "ok" || !strings.Contains(checks[0].detail, "1 route node(s)") || !strings.Contains(checks[0].detail, "free-only") {
		t.Fatalf("valid free-only provider checks = %+v", checks)
	}

	paid := valid
	paid.ProviderRoutes = []configstore.ProviderRoute{{ID: "a", ParentID: "primary", Model: "vendor/paid"}}
	checks = collectCLIChecks(t, func(add func(string, string, string)) { checkProviderSetup(paid, add) })
	if len(checks) != 1 || checks[0].status != "fail" || !strings.Contains(checks[0].detail, ":free") {
		t.Fatalf("paid route checks = %+v", checks)
	}

	withSupport := valid
	withSupport.SupportProvider = "jev"
	checks = collectCLIChecks(t, func(add func(string, string, string)) { checkSupportSetup(withSupport, add) })
	if len(checks) != 1 || checks[0].status != "fail" || !strings.Contains(checks[0].detail, "free-only") {
		t.Fatalf("free-only support checks = %+v", checks)
	}
	checks = collectCLIChecks(t, func(add func(string, string, string)) { checkSupportSetup(valid, add) })
	if len(checks) != 1 || checks[0].status != "warn" {
		t.Fatalf("free-only without support checks = %+v", checks)
	}
}

func TestCLIReviewFreeOnlyBlocksPaidModelSupportAndUnsafeOverrides(t *testing.T) {
	clearSupportEnvForCLI(t)
	dir := t.TempDir()
	t.Chdir(dir)
	cfgPath := filepath.Join(dir, "config.json")
	if err := configstore.Write(cfgPath, configstore.Config{
		ProviderURL:      configstore.FreeOnlyProviderEndpoint,
		ProviderModel:    "vendor/root:free",
		ProviderFreeOnly: true,
		ProviderAPIKey:   "free-key-never-sent",
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIFFOTTER_CONFIG", cfgPath)

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"paid model override", []string{"--model", "vendor/paid"}, ":free"},
		{"paid fallback override", []string{"--model", "vendor/root:free", "--fallback-model", "vendor/paid"}, ":free"},
		{"private HTTP override", []string{"--model", "vendor/root:free", "--allow-private-http"}, "providerAllowPrivateHttp"},
		{"support model", []string{"--model", "vendor/root:free", "--support-model", "jev"}, "support model is disabled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut strings.Builder
			code := runReview(tc.args, &out, &errOut)
			if code != 2 || !strings.Contains(errOut.String(), tc.want) {
				t.Fatalf("code=%d stderr=%q, want 2 and substring %q", code, errOut.String(), tc.want)
			}
			if strings.Contains(out.String(), "free-key-never-sent") || strings.Contains(errOut.String(), "free-key-never-sent") {
				t.Fatalf("provider key leaked: stdout=%q stderr=%q", out.String(), errOut.String())
			}
		})
	}
}

func TestCLIWorkerProviderTreeFreeOnly(t *testing.T) {
	exact := configstore.FreeOnlyProviderEndpoint
	routes := []configstore.ProviderRoute{{ID: "a", ParentID: "primary", Model: "vendor/a:free"}}
	cfg := &workerConfig{
		Model:            "vendor/root:free",
		ProviderTimeout:  time.Second,
		ProviderFreeOnly: true,
		ProviderRoutes:   routes,
		OperatorConfig: configstore.Config{
			ProviderURL:      exact,
			ProviderAPIKey:   "worker-key-never-printed",
			ProviderFreeOnly: true,
			ProviderRoutes:   routes,
		},
	}
	var errOut strings.Builder
	provider, err := workerProvider(cfg, &errOut)
	if err != nil || provider == nil {
		t.Fatalf("workerProvider valid tree: provider=%v err=%v stderr=%q", provider, err, errOut.String())
	}
	if !strings.Contains(errOut.String(), "1 route node(s)") || !strings.Contains(errOut.String(), "free-only") {
		t.Fatalf("worker provider notice = %q", errOut.String())
	}
	if strings.Contains(errOut.String(), "worker-key-never-printed") || strings.Contains(provider.ID(), "worker-key-never-printed") {
		t.Fatalf("worker provider leaked key: id=%q stderr=%q", provider.ID(), errOut.String())
	}

	paidRoutes := []configstore.ProviderRoute{{ID: "a", ParentID: "primary", Model: "vendor/paid"}}
	bad := *cfg
	bad.ProviderRoutes = paidRoutes
	bad.OperatorConfig.ProviderRoutes = paidRoutes
	errOut.Reset()
	if _, err := workerProvider(&bad, &errOut); err == nil || !strings.Contains(err.Error(), ":free") {
		t.Fatalf("workerProvider paid route error = %v", err)
	}
	paidRoot := *cfg
	paidRoot.Model = "vendor/paid"
	errOut.Reset()
	if _, err := workerProvider(&paidRoot, &errOut); err == nil || !strings.Contains(err.Error(), ":free") {
		t.Fatalf("workerProvider paid root error = %v", err)
	}
}

func TestCLIDoctorEgressReportsProviderTreeAndFreeOnly(t *testing.T) {
	findings := doctorEgressFindings(configstore.Config{
		ProviderURL:      configstore.FreeOnlyProviderEndpoint,
		ProviderAPIKey:   "secret-key-value",
		ProviderFreeOnly: true,
		ProviderRoutes:   []configstore.ProviderRoute{{ID: "a", ParentID: "primary", Model: "vendor/a:free"}},
	}, "")
	joined := strings.Join(findings, "; ")
	for _, want := range []string{"provider endpoint configured", "provider API key set", "provider free-only mode enabled", "provider routes configured"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("egress findings missing %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, "secret-key-value") {
		t.Fatalf("egress findings leaked key: %s", joined)
	}
}

func clearSupportEnvForCLI(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"DIFFOTTER_PROVIDER_URL", "DIFFOTTER_PROVIDER_MODEL", "DIFFOTTER_PROVIDER_API_KEY",
		"DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP", "DIFFOTTER_PROVIDER_FREE_ONLY", "DIFFOTTER_PROVIDER_ROUTES",
		"DIFFOTTER_PROVIDER_FALLBACK_MODELS", "DIFFOTTER_PROVIDER_FALLBACK_MODEL",
		"DIFFOTTER_PROVIDER_FALLBACK_URL", "DIFFOTTER_PROVIDER_FALLBACK_API_KEY",
		"DIFFOTTER_SUPPORT_PROVIDER", "DIFFOTTER_SUPPORT_URL", "DIFFOTTER_SUPPORT_MODEL",
		"DIFFOTTER_SUPPORT_API_KEY", "DIFFOTTER_SUPPORT_ALLOW_PRIVATE_HTTP",
		"DIFFOTTER_SUPPORT_ZDR", "DIFFOTTER_SUPPORT_PROVIDER_ONLY",
	} {
		t.Setenv(k, "")
	}
}
