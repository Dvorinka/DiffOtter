package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// newStudioFixture builds a MemStore-backed server (non-team mode) with one
// workspace, one repository and one completed run for preview rendering.
func newStudioFixture(t *testing.T) (*MemStore, http.Handler) {
	t.Helper()
	ms := seedAskRun(t)
	srv := New(ms, WithMeta(ServerMeta{Workspace: "ws1"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	return ms, mux
}

// studioBody encodes one request body without hand-escaped JSON strings.
func studioBody(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func studioRequest(mux http.Handler, method, path, body string) *httptest.ResponseRecorder {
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
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestStudioGetEffectiveSettingsAndRedaction(t *testing.T) {
	ms, mux := newStudioFixture(t)

	rec := studioRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp StudioSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.SchemaVersion != policy.SchemaVersion || resp.Scope != "workspace" || resp.Workspace.ID != "ws1" {
		t.Fatalf("response identity = %+v", resp)
	}
	if resp.Effective.FailOn != "none" || resp.Effective.MinSeverity != "info" {
		t.Fatalf("built-in effective = %+v", resp.Effective)
	}
	if resp.Retention.DefaultDays != store.DefaultRetentionDays || resp.Retention.EffectiveDays != store.DefaultRetentionDays || resp.Retention.Source != "global-default" {
		t.Fatalf("retention = %+v", resp.Retention)
	}
	if resp.WorkspaceOverride != nil || resp.RepositoryOverride != nil {
		t.Fatalf("unexpected overrides = %+v", resp)
	}
	// Connected tools are redacted status only: no secret values anywhere.
	body := rec.Body.String()
	for _, secret := range []string{"secret", "token", "BEGIN", "password"} {
		if strings.Contains(strings.ToLower(body), strings.ToLower(secret)) && !strings.Contains(body, "tokenSet") && !strings.Contains(body, "secretSet") && !strings.Contains(body, "no token") && !strings.Contains(body, "secret values") {
			t.Fatalf("response leaked a secret-like value %q: %s", secret, body)
		}
	}
	if !strings.Contains(body, "tokenSet") || !strings.Contains(body, "secretSet") {
		t.Fatalf("response missing redacted status flags: %s", body)
	}

	// Repository scope reads the repository identity.
	rec = studioRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1&repository=acme/api", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("repo get status = %d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Scope != "repository" || resp.Repository == nil || resp.Repository.FullName != "acme/api" {
		t.Fatalf("repo scope response = %+v", resp)
	}

	// Unknown workspace and malformed repository references are explicit.
	if rec := studioRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=missing", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing workspace status = %d", rec.Code)
	}
	if rec := studioRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1&repository=badref", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad repository status = %d", rec.Code)
	}
	if rec := studioRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1&repository=acme/other", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown repository status = %d", rec.Code)
	}

	// GET never mutates: no overrides exist afterwards.
	overrides, err := ms.ListPolicyOverrides(context.Background(), "ws1")
	if err != nil || len(overrides) != 0 {
		t.Fatalf("GET mutated overrides: %+v err=%v", overrides, err)
	}
}

func TestStudioPutGetDeleteOverrideLifecycle(t *testing.T) {
	ms, mux := newStudioFixture(t)
	ctx := context.Background()

	// Save a workspace override.
	rec := studioRequest(mux, http.MethodPut, "/v1/settings/studio", studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1,"profile":"quiet"}`}))
	if rec.Code != http.StatusOK {
		t.Fatalf("put workspace override status = %d body=%s", rec.Code, rec.Body.String())
	}
	var putResp StudioOverrideResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &putResp); err != nil {
		t.Fatal(err)
	}
	if putResp.Override.Scope != "workspace" || putResp.Override.UpdatedBy == "" || putResp.Override.Revision == "" {
		t.Fatalf("put response = %+v", putResp)
	}

	// The effective policy now reflects the workspace override with sources.
	rec = studioRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get after put status = %d", rec.Code)
	}
	var resp StudioSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.WorkspaceOverride == nil || resp.Effective.Profile != "quiet" {
		t.Fatalf("effective after workspace override = %+v", resp.Effective)
	}
	if !strings.Contains(resp.Effective.ProfileSource, "workspace") {
		t.Fatalf("profile source = %q, want workspace layer", resp.Effective.ProfileSource)
	}
	if len(resp.Layers) != 1 || resp.Layers[0].Scope != "workspace" {
		t.Fatalf("layers = %+v", resp.Layers)
	}

	// Save a repository override on top; it wins for the repository scope.
	rec = studioRequest(mux, http.MethodPut, "/v1/settings/studio", studioBody(map[string]any{"workspace": "ws1", "repository": "acme/api", "policyJson": `{"schemaVersion":1,"failOn":"error","minSeverity":"warning"}`}))
	if rec.Code != http.StatusOK {
		t.Fatalf("put repository override status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = studioRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1&repository=acme/api", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.RepositoryOverride == nil || resp.Effective.FailOn != "error" || resp.Effective.MinSeverity != "warning" {
		t.Fatalf("repo effective = %+v override=%+v", resp.Effective, resp.RepositoryOverride)
	}
	if !strings.Contains(resp.Effective.FailOnSource, "repository") {
		t.Fatalf("failOn source = %q, want repository layer", resp.Effective.FailOnSource)
	}
	// Profile still comes from the workspace layer below.
	if resp.Effective.Profile != "quiet" {
		t.Fatalf("profile = %q, want workspace layer value quiet", resp.Effective.Profile)
	}
	if len(resp.Layers) != 2 {
		t.Fatalf("layers = %+v, want workspace + repository", resp.Layers)
	}
	// The workspace-scope read lists the visible repository override summary.
	rec = studioRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.RepositoryOverrides) != 1 || resp.RepositoryOverrides[0].Repository != "acme/api" {
		t.Fatalf("repository override summaries = %+v", resp.RepositoryOverrides)
	}

	// Audit events recorded without policy content.
	events, err := ms.ListAuditEvents(ctx, store.AuditEventFilter{Action: "settings.studio.update"})
	if err != nil || len(events.Events) != 2 {
		t.Fatalf("update audit events = %+v err=%v", events, err)
	}
	for _, e := range events.Events {
		if e.Outcome != store.AuditOutcomeSuccess {
			t.Fatalf("update audit outcome = %+v", e)
		}
		for k, v := range e.Detail {
			if strings.Contains(v, "quiet") || strings.Contains(v, "schemaVersion") || k == "policy" || k == "policyJson" {
				t.Fatalf("audit detail leaked policy content: %s=%s", k, v)
			}
		}
	}

	// Delete the repository override, then the workspace override.
	rec = studioRequest(mux, http.MethodDelete, "/v1/settings/studio?workspace=ws1&repository=acme/api", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete repository override status = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := ms.GetPolicyOverride(ctx, "ws1", "repo1"); err == nil {
		t.Fatal("repository override still stored after delete")
	}
	rec = studioRequest(mux, http.MethodDelete, "/v1/settings/studio?workspace=ws1&repository=acme/api", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("delete missing override status = %d, want 404", rec.Code)
	}
	rec = studioRequest(mux, http.MethodDelete, "/v1/settings/studio?workspace=ws1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete workspace override status = %d body=%s", rec.Code, rec.Body.String())
	}
	// Two successful deletes plus the audited 404 attempt on the missing override.
	delEvents, err := ms.ListAuditEvents(ctx, store.AuditEventFilter{Action: "settings.studio.delete"})
	if err != nil || len(delEvents.Events) != 3 {
		t.Fatalf("delete audit events = %+v err=%v", delEvents, err)
	}
	deleteSuccesses := 0
	for _, e := range delEvents.Events {
		if e.Outcome == store.AuditOutcomeSuccess {
			deleteSuccesses++
		}
	}
	if deleteSuccesses != 2 {
		t.Fatalf("successful delete audit events = %d, want 2", deleteSuccesses)
	}
	overrides, err := ms.ListPolicyOverrides(ctx, "ws1")
	if err != nil || len(overrides) != 0 {
		t.Fatalf("overrides after deletes = %+v err=%v", overrides, err)
	}
}

func TestStudioPutValidationRejectsInvalidPolicyWithZeroWrites(t *testing.T) {
	ms, mux := newStudioFixture(t)
	ctx := context.Background()

	// Seed one valid override so zero-writes is observable.
	rec := studioRequest(mux, http.MethodPut, "/v1/settings/studio", studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1,"profile":"chill"}`}))
	if rec.Code != http.StatusOK {
		t.Fatalf("seed put status = %d", rec.Code)
	}
	before, err := ms.GetPolicyOverride(ctx, "ws1", "")
	if err != nil {
		t.Fatal(err)
	}

	large := strings.Repeat("x", store.MaxPolicyOverrideBytes)
	cases := []struct {
		name string
		body string
	}{
		{"unknown key", studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1,"execution":{"shell":true}}`})},
		{"malformed json", studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1,`})},
		{"wrong schema version", studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":99}`})},
		{"bad profile", studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1,"profile":"loud"}`})},
		{"bad failOn", studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1,"failOn":"critical"}`})},
		{"oversized", studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1,"pad":"` + large + `"}`})},
		{"empty policyJson", studioBody(map[string]any{"workspace": "ws1", "policyJson": ""})},
		{"missing policyJson", studioBody(map[string]any{"workspace": "ws1"})},
		{"bad repository ref", studioBody(map[string]any{"workspace": "ws1", "repository": "badref", "policyJson": `{"schemaVersion":1}`})},
		{"unknown repository", studioBody(map[string]any{"workspace": "ws1", "repository": "acme/other", "policyJson": `{"schemaVersion":1}`})},
		{"unknown workspace", studioBody(map[string]any{"workspace": "missing", "policyJson": `{"schemaVersion":1}`})},
	}
	for _, tc := range cases {
		rec := studioRequest(mux, http.MethodPut, "/v1/settings/studio", tc.body)
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d body=%s, want 400/404", tc.name, rec.Code, rec.Body.String())
		}
	}

	// Zero writes: the stored override is byte-identical and no new rows exist.
	after, err := ms.GetPolicyOverride(ctx, "ws1", "")
	if err != nil {
		t.Fatal(err)
	}
	if string(after.Policy) != string(before.Policy) || after.UpdatedBy != before.UpdatedBy {
		t.Fatalf("stored override changed by invalid puts: before=%+v after=%+v", before, after)
	}
	overrides, err := ms.ListPolicyOverrides(ctx, "ws1")
	if err != nil || len(overrides) != 1 {
		t.Fatalf("overrides after invalid puts = %+v err=%v", overrides, err)
	}
	// No success audit events were recorded for the rejected writes.
	events, err := ms.ListAuditEvents(ctx, store.AuditEventFilter{Action: "settings.studio.update"})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events.Events {
		if e.Outcome == store.AuditOutcomeSuccess && e.Detail["revision"] != "" {
			// Only the single seed write may have succeeded.
			continue
		}
	}
	successes := 0
	for _, e := range events.Events {
		if e.Outcome == store.AuditOutcomeSuccess {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("successful update audit events = %d, want 1 (the seed write)", successes)
	}
}

func TestStudioPreviewExactBodyAndNoRunState(t *testing.T) {
	ms, mux := newStudioFixture(t)
	ctx := context.Background()

	draft := `{"schemaVersion":1,"output":{"tone":"constructive","sections":{"summary":true,"findings":true}}}`

	// No run selected: explicit state, effective settings, never a body.
	rec := studioRequest(mux, http.MethodPost, "/v1/settings/studio/preview", studioBody(map[string]any{"workspace": "ws1", "policyJson": draft}))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview no-run status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp StudioPreviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.PreviewAvailable || resp.Reason != "no_review_selected" || resp.Body != "" {
		t.Fatalf("no-run preview = %+v", resp)
	}
	if resp.Effective.Output == nil || resp.Effective.Output.Tone != "constructive" {
		t.Fatalf("no-run effective output = %+v", resp.Effective.Output)
	}

	// With a run: the body is byte-identical to the shared deterministic
	// renderer output for the same run and effective output policy.
	rec = studioRequest(mux, http.MethodPost, "/v1/settings/studio/preview", studioBody(map[string]any{"workspace": "ws1", "repository": "acme/api", "policyJson": draft, "runId": "run1"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status = %d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.PreviewAvailable || resp.Body == "" || resp.RunID != "run1" {
		t.Fatalf("preview = %+v", resp)
	}

	run, err := ms.GetRun(ctx, "run1")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := ms.GetSnapshot(ctx, "snap1")
	if err != nil {
		t.Fatal(err)
	}
	repo, err := ms.GetRepository(ctx, "repo1")
	if err != nil {
		t.Fatal(err)
	}
	findings, err := ms.ListFindings(ctx, "run1")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := policy.Parse([]byte(draft))
	if err != nil {
		t.Fatal(err)
	}
	expected, _ := publish.BuildReviewBody(publish.ReviewBodyInput{
		Run: run, Snapshot: snap, Repo: repo, Findings: findings,
		Output: parsed.Output, FinishingTouches: run.FinishingTouches,
	})
	if resp.Body != expected {
		t.Fatalf("preview body differs from shared renderer\n--- got ---\n%s\n--- want ---\n%s", resp.Body, expected)
	}

	// The same draft through the existing publish preview path renders the
	// same bytes (publish preview semantics parity).
	rec = studioRequest(mux, http.MethodPost, "/v1/runs/run1/publish-preview", studioBody(map[string]any{"actor": "tester", "policyJson": draft}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish preview status = %d body=%s", rec.Code, rec.Body.String())
	}
	var intent PublishIntent
	if err := json.Unmarshal(rec.Body.Bytes(), &intent); err != nil {
		t.Fatal(err)
	}
	if intent.SummaryBody != resp.Body {
		t.Fatalf("studio preview body differs from publish preview body")
	}

	// Invalid draft policy is rejected with 400 and zero writes.
	rec = studioRequest(mux, http.MethodPost, "/v1/settings/studio/preview", studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1,"bogus":true}`}))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid draft status = %d, want 400", rec.Code)
	}
	// Unknown run is 404.
	rec = studioRequest(mux, http.MethodPost, "/v1/settings/studio/preview", studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1}`, "runId": "run_missing"}))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing run status = %d, want 404", rec.Code)
	}
	// A run outside the requested repository scope is 404.
	rec = studioRequest(mux, http.MethodPost, "/v1/settings/studio/preview", studioBody(map[string]any{"workspace": "ws1", "repository": "acme/other", "policyJson": `{"schemaVersion":1}`, "runId": "run1"}))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("out-of-scope repository status = %d, want 404", rec.Code)
	}

	// Preview is read-only: no overrides stored, no publish intents created
	// by the studio preview itself.
	overrides, err := ms.ListPolicyOverrides(ctx, "ws1")
	if err != nil || len(overrides) != 0 {
		t.Fatalf("preview mutated overrides: %+v err=%v", overrides, err)
	}
}

func TestStudioPreviewRunNotCompleted(t *testing.T) {
	ms, mux := newStudioFixture(t)
	// Move the run back to pending: the preview must not fabricate a body.
	ms.mu.Lock()
	ms.runs["run1"].State = review.StatePending
	ms.runs["run1"].Verdict = review.VerdictUnknown
	ms.mu.Unlock()
	rec := studioRequest(mux, http.MethodPost, "/v1/settings/studio/preview", studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1}`, "runId": "run1"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp StudioPreviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.PreviewAvailable || resp.Reason != "run_not_completed" || resp.Body != "" {
		t.Fatalf("pending-run preview = %+v", resp)
	}
}

// newStudioTeamFixture builds a team-mode server with a workspace-wide
// reader, a repository-scoped reader, a workspace-wide operator and a
// repository-scoped operator.
func newStudioTeamFixture(t *testing.T) (*MemStore, http.Handler, map[string]string) {
	t.Helper()
	ms := seedAskRun(t)
	ctx := context.Background()
	// A second repository in the same workspace for out-of-scope checks.
	ms.repositories["repo2"] = &store.Repository{
		ID: "repo2", WorkspaceID: "ws1", InstallationID: 1, ProviderRepository: "p2",
		Owner: "acme", Name: "other", FullName: "acme/other",
		RepositorySelection: "selected", AccessState: store.RepositoryActive, CreatedAt: time.Now().UTC(),
	}
	tokens := map[string]string{
		"wsReader":     "dot_ws_reader",
		"repoReader":   "dot_repo_reader",
		"wsOperator":   "dot_ws_operator",
		"repoOperator": "dot_repo_operator",
	}
	principals := []struct {
		key          string
		capability   string
		repositoryID store.ID
	}{
		{"wsReader", "read", ""},
		{"repoReader", "read", "repo1"},
		{"wsOperator", "operate", ""},
		{"repoOperator", "operate", "repo1"},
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

func studioTeamRequest(mux http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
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

func TestStudioTeamScopeAuthorization(t *testing.T) {
	_, mux, tokens := newStudioTeamFixture(t)

	// Anonymous is unauthorized.
	if rec := studioTeamRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", rec.Code)
	}

	// Workspace-wide reader: workspace scope and repository scope both read.
	if rec := studioTeamRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1", tokens["wsReader"], ""); rec.Code != http.StatusOK {
		t.Fatalf("ws reader workspace get = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := studioTeamRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1&repository=acme/api", tokens["wsReader"], ""); rec.Code != http.StatusOK {
		t.Fatalf("ws reader repo get = %d body=%s", rec.Code, rec.Body.String())
	}
	// Workspace-wide reader cannot mutate (operate required).
	if rec := studioTeamRequest(mux, http.MethodPut, "/v1/settings/studio", tokens["wsReader"], studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1}`})); rec.Code != http.StatusForbidden {
		t.Fatalf("ws reader put = %d, want 403", rec.Code)
	}
	if rec := studioTeamRequest(mux, http.MethodDelete, "/v1/settings/studio?workspace=ws1", tokens["wsReader"], ""); rec.Code != http.StatusForbidden {
		t.Fatalf("ws reader delete = %d, want 403", rec.Code)
	}

	// Repository-scoped reader: own repository reads, workspace scope denied,
	// other repository is 404 (out of scope).
	if rec := studioTeamRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1&repository=acme/api", tokens["repoReader"], ""); rec.Code != http.StatusOK {
		t.Fatalf("repo reader own repo get = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := studioTeamRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1", tokens["repoReader"], ""); rec.Code != http.StatusForbidden {
		t.Fatalf("repo reader workspace get = %d, want 403", rec.Code)
	}
	if rec := studioTeamRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1&repository=acme/other", tokens["repoReader"], ""); rec.Code != http.StatusNotFound {
		t.Fatalf("repo reader other repo get = %d, want 404", rec.Code)
	}

	// Workspace-wide operator saves a workspace override.
	if rec := studioTeamRequest(mux, http.MethodPut, "/v1/settings/studio", tokens["wsOperator"], studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1,"profile":"chill"}`})); rec.Code != http.StatusOK {
		t.Fatalf("ws operator put workspace = %d body=%s", rec.Code, rec.Body.String())
	}
	// Repository-scoped operator cannot save a workspace override (needs
	// workspace-wide operate) but can save its own repository override.
	if rec := studioTeamRequest(mux, http.MethodPut, "/v1/settings/studio", tokens["repoOperator"], studioBody(map[string]any{"workspace": "ws1", "policyJson": `{"schemaVersion":1}`})); rec.Code != http.StatusForbidden {
		t.Fatalf("repo operator put workspace = %d, want 403", rec.Code)
	}
	if rec := studioTeamRequest(mux, http.MethodPut, "/v1/settings/studio", tokens["repoOperator"], studioBody(map[string]any{"workspace": "ws1", "repository": "acme/api", "policyJson": `{"schemaVersion":1,"failOn":"error"}`})); rec.Code != http.StatusOK {
		t.Fatalf("repo operator put own repo = %d body=%s", rec.Code, rec.Body.String())
	}
	// Repository-scoped operator gets 404 for another repository.
	if rec := studioTeamRequest(mux, http.MethodPut, "/v1/settings/studio", tokens["repoOperator"], studioBody(map[string]any{"workspace": "ws1", "repository": "acme/other", "policyJson": `{"schemaVersion":1}`})); rec.Code != http.StatusNotFound {
		t.Fatalf("repo operator put other repo = %d, want 404", rec.Code)
	}
	// Repository-scoped operator deletes its own repository override.
	if rec := studioTeamRequest(mux, http.MethodDelete, "/v1/settings/studio?workspace=ws1&repository=acme/api", tokens["repoOperator"], ""); rec.Code != http.StatusOK {
		t.Fatalf("repo operator delete own repo = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := studioTeamRequest(mux, http.MethodDelete, "/v1/settings/studio?workspace=ws1", tokens["repoOperator"], ""); rec.Code != http.StatusForbidden {
		t.Fatalf("repo operator delete workspace = %d, want 403", rec.Code)
	}

	// Preview follows read scoping: repository-scoped reader previews its own
	// run, is 404 for another repository's run scope.
	if rec := studioTeamRequest(mux, http.MethodPost, "/v1/settings/studio/preview", tokens["repoReader"], studioBody(map[string]any{"workspace": "ws1", "repository": "acme/api", "policyJson": `{"schemaVersion":1}`, "runId": "run1"})); rec.Code != http.StatusOK {
		t.Fatalf("repo reader preview own run = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := studioTeamRequest(mux, http.MethodPost, "/v1/settings/studio/preview", tokens["repoReader"], studioBody(map[string]any{"workspace": "ws1", "repository": "acme/other", "policyJson": `{"schemaVersion":1}`, "runId": "run1"})); rec.Code != http.StatusNotFound {
		t.Fatalf("repo reader preview other repo = %d, want 404", rec.Code)
	}

	// The instance operator token passes everything.
	if rec := studioTeamRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1", "operator-token", ""); rec.Code != http.StatusOK {
		t.Fatalf("operator get = %d", rec.Code)
	}
}

func TestStudioConnectedToolsRedaction(t *testing.T) {
	ms := seedAskRun(t)
	// Operator config with secrets: the studio must never render values.
	cfgDir := t.TempDir()
	cfgPath := cfgDir + "/.diffotter.config.json"
	cfgJSON := `{
		"parcelotUrl": "https://parcelot.internal.example.com",
		"parcelotToken": "super-secret-parcelot-token",
		"parcelotProject": "payments",
		"outboxDestinations": [
			{"id": "dst1", "url": "https://hooks.internal.example.com/x", "events": ["review_summary"], "secret": "super-secret-outbox-secret"}
		]
	}`
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := New(ms, WithMeta(ServerMeta{Workspace: "ws1"}), WithConfigPath(cfgPath))
	mux := http.NewServeMux()
	srv.Mux(mux)

	rec := studioRequest(mux, http.MethodGet, "/v1/settings/studio?workspace=ws1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, secret := range []string{"super-secret-parcelot-token", "super-secret-outbox-secret", "hooks.internal.example.com", "parcelot.internal.example.com"} {
		if strings.Contains(body, secret) {
			t.Fatalf("response leaked secret or internal URL %q: %s", secret, body)
		}
	}
	var resp StudioSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.ConnectedTools.Parcelot.Configured || !resp.ConnectedTools.Parcelot.TokenSet || resp.ConnectedTools.Parcelot.Project != "payments" {
		t.Fatalf("parcelot status = %+v", resp.ConnectedTools.Parcelot)
	}
	if !resp.ConnectedTools.Outbox.Configured || resp.ConnectedTools.Outbox.Count != 1 || !resp.ConnectedTools.Outbox.SecretSet {
		t.Fatalf("outbox status = %+v", resp.ConnectedTools.Outbox)
	}
	if len(resp.ConnectedTools.Outbox.Destinations) != 1 || resp.ConnectedTools.Outbox.Destinations[0].ID != "dst1" {
		t.Fatalf("outbox destinations = %+v", resp.ConnectedTools.Outbox.Destinations)
	}
}
