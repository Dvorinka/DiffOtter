package rules

import "testing"

func TestBuiltinLibraryCountAndUniqueness(t *testing.T) {
	lib := BuiltinLibrary()
	if len(lib) != 30 {
		t.Fatalf("len(BuiltinLibrary()) = %d, want 30", len(lib))
	}
	seen := map[string]bool{}
	for _, r := range lib {
		if r.Key == "" || r.Title == "" || r.Category == "" || r.Severity == "" || r.Instruction == "" {
			t.Fatalf("incomplete library rule: %+v", r)
		}
		if seen[r.Key] {
			t.Fatalf("duplicate rule key %q", r.Key)
		}
		seen[r.Key] = true
	}
}

func TestParseGuidelineRulesSourcesAndBounds(t *testing.T) {
	doc := `# Guidelines
- Always validate CSRF tokens on cookie-authenticated mutations.
* Set explicit HTTP timeouts on outbound client calls and cancel on context done.
- short
`
	got := ParseGuidelineRules("AGENTS.md", doc)
	if len(got) != 2 {
		t.Fatalf("got %d candidates, want 2: %+v", len(got), got)
	}
	if got[0].Source != "imported_agents" || got[0].Category != "security" {
		t.Fatalf("first candidate = %+v", got[0])
	}
	if got[1].Source != "imported_agents" || got[1].Category != "reliability" {
		t.Fatalf("second candidate = %+v", got[1])
	}
	claude := ParseGuidelineRules("CLAUDE.md", "- Check rows.Err after every postgres query loop before returning.")
	if len(claude) != 1 || claude[0].Source != "imported_claude" || claude[0].Category != "database" {
		t.Fatalf("claude candidate = %+v", claude)
	}
	cursor := ParseGuidelineRules(".cursor/rules/testing.mdc", "- Always include negative boundary test cases for new endpoints.")
	if len(cursor) != 1 || cursor[0].Source != "imported_cursor" || cursor[0].Category != "testing" {
		t.Fatalf("cursor candidate = %+v", cursor)
	}
}

func TestShouldSuggestPauseThreshold(t *testing.T) {
	cases := []struct {
		total, fixed int
		want         bool
	}{
		{0, 0, false},
		{29, 0, false},
		{30, 0, true},
		{30, 2, true},
		{30, 3, false}, // exactly 10%
		{50, 4, true},  // 8%
		{50, 5, false}, // 10%
	}
	for _, tc := range cases {
		if got := ShouldSuggestPause(tc.total, tc.fixed); got != tc.want {
			t.Fatalf("ShouldSuggestPause(%d, %d) = %t, want %t", tc.total, tc.fixed, got, tc.want)
		}
	}
}
