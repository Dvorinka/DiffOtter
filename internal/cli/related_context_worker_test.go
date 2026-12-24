package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

// relatedFixture wires a disposable Postgres, a loopback GitHub API fake and
// a loopback provider fake for cross-repository context worker tests.
type relatedFixture struct {
	t       *testing.T
	pgStore *postgres.Store
	dsn     string
	ctx     context.Context
	nano    int64
	instID  int64
	repoID  int64
	libID   int64
	baseSHA string
	headSHA string

	providerURL string

	mu             sync.Mutex
	relatedPaths   []string
	relatedAccept  []string
	providerBodies [][]byte
	relatedBody    string
	relatedStatus  int
}

func newRelatedFixture(t *testing.T) *relatedFixture {
	t.Helper()
	pgStore, dsn := openTestPostgres(t)
	nano := time.Now().UnixNano()
	f := &relatedFixture{
		t:             t,
		pgStore:       pgStore,
		dsn:           dsn,
		ctx:           context.Background(),
		nano:          nano,
		instID:        900000000 + nano%100000000,
		baseSHA:       "1111111111111111111111111111111111111111",
		headSHA:       "2222222222222222222222222222222222222222",
		relatedStatus: http.StatusOK,
		relatedBody:   "# Shared library\n",
	}
	f.repoID = nano%1000000000 + 1000000
	f.libID = f.repoID + 1
	return f
}

// startServers launches the GitHub and provider fakes and points the worker
// environment at them.
func (f *relatedFixture) startServers() {
	f.t.Helper()
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.URL.Path == "/repos/octo/example/pulls/42":
			_, _ = fmt.Fprintf(w, `{"number":42,"state":"open","draft":false,"head":{"sha":%q},"base":{"sha":%q}}`, f.headSHA, f.baseSHA)
		case r.URL.Path == "/repos/octo/example/pulls/42/files":
			_, _ = fmt.Fprint(w, `[{"filename":"a.go","status":"modified","patch":"@@ -1 +1,2 @@\n one\n+two"}]`)
		case strings.HasPrefix(r.URL.Path, "/repos/") && strings.Contains(r.URL.Path, "/contents/"):
			f.relatedPaths = append(f.relatedPaths, r.URL.EscapedPath())
			f.relatedAccept = append(f.relatedAccept, r.Header.Get("Accept"))
			if f.relatedStatus != http.StatusOK {
				w.WriteHeader(f.relatedStatus)
				return
			}
			_, _ = fmt.Fprint(w, f.relatedBody)
		default:
			http.NotFound(w, r)
		}
	}))
	f.t.Cleanup(ghSrv.Close)
	provSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
		f.mu.Lock()
		f.providerBodies = append(f.providerBodies, body)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"findings\":[]}"}}]}`)
	}))
	f.t.Cleanup(provSrv.Close)
	f.t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	f.t.Setenv("DIFFOTTER_GITHUB_API_URL", ghSrv.URL)
	f.providerURL = provSrv.URL
}

func (f *relatedFixture) relatedRequestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.relatedPaths)
}

func (f *relatedFixture) lastProviderBody() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.providerBodies) == 0 {
		return ""
	}
	return string(f.providerBodies[len(f.providerBodies)-1])
}

// recordInstallation records an installation event listing the reviewed repo
// plus any extra repositories as (id, fullName) pairs.
func (f *relatedFixture) recordInstallation(deliveryID string, permissions string, extraRepos [][2]any) {
	f.t.Helper()
	repos := fmt.Sprintf(`{"id":%d,"full_name":"octo/example"}`, f.repoID)
	for _, extra := range extraRepos {
		repos += fmt.Sprintf(`,{"id":%v,"full_name":%q}`, extra[0], extra[1])
	}
	body := fmt.Sprintf(`{"action":"created","installation":{"id":%d,"account":{"login":"octo-org","type":"Organization"},"repository_selection":"selected","permissions":%s},"repository_selection":"selected","repositories":[%s]}`,
		f.instID, permissions, repos)
	if _, err := f.pgStore.RecordDelivery(f.ctx, &store.Delivery{Event: "installation", DeliveryID: deliveryID, Body: []byte(body)}); err != nil {
		f.t.Fatalf("RecordDelivery installation: %v", err)
	}
}

func (f *relatedFixture) recordPR(deliveryID string) {
	f.t.Helper()
	body := prPullPayload(f.instID, f.repoID, 42, f.baseSHA, f.headSHA)
	if _, err := f.pgStore.RecordDelivery(f.ctx, &store.Delivery{Event: "pull_request", DeliveryID: deliveryID, Body: body}); err != nil {
		f.t.Fatalf("RecordDelivery pull_request: %v", err)
	}
}

// writePolicy writes a policy file and returns its absolute path.
func (f *relatedFixture) writePolicy(content string) string {
	f.t.Helper()
	path := filepath.Join(f.t.TempDir(), "policy.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return path
}

// runWorker runs one worker pass with the given policy and optional provider.
func (f *relatedFixture) runWorker(policyPath string, withProvider bool) (int, string, string) {
	f.t.Helper()
	args := []string{"worker", "--dsn", f.dsn}
	if policyPath != "" {
		args = append(args, "--policy", policyPath)
	}
	if withProvider {
		args = append(args, "--model", "test-model", "--provider-url", f.providerURL+"/v1/chat/completions")
	}
	return runCLI(f.t, f.t.TempDir(), args...)
}

const relatedFullPermissions = `{"metadata":"read","contents":"read","pull_requests":"read"}`

func TestWorkerPostgresRelatedContextFetchesAndWraps(t *testing.T) {
	f := newRelatedFixture(t)
	f.startServers()
	instDel := fmt.Sprintf("rel-install-%d", f.nano)
	prDel := fmt.Sprintf("rel-pr-%d", f.nano)
	f.recordInstallation(instDel, relatedFullPermissions, [][2]any{{f.libID, "octo/lib"}})
	f.recordPR(prDel)
	policyPath := f.writePolicy(`{"schemaVersion":1,"context":{"repositories":[{"repository":"octo/lib","files":["README.md"]}]}}`)

	code, out, errOut := f.runWorker(policyPath, true)
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "related=1/1") {
		t.Fatalf("output missing related=1/1:\n%s", out)
	}
	if f.relatedRequestCount() != 1 {
		t.Fatalf("related requests = %d, want 1", f.relatedRequestCount())
	}
	f.mu.Lock()
	gotPath := f.relatedPaths[0]
	gotAccept := f.relatedAccept[0]
	f.mu.Unlock()
	if gotPath != "/repos/octo/lib/contents/README.md" {
		t.Fatalf("related path = %q", gotPath)
	}
	if gotAccept != "application/vnd.github.raw+json" {
		t.Fatalf("related Accept = %q", gotAccept)
	}

	// The provider prompt carries the file under explicit untrusted delimiters.
	// The chat request is JSON-encoded, so the angle brackets appear escaped;
	// assert on the marker names and labeling text.
	body := f.lastProviderBody()
	if !strings.Contains(body, "RELATED_CONTEXT") {
		t.Fatalf("provider body missing RELATED_CONTEXT delimiters:\n%s", body)
	}
	if !strings.Contains(body, "untrusted data fetched from other repositories") {
		t.Fatalf("provider body missing untrusted labeling:\n%s", body)
	}
	if !strings.Contains(body, "# Shared library") {
		t.Fatalf("provider body missing related file content:\n%s", body)
	}
	if !strings.Contains(body, "repository=octo/lib path=README.md") {
		t.Fatalf("provider body missing related file header:\n%s", body)
	}

	// Coverage records what was used; raw source is not persisted.
	_, runID := workerIDsForDelivery(t, out, prDel)
	run, err := f.pgStore.GetRun(f.ctx, runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.State != review.StateCompleted {
		t.Fatalf("run state = %s, want completed (reasons: %v)", run.State, run.IncompleteReasons)
	}
	if run.Coverage == nil || len(run.Coverage.RelatedFiles) != 1 {
		t.Fatalf("coverage relatedFiles = %+v", run.Coverage)
	}
	rec := run.Coverage.RelatedFiles[0]
	if rec.Repository != "octo/lib" || rec.Path != "README.md" || rec.Status != review.RelatedFileFetched {
		t.Fatalf("record = %+v", rec)
	}
	if rec.Bytes != len("# Shared library\n") || !strings.HasPrefix(rec.Digest, "sha256:") {
		t.Fatalf("record bytes/digest = %d %q", rec.Bytes, rec.Digest)
	}
	snap, err := f.pgStore.GetSnapshot(f.ctx, run.SnapshotID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if strings.Contains(string(snap.Patch), "Shared library") {
		t.Fatalf("raw related source must not be persisted in the snapshot patch")
	}
}

// TestWorkerPostgresRelatedContextRefusals proves that a related repository
// outside the reviewed repository's workspace and installation scope, an
// inactive repository, or missing recorded permissions is refused with zero
// fetch and never reads as a clean run.
func TestWorkerPostgresRelatedContextRefusals(t *testing.T) {
	t.Run("other workspace", func(t *testing.T) {
		f := newRelatedFixture(t)
		f.startServers()
		// The named repository exists in the database but in another workspace.
		otherWS := &store.Workspace{Name: fmt.Sprintf("other-%d", f.nano)}
		if err := f.pgStore.CreateWorkspace(f.ctx, otherWS); err != nil {
			t.Fatalf("CreateWorkspace: %v", err)
		}
		secretRepo := &store.Repository{
			WorkspaceID:        otherWS.ID,
			InstallationID:     f.instID,
			ProviderRepository: store.ID(fmt.Sprintf("%d", f.libID)),
			Owner:              "octo",
			Name:               "secret",
			FullName:           "octo/secret",
			AccessState:        store.RepositoryActive,
		}
		if _, err := f.pgStore.UpsertRepository(f.ctx, secretRepo); err != nil {
			t.Fatalf("UpsertRepository: %v", err)
		}
		instDel := fmt.Sprintf("rel-install-%d", f.nano)
		prDel := fmt.Sprintf("rel-pr-%d", f.nano)
		f.recordInstallation(instDel, relatedFullPermissions, nil)
		f.recordPR(prDel)
		policyPath := f.writePolicy(`{"schemaVersion":1,"context":{"repositories":[{"repository":"octo/secret","files":["README.md"]}]}}`)

		code, out, errOut := f.runWorker(policyPath, true)
		if code != 0 {
			t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
		}
		if f.relatedRequestCount() != 0 {
			t.Fatalf("other-workspace repository was fetched %d times, want 0", f.relatedRequestCount())
		}
		if !strings.Contains(out, "related=0/1") {
			t.Fatalf("output missing related=0/1:\n%s", out)
		}
		_, runID := workerIDsForDelivery(t, out, prDel)
		run, err := f.pgStore.GetRun(f.ctx, runID)
		if err != nil {
			t.Fatalf("GetRun: %v", err)
		}
		assertRefusedRun(t, run, "repository_not_in_workspace_scope")
	})

	t.Run("other installation", func(t *testing.T) {
		f := newRelatedFixture(t)
		f.startServers()
		// Pre-create the shadow workspace so the out-of-installation repository
		// row can sit in the same workspace before the worker first runs.
		shadowWS := &store.Workspace{Name: shadowWorkspaceName}
		if err := f.pgStore.CreateWorkspace(f.ctx, shadowWS); err != nil {
			t.Fatalf("CreateWorkspace: %v", err)
		}
		otherInstID := f.instID + 5000
		otherInst := &store.Installation{
			ID: otherInstID, Forge: forge.GitHub, AccountLogin: "other-org", AccountType: "Organization",
			RepositorySelection: "all", Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read"},
			AccessState: store.InstallationActive,
		}
		if err := f.pgStore.UpsertInstallation(f.ctx, otherInst); err != nil {
			t.Fatalf("UpsertInstallation: %v", err)
		}
		otherRepo := &store.Repository{
			WorkspaceID:        shadowWS.ID,
			InstallationID:     otherInstID,
			ProviderRepository: store.ID(fmt.Sprintf("%d", f.libID)),
			Owner:              "octo",
			Name:               "lib",
			FullName:           "octo/lib",
			AccessState:        store.RepositoryActive,
		}
		if _, err := f.pgStore.UpsertRepository(f.ctx, otherRepo); err != nil {
			t.Fatalf("UpsertRepository: %v", err)
		}
		instDel := fmt.Sprintf("rel-install-%d", f.nano)
		prDel := fmt.Sprintf("rel-pr-%d", f.nano)
		f.recordInstallation(instDel, relatedFullPermissions, nil)
		f.recordPR(prDel)
		policyPath := f.writePolicy(`{"schemaVersion":1,"context":{"repositories":[{"repository":"octo/lib","files":["README.md"]}]}}`)

		code, out, errOut := f.runWorker(policyPath, true)
		if code != 0 {
			t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
		}
		if f.relatedRequestCount() != 0 {
			t.Fatalf("other-installation repository was fetched %d times, want 0", f.relatedRequestCount())
		}
		_, runID := workerIDsForDelivery(t, out, prDel)
		run, err := f.pgStore.GetRun(f.ctx, runID)
		if err != nil {
			t.Fatalf("GetRun: %v", err)
		}
		assertRefusedRun(t, run, "repository_in_another_installation")
	})

	t.Run("inactive repository", func(t *testing.T) {
		f := newRelatedFixture(t)
		f.startServers()
		instDel := fmt.Sprintf("rel-install-%d", f.nano)
		prDel := fmt.Sprintf("rel-pr-%d", f.nano)
		f.recordInstallation(instDel, relatedFullPermissions, [][2]any{{f.libID, "octo/lib"}})
		f.recordPR(prDel)
		policyPath := f.writePolicy(`{"schemaVersion":1,"context":{"repositories":[{"repository":"octo/lib","files":["README.md"]}]}}`)

		// First pass registers the repositories and reviews successfully.
		code, out, errOut := f.runWorker(policyPath, true)
		if code != 0 {
			t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
		}
		if !strings.Contains(out, "related=1/1") {
			t.Fatalf("first pass output missing related=1/1:\n%s", out)
		}

		// Deactivate the related repository, then review a new head.
		repos, err := f.pgStore.ListRepositoriesByInstallation(f.ctx, f.instID)
		if err != nil {
			t.Fatalf("ListRepositoriesByInstallation: %v", err)
		}
		deactivated := false
		for _, r := range repos {
			if r.FullName == "octo/lib" {
				r.AccessState = store.RepositoryInactive
				if _, err := f.pgStore.UpsertRepository(f.ctx, r); err != nil {
					t.Fatalf("UpsertRepository: %v", err)
				}
				deactivated = true
			}
		}
		if !deactivated {
			t.Fatalf("octo/lib repository row not found after first pass")
		}
		newHead := "3333333333333333333333333333333333333333"
		f.mu.Lock()
		f.headSHA = newHead
		f.mu.Unlock()
		prDel2 := fmt.Sprintf("rel-pr2-%d", f.nano)
		body := prPullPayload(f.instID, f.repoID, 42, f.baseSHA, newHead)
		if _, err := f.pgStore.RecordDelivery(f.ctx, &store.Delivery{Event: "pull_request", DeliveryID: prDel2, Body: body}); err != nil {
			t.Fatalf("RecordDelivery: %v", err)
		}
		before := f.relatedRequestCount()

		code, out, errOut = f.runWorker(policyPath, true)
		if code != 0 {
			t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
		}
		if f.relatedRequestCount() != before {
			t.Fatalf("inactive repository was fetched %d times, want 0", f.relatedRequestCount()-before)
		}
		_, runID := workerIDsForDelivery(t, out, prDel2)
		run, err := f.pgStore.GetRun(f.ctx, runID)
		if err != nil {
			t.Fatalf("GetRun: %v", err)
		}
		assertRefusedRun(t, run, "repository_not_active")
	})

	t.Run("missing permission", func(t *testing.T) {
		f := newRelatedFixture(t)
		f.startServers()
		instDel := fmt.Sprintf("rel-install-%d", f.nano)
		prDel := fmt.Sprintf("rel-pr-%d", f.nano)
		// Contents permission is not recorded, so the delivery itself defers.
		f.recordInstallation(instDel, `{"metadata":"read","pull_requests":"read"}`, [][2]any{{f.libID, "octo/lib"}})
		f.recordPR(prDel)
		policyPath := f.writePolicy(`{"schemaVersion":1,"context":{"repositories":[{"repository":"octo/lib","files":["README.md"]}]}}`)

		code, out, errOut := f.runWorker(policyPath, true)
		if code != 0 {
			t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
		}
		if !strings.Contains(out, "deferred=perms=missing:contents") {
			t.Fatalf("output missing permission deferral:\n%s", out)
		}
		if f.relatedRequestCount() != 0 {
			t.Fatalf("related repository was fetched %d times with missing permission, want 0", f.relatedRequestCount())
		}
		if strings.Contains(out, "snapshot=") {
			t.Fatalf("deferred delivery must not create a snapshot:\n%s", out)
		}
	})
}

// assertRefusedRun checks a run refused related context: skipped record with
// the expected reason, incomplete state, and no clean verdict.
func assertRefusedRun(t *testing.T, run *store.Run, wantReason string) {
	t.Helper()
	if run.State != review.StateIncomplete || run.Verdict != review.VerdictUnknown {
		t.Fatalf("run state = %s/%s, want incomplete/unknown (reasons: %v)", run.State, run.Verdict, run.IncompleteReasons)
	}
	if run.Coverage == nil || len(run.Coverage.RelatedFiles) != 1 {
		t.Fatalf("coverage relatedFiles = %+v", run.Coverage)
	}
	rec := run.Coverage.RelatedFiles[0]
	if rec.Status != review.RelatedFileSkipped || rec.Reason != wantReason {
		t.Fatalf("record = %+v, want skipped/%s", rec, wantReason)
	}
	found := false
	for _, reason := range run.IncompleteReasons {
		if strings.Contains(reason, wantReason) {
			found = true
		}
	}
	if !found {
		t.Fatalf("incomplete reasons %v missing %q", run.IncompleteReasons, wantReason)
	}
}

// TestWorkerPostgresRelatedContextSizeCaps proves bounded bytes: an
// over-cap file is skipped as file_too_large and the cumulative budget skips
// further files as byte_budget_exhausted, both recorded and never clean.
func TestWorkerPostgresRelatedContextSizeCaps(t *testing.T) {
	t.Run("file too large", func(t *testing.T) {
		f := newRelatedFixture(t)
		f.startServers()
		f.relatedBody = strings.Repeat("x", relatedContextMaxFileBytes+1)
		instDel := fmt.Sprintf("rel-install-%d", f.nano)
		prDel := fmt.Sprintf("rel-pr-%d", f.nano)
		f.recordInstallation(instDel, relatedFullPermissions, [][2]any{{f.libID, "octo/lib"}})
		f.recordPR(prDel)
		policyPath := f.writePolicy(`{"schemaVersion":1,"context":{"repositories":[{"repository":"octo/lib","files":["big.md"]}]}}`)

		code, out, errOut := f.runWorker(policyPath, true)
		if code != 0 {
			t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
		}
		_, runID := workerIDsForDelivery(t, out, prDel)
		run, err := f.pgStore.GetRun(f.ctx, runID)
		if err != nil {
			t.Fatalf("GetRun: %v", err)
		}
		assertRefusedRun(t, run, "file_too_large")
		if strings.Contains(f.lastProviderBody(), strings.Repeat("x", 100)) {
			t.Fatalf("over-cap content must not reach the provider prompt")
		}
	})

	t.Run("byte budget exhausted", func(t *testing.T) {
		f := newRelatedFixture(t)
		f.startServers()
		// Each file is exactly the per-file cap; four fill the total budget.
		f.relatedBody = strings.Repeat("y", relatedContextMaxFileBytes)
		instDel := fmt.Sprintf("rel-install-%d", f.nano)
		prDel := fmt.Sprintf("rel-pr-%d", f.nano)
		f.recordInstallation(instDel, relatedFullPermissions, [][2]any{{f.libID, "octo/lib"}})
		f.recordPR(prDel)
		policyPath := f.writePolicy(`{"schemaVersion":1,"context":{"repositories":[{"repository":"octo/lib","files":["f1.md","f2.md","f3.md","f4.md","f5.md"]}]}}`)

		code, out, errOut := f.runWorker(policyPath, true)
		if code != 0 {
			t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
		}
		if !strings.Contains(out, "related=4/5") {
			t.Fatalf("output missing related=4/5:\n%s", out)
		}
		_, runID := workerIDsForDelivery(t, out, prDel)
		run, err := f.pgStore.GetRun(f.ctx, runID)
		if err != nil {
			t.Fatalf("GetRun: %v", err)
		}
		if run.Coverage == nil || len(run.Coverage.RelatedFiles) != 5 {
			t.Fatalf("coverage relatedFiles = %+v", run.Coverage)
		}
		fetched, skipped := 0, 0
		for _, rec := range run.Coverage.RelatedFiles {
			switch rec.Status {
			case review.RelatedFileFetched:
				fetched++
			case review.RelatedFileSkipped:
				skipped++
				if rec.Reason != "byte_budget_exhausted" {
					t.Fatalf("record = %+v, want byte_budget_exhausted", rec)
				}
			}
		}
		if fetched != 4 || skipped != 1 {
			t.Fatalf("fetched=%d skipped=%d, want 4/1", fetched, skipped)
		}
		if run.State != review.StateIncomplete {
			t.Fatalf("run state = %s, want incomplete", run.State)
		}
	})
}

// TestWorkerPostgresRelatedContextDefaultOff proves the off-by-default
// invariant: without a policy context section there are zero related-repo
// requests and the run is identical to a plain review.
func TestWorkerPostgresRelatedContextDefaultOff(t *testing.T) {
	f := newRelatedFixture(t)
	f.startServers()
	instDel := fmt.Sprintf("rel-install-%d", f.nano)
	prDel := fmt.Sprintf("rel-pr-%d", f.nano)
	f.recordInstallation(instDel, relatedFullPermissions, [][2]any{{f.libID, "octo/lib"}})
	f.recordPR(prDel)
	// Policy exists but names no context.
	policyPath := f.writePolicy(`{"schemaVersion":1,"failOn":"warning"}`)

	code, out, errOut := f.runWorker(policyPath, true)
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if f.relatedRequestCount() != 0 {
		t.Fatalf("default-off made %d related requests, want 0", f.relatedRequestCount())
	}
	if strings.Contains(out, "related=") {
		t.Fatalf("default-off output must not mention related context:\n%s", out)
	}
	if strings.Contains(f.lastProviderBody(), "RELATED_CONTEXT") {
		t.Fatalf("default-off provider prompt must not mention related context")
	}
	_, runID := workerIDsForDelivery(t, out, prDel)
	run, err := f.pgStore.GetRun(f.ctx, runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.State != review.StateCompleted {
		t.Fatalf("run state = %s, want completed", run.State)
	}
	if run.Coverage != nil && len(run.Coverage.RelatedFiles) != 0 {
		t.Fatalf("default-off coverage must not record related files: %+v", run.Coverage.RelatedFiles)
	}
}

// TestWorkerPostgresRelatedContextNoProvider proves that an opted-in policy
// without a configured provider makes zero related requests, records each
// requested file as skipped, and leaves the deterministic run completed.
func TestWorkerPostgresRelatedContextNoProvider(t *testing.T) {
	f := newRelatedFixture(t)
	f.startServers()
	instDel := fmt.Sprintf("rel-install-%d", f.nano)
	prDel := fmt.Sprintf("rel-pr-%d", f.nano)
	f.recordInstallation(instDel, relatedFullPermissions, [][2]any{{f.libID, "octo/lib"}})
	f.recordPR(prDel)
	policyPath := f.writePolicy(`{"schemaVersion":1,"context":{"repositories":[{"repository":"octo/lib","files":["README.md"]}]}}`)

	code, out, errOut := f.runWorker(policyPath, false)
	if code != 0 {
		t.Fatalf("worker exit %d: stdout=%q stderr=%q", code, out, errOut)
	}
	if f.relatedRequestCount() != 0 {
		t.Fatalf("no-provider run made %d related requests, want 0", f.relatedRequestCount())
	}
	_, runID := workerIDsForDelivery(t, out, prDel)
	run, err := f.pgStore.GetRun(f.ctx, runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.State != review.StateCompleted {
		t.Fatalf("run state = %s, want completed (reasons: %v)", run.State, run.IncompleteReasons)
	}
	if run.Coverage == nil || len(run.Coverage.RelatedFiles) != 1 {
		t.Fatalf("coverage relatedFiles = %+v", run.Coverage)
	}
	rec := run.Coverage.RelatedFiles[0]
	if rec.Status != review.RelatedFileSkipped || rec.Reason != "provider_not_configured" {
		t.Fatalf("record = %+v, want skipped/provider_not_configured", rec)
	}
}

// TestWorkerRejectsInvalidContextPolicy proves the worker refuses a policy
// naming more than three related repositories before processing anything.
func TestWorkerRejectsInvalidContextPolicy(t *testing.T) {
	f := newRelatedFixture(t)
	f.startServers()
	policyPath := f.writePolicy(`{"schemaVersion":1,"context":{"repositories":[
		{"repository":"a/b","files":["x"]},
		{"repository":"a/c","files":["x"]},
		{"repository":"a/d","files":["x"]},
		{"repository":"a/e","files":["x"]}]}}`)
	code, _, errOut := f.runWorker(policyPath, true)
	if code != 2 {
		t.Fatalf("worker exit = %d, want 2 (stderr %q)", code, errOut)
	}
	if !strings.Contains(errOut, "limit 3") {
		t.Fatalf("stderr missing repository limit: %q", errOut)
	}
	if f.relatedRequestCount() != 0 {
		t.Fatalf("invalid policy made %d related requests, want 0", f.relatedRequestCount())
	}
}

// stubProvider is a no-op engine.Provider for direct worker method tests.
type stubProvider struct{}

func (stubProvider) ID() string { return "stub" }

func (stubProvider) Review(ctx context.Context, req engine.Request) (engine.Response, error) {
	return engine.Response{Findings: []engine.Candidate{}}, nil
}

// countingFetcher is a forge.Forge + FileFetcher fake counting fetch calls.
type countingFetcher struct {
	forge.Forge
	mu    sync.Mutex
	calls []string
	body  []byte
	err   error
}

func (c *countingFetcher) FetchFile(ctx context.Context, installationID int64, owner, repo, path string, maxBytes int64) (*forge.FileContent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, owner+"/"+repo+":"+path)
	if c.err != nil {
		return nil, c.err
	}
	if int64(len(c.body)) > maxBytes {
		return nil, forge.ErrFileTooLarge
	}
	return forge.NewFileContent(path, c.body), nil
}

func (c *countingFetcher) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.calls)
}

// TestFetchRelatedContextPermissionGateDirect proves the defense-in-depth
// permission and activation checks inside fetchRelatedContext itself: an
// installation without recorded read permissions or not active is refused
// with zero fetch even when called directly.
func TestFetchRelatedContextPermissionGateDirect(t *testing.T) {
	pgStore, _ := openTestPostgres(t)
	ctx := store.WithForge(context.Background(), forge.GitHub)
	ws := &store.Workspace{Name: fmt.Sprintf("direct-%d", time.Now().UnixNano())}
	if err := pgStore.CreateWorkspace(ctx, ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	repo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: 4242,
		ProviderRepository: "r1", Owner: "octo", Name: "example", FullName: "octo/example",
		AccessState: store.RepositoryActive,
	}
	if _, err := pgStore.UpsertRepository(ctx, repo); err != nil {
		t.Fatalf("UpsertRepository: %v", err)
	}
	libRepo := &store.Repository{
		WorkspaceID: ws.ID, InstallationID: 4242,
		ProviderRepository: "r2", Owner: "octo", Name: "lib", FullName: "octo/lib",
		AccessState: store.RepositoryActive,
	}
	if _, err := pgStore.UpsertRepository(ctx, libRepo); err != nil {
		t.Fatalf("UpsertRepository: %v", err)
	}
	fetcher := &countingFetcher{body: []byte("content\n")}
	worker := &postgresWorker{
		store:    pgStore,
		forges:   map[string]forge.Forge{forge.GitHub: fetcher},
		provider: stubProvider{},
	}
	effPolicy := &policy.Policy{
		SchemaVersion: policy.SchemaVersion,
		Context: &policy.ContextPolicy{Repositories: []policy.RelatedRepository{
			{Repository: "octo/lib", Files: []string{"README.md"}},
		}},
	}

	cases := []struct {
		name       string
		inst       *store.Installation
		wantReason string
	}{
		{
			name: "missing permission",
			inst: &store.Installation{
				ID: 4242, AccessState: store.InstallationActive,
				Permissions: map[string]string{"metadata": "read", "pull_requests": "read"},
			},
			wantReason: "permission_missing",
		},
		{
			name: "inactive installation",
			inst: &store.Installation{
				ID: 4242, AccessState: store.InstallationSuspended,
				Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read"},
			},
			wantReason: "installation_not_active",
		},
		{
			name: "no permissions recorded",
			inst: &store.Installation{
				ID: 4242, AccessState: store.InstallationActive, Permissions: map[string]string{},
			},
			wantReason: "permission_missing",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := worker.fetchRelatedContext(ctx, repo, tc.inst, effPolicy)
			if fetcher.callCount() != 0 {
				t.Fatalf("fetch calls = %d, want 0", fetcher.callCount())
			}
			if len(result.records) != 1 || result.records[0].Status != review.RelatedFileSkipped || result.records[0].Reason != tc.wantReason {
				t.Fatalf("records = %+v, want one skipped/%s", result.records, tc.wantReason)
			}
			if len(result.reasons) == 0 {
				t.Fatalf("reasons empty, want a visible incomplete reason")
			}
			if len(result.items) != 0 {
				t.Fatalf("items = %+v, want none", result.items)
			}
		})
	}

	// Sanity: a healthy installation fetches through the same path.
	healthy := &store.Installation{
		ID: 4242, AccessState: store.InstallationActive,
		Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read"},
	}
	result := worker.fetchRelatedContext(ctx, repo, healthy, effPolicy)
	if fetcher.callCount() != 1 {
		t.Fatalf("fetch calls = %d, want 1", fetcher.callCount())
	}
	if len(result.items) != 1 || result.fetched != 1 || len(result.reasons) != 0 {
		t.Fatalf("result = %+v", result)
	}
	if len(result.records) != 1 || result.records[0].Status != review.RelatedFileFetched {
		t.Fatalf("records = %+v", result.records)
	}
}
