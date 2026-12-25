package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQualityReportText(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"quality", "report"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"DiffOtter Quality Calibration Report",
		"Precision:",
		"Recall:",
		"Citation accuracy:",
		"Token cost:         unknown",
		"Gates",
		"allGatesPass=true",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q", want)
		}
	}
}

func TestQualityReportJSON(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"quality", "report", "--format", "json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", code, stderr.String())
	}
	var report map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if report["schemaVersion"] != float64(1) {
		t.Errorf("schemaVersion = %v, want 1", report["schemaVersion"])
	}
	if _, ok := report["metrics"]; !ok {
		t.Error("missing metrics")
	}
	if _, ok := report["gates"]; !ok {
		t.Error("missing gates")
	}
	if _, ok := report["cases"]; !ok {
		t.Error("missing cases")
	}
	metrics := report["metrics"].(map[string]any)
	if metrics["tokenCostKnown"] != false {
		t.Errorf("tokenCostKnown = %v, want false", metrics["tokenCostKnown"])
	}
}

func TestQualityReportGateExitCode(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"quality", "report", "--gate"}, &stdout, &stderr)
	// Embedded corpus passes all gates, so exit 0.
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", code, stderr.String())
	}
}

func TestQualityReportOutputFile(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "report.json")
	var stdout, stderr bytes.Buffer
	code := Run([]string{"quality", "report", "--format", "json", "--output", outPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", code, stderr.String())
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	var report map[string]any
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatalf("invalid JSON in output file: %v", err)
	}
	if report["schemaVersion"] != float64(1) {
		t.Errorf("schemaVersion = %v", report["schemaVersion"])
	}
}

func TestQualityReportInvalidFormat(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"quality", "report", "--format", "yaml"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "unsupported format") {
		t.Errorf("stderr missing 'unsupported format': %s", stderr.String())
	}
}

func TestQualityReportInvalidCorpus(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"quality", "report", "--corpus", "/nonexistent/path"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "corpus error") {
		t.Errorf("stderr missing 'corpus error': %s", stderr.String())
	}
}

func TestQualityReportCustomCorpus(t *testing.T) {
	// Build a minimal valid custom corpus.
	dir := t.TempDir()
	manifest := `{
		"schemaVersion": 1,
		"name": "custom-test",
		"description": "custom test corpus",
		"cases": [
			{
				"id": "custom-clean",
				"kind": "clean",
				"description": "custom clean case",
				"patchFile": "patches/clean.patch",
				"files": [{"path": "a.go", "status": "modified", "added": 1, "deleted": 0}],
				"complete": true,
				"expected": {"state": "completed", "verdict": "clean", "findings": []}
			}
		]
	}`
	patch := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n line\n+added\n"
	if err := os.MkdirAll(filepath.Join(dir, "patches"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "corpus.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "patches", "clean.patch"), []byte(patch), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"quality", "report", "--corpus", dir, "--format", "json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", code, stderr.String())
	}
	var report map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if report["corpusName"] != "custom-test" {
		t.Errorf("corpusName = %v, want custom-test", report["corpusName"])
	}
}

func TestQualityHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"quality", "help"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(stdout.String(), "Usage: diffotter quality report") {
		t.Errorf("help missing usage: %s", stdout.String())
	}
}

func TestQualityUnknownSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"quality", "badsub"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "unknown subcommand") {
		t.Errorf("stderr missing 'unknown subcommand': %s", stderr.String())
	}
}

func TestQualityNoArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"quality"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
}

func TestQualityHelpViaMainHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"help", "quality"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(stdout.String(), "Usage: diffotter quality report") {
		t.Errorf("help quality missing usage: %s", stdout.String())
	}
}

func TestQualityInMainUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"help"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(stdout.String(), "quality") {
		t.Errorf("main usage missing quality command: %s", stdout.String())
	}
}

func TestQualityCompletionBash(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"completion", "bash"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "quality") {
		t.Error("bash completion missing quality command")
	}
	if !strings.Contains(out, "--measure-latency") {
		t.Error("bash completion missing --measure-latency flag")
	}
}

func TestQualityCompletionZsh(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"completion", "zsh"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "quality") {
		t.Error("zsh completion missing quality command")
	}
}

func TestQualityCompletionFish(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"completion", "fish"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "quality") {
		t.Error("fish completion missing quality command")
	}
}

func TestQualityReportMeasureLatency(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"quality", "report", "--format", "json", "--measure-latency"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", code, stderr.String())
	}
	var report map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if _, ok := report["measured"]; !ok {
		t.Error("missing measured section when --measure-latency is set")
	}
}

func TestQualityReportUnexpectedArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"quality", "report", "extra-arg"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "unexpected arguments") {
		t.Errorf("stderr missing 'unexpected arguments': %s", stderr.String())
	}
}
