package policy

import (
	"strings"
	"testing"
)

func TestOutputPolicyParseValidationAndSections(t *testing.T) {
	p, err := Parse([]byte(`{"schemaVersion":1,"output":{
		"tone":"concise and direct","language":"en-US","formattingNotes":"no emoji",
		"prMessageTemplate":"Review for {{repo}} PR #{{pull_number}} of {{head_sha}} ({{finding_count}} findings, {{inline_count}} inline).",
		"inlineCommentTemplate":"[{{severity}}] {{category}} at {{path}}:{{line}} - {{message}}",
		"pathInstructions":[{"pattern":"internal/*.go","instruction":"Check error handling."}],
		"sections":{"summary":true,"walkthrough":false,"mergeRisk":true,"preMergeChecks":false,"coverage":true,"findings":true,"suggestions":false,"finishingTouches":false}
	}}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if p.Output == nil || p.Output.Tone != "concise and direct" || p.Output.Language != "en-US" {
		t.Fatalf("output = %+v", p.Output)
	}
	flags := p.Output.EffectiveSections()
	if !flags.Summary || flags.Walkthrough || !flags.MergeRisk || flags.PreMergeChecks || !flags.Coverage || !flags.Findings || flags.Suggestions || flags.FinishingTouches {
		t.Fatalf("flags = %+v", flags)
	}
	// Partial section config defaults omitted toggles to true.
	partial, err := Parse([]byte(`{"schemaVersion":1,"output":{"sections":{"findings":false}}}`))
	if err != nil {
		t.Fatal(err)
	}
	pf := partial.Output.EffectiveSections()
	if pf.Findings || !pf.Summary || !pf.Walkthrough || !pf.MergeRisk || !pf.PreMergeChecks || !pf.Coverage || !pf.Suggestions || !pf.FinishingTouches {
		t.Fatalf("partial flags = %+v", pf)
	}
	// Absent output leaves defaults unchanged.
	plain, err := Parse([]byte(`{"schemaVersion":1}`))
	if err != nil || plain.Output != nil {
		t.Fatalf("plain output = %+v err=%v", plain.Output, err)
	}

	bad := []struct {
		name string
		json string
		want string
	}{
		{"unknown output key", `{"schemaVersion":1,"output":{"script":"alert(1)"}}`, "unknown field"},
		{"unknown pr placeholder", `{"schemaVersion":1,"output":{"prMessageTemplate":"{{secret}}"}}`, "unknown placeholder"},
		{"unknown inline placeholder", `{"schemaVersion":1,"output":{"inlineCommentTemplate":"{{source}}"}}`, "unknown placeholder"},
		{"unbalanced template", `{"schemaVersion":1,"output":{"prMessageTemplate":"{{repo"}}`, "unbalanced"},
		{"empty placeholder", `{"schemaVersion":1,"output":{"inlineCommentTemplate":"{{ }}"}}`, "empty placeholder"},
		{"script markup", `{"schemaVersion":1,"output":{"prMessageTemplate":"<script>alert(1)</script>"}}`, "executable markup"},
		{"event handler", `{"schemaVersion":1,"output":{"formattingNotes":"hello <img src=x onerror=alert(1)>"}}`, "executable markup"},
		{"javascript uri", `{"schemaVersion":1,"output":{"tone":"see javascript:alert(1)"}}`, "executable markup"},
		{"oversized tone", `{"schemaVersion":1,"output":{"tone":"` + strings.Repeat("a", MaxOutputToneBytes+1) + `"}}`, "exceeds"},
		{"bad language", `{"schemaVersion":1,"output":{"language":"en us!"}}`, "output.language"},
		{"bad path pattern", `{"schemaVersion":1,"output":{"pathInstructions":[{"pattern":"[","instruction":"x"}]}}`, "not a valid path pattern"},
		{"absolute path pattern", `{"schemaVersion":1,"output":{"pathInstructions":[{"pattern":"/src/*","instruction":"x"}]}}`, "repository-relative"},
		{"traversal path pattern", `{"schemaVersion":1,"output":{"pathInstructions":[{"pattern":"../*","instruction":"x"}]}}`, "repository-relative"},
		{"missing instruction", `{"schemaVersion":1,"output":{"pathInstructions":[{"pattern":"src/*"}]}}`, "instruction is required"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(tc.json)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestResolveHierarchyOutputHighestLayerWins(t *testing.T) {
	low, err := Parse([]byte(`{"schemaVersion":1,"output":{"tone":"low tone"}}`))
	if err != nil {
		t.Fatal(err)
	}
	high, err := Parse([]byte(`{"schemaVersion":1,"output":{"tone":"high tone","sections":{"summary":false}}}`))
	if err != nil {
		t.Fatal(err)
	}
	exp := ResolveHierarchy(
		PolicyLayer{Scope: "operator", Source: "org.json", Policy: low},
		PolicyLayer{Scope: "repository", Source: ".diffotter.json", Policy: high},
	)
	if exp.EffectivePolicy.Output == nil || exp.EffectivePolicy.Output.Tone != "high tone" {
		t.Fatalf("effective output = %+v", exp.EffectivePolicy.Output)
	}
	if exp.EffectivePolicy.Output.EffectiveSections().Summary {
		t.Fatal("repository output section override not applied")
	}
}
