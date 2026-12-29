package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestOverviewExtendedCLIRunsAndCounts(t *testing.T) {
	ds := NewDemoStore()
	srv := New(ds, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Workspace: "shadow", Version: "2.3.1"}))
	mux := http.NewServeMux()
	srv.Mux(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/overview?workspace=shadow", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/overview = %d: %s", rec.Code, rec.Body.String())
	}
	var ov store.OverviewPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil {
		t.Fatalf("unmarshal overview: %v", err)
	}
	if len(ov.CLIRuns) < 2 {
		t.Fatalf("expected >= 2 demo CLI runs, got %d (%+v)", len(ov.CLIRuns), ov.CLIRuns)
	}
	for _, cr := range ov.CLIRuns {
		if cr.Source != "cli" || cr.PRState != "local" || cr.LinesChanged <= 0 {
			t.Fatalf("unexpected CLI run row: %+v", cr)
		}
	}
	if ov.ReviewedTodayCount == 0 || ov.NeedsAttentionCount == 0 {
		t.Fatalf("expected non-zero day/attention counters: today=%d skipped=%d attention=%d", ov.ReviewedTodayCount, ov.SkippedCount, ov.NeedsAttentionCount)
	}
	foundLines := false
	for _, pr := range ov.PRs {
		if pr.Source != "pr" || pr.PRState == "" {
			t.Fatalf("PR row missing source/prState: %+v", pr)
		}
		if pr.PullNumber == 42 && pr.LinesChanged > 0 && pr.ReviewedToday {
			foundLines = true
		}
	}
	if !foundLines {
		t.Fatal("expected PR #42 to carry linesChanged > 0 and reviewedToday=true")
	}
}

func TestCockpitEndpointDemoEmptyAndValidation(t *testing.T) {
	// Demo store populated telemetry.
	ds := NewDemoStore()
	srv := New(ds, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Workspace: "shadow", Version: "2.3.1"}))
	mux := http.NewServeMux()
	srv.Mux(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/workspace/cockpit?workspace=shadow&days=15", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/workspace/cockpit = %d: %s", rec.Code, rec.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal cockpit raw: %v", err)
	}
	for _, key := range []string{
		"workspace", "days", "implementationRate", "suggestionsSent", "suggestionsImplemented",
		"prsProcessed", "prevPrsProcessed", "negativeVotes", "criticalUnaddressed",
		"weeklyTrend", "byCategory", "bySeverity", "negativeByCategory",
		"productivity", "hotspots", "debtItems", "deliveredAsAsked", "learningStatus",
	} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("cockpit response missing required key %q", key)
		}
	}
	var cp store.CockpitPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &cp); err != nil {
		t.Fatalf("unmarshal cockpit typed: %v", err)
	}
	if cp.PRsProcessed == 0 || cp.PrevPRsProcessed == 0 || cp.SuggestionsSent == 0 || cp.SuggestionsImplemented == 0 || cp.NegativeVotes == 0 || cp.NegativeVoteRate == nil {
		t.Fatalf("expected rich demo cockpit metrics: %+v", cp)
	}
	if len(cp.WeeklyTrend) == 0 || len(cp.ByCategory) == 0 || len(cp.BySeverity) == 0 || len(cp.NegativeByCategory) == 0 || len(cp.Hotspots) == 0 || len(cp.DebtItems) == 0 || len(cp.DeliveredAsAsked) == 0 {
		t.Fatalf("expected non-empty demo cockpit collections: trend=%d cat=%d sev=%d neg=%d hot=%d debt=%d del=%d",
			len(cp.WeeklyTrend), len(cp.ByCategory), len(cp.BySeverity), len(cp.NegativeByCategory), len(cp.Hotspots), len(cp.DebtItems), len(cp.DeliveredAsAsked))
	}

	// Project filter for unknown project returns honest zeros.
	recUnknown := httptest.NewRecorder()
	mux.ServeHTTP(recUnknown, httptest.NewRequest(http.MethodGet, "/v1/workspace/cockpit?workspace=shadow&project=no-such/repo&days=15", nil))
	if recUnknown.Code != http.StatusOK {
		t.Fatalf("unknown project cockpit = %d", recUnknown.Code)
	}
	var emptyCP store.CockpitPayload
	if err := json.Unmarshal(recUnknown.Body.Bytes(), &emptyCP); err != nil {
		t.Fatal(err)
	}
	if emptyCP.PRsProcessed != 0 || emptyCP.NegativeVoteRate != nil || emptyCP.Productivity.DeployFreqTier != "Needs data" {
		t.Fatalf("unknown project must return honest empty cockpit: %+v", emptyCP)
	}

	// Invalid days values return 400.
	for _, bad := range []string{"0", "366", "abc"} {
		badRec := httptest.NewRecorder()
		mux.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, "/v1/workspace/cockpit?days="+bad, nil))
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("days=%s expected 400, got %d", bad, badRec.Code)
		}
	}

	// Empty MemStore omits negativeVoteRate and returns Needs data tiers.
	es := NewMemStore()
	esrv := New(es, WithMeta(ServerMeta{Mode: "local", Workspace: "shadow", Version: "2.3.1"}))
	emux := http.NewServeMux()
	esrv.Mux(emux)
	erec := httptest.NewRecorder()
	emux.ServeHTTP(erec, httptest.NewRequest(http.MethodGet, "/v1/workspace/cockpit?workspace=shadow", nil))
	if erec.Code != http.StatusOK || strings.Contains(erec.Body.String(), `"negativeVoteRate"`) {
		t.Fatalf("empty cockpit unexpected (%d): %s", erec.Code, erec.Body.String())
	}
}

func TestProviderPresetsAndLearnFromReviewsAPI(t *testing.T) {
	ds := NewDemoStore()
	srv := New(ds, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Workspace: "shadow", Version: "2.3.1"}))
	mux := http.NewServeMux()
	srv.Mux(mux)

	// Provider presets: all 6 protocols, zero hardcoded :free model lists.
	prec := httptest.NewRecorder()
	mux.ServeHTTP(prec, httptest.NewRequest(http.MethodGet, "/v1/providers/presets", nil))
	if prec.Code != http.StatusOK {
		t.Fatalf("GET /v1/providers/presets = %d: %s", prec.Code, prec.Body.String())
	}
	if strings.Contains(prec.Body.String(), ":free") {
		t.Fatalf("presets must not hardcode :free model lists: %s", prec.Body.String())
	}
	for _, proto := range []string{"openai_chat", "openai_responses", "anthropic", "gemini", "ollama", "local_command"} {
		if !strings.Contains(prec.Body.String(), `"`+proto+`"`) {
			t.Fatalf("presets missing protocol %q", proto)
		}
	}

	// Dry-run learning does not persist rules.
	dryReq := httptest.NewRequest(http.MethodPost, "/v1/rules/learn-from-reviews?workspace=shadow", bytes.NewBufferString(`{"windowDays":90,"dryRun":true}`))
	dryReq.Header.Set("Content-Type", "application/json")
	dryRec := httptest.NewRecorder()
	mux.ServeHTTP(dryRec, dryReq)
	if dryRec.Code != http.StatusOK {
		t.Fatalf("POST learn dryRun = %d: %s", dryRec.Code, dryRec.Body.String())
	}
	var dryResp struct {
		Candidates []map[string]any `json:"candidates"`
		Drafted    []map[string]any `json:"drafted"`
	}
	if err := json.Unmarshal(dryRec.Body.Bytes(), &dryResp); err != nil {
		t.Fatal(err)
	}
	if len(dryResp.Candidates) == 0 || len(dryResp.Drafted) != 0 {
		t.Fatalf("dryRun should return candidates without drafting: %+v", dryResp)
	}

	// Persist learned shadow_only rules, then verify idempotency on second call.
	req := httptest.NewRequest(http.MethodPost, "/v1/rules/learn-from-reviews?workspace=shadow&repository=octo/payments-api", bytes.NewBufferString(`{"windowDays":90,"excludedAuthors":["dan"]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST learn = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Drafted []store.CustomRule `json:"drafted"`
		Summary struct {
			ExcludedSkipped int `json:"excludedSkipped"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Drafted) == 0 || resp.Summary.ExcludedSkipped == 0 {
		t.Fatalf("expected drafted rules and excludedSkipped > 0: %+v", resp)
	}
	for _, r := range resp.Drafted {
		if r.Mode != "shadow_only" || r.Enabled || r.Source != "learned_reviews" {
			t.Fatalf("learned rule must be disabled shadow_only: %+v", r)
		}
	}

	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/v1/rules/learn-from-reviews?workspace=shadow&repository=octo/payments-api", bytes.NewBufferString(`{"windowDays":90,"excludedAuthors":["dan"]}`))
	req2.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second POST learn = %d", rec2.Code)
	}
	var resp2 struct {
		Drafted []store.CustomRule `json:"drafted"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &resp2)
	if len(resp2.Drafted) != 0 {
		t.Fatalf("expected idempotent second run to draft 0 duplicates, got %d", len(resp2.Drafted))
	}
}
