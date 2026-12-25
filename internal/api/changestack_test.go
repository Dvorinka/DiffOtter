package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

// newDemoServer builds the demo-mode server used by the change-stack API tests.
func newDemoServer(t *testing.T) *httptest.Server {
	t.Helper()
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func TestSummaryIncludesChangeStack(t *testing.T) {
	ts := newDemoServer(t)

	resp, body := get(t, ts.URL+"/v1/snapshots/snap_pr42_head/summary", nil)
	requireStatus(t, resp, 200)
	var summary SnapshotSummaryResponse
	if err := json.Unmarshal(body, &summary); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	stack := summary.ChangeStack
	if stack == nil {
		t.Fatalf("summary.changeStack is missing")
	}
	if err := review.ValidateChangeStack(stack); err != nil {
		t.Fatalf("summary changeStack invalid: %v", err)
	}
	if !stack.Complete {
		t.Errorf("demo snapshot is complete; stack.Complete = false")
	}
	if len(stack.Layers) == 0 {
		t.Fatalf("no layers in demo change stack")
	}
	// The demo patch touches runtime Go files, a web TSX file, a docs
	// fixture and a binary asset: every file grouped exactly once.
	seen := map[string]int{}
	for _, layer := range stack.Layers {
		for _, f := range layer.Files {
			seen[f.Path]++
		}
	}
	for _, want := range []string{
		"internal/webhook/client.go",
		"internal/auth/token_cache.go",
		"web/src/components/ReceiptBanner.tsx",
		"docs/fixtures/sample-token.md",
		"assets/receipt-logo.png",
	} {
		if seen[want] != 1 {
			t.Errorf("demo path %q grouped %d times, want 1 (all: %v)", want, seen[want], seen)
		}
	}
	// Layer order is fixed and increasing.
	last := 0
	for _, layer := range stack.Layers {
		if layer.Order <= last {
			t.Errorf("layer %q order %d not increasing", layer.ID, layer.Order)
		}
		last = layer.Order
		if layer.Summary == "" {
			t.Errorf("layer %q has no walkthrough summary", layer.ID)
		}
	}
	// Impact sections are present and explicit.
	impact := stack.Impact
	if impact.GoSymbols.Status == "" {
		t.Errorf("goSymbols status empty")
	}
	if impact.DirectDependents.Status != review.ChangeAnalysisNotAnalysed || impact.DirectDependents.Reason == "" {
		t.Errorf("stored snapshot must report direct dependents not_analysed with a reason: %+v", impact.DirectDependents)
	}
	if impact.BlastRadius.Summary == "" {
		t.Errorf("blast radius summary empty")
	}
	// The demo diff touches security-sensitive paths (webhook, auth).
	if len(impact.ConfigSecurity.SecurityPaths) == 0 {
		t.Errorf("expected security-sensitive paths in the demo diff")
	}
	// Explain lines are grounded with citations to changed paths.
	if len(stack.Explain) == 0 {
		t.Fatalf("no explain lines")
	}
	changed := map[string]bool{}
	for p := range seen {
		changed[p] = true
	}
	for _, line := range stack.Explain {
		for _, c := range line.Citations {
			if !changed[c.Path] {
				t.Errorf("citation %q is not a changed path", c.Path)
			}
		}
	}
}

func TestSummaryChangeStackDeterministic(t *testing.T) {
	ts := newDemoServer(t)
	_, first := get(t, ts.URL+"/v1/snapshots/snap_pr42_head/summary", nil)
	_, second := get(t, ts.URL+"/v1/snapshots/snap_pr42_head/summary", nil)
	var a, b SnapshotSummaryResponse
	if err := json.Unmarshal(first, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(second, &b); err != nil {
		t.Fatal(err)
	}
	aJSON, _ := json.Marshal(a.ChangeStack)
	bJSON, _ := json.Marshal(b.ChangeStack)
	if string(aJSON) != string(bJSON) {
		t.Errorf("change stack not deterministic across requests")
	}
}

func TestExportRunIncludesChangeStack(t *testing.T) {
	ts := newDemoServer(t)

	// JSON export carries the recomputed change stack.
	resp, body := get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format=json", nil)
	requireStatus(t, resp, 200)
	var result review.Result
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("unmarshal export: %v", err)
	}
	if result.ChangeStack == nil {
		t.Fatalf("export JSON changeStack is missing")
	}
	if err := review.Validate(result); err != nil {
		t.Fatalf("exported result invalid: %v", err)
	}
	if len(result.ChangeStack.Layers) == 0 {
		t.Errorf("export change stack has no layers")
	}
	if result.ChangeStack.Impact.DirectDependents.Status != review.ChangeAnalysisNotAnalysed {
		t.Errorf("export direct dependents = %q, want not_analysed (no local root)",
			result.ChangeStack.Impact.DirectDependents.Status)
	}

	// Markdown export renders the change stack section.
	resp, body = get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format=markdown", nil)
	requireStatus(t, resp, 200)
	if !strings.Contains(string(body), "## Change stack") {
		t.Errorf("markdown export missing the change stack section")
	}

	// Prompt export renders the change stack section.
	resp, body = get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format=prompt", nil)
	requireStatus(t, resp, 200)
	if !strings.Contains(string(body), "## Change Stack") {
		t.Errorf("prompt export missing the change stack section")
	}
}

func TestExportChangeStackMatchesSummary(t *testing.T) {
	ts := newDemoServer(t)
	_, sumBody := get(t, ts.URL+"/v1/snapshots/snap_pr42_head/summary", nil)
	_, expBody := get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format=json", nil)
	var summary SnapshotSummaryResponse
	var result review.Result
	if err := json.Unmarshal(sumBody, &summary); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(expBody, &result); err != nil {
		t.Fatal(err)
	}
	if summary.ChangeStack == nil || result.ChangeStack == nil {
		t.Fatalf("missing change stack(s)")
	}
	// Both derive from the same stored snapshot and findings through the
	// shared deterministic function, so the layer grouping must match.
	sumJSON, _ := json.Marshal(summary.ChangeStack.Layers)
	expJSON, _ := json.Marshal(result.ChangeStack.Layers)
	if string(sumJSON) != string(expJSON) {
		t.Errorf("summary and export layers differ:\nsummary: %s\nexport: %s", sumJSON, expJSON)
	}
}
