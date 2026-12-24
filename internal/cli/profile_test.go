package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

func TestInitProfileAndConfigValidate(t *testing.T) {
	dir := t.TempDir()
	policyPath := filepath.Join(dir, "profile.json")
	code, out, errOut := runCLI(t, dir, "init", "--profile", "quiet", "--output", policyPath)
	if code != 0 || errOut != "" || !strings.Contains(out, "profile=quiet, failOn=error") {
		t.Fatalf("init profile: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	data, err := os.ReadFile(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"profile": "quiet"`) || strings.Contains(string(data), `"failOn"`) {
		t.Fatalf("generated policy = %s", string(data))
	}
	code, out, errOut = runCLI(t, dir, "config", "validate", "--config", policyPath)
	if code != 0 || errOut != "" {
		t.Fatalf("config validate profile: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{
		"effective profile: quiet (source: policy)",
		"effective failOn: error (source: profile)",
		"effective minSeverity: error (source: profile)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("config validate text missing %q:\n%s", want, out)
		}
	}
	code, out, errOut = runCLI(t, dir, "config", "validate", "--config", policyPath, "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("config validate profile json: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{
		`"profile": "quiet"`, `"profileSource": "policy"`,
		`"failOn": "error"`, `"failOnSource": "profile"`,
		`"minSeverity": "error"`, `"minSeveritySource": "profile"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("config validate json missing %q:\n%s", want, out)
		}
	}

	// Explicit profile overrides: fail-on and min-severity flags.
	overridePath := filepath.Join(dir, "override.json")
	code, out, errOut = runCLI(t, dir, "init", "--profile", "chill", "--fail-on", "error", "--min-severity", "warning", "--output", overridePath)
	if code != 0 || errOut != "" || !strings.Contains(out, "profile=chill, failOn=error") {
		t.Fatalf("init profile override: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	data, _ = os.ReadFile(overridePath)
	if !strings.Contains(string(data), `"failOn": "error"`) || !strings.Contains(string(data), `"minSeverity": "warning"`) {
		t.Fatalf("override policy = %s", string(data))
	}

	// Explicit preset with profile keeps preset failOn under the profile.
	comboPath := filepath.Join(dir, "combo.json")
	code, out, errOut = runCLI(t, dir, "init", "--profile", "quiet", "--preset", "strict", "--output", comboPath)
	if code != 0 || errOut != "" || !strings.Contains(out, "profile=quiet, failOn=info") {
		t.Fatalf("init profile+preset: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	if code, _, errOut := runCLI(t, dir, "init", "--profile", "loud", "--output", filepath.Join(dir, "bad.json")); code != 2 || !strings.Contains(errOut, "unsupported profile") {
		t.Fatalf("invalid profile: code=%d stderr=%q", code, errOut)
	}
}

func TestReviewProfileThresholdBehavior(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "app.js", "console.log('start')\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "app.js", "console.log('start')\nconsole.log('end')\ndebugger;\n")

	// Default no profile: finding is active, default failOn none exits 0.
	code, out, errOut := runCLI(t, repo, "review", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("baseline review: code=%d stderr=%q", code, errOut)
	}
	base := decodeReview(t, out)
	if base.Verdict != review.VerdictNeedsAttention || len(base.Findings) == 0 {
		t.Fatalf("baseline result = %+v", base)
	}

	// Chill profile: warnings stay active and failOn=warning makes the CLI exit 1.
	writeFile(t, repo, ".diffotter.json", `{"schemaVersion":1,"profile":"chill"}`)
	code, out, errOut = runCLI(t, repo, "review", "--format", "json")
	if code != 1 || errOut != "" {
		t.Fatalf("chill review: code=%d stderr=%q", code, errOut)
	}
	chill := decodeReview(t, out)
	if chill.Verdict != review.VerdictNeedsAttention || len(chill.Findings) == 0 || len(chill.Suppressed) != 0 {
		t.Fatalf("chill result = %+v", chill)
	}

	// Quiet profile: warning moved to suppressed with explicit reason; exit 0 and clean.
	writeFile(t, repo, ".diffotter.json", `{"schemaVersion":1,"profile":"quiet"}`)
	code, out, errOut = runCLI(t, repo, "review", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("quiet review: code=%d stderr=%q", code, errOut)
	}
	quiet := decodeReview(t, out)
	if quiet.Verdict != review.VerdictClean || len(quiet.Findings) != 0 || len(quiet.Suppressed) != 1 ||
		quiet.Suppressed[0].Reason != "below quiet profile minimum severity (error)" {
		t.Fatalf("quiet result = %+v", quiet)
	}

	// Explicit failOn override wins over profile default.
	writeFile(t, repo, ".diffotter.json", `{"schemaVersion":1,"profile":"quiet","minSeverity":"info","failOn":"warning"}`)
	code, _, errOut = runCLI(t, repo, "review", "--format", "json")
	if code != 1 || errOut != "" {
		t.Fatalf("override review: code=%d stderr=%q", code, errOut)
	}
}
