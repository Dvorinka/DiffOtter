package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func teamTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func TestRoutePolicyTableCapabilities(t *testing.T) {
	s := &Server{}
	routes := s.routeTable()
	expected := map[string]capability{
		"GET /v1/health":                                        capabilityPublic,
		"GET /v1/readyz":                                        capabilityPublic,
		"GET /v1/meta":                                          capabilityPublic,
		"GET /v1/auth/oidc/login":                               capabilityPublic,
		"GET /v1/auth/oidc/callback":                            capabilityPublic,
		"POST /v1/auth/oidc/logout":                             capabilityPublic,
		"GET /scim/v2/ServiceProviderConfig":                    capabilitySCIM,
		"GET /scim/v2/Schemas":                                  capabilitySCIM,
		"GET /scim/v2/ResourceTypes":                            capabilitySCIM,
		"GET /scim/v2/Users":                                    capabilitySCIM,
		"POST /scim/v2/Users":                                   capabilitySCIM,
		"GET /scim/v2/Users/{userId}":                           capabilitySCIM,
		"PUT /scim/v2/Users/{userId}":                           capabilitySCIM,
		"PATCH /scim/v2/Users/{userId}":                         capabilitySCIM,
		"DELETE /scim/v2/Users/{userId}":                        capabilitySCIM,
		"GET /scim/v2/Groups":                                   capabilitySCIM,
		"POST /scim/v2/Groups":                                  capabilitySCIM,
		"GET /scim/v2/Groups/{groupId}":                         capabilitySCIM,
		"PUT /scim/v2/Groups/{groupId}":                         capabilitySCIM,
		"PATCH /scim/v2/Groups/{groupId}":                       capabilitySCIM,
		"DELETE /scim/v2/Groups/{groupId}":                      capabilitySCIM,
		"GET /v1/me":                                            capabilityRead,
		"GET /v1/boot":                                          capabilityRead,
		"GET /v1/overview":                                      capabilityRead,
		"GET /v1/system/sovereignty":                            capabilityRead,
		"GET /v1/settings/schema":                               capabilityRead,
		"GET /v1/settings/runtime":                              capabilityOperate,
		"PATCH /v1/settings/runtime":                            capabilityOperate,
		"DELETE /v1/settings/runtime/{key}":                     capabilityOperate,
		"POST /v1/settings/runtime/sync":                        capabilityOperate,
		"GET /v1/settings/runtime/diff":                         capabilityOperate,
		"GET /v1/providers":                                     capabilityRead,
		"POST /v1/providers":                                    capabilityOperate,
		"DELETE /v1/providers/{providerId}":                     capabilityOperate,
		"PUT /v1/providers/order":                               capabilityOperate,
		"POST /v1/providers/detect":                             capabilityOperate,
		"GET /v1/providers/presets":                             capabilityRead,
		"POST /v1/providers/test":                               capabilityOperate,
		"GET /v1/providers/local-detect":                        capabilityOperate,
		"GET /v1/providers/{providerId}/models":                 capabilityRead,
		"PUT /v1/providers/{providerId}/models/{modelId}/price": capabilityOperate,
		"GET /v1/providers/routing":                             capabilityRead,
		"PUT /v1/providers/routing":                             capabilityOperate,
		"GET /v1/usage/summary":                                 capabilityRead,
		"GET /v1/budgets":                                       capabilityRead,
		"PUT /v1/budgets":                                       capabilityOperate,
		"GET /v1/rules":                                         capabilityRead,
		"POST /v1/rules":                                        capabilityOperate,
		"PATCH /v1/rules/{ruleId}":                              capabilityOperate,
		"DELETE /v1/rules/{ruleId}":                             capabilityOperate,
		"POST /v1/rules/import-guidelines":                      capabilityOperate,
		"POST /v1/rules/learn-from-reviews":                     capabilityOperate,
		"POST /v1/repos/{owner}/{repo}/dismiss-notice":          capabilityOperate,
		"GET /v1/events/stream":                                 capabilityRead,
		"GET /v1/repos":                                         capabilityRead,
		"GET /v1/repos/{owner}/{repo}":                          capabilityRead,
		"GET /v1/repos/{owner}/{repo}/security-posture":         capabilityRead,
		"GET /v1/repos/{owner}/{repo}/pulls":                    capabilityRead,
		"GET /v1/repos/{owner}/{repo}/pulls/{pullNumber}":       capabilityRead,
		"GET /v1/snapshots/{snapshotId}":                        capabilityRead,
		"GET /v1/snapshots/{snapshotId}/diff":                   capabilityRead,
		"GET /v1/snapshots/{snapshotId}/summary":                capabilityRead,
		"GET /v1/snapshots/{snapshotId}/since-last-look":        capabilityRead,
		"GET /v1/snapshots/{snapshotId}/runs":                   capabilityRead,
		"GET /v1/snapshots/{snapshotId}/file-reviews":           capabilityRead,
		"GET /v1/snapshots/{snapshotId}/notes":                  capabilityRead,
		"GET /v1/runs/{runId}":                                  capabilityRead,
		"POST /v1/runs/{runId}/ask":                             capabilityRead,
		"GET /v1/runs/{runId}/findings":                         capabilityRead,
		"GET /v1/runs/{runId}/export":                           capabilityRead,
		"GET /v1/runs/{runId}/publish-intents":                  capabilityRead,
		"GET /v1/findings/{findingId}":                          capabilityRead,
		"GET /v1/findings/{findingId}/audits":                   capabilityRead,
		"GET /v1/policy/analyzers":                              capabilityRead,
		"POST /v1/policy/validate":                              capabilityRead,
		"POST /v1/policy/explain":                               capabilityRead,
		"GET /v1/policy/suggestions":                            capabilityRead,
		"POST /v1/policy/suggestions/apply":                     capabilityOperate,
		"GET /v1/policy/learnings":                              capabilityRead,
		"GET /v1/workspace/digest":                              capabilityRead,
		"GET /v1/workspace/cockpit":                             capabilityRead,
		"GET /v1/workspace/completion-health":                   capabilityRead,
		"GET /v1/workspace/security-posture":                    capabilityRead,
		"GET /v1/workspace/queue":                               capabilityRead,
		"GET /v1/workspace/queue/views":                         capabilityRead,
		"POST /v1/workspace/queue/views":                        capabilityReview,
		"DELETE /v1/workspace/queue/views/{viewId}":             capabilityReview,
		"GET /v1/workspace/usage":                               capabilityRead,
		"GET /v1/workspace/retention":                           capabilityOperate,
		"PUT /v1/workspace/retention":                           capabilityOperate,
		"GET /v1/settings/studio":                               capabilityRead,
		"PUT /v1/settings/studio":                               capabilityOperate,
		"DELETE /v1/settings/studio":                            capabilityOperate,
		"POST /v1/settings/studio/preview":                      capabilityRead,
		"GET /v1/settings/looks":                                capabilityRead,
		"POST /v1/settings/looks":                               capabilityOperate,
		"DELETE /v1/settings/looks/{lookId}":                    capabilityOperate,
		"POST /v1/pilot/compare":                                capabilityRead,
		"POST /v1/snapshots/{snapshotId}/runs":                  capabilityReview,
		"PUT /v1/snapshots/{snapshotId}/file-reviews":           capabilityReview,
		"POST /v1/snapshots/{snapshotId}/notes":                 capabilityReview,
		"PATCH /v1/notes/{noteId}":                              capabilityReview,
		"PATCH /v1/findings/{findingId}":                        capabilityReview,
		"POST /v1/policy/learnings":                             capabilityReview,
		"POST /v1/runs/{runId}/publish-preview":                 capabilityReview,
		"POST /v1/review/patch":                                 capabilityReview,
		"POST /v1/reviews":                                      capabilityReview,
		"POST /v1/mcp":                                          capabilityRead,
		"GET /v1/metrics":                                       capabilityOperate,
		"GET /v1/installations":                                 capabilityOperate,
		"GET /v1/installations/{installationId}":                capabilityOperate,
		"GET /v1/installations/{installationId}/repositories":   capabilityOperate,
		"GET /v1/deliveries":                                    capabilityOperate,
		"PATCH /v1/repos/{owner}/{repo}":                        capabilityOperate,
		"GET /v1/repos/{owner}/{repo}/export":                   capabilityOperate,
		"DELETE /v1/repos/{owner}/{repo}/data":                  capabilityOperate,
		"PATCH /v1/policy/learnings/{ruleId}":                   capabilityOperate,
		"POST /v1/runs/{runId}/publish":                         capabilityOperate,
		"POST /v1/runs/{runId}/checks/rerun":                    capabilityOperate,
		"POST /v1/runs/{runId}/checks/{checkId}/ignore":         capabilityOperate,
		"POST /v1/local/refresh":                                capabilityOperate,
		"POST /v1/admin/retention/prune":                        capabilityOperate,
		"GET /v1/connect/agents":                                capabilityOperate,
		"POST /v1/connect/agents":                               capabilityOperate,
		"DELETE /v1/connect/agents/{agentId}":                   capabilityOperate,
		"GET /v1/audit-events":                                  capabilityOperate,
		"GET /v1/audit-events/export":                           capabilityOperate,
		"GET /v1/setup":                                         capabilityOperate,
		"POST /v1/setup":                                        capabilityOperate,
		"POST /v1/setup/verify":                                 capabilityOperate,
	}
	seen := map[string]bool{}
	for _, route := range routes {
		if route.handler == nil {
			t.Fatalf("route %q has no handler", route.pattern)
		}
		if seen[route.pattern] {
			t.Fatalf("duplicate route pattern %q", route.pattern)
		}
		seen[route.pattern] = true
		want, ok := expected[route.pattern]
		if !ok {
			t.Fatalf("unclassified route %q", route.pattern)
		}
		if route.capability != want {
			t.Fatalf("route %q capability = %q, want %q", route.pattern, route.capability, want)
		}
		if route.capability == "" && route.pattern != "GET /v1/health" && route.pattern != "GET /v1/readyz" && route.pattern != "GET /v1/meta" &&
			route.pattern != "GET /v1/auth/oidc/login" && route.pattern != "GET /v1/auth/oidc/callback" && route.pattern != "POST /v1/auth/oidc/logout" {
			t.Fatalf("non-public route %q has no capability", route.pattern)
		}
	}
	for pattern := range expected {
		if !seen[pattern] {
			t.Fatalf("expected route %q is missing from table", pattern)
		}
	}
	if len(routes) != len(expected) {
		t.Fatalf("route count = %d, want %d", len(routes), len(expected))
	}

	// Every non-public route rejects a missing token before the handler runs.
	srv := New(NewMemStore(), WithAPIToken("secret-token"))
	mux := http.NewServeMux()
	srv.Mux(mux)
	for _, route := range routes {
		if route.capability == capabilityPublic {
			continue
		}
		method, pattern, _ := strings.Cut(route.pattern, " ")
		path := strings.NewReplacer(
			"{owner}", "octo", "{repo}", "example", "{pullNumber}", "1",
			"{snapshotId}", "s1", "{runId}", "r1", "{findingId}", "f1",
			"{installationId}", "1", "{noteId}", "n1", "{ruleId}", "lr1", "{agentId}", "p1",
		).Replace(pattern)
		req := httptest.NewRequest(method, path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("no-token %s returned %d, want 401", route.pattern, rec.Code)
		}
	}
}

type teamFixture struct {
	ms      *MemStore
	srv     *Server
	mux     *http.ServeMux
	opToken string
	// principals by name and their raw tokens
	tokens map[string]string
	ids    map[string]store.ID
}

func newTeamFixture(t *testing.T) *teamFixture {
	t.Helper()
	ms := NewMemStore()
	now := time.Now().UTC()
	for _, ws := range []string{"ws1", "ws2"} {
		ms.workspaces[store.ID(ws)] = &store.Workspace{ID: store.ID(ws), Name: ws, CreatedAt: now}
	}
	ms.repositories["r1"] = &store.Repository{ID: "r1", WorkspaceID: "ws1", InstallationID: 1, ProviderRepository: "101", Owner: "octo", Name: "one", FullName: "octo/one", AccessState: store.RepositoryActive, CreatedAt: now}
	ms.repositories["r2"] = &store.Repository{ID: "r2", WorkspaceID: "ws1", InstallationID: 1, ProviderRepository: "102", Owner: "octo", Name: "two", FullName: "octo/two", AccessState: store.RepositoryActive, CreatedAt: now}
	ms.repositories["r3"] = &store.Repository{ID: "r3", WorkspaceID: "ws2", InstallationID: 2, ProviderRepository: "201", Owner: "octo", Name: "three", FullName: "octo/three", AccessState: store.RepositoryActive, CreatedAt: now}
	for i, repoID := range []store.ID{"r1", "r2", "r3"} {
		snapID := store.ID(fmt.Sprintf("s%d", i+1))
		ms.snapshots[snapID] = &store.Snapshot{
			ID: snapID, RepositoryID: repoID, PullRequestNumber: int64(i + 1),
			Mode: snapshot.ModeBase, Base: "base", Head: "head", PatchDigest: "sha256:test",
			Patch:    []byte("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n one\n+two\n"),
			Complete: true, CreatedAt: now,
		}
		runID := store.ID(fmt.Sprintf("run%d", i+1))
		ms.runs[runID] = &store.Run{
			ID: runID, SnapshotID: snapID, PolicyRevision: "local-review-v1", PolicySource: "built-in",
			State: review.StateCompleted, Verdict: review.VerdictNeedsAttention, CreatedAt: now, CompletedAt: &now,
		}
		findingID := store.ID(fmt.Sprintf("f%d", i+1))
		ms.findings[findingID] = &store.Finding{
			ID: findingID, RunID: runID, Severity: review.SeverityWarning, Category: "correctness",
			Message: "handle error", Disposition: store.DispositionOpen, Version: 1, CreatedAt: now,
			Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 2, EndLine: 2}},
		}
	}
	ms.installations[1] = &store.Installation{ID: 1, AccountLogin: "octo", AccountType: "Organization", RepositorySelection: "selected", AccessState: store.InstallationActive, Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "write", "checks": "write"}}
	ms.installations[2] = &store.Installation{ID: 2, AccountLogin: "octo", AccountType: "Organization", RepositorySelection: "selected", AccessState: store.InstallationActive, Permissions: map[string]string{"metadata": "read", "contents": "read", "pull_requests": "write", "checks": "write"}}
	ms.learnedRules["lr1"] = &store.LearnedRule{ID: "lr1", WorkspaceID: "ws1", Category: "style", Reason: "workspace rule", Status: store.LearnedRuleProposed, ProposedBy: "old", CreatedAt: now, UpdatedAt: now}

	f := &teamFixture{ms: ms, opToken: "operator-token", tokens: map[string]string{}, ids: map[string]store.ID{}}
	principals := []struct {
		name, token, capability, workspace, repo string
	}{
		{"alice", "dot_alice_secret", "read", "ws1", "r1"},
		{"bob", "dot_bob_secret", "review", "ws1", ""},
		{"carol", "dot_carol_secret", "operate", "ws1", "r2"},
		{"dave", "dot_dave_secret", "read", "ws2", ""},
		{"erin", "dot_erin_secret", "operate", "ws1", ""},
	}
	for _, p := range principals {
		principal := &store.Principal{Name: p.name, TokenHash: teamTokenHash(p.token)}
		if err := ms.CreatePrincipal(context.Background(), principal); err != nil {
			t.Fatalf("CreatePrincipal %s: %v", p.name, err)
		}
		f.ids[p.name] = principal.ID
		f.tokens[p.name] = p.token
		if _, err := ms.CreateMembership(context.Background(), &store.Membership{
			PrincipalID: principal.ID, WorkspaceID: store.ID(p.workspace),
			RepositoryID: store.ID(p.repo), Capability: p.capability,
		}); err != nil {
			t.Fatalf("CreateMembership %s: %v", p.name, err)
		}
	}
	f.srv = New(ms, WithAPIToken(f.opToken), WithTeamMode(true), WithMeta(ServerMeta{Workspace: "ws1"}))
	f.mux = http.NewServeMux()
	f.srv.Mux(f.mux)
	return f
}

func (f *teamFixture) do(t *testing.T, method, path, token string, body any) (*httptest.ResponseRecorder, []byte) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	return rec, rec.Body.Bytes()
}

func TestTeamModeScopesCapabilitiesAndRevocation(t *testing.T) {
	f := newTeamFixture(t)
	op := f.opToken

	// Operator remains full access.
	rec, body := f.do(t, http.MethodGet, "/v1/me", op, nil)
	if rec.Code != 200 || !strings.Contains(string(body), `"name":"operator"`) || !strings.Contains(string(body), `"operator":true`) {
		t.Fatalf("operator /v1/me = %d %s", rec.Code, body)
	}
	rec, body = f.do(t, http.MethodGet, "/v1/repos?workspace=ws1", op, nil)
	if rec.Code != 200 || !strings.Contains(string(body), `"count":2`) {
		t.Fatalf("operator ws1 repos = %d %s", rec.Code, body)
	}
	rec, body = f.do(t, http.MethodGet, "/v1/repos?workspace=ws2", op, nil)
	if rec.Code != 200 || !strings.Contains(string(body), `"count":1`) {
		t.Fatalf("operator ws2 repos = %d %s", rec.Code, body)
	}

	// Read-only repo principal.
	read := f.tokens["alice"]
	rec, body = f.do(t, http.MethodGet, "/v1/me", read, nil)
	if rec.Code != 200 || !strings.Contains(string(body), `"name":"alice"`) || !strings.Contains(string(body), `"capability":"read"`) {
		t.Fatalf("alice /v1/me = %d %s", rec.Code, body)
	}
	rec, body = f.do(t, http.MethodGet, "/v1/repos", read, nil)
	if rec.Code != 200 {
		t.Fatalf("alice repos = %d %s", rec.Code, body)
	}
	var repoPage RepositoryPage
	if err := json.Unmarshal(body, &repoPage); err != nil || len(repoPage.Repositories) != 1 || repoPage.Repositories[0].ID != "r1" {
		t.Fatalf("alice visible repos = %+v err=%v, want r1 only", repoPage.Repositories, err)
	}
	for path, want := range map[string]int{
		"/v1/repos/octo/one":                 200,
		"/v1/repos/octo/two":                 404,
		"/v1/repos/octo/three":               404,
		"/v1/snapshots/s1":                   200,
		"/v1/snapshots/s2":                   404,
		"/v1/workspace/digest?workspace=ws1": 403,
		"/v1/policy/learnings?workspace=ws1": 403,
		"/v1/installations":                  403,
	} {
		rec, body := f.do(t, http.MethodGet, path, read, nil)
		if rec.Code != want {
			t.Fatalf("alice GET %s = %d (%s), want %d", path, rec.Code, body, want)
		}
	}
	if rec, _ := f.do(t, http.MethodPost, "/v1/snapshots/s1/runs", read, nil); rec.Code != 403 {
		t.Fatalf("alice create run = %d, want 403 route capability", rec.Code)
	}
	if rec, _ := f.do(t, http.MethodPatch, "/v1/repos/octo/one", read, map[string]any{"publishEnabled": true}); rec.Code != 403 {
		t.Fatalf("alice patch repo = %d, want 403", rec.Code)
	}

	// Review principal gets workspace-wide ws1 review (including read) and review mutations.
	reviewTok := f.tokens["bob"]
	rec, body = f.do(t, http.MethodGet, "/v1/me", reviewTok, nil)
	if rec.Code != 200 || !strings.Contains(string(body), `"capability":"review"`) {
		t.Fatalf("bob /v1/me = %d %s", rec.Code, body)
	}
	rec, body = f.do(t, http.MethodGet, "/v1/repos?workspace=ws1", reviewTok, nil)
	if rec.Code != 200 || !strings.Contains(string(body), `"count":2`) {
		t.Fatalf("bob repos = %d %s", rec.Code, body)
	}
	if rec, body := f.do(t, http.MethodGet, "/v1/workspace/digest?workspace=ws1", reviewTok, nil); rec.Code != 200 {
		t.Fatalf("bob digest = %d %s", rec.Code, body)
	}
	if rec, body := f.do(t, http.MethodGet, "/v1/policy/learnings?workspace=ws1", reviewTok, nil); rec.Code != 200 {
		t.Fatalf("bob learnings = %d %s", rec.Code, body)
	}
	if rec, _ := f.do(t, http.MethodGet, "/v1/workspace/digest?workspace=ws2", reviewTok, nil); rec.Code != 403 {
		t.Fatalf("bob ws2 digest = %d, want 403", rec.Code)
	}
	if rec, _ := f.do(t, http.MethodGet, "/v1/repos/octo/three", reviewTok, nil); rec.Code != 404 {
		t.Fatalf("bob out-of-workspace repo = %d, want 404", rec.Code)
	}
	if rec, body := f.do(t, http.MethodPost, "/v1/snapshots/s1/runs", reviewTok, nil); rec.Code != 201 {
		t.Fatalf("bob create run = %d %s", rec.Code, body)
	}
	if rec, body := f.do(t, http.MethodPatch, "/v1/findings/f1", reviewTok, map[string]any{"disposition": "accepted", "note": "ok", "actor": "bob", "expectedVersion": 1}); rec.Code != 200 {
		t.Fatalf("bob patch finding = %d %s", rec.Code, body)
	}
	if rec, _ := f.do(t, http.MethodPatch, "/v1/repos/octo/one", reviewTok, map[string]any{"publishEnabled": true}); rec.Code != 403 {
		t.Fatalf("bob patch repo = %d, want 403", rec.Code)
	}

	// Operate principal scoped to repo r2 can read/mutate r2, but r1 is out of scope 404.
	operateTok := f.tokens["carol"]
	rec, body = f.do(t, http.MethodGet, "/v1/repos", operateTok, nil)
	var carolRepos RepositoryPage
	if err := json.Unmarshal(body, &carolRepos); err != nil || rec.Code != 200 || len(carolRepos.Repositories) != 1 || carolRepos.Repositories[0].ID != "r2" {
		t.Fatalf("carol repos = %d %+v err=%v, want r2 only", rec.Code, carolRepos.Repositories, err)
	}
	if rec, body := f.do(t, http.MethodPatch, "/v1/repos/octo/two", operateTok, map[string]any{"publishEnabled": true}); rec.Code != 200 {
		t.Fatalf("carol patch r2 = %d %s", rec.Code, body)
	}
	if rec, _ := f.do(t, http.MethodPatch, "/v1/repos/octo/one", operateTok, map[string]any{"publishEnabled": true}); rec.Code != 404 {
		t.Fatalf("carol patch r1 = %d, want 404", rec.Code)
	}
	if rec, _ := f.do(t, http.MethodGet, "/v1/repos/octo/one", operateTok, nil); rec.Code != 404 {
		t.Fatalf("carol get r1 = %d, want 404", rec.Code)
	}
	if rec, body := f.do(t, http.MethodPost, "/v1/snapshots/s2/runs", operateTok, nil); rec.Code != 201 {
		t.Fatalf("carol create run on r2 = %d %s (operate includes review)", rec.Code, body)
	}

	// Read principal in ws2 only sees ws2 and gets 404 on ws1 objects.
	daveTok := f.tokens["dave"]
	rec, body = f.do(t, http.MethodGet, "/v1/repos?workspace=ws2", daveTok, nil)
	var daveRepos RepositoryPage
	if err := json.Unmarshal(body, &daveRepos); err != nil || len(daveRepos.Repositories) != 1 || daveRepos.Repositories[0].ID != "r3" {
		t.Fatalf("dave repos = %d %+v err=%v, want r3 only", rec.Code, daveRepos.Repositories, err)
	}
	if rec, _ := f.do(t, http.MethodGet, "/v1/snapshots/s1", daveTok, nil); rec.Code != 404 {
		t.Fatalf("dave cross-workspace snapshot = %d, want 404", rec.Code)
	}

	// Workspace-wide operate principal can patch ws1 learned rules.
	erinTok := f.tokens["erin"]
	if rec, body := f.do(t, http.MethodPatch, "/v1/policy/learnings/lr1", erinTok, map[string]any{"status": "approved", "reviewedBy": "spoof"}); rec.Code != 200 {
		t.Fatalf("erin patch rule = %d %s", rec.Code, body)
	}

	// Revocation invalidates the token on the next request.
	if _, err := f.ms.RevokePrincipal(context.Background(), f.ids["alice"]); err != nil {
		t.Fatal(err)
	}
	if rec, _ := f.do(t, http.MethodGet, "/v1/repos", read, nil); rec.Code != 401 {
		t.Fatalf("revoked alice = %d, want 401", rec.Code)
	}
}

func TestTeamVerifiedActorsAndSharedFileProgress(t *testing.T) {
	f := newTeamFixture(t)
	now := time.Now().UTC()
	// An old unverified audit record and old unverified note/rule/file review.
	f.ms.audits["f1"] = []*store.FindingAudit{{
		ID: "fa_old", FindingID: "f1", Actor: "legacy", PreviousDisposition: "open",
		NewDisposition: "open", CreatedAt: now.Add(-time.Hour),
	}}
	f.ms.fileReviews["s1"] = map[string]*store.FileReview{
		"old.go": {ID: "fr_old", SnapshotID: "s1", Path: "old.go", Reviewed: true, Reviewer: "legacy", ReviewedAt: now.Add(-time.Hour)},
	}
	f.ms.notes["n_old"] = &store.ReviewNote{
		ID: "n_old", SnapshotID: "s1", Path: "old.go", Side: review.SideNew, StartLine: 1, EndLine: 1,
		Author: "legacy", Body: "old note", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour),
	}
	f.ms.learnedRules["lr_old"] = &store.LearnedRule{
		ID: "lr_old", WorkspaceID: "ws1", Category: "style", Reason: "old rule", Status: store.LearnedRuleProposed,
		ProposedBy: "legacy", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour),
	}

	alice := f.tokens["alice"]
	// Alice only has read on r1; grant review on ws1 for actor tests.
	if _, err := f.ms.CreateMembership(context.Background(), &store.Membership{PrincipalID: f.ids["alice"], WorkspaceID: "ws1", Capability: "review"}); err != nil {
		t.Fatal(err)
	}
	bob := f.tokens["bob"]

	// Disposition actor is forced to the verified principal and new audit is verified.
	rec, body := f.do(t, http.MethodPatch, "/v1/findings/f1", alice, map[string]any{
		"disposition": "accepted", "note": "verified note", "actor": "spoof", "expectedVersion": 1,
	})
	if rec.Code != 200 || !strings.Contains(string(body), `"dispositionBy":"alice"`) || strings.Contains(string(body), "spoof") {
		t.Fatalf("disposition response = %d %s", rec.Code, body)
	}
	rec, body = f.do(t, http.MethodGet, "/v1/findings/f1/audits", alice, nil)
	if rec.Code != 200 {
		t.Fatalf("audits = %d %s", rec.Code, body)
	}
	var auditList FindingAuditList
	if err := json.Unmarshal(body, &auditList); err != nil {
		t.Fatal(err)
	}
	if len(auditList.Audits) != 2 {
		t.Fatalf("audits = %+v, want legacy plus new", auditList.Audits)
	}
	byActor := map[string]*FindingAudit{}
	for _, a := range auditList.Audits {
		byActor[a.Actor] = a
	}
	if byActor["alice"] == nil || !byActor["alice"].Verified || byActor["legacy"] == nil || byActor["legacy"].Verified {
		t.Fatalf("audit verified flags = %+v", auditList.Audits)
	}

	// Shared file-review progress: alice sets a.go, bob sets it last; one row per path.
	rec, body = f.do(t, http.MethodPut, "/v1/snapshots/s1/file-reviews", alice, map[string]any{
		"path": "a.go", "contentDigest": "sha256:a", "reviewed": true, "reviewer": "spoof",
	})
	if rec.Code != 200 || !strings.Contains(string(body), `"reviewer":"alice"`) || !strings.Contains(string(body), `"verified":true`) {
		t.Fatalf("alice file review = %d %s", rec.Code, body)
	}
	rec, body = f.do(t, http.MethodPut, "/v1/snapshots/s1/file-reviews", bob, map[string]any{
		"path": "a.go", "contentDigest": "sha256:a", "reviewed": false, "reviewer": "spoof",
	})
	if rec.Code != 200 || !strings.Contains(string(body), `"reviewer":"bob"`) || !strings.Contains(string(body), `"verified":true`) {
		t.Fatalf("bob file review = %d %s", rec.Code, body)
	}
	rec, body = f.do(t, http.MethodGet, "/v1/snapshots/s1/file-reviews", alice, nil)
	if rec.Code != 200 {
		t.Fatalf("list file reviews = %d %s", rec.Code, body)
	}
	var frList FileReviewList
	if err := json.Unmarshal(body, &frList); err != nil {
		t.Fatal(err)
	}
	if len(frList.FileReviews) != 2 {
		t.Fatalf("file reviews = %+v, want old.go and one shared a.go", frList.FileReviews)
	}
	reviewsByPath := map[string]*FileReview{}
	for _, fr := range frList.FileReviews {
		reviewsByPath[fr.Path] = fr
	}
	if reviewsByPath["a.go"] == nil || reviewsByPath["a.go"].Reviewer != "bob" || !reviewsByPath["a.go"].Verified || reviewsByPath["a.go"].Reviewed {
		t.Fatalf("shared a.go review = %+v", reviewsByPath["a.go"])
	}
	if reviewsByPath["old.go"] == nil || reviewsByPath["old.go"].Verified {
		t.Fatalf("legacy old.go review = %+v, want unverified", reviewsByPath["old.go"])
	}

	// Notes replace author with the verified name and expose verified flags.
	rec, body = f.do(t, http.MethodPost, "/v1/snapshots/s1/notes", alice, map[string]any{
		"path": "a.go", "side": "new", "startLine": 2, "endLine": 2, "author": "spoof", "body": "check this",
	})
	if rec.Code != 201 || !strings.Contains(string(body), `"author":"alice"`) || !strings.Contains(string(body), `"verified":true`) {
		t.Fatalf("note create = %d %s", rec.Code, body)
	}
	var createdNote ReviewNote
	if err := json.Unmarshal(body, &createdNote); err != nil {
		t.Fatal(err)
	}
	rec, body = f.do(t, http.MethodGet, "/v1/snapshots/s1/notes", alice, nil)
	if rec.Code != 200 {
		t.Fatalf("list notes = %d %s", rec.Code, body)
	}
	var noteList ReviewNoteList
	if err := json.Unmarshal(body, &noteList); err != nil {
		t.Fatal(err)
	}
	notesByID := map[string]*ReviewNote{}
	for _, n := range noteList.Notes {
		notesByID[n.ID] = n
	}
	if notesByID["n_old"] == nil || notesByID["n_old"].Verified || notesByID[createdNote.ID] == nil || !notesByID[createdNote.ID].Verified {
		t.Fatalf("note verified flags = %+v", noteList.Notes)
	}

	// Preview actor is verified and publish intents expose verified.
	rec, body = f.do(t, http.MethodPost, "/v1/runs/run1/publish-preview", alice, map[string]any{"actor": "spoof"})
	if rec.Code != 201 || !strings.Contains(string(body), `"actor":"alice"`) || !strings.Contains(string(body), `"verified":true`) {
		t.Fatalf("publish preview = %d %s", rec.Code, body)
	}

	// Learned rule proposal is verified; old rule remains unverified; operator update remains verified.
	rec, body = f.do(t, http.MethodPost, "/v1/policy/learnings?workspace=ws1", alice, map[string]any{
		"category": "style", "reason": "new rule", "proposedBy": "spoof",
	})
	if rec.Code != 201 || !strings.Contains(string(body), `"proposedBy":"alice"`) || !strings.Contains(string(body), `"verified":true`) {
		t.Fatalf("create learned rule = %d %s", rec.Code, body)
	}
	rec, body = f.do(t, http.MethodGet, "/v1/policy/learnings?workspace=ws1", alice, nil)
	if rec.Code != 200 {
		t.Fatalf("list rules = %d %s", rec.Code, body)
	}
	var rules LearnedRuleList
	if err := json.Unmarshal(body, &rules); err != nil {
		t.Fatal(err)
	}
	rulesByID := map[string]*LearnedRule{}
	for _, r := range rules.Rules {
		rulesByID[r.ID] = r
	}
	if rulesByID["lr_old"] == nil || rulesByID["lr_old"].Verified {
		t.Fatalf("old rule = %+v, want unverified", rulesByID["lr_old"])
	}
	newRuleID := ""
	for id, r := range rulesByID {
		if id != "lr_old" && r.ProposedBy == "alice" && r.Verified {
			newRuleID = id
		}
	}
	if newRuleID == "" {
		t.Fatalf("new verified rule missing from %+v", rules.Rules)
	}
	rec, body = f.do(t, http.MethodPatch, "/v1/policy/learnings/"+newRuleID, f.tokens["erin"], map[string]any{
		"status": "approved", "reviewedBy": "spoof",
	})
	if rec.Code != 200 || !strings.Contains(string(body), `"reviewedBy":"erin"`) || !strings.Contains(string(body), `"verified":true`) {
		t.Fatalf("update rule = %d %s", rec.Code, body)
	}
}
