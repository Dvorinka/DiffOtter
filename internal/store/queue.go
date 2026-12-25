package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

// R30-19 triage and risk queue. This file holds the shared deterministic
// queue contract: bounded input facts, the pure BuildQueue ranking builder,
// filter validation, and the saved-view persistence contract. Postgres and
// MemStore implementations persist saved views; every store that can list
// repositories, snapshots and runs can feed BuildQueue through
// CollectQueueInput, so all paths return equal results.
//
// Ranking never includes the pull request author. AuthorAssociation is a
// deterministic per-item category derived only from prior snapshot existence
// for the same repository and author inside the bounded input window; it is
// an explicit filterable field, never a score input, and no per-person
// aggregate or leaderboard is produced anywhere.

// Queue bounds.
const (
	// MaxQueueItems bounds the number of ranked items one queue returns.
	MaxQueueItems = 200
	// MaxQueueInputSnapshots bounds the snapshot facts one build accepts.
	MaxQueueInputSnapshots = 2000
	// MaxQueueInputRuns bounds the run facts one build accepts.
	MaxQueueInputRuns = 4000
	// MaxQueueReasons bounds the why-this-rank reasons on one item.
	MaxQueueReasons = 12
	// MaxQueueReasonDetailBytes bounds one reason detail string.
	MaxQueueReasonDetailBytes = 500
	// MaxQueueViewNameBytes bounds a saved view name.
	MaxQueueViewNameBytes = 80
	// MaxQueueViewFiltersBytes bounds the stored filters JSON document.
	MaxQueueViewFiltersBytes = 8192
	// MaxQueueViewsPerWorkspace bounds saved views in one workspace.
	MaxQueueViewsPerWorkspace = 50
	// MaxQueueViewCreatedByBytes bounds the created_by actor name.
	MaxQueueViewCreatedByBytes = 200
)

// Queue readiness states. Failing error-mode checks block an item; unknown
// or incomplete evidence is never ready.
const (
	QueueStateReady     = "ready"
	QueueStateAttention = "attention"
	QueueStateBlocked   = "blocked"
	QueueStateUnknown   = "unknown"
)

// ValidQueueState reports whether s is a supported queue readiness state.
func ValidQueueState(s string) bool {
	switch s {
	case QueueStateReady, QueueStateAttention, QueueStateBlocked, QueueStateUnknown:
		return true
	default:
		return false
	}
}

// Author association categories, derived deterministically from prior
// snapshot existence for the same repository and author.
const (
	QueueAuthorFirstTime = "first_time"
	QueueAuthorReturning = "returning"
	QueueAuthorUnknown   = "unknown"
)

// ValidQueueAuthorAssociation reports whether s is a supported category.
func ValidQueueAuthorAssociation(s string) bool {
	switch s {
	case QueueAuthorFirstTime, QueueAuthorReturning, QueueAuthorUnknown:
		return true
	default:
		return false
	}
}

// Queue age buckets relative to the deterministic age reference.
const (
	QueueAgeBucket0To1Day   = "0-1d"
	QueueAgeBucket1To3Days  = "1-3d"
	QueueAgeBucket3To7Days  = "3-7d"
	QueueAgeBucket7To30Days = "7-30d"
	QueueAgeBucket31Plus    = "31d+"
	QueueAgeBucketUnknown   = "unknown"
)

// Queue risk sources describe where the item's merge-risk rating came from.
const (
	QueueRiskSourceStored            = "stored"
	QueueRiskSourceDefaultFacts      = "default_facts"
	QueueRiskSourceDefaultIncomplete = "default_incomplete"
)

// Queue coverage states for the item's latest run.
const (
	QueueCoverageComplete = "complete"
	QueueCoveragePartial  = "partial"
	QueueCoverageMissing  = "missing"
)

// Deterministic ranking factor weights. Every factor contributes at most one
// reason per code; the priority score is the sum of reason weights.
var queueRiskLevelWeights = map[int]int{
	review.MergeRiskLevelMinimal:  0,
	review.MergeRiskLevelLow:      5,
	review.MergeRiskLevelModerate: 15,
	review.MergeRiskLevelHigh:     30,
	review.MergeRiskLevelCritical: 50,
}

const (
	queueWeightCheckError         = 40
	queueWeightCheckErrorIgnore   = 10
	queueWeightCheckWarning       = 15
	queueWeightCheckUnknown       = 20
	queueWeightSnapshotIncomplete = 25
	queueWeightRunIncomplete      = 25
	queueWeightRunFailed          = 30
	queueWeightRunPending         = 20
	queueWeightRunNotCompleted    = 15
	queueWeightCoverageMissing    = 15
	queueWeightStaleHead          = 35
	queueWeightStaleHeadNoRun     = 35
)

// queueAgeWeights maps an age bucket to its ranking weight.
var queueAgeWeights = map[string]int{
	QueueAgeBucket0To1Day:   0,
	QueueAgeBucket1To3Days:  5,
	QueueAgeBucket3To7Days:  10,
	QueueAgeBucket7To30Days: 20,
	QueueAgeBucket31Plus:    30,
	QueueAgeBucketUnknown:   0,
}

// QueueFilters narrows a queue. Zero values disable the corresponding
// filter. Repository uses the owner/repo form.
type QueueFilters struct {
	MinRiskLevel      int    `json:"minRiskLevel,omitempty"`
	RiskLevel         int    `json:"riskLevel,omitempty"`
	State             string `json:"state,omitempty"`
	Repository        string `json:"repository,omitempty"`
	AuthorAssociation string `json:"authorAssociation,omitempty"`
}

// Validate checks the filter values are supported and bounded.
func (f QueueFilters) Validate() error {
	if f.MinRiskLevel < 0 || f.MinRiskLevel > review.MergeRiskLevelCritical {
		return fmt.Errorf("minRiskLevel %d is not supported (want 0..5)", f.MinRiskLevel)
	}
	if f.RiskLevel < 0 || f.RiskLevel > review.MergeRiskLevelCritical {
		return fmt.Errorf("riskLevel %d is not supported (want 0..5)", f.RiskLevel)
	}
	if f.MinRiskLevel > 0 && f.RiskLevel > 0 && f.RiskLevel < f.MinRiskLevel {
		return fmt.Errorf("riskLevel %d is below minRiskLevel %d", f.RiskLevel, f.MinRiskLevel)
	}
	if f.State != "" && !ValidQueueState(f.State) {
		return fmt.Errorf("state %q is not supported", f.State)
	}
	if f.AuthorAssociation != "" && !ValidQueueAuthorAssociation(f.AuthorAssociation) {
		return fmt.Errorf("authorAssociation %q is not supported", f.AuthorAssociation)
	}
	if f.Repository != "" {
		parts := strings.SplitN(f.Repository, "/", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return fmt.Errorf("repository filter must be owner/repo")
		}
		if len(f.Repository) > 200 {
			return fmt.Errorf("repository filter exceeds 200 bytes")
		}
	}
	return nil
}

// IsZero reports whether no filter is set.
func (f QueueFilters) IsZero() bool {
	return f.MinRiskLevel == 0 && f.RiskLevel == 0 && f.State == "" &&
		f.Repository == "" && f.AuthorAssociation == ""
}

// matches reports whether an item passes every configured filter.
func (f QueueFilters) matches(item *QueueItem) bool {
	if f.MinRiskLevel > 0 && item.RiskLevel < f.MinRiskLevel {
		return false
	}
	if f.RiskLevel > 0 && item.RiskLevel != f.RiskLevel {
		return false
	}
	if f.State != "" && item.State != f.State {
		return false
	}
	if f.Repository != "" && !strings.EqualFold(item.Repository, f.Repository) {
		return false
	}
	if f.AuthorAssociation != "" && item.AuthorAssociation != f.AuthorAssociation {
		return false
	}
	return true
}

// QueueSnapshotFact is one snapshot contributed to queue building.
type QueueSnapshotFact struct {
	ID                ID
	RepositoryID      ID
	Repository        string // owner/repo full name
	PullRequestNumber int64
	PRTitle           string
	PRAuthor          string
	Head              string
	Base              string
	Complete          bool
	IncompleteReasons []string
	CreatedAt         time.Time
}

// QueueRunFact is one run contributed to queue building. SnapshotID links
// the run to its snapshot so stale-head detection is exact.
type QueueRunFact struct {
	ID                ID
	SnapshotID        ID
	State             string
	Verdict           string
	CreatedAt         time.Time
	Coverage          *review.Coverage
	IncompleteReasons []string
	MergeRisk         *review.MergeRisk
	PreMergeChecks    []review.PreMergeCheckResult
}

// QueueInput holds the bounded facts for one queue build. Snapshots and runs
// cover every pull request in scope, not only the latest snapshot per pull
// request, so latest-per-PR selection and stale-head detection are exact.
type QueueInput struct {
	Snapshots []QueueSnapshotFact
	Runs      []QueueRunFact
	// AsOf is the explicit deterministic age reference. When nil the latest
	// recorded snapshot/run timestamp in scope is used. Wall-clock time is
	// never read by the builder.
	AsOf *time.Time
	// Filters narrows the returned items. Invalid filters are an error.
	Filters QueueFilters
}

// QueueReason is one explicit "why this rank" explanation with its weight.
type QueueReason struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
	Weight int    `json:"weight"`
}

// QueueChecksSummary aggregates the latest run's pre-merge check results.
type QueueChecksSummary struct {
	Total        int `json:"total"`
	Passed       int `json:"passed"`
	Warning      int `json:"warning"`
	Error        int `json:"error"`
	ErrorIgnored int `json:"errorIgnored"`
	Unknown      int `json:"unknown"`
	Skipped      int `json:"skipped"`
}

// QueueItem is one ranked pull request in the triage queue. It carries no
// author identity: AuthorAssociation is a coarse category, never a name.
type QueueItem struct {
	Rank              int                `json:"rank"`
	Repository        string             `json:"repository"`
	RepositoryID      ID                 `json:"-"`
	PullRequestNumber int64              `json:"pullRequestNumber"`
	Title             string             `json:"title"`
	Head              string             `json:"head"`
	Base              string             `json:"base"`
	SnapshotID        string             `json:"snapshotId"`
	RunID             string             `json:"runId,omitempty"`
	RunState          string             `json:"runState,omitempty"`
	Verdict           string             `json:"verdict,omitempty"`
	RiskLevel         int                `json:"riskLevel"`
	RiskLevelName     string             `json:"riskLevelName"`
	RiskScore         int                `json:"riskScore"`
	RiskSource        string             `json:"riskSource"`
	RiskReasons       []string           `json:"riskReasons,omitempty"`
	State             string             `json:"state"`
	Checks            QueueChecksSummary `json:"checks"`
	CoverageState     string             `json:"coverageState"`
	StaleHead         bool               `json:"staleHead"`
	AgeSeconds        int64              `json:"ageSeconds"`
	AgeBucket         string             `json:"ageBucket"`
	AuthorAssociation string             `json:"authorAssociation"`
	PriorityScore     int                `json:"priorityScore"`
	Reasons           []QueueReason      `json:"reasons"`
}

// Queue is the deterministic ranked result of one build.
type Queue struct {
	Items              []QueueItem  `json:"items"`
	Total              int          `json:"total"`
	Truncated          bool         `json:"truncated"`
	InputTruncated     bool         `json:"inputTruncated"`
	IsEmpty            bool         `json:"isEmpty"`
	AgeReference       string       `json:"ageReference,omitempty"`
	AgeReferenceSource string       `json:"ageReferenceSource"`
	Filters            QueueFilters `json:"filters"`
}

// queueGroupKey identifies one pull request inside one repository.
type queueGroupKey struct {
	repositoryID ID
	prNumber     int64
}

// BuildQueue deterministically ranks the bounded input facts into a triage
// queue. Selection keeps the latest snapshot per repository and pull request
// (created_at descending, then snapshot ID descending), capped at
// MaxQueueItems with deterministic truncation. Ranking sums explicit
// weighted reasons; ties break by priority score descending, risk score
// descending, age descending, repository ascending, pull request number
// ascending, then snapshot ID ascending. The author never influences
// scoring, reasons or ordering.
func BuildQueue(in QueueInput) (*Queue, error) {
	if err := in.Filters.Validate(); err != nil {
		return nil, err
	}
	q := &Queue{
		Items:              []QueueItem{},
		Filters:            in.Filters,
		AgeReferenceSource: "none",
	}

	// Bound the input deterministically: newest facts first, ID ascending
	// as the tie-break, so repeated builds over the same store return the
	// same window.
	snapshots := append([]QueueSnapshotFact(nil), in.Snapshots...)
	if len(snapshots) > MaxQueueInputSnapshots {
		sort.Slice(snapshots, func(i, j int) bool {
			if !snapshots[i].CreatedAt.Equal(snapshots[j].CreatedAt) {
				return snapshots[i].CreatedAt.After(snapshots[j].CreatedAt)
			}
			return snapshots[i].ID < snapshots[j].ID
		})
		snapshots = snapshots[:MaxQueueInputSnapshots]
		q.InputTruncated = true
	}
	runs := append([]QueueRunFact(nil), in.Runs...)
	if len(runs) > MaxQueueInputRuns {
		sort.Slice(runs, func(i, j int) bool {
			if !runs[i].CreatedAt.Equal(runs[j].CreatedAt) {
				return runs[i].CreatedAt.After(runs[j].CreatedAt)
			}
			return runs[i].ID < runs[j].ID
		})
		runs = runs[:MaxQueueInputRuns]
		q.InputTruncated = true
	}

	// Age reference: explicit asOf, otherwise the latest recorded timestamp
	// in scope. Never wall-clock time.
	var ref time.Time
	if in.AsOf != nil && !in.AsOf.IsZero() {
		ref = in.AsOf.UTC()
		q.AgeReferenceSource = "as_of"
	} else {
		var latest time.Time
		hasLatest := false
		note := func(t time.Time) {
			if t.IsZero() {
				return
			}
			if !hasLatest || t.After(latest) {
				latest = t
				hasLatest = true
			}
		}
		for _, s := range snapshots {
			note(s.CreatedAt)
		}
		for _, r := range runs {
			note(r.CreatedAt)
		}
		if hasLatest {
			ref = latest.UTC()
			q.AgeReferenceSource = "latest_recorded"
		}
	}
	if !ref.IsZero() {
		q.AgeReference = ref.Format(time.RFC3339)
	}

	// Index facts for lookup.
	snapByID := make(map[ID]*QueueSnapshotFact, len(snapshots))
	for i := range snapshots {
		snapByID[snapshots[i].ID] = &snapshots[i]
	}
	runsBySnapshot := make(map[ID][]*QueueRunFact)
	for i := range runs {
		runsBySnapshot[runs[i].SnapshotID] = append(runsBySnapshot[runs[i].SnapshotID], &runs[i])
	}

	// Group snapshots by repository + pull request and select the latest
	// snapshot per group.
	groups := make(map[queueGroupKey][]*QueueSnapshotFact)
	for i := range snapshots {
		s := &snapshots[i]
		key := queueGroupKey{repositoryID: s.RepositoryID, prNumber: s.PullRequestNumber}
		groups[key] = append(groups[key], s)
	}
	type group struct {
		key     queueGroupKey
		latest  *QueueSnapshotFact
		members []*QueueSnapshotFact
	}
	selected := make([]group, 0, len(groups))
	for key, members := range groups {
		latest := members[0]
		for _, m := range members[1:] {
			if m.CreatedAt.After(latest.CreatedAt) ||
				(m.CreatedAt.Equal(latest.CreatedAt) && m.ID > latest.ID) {
				latest = m
			}
		}
		selected = append(selected, group{key: key, latest: latest, members: members})
	}
	// Deterministic truncation when there are more pull requests than the
	// queue bound: newest activity first, then repository, PR number and
	// snapshot ID ascending.
	sort.Slice(selected, func(i, j int) bool {
		a, b := selected[i].latest, selected[j].latest
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		if a.Repository != b.Repository {
			return a.Repository < b.Repository
		}
		if a.PullRequestNumber != b.PullRequestNumber {
			return a.PullRequestNumber < b.PullRequestNumber
		}
		return a.ID < b.ID
	})
	if len(selected) > MaxQueueItems {
		selected = selected[:MaxQueueItems]
		q.Truncated = true
	}

	// Latest run per group across all of the group's snapshots.
	latestRunForGroup := func(members []*QueueSnapshotFact) *QueueRunFact {
		var best *QueueRunFact
		for _, m := range members {
			for _, r := range runsBySnapshot[m.ID] {
				if best == nil || r.CreatedAt.After(best.CreatedAt) ||
					(r.CreatedAt.Equal(best.CreatedAt) && r.ID > best.ID) {
					best = r
				}
			}
		}
		return best
	}

	for _, g := range selected {
		item := buildQueueItem(g.latest, g.members, latestRunForGroup(g.members), snapshots, ref)
		if !in.Filters.matches(item) {
			continue
		}
		q.Items = append(q.Items, *item)
	}

	// Deterministic ordering and ranking.
	sort.Slice(q.Items, func(i, j int) bool {
		a, b := &q.Items[i], &q.Items[j]
		if a.PriorityScore != b.PriorityScore {
			return a.PriorityScore > b.PriorityScore
		}
		if a.RiskScore != b.RiskScore {
			return a.RiskScore > b.RiskScore
		}
		if a.AgeSeconds != b.AgeSeconds {
			return a.AgeSeconds > b.AgeSeconds
		}
		if a.Repository != b.Repository {
			return a.Repository < b.Repository
		}
		if a.PullRequestNumber != b.PullRequestNumber {
			return a.PullRequestNumber < b.PullRequestNumber
		}
		return a.SnapshotID < b.SnapshotID
	})
	for i := range q.Items {
		q.Items[i].Rank = i + 1
	}
	q.Total = len(q.Items)
	q.IsEmpty = len(q.Items) == 0
	return q, nil
}

// buildQueueItem scores one selected latest snapshot with its group's latest
// run facts.
func buildQueueItem(snap *QueueSnapshotFact, members []*QueueSnapshotFact, run *QueueRunFact, all []QueueSnapshotFact, ref time.Time) *QueueItem {
	item := &QueueItem{
		Repository:        snap.Repository,
		RepositoryID:      snap.RepositoryID,
		PullRequestNumber: snap.PullRequestNumber,
		Title:             snap.PRTitle,
		Head:              snap.Head,
		Base:              snap.Base,
		SnapshotID:        string(snap.ID),
		Reasons:           []QueueReason{},
		RiskReasons:       []string{},
		CoverageState:     QueueCoverageMissing,
		AgeBucket:         QueueAgeBucketUnknown,
		AuthorAssociation: QueueAuthorUnknown,
	}
	var reasons []QueueReason
	addReason := func(code, detail string, weight int) {
		if weight == 0 {
			return
		}
		if len(detail) > MaxQueueReasonDetailBytes {
			detail = detail[:MaxQueueReasonDetailBytes]
		}
		reasons = append(reasons, QueueReason{Code: code, Detail: detail, Weight: weight})
	}

	// Merge risk: stored rating when present, otherwise a deterministic
	// default derived from snapshot/run facts. Incomplete evidence never
	// defaults low.
	var riskLevel int
	riskScore := 0
	switch {
	case run != nil && run.MergeRisk != nil:
		riskLevel = run.MergeRisk.Level
		riskScore = run.MergeRisk.Score
		item.RiskSource = QueueRiskSourceStored
		item.RiskReasons = append(item.RiskReasons, run.MergeRisk.Reasons...)
		addReason("merge_risk", fmt.Sprintf("stored merge risk level %d (%s), score %d", riskLevel, review.MergeRiskLevelName(riskLevel), riskScore), queueRiskLevelWeights[riskLevel])
	case run == nil || !queueRunCompleted(run) || !snap.Complete || len(snap.IncompleteReasons) > 0 || len(run.IncompleteReasons) > 0:
		riskLevel = review.MergeRiskLevelHigh
		riskScore = riskLevel * 2
		item.RiskSource = QueueRiskSourceDefaultIncomplete
		addReason("merge_risk_incomplete", "no stored merge risk and the review is missing or incomplete; treated as high risk", queueRiskLevelWeights[riskLevel])
	default:
		switch run.Verdict {
		case string(review.VerdictNeedsAttention):
			riskLevel = review.MergeRiskLevelModerate
		default:
			riskLevel = review.MergeRiskLevelLow
		}
		riskScore = riskLevel * 2
		item.RiskSource = QueueRiskSourceDefaultFacts
		addReason("merge_risk_default", fmt.Sprintf("no stored merge risk; derived level %d (%s) from completed run verdict %q", riskLevel, review.MergeRiskLevelName(riskLevel), run.Verdict), queueRiskLevelWeights[riskLevel])
	}
	if riskLevel < review.MergeRiskLevelMinimal || riskLevel > review.MergeRiskLevelCritical {
		riskLevel = review.MergeRiskLevelModerate
	}
	item.RiskLevel = riskLevel
	item.RiskLevelName = review.MergeRiskLevelName(riskLevel)
	item.RiskScore = riskScore

	// Pre-merge checks from the latest run.
	if run != nil {
		item.RunID = string(run.ID)
		item.RunState = run.State
		item.Verdict = run.Verdict
		var errorCount, errorIgnoredCount, warningCount, unknownCount, passedCount, skippedCount int
		for _, c := range run.PreMergeChecks {
			item.Checks.Total++
			ignored := c.Ignored != nil
			switch c.Status {
			case review.PreMergeCheckStatusError:
				if ignored {
					errorIgnoredCount++
					item.Checks.ErrorIgnored++
				} else {
					errorCount++
					item.Checks.Error++
				}
			case review.PreMergeCheckStatusWarning:
				warningCount++
				item.Checks.Warning++
			case review.PreMergeCheckStatusUnknown:
				unknownCount++
				item.Checks.Unknown++
			case review.PreMergeCheckStatusPass:
				passedCount++
				item.Checks.Passed++
			default:
				skippedCount++
				item.Checks.Skipped++
			}
		}
		if errorCount > 0 {
			addReason("check_error", fmt.Sprintf("%d pre-merge check(s) failing in error mode", errorCount), queueWeightCheckError)
		}
		if errorIgnoredCount > 0 {
			addReason("check_error_ignored", fmt.Sprintf("%d error-mode check(s) carry a durable human ignore (status unchanged)", errorIgnoredCount), queueWeightCheckErrorIgnore)
		}
		if warningCount > 0 {
			addReason("check_warning", fmt.Sprintf("%d pre-merge check(s) warning", warningCount), queueWeightCheckWarning)
		}
		if unknownCount > 0 {
			addReason("check_unknown", fmt.Sprintf("%d pre-merge check(s) unknown", unknownCount), queueWeightCheckUnknown)
		}

		// Coverage state from the latest run.
		switch {
		case run.Coverage == nil:
			item.CoverageState = QueueCoverageMissing
			if queueRunCompleted(run) {
				addReason("coverage_missing", "completed run recorded no coverage evidence", queueWeightCoverageMissing)
			}
		case run.Coverage.FilesAnalyzed < run.Coverage.FilesSeen || len(run.Coverage.Skipped) > 0:
			item.CoverageState = QueueCoveragePartial
		default:
			item.CoverageState = QueueCoverageComplete
		}
	}

	// Incomplete snapshot/run evidence.
	if !snap.Complete || len(snap.IncompleteReasons) > 0 {
		detail := "snapshot capture incomplete"
		if len(snap.IncompleteReasons) > 0 {
			detail = "snapshot incomplete: " + snap.IncompleteReasons[0]
		}
		addReason("snapshot_incomplete", detail, queueWeightSnapshotIncomplete)
	}
	if run != nil {
		switch run.State {
		case string(review.StateFailed):
			addReason("run_failed", "latest run failed", queueWeightRunFailed)
		case string(review.StateIncomplete):
			addReason("run_incomplete", "latest run incomplete", queueWeightRunIncomplete)
		case string(review.StatePending):
			addReason("run_pending", "latest run still pending", queueWeightRunPending)
		case string(review.StateCompleted):
		default:
			addReason("run_not_completed", fmt.Sprintf("latest run state %q is not completed", run.State), queueWeightRunNotCompleted)
		}
	}

	// Stale head: the group's latest run is missing or reviews an older
	// snapshot/head than the item's latest snapshot.
	switch {
	case run == nil:
		item.StaleHead = true
		addReason("stale_head_no_run", "no review run recorded for this pull request", queueWeightStaleHeadNoRun)
	case run.SnapshotID != snap.ID:
		item.StaleHead = true
		runHead := ""
		for i := range all {
			if all[i].ID == run.SnapshotID {
				runHead = all[i].Head
				break
			}
		}
		addReason("stale_head", fmt.Sprintf("latest run %s reviews snapshot %s (head %.7s) instead of the latest head %.7s", run.ID, run.SnapshotID, runHead, snap.Head), queueWeightStaleHead)
	}

	// Age relative to the deterministic reference.
	activity := snap.CreatedAt
	if run != nil && run.CreatedAt.After(activity) {
		activity = run.CreatedAt
	}
	if !ref.IsZero() && !activity.IsZero() {
		age := ref.Sub(activity.UTC())
		if age < 0 {
			age = 0
		}
		item.AgeSeconds = int64(age / time.Second)
		item.AgeBucket = queueAgeBucket(item.AgeSeconds)
		addReason("age", fmt.Sprintf("last activity %s, %s old at reference %s", activity.UTC().Format(time.RFC3339), item.AgeBucket, ref.Format(time.RFC3339)), queueAgeWeights[item.AgeBucket])
	}

	// Author association: prior snapshot existence for the same repository
	// and author inside the bounded input window. Never a score input.
	if author := strings.TrimSpace(snap.PRAuthor); author != "" {
		item.AuthorAssociation = QueueAuthorFirstTime
		for i := range all {
			other := &all[i]
			if other.ID == snap.ID || other.RepositoryID != snap.RepositoryID {
				continue
			}
			if strings.TrimSpace(other.PRAuthor) != author {
				continue
			}
			if other.CreatedAt.Before(snap.CreatedAt) ||
				(other.CreatedAt.Equal(snap.CreatedAt) && other.ID < snap.ID) {
				item.AuthorAssociation = QueueAuthorReturning
				break
			}
		}
	}

	// Readiness state. Blocked beats unknown beats attention beats ready.
	item.State = queueReadinessState(item, snap, run)

	// Deterministic reason ordering: weight descending, then code, then
	// detail; bounded to MaxQueueReasons.
	sort.Slice(reasons, func(i, j int) bool {
		if reasons[i].Weight != reasons[j].Weight {
			return reasons[i].Weight > reasons[j].Weight
		}
		if reasons[i].Code != reasons[j].Code {
			return reasons[i].Code < reasons[j].Code
		}
		return reasons[i].Detail < reasons[j].Detail
	})
	if len(reasons) > MaxQueueReasons {
		reasons = reasons[:MaxQueueReasons]
	}
	item.Reasons = reasons
	score := 0
	for _, r := range reasons {
		score += r.Weight
	}
	item.PriorityScore = score
	return item
}

// queueRunCompleted reports whether the run reached a completed state.
func queueRunCompleted(run *QueueRunFact) bool {
	return run != nil && run.State == string(review.StateCompleted)
}

// queueAgeBucket maps an age in seconds to a deterministic bucket.
func queueAgeBucket(ageSeconds int64) string {
	const day = 24 * 60 * 60
	switch {
	case ageSeconds < day:
		return QueueAgeBucket0To1Day
	case ageSeconds < 3*day:
		return QueueAgeBucket1To3Days
	case ageSeconds < 7*day:
		return QueueAgeBucket3To7Days
	case ageSeconds < 31*day:
		return QueueAgeBucket7To30Days
	default:
		return QueueAgeBucket31Plus
	}
}

// queueReadinessState derives the item readiness. Failing error-mode checks
// or a failed run block the item; missing, pending, incomplete or unknown
// evidence is never ready.
func queueReadinessState(item *QueueItem, snap *QueueSnapshotFact, run *QueueRunFact) string {
	if item.Checks.Error > 0 {
		return QueueStateBlocked
	}
	if run != nil && run.State == string(review.StateFailed) {
		return QueueStateBlocked
	}
	unknown := run == nil ||
		!queueRunCompleted(run) ||
		!snap.Complete ||
		len(snap.IncompleteReasons) > 0 ||
		len(run.IncompleteReasons) > 0 ||
		item.Checks.Unknown > 0 ||
		item.CoverageState == QueueCoverageMissing ||
		item.RiskSource == QueueRiskSourceDefaultIncomplete
	if unknown {
		return QueueStateUnknown
	}
	attention := item.Checks.Warning > 0 ||
		item.Checks.ErrorIgnored > 0 ||
		item.StaleHead ||
		item.RiskLevel >= review.MergeRiskLevelModerate ||
		item.Verdict == string(review.VerdictNeedsAttention) ||
		item.AgeBucket == QueueAgeBucket7To30Days ||
		item.AgeBucket == QueueAgeBucket31Plus ||
		item.CoverageState == QueueCoveragePartial
	if attention {
		return QueueStateAttention
	}
	return QueueStateReady
}

// QueueSavedView is one persisted workspace queue filter preset.
type QueueSavedView struct {
	ID          ID           `json:"id"`
	WorkspaceID ID           `json:"workspaceId"`
	Name        string       `json:"name"`
	Filters     QueueFilters `json:"filters"`
	CreatedBy   string       `json:"createdBy"`
	ActorID     ID           `json:"actorId,omitempty"`
	CreatedAt   time.Time    `json:"createdAt"`
}

// Validate ensures the saved view fields are populated and bounded.
func (v *QueueSavedView) Validate() error {
	if v == nil {
		return ErrInvalidInput
	}
	if strings.TrimSpace(string(v.ID)) == "" {
		return ErrInvalidInput
	}
	if strings.TrimSpace(string(v.WorkspaceID)) == "" {
		return ErrInvalidInput
	}
	name := strings.TrimSpace(v.Name)
	if name == "" || len(name) > MaxQueueViewNameBytes {
		return ErrInvalidInput
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return ErrInvalidInput
		}
	}
	if err := v.Filters.Validate(); err != nil {
		return ErrInvalidInput
	}
	if strings.TrimSpace(v.CreatedBy) == "" || len(v.CreatedBy) > MaxQueueViewCreatedByBytes {
		return ErrInvalidInput
	}
	return nil
}

// QueueViewStore is the additive persistence surface for workspace queue
// saved views (R30-19). It is separate from the main Store interface so
// existing store implementations and test fakes do not need to support it;
// the API server detects support with a type assertion.
type QueueViewStore interface {
	// ListQueueViews returns every saved view stored for one workspace,
	// ordered by name ascending then ID ascending.
	ListQueueViews(ctx context.Context, workspaceID ID) ([]*QueueSavedView, error)
	// CreateQueueView inserts one saved view and returns the stored row. It
	// returns ErrDuplicate when the workspace already has a view with the
	// same name, and ErrInvalidInput when the workspace view bound is
	// reached.
	CreateQueueView(ctx context.Context, view *QueueSavedView) (*QueueSavedView, error)
	// DeleteQueueView removes one saved view owned by the workspace. It
	// returns ErrNotFound when no such view exists.
	DeleteQueueView(ctx context.Context, workspaceID, viewID ID) error
}

// QueueFactSource is the read surface CollectQueueInput needs. Stores that
// also implement ListSnapshotsMeta are preferred so large patch payloads are
// never loaded for queue building.
type QueueFactSource interface {
	ListRepositories(ctx context.Context, workspaceID ID) ([]*Repository, error)
	ListRunsBySnapshot(ctx context.Context, snapshotID ID) ([]*Run, error)
}

type queueSnapshotLister interface {
	ListSnapshots(ctx context.Context, repositoryID ID) ([]*Snapshot, error)
}

type queueSnapshotMetaLister interface {
	ListSnapshotsMeta(ctx context.Context, repositoryID ID) ([]*Snapshot, error)
}

// CollectQueueInput gathers bounded queue facts for one workspace, optionally
// narrowed to the given repository IDs (empty means every repository in the
// workspace). It prefers metadata-only snapshot listing when the store
// supports it. The result feeds BuildQueue so every store path returns equal
// queues.
func CollectQueueInput(ctx context.Context, src QueueFactSource, workspaceID ID, onlyRepositories []ID) (*QueueInput, error) {
	repos, err := src.ListRepositories(ctx, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list repositories: %w", err)
	}
	allowed := make(map[ID]bool, len(onlyRepositories))
	for _, id := range onlyRepositories {
		allowed[id] = true
	}
	in := &QueueInput{}
	for _, repo := range repos {
		if len(allowed) > 0 && !allowed[repo.ID] {
			continue
		}
		var snaps []*Snapshot
		if ml, ok := src.(queueSnapshotMetaLister); ok {
			snaps, err = ml.ListSnapshotsMeta(ctx, repo.ID)
		} else if ls, ok := src.(queueSnapshotLister); ok {
			snaps, err = ls.ListSnapshots(ctx, repo.ID)
		} else {
			return nil, errors.New("store cannot list snapshots")
		}
		if err != nil {
			return nil, fmt.Errorf("list snapshots for %s: %w", repo.FullName, err)
		}
		for _, sn := range snaps {
			in.Snapshots = append(in.Snapshots, QueueSnapshotFact{
				ID:                sn.ID,
				RepositoryID:      sn.RepositoryID,
				Repository:        repo.FullName,
				PullRequestNumber: sn.PullRequestNumber,
				PRTitle:           sn.PRTitle,
				PRAuthor:          sn.PRAuthor,
				Head:              sn.Head,
				Base:              sn.Base,
				Complete:          sn.Complete,
				IncompleteReasons: sn.IncompleteReasons,
				CreatedAt:         sn.CreatedAt,
			})
			runs, err := src.ListRunsBySnapshot(ctx, sn.ID)
			if err != nil {
				return nil, fmt.Errorf("list runs for snapshot %s: %w", sn.ID, err)
			}
			for _, run := range runs {
				in.Runs = append(in.Runs, QueueRunFact{
					ID:                run.ID,
					SnapshotID:        run.SnapshotID,
					State:             string(run.State),
					Verdict:           string(run.Verdict),
					CreatedAt:         run.CreatedAt,
					Coverage:          run.Coverage,
					IncompleteReasons: run.IncompleteReasons,
					MergeRisk:         run.MergeRisk,
					PreMergeChecks:    run.PreMergeChecks,
				})
			}
		}
	}
	return in, nil
}
