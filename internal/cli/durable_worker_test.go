package cli

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

type mutablePull struct {
	mu    sync.Mutex
	state string
	draft bool
	head  string
	patch string
}

func (m *mutablePull) pullHandler(w http.ResponseWriter, _ *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, _ = fmt.Fprintf(w, `{"number":42,"state":%q,"draft":%t,"head":{"sha":%q},"base":{"sha":"1111111111111111111111111111111111111111"}}`,
		m.state, m.draft, m.head)
}

func (m *mutablePull) filesHandler(w http.ResponseWriter, _ *http.Request) {
	_, _ = fmt.Fprintf(w, `[{"filename":"a.go","status":"modified","patch":%q}]`, m.patch)
}

func (m *mutablePull) set(state string, draft bool, head string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state, m.draft, m.head = state, draft, head
}

const (
	reproBase                      = "1111111111111111111111111111111111111111"
	reproHead                      = "2222222222222222222222222222222222222222"
	fullInstallationPermissions    = `{"metadata":"read","contents":"read","pull_requests":"read"}`
	missingPullRequestsPermissions = `{"metadata":"read","contents":"read"}`
	unknownInstallationPermissions = `{}`
)

func reposJSON(repos []int64) string {
	parts := make([]string, len(repos))
	for i, repo := range repos {
		parts[i] = fmt.Sprintf(`{"id":%d,"full_name":"octo/example"}`, repo)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func recordInstallationEvent(t *testing.T, pgStore *postgres.Store, ctx context.Context, deliveryID string, installationID int64, action, account, selection, permissions string, repos []int64) {
	t.Helper()
	body := fmt.Sprintf(`{"action":%q,"installation":{"id":%d,"account":{"login":%q,"type":"Organization"},"repository_selection":%q,"permissions":%s},"repository_selection":%q,"repositories":%s}`,
		action, installationID, account, selection, permissions, selection, reposJSON(repos))
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "installation", DeliveryID: deliveryID, Body: []byte(body)}); err != nil {
		t.Fatalf("RecordDelivery installation %s: %v", deliveryID, err)
	}
}

func prPullPayload(installationID, repoID int64, number int, baseSHA, headSHA string) []byte {
	return []byte(fmt.Sprintf(`{"action":"opened","installation":{"id":%d},"repository":{"id":%d,"full_name":"octo/example"},"pull_request":{"number":%d,"state":"open","draft":false,"merged":false,"base":{"ref":"main","sha":%q},"head":{"ref":"feature","sha":%q}}}`,
		installationID, repoID, number, baseSHA, headSHA))
}

func TestWorkerPostgresLiveStateDraftClosedAndReopen(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	prNumber := 42
	repoID := int64(500000000 + nano%100000000)
	baseSHA := "1111111111111111111111111111111111111111"
	openHead := "2222222222222222222222222222222222222222"
	newHead := "3333333333333333333333333333333333333333"

	mock := &mutablePull{state: "open", draft: true, head: openHead, patch: "@@ -1 +1,2 @@\n one\n+two"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/octo/example/pulls/42":
			mock.pullHandler(w, r)
		case "/repos/octo/example/pulls/42/files":
			mock.filesHandler(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)

	record := func(deliveryID string, body []byte) {
		t.Helper()
		if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: body}); err != nil {
			t.Fatalf("RecordDelivery: %v", err)
		}
	}
	runWorker := func() string {
		t.Helper()
		code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
		if code != 0 && code != 1 {
			t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
		}
		t.Logf("worker stderr: %s", errOut)
		return out
	}

	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-live-install-%d", nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})

	// Live draft: the payload is reviewable, but the current pull is a draft.
	delDraft := fmt.Sprintf("cli-live-draft-%d", nano)
	record(delDraft, prPullPayload(99, repoID, prNumber, baseSHA, openHead))
	if out := runWorker(); !strings.Contains(out, "delivery "+delDraft+" event=pull_request action=review") || !strings.Contains(out, "current=draft") {
		t.Fatalf("draft delivery not reported as current=draft:\n%s", out)
	}

	// Live closed: same pair, current state is closed.
	mock.set("closed", false, openHead)
	delClosed := fmt.Sprintf("cli-live-closed-%d", nano)
	record(delClosed, prPullPayload(99, repoID, prNumber, baseSHA, openHead))
	if out := runWorker(); !strings.Contains(out, "delivery "+delClosed+" event=pull_request action=review") || !strings.Contains(out, "current=closed") {
		t.Fatalf("closed delivery not reported as current=closed:\n%s", out)
	}

	// Reopen with a new head: the live recheck accepts it and completes the run.
	mock.set("open", false, newHead)
	delReopen := fmt.Sprintf("cli-live-reopen-%d", nano)
	record(delReopen, prPullPayload(99, repoID, prNumber, baseSHA, newHead))
	snapID, runID := workerIDsForDelivery(t, runWorker(), delReopen)

	run, err := pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun reopen: %v", err)
	}
	if run.State != review.StateCompleted || run.Coverage == nil || run.Coverage.FilesSeen != 1 {
		t.Fatalf("reopen run = %+v, want completed with persisted coverage", run)
	}
	snap, err := pgStore.GetSnapshot(ctx, snapID)
	if err != nil {
		t.Fatalf("GetSnapshot reopen: %v", err)
	}
	if !snap.Complete || snap.Base != baseSHA || snap.Head != newHead {
		t.Fatalf("reopen snapshot = %+v, want exact base/head complete", snap)
	}
	repo, err := pgStore.GetRepositoryByProvider(ctx, 99, store.ID(fmt.Sprint(repoID)))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider: %v", err)
	}
	snaps, err := pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if len(snaps) != 1 {
		t.Fatalf("snapshots = %d, want 1 (draft and closed created none)", len(snaps))
	}
}

func TestWorkerPostgresUninstallCancelsPendingAndStaleReplayDoesNotReactivate(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	prNumber := int(nano%1000000000) + 2000000
	repoID := int64(600000000 + nano%100000000)
	baseSHA := "1111111111111111111111111111111111111111"
	head := "2222222222222222222222222222222222222222"

	// Shadow mode: no GitHub token, so the delivery persists an incomplete
	// snapshot and a pending run.
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "")
	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-uninstall-install-%d", nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
	delReview := fmt.Sprintf("cli-uninstall-review-%d", nano)
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: delReview, Body: prPullPayload(99, repoID, prNumber, baseSHA, head)}); err != nil {
		t.Fatalf("RecordDelivery review: %v", err)
	}
	runWorker := func() string {
		t.Helper()
		code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
		if code != 0 && code != 1 {
			t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
		}
		return out
	}
	out := runWorker()
	snapID, runID := workerIDsForDelivery(t, out, delReview)
	run, err := pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun before uninstall: %v", err)
	}
	if run.State != review.StatePending {
		t.Fatalf("run before uninstall = %q, want pending", run.State)
	}

	delUninstall := fmt.Sprintf("cli-uninstall-%d", nano)
	uninstallBody := []byte(fmt.Sprintf(`{"action":"deleted","installation":{"id":99},"repository_selection":"selected","repositories":[{"id":%d,"full_name":"octo/example"}]}`, repoID))
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "installation", DeliveryID: delUninstall, Body: uninstallBody}); err != nil {
		t.Fatalf("RecordDelivery uninstall: %v", err)
	}
	out = runWorker()
	if !strings.Contains(out, "delivery "+delUninstall+" event=installation action=cancel") || !strings.Contains(out, "canceled=1") {
		t.Fatalf("uninstall did not cancel the pending run:\n%s", out)
	}
	run, err = pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun after uninstall: %v", err)
	}
	if run.State != review.StateCanceled {
		t.Fatalf("run after uninstall = %q, want canceled", run.State)
	}

	// A late duplicate of the review delivery (new delivery ID) must not
	// reactivate the canceled run or create a new one.
	delStale := fmt.Sprintf("cli-uninstall-stale-%d", nano)
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: delStale, Body: prPullPayload(99, repoID, prNumber, baseSHA, head)}); err != nil {
		t.Fatalf("RecordDelivery stale: %v", err)
	}
	out = runWorker()
	if !strings.Contains(out, "delivery "+delStale+" event=pull_request action=review") || !strings.Contains(out, "deferred=repository_not_active") {
		t.Fatalf("stale replay not deferred by inactive repository:\n%s", out)
	}
	run, err = pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun after stale replay: %v", err)
	}
	if run.State != review.StateCanceled {
		t.Fatalf("run after stale replay = %q, want still canceled", run.State)
	}
	runs, err := pgStore.ListRunsBySnapshot(ctx, snapID)
	if err != nil {
		t.Fatalf("ListRunsBySnapshot after stale replay: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs after stale replay = %d, want 1 (no reactivation)", len(runs))
	}
}

func TestWorkerPostgresReorderedInstallationEventsLastReceivedWins(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	prNumber := 44
	repoID := int64(950000000 + nano%10000000)
	baseSHA := "1111111111111111111111111111111111111111"
	headA := "2222222222222222222222222222222222222222"
	headB := "3333333333333333333333333333333333333333"

	// Shadow mode: reviews persist pending runs without provider access.
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "")
	record := func(event, deliveryID string, body []byte) {
		t.Helper()
		if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: event, DeliveryID: deliveryID, Body: body}); err != nil {
			t.Fatalf("RecordDelivery %s: %v", deliveryID, err)
		}
	}
	runWorker := func() string {
		t.Helper()
		code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
		if code != 0 && code != 1 {
			t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
		}
		return out
	}

	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-reorder-install-%d", nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
	delOpen := fmt.Sprintf("cli-reorder-open-%d", nano)
	record("pull_request", delOpen, prPullPayload(99, repoID, prNumber, baseSHA, headA))
	_, runA := workerIDsForDelivery(t, runWorker(), delOpen)

	// Deliveries arrive out of order: the suspend is recorded last even though
	// the unsuspend is the logically later transition. Delivery order is
	// authoritative, so the suspend must win and stop pending work.
	delUnsuspendFirst := fmt.Sprintf("cli-reorder-unsuspend-first-%d", nano)
	recordInstallationEvent(t, pgStore, ctx, delUnsuspendFirst, 99, "unsuspend", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
	delSuspendLast := fmt.Sprintf("cli-reorder-suspend-last-%d", nano)
	recordInstallationEvent(t, pgStore, ctx, delSuspendLast, 99, "suspend", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
	out := runWorker()
	if !strings.Contains(out, "delivery "+delUnsuspendFirst+" event=installation action=install") {
		t.Fatalf("unsuspend not reconciled first:\n%s", out)
	}
	if !strings.Contains(out, "delivery "+delSuspendLast+" event=installation action=cancel") || !strings.Contains(out, "canceled=1") {
		t.Fatalf("last suspend did not cancel pending work:\n%s", out)
	}
	if strings.Index(out, "delivery "+delSuspendLast+" ") < strings.Index(out, "delivery "+delUnsuspendFirst+" ") {
		t.Fatalf("suspend was not processed last:\n%s", out)
	}
	run, err := pgStore.GetRun(ctx, runA)
	if err != nil {
		t.Fatalf("GetRun after reordered suspend: %v", err)
	}
	if run.State != review.StateCanceled {
		t.Fatalf("run after reordered suspend = %q, want canceled", run.State)
	}
	repo, err := pgStore.GetRepositoryByProvider(ctx, 99, store.ID(fmt.Sprint(repoID)))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider: %v", err)
	}
	if repo.AccessState != store.RepositoryInactive {
		t.Fatalf("repository access = %q, want inactive after last suspend", repo.AccessState)
	}

	// A review while suspended is deferred and creates no run.
	delSuspended := fmt.Sprintf("cli-reorder-suspended-%d", nano)
	record("pull_request", delSuspended, prPullPayload(99, repoID, prNumber, baseSHA, headB))
	out = runWorker()
	if !strings.Contains(out, "delivery "+delSuspended+" event=pull_request action=review") || !strings.Contains(out, "deferred=repository_not_active") {
		t.Fatalf("review while suspended not deferred:\n%s", out)
	}
	snaps, err := pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if len(snaps) != 1 {
		t.Fatalf("snapshots while suspended = %d, want 1", len(snaps))
	}

	// Access returns with a later unsuspend: the canceled run stays canceled
	// and a new head gets a new run.
	delUnsuspendLast := fmt.Sprintf("cli-reorder-unsuspend-last-%d", nano)
	recordInstallationEvent(t, pgStore, ctx, delUnsuspendLast, 99, "unsuspend", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
	out = runWorker()
	if !strings.Contains(out, "delivery "+delUnsuspendLast+" event=installation action=install") {
		t.Fatalf("final unsuspend not reconciled:\n%s", out)
	}
	delResume := fmt.Sprintf("cli-reorder-resume-%d", nano)
	record("pull_request", delResume, prPullPayload(99, repoID, prNumber, baseSHA, headB))
	_, runB := workerIDsForDelivery(t, runWorker(), delResume)
	if runB == runA {
		t.Fatalf("resume reused canceled run %s", runA)
	}
	run, err = pgStore.GetRun(ctx, runA)
	if err != nil {
		t.Fatalf("GetRun after resume: %v", err)
	}
	if run.State != review.StateCanceled {
		t.Fatalf("old run after resume = %q, want still canceled", run.State)
	}
	newRun, err := pgStore.GetRun(ctx, runB)
	if err != nil {
		t.Fatalf("GetRun new: %v", err)
	}
	if newRun.State != review.StatePending {
		t.Fatalf("new run state = %q, want pending", newRun.State)
	}
}

func TestWorkerPostgresInstallationPermissionAndScopeReconciliation(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	prNumber := 42
	baseSHA := "1111111111111111111111111111111111111111"
	headA := "2222222222222222222222222222222222222222"
	headB := "3333333333333333333333333333333333333333"
	repoA := int64(900000000 + nano%10000000)
	repoB := int64(910000000 + nano%10000000)
	repoC := int64(920000000 + nano%10000000)

	mock := &mutablePull{state: "open", draft: false, head: headA, patch: "@@ -1 +1,2 @@\n one\n+two"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/octo/example/pulls/42":
			mock.pullHandler(w, r)
		case "/repos/octo/example/pulls/42/files":
			mock.filesHandler(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)

	record := func(event, deliveryID string, body []byte) {
		t.Helper()
		if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: event, DeliveryID: deliveryID, Body: body}); err != nil {
			t.Fatalf("RecordDelivery %s: %v", deliveryID, err)
		}
	}
	runWorker := func() string {
		t.Helper()
		code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
		if code != 0 && code != 1 {
			t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
		}
		return out
	}

	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-r-scope-install-%d", nano), 77, "created", "octo-org", "selected", missingPullRequestsPermissions, []int64{repoA})
	delA := fmt.Sprintf("cli-r-scope-a-%d", nano)
	record("pull_request", delA, prPullPayload(77, repoA, prNumber, baseSHA, headA))
	out := runWorker()
	if !strings.Contains(out, "delivery "+delA+" event=pull_request action=review") || !strings.Contains(out, "deferred=perms=missing:pull_requests") {
		t.Fatalf("missing permission delivery not deferred:\n%s", out)
	}
	repoARow, err := pgStore.GetRepositoryByProvider(ctx, 77, store.ID(fmt.Sprint(repoA)))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider A: %v", err)
	}
	snaps, err := pgStore.ListSnapshots(ctx, repoARow.ID)
	if err != nil {
		t.Fatalf("ListSnapshots A: %v", err)
	}
	if len(snaps) != 0 {
		t.Fatalf("deferred delivery created snapshots: %+v", snaps)
	}

	// Grant the missing permission and add B in one modified event.
	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-r-scope-update-%d", nano), 77, "modified", "octo-org", "selected", fullInstallationPermissions, []int64{repoA, repoB})
	delB := fmt.Sprintf("cli-r-scope-b-%d", nano)
	record("pull_request", delB, prPullPayload(77, repoB, prNumber, baseSHA, headA))
	out = runWorker()
	if !strings.Contains(out, "delivery "+delB+" event=pull_request action=review") || !strings.Contains(out, "snapshot=") || !strings.Contains(out, "outcome=completed/clean") {
		t.Fatalf("in-scope delivery after permission update not applied:\n%s", out)
	}

	// A repository outside the authoritative selection defers.
	delC := fmt.Sprintf("cli-r-scope-c-%d", nano)
	record("pull_request", delC, prPullPayload(77, repoC, prNumber, baseSHA, headA))
	out = runWorker()
	if !strings.Contains(out, "delivery "+delC+" event=pull_request action=review") || !strings.Contains(out, "deferred=repository_not_in_installation") {
		t.Fatalf("out-of-scope delivery not deferred:\n%s", out)
	}

	// Reinstall C with a new head; the deferred delivery must not have
	// created a snapshot, so C has exactly one snapshot.
	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-r-scope-add-%d", nano), 77, "modified", "octo-org", "selected", fullInstallationPermissions, []int64{repoA, repoB, repoC})
	mock.set("open", false, headB)
	delC2 := fmt.Sprintf("cli-r-scope-c2-%d", nano)
	record("pull_request", delC2, prPullPayload(77, repoC, prNumber, baseSHA, headB))
	out = runWorker()
	if !strings.Contains(out, "delivery "+delC2+" event=pull_request action=review") || !strings.Contains(out, "snapshot=") {
		t.Fatalf("reinstalled out-of-scope delivery not applied:\n%s", out)
	}
	repoCRow, err := pgStore.GetRepositoryByProvider(ctx, 77, store.ID(fmt.Sprint(repoC)))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider C: %v", err)
	}
	snaps, err = pgStore.ListSnapshots(ctx, repoCRow.ID)
	if err != nil {
		t.Fatalf("ListSnapshots C: %v", err)
	}
	if len(snaps) != 1 {
		t.Fatalf("C snapshots = %d, want 1 (deferred delivery created none)", len(snaps))
	}
	installation, err := pgStore.GetInstallation(ctx, 77)
	if err != nil {
		t.Fatalf("GetInstallation: %v", err)
	}
	if installation.AccessState != store.InstallationActive || installation.LastError != "" || installation.LastSuccessAt == nil {
		t.Fatalf("installation health = %+v", installation)
	}
	if repoCRow.LastError != "" || repoCRow.LastSuccessAt == nil {
		t.Fatalf("repository health = %+v", repoCRow)
	}
}

func TestWorkerPostgresSuspendCancelsAllRepositoriesAndReinstallDoesNotResurrect(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	prNumber := 43
	baseSHA := "1111111111111111111111111111111111111111"
	headA := "2222222222222222222222222222222222222222"
	headB := "3333333333333333333333333333333333333333"
	repoA := int64(930000000 + nano%10000000)
	repoB := int64(940000000 + nano%10000000)

	// Shadow mode: reviews persist pending runs without provider access.
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "")
	record := func(event, deliveryID string, body []byte) {
		t.Helper()
		if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: event, DeliveryID: deliveryID, Body: body}); err != nil {
			t.Fatalf("RecordDelivery %s: %v", deliveryID, err)
		}
	}
	runWorker := func() string {
		t.Helper()
		code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
		if code != 0 && code != 1 {
			t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
		}
		return out
	}

	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-r-suspend-install-%d", nano), 78, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoA, repoB})
	delA1 := fmt.Sprintf("cli-r-suspend-a1-%d", nano)
	record("pull_request", delA1, prPullPayload(78, repoA, prNumber, baseSHA, headA))
	snapA, runA := workerIDsForDelivery(t, runWorker(), delA1)
	delB1 := fmt.Sprintf("cli-r-suspend-b1-%d", nano)
	record("pull_request", delB1, prPullPayload(78, repoB, prNumber, baseSHA, headA))
	_, runB := workerIDsForDelivery(t, runWorker(), delB1)

	// Suspend listing only A must still cancel pending work for every
	// repository of the installation.
	delSuspend := fmt.Sprintf("cli-r-suspend-%d", nano)
	recordInstallationEvent(t, pgStore, ctx, delSuspend, 78, "suspend", "octo-org", "selected", fullInstallationPermissions, []int64{repoA})
	out := runWorker()
	if !strings.Contains(out, "delivery "+delSuspend+" event=installation action=cancel") || !strings.Contains(out, "canceled=2") {
		t.Fatalf("suspend did not cancel all repositories:\n%s", out)
	}
	for _, repoID := range []int64{repoA, repoB} {
		row, err := pgStore.GetRepositoryByProvider(ctx, 78, store.ID(fmt.Sprint(repoID)))
		if err != nil {
			t.Fatalf("GetRepositoryByProvider %d: %v", repoID, err)
		}
		if row.AccessState != store.RepositoryInactive {
			t.Fatalf("repository %d access = %q, want inactive", repoID, row.AccessState)
		}
	}
	for _, runID := range []store.ID{runA, runB} {
		run, err := pgStore.GetRun(ctx, runID)
		if err != nil {
			t.Fatalf("GetRun %s: %v", runID, err)
		}
		if run.State != review.StateCanceled {
			t.Fatalf("run %s state = %q, want canceled", runID, run.State)
		}
	}

	// Inactive repositories defer reviews.
	delA2 := fmt.Sprintf("cli-r-suspend-a2-%d", nano)
	record("pull_request", delA2, prPullPayload(78, repoA, prNumber, baseSHA, headA))
	out = runWorker()
	if !strings.Contains(out, "delivery "+delA2+" event=pull_request action=review") || !strings.Contains(out, "deferred=repository_not_active") {
		t.Fatalf("inactive repository review not deferred:\n%s", out)
	}

	// Reinstall A only: A reactivates, B stays inactive, and the canceled
	// A run is not resurrected; a new head gets a new pending run.
	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-r-suspend-unsuspend-%d", nano), 78, "unsuspend", "octo-org", "selected", fullInstallationPermissions, []int64{repoA})
	delA3 := fmt.Sprintf("cli-r-suspend-a3-%d", nano)
	record("pull_request", delA3, prPullPayload(78, repoA, prNumber, baseSHA, headB))
	out = runWorker()
	if !strings.Contains(out, "delivery "+delA3+" event=pull_request action=review") || !strings.Contains(out, "snapshot=") {
		t.Fatalf("reinstalled repository review not applied:\n%s", out)
	}
	snapA2, runA2 := workerIDsForDelivery(t, out, delA3)
	if snapA2 == snapA || runA2 == runA {
		t.Fatalf("reinstall reused canceled snapshot/run (%s,%s)", snapA2, runA2)
	}
	oldRun, err := pgStore.GetRun(ctx, runA)
	if err != nil {
		t.Fatalf("GetRun old: %v", err)
	}
	if oldRun.State != review.StateCanceled {
		t.Fatalf("old run state = %q, want still canceled", oldRun.State)
	}
	newRun, err := pgStore.GetRun(ctx, runA2)
	if err != nil {
		t.Fatalf("GetRun new: %v", err)
	}
	if newRun.State != review.StatePending {
		t.Fatalf("new run state = %q, want pending shadow run", newRun.State)
	}
	rowB, err := pgStore.GetRepositoryByProvider(ctx, 78, store.ID(fmt.Sprint(repoB)))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider B: %v", err)
	}
	if rowB.AccessState != store.RepositoryInactive {
		t.Fatalf("repository B access = %q, want still inactive", rowB.AccessState)
	}
	delB2 := fmt.Sprintf("cli-r-suspend-b2-%d", nano)
	record("pull_request", delB2, prPullPayload(78, repoB, prNumber, baseSHA, headB))
	out = runWorker()
	if !strings.Contains(out, "delivery "+delB2+" event=pull_request action=review") || !strings.Contains(out, "deferred=repository_not_active") {
		t.Fatalf("inactive B review not deferred:\n%s", out)
	}
}

func TestWorkerPostgresDuplicateHeadAndStaleHeadDoNotDuplicateRuns(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	prNumber := 42
	repoID := int64(800000000 + nano%100000000)
	baseSHA := "1111111111111111111111111111111111111111"
	head := "2222222222222222222222222222222222222222"
	olderHead := "3333333333333333333333333333333333333333"

	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	mock := &mutablePull{state: "open", draft: false, head: head, patch: "@@ -1 +1,2 @@\n one\n+two"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/octo/example/pulls/42":
			mock.pullHandler(w, r)
		case "/repos/octo/example/pulls/42/files":
			mock.filesHandler(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)

	runWorker := func() string {
		t.Helper()
		code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
		if code != 0 && code != 1 {
			t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
		}
		return out
	}
	record := func(deliveryID string, body []byte) {
		t.Helper()
		if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: body}); err != nil {
			t.Fatalf("RecordDelivery: %v", err)
		}
	}

	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-dup-install-%d", nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})

	delFirst := fmt.Sprintf("cli-dup-first-%d", nano)
	record(delFirst, prPullPayload(99, repoID, prNumber, baseSHA, head))
	firstSnap, firstRun := workerIDsForDelivery(t, runWorker(), delFirst)

	// A duplicate of the same pull pair under a new delivery ID is not reprocessed.
	delSecond := fmt.Sprintf("cli-dup-second-%d", nano)
	record(delSecond, prPullPayload(99, repoID, prNumber, baseSHA, head))
	out := runWorker()
	if !strings.Contains(out, "delivery "+delSecond+" event=pull_request action=review") {
		t.Fatalf("duplicate delivery not reported:\n%s", out)
	}
	repo, err := pgStore.GetRepositoryByProvider(ctx, 99, store.ID(fmt.Sprint(repoID)))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider: %v", err)
	}
	snaps, err := pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if len(snaps) != 1 || snaps[0].ID != firstSnap {
		t.Fatalf("snapshots = %+v, want only the first head pair", snaps)
	}
	runs, err := pgStore.ListRunsBySnapshot(ctx, firstSnap)
	if err != nil {
		t.Fatalf("ListRunsBySnapshot: %v", err)
	}
	if len(runs) != 1 || runs[0].ID != firstRun || runs[0].State != review.StateCompleted {
		t.Fatalf("runs after duplicate = %+v, want the single completed run", runs)
	}

	// A delivery for an older head while the live pull has moved on is stale
	// and creates no snapshot or run.
	delStale := fmt.Sprintf("cli-dup-stale-%d", nano)
	record(delStale, prPullPayload(99, repoID, prNumber, baseSHA, olderHead))
	out = runWorker()
	if !strings.Contains(out, "delivery "+delStale+" event=pull_request action=review") || !strings.Contains(out, "stale=true") {
		t.Fatalf("older head not reported stale:\n%s", out)
	}
	snaps, err = pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil {
		t.Fatalf("ListSnapshots after stale: %v", err)
	}
	if len(snaps) != 1 {
		t.Fatalf("snapshots after stale delivery = %d, want 1", len(snaps))
	}
}

func TestWorkerReconcilesRepoEventsAndCancelsClosedPR(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	repoA := int64(930000000 + nano%10000000)
	repoB := int64(940000000 + nano%10000000)
	baseSHA := "1111111111111111111111111111111111111111"
	headSHA := "4444444444444444444444444444444444444444"

	record := func(event, deliveryID string, body []byte) {
		t.Helper()
		if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: event, DeliveryID: deliveryID, Body: body}); err != nil {
			t.Fatalf("RecordDelivery %s: %v", deliveryID, err)
		}
	}
	runWorker := func() string {
		t.Helper()
		code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
		if code != 0 {
			t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
		}
		return out
	}

	// Seed installation with repoA.
	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("repo-ev-inst-%d", nano), 88, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoA})
	runWorker()

	// Add repoB via installation_repositories.
	addBody := []byte(fmt.Sprintf(`{"action":"added","installation":{"id":88},"repository_selection":"selected","repositories_added":[{"id":%d,"full_name":"octo/added-svc"}]}`, repoB))
	record("installation_repositories", fmt.Sprintf("repo-ev-add-%d", nano), addBody)
	out := runWorker()
	if !strings.Contains(out, "action=install reason=installation_repositories added repositories=2") {
		t.Fatalf("add delivery output unexpected:\n%s", out)
	}

	// Replaying membership for an active repository must not undo the operator's opt-in.
	added, err := pgStore.GetRepositoryByProvider(ctx, 88, store.ID(fmt.Sprint(repoB)))
	if err != nil || added.PublishEnabled {
		t.Fatalf("new repo should be in shadow mode: %+v, %v", added, err)
	}
	if _, err := pgStore.SetRepositoryPublishEnabled(ctx, added.ID, true); err != nil {
		t.Fatal(err)
	}
	record("installation_repositories", fmt.Sprintf("repo-ev-replay-%d", nano), addBody)
	runWorker()
	replayed, err := pgStore.GetRepositoryByProvider(ctx, 88, store.ID(fmt.Sprint(repoB)))
	if err != nil || !replayed.PublishEnabled {
		t.Fatalf("membership replay lost publish opt-in: %v", err)
	}

	// Rename repoB keeping its immutable provider ID.
	renameBody := []byte(fmt.Sprintf(`{"action":"renamed","installation":{"id":88},"repository":{"id":%d,"full_name":"octo/renamed-svc"},"changes":{"repository":{"name":{"from":"added-svc"}}}}`, repoB))
	record("repository", fmt.Sprintf("repo-ev-ren-%d", nano), renameBody)
	out = runWorker()
	if !strings.Contains(out, "repository=octo/renamed-svc") {
		t.Fatalf("rename delivery output unexpected:\n%s", out)
	}
	renamedRepo, err := pgStore.GetRepositoryByProvider(ctx, 88, store.ID(fmt.Sprint(repoB)))
	if err != nil || renamedRepo.FullName != "octo/renamed-svc" {
		t.Fatalf("renamedRepo = %+v, err = %v", renamedRepo, err)
	}

	// Create a pending PR run (no GitHub credentials configured so snapshot stays incomplete/pending).
	prOpen := []byte(fmt.Sprintf(`{"action":"opened","installation":{"id":88},"repository":{"id":%d,"full_name":"octo/renamed-svc"},"pull_request":{"number":9,"state":"open","draft":false,"merged":false,"base":{"ref":"main","sha":%q},"head":{"ref":"feat","sha":%q}}}`, repoB, baseSHA, headSHA))
	record("pull_request", fmt.Sprintf("repo-ev-pr-open-%d", nano), prOpen)
	snapID, runID := workerIDsForDelivery(t, runWorker(), fmt.Sprintf("repo-ev-pr-open-%d", nano))
	if snapID == "" || runID == "" {
		t.Fatalf("expected snapshot and run created")
	}

	// Closing the PR cancels its pending run while keeping action=ignore.
	prClosed := []byte(fmt.Sprintf(`{"action":"closed","installation":{"id":88},"repository":{"id":%d,"full_name":"octo/renamed-svc"},"pull_request":{"number":9,"state":"closed","draft":false,"merged":false,"base":{"ref":"main","sha":%q},"head":{"ref":"feat","sha":%q}}}`, repoB, baseSHA, headSHA))
	record("pull_request", fmt.Sprintf("repo-ev-pr-close-%d", nano), prClosed)
	out = runWorker()
	if !strings.Contains(out, "action=ignore") || !strings.Contains(out, "canceled_pr_runs=1") {
		t.Fatalf("closed PR delivery output unexpected:\n%s", out)
	}
	runRow, err := pgStore.GetRun(ctx, runID)
	if err != nil || runRow.State != review.StateCanceled {
		t.Fatalf("run after PR close = %+v, err = %v", runRow, err)
	}

	// Delete repoB via repository deleted event.
	delBody := []byte(fmt.Sprintf(`{"action":"deleted","installation":{"id":88},"repository":{"id":%d,"full_name":"octo/renamed-svc"}}`, repoB))
	record("repository", fmt.Sprintf("repo-ev-del-%d", nano), delBody)
	runWorker()
	deletedRepo, err := pgStore.GetRepositoryByProvider(ctx, 88, store.ID(fmt.Sprint(repoB)))
	if err != nil || deletedRepo.AccessState != store.RepositoryInactive || deletedRepo.PublishEnabled {
		t.Fatalf("deletedRepo = %+v, err = %v", deletedRepo, err)
	}
}

func TestWorkerPostgresConcurrentPassesFinishOnce(t *testing.T) {
	pgStore, _ := openTestPostgres(t)
	ctx := context.Background()
	const deliveries = 20
	nano := time.Now().UnixNano()
	ids := make([]string, 0, deliveries)
	for i := 0; i < deliveries; i++ {
		id := fmt.Sprintf("cli-concurrent-%d-%d", nano, i)
		ids = append(ids, id)
		if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "push", DeliveryID: id, Body: []byte(`{}`)}); err != nil {
			t.Fatalf("RecordDelivery %s: %v", id, err)
		}
	}
	worker := &postgresWorker{store: pgStore}
	type passResult struct {
		count, failed int
		out, errOut   string
		err           error
	}
	results := make(chan passResult, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out, errOut bytes.Buffer
			count, failed, err := runWorkerPass(ctx, worker, pgStore, &out, &errOut)
			results <- passResult{count: count, failed: failed, out: out.String(), errOut: errOut.String(), err: err}
		}()
	}
	wg.Wait()
	close(results)
	total := 0
	combined := ""
	for r := range results {
		if r.err != nil {
			t.Fatalf("concurrent pass error: %v (stdout=%q stderr=%q)", r.err, r.out, r.errOut)
		}
		if r.failed != 0 {
			t.Fatalf("concurrent pass failed=%d stdout=%q stderr=%q", r.failed, r.out, r.errOut)
		}
		total += r.count
		combined += r.out + "\n"
	}
	if total != deliveries {
		t.Fatalf("concurrent passes processed %d deliveries, want %d", total, deliveries)
	}
	for _, id := range ids {
		if n := strings.Count(combined, "delivery "+id+" "); n != 1 {
			t.Fatalf("delivery %s appeared %d times in output, want 1:\n%s", id, n, combined)
		}
	}
	list, err := pgStore.ListDeliveries(ctx)
	if err != nil {
		t.Fatalf("ListDeliveries: %v", err)
	}
	if len(list) != deliveries {
		t.Fatalf("deliveries = %d, want %d", len(list), deliveries)
	}
	for _, d := range list {
		if d.WorkState != store.WorkDone || d.Attempts != 1 {
			t.Fatalf("delivery %s state=%s attempts=%d, want done after one attempt", d.DeliveryID, d.WorkState, d.Attempts)
		}
	}
}

func TestWorkerPostgresExpiredClaimRecoversAfterRestart(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	id := fmt.Sprintf("cli-expired-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "push", DeliveryID: id, Body: []byte(`{}`)}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	claimed, err := pgStore.ClaimDeliveries(ctx, 1, 3, time.Minute)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("first claim = %v, err=%v", claimed, err)
	}
	if claimed[0].Attempts != 1 {
		t.Fatalf("first claim attempts = %d, want 1", claimed[0].Attempts)
	}
	db, err := sql.Open("pgx", testDSN)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, `UPDATE deliveries SET claimed_at = now() - interval '20 minutes' WHERE id=$1`, claimed[0].ID); err != nil {
		t.Fatalf("backdate claim: %v", err)
	}

	// A fresh worker recovers the expired claim and finishes it.
	var out, errOut bytes.Buffer
	count, failed, err := runWorkerPass(ctx, &postgresWorker{store: pgStore}, pgStore, &out, &errOut)
	if err != nil {
		t.Fatalf("runWorkerPass after expiry: %v", err)
	}
	if count != 1 || failed != 0 {
		t.Fatalf("recovery pass count=%d failed=%d, want 1/0 (stdout=%q stderr=%q)", count, failed, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "delivery "+id+" event=push action=ignore") {
		t.Fatalf("recovered delivery line missing:\n%s", out.String())
	}
	got, err := pgStore.GetDelivery(ctx, claimed[0].ID)
	if err != nil {
		t.Fatalf("GetDelivery: %v", err)
	}
	if got.WorkState != store.WorkDone || got.Attempts != 2 || got.ClaimedAt != nil {
		t.Fatalf("recovered delivery = %+v, want done attempt 2 without claim", got)
	}
}

func TestWorkerPostgresPermanentFailureDeadDoesNotBlockLater(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	poisonID := fmt.Sprintf("cli-poison-%d", nano)
	laterID := fmt.Sprintf("cli-later-%d", nano)
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: poisonID, Body: []byte(`{"action":"opened"}`)}); err != nil {
		t.Fatalf("RecordDelivery poison: %v", err)
	}
	db, err := sql.Open("pgx", testDSN)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	runPass := func() (int, int, string, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		count, failed, err := runWorkerPass(ctx, &postgresWorker{store: pgStore}, pgStore, &out, &errOut)
		if err != nil {
			t.Fatalf("runWorkerPass: %v", err)
		}
		return count, failed, out.String(), errOut.String()
	}
	makeDue := func() {
		t.Helper()
		if _, err := db.ExecContext(ctx, `UPDATE deliveries SET next_attempt_at = now() - interval '1 second' WHERE delivery_id=$1`, poisonID); err != nil {
			t.Fatalf("make poison due: %v", err)
		}
	}

	count, failed, _, _ := runPass()
	if count != 1 || failed != 1 {
		t.Fatalf("first failing pass count=%d failed=%d, want 1/1", count, failed)
	}
	state, attempts, next, lastError := loadWorkerDeliveryRow(t, db, poisonID)
	if state != "pending" || attempts != 1 || lastError == "" {
		t.Fatalf("after attempt 1 state=%s attempts=%d last_error=%q", state, attempts, lastError)
	}
	if !next.Valid {
		t.Fatalf("after attempt 1 next_attempt_at is NULL")
	}
	if wait := time.Until(next.Time); wait < 20*time.Second || wait > 2*time.Minute {
		t.Fatalf("first retry delay = %s, want about 1 minute", wait)
	}
	if count, failed, _, _ := runPass(); count != 0 || failed != 0 {
		t.Fatalf("immediate pass before backoff count=%d failed=%d, want 0/0", count, failed)
	}

	makeDue()
	count, failed, _, _ = runPass()
	if count != 1 || failed != 1 {
		t.Fatalf("second failing pass count=%d failed=%d, want 1/1", count, failed)
	}
	state, attempts, next, _ = loadWorkerDeliveryRow(t, db, poisonID)
	if state != "pending" || attempts != 2 {
		t.Fatalf("after attempt 2 state=%s attempts=%d, want pending at 2", state, attempts)
	}
	if !next.Valid {
		t.Fatalf("after attempt 2 next_attempt_at is NULL")
	}
	if wait := time.Until(next.Time); wait < 4*time.Minute || wait > 6*time.Minute {
		t.Fatalf("second retry delay = %s, want about 5 minutes", wait)
	}

	makeDue()
	count, failed, _, _ = runPass()
	if count != 1 || failed != 1 {
		t.Fatalf("third failing pass count=%d failed=%d, want 1/1", count, failed)
	}
	state, attempts, next, lastError = loadWorkerDeliveryRow(t, db, poisonID)
	if state != "dead" || attempts != 3 || next.Valid || lastError == "" {
		t.Fatalf("after attempt 3 state=%s attempts=%d next=%v last_error=%q, want dead at 3", state, attempts, next, lastError)
	}

	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "push", DeliveryID: laterID, Body: []byte(`{}`)}); err != nil {
		t.Fatalf("RecordDelivery later: %v", err)
	}
	count, failed, out, _ := runPass()
	if count != 1 || failed != 0 {
		t.Fatalf("pass after dead count=%d failed=%d, want 1/0 (stdout=%q)", count, failed, out)
	}
	if !strings.Contains(out, "delivery "+laterID+" event=push action=ignore") {
		t.Fatalf("later delivery was not processed:\n%s", out)
	}
	if strings.Contains(out, poisonID) {
		t.Fatalf("dead delivery appeared in output:\n%s", out)
	}
	state, attempts, next, _ = loadWorkerDeliveryRow(t, db, laterID)
	if state != "done" || attempts != 1 || next.Valid {
		t.Fatalf("later delivery state=%s attempts=%d next=%v, want done at 1", state, attempts, next)
	}
}

func TestWorkerPostgresClaimLostWritesNothingButFailure(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	id := fmt.Sprintf("cli-claim-lost-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "push", DeliveryID: id, Body: []byte(`{}`)}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	first, err := pgStore.ClaimDeliveries(ctx, 1, 3, time.Minute)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim = %v, err=%v", first, err)
	}
	if err := pgStore.MarkDeliveryFailed(ctx, first[0].ID, 999, "noop", 3, 0); err != store.ErrClaimLost {
		// Stale attempt must not change the row.
		t.Fatalf("stale mark failed err = %v, want ErrClaimLost", err)
	}
	// Simulate lease expiry and a second worker taking over the claim.
	db, err := sql.Open("pgx", testDSN)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, `UPDATE deliveries SET claimed_at = now() - interval '20 minutes' WHERE id=$1`, first[0].ID); err != nil {
		t.Fatalf("backdate claim: %v", err)
	}
	second, err := pgStore.ClaimDeliveries(ctx, 1, 3, time.Minute)
	if err != nil || len(second) != 1 {
		t.Fatalf("second claim = %v, err=%v", second, err)
	}
	var out, errOut bytes.Buffer
	counts := deliveryCounts{}
	processDeliveries(ctx, &postgresWorker{store: pgStore},
		[]*github.Delivery{{Event: "push", DeliveryID: id, Body: []byte(`{}`)}},
		[]*store.Delivery{first[0]}, &out, &errOut, &counts)
	if out.Len() != 0 {
		t.Fatalf("claim-lost delivery wrote stdout %q, want nothing", out.String())
	}
	if counts.failed != 1 || counts.ignore != 0 || counts.review != 0 {
		t.Fatalf("claim-lost counts = %+v, want failed 1 and no outcome", counts)
	}
	if !strings.Contains(errOut.String(), id) || !strings.Contains(errOut.String(), "claim lost") {
		t.Fatalf("claim-lost stderr = %q, want delivery id and claim lost", errOut.String())
	}
	got, err := pgStore.GetDelivery(ctx, first[0].ID)
	if err != nil {
		t.Fatalf("GetDelivery: %v", err)
	}
	if got.WorkState != store.WorkClaimed || got.Attempts != 2 {
		t.Fatalf("delivery after claim-lost outcome = %+v, want replacement claim preserved", got)
	}
}

func TestWorkerPostgresFetchOutageKeepsDeliveryRetryable(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	repoID := int64(770000000 + nano%10000000)
	installID := fmt.Sprintf("outage-install-%d", nano)
	deliveryID := fmt.Sprintf("outage-pr-%d", nano)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)
	recordInstallationEvent(t, pgStore, ctx, installID, 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: prPullPayload(99, repoID, 42, reproBase, reproHead)}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 1 {
		t.Fatalf("worker exit after outage = %d, want 1\n%s\n%s", code, out, errOut)
	}
	delivery := loadWorkerDelivery(t, pgStore, deliveryID)
	if delivery.WorkState != store.WorkPending || delivery.Attempts != 1 || delivery.NextAttemptAt == nil {
		t.Fatalf("delivery after outage = %+v, want pending attempt 1 with backoff", delivery)
	}
	if !strings.Contains(delivery.LastError, "503") {
		t.Fatalf("delivery last_error = %q, want fetch failure", delivery.LastError)
	}
	repo, err := pgStore.GetRepositoryByProvider(ctx, 99, store.ID(fmt.Sprint(repoID)))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider: %v", err)
	}
	snaps, err := pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if len(snaps) != 1 || snaps[0].Complete {
		t.Fatalf("snapshots after outage = %+v, want one incomplete snapshot", snaps)
	}
	if len(snaps[0].IncompleteReasons) == 0 || !strings.Contains(strings.Join(snaps[0].IncompleteReasons, " "), "patch not fetched") {
		t.Fatalf("snapshot reasons = %v, want patch not fetched", snaps[0].IncompleteReasons)
	}
	runs, err := pgStore.ListRunsBySnapshot(ctx, snaps[0].ID)
	if err != nil {
		t.Fatalf("ListRunsBySnapshot: %v", err)
	}
	if len(runs) != 1 || runs[0].State != review.StatePending {
		t.Fatalf("runs after outage = %+v, want one pending run", runs)
	}
}

func TestWorkerPostgresFetchOutageRecoversAfterHealthyResponse(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	repoID := int64(780000000 + nano%10000000)
	deliveryID := fmt.Sprintf("outage-recover-%d", nano)
	var mu sync.Mutex
	healthy := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ok := healthy
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/repos/octo/example/pulls/42":
			_, _ = fmt.Fprintf(w, `{"number":42,"state":"open","draft":false,"head":{"sha":%q},"base":{"sha":%q}}`, reproHead, reproBase)
		case "/repos/octo/example/pulls/42/files":
			_, _ = fmt.Fprintf(w, `[{"filename":"a.go","status":"modified","patch":%q}]`, "@@ -1 +1,2 @@\n one\n+two")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)
	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("outage-recover-install-%d", nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: prPullPayload(99, repoID, 42, reproBase, reproHead)}); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN); code != 1 {
		t.Fatalf("first worker exit = %d, want 1\n%s\n%s", code, out, errOut)
	}
	mu.Lock()
	healthy = true
	mu.Unlock()
	makeWorkerDeliveryDue(t, testDSN, deliveryID)
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("recovery worker exit = %d, want 0\n%s\n%s", code, out, errOut)
	}
	if !strings.Contains(out, "delivery "+deliveryID+" event=pull_request action=review") || !strings.Contains(out, "outcome=completed/clean") {
		t.Fatalf("recovery output missing review outcome:\n%s", out)
	}
	delivery := loadWorkerDelivery(t, pgStore, deliveryID)
	if delivery.WorkState != store.WorkDone || delivery.Attempts != 2 {
		t.Fatalf("delivery after recovery = %+v, want done attempt 2", delivery)
	}
	repo, err := pgStore.GetRepositoryByProvider(ctx, 99, store.ID(fmt.Sprint(repoID)))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider: %v", err)
	}
	snaps, err := pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if len(snaps) != 1 || !snaps[0].Complete {
		t.Fatalf("snapshots after recovery = %+v, want one complete snapshot", snaps)
	}
	runs, err := pgStore.ListRunsBySnapshot(ctx, snaps[0].ID)
	if err != nil {
		t.Fatalf("ListRunsBySnapshot: %v", err)
	}
	if len(runs) != 1 || runs[0].State != review.StateCompleted || runs[0].Verdict != review.VerdictClean {
		t.Fatalf("runs after recovery = %+v, want one completed clean run", runs)
	}
}

func TestWorkerPostgresFailedFetchEndsDeadAndManualRetryRecovers(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	repoID := int64(790000000 + nano%10000000)
	deliveryID := fmt.Sprintf("outage-dead-%d", nano)
	var mu sync.Mutex
	healthy := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ok := healthy
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/repos/octo/example/pulls/42":
			_, _ = fmt.Fprintf(w, `{"number":42,"state":"open","draft":false,"head":{"sha":%q},"base":{"sha":%q}}`, reproHead, reproBase)
		case "/repos/octo/example/pulls/42/files":
			_, _ = fmt.Fprintf(w, `[{"filename":"a.go","status":"modified","patch":%q}]`, "@@ -1 +1,2 @@\n one\n+two")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)
	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("outage-dead-install-%d", nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: prPullPayload(99, repoID, 42, reproBase, reproHead)}); err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= workerMaxAttempts; attempt++ {
		if attempt > 1 {
			makeWorkerDeliveryDue(t, testDSN, deliveryID)
		}
		code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
		if code != 1 {
			t.Fatalf("worker exit at attempt %d = %d, want 1\n%s\n%s", attempt, code, out, errOut)
		}
		delivery := loadWorkerDelivery(t, pgStore, deliveryID)
		if delivery.Attempts != attempt {
			t.Fatalf("attempt %d: delivery attempts = %d", attempt, delivery.Attempts)
		}
		if attempt < workerMaxAttempts {
			if delivery.WorkState != store.WorkPending || delivery.NextAttemptAt == nil {
				t.Fatalf("attempt %d: delivery = %+v, want pending with backoff", attempt, delivery)
			}
		} else if delivery.WorkState != store.WorkDead || delivery.NextAttemptAt != nil {
			t.Fatalf("final attempt: delivery = %+v, want dead without next attempt", delivery)
		}
	}
	repo, err := pgStore.GetRepositoryByProvider(ctx, 99, store.ID(fmt.Sprint(repoID)))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider: %v", err)
	}
	snaps, err := pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if len(snaps) != 1 || snaps[0].Complete {
		t.Fatalf("snapshots after dead checkout = %+v, want one incomplete snapshot", snaps)
	}
	runs, err := pgStore.ListRunsBySnapshot(ctx, snaps[0].ID)
	if err != nil {
		t.Fatalf("ListRunsBySnapshot: %v", err)
	}
	if len(runs) != 1 || runs[0].State != review.StateFailed || runs[0].Verdict != review.VerdictUnknown {
		t.Fatalf("runs after dead checkout = %+v, want one failed/unknown run", runs)
	}
	if len(runs[0].IncompleteReasons) == 0 || !strings.Contains(strings.Join(runs[0].IncompleteReasons, " "), "patch not fetched") {
		t.Fatalf("failed run reasons = %v, want fetch failure reason", runs[0].IncompleteReasons)
	}

	// Requeue the dead delivery, refuse a second retry while it is pending,
	// then let the healthy worker complete a fresh run on the same snapshot.
	mu.Lock()
	healthy = true
	mu.Unlock()
	code, out, errOut := runCLI(t, t.TempDir(), "deliveries", "retry", deliveryID, "--dsn", testDSN)
	if code != 0 || !strings.Contains(out, "delivery "+deliveryID+" state=pending attempts=0") {
		t.Fatalf("deliveries retry: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	delivery := loadWorkerDelivery(t, pgStore, deliveryID)
	if delivery.WorkState != store.WorkPending || delivery.Attempts != 0 || delivery.NextAttemptAt != nil || delivery.LastError != "" {
		t.Fatalf("delivery after manual retry = %+v, want clean pending attempt 0", delivery)
	}
	if code, _, errOut := runCLI(t, t.TempDir(), "deliveries", "retry", deliveryID, "--dsn", testDSN); code != 1 || !strings.Contains(errOut, "want dead") {
		t.Fatalf("second deliveries retry: code=%d stderr=%q, want refusal", code, errOut)
	}
	if code, _, errOut := runCLI(t, t.TempDir(), "deliveries", "retry", "missing-delivery", "--dsn", testDSN); code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("missing deliveries retry: code=%d stderr=%q, want not found", code, errOut)
	}
	code, out, errOut = runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 || !strings.Contains(out, "delivery "+deliveryID+" event=pull_request action=review") || !strings.Contains(out, "outcome=completed/clean") {
		t.Fatalf("worker after manual retry: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	delivery = loadWorkerDelivery(t, pgStore, deliveryID)
	if delivery.WorkState != store.WorkDone || delivery.Attempts != 1 {
		t.Fatalf("delivery after retry recovery = %+v, want done attempt 1", delivery)
	}
	runs, err = pgStore.ListRunsBySnapshot(ctx, snaps[0].ID)
	if err != nil {
		t.Fatalf("ListRunsBySnapshot after retry: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("runs after retry = %d, want failed history plus new run", len(runs))
	}
	states := map[review.State]int{}
	for _, r := range runs {
		states[r.State]++
	}
	if states[review.StateFailed] != 1 || states[review.StateCompleted] != 1 {
		t.Fatalf("run states after retry = %v, want one failed and one completed", states)
	}
}

func TestWorkerPostgresPullRequestBeforeInstallation(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	repoID := int64(800000000 + nano%10000000)
	deliveryID := fmt.Sprintf("early-pr-%d", nano)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/octo/example/pulls/42":
			_, _ = fmt.Fprintf(w, `{"number":42,"state":"open","draft":false,"head":{"sha":%q},"base":{"sha":%q}}`, reproHead, reproBase)
		case "/repos/octo/example/pulls/42/files":
			_, _ = fmt.Fprintf(w, `[{"filename":"a.go","status":"modified","patch":%q}]`, "@@ -1 +1,2 @@\n one\n+two")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: prPullPayload(99, repoID, 42, reproBase, reproHead)}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 1 {
		t.Fatalf("worker before installation exit = %d, want 1\n%s\n%s", code, out, errOut)
	}
	delivery := loadWorkerDelivery(t, pgStore, deliveryID)
	if delivery.WorkState != store.WorkPending || delivery.Attempts != 1 || delivery.NextAttemptAt == nil {
		t.Fatalf("early PR delivery = %+v, want pending attempt 1 with backoff", delivery)
	}
	if !strings.Contains(delivery.LastError, "installation not registered") {
		t.Fatalf("early PR last_error = %q, want installation not registered", delivery.LastError)
	}

	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("early-install-%d", nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
	// The early PR delivery is still in backoff, so this pass applies the
	// installation first; the next due pass can review the PR.
	if code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN); code != 0 {
		t.Fatalf("worker for installation exit = %d, want 0\n%s\n%s", code, out, errOut)
	}
	makeWorkerDeliveryDue(t, testDSN, deliveryID)
	code, out, errOut = runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("worker after installation exit = %d, want 0\n%s\n%s", code, out, errOut)
	}
	if !strings.Contains(out, "delivery "+deliveryID+" event=pull_request action=review") || !strings.Contains(out, "outcome=completed/clean") {
		t.Fatalf("recovered PR output missing completed outcome:\n%s", out)
	}
	delivery = loadWorkerDelivery(t, pgStore, deliveryID)
	if delivery.WorkState != store.WorkDone || delivery.Attempts != 2 {
		t.Fatalf("delivery after installation = %+v, want done attempt 2", delivery)
	}
	repo, err := pgStore.GetRepositoryByProvider(ctx, 99, store.ID(fmt.Sprint(repoID)))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider: %v", err)
	}
	snaps, err := pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if len(snaps) != 1 || !snaps[0].Complete {
		t.Fatalf("snapshots after installation = %+v, want one complete snapshot", snaps)
	}
	runs, err := pgStore.ListRunsBySnapshot(ctx, snaps[0].ID)
	if err != nil {
		t.Fatalf("ListRunsBySnapshot: %v", err)
	}
	if len(runs) != 1 || runs[0].State != review.StateCompleted {
		t.Fatalf("runs after installation = %+v, want one completed run", runs)
	}
}

func TestWorkerPostgresPullRequestBeforeInstallationEndsDead(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	deliveryID := fmt.Sprintf("early-dead-%d", nano)
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: prPullPayload(99, 777, 42, reproBase, reproHead)}); err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= workerMaxAttempts; attempt++ {
		if attempt > 1 {
			makeWorkerDeliveryDue(t, testDSN, deliveryID)
		}
		code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
		if code != 1 {
			t.Fatalf("worker attempt %d exit = %d, want 1\n%s\n%s", attempt, code, out, errOut)
		}
	}
	delivery := loadWorkerDelivery(t, pgStore, deliveryID)
	if delivery.WorkState != store.WorkDead || delivery.Attempts != workerMaxAttempts || delivery.NextAttemptAt != nil {
		t.Fatalf("early PR after retries = %+v, want dead at %d attempts", delivery, workerMaxAttempts)
	}
	if !strings.Contains(delivery.LastError, "installation 99 has not been recorded yet") {
		t.Fatalf("dead early PR last_error = %q, want clear installation reason", delivery.LastError)
	}
}

func TestWorkerPostgresPatchUnavailableFinishesRunIncomplete(t *testing.T) {
	cases := []struct {
		name     string
		files    string
		extraArg []string
		wantErr  string
	}{
		{
			name:    "unavailable",
			files:   `[{"filename":"a.go","status":"modified"}]`,
			wantErr: "patch unavailable",
		},
		{
			name:     "too large",
			files:    `[{"filename":"a.go","status":"modified","patch":"@@ -1 +1,2 @@\n one\n+two"}]`,
			extraArg: []string{"--max-patch-bytes", "8"},
			wantErr:  "patch exceeds size cap",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pgStore, testDSN := openTestPostgres(t)
			ctx := context.Background()
			nano := time.Now().UnixNano()
			repoID := int64(810000000 + nano%10000000)
			key := strings.ReplaceAll(tc.name, " ", "-")
			deliveryID := fmt.Sprintf("patch-terminal-%s-%d", key, nano)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/octo/example/pulls/42":
					_, _ = fmt.Fprintf(w, `{"number":42,"state":"open","draft":false,"head":{"sha":%q},"base":{"sha":%q}}`, reproHead, reproBase)
				case "/repos/octo/example/pulls/42/files":
					_, _ = w.Write([]byte(tc.files))
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)
			t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
			t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)
			recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("patch-terminal-install-%s-%d", key, nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
			if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: prPullPayload(99, repoID, 42, reproBase, reproHead)}); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"worker", "--dsn", testDSN}, tc.extraArg...)
			code, out, errOut := runCLI(t, t.TempDir(), args...)
			if code != 0 {
				t.Fatalf("worker exit = %d, want 0\n%s\n%s", code, out, errOut)
			}
			if !strings.Contains(out, "delivery "+deliveryID+" event=pull_request action=review") || !strings.Contains(out, "outcome=incomplete/unknown") {
				t.Fatalf("terminal patch output missing incomplete outcome:\n%s", out)
			}
			delivery := loadWorkerDelivery(t, pgStore, deliveryID)
			if delivery.WorkState != store.WorkDone || delivery.Attempts != 1 {
				t.Fatalf("delivery after terminal patch error = %+v, want done attempt 1", delivery)
			}
			repo, err := pgStore.GetRepositoryByProvider(ctx, 99, store.ID(fmt.Sprint(repoID)))
			if err != nil {
				t.Fatalf("GetRepositoryByProvider: %v", err)
			}
			snaps, err := pgStore.ListSnapshots(ctx, repo.ID)
			if err != nil {
				t.Fatalf("ListSnapshots: %v", err)
			}
			if len(snaps) != 1 || snaps[0].Complete {
				t.Fatalf("snapshots after terminal patch error = %+v, want one incomplete snapshot", snaps)
			}
			runs, err := pgStore.ListRunsBySnapshot(ctx, snaps[0].ID)
			if err != nil {
				t.Fatalf("ListRunsBySnapshot: %v", err)
			}
			if len(runs) != 1 || runs[0].State != review.StateIncomplete || runs[0].Verdict != review.VerdictUnknown {
				t.Fatalf("runs after terminal patch error = %+v, want incomplete/unknown", runs)
			}
			if len(runs[0].IncompleteReasons) == 0 || !strings.Contains(strings.Join(runs[0].IncompleteReasons, " "), tc.wantErr) {
				t.Fatalf("incomplete reasons = %v, want %q", runs[0].IncompleteReasons, tc.wantErr)
			}
		})
	}
}

func loadWorkerDelivery(t *testing.T, pgStore *postgres.Store, deliveryID string) *store.Delivery {
	t.Helper()
	list, err := pgStore.ListDeliveries(context.Background())
	if err != nil {
		t.Fatalf("ListDeliveries: %v", err)
	}
	for _, d := range list {
		if d.DeliveryID == deliveryID {
			return d
		}
	}
	t.Fatalf("delivery %s missing", deliveryID)
	return nil
}

func makeWorkerDeliveryDue(t *testing.T, testDSN, deliveryID string) {
	t.Helper()
	db, err := sql.Open("pgx", testDSN)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	res, err := db.Exec(`UPDATE deliveries SET next_attempt_at = now() - interval '1 second' WHERE delivery_id=$1`, deliveryID)
	if err != nil {
		t.Fatalf("make delivery %s due: %v", deliveryID, err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("make delivery %s due: rows=%d err=%v, want 1", deliveryID, n, err)
	}
}

func loadWorkerDeliveryRow(t *testing.T, db *sql.DB, deliveryID string) (string, int, sql.NullTime, string) {
	t.Helper()
	var state, lastError string
	var attempts int
	var next sql.NullTime
	if err := db.QueryRow(`SELECT work_state, attempts, next_attempt_at, last_error FROM deliveries WHERE delivery_id=$1`, deliveryID).
		Scan(&state, &attempts, &next, &lastError); err != nil {
		t.Fatalf("load delivery %s: %v", deliveryID, err)
	}
	return state, attempts, next, lastError
}

// TestWorkerPostgresGHESBasePathReview runs a full worker review against a
// GitHub Enterprise Server style base URL with an /api/v3 path, asserting the
// API version header, the base path prefix and exact base/head persistence.
func TestWorkerPostgresGHESBasePathReview(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	prNumber := 42
	repoID := int64(700000000 + nano%100000000)
	baseSHA := "1111111111111111111111111111111111111111"
	headSHA := "2222222222222222222222222222222222222222"

	var pullCalls, fileCalls atomic.Int32
	check := func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/api/v3/") {
			t.Errorf("request escaped GHES base path: %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return false
		}
		if r.Header.Get("X-GitHub-Api-Version") != github.APIVersion {
			t.Errorf("%s API version = %q, want %q", r.URL.Path, r.Header.Get("X-GitHub-Api-Version"), github.APIVersion)
			w.WriteHeader(http.StatusBadRequest)
			return false
		}
		if r.Header.Get("Authorization") != "Bearer fake-token" {
			t.Errorf("%s missing auth header: %q", r.URL.Path, r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusUnauthorized)
			return false
		}
		return true
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v3/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		if !check(w, r) {
			return
		}
		pullCalls.Add(1)
		_, _ = fmt.Fprintf(w, `{"number":42,"state":"open","draft":false,"head":{"sha":%q},"base":{"sha":%q}}`, headSHA, baseSHA)
	})
	mux.HandleFunc("GET /api/v3/repos/octo/example/pulls/42/files", func(w http.ResponseWriter, r *http.Request) {
		if !check(w, r) {
			return
		}
		fileCalls.Add(1)
		_, _ = w.Write([]byte(`[{"filename":"a.go","status":"modified","patch":"@@ -1 +1,2 @@\n one\n+two"}]`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL+"/api/v3")

	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-ghes-install-%d", nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
	delID := fmt.Sprintf("cli-ghes-pr-%d", nano)
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: delID, Body: prPullPayload(99, repoID, prNumber, baseSHA, headSHA)}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}

	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 && code != 1 {
		t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	snapID, runID := workerIDsForDelivery(t, out, delID)

	run, err := pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.State != review.StateCompleted || run.Coverage == nil || run.Coverage.FilesSeen != 1 {
		t.Fatalf("run = %+v, want completed with persisted coverage", run)
	}
	snap, err := pgStore.GetSnapshot(ctx, snapID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if !snap.Complete || snap.Base != baseSHA || snap.Head != headSHA {
		t.Fatalf("snapshot = %+v, want exact base/head complete", snap)
	}
	if pullCalls.Load() == 0 || fileCalls.Load() == 0 {
		t.Fatalf("GHES endpoints not called: pulls=%d files=%d", pullCalls.Load(), fileCalls.Load())
	}
}
