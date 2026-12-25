package cli

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func forgejoPRPayload(repoID int64, fullName string, number int, action, headSHA, baseSHA string) []byte {
	return []byte(fmt.Sprintf(`{"action":%q,"number":%d,"repository":{"id":%d,"full_name":%q},"pull_request":{"number":%d,"title":"Forgejo PR","body":"Fixes #9","state":"open","draft":false,"html_url":%q,"user":{"login":"alice"},"base":{"ref":"main","sha":%q},"head":{"ref":"feature","sha":%q}},"sender":{"login":"alice"}}`,
		action, number, repoID, fullName, number,
		"https://forgejo.example/"+fullName+"/pulls/"+fmt.Sprint(number),
		baseSHA, headSHA))
}

func forgejoPRResponseJSON(srvURL, fullName, state, baseSHA, headSHA string, draft bool) string {
	draftJSON := "false"
	if draft {
		draftJSON = "true"
	}
	return fmt.Sprintf(`{"number":5,"title":"Forgejo PR","body":"Fixes #9","state":%q,"draft":%s,"html_url":%q,"merge_base":%q,"user":{"login":"alice"},"head":{"sha":%q,"ref":"feature"},"base":{"sha":%q,"ref":"main"}}`,
		state, draftJSON, srvURL+"/"+fullName+"/pulls/5", baseSHA, headSHA, baseSHA)
}

func forgejoEnv(t *testing.T, apiURL string) {
	t.Helper()
	t.Setenv("DIFFOTTER_CONFIG", t.TempDir()+"/config.json")
	t.Setenv("DIFFOTTER_GITHUB_APP_ID", "")
	t.Setenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY", "")
	t.Setenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE", "")
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", "")
	t.Setenv("DIFFOTTER_GITLAB_API_URL", "")
	t.Setenv("DIFFOTTER_GITLAB_TOKEN", "")
	t.Setenv("DIFFOTTER_GITLAB_WEBHOOK_SECRET", "")
	t.Setenv("DIFFOTTER_FORGEJO_API_URL", apiURL)
	t.Setenv("DIFFOTTER_FORGEJO_TOKEN", "fj-token")
	t.Setenv("DIFFOTTER_FORGEJO_WEBHOOK_SECRET", "")
	t.Setenv("DIFFOTTER_PROVIDER_MODEL", "")
	t.Setenv("DIFFOTTER_PROVIDER_URL", "")
	t.Setenv("DIFFOTTER_DSN", "")
}

func forgejoAuthAndPath(t *testing.T, w http.ResponseWriter, r *http.Request, wantPath string) bool {
	t.Helper()
	if r.URL.Path != wantPath {
		t.Errorf("unexpected Forgejo request path %s, want %s", r.URL.Path, wantPath)
		w.WriteHeader(http.StatusNotFound)
		return false
	}
	if r.Header.Get("Authorization") != "token fj-token" {
		t.Errorf("%s Authorization = %q, want token fj-token", wantPath, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusUnauthorized)
		return false
	}
	return true
}

func TestWorkerPostgresForgejoReviewPaginationAndLinks(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	const (
		repoID  = int64(888001)
		baseSHA = "1111111111111111111111111111111111111111"
		headSHA = "2222222222222222222222222222222222222222"
		path    = "owner/repo"
	)
	deliveryID := fmt.Sprintf("fj-review-%d", time.Now().UnixNano())
	var srvURL string
	var mu sync.Mutex
	seenPages := map[string]int{}
	testDiff := "diff --git a/file.txt b/file.txt\n--- a/file.txt\n+++ b/file.txt\n@@ -1 +1 @@\n-old\n+new\n"

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/repos/owner/repo/pulls/5", func(w http.ResponseWriter, r *http.Request) {
		if !forgejoAuthAndPath(t, w, r, "/api/v1/repos/owner/repo/pulls/5") {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, forgejoPRResponseJSON(srvURL, path, "open", baseSHA, headSHA, false))
	})
	mux.HandleFunc("GET /api/v1/repos/owner/repo/pulls/5/files", func(w http.ResponseWriter, r *http.Request) {
		if !forgejoAuthAndPath(t, w, r, "/api/v1/repos/owner/repo/pulls/5/files") {
			return
		}
		page := r.URL.Query().Get("page")
		mu.Lock()
		seenPages[page]++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if page == "1" {
			items := make([]string, 50)
			for i := range items {
				items[i] = fmt.Sprintf(`{"filename":"page1-%d.txt","status":"modified","additions":1,"deletions":1}`, i)
			}
			_, _ = fmt.Fprint(w, "["+strings.Join(items, ",")+"]")
			return
		}
		_, _ = fmt.Fprint(w, `[{"filename":"last.txt","status":"added","additions":1,"deletions":0}]`)
	})
	mux.HandleFunc("GET /api/v1/repos/owner/repo/pulls/5.diff", func(w http.ResponseWriter, r *http.Request) {
		if !forgejoAuthAndPath(t, w, r, "/api/v1/repos/owner/repo/pulls/5.diff") {
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = fmt.Fprint(w, testDiff)
	})
	mux.HandleFunc("GET /api/v1/repos/owner/repo/issues/9", func(w http.ResponseWriter, r *http.Request) {
		if !forgejoAuthAndPath(t, w, r, "/api/v1/repos/owner/repo/issues/9") {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"number":9,"title":"Track timeout","state":"open","html_url":%q,"body":"bounded issue","labels":[{"name":"bug"}]}`,
			srvURL+"/"+path+"/issues/9")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request outside Forgejo API base: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL
	forgejoEnv(t, srv.URL+"/api/v1")

	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeForgejo, Event: "pull_request", DeliveryID: deliveryID,
		Body: forgejoPRPayload(repoID, path, 5, "opened", headSHA, baseSHA),
	}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("worker code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	snapID, runID := workerIDsForDelivery(t, out, deliveryID)
	snap, err := pgStore.GetSnapshot(ctx, snapID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if snap.Base != baseSHA || snap.Head != headSHA || !snap.Complete {
		t.Fatalf("snapshot base/head/complete = %q/%q/%t, want %q/%q/true", snap.Base, snap.Head, snap.Complete, baseSHA, headSHA)
	}
	if snap.PRTitle != "Forgejo PR" || snap.PRAuthor != "alice" {
		t.Fatalf("snapshot metadata = %+v", snap)
	}
	if !strings.Contains(string(snap.Patch), "diff --git a/file.txt b/file.txt") {
		t.Fatalf("snapshot patch missing diff content (len=%d)", len(snap.Patch))
	}
	mu.Lock()
	pages := fmt.Sprint(seenPages)
	mu.Unlock()
	if seenPages["1"] == 0 || seenPages["2"] == 0 {
		t.Fatalf("expected both file pages fetched, got %s", pages)
	}
	run, err := pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.State != review.StateCompleted {
		t.Fatalf("run state = %s, want completed (stderr %s)", run.State, errOut)
	}
	forgeCtx := store.WithForge(ctx, store.ForgeForgejo)
	inst, err := pgStore.GetInstallation(forgeCtx, repoID)
	if err != nil || inst.Forge != store.ForgeForgejo {
		t.Fatalf("Forgejo installation = %+v, err=%v", inst, err)
	}
	repo, err := pgStore.GetRepositoryByProvider(forgeCtx, repoID, store.ID(fmt.Sprint(repoID)))
	if err != nil || repo.Forge != store.ForgeForgejo || repo.FullName != path {
		t.Fatalf("Forgejo repository = %+v, err=%v", repo, err)
	}
	dup, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeForgejo, Event: "pull_request", DeliveryID: deliveryID,
		Body: forgejoPRPayload(repoID, path, 5, "opened", headSHA, baseSHA),
	})
	if err != nil || !dup {
		t.Fatalf("duplicate RecordDelivery = (%t, %v), want duplicate", dup, err)
	}
}

func TestWorkerPostgresForgejoOutageStaleAndInactive(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	const (
		repoID    = int64(888002)
		baseSHA   = "1111111111111111111111111111111111111111"
		headSHA   = "2222222222222222222222222222222222222222"
		staleHead = "3333333333333333333333333333333333333333"
		path      = "owner/repo"
	)
	var srvURL string
	var mu sync.Mutex
	healthy := false
	prHead := headSHA
	testDiff := "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n+new\n"

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/repos/owner/repo/pulls/6", func(w http.ResponseWriter, r *http.Request) {
		if !forgejoAuthAndPath(t, w, r, "/api/v1/repos/owner/repo/pulls/6") {
			return
		}
		mu.Lock()
		ok, head := healthy, prHead
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, forgejoPRResponseJSON(srvURL, path, "open", baseSHA, head, false))
	})
	mux.HandleFunc("GET /api/v1/repos/owner/repo/pulls/6/files", func(w http.ResponseWriter, r *http.Request) {
		if !forgejoAuthAndPath(t, w, r, "/api/v1/repos/owner/repo/pulls/6/files") {
			return
		}
		mu.Lock()
		ok := healthy
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `[{"filename":"a.txt","status":"modified","additions":1,"deletions":1}]`)
	})
	mux.HandleFunc("GET /api/v1/repos/owner/repo/pulls/6.diff", func(w http.ResponseWriter, r *http.Request) {
		if !forgejoAuthAndPath(t, w, r, "/api/v1/repos/owner/repo/pulls/6.diff") {
			return
		}
		mu.Lock()
		ok := healthy
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = fmt.Fprint(w, testDiff)
	})
	mux.HandleFunc("GET /api/v1/repos/owner/repo/issues/9", func(w http.ResponseWriter, r *http.Request) {
		if !forgejoAuthAndPath(t, w, r, "/api/v1/repos/owner/repo/issues/9") {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"number":9,"title":"Track timeout","state":"open","html_url":%q,"body":"bounded issue"}`,
			srvURL+"/"+path+"/issues/9")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected Forgejo request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL
	forgejoEnv(t, srv.URL+"/api/v1")
	forgeCtx := store.WithForge(ctx, store.ForgeForgejo)

	// Persistent outage: the delivery retries with an incomplete snapshot and
	// pending run.
	outageID := fmt.Sprintf("fj-outage-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeForgejo, Event: "pull_request", DeliveryID: outageID,
		Body: forgejoPRPayload(repoID, path, 6, "opened", headSHA, baseSHA),
	}); err != nil {
		t.Fatalf("RecordDelivery outage: %v", err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 1 {
		t.Fatalf("outage worker code=%d stdout=%q stderr=%q, want 1", code, out, errOut)
	}
	repo, err := pgStore.GetRepositoryByProvider(forgeCtx, repoID, store.ID(fmt.Sprint(repoID)))
	if err != nil {
		t.Fatalf("outage auto-register repository: %v", err)
	}
	snaps, err := pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil || len(snaps) != 1 || snaps[0].Complete || snaps[0].Head != headSHA {
		t.Fatalf("outage snapshots = %+v, err=%v", snaps, err)
	}
	runs, err := pgStore.ListRunsBySnapshot(ctx, snaps[0].ID)
	if err != nil || len(runs) != 1 || runs[0].State != review.StatePending {
		t.Fatalf("outage runs = %+v, err=%v", runs, err)
	}

	// Fix API and make the retry due immediately, then recover the same snapshot/run.
	mu.Lock()
	healthy = true
	mu.Unlock()
	rawDB, err := sql.Open("pgx", testDSN)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	if _, err := rawDB.Exec(`UPDATE deliveries SET next_attempt_at = NOW() - interval '1 second' WHERE forge='forgejo' AND delivery_id=$1`, outageID); err != nil {
		t.Fatalf("make retry due: %v", err)
	}
	code, out, errOut = runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("recovery worker code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	_, runID := workerIDsForDelivery(t, out, outageID)
	snaps, err = pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil || len(snaps) != 1 || !snaps[0].Complete || snaps[0].Base != baseSHA || snaps[0].Head != headSHA {
		t.Fatalf("recovered snapshots = %+v, err=%v", snaps, err)
	}
	run, err := pgStore.GetRun(ctx, runID)
	if err != nil || run.State != review.StateCompleted {
		t.Fatalf("recovered run = %+v, err=%v", run, err)
	}

	// Stale head: the webhook head is newer than the API authoritative head.
	staleID := fmt.Sprintf("fj-stale-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeForgejo, Event: "pull_request", DeliveryID: staleID,
		Body: forgejoPRPayload(repoID, path, 6, "synchronized", staleHead, baseSHA),
	}); err != nil {
		t.Fatalf("RecordDelivery stale: %v", err)
	}
	code, out, errOut = runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 || !strings.Contains(out, "stale=true") {
		t.Fatalf("stale worker code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	afterStale, err := pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil || len(afterStale) != 1 {
		t.Fatalf("stale delivery created snapshots: %+v, err=%v", afterStale, err)
	}

	// Removed access: inactive repository rows stay out of scope and defer.
	repo.AccessState = store.RepositoryInactive
	if _, err := pgStore.UpsertRepository(forgeCtx, repo); err != nil {
		t.Fatalf("deactivate Forgejo repo: %v", err)
	}
	inactiveID := fmt.Sprintf("fj-inactive-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeForgejo, Event: "pull_request", DeliveryID: inactiveID,
		Body: forgejoPRPayload(repoID, path, 6, "synchronized", headSHA, baseSHA),
	}); err != nil {
		t.Fatalf("RecordDelivery inactive: %v", err)
	}
	code, out, errOut = runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 || !strings.Contains(out, "deferred=repository_not_active") {
		t.Fatalf("inactive worker code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	afterInactive, err := pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil || len(afterInactive) != 1 {
		t.Fatalf("inactive delivery created snapshots: %+v, err=%v", afterInactive, err)
	}
}
