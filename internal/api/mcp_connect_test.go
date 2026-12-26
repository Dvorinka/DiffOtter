package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/mcpcore"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

type apiToolEnvelope struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent map[string]any `json:"structuredContent"`
	IsError           bool           `json:"isError"`
}

func apiMCPResult(t *testing.T, body []byte) (apiToolEnvelope, map[string]any, *mcpcore.Error) {
	t.Helper()
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *mcpcore.Error  `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode MCP response: %v\n%s", err, body)
	}
	if resp.Error != nil {
		return apiToolEnvelope{}, nil, resp.Error
	}
	var env apiToolEnvelope
	dec := json.NewDecoder(bytes.NewReader(resp.Result))
	dec.UseNumber()
	if err := dec.Decode(&env); err != nil {
		t.Fatalf("decode CallToolResult: %v\n%s", err, body)
	}
	if len(env.Content) == 0 || env.Content[0].Type != "text" {
		t.Fatalf("CallToolResult content invalid: %s", body)
	}
	var payload map[string]any
	decText := json.NewDecoder(strings.NewReader(env.Content[0].Text))
	decText.UseNumber()
	if err := decText.Decode(&payload); err != nil {
		t.Fatalf("CallToolResult text content is not JSON: %v\n%s", err, env.Content[0].Text)
	}
	return env, payload, nil
}

func apiMCPToolSuccess(t *testing.T, body []byte) map[string]any {
	t.Helper()
	env, payload, rpcErr := apiMCPResult(t, body)
	if rpcErr != nil {
		t.Fatalf("unexpected MCP protocol error: %+v\n%s", rpcErr, body)
	}
	if env.IsError {
		t.Fatalf("unexpected tool error: %s", body)
	}
	return payload
}

func apiMCPToolErrorReason(t *testing.T, body []byte) string {
	t.Helper()
	env, payload, rpcErr := apiMCPResult(t, body)
	if rpcErr != nil {
		t.Fatalf("tool error returned MCP protocol error: %+v\n%s", rpcErr, body)
	}
	if !env.IsError {
		t.Fatalf("expected tool isError result: %s", body)
	}
	reason, _ := payload["reason"].(string)
	if reason == "" {
		if nested, ok := payload["error"].(map[string]any); ok {
			reason, _ = nested["reason"].(string)
		}
	}
	return reason
}

func TestMCPHTTPStreamableAndCatalog(t *testing.T) {
	f := newTeamFixture(t)
	op := f.opToken

	// Initialize over Streamable HTTP.
	initBody := map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "http-test", "version": "1"}},
	}
	rec, body := f.do(t, http.MethodPost, "/v1/mcp", op, initBody)
	if rec.Code != 200 {
		t.Fatalf("initialize = %d %s", rec.Code, body)
	}
	var initResp struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
			ServerInfo      struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
			Capabilities map[string]any `json:"capabilities"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &initResp); err != nil {
		t.Fatalf("decode init: %v", err)
	}
	if initResp.Result.ProtocolVersion != "2025-03-26" || initResp.Result.ServerInfo.Name != "diffotter" {
		t.Fatalf("init = %+v", initResp.Result)
	}
	for _, cap := range []string{"tools", "resources", "prompts"} {
		if _, ok := initResp.Result.Capabilities[cap]; !ok {
			t.Errorf("capabilities missing %s", cap)
		}
	}

	// Notification returns 202 with no body.
	rec, body = f.do(t, http.MethodPost, "/v1/mcp", op, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if rec.Code != 202 || len(bytes.TrimSpace(body)) != 0 {
		t.Fatalf("notification = %d body=%q", rec.Code, body)
	}

	// Non-POST methods are 405 with Allow: POST.
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		req, _ := http.NewRequest(method, "/v1/mcp", nil)
		req.Header.Set("Authorization", "Bearer "+op)
		r := newRecorder()
		f.mux.ServeHTTP(r, req)
		if r.Code != http.StatusMethodNotAllowed || r.Header().Get("Allow") != http.MethodPost {
			t.Fatalf("%s /v1/mcp = %d Allow=%q", method, r.Code, r.Header().Get("Allow"))
		}
	}

	// Tools list: 28 default tools, legacy six, annotations, and strict schemas.
	rec, body = f.do(t, http.MethodPost, "/v1/mcp", op, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": map[string]any{}})
	if rec.Code != 200 {
		t.Fatalf("tools/list = %d %s", rec.Code, body)
	}
	var listResp struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
				Annotations map[string]any `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &listResp); err != nil {
		t.Fatalf("decode tools: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range listResp.Result.Tools {
		names[tool.Name] = true
		if _, ok := tool.Annotations["readOnlyHint"].(bool); !ok {
			t.Errorf("%s missing readOnlyHint annotation", tool.Name)
		}
		if _, ok := tool.Annotations["destructiveHint"].(bool); !ok {
			t.Errorf("%s missing destructiveHint annotation", tool.Name)
		}
		if tool.InputSchema["additionalProperties"] != false {
			t.Errorf("%s schema additionalProperties != false", tool.Name)
		}
	}
	if len(listResp.Result.Tools) < 25 || len(listResp.Result.Tools) > 35 {
		t.Errorf("tool count = %d, want about 20..35", len(listResp.Result.Tools))
	}
	for _, legacy := range []string{"diffotter_list_reviews", "diffotter_list_findings", "diffotter_get_finding", "diffotter_get_policy", "diffotter_get_review_summary", "diffotter_get_handoff"} {
		if !names[legacy] {
			t.Errorf("legacy alias %s missing", legacy)
		}
	}
	for _, name := range []string{"diffotter_search_reviews", "diffotter_search_findings", "diffotter_review_patch", "diffotter_triage_finding", "diffotter_export_review", "diffotter_publish_review", "diffotter_revoke_agent_token"} {
		if !names[name] {
			t.Errorf("task tool %s missing", name)
		}
	}

	// resources/list and resources/read (docs + review resource marked untrusted).
	rec, body = f.do(t, http.MethodPost, "/v1/mcp", op, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "resources/list", "params": map[string]any{}})
	if rec.Code != 200 || !strings.Contains(string(body), "diffotter://docs/mcp") || !strings.Contains(string(body), "diffotter://reviews/") {
		t.Fatalf("resources/list = %d %s", rec.Code, body)
	}
	rec, body = f.do(t, http.MethodPost, "/v1/mcp", op, map[string]any{"jsonrpc": "2.0", "id": 4, "method": "resources/read", "params": map[string]any{"uri": "diffotter://docs/mcp"}})
	if rec.Code != 200 || !strings.Contains(string(body), "DiffOtter MCP reference") {
		t.Fatalf("docs resource = %d %s", rec.Code, body)
	}
	rec, body = f.do(t, http.MethodPost, "/v1/mcp", op, map[string]any{"jsonrpc": "2.0", "id": 5, "method": "resources/read", "params": map[string]any{"uri": "diffotter://reviews/run1/summary"}})
	if rec.Code != 200 || !strings.Contains(string(body), `\"untrustedData\": true`) {
		t.Fatalf("review resource missing untrusted marker: %s", body)
	}

	// Prompts list/get.
	rec, body = f.do(t, http.MethodPost, "/v1/mcp", op, map[string]any{"jsonrpc": "2.0", "id": 6, "method": "prompts/list", "params": map[string]any{}})
	if rec.Code != 200 || !strings.Contains(string(body), "triage_review") || !strings.Contains(string(body), "explain_finding") || !strings.Contains(string(body), "local_review_export") {
		t.Fatalf("prompts/list = %d %s", rec.Code, body)
	}
	rec, body = f.do(t, http.MethodPost, "/v1/mcp", op, map[string]any{"jsonrpc": "2.0", "id": 7, "method": "prompts/get", "params": map[string]any{"name": "triage_review", "arguments": map[string]any{"runId": "run1"}}})
	if rec.Code != 200 || !strings.Contains(string(body), "untrusted") {
		t.Fatalf("prompts/get = %d %s", rec.Code, body)
	}

	// Batch array returns an array of responses.
	rec, body = f.do(t, http.MethodPost, "/v1/mcp", op, []any{
		map[string]any{"jsonrpc": "2.0", "id": 8, "method": "ping"},
		map[string]any{"jsonrpc": "2.0", "id": 9, "method": "tools/list", "params": map[string]any{}},
	})
	if rec.Code != 200 || !bytes.HasPrefix(bytes.TrimSpace(body), []byte("[")) {
		t.Fatalf("batch = %d %s", rec.Code, body)
	}
}

func TestMCPHTTPBatchResponseEnforcesBound(t *testing.T) {
	f := newTeamFixture(t)
	batch := make([]any, 0, 30)
	for i := 0; i < 30; i++ {
		batch = append(batch, map[string]any{"jsonrpc": "2.0", "id": 100 + i, "method": "tools/list", "params": map[string]any{}})
	}
	rec, body := f.do(t, http.MethodPost, "/v1/mcp", f.opToken, batch)
	if rec.Code != http.StatusOK {
		t.Fatalf("large batch = %d %s", rec.Code, body)
	}
	if len(body) > mcpcore.MaxResponseBytes {
		t.Fatalf("large batch response = %d bytes, want <= %d", len(body), mcpcore.MaxResponseBytes)
	}
	if !json.Valid(body) || !bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
		t.Fatalf("large batch fallback is not a bounded JSON-RPC error object: %s", body)
	}
	var resp struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  json.RawMessage `json:"result"`
		Error   *mcpcore.Error  `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode large batch fallback: %v\n%s", err, body)
	}
	if resp.JSONRPC != "2.0" || string(resp.ID) != "null" || len(resp.Result) != 0 {
		t.Fatalf("large batch fallback envelope = %s", body)
	}
	if resp.Error == nil || resp.Error.Code != mcpcore.CodeResponseTooBig || resp.Error.Message != "response exceeds the 256 KiB bound" {
		t.Fatalf("large batch fallback error = %+v body=%s", resp.Error, body)
	}
	if !strings.Contains(string(body), `"reason":"response_too_large"`) {
		t.Fatalf("large batch fallback missing reason: %s", body)
	}
}

func TestMCPHTTPCallToolResultContractMetadataAndProtocolHeader(t *testing.T) {
	f := newTeamFixture(t)
	op := f.opToken
	do := func(token string, headers map[string]string, body any) (*httptestRecorder, []byte) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/v1/mcp", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := newRecorder()
		f.mux.ServeHTTP(rec, req)
		return rec, rec.body.Bytes()
	}
	// 2025-03-26 default: text CallToolResult content only, request _meta accepted.
	rec, body := do(op, nil, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "schema-client", "version": "1"}, "_meta": map[string]any{"progressToken": "i1"}},
	})
	if rec.Code != 200 || !strings.Contains(string(body), `"protocolVersion":"2025-03-26"`) {
		t.Fatalf("initialize 2025-03-26 = %d %s", rec.Code, body)
	}
	rec, body = do(op, nil, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "diffotter_list_reviews", "arguments": map[string]any{"limit": 1}, "_meta": map[string]any{"progressToken": "c1"}},
	})
	if rec.Code != 200 {
		t.Fatalf("tools/call 2025-03-26 = %d %s", rec.Code, body)
	}
	if strings.Contains(string(body), `"structuredContent"`) {
		t.Fatalf("2025-03-26 response unexpectedly included structuredContent: %s", body)
	}
	var rawResp struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(body, &rawResp); err != nil {
		t.Fatal(err)
	}
	if _, leaked := rawResp.Result["reviews"]; leaked {
		t.Fatalf("CallToolResult leaked raw payload at top level: %s", body)
	}
	payload := apiMCPToolSuccess(t, body)
	if _, ok := payload["reviews"].([]any); !ok {
		t.Fatalf("CallToolResult text payload missing reviews: %s", body)
	}
	// 2025-06-18 request header adds structuredContent with identical JSON.
	rec, body = do(op, map[string]string{"MCP-Protocol-Version": "2025-06-18"}, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "diffotter_list_reviews", "arguments": map[string]any{"limit": 1}, "_meta": map[string]any{"progressToken": "c2"}},
	})
	if rec.Code != 200 || !strings.Contains(string(body), `"structuredContent"`) {
		t.Fatalf("tools/call 2025-06-18 = %d %s", rec.Code, body)
	}
	env, structuredPayload, rpcErr := apiMCPResult(t, body)
	if rpcErr != nil || env.IsError || env.StructuredContent["reviews"] == nil {
		t.Fatalf("2025-06-18 envelope = %+v payload=%+v err=%+v", env, structuredPayload, rpcErr)
	}
	// Invalid protocol header is 400 and does not process the tool.
	rec, body = do(op, map[string]string{"MCP-Protocol-Version": "1999-01-01"}, map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{"name": "diffotter_list_reviews", "arguments": map[string]any{"limit": 1}},
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(string(body), `"invalid_protocol_version"`) {
		t.Fatalf("invalid protocol header = %d %s", rec.Code, body)
	}
	// Protocol vs tool errors: unknown tool is JSON-RPC error; bad argument is isError result.
	rec, body = do(op, nil, map[string]any{
		"jsonrpc": "2.0", "id": 5, "method": "tools/call",
		"params": map[string]any{"name": "diffotter_missing", "arguments": map[string]any{}},
	})
	if rec.Code != 200 || !strings.Contains(string(body), `"unknown_tool"`) || strings.Contains(string(body), `"isError":true`) {
		t.Fatalf("unknown tool protocol error = %d %s", rec.Code, body)
	}
	rec, body = do(op, nil, map[string]any{
		"jsonrpc": "2.0", "id": 6, "method": "tools/call",
		"params": map[string]any{"name": "diffotter_list_reviews", "arguments": map[string]any{"state": "bogus"}, "_meta": map[string]any{"progressToken": "c6"}},
	})
	if rec.Code != 200 || apiMCPToolErrorReason(t, body) != "invalid_params" {
		t.Fatalf("tool error result = %d %s", rec.Code, body)
	}
	// Resources/read accepts request metadata too.
	rec, body = do(op, nil, map[string]any{
		"jsonrpc": "2.0", "id": 7, "method": "resources/read",
		"params": map[string]any{"uri": "diffotter://docs/cli", "_meta": map[string]any{"progressToken": "r7"}},
	})
	if rec.Code != 200 || !strings.Contains(string(body), `"contents"`) {
		t.Fatalf("resources/read metadata = %d %s", rec.Code, body)
	}
}

func TestRESTPostReviewsPreservesOriginalBodyAndStatuses(t *testing.T) {
	f := newTeamFixture(t)
	// Review membership in ws1 can create a stored review through REST.
	rec, body := f.do(t, http.MethodPost, "/v1/reviews", f.tokens["bob"], map[string]any{
		"patch": "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n one\n+two\n", "repository": "octo/rest-review",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /v1/reviews = %d %s", rec.Code, body)
	}
	var rest map[string]any
	if err := json.Unmarshal(body, &rest); err != nil {
		t.Fatalf("decode REST review: %v\n%s", err, body)
	}
	if rest["runId"] == "" || rest["snapshotId"] == "" || rest["findings"] == nil {
		t.Fatalf("REST review body missing original fields: %s", body)
	}
	for _, wrapperKey := range []string{"content", "structuredContent", "isError"} {
		if _, ok := rest[wrapperKey]; ok {
			t.Fatalf("REST review body leaked MCP wrapper key %q: %s", wrapperKey, body)
		}
	}
	// The write audit carries the trusted resolved workspace, not a query guess.
	page, err := f.ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "review.patch", PrincipalID: f.ids["bob"], Limit: 10})
	if err != nil || page == nil || len(page.Events) == 0 || page.Events[0].WorkspaceID != "ws1" {
		t.Fatalf("review.patch audit = %+v err=%v, want workspace ws1", page, err)
	}
	// A client-supplied body workspace cannot misattribute or escape review scope.
	rec, body = f.do(t, http.MethodPost, "/v1/reviews", f.tokens["bob"], map[string]any{
		"patch": "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n one\n+two\n", "repository": "octo/override-review", "workspace": "ws2",
	})
	if rec.Code == http.StatusCreated || strings.Contains(string(body), `"runId"`) || strings.Contains(string(body), `"isError"`) {
		t.Fatalf("POST /v1/reviews body workspace override = %d %s", rec.Code, body)
	}
	// Invalid input keeps original 400 status, not a 200 tool result wrapper.
	rec, body = f.do(t, http.MethodPost, "/v1/reviews", f.tokens["bob"], map[string]any{"repository": "bad"})
	if rec.Code != http.StatusBadRequest || strings.Contains(string(body), `"isError"`) {
		t.Fatalf("POST /v1/reviews invalid = %d %s", rec.Code, body)
	}
	// Read token still 403 before touching the tool.
	rec, _ = f.do(t, http.MethodPost, "/v1/reviews", f.tokens["alice"], map[string]any{"patch": "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1,2 @@\n a\n+b\n"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("read token POST /v1/reviews = %d, want 403", rec.Code)
	}
}

func TestMCPHTTPAuthScopingReadTokenCannotWriteOrCrossWorkspace(t *testing.T) {
	f := newTeamFixture(t)
	read := f.tokens["alice"] // read-only repo r1 in ws1
	reviewTok := f.tokens["bob"]

	// Read token connects and lists tools.
	rec, body := f.do(t, http.MethodPost, "/v1/mcp", read, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	if rec.Code != 200 || !strings.Contains(string(body), "diffotter_search_reviews") {
		t.Fatalf("read tools/list = %d %s", rec.Code, body)
	}

	call := func(token, name string, args map[string]any) *recorderResult {
		t.Helper()
		rec, body := f.do(t, http.MethodPost, "/v1/mcp", token, map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		})
		return &recorderResult{code: rec.Code, body: body}
	}

	// Read token cannot triage (write capability).
	res := call(read, "diffotter_triage_finding", map[string]any{"findingId": "f1", "disposition": "accepted"})
	if res.code != 200 || apiMCPToolErrorReason(t, res.body) != "forbidden" {
		t.Fatalf("read token triage = %d %s", res.code, res.body)
	}
	if f.ms.findings["f1"].Disposition != store.DispositionOpen {
		t.Fatalf("read token mutated finding disposition: %q", f.ms.findings["f1"].Disposition)
	}

	// Read token cannot read another workspace's finding.
	res = call(read, "diffotter_get_finding", map[string]any{"findingId": "f3"})
	if res.code != 200 || strings.Contains(string(res.body), `"id":"f3"`) {
		t.Fatalf("cross-workspace read leaked f3: %s", res.body)
	}
	// Search reviews only sees caller's workspace.
	res = call(read, "diffotter_search_reviews", map[string]any{"limit": 50})
	if res.code != 200 || strings.Contains(string(res.body), "octo/three") {
		t.Fatalf("cross-workspace search leaked repo: %s", res.body)
	}
	// Read token cannot use API write route either.
	rec, _ = f.do(t, http.MethodPost, "/v1/reviews", read, map[string]any{"patch": "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1,2 @@\n a\n+b\n"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("read token POST /v1/reviews = %d, want 403", rec.Code)
	}

	// Review token can triage, and the write is audited with token identity.
	res = call(reviewTok, "diffotter_triage_finding", map[string]any{"findingId": "f1", "disposition": "accepted", "note": "verified by bob"})
	triagePayload := apiMCPToolSuccess(t, res.body)
	if res.code != 200 || triagePayload["disposition"] != "accepted" {
		t.Fatalf("review token triage = %d %s", res.code, res.body)
	}
	if f.ms.findings["f1"].Disposition != store.DispositionAccepted {
		t.Fatalf("disposition = %q", f.ms.findings["f1"].Disposition)
	}
	audits, err := f.ms.ListFindingAudits(context.Background(), "f1")
	if err != nil || len(audits) == 0 || audits[len(audits)-1].Actor != "bob" {
		t.Fatalf("finding audits = %+v err=%v", audits, err)
	}
	page, err := f.ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "finding.triage", PrincipalID: f.ids["bob"]})
	if err != nil || page == nil || len(page.Events) == 0 {
		t.Fatalf("audit events for bob = %+v err=%v", page, err)
	}
	if page.Events[0].PrincipalName != "bob" || page.Events[0].Outcome != store.AuditOutcomeSuccess || page.Events[0].WorkspaceID != "ws1" {
		t.Fatalf("audit event identity/outcome/workspace = %+v", page.Events[0])
	}

	// Review token cannot operate (checks rerun requires operate).
	res = call(reviewTok, "diffotter_rerun_checks", map[string]any{"runId": "run1"})
	if res.code != 200 || apiMCPToolErrorReason(t, res.body) != "forbidden" {
		t.Fatalf("review token rerun checks = %d %s", res.code, res.body)
	}

	// Review token cannot publish (publish requires operate).
	res = call(reviewTok, "diffotter_publish_review", map[string]any{"runId": "run1", "mode": "review_comment", "confirm": false})
	if res.code != 200 || apiMCPToolErrorReason(t, res.body) != "forbidden" {
		t.Fatalf("review token publish preview = %d %s", res.code, res.body)
	}
	// Operate token gets a preview without confirm=true, and shadow publish stays refused.
	operateTok := f.tokens["erin"]
	res = call(operateTok, "diffotter_publish_review", map[string]any{"runId": "run1", "mode": "review_comment", "confirm": false})
	previewPayload := apiMCPToolSuccess(t, res.body)
	if res.code != 200 || previewPayload["confirmationRequired"] != true || previewPayload["published"] == true {
		t.Fatalf("publish preview = %d %s", res.code, res.body)
	}
	res = call(operateTok, "diffotter_publish_review", map[string]any{"runId": "run1", "mode": "review_comment", "confirm": true})
	if res.code != 200 || apiMCPToolErrorReason(t, res.body) != "publish_failed" || strings.Contains(string(res.body), `"published":true`) {
		t.Fatalf("publish with confirm in shadow = %d %s", res.code, res.body)
	}
}

func TestConnectAgentTokenLifecycleAndMCPConnection(t *testing.T) {
	f := newTeamFixture(t)
	op := f.opToken

	// Non-operator cannot list or create agent tokens (instance-only operate).
	rec, _ := f.do(t, http.MethodPost, "/v1/connect/agents", f.tokens["bob"], map[string]any{"name": "bob-agent", "workspace": "ws1"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-operator create token = %d, want 403", rec.Code)
	}

	// Invalid capability and unknown workspace rejected.
	rec, _ = f.do(t, http.MethodPost, "/v1/connect/agents", op, map[string]any{"name": "badcap", "workspace": "ws1", "capability": "admin"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid capability = %d, want 400", rec.Code)
	}
	rec, _ = f.do(t, http.MethodPost, "/v1/connect/agents", op, map[string]any{"name": "badws", "workspace": "nope", "capability": "read"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown workspace = %d, want 400", rec.Code)
	}

	// Create read-default token.
	rec, body := f.do(t, http.MethodPost, "/v1/connect/agents", op, map[string]any{"name": "qa-agent", "description": "QA agent", "workspace": "ws1"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create agent token = %d %s", rec.Code, body)
	}
	var created struct {
		Agent struct {
			ID           string   `json:"id"`
			Name         string   `json:"name"`
			Description  string   `json:"description"`
			Workspaces   []string `json:"workspaces"`
			Capabilities []string `json:"capabilities"`
			Token        string   `json:"token"`
		} `json:"agent"`
		Token     string `json:"token"`
		ShownOnce bool   `json:"shownOnce"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if !strings.HasPrefix(created.Token, "dot_") || created.Token != created.Agent.Token || !created.ShownOnce {
		t.Fatalf("token create response = %+v", created)
	}
	if len(created.Agent.Capabilities) != 1 || created.Agent.Capabilities[0] != "read" {
		t.Fatalf("default capability = %v, want [read]", created.Agent.Capabilities)
	}
	if len(created.Agent.Workspaces) != 1 || created.Agent.Workspaces[0] != "ws1" {
		t.Fatalf("workspaces = %v", created.Agent.Workspaces)
	}
	// Duplicate name is 409.
	rec, _ = f.do(t, http.MethodPost, "/v1/connect/agents", op, map[string]any{"name": "qa-agent", "workspace": "ws1"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate agent = %d, want 409", rec.Code)
	}
	// List must not expose the token or token hash.
	rec, listBody := f.do(t, http.MethodGet, "/v1/connect/agents", op, nil)
	if rec.Code != 200 || strings.Contains(string(listBody), created.Token) || strings.Contains(string(listBody), "tokenHash") {
		t.Fatalf("list agents leaked token: %d %s", rec.Code, listBody)
	}

	// Read token works for reads, cannot write via API or MCP.
	agentToken := created.Token
	rec, _ = f.do(t, http.MethodGet, "/v1/repos?workspace=ws1", agentToken, nil)
	if rec.Code != 200 {
		t.Fatalf("read token repos = %d", rec.Code)
	}
	rec, _ = f.do(t, http.MethodPatch, "/v1/findings/f1", agentToken, map[string]any{"disposition": "accepted", "expectedVersion": 1})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("read token API write = %d, want 403", rec.Code)
	}
	rec, body = f.do(t, http.MethodPost, "/v1/mcp", agentToken, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "qa-mcp-client", "version": "1"}},
	})
	if rec.Code != 200 {
		t.Fatalf("read token MCP initialize = %d %s", rec.Code, body)
	}
	rec, body = f.do(t, http.MethodPost, "/v1/mcp", agentToken, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "diffotter_triage_finding", "arguments": map[string]any{"findingId": "f1", "disposition": "accepted"}},
	})
	if rec.Code != 200 || apiMCPToolErrorReason(t, body) != "forbidden" {
		t.Fatalf("read token MCP write = %d %s", rec.Code, body)
	}

	// Last-connected timestamp recorded with client name.
	_, listBody = f.do(t, http.MethodGet, "/v1/connect/agents", op, nil)
	var listResp struct {
		Agents []struct {
			ID              string `json:"id"`
			LastConnectedAt string `json:"lastConnectedAt"`
			LastClient      string `json:"lastClient"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(listBody, &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	found := false
	for _, a := range listResp.Agents {
		if a.ID == created.Agent.ID {
			found = true
			if a.LastConnectedAt == "" {
				t.Errorf("lastConnectedAt is empty after MCP initialize")
			}
			if a.LastClient != "qa-mcp-client" {
				t.Errorf("lastClient = %q, want qa-mcp-client", a.LastClient)
			}
		}
	}
	if !found {
		t.Fatal("created agent missing from list")
	}

	// Revoke preview changes nothing; confirm revokes and blocks the token.
	rec, body = f.do(t, http.MethodDelete, "/v1/connect/agents/"+created.Agent.ID, op, nil)
	if rec.Code != 200 || !strings.Contains(string(body), `"confirmationRequired":true`) || !strings.Contains(string(body), `"revoked":false`) {
		t.Fatalf("revoke preview = %d %s", rec.Code, body)
	}
	if rec, _ = f.do(t, http.MethodGet, "/v1/me", agentToken, nil); rec.Code != 200 {
		t.Fatalf("preview revoke already blocked token: %d", rec.Code)
	}
	rec, body = f.do(t, http.MethodDelete, "/v1/connect/agents/"+created.Agent.ID+"?confirm=true", op, nil)
	if rec.Code != 200 || !strings.Contains(string(body), `"revoked":true`) {
		t.Fatalf("confirm revoke = %d %s", rec.Code, body)
	}
	if rec, _ = f.do(t, http.MethodGet, "/v1/me", agentToken, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token still accepted: %d", rec.Code)
	}

	// Audit lifecycle recorded with operator identity.
	page, err := f.ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "connect.agent.create", Limit: 10})
	if err != nil || page == nil || len(page.Events) == 0 || page.Events[0].PrincipalID != "operator" {
		t.Fatalf("connect create audit = %+v err=%v", page, err)
	}
	page, err = f.ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "connect.agent.revoke", Limit: 10})
	if err != nil || page == nil || len(page.Events) == 0 {
		t.Fatalf("connect revoke audit = %+v err=%v", page, err)
	}

	// Workspace isolation for a read token in ws2.
	read2Token := "dot_ws2_agent_secret"
	sum := sha256.Sum256([]byte(read2Token))
	p2 := &store.Principal{Name: "ws2-agent", TokenHash: hex.EncodeToString(sum[:])}
	if err := f.ms.CreatePrincipal(context.Background(), p2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ms.CreateMembership(context.Background(), &store.Membership{PrincipalID: p2.ID, WorkspaceID: "ws2", Capability: "read"}); err != nil {
		t.Fatal(err)
	}
	rec, body = f.do(t, http.MethodGet, "/v1/repos?workspace=ws2", read2Token, nil)
	if rec.Code != 200 || !strings.Contains(string(body), "octo/three") || strings.Contains(string(body), "octo/one") {
		t.Fatalf("ws2 token repos = %d %s", rec.Code, body)
	}
	if rec, _ = f.do(t, http.MethodGet, "/v1/repos/octo/one", read2Token, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("ws2 token cross-workspace repo = %d, want 404", rec.Code)
	}
	// Cross-workspace MCP read must not leak.
	rec, body = f.do(t, http.MethodPost, "/v1/mcp", read2Token, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "diffotter_get_finding", "arguments": map[string]any{"findingId": "f1"}},
	})
	if rec.Code != 200 || strings.Contains(string(body), `"id":"f1"`) {
		t.Fatalf("ws2 MCP cross-workspace leak: %d %s", rec.Code, body)
	}
	// CallToolResult wire contract: content text has the payload and no raw
	// payload keys sit at the JSON-RPC result top level.
	env, payload, rpcErr := apiMCPResult(t, body)
	if rpcErr != nil || !env.IsError || payload == nil {
		t.Fatalf("ws2 MCP response envelope = env=%+v payload=%+v err=%+v", env, payload, rpcErr)
	}
}

type recorderResult struct {
	code int
	body []byte
}

func newRecorder() *httptestRecorder { return &httptestRecorder{header: http.Header{}} }

type httptestRecorder struct {
	header http.Header
	Code   int
	body   bytes.Buffer
}

func (r *httptestRecorder) Header() http.Header    { return r.header }
func (r *httptestRecorder) WriteHeader(status int) { r.Code = status }
func (r *httptestRecorder) Write(p []byte) (int, error) {
	if r.Code == 0 {
		r.Code = http.StatusOK
	}
	return r.body.Write(p)
}
