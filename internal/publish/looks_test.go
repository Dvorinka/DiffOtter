package publish

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func lookOutput(id string) *policy.OutputPolicy {
	return &policy.OutputPolicy{Appearance: &policy.OutputAppearance{Look: id, HeroImageBaseURL: goldenHeroBase}}
}

var imageSrc = regexp.MustCompile(`(?:src|srcset)="([^"]+)"`)

// Every look, on every example, keeps the facts a reader must not miss and
// only asks for image files that exist.
func TestLooksKeepTheFacts(t *testing.T) {
	facts := map[string][]string{
		ExampleFindings: {"Needs attention: 1 error, 2 warnings", "TLS certificate verification is disabled", "Debugger statement", "Risk: "},
		ExampleClean:    {"No actionable findings in this review", "Risk: "},
		ExamplePartial:  {"Coverage incomplete", "assets/banner.png", "not a clean review"},
	}
	for _, look := range policy.BuiltInLooks() {
		for name, want := range facts {
			in, ok := ExampleInput(name)
			if !ok {
				t.Fatalf("no example %q", name)
			}
			in.Output = lookOutput(look.ID)
			body, comments := BuildReviewBody(in)
			for _, w := range want {
				if !strings.Contains(body, w) {
					t.Errorf("%s/%s lost %q\n%s", look.ID, name, w, body)
				}
			}
			for _, c := range comments {
				body += c.Body
			}
			images := imageSrc.FindAllStringSubmatch(body, -1)
			for _, m := range images {
				file := strings.TrimPrefix(m[1], goldenHeroBase+"/")
				if _, err := os.Stat(filepath.Join("..", "..", "assets", "review", file)); err != nil {
					t.Errorf("%s/%s asks for a missing image %s", look.ID, name, m[1])
				}
			}
			a := look.Appearance
			if pictures := *a.Artwork || *a.Charts || *a.Labels; pictures != (len(images) > 0) {
				t.Errorf("%s/%s: pictures=%t but %d images", look.ID, name, pictures, len(images))
			}
		}
	}
}

// Standard is the output an install gets without any setting.
func TestStandardLookIsTheDefaultOutput(t *testing.T) {
	for _, name := range []string{ExampleFindings, ExampleClean, ExamplePartial} {
		in, _ := ExampleInput(name)
		want, wantComments := BuildReviewBody(in)
		in.Output = lookOutput("standard")
		got, comments := BuildReviewBody(in)
		if got != want || len(comments) != len(wantComments) {
			t.Errorf("%s: standard differs from the default output", name)
		}
	}
}

func TestLookOptions(t *testing.T) {
	render := func(appearance string) (string, string) {
		in, _ := ExampleInput(ExampleFindings)
		in.Output = &policy.OutputPolicy{Appearance: &policy.OutputAppearance{HeroImageBaseURL: goldenHeroBase}}
		if err := json.Unmarshal([]byte(appearance), in.Output.Appearance); err != nil {
			t.Fatal(err)
		}
		body, comments := BuildReviewBody(in)
		return body, comments[0].Body
	}
	for _, tc := range []struct{ appearance, has, lacks string }{
		{`{"artwork":false}`, "/charts/score-", "review-hero"},
		{`{"charts":false}`, "review-hero", "/charts/"},
		{`{"scorecard":false}`, "**Coverage:** 3 of 3 files analyzed", "/charts/ring-"},
		{`{"changeMap":false}`, "## Findings", "## What changed"},
		{`{"findings":"short"}`, "- **◆ Error in security", "### "},
		{`{"findingsShown":1}`, "More findings (2)", "x-never"},
		{`{"note":"Ask in *#web* <b>"}`, `Ask in \*#web\* &lt;b&gt;`, "<b>"},
		{`{"labels":true}`, "label-severity-error.svg", "x-never"},
		{`{}`, "review-hero", "label-"},
	} {
		body, _ := render(tc.appearance)
		if !strings.Contains(body, tc.has) || strings.Contains(body, tc.lacks) {
			t.Errorf("%s: want %q and not %q\n%s", tc.appearance, tc.has, tc.lacks, body)
		}
	}
	if _, inline := render(`{"labels":true}`); !strings.HasPrefix(inline, "<img ") || !strings.Contains(inline, "label-area-security.svg") || !strings.Contains(inline, "label-fix-ready.svg") || !strings.Contains(inline, "**◆ Error in security:**") {
		t.Errorf("inline comment must add frames and keep its text\n%s", inline)
	}
}

type overrides map[store.ID]string

func (o overrides) GetPolicyOverride(_ context.Context, _, repositoryID store.ID) (*store.PolicyOverride, error) {
	if p, ok := o[repositoryID]; ok {
		return &store.PolicyOverride{Policy: json.RawMessage(p)}, nil
	}
	return nil, store.ErrNotFound
}

func TestStoredOutputPrefersTheClosestScope(t *testing.T) {
	repo := &store.Repository{ID: "r1", WorkspaceID: "w1"}
	base := lookOutput("otter")
	const repoLook, wsLook = `{"schemaVersion":1,"output":{"appearance":{"look":"plain"}}}`, `{"schemaVersion":1,"output":{"appearance":{"look":"charts"}}}`
	for name, tc := range map[string]struct {
		st   any
		want string
	}{
		"repository":              {overrides{"r1": repoLook, "": wsLook}, "plain"},
		"workspace":               {overrides{"": wsLook}, "charts"},
		"repository without look": {overrides{"r1": `{"schemaVersion":1,"profile":"quiet"}`, "": wsLook}, "charts"},
		"corrupt row":             {overrides{"r1": `{"nope":1}`, "": wsLook}, "charts"},
		"nothing stored":          {overrides{}, "otter"},
		"store without overrides": {struct{}{}, "otter"},
	} {
		if got := StoredOutput(context.Background(), tc.st, repo, base); got.Appearance.Look != tc.want {
			t.Errorf("%s: look %q, want %q", name, got.Appearance.Look, tc.want)
		}
	}
}
