package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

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
	if err != nil || deletedRepo.AccessState != store.RepositoryInactive {
		t.Fatalf("deletedRepo = %+v, err = %v", deletedRepo, err)
	}
}
