package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestMemStoreWorkspaceRetentionSetGetAndValidation(t *testing.T) {
	ms := NewMemStore()
	ctx := context.Background()
	ws := &store.Workspace{ID: "ws1", Name: "ws1", CreatedAt: time.Now().UTC()}
	if err := ms.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}

	got, err := ms.GetWorkspace(ctx, "ws1")
	if err != nil || got.RetentionDays != nil {
		t.Fatalf("initial workspace = %+v err=%v", got, err)
	}
	found, err := ms.FindWorkspace(ctx, "ws1")
	if err != nil || found.ID != "ws1" {
		t.Fatalf("FindWorkspace by name = %+v err=%v", found, err)
	}

	days := 14
	updated, err := ms.SetWorkspaceRetention(ctx, "ws1", &days)
	if err != nil || updated.RetentionDays == nil || *updated.RetentionDays != 14 {
		t.Fatalf("set retention = %+v err=%v", updated, err)
	}
	got, err = ms.GetWorkspace(ctx, "ws1")
	if err != nil || got.RetentionDays == nil || *got.RetentionDays != 14 {
		t.Fatalf("get after set = %+v err=%v", got, err)
	}
	// Returned workspaces are copies: mutating them must not affect the store.
	*got.RetentionDays = 99
	again, _ := ms.GetWorkspace(ctx, "ws1")
	if *again.RetentionDays != 14 {
		t.Fatalf("store mutated through returned pointer: %d", *again.RetentionDays)
	}

	updated, err = ms.SetWorkspaceRetention(ctx, "ws1", nil)
	if err != nil || updated.RetentionDays != nil {
		t.Fatalf("clear retention = %+v err=%v", updated, err)
	}

	for _, bad := range []int{0, -1, store.MaxRetentionDays + 1} {
		if _, err := ms.SetWorkspaceRetention(ctx, "ws1", &bad); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatalf("days=%d error = %v, want ErrInvalidInput", bad, err)
		}
	}
	if _, err := ms.SetWorkspaceRetention(ctx, "missing", &days); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing workspace error = %v, want ErrNotFound", err)
	}
	if _, err := ms.GetWorkspace(ctx, "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("get missing error = %v, want ErrNotFound", err)
	}
	if _, err := ms.FindWorkspace(ctx, "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("find missing error = %v, want ErrNotFound", err)
	}
	list, err := ms.ListWorkspaces(ctx)
	if err != nil || len(list) != 1 || list[0].ID != "ws1" {
		t.Fatalf("list = %+v err=%v", list, err)
	}
}

func newRetentionFixture(t *testing.T) (*MemStore, http.Handler, string, string) {
	t.Helper()
	ms := NewMemStore()
	now := time.Now().UTC()
	ms.workspaces["ws1"] = &store.Workspace{ID: "ws1", Name: "ws1", CreatedAt: now}
	reader := &store.Principal{Name: "reader", TokenHash: teamTokenHash("dot_reader_secret")}
	if err := ms.CreatePrincipal(context.Background(), reader); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.CreateMembership(context.Background(), &store.Membership{PrincipalID: reader.ID, WorkspaceID: "ws1", Capability: "read"}); err != nil {
		t.Fatal(err)
	}
	operator := &store.Principal{Name: "operator2", TokenHash: teamTokenHash("dot_operator_secret")}
	if err := ms.CreatePrincipal(context.Background(), operator); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.CreateMembership(context.Background(), &store.Membership{PrincipalID: operator.ID, WorkspaceID: "ws1", Capability: "operate"}); err != nil {
		t.Fatal(err)
	}
	srv := New(ms, WithAPIToken("operator-token"), WithTeamMode(true), WithMeta(ServerMeta{Workspace: "ws1"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	return ms, mux, "dot_reader_secret", "dot_operator_secret"
}

func TestWorkspaceRetentionAPIAuthScopeAndValidation(t *testing.T) {
	ms, mux, readerToken, operatorToken := newRetentionFixture(t)
	request := func(method, path, token, body string) *httptest.ResponseRecorder {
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

	if rec := request(http.MethodGet, "/v1/workspace/retention?workspace=ws1", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", rec.Code)
	}
	// Read-only membership cannot read or write the operate-scoped setting.
	if rec := request(http.MethodGet, "/v1/workspace/retention?workspace=ws1", readerToken, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("reader get status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := request(http.MethodPut, "/v1/workspace/retention?workspace=ws1", readerToken, `{"retentionDays": 7}`); rec.Code != http.StatusForbidden {
		t.Fatalf("reader put status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Operate membership can read the inherited default.
	rec := request(http.MethodGet, "/v1/workspace/retention?workspace=ws1", operatorToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("operator get status = %d body=%s", rec.Code, rec.Body.String())
	}
	var view WorkspaceRetentionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.WorkspaceID != "ws1" || view.RetentionDays != nil || view.EffectiveDays != store.DefaultRetentionDays || view.Source != "global-default" {
		t.Fatalf("inherited view = %+v", view)
	}

	// Set a workspace window.
	rec = request(http.MethodPut, "/v1/workspace/retention?workspace=ws1", operatorToken, `{"retentionDays": 7}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("operator put status = %d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.RetentionDays == nil || *view.RetentionDays != 7 || view.EffectiveDays != 7 || view.Source != "workspace" {
		t.Fatalf("set view = %+v", view)
	}
	stored, err := ms.GetWorkspace(context.Background(), "ws1")
	if err != nil || stored.RetentionDays == nil || *stored.RetentionDays != 7 {
		t.Fatalf("stored workspace = %+v err=%v", stored, err)
	}
	events, err := ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "settings.workspace.retention"})
	if err != nil || len(events.Events) != 1 || events.Events[0].Outcome != store.AuditOutcomeSuccess {
		t.Fatalf("retention audit events = %+v err=%v", events, err)
	}

	// Workspace resolution also works by name and via the meta default.
	if rec := request(http.MethodGet, "/v1/workspace/retention?workspace=ws1", operatorToken, ""); rec.Code != http.StatusOK {
		t.Fatalf("get by name status = %d", rec.Code)
	}
	if rec := request(http.MethodGet, "/v1/workspace/retention", operatorToken, ""); rec.Code != http.StatusOK {
		t.Fatalf("get via meta workspace status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Validation and unknown workspaces.
	for _, body := range []string{`{"retentionDays": 0}`, `{"retentionDays": -3}`, `{"retentionDays": 3651}`, `{"retentionDays": "x"}`} {
		if rec := request(http.MethodPut, "/v1/workspace/retention?workspace=ws1", operatorToken, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s status = %d, want 400", body, rec.Code)
		}
	}
	// The instance operator passes the scope check, so an unknown workspace is a 404.
	if rec := request(http.MethodGet, "/v1/workspace/retention?workspace=missing", "operator-token", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing workspace status = %d body=%s", rec.Code, rec.Body.String())
	}
	// A scoped member asking about another workspace is denied by scope first.
	if rec := request(http.MethodGet, "/v1/workspace/retention?workspace=missing", operatorToken, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("out-of-scope workspace status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Clearing with null restores the inherited default.
	rec = request(http.MethodPut, "/v1/workspace/retention?workspace=ws1", operatorToken, `{"retentionDays": null}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear status = %d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.RetentionDays != nil || view.Source != "global-default" {
		t.Fatalf("cleared view = %+v", view)
	}
}

type stubRetentionPruner struct {
	*MemStore
	lastOpts store.PruneOptions
}

func (s *stubRetentionPruner) PruneOldData(_ context.Context, opts store.PruneOptions) (*store.PruneReport, error) {
	s.lastOpts = opts
	return &store.PruneReport{
		DryRun:               !opts.Apply,
		Cutoff:               time.Now().UTC(),
		DeliveriesCount:      1,
		PatchesCleared:       2,
		RetentionMode:        "per-workspace",
		DefaultRetentionDays: opts.DefaultRetentionDays,
	}, nil
}

func TestPruneAPIPerWorkspaceDefaultAndExplicitOverride(t *testing.T) {
	ms := NewMemStore()
	stub := &stubRetentionPruner{MemStore: ms}
	srv := New(stub, WithAPIToken("operator-token"))
	mux := http.NewServeMux()
	srv.Mux(mux)
	request := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/admin/retention/prune", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer operator-token")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Omitted olderThan: per-workspace mode with the global default.
	rec := request(`{"apply": false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("default prune status = %d body=%s", rec.Code, rec.Body.String())
	}
	if stub.lastOpts.ExplicitOlderThan != nil || stub.lastOpts.DefaultRetentionDays != store.DefaultRetentionDays {
		t.Fatalf("default opts = %+v", stub.lastOpts)
	}
	var resp RetentionPruneResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.RetentionMode != "per-workspace" || resp.DefaultRetentionDays != store.DefaultRetentionDays {
		t.Fatalf("default response = %+v", resp)
	}

	// Explicit olderThan overrides every workspace setting.
	rec = request(`{"olderThan": "10d", "apply": true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("explicit prune status = %d body=%s", rec.Code, rec.Body.String())
	}
	if stub.lastOpts.ExplicitOlderThan == nil || *stub.lastOpts.ExplicitOlderThan != 10*24*time.Hour || !stub.lastOpts.Apply {
		t.Fatalf("explicit opts = %+v", stub.lastOpts)
	}

	// Sub-day explicit windows remain valid (pre-0019 behavior).
	rec = request(`{"olderThan": "1s"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("sub-day prune status = %d body=%s", rec.Code, rec.Body.String())
	}
	if stub.lastOpts.ExplicitOlderThan == nil || *stub.lastOpts.ExplicitOlderThan != time.Second {
		t.Fatalf("sub-day opts = %+v", stub.lastOpts)
	}

	// Invalid durations are rejected.
	for _, body := range []string{`{"olderThan": "nope"}`, `{"olderThan": "0d"}`, `{"olderThan": "-5d"}`} {
		if rec := request(body); rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s status = %d, want 400", body, rec.Code)
		}
	}

	// Stores without prune support keep the documented 409.
	plain := New(NewMemStore(), WithAPIToken("operator-token"))
	plainMux := http.NewServeMux()
	plain.Mux(plainMux)
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/retention/prune", strings.NewReader(`{"apply": false}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer operator-token")
	rec = httptest.NewRecorder()
	plainMux.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("memstore prune status = %d body=%s", rec.Code, rec.Body.String())
	}
}
