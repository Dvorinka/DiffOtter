package policy

import "strings"

// Look is one built-in review look: a named starting point for
// output.appearance. A look only changes presentation. The conclusion, risk,
// coverage gaps and checks are part of every look.
type Look struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	About      string           `json:"about"`
	Appearance OutputAppearance `json:"appearance"`
}

// Finding detail levels for output.appearance.findings.
const (
	FindingsFull  = "full"
	FindingsShort = "short"
)

func boolPtr(b bool) *bool { return &b }

// BuiltInLooks returns the shipped looks, plainest first. Every appearance is
// complete except for the image address, which only an operator can choose.
func BuiltInLooks() []Look {
	look := func(id, name, about string, artwork, charts, scorecard, labels, code, fixes, changes, agent bool, findings string, shown int) Look {
		return Look{ID: id, Name: name, About: about, Appearance: OutputAppearance{
			Look: id, Artwork: boolPtr(artwork), Charts: boolPtr(charts), Scorecard: boolPtr(scorecard), Labels: boolPtr(labels),
			CodeContext: boolPtr(code), ApplySuggestions: boolPtr(fixes), ChangeMap: boolPtr(changes), AgentView: boolPtr(agent),
			Findings: findings, FindingsShown: shown,
		}}
	}
	return []Look{
		//                                                                                           art    chart  score  label  code   fixes  map    agent
		look("plain", "Plain", "One line per finding. No pictures.", false, false, false, false, false, true, false, false, FindingsShort, 10),
		look("standard", "Standard", "Full findings with code, in text.", false, false, false, false, true, true, true, true, FindingsFull, 5),
		look("otter", "Otter", "Standard, with one picture that shows the result.", true, false, false, false, true, true, true, true, FindingsFull, 5),
		look("charts", "Charts", "Risk, coverage and scores as drawings.", false, true, true, false, true, true, true, true, FindingsFull, 5),
		look("everything", "Everything", "The picture, the charts and label frames.", true, true, true, true, true, true, true, true, FindingsFull, 5),
		look("agents", "For agents", "Short for people, full JSON for a coding agent.", false, false, false, false, false, true, false, true, FindingsShort, 3),
	}
}

// BuiltInLook returns one shipped look by its ID.
func BuiltInLook(id string) (Look, bool) {
	for _, l := range BuiltInLooks() {
		if l.ID == id {
			return l, true
		}
	}
	return Look{}, false
}

func lookIDs() string {
	ids := []string{}
	for _, l := range BuiltInLooks() {
		ids = append(ids, l.ID)
	}
	return strings.Join(ids, ", ")
}

// Resolved fills every field the policy left out from its look. Fields that
// were set explicitly always win, so a look can be changed in one place.
func (a *OutputAppearance) Resolved() OutputAppearance {
	if a == nil {
		return OutputAppearance{}
	}
	out := *a
	base, ok := BuiltInLook(a.Look)
	if !ok {
		return out
	}
	fill := func(dst **bool, src *bool) {
		if *dst == nil {
			*dst = src
		}
	}
	b := base.Appearance
	fill(&out.Artwork, b.Artwork)
	fill(&out.Charts, b.Charts)
	fill(&out.Scorecard, b.Scorecard)
	fill(&out.Labels, b.Labels)
	fill(&out.CodeContext, b.CodeContext)
	fill(&out.ApplySuggestions, b.ApplySuggestions)
	fill(&out.ChangeMap, b.ChangeMap)
	fill(&out.AgentView, b.AgentView)
	if out.Findings == "" {
		out.Findings = b.Findings
	}
	if out.FindingsShown == 0 {
		out.FindingsShown = b.FindingsShown
	}
	return out
}
