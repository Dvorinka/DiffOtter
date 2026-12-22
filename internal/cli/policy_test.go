package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

func TestReviewPolicyDiscoveryAndSuppression(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "clean.txt", "clean\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "clean.txt", "clean\n<<<<<<< HEAD\n")

	beforeCode, beforeOut, _ := runCLI(t, repo, "review", "--format", "json")
	if beforeCode != 0 {
		t.Fatalf("review before policy: code=%d", beforeCode)
	}
	before := decodeReview(t, beforeOut)

	writeFile(t, repo, ".diffotter.json", `{
		"schemaVersion": 1,
		"failOn": "warning",
		"suppressions": [
			{"category": "merge-conflict", "path": "*.txt", "reason": "generated fixture"}
		]
	}`)

	code, out, errOut := runCLI(t, repo, "review", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("review with policy: code=%d stderr=%q", code, errOut)
	}
	result := decodeReview(t, out)
	if result.State != review.StateCompleted || result.Verdict != review.VerdictClean {
		t.Fatalf("policy result state/verdict = %s/%s", result.State, result.Verdict)
	}
	if len(result.Findings) != 0 || len(result.Suppressed) != 1 {
		t.Fatalf("policy findings = %+v suppressed = %+v", result.Findings, result.Suppressed)
	}
	if result.Suppressed[0].Reason != "generated fixture" ||
		result.Suppressed[0].Finding.Category != "merge-conflict" {
		t.Fatalf("suppressed entry = %+v", result.Suppressed[0])
	}
	if !strings.HasPrefix(result.PolicyRevision, "local-review-v1+policy_") {
		t.Fatalf("policy revision = %q", result.PolicyRevision)
	}
	if result.RunID == before.RunID {
		t.Fatalf("run id did not change with policy")
	}

	code, out, errOut = runCLI(t, repo, "review", "--format", "text")
	if code != 0 || errOut != "" {
		t.Fatalf("text review with policy: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{
		"findings: 0", "suppressed: 1", "[error] merge-conflict",
		"evidence: clean.txt (new) line 2", "reason: generated fixture",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("text output missing %q:\n%s", want, out)
		}
	}

	code, out, errOut = runCLI(t, repo, "review", "--format", "markdown")
	if code != 0 || errOut != "" {
		t.Fatalf("markdown review with policy: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{"## Suppressed findings", "Reason: generated fixture"} {
		if !strings.Contains(out, want) {
			t.Fatalf("markdown output missing %q:\n%s", want, out)
		}
	}

	code, out, errOut = runCLI(t, repo, "review", "--format", "sarif")
	if code != 0 || errOut != "" {
		t.Fatalf("sarif review with policy: code=%d stderr=%q", code, errOut)
	}
	var log struct {
		Runs []struct {
			Results []struct {
				RuleID       string `json:"ruleId"`
				Suppressions []struct {
					Kind          string `json:"kind"`
					Justification string `json:"justification"`
				} `json:"suppressions"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(out), &log); err != nil {
		t.Fatalf("sarif invalid: %v", err)
	}
	if len(log.Runs) != 1 || len(log.Runs[0].Results) != 1 {
		t.Fatalf("sarif results = %+v", log.Runs)
	}
	sup := log.Runs[0].Results[0].Suppressions
	if log.Runs[0].Results[0].RuleID != "merge-conflict" || len(sup) != 1 ||
		sup[0].Kind != "external" || sup[0].Justification != "generated fixture" {
		t.Fatalf("sarif suppression = %+v", log.Runs[0].Results[0])
	}
}

func TestReviewPolicyFailOnAndOverride(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "clean\n<<<<<<< HEAD\n")
	writeFile(t, repo, ".diffotter.json", `{"schemaVersion": 1, "failOn": "error"}`)

	code, _, errOut := runCLI(t, repo, "review", "--format", "json")
	if code != 1 || errOut != "" {
		t.Fatalf("policy failOn error: code=%d stderr=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, repo, "review", "--format", "json", "--fail-on", "none")
	if code != 0 || errOut != "" {
		t.Fatalf("flag override failOn none: code=%d stderr=%q", code, errOut)
	}
	// A policy failOn below the finding severity does not trip the threshold.
	writeFile(t, repo, ".diffotter.json", `{"schemaVersion": 1, "failOn": "info"}`)
	code, out, _ := runCLI(t, repo, "review", "--format", "json")
	if code != 1 || !strings.Contains(out, `"state": "completed"`) {
		t.Fatalf("policy failOn info: code=%d", code)
	}
}

func TestReviewInvalidPolicyAndExplicitConfig(t *testing.T) {
	clearProviderEnv(t)
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "a.txt", "clean\n<<<<<<< HEAD\n")
	writeFile(t, repo, ".diffotter.json", `{"schemaVersion": 1, "apiKey": "secret"}`)

	code, out, errOut := runCLI(t, repo, "review", "--format", "json")
	if code != 2 || out != "" || !strings.Contains(errOut, "unknown field") {
		t.Fatalf("invalid policy review: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	other := t.TempDir()
	explicit := filepath.Join(other, "policy.json")
	if err := os.WriteFile(explicit, []byte(`{
		"schemaVersion": 1,
		"suppressions": [{"category": "merge-conflict", "reason": "explicit override"}]
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, repo, "review", "--format", "json", "--config", explicit)
	if code != 0 || errOut != "" {
		t.Fatalf("explicit config review: code=%d stderr=%q", code, errOut)
	}
	result := decodeReview(t, out)
	if len(result.Findings) != 0 || len(result.Suppressed) != 1 ||
		result.Suppressed[0].Reason != "explicit override" {
		t.Fatalf("explicit config result = %+v", result)
	}

	code, out, errOut = runCLI(t, repo, "review", "--format", "json", "--config", filepath.Join(other, "missing.json"))
	if code != 2 || out != "" || !strings.Contains(errOut, "policy") {
		t.Fatalf("missing config review: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	code, _, errOut = runCLI(t, repo, "review", "--config=")
	if code != 2 || !strings.Contains(errOut, "--config requires a non-empty path") {
		t.Fatalf("empty config flag: code=%d stderr=%q", code, errOut)
	}
}

func TestConfigValidate(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.txt", "clean\n")
	commitAll(t, repo, "initial")

	code, out, errOut := runCLI(t, repo, "config", "validate")
	if code != 0 || errOut != "" {
		t.Fatalf("config validate default: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{
		"DiffOtter policy", "source: none (built-in defaults)", "status: valid",
		"effective failOn: none (source: default)", "policy revision: local-review-v1",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("config text missing %q:\n%s", want, out)
		}
	}

	writeFile(t, repo, ".diffotter.json", `{
		"schemaVersion": 1,
		"failOn": "warning",
		"suppressions": [{"category": "secret", "path": "docs/*.md", "reason": "fixture"}]
	}`)
	code, out, errOut = runCLI(t, repo, "config", "validate", "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("config validate json: code=%d stderr=%q", code, errOut)
	}
	var report policyReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("config report invalid: %v\n%s", err, out)
	}
	if !report.Valid || !strings.HasSuffix(report.Source, ".diffotter.json") ||
		report.FailOn != "warning" || report.FailOnSource != "policy" ||
		len(report.Suppressions) != 1 || report.Suppressions[0].Reason != "fixture" ||
		!strings.HasPrefix(report.PolicyRevision, "local-review-v1+policy_") {
		t.Fatalf("config report = %+v", report)
	}
	if report.Errors == nil {
		t.Fatalf("errors must be an empty array, not null")
	}

	writeFile(t, repo, ".diffotter.json", `{"schemaVersion": 1, "apiKey": "x"}`)
	code, out, errOut = runCLI(t, repo, "config", "validate")
	if code != 2 || errOut != "" || !strings.Contains(out, "status: invalid") ||
		!strings.Contains(out, "unknown field") {
		t.Fatalf("invalid config validate: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	outside := t.TempDir()
	code, out, errOut = runCLI(t, outside, "config", "validate")
	if code != 2 || errOut != "" || !strings.Contains(out, "not a git work tree") {
		t.Fatalf("config validate outside repo: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, outside, "config", "validate", "--format", "json")
	if code != 2 || errOut != "" || !strings.Contains(out, `"valid": false`) ||
		!strings.Contains(out, "not a git work tree") {
		t.Fatalf("config validate outside repo json: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	explicit := filepath.Join(outside, "policy.json")
	if err := os.WriteFile(explicit, []byte(`{"schemaVersion":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, outside, "config", "validate", "--config", explicit)
	if code != 0 || errOut != "" || !strings.Contains(out, "status: valid") {
		t.Fatalf("explicit config validate: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	code, out, errOut = runCLI(t, outside, "config", "validate", "--config", filepath.Join(outside, "nope.json"))
	if code != 2 || errOut != "" || !strings.Contains(out, "policy") {
		t.Fatalf("missing config validate: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"config"}, "Usage: diffotter config validate"},
		{[]string{"config", "other"}, "unknown config command"},
		{[]string{"config", "validate", "extra"}, "unexpected argument"},
		{[]string{"config", "validate", "--format", "xml"}, "unsupported format"},
		{[]string{"config", "validate", "--config="}, "--config requires a non-empty path"},
	} {
		code, _, errOut := runCLI(t, repo, tc.args...)
		if code != 2 || !strings.Contains(errOut, tc.want) {
			t.Fatalf("args %v: code=%d stderr=%q, want %q", tc.args, code, errOut, tc.want)
		}
	}
	code, out, errOut = runCLI(t, repo, "help", "config")
	if code != 0 || errOut != "" || !strings.Contains(out, "Usage: diffotter config validate") {
		t.Fatalf("help config: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}
