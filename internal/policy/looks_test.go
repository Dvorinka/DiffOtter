package policy

import (
	"strings"
	"testing"
)

func TestBuiltInLooksAreCompleteAndValid(t *testing.T) {
	seen := map[string]bool{}
	for _, l := range BuiltInLooks() {
		a := l.Appearance
		if seen[l.ID] || l.Name == "" || l.About == "" || a.Look != l.ID {
			t.Errorf("look %+v is incomplete or repeated", l)
		}
		seen[l.ID] = true
		for name, p := range map[string]*bool{"artwork": a.Artwork, "charts": a.Charts, "scorecard": a.Scorecard, "labels": a.Labels, "codeContext": a.CodeContext, "applySuggestions": a.ApplySuggestions, "changeMap": a.ChangeMap, "agentView": a.AgentView} {
			if p == nil {
				t.Errorf("look %s leaves %s open", l.ID, name)
			}
		}
		if err := a.Validate(); err != nil {
			t.Errorf("look %s: %v", l.ID, err)
		}
		if a.HeroImageBaseURL != "" {
			t.Errorf("look %s must not choose an image address", l.ID)
		}
	}
}

func TestLookFillsOnlyWhatIsLeftOut(t *testing.T) {
	p, err := Parse([]byte(`{"schemaVersion":1,"output":{"appearance":{"look":"plain","agentView":true,"findingsShown":3}}}`))
	if err != nil {
		t.Fatal(err)
	}
	a := p.Output.Appearance
	if a.ShowCharts() || a.ShowArtwork() || a.ShowChangeMap() || !a.ShortFindings() {
		t.Errorf("the look was not applied: %+v", a.Resolved())
	}
	if !a.ShowAgentView() || a.VisibleFindings(5) != 3 {
		t.Errorf("an explicit setting lost against the look: %+v", a.Resolved())
	}
	// Without a look the defaults stay what they were.
	var none *OutputAppearance
	if !none.ShowCodeContext() || !none.ShowAgentView() || !none.ShowChangeMap() || none.ShowLabels() || none.ShowCharts() || none.ShortFindings() || none.VisibleFindings(5) != 5 {
		t.Error("defaults without a look changed")
	}
}

func TestAppearanceValidation(t *testing.T) {
	for body, want := range map[string]string{
		`{"look":"fancy"}`:                            "look",
		`{"findings":"tiny"}`:                         "findings",
		`{"findingsShown":21}`:                        "findingsShown",
		`{"findingsShown":-1}`:                        "findingsShown",
		`{"note":"two\nlines"}`:                       "one line",
		`{"note":"<script>x"}`:                        "markup",
		`{"note":"` + strings.Repeat("a", 201) + `"}`: "exceeds",
	} {
		_, err := Parse([]byte(`{"schemaVersion":1,"output":{"appearance":` + body + `}}`))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want %q", body, err, want)
		}
	}
}
