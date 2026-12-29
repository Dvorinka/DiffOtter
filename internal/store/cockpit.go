package store

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/integrations"
	"github.com/Dvorinka/DiffOtter/internal/rules"
)

// CockpitPayload matches the GET /v1/workspace/cockpit JSON contract.
type CockpitPayload struct {
	Workspace              string                  `json:"workspace"`
	Project                string                  `json:"project,omitempty"`
	Days                   int                     `json:"days"`
	ImplementationRate     float64                 `json:"implementationRate"`
	SuggestionsSent        int                     `json:"suggestionsSent"`
	SuggestionsImplemented int                     `json:"suggestionsImplemented"`
	PRsProcessed           int                     `json:"prsProcessed"`
	PrevPRsProcessed       int                     `json:"prevPrsProcessed"`
	NegativeVoteRate       *float64                `json:"negativeVoteRate,omitempty"`
	NegativeVotes          int                     `json:"negativeVotes"`
	CriticalUnaddressed    int                     `json:"criticalUnaddressed"`
	WeeklyTrend            []CockpitTrendPoint     `json:"weeklyTrend"`
	ByCategory             []CockpitBreakdownRow   `json:"byCategory"`
	BySeverity             []CockpitBreakdownRow   `json:"bySeverity"`
	NegativeByCategory     []CockpitBreakdownRow   `json:"negativeByCategory"`
	Productivity           CockpitProductivity     `json:"productivity"`
	Hotspots               []CockpitHotspot        `json:"hotspots"`
	DebtItems              []CockpitDebtItem       `json:"debtItems"`
	DeliveredAsAsked       []CockpitDeliveredCheck `json:"deliveredAsAsked"`
	LearningStatus         CockpitLearningStatus   `json:"learningStatus"`
}

// CockpitTrendPoint aggregates one UTC day of review suggestions and verdicts.
type CockpitTrendPoint struct {
	Day         string  `json:"day"`
	Sent        int     `json:"sent"`
	Implemented int     `json:"implemented"`
	Rate        float64 `json:"rate"`
	Runs        int     `json:"runs"`
	Clean       int     `json:"clean"`
	Attention   int     `json:"attention"`
}

// CockpitBreakdownRow aggregates suggestion outcomes per category or severity.
type CockpitBreakdownRow struct {
	Key           string  `json:"key"`
	Label         string  `json:"label"`
	Sent          int     `json:"sent"`
	Implemented   int     `json:"implemented"`
	Rate          float64 `json:"rate"`
	NegativeVotes int     `json:"negativeVotes"`
}

// CockpitProductivity summarizes delivery velocity and quality tiers.
type CockpitProductivity struct {
	DeployFreqPerWeek float64 `json:"deployFreqPerWeek"`
	DeployFreqTier    string  `json:"deployFreqTier"`
	CycleTimeHoursP75 float64 `json:"cycleTimeHoursP75"`
	CycleTimeTier     string  `json:"cycleTimeTier"`
	BugRatio          float64 `json:"bugRatio"`
	BugRatioTier      string  `json:"bugRatioTier"`
	PRSizeLinesP75    int     `json:"prSizeLinesP75"`
	PRSizeTier        string  `json:"prSizeTier"`
}

// CockpitHotspot highlights a file accumulating repeated findings.
type CockpitHotspot struct {
	Path       string `json:"path"`
	Repository string `json:"repository"`
	Findings   int    `json:"findings"`
	Errors     int    `json:"errors"`
	Warnings   int    `json:"warnings"`
	LastSeenAt string `json:"lastSeenAt"`
}

// CockpitDebtItem tracks one open warning or error finding as review debt.
type CockpitDebtItem struct {
	ID         string `json:"id"`
	Repository string `json:"repository"`
	PullNumber int    `json:"pullNumber"`
	SnapshotID string `json:"snapshotId"`
	Severity   string `json:"severity"`
	Category   string `json:"category"`
	Title      string `json:"title"`
	Path       string `json:"path"`
	Status     string `json:"status"`
	CreatedAt  string `json:"createdAt"`
}

// CockpitDeliveredCheck reports deterministic acceptance checks for one linked issue.
type CockpitDeliveredCheck struct {
	Repository string `json:"repository"`
	PullNumber int    `json:"pullNumber"`
	SnapshotID string `json:"snapshotId"`
	IssueKey   string `json:"issueKey"`
	Provider   string `json:"provider"`
	Status     string `json:"status"`
	Checked    int    `json:"checked"`
	Passed     int    `json:"passed"`
	Summary    string `json:"summary"`
}

// CockpitLearningStatus exposes effective learning configuration and output counts.
type CockpitLearningStatus struct {
	Enabled         bool     `json:"enabled"`
	WindowDays      int      `json:"windowDays"`
	ExcludedAuthors []string `json:"excludedAuthors"`
	DraftedCount    int      `json:"draftedCount"`
	LastRunAt       string   `json:"lastRunAt,omitempty"`
}

// CockpitSnapshotFact carries bounded snapshot facts for cockpit computation.
type CockpitSnapshotFact struct {
	SnapshotID   string
	Repository   string
	PullNumber   int64
	PRTitle      string
	PRBody       string
	Patch        []byte
	IssueContext []IssueRef
	CreatedAt    time.Time
}

// CockpitRunFact carries run outcome facts for cockpit computation.
type CockpitRunFact struct {
	RunID             string
	SnapshotID        string
	Repository        string
	PullNumber        int64
	State             string
	Verdict           string
	CreatedAt         time.Time
	CompletedAt       *time.Time
	SnapshotCreatedAt time.Time
}

// CockpitFindingFact carries non-suppressed finding facts for cockpit aggregation.
type CockpitFindingFact struct {
	ID             string
	Repository     string
	PullNumber     int64
	SnapshotID     string
	Severity       string
	Category       string
	Message        string
	Path           string
	Disposition    string
	LifecycleState string
	CreatedAt      time.Time
}

// CockpitInput holds facts collected for one workspace/project cockpit window.
type CockpitInput struct {
	Workspace string
	Project   string
	Days      int
	Now       time.Time
	Snapshots []CockpitSnapshotFact
	Runs      []CockpitRunFact
	Findings  []CockpitFindingFact
	Learning  CockpitLearningStatus
}

// CockpitStore is the optional additive interface implemented by MemStore and
// postgres.Store for GET /v1/workspace/cockpit and POST /v1/rules/learn-from-reviews.
type CockpitStore interface {
	GetWorkspaceCockpit(ctx context.Context, workspaceID, project string, days int, learning CockpitLearningStatus) (*CockpitPayload, error)
	CollectPastReviewSignals(ctx context.Context, workspaceID, repository string, since time.Time) ([]rules.PastFinding, []rules.PastNote, error)
}

// BuildCockpit deterministically computes CockpitPayload from stored facts.
// Empty inputs produce honest zeros, empty arrays, nil NegativeVoteRate, and
// "Needs data" productivity tiers.
func BuildCockpit(in CockpitInput) *CockpitPayload {
	days := in.Days
	if days <= 0 {
		days = 15
	}
	now := in.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	windowStart := now.Add(-time.Duration(days) * 24 * time.Hour)
	prevStart := windowStart.Add(-time.Duration(days) * 24 * time.Hour)

	learning := in.Learning
	if learning.ExcludedAuthors == nil {
		learning.ExcludedAuthors = []string{}
	}

	out := &CockpitPayload{
		Workspace:          in.Workspace,
		Project:            in.Project,
		Days:               days,
		WeeklyTrend:        []CockpitTrendPoint{},
		ByCategory:         []CockpitBreakdownRow{},
		BySeverity:         []CockpitBreakdownRow{},
		NegativeByCategory: []CockpitBreakdownRow{},
		Hotspots:           []CockpitHotspot{},
		DebtItems:          []CockpitDebtItem{},
		DeliveredAsAsked:   []CockpitDeliveredCheck{},
		LearningStatus:     learning,
	}

	// Deduplicate PRs processed in current and previous windows.
	curPRs := map[string]CockpitSnapshotFact{}
	prevPRs := map[string]bool{}
	prFirstSeen := map[string]time.Time{}
	prLastDone := map[string]time.Time{}
	prLines := map[string]int{}
	for _, sn := range in.Snapshots {
		if sn.PullNumber <= 0 {
			continue
		}
		key := fmt.Sprintf("%s#%d", sn.Repository, sn.PullNumber)
		ts := sn.CreatedAt.UTC()
		if first, ok := prFirstSeen[key]; !ok || ts.Before(first) {
			prFirstSeen[key] = ts
		}
		if !ts.Before(windowStart) && !ts.After(now.Add(24*time.Hour)) {
			if cur, ok := curPRs[key]; !ok || ts.After(cur.CreatedAt.UTC()) {
				curPRs[key] = sn
			}
			if lines := CountPatchLinesChanged(sn.Patch); lines > prLines[key] {
				prLines[key] = lines
			}
		} else if !ts.Before(prevStart) && ts.Before(windowStart) {
			prevPRs[key] = true
		}
	}
	out.PRsProcessed = len(curPRs)
	out.PrevPRsProcessed = len(prevPRs)

	trendMap := map[string]*CockpitTrendPoint{}
	trendAt := func(ts time.Time) *CockpitTrendPoint {
		day := ts.UTC().Format("2006-01-02")
		p := trendMap[day]
		if p == nil {
			p = &CockpitTrendPoint{Day: day}
			trendMap[day] = p
		}
		return p
	}

	completedPRs := map[string]bool{}
	for _, r := range in.Runs {
		ts := r.CreatedAt.UTC()
		if ts.Before(windowStart) || ts.After(now.Add(24*time.Hour)) {
			continue
		}
		tp := trendAt(ts)
		tp.Runs++
		switch r.Verdict {
		case "clean":
			tp.Clean++
		case "needs_attention":
			tp.Attention++
		}
		if r.PullNumber > 0 && r.State == "completed" {
			key := fmt.Sprintf("%s#%d", r.Repository, r.PullNumber)
			completedPRs[key] = true
			if r.CompletedAt != nil {
				ct := r.CompletedAt.UTC()
				if prev, ok := prLastDone[key]; !ok || ct.After(prev) {
					prLastDone[key] = ct
				}
			}
		}
	}

	catMap := map[string]*CockpitBreakdownRow{}
	sevMap := map[string]*CockpitBreakdownRow{}
	hotspotMap := map[string]*hotspotAgg{}
	totalVoted := 0
	bugFindings := 0

	for _, f := range in.Findings {
		ts := f.CreatedAt.UTC()
		if ts.Before(windowStart) || ts.After(now.Add(24*time.Hour)) {
			continue
		}
		catKey := strings.ToLower(strings.TrimSpace(f.Category))
		if catKey == "" {
			catKey = "correctness"
		}
		sevKey := strings.ToLower(strings.TrimSpace(f.Severity))
		if sevKey == "" {
			sevKey = "warning"
		}
		implemented := f.LifecycleState == LifecycleFixed || f.Disposition == DispositionAccepted || f.Disposition == DispositionResolved
		dismissed := f.Disposition == DispositionDismissed
		if implemented || dismissed {
			totalVoted++
		}

		out.SuggestionsSent++
		if implemented {
			out.SuggestionsImplemented++
		}
		if dismissed {
			out.NegativeVotes++
		}
		if sevKey == "error" && !implemented && !dismissed {
			out.CriticalUnaddressed++
		}
		if sevKey == "error" || catKey == "correctness" || catKey == "security" || catKey == "reliability" || catKey == "bug" || catKey == "bugs" {
			bugFindings++
		}

		tp := trendAt(ts)
		tp.Sent++
		if implemented {
			tp.Implemented++
		}

		addBreakdown(catMap, catKey, formatLabel(catKey), implemented, dismissed)
		addBreakdown(sevMap, sevKey, formatLabel(sevKey), implemented, dismissed)

		if strings.TrimSpace(f.Path) != "" {
			hKey := f.Repository + "|" + f.Path
			h := hotspotMap[hKey]
			if h == nil {
				h = &hotspotAgg{path: f.Path, repo: f.Repository}
				hotspotMap[hKey] = h
			}
			h.findings++
			switch sevKey {
			case "error":
				h.errors++
			case "warning":
				h.warnings++
			}
			if ts.After(h.lastSeen) {
				h.lastSeen = ts
			}
		}

		if (sevKey == "error" || sevKey == "warning") && !implemented && !dismissed {
			status := "open"
			if f.Disposition != "" && f.Disposition != DispositionOpen {
				status = f.Disposition
			}
			title := strings.TrimSpace(f.Message)
			if len(title) > 120 {
				title = strings.TrimSpace(title[:117]) + "..."
			}
			out.DebtItems = append(out.DebtItems, CockpitDebtItem{
				ID:         f.ID,
				Repository: f.Repository,
				PullNumber: int(f.PullNumber),
				SnapshotID: f.SnapshotID,
				Severity:   sevKey,
				Category:   catKey,
				Title:      title,
				Path:       f.Path,
				Status:     status,
				CreatedAt:  ts.Format(time.RFC3339),
			})
		}
	}

	if out.SuggestionsSent > 0 {
		out.ImplementationRate = round1(float64(out.SuggestionsImplemented) * 100 / float64(out.SuggestionsSent))
	}
	if totalVoted > 0 {
		rate := round1(float64(out.NegativeVotes) * 100 / float64(totalVoted))
		out.NegativeVoteRate = &rate
	}

	for _, tp := range trendMap {
		if tp.Sent > 0 {
			tp.Rate = round1(float64(tp.Implemented) * 100 / float64(tp.Sent))
		}
		out.WeeklyTrend = append(out.WeeklyTrend, *tp)
	}
	sort.Slice(out.WeeklyTrend, func(i, j int) bool { return out.WeeklyTrend[i].Day < out.WeeklyTrend[j].Day })

	out.ByCategory = sortedBreakdown(catMap, false)
	out.BySeverity = sortedSeverityBreakdown(sevMap)
	out.NegativeByCategory = sortedBreakdown(catMap, true)

	// Productivity metrics with honest "Needs data" tiers when empty.
	var cycleHours []float64
	for key, done := range prLastDone {
		first := prFirstSeen[key]
		if !first.IsZero() && done.After(first) {
			hrs := done.Sub(first).Hours()
			if hrs >= 0 {
				cycleHours = append(cycleHours, hrs)
			}
		}
	}
	var sizeVals []int
	for _, lines := range prLines {
		if lines > 0 {
			sizeVals = append(sizeVals, lines)
		}
	}
	out.Productivity = buildProductivity(days, len(completedPRs), out.PRsProcessed, bugFindings, out.SuggestionsSent, cycleHours, sizeVals)

	for _, h := range hotspotMap {
		out.Hotspots = append(out.Hotspots, CockpitHotspot{
			Path:       h.path,
			Repository: h.repo,
			Findings:   h.findings,
			Errors:     h.errors,
			Warnings:   h.warnings,
			LastSeenAt: h.lastSeen.UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(out.Hotspots, func(i, j int) bool {
		if out.Hotspots[i].Findings != out.Hotspots[j].Findings {
			return out.Hotspots[i].Findings > out.Hotspots[j].Findings
		}
		if out.Hotspots[i].Errors != out.Hotspots[j].Errors {
			return out.Hotspots[i].Errors > out.Hotspots[j].Errors
		}
		return out.Hotspots[i].Path < out.Hotspots[j].Path
	})
	if len(out.Hotspots) > 15 {
		out.Hotspots = out.Hotspots[:15]
	}

	sort.Slice(out.DebtItems, func(i, j int) bool {
		ri, rj := sevOrder(out.DebtItems[i].Severity), sevOrder(out.DebtItems[j].Severity)
		if ri != rj {
			return ri < rj
		}
		return out.DebtItems[i].CreatedAt > out.DebtItems[j].CreatedAt
	})
	if len(out.DebtItems) > 30 {
		out.DebtItems = out.DebtItems[:30]
	}

	// Deterministic deliveredAsAsked checks on latest snapshots with linked issues.
	var prKeys []string
	for k := range curPRs {
		prKeys = append(prKeys, k)
	}
	sort.Strings(prKeys)
	for _, k := range prKeys {
		sn := curPRs[k]
		if len(sn.IssueContext) == 0 {
			continue
		}
		for _, iss := range sn.IssueContext {
			eval := integrations.EvaluateDeliveredAsAsked(integrations.AcceptanceInput{
				Issue: integrations.IssueContext{
					Provider:    "git_issues",
					Key:         fmt.Sprintf("#%d", iss.Number),
					Title:       iss.Title,
					State:       iss.State,
					URL:         iss.HTMLURL,
					Labels:      iss.Labels,
					Description: iss.BodyExcerpt,
				},
				PRTitle:   sn.PRTitle,
				PRBody:    sn.PRBody,
				PatchText: string(sn.Patch),
			})
			out.DeliveredAsAsked = append(out.DeliveredAsAsked, CockpitDeliveredCheck{
				Repository: sn.Repository,
				PullNumber: int(sn.PullNumber),
				SnapshotID: sn.SnapshotID,
				IssueKey:   eval.IssueKey,
				Provider:   eval.Provider,
				Status:     eval.Status,
				Checked:    eval.Checked,
				Passed:     eval.Passed,
				Summary:    eval.Summary,
			})
			if len(out.DeliveredAsAsked) >= 20 {
				break
			}
		}
		if len(out.DeliveredAsAsked) >= 20 {
			break
		}
	}

	return out
}

type hotspotAgg struct {
	path     string
	repo     string
	findings int
	errors   int
	warnings int
	lastSeen time.Time
}

func addBreakdown(m map[string]*CockpitBreakdownRow, key, label string, implemented, dismissed bool) {
	r := m[key]
	if r == nil {
		r = &CockpitBreakdownRow{Key: key, Label: label}
		m[key] = r
	}
	r.Sent++
	if implemented {
		r.Implemented++
	}
	if dismissed {
		r.NegativeVotes++
	}
}

func sortedBreakdown(m map[string]*CockpitBreakdownRow, negativeOnly bool) []CockpitBreakdownRow {
	out := []CockpitBreakdownRow{}
	for _, r := range m {
		if negativeOnly && r.NegativeVotes == 0 {
			continue
		}
		cp := *r
		if cp.Sent > 0 {
			cp.Rate = round1(float64(cp.Implemented) * 100 / float64(cp.Sent))
		}
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if negativeOnly {
			if out[i].NegativeVotes != out[j].NegativeVotes {
				return out[i].NegativeVotes > out[j].NegativeVotes
			}
		} else if out[i].Sent != out[j].Sent {
			return out[i].Sent > out[j].Sent
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func sortedSeverityBreakdown(m map[string]*CockpitBreakdownRow) []CockpitBreakdownRow {
	out := sortedBreakdown(m, false)
	sort.Slice(out, func(i, j int) bool {
		ri, rj := sevOrder(out[i].Key), sevOrder(out[j].Key)
		if ri != rj {
			return ri < rj
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func buildProductivity(days, completedPRs, totalPRs, bugFindings, sentFindings int, cycleHours []float64, sizeVals []int) CockpitProductivity {
	p := CockpitProductivity{
		DeployFreqTier: "Needs data",
		CycleTimeTier:  "Needs data",
		BugRatioTier:   "Needs data",
		PRSizeTier:     "Needs data",
	}
	weeks := float64(days) / 7.0
	if weeks <= 0 {
		weeks = 1
	}
	if completedPRs > 0 {
		p.DeployFreqPerWeek = round1(float64(completedPRs) / weeks)
		switch {
		case p.DeployFreqPerWeek >= 5:
			p.DeployFreqTier = "Elite"
		case p.DeployFreqPerWeek >= 2:
			p.DeployFreqTier = "High"
		default:
			p.DeployFreqTier = "Fair"
		}
	}
	if len(cycleHours) > 0 {
		sort.Float64s(cycleHours)
		idx := int(math.Ceil(0.75*float64(len(cycleHours)))) - 1
		if idx < 0 {
			idx = 0
		}
		p.CycleTimeHoursP75 = round1(cycleHours[idx])
		switch {
		case p.CycleTimeHoursP75 <= 4:
			p.CycleTimeTier = "Elite"
		case p.CycleTimeHoursP75 <= 24:
			p.CycleTimeTier = "High"
		default:
			p.CycleTimeTier = "Fair"
		}
	}
	if totalPRs > 0 && sentFindings > 0 {
		p.BugRatio = round1(float64(bugFindings) * 100 / float64(sentFindings))
		switch {
		case p.BugRatio <= 20:
			p.BugRatioTier = "Elite"
		case p.BugRatio <= 50:
			p.BugRatioTier = "High"
		default:
			p.BugRatioTier = "Fair"
		}
	}
	if len(sizeVals) > 0 {
		sort.Ints(sizeVals)
		idx := int(math.Ceil(0.75*float64(len(sizeVals)))) - 1
		if idx < 0 {
			idx = 0
		}
		p.PRSizeLinesP75 = sizeVals[idx]
		switch {
		case p.PRSizeLinesP75 <= 150:
			p.PRSizeTier = "Elite"
		case p.PRSizeLinesP75 <= 400:
			p.PRSizeTier = "High"
		default:
			p.PRSizeTier = "Fair"
		}
	}
	return p
}

func formatLabel(key string) string {
	s := strings.ReplaceAll(strings.ReplaceAll(key, "_", " "), "-", " ")
	if s == "" {
		return "Other"
	}
	parts := strings.Fields(s)
	for i, p := range parts {
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	return strings.Join(parts, " ")
}

func sevOrder(s string) int {
	switch s {
	case "error":
		return 0
	case "warning":
		return 1
	case "info":
		return 2
	default:
		return 3
	}
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
