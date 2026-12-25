package store

import (
	"sort"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

// Posture coverage states describe how much of the scope was actually scanned.
// An unscanned or partially scanned scope is never presented as healthy.
const (
	PostureCoverageComplete = "complete"
	PostureCoveragePartial  = "partial"
	PostureCoverageNone     = "none"
)

// Posture SBOM states are derived only from stored records. When no
// dependency/SBOM input exists the state is explicit, never healthy.
const (
	PostureSbomAvailable     = "available"
	PostureSbomNotConfigured = "not_configured"
	PostureSbomUnavailable   = "unavailable"
)

// MaxPostureTopEntries bounds the top rules and top files lists.
const MaxPostureTopEntries = 10

// PostureTopEntry is one bounded top-N row: a name and a count, sorted by
// count descending then name ascending for deterministic output.
type PostureTopEntry struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// PostureSnapshotFact is one snapshot contributed to posture aggregation.
type PostureSnapshotFact struct {
	ID        ID
	CreatedAt time.Time
	Complete  bool
}

// PostureRunFact is one run contributed to posture aggregation. SnapshotID
// links the run to its snapshot so scanned/unscanned state is exact.
type PostureRunFact struct {
	SnapshotID ID
	CreatedAt  time.Time
	State      string
	Verdict    string
	Coverage   *review.Coverage
	Unanchored []review.UnanchoredFinding
}

// PostureFindingFact is one finding contributed to posture aggregation.
// CreatedAt is the finding's own recorded timestamp used for aging; when
// zero the run's timestamp is the fallback. Path is the first evidence path
// used for top-files aggregation.
type PostureFindingFact struct {
	RunCreatedAt time.Time
	CreatedAt    time.Time
	Severity     string
	Category     string
	Suppressed   bool
	Disposition  string
	Path         string
}

// SecurityPostureInput holds already range-filtered facts for one workspace
// or repository scope. BuildSecurityPosture is the single deterministic
// aggregation shared by Postgres and fallback stores.
type SecurityPostureInput struct {
	TotalRepositories int
	Snapshots         []PostureSnapshotFact
	Runs              []PostureRunFact
	Findings          []PostureFindingFact
	// Range carries the optional inclusive UTC window. When Range.To is set
	// it is the aging reference; otherwise the latest recorded timestamp in
	// scope is used. Wall-clock time is never used.
	Range DigestRange
}

// SecurityPosture is the aggregated security posture for a workspace or
// repository scope. No per-person fields exist anywhere in this structure.
type SecurityPosture struct {
	// TotalRepositories is the number of repositories in scope.
	TotalRepositories int `json:"totalRepositories"`

	// Severity distribution over effective active findings (not suppressed,
	// not dismissed, not resolved). Suppressed and dismissed/resolved are
	// always separate and never counted as active.
	SeverityError   int `json:"severityError"`
	SeverityWarning int `json:"severityWarning"`
	SeverityInfo    int `json:"severityInfo"`

	// Suppressed findings and disposition counts across all non-suppressed
	// findings. These are explicit and separate from the active severity
	// distribution.
	SuppressedFindings int `json:"suppressedFindings"`
	OpenFindings       int `json:"openFindings"`
	AcceptedFindings   int `json:"acceptedFindings"`
	DismissedFindings  int `json:"dismissedFindings"`
	ResolvedFindings   int `json:"resolvedFindings"`

	// Run state and verdict distinction. A run without a completed state
	// never counts as clean.
	RunsTotal             int `json:"runsTotal"`
	RunsCompleted         int `json:"runsCompleted"`
	RunsIncomplete        int `json:"runsIncomplete"`
	RunsFailed            int `json:"runsFailed"`
	RunsPending           int `json:"runsPending"`
	RunsOther             int `json:"runsOther"`
	VerdictClean          int `json:"verdictClean"`
	VerdictNeedsAttention int `json:"verdictNeedsAttention"`
	VerdictUnknown        int `json:"verdictUnknown"`

	// Scan coverage. SnapshotsUnscanned counts snapshots with no completed
	// run; they are never presented as clean.
	SnapshotsTotal      int    `json:"snapshotsTotal"`
	SnapshotsScanned    int    `json:"snapshotsScanned"`
	SnapshotsUnscanned  int    `json:"snapshotsUnscanned"`
	FilesSeen           int    `json:"filesSeen"`
	FilesAnalyzed       int    `json:"filesAnalyzed"`
	FilesSkipped        int    `json:"filesSkipped"`
	RunsWithoutCoverage int    `json:"runsWithoutCoverage"`
	UnanchoredResults   int    `json:"unanchoredResults"`
	CoverageState       string `json:"coverageState"`

	// Top rules and top files, bounded to MaxPostureTopEntries, sorted by
	// count descending then name ascending.
	TopRules []PostureTopEntry `json:"topRules"`
	TopFiles []PostureTopEntry `json:"topFiles"`

	// Aging of open findings relative to AgingReference (RFC3339). The
	// reference is the explicit window end when given, otherwise the latest
	// recorded run/finding timestamp in scope. Never wall-clock time.
	AgingReference string `json:"agingReference"`
	Aging0To7Days  int    `json:"aging0To7Days"`
	Aging8To30Days int    `json:"aging8To30Days"`
	Aging31Plus    int    `json:"aging31PlusDays"`
	AgingUnknown   int    `json:"agingUnknown"`

	// Dependency/SBOM input summary derived only from stored records.
	DependencyInputs int    `json:"dependencyInputs"`
	SarifInputs      int    `json:"sarifInputs"`
	SbomStatus       string `json:"sbomStatus"`

	// IsEmpty is true when the scope has no runs and no snapshots in range.
	// An empty scope is an explicit zero state, never a healthy claim.
	IsEmpty bool `json:"isEmpty"`
}

// dependencyCategoryPrefixes lists category prefixes that indicate a
// dependency/SBOM/secret/vulnerability scanning input. These are matched
// case-insensitively against finding categories.
var dependencyCategoryPrefixes = []string{
	"dependency",
	"sbom",
	"secret",
	"vulnerability",
	"vuln",
	"cve",
	"sca",
	"dependency-check",
	"dependabot",
	"trivy",
	"grype",
	"osv",
}

// isDependencyCategory reports whether a finding category indicates a
// dependency/SBOM/secret/vulnerability scanning input.
func isDependencyCategory(category string) bool {
	lower := strings.ToLower(strings.TrimSpace(category))
	for _, prefix := range dependencyCategoryPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
		if strings.Contains(lower, ":"+prefix) {
			return true
		}
	}
	return false
}

// isSarifCategory reports whether a finding category came from SARIF
// ingestion (sarif:<tool>:<rule>).
func isSarifCategory(category string) bool {
	return strings.HasPrefix(strings.TrimSpace(category), "sarif:")
}

// parseRuleName extracts a display name from a finding category. SARIF
// categories (sarif:<tool>:<rule>) yield "<tool>/<rule>"; other categories
// are used as-is.
func parseRuleName(category string) string {
	cat := strings.TrimSpace(category)
	if strings.HasPrefix(cat, "sarif:") {
		parts := strings.SplitN(cat, ":", 3)
		if len(parts) == 3 {
			return parts[1] + "/" + parts[2]
		}
		if len(parts) == 2 {
			return parts[1]
		}
	}
	return cat
}

// isActiveFinding reports whether a finding counts toward the active
// severity distribution: not suppressed and not dismissed or resolved.
func isActiveFinding(suppressed bool, disposition string) bool {
	if suppressed {
		return false
	}
	switch disposition {
	case DispositionDismissed, DispositionResolved:
		return false
	default:
		return true
	}
}

// BuildSecurityPosture deterministically aggregates range-filtered facts
// into a security posture summary. Suppressed and dismissed/resolved
// findings never count as active. Unscanned snapshots and runs without
// coverage are explicit, never healthy. An empty scope returns an explicit
// zero state. No per-person fields are produced.
func BuildSecurityPosture(in SecurityPostureInput) *SecurityPosture {
	p := &SecurityPosture{
		TotalRepositories: in.TotalRepositories,
		TopRules:          []PostureTopEntry{},
		TopFiles:          []PostureTopEntry{},
	}

	ruleCounts := map[string]int{}
	fileCounts := map[string]int{}
	var latestTimestamp time.Time
	hasAnyTimestamp := false

	// Track the latest timestamp across all facts for the aging reference
	// fallback (used only when no explicit window end is given).
	noteTimestamp := func(t time.Time) {
		if t.IsZero() {
			return
		}
		if !hasAnyTimestamp || t.After(latestTimestamp) {
			latestTimestamp = t
			hasAnyTimestamp = true
		}
	}

	// Determine which snapshots have at least one completed run.
	scannedSnapshotIDs := map[ID]bool{}
	for _, run := range in.Runs {
		noteTimestamp(run.CreatedAt)
		if run.State == string(review.StateCompleted) {
			scannedSnapshotIDs[run.SnapshotID] = true
		}
	}

	// Process snapshots.
	for _, snap := range in.Snapshots {
		p.SnapshotsTotal++
		noteTimestamp(snap.CreatedAt)
		if scannedSnapshotIDs[snap.ID] {
			p.SnapshotsScanned++
		} else {
			p.SnapshotsUnscanned++
		}
	}

	// Process runs.
	for _, run := range in.Runs {
		p.RunsTotal++
		switch run.State {
		case string(review.StateCompleted):
			p.RunsCompleted++
		case string(review.StateIncomplete):
			p.RunsIncomplete++
		case string(review.StateFailed):
			p.RunsFailed++
		case string(review.StatePending):
			p.RunsPending++
		default:
			p.RunsOther++
		}
		switch run.Verdict {
		case string(review.VerdictClean):
			p.VerdictClean++
		case string(review.VerdictNeedsAttention):
			p.VerdictNeedsAttention++
		default:
			p.VerdictUnknown++
		}
		if run.Coverage == nil {
			p.RunsWithoutCoverage++
		} else {
			p.FilesSeen += max(0, run.Coverage.FilesSeen)
			p.FilesAnalyzed += max(0, run.Coverage.FilesAnalyzed)
			p.FilesSkipped += len(run.Coverage.Skipped)
		}
		p.UnanchoredResults += len(run.Unanchored)
	}

	// Process findings.
	for _, f := range in.Findings {
		ts := f.CreatedAt
		if ts.IsZero() {
			ts = f.RunCreatedAt
		}
		noteTimestamp(ts)

		if f.Suppressed {
			p.SuppressedFindings++
			continue
		}

		// Disposition counts across all non-suppressed findings.
		switch f.Disposition {
		case DispositionAccepted:
			p.AcceptedFindings++
		case DispositionDismissed:
			p.DismissedFindings++
		case DispositionResolved:
			p.ResolvedFindings++
		default:
			p.OpenFindings++
		}

		// Input source classification (counts all non-suppressed findings).
		if isSarifCategory(f.Category) {
			p.SarifInputs++
		}
		if isDependencyCategory(f.Category) {
			p.DependencyInputs++
		}

		// Active severity distribution.
		if !isActiveFinding(f.Suppressed, f.Disposition) {
			continue
		}
		switch f.Severity {
		case string(review.SeverityError):
			p.SeverityError++
		case string(review.SeverityWarning):
			p.SeverityWarning++
		case string(review.SeverityInfo):
			p.SeverityInfo++
		}

		// Top rules and top files from active findings.
		ruleName := parseRuleName(f.Category)
		if ruleName != "" {
			ruleCounts[ruleName]++
		}
		if f.Path != "" {
			fileCounts[f.Path]++
		}
	}

	// Coverage state: none when there are no runs, partial when any run
	// lacks coverage, is incomplete/failed, or any snapshot is unscanned.
	switch {
	case p.RunsTotal == 0:
		p.CoverageState = PostureCoverageNone
	case p.RunsWithoutCoverage > 0 || p.RunsIncomplete > 0 || p.RunsFailed > 0 || p.SnapshotsUnscanned > 0:
		p.CoverageState = PostureCoveragePartial
	default:
		p.CoverageState = PostureCoverageComplete
	}

	// Top rules and top files: bounded, count desc then name asc.
	p.TopRules = topEntries(ruleCounts, MaxPostureTopEntries)
	p.TopFiles = topEntries(fileCounts, MaxPostureTopEntries)

	// Aging reference: explicit window end, otherwise latest recorded
	// timestamp in scope. Never wall-clock time.
	var agingRef time.Time
	if in.Range.To != nil {
		agingRef = in.Range.To.UTC()
	} else if hasAnyTimestamp {
		agingRef = latestTimestamp.UTC()
	}
	if !agingRef.IsZero() {
		p.AgingReference = agingRef.Format(time.RFC3339)
	}

	// Age open findings into buckets relative to the aging reference.
	for _, f := range in.Findings {
		if f.Suppressed {
			continue
		}
		disp := f.Disposition
		if disp == "" {
			disp = DispositionOpen
		}
		if disp != DispositionOpen {
			continue
		}
		ts := f.CreatedAt
		if ts.IsZero() {
			ts = f.RunCreatedAt
		}
		if ts.IsZero() || agingRef.IsZero() {
			p.AgingUnknown++
			continue
		}
		ageDays := agingRef.Sub(ts.UTC()).Hours() / 24
		switch {
		case ageDays < 0:
			p.AgingUnknown++
		case ageDays <= 7:
			p.Aging0To7Days++
		case ageDays <= 30:
			p.Aging8To30Days++
		default:
			p.Aging31Plus++
		}
	}

	// SBOM status derived only from stored records.
	switch {
	case p.DependencyInputs > 0:
		p.SbomStatus = PostureSbomAvailable
	case p.RunsTotal == 0 && p.SnapshotsTotal == 0:
		p.SbomStatus = PostureSbomUnavailable
	default:
		p.SbomStatus = PostureSbomNotConfigured
	}

	p.IsEmpty = p.RunsTotal == 0 && p.SnapshotsTotal == 0
	return p
}

// topEntries converts a count map into a bounded sorted slice: count
// descending, then name ascending.
func topEntries(counts map[string]int, limit int) []PostureTopEntry {
	entries := make([]PostureTopEntry, 0, len(counts))
	for name, count := range counts {
		entries = append(entries, PostureTopEntry{Name: name, Count: count})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Count != entries[j].Count {
			return entries[i].Count > entries[j].Count
		}
		return entries[i].Name < entries[j].Name
	})
	if len(entries) > limit {
		entries = entries[:limit]
	}
	return entries
}
