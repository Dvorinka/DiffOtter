package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/publish"
)

func doJSON(t *testing.T, method, url string, payload any) (*http.Response, []byte) {
	t.Helper()
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
	}
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp, buf.Bytes()
}

func TestDemoWorkspaceEndToEnd(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Version: "1.0.0", Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Meta reports sample data + shadow only.
	resp, body := get(t, ts.URL+"/v1/meta", nil)
	requireStatus(t, resp, 200)
	var meta ServerMeta
	if err := json.Unmarshal(body, &meta); err != nil {
		t.Fatalf("unmarshal meta: %v", err)
	}
	if !meta.SampleData || !meta.ShadowOnly || meta.Mode != "demo" {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	// Cross-workspace 403 check against restricted/secret-core.
	resp, _ = get(t, ts.URL+"/v1/repos/restricted/secret-core/pulls?workspace=shadow", nil)
	requireStatus(t, resp, 403)

	// Diff endpoint returns structured hunks & lines.
	resp, body = get(t, ts.URL+"/v1/snapshots/snap_pr42_head/diff", nil)
	requireStatus(t, resp, 200)
	var diff SnapshotDiff
	if err := json.Unmarshal(body, &diff); err != nil {
		t.Fatalf("unmarshal diff: %v", err)
	}
	if len(diff.Files) < 4 || !diff.Complete {
		t.Fatalf("unexpected diff files=%d complete=%t", len(diff.Files), diff.Complete)
	}
	multiHunkFile := false
	for _, f := range diff.Files {
		if f.Path == "internal/webhook/client.go" && len(f.Hunks) == 2 {
			multiHunkFile = true
		}
	}
	if !multiHunkFile {
		t.Fatalf("expected internal/webhook/client.go to have 2 hunks in demo diff: %+v", diff.Files)
	}

	// Suppressed finding carries its real suppression reason.
	resp, body = get(t, ts.URL+"/v1/runs/run_pr42_latest/findings?suppressed=true", nil)
	requireStatus(t, resp, 200)
	var fp FindingPage
	if err := json.Unmarshal(body, &fp); err != nil {
		t.Fatalf("unmarshal findings: %v", err)
	}
	if len(fp.Suppressed) != 1 || fp.Suppressed[0].Reason == "" {
		t.Fatalf("expected 1 suppressed finding with reason, got %+v", fp.Suppressed)
	}

	// Optimistic lock disposition update + 409 conflict + audit trail.
	findingID := fp.Findings[0].ID
	resp, _ = doJSON(t, http.MethodPatch, ts.URL+"/v1/findings/"+findingID, map[string]any{
		"disposition": "accepted", "note": "first", "actor": "alice", "expectedVersion": 99,
	})
	requireStatus(t, resp, 409)
	resp, body = doJSON(t, http.MethodPatch, ts.URL+"/v1/findings/"+findingID, map[string]any{
		"disposition": "accepted", "note": "verified", "actor": "alice", "expectedVersion": 1,
	})
	requireStatus(t, resp, 200)
	var updated Finding
	if err := json.Unmarshal(body, &updated); err != nil {
		t.Fatalf("unmarshal updated finding: %v", err)
	}
	if updated.Version != 2 || updated.Disposition != "accepted" {
		t.Fatalf("updated finding = %+v", updated)
	}
	resp, body = get(t, ts.URL+"/v1/findings/"+findingID+"/audits", nil)
	requireStatus(t, resp, 200)
	var audits FindingAuditList
	if err := json.Unmarshal(body, &audits); err != nil {
		t.Fatalf("unmarshal audits: %v", err)
	}
	if audits.Count != 1 || audits.Audits[0].NewDisposition != "accepted" {
		t.Fatalf("unexpected audits: %+v", audits)
	}

	// File review upsert.
	resp, _ = doJSON(t, http.MethodPut, ts.URL+"/v1/snapshots/snap_pr42_head/file-reviews", map[string]any{
		"path": "internal/webhook/client.go", "reviewed": true, "reviewer": "alice",
	})
	requireStatus(t, resp, 200)
	resp, body = get(t, ts.URL+"/v1/snapshots/snap_pr42_head/file-reviews", nil)
	requireStatus(t, resp, 200)
	var frs FileReviewList
	if err := json.Unmarshal(body, &frs); err != nil {
		t.Fatalf("unmarshal file reviews: %v", err)
	}
	if frs.Count != 1 || !frs.FileReviews[0].Reviewed {
		t.Fatalf("unexpected file reviews: %+v", frs)
	}

	// Inline note create & resolve.
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/snapshots/snap_pr42_head/notes", map[string]any{
		"path": "internal/webhook/client.go", "side": "new", "startLine": 23, "endLine": 23, "author": "alice", "body": "Disable skip verify",
	})
	requireStatus(t, resp, 201)
	var note ReviewNote
	if err := json.Unmarshal(body, &note); err != nil {
		t.Fatalf("unmarshal note: %v", err)
	}
	resp, body = doJSON(t, http.MethodPatch, ts.URL+"/v1/notes/"+note.ID, map[string]any{"resolved": true})
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &note); err != nil || !note.Resolved {
		t.Fatalf("expected resolved note, got %+v err=%v", note, err)
	}

	// Publish preview succeeds on completed run, conflicts on incomplete run.
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run_pr42_latest/publish-preview", map[string]any{"actor": "alice"})
	requireStatus(t, resp, 201)
	var intent PublishIntent
	if err := json.Unmarshal(body, &intent); err != nil {
		t.Fatalf("unmarshal intent: %v", err)
	}
	if intent.Mode != "preview" || intent.State != "previewed" {
		t.Fatalf("unexpected publish intent: %+v", intent)
	}
	// The preview body is the exact deterministic review body: conclusion,
	// change map, coverage, findings and exactly one marker.
	for _, want := range []string{
		"Findings are advisory; DiffOtter never approves or merges.",
		"## What changed",
		"**Coverage",
		"**Risk:",
		"internal/webhook/client.go",
	} {
		if !strings.Contains(intent.SummaryBody, want) {
			t.Errorf("preview body missing %q\n--- body ---\n%s", want, intent.SummaryBody)
		}
	}
	if n := strings.Count(intent.SummaryBody, "<!-- diffotter:run="); n != 1 {
		t.Errorf("preview marker count = %d, want exactly 1", n)
	}
	// The preview body is byte-for-byte identical to what the shared renderer
	// (and therefore a live publication) would produce for the same facts.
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
	rendered, renderedComments := publish.BuildReviewBody(publish.ReviewBodyInput{Run: pr42Run, Snapshot: pr42Snap, Repo: pr42Repo, Findings: pr42Findings})
	if intent.SummaryBody != rendered {
		t.Errorf("preview body differs from shared renderer output\n--- preview ---\n%s\n--- rendered ---\n%s", intent.SummaryBody, rendered)
	}
	if intent.InlineCount != len(renderedComments) {
		t.Errorf("preview inline count = %d, want %d", intent.InlineCount, len(renderedComments))
	}
	// Optional output policy customizes the exact preview and matches the
	// shared renderer run with the same parsed output policy.
	outputPolicyJSON := `{"schemaVersion":1,"output":{"tone":"concise","language":"en","prMessageTemplate":"Custom review for {{repo}} PR #{{pull_number}} ({{finding_count}} findings)","inlineCommentTemplate":"[{{severity}}] {{category}} {{path}}:{{line}} - {{message}}","pathInstructions":[{"pattern":"internal/webhook/*","instruction":"Verify timeout handling."},{"pattern":"other/*","instruction":"Unmatched."}],"sections":{"summary":true,"walkthrough":false,"mergeRisk":true,"preMergeChecks":true,"coverage":true,"findings":true,"suggestions":true,"finishingTouches":false}}}`
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run_pr42_latest/publish-preview", map[string]any{
		"actor": "alice", "policyJson": outputPolicyJSON,
	})
	requireStatus(t, resp, 201)
	var customIntent PublishIntent
	if err := json.Unmarshal(body, &customIntent); err != nil {
		t.Fatalf("unmarshal custom publish intent: %v", err)
	}
	for _, want := range []string{
		"Custom review for octo/payments-api PR #42 (",
		"## Review guidance", "- Tone: concise", "- Language: en",
		"## Summary", "## Merge risk", "## Pre-merge checks", "## Coverage", "## Findings", "## Suggestions",
		"## Path instructions", "internal/webhook/*", "matched `internal/webhook/client.go`",
	} {
		if !strings.Contains(customIntent.SummaryBody, want) {
			t.Errorf("custom preview missing %q\n%s", want, customIntent.SummaryBody)
		}
	}
	if strings.Contains(customIntent.SummaryBody, "## Walkthrough") || strings.Contains(customIntent.SummaryBody, "## Finishing touches") {
		t.Errorf("custom preview ignored disabled sections:\n%s", customIntent.SummaryBody)
	}
	if strings.Contains(customIntent.SummaryBody, "Unmatched.") {
		t.Errorf("custom preview leaked unmatched path instruction:\n%s", customIntent.SummaryBody)
	}
	if strings.Count(customIntent.SummaryBody, "<!-- diffotter:run=") != 1 {
		t.Errorf("custom preview marker count != 1")
	}
	parsedPolicy, err := policy.Parse([]byte(outputPolicyJSON))
	if err != nil {
		t.Fatalf("parse output policy: %v", err)
	}
	expectedBody, expectedComments := publish.BuildReviewBody(publish.ReviewBodyInput{
		Run: pr42Run, Snapshot: pr42Snap, Repo: pr42Repo, Findings: pr42Findings, Output: parsedPolicy.Output,
	})
	if customIntent.SummaryBody != expectedBody || customIntent.InlineCount != len(expectedComments) {
		t.Errorf("custom preview differs from shared renderer (inline %d vs %d)", customIntent.InlineCount, len(expectedComments))
	}
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run_pr42_latest/publish-preview", map[string]any{
		"actor": "alice", "policyJson": `{"schemaVersion":1,"output":{"prMessageTemplate":"{{unknown}}"}}`,
	})
	requireStatus(t, resp, 400)
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run_pr45_incomplete/publish-preview", map[string]any{"actor": "alice"})
	requireStatus(t, resp, 409)

	// Rerun creates a new completed run over the complete snapshot.
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/snapshots/snap_pr43_clean/runs", nil)
	requireStatus(t, resp, 201)
	var rerun Run
	if err := json.Unmarshal(body, &rerun); err != nil {
		t.Fatalf("unmarshal rerun: %v", err)
	}
	if rerun.State != StateCompleted || rerun.Verdict != VerdictClean {
		t.Fatalf("unexpected rerun: %+v", rerun)
	}

	// Policy analyzers and live validator.
	resp, body = get(t, ts.URL+"/v1/policy/analyzers", nil)
	requireStatus(t, resp, 200)
	var analyzers AnalyzerList
	if err := json.Unmarshal(body, &analyzers); err != nil || analyzers.Count < 6 {
		t.Fatalf("unexpected analyzers: %+v err=%v", analyzers, err)
	}
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/policy/validate", map[string]any{
		"policyJson":   `{"schemaVersion":1,"profile":"chill","failOn":"warning","suppressions":[{"category":"secret","path":"docs/*.md","reason":"fixture"}]}`,
		"testCategory": "secret",
		"testPath":     "docs/example.md",
	})
	requireStatus(t, resp, 200)
	var pvr PolicyValidateResponse
	if err := json.Unmarshal(body, &pvr); err != nil {
		t.Fatalf("unmarshal policy validate: %v", err)
	}
	if !pvr.Valid || pvr.Match == nil || !pvr.Match.Matched || pvr.Profile != "chill" ||
		pvr.ProfileSource != "policy" || pvr.FailOnSource != "policy" ||
		pvr.MinSeverity != "warning" || pvr.MinSeveritySource != "profile" {
		t.Fatalf("unexpected policy validation response: %+v", pvr)
	}
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/policy/validate", map[string]any{
		"policyJson": `{"schemaVersion":1,"profile":"loud"}`,
	})
	requireStatus(t, resp, 200)
	var badProfile PolicyValidateResponse
	if err := json.Unmarshal(body, &badProfile); err != nil || badProfile.Valid || len(badProfile.Errors) == 0 || !strings.Contains(badProfile.Errors[0], "profile") {
		t.Fatalf("unknown profile response: %+v err=%v", badProfile, err)
	}
	// Check that Go AST / file-aware analyzers are registered with scope.
	if analyzers.Count < 16 {
		t.Fatalf("expected >= 16 analyzers including Go AST and file-aware checks, got %d", analyzers.Count)
	}

	// Snapshot summary includes risk signals, subsystems, and cross-revision prior reviewed files.
	resp, body = get(t, ts.URL+"/v1/snapshots/snap_pr42_head/summary", nil)
	requireStatus(t, resp, 200)
	var summary SnapshotSummaryResponse
	if err := json.Unmarshal(body, &summary); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if summary.RiskLevel == "" || len(summary.Subsystems) == 0 || len(summary.Walkthrough) == 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	// Prior reviewed file continuity from older snapshot snap_pr42_prev -> snap_pr42_head.
	resp, _ = doJSON(t, http.MethodPut, ts.URL+"/v1/snapshots/snap_pr42_prev/file-reviews", map[string]any{
		"path": "internal/webhook/client.go", "reviewed": true, "reviewer": "alice",
	})
	requireStatus(t, resp, 200)
	resp, body = get(t, ts.URL+"/v1/snapshots/snap_pr42_head/summary", nil)
	requireStatus(t, resp, 200)
	if err := json.Unmarshal(body, &summary); err != nil || len(summary.PriorReviewedFiles) == 0 {
		t.Fatalf("expected prior reviewed file continuity, got %+v err=%v", summary.PriorReviewedFiles, err)
	}

	// Workspace digest returns live computed metrics and markdown summary.
	resp, body = get(t, ts.URL+"/v1/workspace/digest?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var digest WorkspaceDigest
	if err := json.Unmarshal(body, &digest); err != nil {
		t.Fatalf("unmarshal digest: %v", err)
	}
	if digest.TotalRepositories == 0 || digest.TotalRuns == 0 || digest.MarkdownSummary == "" {
		t.Fatalf("unexpected digest: %+v", digest)
	}
	if digest.Coverage.FilesSeen < digest.Coverage.FilesAnalyzed || len(digest.Trends) == 0 {
		t.Fatalf("digest coverage/trends missing: %+v", digest)
	}
	// Range filtering excludes runs outside the window and returns an explicit empty trend.
	resp, body = get(t, ts.URL+"/v1/workspace/digest?workspace=shadow&from=2030-01-01&to=2030-01-02", nil)
	requireStatus(t, resp, 200)
	var emptyDigest WorkspaceDigest
	if err := json.Unmarshal(body, &emptyDigest); err != nil {
		t.Fatalf("unmarshal filtered digest: %v", err)
	}
	if emptyDigest.TotalSnapshots != 0 || emptyDigest.TotalRuns != 0 || emptyDigest.TotalFindings != 0 ||
		len(emptyDigest.Trends) != 0 || emptyDigest.Coverage.FilesSeen != 0 || emptyDigest.From == "" || emptyDigest.To == "" {
		t.Fatalf("filtered digest = %+v", emptyDigest)
	}
	if strings.Contains(string(body), `"author"`) || strings.Contains(string(body), `"email"`) {
		t.Fatalf("digest must not expose per-person ranking fields: %s", string(body))
	}
	resp, _ = get(t, ts.URL+"/v1/workspace/digest?workspace=shadow&from=2030-01-02&to=2030-01-01", nil)
	requireStatus(t, resp, 400)
	resp, _ = get(t, ts.URL+"/v1/workspace/digest?workspace=shadow&from=nope", nil)
	requireStatus(t, resp, 400)

	// Learned rules propose -> approve -> revoke lifecycle + cross-workspace 403.
	resp, body = get(t, ts.URL+"/v1/policy/learnings?workspace=shadow", nil)
	requireStatus(t, resp, 200)
	var lrList LearnedRuleList
	if err := json.Unmarshal(body, &lrList); err != nil || lrList.Count < 2 {
		t.Fatalf("expected seeded learned rules, got %+v err=%v", lrList, err)
	}
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/policy/learnings?workspace=shadow", map[string]any{
		"category": "security", "pathPattern": "tests/*", "reason": "fixture test", "sourceFindingId": findingID, "proposedBy": "alice",
	})
	requireStatus(t, resp, 201)
	var createdRule LearnedRule
	if err := json.Unmarshal(body, &createdRule); err != nil {
		t.Fatalf("unmarshal created rule: %v", err)
	}
	resp, _ = doJSON(t, http.MethodPatch, ts.URL+"/v1/policy/learnings/"+createdRule.ID+"?workspace=other-ws", map[string]any{
		"status": "approved", "reviewedBy": "mallory",
	})
	requireStatus(t, resp, 403)
	resp, body = doJSON(t, http.MethodPatch, ts.URL+"/v1/policy/learnings/"+createdRule.ID+"?workspace=shadow", map[string]any{
		"status": "approved", "reviewedBy": "lead",
	})
	requireStatus(t, resp, 200)
	var approvedRule LearnedRule
	if err := json.Unmarshal(body, &approvedRule); err != nil || approvedRule.Status != "approved" {
		t.Fatalf("unexpected approved rule: %+v err=%v", approvedRule, err)
	}

	// Policy explain merges layered hierarchy.
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/policy/explain", map[string]any{
		"layers": []map[string]any{
			{"scope": "operator", "source": "org.json", "policyJson": `{"schemaVersion":1,"profile":"quiet","failOn":"error","suppressions":[{"category":"secret","path":"docs/*","reason":"org"}]}`},
			{"scope": "repository", "source": ".diffotter.json", "policyJson": `{"schemaVersion":1,"profile":"chill","failOn":"warning"}`},
		},
	})
	requireStatus(t, resp, 200)
	var explained PolicyExplainResponse
	if err := json.Unmarshal(body, &explained); err != nil || !explained.Valid || explained.FailOn != "warning" ||
		explained.FailOnSource != "repository:.diffotter.json" || explained.Profile != "chill" ||
		explained.ProfileSource != "repository:.diffotter.json" || explained.MinSeverity != "warning" ||
		explained.MinSeveritySource != "repository:.diffotter.json:profile.chill" ||
		len(explained.EffectiveSuppressions) != 1 || len(explained.Layers) != 2 ||
		explained.Layers[0].Profile != "quiet" || explained.Layers[1].Profile != "chill" ||
		explained.Layers[0].MinSeverity != "error" || explained.Layers[1].MinSeverity != "warning" {
		t.Fatalf("unexpected explain response: %+v err=%v", explained, err)
	}

	// Real pilot compare over JSONL ledgers.
	l1 := `{"schemaVersion":1,"kind":"pilot-ledger-row","caseId":"c1","engine":"diffotter","buildSha":"aaa","manifestDigest":"m1","case":{"repo":"octo/a","mode":"base","base":"b1","head":"h1","patchDigest":"p1"},"engineInput":{"scope":"offline","permissions":"none"},"result":{"state":"completed","verdict":"needs_attention","coverageFilesSeen":1,"coverageFilesAnalyzed":1,"suppressed":0,"evidenceRefs":[]},"ops":{"status":"pass","startedAt":"","finishedAt":"","durationMs":10,"attempts":1,"replayCommand":""},"cost":{"execMs":10,"basis":"provider","costKnown":true,"cost":0.01,"currency":"USD"},"decision":{"matched":1,"matchedFindings":[{"severity":"warning","category":"security","path":"a.go","side":"new","startLine":3,"endLine":3,"message":"m"}],"missed":[],"unexpected":[]}}`
	l2 := `{"schemaVersion":1,"kind":"pilot-ledger-row","caseId":"c1","engine":"baseline","buildSha":"bbb","manifestDigest":"m1","case":{"repo":"octo/a","mode":"base","base":"b1","head":"h1","patchDigest":"p1"},"engineInput":{"scope":"offline","permissions":"none"},"result":{"state":"completed","verdict":"needs_attention","coverageFilesSeen":1,"coverageFilesAnalyzed":1,"suppressed":0,"evidenceRefs":[]},"ops":{"status":"pass","startedAt":"","finishedAt":"","durationMs":15,"attempts":1,"replayCommand":""},"cost":{"execMs":15,"basis":"provider","costKnown":true,"cost":0.02,"currency":"USD"},"decision":{"matched":1,"matchedFindings":[{"severity":"warning","category":"security","path":"a.go","side":"new","startLine":3,"endLine":3,"message":"m"}],"missed":[],"unexpected":[]}}`
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/pilot/compare", map[string]any{
		"ledgers": []map[string]any{
			{"name": "diffotter.jsonl", "content": l1},
			{"name": "baseline.jsonl", "content": l2},
		},
	})
	requireStatus(t, resp, 200)
	if !bytes.Contains(body, []byte(`"matchedAllExact": 1`)) && !bytes.Contains(body, []byte(`"matchedAllExact":1`)) {
		t.Fatalf("unexpected pilot compare body: %s", string(body))
	}

	// Local refresh refuses demo mode with 409 Conflict.
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/local/refresh", nil)
	requireStatus(t, resp, 409)

	// Standalone Patch Workbench executes Go AST checks + custom policy suppression statelessly.
	samplePatch := "diff --git a/internal/db/q.go b/internal/db/q.go\n--- /dev/null\n+++ b/internal/db/q.go\n@@ -0,0 +1,5 @@\n+package db\n+func f(db any, id string) {\n+  _, _ = db.Query(\"SELECT * FROM u WHERE id=\" + id)\n+  _ = &http.Client{}\n+}\n"
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/review/patch", map[string]any{
		"patch":      samplePatch,
		"policyJson": `{"schemaVersion":1,"suppressions":[{"category":"reliability","path":"internal/db/q.go","reason":"sandbox"}]}`,
	})
	requireStatus(t, resp, 200)
	var prr PatchReviewResponse
	if err := json.Unmarshal(body, &prr); err != nil {
		t.Fatalf("unmarshal patch review: %v", err)
	}
	if len(prr.Result.Findings) != 1 || len(prr.Result.Suppressed) != 1 || !bytes.Contains([]byte(prr.SARIF), []byte(`"2.1.0"`)) || prr.Markdown == "" {
		t.Fatalf("unexpected patch review response: findings=%d suppressed=%d", len(prr.Result.Findings), len(prr.Result.Suppressed))
	}
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/review/patch", map[string]any{"patch": ""})
	requireStatus(t, resp, 400)
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/review/patch", map[string]any{"patch": samplePatch, "policyJson": `{"unknown":1}`})
	requireStatus(t, resp, 400)

	// Run export (SARIF, Markdown, JSON) + invalid format 400 + cross-workspace 403.
	for _, fmtName := range []string{"sarif", "markdown", "json"} {
		resp, body = get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format="+fmtName, nil)
		requireStatus(t, resp, 200)
		if len(body) == 0 || resp.Header.Get("Content-Disposition") == "" {
			t.Fatalf("export %s returned empty body or missing Content-Disposition", fmtName)
		}
	}
	resp, _ = get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format=xml", nil)
	requireStatus(t, resp, 400)
	resp, _ = get(t, ts.URL+"/v1/runs/run_pr42_latest/export?format=sarif&workspace=other-ws", nil)
	requireStatus(t, resp, 403)

	// Workbench opt-in docstring suggestions surface in JSON result and prompt export.
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/review/patch", map[string]any{
		"patch":      samplePatch,
		"policyJson": `{"schemaVersion":1,"docstrings":{"enabled":true}}`,
	})
	requireStatus(t, resp, 200)
	var docReview PatchReviewResponse
	if err := json.Unmarshal(body, &docReview); err != nil {
		t.Fatalf("unmarshal docstring patch review: %v", err)
	}
	if len(docReview.Result.Docstrings) != 1 || docReview.Result.Docstrings[0].Symbol != "f" ||
		docReview.Result.Docstrings[0].Language != "go" || !strings.Contains(docReview.Prompt, "Docstring Suggestions (human approval only)") {
		t.Fatalf("unexpected docstring review: %+v prompt=%q", docReview.Result.Docstrings, docReview.Prompt)
	}
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/review/patch", map[string]any{
		"patch": samplePatch,
	})
	requireStatus(t, resp, 200)
	var noDoc PatchReviewResponse
	if err := json.Unmarshal(body, &noDoc); err != nil || len(noDoc.Result.Docstrings) != 0 {
		t.Fatalf("default workbench leaked docstrings: %+v err=%v", noDoc.Result.Docstrings, err)
	}
}

func TestPublishPreviewDashboardLinkRequiresConfiguredAPIBaseURL(t *testing.T) {
	ms := NewDemoStore()
	cfgPath := t.TempDir() + "/config.json"
	if err := configstore.Write(cfgPath, configstore.Config{APIBaseURL: "https://diffotter.example"}); err != nil {
		t.Fatal(err)
	}
	srv := New(ms, WithConfigPath(cfgPath), WithMeta(ServerMeta{Mode: "demo", SampleData: true, ShadowOnly: true, Workspace: "shadow"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	resp, body := doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run_pr42_latest/publish-preview", map[string]any{"actor": "alice"})
	requireStatus(t, resp, 201)
	var intent PublishIntent
	if err := json.Unmarshal(body, &intent); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(intent.SummaryBody, "Review details (sign-in required): https://diffotter.example") {
		t.Fatalf("configured dashboard link missing from preview:\n%s", intent.SummaryBody)
	}
	if strings.Contains(intent.SummaryBody, "http://") && !strings.Contains(intent.SummaryBody, "sign-in required") {
		t.Fatalf("unexpected unsigned dashboard link:\n%s", intent.SummaryBody)
	}

	if err := configstore.Write(cfgPath, configstore.Config{}); err != nil {
		t.Fatal(err)
	}
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/v1/runs/run_pr42_latest/publish-preview", map[string]any{"actor": "alice"})
	requireStatus(t, resp, 201)
	if err := json.Unmarshal(body, &intent); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(intent.SummaryBody, "Review details (sign-in required):") {
		t.Fatalf("dashboard link emitted without apiBaseUrl:\n%s", intent.SummaryBody)
	}
}
