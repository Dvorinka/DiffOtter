package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/autoconfig"
	"github.com/Dvorinka/DiffOtter/internal/policy"
)

func suggestFixtureRepo(t *testing.T) string {
	t.Helper()
	repo := newTestRepo(t)
	writeFile(t, repo, "main.go", "package main\n")
	writeFile(t, repo, "main_test.go", "package main\n")
	writeFile(t, repo, ".github/workflows/ci.yml", "name: ci\n")
	writeFile(t, repo, "AGENTS.md", "# Agents\n")
	writeFile(t, repo, "docs/guide.md", "# Guide\n")
	commitAll(t, repo, "fixture")
	return repo
}

func TestConfigSuggestPreviewTextAndJSON(t *testing.T) {
	repo := suggestFixtureRepo(t)

	code, out, errOut := runCLI(t, repo, "config", "suggest", "--repo", repo)
	if code != 0 || errOut != "" {
		t.Fatalf("suggest text: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{
		"preview only; nothing written",
		"suggested profile: assertive",
		"docstrings.enabled = true [suggested]",
		"output.pathInstructions[docs/*.md]",
		"AGENTS.md: ok",
		"merged policy (preview, not written)",
		"--apply --confirm",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("text output missing %q:\n%s", want, out)
		}
	}
	if _, statErr := os.Stat(filepath.Join(repo, policy.FileName)); !os.IsNotExist(statErr) {
		t.Fatalf("preview wrote a policy file: %v", statErr)
	}

	code, out, errOut = runCLI(t, repo, "config", "suggest", "--repo", repo, "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("suggest json: code=%d stderr=%q", code, errOut)
	}
	var report autoconfig.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("decode report: %v\n%s", err, out)
	}
	if report.SuggestedProfile != policy.ProfileAssertive {
		t.Fatalf("profile = %q", report.SuggestedProfile)
	}
	if report.NoOp {
		t.Fatal("expected changes on a repo without a policy")
	}
	if report.MergedPolicy == nil || report.MergedPolicy.Profile != policy.ProfileAssertive {
		t.Fatalf("merged = %+v", report.MergedPolicy)
	}
	var sawProfile, sawDocstrings bool
	for _, s := range report.Settings {
		if s.Source == "" || s.Explanation == "" {
			t.Fatalf("setting missing source/explanation: %+v", s)
		}
		switch s.Setting {
		case "profile":
			sawProfile = true
		case "docstrings.enabled":
			sawDocstrings = true
		}
	}
	if !sawProfile || !sawDocstrings {
		t.Fatalf("settings = %+v", report.Settings)
	}
}

func TestConfigSuggestApplyRequiresConfirmation(t *testing.T) {
	repo := suggestFixtureRepo(t)

	code, _, errOut := runCLI(t, repo, "config", "suggest", "--repo", repo, "--apply")
	if code != 2 || !strings.Contains(errOut, "--confirm") {
		t.Fatalf("apply without confirm: code=%d stderr=%q", code, errOut)
	}
	if _, statErr := os.Stat(filepath.Join(repo, policy.FileName)); !os.IsNotExist(statErr) {
		t.Fatalf("apply without confirm wrote a file: %v", statErr)
	}

	code, out, errOut := runCLI(t, repo, "config", "suggest", "--repo", repo, "--apply", "--confirm")
	if code != 0 || errOut != "" {
		t.Fatalf("apply with confirm: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "wrote .diffotter.json") {
		t.Fatalf("apply output = %q", out)
	}
	loaded, err := policy.Load(filepath.Join(repo, policy.FileName))
	if err != nil {
		t.Fatalf("applied policy invalid: %v", err)
	}
	if loaded.Profile != policy.ProfileAssertive || loaded.Docstrings == nil || !loaded.Docstrings.Enabled {
		t.Fatalf("applied policy = %+v", loaded)
	}
	if len(loaded.Output.PathInstructions) == 0 {
		t.Fatalf("applied path instructions = %+v", loaded.Output)
	}

	// JSON apply keeps stdout parseable as one report while reporting the
	// write on stderr.
	repoJSON := suggestFixtureRepo(t)
	code, out, errOut = runCLI(t, repoJSON, "config", "suggest", "--repo", repoJSON, "--format", "json", "--apply", "--confirm")
	if code != 0 || !strings.Contains(errOut, "wrote .diffotter.json") {
		t.Fatalf("json apply: code=%d stderr=%q", code, errOut)
	}
	var appliedReport autoconfig.Report
	if err := json.Unmarshal([]byte(out), &appliedReport); err != nil {
		t.Fatalf("json apply stdout is not a single JSON report: %v\n%s", err, out)
	}
	if _, statErr := os.Stat(filepath.Join(repoJSON, policy.FileName)); statErr != nil {
		t.Fatalf("json apply wrote no policy: %v", statErr)
	}

	// Re-applying is a refused no-op.
	code, _, errOut = runCLI(t, repo, "config", "suggest", "--repo", repo, "--apply", "--yes")
	if code != 2 || !strings.Contains(errOut, "nothing to apply") {
		t.Fatalf("re-apply: code=%d stderr=%q", code, errOut)
	}
}

func TestConfigSuggestApplyMergesExistingPolicy(t *testing.T) {
	repo := suggestFixtureRepo(t)
	writeFile(t, repo, ".diffotter.json", `{
  "schemaVersion": 1,
  "profile": "quiet",
  "failOn": "error",
  "suppressions": [
    {"category": "secret", "path": "docs/fixtures/*.md", "reason": "synthetic fixture"}
  ],
  "output": {
    "tone": "concise",
    "pathInstructions": [
      {"pattern": "docs/*.md", "instruction": "custom docs instruction"}
    ]
  }
}`)

	code, out, errOut := runCLI(t, repo, "config", "suggest", "--repo", repo, "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("preview: code=%d stderr=%q", code, errOut)
	}
	var report autoconfig.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	statuses := make(map[string]string)
	for _, s := range report.Settings {
		statuses[s.Setting] = s.Status
	}
	if statuses["profile"] != autoconfig.SettingStatusKeptExisting {
		t.Fatalf("profile status = %q", statuses["profile"])
	}
	if statuses["output.pathInstructions[docs/*.md]"] != autoconfig.SettingStatusAlreadyPresent {
		t.Fatalf("docs status = %q", statuses["output.pathInstructions[docs/*.md]"])
	}

	code, _, errOut = runCLI(t, repo, "config", "suggest", "--repo", repo, "--apply", "--confirm")
	if code != 0 || errOut != "" {
		t.Fatalf("apply: code=%d stderr=%q", code, errOut)
	}
	loaded, err := policy.Load(filepath.Join(repo, policy.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Profile != policy.ProfileQuiet || loaded.FailOn != "error" {
		t.Fatalf("existing explicit settings overridden: %+v", loaded)
	}
	if len(loaded.Suppressions) != 1 || loaded.Suppressions[0].Reason != "synthetic fixture" {
		t.Fatalf("suppressions = %+v", loaded.Suppressions)
	}
	if loaded.Output == nil || loaded.Output.Tone != "concise" {
		t.Fatalf("output = %+v", loaded.Output)
	}
	foundCustom, foundCI := false, false
	for _, pi := range loaded.Output.PathInstructions {
		switch pi.Pattern {
		case "docs/*.md":
			foundCustom = pi.Instruction == "custom docs instruction"
		case ".github/workflows/*":
			foundCI = true
		}
	}
	if !foundCustom || !foundCI {
		t.Fatalf("path instructions = %+v", loaded.Output.PathInstructions)
	}
}

func TestConfigSuggestInvalidExistingPolicy(t *testing.T) {
	repo := suggestFixtureRepo(t)
	writeFile(t, repo, ".diffotter.json", "{not json")

	code, out, errOut := runCLI(t, repo, "config", "suggest", "--repo", repo, "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("preview with invalid existing: code=%d stderr=%q", code, errOut)
	}
	var report autoconfig.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if report.ExistingPolicyError == "" {
		t.Fatal("expected existing policy error in preview")
	}

	code, _, errOut = runCLI(t, repo, "config", "suggest", "--repo", repo, "--apply", "--confirm")
	if code != 2 || !strings.Contains(errOut, "invalid") {
		t.Fatalf("apply with invalid existing: code=%d stderr=%q", code, errOut)
	}
	raw, err := os.ReadFile(filepath.Join(repo, policy.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "{not json" {
		t.Fatalf("invalid existing policy was modified: %q", raw)
	}
}

func TestConfigSuggestNoOpBaseline(t *testing.T) {
	repo := suggestFixtureRepo(t)
	writeFile(t, repo, ".diffotter.json", `{
  "schemaVersion": 1,
  "profile": "assertive",
  "docstrings": {"enabled": true},
  "output": {
    "pathInstructions": [
      {"pattern": ".github/workflows/*", "instruction": "CI workflow changes: verify triggers, permissions, and secret handling."},
      {"pattern": "docs/*.md", "instruction": "Documentation changes: keep commands and examples in sync with behavior."}
    ]
  }
}`)
	code, out, errOut := runCLI(t, repo, "config", "suggest", "--repo", repo)
	if code != 0 || errOut != "" {
		t.Fatalf("preview: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "no-op") {
		t.Fatalf("expected no-op output:\n%s", out)
	}
	code, _, errOut = runCLI(t, repo, "config", "suggest", "--repo", repo, "--apply", "--confirm")
	if code != 2 || !strings.Contains(errOut, "nothing to apply") {
		t.Fatalf("no-op apply: code=%d stderr=%q", code, errOut)
	}
}

func TestConfigExplainTextAndJSON(t *testing.T) {
	repo := newTestRepo(t)
	writeFile(t, repo, "a.go", "package a\n")
	writeFile(t, repo, ".diffotter.json", `{
  "schemaVersion": 1,
  "profile": "chill",
  "suppressions": [
    {"category": "secret", "path": "docs/*", "reason": "fixtures"}
  ]
}`)
	commitAll(t, repo, "fixture")

	code, out, errOut := runCLI(t, repo, "config", "explain", "--repo", repo)
	if code != 0 || errOut != "" {
		t.Fatalf("explain text: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{
		"layers (lowest to highest precedence)",
		"1. built-in:defaults",
		"2. repository:.diffotter.json",
		"effective profile: chill (source: repository:.diffotter.json)",
		"effective failOn: warning",
		"effective minSeverity: warning",
		"category=secret path=docs/* reason=fixtures (from repository:.diffotter.json)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("explain text missing %q:\n%s", want, out)
		}
	}

	code, out, errOut = runCLI(t, repo, "config", "explain", "--repo", repo, "--format", "json")
	if code != 0 || errOut != "" {
		t.Fatalf("explain json: code=%d stderr=%q", code, errOut)
	}
	var cfg autoconfig.EffectiveConfig
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if cfg.PolicyPath != policy.FileName || cfg.Explanation == nil {
		t.Fatalf("cfg = %+v", cfg)
	}
	if len(cfg.Explanation.Layers) != 2 || cfg.Explanation.Profile != policy.ProfileChill {
		t.Fatalf("explanation = %+v", cfg.Explanation)
	}
	if !strings.Contains(cfg.Explanation.ProfileSource, "repository") {
		t.Fatalf("profile source = %q", cfg.Explanation.ProfileSource)
	}

	// Without a policy file the built-in layer alone applies.
	empty := newTestRepo(t)
	writeFile(t, empty, "a.go", "package a\n")
	commitAll(t, empty, "fixture")
	code, out, errOut = runCLI(t, empty, "config", "explain", "--repo", empty)
	if code != 0 || errOut != "" {
		t.Fatalf("explain without policy: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "policy file: none (built-in defaults)") ||
		!strings.Contains(out, "effective failOn: none (source: built-in)") {
		t.Fatalf("explain without policy:\n%s", out)
	}

	// An invalid policy is reported and exits 2.
	writeFile(t, empty, ".diffotter.json", "{bad")
	code, out, errOut = runCLI(t, empty, "config", "explain", "--repo", empty)
	if code != 2 || !strings.Contains(out+errOut, "policy error") {
		t.Fatalf("explain invalid: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestConfigSuggestRepoDiscoveryAndErrors(t *testing.T) {
	repo := suggestFixtureRepo(t)
	// Without --repo inside a work tree, the current directory is used.
	code, out, errOut := runCLI(t, repo, "config", "suggest")
	if code != 0 || errOut != "" || !strings.Contains(out, "suggested profile") {
		t.Fatalf("discovery: code=%d stderr=%q out=%q", code, errOut, out)
	}

	code, _, errOut = runCLI(t, repo, "config", "suggest", "--repo", repo, "--format", "xml")
	if code != 2 || !strings.Contains(errOut, "unsupported format") {
		t.Fatalf("bad format: code=%d stderr=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, repo, "config", "suggest", "--repo", filepath.Join(repo, "missing"))
	if code != 2 || !strings.Contains(errOut, "suggest") {
		t.Fatalf("missing repo: code=%d stderr=%q", code, errOut)
	}
	code, _, errOut = runCLI(t, repo, "config", "suggest", "extra")
	if code != 2 || !strings.Contains(errOut, "unexpected argument") {
		t.Fatalf("extra arg: code=%d stderr=%q", code, errOut)
	}
}
