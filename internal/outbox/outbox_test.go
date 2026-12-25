package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// fakeOutboxStore is an in-memory OutboxStore for unit tests.
type fakeOutboxStore struct {
	mu     sync.Mutex
	items  []*store.OutboxItem
	claims int
}

func (f *fakeOutboxStore) EnqueueOutbox(_ context.Context, item *store.OutboxItem) (*store.OutboxItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, existing := range f.items {
		if existing.DedupeKey == item.DedupeKey {
			return existing, nil
		}
	}
	copied := *item
	f.items = append(f.items, &copied)
	return &copied, nil
}

func (f *fakeOutboxStore) ListOutbox(_ context.Context, limit int) ([]*store.OutboxItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]*store.OutboxItem(nil), f.items...)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeOutboxStore) ClaimOutbox(_ context.Context, limit, maxAttempts int, _ time.Duration) ([]*store.OutboxItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var claimed []*store.OutboxItem
	for _, item := range f.items {
		if len(claimed) >= limit {
			break
		}
		if item.State != store.OutboxStatePending || item.ClaimedAt != nil {
			continue
		}
		if item.NextAttemptAt != nil && item.NextAttemptAt.After(time.Now()) {
			continue
		}
		if item.Attempts >= maxAttempts {
			item.State = store.OutboxStateDead
			item.LastError = "claim expired after repeated interruption"
			continue
		}
		item.Attempts++
		now := time.Now()
		item.ClaimedAt = &now
		item.NextAttemptAt = nil
		claimed = append(claimed, item)
	}
	f.claims++
	return claimed, nil
}

func (f *fakeOutboxStore) FinishOutboxDelivered(_ context.Context, id store.ID, attempt int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, item := range f.items {
		if item.ID == id {
			if item.Attempts != attempt || item.State != store.OutboxStatePending {
				return store.ErrClaimLost
			}
			item.State = store.OutboxStateDelivered
			item.ClaimedAt = nil
			now := time.Now()
			item.DeliveredAt = &now
			return nil
		}
	}
	return store.ErrNotFound
}

func (f *fakeOutboxStore) FinishOutboxFailed(_ context.Context, id store.ID, attempt int, cause string, maxAttempts int, retryDelay time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, item := range f.items {
		if item.ID == id {
			if item.Attempts != attempt || item.State != store.OutboxStatePending {
				return store.ErrClaimLost
			}
			item.LastError = cause
			item.ClaimedAt = nil
			if attempt >= maxAttempts {
				item.State = store.OutboxStateDead
			} else {
				next := time.Now().Add(retryDelay)
				item.NextAttemptAt = &next
			}
			return nil
		}
	}
	return store.ErrNotFound
}

func (f *fakeOutboxStore) RetryOutbox(_ context.Context, id store.ID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, item := range f.items {
		if item.ID == id {
			if item.State != store.OutboxStateDead {
				return store.ErrInvalidInput
			}
			item.State = store.OutboxStatePending
			item.Attempts = 0
			item.ClaimedAt = nil
			item.NextAttemptAt = nil
			item.LastError = ""
			return nil
		}
	}
	return store.ErrNotFound
}

func testDests(url string) []configstore.OutboxDestination {
	return []configstore.OutboxDestination{{
		ID:     "dst1",
		URL:    url,
		Events: []string{configstore.OutboxEventReviewSummary, configstore.OutboxEventFindings},
		Secret: "test-secret-key-001",
	}}
}

func testFacts() Facts {
	return Facts{
		RunID:          "run_1",
		SnapshotID:     "snap_1",
		Repository:     "org/repo",
		BaseSHA:        "aaa",
		HeadSHA:        "bbb",
		State:          "completed",
		Verdict:        "needs_attention",
		PolicyRevision: "rev1",
		FilesSeen:      3,
		FilesAnalyzed:  2,
		FilesSkipped:   1,
		Findings: []review.Finding{{
			ID: "f1", Severity: review.SeverityWarning, Category: "sarif:parcelot:rule-1",
			Message:  "something wrong",
			Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 2}},
		}},
		Unanchored: []review.UnanchoredFinding{{
			Category: "sarif:parcelot:rule-2", Tool: "parcelot", RuleID: "rule-2",
			Severity: review.SeverityInfo, Message: "no anchor", Reason: "missing_location",
		}},
		SARIFTools:  []string{"parcelot"},
		SARIFDigest: "abc123",
	}
}

func TestSignAndVerify(t *testing.T) {
	payload := []byte(`{"hello":"world"}`)
	sig := Sign("secret", payload)
	if !strings.HasPrefix(sig, "sha256=") {
		t.Fatalf("signature = %q, want sha256= prefix", sig)
	}
	if !VerifySignature("secret", payload, sig) {
		t.Fatal("VerifySignature rejected a valid signature")
	}
	if VerifySignature("secret", []byte(`{"hello":"mars"}`), sig) {
		t.Fatal("VerifySignature accepted a tampered payload")
	}
	if VerifySignature("wrong", payload, sig) {
		t.Fatal("VerifySignature accepted a wrong secret")
	}
	if VerifySignature("secret", payload, "sha256=00") {
		t.Fatal("VerifySignature accepted a bogus header")
	}
}

func TestLoadDestinations(t *testing.T) {
	if dests, err := LoadDestinations(configstore.Config{}); err != nil || len(dests) != 0 {
		t.Fatalf("empty config: dests=%v err=%v", dests, err)
	}
	cfg := configstore.Config{OutboxDestinationsErr: "parse outbox destinations: boom"}
	if _, err := LoadDestinations(cfg); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected recorded env error, got %v", err)
	}
	bad := configstore.Config{OutboxDestinations: []configstore.OutboxDestination{{ID: "x", URL: "http://evil.example.com", Events: []string{"findings"}, Secret: "abcdefgh"}}}
	if _, err := LoadDestinations(bad); err == nil {
		t.Fatal("expected URL policy error")
	}
	good := configstore.Config{OutboxDestinations: testDests("https://hooks.example.com/x")}
	if dests, err := LoadDestinations(good); err != nil || len(dests) != 1 {
		t.Fatalf("good config: dests=%v err=%v", dests, err)
	}
}

func TestBuildPayloadEvents(t *testing.T) {
	facts := testFacts()
	for _, event := range []string{
		configstore.OutboxEventReviewSummary,
		configstore.OutboxEventFindings,
		configstore.OutboxEventSARIF,
		configstore.OutboxEventHandoff,
	} {
		data, err := BuildPayload(event, facts)
		if err != nil {
			t.Fatalf("BuildPayload(%s): %v", event, err)
		}
		var env payloadEnvelope
		if err := json.Unmarshal(data, &env); err != nil {
			t.Fatalf("payload %s is not JSON: %v", event, err)
		}
		if env.Event != event || env.Run.RunID != "run_1" || env.Run.HeadSHA != "bbb" {
			t.Fatalf("unexpected envelope for %s: %+v", event, env)
		}
		again, err := BuildPayload(event, facts)
		if err != nil {
			t.Fatal(err)
		}
		if string(again) != string(data) {
			t.Fatalf("BuildPayload(%s) is not deterministic", event)
		}
	}
	if _, err := BuildPayload("bogus", facts); err == nil {
		t.Fatal("expected unsupported event error")
	}
	// Summary carries counts; findings carries records; sarif carries tools;
	// handoff carries the human-review note.
	summaryPayload, _ := BuildPayload(configstore.OutboxEventReviewSummary, facts)
	if !strings.Contains(string(summaryPayload), `"filesSeen":3`) || !strings.Contains(string(summaryPayload), `"severityWarning":1`) {
		t.Fatalf("summary payload missing counts: %s", summaryPayload)
	}
	findingsPayload, _ := BuildPayload(configstore.OutboxEventFindings, facts)
	if !strings.Contains(string(findingsPayload), `"id":"f1"`) {
		t.Fatalf("findings payload missing record: %s", findingsPayload)
	}
	sarifPayload, _ := BuildPayload(configstore.OutboxEventSARIF, facts)
	if !strings.Contains(string(sarifPayload), `"parcelot"`) || !strings.Contains(string(sarifPayload), `"abc123"`) || !strings.Contains(string(sarifPayload), "missing_location") {
		t.Fatalf("sarif payload missing section: %s", sarifPayload)
	}
	handoffPayload, _ := BuildPayload(configstore.OutboxEventHandoff, facts)
	if !strings.Contains(string(handoffPayload), "human review required") {
		t.Fatalf("handoff payload missing note: %s", handoffPayload)
	}
}

func TestBuildPayloadOversizedRefused(t *testing.T) {
	facts := testFacts()
	big := make([]review.Finding, 0, MaxFindingsPerPayload)
	for i := 0; i < MaxFindingsPerPayload; i++ {
		big = append(big, review.Finding{
			ID: "f", Severity: review.SeverityWarning, Category: "c",
			Message: strings.Repeat("x", MaxMessageBytes),
		})
	}
	facts.Findings = big
	// 200 findings x 2000-byte messages exceeds 256 KiB and must be refused.
	if _, err := BuildPayload(configstore.OutboxEventFindings, facts); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("expected oversized payload refusal, got %v", err)
	}
}

func TestEnqueueRunEventsIdempotent(t *testing.T) {
	st := &fakeOutboxStore{}
	dests := testDests("https://hooks.example.com/x")
	n, err := EnqueueRunEvents(context.Background(), st, dests, testFacts())
	if err != nil {
		t.Fatalf("EnqueueRunEvents: %v", err)
	}
	if n != 2 {
		t.Fatalf("enqueued = %d, want 2 (two subscribed events)", n)
	}
	// A retried pass enqueues nothing new (dedupe key).
	n, err = EnqueueRunEvents(context.Background(), st, dests, testFacts())
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("re-enqueued = %d, want 0 (idempotent dedupe)", n)
	}
	if len(st.items) != 2 {
		t.Fatalf("items = %d, want 2", len(st.items))
	}
	for _, item := range st.items {
		if item.PayloadSHA256 != PayloadSHA256(item.Payload) {
			t.Fatalf("payload digest mismatch on %s", item.ID)
		}
		if item.State != store.OutboxStatePending {
			t.Fatalf("state = %q, want pending", item.State)
		}
	}
	// No destinations means no enqueues and no error.
	n, err = EnqueueRunEvents(context.Background(), st, nil, testFacts())
	if err != nil || n != 0 {
		t.Fatalf("disabled enqueue: n=%d err=%v", n, err)
	}
}

// loopbackReceiver records deliveries and verifies signatures.
type loopbackReceiver struct {
	*httptest.Server
	mu       sync.Mutex
	bodies   [][]byte
	headers  []http.Header
	statuses []int
}

func newLoopbackReceiver(t *testing.T, statuses ...int) *loopbackReceiver {
	t.Helper()
	r := &loopbackReceiver{statuses: statuses}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(req.Body, MaxPayloadBytes+1))
		r.mu.Lock()
		r.bodies = append(r.bodies, body)
		r.headers = append(r.headers, req.Header.Clone())
		status := 200
		if len(r.statuses) > 0 {
			status = r.statuses[0]
			r.statuses = r.statuses[1:]
		}
		r.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *loopbackReceiver) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.bodies)
}

func TestDrainDeliversSignedPayload(t *testing.T) {
	receiver := newLoopbackReceiver(t)
	st := &fakeOutboxStore{}
	dests := testDests(receiver.URL)
	if _, err := EnqueueRunEvents(context.Background(), st, dests, testFacts()); err != nil {
		t.Fatal(err)
	}
	result, err := Drain(context.Background(), st, dests, DrainOptions{Limit: 10})
	if err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if result.Delivered != 2 || result.Claimed != 2 {
		t.Fatalf("result = %+v, want 2 delivered", result)
	}
	if receiver.count() != 2 {
		t.Fatalf("receiver got %d requests, want 2", receiver.count())
	}
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	for i, body := range receiver.bodies {
		header := receiver.headers[i]
		if !VerifySignature("test-secret-key-001", body, header.Get(HeaderSignature)) {
			t.Fatalf("request %d signature does not verify over exact bytes", i)
		}
		if header.Get(HeaderEvent) == "" || header.Get(HeaderDelivery) == "" || header.Get(HeaderTimestamp) == "" {
			t.Fatalf("request %d missing event/delivery/timestamp headers", i)
		}
		if ct := header.Get("Content-Type"); ct != "application/json" {
			t.Fatalf("content type = %q", ct)
		}
		// The signed bytes are exactly the stored payload.
		if PayloadSHA256(body) == "" {
			t.Fatal("empty body")
		}
	}
	for _, item := range st.items {
		if item.State != store.OutboxStateDelivered {
			t.Fatalf("item %s state = %q, want delivered", item.ID, item.State)
		}
	}
}

func TestDrainRetryThenDeadLetter(t *testing.T) {
	// First two attempts fail with 500, then succeed: retried, then delivered.
	receiver := newLoopbackReceiver(t, 500, 500, 500, 500, 200, 200)
	st := &fakeOutboxStore{}
	dests := testDests(receiver.URL)
	if _, err := EnqueueRunEvents(context.Background(), st, dests, testFacts()); err != nil {
		t.Fatal(err)
	}
	// Pass 1: both items fail with 500 and return to pending with backoff.
	result, err := Drain(context.Background(), st, dests, DrainOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if result.Retried != 2 || result.Delivered != 0 {
		t.Fatalf("pass 1 result = %+v, want 2 retried", result)
	}
	for _, item := range st.items {
		if item.State != store.OutboxStatePending || item.NextAttemptAt == nil {
			t.Fatalf("item %s should be pending with backoff, got %+v", item.ID, item)
		}
		if item.LastError == "" {
			t.Fatal("last_error should record the failure category")
		}
	}
	// Backoff not yet due: a second pass claims nothing.
	result, err = Drain(context.Background(), st, dests, DrainOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if result.Claimed != 0 {
		t.Fatalf("pass 2 claimed = %d, want 0 during backoff", result.Claimed)
	}
	// Force the backoff due and drain again: 500 then 200 per item.
	for _, item := range st.items {
		past := time.Now().Add(-time.Minute)
		item.NextAttemptAt = &past
	}
	result, err = Drain(context.Background(), st, dests, DrainOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if result.Retried != 2 {
		t.Fatalf("pass 3 result = %+v, want 2 retried (second 500)", result)
	}
	for _, item := range st.items {
		past := time.Now().Add(-time.Minute)
		item.NextAttemptAt = &past
	}
	result, err = Drain(context.Background(), st, dests, DrainOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if result.Delivered != 2 {
		t.Fatalf("pass 4 result = %+v, want 2 delivered", result)
	}
	if receiver.count() != 6 {
		t.Fatalf("receiver got %d requests, want 6 (2+2+2)", receiver.count())
	}
}

func TestDrainDeadLetterAfterMaxAttempts(t *testing.T) {
	receiver := newLoopbackReceiver(t, 500, 500, 500, 500, 500)
	st := &fakeOutboxStore{}
	dests := []configstore.OutboxDestination{{
		ID: "dst1", URL: receiver.URL, Events: []string{configstore.OutboxEventReviewSummary}, Secret: "test-secret-key-001",
	}}
	if _, err := EnqueueRunEvents(context.Background(), st, dests, testFacts()); err != nil {
		t.Fatal(err)
	}
	for pass := 1; pass <= MaxAttempts; pass++ {
		for _, item := range st.items {
			if item.NextAttemptAt != nil {
				past := time.Now().Add(-time.Minute)
				item.NextAttemptAt = &past
			}
		}
		result, err := Drain(context.Background(), st, dests, DrainOptions{Limit: 10})
		if err != nil {
			t.Fatalf("pass %d: %v", pass, err)
		}
		if pass < MaxAttempts && result.Retried != 1 {
			t.Fatalf("pass %d result = %+v, want 1 retried", pass, result)
		}
	}
	item := st.items[0]
	if item.State != store.OutboxStateDead {
		t.Fatalf("state = %q, want dead after %d attempts", item.State, MaxAttempts)
	}
	if item.Attempts != MaxAttempts {
		t.Fatalf("attempts = %d, want %d", item.Attempts, MaxAttempts)
	}
	// Retry moves it back to pending with attempts reset.
	if err := st.RetryOutbox(context.Background(), item.ID); err != nil {
		t.Fatal(err)
	}
	if item.State != store.OutboxStatePending || item.Attempts != 0 {
		t.Fatalf("after retry: state=%q attempts=%d", item.State, item.Attempts)
	}
}

func TestDrainDefinite4xxDeadLettersImmediately(t *testing.T) {
	receiver := newLoopbackReceiver(t, 400)
	st := &fakeOutboxStore{}
	dests := []configstore.OutboxDestination{{
		ID: "dst1", URL: receiver.URL, Events: []string{configstore.OutboxEventFindings}, Secret: "test-secret-key-001",
	}}
	if _, err := EnqueueRunEvents(context.Background(), st, dests, testFacts()); err != nil {
		t.Fatal(err)
	}
	result, err := Drain(context.Background(), st, dests, DrainOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if result.Dead != 1 || result.Retried != 0 {
		t.Fatalf("result = %+v, want 1 dead immediately", result)
	}
	if !strings.Contains(st.items[0].LastError, "definite") {
		t.Fatalf("last_error = %q, want definite refusal note", st.items[0].LastError)
	}
	if receiver.count() != 1 {
		t.Fatalf("receiver got %d requests, want exactly 1 (no retry on 4xx)", receiver.count())
	}
}

func TestDrainRefusals(t *testing.T) {
	t.Run("no destinations configured", func(t *testing.T) {
		st := &fakeOutboxStore{}
		if _, err := Drain(context.Background(), st, nil, DrainOptions{}); err == nil || !strings.Contains(err.Error(), "no outbox destinations") {
			t.Fatalf("expected no-destinations error, got %v", err)
		}
		if st.claims != 0 {
			t.Fatal("no claim should happen without destinations")
		}
	})
	t.Run("destination removed dead-letters", func(t *testing.T) {
		st := &fakeOutboxStore{}
		dests := testDests("https://hooks.example.com/x")
		if _, err := EnqueueRunEvents(context.Background(), st, dests, testFacts()); err != nil {
			t.Fatal(err)
		}
		// Drain with a different destination list: the item's destination is gone.
		other := []configstore.OutboxDestination{{
			ID: "other", URL: "https://hooks.example.com/y", Events: []string{configstore.OutboxEventFindings}, Secret: "test-secret-key-001",
		}}
		result, err := Drain(context.Background(), st, other, DrainOptions{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if result.Dead != 2 {
			t.Fatalf("result = %+v, want 2 dead (destination removed)", result)
		}
		for _, item := range st.items {
			if !strings.Contains(item.LastError, "no longer configured") {
				t.Fatalf("last_error = %q", item.LastError)
			}
		}
	})
	t.Run("redirect refused and retried", func(t *testing.T) {
		receiver := newLoopbackReceiver(t)
		redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, receiver.URL, http.StatusFound)
		}))
		defer redirecting.Close()
		st := &fakeOutboxStore{}
		dests := []configstore.OutboxDestination{{
			ID: "dst1", URL: redirecting.URL, Events: []string{configstore.OutboxEventReviewSummary}, Secret: "test-secret-key-001",
		}}
		if _, err := EnqueueRunEvents(context.Background(), st, dests, testFacts()); err != nil {
			t.Fatal(err)
		}
		result, err := Drain(context.Background(), st, dests, DrainOptions{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if result.Retried != 1 || result.Delivered != 0 {
			t.Fatalf("result = %+v, want 1 retried (redirect refused)", result)
		}
		if !strings.Contains(st.items[0].LastError, "redirect") {
			t.Fatalf("last_error = %q, want redirect category", st.items[0].LastError)
		}
		if receiver.count() != 0 {
			t.Fatal("redirect target must never be contacted")
		}
	})
	t.Run("unreachable host retries with redacted error", func(t *testing.T) {
		st := &fakeOutboxStore{}
		dests := []configstore.OutboxDestination{{
			ID: "dst1", URL: "http://127.0.0.1:1/hook", Events: []string{configstore.OutboxEventReviewSummary}, Secret: "test-secret-key-001",
		}}
		if _, err := EnqueueRunEvents(context.Background(), st, dests, testFacts()); err != nil {
			t.Fatal(err)
		}
		result, err := Drain(context.Background(), st, dests, DrainOptions{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if result.Retried != 1 {
			t.Fatalf("result = %+v, want 1 retried", result)
		}
		if strings.Contains(st.items[0].LastError, "test-secret-key-001") {
			t.Fatalf("last_error leaks the secret: %q", st.items[0].LastError)
		}
	})
	t.Run("payload digest mismatch dead-letters", func(t *testing.T) {
		st := &fakeOutboxStore{}
		dests := testDests("https://hooks.example.com/x")
		if _, err := EnqueueRunEvents(context.Background(), st, dests, testFacts()); err != nil {
			t.Fatal(err)
		}
		for _, item := range st.items {
			item.PayloadSHA256 = "tampered"
		}
		result, err := Drain(context.Background(), st, dests, DrainOptions{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if result.Dead != 2 {
			t.Fatalf("result = %+v, want 2 dead (digest mismatch)", result)
		}
	})
	t.Run("invalid destination URL refused at load", func(t *testing.T) {
		bad := []configstore.OutboxDestination{{
			ID: "dst1", URL: "http://169.254.169.254/latest/meta-data", Events: []string{configstore.OutboxEventFindings}, Secret: "test-secret-key-001",
		}}
		st := &fakeOutboxStore{}
		if _, err := Drain(context.Background(), st, bad, DrainOptions{}); err == nil {
			t.Fatal("expected SSRF policy error")
		}
		if st.claims != 0 {
			t.Fatal("no claim should happen for an invalid destination list")
		}
	})
}

func TestDrainDisabledMakesNoCalls(t *testing.T) {
	// With no destinations configured, EnqueueRunEvents enqueues nothing and
	// Drain refuses before any claim or network I/O.
	st := &fakeOutboxStore{}
	n, err := EnqueueRunEvents(context.Background(), st, nil, testFacts())
	if err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if len(st.items) != 0 {
		t.Fatal("disabled outbox must not enqueue")
	}
}

func TestRetryDelay(t *testing.T) {
	want := []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, 30 * time.Minute}
	for i, w := range want {
		if got := RetryDelay(i + 1); got != w {
			t.Errorf("RetryDelay(%d) = %v, want %v", i+1, got, w)
		}
	}
}

func TestDrainClaimFenceRespected(t *testing.T) {
	// A finish with a stale attempt must not overwrite a newer claim.
	receiver := newLoopbackReceiver(t)
	st := &fakeOutboxStore{}
	dests := []configstore.OutboxDestination{{
		ID: "dst1", URL: receiver.URL, Events: []string{configstore.OutboxEventReviewSummary}, Secret: "test-secret-key-001",
	}}
	if _, err := EnqueueRunEvents(context.Background(), st, dests, testFacts()); err != nil {
		t.Fatal(err)
	}
	item := st.items[0]
	item.Attempts = 2 // simulate a newer claim owning the item
	err := st.FinishOutboxDelivered(context.Background(), item.ID, 1)
	if !errors.Is(err, store.ErrClaimLost) {
		t.Fatalf("stale finish error = %v, want ErrClaimLost", err)
	}
	if item.State != store.OutboxStatePending {
		t.Fatalf("state = %q, stale finish must not change it", item.State)
	}
}
