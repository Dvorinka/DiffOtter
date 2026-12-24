package review

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func unanchoredResult() Result {
	return Result{
		SchemaVersion:  SchemaVersion,
		RunID:          "run_test",
		Snapshot:       snapshot.Ref{Source: "git", Mode: snapshot.ModeWorkingTree, Base: "b", Head: "h"},
		State:          StateCompleted,
		Verdict:        VerdictClean,
		Coverage:       Coverage{FilesSeen: 1, FilesAnalyzed: 1},
		PolicyRevision: "local-review-v1",
		Publication:    Publication{State: PublicationNotRequested},
		Unanchored: []UnanchoredFinding{{
			Category: "sarif:gosec:G101", Tool: "gosec", RuleID: "G101", Severity: SeverityWarning,
			Message: "hardcoded credential", Path: "other.go", StartLine: 3, EndLine: 4, Reason: "path_not_in_diff",
		}},
	}
}

func TestUnanchoredRenderingAndValidation(t *testing.T) {
	r := unanchoredResult()
	if err := Validate(r); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	text := RenderText(r)
	if !strings.Contains(text, "unanchored external results: 1") || !strings.Contains(text, "unanchored: path_not_in_diff") {
		t.Fatalf("text missing unanchored report:\n%s", text)
	}
	md := RenderMarkdown(r)
	if !strings.Contains(md, "## Unanchored external results") || !strings.Contains(md, "unanchored: path\\_not\\_in\\_diff") {
		t.Fatalf("markdown missing unanchored report:\n%s", md)
	}
	prompt := RenderAgentPrompt(r, nil)
	if !strings.Contains(prompt, "## Unanchored External Results") || !strings.Contains(prompt, "path_not_in_diff") {
		t.Fatalf("prompt missing unanchored report:\n%s", prompt)
	}
	sarif, err := RenderSARIF(r, "1.0.0")
	if err != nil {
		t.Fatalf("RenderSARIF: %v", err)
	}
	var decoded struct {
		Runs []struct {
			Results []map[string]any `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(sarif, &decoded); err != nil {
		t.Fatalf("sarif JSON: %v", err)
	}
	if len(decoded.Runs) != 1 || len(decoded.Runs[0].Results) != 1 {
		t.Fatalf("sarif results = %+v", decoded)
	}
	if _, hasLocations := decoded.Runs[0].Results[0]["locations"]; hasLocations {
		t.Fatalf("unanchored SARIF result must not fabricate locations: %v", decoded.Runs[0].Results[0])
	}
	props, _ := decoded.Runs[0].Results[0]["properties"].(map[string]any)
	if props["diffotterUnanchoredReason"] != "path_not_in_diff" {
		t.Fatalf("unanchored sarif properties = %v", props)
	}

	bad := r
	bad.Unanchored = []UnanchoredFinding{{Category: "c", Tool: "t", Severity: SeverityWarning, Message: "m"}}
	if err := Validate(bad); err == nil || !strings.Contains(err.Error(), "reason is required") {
		t.Fatalf("missing reason error = %v", err)
	}
}
