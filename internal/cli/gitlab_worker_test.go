package cli

import (
	"context"
	"database/sql"
	"encoding/json"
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

func gitLabMRPayload(projectID int64, path string, iid int, action, headSHA string) []byte {
	return []byte(fmt.Sprintf(`{"object_kind":"merge_request","project":{"id":%d,"path_with_namespace":%q,"web_url":%q},"object_attributes":{"iid":%d,"title":"GitLab MR","description":"Fixes #9","state":"opened","draft":false,"work_in_progress":false,"action":%q,"url":%q,"source_branch":"feature","target_branch":"main","last_commit":{"id":%q},"author":{"username":"alice"}}}`,
		projectID, path, "https://gitlab.example/"+path+"/-/merge_requests/"+fmt.Sprint(iid), iid, action,
		"https://gitlab.example/"+path+"/-/merge_requests/"+fmt.Sprint(iid), headSHA))
}

func gitLabMRResponseJSON(srvURL, path, state, baseSHA, headSHA string) string {
	return fmt.Sprintf(`{"iid":5,"title":"GitLab MR","description":"Fixes #9","state":%q,"draft":false,"work_in_progress":false,"web_url":%q,"source_branch":"feature","target_branch":"main","sha":%q,"diff_refs":{"base_sha":%q,"head_sha":%q,"start_sha":%q},"author":{"username":"alice"}}`,
		state, srvURL+"/"+path+"/-/merge_requests/5", headSHA, baseSHA, headSHA, baseSHA)
}

func gitLabEnv(t *testing.T, apiURL string) {
	t.Helper()
	t.Setenv("DIFFOTTER_CONFIG", t.TempDir()+"/config.json")
	t.Setenv("DIFFOTTER_GITHUB_APP_ID", "")
	t.Setenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY", "")
	t.Setenv("DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE", "")
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", "")
	t.Setenv("DIFFOTTER_GITLAB_API_URL", apiURL)
	t.Setenv("DIFFOTTER_GITLAB_TOKEN", "gl-token")
	t.Setenv("DIFFOTTER_GITLAB_WEBHOOK_SECRET", "")
	t.Setenv("DIFFOTTER_PROVIDER_MODEL", "")
	t.Setenv("DIFFOTTER_PROVIDER_URL", "")
	t.Setenv("DIFFOTTER_DSN", "")
}

func gitLabAuthAndPath(t *testing.T, w http.ResponseWriter, r *http.Request, wantPath string) bool {
	t.Helper()
	if r.URL.Path != wantPath {
		t.Errorf("unexpected GitLab request path %s, want %s", r.URL.Path, wantPath)
		w.WriteHeader(http.StatusNotFound)
		return false
	}
	if r.Header.Get("PRIVATE-TOKEN") != "gl-token" {
		t.Errorf("%s PRIVATE-TOKEN = %q, want gl-token", wantPath, r.Header.Get("PRIVATE-TOKEN"))
		w.WriteHeader(http.StatusUnauthorized)
		return false
	}
	return true
}

func TestWorkerPostgresGitLabReviewPaginationAndLinks(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	const (
		projectID = int64(777001)
		baseSHA   = "1111111111111111111111111111111111111111"
		headSHA   = "2222222222222222222222222222222222222222"
		path      = "group/sub/project"
	)
	deliveryID := fmt.Sprintf("gl-review-%d", time.Now().UnixNano())
	var srvURL string
	var mu sync.Mutex
	seenPages := map[string]int{}

	mux := http.NewServeMux()
	mux.HandleFunc(fmt.Sprintf("GET /api/v4/projects/%d/merge_requests/5", projectID), func(w http.ResponseWriter, r *http.Request) {
		if !gitLabAuthAndPath(t, w, r, fmt.Sprintf("/api/v4/projects/%d/merge_requests/5", projectID)) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, gitLabMRResponseJSON(srvURL, path, "opened", baseSHA, headSHA))
	})
	mux.HandleFunc(fmt.Sprintf("GET /api/v4/projects/%d/merge_requests/5/diffs", projectID), func(w http.ResponseWriter, r *http.Request) {
		if !gitLabAuthAndPath(t, w, r, fmt.Sprintf("/api/v4/projects/%d/merge_requests/5/diffs", projectID)) {
			return
		}
		page := r.URL.Query().Get("page")
		if got := r.URL.Query().Get("per_page"); got != "100" {
			t.Errorf("diffs per_page = %q, want 100", got)
		}
		mu.Lock()
		seenPages[page]++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if page == "1" {
			items := make([]map[string]any, 100)
			for i := range items {
				items[i] = map[string]any{
					"old_path": fmt.Sprintf("page1-%d.txt", i), "new_path": fmt.Sprintf("page1-%d.txt", i),
					"diff":     fmt.Sprintf("@@ -1 +1,2 @@\n one\n+two %d", i),
					"new_file": false, "renamed_file": false, "deleted_file": false,
				}
			}
			_ = json.NewEncoder(w).Encode(items)
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"old_path": "last.txt", "new_path": "last.txt", "diff": "@@ -0,0 +1 @@\n+last page",
			"new_file": true, "renamed_file": false, "deleted_file": false,
		}})
	})
	mux.HandleFunc(fmt.Sprintf("GET /api/v4/projects/%d/issues/9", projectID), func(w http.ResponseWriter, r *http.Request) {
		if !gitLabAuthAndPath(t, w, r, fmt.Sprintf("/api/v4/projects/%d/issues/9", projectID)) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"iid": 9, "title": "Track timeout", "state": "opened",
			"web_url": srvURL + "/" + path + "/-/issues/9", "description": "bounded issue",
			"labels": []string{"bug"},
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request outside GitLab self-managed API base: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL
	gitLabEnv(t, srv.URL+"/api/v4")

	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeGitLab, Event: "Merge Request Hook", DeliveryID: deliveryID,
		Body: gitLabMRPayload(projectID, path, 5, "update", headSHA),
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
	if snap.PRTitle != "GitLab MR" || snap.PRAuthor != "alice" || snap.PRURL != srv.URL+"/"+path+"/-/merge_requests/5" {
		t.Fatalf("snapshot metadata = %+v", snap)
	}
	if len(snap.IssueContext) != 1 || snap.IssueContext[0].HTMLURL != srv.URL+"/"+path+"/-/issues/9" {
		t.Fatalf("issue context = %+v, want server-host link", snap.IssueContext)
	}
	if !strings.Contains(string(snap.Patch), "diff --git a/last.txt b/last.txt") || !strings.Contains(string(snap.Patch), "diff --git a/page1-0.txt b/page1-0.txt") {
		t.Fatalf("snapshot patch missing paginated diffs (len=%d)", len(snap.Patch))
	}
	mu.Lock()
	pages := fmt.Sprint(seenPages)
	mu.Unlock()
	if seenPages["1"] == 0 || seenPages["2"] == 0 {
		t.Fatalf("expected both diff pages fetched, got %s", pages)
	}
	run, err := pgStore.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.State != review.StateCompleted {
		t.Fatalf("run state = %s, want completed (stderr %s)", run.State, errOut)
	}
	forgeCtx := store.WithForge(ctx, store.ForgeGitLab)
	inst, err := pgStore.GetInstallation(forgeCtx, projectID)
	if err != nil || inst.Forge != store.ForgeGitLab {
		t.Fatalf("GitLab installation = %+v, err=%v", inst, err)
	}
	repo, err := pgStore.GetRepositoryByProvider(forgeCtx, projectID, store.ID(fmt.Sprint(projectID)))
	if err != nil || repo.Forge != store.ForgeGitLab || repo.FullName != path || repo.Owner != "group/sub" || repo.Name != "project" {
		t.Fatalf("GitLab repository = %+v, err=%v", repo, err)
	}
	dup, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeGitLab, Event: "Merge Request Hook", DeliveryID: deliveryID,
		Body: gitLabMRPayload(projectID, path, 5, "update", headSHA),
	})
	if err != nil || !dup {
		t.Fatalf("duplicate RecordDelivery = (%t, %v), want duplicate", dup, err)
	}
}

func TestWorkerPostgresGitLabOutageStaleAndRemovedAccess(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	const (
		projectID = int64(777002)
		baseSHA   = "1111111111111111111111111111111111111111"
		headSHA   = "2222222222222222222222222222222222222222"
		staleHead = "3333333333333333333333333333333333333333"
		path      = "group/project"
	)
	var srvURL string
	var mu sync.Mutex
	healthy := false
	mrHead := headSHA
	mux := http.NewServeMux()
	mux.HandleFunc(fmt.Sprintf("GET /api/v4/projects/%d/merge_requests/6", projectID), func(w http.ResponseWriter, r *http.Request) {
		if !gitLabAuthAndPath(t, w, r, fmt.Sprintf("/api/v4/projects/%d/merge_requests/6", projectID)) {
			return
		}
		mu.Lock()
		ok, head := healthy, mrHead
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, gitLabMRResponseJSON(srvURL, path, "opened", baseSHA, head))
	})
	mux.HandleFunc(fmt.Sprintf("GET /api/v4/projects/%d/merge_requests/6/diffs", projectID), func(w http.ResponseWriter, r *http.Request) {
		if !gitLabAuthAndPath(t, w, r, fmt.Sprintf("/api/v4/projects/%d/merge_requests/6/diffs", projectID)) {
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
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"old_path": "a.txt", "new_path": "a.txt", "diff": "@@ -1 +1,2 @@\n one\n+two",
			"new_file": false, "renamed_file": false, "deleted_file": false,
		}})
	})
	mux.HandleFunc(fmt.Sprintf("GET /api/v4/projects/%d/issues/9", projectID), func(w http.ResponseWriter, r *http.Request) {
		if !gitLabAuthAndPath(t, w, r, fmt.Sprintf("/api/v4/projects/%d/issues/9", projectID)) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"iid": 9, "title": "Track timeout", "state": "opened",
			"web_url": srvURL + "/" + path + "/-/issues/9", "description": "bounded issue",
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected GitLab request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL
	gitLabEnv(t, srv.URL+"/api/v4")
	forgeCtx := store.WithForge(ctx, store.ForgeGitLab)

	// Persistent outage: the delivery retries with an incomplete snapshot and
	// pending run.
	outageID := fmt.Sprintf("gl-outage-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeGitLab, Event: "Merge Request Hook", DeliveryID: outageID,
		Body: gitLabMRPayload(projectID, path, 6, "open", headSHA),
	}); err != nil {
		t.Fatalf("RecordDelivery outage: %v", err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 1 {
		t.Fatalf("outage worker code=%d stdout=%q stderr=%q, want 1", code, out, errOut)
	}
	repo, err := pgStore.GetRepositoryByProvider(forgeCtx, projectID, store.ID(fmt.Sprint(projectID)))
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
	deliveries, err := pgStore.ListDeliveries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundPending := false
	for _, d := range deliveries {
		if d.DeliveryID == outageID && d.WorkState == store.WorkPending && d.Attempts == 1 {
			foundPending = true
		}
	}
	if !foundPending {
		t.Fatalf("outage delivery not pending after one attempt: %+v", deliveries)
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
	if _, err := rawDB.Exec(`UPDATE deliveries SET next_attempt_at = NOW() - interval '1 second' WHERE forge='gitlab' AND delivery_id=$1`, outageID); err != nil {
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
	staleID := fmt.Sprintf("gl-stale-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeGitLab, Event: "Merge Request Hook", DeliveryID: staleID,
		Body: gitLabMRPayload(projectID, path, 6, "update", staleHead),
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
	if _, err := pgStore.UpsertRepository(ctx, repo); err != nil {
		t.Fatalf("deactivate GitLab repo: %v", err)
	}
	inactiveID := fmt.Sprintf("gl-inactive-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeGitLab, Event: "Merge Request Hook", DeliveryID: inactiveID,
		Body: gitLabMRPayload(projectID, path, 6, "update", headSHA),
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
