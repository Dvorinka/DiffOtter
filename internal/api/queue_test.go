package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func newQueueDemoServer(t *testing.T) (*MemStore, *httptest.Server) {
	t.Helper()
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ms, ts
}

func TestQueueWorkspaceEndpointDemo(t *testing.T) {
	_, ts := newQueueDemoServer(t)

	resp, body := get(t, ts.URL+"/v1/workspace/queue?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var q WorkspaceQueueResponse
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("unmarshal queue: %v", err)
	}
	if q.Workspace != "shadow" {
		t.Fatalf("workspace = %q", q.Workspace)
	}
	if !q.ReadOnly {
		t.Fatal("readOnly must be true")
	}
	if q.IsEmpty || q.Total == 0 {
		t.Fatal("demo queue must not be empty")
	}
	if len(q.Items) != q.Total {
		t.Fatalf("items %d != total %d", len(q.Items), q.Total)
	}
	// Ranks are sequential from 1 and ordering is deterministic.
	for i, item := range q.Items {
		if item.Rank != i+1 {
			t.Fatalf("item %d rank = %d", i, item.Rank)
		}
		if i > 0 {
			prev := q.Items[i-1]
			if prev.PriorityScore < item.PriorityScore {
				t.Fatalf("ordering broken at %d: %d < %d", i, prev.PriorityScore, item.PriorityScore)
			}
		}
		if len(item.Reasons) == 0 {
			t.Fatalf("item %s has no why-rank reasons", item.SnapshotID)
		}
		sum := 0
		for _, r := range item.Reasons {
			sum += r.Weight
		}
		if item.PriorityScore != sum {
			t.Fatalf("item %s priority %d != reason sum %d", item.SnapshotID, item.PriorityScore, sum)
		}
		switch item.State {
		case store.QueueStateReady, store.QueueStateAttention, store.QueueStateBlocked, store.QueueStateUnknown:
		default:
			t.Fatalf("item %s state %q", item.SnapshotID, item.State)
		}
	}
	// Age reference is deterministic and reported.
	if q.AgeReference == "" || q.AgeReferenceSource == "none" {
		t.Fatalf("age reference = %q/%q", q.AgeReference, q.AgeReferenceSource)
	}
	// The demo saved view is listed.
	foundView := false
	for _, v := range q.SavedViews {
		if v.Name == "Needs attention" {
			foundView = true
		}
	}
	if !foundView {
		t.Fatalf("demo saved view missing: %+v", q.SavedViews)
	}
	// The stale-head demo PR is flagged.
	stale := false
	for _, item := range q.Items {
		if item.PullRequestNumber == 48 {
			stale = item.StaleHead
			if item.State == store.QueueStateReady {
				t.Fatalf("stale PR 48 must not be ready: %+v", item)
			}
		}
	}
	if !stale {
		t.Fatal("demo PR 48 stale head not flagged")
	}
	// No per-person fields anywhere in the response.
	bodyStr := strings.ToLower(string(body))
	for _, forbidden := range []string{`"author"`, `"prauthor"`, `"email"`, `"developer"`, `"dispositionby"`, `"reviewedby"`, `"proposedby"`} {
		if strings.Contains(bodyStr, forbidden) {
			t.Fatalf("response contains forbidden per-person field %s", forbidden)
		}
	}

	// Repeated calls are byte-identical (deterministic).
	_, body2 := get(t, ts.URL+"/v1/workspace/queue?workspace=shadow", nil)
	if string(body) != string(body2) {
		t.Fatal("queue response is not deterministic across calls")
	}
}

func TestQueueFiltersAndValidation(t *testing.T) {
	_, ts := newQueueDemoServer(t)

	// State filter.
	resp, body := get(t, ts.URL+"/v1/workspace/queue?workspace=shadow&state=blocked", nil)
	requireStatus(t, resp, 200)
	var q WorkspaceQueueResponse
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, item := range q.Items {
		if item.State != store.QueueStateBlocked {
			t.Fatalf("state filter leaked item %+v", item)
		}
	}
	if q.Filters.State != store.QueueStateBlocked {
		t.Fatalf("applied filters echo = %+v", q.Filters)
	}

	// Risk level filter.
	resp, body = get(t, ts.URL+"/v1/workspace/queue?workspace=shadow&minRiskLevel=4", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, item := range q.Items {
		if item.RiskLevel < 4 {
			t.Fatalf("minRiskLevel filter leaked item risk %d", item.RiskLevel)
		}
	}

	// Repository filter.
	resp, body = get(t, ts.URL+"/v1/workspace/queue?workspace=shadow&repository=octo/payments-api", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if q.Total == 0 {
		t.Fatal("repository filter returned nothing for a populated repo")
	}
	for _, item := range q.Items {
		if item.Repository != "octo/payments-api" {
			t.Fatalf("repository filter leaked %q", item.Repository)
		}
	}

	// Author association filter.
	resp, body = get(t, ts.URL+"/v1/workspace/queue?workspace=shadow&authorAssociation=returning", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, item := range q.Items {
		if item.AuthorAssociation != store.QueueAuthorReturning {
			t.Fatalf("authorAssociation filter leaked %q", item.AuthorAssociation)
		}
	}

	// Explicit asOf is echoed as the age reference.
	resp, body = get(t, ts.URL+"/v1/workspace/queue?workspace=shadow&asOf=2026-12-25T00:00:00Z", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if q.AgeReferenceSource != "as_of" || q.AgeReference != "2026-12-25T00:00:00Z" {
		t.Fatalf("asOf reference = %q/%q", q.AgeReference, q.AgeReferenceSource)
	}

	// Invalid filters are 400.
	for _, url := range []string{
		"/v1/workspace/queue?workspace=shadow&state=bogus",
		"/v1/workspace/queue?workspace=shadow&minRiskLevel=9",
		"/v1/workspace/queue?workspace=shadow&minRiskLevel=abc",
		"/v1/workspace/queue?workspace=shadow&riskLevel=2&minRiskLevel=4",
		"/v1/workspace/queue?workspace=shadow&repository=no-slash",
		"/v1/workspace/queue?workspace=shadow&authorAssociation=alice",
		"/v1/workspace/queue?workspace=shadow&asOf=not-a-date",
	} {
		resp, _ = get(t, ts.URL+url, nil)
		requireStatus(t, resp, 400)
	}

	// Unknown repository or saved view filters are 404.
	resp, _ = get(t, ts.URL+"/v1/workspace/queue?workspace=shadow&repository=octo/missing", nil)
	requireStatus(t, resp, 404)
	resp, _ = get(t, ts.URL+"/v1/workspace/queue?workspace=shadow&view=no-such-view", nil)
	requireStatus(t, resp, 404)
}

func TestQueueEmptyState(t *testing.T) {
	_, ts := newQueueDemoServer(t)

	// other-ws has one repository with no snapshots: explicit empty state.
	resp, body := get(t, ts.URL+"/v1/workspace/queue?workspace=other-ws", nil)
	requireStatus(t, resp, 200)
	var q WorkspaceQueueResponse
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !q.IsEmpty || q.Total != 0 || len(q.Items) != 0 {
		t.Fatalf("expected explicit empty queue, got %+v", q)
	}
}

func TestQueueSavedViewsCRUD(t *testing.T) {
	ms, ts := newQueueDemoServer(t)
	ctx := context.Background()

	// List shows the seeded demo view.
	resp, body := get(t, ts.URL+"/v1/workspace/queue/views?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var list QueueViewListResponse
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(list.Views) != 1 || list.Views[0].Name != "Needs attention" {
		t.Fatalf("views = %+v", list.Views)
	}

	// Create a view.
	createBody := `{"name":"High risk","filters":{"minRiskLevel":4}}`
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/workspace/queue/views?workspace=shadow", strings.NewReader(createBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = readBody(t, resp)
	requireStatus(t, resp, 200)
	var created QueueViewResponse
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if created.View.Name != "High risk" || created.View.Filters.MinRiskLevel != 4 {
		t.Fatalf("created view = %+v", created.View)
	}
	if created.View.CreatedBy == "" {
		t.Fatal("createdBy must come from the actor context")
	}

	// Duplicate name is 409.
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/v1/workspace/queue/views?workspace=shadow", strings.NewReader(createBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = readBody(t, resp)
	requireStatus(t, resp, 409)

	// Invalid name and invalid filters are 400.
	for _, bad := range []string{
		`{"name":""}`,
		`{"name":"` + strings.Repeat("n", 81) + `"}`,
		`{"name":"bad","filters":{"state":"bogus"}}`,
		`{"name":"bad","filters":{"minRiskLevel":9}}`,
	} {
		req, _ = http.NewRequest(http.MethodPost, ts.URL+"/v1/workspace/queue/views?workspace=shadow", strings.NewReader(bad))
		req.Header.Set("Content-Type", "application/json")
		resp, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = readBody(t, resp)
		requireStatus(t, resp, 400)
	}

	// Apply the saved view through the queue endpoint.
	resp, body = get(t, ts.URL+"/v1/workspace/queue?workspace=shadow&view=High%20risk", nil)
	requireStatus(t, resp, 200)
	var q WorkspaceQueueResponse
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if q.AppliedView == "" {
		t.Fatal("appliedView not echoed")
	}
	for _, item := range q.Items {
		if item.RiskLevel < 4 {
			t.Fatalf("view filter leaked item risk %d", item.RiskLevel)
		}
	}

	// GET requests never mutate: view count unchanged after queue reads.
	views, err := ms.ListQueueViews(ctx, "shadow")
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 2 {
		t.Fatalf("views after reads = %d, want 2", len(views))
	}

	// Audit events were recorded for create.
	events, err := ms.ListAuditEvents(ctx, store.AuditEventFilter{Action: "queue.view.create"})
	if err != nil {
		t.Fatal(err)
	}
	if len(events.Events) == 0 {
		t.Fatal("no queue.view.create audit event")
	}

	// Delete works, then 404 on repeat.
	req, _ = http.NewRequest(http.MethodDelete, ts.URL+"/v1/workspace/queue/views/"+created.View.ID+"?workspace=shadow", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = readBody(t, resp)
	requireStatus(t, resp, 200)

	req, _ = http.NewRequest(http.MethodDelete, ts.URL+"/v1/workspace/queue/views/"+created.View.ID+"?workspace=shadow", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = readBody(t, resp)
	requireStatus(t, resp, 404)

	delEvents, err := ms.ListAuditEvents(ctx, store.AuditEventFilter{Action: "queue.view.delete"})
	if err != nil {
		t.Fatal(err)
	}
	if len(delEvents.Events) == 0 {
		t.Fatal("no queue.view.delete audit event")
	}
}

func readBody(t *testing.T, resp *http.Response) ([]byte, error) {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if err != nil {
			return buf, nil
		}
	}
}

// newQueueTeamFixture builds a team-mode server with two repositories in one
// workspace, each with one reviewed pull request.
func newQueueTeamFixture(t *testing.T) (*MemStore, http.Handler, map[string]string) {
	t.Helper()
	ms := NewMemStore()
	ctx := context.Background()
	now := time.Now().UTC()
	ms.workspaces["ws1"] = &store.Workspace{ID: "ws1", Name: "ws1", CreatedAt: now}
	for _, spec := range []struct {
		repoID, owner, name, fullName, snapID, runID string
		pr                                           int64
		riskLevel                                    int
	}{
		{"repo1", "acme", "api", "acme/api", "snap1", "run1", 1, 5},
		{"repo2", "acme", "other", "acme/other", "snap2", "run2", 2, 1},
	} {
		ms.repositories[store.ID(spec.repoID)] = &store.Repository{
			ID: store.ID(spec.repoID), WorkspaceID: "ws1", InstallationID: 1,
			ProviderRepository: store.ID("p-" + spec.repoID), Owner: spec.owner, Name: spec.name,
			FullName: spec.fullName, RepositorySelection: "selected",
			AccessState: store.RepositoryActive, CreatedAt: now,
		}
		ms.snapshots[store.ID(spec.snapID)] = &store.Snapshot{
			ID: store.ID(spec.snapID), RepositoryID: store.ID(spec.repoID), PullRequestNumber: spec.pr,
			PRTitle: "PR " + spec.snapID, PRAuthor: "alice",
			Mode: snapshot.ModeBase, Base: strings.Repeat("b", 40), Head: strings.Repeat("h", 40),
			PatchDigest: "sha256:test", Complete: true, CreatedAt: now,
		}
		run := &store.Run{
			ID: store.ID(spec.runID), SnapshotID: store.ID(spec.snapID), PolicyRevision: "local-review-v1",
			State: review.StateCompleted, Verdict: review.VerdictNeedsAttention,
			Coverage:  &review.Coverage{FilesSeen: 1, FilesAnalyzed: 1},
			MergeRisk: &review.MergeRisk{Level: spec.riskLevel, LevelName: review.MergeRiskLevelName(spec.riskLevel), Score: spec.riskLevel},
			CreatedAt: now,
		}
		if err := ms.CreateRun(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	tokens := map[string]string{
		"wsReader":     "dot_q_ws_reader",
		"repoReader":   "dot_q_repo_reader",
		"wsReviewer":   "dot_q_ws_reviewer",
		"repoReviewer": "dot_q_repo_reviewer",
	}
	principals := []struct {
		key          string
		capability   string
		repositoryID store.ID
	}{
		{"wsReader", "read", ""},
		{"repoReader", "read", "repo1"},
		{"wsReviewer", "review", ""},
		{"repoReviewer", "review", "repo1"},
	}
	for _, p := range principals {
		principal := &store.Principal{Name: p.key, TokenHash: teamTokenHash(tokens[p.key])}
		if err := ms.CreatePrincipal(ctx, principal); err != nil {
			t.Fatal(err)
		}
		if _, err := ms.CreateMembership(ctx, &store.Membership{
			PrincipalID: principal.ID, WorkspaceID: "ws1", RepositoryID: p.repositoryID, Capability: p.capability,
		}); err != nil {
			t.Fatal(err)
		}
	}
	srv := New(ms, WithAPIToken("operator-token"), WithTeamMode(true), WithMeta(ServerMeta{Workspace: "ws1"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	return ms, mux, tokens
}

func queueTeamRequest(mux http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestQueueTeamScope(t *testing.T) {
	_, mux, tokens := newQueueTeamFixture(t)

	// Anonymous is unauthorized.
	if rec := queueTeamRequest(mux, http.MethodGet, "/v1/workspace/queue?workspace=ws1", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d", rec.Code)
	}

	// Workspace-wide reader sees both repositories.
	rec := queueTeamRequest(mux, http.MethodGet, "/v1/workspace/queue?workspace=ws1", tokens["wsReader"], "")
	if rec.Code != http.StatusOK {
		t.Fatalf("ws reader = %d body=%s", rec.Code, rec.Body.String())
	}
	var q WorkspaceQueueResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &q); err != nil {
		t.Fatal(err)
	}
	if q.Total != 2 {
		t.Fatalf("ws reader total = %d, want 2", q.Total)
	}

	// Repository-scoped reader sees only their repository's items.
	rec = queueTeamRequest(mux, http.MethodGet, "/v1/workspace/queue?workspace=ws1", tokens["repoReader"], "")
	if rec.Code != http.StatusOK {
		t.Fatalf("repo reader = %d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &q); err != nil {
		t.Fatal(err)
	}
	if q.Total != 1 || q.Items[0].Repository != "acme/api" {
		t.Fatalf("repo reader items = %+v", q.Items)
	}

	// Explicit repository filter outside the caller's scope is 404.
	rec = queueTeamRequest(mux, http.MethodGet, "/v1/workspace/queue?workspace=ws1&repository=acme/other", tokens["repoReader"], "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("repo reader other repo = %d, want 404", rec.Code)
	}
	// Own repository filter works.
	rec = queueTeamRequest(mux, http.MethodGet, "/v1/workspace/queue?workspace=ws1&repository=acme/api", tokens["repoReader"], "")
	if rec.Code != http.StatusOK {
		t.Fatalf("repo reader own repo = %d", rec.Code)
	}

	// Saved view creation requires workspace-wide review membership.
	viewBody := `{"name":"team-view","filters":{"state":"attention"}}`
	if rec := queueTeamRequest(mux, http.MethodPost, "/v1/workspace/queue/views?workspace=ws1", tokens["wsReader"], viewBody); rec.Code != http.StatusForbidden {
		t.Fatalf("ws reader create = %d, want 403", rec.Code)
	}
	if rec := queueTeamRequest(mux, http.MethodPost, "/v1/workspace/queue/views?workspace=ws1", tokens["repoReviewer"], viewBody); rec.Code != http.StatusForbidden {
		t.Fatalf("repo reviewer create = %d, want 403 (workspace-wide required)", rec.Code)
	}
	rec = queueTeamRequest(mux, http.MethodPost, "/v1/workspace/queue/views?workspace=ws1", tokens["wsReviewer"], viewBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("ws reviewer create = %d body=%s", rec.Code, rec.Body.String())
	}
	var created QueueViewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	// The verified actor name is recorded, never a request-body value.
	if created.View.CreatedBy != "wsReviewer" {
		t.Fatalf("createdBy = %q, want wsReviewer", created.View.CreatedBy)
	}

	// Repository-scoped reviewer cannot delete workspace views.
	if rec := queueTeamRequest(mux, http.MethodDelete, "/v1/workspace/queue/views/"+created.View.ID+"?workspace=ws1", tokens["repoReviewer"], ""); rec.Code != http.StatusForbidden {
		t.Fatalf("repo reviewer delete = %d, want 403", rec.Code)
	}
	if rec := queueTeamRequest(mux, http.MethodDelete, "/v1/workspace/queue/views/"+created.View.ID+"?workspace=ws1", tokens["wsReviewer"], ""); rec.Code != http.StatusOK {
		t.Fatalf("ws reviewer delete = %d", rec.Code)
	}

	// Operator token retains full access.
	rec = queueTeamRequest(mux, http.MethodGet, "/v1/workspace/queue?workspace=ws1", "operator-token", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("operator = %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &q); err != nil {
		t.Fatal(err)
	}
	if q.Total != 2 {
		t.Fatalf("operator total = %d", q.Total)
	}
}

func TestQueueGetHasZeroMutations(t *testing.T) {
	ms, ts := newQueueDemoServer(t)
	ctx := context.Background()

	before, err := ms.ListQueueViews(ctx, "shadow")
	if err != nil {
		t.Fatal(err)
	}
	auditBefore, err := ms.ListAuditEvents(ctx, store.AuditEventFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{
		"/v1/workspace/queue?workspace=shadow",
		"/v1/workspace/queue?workspace=shadow&state=blocked",
		"/v1/workspace/queue/views?workspace=shadow",
	} {
		resp, _ := get(t, ts.URL+url, nil)
		requireStatus(t, resp, 200)
	}
	after, err := ms.ListQueueViews(ctx, "shadow")
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("GET mutated views: %d -> %d", len(before), len(after))
	}
	auditAfter, err := ms.ListAuditEvents(ctx, store.AuditEventFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(auditAfter.Events) != len(auditBefore.Events) {
		t.Fatalf("GET wrote audit events: %d -> %d", len(auditBefore.Events), len(auditAfter.Events))
	}
}
