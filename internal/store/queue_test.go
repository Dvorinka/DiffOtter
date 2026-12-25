package store

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

var queueTestRef = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func queueTestSnapshot(id ID, repo ID, repoName string, pr int64, author string, createdAt time.Time) QueueSnapshotFact {
	return QueueSnapshotFact{
		ID:                id,
		RepositoryID:      repo,
		Repository:        repoName,
		PullRequestNumber: pr,
		PRTitle:           "PR " + string(id),
		PRAuthor:          author,
		Head:              strings.Repeat("a", 40),
		Base:              strings.Repeat("b", 40),
		Complete:          true,
		CreatedAt:         createdAt,
	}
}

func queueTestRun(id ID, snapID ID, state, verdict string, createdAt time.Time) QueueRunFact {
	return QueueRunFact{
		ID:         id,
		SnapshotID: snapID,
		State:      state,
		Verdict:    verdict,
		CreatedAt:  createdAt,
		Coverage:   &review.Coverage{FilesSeen: 1, FilesAnalyzed: 1, Skipped: []review.SkippedFile{}},
	}
}

func TestBuildQueueEmptyScope(t *testing.T) {
	q, err := BuildQueue(QueueInput{})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if !q.IsEmpty || q.Total != 0 || len(q.Items) != 0 {
		t.Fatalf("empty queue = %+v", q)
	}
	if q.AgeReference != "" || q.AgeReferenceSource != "none" {
		t.Fatalf("empty age reference = %q/%q", q.AgeReference, q.AgeReferenceSource)
	}
}

func TestBuildQueueInvalidFilters(t *testing.T) {
	cases := []QueueFilters{
		{MinRiskLevel: 6},
		{RiskLevel: -1},
		{MinRiskLevel: 4, RiskLevel: 2},
		{State: "bogus"},
		{AuthorAssociation: "alice"},
		{Repository: "no-slash"},
		{Repository: "/repo"},
		{Repository: strings.Repeat("o", 100) + "/" + strings.Repeat("r", 150)},
	}
	for _, f := range cases {
		if _, err := BuildQueue(QueueInput{Filters: f}); err == nil {
			t.Fatalf("filters %+v accepted, want error", f)
		}
	}
	if _, err := BuildQueue(QueueInput{Filters: QueueFilters{MinRiskLevel: 3, State: QueueStateBlocked, Repository: "octo/repo", AuthorAssociation: QueueAuthorReturning}}); err != nil {
		t.Fatalf("valid filters rejected: %v", err)
	}
}

func TestBuildQueueLatestSnapshotPerPullRequest(t *testing.T) {
	old := queueTestSnapshot("s_old", "r1", "octo/repo", 7, "alice", queueTestRef.Add(-2*time.Hour))
	neu := queueTestSnapshot("s_new", "r1", "octo/repo", 7, "alice", queueTestRef.Add(-1*time.Hour))
	other := queueTestSnapshot("s_other", "r1", "octo/repo", 8, "bob", queueTestRef.Add(-30*time.Minute))
	in := QueueInput{
		Snapshots: []QueueSnapshotFact{old, neu, other},
		Runs: []QueueRunFact{
			queueTestRun("run_old", "s_old", string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-2*time.Hour)),
			queueTestRun("run_new", "s_new", string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-1*time.Hour)),
			queueTestRun("run_other", "s_other", string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-30*time.Minute)),
		},
	}
	q, err := BuildQueue(in)
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if q.Total != 2 {
		t.Fatalf("total = %d, want 2 (one item per PR)", q.Total)
	}
	for _, item := range q.Items {
		if item.PullRequestNumber == 7 && item.SnapshotID != "s_new" {
			t.Fatalf("PR 7 item snapshot = %q, want s_new", item.SnapshotID)
		}
		if item.PullRequestNumber == 7 && item.RunID != "run_new" {
			t.Fatalf("PR 7 item run = %q, want run_new", item.RunID)
		}
	}
}

func TestBuildQueueStoredRiskRanksHighest(t *testing.T) {
	mk := func(id ID, pr int64, level int, score int) (QueueSnapshotFact, QueueRunFact) {
		s := queueTestSnapshot(id, "r1", "octo/repo", pr, "alice", queueTestRef.Add(-time.Hour))
		r := queueTestRun(ID("run_"+string(id)), id, string(review.StateCompleted), string(review.VerdictNeedsAttention), queueTestRef.Add(-time.Hour))
		r.MergeRisk = &review.MergeRisk{Level: level, LevelName: review.MergeRiskLevelName(level), Score: score, Reasons: []string{"stored reason"}}
		return s, r
	}
	s1, r1 := mk("s_critical", 1, review.MergeRiskLevelCritical, 12)
	s2, r2 := mk("s_minimal", 2, review.MergeRiskLevelMinimal, 0)
	s3, r3 := mk("s_high", 3, review.MergeRiskLevelHigh, 8)
	q, err := BuildQueue(QueueInput{Snapshots: []QueueSnapshotFact{s1, s2, s3}, Runs: []QueueRunFact{r1, r2, r3}})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if q.Items[0].SnapshotID != "s_critical" || q.Items[1].SnapshotID != "s_high" || q.Items[2].SnapshotID != "s_minimal" {
		t.Fatalf("order = %v", []string{q.Items[0].SnapshotID, q.Items[1].SnapshotID, q.Items[2].SnapshotID})
	}
	if q.Items[0].RiskSource != QueueRiskSourceStored || q.Items[0].RiskScore != 12 {
		t.Fatalf("stored risk not carried: %+v", q.Items[0])
	}
	if len(q.Items[0].RiskReasons) != 1 || q.Items[0].RiskReasons[0] != "stored reason" {
		t.Fatalf("risk reasons = %v", q.Items[0].RiskReasons)
	}
	if q.Items[0].Rank != 1 || q.Items[2].Rank != 3 {
		t.Fatalf("ranks = %d/%d", q.Items[0].Rank, q.Items[2].Rank)
	}
}

func TestBuildQueueDefaultRiskNeverLowWhenIncomplete(t *testing.T) {
	// Completed clean run on a complete snapshot without stored risk derives
	// low from facts; an incomplete snapshot defaults high.
	cleanSnap := queueTestSnapshot("s_clean", "r1", "octo/repo", 1, "alice", queueTestRef.Add(-time.Hour))
	cleanRun := queueTestRun("run_clean", "s_clean", string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-time.Hour))
	incSnap := queueTestSnapshot("s_inc", "r1", "octo/repo", 2, "alice", queueTestRef.Add(-time.Hour))
	incSnap.Complete = false
	incSnap.IncompleteReasons = []string{"patch unavailable"}
	incRun := queueTestRun("run_inc", "s_inc", string(review.StateIncomplete), string(review.VerdictUnknown), queueTestRef.Add(-time.Hour))
	noRunSnap := queueTestSnapshot("s_norun", "r1", "octo/repo", 3, "alice", queueTestRef.Add(-time.Hour))

	q, err := BuildQueue(QueueInput{Snapshots: []QueueSnapshotFact{cleanSnap, incSnap, noRunSnap}, Runs: []QueueRunFact{cleanRun, incRun}})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	bySnap := map[string]QueueItem{}
	for _, item := range q.Items {
		bySnap[item.SnapshotID] = item
	}
	if bySnap["s_clean"].RiskSource != QueueRiskSourceDefaultFacts || bySnap["s_clean"].RiskLevel != review.MergeRiskLevelLow {
		t.Fatalf("clean default = %+v", bySnap["s_clean"])
	}
	if bySnap["s_inc"].RiskSource != QueueRiskSourceDefaultIncomplete || bySnap["s_inc"].RiskLevel != review.MergeRiskLevelHigh {
		t.Fatalf("incomplete default = %+v", bySnap["s_inc"])
	}
	if bySnap["s_norun"].RiskLevel != review.MergeRiskLevelHigh || bySnap["s_norun"].State != QueueStateUnknown {
		t.Fatalf("no-run item = %+v", bySnap["s_norun"])
	}
	// Incomplete and unknown items are never ready.
	for _, item := range q.Items {
		if item.SnapshotID != "s_clean" && item.State == QueueStateReady {
			t.Fatalf("item %s unexpectedly ready: %+v", item.SnapshotID, item)
		}
	}
}

func TestBuildQueueReadinessStates(t *testing.T) {
	mk := func(id ID, pr int64) (QueueSnapshotFact, QueueRunFact) {
		s := queueTestSnapshot(id, "r1", "octo/repo", pr, "alice", queueTestRef.Add(-time.Hour))
		r := queueTestRun(ID("run_"+string(id)), id, string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-time.Hour))
		r.MergeRisk = &review.MergeRisk{Level: review.MergeRiskLevelMinimal, LevelName: "Minimal", Score: 0}
		return s, r
	}

	// blocked: error-mode check violation.
	sB, rB := mk("s_blocked", 1)
	rB.PreMergeChecks = []review.PreMergeCheckResult{{
		ID: "linked_issue", Title: "Linked issue", Kind: "linked_issue", Mode: review.PreMergeCheckModeError,
		Status: review.PreMergeCheckStatusError, Detail: "no linked issue",
	}}
	// blocked: failed run.
	sF, rF := mk("s_failed", 2)
	rF.State = string(review.StateFailed)
	// unknown: pending run.
	sP, rP := mk("s_pending", 3)
	rP.State = string(review.StatePending)
	rP.Coverage = nil
	// unknown: unknown check status.
	sU, rU := mk("s_unknown_check", 4)
	rU.PreMergeChecks = []review.PreMergeCheckResult{{
		ID: "tests", Title: "Tests", Kind: "tests_updated", Mode: review.PreMergeCheckModeWarning,
		Status: review.PreMergeCheckStatusUnknown, Detail: "incomplete run",
	}}
	// attention: warning check.
	sW, rW := mk("s_warning", 5)
	rW.PreMergeChecks = []review.PreMergeCheckResult{{
		ID: "title", Title: "Title", Kind: "pr_title", Mode: review.PreMergeCheckModeWarning,
		Status: review.PreMergeCheckStatusWarning, Detail: "title too short",
	}}
	// attention: ignored error keeps attention, not blocked.
	sI, rI := mk("s_ignored", 6)
	rI.PreMergeChecks = []review.PreMergeCheckResult{{
		ID: "linked_issue", Title: "Linked issue", Kind: "linked_issue", Mode: review.PreMergeCheckModeError,
		Status: review.PreMergeCheckStatusError, Detail: "no linked issue",
		Ignored: &review.PreMergeCheckIgnore{Reason: "tracked elsewhere", Actor: "operator", CreatedAt: queueTestRef},
	}}
	// ready: clean everything.
	sR, rR := mk("s_ready", 7)

	q, err := BuildQueue(QueueInput{
		Snapshots: []QueueSnapshotFact{sB, sF, sP, sU, sW, sI, sR},
		Runs:      []QueueRunFact{rB, rF, rP, rU, rW, rI, rR},
	})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	want := map[string]string{
		"s_blocked":       QueueStateBlocked,
		"s_failed":        QueueStateBlocked,
		"s_pending":       QueueStateUnknown,
		"s_unknown_check": QueueStateUnknown,
		"s_warning":       QueueStateAttention,
		"s_ignored":       QueueStateAttention,
		"s_ready":         QueueStateReady,
	}
	for _, item := range q.Items {
		if item.State != want[item.SnapshotID] {
			t.Fatalf("item %s state = %q, want %q", item.SnapshotID, item.State, want[item.SnapshotID])
		}
	}
	// The blocked item with an error check outranks the ready item.
	if q.Items[0].SnapshotID != "s_blocked" && q.Items[0].SnapshotID != "s_failed" {
		t.Fatalf("top item = %s, want a blocked item first", q.Items[0].SnapshotID)
	}
	for _, item := range q.Items {
		if item.SnapshotID == "s_ready" && item.Rank == 1 {
			t.Fatalf("ready item ranked first: %+v", item)
		}
	}
}

func TestBuildQueueStaleHead(t *testing.T) {
	oldSnap := queueTestSnapshot("s_old", "r1", "octo/repo", 9, "alice", queueTestRef.Add(-3*time.Hour))
	oldSnap.Head = strings.Repeat("c", 40)
	newSnap := queueTestSnapshot("s_new", "r1", "octo/repo", 9, "alice", queueTestRef.Add(-1*time.Hour))
	newSnap.Head = strings.Repeat("d", 40)
	// The only run reviews the older snapshot.
	oldRun := queueTestRun("run_old", "s_old", string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-3*time.Hour))
	oldRun.MergeRisk = &review.MergeRisk{Level: review.MergeRiskLevelLow, LevelName: "Low", Score: 1}

	q, err := BuildQueue(QueueInput{Snapshots: []QueueSnapshotFact{oldSnap, newSnap}, Runs: []QueueRunFact{oldRun}})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if q.Total != 1 {
		t.Fatalf("total = %d", q.Total)
	}
	item := q.Items[0]
	if item.SnapshotID != "s_new" {
		t.Fatalf("item snapshot = %q, want latest s_new", item.SnapshotID)
	}
	if !item.StaleHead {
		t.Fatalf("stale head not detected: %+v", item)
	}
	if item.RunID != "run_old" {
		t.Fatalf("run = %q, want latest group run run_old", item.RunID)
	}
	found := false
	for _, r := range item.Reasons {
		if r.Code == "stale_head" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no stale_head reason: %+v", item.Reasons)
	}
	if item.State == QueueStateReady {
		t.Fatalf("stale item unexpectedly ready")
	}
}

func TestBuildQueueAgeReferenceAndBuckets(t *testing.T) {
	mk := func(id ID, pr int64, age time.Duration) QueueSnapshotFact {
		return queueTestSnapshot(id, "r1", "octo/repo", pr, "alice", queueTestRef.Add(-age))
	}
	// No asOf: reference falls back to the latest recorded timestamp.
	q, err := BuildQueue(QueueInput{Snapshots: []QueueSnapshotFact{
		mk("s_fresh", 1, time.Hour),
		mk("s_old", 2, 40*24*time.Hour),
	}})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if q.AgeReferenceSource != "latest_recorded" {
		t.Fatalf("reference source = %q", q.AgeReferenceSource)
	}
	if q.AgeReference != queueTestRef.Add(-time.Hour).Format(time.RFC3339) {
		t.Fatalf("reference = %q", q.AgeReference)
	}
	bySnap := map[string]QueueItem{}
	for _, item := range q.Items {
		bySnap[item.SnapshotID] = item
	}
	if bySnap["s_fresh"].AgeBucket != QueueAgeBucket0To1Day {
		t.Fatalf("fresh bucket = %q", bySnap["s_fresh"].AgeBucket)
	}
	// s_old is 39 days older than the reference.
	if bySnap["s_old"].AgeBucket != QueueAgeBucket31Plus {
		t.Fatalf("old bucket = %q (age %d)", bySnap["s_old"].AgeBucket, bySnap["s_old"].AgeSeconds)
	}

	// Explicit asOf overrides the fallback.
	asOf := queueTestRef.Add(48 * time.Hour)
	q2, err := BuildQueue(QueueInput{Snapshots: []QueueSnapshotFact{mk("s_fresh", 1, time.Hour)}, AsOf: &asOf})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if q2.AgeReferenceSource != "as_of" || q2.AgeReference != asOf.Format(time.RFC3339) {
		t.Fatalf("asOf reference = %q/%q", q2.AgeReference, q2.AgeReferenceSource)
	}
	if q2.Items[0].AgeSeconds != int64((49*time.Hour)/time.Second) {
		t.Fatalf("age seconds = %d", q2.Items[0].AgeSeconds)
	}
	if q2.Items[0].AgeBucket != QueueAgeBucket1To3Days {
		t.Fatalf("asOf bucket = %q", q2.Items[0].AgeBucket)
	}
}

func TestBuildQueueReasonWeightsAndOrder(t *testing.T) {
	s := queueTestSnapshot("s1", "r1", "octo/repo", 1, "alice", queueTestRef.Add(-10*24*time.Hour))
	r := queueTestRun("run1", "s1", string(review.StateCompleted), string(review.VerdictNeedsAttention), queueTestRef.Add(-10*24*time.Hour))
	r.MergeRisk = &review.MergeRisk{Level: review.MergeRiskLevelCritical, LevelName: "Critical", Score: 11, Reasons: []string{"x"}}
	r.PreMergeChecks = []review.PreMergeCheckResult{
		{ID: "a", Title: "A", Kind: "pr_title", Mode: review.PreMergeCheckModeError, Status: review.PreMergeCheckStatusError, Detail: "d"},
		{ID: "b", Title: "B", Kind: "pr_title", Mode: review.PreMergeCheckModeWarning, Status: review.PreMergeCheckStatusWarning, Detail: "d"},
	}
	q, err := BuildQueue(QueueInput{Snapshots: []QueueSnapshotFact{s}, Runs: []QueueRunFact{r}, AsOf: &queueTestRef})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	item := q.Items[0]
	// Reasons sorted by weight desc then code asc.
	for i := 1; i < len(item.Reasons); i++ {
		prev, cur := item.Reasons[i-1], item.Reasons[i]
		if prev.Weight < cur.Weight {
			t.Fatalf("reasons not weight-sorted: %+v", item.Reasons)
		}
		if prev.Weight == cur.Weight && prev.Code > cur.Code {
			t.Fatalf("reasons not code-sorted: %+v", item.Reasons)
		}
	}
	sum := 0
	for _, r := range item.Reasons {
		sum += r.Weight
		if r.Detail == "" || len(r.Detail) > MaxQueueReasonDetailBytes {
			t.Fatalf("bad reason detail: %+v", r)
		}
	}
	if item.PriorityScore != sum {
		t.Fatalf("priority score %d != reason weight sum %d", item.PriorityScore, sum)
	}
	codes := map[string]bool{}
	for _, r := range item.Reasons {
		codes[r.Code] = true
	}
	for _, want := range []string{"merge_risk", "check_error", "check_warning", "age"} {
		if !codes[want] {
			t.Fatalf("missing reason %q in %+v", want, item.Reasons)
		}
	}
}

func TestBuildQueueTieBreakersDeterministic(t *testing.T) {
	// Identical facts except repository name and PR number: ordering must be
	// repository asc then PR asc then snapshot ID asc, and stable across runs.
	mk := func(id ID, repo ID, repoName string, pr int64) (QueueSnapshotFact, QueueRunFact) {
		s := queueTestSnapshot(id, repo, repoName, pr, "alice", queueTestRef.Add(-time.Hour))
		r := queueTestRun(ID("run_"+string(id)), id, string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-time.Hour))
		r.MergeRisk = &review.MergeRisk{Level: review.MergeRiskLevelLow, LevelName: "Low", Score: 2}
		return s, r
	}
	s1, r1 := mk("s_b", "r2", "octo/zeta", 5)
	s2, r2 := mk("s_a", "r1", "octo/alpha", 9)
	s3, r3 := mk("s_c", "r1", "octo/alpha", 3)
	in := QueueInput{Snapshots: []QueueSnapshotFact{s1, s2, s3}, Runs: []QueueRunFact{r1, r2, r3}}
	first, err := BuildQueue(in)
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	want := []string{"s_c", "s_a", "s_b"} // alpha#3, alpha#9, zeta#5
	for i, id := range want {
		if first.Items[i].SnapshotID != id {
			t.Fatalf("order[%d] = %q, want %q (all: %v)", i, first.Items[i].SnapshotID, id, first.Items)
		}
	}
	// Shuffled input produces the identical queue.
	in.Snapshots = []QueueSnapshotFact{s3, s1, s2}
	in.Runs = []QueueRunFact{r3, r1, r2}
	second, err := BuildQueue(in)
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	for i := range first.Items {
		if !reflect.DeepEqual(first.Items[i], second.Items[i]) {
			t.Fatalf("non-deterministic item %d: %+v vs %+v", i, first.Items[i], second.Items[i])
		}
	}
}

func TestBuildQueueFilters(t *testing.T) {
	mk := func(id ID, pr int64, level int, state string) (QueueSnapshotFact, QueueRunFact) {
		s := queueTestSnapshot(id, "r1", "octo/repo", pr, "alice", queueTestRef.Add(-time.Hour))
		r := queueTestRun(ID("run_"+string(id)), id, string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-time.Hour))
		r.MergeRisk = &review.MergeRisk{Level: level, LevelName: review.MergeRiskLevelName(level), Score: level}
		if state == QueueStateBlocked {
			r.PreMergeChecks = []review.PreMergeCheckResult{{
				ID: "x", Title: "X", Kind: "pr_title", Mode: review.PreMergeCheckModeError,
				Status: review.PreMergeCheckStatusError, Detail: "d",
			}}
		}
		return s, r
	}
	s1, r1 := mk("s_low", 1, review.MergeRiskLevelLow, QueueStateReady)
	s2, r2 := mk("s_high", 2, review.MergeRiskLevelHigh, QueueStateAttention)
	s3, r3 := mk("s_crit", 3, review.MergeRiskLevelCritical, QueueStateBlocked)
	base := QueueInput{Snapshots: []QueueSnapshotFact{s1, s2, s3}, Runs: []QueueRunFact{r1, r2, r3}}

	q, err := BuildQueue(base)
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if q.Total != 3 {
		t.Fatalf("unfiltered total = %d", q.Total)
	}

	in := base
	in.Filters = QueueFilters{MinRiskLevel: review.MergeRiskLevelHigh}
	q, err = BuildQueue(in)
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if q.Total != 2 {
		t.Fatalf("minRiskLevel total = %d, want 2", q.Total)
	}

	in.Filters = QueueFilters{RiskLevel: review.MergeRiskLevelCritical}
	q, err = BuildQueue(in)
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if q.Total != 1 || q.Items[0].SnapshotID != "s_crit" {
		t.Fatalf("riskLevel filter = %+v", q.Items)
	}

	in.Filters = QueueFilters{State: QueueStateBlocked}
	q, err = BuildQueue(in)
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if q.Total != 1 || q.Items[0].SnapshotID != "s_crit" {
		t.Fatalf("state filter = %+v", q.Items)
	}

	in.Filters = QueueFilters{Repository: "octo/other"}
	q, err = BuildQueue(in)
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if !q.IsEmpty || q.Total != 0 {
		t.Fatalf("repository filter = %+v", q)
	}

	in.Filters = QueueFilters{Repository: "octo/repo", State: QueueStateReady}
	q, err = BuildQueue(in)
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if q.Total != 1 || q.Items[0].SnapshotID != "s_low" {
		t.Fatalf("combined filter = %+v", q.Items)
	}
}

func TestBuildQueueAuthorAssociation(t *testing.T) {
	// alice has an older snapshot in the same repo: her newer PR is
	// "returning", the older one is "first_time". bob has no prior snapshot.
	oldAlice := queueTestSnapshot("s_alice_old", "r1", "octo/repo", 1, "alice", queueTestRef.Add(-48*time.Hour))
	newAlice := queueTestSnapshot("s_alice_new", "r1", "octo/repo", 2, "alice", queueTestRef.Add(-time.Hour))
	bob := queueTestSnapshot("s_bob", "r1", "octo/repo", 3, "bob", queueTestRef.Add(-2*time.Hour))
	// Same author in a different repository does not count.
	otherRepo := queueTestSnapshot("s_alice_other", "r2", "octo/other", 4, "alice", queueTestRef.Add(-72*time.Hour))
	noAuthor := queueTestSnapshot("s_noauthor", "r1", "octo/repo", 5, "", queueTestRef.Add(-3*time.Hour))
	runs := []QueueRunFact{
		queueTestRun("run1", "s_alice_old", string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-48*time.Hour)),
		queueTestRun("run2", "s_alice_new", string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-time.Hour)),
		queueTestRun("run3", "s_bob", string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-2*time.Hour)),
		queueTestRun("run4", "s_alice_other", string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-72*time.Hour)),
		queueTestRun("run5", "s_noauthor", string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-3*time.Hour)),
	}
	q, err := BuildQueue(QueueInput{Snapshots: []QueueSnapshotFact{oldAlice, newAlice, bob, otherRepo, noAuthor}, Runs: runs})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	want := map[string]string{
		"s_alice_old":   QueueAuthorFirstTime,
		"s_alice_new":   QueueAuthorReturning,
		"s_bob":         QueueAuthorFirstTime,
		"s_alice_other": QueueAuthorFirstTime,
		"s_noauthor":    QueueAuthorUnknown,
	}
	for _, item := range q.Items {
		if item.AuthorAssociation != want[item.SnapshotID] {
			t.Fatalf("item %s association = %q, want %q", item.SnapshotID, item.AuthorAssociation, want[item.SnapshotID])
		}
	}

	// Filtering by association works.
	in := QueueInput{Snapshots: []QueueSnapshotFact{oldAlice, newAlice, bob, otherRepo, noAuthor}, Runs: runs,
		Filters: QueueFilters{AuthorAssociation: QueueAuthorReturning}}
	q, err = BuildQueue(in)
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if q.Total != 1 || q.Items[0].SnapshotID != "s_alice_new" {
		t.Fatalf("association filter = %+v", q.Items)
	}
}

func TestBuildQueueNoAuthorInfluence(t *testing.T) {
	// Two items with identical facts except the author name must tie exactly
	// and never mention the author in reasons.
	mk := func(id ID, pr int64, author string) (QueueSnapshotFact, QueueRunFact) {
		s := queueTestSnapshot(id, "r1", "octo/repo", pr, author, queueTestRef.Add(-time.Hour))
		r := queueTestRun(ID("run_"+string(id)), id, string(review.StateCompleted), string(review.VerdictNeedsAttention), queueTestRef.Add(-time.Hour))
		r.MergeRisk = &review.MergeRisk{Level: review.MergeRiskLevelModerate, LevelName: "Moderate", Score: 5, Reasons: []string{"size"}}
		return s, r
	}
	s1, r1 := mk("s_a", 1, "alice")
	s2, r2 := mk("s_b", 2, "zzz-top-contributor")
	q, err := BuildQueue(QueueInput{Snapshots: []QueueSnapshotFact{s1, s2}, Runs: []QueueRunFact{r1, r2}})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if q.Items[0].PriorityScore != q.Items[1].PriorityScore || q.Items[0].RiskScore != q.Items[1].RiskScore {
		t.Fatalf("author influenced score: %+v vs %+v", q.Items[0], q.Items[1])
	}
	// Tie broken by PR number ascending, not by author name.
	if q.Items[0].PullRequestNumber != 1 {
		t.Fatalf("tie-break order = %+v", q.Items)
	}
	for _, item := range q.Items {
		for _, r := range item.Reasons {
			if strings.Contains(r.Detail, "alice") || strings.Contains(r.Detail, "zzz-top") {
				t.Fatalf("author leaked into reason: %+v", r)
			}
		}
		if strings.Contains(item.Title, "alice") {
			t.Fatalf("unexpected title")
		}
	}
}

func TestBuildQueueBoundCapAndTruncation(t *testing.T) {
	var snaps []QueueSnapshotFact
	var runs []QueueRunFact
	for i := 0; i < MaxQueueItems+50; i++ {
		id := ID(strings.Repeat("s", 1) + string(rune('a'+i%26)) + string(rune('a'+i/26)))
		s := queueTestSnapshot(id, "r1", "octo/repo", int64(i+1), "alice", queueTestRef.Add(-time.Duration(i)*time.Minute))
		r := queueTestRun(ID("run_"+string(id)), id, string(review.StateCompleted), string(review.VerdictClean), queueTestRef.Add(-time.Duration(i)*time.Minute))
		r.MergeRisk = &review.MergeRisk{Level: review.MergeRiskLevelLow, LevelName: "Low", Score: 1}
		snaps = append(snaps, s)
		runs = append(runs, r)
	}
	q, err := BuildQueue(QueueInput{Snapshots: snaps, Runs: runs})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if !q.Truncated {
		t.Fatalf("expected truncation flag")
	}
	if q.Total != MaxQueueItems {
		t.Fatalf("total = %d, want cap %d", q.Total, MaxQueueItems)
	}
	// The newest 200 PRs are kept (deterministic selection).
	for _, item := range q.Items {
		if item.PullRequestNumber > int64(MaxQueueItems) {
			t.Fatalf("item PR %d outside the newest window", item.PullRequestNumber)
		}
	}

	// Input bounding: more snapshot facts than the input cap truncates
	// deterministically and flags InputTruncated.
	big := QueueInput{}
	for i := 0; i < MaxQueueInputSnapshots+10; i++ {
		big.Snapshots = append(big.Snapshots, queueTestSnapshot(ID(strings.Repeat("x", 1)+string(rune('a'+i%26))+string(rune('a'+(i/26)%26))+string(rune('a'+i/676))), "r1", "octo/repo", int64(i+1), "alice", queueTestRef.Add(-time.Duration(i)*time.Minute)))
	}
	q2, err := BuildQueue(big)
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if !q2.InputTruncated {
		t.Fatalf("expected input truncation flag")
	}
}

func TestBuildQueueAgeNeverWallClock(t *testing.T) {
	// With no timestamps at all there is no reference and ages stay unknown.
	s := queueTestSnapshot("s1", "r1", "octo/repo", 1, "alice", time.Time{})
	q, err := BuildQueue(QueueInput{Snapshots: []QueueSnapshotFact{s}})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}
	if q.AgeReference != "" || q.AgeReferenceSource != "none" {
		t.Fatalf("reference = %q/%q", q.AgeReference, q.AgeReferenceSource)
	}
	if q.Items[0].AgeBucket != QueueAgeBucketUnknown || q.Items[0].AgeSeconds != 0 {
		t.Fatalf("age = %q/%d", q.Items[0].AgeBucket, q.Items[0].AgeSeconds)
	}
}

func TestQueueSavedViewValidate(t *testing.T) {
	valid := &QueueSavedView{
		ID: "v1", WorkspaceID: "w1", Name: "Needs attention",
		Filters:   QueueFilters{State: QueueStateAttention, MinRiskLevel: 3},
		CreatedBy: "operator",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid view rejected: %v", err)
	}
	cases := []*QueueSavedView{
		{ID: "", WorkspaceID: "w1", Name: "x", CreatedBy: "op"},
		{ID: "v1", WorkspaceID: "", Name: "x", CreatedBy: "op"},
		{ID: "v1", WorkspaceID: "w1", Name: "", CreatedBy: "op"},
		{ID: "v1", WorkspaceID: "w1", Name: strings.Repeat("n", MaxQueueViewNameBytes+1), CreatedBy: "op"},
		{ID: "v1", WorkspaceID: "w1", Name: "bad\nname", CreatedBy: "op"},
		{ID: "v1", WorkspaceID: "w1", Name: "x", Filters: QueueFilters{State: "bogus"}, CreatedBy: "op"},
		{ID: "v1", WorkspaceID: "w1", Name: "x", CreatedBy: ""},
		{ID: "v1", WorkspaceID: "w1", Name: "x", CreatedBy: strings.Repeat("a", MaxQueueViewCreatedByBytes+1)},
	}
	for i, v := range cases {
		if err := v.Validate(); err == nil {
			t.Fatalf("case %d accepted, want error", i)
		}
	}
}
