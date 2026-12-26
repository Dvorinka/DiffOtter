package publish

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// fakeStore is an in-memory publish.Store with the same claim semantics as
// the Postgres store: one active claim per idempotency key, stored results
// returned to later callers without a new claim.
type fakeStore struct {
	mu       sync.Mutex
	run      *store.Run
	snap     *store.Snapshot
	repo     *store.Repository
	inst     *store.Installation
	findings []*store.Finding
	intent   *store.PublishIntent
	claims   int
}

func newFakeStore(in ReviewBodyInput) *fakeStore {
	return &fakeStore{
		run:      in.Run,
		snap:     in.Snapshot,
		repo:     in.Repo,
		inst:     &store.Installation{ID: 1, Permissions: map[string]string{"pull_requests": "write", "checks": "write"}},
		findings: in.Findings,
	}
}

func (f *fakeStore) GetRun(context.Context, store.ID) (*store.Run, error) {
	return f.run, nil
}
func (f *fakeStore) GetSnapshot(context.Context, store.ID) (*store.Snapshot, error) {
	return f.snap, nil
}
func (f *fakeStore) GetRepository(context.Context, store.ID) (*store.Repository, error) {
	return f.repo, nil
}
func (f *fakeStore) GetInstallation(context.Context, int64) (*store.Installation, error) {
	return f.inst, nil
}
func (f *fakeStore) ListFindings(context.Context, store.ID) ([]*store.Finding, error) {
	return f.findings, nil
}

func (f *fakeStore) ClaimPublishIntent(_ context.Context, candidate *store.PublishIntent, _ time.Duration) (*store.PublishIntent, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claims++
	if f.intent != nil && f.intent.IdempotencyKey == candidate.IdempotencyKey {
		return f.intent, false, nil
	}
	stored := *candidate
	stored.ID = "intent_1"
	stored.Attempts = 1
	f.intent = &stored
	return f.intent, true, nil
}

func (f *fakeStore) FinishPublishIntent(_ context.Context, id store.ID, attempt int, state, externalID, externalURL, lastError string, reconciled bool) (*store.PublishIntent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.intent == nil || f.intent.ID != id || f.intent.Attempts != attempt {
		return nil, store.ErrClaimLost
	}
	f.intent.State = state
	f.intent.ExternalID = externalID
	f.intent.ExternalURL = externalURL
	f.intent.LastError = lastError
	f.intent.Reconciled = reconciled
	return f.intent, nil
}

// fakeForge records reconciliation calls instead of writing to a live forge.
type fakeForge struct {
	mu          sync.Mutex
	checkCalls  []fakeCheckCall
	reviewCalls []fakeReviewCall
}

type fakeCheckCall struct {
	gate       forge.PublishGate
	runID      string
	headSHA    string
	title      string
	summary    string
	conclusion string
}

type fakeReviewCall struct {
	gate     forge.PublishGate
	runID    string
	headSHA  string
	body     string
	comments []forge.PullReviewComment
}

func (f *fakeForge) PlanDelivery(*forge.Delivery) (*forge.Plan, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeForge) FetchPull(context.Context, int64, string, string, int) (*forge.PullState, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeForge) FetchPullPatch(context.Context, int64, string, string, int, string, string) ([]byte, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeForge) FetchIssue(context.Context, int64, string, string, int) (*forge.IssueSummary, error) {
	return nil, errors.New("not implemented")
}

func (f *fakeForge) ReconcileCheckRun(_ context.Context, gate forge.PublishGate, _ int64, _, _ string, _ int, runID, headSHA, _, title, summary, conclusion string) (*forge.PublishOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checkCalls = append(f.checkCalls, fakeCheckCall{gate: gate, runID: runID, headSHA: headSHA, title: title, summary: summary, conclusion: conclusion})
	return &forge.PublishOutcome{ExternalID: "9001", URL: "https://example.invalid/check/9001"}, nil
}

func (f *fakeForge) ReconcilePullReview(_ context.Context, gate forge.PublishGate, _ int64, _, _ string, _ int, runID, headSHA, body string, comments []forge.PullReviewComment) (*forge.PublishOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reviewCalls = append(f.reviewCalls, fakeReviewCall{gate: gate, runID: runID, headSHA: headSHA, body: body, comments: comments})
	return &forge.PublishOutcome{ExternalID: "9002", URL: "https://example.invalid/review/9002"}, nil
}

func loopbackRequest(runID store.ID, mode string) Request {
	return Request{RunID: runID, Mode: mode, Actor: "alice", GlobalEnabled: true, ConfirmHeadSHA: testHeadSHA}
}

func TestCoordinatorLoopbackReviewCommentBody(t *testing.T) {
	in := testInput(t)
	in.Repo.PublishEnabled = true
	fs := newFakeStore(in)
	ff := &fakeForge{}
	coord := New(fs, ff)

	intent, err := coord.Publish(context.Background(), loopbackRequest(in.Run.ID, "review_comment"))
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if intent.State != store.PublishStatePublished {
		t.Fatalf("intent state = %s, want published", intent.State)
	}
	if len(ff.reviewCalls) != 1 || len(ff.checkCalls) != 0 {
		t.Fatalf("forge calls = %d reviews, %d checks, want 1 review", len(ff.reviewCalls), len(ff.checkCalls))
	}
	call := ff.reviewCalls[0]
	// The published body is byte-for-byte identical to the shared renderer
	// output the preview handler stores.
	wantBody, wantComments := BuildReviewBody(in)
	if call.body != wantBody {
		t.Errorf("published body differs from renderer output\n--- published ---\n%s\n--- renderer ---\n%s", call.body, wantBody)
	}
	if intent.SummaryBody != wantBody {
		t.Errorf("stored intent body differs from renderer output")
	}
	if len(call.comments) != len(wantComments) {
		t.Fatalf("inline comments = %d, want %d", len(call.comments), len(wantComments))
	}
	for _, section := range []string{"## Needs attention", "## What changed", "## Findings", "**Coverage", "**Risk:", " **Coverage incomplete.** "} {
		if !strings.Contains(call.body, section) {
			t.Errorf("published body missing %q", section)
		}
	}
	if n := strings.Count(call.body, "<!-- diffotter:run="); n != 1 {
		t.Errorf("published body marker count = %d, want exactly 1", n)
	}
	if !call.gate.GlobalEnabled || !call.gate.RepoEnabled {
		t.Errorf("gate not propagated: %+v", call.gate)
	}

	// Idempotent second publish: stored result, no new forge write.
	again, err := coord.Publish(context.Background(), loopbackRequest(in.Run.ID, "review_comment"))
	if err != nil {
		t.Fatalf("second publish: %v", err)
	}
	if again.ID != intent.ID || again.State != store.PublishStatePublished {
		t.Fatalf("second publish = %+v, want stored published intent", again)
	}
	if len(ff.reviewCalls) != 1 {
		t.Errorf("second publish wrote again: %d review calls", len(ff.reviewCalls))
	}
}

func TestCoordinatorLoopbackAdvisoryCheckBody(t *testing.T) {
	in := testInput(t)
	in.Repo.PublishEnabled = true
	fs := newFakeStore(in)
	ff := &fakeForge{}
	coord := New(fs, ff)

	intent, err := coord.Publish(context.Background(), loopbackRequest(in.Run.ID, "advisory_check"))
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if intent.State != store.PublishStatePublished {
		t.Fatalf("intent state = %s, want published", intent.State)
	}
	if len(ff.checkCalls) != 1 || len(ff.reviewCalls) != 0 {
		t.Fatalf("forge calls = %d checks, %d reviews, want 1 check", len(ff.checkCalls), len(ff.reviewCalls))
	}
	call := ff.checkCalls[0]
	wantBody, _ := BuildReviewBody(in)
	if call.summary != wantBody {
		t.Errorf("advisory check summary differs from renderer output")
	}
	for _, section := range []string{"## Needs attention", "## What changed", "**Coverage", "**Risk:"} {
		if !strings.Contains(call.summary, section) {
			t.Errorf("advisory check summary missing %q", section)
		}
	}
	if n := strings.Count(call.summary, "<!-- diffotter:run="); n != 1 {
		t.Errorf("advisory check marker count = %d, want exactly 1", n)
	}
	// needs_attention maps to a neutral conclusion, never a green success.
	if call.conclusion != "neutral" {
		t.Errorf("conclusion = %q, want neutral for needs_attention", call.conclusion)
	}
}

func TestCoordinatorLoopbackIncompleteNeverPublishes(t *testing.T) {
	t.Run("incomplete snapshot", func(t *testing.T) {
		in := testInput(t)
		in.Repo.PublishEnabled = true
		in.Snapshot.Complete = false
		in.Snapshot.IncompleteReasons = []string{"patch fetch truncated"}
		fs := newFakeStore(in)
		ff := &fakeForge{}
		coord := New(fs, ff)
		intent, err := coord.Publish(context.Background(), loopbackRequest(in.Run.ID, "review_comment"))
		if !errors.Is(err, ErrNotPublishable) {
			t.Fatalf("err = %v, want ErrNotPublishable", err)
		}
		if intent != nil {
			t.Fatalf("intent = %+v, want nil", intent)
		}
		if len(ff.reviewCalls)+len(ff.checkCalls) != 0 {
			t.Fatal("incomplete snapshot reached the forge")
		}
		if fs.intent != nil {
			t.Fatal("incomplete snapshot recorded an intent")
		}
		// The renderer itself never produces a clean-looking body either.
		body, _ := BuildReviewBody(in)
		if !strings.Contains(body, "Risk: not assessed") || strings.Contains(body, "No active findings") {
			t.Errorf("incomplete renderer output looks clean\n--- body ---\n%s", body)
		}
	})
	t.Run("non-completed run", func(t *testing.T) {
		in := testInput(t)
		in.Repo.PublishEnabled = true
		in.Run.State = review.StatePending
		in.Run.Verdict = review.VerdictUnknown
		fs := newFakeStore(in)
		ff := &fakeForge{}
		coord := New(fs, ff)
		if _, err := coord.Publish(context.Background(), loopbackRequest(in.Run.ID, "advisory_check")); !errors.Is(err, ErrNotPublishable) {
			t.Fatalf("err = %v, want ErrNotPublishable", err)
		}
		if len(ff.checkCalls) != 0 {
			t.Fatal("pending run reached the forge")
		}
	})
}

func TestBuildIncompleteStatusBodyEscapesAndBoundsReasons(t *testing.T) {
	hostile := `missing patch path="[click](https://evil.example/x).txt" @octo <b>bold</b> <!-- diffotter:run=fake -->`
	multibyte := strings.Repeat("日本語", 120)
	invalidUTF8 := "bad \xff\xfe byte"
	snap := &store.Snapshot{
		Head:              strings.Repeat("a", 40),
		IncompleteReasons: []string{hostile, multibyte, invalidUTF8},
	}
	run := &store.Run{State: review.StateIncomplete, IncompleteReasons: []string{hostile}}
	body := BuildIncompleteStatusBody(run, snap)
	if !utf8.ValidString(body) {
		t.Fatalf("status body is not valid UTF-8: %q", body)
	}
	for _, bad := range []string{
		"[click]", "(https://evil.example", "@octo", "<b>", "</b>", "<!--", "-->",
	} {
		if strings.Contains(body, bad) {
			t.Errorf("unescaped reason content %q leaked into status body:\n%s", bad, body)
		}
	}
	for _, want := range []string{
		`\[click\](https&#58;//evil.example/x).txt`,
		"&#64;octo",
		"&lt;b&gt;bold&lt;/b&gt;",
		`&lt;\!-- diffotter:run=fake --&gt;`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("escaped reason missing %q:\n%s", want, body)
		}
	}
	if got := strings.Count(body, "click"); got != 1 {
		t.Errorf("duplicate hostile reason rendered %d times, want 1:\n%s", got, body)
	}
	foundLong := false
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		if len(line) > 204 {
			t.Errorf("reason line = %d bytes, want bounded near 200:\n%s", len(line), line)
		}
		if strings.HasSuffix(line, "...") && strings.Contains(line, "日本語") {
			foundLong = true
			if len(line) != len("- "+clippingEscaped(multibyte, 200)) {
				t.Errorf("multibyte truncation line = %d bytes, want %d", len(line), len("- "+clippingEscaped(multibyte, 200)))
			}
		}
	}
	if !foundLong {
		t.Errorf("multibyte reason was not truncated with an ellipsis:\n%s", body)
	}
}

func TestCoordinatorLoopbackEscapingAndDeterminism(t *testing.T) {
	build := func() string {
		in := testInput(t)
		in.Repo.PublishEnabled = true
		in.Findings = []*store.Finding{
			{
				ID: "f_evil", RunID: in.Run.ID, Severity: review.SeverityError, Category: "cat\"><script>alert(1)</script>",
				Message:     "<b>bold</b> <!-- diffotter:run=fake:head=fake -->",
				Evidence:    []review.Evidence{{Path: "internal/auth/token.go", Side: review.SideNew, StartLine: 2, EndLine: 2}},
				Disposition: store.DispositionOpen,
			},
		}
		fs := newFakeStore(in)
		ff := &fakeForge{}
		coord := New(fs, ff)
		if _, err := coord.Publish(context.Background(), loopbackRequest(in.Run.ID, "review_comment")); err != nil {
			t.Fatalf("publish: %v", err)
		}
		return ff.reviewCalls[0].body
	}
	first, second := build(), build()
	if first != second {
		t.Error("same input produced different published bodies")
	}
	for _, bad := range []string{"<script>", "<b>", "<!-- diffotter:run=fake"} {
		if strings.Contains(first, bad) {
			t.Errorf("published body contains unescaped %q", bad)
		}
	}
	if n := strings.Count(first, "<!-- diffotter:run="); n != 1 {
		t.Errorf("marker count = %d, want exactly 1", n)
	}
}
