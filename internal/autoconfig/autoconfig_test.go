package autoconfig

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, data := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInspectDetectsLayoutConventions(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"main.go":                  "package main\n",
		"lib/util.go":              "package lib\n",
		"main_test.go":             "package main\n",
		".github/workflows/ci.yml": "name: ci\n",
		"AGENTS.md":                "# Agents\n",
		"docs/guide.md":            "# Guide\n",
		"internal/store/migrations/0001_init.sql": "select 1;\n",
		"node_modules/skip/skip.go":               "package skip\n",
		".git/ignored.go":                         "package ignored\n",
	})
	obs, err := Inspect(root, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if !obs.HasTests || !obs.HasCI {
		t.Fatalf("hasTests/hasCI = %t/%t", obs.HasTests, obs.HasCI)
	}
	if len(obs.TestFrameworks) != 1 || obs.TestFrameworks[0] != "go-test" {
		t.Fatalf("testFrameworks = %v", obs.TestFrameworks)
	}
	if len(obs.CISystems) != 1 || obs.CISystems[0] != "github-actions" {
		t.Fatalf("ciSystems = %v", obs.CISystems)
	}
	if len(obs.Languages) == 0 || obs.Languages[0].Language != "Go" || obs.Languages[0].Files != 3 {
		t.Fatalf("languages = %+v (node_modules and .git must be skipped)", obs.Languages)
	}
	if obs.hints.migrationsDir != "internal/store/migrations" {
		t.Fatalf("migrationsDir = %q", obs.hints.migrationsDir)
	}
	if !obs.hints.docsMarkdown || !obs.hints.githubWorkflows {
		t.Fatalf("hints = %+v", obs.hints)
	}
	if len(obs.GuidelineFiles) != 2 {
		t.Fatalf("guidelineFiles = %+v", obs.GuidelineFiles)
	}
	for _, gf := range obs.GuidelineFiles {
		if gf.Status != GuidelineStatusOK || gf.Digest == "" {
			t.Fatalf("guideline file = %+v", gf)
		}
	}
	if obs.GuidelineFiles[0].Path != "AGENTS.md" || obs.GuidelineFiles[1].Path != "docs/guide.md" {
		t.Fatalf("guideline order = %+v", obs.GuidelineFiles)
	}
}

func TestSuggestProfileHeuristic(t *testing.T) {
	cases := []struct {
		name     string
		files    map[string]string
		expected string
	}{
		{
			name: "assertive with tests, CI, and guidelines",
			files: map[string]string{
				"a_test.go": "package a\n", ".github/workflows/ci.yml": "x\n", "AGENTS.md": "# A\n",
			},
			expected: policy.ProfileAssertive,
		},
		{
			name:     "quiet with no tests and no CI",
			files:    map[string]string{"a.go": "package a\n"},
			expected: policy.ProfileQuiet,
		},
		{
			name:     "chill with tests but no CI",
			files:    map[string]string{"a_test.go": "package a\n"},
			expected: policy.ProfileChill,
		},
		{
			name:     "chill with CI but no tests",
			files:    map[string]string{".gitlab-ci.yml": "x\n"},
			expected: policy.ProfileChill,
		},
		{
			name: "chill with tests and CI but no readable guideline",
			files: map[string]string{
				"a_test.go": "package a\n", ".github/workflows/ci.yml": "x\n",
			},
			expected: policy.ProfileChill,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFiles(t, root, tc.files)
			report, err := Suggest(root, DefaultOptions())
			if err != nil {
				t.Fatal(err)
			}
			if report.SuggestedProfile != tc.expected {
				t.Fatalf("profile = %q, want %q", report.SuggestedProfile, tc.expected)
			}
			if report.ProfileReason == "" {
				t.Fatal("profile reason is empty")
			}
		})
	}
}

func TestSuggestSettingsAndPathInstructions(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"main.go":                  "package main\n",
		"main_test.go":             "package main\n",
		".github/workflows/ci.yml": "name: ci\n",
		"AGENTS.md":                "# Agents\n",
		"docs/guide.md":            "# Guide\n",
		"db/migrate/0001.sql":      "select 1;\n",
	})
	report, err := Suggest(root, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if report.SuggestedPolicy == nil || report.SuggestedPolicy.Profile != policy.ProfileAssertive {
		t.Fatalf("suggested policy = %+v", report.SuggestedPolicy)
	}
	if report.SuggestedPolicy.Docstrings == nil || !report.SuggestedPolicy.Docstrings.Enabled {
		t.Fatalf("docstrings suggestion = %+v", report.SuggestedPolicy.Docstrings)
	}
	var patterns []string
	for _, pi := range report.SuggestedPolicy.Output.PathInstructions {
		patterns = append(patterns, pi.Pattern)
	}
	want := []string{"db/migrate/*.sql", ".github/workflows/*", "docs/*.md"}
	if strings.Join(patterns, ",") != strings.Join(want, ",") {
		t.Fatalf("patterns = %v, want %v", patterns, want)
	}
	if err := report.SuggestedPolicy.Validate(); err != nil {
		t.Fatalf("suggested policy invalid: %v", err)
	}
	statuses := make(map[string]string)
	for _, s := range report.Settings {
		statuses[s.Setting] = s.Status
		if s.Source == "" || s.Explanation == "" {
			t.Fatalf("setting %q missing source/explanation: %+v", s.Setting, s)
		}
	}
	if statuses["profile"] != SettingStatusSuggested || statuses["docstrings.enabled"] != SettingStatusSuggested {
		t.Fatalf("statuses = %v", statuses)
	}
	if statuses["output.pathInstructions[docs/*.md]"] != SettingStatusSuggested {
		t.Fatalf("statuses = %v", statuses)
	}
}

func TestSuggestDeterministic(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"b.go": "package b\n", "a.go": "package a\n", "a_test.go": "package a\n",
		".github/workflows/ci.yml": "x\n", "AGENTS.md": "# A\n", "docs/z.md": "z\n", "docs/a.md": "a\n",
	})
	first, err := Suggest(root, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	second, err := Suggest(root, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	j1, _ := json.Marshal(first)
	j2, _ := json.Marshal(second)
	if string(j1) != string(j2) {
		t.Fatalf("reports differ between runs:\n%s\n%s", j1, j2)
	}
}

func TestGuidelineRefusals(t *testing.T) {
	t.Run("non-UTF8", func(t *testing.T) {
		root := t.TempDir()
		writeFiles(t, root, map[string]string{"ok.md": "hello\n"})
		if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte{0xff, 0xfe, 0x00, 0x61}, 0o644); err != nil {
			t.Fatal(err)
		}
		obs, err := Inspect(root, DefaultOptions())
		if err != nil {
			t.Fatal(err)
		}
		if len(obs.GuidelineFiles) != 1 || obs.GuidelineFiles[0].Status != GuidelineStatusRefused ||
			!strings.Contains(obs.GuidelineFiles[0].Reason, "UTF-8") {
			t.Fatalf("guidelineFiles = %+v", obs.GuidelineFiles)
		}
	})
	t.Run("oversized", func(t *testing.T) {
		root := t.TempDir()
		opts := DefaultOptions()
		opts.MaxGuidelineBytes = 16
		writeFiles(t, root, map[string]string{"AGENTS.md": strings.Repeat("a", 64)})
		obs, err := Inspect(root, opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(obs.GuidelineFiles) != 1 || !strings.Contains(obs.GuidelineFiles[0].Reason, "oversized") {
			t.Fatalf("guidelineFiles = %+v", obs.GuidelineFiles)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()
		writeFiles(t, outside, map[string]string{"secret.md": "token: abc123\n"})
		if err := os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(root, "AGENTS.md")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		obs, err := Inspect(root, DefaultOptions())
		if err != nil {
			t.Fatal(err)
		}
		if len(obs.GuidelineFiles) != 1 || !strings.Contains(obs.GuidelineFiles[0].Reason, "symlink") {
			t.Fatalf("guidelineFiles = %+v", obs.GuidelineFiles)
		}
		raw, _ := json.Marshal(obs)
		if strings.Contains(string(raw), "abc123") {
			t.Fatalf("guideline content leaked: %s", raw)
		}
	})
	t.Run("count cap", func(t *testing.T) {
		root := t.TempDir()
		opts := DefaultOptions()
		opts.MaxGuidelineFiles = 2
		files := map[string]string{"AGENTS.md": "a\n", "CLAUDE.md": "b\n", "CONTRIBUTING.md": "c\n"}
		writeFiles(t, root, files)
		obs, err := Inspect(root, opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(obs.GuidelineFiles) != 2 || obs.GuidelineFilesSkipped != 1 {
			t.Fatalf("guidelineFiles=%d skipped=%d", len(obs.GuidelineFiles), obs.GuidelineFilesSkipped)
		}
	})
	t.Run("total byte cap", func(t *testing.T) {
		root := t.TempDir()
		opts := DefaultOptions()
		opts.MaxTotalGuidelineBytes = 9
		writeFiles(t, root, map[string]string{"AGENTS.md": "aaaa\n", "CLAUDE.md": "bbbb\n"})
		obs, err := Inspect(root, opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(obs.GuidelineFiles) != 2 || obs.GuidelineFiles[0].Status != GuidelineStatusOK ||
			!strings.Contains(obs.GuidelineFiles[1].Reason, "total guideline read cap") {
			t.Fatalf("guidelineFiles = %+v", obs.GuidelineFiles)
		}
	})
}

func TestInspectScanCapAndSymlinkedDirs(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFiles(t, outside, map[string]string{"evil.go": "package evil\n"})
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	files := map[string]string{}
	for i := 0; i < 12; i++ {
		files[strings.Repeat("a", i+1)+".go"] = "package a\n"
	}
	writeFiles(t, root, files)
	opts := DefaultOptions()
	opts.MaxScanEntries = 5
	obs, err := Inspect(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !obs.ScanTruncated {
		t.Fatal("expected ScanTruncated")
	}
	for _, l := range obs.Languages {
		if l.Language == "Go" && l.Files > 5 {
			t.Fatalf("walk escaped cap or followed symlink: %+v", obs.Languages)
		}
	}
}

func TestMergePoliciesPreservesExistingExplicitSettings(t *testing.T) {
	existing := &policy.Policy{
		SchemaVersion: 1,
		Profile:       policy.ProfileQuiet,
		FailOn:        "error",
		Suppressions: []policy.Suppression{
			{Category: "secret", Path: "docs/*", Reason: "fixtures"},
		},
		Docstrings: &policy.DocstringsPolicy{Enabled: false},
		Output: &policy.OutputPolicy{
			Tone: "concise",
			PathInstructions: []policy.PathInstruction{
				{Pattern: "docs/*.md", Instruction: "custom docs instruction"},
			},
		},
	}
	suggested := &policy.Policy{
		SchemaVersion: 1,
		Profile:       policy.ProfileAssertive,
		Docstrings:    &policy.DocstringsPolicy{Enabled: true},
		Output: &policy.OutputPolicy{
			PathInstructions: []policy.PathInstruction{
				{Pattern: "docs/*.md", Instruction: "suggested docs instruction"},
				{Pattern: "db/migrate/*.sql", Instruction: "suggested migration instruction"},
			},
		},
	}
	merged := MergePolicies(existing, suggested)
	if merged.Profile != policy.ProfileQuiet || merged.FailOn != "error" {
		t.Fatalf("existing explicit settings overridden: %+v", merged)
	}
	if len(merged.Suppressions) != 1 || merged.Suppressions[0].Reason != "fixtures" {
		t.Fatalf("suppressions = %+v", merged.Suppressions)
	}
	if merged.Docstrings == nil || merged.Docstrings.Enabled {
		t.Fatalf("docstrings = %+v", merged.Docstrings)
	}
	if merged.Output == nil || merged.Output.Tone != "concise" {
		t.Fatalf("output = %+v", merged.Output)
	}
	if len(merged.Output.PathInstructions) != 2 {
		t.Fatalf("pathInstructions = %+v", merged.Output.PathInstructions)
	}
	if merged.Output.PathInstructions[0].Instruction != "custom docs instruction" {
		t.Fatalf("existing instruction not preserved: %+v", merged.Output.PathInstructions[0])
	}
	if merged.Output.PathInstructions[1].Pattern != "db/migrate/*.sql" {
		t.Fatalf("suggested instruction not appended: %+v", merged.Output.PathInstructions[1])
	}
	// The existing policy must not be mutated by the merge.
	if len(existing.Output.PathInstructions) != 1 {
		t.Fatalf("existing policy mutated: %+v", existing.Output.PathInstructions)
	}
	if err := merged.Validate(); err != nil {
		t.Fatalf("merged invalid: %v", err)
	}
}

func TestMergePoliciesCapRespected(t *testing.T) {
	existing := &policy.Policy{SchemaVersion: 1, Output: &policy.OutputPolicy{}}
	for i := 0; i < policy.MaxOutputPathInstructions; i++ {
		existing.Output.PathInstructions = append(existing.Output.PathInstructions, policy.PathInstruction{
			Pattern: fmt.Sprintf("dir%d/*", i), Instruction: "x",
		})
	}
	suggested := &policy.Policy{
		SchemaVersion: 1,
		Output: &policy.OutputPolicy{PathInstructions: []policy.PathInstruction{
			{Pattern: "extra/*", Instruction: "y"},
		}},
	}
	merged := MergePolicies(existing, suggested)
	if len(merged.Output.PathInstructions) != policy.MaxOutputPathInstructions {
		t.Fatalf("cap not respected: %d", len(merged.Output.PathInstructions))
	}
}

func TestSuggestMergeOverrideAndNoOp(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"main.go":                  "package main\n",
		"main_test.go":             "package main\n",
		".github/workflows/ci.yml": "name: ci\n",
		"AGENTS.md":                "# Agents\n",
		"docs/guide.md":            "# Guide\n",
		".diffotter.json": `{
  "schemaVersion": 1,
  "profile": "quiet",
  "output": {
    "pathInstructions": [
      {"pattern": "docs/*.md", "instruction": "custom docs instruction"}
    ]
  }
}`,
	})
	report, err := Suggest(root, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if report.ExistingPolicy == nil || report.ExistingPolicy.Profile != policy.ProfileQuiet {
		t.Fatalf("existing policy = %+v", report.ExistingPolicy)
	}
	statuses := make(map[string]string)
	for _, s := range report.Settings {
		statuses[s.Setting] = s.Status
	}
	if statuses["profile"] != SettingStatusKeptExisting {
		t.Fatalf("profile status = %q", statuses["profile"])
	}
	if statuses["output.pathInstructions[docs/*.md]"] != SettingStatusAlreadyPresent {
		t.Fatalf("docs status = %q", statuses["output.pathInstructions[docs/*.md]"])
	}
	if report.MergedPolicy.Profile != policy.ProfileQuiet {
		t.Fatalf("merged profile = %q", report.MergedPolicy.Profile)
	}
	if report.NoOp {
		t.Fatal("expected changes: CI workflow instruction is new")
	}

	// A policy that already carries every suggestion is a no-op baseline.
	writeFiles(t, root, map[string]string{
		".diffotter.json": `{
  "schemaVersion": 1,
  "profile": "assertive",
  "docstrings": {"enabled": true},
  "output": {
    "pathInstructions": [
      {"pattern": ".github/workflows/*", "instruction": "CI workflow changes: verify triggers, permissions, and secret handling."},
      {"pattern": "docs/*.md", "instruction": "Documentation changes: keep commands and examples in sync with behavior."}
    ]
  }
}`,
	})
	report, err = Suggest(root, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if !report.NoOp {
		t.Fatalf("expected no-op, settings=%+v merged=%s", report.Settings, report.MergedPolicyJSON)
	}
}

func TestSuggestInvalidExistingPolicyReportedNotFatal(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"a.go":            "package a\n",
		".diffotter.json": "{not json",
	})
	report, err := Suggest(root, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if report.ExistingPolicyError == "" {
		t.Fatal("expected existing policy error")
	}
	if report.ExistingPolicy != nil {
		t.Fatalf("existing policy = %+v", report.ExistingPolicy)
	}
	if _, _, err := Apply(root, report); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("apply error = %v", err)
	}
}

func TestPreviewNeverWrites(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"a.go": "package a\n", "a_test.go": "package a\n"})
	if _, err := Suggest(root, DefaultOptions()); err != nil {
		t.Fatal(err)
	}
	if _, err := Explain(root); err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(filepath.Join(root, policy.FileName)); !os.IsNotExist(statErr) {
		t.Fatalf("preview wrote a policy file: %v", statErr)
	}

	writeFiles(t, root, map[string]string{".diffotter.json": "{\"schemaVersion\": 1, \"profile\": \"chill\"}\n"})
	before, err := os.ReadFile(filepath.Join(root, policy.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Suggest(root, DefaultOptions()); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(root, policy.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("preview modified the existing policy file")
	}
}

func TestApplyAtomicWriteAndRefusals(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"main.go":                  "package main\n",
		"main_test.go":             "package main\n",
		".github/workflows/ci.yml": "name: ci\n",
		"AGENTS.md":                "# Agents\n",
	})
	report, err := Suggest(root, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	rel, revision, err := Apply(root, report)
	if err != nil {
		t.Fatal(err)
	}
	if rel != policy.FileName || !strings.HasPrefix(revision, "policy_") {
		t.Fatalf("apply returned %q %q", rel, revision)
	}
	loaded, err := policy.Load(filepath.Join(root, policy.FileName))
	if err != nil {
		t.Fatalf("applied policy does not load: %v", err)
	}
	if loaded.Profile != policy.ProfileAssertive || loaded.Docstrings == nil || !loaded.Docstrings.Enabled {
		t.Fatalf("applied policy = %+v", loaded)
	}
	// No temporary files remain.
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".diffotter.json.tmp-") {
			t.Fatalf("temporary file left behind: %s", e.Name())
		}
	}

	// Re-applying the same report is a no-op refusal.
	if _, _, err := Apply(root, report); err == nil || !strings.Contains(err.Error(), "nothing to apply") {
		t.Fatalf("second apply error = %v", err)
	}

	// A symlinked target is refused.
	root2 := t.TempDir()
	outside := t.TempDir()
	writeFiles(t, root2, map[string]string{"a.go": "package a\n"})
	if err := os.Symlink(filepath.Join(outside, "target.json"), filepath.Join(root2, policy.FileName)); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	report2, err := Suggest(root2, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Apply(root2, report2); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlink apply error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(outside, "target.json")); !os.IsNotExist(statErr) {
		t.Fatalf("symlink target was written: %v", statErr)
	}
}

func TestExplainLayersAndSources(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		".diffotter.json": "{\"schemaVersion\": 1, \"profile\": \"chill\"}\n",
	})
	cfg, err := Explain(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PolicyPath != policy.FileName || cfg.PolicyError != "" {
		t.Fatalf("cfg = %+v", cfg)
	}
	if len(cfg.Explanation.Layers) != 2 {
		t.Fatalf("layers = %+v", cfg.Explanation.Layers)
	}
	if cfg.Explanation.Layers[0].Scope != "built-in" || cfg.Explanation.Layers[1].Scope != "repository" {
		t.Fatalf("layer order = %+v", cfg.Explanation.Layers)
	}
	if cfg.Explanation.Profile != policy.ProfileChill ||
		!strings.Contains(cfg.Explanation.ProfileSource, "repository") {
		t.Fatalf("explanation = %+v", cfg.Explanation)
	}
	if cfg.Explanation.FailOn != "warning" || cfg.Explanation.MinSeverity != "warning" {
		t.Fatalf("effective thresholds = %q/%q", cfg.Explanation.FailOn, cfg.Explanation.MinSeverity)
	}

	// Without a policy file the built-in layer alone applies.
	root2 := t.TempDir()
	cfg2, err := Explain(root2)
	if err != nil {
		t.Fatal(err)
	}
	if cfg2.PolicyPath != "" || len(cfg2.Explanation.Layers) != 1 ||
		cfg2.Explanation.FailOn != "none" || cfg2.Explanation.MinSeverity != "info" {
		t.Fatalf("cfg2 = %+v", cfg2)
	}
}
