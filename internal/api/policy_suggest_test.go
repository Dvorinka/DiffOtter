package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func writeSuggestionFixture(t *testing.T, root string) {
	t.Helper()
	files := map[string]string{
		"main.go":                  "package main\n",
		"main_test.go":             "package main\n",
		".github/workflows/ci.yml": "name: ci\n",
		"AGENTS.md":                "# Agents\n",
		"docs/guide.md":            "# Guide\n",
	}
	for rel, data := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func newLocalSuggestionServer(t *testing.T, root string) (*Server, *MemStore, http.Handler) {
	t.Helper()
	ms := NewMemStore()
	srv := New(ms, WithMeta(ServerMeta{
		Mode: "local", Workspace: "local", Version: "test", LocalRoot: root, ShadowOnly: true,
	}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	return srv, ms, mux
}

func serveSuggestionRequest(mux http.Handler, method, path, body, remoteAddr string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.RemoteAddr = remoteAddr
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

const loopbackAddr = "127.0.0.1:43210"

func TestPolicySuggestionRouteCapabilities(t *testing.T) {
	srv := New(NewMemStore())
	caps := make(map[string]capability)
	for _, route := range srv.routeTable() {
		caps[route.pattern] = route.capability
	}
	if caps["GET /v1/policy/suggestions"] != capabilityRead {
		t.Fatalf("suggestions capability = %q", caps["GET /v1/policy/suggestions"])
	}
	if caps["POST /v1/policy/suggestions/apply"] != capabilityOperate {
		t.Fatalf("apply capability = %q", caps["POST /v1/policy/suggestions/apply"])
	}
}

func TestPolicySuggestionsUnavailableOutsideLocalMode(t *testing.T) {
	// Demo mode never reads the filesystem.
	ms := NewMemStore()
	demo := New(ms, WithMeta(ServerMeta{Mode: "demo", Workspace: "shadow", Version: "test", SampleData: true}))
	mux := http.NewServeMux()
	demo.Mux(mux)
	rec := serveSuggestionRequest(mux, http.MethodGet, "/v1/policy/suggestions", "", loopbackAddr)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "local mode") {
		t.Fatalf("demo status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Postgres/team mode: a read-capability principal passes the route
	// capability check but the handler still refuses filesystem inspection.
	teamMS := NewMemStore()
	principal := &store.Principal{Name: "erin", TokenHash: teamTokenHash("dot_erin_secret")}
	if err := teamMS.CreatePrincipal(context.Background(), principal); err != nil {
		t.Fatal(err)
	}
	if _, err := teamMS.CreateMembership(context.Background(), &store.Membership{
		PrincipalID: principal.ID, WorkspaceID: "ws1", Capability: "read",
	}); err != nil {
		t.Fatal(err)
	}
	team := New(teamMS, WithAPIToken("operator-token"), WithTeamMode(true),
		WithMeta(ServerMeta{Mode: "postgres", Workspace: "shadow", Version: "test"}))
	teamMux := http.NewServeMux()
	team.Mux(teamMux)

	req := httptest.NewRequest(http.MethodGet, "/v1/policy/suggestions", nil)
	req.RemoteAddr = loopbackAddr
	req.Header.Set("Authorization", "Bearer dot_erin_secret")
	rec = httptest.NewRecorder()
	teamMux.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("team read status = %d body=%s", rec.Code, rec.Body.String())
	}

	// The apply route requires the operate capability: a read-only principal
	// is denied by the route wrapper before any handler logic runs.
	req = httptest.NewRequest(http.MethodPost, "/v1/policy/suggestions/apply", strings.NewReader(`{"confirm":true}`))
	req.RemoteAddr = loopbackAddr
	req.Header.Set("Authorization", "Bearer dot_erin_secret")
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	teamMux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("team apply status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPolicySuggestionsRefusesNonLoopback(t *testing.T) {
	root := t.TempDir()
	writeSuggestionFixture(t, root)
	_, _, mux := newLocalSuggestionServer(t, root)
	rec := serveSuggestionRequest(mux, http.MethodGet, "/v1/policy/suggestions", "", "203.0.113.9:1234")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "loopback") {
		t.Fatalf("non-loopback status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = serveSuggestionRequest(mux, http.MethodPost, "/v1/policy/suggestions/apply", `{"confirm":true}`, "203.0.113.9:1234")
	if rec.Code != http.StatusConflict {
		t.Fatalf("non-loopback apply status = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, statErr := os.Stat(filepath.Join(root, policy.FileName)); !os.IsNotExist(statErr) {
		t.Fatalf("non-loopback apply wrote a file: %v", statErr)
	}
}

func TestPolicySuggestionsPreviewNeverWrites(t *testing.T) {
	root := t.TempDir()
	writeSuggestionFixture(t, root)
	_, _, mux := newLocalSuggestionServer(t, root)
	rec := serveSuggestionRequest(mux, http.MethodGet, "/v1/policy/suggestions", "", loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp PolicySuggestionsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Available || resp.SuggestedProfile != policy.ProfileAssertive {
		t.Fatalf("resp = %+v", resp)
	}
	if resp.NoOp {
		t.Fatal("expected changes on a repo without a policy")
	}
	if len(resp.Settings) == 0 || len(resp.GuidelineFiles) == 0 || len(resp.Languages) == 0 {
		t.Fatalf("resp = %+v", resp)
	}
	for _, s := range resp.Settings {
		if s.Source == "" || s.Explanation == "" {
			t.Fatalf("setting missing source/explanation: %+v", s)
		}
	}
	if resp.MergedPolicyJSON == "" || !strings.Contains(resp.MergedPolicyJSON, "assertive") {
		t.Fatalf("mergedPolicyJson = %q", resp.MergedPolicyJSON)
	}
	if len(resp.Layers) != 1 || resp.Layers[0].Scope != "built-in" {
		t.Fatalf("layers = %+v", resp.Layers)
	}
	if resp.EffectiveFailOn != "none" || resp.EffectiveProfileSource != "built-in" {
		t.Fatalf("effective = %q/%q", resp.EffectiveFailOn, resp.EffectiveProfileSource)
	}
	if _, statErr := os.Stat(filepath.Join(root, policy.FileName)); !os.IsNotExist(statErr) {
		t.Fatalf("preview wrote a policy file: %v", statErr)
	}
}

func TestPolicySuggestionsApplyConfirmationValidationAndAudit(t *testing.T) {
	root := t.TempDir()
	writeSuggestionFixture(t, root)
	_, ms, mux := newLocalSuggestionServer(t, root)

	// Missing confirmation is refused with 400 and writes nothing.
	rec := serveSuggestionRequest(mux, http.MethodPost, "/v1/policy/suggestions/apply", `{"confirm":false}`, loopbackAddr)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "confirm") {
		t.Fatalf("unconfirmed status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = serveSuggestionRequest(mux, http.MethodPost, "/v1/policy/suggestions/apply", `{}`, loopbackAddr)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty body status = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, statErr := os.Stat(filepath.Join(root, policy.FileName)); !os.IsNotExist(statErr) {
		t.Fatalf("unconfirmed apply wrote a file: %v", statErr)
	}

	// Confirmed apply writes an valid merged policy and records audit.
	rec = serveSuggestionRequest(mux, http.MethodPost, "/v1/policy/suggestions/apply", `{"confirm":true}`, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("apply status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp PolicySuggestionsApplyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Applied || resp.NoOp || resp.PolicyPath != policy.FileName || !strings.HasPrefix(resp.PolicyRevision, "policy_") {
		t.Fatalf("apply resp = %+v", resp)
	}
	loaded, err := policy.Load(filepath.Join(root, policy.FileName))
	if err != nil {
		t.Fatalf("applied policy invalid: %v", err)
	}
	if loaded.Profile != policy.ProfileAssertive {
		t.Fatalf("applied profile = %q", loaded.Profile)
	}

	events, err := ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "settings.policy.apply"})
	if err != nil || len(events.Events) == 0 {
		t.Fatalf("audit events = %+v err=%v", events, err)
	}
	var success, refused int
	for _, e := range events.Events {
		switch e.Outcome {
		case store.AuditOutcomeSuccess:
			success++
		case store.AuditOutcomeFailure:
			refused++
		}
		if e.TargetType != "policy" || e.TargetID != policy.FileName {
			t.Fatalf("audit target = %q/%q", e.TargetType, e.TargetID)
		}
	}
	if success != 1 || refused != 2 {
		t.Fatalf("audit outcomes success=%d refused=%d (want 1/2)", success, refused)
	}

	// Re-applying is a refused no-op conflict.
	rec = serveSuggestionRequest(mux, http.MethodPost, "/v1/policy/suggestions/apply", `{"confirm":true}`, loopbackAddr)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "nothing to apply") {
		t.Fatalf("re-apply status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPolicySuggestionsApplyMergesExistingAndRefusesInvalid(t *testing.T) {
	root := t.TempDir()
	writeSuggestionFixture(t, root)
	existing := `{
  "schemaVersion": 1,
  "profile": "quiet",
  "output": {
    "pathInstructions": [
      {"pattern": "docs/*.md", "instruction": "custom docs instruction"}
    ]
  }
}`
	if err := os.WriteFile(filepath.Join(root, policy.FileName), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, mux := newLocalSuggestionServer(t, root)

	rec := serveSuggestionRequest(mux, http.MethodGet, "/v1/policy/suggestions", "", loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status = %d body=%s", rec.Code, rec.Body.String())
	}
	var preview PolicySuggestionsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.ExistingPolicyPath != policy.FileName {
		t.Fatalf("existingPolicyPath = %q", preview.ExistingPolicyPath)
	}
	statuses := make(map[string]string)
	for _, s := range preview.Settings {
		statuses[s.Setting] = s.Status
	}
	if statuses["profile"] != "kept-existing" || statuses["output.pathInstructions[docs/*.md]"] != "already-present" {
		t.Fatalf("statuses = %v", statuses)
	}
	if len(preview.Layers) != 2 || preview.EffectiveProfile != policy.ProfileQuiet {
		t.Fatalf("layers/effective = %+v / %q", preview.Layers, preview.EffectiveProfile)
	}

	rec = serveSuggestionRequest(mux, http.MethodPost, "/v1/policy/suggestions/apply", `{"confirm":true}`, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("apply status = %d body=%s", rec.Code, rec.Body.String())
	}
	loaded, err := policy.Load(filepath.Join(root, policy.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Profile != policy.ProfileQuiet {
		t.Fatalf("existing profile overridden: %q", loaded.Profile)
	}
	foundCustom := false
	for _, pi := range loaded.Output.PathInstructions {
		if pi.Pattern == "docs/*.md" && pi.Instruction == "custom docs instruction" {
			foundCustom = true
		}
	}
	if !foundCustom {
		t.Fatalf("existing instruction not preserved: %+v", loaded.Output.PathInstructions)
	}

	// An invalid existing policy is reported in preview and refuses apply.
	root2 := t.TempDir()
	writeSuggestionFixture(t, root2)
	if err := os.WriteFile(filepath.Join(root2, policy.FileName), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, mux2 := newLocalSuggestionServer(t, root2)
	rec = serveSuggestionRequest(mux2, http.MethodGet, "/v1/policy/suggestions", "", loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status = %d", rec.Code)
	}
	var preview2 PolicySuggestionsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &preview2); err != nil {
		t.Fatal(err)
	}
	if preview2.ExistingPolicyError == "" {
		t.Fatal("expected existingPolicyError")
	}
	rec = serveSuggestionRequest(mux2, http.MethodPost, "/v1/policy/suggestions/apply", `{"confirm":true}`, loopbackAddr)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "invalid") {
		t.Fatalf("apply with invalid existing status = %d body=%s", rec.Code, rec.Body.String())
	}
	raw, err := os.ReadFile(filepath.Join(root2, policy.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "{bad" {
		t.Fatalf("invalid existing policy modified: %q", raw)
	}
}
