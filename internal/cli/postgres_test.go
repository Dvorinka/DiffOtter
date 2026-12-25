package cli

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

// testAdminDSN returns the control DSN used to create isolated test
// databases. DIFFOTTER_TEST_DSN overrides the local development default;
// when set explicitly, connection failures fail instead of skipping. Each
// test gets a fresh migrated database, dropped at cleanup, so the batch
// worker never reprocesses another test's deliveries.
func testAdminDSN() string {
	if v := strings.TrimSpace(os.Getenv("DIFFOTTER_TEST_DSN")); v != "" {
		return v
	}
	return "host=127.0.0.1 port=5434 user=diffotter password=diffotter dbname=diffotter sslmode=disable"
}

var testDBCounter atomic.Int64

func withTestDBName(dsn, name string) string {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		if u, err := url.Parse(dsn); err == nil {
			u.Path = "/" + name
			return u.String()
		}
	}
	fields := strings.Fields(dsn)
	for i, f := range fields {
		if strings.HasPrefix(f, "dbname=") {
			fields[i] = "dbname=" + name
			return strings.Join(fields, " ")
		}
	}
	return dsn + " dbname=" + name
}

func createTestDatabase(t *testing.T) string {
	t.Helper()
	adminDSN := testAdminDSN()
	admin, err := sql.Open("pgx", adminDSN)
	if err != nil {
		t.Fatalf("open test admin db: %v", err)
	}
	defer func() { _ = admin.Close() }()
	if err := admin.Ping(); err != nil {
		if os.Getenv("DIFFOTTER_TEST_DSN") != "" {
			t.Fatalf("postgres unavailable at DIFFOTTER_TEST_DSN: %v", err)
		}
		t.Skipf("postgres unavailable: %v", err)
	}
	name := fmt.Sprintf("diffotter_test_%d_%d", time.Now().UnixNano(), testDBCounter.Add(1))
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		cleanup, err := sql.Open("pgx", adminDSN)
		if err != nil {
			return
		}
		defer func() { _ = cleanup.Close() }()
		_, _ = cleanup.Exec("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1", name)
		_, _ = cleanup.Exec("DROP DATABASE IF EXISTS " + name)
	})
	dsn := withTestDBName(adminDSN, name)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	files, err := filepath.Glob(filepath.Join("..", "store", "migrations", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("list migrations: %v (%d files)", err, len(files))
	}
	sort.Strings(files)
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read migration %s: %v", file, err)
		}
		text := string(data)
		start := strings.Index(text, "-- +goose Up")
		if start < 0 {
			t.Fatalf("migration %s has no Up section", file)
		}
		text = text[start+len("-- +goose Up"):]
		if end := strings.Index(text, "-- +goose Down"); end >= 0 {
			text = text[:end]
		}
		for _, stmt := range strings.Split(text, ";") {
			var kept []string
			for _, line := range strings.Split(stmt, "\n") {
				if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "--") {
					kept = append(kept, line)
				}
			}
			if len(kept) == 0 {
				continue
			}
			if _, err := db.Exec(strings.Join(kept, "\n")); err != nil {
				t.Fatalf("apply migration %s: %v", file, err)
			}
		}
	}
	return dsn
}

func openTestPostgres(t *testing.T) (*postgres.Store, string) {
	t.Helper()
	dsn := createTestDatabase(t)
	s, err := postgres.Open(dsn)
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dsn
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
	pgStore, _ := openTestPostgres(t)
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
	pgStore, _ := openTestPostgres(t)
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
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	deliveryID := fmt.Sprintf("cli-worker-%d", nano)
	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-worker-install-%d", nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{123})
	body := []byte(`{"action":"opened","installation":{"id":99},"repository":{"id":123,"full_name":"octo/example"},"pull_request":{"number":42,"state":"open","draft":false,"merged":false,"base":{"ref":"main","sha":"1111111111111111111111111111111111111111"},"head":{"ref":"feature","sha":"2222222222222222222222222222222222222222"}}}`)
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: body}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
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
	pgStore, testDSN := openTestPostgres(t)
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
		code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
		if code != 0 && code != 1 {
			t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
		}
		return out
	}

	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-w-install-%d", nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})

	del1 := fmt.Sprintf("cli-w1-%d", nano)
	record("pull_request", del1, prPayload("opened", head1))
	snap1, run1 := workerIDsForDelivery(t, runWorker(), del1)

	// Durable claim: the done delivery is not reprocessed on a second pass,
	// and no duplicate snapshot or run is created.
	secondPass := runWorker()
	if strings.Contains(secondPass, "delivery "+del1+" ") {
		t.Fatalf("done delivery reprocessed on second pass:\n%s", secondPass)
	}
	runsAfterRetry, err := pgStore.ListRunsBySnapshot(ctx, snap1)
	if err != nil {
		t.Fatalf("ListRunsBySnapshot: %v", err)
	}
	if len(runsAfterRetry) != 1 {
		t.Fatalf("runs after claimed retry = %d, want 1", len(runsAfterRetry))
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
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	repoID := int64(700000000 + nano%100000000)
	deliveryID := fmt.Sprintf("cli-inst-%d", nano)
	body := []byte(fmt.Sprintf(`{"action":"created","installation":{"id":4242,"account":{"login":"octo-org","type":"Organization"},"repository_selection":"selected","permissions":%s},"repository_selection":"selected","repositories":[{"id":%d,"full_name":"octo/install"}]}`, fullInstallationPermissions, repoID))
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "installation", DeliveryID: deliveryID, Body: body}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 && code != 1 {
		t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	want := "delivery " + deliveryID + " event=installation action=install"
	if !strings.Contains(out, want) || !strings.Contains(out, want+" reason=installation created repositories=1") {
		t.Fatalf("stdout=%q missing %q", out, want)
	}
	installation, err := pgStore.GetInstallation(ctx, 4242)
	if err != nil {
		t.Fatalf("GetInstallation: %v", err)
	}
	if installation.AccountLogin != "octo-org" || installation.AccessState != store.InstallationActive ||
		installation.Permissions["metadata"] != "read" || installation.Permissions["contents"] != "read" ||
		installation.Permissions["pull_requests"] != "read" || installation.RepositorySelection != "selected" {
		t.Fatalf("installation = %+v", installation)
	}
	found, err := pgStore.GetRepositoryByProvider(ctx, 4242, store.ID(strconv.FormatInt(repoID, 10)))
	if err != nil {
		t.Fatalf("GetRepositoryByProvider: %v", err)
	}
	if found.FullName != "octo/install" || found.RepositorySelection != "selected" || found.WorkspaceID == "" ||
		found.AccessState != store.RepositoryActive || found.LastEventAction != "created" {
		t.Fatalf("repository = %+v", found)
	}
}

func TestWorkerPostgresFetchesPatchAndDetectsStale(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	filePatch := "@@ -1 +1 @@\n-old\n+new"
	wantPatch := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n" + filePatch + "\n"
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
		code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
		if code != 0 && code != 1 {
			t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
		}
		return out
	}

	nano := time.Now().UnixNano()
	repoID := strconv.FormatInt(600000000+nano%100000000, 10)
	repoID2 := strconv.FormatInt(500000000+nano%100000000, 10)
	srv := newFake("2222222222222222222222222222222222222222")
	t.Setenv("DIFFOTTER_GITHUB_APP_ID", "")
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)

	delFetch := fmt.Sprintf("cli-fetch-%d", nano)
	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-fetch-install-%d", nano), 99, "created", "octo-org", "all", fullInstallationPermissions,
		[]int64{600000000 + nano%100000000, 500000000 + nano%100000000, 300000000 + nano%100000000, 200000000 + nano%100000000, 150000000 + nano%100000000, 120000000 + nano%100000000, 100000000 + nano%100000000})
	record(delFetch, prPayload("opened", "2222222222222222222222222222222222222222", repoID))
	snapID, runID := workerIDsForDelivery(t, runWorker(), delFetch)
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
	executedRun, err := pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun executed: %v", err)
	}
	if executedRun.State != review.StateCompleted || executedRun.Verdict != review.VerdictClean {
		t.Fatalf("executed run = %+v, want completed/clean", executedRun)
	}
	findings, err := pgStore.ListFindings(ctx, runID)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("findings = %+v, want none for the clean fake patch", findings)
	}

	delStale := fmt.Sprintf("cli-stale-%d", nano)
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

	secretPatch := "@@ -1 +1,2 @@\n one\n+AKIAIOSFODNN7EXAMPLE"
	mux2 := http.NewServeMux()
	mux2.HandleFunc("/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"number":42,"state":"open","draft":false,"head":{"sha":"5555555555555555555555555555555555555555"},"base":{"sha":"1111111111111111111111111111111111111111"}}`))
	})
	mux2.HandleFunc("/repos/octo/example/pulls/42/files", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `[{"filename":"a.txt","status":"modified","patch":%q}]`, secretPatch)
	})
	srv2 := httptest.NewServer(mux2)
	defer srv2.Close()
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv2.URL)
	repoID3 := strconv.FormatInt(300000000+nano%100000000, 10)
	delSecret := fmt.Sprintf("cli-secret-%d", nano)
	record(delSecret, prPayload("opened", "5555555555555555555555555555555555555555", repoID3))
	_, secretRunID := workerIDsForDelivery(t, runWorker(), delSecret)
	secretRun, err := pgStore.GetRun(ctx, secretRunID)
	if err != nil {
		t.Fatalf("GetRun secret: %v", err)
	}
	if secretRun.State != review.StateCompleted || secretRun.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("secret run = %+v, want completed/needs_attention", secretRun)
	}
	secretFindings, err := pgStore.ListFindings(ctx, secretRunID)
	if err != nil {
		t.Fatalf("ListFindings secret: %v", err)
	}
	if len(secretFindings) != 1 || secretFindings[0].Severity != review.SeverityError || secretFindings[0].Category != "secret" {
		t.Fatalf("secret findings = %+v, want one secret error", secretFindings)
	}
	if ev := secretFindings[0].Evidence; len(ev) != 1 || ev[0].Path != "a.txt" || ev[0].Side != review.SideNew || ev[0].StartLine != 2 || ev[0].EndLine != 2 {
		t.Fatalf("secret evidence = %+v, want a.txt new-side line 2", ev)
	}

	assertStaleNoSnapshot := func(name, deliveryID, repoID string) {
		t.Helper()
		out := runWorker()
		if !strings.Contains(out, "delivery "+deliveryID+" event=pull_request action=review") || !strings.Contains(out, "stale=true") {
			t.Fatalf("%s: stale line missing in:\n%s", name, out)
		}
		repoRow, err := pgStore.GetRepositoryByProvider(ctx, 99, store.ID(repoID))
		if err != nil {
			t.Fatalf("%s: GetRepositoryByProvider: %v", name, err)
		}
		snaps, err := pgStore.ListSnapshots(ctx, repoRow.ID)
		if err != nil {
			t.Fatalf("%s: ListSnapshots: %v", name, err)
		}
		if len(snaps) != 0 {
			t.Fatalf("%s: stale delivery created snapshots: %+v", name, snaps)
		}
	}

	// Base-only change: head matches the payload but the live base moved.
	muxBase := http.NewServeMux()
	muxBase.HandleFunc("/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"number":42,"state":"open","draft":false,"head":{"sha":"1212121212121212121212121212121212121212"},"base":{"sha":"9999999999999999999999999999999999999999"}}`))
	})
	muxBase.HandleFunc("/repos/octo/example/pulls/42/files", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `[{"filename":"a.go","status":"modified","patch":%q}]`, filePatch)
	})
	srvBase := httptest.NewServer(muxBase)
	defer srvBase.Close()
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srvBase.URL)
	repoIDBase := strconv.FormatInt(200000000+nano%100000000, 10)
	delBase := fmt.Sprintf("cli-base-%d", nano)
	record(delBase, prPayload("opened", "1212121212121212121212121212121212121212", repoIDBase))
	assertStaleNoSnapshot("base-only change", delBase, repoIDBase)

	// Head moves after page 1 of a paginated fetch: the post-fetch recheck
	// must fail closed before any snapshot is stored for the old pair.
	var flipped atomic.Bool
	muxMid := http.NewServeMux()
	muxMid.HandleFunc("/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		head := "7777777777777777777777777777777777777777"
		if flipped.Load() {
			head = "8888888888888888888888888888888888888888"
		}
		_, _ = fmt.Fprintf(w, `{"number":42,"state":"open","draft":false,"head":{"sha":%q},"base":{"sha":"1111111111111111111111111111111111111111"}}`, head)
	})
	muxMid.HandleFunc("/repos/octo/example/pulls/42/files", func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		if page == "1" {
			flipped.Store(true)
			entries := make([]map[string]any, 100)
			for i := range entries {
				entries[i] = map[string]any{"filename": fmt.Sprintf("f%d.txt", i), "status": "modified", "patch": filePatch}
			}
			_ = json.NewEncoder(w).Encode(entries)
			return
		}
		_, _ = fmt.Fprintf(w, `[{"filename":"last.txt","status":"modified","patch":%q}]`, filePatch)
	})
	srvMid := httptest.NewServer(muxMid)
	defer srvMid.Close()
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srvMid.URL)
	repoIDMid := strconv.FormatInt(150000000+nano%100000000, 10)
	delMid := fmt.Sprintf("cli-mid-%d", nano)
	record(delMid, prPayload("opened", "7777777777777777777777777777777777777777", repoIDMid))
	assertStaleNoSnapshot("head change mid-pagination", delMid, repoIDMid)

	// Known empty patch: the file list is empty, so the review completes
	// clean over zero files instead of staying pending.
	muxEmpty := http.NewServeMux()
	muxEmpty.HandleFunc("/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"number":42,"state":"open","draft":false,"head":{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"base":{"sha":"1111111111111111111111111111111111111111"}}`))
	})
	muxEmpty.HandleFunc("/repos/octo/example/pulls/42/files", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	srvEmpty := httptest.NewServer(muxEmpty)
	defer srvEmpty.Close()
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srvEmpty.URL)
	repoIDEmpty := strconv.FormatInt(120000000+nano%100000000, 10)
	delEmpty := fmt.Sprintf("cli-empty-%d", nano)
	record(delEmpty, prPayload("opened", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", repoIDEmpty))
	emptySnapID, emptyRunID := workerIDsForDelivery(t, runWorker(), delEmpty)
	emptySnap, err := pgStore.GetSnapshot(ctx, emptySnapID)
	if err != nil {
		t.Fatalf("GetSnapshot empty: %v", err)
	}
	if !emptySnap.Complete || len(emptySnap.Patch) != 0 {
		t.Fatalf("empty snapshot complete=%v patch=%q, want complete empty patch", emptySnap.Complete, emptySnap.Patch)
	}
	emptyRun, err := pgStore.GetRun(ctx, emptyRunID)
	if err != nil {
		t.Fatalf("GetRun empty: %v", err)
	}
	if emptyRun.State != review.StateCompleted || emptyRun.Verdict != review.VerdictClean {
		t.Fatalf("empty run = %+v, want completed/clean", emptyRun)
	}

	// Add/remove/rename identity through normalization: a secret added in a
	// renamed file anchors on the new-side path.
	renPatch := "@@ -1 +1,2 @@\n ctx\n+AKIAIOSFODNN7EXAMPLE"
	addPatch := "@@ -0,0 +1 @@\n+fresh"
	delPatch := "@@ -1 +0,0 @@\n-gone"
	muxStatus := http.NewServeMux()
	muxStatus.HandleFunc("/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"number":42,"state":"open","draft":false,"head":{"sha":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},"base":{"sha":"1111111111111111111111111111111111111111"}}`))
	})
	muxStatus.HandleFunc("/repos/octo/example/pulls/42/files", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `[{"filename":"add.txt","status":"added","patch":%q},{"filename":"gone.txt","status":"removed","patch":%q},{"filename":"new.txt","previous_filename":"old.txt","status":"renamed","patch":%q}]`, addPatch, delPatch, renPatch)
	})
	srvStatus := httptest.NewServer(muxStatus)
	defer srvStatus.Close()
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srvStatus.URL)
	repoIDStatus := strconv.FormatInt(100000000+nano%100000000, 10)
	delStatus := fmt.Sprintf("cli-status-%d", nano)
	record(delStatus, prPayload("opened", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", repoIDStatus))
	statusSnapID, statusRunID := workerIDsForDelivery(t, runWorker(), delStatus)
	statusSnap, err := pgStore.GetSnapshot(ctx, statusSnapID)
	if err != nil {
		t.Fatalf("GetSnapshot status: %v", err)
	}
	for _, want := range []string{"--- /dev/null\n+++ b/add.txt", "--- a/gone.txt\n+++ /dev/null", "--- a/old.txt\n+++ b/new.txt"} {
		if !strings.Contains(string(statusSnap.Patch), want) {
			t.Fatalf("status snapshot patch missing %q:\n%s", want, statusSnap.Patch)
		}
	}
	if statusSnap.Base != "1111111111111111111111111111111111111111" || statusSnap.Head != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" || !statusSnap.Complete {
		t.Fatalf("status snapshot = %+v, want exact base/head complete", statusSnap)
	}
	statusRun, err := pgStore.GetRun(ctx, statusRunID)
	if err != nil {
		t.Fatalf("GetRun status: %v", err)
	}
	if statusRun.State != review.StateCompleted || statusRun.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("status run = %+v, want completed/needs_attention", statusRun)
	}
	statusFindings, err := pgStore.ListFindings(ctx, statusRunID)
	if err != nil {
		t.Fatalf("ListFindings status: %v", err)
	}
	if len(statusFindings) != 1 {
		t.Fatalf("status findings = %+v, want one rename secret", statusFindings)
	}
	if ev := statusFindings[0].Evidence; len(ev) != 1 || ev[0].Path != "new.txt" || ev[0].Side != review.SideNew || ev[0].StartLine != 2 {
		t.Fatalf("status evidence = %+v, want new.txt new-side line 2", ev)
	}
}

func TestSnapshotsCommandInput(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		args []string
		code int
		want string
	}{
		{"missing dsn", []string{"snapshots"}, 2, "--dsn is required"},
		{"empty dsn", []string{"snapshots", "--dsn="}, 2, "--dsn is required"},
		{"extra argument", []string{"snapshots", "--dsn", "x", "extra"}, 2, "unexpected argument"},
		{"bad flag", []string{"snapshots", "--nope"}, 2, "flag provided but not defined"},
		{"help", []string{"snapshots", "--help"}, 0, "Usage: diffotter snapshots"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := runCLI(t, dir, tc.args...)
			if code != tc.code {
				t.Fatalf("code = %d, want %d, stdout=%q stderr=%q", code, tc.code, out, errOut)
			}
			if !strings.Contains(out+errOut, tc.want) {
				t.Fatalf("output=%q stderr=%q missing %q", out, errOut, tc.want)
			}
		})
	}
	badDSN := "host=127.0.0.1 port=1 user=x password=hunter2 dbname=x sslmode=disable connect_timeout=1"
	code, out, errOut := runCLI(t, dir, "snapshots", "--dsn", badDSN)
	if code != 2 || out != "" || !strings.Contains(errOut, "open postgres store") || strings.Contains(errOut, "hunter2") {
		t.Fatalf("bad dsn: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestSnapshotsListsLatestAndHistorical(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	ws := &store.Workspace{Name: "shadow"}
	// Reuse the worker-created shadow workspace when present.
	found := false
	for _, existing := range mustListWorkspaces(t, pgStore) {
		if existing.Name == "shadow" {
			ws = existing
			found = true
			break
		}
	}
	if !found {
		if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
			t.Fatalf("CreateWorkspace: %v", err)
		}
	}
	nano := time.Now().UnixNano()
	repo := &store.Repository{
		WorkspaceID:         ws.ID,
		InstallationID:      99,
		ProviderRepository:  store.ID(strconv.FormatInt(400000000+nano%100000000, 10)),
		Owner:               "octo",
		Name:                "listed",
		FullName:            "octo/listed",
		RepositorySelection: "selected",
	}
	if err := pgStore.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	prNumber := int64(2000000 + nano%100000000)
	oldSnap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: prNumber, Mode: snapshot.ModeBase,
		Base: "1111111111111111111111111111111111111111", Head: "2222222222222222222222222222222222222222",
		PatchDigest: "delivery-sha256:old", Complete: false,
		IncompleteReasons: []string{"patch not fetched in shadow mode"},
	}
	if err := pgStore.CreateSnapshot(ctx, oldSnap); err != nil {
		t.Fatalf("CreateSnapshot old: %v", err)
	}
	oldRun := &store.Run{SnapshotID: oldSnap.ID, PolicyRevision: "shadow-v1", State: review.StateSuperseded, Verdict: review.VerdictUnknown}
	if err := pgStore.CreateRun(ctx, oldRun); err != nil {
		t.Fatalf("CreateRun old: %v", err)
	}
	newSnap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: prNumber, Mode: snapshot.ModeBase,
		Base: "1111111111111111111111111111111111111111", Head: "3333333333333333333333333333333333333333",
		PatchDigest: "sha256:new", Patch: []byte("diff --git a/a.go b/a.go\n"), Complete: true,
	}
	if err := pgStore.CreateSnapshot(ctx, newSnap); err != nil {
		t.Fatalf("CreateSnapshot new: %v", err)
	}
	newRun := &store.Run{SnapshotID: newSnap.ID, PolicyRevision: "shadow-v1", State: review.StatePending, Verdict: review.VerdictUnknown}
	if err := pgStore.CreateRun(ctx, newRun); err != nil {
		t.Fatalf("CreateRun new: %v", err)
	}
	finding := &store.Finding{
		RunID:      newRun.ID,
		Severity:   review.SeverityError,
		Category:   "secret",
		Message:    "hardcoded credential",
		Evidence:   []review.Evidence{{Path: "a.txt", Side: review.SideNew, StartLine: 2, EndLine: 2}},
		Suppressed: false,
	}
	if err := pgStore.RecordFinding(ctx, finding); err != nil {
		t.Fatalf("RecordFinding: %v", err)
	}

	code, out, errOut := runCLI(t, t.TempDir(), "snapshots", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("snapshots: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	for _, want := range []string{
		fmt.Sprintf("snapshot %s repo=octo/listed pr=%d head=222222222222 complete=false latest=false run=superseded findings=0 reasons=[patch not fetched in shadow mode]", oldSnap.ID, prNumber),
		fmt.Sprintf("snapshot %s repo=octo/listed pr=%d head=333333333333 complete=true latest=true run=pending findings=1", newSnap.ID, prNumber),
		"finding severity=error category=secret path=a.txt side=new lines=2-2 suppressed=false message=hardcoded credential",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("stdout missing %q:\n%s", want, out)
		}
	}
}

func mustListWorkspaces(t *testing.T, s *postgres.Store) []*store.Workspace {
	t.Helper()
	workspaces, err := s.ListWorkspaces(context.Background())
	if err != nil {
		t.Fatalf("ListWorkspaces: %v", err)
	}
	return workspaces
}

func TestInstallationsCommandInputAndListing(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"missing dsn", []string{"installations"}, 2, "--dsn is required"},
		{"empty dsn", []string{"installations", "--dsn="}, 2, "--dsn is required"},
		{"extra argument", []string{"installations", "--dsn", "x", "extra"}, 2, "unexpected argument"},
		{"help", []string{"installations", "--help"}, 0, "Usage: diffotter installations"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := runCLI(t, dir, tc.args...)
			if code != tc.code || !strings.Contains(out+errOut, tc.want) {
				t.Fatalf("code=%d stdout=%q stderr=%q missing %q", code, out, errOut, tc.want)
			}
		})
	}

	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	var ws *store.Workspace
	for _, existing := range mustListWorkspaces(t, pgStore) {
		if existing.Name == "shadow" {
			ws = existing
			break
		}
	}
	if ws == nil {
		ws = &store.Workspace{Name: "shadow"}
		if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
			t.Fatalf("CreateWorkspace: %v", err)
		}
	}
	nano := time.Now().UnixNano()
	instID := int64(300000 + nano%1000000)
	successTime := time.Now().UTC().Truncate(time.Second)
	installation := &store.Installation{
		ID:                  instID,
		AccountLogin:        "octo-org",
		AccountType:         "Organization",
		RepositorySelection: "selected",
		Permissions: map[string]string{
			"metadata":      "read",
			"contents":      "read",
			"pull_requests": "read",
		},
		AccessState:   store.InstallationActive,
		LastSuccessAt: &successTime,
	}
	if err := pgStore.UpsertInstallation(ctx, installation); err != nil {
		t.Fatalf("UpsertInstallation: %v", err)
	}
	repo := &store.Repository{
		WorkspaceID:         ws.ID,
		InstallationID:      instID,
		ProviderRepository:  store.ID(strconv.FormatInt(200000000+nano%100000000, 10)),
		Owner:               "octo",
		Name:                "health",
		FullName:            "octo/health",
		RepositorySelection: "selected",
		AccessState:         store.RepositoryActive,
		LastSuccessAt:       &successTime,
	}
	if err := pgStore.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	snap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 7, Mode: snapshot.ModeBase,
		Base: "1111111111111111111111111111111111111111", Head: "2222222222222222222222222222222222222222",
		PatchDigest: "sha256:x", Complete: true, Patch: []byte("diff --git a/a b/a\n"),
	}
	if err := pgStore.CreateSnapshot(ctx, snap); err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	run := &store.Run{SnapshotID: snap.ID, PolicyRevision: "local-review-v1", State: review.StatePending, Verdict: review.VerdictUnknown}
	if err := pgStore.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	body := []byte(fmt.Sprintf(`{"action":"opened","installation":{"id":%d}}`, instID))
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: fmt.Sprintf("cli-health-%d", nano), Body: body}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}

	code, out, errOut := runCLI(t, dir, "installations", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("installations: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	stored, err := pgStore.GetInstallation(ctx, instID)
	if err != nil {
		t.Fatalf("GetInstallation: %v", err)
	}
	want := fmt.Sprintf("installation %d account=octo-org access=active selection=selected permissions=ok repos=1 (octo/health) active=1 inactive=0 events=1 last_event=pull_request last_action=opened", instID)
	if !strings.Contains(out, want) ||
		!strings.Contains(out, "last_success="+formatTime(stored.LastSuccessAt)+" last_error=- snapshots=1 runs_pending=1 runs_terminal=0") {
		t.Fatalf("stdout missing health line:\n%s", out)
	}
}

func TestWorkerPostgresProviderExecutes(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	filePatch := "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1,2 @@\n one\n+two"
	ghMux := http.NewServeMux()
	ghMux.HandleFunc("/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"number":42,"state":"open","draft":false,"head":{"sha":"6666666666666666666666666666666666666666"},"base":{"sha":"1111111111111111111111111111111111111111"}}`))
	})
	ghMux.HandleFunc("/repos/octo/example/pulls/42/files", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `[{"filename":"a.txt","status":"modified","patch":%q}]`, filePatch)
	})
	ghSrv := httptest.NewServer(ghMux)
	defer ghSrv.Close()

	var providerCalls int
	var gotAuth string
	providerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls++
		gotAuth = r.Header.Get("Authorization")
		content := `{"findings":[{"severity":"warning","category":"correctness","message":"Check the new value.","evidence":[{"path":"a.txt","side":"new","startLine":2,"endLine":2}]}]}`
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
		})
	}))
	defer providerSrv.Close()

	t.Setenv("DIFFOTTER_GITHUB_APP_ID", "")
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", ghSrv.URL)
	t.Setenv("DIFFOTTER_PROVIDER_MODEL", "")
	t.Setenv("DIFFOTTER_PROVIDER_URL", providerSrv.URL)
	t.Setenv("DIFFOTTER_PROVIDER_API_KEY", "provider-secret-key")

	nano := time.Now().UnixNano()
	repoID := strconv.FormatInt(100000000+nano%100000000, 10)
	installationBody := []byte(fmt.Sprintf(`{"action":"created","installation":{"id":99,"account":{"login":"octo-org","type":"Organization"},"repository_selection":"selected","permissions":{"metadata":"read","contents":"read","pull_requests":"read"}},"repository_selection":"selected","repositories":[{"id":%s,"full_name":"octo/example"}]}`, repoID))
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "installation", DeliveryID: "cli-provider-install", Body: installationBody}); err != nil {
		t.Fatalf("RecordDelivery installation: %v", err)
	}

	deliveryID := fmt.Sprintf("cli-provider-%d", nano)
	body := []byte(fmt.Sprintf(`{"action":"opened","installation":{"id":99},"repository":{"id":%s,"full_name":"octo/example"},"pull_request":{"number":42,"state":"open","draft":false,"merged":false,"base":{"ref":"main","sha":"1111111111111111111111111111111111111111"},"head":{"ref":"feature","sha":"6666666666666666666666666666666666666666"}}}`, repoID))
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: body}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}

	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN, "--model", "test-model")
	if code != 0 && code != 1 {
		t.Fatalf("worker provider: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	if !strings.Contains(errOut, "provider requests: POST "+providerSrv.URL+" model test-model") || strings.Contains(errOut, "provider-secret-key") {
		t.Fatalf("provider notice wrong, stderr=%q", errOut)
	}
	_, runID := workerIDsForDelivery(t, out, deliveryID)
	run, err := pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.State != review.StateCompleted || run.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("provider run = %+v, want completed/needs_attention", run)
	}
	if run.PolicySource != "built-in" {
		t.Fatalf("provider run policy source = %q, want built-in", run.PolicySource)
	}
	if run.Usage == nil || run.Usage.Basis != "provider" || run.Usage.UsageKnown || run.Usage.CostKnown || run.Usage.UnknownReason == "" {
		t.Fatalf("provider run usage = %+v, want explicitly unknown provider usage", run.Usage)
	}
	findings, err := pgStore.ListFindings(ctx, runID)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(findings) != 1 || findings[0].Category != "correctness" || findings[0].Severity != review.SeverityWarning {
		t.Fatalf("provider findings = %+v", findings)
	}
	if providerCalls != 1 || gotAuth != "Bearer provider-secret-key" {
		t.Fatalf("provider calls=%d auth=%q", providerCalls, gotAuth)
	}
}

func TestWorkerPostgresRunMetadataShadow(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	repoID := int64(960000000 + nano%10000000)
	prNumber := 45
	baseSHA := "1111111111111111111111111111111111111111"
	head := "2222222222222222222222222222222222222222"

	// Shadow mode: no GitHub token, so the run stays pending with an
	// incomplete snapshot; metadata is still recorded at creation.
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "")
	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-meta-install-%d", nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
	del := fmt.Sprintf("cli-meta-review-%d", nano)
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: del, Body: prPullPayload(99, repoID, prNumber, baseSHA, head)}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 && code != 1 {
		t.Fatalf("worker --dsn: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	_, runID := workerIDsForDelivery(t, out, del)
	run, err := pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.PolicySource != "built-in" || run.PolicyRevision != "local-review-v1" {
		t.Fatalf("run policy = %q/%q, want built-in/local-review-v1", run.PolicySource, run.PolicyRevision)
	}
	if run.Usage == nil {
		t.Fatalf("run usage = nil, want deterministic-local metadata")
	}
	if run.Usage.Basis != "deterministic-local" || !run.Usage.UsageKnown || run.Usage.CostKnown {
		t.Fatalf("run usage = %+v, want known no-provider usage with unknown cost", run.Usage)
	}
	if run.Usage.UnknownCostReason == "" {
		t.Fatalf("deterministic run cost unknown reason = empty, want a reason")
	}
}

func TestWorkerPostgresPolicyAppliesAndRecordsSource(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	nano := time.Now().UnixNano()
	repoID := int64(970000000 + nano%10000000)
	prNumber := 46
	baseSHA := "1111111111111111111111111111111111111111"
	head := "2222222222222222222222222222222222222222"
	patch := "--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n one\n+<<<<<<< HEAD"

	ghMux := http.NewServeMux()
	ghMux.HandleFunc("/repos/octo/example/pulls/46", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"number":46,"state":"open","draft":false,"head":{"sha":%q},"base":{"sha":%q}}`, head, baseSHA)
	})
	ghMux.HandleFunc("/repos/octo/example/pulls/46/files", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `[{"filename":"a.go","status":"modified","patch":%q}]`, patch)
	})
	ghSrv := httptest.NewServer(ghMux)
	t.Cleanup(ghSrv.Close)
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", ghSrv.URL)

	policyPath := filepath.Join(t.TempDir(), "policy.json")
	policyBody := `{"schemaVersion":1,"failOn":"none","suppressions":[{"category":"merge-conflict","path":"a.go","reason":"test fixture"}]}`
	if err := os.WriteFile(policyPath, []byte(policyBody), 0o644); err != nil {
		t.Fatalf("write policy: %v", err)
	}

	recordInstallationEvent(t, pgStore, ctx, fmt.Sprintf("cli-policy-install-%d", nano), 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{repoID})
	del := fmt.Sprintf("cli-policy-review-%d", nano)
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: del, Body: prPullPayload(99, repoID, prNumber, baseSHA, head)}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN, "--policy", policyPath)
	if code != 0 && code != 1 {
		t.Fatalf("worker --dsn --policy: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	_, runID := workerIDsForDelivery(t, out, del)
	run, err := pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.PolicySource != policyPath {
		t.Fatalf("run policy source = %q, want %q", run.PolicySource, policyPath)
	}
	if !strings.HasPrefix(run.PolicyRevision, "local-review-v1+policy_") {
		t.Fatalf("run policy revision = %q, want a policy hash suffix", run.PolicyRevision)
	}
	if run.State != review.StateCompleted || run.Verdict != review.VerdictClean {
		t.Fatalf("run = %+v, want completed/clean with the conflict suppressed", run)
	}
	findings, err := pgStore.ListFindings(ctx, runID)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(findings) != 1 || !findings[0].Suppressed || findings[0].Category != "merge-conflict" {
		t.Fatalf("findings = %+v, want one suppressed merge-conflict finding", findings)
	}
}

func TestRetentionAPIAndCLIScopedExportAndDelete(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()

	ws := &store.Workspace{Name: "ret-ws"}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	inst := &store.Installation{ID: 888, AccountLogin: "octo", AccountType: "Organization", RepositorySelection: "all", AccessState: store.InstallationActive}
	if err := pgStore.UpsertInstallation(ctx, inst); err != nil {
		t.Fatalf("UpsertInstallation: %v", err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: inst.ID, ProviderRepository: "repo-ret-1",
		Owner: "octo", Name: "ret-app", FullName: "octo/ret-app",
		RepositorySelection: "all", AccessState: store.RepositoryActive,
	}
	if err := pgStore.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	snap := &store.Snapshot{
		RepositoryID: repo.ID, PullRequestNumber: 9, PRTitle: "Retention test",
		Mode: snapshot.ModeBase, Base: "aaa", Head: "bbb", PatchDigest: "sha256:ret9",
		Patch: []byte("diff --git a/a.go b/a.go\n"), Complete: true,
	}
	if err := pgStore.CreateSnapshot(ctx, snap); err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	run := &store.Run{SnapshotID: snap.ID, PolicyRevision: "v1", State: review.StateSuperseded, Verdict: review.VerdictUnknown}
	if err := pgStore.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	// Postgres retention prune API dry-run and apply return 200.
	srv := api.New(pgStore, api.WithMeta(api.ServerMeta{Mode: "postgres", Workspace: "ret-ws", Version: "0.9.0"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	for _, apply := range []bool{false, true} {
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/admin/retention/prune", strings.NewReader(fmt.Sprintf(`{"olderThan":"1s","apply":%t}`, apply)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var pr api.RetentionPruneResponse
		if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil {
			_ = resp.Body.Close()
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 200 || pr.DryRun != !apply {
			t.Fatalf("prune apply=%t status=%d resp=%+v", apply, resp.StatusCode, pr)
		}
	}

	// CLI retention export outputs valid JSON bundle for octo/ret-app.
	code, out, errOut := runCLI(t, t.TempDir(), "retention", "export", "--dsn", testDSN, "--repo", "octo/ret-app")
	if code != 0 {
		t.Fatalf("retention export failed: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	if !strings.Contains(out, `"octo/ret-app"`) || !strings.Contains(out, `"snapshots"`) {
		t.Fatalf("unexpected retention export output: %s", out)
	}

	// CLI retention delete-repo refuses mismatch and deletes on exact match.
	code, _, _ = runCLI(t, t.TempDir(), "retention", "delete-repo", "--dsn", testDSN, "--repo", "octo/ret-app", "--confirm", "wrong/repo")
	if code == 0 {
		t.Fatal("expected non-zero exit for mismatched --confirm")
	}
	code, out, errOut = runCLI(t, t.TempDir(), "retention", "delete-repo", "--dsn", testDSN, "--repo", "octo/ret-app", "--confirm", "octo/ret-app")
	if code != 0 {
		t.Fatalf("retention delete-repo failed: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	if snaps, err := pgStore.ListSnapshotsMeta(ctx, repo.ID); err != nil || len(snaps) != 0 {
		t.Fatalf("expected 0 snapshots after delete-repo, got %d (err=%v)", len(snaps), err)
	}
}
