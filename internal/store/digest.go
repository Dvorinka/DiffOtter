package store

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

// MaxDigestRangeDays bounds an explicit from/to window for workspace digest
// trends (ten years). Unbounded requests (omitted bounds) remain allowed and
// preserve the original all-history digest behavior.
const MaxDigestRangeDays = 3660

// DigestRange is an optional inclusive UTC window for workspace digest
// filtering. Nil bounds mean unbounded on that side.
type DigestRange struct {
	From *time.Time
	To   *time.Time
}

// Bounded reports whether either bound is set.
func (r DigestRange) Bounded() bool {
	return r.From != nil || r.To != nil
}

// Contains reports whether t falls inside the inclusive window.
func (r DigestRange) Contains(t time.Time) bool {
	t = t.UTC()
	if r.From != nil && t.Before(r.From.UTC()) {
		return false
	}
	if r.To != nil && t.After(r.To.UTC()) {
		return false
	}
	return true
}

// ParseDigestRange parses optional from/to inputs into a bounded inclusive
// UTC window. Each input accepts an RFC3339 timestamp or YYYY-MM-DD date;
// date-only from means 00:00:00Z that day and date-only to means the end of
// that UTC day. Empty inputs are unbounded. Reversed ranges and explicit
// windows longer than MaxDigestRangeDays return an error.
func ParseDigestRange(fromRaw, toRaw string, _ time.Time) (DigestRange, error) {
	var rng DigestRange
	if v := strings.TrimSpace(fromRaw); v != "" {
		from, err := parseUsageBound(v, true)
		if err != nil {
			return DigestRange{}, fmt.Errorf("invalid from: %w", err)
		}
		from = from.UTC()
		rng.From = &from
	}
	if v := strings.TrimSpace(toRaw); v != "" {
		to, err := parseUsageBound(v, false)
		if err != nil {
			return DigestRange{}, fmt.Errorf("invalid to: %w", err)
		}
		to = to.UTC()
		rng.To = &to
	}
	if rng.From != nil && rng.To != nil {
		if rng.From.After(*rng.To) {
			return DigestRange{}, fmt.Errorf("reversed range: from %s is after to %s",
				rng.From.Format(time.RFC3339), rng.To.Format(time.RFC3339))
		}
		if rng.To.Sub(*rng.From) > MaxDigestRangeDays*24*time.Hour {
			return DigestRange{}, fmt.Errorf("time range exceeds %d days (limit %d)", MaxDigestRangeDays, MaxDigestRangeDays)
		}
	}
	return rng, nil
}

// DigestCoverageStats sums run coverage across the filtered runs. Runs
// without a stored coverage record are counted separately and never treated
// as analyzed.
type DigestCoverageStats struct {
	FilesSeen       int `json:"filesSeen"`
	FilesAnalyzed   int `json:"filesAnalyzed"`
	SkippedFiles    int `json:"skippedFiles"`
	UnavailableRuns int `json:"unavailableRuns"`
}

// DigestTrendPoint aggregates one UTC day of runs, findings, dispositions,
// coverage and skipped files. No per-person identifiers exist in the digest.
type DigestTrendPoint struct {
	Day                     string `json:"day"`
	Runs                    int    `json:"runs"`
	Clean                   int    `json:"clean"`
	NeedsAttention          int    `json:"needsAttention"`
	UnknownVerdict          int    `json:"unknownVerdict"`
	Findings                int    `json:"findings"`
	Suppressed              int    `json:"suppressed"`
	Open                    int    `json:"open"`
	Accepted                int    `json:"accepted"`
	Dismissed               int    `json:"dismissed"`
	Resolved                int    `json:"resolved"`
	FilesSeen               int    `json:"filesSeen"`
	FilesAnalyzed           int    `json:"filesAnalyzed"`
	SkippedFiles            int    `json:"skippedFiles"`
	CoverageUnavailableRuns int    `json:"coverageUnavailableRuns"`
}

// DigestRunFact is one run contributed to shared digest aggregation.
type DigestRunFact struct {
	CreatedAt time.Time
	Verdict   string
	State     string
	Coverage  *review.Coverage
}

// DigestFindingFact is one finding contributed to shared digest aggregation.
// RunCreatedAt groups it into the run's UTC day.
type DigestFindingFact struct {
	RunCreatedAt time.Time
	Category     string
	Suppressed   bool
	Disposition  string
}

// DigestRuleFact is one learned rule contributed to shared digest aggregation.
type DigestRuleFact struct {
	CreatedAt time.Time
	Status    string
}

// DigestSnapshotFact is one snapshot contributed to shared digest aggregation.
type DigestSnapshotFact struct {
	CreatedAt time.Time
}

// DigestInput holds already range-filtered workspace facts. BuildWorkspaceDigestStats
// is the single deterministic aggregation shared by Postgres and fallback stores.
type DigestInput struct {
	TotalRepositories int
	Snapshots         []DigestSnapshotFact
	Runs              []DigestRunFact
	Findings          []DigestFindingFact
	Rules             []DigestRuleFact
}

// BuildWorkspaceDigestStats deterministically aggregates facts into digest
// totals, coverage totals and day-sorted trends. Suppressed findings stay
// separate from active findings; unknown/missing coverage is never zeroed
// into healthy coverage.
func BuildWorkspaceDigestStats(in DigestInput) *WorkspaceDigestStats {
	stats := &WorkspaceDigestStats{
		TotalRepositories: in.TotalRepositories,
		TotalSnapshots:    len(in.Snapshots),
		TotalRuns:         len(in.Runs),
		VerdictCounts:     map[string]int{},
		StateCounts:       map[string]int{},
		CategoryCounts:    map[string]int{},
		Trends:            []DigestTrendPoint{},
	}
	trendByDay := map[string]*DigestTrendPoint{}
	point := func(t time.Time) *DigestTrendPoint {
		day := t.UTC().Format("2006-01-02")
		p, ok := trendByDay[day]
		if !ok {
			p = &DigestTrendPoint{Day: day}
			trendByDay[day] = p
		}
		return p
	}
	for _, run := range in.Runs {
		stats.VerdictCounts[run.Verdict]++
		stats.StateCounts[run.State]++
		p := point(run.CreatedAt)
		p.Runs++
		switch run.Verdict {
		case "clean":
			p.Clean++
		case "needs_attention":
			p.NeedsAttention++
		default:
			p.UnknownVerdict++
		}
		if run.Coverage == nil {
			stats.Coverage.UnavailableRuns++
			p.CoverageUnavailableRuns++
			continue
		}
		seen := max(0, run.Coverage.FilesSeen)
		analyzed := max(0, run.Coverage.FilesAnalyzed)
		skipped := len(run.Coverage.Skipped)
		stats.Coverage.FilesSeen += seen
		stats.Coverage.FilesAnalyzed += analyzed
		stats.Coverage.SkippedFiles += skipped
		p.FilesSeen += seen
		p.FilesAnalyzed += analyzed
		p.SkippedFiles += skipped
	}
	for _, f := range in.Findings {
		p := point(f.RunCreatedAt)
		if f.Suppressed {
			stats.SuppressedFindings++
			p.Suppressed++
			continue
		}
		stats.TotalFindings++
		stats.CategoryCounts[f.Category]++
		p.Findings++
		switch f.Disposition {
		case DispositionAccepted:
			stats.AcceptedFindings++
			p.Accepted++
		case DispositionDismissed:
			stats.DismissedFindings++
			p.Dismissed++
		case DispositionResolved:
			stats.ResolvedFindings++
			p.Resolved++
		default:
			stats.OpenFindings++
			p.Open++
		}
	}
	for _, rule := range in.Rules {
		switch rule.Status {
		case LearnedRuleProposed:
			stats.LearnedRulesProposed++
		case LearnedRuleApproved:
			stats.LearnedRulesApproved++
		}
	}
	days := make([]string, 0, len(trendByDay))
	for day := range trendByDay {
		days = append(days, day)
	}
	sort.Strings(days)
	stats.Trends = make([]DigestTrendPoint, 0, len(days))
	for _, day := range days {
		stats.Trends = append(stats.Trends, *trendByDay[day])
	}
	return stats
}
