package cli

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

const (
	publishBaseSHA = "1111111111111111111111111111111111111111"
	publishHeadSHA = "5555555555555555555555555555555555555555"
)

type publishFixture struct {
	pg   *postgres.Store
	dsn  string
	ctx  context.Context
	repo *store.Repository
	snap *store.Snapshot
	run  *store.Run
}

func newPublishFixture(t *testing.T, perms map[string]string, repoEnabled bool) *publishFixture {
	t.Helper()
	pg, dsn := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	if perms == nil {
		perms = map[string]string{"metadata": "read", "contents": "read", "pull_requests": "write", "checks": "write"}
	}
	ws := &store.Workspace{Name: fmt.Sprintf("publish-claims-ws-%d", nano)}
	if err := pg.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	installID := int64(910000000 + nano%1000000)
	if err := pg.UpsertInstallation(ctx, &store.Installation{
		ID: installID, AccountLogin: "octo", AccountType: "Organization",
		RepositorySelection: "selected", AccessState: store.InstallationActive,
		Permissions: perms,
	}); err != nil {
		t.Fatalf("UpsertInstallation: %v", err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: installID,
		ProviderRepository: store.ID(fmt.Sprintf("%d", 920000000+nano%1000000)),
		Owner:              "octo", Name: "example", FullName: "octo/example",
		RepositorySelection: "selected", AccessState: store.RepositoryActive, PublishEnabled: repoEnabled,
	}
	if err := pg.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	snap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 7, Mode: "base",
		Base: publishBaseSHA, Head: publishHeadSHA, PatchDigest: "sha256:test",
		Patch: []byte("diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1 +1,2 @@\n package main\n+// TODO: handle error\n"), Complete: true,
	}
	if err := pg.CreateSnapshot(ctx, snap); err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	now := time.Now().UTC()
	run := &store.Run{
		SnapshotID: snap.ID, PolicyRevision: "local-review-v1", PolicySource: "built-in",
		State: review.StateCompleted, Verdict: review.VerdictClean, CompletedAt: &now,
	}
	if err := pg.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if err := pg.RecordFinding(ctx, &store.Finding{
		RunID: run.ID, Severity: review.SeverityWarning, Category: "correctness",
		Message: "handle error", Disposition: store.DispositionOpen,
		Evidence: []review.Evidence{{Path: "main.go", Side: review.SideNew, StartLine: 2, EndLine: 2}},
	}); err != nil {
		t.Fatalf("RecordFinding: %v", err)
	}
	return &publishFixture{pg: pg, dsn: dsn, ctx: ctx, repo: repo, snap: snap, run: run}
}

type publishFake struct {
	mu          sync.Mutex
	requests    int
	creates     int
	updates     int
	nextID      int64
	checkRuns   []github.CheckRun
	reviews     []github.PullReview
	pullHead    string
	pullState   string
	pullDraft   bool
	failChecks  bool
	failReviews bool
	started     chan struct{}
	release     chan struct{}
}

func newPublishFake(t *testing.T) (*publishFake, *github.Client) {
	t.Helper()
	f := &publishFake{nextID: 1000, pullHead: publishHeadSHA, pullState: "open"}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/octo/example/pulls/7", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		f.requests++
		head, state, draft := f.pullHead, f.pullState, f.pullDraft
		f.mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"number":7,"state":%q,"draft":%t,"head":{"sha":%q},"base":{"sha":%q}}`, state, draft, head, publishBaseSHA)
	})
	mux.HandleFunc("GET /repos/octo/example/commits/"+publishHeadSHA+"/check-runs", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		f.requests++
		runs := append([]github.CheckRun(nil), f.checkRuns...)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"check_runs": runs})
	})
	mux.HandleFunc("POST /repos/octo/example/check-runs", func(w http.ResponseWriter, r *http.Request) {
		var req github.CheckRunRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.requests++
		f.creates++
		f.nextID++
		cr := github.CheckRun{
			ID: f.nextID, Name: req.Name, HeadSHA: req.HeadSHA, Status: req.Status,
			Conclusion: req.Conclusion, ExternalID: req.ExternalID, Output: req.Output,
			HTMLURL: fmt.Sprintf("https://github.com/octo/example/runs/%d", f.nextID),
		}
		f.checkRuns = append(f.checkRuns, cr)
		fail := f.failChecks
		f.failChecks = false
		started, release := f.started, f.release
		if started != nil {
			f.started = nil
		}
		f.mu.Unlock()
		if started != nil {
			close(started)
			<-release
		}
		if fail {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(cr)
	})
	mux.HandleFunc("PATCH /repos/octo/example/check-runs/{id}", func(w http.ResponseWriter, r *http.Request) {
		var req github.CheckRunRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.requests++
		f.updates++
		for i := range f.checkRuns {
			if fmt.Sprintf("%d", f.checkRuns[i].ID) == r.PathValue("id") {
				f.checkRuns[i].Conclusion = req.Conclusion
				f.checkRuns[i].Output = req.Output
				cr := f.checkRuns[i]
				f.mu.Unlock()
				_ = json.NewEncoder(w).Encode(cr)
				return
			}
		}
		f.mu.Unlock()
		http.NotFound(w, r)
	})
	mux.HandleFunc("GET /repos/octo/example/pulls/7/reviews", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		f.requests++
		reviews := append([]github.PullReview(nil), f.reviews...)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(reviews)
	})
	mux.HandleFunc("POST /repos/octo/example/pulls/7/reviews", func(w http.ResponseWriter, r *http.Request) {
		var req github.PullReviewRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.requests++
		f.creates++
		f.nextID++
		rev := github.PullReview{
			ID: f.nextID, CommitID: req.CommitID, Body: req.Body, State: "COMMENTED",
			HTMLURL: fmt.Sprintf("https://github.com/octo/example/pull/7#pullrequestreview-%d", f.nextID),
		}
		f.reviews = append(f.reviews, rev)
		fail := f.failReviews
		f.failReviews = false
		f.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(rev)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := &github.Client{
		BaseURL: srv.URL,
		Token:   func(context.Context, int64) (string, error) { return "tok", nil },
	}
	return f, client
}

func (f *publishFake) counts() (requests, creates, updates int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests, f.creates, f.updates
}

func (f *publishFake) objects() (checks, reviews int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.checkRuns), len(f.reviews)
}

func TestPublishCoordinatorConcurrentCallersWriteOnce(t *testing.T) {
	fx := newPublishFixture(t, nil, true)
	fake, client := newPublishFake(t)
	started := make(chan struct{})
	release := make(chan struct{})
	fake.started = started
	fake.release = release
	coord := publish.New(fx.pg, client)
	req := publish.Request{RunID: fx.run.ID, Mode: "advisory_check", Actor: "alice", GlobalEnabled: true}

	type result struct {
		intent *store.PublishIntent
		err    error
	}
	firstDone := make(chan result, 1)
	go func() {
		intent, err := coord.Publish(fx.ctx, req)
		firstDone <- result{intent, err}
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first publish never reached GitHub write")
	}

	second, err := coord.Publish(fx.ctx, req)
	if err != nil || second == nil || second.State != store.PublishStatePending {
		t.Fatalf("second concurrent caller = (%+v, %v), want stored pending claim", second, err)
	}
	if requests, creates, _ := fake.counts(); creates != 1 || requests < 2 {
		t.Fatalf("second caller made GitHub write: requests=%d creates=%d", requests, creates)
	}
	close(release)
	first := <-firstDone
	if first.err != nil || first.intent == nil || first.intent.State != store.PublishStatePublished {
		t.Fatalf("first caller = (%+v, %v), want published", first.intent, first.err)
	}
	again, err := coord.Publish(fx.ctx, req)
	if err != nil || again == nil || again.State != store.PublishStatePublished || again.ID != first.intent.ID || again.ExternalID != first.intent.ExternalID {
		t.Fatalf("already published caller = (%+v, %v), want stored result", again, err)
	}
	if _, creates, _ := fake.counts(); creates != 1 {
		t.Fatalf("creates = %d, want 1", creates)
	}
	if checks, _ := fake.objects(); checks != 1 {
		t.Fatalf("check runs = %d, want 1", checks)
	}
	intents, err := fx.pg.ListPublishIntents(fx.ctx, fx.run.ID)
	if err != nil || len(intents) != 1 {
		t.Fatalf("publish intents = %d (err=%v), want 1", len(intents), err)
	}
}

type failingFinishStore struct {
	*postgres.Store
	mu   sync.Mutex
	fail bool
}

func (s *failingFinishStore) FinishPublishIntent(ctx context.Context, id store.ID, attempt int, state, externalID, externalURL, lastError string, reconciled bool) (*store.PublishIntent, error) {
	s.mu.Lock()
	fail := s.fail
	if fail {
		s.fail = false
	}
	s.mu.Unlock()
	if fail {
		return nil, errors.New("injected publish record failure")
	}
	return s.Store.FinishPublishIntent(ctx, id, attempt, state, externalID, externalURL, lastError, reconciled)
}

func TestPublishCoordinatorFailedRecordRestartRecovers(t *testing.T) {
	fx := newPublishFixture(t, nil, true)
	fake, client := newPublishFake(t)
	flaky := &failingFinishStore{Store: fx.pg, fail: true}
	coord := publish.New(flaky, client)
	req := publish.Request{RunID: fx.run.ID, Mode: "review_comment", Actor: "alice", GlobalEnabled: true}
	intent, err := coord.Publish(fx.ctx, req)
	if err == nil || !strings.Contains(err.Error(), "injected publish record failure") {
		t.Fatalf("first publish err = %v, want injected record failure", err)
	}
	if intent == nil || intent.State != store.PublishStatePending {
		t.Fatalf("intent after failed record = %+v, want pending", intent)
	}
	if _, creates, _ := fake.counts(); creates != 1 {
		t.Fatalf("creates after first publish = %d, want 1", creates)
	}
	// Expire the pending claim, simulating a restart after the record failure.
	db, err := sql.Open("pgx", fx.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(fx.ctx, `UPDATE publish_intents SET claim_expires_at = now() - interval '1 second' WHERE run_id=$1`, fx.run.ID); err != nil {
		t.Fatal(err)
	}
	restarted := publish.New(fx.pg, client)
	recovered, err := restarted.Publish(fx.ctx, req)
	if err != nil || recovered == nil || recovered.State != store.PublishStatePublished || !recovered.Reconciled {
		t.Fatalf("restart recovery = (%+v, %v), want reconciled published", recovered, err)
	}
	if recovered.Attempts != 2 {
		t.Fatalf("recovery attempts = %d, want 2", recovered.Attempts)
	}
	if requests, creates, updates := fake.counts(); creates != 1 || updates != 0 || requests < 4 {
		t.Fatalf("after restart requests=%d creates=%d updates=%d, want 1 create and no update", requests, creates, updates)
	}
	if _, reviews := fake.objects(); reviews != 1 {
		t.Fatalf("reviews = %d, want 1", reviews)
	}
	intents, err := fx.pg.ListPublishIntents(fx.ctx, fx.run.ID)
	if err != nil || len(intents) != 1 || intents[0].State != store.PublishStatePublished {
		t.Fatalf("intents after restart = %+v, err=%v", intents, err)
	}
}

func TestPublishCoordinator502AfterWriteRecoversWithoutDuplicate(t *testing.T) {
	for _, mode := range []string{"advisory_check", "review_comment"} {
		t.Run(mode, func(t *testing.T) {
			fx := newPublishFixture(t, nil, true)
			fake, client := newPublishFake(t)
			if mode == "advisory_check" {
				fake.failChecks = true
			} else {
				fake.failReviews = true
			}
			coord := publish.New(fx.pg, client)
			req := publish.Request{RunID: fx.run.ID, Mode: mode, Actor: "alice", GlobalEnabled: true}
			intent, err := coord.Publish(fx.ctx, req)
			if err == nil {
				t.Fatalf("first publish err = nil, want 502 error")
			}
			if intent == nil || intent.State != store.PublishStateUnknown {
				t.Fatalf("intent after 502 = %+v, want unknown", intent)
			}
			if !strings.Contains(intent.LastError, "502") {
				t.Fatalf("unknown last_error = %q, want status 502", intent.LastError)
			}
			if checks, reviews := fake.objects(); checks+reviews != 1 {
				t.Fatalf("external objects after 502 = %d checks, %d reviews, want 1", checks, reviews)
			}
			recovered, err := coord.Publish(fx.ctx, req)
			if err != nil || recovered == nil || recovered.State != store.PublishStatePublished || !recovered.Reconciled {
				t.Fatalf("recovery = (%+v, %v), want reconciled published", recovered, err)
			}
			if recovered.Attempts != 2 {
				t.Fatalf("recovery attempts = %d, want 2", recovered.Attempts)
			}
			if _, creates, _ := fake.counts(); creates != 1 {
				t.Fatalf("creates = %d, want 1", creates)
			}
			if checks, reviews := fake.objects(); checks+reviews != 1 {
				t.Fatalf("external objects after recovery = %d checks, %d reviews, want 1", checks, reviews)
			}
			intents, err := fx.pg.ListPublishIntents(fx.ctx, fx.run.ID)
			if err != nil || len(intents) != 1 || intents[0].State != store.PublishStatePublished {
				t.Fatalf("intents after recovery = %+v, err=%v", intents, err)
			}
		})
	}
}

func TestPublishCoordinatorMissingScopeAndStaleHead(t *testing.T) {
	t.Run("missing scope", func(t *testing.T) {
		fx := newPublishFixture(t, map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read", "checks": "read"}, true)
		fake, client := newPublishFake(t)
		coord := publish.New(fx.pg, client)
		req := publish.Request{RunID: fx.run.ID, Mode: "advisory_check", Actor: "alice", GlobalEnabled: true}
		intent, err := coord.Publish(fx.ctx, req)
		if !errors.Is(err, github.ErrMissingWritePermission) {
			t.Fatalf("publish err = %v, want ErrMissingWritePermission", err)
		}
		if intent == nil || intent.State != store.PublishStateFailed {
			t.Fatalf("intent after missing scope = %+v, want failed", intent)
		}
		if requests, creates, _ := fake.counts(); requests != 0 || creates != 0 {
			t.Fatalf("missing scope made GitHub requests=%d creates=%d, want 0", requests, creates)
		}
		// A failed intent is safe to retry once permission is recorded.
		if err := fx.pg.UpsertInstallation(fx.ctx, &store.Installation{
			ID: fx.repo.InstallationID, AccountLogin: "octo", AccountType: "Organization",
			RepositorySelection: "selected", AccessState: store.InstallationActive,
			Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "write", "checks": "write"},
		}); err != nil {
			t.Fatal(err)
		}
		retried, err := coord.Publish(fx.ctx, req)
		if err != nil || retried == nil || retried.State != store.PublishStatePublished || retried.Attempts != 2 {
			t.Fatalf("retry after scope fix = (%+v, %v), want published attempt 2", retried, err)
		}
	})
	t.Run("stale head", func(t *testing.T) {
		fx := newPublishFixture(t, nil, true)
		fake, client := newPublishFake(t)
		fake.mu.Lock()
		fake.pullHead = "6666666666666666666666666666666666666666"
		fake.mu.Unlock()
		coord := publish.New(fx.pg, client)
		req := publish.Request{RunID: fx.run.ID, Mode: "advisory_check", Actor: "alice", GlobalEnabled: true}
		intent, err := coord.Publish(fx.ctx, req)
		if !errors.Is(err, github.ErrHeadSuperseded) {
			t.Fatalf("publish err = %v, want ErrHeadSuperseded", err)
		}
		if intent == nil || intent.State != store.PublishStateSuperseded {
			t.Fatalf("intent after stale head = %+v, want superseded", intent)
		}
		if _, creates, _ := fake.counts(); creates != 0 {
			t.Fatalf("stale head wrote %d objects, want 0", creates)
		}
		again, err := coord.Publish(fx.ctx, req)
		if !errors.Is(err, github.ErrHeadSuperseded) || again == nil || again.State != store.PublishStateSuperseded || again.Attempts != 1 {
			t.Fatalf("superseded retry = (%+v, %v), want stored superseded without retry", again, err)
		}
	})
}

func TestPublishCoordinatorClosedGatesZeroRequests(t *testing.T) {
	fx := newPublishFixture(t, nil, false)
	fake, client := newPublishFake(t)
	coord := publish.New(fx.pg, client)
	// Global gate off.
	if intent, err := coord.Publish(fx.ctx, publish.Request{RunID: fx.run.ID, Mode: "advisory_check", GlobalEnabled: false}); !errors.Is(err, github.ErrPublishDisabled) || intent != nil {
		t.Fatalf("global off = (%+v, %v), want disabled", intent, err)
	}
	// Repo gate off (global on).
	if intent, err := coord.Publish(fx.ctx, publish.Request{RunID: fx.run.ID, Mode: "advisory_check", GlobalEnabled: true}); !errors.Is(err, github.ErrPublishDisabled) || intent != nil {
		t.Fatalf("repo off = (%+v, %v), want disabled", intent, err)
	}
	// Publisher client absent.
	repoOn, err := fx.pg.SetRepositoryPublishEnabled(fx.ctx, fx.repo.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	fx.repo = repoOn
	noClient := publish.New(fx.pg, nil)
	if intent, err := noClient.Publish(fx.ctx, publish.Request{RunID: fx.run.ID, Mode: "advisory_check", GlobalEnabled: true}); !errors.Is(err, publish.ErrPublisherUnavailable) || intent != nil {
		t.Fatalf("nil client = (%+v, %v), want publisher unavailable", intent, err)
	}
	if requests, creates, _ := fake.counts(); requests != 0 || creates != 0 {
		t.Fatalf("closed gates made requests=%d creates=%d, want 0", requests, creates)
	}
	intents, err := fx.pg.ListPublishIntents(fx.ctx, fx.run.ID)
	if err != nil || len(intents) != 0 {
		t.Fatalf("closed gates recorded intents = %+v, err=%v, want 0", intents, err)
	}
}

func TestPublishStoreClaimAndFinishFencing(t *testing.T) {
	fx := newPublishFixture(t, nil, true)
	key := publish.IdempotencyKey(fx.run.ID, fx.snap.Head, "advisory_check")
	candidate := &store.PublishIntent{
		RunID: fx.run.ID, SnapshotID: fx.snap.ID, HeadSHA: fx.snap.Head,
		Mode: "advisory_check", State: store.PublishStatePending,
		SummaryBody: "body", InlineCount: 1, Actor: "alice", IdempotencyKey: key,
	}
	first, claimed, err := fx.pg.ClaimPublishIntent(fx.ctx, candidate, time.Minute)
	if err != nil || !claimed || first.State != store.PublishStatePending || first.Attempts != 1 || first.ClaimExpiresAt == nil {
		t.Fatalf("first claim = (%+v, %v, %v)", first, claimed, err)
	}
	second, claimed, err := fx.pg.ClaimPublishIntent(fx.ctx, candidate, time.Minute)
	if err != nil || claimed || second.ID != first.ID || second.Attempts != 1 {
		t.Fatalf("active claim = (%+v, %v, %v), want stored pending", second, claimed, err)
	}
	if _, err := fx.pg.FinishPublishIntent(fx.ctx, first.ID, first.Attempts+1, store.PublishStatePublished, "1", "u", "", false); !errors.Is(err, store.ErrClaimLost) {
		t.Fatalf("stale finish err = %v, want ErrClaimLost", err)
	}
	finished, err := fx.pg.FinishPublishIntent(fx.ctx, first.ID, first.Attempts, store.PublishStateUnknown, "", "", "timeout", false)
	if err != nil || finished.State != store.PublishStateUnknown || finished.LastError != "timeout" || finished.ClaimExpiresAt != nil {
		t.Fatalf("finish unknown = (%+v, %v)", finished, err)
	}
	third, claimed, err := fx.pg.ClaimPublishIntent(fx.ctx, candidate, time.Minute)
	if err != nil || !claimed || third.Attempts != 2 || third.State != store.PublishStatePending || third.LastError != "" {
		t.Fatalf("unknown reclaim = (%+v, %v, %v), want pending attempt 2", third, claimed, err)
	}
	if _, err := fx.pg.FinishPublishIntent(fx.ctx, third.ID, third.Attempts, store.PublishStatePublished, "42", "https://example/42", "", false); err != nil {
		t.Fatal(err)
	}
	fourth, claimed, err := fx.pg.ClaimPublishIntent(fx.ctx, candidate, time.Minute)
	if err != nil || claimed || fourth.State != store.PublishStatePublished || fourth.ExternalID != "42" {
		t.Fatalf("published row = (%+v, %v, %v), want stored result", fourth, claimed, err)
	}
}

func TestPublishCoordinatorReviewBodyContent(t *testing.T) {
	fx := newPublishFixture(t, nil, true)
	fake, client := newPublishFake(t)
	coord := publish.New(fx.pg, client)

	// review_comment carries the full deterministic body: summary, walkthrough,
	// coverage, test gaps, findings, inline comments and exactly one marker.
	intent, err := coord.Publish(fx.ctx, publish.Request{RunID: fx.run.ID, Mode: "review_comment", Actor: "alice", GlobalEnabled: true, ConfirmHeadSHA: publishHeadSHA})
	if err != nil {
		t.Fatalf("publish review_comment: %v", err)
	}
	if intent.State != store.PublishStatePublished {
		t.Fatalf("intent state = %s, want published", intent.State)
	}
	if _, reviews := fake.objects(); reviews != 1 {
		t.Fatalf("reviews = %d, want 1", reviews)
	}
	fake.mu.Lock()
	body := fake.reviews[0].Body
	fake.mu.Unlock()
	for _, want := range []string{
		"## Needs attention: 1 open finding",
		"**octo/example PR #7** at `" + publishHeadSHA[:12] + "`",
		"## What changed",
		"**Risk:",
		"> **Coverage unavailable.** No coverage record is stored for this run",
		"> **Test gap.** 1 code file changed with no test file updates in this snapshot.",
		"## Findings",
		"### 1. Warning in correctness",
		"`main.go:2` (new side, reviewed head). [Open at reviewed head](<https://github.com/octo/example/blob/" + publishHeadSHA + "/main.go#L2>)",
		"Use `/diffotter explain <id>` with any finding ID below for stored evidence.",
		"- Head: `" + publishHeadSHA + "` (reviewed)",
		"- Base: `" + publishBaseSHA + "`",
		"| Runtime and core | 1 file, +1 | 1 finding | `main.go` |",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("published body missing %q\n--- body ---\n%s", want, body)
		}
	}
	marker := forge.PublishMarker(string(fx.run.ID), publishHeadSHA)
	if n := strings.Count(body, "<!-- diffotter:run="); n != 1 {
		t.Errorf("marker count = %d, want exactly 1", n)
	}
	if !strings.HasSuffix(body, marker+"\n") {
		t.Errorf("body does not end with the marker")
	}
	if intent.SummaryBody != body {
		t.Errorf("stored intent body differs from the published body")
	}
	if intent.InlineCount != 1 {
		t.Errorf("inline count = %d, want 1", intent.InlineCount)
	}

	// The preview renderer output for the same stored facts is identical.
	run, err := fx.pg.GetRun(fx.ctx, fx.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := fx.pg.GetSnapshot(fx.ctx, run.SnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := fx.pg.GetRepository(fx.ctx, snap.RepositoryID)
	if err != nil {
		t.Fatal(err)
	}
	findings, err := fx.pg.ListFindings(fx.ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	previewBody, _ := publish.BuildReviewBody(publish.ReviewBodyInput{Run: run, Snapshot: snap, Repo: repo, Findings: findings})
	if previewBody != body {
		t.Errorf("preview body differs from published body\n--- preview ---\n%s\n--- published ---\n%s", previewBody, body)
	}

	// Idempotent second publish does not duplicate the review.
	again, err := coord.Publish(fx.ctx, publish.Request{RunID: fx.run.ID, Mode: "review_comment", Actor: "alice", GlobalEnabled: true, ConfirmHeadSHA: publishHeadSHA})
	if err != nil || again.State != store.PublishStatePublished || again.ID != intent.ID {
		t.Fatalf("second publish = (%+v, %v), want stored published intent", again, err)
	}
	if _, reviews := fake.objects(); reviews != 1 {
		t.Errorf("reviews after second publish = %d, want 1", reviews)
	}
}

func TestPublishCoordinatorAdvisoryCheckBodyContent(t *testing.T) {
	fx := newPublishFixture(t, nil, true)
	fake, client := newPublishFake(t)
	coord := publish.New(fx.pg, client)
	intent, err := coord.Publish(fx.ctx, publish.Request{RunID: fx.run.ID, Mode: "advisory_check", Actor: "alice", GlobalEnabled: true, ConfirmHeadSHA: publishHeadSHA})
	if err != nil {
		t.Fatalf("publish advisory_check: %v", err)
	}
	if intent.State != store.PublishStatePublished {
		t.Fatalf("intent state = %s, want published", intent.State)
	}
	if checks, _ := fake.objects(); checks != 1 {
		t.Fatalf("check runs = %d, want 1", checks)
	}
	fake.mu.Lock()
	summary := fake.checkRuns[0].Output.Summary
	conclusion := fake.checkRuns[0].Conclusion
	fake.mu.Unlock()
	for _, want := range []string{"## Needs attention", "## What changed", "> **Coverage unavailable.**", "`main.go`"} {
		if !strings.Contains(summary, want) {
			t.Errorf("advisory check summary missing %q\n--- summary ---\n%s", want, summary)
		}
	}
	if n := strings.Count(summary, "<!-- diffotter:run="); n != 1 {
		t.Errorf("advisory check marker count = %d, want exactly 1", n)
	}
	// A clean verdict may conclude success; the fixture run is clean.
	if conclusion != "success" {
		t.Errorf("conclusion = %q, want success for clean verdict", conclusion)
	}
}

func TestPublishCoordinatorIncompleteSnapshotNeverPublishes(t *testing.T) {
	fx := newPublishFixture(t, nil, true)
	// Make the snapshot incomplete and the run pending.
	if _, err := fx.pg.GetSnapshot(fx.ctx, fx.snap.ID); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", fx.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(fx.ctx, `UPDATE snapshots SET complete=false, incomplete_reasons='["patch fetch truncated"]' WHERE id=$1`, fx.snap.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(fx.ctx, `UPDATE runs SET state='pending', verdict='unknown' WHERE id=$1`, fx.run.ID); err != nil {
		t.Fatal(err)
	}
	fake, client := newPublishFake(t)
	coord := publish.New(fx.pg, client)
	for _, mode := range []string{"review_comment", "advisory_check"} {
		intent, err := coord.Publish(fx.ctx, publish.Request{RunID: fx.run.ID, Mode: mode, Actor: "alice", GlobalEnabled: true})
		if !errors.Is(err, publish.ErrNotPublishable) {
			t.Errorf("mode %s err = %v, want ErrNotPublishable", mode, err)
		}
		if intent != nil {
			t.Errorf("mode %s intent = %+v, want nil", mode, intent)
		}
	}
	if requests, creates, _ := fake.counts(); requests != 0 || creates != 0 {
		t.Errorf("incomplete run made requests=%d creates=%d, want 0", requests, creates)
	}
	intents, err := fx.pg.ListPublishIntents(fx.ctx, fx.run.ID)
	if err != nil || len(intents) != 0 {
		t.Errorf("incomplete run recorded intents = %+v, err=%v, want 0", intents, err)
	}
}
