package api

import (
	"context"
	"encoding/json"
	"errors"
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

func appendTestAudit(t *testing.T, ms *MemStore, event *store.AuditEvent) {
	t.Helper()
	if err := ms.AppendAuditEvent(context.Background(), event); err != nil {
		t.Fatalf("AppendAuditEvent: %v", err)
	}
}

func TestMemStoreAuditAppendListFilterOrderLimitAndDeletePreservation(t *testing.T) {
	ms := NewMemStore()
	base := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	for i, event := range []*store.AuditEvent{
		{ID: "ae_1", OccurredAt: base, WorkspaceID: "ws1", PrincipalID: "p1", PrincipalName: "alice", Action: "auth.oidc.login", TargetType: "session", TargetID: "oidc", Outcome: store.AuditOutcomeSuccess},
		{ID: "ae_2", OccurredAt: base.Add(time.Minute), WorkspaceID: "ws1", PrincipalID: "p1", PrincipalName: "alice", Action: "export.run", TargetType: "run", TargetID: "run1", Outcome: store.AuditOutcomeSuccess, Detail: map[string]string{"format": "json"}},
		{ID: "ae_3", OccurredAt: base.Add(2 * time.Minute), WorkspaceID: "ws2", PrincipalID: "p2", PrincipalName: "bob", Action: "auth.oidc.login", TargetType: "session", TargetID: "oidc", Outcome: store.AuditOutcomeFailure},
	} {
		appendTestAudit(t, ms, event)
		if event.ID == "" {
			t.Fatalf("event %d ID not populated", i)
		}
	}

	page, err := ms.ListAuditEvents(context.Background(), store.AuditEventFilter{WorkspaceID: "ws1", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 1 || page.Events[0].ID != "ae_2" || !page.Truncated || page.NextBefore != "ae_2" {
		t.Fatalf("first page = %+v", page)
	}
	page, err = ms.ListAuditEvents(context.Background(), store.AuditEventFilter{WorkspaceID: "ws1", Limit: 2, Before: page.NextBefore})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 1 || page.Events[0].ID != "ae_1" || page.Truncated {
		t.Fatalf("second page = %+v", page)
	}
	page, err = ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "auth.oidc.login", Outcome: store.AuditOutcomeFailure, PrincipalID: "p2"})
	if err != nil || len(page.Events) != 1 || page.Events[0].ID != "ae_3" {
		t.Fatalf("filtered page = %+v err=%v", page, err)
	}
	if _, err := ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Before: "missing"}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("unknown cursor error = %v", err)
	}

	now := time.Now().UTC()
	ms.repositories["r1"] = &store.Repository{ID: "r1", WorkspaceID: "ws1", InstallationID: 1, ProviderRepository: "p1", Owner: "octo", Name: "one", FullName: "octo/one"}
	ms.snapshots["s1"] = &store.Snapshot{ID: "s1", RepositoryID: "r1", Mode: snapshot.ModeBase, Base: "base", Head: "head", PatchDigest: "sha256:test", Patch: []byte("diff --git a/a.go b/a.go"), Complete: true, CreatedAt: now}
	ms.runs["run1"] = &store.Run{ID: "run1", SnapshotID: "s1", PolicyRevision: "p1", State: review.StateCompleted, Verdict: review.VerdictClean, CreatedAt: now}
	appendTestAudit(t, ms, &store.AuditEvent{WorkspaceID: "ws1", Action: "repository.data.delete", TargetType: "repository", TargetID: "r1", Outcome: store.AuditOutcomeSuccess, Detail: map[string]string{"repository": "octo/one"}})
	if _, err := ms.DeleteRepositoryData(context.Background(), "r1"); err != nil {
		t.Fatal(err)
	}
	page, err = ms.ListAuditEvents(context.Background(), store.AuditEventFilter{TargetType: "repository", TargetID: "r1"})
	if err != nil || len(page.Events) != 1 {
		t.Fatalf("audit event did not survive deletion: %+v err=%v", page, err)
	}
	raw, _ := json.Marshal(page)
	if strings.Contains(string(raw), "diff --git") {
		t.Fatalf("audit event contains source: %s", raw)
	}
}

func TestAuditAPIOperatorOnlyListExportAndValidation(t *testing.T) {
	ms := NewMemStore()
	appendTestAudit(t, ms, &store.AuditEvent{ID: "ae_1", OccurredAt: time.Now().UTC(), WorkspaceID: "ws1", Action: "export.run", TargetType: "run", TargetID: "run1", Outcome: store.AuditOutcomeSuccess})
	appendTestAudit(t, ms, &store.AuditEvent{ID: "ae_2", OccurredAt: time.Now().UTC().Add(time.Second), WorkspaceID: "ws1", Action: "auth.oidc.login", TargetType: "session", TargetID: "oidc", Outcome: store.AuditOutcomeFailure})
	principal := &store.Principal{Name: "erin", TokenHash: teamTokenHash("dot_erin_secret")}
	if err := ms.CreatePrincipal(context.Background(), principal); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.CreateMembership(context.Background(), &store.Membership{PrincipalID: principal.ID, WorkspaceID: "ws1", Capability: "operate"}); err != nil {
		t.Fatal(err)
	}
	srv := New(ms, WithAPIToken("operator-token"), WithTeamMode(true))
	mux := http.NewServeMux()
	srv.Mux(mux)

	request := func(method, path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	if rec := request(http.MethodGet, "/v1/audit-events", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", rec.Code)
	}
	if rec := request(http.MethodGet, "/v1/audit-events", "dot_erin_secret"); rec.Code != http.StatusForbidden {
		t.Fatalf("non-operator status = %d body=%s", rec.Code, rec.Body.String())
	}
	denials, err := ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "access.denied", PrincipalID: principal.ID})
	if err != nil || len(denials.Events) != 1 || denials.Events[0].Outcome != store.AuditOutcomeDeny {
		t.Fatalf("access denial events = %+v err=%v", denials, err)
	}
	rec := request(http.MethodGet, "/v1/audit-events?workspace=ws1&limit=1", "operator-token")
	if rec.Code != http.StatusOK {
		t.Fatalf("operator list status = %d body=%s", rec.Code, rec.Body.String())
	}
	var page AuditEventPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Count != 1 || page.Limit != 1 || !page.Truncated || page.NextBefore == "" || len(page.Events) != 1 || page.Events[0].ID != "ae_2" {
		t.Fatalf("list page = %+v", page)
	}
	rec = request(http.MethodGet, "/v1/audit-events/export?format=json&limit=1", "operator-token")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("export status = %d headers=%v body=%s", rec.Code, rec.Header(), rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || !page.Truncated {
		t.Fatalf("export page = %+v err=%v", page, err)
	}
	exportEvents, err := ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "export.audit"})
	if err != nil || len(exportEvents.Events) != 1 || exportEvents.Events[0].Outcome != store.AuditOutcomeSuccess {
		t.Fatalf("export audit event = %+v err=%v", exportEvents, err)
	}
	for _, path := range []string{
		"/v1/audit-events?limit=0",
		"/v1/audit-events?limit=101",
		"/v1/audit-events?from=nope",
		"/v1/audit-events?outcome=bad",
		"/v1/audit-events/export?format=csv",
	} {
		if rec := request(http.MethodGet, path, "operator-token"); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestAuditRecordingForPreviewPublishSettingsExportAndDeletion(t *testing.T) {
	f := newTeamFixture(t)
	if rec, body := f.do(t, http.MethodPost, "/v1/runs/run1/publish-preview", f.tokens["bob"], map[string]any{}); rec.Code != http.StatusCreated {
		t.Fatalf("preview status=%d body=%s", rec.Code, body)
	}
	if rec, body := f.do(t, http.MethodPost, "/v1/runs/run1/publish", f.opToken, map[string]any{"mode": "advisory_check"}); rec.Code != http.StatusConflict {
		t.Fatalf("publish status=%d body=%s", rec.Code, body)
	}
	if rec, body := f.do(t, http.MethodPatch, "/v1/repos/octo/one", f.opToken, map[string]any{"publishEnabled": true}); rec.Code != http.StatusOK {
		t.Fatalf("settings status=%d body=%s", rec.Code, body)
	}
	if rec, body := f.do(t, http.MethodPost, "/v1/policy/learnings", f.tokens["bob"], map[string]any{"category": "style", "reason": "synthetic reason"}); rec.Code != http.StatusCreated {
		t.Fatalf("policy create status=%d body=%s", rec.Code, body)
	}
	if rec, body := f.do(t, http.MethodPatch, "/v1/policy/learnings/lr1", f.opToken, map[string]any{"status": "approved"}); rec.Code != http.StatusOK {
		t.Fatalf("policy update status=%d body=%s", rec.Code, body)
	}
	if rec, body := f.do(t, http.MethodGet, "/v1/repos/octo/one/export", f.opToken, nil); rec.Code != http.StatusOK {
		t.Fatalf("repository export status=%d body=%s", rec.Code, body)
	}
	if rec, body := f.do(t, http.MethodGet, "/v1/runs/run1/export?format=json", f.opToken, nil); rec.Code != http.StatusOK {
		t.Fatalf("export status=%d body=%s", rec.Code, body)
	}
	if rec, body := f.do(t, http.MethodDelete, "/v1/repos/octo/one/data", f.opToken, map[string]any{"confirmRepo": "octo/one"}); rec.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", rec.Code, body)
	}

	page, err := f.ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]store.AuditEvent{}
	for _, event := range page.Events {
		found[event.Action] = *event
	}
	for action, outcome := range map[string]string{
		"publish.preview":            store.AuditOutcomeSuccess,
		"publish.intent":             store.AuditOutcomeDeny,
		"settings.repository.update": store.AuditOutcomeSuccess,
		"settings.policy.create":     store.AuditOutcomeSuccess,
		"settings.policy.update":     store.AuditOutcomeSuccess,
		"export.repository":          store.AuditOutcomeSuccess,
		"export.run":                 store.AuditOutcomeSuccess,
		"repository.data.delete":     store.AuditOutcomeSuccess,
	} {
		event, ok := found[action]
		if !ok || event.Outcome != outcome {
			t.Fatalf("action %s event = %+v, want outcome %s; all=%+v", action, event, outcome, page.Events)
		}
	}
	if found["publish.preview"].PrincipalName != "bob" {
		t.Fatalf("preview principal = %+v", found["publish.preview"])
	}
	raw, _ := json.Marshal(page)
	for _, forbidden := range []string{"diff --git", "dot_bob_secret", "operator-token", "handle error"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("audit events contain %q: %s", forbidden, raw)
		}
	}
	if len(f.ms.snapshots) != 2 {
		t.Fatalf("repository data was not deleted: %d snapshots remain", len(f.ms.snapshots))
	}
}

func TestSetupUpdateIsAuditedWithoutConfigurationValues(t *testing.T) {
	ms := NewMemStore()
	srv := New(ms, WithConfigPath(t.TempDir()+"/operator-config.json"))
	mux := http.NewServeMux()
	srv.Mux(mux)
	req := httptest.NewRequest(http.MethodPost, "/v1/setup", strings.NewReader(`{"autoPublishMode":"off"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("setup status=%d body=%s", rec.Code, rec.Body.String())
	}
	page, err := ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "settings.setup.update"})
	if err != nil || len(page.Events) != 1 || page.Events[0].Outcome != store.AuditOutcomeSuccess {
		t.Fatalf("setup events=%+v err=%v", page, err)
	}
	raw, _ := json.Marshal(page)
	for _, forbidden := range []string{"autoPublishMode", "apiToken", "dsn", "providerApiKey"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("setup audit contains %q: %s", forbidden, raw)
		}
	}
}

func TestUsageExportIsAudited(t *testing.T) {
	ms := seedUsageStore(t)
	srv := New(ms, WithMeta(ServerMeta{Workspace: "ws1"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	req := httptest.NewRequest(http.MethodGet, "/v1/workspace/usage?workspace=ws1&format=json", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("usage status=%d body=%s", rec.Code, rec.Body.String())
	}
	page, err := ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "export.usage"})
	if err != nil || len(page.Events) != 1 || page.Events[0].Outcome != store.AuditOutcomeSuccess || page.Events[0].Detail["format"] != "json" || page.Events[0].WorkspaceID != "ws1" {
		t.Fatalf("usage events=%+v err=%v", page, err)
	}
}

func TestHandoffExportIsAuditedWithoutBundleContent(t *testing.T) {
	f := newTeamFixture(t)
	f.ms.findings["f1"].Disposition = store.DispositionAccepted
	f.ms.snapshots["s1"].Base = strings.Repeat("1", 40)
	f.ms.snapshots["s1"].Head = strings.Repeat("2", 40)
	f.ms.repositories["r1"].Forge = store.ForgeGitHub
	if rec, body := f.do(t, http.MethodGet, "/v1/runs/run1/export?format=handoff", f.opToken, nil); rec.Code != http.StatusOK {
		t.Fatalf("handoff status=%d body=%s", rec.Code, body)
	}
	page, err := f.ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "export.run"})
	if err != nil || len(page.Events) != 1 || page.Events[0].Outcome != store.AuditOutcomeSuccess || page.Events[0].Detail["format"] != "handoff" {
		t.Fatalf("handoff events=%+v err=%v", page, err)
	}
	raw, _ := json.Marshal(page)
	for _, forbidden := range []string{"DiffOtter Remediation Brief", "handle error", "diff --git", strings.Repeat("2", 40)} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("handoff audit contains %q: %s", forbidden, raw)
		}
	}
}

type failingAuditMemStore struct{ *MemStore }

func (s *failingAuditMemStore) AppendAuditEvent(context.Context, *store.AuditEvent) error {
	return errors.New("postgres://user:secret@invalid/db")
}

func TestAuditAppendFailureDoesNotBreakPrimaryRequest(t *testing.T) {
	f := newTeamFixture(t)
	srv := New(&failingAuditMemStore{f.ms}, WithAPIToken(f.opToken), WithTeamMode(true))
	mux := http.NewServeMux()
	srv.Mux(mux)
	req := httptest.NewRequest(http.MethodGet, "/v1/runs/run1/export?format=json", nil)
	req.Header.Set("Authorization", "Bearer "+f.opToken)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
}

type stubPruneAuditStore struct {
	*MemStore
	err error
}

func (s *stubPruneAuditStore) PruneOldData(_ context.Context, opts store.PruneOptions) (*store.PruneReport, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &store.PruneReport{DryRun: !opts.Apply, Cutoff: time.Now().UTC(), DeliveriesCount: 2, PatchesCleared: 3, RetentionMode: "per-workspace"}, nil
}

func TestRetentionPruneRecordsSuccessAndFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		status  int
		outcome string
	}{
		{"success", nil, http.StatusOK, store.AuditOutcomeSuccess},
		{"failure", errors.New("raw database detail"), http.StatusInternalServerError, store.AuditOutcomeFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ms := &stubPruneAuditStore{MemStore: NewMemStore(), err: tc.err}
			srv := New(ms)
			mux := http.NewServeMux()
			srv.Mux(mux)
			req := httptest.NewRequest(http.MethodPost, "/v1/admin/retention/prune", strings.NewReader(`{"olderThan":"30d","apply":true}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			page, err := ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "retention.prune"})
			if err != nil || len(page.Events) != 1 || page.Events[0].Outcome != tc.outcome {
				t.Fatalf("events=%+v err=%v", page, err)
			}
			raw, _ := json.Marshal(page)
			if strings.Contains(string(raw), "raw database detail") {
				t.Fatalf("raw error recorded: %s", raw)
			}
		})
	}
}

func TestAuditEventPageConversionHasNonNilEmptyList(t *testing.T) {
	page := NewAuditEventPage(&store.AuditEventPage{Events: []*store.AuditEvent{}}, 100)
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"events":[]`) {
		t.Fatalf("empty events encoded as null: %s", raw)
	}
	if page.Count != 0 || page.Limit != 100 {
		t.Fatalf("page = %+v", page)
	}
}

func ExampleAuditEventPage() {
	page := NewAuditEventPage(&store.AuditEventPage{Events: []*store.AuditEvent{}}, 100)
	raw, _ := json.Marshal(page)
	fmt.Println(string(raw))
	// Output: {"events":[],"count":0,"limit":100,"truncated":false}
}
