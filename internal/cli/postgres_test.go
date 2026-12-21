package cli

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

const testPostgresDSN = "host=127.0.0.1 port=5434 user=diffotter password=diffotter dbname=diffotter sslmode=disable"

func openTestPostgres(t *testing.T) *postgres.Store {
	t.Helper()
	s, err := postgres.Open(testPostgresDSN)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func signedCLIRequest(deliveryID string, body []byte, signingSecret []byte) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/github", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(github.EventHeader, "pull_request")
	req.Header.Set(github.DeliveryHeader, deliveryID)
	mac := hmac.New(sha256.New, signingSecret)
	_, _ = mac.Write(body)
	req.Header.Set(github.SignatureHeader, "sha256="+hex.EncodeToString(mac.Sum(nil)))
	return req
}

func TestPostgresWebhookAcksAfterPersistence(t *testing.T) {
	pgStore := openTestPostgres(t)
	secret := []byte("test-secret")
	deliveryID := fmt.Sprintf("cli-dsn-%d", time.Now().UnixNano())
	body := []byte(`{"action":"opened","installation":{"id":99},"repository":{"id":123,"full_name":"octo/example"},"pull_request":{"number":42,"state":"open","draft":false,"merged":false,"base":{"ref":"main","sha":"1111111111111111111111111111111111111111"},"head":{"ref":"feature","sha":"2222222222222222222222222222222222222222"}}}`)
	handler := &github.Handler{Secret: secret, Store: postgresDeliveryStore{store: pgStore}}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedCLIRequest(deliveryID, body, secret))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("first delivery status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, signedCLIRequest(deliveryID, body, secret))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"duplicate"`) {
		t.Fatalf("redelivery status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, signedCLIRequest(deliveryID+"-bad", body, []byte("other-secret")))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad signature status = %d, body = %s", rec.Code, rec.Body.String())
	}

	deliveries, err := listPostgresDeliveries(context.Background(), pgStore)
	if err != nil {
		t.Fatalf("ListDeliveries: %v", err)
	}
	count := 0
	for _, d := range deliveries {
		if d.DeliveryID == deliveryID {
			count++
		}
		if d.DeliveryID == deliveryID+"-bad" {
			t.Fatalf("rejected delivery %q was persisted", d.DeliveryID)
		}
	}
	if count != 1 {
		t.Fatalf("persisted deliveries for %q = %d, want 1", deliveryID, count)
	}
}

func TestPostgresWebhookNoAckAfterFailedPersist(t *testing.T) {
	pgStore, err := postgres.Open(testPostgresDSN)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := pgStore.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	secret := []byte("test-secret")
	body := []byte(`{"action":"opened"}`)
	handler := &github.Handler{Secret: secret, Store: postgresDeliveryStore{store: pgStore}}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedCLIRequest(fmt.Sprintf("cli-dsn-closed-%d", time.Now().UnixNano()), body, secret))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"error":"delivery_not_recorded"`) {
		t.Fatalf("closed store status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestWorkerPostgresDSNClassifies(t *testing.T) {
	pgStore := openTestPostgres(t)
	deliveryID := fmt.Sprintf("cli-worker-%d", time.Now().UnixNano())
	body := []byte(`{"action":"opened","installation":{"id":99},"repository":{"id":123,"full_name":"octo/example"},"pull_request":{"number":42,"state":"open","draft":false,"merged":false,"base":{"ref":"main","sha":"1111111111111111111111111111111111111111"},"head":{"ref":"feature","sha":"2222222222222222222222222222222222222222"}}}`)
	if _, err := pgStore.RecordDelivery(context.Background(), &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: body}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testPostgresDSN)
	if code != 0 && code != 1 {
		t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	want := "delivery " + deliveryID + " event=pull_request action=review"
	if !strings.Contains(out, want) {
		t.Fatalf("stdout=%q missing %q (code=%d stderr=%q)", out, want, code, errOut)
	}
}

var workerLineIDs = regexp.MustCompile(`snapshot=(\S+) run=(\S+)`)

func workerIDsForDelivery(t *testing.T, out, deliveryID string) (store.ID, store.ID) {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, "delivery "+deliveryID+" ") {
			continue
		}
		m := workerLineIDs.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("line %q missing snapshot/run ids", line)
		}
		return store.ID(m[1]), store.ID(m[2])
	}
	t.Fatalf("stdout missing delivery %q:\n%s", deliveryID, out)
	return "", ""
}

func TestWorkerPostgresPersistsSupersedesAndCancels(t *testing.T) {
	pgStore := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	prNumber := int(nano%1000000000) + 1000000
	repoID := int64(800000000 + nano%100000000)
	head1 := "2222222222222222222222222222222222222222"
	head2 := "3333333333333333333333333333333333333333"
	prPayload := func(action, head string) []byte {
		return []byte(fmt.Sprintf(`{"action":%q,"installation":{"id":99},"repository":{"id":%d,"full_name":"octo/example"},"pull_request":{"number":%d,"state":"open","draft":false,"merged":false,"base":{"ref":"main","sha":"1111111111111111111111111111111111111111"},"head":{"ref":"feature","sha":%q}}}`, action, repoID, prNumber, head))
	}
	record := func(event, deliveryID string, body []byte) {
		t.Helper()
		if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: event, DeliveryID: deliveryID, Body: body}); err != nil {
			t.Fatalf("RecordDelivery %s: %v", deliveryID, err)
		}
	}
	runWorker := func() string {
		t.Helper()
		code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testPostgresDSN)
		if code != 0 && code != 1 {
			t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
		}
		return out
	}

	del1 := fmt.Sprintf("cli-w1-%d", nano)
	record("pull_request", del1, prPayload("opened", head1))
	snap1, run1 := workerIDsForDelivery(t, runWorker(), del1)

	snap2, run2 := workerIDsForDelivery(t, runWorker(), del1)
	if snap1 != snap2 || run1 != run2 {
		t.Fatalf("retry duplicated work: first (%s,%s), second (%s,%s)", snap1, run1, snap2, run2)
	}
	gotRun, err := pgStore.GetRun(ctx, run1)
	if err != nil {
		t.Fatalf("GetRun %s: %v", run1, err)
	}
	if gotRun.State != review.StatePending {
		t.Fatalf("run state = %q, want pending", gotRun.State)
	}
	gotSnap, err := pgStore.GetSnapshot(ctx, snap1)
	if err != nil {
		t.Fatalf("GetSnapshot %s: %v", snap1, err)
	}
	if gotSnap.Complete || gotSnap.Head != head1 || gotSnap.PullRequestNumber != int64(prNumber) || len(gotSnap.IncompleteReasons) != 1 {
		t.Fatalf("snapshot = %+v", gotSnap)
	}

	del2 := fmt.Sprintf("cli-w2-%d", nano)
	record("pull_request", del2, prPayload("synchronize", head2))
	snap3, run3 := workerIDsForDelivery(t, runWorker(), del2)
	if snap3 == snap1 || run3 == run1 {
		t.Fatalf("new head reused old snapshot/run: (%s,%s)", snap3, run3)
	}
	oldRun, err := pgStore.GetRun(ctx, run1)
	if err != nil {
		t.Fatalf("GetRun old: %v", err)
	}
	if oldRun.State != review.StateSuperseded {
		t.Fatalf("old run state = %q, want superseded", oldRun.State)
	}

	del3 := fmt.Sprintf("cli-w3-%d", nano)
	cancelBody := []byte(fmt.Sprintf(`{"action":"deleted","installation":{"id":99},"repository_selection":"selected","repositories":[{"id":%d,"full_name":"octo/example"}]}`, repoID))
	record("installation", del3, cancelBody)
	out := runWorker()
	if !strings.Contains(out, "delivery "+del3+" event=installation action=cancel") || !strings.Contains(out, "canceled=1") {
		t.Fatalf("cancel line missing in:\n%s", out)
	}
	newRun, err := pgStore.GetRun(ctx, run3)
	if err != nil {
		t.Fatalf("GetRun new: %v", err)
	}
	if newRun.State != review.StateCanceled {
		t.Fatalf("new run state = %q, want canceled", newRun.State)
	}
}

func TestWorkerPostgresInstallationRegistersRepositories(t *testing.T) {
	pgStore := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	repoID := int64(700000000 + nano%100000000)
	deliveryID := fmt.Sprintf("cli-inst-%d", nano)
	body := []byte(fmt.Sprintf(`{"action":"created","installation":{"id":4242},"repository_selection":"selected","repositories":[{"id":%d,"full_name":"octo/install"}]}`, repoID))
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "installation", DeliveryID: deliveryID, Body: body}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testPostgresDSN)
	if code != 0 && code != 1 {
		t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	want := "delivery " + deliveryID + " event=installation action=ignore"
	if !strings.Contains(out, want) || !strings.Contains(out, want+" reason=installation action created does not cancel work repositories=1") {
		t.Fatalf("stdout=%q missing %q", out, want)
	}
	found, err := pgStore.GetRepositoryByProvider(ctx, 4242, store.ID(strconv.FormatInt(repoID, 10)))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider: %v", err)
	}
	if found.FullName != "octo/install" || found.RepositorySelection != "selected" || found.WorkspaceID == "" {
		t.Fatalf("repository = %+v", found)
	}
}

func TestWorkerPostgresFetchesPatchAndDetectsStale(t *testing.T) {
	pgStore := openTestPostgres(t)
	ctx := context.Background()
	filePatch := "@@ -1 +1 @@\n-old\n+new"
	wantPatch := "diff --git a/a.go b/a.go\n" + filePatch + "\n"
	newFake := func(headSHA string) *httptest.Server {
		mux := http.NewServeMux()
		mux.HandleFunc("/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer fake-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = fmt.Fprintf(w, `{"number":42,"state":"open","draft":false,"head":{"sha":%q},"base":{"sha":"1111111111111111111111111111111111111111"}}`, headSHA)
		})
		mux.HandleFunc("/repos/octo/example/pulls/42/files", func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintf(w, `[{"filename":"a.go","status":"modified","patch":%q}]`, filePatch)
		})
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		return srv
	}
	prPayload := func(action, head, repoID string) []byte {
		return []byte(fmt.Sprintf(`{"action":%q,"installation":{"id":99},"repository":{"id":%s,"full_name":"octo/example"},"pull_request":{"number":42,"state":"open","draft":false,"merged":false,"base":{"ref":"main","sha":"1111111111111111111111111111111111111111"},"head":{"ref":"feature","sha":%q}}}`, action, repoID, head))
	}
	record := func(deliveryID string, body []byte) {
		t.Helper()
		if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: body}); err != nil {
			t.Fatalf("RecordDelivery %s: %v", deliveryID, err)
		}
	}
	runWorker := func() string {
		t.Helper()
		code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testPostgresDSN)
		if code != 0 && code != 1 {
			t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
		}
		return out
	}

	nano := time.Now().UnixNano()
	repoID := strconv.FormatInt(600000000+nano%100000000, 10)
	srv := newFake("2222222222222222222222222222222222222222")
	t.Setenv("DIFFOTTER_GITHUB_APP_ID", "")
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)

	delFetch := fmt.Sprintf("cli-fetch-%d", nano)
	record(delFetch, prPayload("opened", "2222222222222222222222222222222222222222", repoID))
	snapID, _ := workerIDsForDelivery(t, runWorker(), delFetch)
	snap, err := pgStore.GetSnapshot(ctx, snapID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if !snap.Complete || string(snap.Patch) != wantPatch || len(snap.IncompleteReasons) != 0 {
		t.Fatalf("snapshot complete=%v patch=%q reasons=%v", snap.Complete, snap.Patch, snap.IncompleteReasons)
	}
	sum := sha256.Sum256([]byte(wantPatch))
	if snap.PatchDigest != "sha256:"+hex.EncodeToString(sum[:]) {
		t.Fatalf("patch digest = %q", snap.PatchDigest)
	}

	delStale := fmt.Sprintf("cli-stale-%d", nano)
	repoID2 := strconv.FormatInt(500000000+nano%100000000, 10)
	record(delStale, prPayload("opened", "4444444444444444444444444444444444444444", repoID2))
	out := runWorker()
	if !strings.Contains(out, "delivery "+delStale+" event=pull_request action=review") || !strings.Contains(out, "stale=true") {
		t.Fatalf("stale line missing in:\n%s", out)
	}
	repoRow, err := pgStore.GetRepositoryByProvider(ctx, 99, store.ID(repoID2))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider: %v", err)
	}
	snaps, err := pgStore.ListSnapshots(ctx, repoRow.ID)
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if len(snaps) != 0 {
		t.Fatalf("stale delivery created snapshots: %+v", snaps)
	}
}
