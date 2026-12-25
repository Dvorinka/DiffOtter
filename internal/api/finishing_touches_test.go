package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/handoff"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

// TestRunFinishingTouchesExposed verifies the additive finishingTouches field
// on the Run wire type, the JSON export, and the handoff bundle.
func TestRunFinishingTouchesExposed(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// The demo seed configures finishingTouches on the PR42 run: at least one
	// available patch recipe and one available prompt recipe.
	resp, body := get(t, ts.URL+"/v1/runs/run_pr42_latest", nil)
	requireStatus(t, resp, 200)
	var run Run
	if err := json.Unmarshal(body, &run); err != nil {
		t.Fatalf("unmarshal run: %v", err)
	}
	if len(run.FinishingTouches) < 2 {
		t.Fatalf("expected at least 2 finishing touches on demo run, got %d", len(run.FinishingTouches))
	}
	var hasPatch, hasPrompt bool
	for _, ft := range run.FinishingTouches {
		if ft.Status != review.FinishingTouchStatusAvailable {
			continue
		}
		switch ft.Kind {
		case review.FinishingTouchKindPatch:
			hasPatch = true
			if len(ft.PatchHunks) == 0 {
				t.Errorf("available patch recipe %q has no hunks", ft.Name)
			}
		case review.FinishingTouchKindPrompt:
			hasPrompt = true
			if ft.PromptText == "" {
				t.Errorf("available prompt recipe %q has no prompt text", ft.Name)
			}
		}
	}
	if !hasPatch || !hasPrompt {
		t.Fatalf("demo run must have an available patch and an available prompt recipe: patch=%t prompt=%t", hasPatch, hasPrompt)
	}

	// JSON export includes finishingTouches from the stored run.
	resp, body = get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format=json", nil)
	requireStatus(t, resp, 200)
	var exportResult review.Result
	if err := json.Unmarshal(body, &exportResult); err != nil {
		t.Fatalf("unmarshal export: %v", err)
	}
	if len(exportResult.FinishingTouches) != len(run.FinishingTouches) {
		t.Fatalf("export finishing touches = %d, run has %d", len(exportResult.FinishingTouches), len(run.FinishingTouches))
	}

	// Markdown export renders the finishing touches section.
	resp, body = get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format=markdown", nil)
	requireStatus(t, resp, 200)
	if !strings.Contains(string(body), "Finishing") {
		t.Errorf("markdown export missing finishing touches section")
	}

	// Handoff bundle includes finishingTouches when the run has accepted findings.
	resp, body = get(t, ts.URL+"/v1/runs/run_pr42_latest/findings?limit=100", nil)
	requireStatus(t, resp, 200)
	var page FindingPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("unmarshal findings: %v", err)
	}
	if len(page.Findings) == 0 {
		t.Fatal("demo store has no findings on run_pr42_latest")
	}
	target := page.Findings[0]
	resp, _ = doJSON(t, http.MethodPatch, ts.URL+"/v1/findings/"+target.ID, map[string]any{
		"disposition":     "accepted",
		"note":            "confirmed issue",
		"expectedVersion": target.Version,
	})
	requireStatus(t, resp, 200)

	resp, body = get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format=handoff", nil)
	requireStatus(t, resp, 200)
	bundle, err := handoff.Decode(body)
	if err != nil {
		t.Fatalf("decode handoff bundle: %v", err)
	}
	if len(bundle.FinishingTouches) == 0 {
		t.Fatal("handoff bundle missing finishing touches")
	}
	// The digest covers the finishing touches: tampering must fail verification.
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	raw["finishingTouches"] = []any{}
	tampered, _ := json.Marshal(raw)
	if _, err := handoff.Decode(tampered); err == nil {
		t.Fatal("tampered bundle with removed finishing touches must fail digest verification")
	}
}

// TestRunFinishingTouchesDefaultEmpty verifies runs without configured recipes
// return an empty/omitted finishingTouches field.
func TestRunFinishingTouchesDefaultEmpty(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// run_pr43_clean uses the same demo policy but its snapshot has no trailing
	// whitespace or import lines; more importantly, runs constructed directly
	// (not via the engine) carry no finishing touches.
	resp, body := get(t, ts.URL+"/v1/runs/run_pr43_clean", nil)
	requireStatus(t, resp, 200)
	var run Run
	if err := json.Unmarshal(body, &run); err != nil {
		t.Fatalf("unmarshal run: %v", err)
	}
	if len(run.FinishingTouches) != 0 {
		t.Fatalf("expected no finishing touches on run_pr43_clean, got %d", len(run.FinishingTouches))
	}

	// JSON export of a run without recipes omits the field.
	resp, body = get(t, ts.URL+"/v1/runs/run_pr43_clean/export?format=json", nil)
	requireStatus(t, resp, 200)
	if strings.Contains(string(body), "finishingTouches") {
		t.Errorf("json export of run without recipes must omit finishingTouches")
	}
}

// TestPublishPreviewFinishingTouches verifies the custom publish body renders
// real stored recipes when the finishingTouches section is enabled, and keeps
// the placeholder when the run has none.
func TestPublishPreviewFinishingTouches(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Custom output policy with the finishingTouches section enabled.
	policyJSON := `{"schemaVersion":1,"output":{"sections":{"finishingTouches":true}}}`

	// The demo PR42 run has stored finishing-touch recipes: the custom body
	// must render them instead of the placeholder.
	resp, body := doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run_pr42_latest/publish-preview", map[string]any{
		"actor": "alice", "policyJson": policyJSON,
	})
	requireStatus(t, resp, 201)
	var intent PublishIntent
	if err := json.Unmarshal(body, &intent); err != nil {
		t.Fatalf("unmarshal intent: %v", err)
	}
	if !strings.Contains(intent.SummaryBody, "## Finishing touches") {
		t.Fatalf("custom preview missing finishing touches section:\n%s", intent.SummaryBody)
	}
	if strings.Contains(intent.SummaryBody, "No finishing-touch recipes") {
		t.Errorf("custom preview shows placeholder despite stored recipes:\n%s", intent.SummaryBody)
	}
	if !strings.Contains(intent.SummaryBody, "Human approval only") {
		t.Errorf("custom preview missing human-approval-only wording:\n%s", intent.SummaryBody)
	}
	// The preview must match the shared renderer given the same stored facts.
	pr42Run, err := ms.GetRun(context.Background(), "run_pr42_latest")
	if err != nil {
		t.Fatal(err)
	}
	pr42Snap, err := ms.GetSnapshot(context.Background(), pr42Run.SnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	pr42Repo, err := ms.GetRepository(context.Background(), pr42Snap.RepositoryID)
	if err != nil {
		t.Fatal(err)
	}
	pr42Findings, err := ms.ListFindings(context.Background(), pr42Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	parsedPolicy, err := policy.Parse([]byte(policyJSON))
	if err != nil {
		t.Fatalf("parse policy: %v", err)
	}
	expectedBody, _ := publish.BuildReviewBody(publish.ReviewBodyInput{
		Run: pr42Run, Snapshot: pr42Snap, Repo: pr42Repo, Findings: pr42Findings,
		Output: parsedPolicy.Output, FinishingTouches: pr42Run.FinishingTouches,
	})
	if intent.SummaryBody != expectedBody {
		t.Errorf("preview body differs from shared renderer\n--- preview ---\n%s\n--- rendered ---\n%s", intent.SummaryBody, expectedBody)
	}

	// A run without stored recipes keeps the placeholder message.
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run_pr43_clean/publish-preview", map[string]any{
		"actor": "alice", "policyJson": policyJSON,
	})
	requireStatus(t, resp, 201)
	var cleanIntent PublishIntent
	if err := json.Unmarshal(body, &cleanIntent); err != nil {
		t.Fatalf("unmarshal clean intent: %v", err)
	}
	if !strings.Contains(cleanIntent.SummaryBody, "## Finishing touches") {
		t.Fatalf("clean run custom preview missing finishing touches section:\n%s", cleanIntent.SummaryBody)
	}
	if !strings.Contains(cleanIntent.SummaryBody, "No finishing-touch recipes configured") {
		t.Errorf("clean run custom preview must show the placeholder:\n%s", cleanIntent.SummaryBody)
	}

	// Default preview (no custom output policy) is unchanged by finishing touches.
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run_pr42_latest/publish-preview", map[string]any{"actor": "alice"})
	requireStatus(t, resp, 201)
	var defaultIntent PublishIntent
	if err := json.Unmarshal(body, &defaultIntent); err != nil {
		t.Fatalf("unmarshal default intent: %v", err)
	}
	if strings.Contains(defaultIntent.SummaryBody, "## Finishing touches") {
		t.Errorf("default preview must not render the custom finishing touches section:\n%s", defaultIntent.SummaryBody)
	}
}
