package cli

import (
	"context"
	"crypto/sha256"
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

const testBBRepoUUID = "{12345678-1234-1234-1234-123456789abc}"

func bitbucketPRPayload(repoUUID, fullName string, number int, state, headSHA, baseSHA string) []byte {
	return []byte(fmt.Sprintf(`{"repository":{"uuid":%q,"full_name":%q},"pullrequest":{"id":%d,"title":"Bitbucket PR","description":"Fixes #9","state":%q,"author":{"username":"alice","display_name":"Alice"},"source":{"branch":{"name":"feature"},"commit":{"hash":%q}},"destination":{"branch":{"name":"main"},"commit":{"hash":%q}},"links":{"html":{"href":"https://bitbucket.org/%s/pull-requests/%d"}}}}`,
		repoUUID, fullName, number, state, headSHA, baseSHA, fullName, number))
}

func bitbucketPRResponseJSON(state, baseSHA, headSHA string) string {
	return fmt.Sprintf(`{"id":5,"title":"Bitbucket PR","description":"Fixes #9","state":%q,"author":{"username":"alice","display_name":"Alice"},"source":{"branch":{"name":"feature"},"commit":{"hash":%q}},"destination":{"branch":{"name":"main"},"commit":{"hash":%q}},"links":{"html":{"href":"https://bitbucket.org/workspace/repo/pull-requests/5"}}}`,
		state, headSHA, baseSHA)
}

func bitbucketEnv(t *testing.T, apiURL string) {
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
	t.Setenv("DIFFOTTER_FORGEJO_API_URL", "")
	t.Setenv("DIFFOTTER_FORGEJO_TOKEN", "")
	t.Setenv("DIFFOTTER_FORGEJO_WEBHOOK_SECRET", "")
	t.Setenv("DIFFOTTER_BITBUCKET_API_URL", apiURL)
	t.Setenv("DIFFOTTER_BITBUCKET_TOKEN", "bb-token")
	t.Setenv("DIFFOTTER_BITBUCKET_WEBHOOK_SECRET", "")
	t.Setenv("DIFFOTTER_PROVIDER_MODEL", "")
	t.Setenv("DIFFOTTER_PROVIDER_URL", "")
	t.Setenv("DIFFOTTER_DSN", "")
}

func bitbucketAuthAndPath(t *testing.T, w http.ResponseWriter, r *http.Request, wantPath string) bool {
	t.Helper()
	if r.URL.Path != wantPath {
		t.Errorf("unexpected Bitbucket request path %s, want %s", r.URL.Path, wantPath)
		w.WriteHeader(http.StatusNotFound)
		return false
	}
	if r.Header.Get("Authorization") != "Bearer bb-token" {
		t.Errorf("%s Authorization = %q, want Bearer bb-token", wantPath, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusUnauthorized)
		return false
	}
	return true
}

// bitbucketInstallationID mirrors the deterministic derivation in the
// bitbucket package for test assertions.
func bitbucketInstallationID(repoUUID string) int64 {
	sum := sha256.Sum256([]byte(repoUUID))
	n := int64(0)
	for i := 0; i < 8; i++ {
		n = n<<8 | int64(sum[i])
	}
	n &= 0x7FFFFFFFFFFFFFFF
	if n == 0 {
		n = 1
	}
	return n
}

func TestWorkerPostgresBitbucketReviewPaginationAndLinks(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	const (
		baseSHA = "1111111111111111111111111111111111111111"
		headSHA = "2222222222222222222222222222222222222222"
		path    = "workspace/repo"
	)
	instID := bitbucketInstallationID(testBBRepoUUID)
	deliveryID := fmt.Sprintf("bb-review-%d", time.Now().UnixNano())
	var mu sync.Mutex
	seenDiffstatPages := map[string]int{}
	testDiff := "diff --git a/file.txt b/file.txt\n--- a/file.txt\n+++ b/file.txt\n@@ -1 +1 @@\n-old\n+new\n"

	mux := http.NewServeMux()
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5", func(w http.ResponseWriter, r *http.Request) {
		if !bitbucketAuthAndPath(t, w, r, "/2.0/repositories/workspace/repo/pullrequests/5") {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, bitbucketPRResponseJSON("OPEN", baseSHA, headSHA))
	})
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5/diffstat", func(w http.ResponseWriter, r *http.Request) {
		if !bitbucketAuthAndPath(t, w, r, "/2.0/repositories/workspace/repo/pullrequests/5/diffstat") {
			return
		}
		page := r.URL.Query().Get("page")
		mu.Lock()
		seenDiffstatPages[page]++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if page == "" || page == "1" {
			entries := make([]string, 100)
			for i := range entries {
				entries[i] = fmt.Sprintf(`{"status":"modified","lines_added":1,"lines_removed":1,"old":{"path":"page1-%d.txt"},"new":{"path":"page1-%d.txt"}}`, i, i)
			}
			_, _ = fmt.Fprintf(w, `{"values":[%s],"next":"http://%s/2.0/repositories/workspace/repo/pullrequests/5/diffstat?page=2"}`, strings.Join(entries, ","), r.Host)
			return
		}
		_, _ = fmt.Fprint(w, `{"values":[{"status":"added","lines_added":1,"lines_removed":0,"old":null,"new":{"path":"last.txt"}}]}`)
	})
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/5/diff", func(w http.ResponseWriter, r *http.Request) {
		if !bitbucketAuthAndPath(t, w, r, "/2.0/repositories/workspace/repo/pullrequests/5/diff") {
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = fmt.Fprint(w, testDiff)
	})
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/issues/9", func(w http.ResponseWriter, r *http.Request) {
		if !bitbucketAuthAndPath(t, w, r, "/2.0/repositories/workspace/repo/issues/9") {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":9,"title":"Track timeout","state":"new","content":{"raw":"bounded issue"},"links":{"html":{"href":"https://bitbucket.org/workspace/repo/issues/9"}}}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request outside Bitbucket API base: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	bitbucketEnv(t, srv.URL+"/2.0")

	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeBitbucket, Event: "pullrequest:created", DeliveryID: deliveryID,
		Body: bitbucketPRPayload(testBBRepoUUID, path, 5, "OPEN", headSHA, baseSHA),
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
	if snap.PRTitle != "Bitbucket PR" || snap.PRAuthor != "alice" {
		t.Fatalf("snapshot metadata = %+v", snap)
	}
	if !strings.Contains(string(snap.Patch), "diff --git a/file.txt b/file.txt") {
		t.Fatalf("snapshot patch missing diff content (len=%d)", len(snap.Patch))
	}
	mu.Lock()
	pages := fmt.Sprint(seenDiffstatPages)
	mu.Unlock()
	if seenDiffstatPages[""] == 0 && seenDiffstatPages["1"] == 0 {
		t.Fatalf("expected first diffstat page fetched, got %s", pages)
	}
	if seenDiffstatPages["2"] == 0 {
		t.Fatalf("expected second diffstat page fetched (pagination), got %s", pages)
	}
	run, err := pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.State != review.StateCompleted {
		t.Fatalf("run state = %s, want completed (stderr %s)", run.State, errOut)
	}
	forgeCtx := store.WithForge(ctx, store.ForgeBitbucket)
	inst, err := pgStore.GetInstallation(forgeCtx, instID)
	if err != nil || inst.Forge != store.ForgeBitbucket {
		t.Fatalf("Bitbucket installation = %+v, err=%v", inst, err)
	}
	repo, err := pgStore.GetRepositoryByProvider(forgeCtx, instID, store.ID(fmt.Sprint(instID)))
	if err != nil || repo.Forge != store.ForgeBitbucket || repo.FullName != path {
		t.Fatalf("Bitbucket repository = %+v, err=%v", repo, err)
	}
	dup, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeBitbucket, Event: "pullrequest:created", DeliveryID: deliveryID,
		Body: bitbucketPRPayload(testBBRepoUUID, path, 5, "OPEN", headSHA, baseSHA),
	})
	if err != nil || !dup {
		t.Fatalf("duplicate RecordDelivery = (%t, %v), want duplicate", dup, err)
	}
}

func TestWorkerPostgresBitbucketOutageStaleAndInactive(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	const (
		baseSHA   = "1111111111111111111111111111111111111111"
		headSHA   = "2222222222222222222222222222222222222222"
		staleHead = "3333333333333333333333333333333333333333"
		path      = "workspace/repo"
	)
	instID := bitbucketInstallationID(testBBRepoUUID)
	var mu sync.Mutex
	healthy := false
	prHead := headSHA
	testDiff := "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n+new\n"

	mux := http.NewServeMux()
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/6", func(w http.ResponseWriter, r *http.Request) {
		if !bitbucketAuthAndPath(t, w, r, "/2.0/repositories/workspace/repo/pullrequests/6") {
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
		_, _ = fmt.Fprint(w, bitbucketPRResponseJSON("OPEN", baseSHA, head))
	})
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/6/diffstat", func(w http.ResponseWriter, r *http.Request) {
		if !bitbucketAuthAndPath(t, w, r, "/2.0/repositories/workspace/repo/pullrequests/6/diffstat") {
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
		_, _ = fmt.Fprint(w, `{"values":[{"status":"modified","lines_added":1,"lines_removed":1,"old":{"path":"a.txt"},"new":{"path":"a.txt"}}]}`)
	})
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/pullrequests/6/diff", func(w http.ResponseWriter, r *http.Request) {
		if !bitbucketAuthAndPath(t, w, r, "/2.0/repositories/workspace/repo/pullrequests/6/diff") {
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
	mux.HandleFunc("GET /2.0/repositories/workspace/repo/issues/9", func(w http.ResponseWriter, r *http.Request) {
		if !bitbucketAuthAndPath(t, w, r, "/2.0/repositories/workspace/repo/issues/9") {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":9,"title":"Track timeout","state":"new","content":{"raw":"bounded issue"},"links":{"html":{"href":"https://bitbucket.org/workspace/repo/issues/9"}}}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected Bitbucket request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	bitbucketEnv(t, srv.URL+"/2.0")
	forgeCtx := store.WithForge(ctx, store.ForgeBitbucket)

	// Persistent outage: the delivery retries with an incomplete snapshot and
	// pending run.
	outageID := fmt.Sprintf("bb-outage-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeBitbucket, Event: "pullrequest:created", DeliveryID: outageID,
		Body: bitbucketPRPayload(testBBRepoUUID, path, 6, "OPEN", headSHA, baseSHA),
	}); err != nil {
		t.Fatalf("RecordDelivery outage: %v", err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 1 {
		t.Fatalf("outage worker code=%d stdout=%q stderr=%q, want 1", code, out, errOut)
	}
	repo, err := pgStore.GetRepositoryByProvider(forgeCtx, instID, store.ID(fmt.Sprint(instID)))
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
	if _, err := rawDB.Exec(`UPDATE deliveries SET next_attempt_at = NOW() - interval '1 second' WHERE forge='bitbucket' AND delivery_id=$1`, outageID); err != nil {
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
	staleID := fmt.Sprintf("bb-stale-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeBitbucket, Event: "pullrequest:updated", DeliveryID: staleID,
		Body: bitbucketPRPayload(testBBRepoUUID, path, 6, "OPEN", staleHead, baseSHA),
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
		t.Fatalf("deactivate Bitbucket repo: %v", err)
	}
	inactiveID := fmt.Sprintf("bb-inactive-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeBitbucket, Event: "pullrequest:updated", DeliveryID: inactiveID,
		Body: bitbucketPRPayload(testBBRepoUUID, path, 6, "OPEN", headSHA, baseSHA),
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
