package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

// commandFixture wires a disposable Postgres, a loopback GitHub API fake and
// an optional loopback provider fake for PR comment command worker tests.
type commandFixture struct {
	t       *testing.T
	pgStore *postgres.Store
	dsn     string
	ctx     context.Context
	nano    int64

	instID       int64
	repoProvider int64
	repoID       store.ID
	workspaceID  store.ID
	baseSHA      string
	headSHA      string

	mu        sync.Mutex
	liveHead  string
	pullState string
	draft     bool
	posts     []string
	existing  []string
	failPost  int
}

func newCommandFixture(t *testing.T) *commandFixture {
	t.Helper()
	pgStore, dsn := openTestPostgres(t)
	nano := time.Now().UnixNano()
	f := &commandFixture{
		t:            t,
		pgStore:      pgStore,
		dsn:          dsn,
		ctx:          context.Background(),
		nano:         nano,
		instID:       800000000 + nano%100000000,
		repoProvider: nano%1000000000 + 2000000,
		baseSHA:      "1111111111111111111111111111111111111111",
		headSHA:      "2222222222222222222222222222222222222222",
		liveHead:     "2222222222222222222222222222222222222222",
		pullState:    "open",
	}
	f.repoID = store.NewID("repo")
	ws := &store.Workspace{Name: "shadow"}
	if err := pgStore.CreateWorkspace(f.ctx, ws); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	f.workspaceID = ws.ID
	f.seedInstallation(map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read"})
	f.seedRepository(false)
	f.startGitHubFake()
	return f
}

func (f *commandFixture) seedInstallation(permissions map[string]string) {
	f.t.Helper()
	inst := &store.Installation{
		ID:                  f.instID,
		Forge:               "github",
		AccountLogin:        "octo",
		AccountType:         "Organization",
		RepositorySelection: "selected",
		Permissions:         permissions,
		AccessState:         store.InstallationActive,
	}
	if err := f.pgStore.UpsertInstallation(f.ctx, inst); err != nil {
		f.t.Fatalf("upsert installation: %v", err)
	}
}

func (f *commandFixture) seedRepository(publishEnabled bool) {
	f.t.Helper()
	repo := &store.Repository{
		ID:                  f.repoID,
		Forge:               "github",
		WorkspaceID:         f.workspaceID,
		InstallationID:      f.instID,
		ProviderRepository:  store.ID(fmt.Sprintf("%d", f.repoProvider)),
		Owner:               "octo",
		Name:                "example",
		FullName:            "octo/example",
		RepositorySelection: "selected",
		AccessState:         store.RepositoryActive,
		PublishEnabled:      publishEnabled,
	}
	if _, err := f.pgStore.UpsertRepository(f.ctx, repo); err != nil {
		f.t.Fatalf("upsert repository: %v", err)
	}
}

func (f *commandFixture) startGitHubFake() {
	f.t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case (r.URL.Path == "/repos/octo/example/pulls/42" || r.URL.Path == "/repos/octo/example/pulls/43") && r.Method == http.MethodGet:
			number := 42
			if r.URL.Path == "/repos/octo/example/pulls/43" {
				number = 43
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number": number, "state": f.pullState, "draft": f.draft,
				"head": map[string]any{"sha": f.liveHead, "ref": "feature"},
				"base": map[string]any{"sha": f.baseSHA, "ref": "main"},
			})
		case r.URL.Path == "/repos/octo/example/pulls/42/files" && r.Method == http.MethodGet:
			_, _ = fmt.Fprint(w, `[{"filename":"a.go","status":"modified","patch":"@@ -1 +1,2 @@\n one\n+two"}]`)
		case r.URL.Path == "/repos/octo/example/issues/42/comments" && r.Method == http.MethodGet:
			out := make([]map[string]any, 0, len(f.existing)+len(f.posts))
			for i, body := range f.existing {
				out = append(out, map[string]any{"id": i + 1, "body": body})
			}
			for i, body := range f.posts {
				out = append(out, map[string]any{"id": 5000 + i, "body": body})
			}
			_ = json.NewEncoder(w).Encode(out)
		case r.URL.Path == "/repos/octo/example/issues/42/comments" && r.Method == http.MethodPost:
			body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			var req map[string]any
			_ = json.Unmarshal(body, &req)
			text, _ := req["body"].(string)
			if f.failPost != 0 {
				w.WriteHeader(f.failPost)
				return
			}
			f.posts = append(f.posts, text)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 5000 + len(f.posts), "body": text})
		default:
			http.NotFound(w, r)
		}
	}))
	f.t.Cleanup(srv.Close)
	f.t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	f.t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)
}

func (f *commandFixture) postCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.posts)
}

func (f *commandFixture) setLiveHead(head string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.liveHead = head
}

// seedCompletedReview stores a complete snapshot at headSHA with one
// completed run and one finding, returning the stored finding ID.
func (f *commandFixture) seedCompletedReview(headSHA string) string {
	f.t.Helper()
	snap := &store.Snapshot{
		ID:                store.NewID("snap"),
		RepositoryID:      f.repoID,
		PullRequestNumber: 42,
		Mode:              snapshot.ModeBase,
		Base:              f.baseSHA,
		Head:              headSHA,
		PatchDigest:       "sha256:command-fixture",
		Patch:             []byte("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n one\n+two\n"),
		Complete:          true,
	}
	if err := f.pgStore.CreateSnapshot(f.ctx, snap); err != nil {
		f.t.Fatalf("create snapshot: %v", err)
	}
	run := &store.Run{
		ID:             store.NewID("run"),
		SnapshotID:     snap.ID,
		PolicyRevision: "local-review-v1",
		PolicySource:   "built-in",
		State:          review.StatePending,
		Verdict:        review.VerdictUnknown,
	}
	if err := f.pgStore.CreateRun(f.ctx, run); err != nil {
		f.t.Fatalf("create run: %v", err)
	}
	findings := []*store.Finding{
		{
			RunID:    run.ID,
			Severity: review.SeverityWarning,
			Category: "correctness",
			Message:  "handle expiry before reuse",
			Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 2, EndLine: 2}},
		},
	}
	if err := f.pgStore.CompleteRun(f.ctx, run.ID, review.StateCompleted, review.VerdictNeedsAttention, review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, nil, nil, nil, nil, nil, findings); err != nil {
		f.t.Fatalf("complete run: %v", err)
	}
	stored, err := f.pgStore.ListFindings(f.ctx, run.ID)
	if err != nil || len(stored) != 1 {
		f.t.Fatalf("list findings: %v (%d)", err, len(stored))
	}
	return string(stored[0].ID)
}

// seedPendingReview stores a complete snapshot whose run never completed.
func (f *commandFixture) seedPendingReview(headSHA string) {
	f.t.Helper()
	snap := &store.Snapshot{
		ID:                store.NewID("snap"),
		RepositoryID:      f.repoID,
		PullRequestNumber: 42,
		Mode:              snapshot.ModeBase,
		Base:              f.baseSHA,
		Head:              headSHA,
		PatchDigest:       "sha256:command-fixture",
		Complete:          true,
	}
	if err := f.pgStore.CreateSnapshot(f.ctx, snap); err != nil {
		f.t.Fatalf("create snapshot: %v", err)
	}
	run := &store.Run{
		ID:             store.NewID("run"),
		SnapshotID:     snap.ID,
		PolicyRevision: "local-review-v1",
		PolicySource:   "built-in",
		State:          review.StatePending,
		Verdict:        review.VerdictUnknown,
	}
	if err := f.pgStore.CreateRun(f.ctx, run); err != nil {
		f.t.Fatalf("create run: %v", err)
	}
}

func (f *commandFixture) recordComment(deliveryID string, commentID int64, body, association, senderType, action string) {
	f.t.Helper()
	if action == "" {
		action = "created"
	}
	payload := map[string]any{
		"action":       action,
		"installation": map[string]any{"id": f.instID},
		"repository":   map[string]any{"id": f.repoProvider, "full_name": "octo/example"},
		"issue": map[string]any{
			"number": 42, "state": "open",
			"pull_request": map[string]any{"url": "https://api.github.com/repos/octo/example/pulls/42"},
		},
		"comment": map[string]any{"id": commentID, "body": body, "author_association": association},
		"sender":  map[string]any{"login": "alice", "type": senderType},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		f.t.Fatalf("marshal comment: %v", err)
	}
	if _, err := f.pgStore.RecordDelivery(f.ctx, &store.Delivery{Event: "issue_comment", DeliveryID: deliveryID, Body: raw}); err != nil {
		f.t.Fatalf("record delivery: %v", err)
	}
}

func (f *commandFixture) runWorker(extraArgs ...string) (int, string, string) {
	f.t.Helper()
	args := []string{"worker", "--dsn", f.dsn}
	args = append(args, extraArgs...)
	return runCLI(f.t, f.t.TempDir(), args...)
}

func (f *commandFixture) listReplies() []*store.CommandReply {
	f.t.Helper()
	replies, err := f.pgStore.ListCommandReplies(f.ctx, f.repoID, 42)
	if err != nil {
		f.t.Fatalf("list command replies: %v", err)
	}
	return replies
}

func TestWorkerCommandHelpAnswersWithoutStoredReview(t *testing.T) {
	f := newCommandFixture(t)
	// No snapshot or run exists for this PR/head: help is static and must
	// answer without requiring a prior review.
	f.recordComment(fmt.Sprintf("cmd-help-%d", f.nano), 73, "@diffotter help", "MEMBER", "User", "")

	code, out, errOut := f.runWorker()
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "reply=help:previewed") {
		t.Fatalf("output missing previewed help reply:\n%s", out)
	}
	if f.postCount() != 0 {
		t.Fatalf("gates disabled must write zero comments, got %d", f.postCount())
	}
	replies := f.listReplies()
	if len(replies) != 1 {
		t.Fatalf("replies = %d, want 1", len(replies))
	}
	r := replies[0]
	if r.State != store.CommandReplyStatePreviewed || r.Outcome != store.CommandOutcomeHelp || r.Command != forge.CommandHelp {
		t.Fatalf("help reply state=%q outcome=%q command=%q", r.State, r.Outcome, r.Command)
	}
	for _, want := range []string{"DiffOtter commands for", "/diffotter review", "/diffotter help", "Review Desk"} {
		if !strings.Contains(r.ReplyBody, want) {
			t.Fatalf("help reply missing %q:\n%s", want, r.ReplyBody)
		}
	}
	if !strings.Contains(r.ReplyBody, "<!-- diffotter:cmd=73:help:") {
		t.Fatalf("help reply missing idempotency marker:\n%s", r.ReplyBody)
	}
}

func TestWorkerCommandExplainAnswersFromStoredEvidence(t *testing.T) {
	f := newCommandFixture(t)
	findingID := f.seedCompletedReview(f.headSHA)
	f.recordComment(fmt.Sprintf("cmd-explain-%d", f.nano), 55, "/diffotter explain "+findingID, "MEMBER", "User", "")

	code, out, errOut := f.runWorker()
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "reply=answered:previewed") {
		t.Fatalf("output missing previewed answer:\n%s", out)
	}
	if f.postCount() != 0 {
		t.Fatalf("gates disabled must write zero comments, got %d", f.postCount())
	}
	replies := f.listReplies()
	if len(replies) != 1 {
		t.Fatalf("replies = %d, want 1", len(replies))
	}
	r := replies[0]
	if r.State != store.CommandReplyStatePreviewed || r.Outcome != store.CommandOutcomeAnswered {
		t.Fatalf("reply state=%q outcome=%q", r.State, r.Outcome)
	}
	if r.Command != "explain" || r.FindingID != findingID || r.HeadSHA != f.headSHA || r.CommentID != 55 {
		t.Fatalf("reply identity = %+v", r)
	}
	for _, want := range []string{"handle expiry before reuse", "correctness", "a.go:2", findingID} {
		if !strings.Contains(r.ReplyBody, want) {
			t.Fatalf("reply body missing %q:\n%s", want, r.ReplyBody)
		}
	}
	if !strings.Contains(r.LastError, "skipped:") {
		t.Fatalf("preview must record a skipped reason, got %q", r.LastError)
	}
	if !strings.Contains(r.ReplyBody, "<!-- diffotter:cmd=55:explain:") {
		t.Fatalf("reply body missing idempotency marker:\n%s", r.ReplyBody)
	}
}

func TestWorkerCommandWhyAndSummarizeDeterministic(t *testing.T) {
	f := newCommandFixture(t)
	findingID := f.seedCompletedReview(f.headSHA)
	f.recordComment(fmt.Sprintf("cmd-why-%d", f.nano), 56, "@diffotter why "+findingID, "OWNER", "User", "")
	f.recordComment(fmt.Sprintf("cmd-sum-%d", f.nano), 57, "/diffotter summarize", "MEMBER", "User", "")

	code, out, errOut := f.runWorker()
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if f.postCount() != 0 {
		t.Fatalf("gates disabled must write zero comments, got %d", f.postCount())
	}
	replies := f.listReplies()
	if len(replies) != 2 {
		t.Fatalf("replies = %d, want 2", len(replies))
	}
	byCommand := map[string]*store.CommandReply{}
	for _, r := range replies {
		byCommand[r.Command] = r
	}
	why := byCommand["why"]
	if why == nil || why.Outcome != store.CommandOutcomeAnswered {
		t.Fatalf("why reply = %+v", why)
	}
	for _, want := range []string{"`correctness` check under policy `local-review-v1`", "- Reason: handle expiry before reuse", "a.go:2"} {
		if !strings.Contains(why.ReplyBody, want) {
			t.Fatalf("why body missing %q:\n%s", want, why.ReplyBody)
		}
	}
	sum := byCommand["summarize"]
	if sum == nil || sum.Outcome != store.CommandOutcomeAnswered {
		t.Fatalf("summarize reply = %+v", sum)
	}
	for _, want := range []string{"- State: completed | Verdict: needs_attention", "- Risk:", "- Findings:", "handle expiry before reuse"} {
		if !strings.Contains(sum.ReplyBody, want) {
			t.Fatalf("summarize body missing %q:\n%s", want, sum.ReplyBody)
		}
	}
	if strings.Contains(sum.ReplyBody, ":f=") {
		t.Fatalf("summarize reply must not carry a finding marker segment:\n%s", sum.ReplyBody)
	}
}

func TestWorkerCommandUnknownFindingIDRefused(t *testing.T) {
	f := newCommandFixture(t)
	_ = f.seedCompletedReview(f.headSHA)
	f.recordComment(fmt.Sprintf("cmd-unknown-%d", f.nano), 58, "/diffotter explain f_doesnotexist", "MEMBER", "User", "")

	code, out, errOut := f.runWorker()
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "reply=finding_not_found:previewed") {
		t.Fatalf("output missing not-found refusal:\n%s", out)
	}
	replies := f.listReplies()
	if len(replies) != 1 || replies[0].Outcome != store.CommandOutcomeFindingNotFound {
		t.Fatalf("replies = %+v", replies)
	}
	if strings.Contains(replies[0].ReplyBody, "handle expiry before reuse") {
		t.Fatalf("refusal leaked stored finding data:\n%s", replies[0].ReplyBody)
	}
	if !strings.Contains(replies[0].ReplyBody, "f_doesnotexist") {
		t.Fatalf("refusal must name the requested ID:\n%s", replies[0].ReplyBody)
	}
}

func TestWorkerCommandStaleHeadRefusedWithoutStaleData(t *testing.T) {
	f := newCommandFixture(t)
	_ = f.seedCompletedReview(f.headSHA)
	// The live pull request moved to a new head after the review.
	f.setLiveHead("3333333333333333333333333333333333333333")
	f.recordComment(fmt.Sprintf("cmd-stale-%d", f.nano), 59, "/diffotter summarize", "MEMBER", "User", "")

	code, out, errOut := f.runWorker()
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "reply=stale_head:previewed") {
		t.Fatalf("output missing stale refusal:\n%s", out)
	}
	replies := f.listReplies()
	if len(replies) != 1 || replies[0].Outcome != store.CommandOutcomeStaleHead {
		t.Fatalf("replies = %+v", replies)
	}
	body := replies[0].ReplyBody
	if strings.Contains(body, f.headSHA) || strings.Contains(body, "handle expiry before reuse") {
		t.Fatalf("stale refusal leaked old head or finding data:\n%s", body)
	}
	if !strings.Contains(body, "/diffotter review") {
		t.Fatalf("stale refusal must point at the review command:\n%s", body)
	}
}

func TestWorkerCommandNoCompletedRunRefused(t *testing.T) {
	f := newCommandFixture(t)
	f.seedPendingReview(f.headSHA)
	f.recordComment(fmt.Sprintf("cmd-pending-%d", f.nano), 60, "/diffotter explain abc123", "MEMBER", "User", "")

	code, out, errOut := f.runWorker()
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "reply=no_completed_run:previewed") {
		t.Fatalf("output missing no-completed-run refusal:\n%s", out)
	}
	replies := f.listReplies()
	if len(replies) != 1 || replies[0].Outcome != store.CommandOutcomeNoCompletedRun {
		t.Fatalf("replies = %+v", replies)
	}
}

func TestWorkerCommandWrongPullRequestRefused(t *testing.T) {
	f := newCommandFixture(t)
	_ = f.seedCompletedReview(f.headSHA)
	// Comment on a different pull request number: the stored review for PR 42
	// must never answer for PR 43.
	payload := map[string]any{
		"action":       "created",
		"installation": map[string]any{"id": f.instID},
		"repository":   map[string]any{"id": f.repoProvider, "full_name": "octo/example"},
		"issue": map[string]any{
			"number": 43, "state": "open",
			"pull_request": map[string]any{"url": "https://api.github.com/repos/octo/example/pulls/43"},
		},
		"comment": map[string]any{"id": 61, "body": "/diffotter summarize", "author_association": "MEMBER"},
		"sender":  map[string]any{"login": "alice", "type": "User"},
	}
	raw, _ := json.Marshal(payload)
	if _, err := f.pgStore.RecordDelivery(f.ctx, &store.Delivery{Event: "issue_comment", DeliveryID: fmt.Sprintf("cmd-wrongpr-%d", f.nano), Body: raw}); err != nil {
		t.Fatalf("record delivery: %v", err)
	}

	code, out, errOut := f.runWorker()
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "reply=no_completed_run:previewed") {
		t.Fatalf("output missing cross-PR refusal:\n%s", out)
	}
	replies, err := f.pgStore.ListCommandReplies(f.ctx, f.repoID, 43)
	if err != nil {
		t.Fatalf("list replies: %v", err)
	}
	if len(replies) != 1 || replies[0].Outcome != store.CommandOutcomeNoCompletedRun {
		t.Fatalf("PR 43 replies = %+v, want one no_completed_run refusal", replies)
	}
	if strings.Contains(replies[0].ReplyBody, "handle expiry before reuse") {
		t.Fatalf("cross-PR refusal leaked PR 42 finding data:\n%s", replies[0].ReplyBody)
	}
	// PR 42's own reply list is untouched.
	if n := len(f.listReplies()); n != 0 {
		t.Fatalf("PR 42 replies = %d, want 0", n)
	}
}

func TestWorkerCommandGatesEnabledPostsExactlyOneReply(t *testing.T) {
	f := newCommandFixture(t)
	f.seedInstallation(map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read", "issues": "write"})
	f.seedRepository(true)
	findingID := f.seedCompletedReview(f.headSHA)
	body := "/diffotter explain " + findingID
	f.recordComment(fmt.Sprintf("cmd-pub-%d", f.nano), 62, body, "MEMBER", "User", "")

	code, out, errOut := f.runWorker("--publish-enabled")
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "reply=answered:published:") {
		t.Fatalf("output missing published reply:\n%s", out)
	}
	if f.postCount() != 1 {
		t.Fatalf("post count = %d, want exactly 1", f.postCount())
	}

	// Redelivery of the same comment under a new delivery ID must not post a
	// duplicate: the durable claim returns the published row.
	f.recordComment(fmt.Sprintf("cmd-pub-redeliver-%d", f.nano), 62, body, "MEMBER", "User", "")
	code, out, errOut = f.runWorker("--publish-enabled")
	if code != 0 {
		t.Fatalf("redelivery worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if f.postCount() != 1 {
		t.Fatalf("redelivery posted a duplicate: post count = %d", f.postCount())
	}
	replies := f.listReplies()
	if len(replies) != 1 || replies[0].State != store.CommandReplyStatePublished {
		t.Fatalf("replies = %+v, want one published row", replies)
	}
	if replies[0].ExternalID == "" {
		t.Fatal("published reply must record the external comment ID")
	}
}

func TestWorkerCommandRepoOptInOffPreviewsOnly(t *testing.T) {
	f := newCommandFixture(t)
	f.seedInstallation(map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read", "issues": "write"})
	f.seedRepository(false)
	findingID := f.seedCompletedReview(f.headSHA)
	f.recordComment(fmt.Sprintf("cmd-repooff-%d", f.nano), 63, "/diffotter explain "+findingID, "MEMBER", "User", "")

	code, out, errOut := f.runWorker("--publish-enabled")
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if f.postCount() != 0 {
		t.Fatalf("repo opt-in off must write zero comments, got %d", f.postCount())
	}
	replies := f.listReplies()
	if len(replies) != 1 || replies[0].State != store.CommandReplyStatePreviewed {
		t.Fatalf("replies = %+v, want one previewed row", replies)
	}
	if !strings.Contains(replies[0].LastError, "repository publishing opt-in") {
		t.Fatalf("preview must record the gate reason, got %q", replies[0].LastError)
	}
}

func TestWorkerCommandMissingWritePermissionPreviewsOnly(t *testing.T) {
	f := newCommandFixture(t)
	// Read-only installation: no issues or pull_requests write permission.
	f.seedRepository(true)
	findingID := f.seedCompletedReview(f.headSHA)
	f.recordComment(fmt.Sprintf("cmd-noperm-%d", f.nano), 64, "/diffotter explain "+findingID, "MEMBER", "User", "")

	code, out, errOut := f.runWorker("--publish-enabled")
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if f.postCount() != 0 {
		t.Fatalf("missing write permission must write zero comments, got %d", f.postCount())
	}
	replies := f.listReplies()
	if len(replies) != 1 || !strings.Contains(replies[0].LastError, "write permission") {
		t.Fatalf("replies = %+v", replies)
	}
}

func TestWorkerCommandUnauthorizedBotEditedIgnored(t *testing.T) {
	f := newCommandFixture(t)
	findingID := f.seedCompletedReview(f.headSHA)
	f.recordComment(fmt.Sprintf("cmd-outsider-%d", f.nano), 65, "/diffotter explain "+findingID, "NONE", "User", "")
	f.recordComment(fmt.Sprintf("cmd-bot-%d", f.nano), 66, "/diffotter summarize", "MEMBER", "Bot", "")
	f.recordComment(fmt.Sprintf("cmd-edited-%d", f.nano), 67, "/diffotter summarize", "OWNER", "User", "edited")

	code, out, errOut := f.runWorker("--publish-enabled")
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if f.postCount() != 0 {
		t.Fatalf("ignored commands must write zero comments, got %d", f.postCount())
	}
	if replies := f.listReplies(); len(replies) != 0 {
		t.Fatalf("ignored commands must record no replies, got %+v", replies)
	}
	if !strings.Contains(out, "action=ignore") {
		t.Fatalf("output must show ignored deliveries:\n%s", out)
	}
}

func TestWorkerCommandMalformedHugeInjectionBodiesIgnored(t *testing.T) {
	f := newCommandFixture(t)
	_ = f.seedCompletedReview(f.headSHA)
	bodies := []string{
		"/diffotter explain https://evil.example/x",
		"/diffotter explain $(rm -rf /)",
		"/diffotter explain `code` <!-- x -->",
		"/diffotter summarize please",
		"/diffotter explain",
		"```\n/diffotter summarize\n```",
		"/diffotter explain " + strings.Repeat("a", 200),
		strings.Repeat("x", 70000) + "\n/diffotter summarize",
		"/diffotter explain ab\x00c",
		"/diffotter dance",
	}
	for i, body := range bodies {
		f.recordComment(fmt.Sprintf("cmd-bad-%d-%d", f.nano, i), int64(100+i), body, "MEMBER", "User", "")
	}

	code, out, errOut := f.runWorker("--publish-enabled")
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if f.postCount() != 0 {
		t.Fatalf("malformed bodies must write zero comments, got %d", f.postCount())
	}
	if replies := f.listReplies(); len(replies) != 0 {
		t.Fatalf("malformed bodies must record no replies, got %+v", replies)
	}
}

func TestWorkerCommandMakesNoProviderCalls(t *testing.T) {
	f := newCommandFixture(t)
	var providerCalls atomic.Int32
	provSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"findings\":[]}"}}]}`)
	}))
	defer provSrv.Close()

	findingID := f.seedCompletedReview(f.headSHA)
	f.recordComment(fmt.Sprintf("cmd-noprov-%d", f.nano), 68, "/diffotter explain "+findingID, "MEMBER", "User", "")
	f.recordComment(fmt.Sprintf("cmd-noprov2-%d", f.nano), 69, "/diffotter summarize", "MEMBER", "User", "")

	code, out, errOut := f.runWorker("--model", "test-model", "--provider-url", provSrv.URL+"/v1/chat/completions")
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if providerCalls.Load() != 0 {
		t.Fatalf("query commands must never call the provider, got %d calls", providerCalls.Load())
	}
	if replies := f.listReplies(); len(replies) != 2 {
		t.Fatalf("replies = %d, want 2", len(replies))
	}
}

func TestWorkerCommandReviewAndRerunUnchanged(t *testing.T) {
	f := newCommandFixture(t)
	f.recordComment(fmt.Sprintf("cmd-review-%d", f.nano), 70, "/diffotter review", "MEMBER", "User", "")

	code, out, errOut := f.runWorker()
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "action=command") || !strings.Contains(out, "snapshot=") || !strings.Contains(out, "run=") {
		t.Fatalf("review command must keep creating snapshot and run:\n%s", out)
	}
	if !strings.Contains(out, "outcome=completed") {
		t.Fatalf("review command must complete its run:\n%s", out)
	}
	if replies := f.listReplies(); len(replies) != 0 {
		t.Fatalf("review command must not record command replies, got %+v", replies)
	}

	// rerun follows the same unchanged path.
	f.recordComment(fmt.Sprintf("cmd-rerun-%d", f.nano), 71, "@diffotter rerun", "OWNER", "User", "")
	code, out, errOut = f.runWorker()
	if code != 0 {
		t.Fatalf("rerun worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "action=command") || !strings.Contains(out, "outcome=completed") {
		t.Fatalf("rerun command must keep working:\n%s", out)
	}
}

func TestWorkerCommandReplyAuditEventRecorded(t *testing.T) {
	f := newCommandFixture(t)
	findingID := f.seedCompletedReview(f.headSHA)
	f.recordComment(fmt.Sprintf("cmd-audit-%d", f.nano), 72, "/diffotter explain "+findingID, "MEMBER", "User", "")

	code, _, errOut := f.runWorker()
	if code != 0 {
		t.Fatalf("worker exit %d: stderr=%q", code, errOut)
	}
	page, err := f.pgStore.ListAuditEvents(f.ctx, store.AuditEventFilter{Action: "command.reply"})
	if err != nil {
		t.Fatalf("list audit events: %v", err)
	}
	if len(page.Events) != 1 {
		t.Fatalf("audit events = %d, want 1", len(page.Events))
	}
	event := page.Events[0]
	if event.Detail["mode"] != "explain" || event.Detail["result"] != store.CommandOutcomeAnswered {
		t.Fatalf("audit detail = %+v", event.Detail)
	}
	for key, value := range event.Detail {
		if strings.Contains(value, "handle expiry") {
			t.Fatalf("audit detail %q leaked finding text", key)
		}
	}
}
