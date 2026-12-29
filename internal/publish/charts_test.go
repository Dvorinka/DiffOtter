package publish

import (
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/prereview"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

var chartDir = filepath.Join("..", "..", "assets", "review", "charts")

type chartTheme struct{ name, bg, fg, water, line, hatch string }

var chartThemes = []chartTheme{
	{"light", "#f8f6ef", "#171914", "#d9d7ca", "#b9b7a8", "#a9a69a"},
	{"dark", "#171914", "#fcfaf1", "#2c3027", "#5c6254", "#8b9380"},
}

const (
	chartAmber = "#ffb24e"
	chartInk   = "#171914"
	chartStone = "#747a6c" // readable on GitHub's white and near-black pages
	chartFont  = `font-family="-apple-system,BlinkMacSystemFont,Segoe UI,Noto Sans,Helvetica,Arial,sans-serif"`
)

// chartAssets draws every piece the renderer can name. This is the source of
// assets/review/charts; regenerate the files with UPDATE_GOLDEN=1.
func chartAssets(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, th := range chartThemes {
		otter := otterMark(t, th.name)
		for level := 0; level <= review.MergeRiskLevelCritical; level++ {
			files[fmt.Sprintf("risk-%d-%s.svg", level, th.name)] = riskPanel(th, otter, level)
		}
		for step := -1; step <= coverageStones; step++ {
			name := fmt.Sprintf("coverage-%d-%s.svg", step, th.name)
			if step < 0 {
				name = "coverage-unknown-" + th.name + ".svg"
			}
			files[name] = coveragePanel(th, step)
		}
	}
	for _, kind := range []string{"done", "gap", "error", "warning", "info"} {
		for cells := 1; cells <= chartCells; cells++ {
			files[fmt.Sprintf("current-%s-%d.svg", kind, cells)] = currentSegment(kind, cells)
		}
	}
	for _, kind := range []string{"error", "warning", "info", "pass", "gap"} {
		files["mark-"+kind+".svg"] = svgFile(40, 40, "Mark, "+kind, patchBox(kind, 2, 2, 36, 36, 9)+shapeAt(kind, 20, 20, 9))
	}
	for i, severity := range []string{"error", "warning", "info"} {
		files["label-severity-"+severity+".svg"] = labelFrame("severity", severity, []string{chartAmber, chartAmber, chartIvory}[i],
			[]string{"M7 0L14 7L7 14L0 7Z", "M7 1L14 13H0Z", "M7 2A5 5 0 1 1 7 12A5 5 0 1 1 7 2Z"}[i])
	}
	files["label-fix-ready.svg"] = labelFrame("fix", "ready", chartIvory, "M1 7L3 5L6 8L12 2L14 4L6 12Z")
	for _, conf := range labelConfidences {
		files["label-confidence-"+conf+".svg"] = labelFrame("confidence", conf, chartIvory, "")
	}
	for area := range labelAreas {
		files["label-area-"+area+".svg"] = labelFrame("area", area, chartIvory, "")
	}
	for n := 0; n <= 100; n++ {
		files[fmt.Sprintf("ring-%d.svg", n)] = percentRing(n)
	}
	for score := 0; score <= maxScoreDial; score++ {
		files[fmt.Sprintf("score-%d.svg", score)] = scoreDial(score)
	}
	files["count-none.svg"] = svgFile(128, 128, "0", coin(chartInk, chartEdge)+coinText(chartIvory, 80, 50, "0"))
	for rank := range 3 {
		kind := chartKind(rank)
		fill, edge, ink := chartAmber, "#8a5a12", chartInk
		if kind == "info" {
			fill, edge, ink = chartStone, chartStone, "#ffffff"
		}
		for n := 1; n <= maxCountCoin+1; n++ {
			name, label := strconv.Itoa(n), strconv.Itoa(n)
			if n > maxCountCoin {
				name, label = "more", fmt.Sprintf("%d+", maxCountCoin)
			}
			files["count-"+kind+"-"+name+".svg"] = svgFile(128, 128, label+" "+kind, coin(fill, edge)+coinText(ink, 72, 46, label)+shapeAt(kind, 64, 95, 10))
		}
	}
	return files
}

const (
	chartIvory = "#fcfaf1"
	chartEdge  = "#4a4f42"
)

// Round charts bring their own disc, so one file reads on both themes.
func coin(fill, edge string) string {
	return fmt.Sprintf("<circle cx=\"64\" cy=\"64\" r=\"62\" fill=\"%s\" stroke=\"%s\" stroke-width=\"2\"/>\n", fill, edge)
}

func coinText(fill string, y, size int, text string) string {
	return fmt.Sprintf("<text x=\"64\" y=\"%d\" %s font-size=\"%d\" font-weight=\"700\" text-anchor=\"middle\" fill=\"%s\">%s</text>\n", y, chartFont, size, fill, text)
}

// percentRing fills with river water as the ring closes.
func percentRing(n int) string {
	var b strings.Builder
	b.WriteString("<defs><clipPath id=\"c\"><circle cx=\"64\" cy=\"64\" r=\"44\"/></clipPath></defs>\n" + coin(chartInk, chartEdge))
	if n > 0 {
		y := 108 - 88*n/100
		fmt.Fprintf(&b, "<path clip-path=\"url(#c)\" d=\"M16 %d q12 -7 24 0 t24 0 t24 0 t24 0 V112 H16 Z\" fill=\"%s\"/>\n", y, chartEdge)
	}
	fmt.Fprintf(&b, "<circle cx=\"64\" cy=\"64\" r=\"52\" fill=\"none\" stroke=\"%s\" stroke-width=\"9\"/>\n", "#2c3027")
	if n > 0 {
		fmt.Fprintf(&b, "<circle cx=\"64\" cy=\"64\" r=\"52\" fill=\"none\" stroke=\"%s\" stroke-width=\"9\" pathLength=\"100\" stroke-dasharray=\"%d 100\" transform=\"rotate(-90 64 64)\"/>\n", chartIvory, n)
	}
	fmt.Fprintf(&b, "<text x=\"64\" y=\"75\" %s font-size=\"32\" font-weight=\"700\" text-anchor=\"middle\" fill=\"%s\">%d<tspan font-size=\"18\">%%</tspan></text>\n", chartFont, chartIvory, n)
	return svgFile(128, 128, strconv.Itoa(n)+"%", b.String())
}

// scoreDial lights one of five arcs per merge-risk level around the score.
func scoreDial(score int) string {
	level := prereview.LevelForScore(score)
	lit := chartIvory
	if level >= review.MergeRiskLevelModerate {
		lit = chartAmber
	}
	var b strings.Builder
	b.WriteString(coin(chartInk, chartEdge))
	for i := range review.MergeRiskLevelCritical {
		color := "#2c3027"
		if i < level {
			color = lit
		}
		fmt.Fprintf(&b, "<circle cx=\"64\" cy=\"64\" r=\"52\" fill=\"none\" stroke=\"%s\" stroke-width=\"9\" pathLength=\"100\" stroke-dasharray=\"17 83\" transform=\"rotate(%d 64 64)\"/>\n", color, -85+i*72)
	}
	b.WriteString(coinText(chartIvory, 78, 42, strconv.Itoa(score)))
	return svgFile(128, 128, fmt.Sprintf("Risk score %d", score), b.String())
}

func svgFile(w, h int, title, body string) string {
	return fmt.Sprintf("<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 %d %d\" width=\"%d\" height=\"%d\" role=\"img\"><title>%s</title>\n%s</svg>\n", w, h, w, h, title, body)
}

// otterMark reuses the approved mark, so the charts can never drift from it.
func otterMark(t *testing.T, theme string) string {
	t.Helper()
	name := map[string]string{"light": "diffotter-mark.svg", "dark": "diffotter-mark-dark.svg"}[theme]
	raw, err := os.ReadFile(filepath.Join("..", "..", "assets", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(regexp.MustCompile(`<path[^>]*/>`).FindAllString(string(raw), -1), "")
}

// riskPanel is a river gauge: the water, the otter and the marker rise with the
// merge-risk level.
func riskPanel(th chartTheme, otter string, level int) string {
	const base, step = 94, 10
	y := base - level*step
	headline, detail := review.MergeRiskLevelName(level), fmt.Sprintf("Level %d of 5", level)
	if level == 0 {
		headline, detail = "Not assessed", "Review incomplete"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<defs><clipPath id=\"s\"><rect x=\"12\" y=\"12\" width=\"132\" height=\"84\" rx=\"9\"/></clipPath>%s</defs>\n", hatchDef(th.hatch))
	fmt.Fprintf(&b, "<rect width=\"360\" height=\"108\" rx=\"12\" fill=\"%s\"/>\n", th.bg)
	b.WriteString("<g clip-path=\"url(#s)\">")
	if level == 0 {
		b.WriteString("<rect x=\"12\" y=\"12\" width=\"132\" height=\"84\" fill=\"url(#h)\"/>")
	} else {
		wave := fmt.Sprintf("M8 %d q11 -6 22 0 t22 0 t22 0 t22 0 t22 0 t22 0 t22 0", y)
		// The otter rides the surface, its lower part under the water line.
		fmt.Fprintf(&b, "<g transform=\"translate(38 %d) scale(.36)\">%s</g>", y-36, otter)
		fmt.Fprintf(&b, "<path d=\"%s V100 H8 Z\" fill=\"%s\"/>", wave, th.water)
		fmt.Fprintf(&b, "<path d=\"%s\" fill=\"none\" stroke=\"%s\" stroke-width=\"2.2\" stroke-linecap=\"round\"/>", wave, th.fg)
		for deep := y + 13; deep < 96; deep += 13 {
			fmt.Fprintf(&b, "<path d=\"M8 %d q11 -5 22 0 t22 0 t22 0 t22 0 t22 0 t22 0 t22 0\" fill=\"none\" stroke=\"%s\" stroke-width=\"1.2\"/>", deep, th.line)
		}
	}
	b.WriteString("</g>\n")
	fmt.Fprintf(&b, "<rect x=\"12\" y=\"12\" width=\"132\" height=\"84\" rx=\"9\" fill=\"none\" stroke=\"%s\"/>\n", th.line)
	for i := 1; i <= 5; i++ {
		tick := base - i*step
		if i == level {
			fill := th.fg
			if level >= review.MergeRiskLevelModerate {
				fill = chartAmber
			}
			fmt.Fprintf(&b, "<path d=\"M150 %d l9 -6 h9 v12 h-9 z\" fill=\"%s\" stroke=\"%s\" stroke-width=\"1\"/>", tick, fill, th.fg)
			continue
		}
		fmt.Fprintf(&b, "<path d=\"M150 %d h9\" stroke=\"%s\" stroke-width=\"2\" stroke-linecap=\"round\"/>", tick, th.line)
	}
	b.WriteString("\n" + panelText(th, 186, "Merge risk", headline, detail))
	return svgFile(360, 108, "Merge risk: "+headline, b.String())
}

// coveragePanel sets ten river stones: solid stones were analyzed, hatched
// ones were not.
func coveragePanel(th chartTheme, step int) string {
	headline := "Partial"
	switch step {
	case -1:
		headline = "Unavailable"
	case 0:
		headline = "Nothing analyzed"
	case coverageStones:
		headline = "Every file analyzed"
	}
	stones := []string{
		"M1 19C0 9 7 1 15 1C24 1 30 9 29 18C28 24 22 26 15 26C7 26 2 25 1 19Z",
		"M1 17C1 7 8 2 17 2C25 3 30 10 29 18C27 25 21 26 14 26C6 26 2 23 1 17Z",
		"M2 20C0 12 6 5 14 5C23 4 29 11 29 19C28 25 22 26 15 26C8 26 3 25 2 20Z",
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<defs>%s</defs>\n<rect width=\"360\" height=\"108\" rx=\"12\" fill=\"%s\"/>\n", hatchDef(th.hatch), th.bg)
	b.WriteString(panelText(th, 16, "Coverage", headline, ""))
	fmt.Fprintf(&b, "<path d=\"M12 95 q14 -6 28 0 t28 0 t28 0 t28 0 t28 0 t28 0 t28 0 t28 0 t28 0 t28 0 t28 0 t28 0\" fill=\"none\" stroke=\"%s\" stroke-width=\"1.6\" stroke-linecap=\"round\"/>\n", th.line)
	for i := range coverageStones {
		paint := fmt.Sprintf(`fill="%s"`, th.fg)
		if i >= step {
			fill := "url(#h)"
			if step < 0 { // unknown is not the same claim as "not analyzed"
				fill = "none"
			}
			paint = fmt.Sprintf(`fill="%s" stroke="%s" stroke-width="1.8" stroke-dasharray="4 2.5"`, fill, th.fg)
		}
		fmt.Fprintf(&b, "<path transform=\"translate(%d 65)\" d=\"%s\" %s/>\n", 16+i*33, stones[i%len(stones)], paint)
	}
	return svgFile(360, 108, "Coverage: "+headline, b.String())
}

func panelText(th chartTheme, x int, label, headline, detail string) string {
	out := fmt.Sprintf("<g %s fill=\"%s\"><text x=\"%d\" y=\"30\" font-size=\"13\">%s</text><text x=\"%d\" y=\"55\" font-size=\"23\" font-weight=\"600\">%s</text>", chartFont, th.fg, x, label, x, headline)
	if detail != "" {
		out += fmt.Sprintf("<text x=\"%d\" y=\"79\" font-size=\"13\">%s</text>", x, detail)
	}
	return out + "</g>\n"
}

func hatchDef(color string) string {
	return fmt.Sprintf("<pattern id=\"h\" width=\"7\" height=\"7\" patternUnits=\"userSpaceOnUse\" patternTransform=\"rotate(45)\"><path d=\"M0 0V7\" stroke=\"%s\" stroke-width=\"3.4\"/></pattern>", color)
}

// currentSegment is one piece of the ribbon. Its colors work on both GitHub
// themes, so one file serves light and dark.
func currentSegment(kind string, cells int) string {
	w := cells * chartCellWidth
	return svgFile(w, 22, "Change segment, "+kind, patchBox(kind, 1, 1, w-4, 20, 6)+shapeAt(kind, (w-2)/2, 11, 5))
}

func patchBox(kind string, x, y, w, h, r int) string {
	fill, stroke, defs := chartStone, chartStone, ""
	switch kind {
	case "error", "warning":
		fill, stroke = chartAmber, "#8a5a12"
	case "gap":
		fill, defs = "url(#h)", "<defs>"+hatchDef(chartStone)+"</defs>"
	}
	return fmt.Sprintf("%s<rect x=\"%d\" y=\"%d\" width=\"%d\" height=\"%d\" rx=\"%d\" fill=\"%s\" stroke=\"%s\"/>\n", defs, x, y, w, h, r, fill, stroke)
}

func shapeAt(kind string, x, y, r int) string {
	switch kind {
	case "error":
		return fmt.Sprintf("<path d=\"M%d %dL%d %dL%d %dL%d %dZ\" fill=\"%s\"/>\n", x, y-r-1, x+r+1, y, x, y+r+1, x-r-1, y, chartInk)
	case "warning":
		return fmt.Sprintf("<path d=\"M%d %dL%d %dL%d %dZ\" fill=\"none\" stroke=\"%s\" stroke-width=\"%d\" stroke-linejoin=\"round\"/>\n", x, y-r, x+r+1, y+r-1, x-r-1, y+r-1, chartInk, max(2, r/3))
	case "pass":
		return fmt.Sprintf("<path d=\"M%d %dl6 6L%d %d\" fill=\"none\" stroke=\"#ffffff\" stroke-width=\"4\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/>\n", x-r, y+1, x+r, y-r+1)
	case "info":
		return fmt.Sprintf("<circle cx=\"%d\" cy=\"%d\" r=\"%d\" fill=\"#ffffff\"/>\n", x, y, max(3, r-3))
	}
	return ""
}

// labelFrame draws a name on ink next to its value. Amber stays "a person is
// needed": errors and warnings only. textLength locks the width, so the frame
// fits whatever system font the reader has.
func labelFrame(name, value, fill, shape string) string {
	words := strings.ReplaceAll(value, "-", " ")
	left, icon := labelText(name)+16, 0
	if shape != "" {
		icon = 18
	}
	total := labelWidth(name, value, shape != "")
	text := func(x int, color string, weight int, s string) string {
		return fmt.Sprintf("<text x=\"%d\" y=\"16\" font-family=\"-apple-system,BlinkMacSystemFont,Segoe UI,Noto Sans,Helvetica,Arial,sans-serif\" font-size=\"12\" font-weight=\"%d\" fill=\"%s\" textLength=\"%d\" lengthAdjust=\"spacingAndGlyphs\">%s</text>\n", x, weight, color, labelText(s), s)
	}
	body := fmt.Sprintf("<rect x=\".5\" y=\".5\" width=\"%d\" height=\"23\" rx=\"5.5\" fill=\"%s\" stroke=\"#7c8073\"/>\n", total-1, fill) +
		fmt.Sprintf("<path d=\"M6 .5H%dV23.5H6A5.5 5.5 0 0 1 .5 18V6A5.5 5.5 0 0 1 6 .5Z\" fill=\"%s\" stroke=\"#7c8073\"/>\n", left, chartInk) +
		text(8, chartIvory, 500, name)
	if shape != "" {
		body += fmt.Sprintf("<path transform=\"translate(%d 5)\" d=\"%s\" fill=\"%s\"/>\n", left+8, shape, chartInk)
	}
	return svgFile(total, 24, name+": "+words, body+text(left+8+icon, chartInk, 650, words))
}

func TestChartAssetsMatchRenderer(t *testing.T) {
	want := chartAssets(t)
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(chartDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, svg := range want {
		checkGoldenFile(t, filepath.Join(chartDir, name), []byte(svg), os.Getenv("UPDATE_GOLDEN") == "1")
		dec := xml.NewDecoder(strings.NewReader(svg))
		for {
			if _, err := dec.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s is not valid XML: %v", name, err)
			}
		}
		for _, bad := range []string{"<script", "<foreignObject", "href=", "@import", "url(http", "<image"} {
			if strings.Contains(svg, bad) {
				t.Errorf("%s contains %q", name, bad)
			}
		}
		if len(svg) > 6*1024 {
			t.Errorf("%s is %d bytes, want at most 6 KiB", name, len(svg))
		}
	}
	entries, err := os.ReadDir(chartDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(want) {
		t.Errorf("charts folder holds %d files, the renderer uses %d", len(entries), len(want))
	}
}

func chartInput(in ReviewBodyInput) ReviewBodyInput {
	in.Output = &policy.OutputPolicy{Appearance: &policy.OutputAppearance{HeroImageBaseURL: goldenHeroBase}}
	return in
}

var chartURLRe = regexp.MustCompile(regexp.QuoteMeta(goldenHeroBase) + `/([^"]*)"`)

func TestChartsOnlyNameShippedAssets(t *testing.T) {
	unknown, stale := cleanInput(t), testInput(t)
	unknown.Run.Coverage = nil
	stale.Snapshot.Complete = false
	inputs := []ReviewBodyInput{unknown, stale}
	for _, sc := range goldenScenarios(t) {
		inputs = append(inputs, sc.in)
	}
	for _, in := range inputs {
		body, _ := BuildReviewBody(chartInput(in))
		names := chartURLRe.FindAllStringSubmatch(body, -1)
		if strings.Count(body, "/charts/") < 4 {
			t.Errorf("charts missing\n%s", body)
		}
		for _, m := range names {
			if _, err := os.Stat(filepath.Join(chartDir, "..", m[1])); err != nil {
				t.Errorf("review names an asset that is not shipped: %s", m[1])
			}
		}
		if len(names) != strings.Count(body, goldenHeroBase) {
			t.Errorf("unexpected use of the asset URL\n%s", body)
		}
	}
}

func TestChartsMatchReviewState(t *testing.T) {
	unknown, stale, almost := cleanInput(t), testInput(t), cleanInput(t)
	unknown.Run.Coverage = nil
	stale.Snapshot.Complete = false
	almost.Run.Coverage = &review.Coverage{FilesSeen: 1000, FilesAnalyzed: 999}
	for name, tc := range map[string]struct {
		in   ReviewBodyInput
		want []string
		bad  string
	}{
		"clean":       {cleanInput(t), []string{"risk-1-", "coverage-10-", `alt="2 of 2 files analyzed"`}, "current-error"},
		"unknown":     {unknown, []string{"coverage-unknown-", "current-gap-"}, "current-done-"},
		"almost":      {almost, []string{"coverage-9-"}, "coverage-10-"},
		"incomplete":  {stale, []string{"risk-0-", `alt="Merge risk not assessed"`, "current-gap-", "coverage not confirmed"}, "current-done-"},
		"partial":     {partialInput(t), []string{"risk-2-", "coverage-5-", "current-gap-", "2 files not analyzed"}, "coverage-10-"},
		"checks":      {largeInput(t), []string{`mark-pass.svg" alt="" width="16"> **Pass:**`, `mark-error.svg" alt="◆" width="16"> **Error:** Linked issue`, `mark-gap.svg" alt="" width="16"> **Skipped:**`}, "- **◆ Error:**"},
		"open errors": {fixableInput(t), []string{"risk-5-", "mark-error.svg\" alt=\"◆\"", "current-error-", `title="Runtime and core: 2 lines changed, 1 error, 1 warning"`, `<a href="https://github.com/octo/example/blob/` + testHeadSHA + `/internal/webhook/client.go#L16"><img`}, "current-gap-"},
	} {
		body, _ := BuildReviewBody(chartInput(tc.in))
		for _, want := range tc.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q\n%s", name, want, body)
			}
		}
		if strings.Contains(body, tc.bad) {
			t.Errorf("%s: must not contain %q", name, tc.bad)
		}
		if human, _, _ := strings.Cut(body, "<summary>Agent view"); strings.ContainsAny(human, "█░■□") {
			t.Errorf("%s: text bar repeated next to its chart", name)
		}
	}
}

func TestScorecardStatesStoredNumbers(t *testing.T) {
	charts := chartSet{base: "https://x/"}
	card := func(s scoreFacts) string { return charts.scorecard(s) }
	for name, tc := range map[string]struct {
		facts scoreFacts
		want  []string
		bad   []string
	}{
		"empty":               {scoreFacts{}, []string{"| Open findings |\n| :-: |", "count-none.svg", "none in analyzed files"}, []string{"Coverage", "Risk", "Checks", "fixes"}},
		"counts":              {scoreFacts{open: severityCounts{10, 11, 1}, fixes: 2}, []string{"count-error-10.svg", `count-warning-more.svg" alt="11"`, "count-info-1.svg", "10 errors, 11 warnings, 1 info finding", "ring-9.svg", "2 of 22 findings"}, nil},
		"almost covered":      {scoreFacts{cov: &review.Coverage{FilesSeen: 1000, FilesAnalyzed: 999}}, []string{`ring-99.svg" alt="99%"`, "999 of 1000 files"}, []string{"ring-100"}},
		"skipped but counted": {scoreFacts{cov: &review.Coverage{FilesSeen: 2, FilesAnalyzed: 2}}, []string{"ring-99.svg", "2 of 2 files"}, []string{"ring-100"}},
		"covered":             {scoreFacts{cov: &review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, coverageFull: true}, []string{"ring-100.svg", "1 of 1 file |", "none open"}, nil},
		"risk":                {scoreFacts{risk: &review.MergeRisk{Level: 4, LevelName: "High", Score: 8}}, []string{`score-8.svg" alt="8"`, "High, level 4 of 5"}, nil},
		"risk that disagrees": {scoreFacts{risk: &review.MergeRisk{Level: 1, LevelName: "Minimal", Score: 12}}, []string{"**12**"}, []string{"score-12.svg"}},
		"risk off the dial":   {scoreFacts{risk: &review.MergeRisk{Level: 5, LevelName: "Critical", Score: 32}}, []string{"**32**"}, []string{"score-32.svg"}},
		"checks":              {scoreFacts{checks: []review.PreMergeCheckResult{{Status: "pass"}, {Status: "error"}, {Status: "skipped"}}}, []string{"ring-33.svg", "1 of 3"}, nil},
	} {
		got := card(tc.facts)
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: missing %q\n%s", name, want, got)
			}
		}
		for _, bad := range tc.bad {
			if strings.Contains(got, bad) {
				t.Errorf("%s: must not contain %q\n%s", name, bad, got)
			}
		}
		lines := strings.Split(got, "\n")
		for _, line := range lines {
			if len(lines) != 4 || strings.Count(line, "|") != strings.Count(lines[0], "|") {
				t.Errorf("%s: uneven table\n%s", name, got)
			}
		}
	}
}

func TestIncompleteRunShowsNoFindingCounts(t *testing.T) {
	in := testInput(t)
	in.Run.State = review.StateIncomplete
	for _, in := range []ReviewBodyInput{in, chartInput(in)} {
		body, _ := BuildReviewBody(in)
		for _, bad := range []string{"Open findings", "2 findings", "1 error", "mark-", "count-", "ring-", "score-", "current-error", "current-done", "◆"} {
			if strings.Contains(body, bad) {
				t.Errorf("incomplete run shows %q\n%s", bad, body)
			}
		}
	}
}

func TestChartsEscapeAndStayOffWithoutAssets(t *testing.T) {
	in := fixableInput(t)
	text, comments := BuildReviewBody(in)
	off := false
	for name, out := range map[string]*policy.OutputPolicy{
		"no base URL":     {Appearance: &policy.OutputAppearance{}},
		"unsafe base URL": {Appearance: &policy.OutputAppearance{HeroImageBaseURL: "javascript:alert(1)"}},
	} {
		in.Output = out
		if body, _ := BuildReviewBody(in); body != text {
			t.Errorf("%s: body differs from the text review", name)
		}
	}
	in.Output = &policy.OutputPolicy{Appearance: &policy.OutputAppearance{HeroImageBaseURL: goldenHeroBase, Charts: &off}}
	body, _ := BuildReviewBody(in)
	if _, rest, _ := strings.Cut(body, "</picture>\n\n"); rest != text {
		t.Errorf("charts=false must leave only the hero above the text review")
	}
	if _, chartComments := BuildReviewBody(chartInput(in)); len(chartComments) != len(comments) || chartComments[0] != comments[0] {
		t.Errorf("charts changed the inline comments")
	}

	layer := review.ChangeLayer{Title: `"><script>`, Added: 1, Files: []review.ChangeLayerFile{{Path: "a"}}}
	got := chartSet{base: "https://x/"}.current([]review.ChangeLayer{layer}, make([]severityCounts, 1), []int{0}, []string{`https://x/"y`}, true)
	if strings.Contains(got, "<script") || strings.Contains(got, `/"y`) {
		t.Errorf("chart attributes are not escaped: %s", got)
	}
}

func TestSplitCellsKeepsSmallAreas(t *testing.T) {
	for _, tc := range []struct {
		weights []int
		want    string
	}{
		{[]int{1, 1}, "[6 6]"}, {[]int{0, 0, 0}, "[1 1 1]"}, {[]int{10000, 1, 0}, "[10 1 1]"}, {[]int{5}, "[12]"}, {[]int{1, 2, 1}, "[3 6 3]"},
	} {
		if got := fmt.Sprint(splitCells(tc.weights, chartCells)); got != tc.want {
			t.Errorf("splitCells(%v) = %s, want %s", tc.weights, got, tc.want)
		}
	}
	links := worstLinks([]review.ChangeLayer{{Files: []review.ChangeLayerFile{{Path: "a"}}}}, []rankedFinding{{f: &store.Finding{Disposition: store.DispositionAccepted}, path: "a"}}, nil, nil)
	if links[0] != "" {
		t.Errorf("decided finding was linked: %q", links[0])
	}
}
