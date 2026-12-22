package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

// fixtureTime is a fixed timestamp for constructing valid runs in tests.
var fixtureTime = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

// loadRun reads a run fixture and returns it plus its raw bytes so the test can
// assert byte-for-byte JSON round-trips.
func loadRun(t *testing.T, name string) (*Run, []byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var r Run
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return &r, data
}

// TestRunStateFixtures validates and round-trips every terminal and in-flight
// run state the inbox must surface. Pending runs carry no incomplete reasons
// or coverage because the worker has not executed them yet.
func TestRunStateFixtures(t *testing.T) {
	cases := []struct {
		file      string
		state     State
		reasonLen int
	}{
		{"run_pending.json", StatePending, 0},
		{"run_incomplete.json", StateIncomplete, 1},
		{"run_failed.json", StateFailed, 1},
		{"run_canceled.json", StateCanceled, 1},
		{"run_superseded.json", StateSuperseded, 1},
		{"run_completed_needs_attention.json", StateCompleted, 0},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			r, raw := loadRun(t, tc.file)
			if r.State != tc.state {
				t.Fatalf("state = %s, want %s", r.State, tc.state)
			}
			if len(r.IncompleteReasons) != tc.reasonLen {
				t.Fatalf("incompleteReasons len = %d, want %d", len(r.IncompleteReasons), tc.reasonLen)
			}
			if err := r.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			// The stored run must be representable with the engine state verbatim.
			if got := ToAPIState(review.State(r.State)); got != r.State {
				t.Fatalf("ToAPIState(%q) = %q, want %q", r.State, got, r.State)
			}
			back, err := FromAPIState(r.State)
			if err != nil {
				t.Fatalf("FromAPIState: %v", err)
			}
			if back != review.State(r.State) {
				t.Fatalf("FromAPIState(%q) = %q, want %q", r.State, back, r.State)
			}
			round, err := json.Marshal(r)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			// Compare semantically: fixtures are pretty-printed, marshaling is
			// compact, so compare the parsed JSON rather than raw bytes.
			var want, got any
			if err := json.Unmarshal(raw, &want); err != nil {
				t.Fatalf("unmarshal fixture: %v", err)
			}
			if err := json.Unmarshal(round, &got); err != nil {
				t.Fatalf("unmarshal round trip: %v", err)
			}
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("round trip changed JSON:\n want %s\n got  %s", raw, round)
			}
		})
	}
}

// TestRunStateInvariants asserts the state/verdict/reason matrix directly so a
// future change cannot let a terminal state claim a verdict or a queued run
// claim reasons it does not have.
func TestRunStateInvariants(t *testing.T) {
	base := func() Run {
		return Run{
			ID:              "r1",
			SnapshotID:      "s1",
			PolicyRevision:  "p1",
			State:           StatePending,
			Verdict:         VerdictUnknown,
			CreatedAt:       fixtureTime,
			FindingsCount:   0,
			SuppressedCount: 0,
		}
	}
	valid := []struct {
		name string
		mut  func(*Run)
	}{
		{"pending no reasons", func(r *Run) { r.State = StatePending }},
		{"incomplete reason", func(r *Run) { r.State = StateIncomplete; r.IncompleteReasons = []string{"gap"} }},
		{"failed reason", func(r *Run) { r.State = StateFailed; r.IncompleteReasons = []string{"boom"} }},
		{"canceled reason", func(r *Run) { r.State = StateCanceled; r.IncompleteReasons = []string{"suspended"} }},
		{"superseded reason", func(r *Run) { r.State = StateSuperseded; r.IncompleteReasons = []string{"newer"} }},
		{"completed clean", func(r *Run) { r.State = StateCompleted; r.Verdict = VerdictClean }},
		{"completed needs attention", func(r *Run) { r.State = StateCompleted; r.Verdict = VerdictNeedsAttention }},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			r := base()
			tc.mut(&r)
			if err := r.Validate(); err != nil {
				t.Fatalf("expected valid, got: %v", err)
			}
		})
	}
	invalid := []struct {
		name string
		mut  func(*Run)
	}{
		{"pending with concrete verdict", func(r *Run) { r.State = StatePending; r.Verdict = VerdictClean }},
		{"incomplete with concrete verdict", func(r *Run) {
			r.State = StateIncomplete
			r.Verdict = VerdictNeedsAttention
			r.IncompleteReasons = []string{"gap"}
		}},
		{"incomplete without reason", func(r *Run) { r.State = StateIncomplete }},
		{"failed without reason", func(r *Run) { r.State = StateFailed }},
		{"canceled without reason", func(r *Run) { r.State = StateCanceled }},
		{"superseded without reason", func(r *Run) { r.State = StateSuperseded }},
		{"completed unknown verdict", func(r *Run) { r.State = StateCompleted; r.Verdict = VerdictUnknown }},
		{"completed with reasons", func(r *Run) { r.State = StateCompleted; r.Verdict = VerdictClean; r.IncompleteReasons = []string{"x"} }},
		{"bogus state", func(r *Run) { r.State = State("bogus") }},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			r := base()
			tc.mut(&r)
			if err := r.Validate(); err == nil {
				t.Fatalf("expected validation error, got nil")
			}
		})
	}
}

// TestNewestAndHistoricalSelection mirrors the CLI newest/historical listing
// contract: for one pull request the newest snapshot is marked latest and the
// older one is historical with its own terminal run. Both must serialize with
// their own state and run so an inbox can show history alongside the head.
func TestNewestAndHistoricalSelection(t *testing.T) {
	oldRun, _ := loadRun(t, "run_superseded.json")
	newRun, _ := loadRun(t, "run_pending.json")

	oldRevision := &PullRequestRevision{
		SnapshotID:        "s-old",
		RepositoryID:      "r1",
		PullRequestNumber: 42,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "2222222222222222222222222222222222222222",
		Mode:              ModeBase,
		PatchDigest:       "sha256:old",
		Complete:          false,
		IncompleteReasons: []string{"patch not fetched in shadow mode"},
		LatestRun:         &RunSummary{ID: oldRun.ID, State: oldRun.State, Verdict: oldRun.Verdict, CreatedAt: oldRun.CreatedAt},
	}
	newRevision := &PullRequestRevision{
		SnapshotID:        "s-new",
		RepositoryID:      "r1",
		PullRequestNumber: 42,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "3333333333333333333333333333333333333333",
		Mode:              ModeBase,
		PatchDigest:       "sha256:new",
		Complete:          true,
		LatestRun:         &RunSummary{ID: newRun.ID, State: newRun.State, Verdict: newRun.Verdict, CreatedAt: newRun.CreatedAt},
	}

	page := PullRequestRevisionPage{Revisions: []*PullRequestRevision{oldRevision, newRevision}, Count: 2}
	if page.Count != len(page.Revisions) {
		t.Fatalf("count = %d, want %d", page.Count, len(page.Revisions))
	}
	// The newest revision must be the one whose latest run is not superseded.
	latest := page.Revisions[len(page.Revisions)-1]
	if latest.LatestRun.State != StatePending {
		t.Fatalf("newest latestRun state = %s, want pending", latest.LatestRun.State)
	}
	if page.Revisions[0].LatestRun.State != StateSuperseded {
		t.Fatalf("historical latestRun state = %s, want superseded", page.Revisions[0].LatestRun.State)
	}
	// The newest revision is complete; the historical one is incomplete.
	if !latest.Complete {
		t.Fatal("newest revision should be complete")
	}
	if latest.Complete && len(latest.IncompleteReasons) != 0 {
		t.Fatalf("complete newest revision should not carry incompleteReasons: %v", latest.IncompleteReasons)
	}
	// Round-trip the whole page so the inbox contract is stable.
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatalf("marshal page: %v", err)
	}
	var again PullRequestRevisionPage
	if err := json.Unmarshal(raw, &again); err != nil {
		t.Fatalf("unmarshal page: %v", err)
	}
	if again.Count != 2 || len(again.Revisions) != 2 {
		t.Fatalf("round trip count/len = %d/%d", again.Count, len(again.Revisions))
	}
	if again.Revisions[1].LatestRun.ID != newRun.ID {
		t.Fatalf("round trip lost newest run id: %q", again.Revisions[1].LatestRun.ID)
	}
}

// TestEmptyInbox covers the empty inbox state: a valid page with zero
// revisions and a zero count that round-trips without a spurious cursor.
func TestEmptyInbox(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "revisions_page_empty.json"))
	if err != nil {
		t.Fatalf("read empty page: %v", err)
	}
	var page PullRequestRevisionPage
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatalf("parse empty page: %v", err)
	}
	if page.Count != 0 || len(page.Revisions) != 0 {
		t.Fatalf("empty page count/len = %d/%d", page.Count, len(page.Revisions))
	}
	if page.NextCursor != "" {
		t.Fatalf("empty page nextCursor = %q, want empty", page.NextCursor)
	}
	if !json.Valid(data) {
		t.Fatalf("empty page not valid JSON")
	}
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatalf("marshal empty page: %v", err)
	}
	var again PullRequestRevisionPage
	if err := json.Unmarshal(raw, &again); err != nil {
		t.Fatalf("unmarshal empty page: %v", err)
	}
	if again.Count != 0 || len(again.Revisions) != 0 {
		t.Fatalf("round trip empty count/len = %d/%d", again.Count, len(again.Revisions))
	}
}

// TestDeniedCrossRepository covers the denied inbox state: a 403 problem detail
// for a resource outside the caller's workspace must be a forbidden problem
// that unwraps to ErrForbidden and renders with the offending instance.
func TestDeniedCrossRepository(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "problem_forbidden.json"))
	if err != nil {
		t.Fatalf("read forbidden problem: %v", err)
	}
	var p Problem
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatalf("parse forbidden problem: %v", err)
	}
	if p.Status != 403 {
		t.Fatalf("status = %d, want 403", p.Status)
	}
	if p.Instance != "/v1/repos/octo/listed/pulls" {
		t.Fatalf("instance = %q", p.Instance)
	}
	if !IsForbidden(&p) {
		t.Fatal("expected IsForbidden to be true")
	}
	if !IsForbidden(&p) {
		t.Fatal("expected IsForbidden to be true")
	}
	// A fresh forbidden constructor must also unwrap, matching the contract.
	fresh := Forbidden("/v1/repos/octo/listed/pulls", "denied")
	if !IsForbidden(fresh) {
		t.Fatal("expected constructed Forbidden to unwrap to ErrForbidden")
	}
	if fresh.Status != 403 || fresh.Title != "Forbidden" {
		t.Fatalf("constructed Forbidden = %+v", fresh)
	}
	// Cross-repo denial must not be reported as not-found or unauthorized.
	if IsNotFound(fresh) || IsUnauthorized(fresh) {
		t.Fatalf("Forbidden misclassified: notFound=%v unauthorized=%v", IsNotFound(fresh), IsUnauthorized(fresh))
	}
}
