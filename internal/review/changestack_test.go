package review

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

// testChangeStack builds a small valid stack for render and validate tests.
func testChangeStack() *ChangeStack {
	return &ChangeStack{
		Layers: []ChangeLayer{
			{
				ID: "runtime", Title: "Runtime and core", Order: 1,
				Summary: "1 file(s) (+4/-0): review business logic and error handling first",
				Files: []ChangeLayerFile{
					{Path: "internal/engine/run.go", Status: "modified", Added: 4, Deleted: 0, FindingCount: 1},
				},
				FileCount: 1, Added: 4, Deleted: 0, FindingCount: 1,
			},
			{
				ID: "docs", Title: "Docs, config and assets", Order: 2,
				Summary: "1 file(s) (+1/-1)",
				Files: []ChangeLayerFile{
					{Path: "docs/CLI.md", Status: "modified", Added: 1, Deleted: 1},
				},
				FileCount: 1, Added: 1, Deleted: 1,
			},
		},
		Impact: ChangeImpact{
			GoSymbols: ChangeGoSymbolImpact{
				Status: ChangeAnalysisOK, FilesScanned: 1,
				Symbols: []ChangeGoSymbol{
					{Path: "internal/engine/run.go", Name: "Run", Kind: "func", Exported: true, Line: 4, Source: "ast"},
				},
			},
			APIOperations: ChangeAPIOperationImpact{
				Status: ChangeAnalysisOK,
				Reason: "no OpenAPI specification files changed in this diff",
			},
			Migrations:     ChangeMigrationImpact{Status: ChangeAnalysisOK, Count: 0, Reason: "no migration or SQL files changed in this diff"},
			ConfigSecurity: ChangeConfigSecurityImpact{Status: ChangeAnalysisOK},
			BlastRadius: ChangeBlastRadius{
				Status:  ChangeAnalysisOK,
				Summary: "no dependency manifests, lockfiles, Dockerfiles or CI workflows changed.",
			},
			DirectDependents: ChangeDirectDependents{
				Status:   ChangeAnalysisNotAnalysed,
				GoStatus: ChangeAnalysisNotAnalysed, APIStatus: ChangeAnalysisNotAnalysed,
				Reason: "no local checkout is available for this snapshot",
				Caps:   ChangeScanCaps{MaxFiles: 5000, MaxBytes: 8 << 20},
			},
		},
		Explain: []ChangeExplainLine{
			{Text: "The change touches 2 file(s) grouped into 2 review layer(s).", Citations: []ChangeCitation{{Path: "internal/engine/run.go", Line: 4}}},
		},
		Unsupported: []ChangeUnsupported{
			{Language: ".py", Files: 1, Reason: "no symbol-level analyzer for .py files"},
		},
		Complete: true,
	}
}

func testResultWithStack() Result {
	return Result{
		SchemaVersion:  SchemaVersion,
		RunID:          "run_test",
		Snapshot:       snapshot.Ref{Source: "git", Mode: snapshot.ModeWorkingTree, Base: "b", Head: "h"},
		State:          StateCompleted,
		Verdict:        VerdictNeedsAttention,
		Coverage:       Coverage{FilesSeen: 2, FilesAnalyzed: 2, Skipped: []SkippedFile{}},
		PolicyRevision: "local-review-v1",
		Findings: []Finding{
			{
				ID: "f1", Severity: SeverityWarning, Category: "correctness", Message: "test finding",
				Evidence: []Evidence{{Path: "internal/engine/run.go", Side: SideNew, StartLine: 4, EndLine: 4}},
			},
		},
		Publication: Publication{State: PublicationNotRequested},
		ChangeStack: testChangeStack(),
	}
}

func TestValidateChangeStackAcceptsValid(t *testing.T) {
	if err := ValidateChangeStack(testChangeStack()); err != nil {
		t.Fatalf("valid stack rejected: %v", err)
	}
	if err := Validate(testResultWithStack()); err != nil {
		t.Fatalf("result with stack rejected: %v", err)
	}
}

func TestValidateChangeStackRejectsInvalid(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ChangeStack)
		want   string
	}{
		{
			name: "duplicate file across layers",
			mutate: func(s *ChangeStack) {
				s.Layers[1].Files = append(s.Layers[1].Files, ChangeLayerFile{Path: "internal/engine/run.go", Status: "modified"})
				s.Layers[1].FileCount = 2
			},
			want: "more than one layer",
		},
		{
			name: "duplicate layer id",
			mutate: func(s *ChangeStack) {
				s.Layers[1].ID = "runtime"
			},
			want: "duplicate layer id",
		},
		{
			name: "non increasing order",
			mutate: func(s *ChangeStack) {
				s.Layers[1].Order = 1
			},
			want: "not strictly increasing",
		},
		{
			name: "bad go symbol kind",
			mutate: func(s *ChangeStack) {
				s.Impact.GoSymbols.Symbols[0].Kind = "banana"
			},
			want: "kind",
		},
		{
			name: "not analysed without reason",
			mutate: func(s *ChangeStack) {
				s.Impact.DirectDependents.Reason = ""
			},
			want: "requires a reason",
		},
		{
			name: "truncated without reasons",
			mutate: func(s *ChangeStack) {
				s.Truncated = true
			},
			want: "truncation reason",
		},
		{
			name: "bad status",
			mutate: func(s *ChangeStack) {
				s.Impact.GoSymbols.Status = "maybe"
			},
			want: "status",
		},
		{
			name: "empty explain text",
			mutate: func(s *ChangeStack) {
				s.Explain[0].Text = " "
			},
			want: "text is required",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := testChangeStack()
			tc.mutate(s)
			err := ValidateChangeStack(s)
			if err == nil {
				t.Fatalf("expected validation error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestRenderTextIncludesChangeStack(t *testing.T) {
	out := RenderText(testResultWithStack())
	for _, want := range []string{
		"change stack:",
		"layer Runtime and core",
		"internal/engine/run.go",
		"go symbols: ok",
		"api operations: ok",
		"blast radius:",
		"direct dependents: not_analysed",
		"unsupported symbol analysis: .py",
		"explain change:",
		"cited: internal/engine/run.go line 4",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text output missing %q:\n%s", want, out)
		}
	}
}

func TestRenderMarkdownIncludesChangeStack(t *testing.T) {
	out := RenderMarkdown(testResultWithStack())
	for _, want := range []string{
		"## Change stack",
		"### Layer Runtime and core",
		"`internal/engine/run.go`",
		"**Go symbols:** ok",
		"**Direct dependents:** not\\_analysed",
		"### Explain change",
		"### Unsupported symbol analysis",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("markdown output missing %q:\n%s", want, out)
		}
	}
}

func TestRenderAgentPromptIncludesChangeStack(t *testing.T) {
	out := RenderAgentPrompt(testResultWithStack(), nil)
	for _, want := range []string{
		"## Change Stack",
		"### Layer: Runtime and core",
		"Go symbols: ok",
		"Direct dependents: not_analysed",
		"### Explain Change",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("prompt output missing %q:\n%s", want, out)
		}
	}
}

func TestRenderWithoutChangeStackUnchanged(t *testing.T) {
	r := testResultWithStack()
	r.ChangeStack = nil
	if strings.Contains(RenderText(r), "change stack") {
		t.Errorf("text render without stack must not mention change stack")
	}
	if strings.Contains(RenderMarkdown(r), "## Change stack") {
		t.Errorf("markdown render without stack must not include the section")
	}
	if strings.Contains(RenderAgentPrompt(r, nil), "## Change Stack") {
		t.Errorf("prompt render without stack must not include the section")
	}
}

func TestEncodeJSONRoundTripChangeStack(t *testing.T) {
	r := testResultWithStack()
	var buf bytes.Buffer
	if err := EncodeJSON(&buf, r); err != nil {
		t.Fatalf("EncodeJSON: %v", err)
	}
	var decoded Result
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.ChangeStack == nil {
		t.Fatalf("changeStack missing from JSON")
	}
	if len(decoded.ChangeStack.Layers) != 2 {
		t.Errorf("layers = %d, want 2", len(decoded.ChangeStack.Layers))
	}
	if decoded.ChangeStack.Impact.GoSymbols.Symbols[0].Name != "Run" {
		t.Errorf("symbol not round-tripped: %+v", decoded.ChangeStack.Impact.GoSymbols.Symbols)
	}
	// Deterministic encoding: same input, same bytes.
	var buf2 bytes.Buffer
	if err := EncodeJSON(&buf2, r); err != nil {
		t.Fatal(err)
	}
	if buf.String() != buf2.String() {
		t.Errorf("non-deterministic JSON encoding")
	}
}

func TestRenderChangeStackEscapesUntrustedText(t *testing.T) {
	r := testResultWithStack()
	r.ChangeStack.Layers[0].Files[0].Path = "internal/<b>bold</b>.go"
	r.ChangeStack.Explain[0].Text = "line with `backticks` and *stars*"
	out := RenderMarkdown(r)
	// Free text is mdEscape'd: no raw markdown or HTML from explain text.
	if strings.Contains(out, "*stars*") {
		t.Errorf("markdown render leaked unescaped markdown: %s", out)
	}
	if !strings.Contains(out, "\\*stars\\*") {
		t.Errorf("markdown render did not escape explain text: %s", out)
	}
	// Paths render inside code spans, the same convention as finding
	// evidence rendering; GFM escapes code span content.
	if !strings.Contains(out, "`internal/<b>bold</b>.go`") {
		t.Errorf("path not rendered as a code span: %s", out)
	}
}

var _ = patch.Parse
