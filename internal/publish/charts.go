package publish

import (
	"fmt"
	"html"
	"sort"
	"strconv"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/prereview"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// Charts are drawn from a fixed set of static pieces under assets/review/charts.
// The renderer only picks a piece by a small number (risk level, tenths
// covered, segment width), so a URL never carries repository or PR data.
const (
	chartCells     = 12 // widest "current" ribbon, in cells
	chartCellWidth = 25
	coverageStones = 10
	maxScoreDial   = 31 // highest score a complete run can reach
	maxCountCoin   = 10
	scoreImageSize = 64
)

// chartSet renders charts from one asset directory. The zero value is off and
// every method then returns the text form or nothing.
type chartSet struct{ base string }

func chartsFromOutput(out *policy.OutputPolicy) chartSet {
	if out == nil || !out.Appearance.ShowCharts() {
		return chartSet{}
	}
	base := out.Appearance.SafeBaseURL()
	if base == "" {
		return chartSet{}
	}
	return chartSet{base: html.EscapeString(base) + "/charts/"}
}

func (c chartSet) on() bool { return c.base != "" }

func (c chartSet) themed(name, alt string, width int) string {
	return fmt.Sprintf("<picture>\n<source media=\"(prefers-color-scheme: dark)\" srcset=\"%s%s-dark.svg\">\n<img src=\"%s%s-light.svg\" alt=\"%s\" width=\"%d\">\n</picture>",
		c.base, name, c.base, name, html.EscapeString(alt), width)
}

// panels shows merge risk and coverage side by side; narrow screens stack them.
func (c chartSet) panels(complete bool, risk *review.MergeRisk, cov *review.Coverage, full bool) string {
	if !c.on() {
		return ""
	}
	var out []string
	switch {
	case !complete:
		out = append(out, c.themed("risk-0", "Merge risk not assessed", 320))
	case risk != nil && review.MergeRiskLevelName(risk.Level) != "":
		out = append(out, c.themed("risk-"+strconv.Itoa(risk.Level), fmt.Sprintf("Merge risk level %d of 5, %s", risk.Level, review.MergeRiskLevelName(risk.Level)), 320))
	}
	if cov == nil {
		out = append(out, c.themed("coverage-unknown", "Coverage unavailable", 320))
	} else {
		out = append(out, c.themed("coverage-"+strconv.Itoa(coverageStep(cov, full)), fmt.Sprintf("%d of %d files analyzed", cov.FilesAnalyzed, cov.FilesSeen), 320))
	}
	return strings.Join(out, "\n")
}

// coverageStep is the number of solid stones. All stones are solid only when
// coverage is full by the same rule the review text uses.
func coverageStep(cov *review.Coverage, full bool) int {
	switch {
	case full:
		return coverageStones
	case cov.FilesAnalyzed <= 0 || cov.FilesSeen <= 0:
		return 0
	default:
		return min(max(cov.FilesAnalyzed*coverageStones/cov.FilesSeen, 1), coverageStones-1)
	}
}

// severityMark is the shape in a finding heading: an image with charts on,
// whose alternative text is the plain shape used otherwise.
func (c chartSet) severityMark(s review.Severity) string {
	if !c.on() {
		return severityShape(s)
	}
	return c.mark(chartKind(severityRank(s)), severityShape(s), 20)
}

func (c chartSet) mark(kind, alt string, width int) string {
	return fmt.Sprintf(`<img src="%smark-%s.svg" alt="%s" width="%d">`, c.base, kind, alt, width)
}

// openShapes is the table cell for open findings by severity.
func (c chartSet) openShapes(counts severityCounts) string {
	var parts []string
	for i, sev := range []review.Severity{review.SeverityError, review.SeverityWarning, review.SeverityInfo} {
		if counts[i] == 0 {
			continue
		}
		shape := severityShape(sev)
		if c.on() {
			shape = c.mark(chartKind(i), shape, 16)
		}
		parts = append(parts, fmt.Sprintf("%s\u00a0%d", shape, counts[i]))
	}
	return strings.Join(parts, " ")
}

// checkLabel leads a pre-merge check with its status word. Hatching marks a
// check that was not evaluated.
func (c chartSet) checkLabel(status, word string) string {
	kinds := map[string]string{
		review.PreMergeCheckStatusError: "error", review.PreMergeCheckStatusWarning: "warning", review.PreMergeCheckStatusPass: "pass",
		review.PreMergeCheckStatusUnknown: "gap", review.PreMergeCheckStatusSkipped: "gap",
	}
	shape := map[string]string{"error": "◆", "warning": "▲"}[kinds[status]]
	if c.on() && kinds[status] != "" {
		return c.mark(kinds[status], shape, 16) + " **" + word + ":**"
	}
	return "**" + strings.TrimSpace(shape+" "+word) + ":**"
}

func chartKind(rank int) string { return []string{"error", "warning", "info"}[rank] }

// current draws the change as one ribbon: a segment per area, sized by lines
// changed. A segment shows the worst open finding, or hatching when files were
// not analyzed, and links to that finding. Without confirmed coverage no
// segment is drawn as analyzed.
func (c chartSet) current(layers []review.ChangeLayer, open []severityCounts, gaps []int, links []string, confirmed bool) string {
	if !c.on() || len(layers) == 0 || len(layers) > chartCells {
		return ""
	}
	lines := make([]int, len(layers))
	for i, layer := range layers {
		lines[i] = layer.Added + layer.Deleted
	}
	var b strings.Builder
	for i, cells := range splitCells(lines, chartCells) {
		kind := "done"
		if gaps[i] > 0 || !confirmed {
			kind = "gap"
		}
		label := fmt.Sprintf("%s: %s changed", layers[i].Title, countWord(lines[i], "line"))
		if words := open[i].words(); words != "" {
			label += ", " + words
			for rank := len(open[i]) - 1; rank >= 0; rank-- {
				if open[i][rank] > 0 {
					kind = chartKind(rank)
				}
			}
		}
		if gaps[i] > 0 {
			label += fmt.Sprintf(", %s not analyzed", countWord(gaps[i], "file"))
		} else if !confirmed {
			label += ", coverage not confirmed"
		}
		label = html.EscapeString(review.CleanText(label))
		img := fmt.Sprintf(`<img src="%scurrent-%s-%d.svg" alt="%s" title="%s" width="%d">`, c.base, kind, cells, label, label, cells*chartCellWidth)
		if links[i] != "" {
			img = `<a href="` + html.EscapeString(links[i]) + `">` + img + `</a>`
		}
		b.WriteString(img)
	}
	return b.String()
}

// splitCells shares total cells by weight. Every entry gets at least one, so a
// small area never disappears. Callers pass at most total entries.
func splitCells(weights []int, total int) []int {
	sum := 0
	for _, w := range weights {
		sum += w
	}
	spare := total - len(weights)
	cells, order := make([]int, len(weights)), make([]int, len(weights))
	used := 0
	for i, w := range weights {
		cells[i], order[i] = 1, i
		if sum > 0 {
			cells[i] += spare * w / sum
		}
		used += cells[i]
	}
	if sum == 0 {
		return cells
	}
	sort.SliceStable(order, func(a, b int) bool { return spare*weights[order[a]]%sum > spare*weights[order[b]]%sum })
	for _, i := range order[:total-used] {
		cells[i]++
	}
	return cells
}

// worstLinks finds, per area, a link to its worst open finding. active is
// already worst-first.
func worstLinks(layers []review.ChangeLayer, active []rankedFinding, repo *store.Repository, snap *store.Snapshot) []string {
	area := map[string]int{}
	for i, layer := range layers {
		for _, f := range layer.Files {
			area[f.Path] = i
		}
	}
	links := make([]string, len(layers))
	for _, a := range active {
		if i, ok := area[a.path]; ok && links[i] == "" && isOpen(a.f) {
			links[i] = sourceLink(repo, snap, a.f.Evidence[0])
		}
	}
	return links
}

// scoreFacts are the stored numbers behind the scorecard.
type scoreFacts struct {
	risk         *review.MergeRisk
	cov          *review.Coverage
	coverageFull bool
	open         severityCounts
	checks       []review.PreMergeCheckResult
	fixes        int // open findings with an exact line fix
}

// scorecard is a table of round number charts. The header names each number
// and the last row spells it out, so the images add no fact of their own.
func (c chartSet) scorecard(s scoreFacts) string {
	if !c.on() {
		return ""
	}
	var names, images, facts []string
	add := func(name, image, fact string) {
		names, images, facts = append(names, name), append(images, image), append(facts, fact)
	}
	image := func(file, alt string) string {
		return fmt.Sprintf(`<img src="%s%s.svg" alt="%s" width="%d">`, c.base, file, alt, scoreImageSize)
	}
	ring := func(n int) string {
		return image("ring-"+strconv.Itoa(n), strconv.Itoa(n)+"%")
	}

	openTotal := s.open[0] + s.open[1] + s.open[2]
	coins, words := []string{}, s.open.words()
	for rank, n := range s.open {
		if n == 0 {
			continue
		}
		file := "count-" + chartKind(rank) + "-" + strconv.Itoa(n)
		if n > maxCountCoin {
			file = "count-" + chartKind(rank) + "-more"
		}
		coins = append(coins, image(file, strconv.Itoa(n)))
	}
	if len(coins) == 0 {
		coins, words = []string{image("count-none", "0")}, "none open"
		if !s.coverageFull {
			words = "none in analyzed files"
		}
	}
	add("Open findings", strings.Join(coins, " "), words)
	if s.risk != nil {
		score := strconv.Itoa(s.risk.Score)
		dial := "**" + score + "**"
		// The dial lights the level that belongs to the score. A stored pair
		// that disagrees is shown as plain text instead of a wrong dial.
		if s.risk.Score >= 0 && s.risk.Score <= maxScoreDial && prereview.LevelForScore(s.risk.Score) == s.risk.Level {
			dial = image("score-"+score, score)
		}
		add("Risk score", dial, fmt.Sprintf("%s, level %d of 5", escapeMarkdownText(s.risk.LevelName), s.risk.Level))
	}
	if s.cov != nil && s.cov.FilesSeen > 0 {
		n := percent(s.cov.FilesAnalyzed, s.cov.FilesSeen)
		if !s.coverageFull {
			n = min(n, 99) // for example a skipped file that was also counted
		}
		add("Coverage", ring(n), fmt.Sprintf("%d of %s", s.cov.FilesAnalyzed, countWord(s.cov.FilesSeen, "file")))
	}
	if len(s.checks) > 0 {
		passed := 0
		for _, check := range s.checks {
			if check.Status == review.PreMergeCheckStatusPass {
				passed++
			}
		}
		add("Checks passed", ring(percent(passed, len(s.checks))), fmt.Sprintf("%d of %d", passed, len(s.checks)))
	}
	if s.fixes > 0 {
		add("Exact fixes ready", ring(percent(s.fixes, openTotal)), fmt.Sprintf("%d of %s", s.fixes, countWord(openTotal, "finding")))
	}
	row := func(cells []string) string { return "| " + strings.Join(cells, " | ") + " |" }
	return row(names) + "\n|" + strings.Repeat(" :-: |", len(names)) + "\n" + row(images) + "\n" + row(facts)
}

// percent rounds down, so only a complete whole reads 100.
func percent(part, whole int) int {
	if whole <= 0 {
		return 0
	}
	return min(max(part, 0), whole) * 100 / whole
}
