package cli

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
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

	secretPatch := "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1,2 @@\n one\n+AKIAIOSFODNN7EXAMPLE"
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
	pgStore := openTestPostgres(t)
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

	code, out, errOut := runCLI(t, t.TempDir(), "snapshots", "--dsn", testPostgresDSN)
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

	pgStore := openTestPostgres(t)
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
	repo := &store.Repository{
		WorkspaceID:         ws.ID,
		InstallationID:      instID,
		ProviderRepository:  store.ID(strconv.FormatInt(200000000+nano%100000000, 10)),
		Owner:               "octo",
		Name:                "health",
		FullName:            "octo/health",
		RepositorySelection: "selected",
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

	code, out, errOut := runCLI(t, dir, "installations", "--dsn", testPostgresDSN)
	if code != 0 {
		t.Fatalf("installations: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	want := fmt.Sprintf("installation %d repos=1 (octo/health) selection=selected events=1 last_event=pull_request last_action=opened", instID)
	if !strings.Contains(out, want) || !strings.Contains(out, "snapshots=1 runs_pending=1 runs_terminal=0") {
		t.Fatalf("stdout missing health line:\n%s", out)
	}
}

func TestWorkerPostgresProviderExecutes(t *testing.T) {
	pgStore := openTestPostgres(t)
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
	deliveryID := fmt.Sprintf("cli-provider-%d", nano)
	body := []byte(fmt.Sprintf(`{"action":"opened","installation":{"id":99},"repository":{"id":%s,"full_name":"octo/example"},"pull_request":{"number":42,"state":"open","draft":false,"merged":false,"base":{"ref":"main","sha":"1111111111111111111111111111111111111111"},"head":{"ref":"feature","sha":"6666666666666666666666666666666666666666"}}}`, repoID))
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: body}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}

	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testPostgresDSN, "--model", "test-model")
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
