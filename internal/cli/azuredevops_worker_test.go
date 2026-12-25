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
)

const testAzureRepoID = "a1b2c3d4-e5f6-7890-abcd-ef1234567890"

func azurePRPayload(repoID, project, repoName string, number int, status, headSHA, baseSHA string) []byte {
	return []byte(fmt.Sprintf(`{"id":"az-evt-%d","eventType":"git.pullrequest.created","resource":{"repository":{"id":%q,"name":%q,"project":{"id":"proj-1","name":%q}},"pullRequestId":%d,"title":"Azure PR","description":"Fixes #7","status":%q,"isDraft":false,"createdBy":{"displayName":"Alice","uniqueName":"alice@example.com"},"sourceRefName":"refs/heads/feature","targetRefName":"refs/heads/main","lastMergeSourceCommit":{"commitId":%q},"lastMergeTargetCommit":{"commitId":%q}}}`,
		number, repoID, repoName, project, number, status, headSHA, baseSHA))
}

func azurePRJSON(status, headSHA, baseSHA string) string {
	return fmt.Sprintf(`{"pullRequestId":5,"title":"Azure PR","description":"Fixes #7","status":%q,"isDraft":false,"createdBy":{"displayName":"Alice"},"sourceRefName":"refs/heads/feature","targetRefName":"refs/heads/main","lastMergeSourceCommit":{"commitId":%q},"lastMergeTargetCommit":{"commitId":%q},"_links":{"web":{"href":"https://dev.azure.com/org/project/_git/repo/pullrequest/5"}}}`,
		status, headSHA, baseSHA)
}

func azureEnv(t *testing.T, apiURL string) {
	t.Helper()
	t.Setenv("DIFFOTTER_CONFIG", t.TempDir()+"/config.json")
	for _, key := range []string{
		"DIFFOTTER_GITHUB_APP_ID", "DIFFOTTER_GITHUB_APP_PRIVATE_KEY", "DIFFOTTER_GITHUB_APP_PRIVATE_KEY_FILE",
		"DIFFOTTER_GITHUB_TOKEN", "DIFFOTTER_GITHUB_API_URL", "DIFFOTTER_GITLAB_API_URL", "DIFFOTTER_GITLAB_TOKEN",
		"DIFFOTTER_GITLAB_WEBHOOK_SECRET", "DIFFOTTER_FORGEJO_API_URL", "DIFFOTTER_FORGEJO_TOKEN",
		"DIFFOTTER_FORGEJO_WEBHOOK_SECRET", "DIFFOTTER_BITBUCKET_API_URL", "DIFFOTTER_BITBUCKET_TOKEN",
		"DIFFOTTER_BITBUCKET_WEBHOOK_SECRET", "DIFFOTTER_PROVIDER_MODEL", "DIFFOTTER_PROVIDER_URL", "DIFFOTTER_DSN",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("DIFFOTTER_AZUREDEVOPS_API_URL", apiURL)
	t.Setenv("DIFFOTTER_AZUREDEVOPS_TOKEN", "pat-token")
	t.Setenv("DIFFOTTER_AZUREDEVOPS_WEBHOOK_SECRET", "")
}

func azureAuthPath(t *testing.T, w http.ResponseWriter, r *http.Request, wantPath string) bool {
	t.Helper()
	if r.URL.Path != wantPath {
		t.Errorf("unexpected Azure DevOps request path %s, want %s", r.URL.Path, wantPath)
		w.WriteHeader(http.StatusNotFound)
		return false
	}
	if r.Header.Get("Authorization") != "Basic OnBhdC10b2tlbg==" {
		t.Errorf("%s Authorization = %q, want Basic PAT", wantPath, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusUnauthorized)
		return false
	}
	if r.URL.Query().Get("api-version") != "7.1" {
		t.Errorf("%s api-version = %q", wantPath, r.URL.Query().Get("api-version"))
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	return true
}

func TestWorkerPostgresAzureDevOpsReviewOutageStaleAndInactive(t *testing.T) {
	pgStore, testDSN := openTestPostgres(t)
	ctx := context.Background()
	const (
		baseSHA   = "1111111111111111111111111111111111111111"
		headSHA   = "2222222222222222222222222222222222222222"
		staleHead = "3333333333333333333333333333333333333333"
		project   = "project"
		repoName  = "repo"
		repoPath  = "project/repo"
	)
	instID := 0
	{
		// Mirror InstallationIDFromRepositoryID for test assertions.
		ev, err := (func() (int64, error) { return azureInstallationIDForTest(testAzureRepoID), nil })()
		if err != nil {
			t.Fatal(err)
		}
		instID = int(ev)
	}
	var mu sync.Mutex
	healthy := false
	head := headSHA
	testDiffContentBase := "package app\n\nfunc Run() {}\n"
	testDiffContentHead := "package app\n\nfunc Run() { return }\n"

	mux := http.NewServeMux()
	base := "/org/" + project + "/_apis/git/repositories/" + repoName
	mux.HandleFunc("GET "+base+"/pullrequests/5", func(w http.ResponseWriter, r *http.Request) {
		if !azureAuthPath(t, w, r, base+"/pullrequests/5") {
			return
		}
		mu.Lock()
		ok, h := healthy, head
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, azurePRJSON("active", h, baseSHA))
	})
	mux.HandleFunc("GET "+base+"/diffs/commits", func(w http.ResponseWriter, r *http.Request) {
		if !azureAuthPath(t, w, r, base+"/diffs/commits") {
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
		_, _ = fmt.Fprint(w, `{"changes":[{"changeType":"edit","item":{"path":"/app.go"},"originalPath":"/app.go"}]}`)
	})
	mux.HandleFunc("GET "+base+"/items", func(w http.ResponseWriter, r *http.Request) {
		if !azureAuthPath(t, w, r, base+"/items") {
			return
		}
		mu.Lock()
		ok := healthy
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.URL.Query().Get("path") != "/app.go" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("versionDescriptor.version") == baseSHA {
			_, _ = fmt.Fprint(w, testDiffContentBase)
			return
		}
		_, _ = fmt.Fprint(w, testDiffContentHead)
	})
	mux.HandleFunc("GET /org/"+project+"/_apis/wit/workitems/7", func(w http.ResponseWriter, r *http.Request) {
		if !azureAuthPath(t, w, r, "/org/"+project+"/_apis/wit/workitems/7") {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":7,"fields":{"System.Title":"Track timeout","System.State":"Active"},"_links":{"html":{"href":"https://dev.azure.com/org/project/_workitems/edit/7"}}}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected Azure DevOps request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	azureEnv(t, srv.URL+"/org")
	forgeCtx := store.WithForge(ctx, store.ForgeAzureDevOps)

	// Persistent outage: delivery retries, auto-registers repo, records incomplete snapshot + pending run.
	outageID := fmt.Sprintf("az-outage-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeAzureDevOps, Event: "git.pullrequest.created", DeliveryID: outageID,
		Body: azurePRPayload(testAzureRepoID, project, repoName, 5, "active", headSHA, baseSHA),
	}); err != nil {
		t.Fatalf("RecordDelivery outage: %v", err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 1 {
		t.Fatalf("outage worker code=%d stdout=%q stderr=%q, want 1", code, out, errOut)
	}
	repo, err := pgStore.GetRepositoryByProvider(forgeCtx, int64(instID), store.ID(fmt.Sprint(instID)))
	if err != nil || repo.Forge != store.ForgeAzureDevOps || repo.FullName != repoPath {
		t.Fatalf("outage auto-register repository = %+v err=%v", repo, err)
	}
	snaps, err := pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil || len(snaps) != 1 || snaps[0].Complete {
		t.Fatalf("outage snapshots = %+v err=%v", snaps, err)
	}

	// Fix API, make retry due, recover same snapshot/run.
	mu.Lock()
	healthy = true
	mu.Unlock()
	rawDB, err := sql.Open("pgx", testDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rawDB.Close() }()
	if _, err := rawDB.Exec(`UPDATE deliveries SET next_attempt_at = NOW() - interval '1 second' WHERE forge='azuredevops' AND delivery_id=$1`, outageID); err != nil {
		t.Fatalf("make retry due: %v", err)
	}
	code, out, errOut = runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 {
		t.Fatalf("recovery worker code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	_, runID := workerIDsForDelivery(t, out, outageID)
	snaps, err = pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil || len(snaps) != 1 || !snaps[0].Complete || snaps[0].Base != baseSHA || snaps[0].Head != headSHA {
		t.Fatalf("recovered snapshots = %+v err=%v", snaps, err)
	}
	if snaps[0].PRTitle != "Azure PR" || snaps[0].PRAuthor != "Alice" || len(snaps[0].IssueContext) != 1 || snaps[0].IssueContext[0].Number != 7 {
		t.Fatalf("snapshot metadata = %+v", snaps[0])
	}
	if !strings.Contains(string(snaps[0].Patch), "diff --git a/app.go b/app.go") || !strings.Contains(string(snaps[0].Patch), "+func Run() { return }") {
		t.Fatalf("snapshot patch = %s", snaps[0].Patch)
	}
	run, err := pgStore.GetRun(ctx, runID)
	if err != nil || run.State != review.StateCompleted {
		t.Fatalf("recovered run = %+v err=%v", run, err)
	}
	inst, err := pgStore.GetInstallation(forgeCtx, int64(instID))
	if err != nil || inst.Forge != store.ForgeAzureDevOps {
		t.Fatalf("installation = %+v err=%v", inst, err)
	}
	// Duplicate delivery is deduplicated.
	dup, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeAzureDevOps, Event: "git.pullrequest.created", DeliveryID: outageID,
		Body: azurePRPayload(testAzureRepoID, project, repoName, 5, "active", headSHA, baseSHA),
	})
	if err != nil || !dup {
		t.Fatalf("duplicate RecordDelivery = (%t, %v), want duplicate", dup, err)
	}

	// Stale head webhook is skipped without creating a snapshot.
	staleID := fmt.Sprintf("az-stale-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeAzureDevOps, Event: "git.pullrequest.created", DeliveryID: staleID,
		Body: azurePRPayload(testAzureRepoID, project, repoName, 5, "active", staleHead, baseSHA),
	}); err != nil {
		t.Fatalf("RecordDelivery stale: %v", err)
	}
	code, out, errOut = runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 || !strings.Contains(out, "stale=true") {
		t.Fatalf("stale worker code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	afterStale, err := pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil || len(afterStale) != 1 {
		t.Fatalf("stale delivery created snapshots: %+v err=%v", afterStale, err)
	}

	// Inactive repository defers with repository_not_active.
	repo.AccessState = store.RepositoryInactive
	if _, err := pgStore.UpsertRepository(forgeCtx, repo); err != nil {
		t.Fatalf("deactivate Azure DevOps repo: %v", err)
	}
	inactiveID := fmt.Sprintf("az-inactive-%d", time.Now().UnixNano())
	if _, err := pgStore.RecordDelivery(ctx, &store.Delivery{
		Forge: store.ForgeAzureDevOps, Event: "git.pullrequest.created", DeliveryID: inactiveID,
		Body: azurePRPayload(testAzureRepoID, project, repoName, 5, "active", headSHA, baseSHA),
	}); err != nil {
		t.Fatalf("RecordDelivery inactive: %v", err)
	}
	code, out, errOut = runCLI(t, t.TempDir(), "worker", "--dsn", testDSN)
	if code != 0 || !strings.Contains(out, "deferred=repository_not_active") {
		t.Fatalf("inactive worker code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}
