package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecurityPostureWorkspaceEndpoint(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Workspace endpoint returns 200 with the posture schema.
	resp, body := get(t, ts.URL+"/v1/workspace/security-posture?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var posture SecurityPostureResponse
	if err := json.Unmarshal(body, &posture); err != nil {
		t.Fatalf("unmarshal posture: %v", err)
	}
	if posture.Workspace != "shadow" {
		t.Fatalf("workspace = %q, want shadow", posture.Workspace)
	}
	// Demo data should have some runs.
	if posture.RunsTotal == 0 {
		t.Fatal("expected demo store to have runs")
	}
	// Coverage state must be one of the known values.
	switch posture.CoverageState {
	case "complete", "partial", "none":
	default:
		t.Fatalf("coverageState = %q, want complete|partial|none", posture.CoverageState)
	}
	// SBOM status must be one of the known values.
	switch posture.SbomStatus {
	case "available", "not_configured", "unavailable":
	default:
		t.Fatalf("sbomStatus = %q, want available|not_configured|unavailable", posture.SbomStatus)
	}
	// Top lists are bounded.
	if len(posture.TopRules) > 10 {
		t.Fatalf("topRules len = %d, want <= 10", len(posture.TopRules))
	}
	if len(posture.TopFiles) > 10 {
		t.Fatalf("topFiles len = %d, want <= 10", len(posture.TopFiles))
	}

	// No per-person fields in the JSON response.
	bodyStr := string(body)
	for _, forbidden := range []string{"author", "email", "developer", "dispositionBy", "reviewedBy", "proposedBy"} {
		if strings.Contains(strings.ToLower(bodyStr), `"`+forbidden+`"`) {
			t.Fatalf("response contains forbidden per-person field %q", forbidden)
		}
	}
}

func TestSecurityPostureInvalidRange(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Reversed range -> 400.
	resp, _ := get(t, ts.URL+"/v1/workspace/security-posture?workspace=shadow&from=2026-12-02&to=2026-12-01", nil)
	requireStatus(t, resp, 400)

	// Malformed from -> 400.
	resp, _ = get(t, ts.URL+"/v1/workspace/security-posture?workspace=shadow&from=not-a-date", nil)
	requireStatus(t, resp, 400)

	// Span > 3660 days -> 400.
	resp, _ = get(t, ts.URL+"/v1/workspace/security-posture?workspace=shadow&from=2000-01-01&to=2026-12-25", nil)
	requireStatus(t, resp, 400)
}

func TestSecurityPostureEmptyRange(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Future range -> empty state, not healthy.
	resp, body := get(t, ts.URL+"/v1/workspace/security-posture?workspace=shadow&from=2030-01-01&to=2030-01-02", nil)
	requireStatus(t, resp, 200)
	var posture SecurityPostureResponse
	if err := json.Unmarshal(body, &posture); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !posture.IsEmpty {
		t.Fatal("expected IsEmpty=true for future range")
	}
	if posture.CoverageState != "none" {
		t.Fatalf("coverageState = %q, want none", posture.CoverageState)
	}
	if posture.RunsTotal != 0 || posture.SnapshotsTotal != 0 {
		t.Fatalf("runs=%d snaps=%d, want 0/0", posture.RunsTotal, posture.SnapshotsTotal)
	}
	// From/To are echoed.
	if posture.From == "" || posture.To == "" {
		t.Fatal("expected from/to to be echoed")
	}
}

func TestSecurityPostureRepositoryFilter(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// First get the workspace-wide posture.
	resp, body := get(t, ts.URL+"/v1/workspace/security-posture?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var all SecurityPostureResponse
	if err := json.Unmarshal(body, &all); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// List repositories to find one to filter by.
	resp, body = get(t, ts.URL+"/v1/repos?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var repoPage RepositoryPage
	if err := json.Unmarshal(body, &repoPage); err != nil {
		t.Fatalf("unmarshal repos: %v", err)
	}
	if len(repoPage.Repositories) == 0 {
		t.Fatal("expected demo store to have repositories")
	}
	repo := repoPage.Repositories[0]

	// Filter by repository.
	resp, body = get(t, ts.URL+"/v1/workspace/security-posture?workspace=shadow&repository="+repo.FullName, nil)
	requireStatus(t, resp, 200)
	var filtered SecurityPostureResponse
	if err := json.Unmarshal(body, &filtered); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if filtered.Repository != repo.FullName {
		t.Fatalf("repository = %q, want %q", filtered.Repository, repo.FullName)
	}
	if filtered.TotalRepositories != 1 {
		t.Fatalf("totalRepositories = %d, want 1", filtered.TotalRepositories)
	}

	// Invalid repository format -> 400.
	resp, _ = get(t, ts.URL+"/v1/workspace/security-posture?workspace=shadow&repository=no-slash", nil)
	requireStatus(t, resp, 400)

	// Unknown repository -> 404.
	resp, _ = get(t, ts.URL+"/v1/workspace/security-posture?workspace=shadow&repository=unknown/repo", nil)
	requireStatus(t, resp, 404)
}

func TestSecurityPostureRepoEndpoint(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// List repositories to find one.
	resp, body := get(t, ts.URL+"/v1/repos?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var repoPage RepositoryPage
	if err := json.Unmarshal(body, &repoPage); err != nil {
		t.Fatalf("unmarshal repos: %v", err)
	}
	if len(repoPage.Repositories) == 0 {
		t.Fatal("expected demo store to have repositories")
	}
	repo := repoPage.Repositories[0]
	parts := strings.SplitN(repo.FullName, "/", 2)
	if len(parts) != 2 {
		t.Fatalf("unexpected repo fullName %q", repo.FullName)
	}

	// Repo-scoped endpoint returns 200.
	resp, body = get(t, ts.URL+"/v1/repos/"+parts[0]+"/"+parts[1]+"/security-posture?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var posture SecurityPostureResponse
	if err := json.Unmarshal(body, &posture); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if posture.Repository != repo.FullName {
		t.Fatalf("repository = %q, want %q", posture.Repository, repo.FullName)
	}
	if posture.TotalRepositories != 1 {
		t.Fatalf("totalRepositories = %d, want 1", posture.TotalRepositories)
	}

	// Unknown repo -> 404.
	resp, _ = get(t, ts.URL+"/v1/repos/unknown/repo/security-posture?workspace=shadow", nil)
	requireStatus(t, resp, 404)

	// Invalid range on repo endpoint -> 400.
	resp, _ = get(t, ts.URL+"/v1/repos/"+parts[0]+"/"+parts[1]+"/security-posture?workspace=shadow&from=2026-12-02&to=2026-12-01", nil)
	requireStatus(t, resp, 400)
}

func TestSecurityPostureWorkspaceRepoFilterEqualsRepoEndpoint(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// List repositories.
	resp, body := get(t, ts.URL+"/v1/repos?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var repoPage RepositoryPage
	if err := json.Unmarshal(body, &repoPage); err != nil {
		t.Fatalf("unmarshal repos: %v", err)
	}
	if len(repoPage.Repositories) == 0 {
		t.Fatal("expected demo store to have repositories")
	}
	repo := repoPage.Repositories[0]
	parts := strings.SplitN(repo.FullName, "/", 2)

	// Workspace endpoint with repository filter.
	resp, body = get(t, ts.URL+"/v1/workspace/security-posture?workspace=shadow&repository="+repo.FullName, nil)
	requireStatus(t, resp, 200)
	var viaFilter SecurityPostureResponse
	if err := json.Unmarshal(body, &viaFilter); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// Repo-scoped endpoint.
	resp, body = get(t, ts.URL+"/v1/repos/"+parts[0]+"/"+parts[1]+"/security-posture?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var viaRepo SecurityPostureResponse
	if err := json.Unmarshal(body, &viaRepo); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// Both should return the same posture data (ignoring GeneratedAt and Workspace label).
	if viaFilter.SeverityError != viaRepo.SeverityError ||
		viaFilter.SeverityWarning != viaRepo.SeverityWarning ||
		viaFilter.SeverityInfo != viaRepo.SeverityInfo ||
		viaFilter.RunsTotal != viaRepo.RunsTotal ||
		viaFilter.SnapshotsTotal != viaRepo.SnapshotsTotal ||
		viaFilter.SnapshotsScanned != viaRepo.SnapshotsScanned ||
		viaFilter.SnapshotsUnscanned != viaRepo.SnapshotsUnscanned ||
		viaFilter.CoverageState != viaRepo.CoverageState ||
		viaFilter.SbomStatus != viaRepo.SbomStatus ||
		viaFilter.IsEmpty != viaRepo.IsEmpty {
		t.Fatalf("filter vs repo endpoint mismatch:\nfilter: %+v\nrepo:   %+v", viaFilter, viaRepo)
	}
}
