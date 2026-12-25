package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// fakeStore is an in-memory ReadStore for API handler tests.
type fakeStore struct {
	installations map[int64]*store.Installation
	repositories  map[string]*store.Repository
	snapshots     map[string]*store.Snapshot
	runs          map[string]*store.Run
	findings      map[string]*store.Finding
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		installations: map[int64]*store.Installation{},
		repositories:  map[string]*store.Repository{},
		snapshots:     map[string]*store.Snapshot{},
		runs:          map[string]*store.Run{},
		findings:      map[string]*store.Finding{},
	}
}

func (f *fakeStore) ListInstallations(ctx context.Context) ([]*store.Installation, error) {
	out := make([]*store.Installation, 0, len(f.installations))
	for _, in := range f.installations {
		out = append(out, in)
	}
	return out, nil
}

func (f *fakeStore) GetInstallation(ctx context.Context, id int64) (*store.Installation, error) {
	in, ok := f.installations[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return in, nil
}

func (f *fakeStore) ListRepositoriesByInstallation(ctx context.Context, installationID int64) ([]*store.Repository, error) {
	var out []*store.Repository
	for _, repo := range f.repositories {
		if repo.InstallationID == installationID {
			out = append(out, repo)
		}
	}
	return out, nil
}

func (f *fakeStore) ListRepositories(ctx context.Context, workspaceID store.ID) ([]*store.Repository, error) {
	var out []*store.Repository
	for _, repo := range f.repositories {
		if string(repo.WorkspaceID) == string(workspaceID) {
			out = append(out, repo)
		}
	}
	return out, nil
}

func (f *fakeStore) GetRepository(ctx context.Context, id store.ID) (*store.Repository, error) {
	repo, ok := f.repositories[string(id)]
	if !ok {
		return nil, store.ErrNotFound
	}
	return repo, nil
}

func (f *fakeStore) FindRepository(ctx context.Context, owner, name string) (*store.Repository, error) {
	for _, repo := range f.repositories {
		if repo.Owner == owner && repo.Name == name {
			return repo, nil
		}
	}
	return nil, store.ErrNotFound
}

func (f *fakeStore) GetRepositoryByProvider(ctx context.Context, installationID int64, providerRepository store.ID) (*store.Repository, error) {
	for _, repo := range f.repositories {
		if repo.InstallationID == installationID && repo.ProviderRepository == providerRepository {
			return repo, nil
		}
	}
	return nil, store.ErrNotFound
}

func (f *fakeStore) GetSnapshot(ctx context.Context, id store.ID) (*store.Snapshot, error) {
	snap, ok := f.snapshots[string(id)]
	if !ok {
		return nil, store.ErrNotFound
	}
	return snap, nil
}

func (f *fakeStore) ListSnapshots(ctx context.Context, repositoryID store.ID) ([]*store.Snapshot, error) {
	var out []*store.Snapshot
	for _, snap := range f.snapshots {
		if snap.RepositoryID == repositoryID {
			out = append(out, snap)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (f *fakeStore) GetRun(ctx context.Context, id store.ID) (*store.Run, error) {
	run, ok := f.runs[string(id)]
	if !ok {
		return nil, store.ErrNotFound
	}
	return run, nil
}

func (f *fakeStore) ListRunsBySnapshot(ctx context.Context, snapshotID store.ID) ([]*store.Run, error) {
	var out []*store.Run
	for _, run := range f.runs {
		if run.SnapshotID == snapshotID {
			out = append(out, run)
		}
	}
	return out, nil
}

func (f *fakeStore) GetFinding(ctx context.Context, id store.ID) (*store.Finding, error) {
	finding, ok := f.findings[string(id)]
	if !ok {
		return nil, store.ErrNotFound
	}
	return finding, nil
}

func (f *fakeStore) ListFindings(ctx context.Context, runID store.ID) ([]*store.Finding, error) {
	var out []*store.Finding
	for _, finding := range f.findings {
		if finding.RunID == runID {
			out = append(out, finding)
		}
	}
	return out, nil
}

func (f *fakeStore) ListPreMergeCheckIgnores(ctx context.Context, runID store.ID) ([]*store.PreMergeCheckIgnore, error) {
	return nil, nil
}

func (f *fakeStore) addInstallation(id int64, login, sel, access string) *store.Installation {
	in := &store.Installation{
		ID:                  id,
		AccountLogin:        login,
		AccountType:         "Organization",
		RepositorySelection: sel,
		Permissions:         map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read"},
		AccessState:         access,
		CreatedAt:           time.Now().UTC(),
	}
	f.installations[id] = in
	return in
}

func (f *fakeStore) addRepository(id, workspaceID, owner, name, sel, access string, installationID int64) *store.Repository {
	repo := &store.Repository{
		ID:                  store.ID(id),
		WorkspaceID:         store.ID(workspaceID),
		InstallationID:      installationID,
		ProviderRepository:  store.ID(fmt.Sprintf("prov-%s", id)),
		Owner:               owner,
		Name:                name,
		FullName:            owner + "/" + name,
		RepositorySelection: sel,
		AccessState:         access,
		CreatedAt:           time.Now().UTC(),
	}
	f.repositories[string(repo.ID)] = repo
	return repo
}

func (f *fakeStore) addSnapshot(id, repoID string, pr int64, complete bool, mode snapshot.Mode, base, head, digest string, created time.Time) *store.Snapshot {
	snap := &store.Snapshot{
		ID:                store.ID(id),
		RepositoryID:      store.ID(repoID),
		PullRequestNumber: pr,
		Mode:              mode,
		Base:              base,
		Head:              head,
		PatchDigest:       digest,
		Complete:          complete,
		CreatedAt:         created,
	}
	f.snapshots[id] = snap
	return snap
}

func (f *fakeStore) addRun(id, snapID, policy string, state review.State, verdict review.Verdict, coverage *review.Coverage, reasons []string, created, completed *time.Time) *store.Run {
	run := &store.Run{
		ID:                store.ID(id),
		SnapshotID:        store.ID(snapID),
		PolicyRevision:    policy,
		State:             state,
		Verdict:           verdict,
		IncompleteReasons: reasons,
		CreatedAt:         *created,
		CompletedAt:       completed,
		Coverage:          coverage,
	}
	f.runs[id] = run
	return run
}

func (f *fakeStore) addFinding(id, runID string, sev review.Severity, cat, msg string, suppressed bool, ev ...review.Evidence) *store.Finding {
	finding := &store.Finding{
		ID:         store.ID(id),
		RunID:      store.ID(runID),
		Severity:   sev,
		Category:   cat,
		Message:    msg,
		Suppressed: suppressed,
		Evidence:   ev,
		CreatedAt:  time.Now().UTC(),
	}
	f.findings[id] = finding
	return finding
}

func newTestServer(t *testing.T, st *fakeStore) *httptest.Server {
	t.Helper()
	srv := New(st)
	mux := http.NewServeMux()
	srv.Mux(mux)
	return httptest.NewServer(mux)
}

func get(t *testing.T, url string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp, body
}

func requireStatus(t *testing.T, resp *http.Response, want int) {
	t.Helper()
	if resp.StatusCode != want {
		t.Fatalf("status = %d, want %d, body = %s", resp.StatusCode, want, resp.Body)
	}
}

func TestHealth(t *testing.T) {
	st := newFakeStore()
	srv := newTestServer(t, st)
	defer srv.Close()
	resp, body := get(t, srv.URL+"/v1/health", nil)
	requireStatus(t, resp, 200)
	var h healthResponse
	if err := json.Unmarshal(body, &h); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if h.Status != "ok" {
		t.Fatalf("status = %q, want ok", h.Status)
	}
}

func TestListInstallations(t *testing.T) {
	st := newFakeStore()
	st.addInstallation(99, "octo-org", "selected", "active")
	st.addInstallation(100, "other-org", "all", "active")
	st.addRepository("r1", "w1", "octo", "example", "selected", "active", 99)
	st.addRepository("r2", "w2", "other", "repo", "selected", "active", 100)
	srv := newTestServer(t, st)
	defer srv.Close()

	// No workspace filter: all installations.
	resp, body := get(t, srv.URL+"/v1/installations", nil)
	requireStatus(t, resp, 200)
	var list InstallationList
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if list.Count != 2 {
		t.Fatalf("count = %d, want 2", list.Count)
	}

	// Workspace w1: only installation 99 (tracks r1 in w1).
	resp, body = get(t, srv.URL+"/v1/installations?workspace=w1", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if list.Count != 1 || list.Installations[0].ID != 99 {
		t.Fatalf("filtered count/id = %d/%d, want 1/99", list.Count, list.Installations[0].ID)
	}

	// Workspace w9: no installations.
	resp, body = get(t, srv.URL+"/v1/installations?workspace=w9", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if list.Count != 0 {
		t.Fatalf("count = %d, want 0", list.Count)
	}
}

func TestGetInstallation(t *testing.T) {
	st := newFakeStore()
	st.addInstallation(99, "octo-org", "selected", "active")
	st.addRepository("r1", "w1", "octo", "example", "selected", "active", 99)
	srv := newTestServer(t, st)
	defer srv.Close()

	resp, body := get(t, srv.URL+"/v1/installations/99", nil)
	requireStatus(t, resp, 200)
	var inst Installation
	if err := json.Unmarshal(body, &inst); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if inst.ID != 99 || inst.AccountLogin != "octo-org" {
		t.Fatalf("installation = %+v", inst)
	}
	if inst.Repositories == nil || inst.Repositories.Active != 1 {
		t.Fatalf("repository counts = %+v", inst.Repositories)
	}

	// Cross-workspace: 403.
	resp, _ = get(t, srv.URL+"/v1/installations/99?workspace=w9", nil)
	requireStatus(t, resp, 403)

	// Missing: 404.
	resp, _ = get(t, srv.URL+"/v1/installations/500", nil)
	requireStatus(t, resp, 404)
}

func TestListInstallationRepositories(t *testing.T) {
	st := newFakeStore()
	st.addInstallation(99, "octo-org", "selected", "active")
	st.addRepository("r1", "w1", "octo", "example", "selected", "active", 99)
	st.addRepository("r2", "w2", "octo", "other", "selected", "inactive", 99)
	srv := newTestServer(t, st)
	defer srv.Close()

	resp, body := get(t, srv.URL+"/v1/installations/99/repositories", nil)
	requireStatus(t, resp, 200)
	var page RepositoryPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if page.Count != 2 {
		t.Fatalf("count = %d, want 2", page.Count)
	}

	// Workspace filter: only w1.
	resp, body = get(t, srv.URL+"/v1/installations/99/repositories?workspace=w1", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if page.Count != 1 || page.Repositories[0].Name != "example" {
		t.Fatalf("filtered = %+v", page.Repositories)
	}

	// Access state filter: inactive only.
	resp, body = get(t, srv.URL+"/v1/installations/99/repositories?accessState=inactive", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if page.Count != 1 || page.Repositories[0].Name != "other" {
		t.Fatalf("inactive = %+v", page.Repositories)
	}

	// Missing installation: 404.
	resp, _ = get(t, srv.URL+"/v1/installations/500/repositories", nil)
	requireStatus(t, resp, 404)

	// Workspace w2 has one repo (r2) for this installation: 200.
	resp, body = get(t, srv.URL+"/v1/installations/99/repositories?workspace=w2", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if page.Count != 1 || page.Repositories[0].Name != "other" {
		t.Fatalf("w2 = %+v", page.Repositories)
	}

	// Workspace w9 has no repos for this installation: 403 (cross-workspace).
	resp, _ = get(t, srv.URL+"/v1/installations/99/repositories?workspace=w9", nil)
	requireStatus(t, resp, 403)
}

func TestGetRepository(t *testing.T) {
	st := newFakeStore()
	st.addRepository("r1", "w1", "octo", "example", "selected", "active", 99)
	srv := newTestServer(t, st)
	defer srv.Close()

	resp, body := get(t, srv.URL+"/v1/repos/octo/example", nil)
	requireStatus(t, resp, 200)
	var repo Repository
	if err := json.Unmarshal(body, &repo); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if repo.Owner != "octo" || repo.Name != "example" || repo.FullName != "octo/example" {
		t.Fatalf("repo = %+v", repo)
	}

	// Cross-workspace: 403.
	resp, _ = get(t, srv.URL+"/v1/repos/octo/example?workspace=w9", nil)
	requireStatus(t, resp, 403)

	// Missing: 404.
	resp, _ = get(t, srv.URL+"/v1/repos/nope/missing", nil)
	requireStatus(t, resp, 404)
}

func makeRevisionStore(t *testing.T) *fakeStore {
	st := newFakeStore()
	st.addRepository("r1", "w1", "octo", "example", "selected", "active", 99)
	now := time.Now().UTC()
	st.addSnapshot("s1", "r1", 42, true, "base", "base-sha", "head-sha", "sha256:abc", now)
	st.addRun("r1run", "s1", "policy-v1", review.StateCompleted, review.VerdictClean,
		&review.Coverage{FilesSeen: 2, FilesAnalyzed: 2}, nil, &now, &now)
	st.addSnapshot("s2", "r1", 42, false, "base", "base-sha", "head2-sha", "sha256:def", now.Add(-time.Hour))
	past := now.Add(-time.Hour)
	st.addRun("r2run", "s2", "policy-v1", review.StateSuperseded, review.VerdictUnknown,
		&review.Coverage{FilesSeen: 2, FilesAnalyzed: 1}, []string{"superseded by newer revision"}, &past, nil)
	return st
}

func TestListPullRevisions(t *testing.T) {
	st := makeRevisionStore(t)
	srv := newTestServer(t, st)
	defer srv.Close()

	resp, body := get(t, srv.URL+"/v1/repos/octo/example/pulls", nil)
	requireStatus(t, resp, 200)
	var page PullRequestRevisionPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if page.Count != 2 {
		t.Fatalf("count = %d, want 2", page.Count)
	}
	// Newest first: s1 (complete) then s2 (superseded).
	if page.Revisions[0].SnapshotID != "s1" || page.Revisions[1].SnapshotID != "s2" {
		t.Fatalf("order = %s/%s", page.Revisions[0].SnapshotID, page.Revisions[1].SnapshotID)
	}
	if page.Revisions[0].LatestRun == nil || page.Revisions[0].LatestRun.State != StateCompleted {
		t.Fatalf("newest latestRun state = %v", page.Revisions[0].LatestRun)
	}
	if page.Revisions[0].Coverage == nil || page.Revisions[0].Coverage.FilesSeen != 2 {
		t.Fatalf("coverage = %+v", page.Revisions[0].Coverage)
	}

	// State filter: completed only.
	resp, body = get(t, srv.URL+"/v1/repos/octo/example/pulls?state=completed", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if page.Count != 1 || page.Revisions[0].SnapshotID != "s1" {
		t.Fatalf("filtered count/id = %d/%s", page.Count, page.Revisions[0].SnapshotID)
	}

	// Complete filter: true only.
	resp, body = get(t, srv.URL+"/v1/repos/octo/example/pulls?complete=true", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if page.Count != 1 || page.Revisions[0].SnapshotID != "s1" {
		t.Fatalf("complete filtered count/id = %d/%s", page.Count, page.Revisions[0].SnapshotID)
	}

	// Complete filter: false only.
	resp, body = get(t, srv.URL+"/v1/repos/octo/example/pulls?complete=false", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if page.Count != 1 || page.Revisions[0].SnapshotID != "s2" {
		t.Fatalf("complete=false filtered count/id = %d/%v", page.Count, page.Revisions)
	}

	// Missing repository: 404.
	resp, _ = get(t, srv.URL+"/v1/repos/nope/missing/pulls", nil)
	requireStatus(t, resp, 404)
}

func TestGetPullRevision(t *testing.T) {
	st := makeRevisionStore(t)
	srv := newTestServer(t, st)
	defer srv.Close()

	resp, body := get(t, srv.URL+"/v1/repos/octo/example/pulls/42", nil)
	requireStatus(t, resp, 200)
	var rev PullRequestRevision
	if err := json.Unmarshal(body, &rev); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if rev.PullRequestNumber != 42 || rev.LatestRun == nil || rev.LatestRun.State != StateCompleted {
		t.Fatalf("revision = %+v", rev)
	}

	// Missing PR: 404.
	resp, _ = get(t, srv.URL+"/v1/repos/octo/example/pulls/99", nil)
	requireStatus(t, resp, 404)
}

func TestGetSnapshot(t *testing.T) {
	st := makeRevisionStore(t)
	srv := newTestServer(t, st)
	defer srv.Close()

	resp, body := get(t, srv.URL+"/v1/snapshots/s1", nil)
	requireStatus(t, resp, 200)
	var snap Snapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if snap.ID != "s1" || snap.PullRequestNumber != 42 || snap.LatestRun == nil || snap.LatestRun.State != StateCompleted {
		t.Fatalf("snapshot = %+v", snap)
	}

	// Cross-workspace: 403.
	resp, _ = get(t, srv.URL+"/v1/snapshots/s1?workspace=w9", nil)
	requireStatus(t, resp, 403)

	// Missing: 404.
	resp, _ = get(t, srv.URL+"/v1/snapshots/nope", nil)
	requireStatus(t, resp, 404)
}

func TestListRuns(t *testing.T) {
	st := makeRevisionStore(t)
	srv := newTestServer(t, st)
	defer srv.Close()

	resp, body := get(t, srv.URL+"/v1/snapshots/s1/runs", nil)
	requireStatus(t, resp, 200)
	var page RunPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if page.Count != 1 || page.Runs[0].ID != "r1run" {
		t.Fatalf("runs = %+v", page.Runs)
	}

	// Missing snapshot: 404.
	resp, _ = get(t, srv.URL+"/v1/snapshots/nope/runs", nil)
	requireStatus(t, resp, 404)
}

func TestGetRun(t *testing.T) {
	st := makeRevisionStore(t)
	srv := newTestServer(t, st)
	defer srv.Close()

	resp, body := get(t, srv.URL+"/v1/runs/r1run", nil)
	requireStatus(t, resp, 200)
	var run Run
	if err := json.Unmarshal(body, &run); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if run.ID != "r1run" || run.State != StateCompleted || run.Verdict != VerdictClean {
		t.Fatalf("run = %+v", run)
	}
	if run.FindingsCount != 0 || run.SuppressedCount != 0 {
		t.Fatalf("counts = %d/%d", run.FindingsCount, run.SuppressedCount)
	}
	if run.Coverage == nil || run.Coverage.FilesSeen != 2 {
		t.Fatalf("coverage = %+v", run.Coverage)
	}

	// Cross-workspace: 403.
	resp, _ = get(t, srv.URL+"/v1/runs/r1run?workspace=w9", nil)
	requireStatus(t, resp, 403)

	// Missing: 404.
	resp, _ = get(t, srv.URL+"/v1/runs/nope", nil)
	requireStatus(t, resp, 404)
}

func TestListFindings(t *testing.T) {
	st := makeRevisionStore(t)
	now := time.Now().UTC()
	st.addRun("r-findings", "s1", "policy-v1", review.StateCompleted, review.VerdictNeedsAttention,
		&review.Coverage{FilesSeen: 2, FilesAnalyzed: 2}, nil, &now, &now)
	ev := []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 3, EndLine: 3}}
	st.addFinding("f1", "r-findings", review.SeverityWarning, "correctness", "warning finding", false, ev...)
	st.addFinding("f2", "r-findings", review.SeverityError, "secret", "hardcoded credential", true, ev...)
	srv := newTestServer(t, st)
	defer srv.Close()

	resp, body := get(t, srv.URL+"/v1/runs/r-findings/findings", nil)
	requireStatus(t, resp, 200)
	var page FindingPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if page.Count != 1 || page.Findings[0].ID != "f1" {
		t.Fatalf("findings = %+v", page.Findings)
	}

	// Include suppressed.
	resp, body = get(t, srv.URL+"/v1/runs/r-findings/findings?suppressed=true", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(page.Suppressed) != 1 || page.Suppressed[0].Finding.ID != "f2" {
		t.Fatalf("suppressed = %+v", page.Suppressed)
	}

	// Severity filter: error only.
	resp, body = get(t, srv.URL+"/v1/runs/r-findings/findings?severity=error", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if page.Count != 0 || len(page.Findings) != 0 {
		t.Fatalf("error severity findings = %d, want 0", page.Count)
	}

	// Include suppressed.
	resp, body = get(t, srv.URL+"/v1/runs/r-findings/findings?suppressed=true", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(page.Suppressed) != 1 {
		t.Fatalf("suppressed count = %d, want 1", len(page.Suppressed))
	}

	// Missing run: 404.
	resp, _ = get(t, srv.URL+"/v1/runs/nope/findings", nil)
	requireStatus(t, resp, 404)
}

func TestGetFinding(t *testing.T) {
	st := makeRevisionStore(t)
	now := time.Now().UTC()
	st.addRun("r-find", "s1", "policy-v1", review.StateCompleted, review.VerdictNeedsAttention,
		&review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, &now, &now)
	ev := []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 3, EndLine: 3}}
	st.addFinding("f1", "r-find", review.SeverityWarning, "correctness", "warning finding", false, ev...)
	srv := newTestServer(t, st)
	defer srv.Close()

	resp, body := get(t, srv.URL+"/v1/findings/f1", nil)
	requireStatus(t, resp, 200)
	var finding Finding
	if err := json.Unmarshal(body, &finding); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if finding.ID != "f1" || finding.Severity != SeverityWarning || len(finding.Evidence) != 1 {
		t.Fatalf("finding = %+v", finding)
	}
	if finding.Evidence[0].Path != "a.go" || finding.Evidence[0].Side != SideNew || finding.Evidence[0].StartLine != 3 {
		t.Fatalf("evidence = %+v", finding.Evidence)
	}

	// Cross-workspace: 403.
	resp, _ = get(t, srv.URL+"/v1/findings/f1?workspace=w9", nil)
	requireStatus(t, resp, 403)

	// Missing: 404.
	resp, _ = get(t, srv.URL+"/v1/findings/nope", nil)
	requireStatus(t, resp, 404)
}

func TestAuthRequiredWhenTokenSet(t *testing.T) {
	st := newFakeStore()
	srv := New(st)
	srv.token = "secret-token"
	mux := http.NewServeMux()
	srv.Mux(mux)
	server := httptest.NewServer(mux)
	defer server.Close()

	// No token: 401.
	resp, _ := get(t, server.URL+"/v1/installations", nil)
	requireStatus(t, resp, 401)

	// Wrong token: 401.
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/v1/installations", nil)
	req.Header.Set("Authorization", "Bearer wrong")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	_ = resp.Body.Close()
	requireStatus(t, resp, 401)

	// Correct token: 200 (empty list).
	req, _ = http.NewRequest(http.MethodGet, server.URL+"/v1/installations", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	requireStatus(t, resp, 200)

	// Health never requires auth.
	resp, _ = get(t, server.URL+"/v1/health", nil)
	requireStatus(t, resp, 200)
}

// ensure error sentinel behavior used by handlers.
func TestPaginateCursors(t *testing.T) {
	now := time.Now()
	items := []*PullRequestRevision{
		{SnapshotID: "s1", CreatedAt: now},
		{SnapshotID: "s2", CreatedAt: now.Add(-time.Hour)},
		{SnapshotID: "s3", CreatedAt: now.Add(-2 * time.Hour)},
	}
	created := func(x *PullRequestRevision) time.Time { return x.CreatedAt }
	ext := apiPullRevisionID

	ids := func(page []*PullRequestRevision) []string {
		out := make([]string, len(page))
		for i, x := range page {
			out[i] = x.SnapshotID
		}
		return out
	}

	// First page: newest first, next cursor is the last returned item.
	page, next := paginate(items, ext, created, "", "", 2)
	if got := ids(page); len(got) != 2 || got[0] != "s1" || got[1] != "s2" {
		t.Fatalf("first page = %v, want [s1 s2]", got)
	}
	if next != "s2" {
		t.Fatalf("next cursor = %q, want s2", next)
	}

	// after s2 returns only s3 (strictly after the cursor).
	page, next = paginate(items, ext, created, "s2", "", 2)
	if got := ids(page); len(got) != 1 || got[0] != "s3" {
		t.Fatalf("after s2 = %v, want [s3]", got)
	}
	if next != "" {
		t.Fatalf("after s2 next = %q, want empty", next)
	}

	// before s2 returns s1 (newer than the cursor).
	page, _ = paginate(items, ext, created, "", "s2", 2)
	if got := ids(page); len(got) != 1 || got[0] != "s1" {
		t.Fatalf("before s2 = %v, want [s1]", got)
	}

	// Exact-size page (limit == remaining items) must have empty nextCursor.
	page, next = paginate(items, ext, created, "", "", 3)
	if got := ids(page); len(got) != 3 {
		t.Fatalf("exact page len = %d, want 3", len(got))
	}
	if next != "" {
		t.Fatalf("exact page next = %q, want empty", next)
	}

	// after the last item returns an empty, non-nil page with no cursor.
	page, next = paginate(items, ext, created, "s3", "", 2)
	if page == nil {
		t.Fatalf("after last page is nil, want empty slice")
	}
	if len(page) != 0 {
		t.Fatalf("after last page = %v, want empty", ids(page))
	}
	if next != "" {
		t.Fatalf("after last next = %q, want empty", next)
	}
}

func TestEmptyArraySerialization(t *testing.T) {
	st := newFakeStore()
	st.addRepository("r1", "w1", "octo", "example", "selected", "active", 99)
	now := time.Now()
	st.addSnapshot("s1", "r1", 1, true, snapshot.ModeBase, "b", "h", "sha256:x", now)
	st.addRun("r-empty", "s1", "policy-v1", review.StateCompleted, review.VerdictClean,
		&review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, &now, &now)
	srv := newTestServer(t, st)
	defer srv.Close()

	// A run with no findings must serialize findings as [] not null.
	resp, body := get(t, srv.URL+"/v1/runs/r-empty/findings", nil)
	requireStatus(t, resp, 200)
	if !json.Valid(body) {
		t.Fatalf("body not valid JSON: %s", body)
	}
	var page FindingPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if page.Count != 0 || len(page.Findings) != 0 {
		t.Fatalf("count/len = %d/%d, want 0/0", page.Count, len(page.Findings))
	}
	// The raw body must contain an empty array, not null.
	if !bytes.Contains(body, []byte(`"findings":[]`)) {
		t.Fatalf("findings should serialize as [] not null, body = %s", body)
	}
}

func TestRunIncludesPolicySourceAndUsage(t *testing.T) {
	st := makeRevisionStore(t)
	now := time.Now().UTC()
	run := st.addRun("r1meta", "s1", "local-review-v1+policy_deadbeef", review.StateCompleted, review.VerdictClean, &review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, &now, &now)
	run.PolicySource = "/repo/.diffotter.json"
	run.Usage = &store.RunUsage{
		Provider:          "openai-compatible:test-model:01234567",
		Basis:             "provider",
		UsageKnown:        false,
		UnknownReason:     "provider usage not reported by the current adapter",
		CostKnown:         false,
		UnknownCostReason: "provider usage not reported by the current adapter",
	}
	srv := newTestServer(t, st)
	defer srv.Close()

	resp, body := get(t, srv.URL+"/v1/runs/r1meta", nil)
	requireStatus(t, resp, 200)
	var out Run
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out.PolicySource != "/repo/.diffotter.json" {
		t.Fatalf("policySource = %q, want the run policy source", out.PolicySource)
	}
	if out.Usage == nil || out.Usage.Basis != "provider" || out.Usage.UsageKnown || out.Usage.CostKnown || out.Usage.UnknownReason == "" {
		t.Fatalf("usage = %+v, want explicitly unknown provider usage", out.Usage)
	}
}

type wsFakeStore struct {
	*fakeStore
	workspaces []*store.Workspace
}

func (w *wsFakeStore) ListWorkspaces(ctx context.Context) ([]*store.Workspace, error) {
	return w.workspaces, nil
}

func TestResolveWorkspaceNameToID(t *testing.T) {
	base := newFakeStore()
	base.addInstallation(77, "smoke-org", "selected", "active")
	base.addRepository("r_gen", "ws_generated_1", "smoke-org", "api", "selected", "active", 77)
	st := &wsFakeStore{
		fakeStore: base,
		workspaces: []*store.Workspace{
			{ID: "ws_generated_1", Name: "shadow"},
		},
	}
	srv := New(st)
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Querying by workspace name resolves to the generated ID.
	resp, body := get(t, ts.URL+"/v1/installations?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var insts InstallationList
	if err := json.Unmarshal(body, &insts); err != nil {
		t.Fatalf("unmarshal installations: %v", err)
	}
	if insts.Count != 1 || insts.Installations[0].AccountLogin != "smoke-org" {
		t.Fatalf("installations = %+v, want smoke-org", insts)
	}

	resp, body = get(t, ts.URL+"/v1/repos?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var repos RepositoryPage
	if err := json.Unmarshal(body, &repos); err != nil {
		t.Fatalf("unmarshal repos: %v", err)
	}
	if repos.Count != 1 || repos.Repositories[0].FullName != "smoke-org/api" {
		t.Fatalf("repos = %+v, want smoke-org/api", repos)
	}

	resp, body = get(t, ts.URL+"/v1/workspace/digest?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var digest WorkspaceDigest
	if err := json.Unmarshal(body, &digest); err != nil {
		t.Fatalf("unmarshal digest: %v", err)
	}
	if digest.Workspace != "shadow" || digest.TotalRepositories != 1 {
		t.Fatalf("digest = %+v, want workspace=shadow totalRepositories=1", digest)
	}

	// Unknown workspace still fails closed.
	resp, body = get(t, ts.URL+"/v1/repos?workspace=other-ws", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &repos); err != nil {
		t.Fatalf("unmarshal other repos: %v", err)
	}
	if repos.Count != 0 {
		t.Fatalf("other-ws repos count = %d, want 0", repos.Count)
	}

	resp, _ = get(t, ts.URL+"/v1/repos/smoke-org/api?workspace=other-ws", nil)
	requireStatus(t, resp, 403)
}
