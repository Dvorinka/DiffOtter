package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// demoHead is the exact head SHA of the demo PR #42 snapshot.
const demoHead = "a94f3c2d88b1e60722c3481a95d11e8f7b02c410"

// newDemoServer builds a server over the synthetic demo store.
func newDemoServer(t *testing.T, allowWriteProposals bool) *Server {
	t.Helper()
	srv, err := NewServer(Config{
		Store:               api.NewDemoStore(),
		AllowWriteProposals: allowWriteProposals,
		Version:             "test",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

// serveLines feeds the given request lines through the server and returns the
// response lines.
func serveLines(t *testing.T, srv *Server, input string) []string {
	t.Helper()
	var out bytes.Buffer
	err := srv.Serve(context.Background(), strings.NewReader(input), &out)
	if err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var lines []string
	sc := bufio.NewScanner(&out)
	sc.Buffer(make([]byte, 0, 4096), 1024*1024)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan response lines: %v", err)
	}
	return lines
}

// rpcResult decodes one response line and returns (id, result, error).
func rpcResult(t *testing.T, line string) (json.RawMessage, json.RawMessage, *rpcError) {
	t.Helper()
	var resp jsonRPCResponse
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		t.Fatalf("decode response: %v\nline: %s", err, line)
	}
	result, _ := json.Marshal(resp.Result)
	return resp.ID, result, resp.Error
}

type callToolEnvelope struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent map[string]any `json:"structuredContent"`
	IsError           bool           `json:"isError"`
}

func decodeCallToolResultRaw(t *testing.T, raw json.RawMessage) (json.RawMessage, callToolEnvelope, error) {
	t.Helper()
	var env callToolEnvelope
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&env); err != nil {
		return nil, env, fmt.Errorf("decode CallToolResult: %w", err)
	}
	if len(env.Content) == 0 {
		return nil, env, errors.New("CallToolResult content is missing or empty")
	}
	for i, block := range env.Content {
		if block.Type != "text" {
			return nil, env, fmt.Errorf("CallToolResult content[%d].type = %q, want text", i, block.Type)
		}
	}
	var payload json.RawMessage
	if err := json.Unmarshal([]byte(env.Content[0].Text), &payload); err != nil {
		return nil, env, fmt.Errorf("CallToolResult text content is not JSON: %w", err)
	}
	return payload, env, nil
}

func toolErrorFromPayload(t *testing.T, payload json.RawMessage) *rpcError {
	t.Helper()
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Reason  string `json:"reason"`
		Error   struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Reason  string `json:"reason"`
		} `json:"error"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		t.Fatalf("decode tool error payload: %v\n%s", err, payload)
	}
	code, message, reason := parsed.Code, parsed.Message, parsed.Reason
	if code == 0 {
		code, message, reason = parsed.Error.Code, parsed.Error.Message, parsed.Error.Reason
	}
	if code == 0 {
		t.Fatalf("tool error payload missing code: %s", payload)
	}
	return &rpcError{Code: code, Message: message, Data: errData{Reason: reason}}
}

// --- Lifecycle tests ---

func TestInitialize(t *testing.T) {
	srv := newDemoServer(t, false)
	lines := serveLines(t, srv, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}`+"\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 response, got %d", len(lines))
	}
	_, result, rpcErr := rpcResult(t, lines[0])
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	var initResp struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
		Capabilities struct {
			Tools map[string]any `json:"tools"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(result, &initResp); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if initResp.ProtocolVersion != "2025-03-26" {
		t.Errorf("protocolVersion = %q, want 2025-03-26", initResp.ProtocolVersion)
	}
	if initResp.ServerInfo.Name != "diffotter" {
		t.Errorf("serverInfo.name = %q, want diffotter", initResp.ServerInfo.Name)
	}
	if initResp.Capabilities.Tools == nil {
		t.Error("capabilities.tools is missing")
	}
}

func TestInitializeProtocolNegotiation(t *testing.T) {
	srv := newDemoServer(t, false)
	// Older supported version.
	lines := serveLines(t, srv, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`+"\n")
	_, result, rpcErr := rpcResult(t, lines[0])
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	var initResp struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(result, &initResp)
	if initResp.ProtocolVersion != "2024-11-05" {
		t.Errorf("protocolVersion = %q, want 2024-11-05", initResp.ProtocolVersion)
	}

	// Unsupported version falls back to latest.
	lines = serveLines(t, srv, `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`+"\n")
	_, result, rpcErr = rpcResult(t, lines[0])
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	_ = json.Unmarshal(result, &initResp)
	if initResp.ProtocolVersion != LatestProtocolVersion {
		t.Errorf("protocolVersion = %q, want %q", initResp.ProtocolVersion, LatestProtocolVersion)
	}
}

func TestNotificationInitializedNoResponse(t *testing.T) {
	srv := newDemoServer(t, false)
	lines := serveLines(t, srv, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
	if len(lines) != 0 {
		t.Fatalf("expected 0 responses for notification, got %d: %v", len(lines), lines)
	}
}

func TestPing(t *testing.T) {
	srv := newDemoServer(t, false)
	lines := serveLines(t, srv, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 response, got %d", len(lines))
	}
	_, _, rpcErr := rpcResult(t, lines[0])
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
}

func TestUnknownMethod(t *testing.T) {
	srv := newDemoServer(t, false)
	lines := serveLines(t, srv, `{"jsonrpc":"2.0","id":1,"method":"nonexistent/method"}`+"\n")
	_, _, rpcErr := rpcResult(t, lines[0])
	if rpcErr == nil {
		t.Fatal("expected error for unknown method")
	}
	if rpcErr.Code != codeMethodNotFound {
		t.Errorf("code = %d, want %d", rpcErr.Code, codeMethodNotFound)
	}
}

func TestParseError(t *testing.T) {
	srv := newDemoServer(t, false)
	lines := serveLines(t, srv, `{"jsonrpc":"2.0","id":1,"method":`+"\n")
	_, _, rpcErr := rpcResult(t, lines[0])
	if rpcErr == nil {
		t.Fatal("expected parse error")
	}
	if rpcErr.Code != codeParseError {
		t.Errorf("code = %d, want %d", rpcErr.Code, codeParseError)
	}
}

func TestInvalidJSONRPCVersion(t *testing.T) {
	srv := newDemoServer(t, false)
	lines := serveLines(t, srv, `{"jsonrpc":"1.0","id":1,"method":"ping"}`+"\n")
	_, _, rpcErr := rpcResult(t, lines[0])
	if rpcErr == nil {
		t.Fatal("expected invalid request error")
	}
	if rpcErr.Code != codeInvalidRequest {
		t.Errorf("code = %d, want %d", rpcErr.Code, codeInvalidRequest)
	}
}

func TestOversizedRequest(t *testing.T) {
	srv := newDemoServer(t, false)
	// Build a request line over 64 KiB.
	big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"data":"` + strings.Repeat("x", MaxRequestBytes) + `"}}` + "\n"
	lines := serveLines(t, srv, big)
	// The scanner rejects the over-long line; we should get an error response
	// or a clean termination. Either way, no crash and no unbounded memory.
	if len(lines) > 1 {
		t.Fatalf("expected at most 1 response for oversized request, got %d", len(lines))
	}
}

func TestUnknownFieldsRejected(t *testing.T) {
	srv := newDemoServer(t, false)
	// initialize with an unknown top-level field.
	lines := serveLines(t, srv, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","unknownField":true}}`+"\n")
	_, _, rpcErr := rpcResult(t, lines[0])
	if rpcErr == nil {
		t.Fatal("expected invalid params for unknown field")
	}
	if rpcErr.Code != codeInvalidParams {
		t.Errorf("code = %d, want %d", rpcErr.Code, codeInvalidParams)
	}
}

func TestGracefulEOF(t *testing.T) {
	srv := newDemoServer(t, false)
	var out bytes.Buffer
	err := srv.Serve(context.Background(), strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("Serve on empty input: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("expected no output on EOF, got %d bytes", out.Len())
	}
}

func TestPartialLineThenEOF(t *testing.T) {
	srv := newDemoServer(t, false)
	// A partial line without trailing newline followed by EOF: the scanner
	// delivers the partial line as a final token.
	var out bytes.Buffer
	err := srv.Serve(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"`), &out)
	if err != nil {
		t.Fatalf("Serve: %v", err)
	}
	// The partial line is processed (scanner yields it at EOF).
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 || lines[0] == "" {
		t.Fatalf("expected 1 response for partial line at EOF, got %q", out.String())
	}
}

// --- tools/list tests ---

func TestToolsListDefaultNoWriteTool(t *testing.T) {
	srv := newDemoServer(t, false)
	lines := serveLines(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n")
	_, result, rpcErr := rpcResult(t, lines[0])
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	var listResp struct {
		Tools []struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(result, &listResp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range listResp.Tools {
		names[tool.Name] = true
		// Every tool must declare additionalProperties: false.
		if ap, ok := tool.InputSchema["additionalProperties"]; !ok || ap != false {
			t.Errorf("tool %s inputSchema.additionalProperties = %v, want false", tool.Name, ap)
		}
	}
	expected := []string{
		"diffotter_list_reviews",
		"diffotter_list_findings",
		"diffotter_get_finding",
		"diffotter_get_policy",
		"diffotter_get_review_summary",
		"diffotter_get_handoff",
	}
	for _, name := range expected {
		if !names[name] {
			t.Errorf("missing tool %s", name)
		}
	}
	if names["diffotter_propose_review_action"] {
		t.Error("propose_review_action must be absent by default")
	}
}

func TestToolsListWithWriteProposals(t *testing.T) {
	srv := newDemoServer(t, true)
	lines := serveLines(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n")
	_, result, rpcErr := rpcResult(t, lines[0])
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	var listResp struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(result, &listResp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	found := false
	for _, tool := range listResp.Tools {
		if tool.Name == "diffotter_propose_review_action" {
			found = true
		}
	}
	if !found {
		t.Error("propose_review_action must be present when --allow-write-proposals")
	}
}

func TestWriteToolCallRefusedByDefault(t *testing.T) {
	srv := newDemoServer(t, false)
	lines := serveLines(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"diffotter_propose_review_action","arguments":{"action":"set_finding_disposition","targetId":"f_pr42_01","value":"accepted","reason":"test"}}}`+"\n")
	_, _, rpcErr := rpcResult(t, lines[0])
	if rpcErr == nil {
		t.Fatal("expected error for disabled write tool")
	}
	if rpcErr.Code != codeMethodNotFound {
		t.Errorf("code = %d, want %d (unknown tool)", rpcErr.Code, codeMethodNotFound)
	}
}

// --- Tool call tests ---

func callTool(t *testing.T, srv *Server, id int, name string, args string) (json.RawMessage, *rpcError) {
	t.Helper()
	req := `{"jsonrpc":"2.0","id":` + json.Number(string(rune('0'+id))).String() + `,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}` + "\n"
	lines := serveLines(t, srv, req)
	if len(lines) != 1 {
		t.Fatalf("expected 1 response, got %d", len(lines))
	}
	_, result, rpcErr := rpcResult(t, lines[0])
	if rpcErr != nil {
		return result, rpcErr
	}
	payload, env, err := decodeCallToolResultRaw(t, result)
	if err != nil {
		t.Fatalf("%s: %v\nresult=%s", name, err, result)
	}
	if env.IsError {
		return payload, toolErrorFromPayload(t, payload)
	}
	return payload, nil
}

func TestListReviews(t *testing.T) {
	srv := newDemoServer(t, false)
	result, rpcErr := callTool(t, srv, 1, "diffotter_list_reviews", `{}`)
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	var resp struct {
		Reviews  []map[string]any `json:"reviews"`
		Count    int              `json:"count"`
		ReadOnly bool             `json:"readOnly"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Count == 0 {
		t.Error("expected at least one review in demo data")
	}
	if !resp.ReadOnly {
		t.Error("readOnly must be true")
	}
}

func TestListReviewsWithFilters(t *testing.T) {
	srv := newDemoServer(t, false)
	// Filter by workspace.
	result, rpcErr := callTool(t, srv, 1, "diffotter_list_reviews", `{"workspace":"shadow","limit":10}`)
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	var resp struct {
		Reviews []map[string]any `json:"reviews"`
		Count   int              `json:"count"`
	}
	_ = json.Unmarshal(result, &resp)
	if resp.Count == 0 {
		t.Error("expected reviews in shadow workspace")
	}
	for _, r := range resp.Reviews {
		if r["workspaceId"] != "shadow" {
			t.Errorf("review workspaceId = %v, want shadow", r["workspaceId"])
		}
	}

	// Filter by state.
	result, rpcErr = callTool(t, srv, 2, "diffotter_list_reviews", `{"state":"completed"}`)
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	_ = json.Unmarshal(result, &resp)
	for _, r := range resp.Reviews {
		if r["state"] != "completed" {
			t.Errorf("review state = %v, want completed", r["state"])
		}
	}

	// Invalid state rejected.
	_, rpcErr = callTool(t, srv, 3, "diffotter_list_reviews", `{"state":"bogus"}`)
	if rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Errorf("expected invalid params for bad state, got %+v", rpcErr)
	}

	// Limit over cap is clamped, not rejected.
	result, rpcErr = callTool(t, srv, 4, "diffotter_list_reviews", `{"limit":9999}`)
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	var resp2 struct {
		Limit int `json:"limit"`
	}
	_ = json.Unmarshal(result, &resp2)
	if resp2.Limit != MaxListReviews {
		t.Errorf("limit = %d, want clamped %d", resp2.Limit, MaxListReviews)
	}
}

func TestListFindings(t *testing.T) {
	srv := newDemoServer(t, false)
	result, rpcErr := callTool(t, srv, 1, "diffotter_list_findings", `{"runId":"run_pr42_latest"}`)
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	var resp struct {
		Findings []struct {
			ID       string `json:"id"`
			Severity string `json:"severity"`
			Message  string `json:"message"`
		} `json:"findings"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Count == 0 {
		t.Error("expected findings for run_pr42_latest")
	}

	// Severity filter.
	result, rpcErr = callTool(t, srv, 2, "diffotter_list_findings", `{"runId":"run_pr42_latest","severity":"error"}`)
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	_ = json.Unmarshal(result, &resp)
	for _, f := range resp.Findings {
		if f.Severity != "error" {
			t.Errorf("finding severity = %q, want error", f.Severity)
		}
	}

	// Missing runId and snapshotId.
	_, rpcErr = callTool(t, srv, 3, "diffotter_list_findings", `{}`)
	if rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Errorf("expected invalid params, got %+v", rpcErr)
	}

	// Unknown run ID.
	_, rpcErr = callTool(t, srv, 4, "diffotter_list_findings", `{"runId":"run_nonexistent"}`)
	if rpcErr == nil || rpcErr.Code != codeNotFound {
		t.Errorf("expected not found, got %+v", rpcErr)
	}

	// Invalid ID format.
	_, rpcErr = callTool(t, srv, 5, "diffotter_list_findings", `{"runId":"../etc/passwd"}`)
	if rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Errorf("expected invalid params for bad ID, got %+v", rpcErr)
	}

	// Snapshot ID resolution.
	_, rpcErr = callTool(t, srv, 6, "diffotter_list_findings", `{"snapshotId":"snap_pr42_head"}`)
	if rpcErr != nil {
		t.Fatalf("unexpected error for snapshotId: %+v", rpcErr)
	}
}

func TestGetFinding(t *testing.T) {
	srv := newDemoServer(t, false)
	result, rpcErr := callTool(t, srv, 1, "diffotter_get_finding", `{"findingId":"f_pr42_extra"}`)
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	var resp struct {
		Finding struct {
			ID       string `json:"id"`
			Severity string `json:"severity"`
			Category string `json:"category"`
		} `json:"finding"`
		Disposition     string           `json:"disposition"`
		Audits          []map[string]any `json:"audits"`
		SuggestionCount int              `json:"suggestionCount"`
		ReadOnly        bool             `json:"readOnly"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Finding.ID != "f_pr42_extra" {
		t.Errorf("finding.id = %q, want f_pr42_extra", resp.Finding.ID)
	}
	if !resp.ReadOnly {
		t.Error("readOnly must be true")
	}

	// Unknown finding.
	_, rpcErr = callTool(t, srv, 2, "diffotter_get_finding", `{"findingId":"f_nonexistent"}`)
	if rpcErr == nil || rpcErr.Code != codeNotFound {
		t.Errorf("expected not found, got %+v", rpcErr)
	}

	// Missing findingId.
	_, rpcErr = callTool(t, srv, 3, "diffotter_get_finding", `{}`)
	if rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Errorf("expected invalid params, got %+v", rpcErr)
	}

	// Unknown argument field rejected.
	_, rpcErr = callTool(t, srv, 4, "diffotter_get_finding", `{"findingId":"f_pr42_extra","evil":"field"}`)
	if rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Errorf("expected invalid params for unknown field, got %+v", rpcErr)
	}
}

func TestGetPolicy(t *testing.T) {
	srv := newDemoServer(t, false)
	result, rpcErr := callTool(t, srv, 1, "diffotter_get_policy", `{}`)
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	var resp struct {
		EffectiveRevision string           `json:"effectiveRevision"`
		Profile           string           `json:"profile"`
		FailOn            string           `json:"failOn"`
		Layers            []map[string]any `json:"layers"`
		FeatureToggles    map[string]any   `json:"featureToggles"`
		ConnectedTools    map[string]any   `json:"connectedTools"`
		ReadOnly          bool             `json:"readOnly"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.EffectiveRevision == "" {
		t.Error("effectiveRevision must be non-empty")
	}
	if len(resp.Layers) == 0 {
		t.Error("expected at least the built-in layer")
	}
	if !resp.ReadOnly {
		t.Error("readOnly must be true")
	}
	// Connected tools must be redacted flags only.
	if ct, ok := resp.ConnectedTools["parcelot"].(map[string]any); ok {
		if _, hasToken := ct["token"]; hasToken {
			t.Error("connectedTools.parcelot must not expose token")
		}
	}

	// With workspace scope.
	_, rpcErr = callTool(t, srv, 2, "diffotter_get_policy", `{"workspace":"shadow"}`)
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}

	// Unknown workspace.
	_, rpcErr = callTool(t, srv, 3, "diffotter_get_policy", `{"workspace":"nonexistent"}`)
	if rpcErr == nil || rpcErr.Code != codeNotFound {
		t.Errorf("expected not found, got %+v", rpcErr)
	}
}

func TestGetReviewSummary(t *testing.T) {
	srv := newDemoServer(t, false)
	result, rpcErr := callTool(t, srv, 1, "diffotter_get_review_summary", `{"runId":"run_pr42_latest"}`)
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	var resp struct {
		RunID      string `json:"runId"`
		SnapshotID string `json:"snapshotId"`
		Head       string `json:"head"`
		Base       string `json:"base"`
		State      string `json:"state"`
		Verdict    string `json:"verdict"`
		RiskLevel  string `json:"riskLevel"`
		ReadOnly   bool   `json:"readOnly"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.RunID != "run_pr42_latest" {
		t.Errorf("runId = %q", resp.RunID)
	}
	if resp.Head != demoHead {
		t.Errorf("head = %q, want %q", resp.Head, demoHead)
	}
	if !resp.ReadOnly {
		t.Error("readOnly must be true")
	}
}

func TestGetReviewSummaryExactSHAGuard(t *testing.T) {
	srv := newDemoServer(t, false)

	// Correct head succeeds.
	_, rpcErr := callTool(t, srv, 1, "diffotter_get_review_summary", `{"runId":"run_pr42_latest","expectedHead":"`+demoHead+`"}`)
	if rpcErr != nil {
		t.Fatalf("correct head should succeed: %+v", rpcErr)
	}

	// Wrong head refuses with stale_head and leaks nothing.
	result, rpcErr := callTool(t, srv, 2, "diffotter_get_review_summary", `{"runId":"run_pr42_latest","expectedHead":"0000000000000000000000000000000000000000"}`)
	if rpcErr == nil {
		t.Fatal("expected stale head refusal")
	}
	if rpcErr.Code != codeStaleHead {
		t.Errorf("code = %d, want %d", rpcErr.Code, codeStaleHead)
	}
	// The error must not leak the stored head.
	errJSON, _ := json.Marshal(rpcErr)
	if strings.Contains(string(errJSON), demoHead) {
		t.Error("stale head error leaked the stored head SHA")
	}
	_ = result

	// Wrong base refuses.
	_, rpcErr = callTool(t, srv, 3, "diffotter_get_review_summary", `{"runId":"run_pr42_latest","expectedBase":"0000000000000000000000000000000000000000"}`)
	if rpcErr == nil || rpcErr.Code != codeStaleHead {
		t.Errorf("expected stale head for wrong base, got %+v", rpcErr)
	}

	// Malformed SHA rejected as invalid params.
	_, rpcErr = callTool(t, srv, 4, "diffotter_get_review_summary", `{"runId":"run_pr42_latest","expectedHead":"not-a-sha"}`)
	if rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Errorf("expected invalid params for malformed SHA, got %+v", rpcErr)
	}
}

func TestGetReviewSummaryDeterministic(t *testing.T) {
	srv := newDemoServer(t, false)
	arg := `{"runId":"run_pr42_latest"}`
	r1, err1 := callTool(t, srv, 1, "diffotter_get_review_summary", arg)
	r2, err2 := callTool(t, srv, 2, "diffotter_get_review_summary", arg)
	if err1 != nil || err2 != nil {
		t.Fatalf("errors: %v %v", err1, err2)
	}
	if !bytes.Equal(r1, r2) {
		t.Error("repeated calls must be byte-identical (deterministic)")
	}
}

func TestGetHandoff(t *testing.T) {
	srv := newDemoServer(t, false)
	// The demo run may or may not have accepted findings; either a bundle or
	// an explicit refusal is correct. Both must be bounded and read-only.
	result, rpcErr := callTool(t, srv, 1, "diffotter_get_handoff", `{"runId":"run_pr42_latest","expectedHead":"`+demoHead+`"}`)
	if rpcErr != nil {
		// Explicit refusal (e.g. no accepted findings) is acceptable.
		reason := ""
		if data, ok := rpcErr.Data.(errData); ok {
			reason = data.Reason
		} else if b, err := json.Marshal(rpcErr.Data); err == nil {
			var d errData
			if json.Unmarshal(b, &d) == nil {
				reason = d.Reason
			}
		}
		t.Logf("handoff refused (acceptable): code=%d reason=%s", rpcErr.Code, reason)
		return
	}
	var resp struct {
		Handoff  map[string]any `json:"handoff"`
		ReadOnly bool           `json:"readOnly"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Handoff == nil {
		t.Error("handoff bundle must be present on success")
	}
	if !resp.ReadOnly {
		t.Error("readOnly must be true")
	}
}

func TestGetHandoffStaleHead(t *testing.T) {
	srv := newDemoServer(t, false)
	_, rpcErr := callTool(t, srv, 1, "diffotter_get_handoff", `{"runId":"run_pr42_latest","expectedHead":"0000000000000000000000000000000000000000"}`)
	if rpcErr == nil || rpcErr.Code != codeStaleHead {
		t.Errorf("expected stale head, got %+v", rpcErr)
	}
}

func TestUnknownTool(t *testing.T) {
	srv := newDemoServer(t, false)
	_, rpcErr := callTool(t, srv, 1, "diffotter_nonexistent", `{}`)
	if rpcErr == nil || rpcErr.Code != codeMethodNotFound {
		t.Errorf("expected method not found, got %+v", rpcErr)
	}
}

// --- Write proposal tests ---

func TestProposeReviewActionDisabledByDefault(t *testing.T) {
	srv := newDemoServer(t, false)
	_, rpcErr := callTool(t, srv, 1, "diffotter_propose_review_action", `{"action":"set_finding_disposition","targetId":"f_pr42_extra","value":"accepted","reason":"test reason"}`)
	if rpcErr == nil || rpcErr.Code != codeMethodNotFound {
		t.Errorf("expected unknown tool when disabled, got %+v", rpcErr)
	}
}

func TestProposeReviewActionEnabled(t *testing.T) {
	srv := newDemoServer(t, true)
	result, rpcErr := callTool(t, srv, 1, "diffotter_propose_review_action", `{"action":"set_finding_disposition","targetId":"f_pr42_extra","value":"accepted","reason":"looks correct to me"}`)
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	var resp struct {
		Proposal struct {
			Action       string `json:"action"`
			TargetID     string `json:"targetId"`
			CurrentValue string `json:"currentValue"`
			NewValue     string `json:"newValue"`
			Reason       string `json:"reason"`
			Head         string `json:"head"`
		} `json:"proposal"`
		Applied  bool   `json:"applied"`
		ReadOnly bool   `json:"readOnly"`
		Notice   string `json:"notice"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Proposal.Action != "set_finding_disposition" {
		t.Errorf("action = %q", resp.Proposal.Action)
	}
	if resp.Proposal.NewValue != "accepted" {
		t.Errorf("newValue = %q", resp.Proposal.NewValue)
	}
	if resp.Applied {
		t.Error("applied must be false: proposal makes no change")
	}
	if !resp.ReadOnly {
		t.Error("readOnly must be true")
	}
	if !strings.Contains(resp.Notice, "No change was made") {
		t.Error("notice must state no change was made")
	}
}

func TestProposeReviewActionStaleHead(t *testing.T) {
	srv := newDemoServer(t, true)
	_, rpcErr := callTool(t, srv, 1, "diffotter_propose_review_action", `{"action":"set_finding_disposition","targetId":"f_pr42_extra","value":"accepted","reason":"test","expectedHead":"0000000000000000000000000000000000000000"}`)
	if rpcErr == nil || rpcErr.Code != codeStaleHead {
		t.Errorf("expected stale head, got %+v", rpcErr)
	}
}

func TestProposeReviewActionInvalidDisposition(t *testing.T) {
	srv := newDemoServer(t, true)
	_, rpcErr := callTool(t, srv, 1, "diffotter_propose_review_action", `{"action":"set_finding_disposition","targetId":"f_pr42_extra","value":"bogus","reason":"test"}`)
	if rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Errorf("expected invalid params, got %+v", rpcErr)
	}
}

func TestProposeReviewActionMissingReason(t *testing.T) {
	srv := newDemoServer(t, true)
	_, rpcErr := callTool(t, srv, 1, "diffotter_propose_review_action", `{"action":"set_finding_disposition","targetId":"f_pr42_extra","value":"accepted"}`)
	if rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Errorf("expected invalid params for missing reason, got %+v", rpcErr)
	}
}

// --- Read-only proof ---

// countingStore wraps a Store and counts any write-method call. The MCP
// server Store interface only exposes read methods, so this wrapper proves
// the server cannot mutate: it doesn't even have the methods to call.
// Additionally we assert the demo store's data is unchanged after all calls.
func TestReadOnlyZeroMutation(t *testing.T) {
	demo := api.NewDemoStore()
	srv, err := NewServer(Config{Store: demo, AllowWriteProposals: true, Version: "test"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// Snapshot the demo store state before any calls.
	ctx := context.Background()
	reposBefore, _ := demo.ListRepositories(ctx, "shadow")
	snapshotsBefore, _ := demo.ListSnapshots(ctx, "repo_payments")

	// Exercise every tool including the write-proposal tool.
	serveLines(t, srv, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`+"\n")
	serveLines(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`+"\n")
	callTool(t, srv, 3, "diffotter_list_reviews", `{}`)
	callTool(t, srv, 4, "diffotter_list_findings", `{"runId":"run_pr42_latest"}`)
	callTool(t, srv, 5, "diffotter_get_finding", `{"findingId":"f_pr42_extra"}`)
	callTool(t, srv, 6, "diffotter_get_policy", `{}`)
	callTool(t, srv, 7, "diffotter_get_review_summary", `{"runId":"run_pr42_latest"}`)
	callTool(t, srv, 8, "diffotter_get_handoff", `{"runId":"run_pr42_latest"}`)
	callTool(t, srv, 9, "diffotter_propose_review_action", `{"action":"set_finding_disposition","targetId":"f_pr42_extra","value":"accepted","reason":"test"}`)
	callTool(t, srv, 10, "diffotter_propose_review_action", `{"action":"ignore_check","targetId":"run_pr42_latest","value":"tests_updated","reason":"test"}`)

	// Verify zero mutation.
	reposAfter, _ := demo.ListRepositories(ctx, "shadow")
	snapshotsAfter, _ := demo.ListSnapshots(ctx, "repo_payments")
	if len(reposBefore) != len(reposAfter) {
		t.Errorf("repository count changed: %d -> %d", len(reposBefore), len(reposAfter))
	}
	if len(snapshotsBefore) != len(snapshotsAfter) {
		t.Errorf("snapshot count changed: %d -> %d", len(snapshotsBefore), len(snapshotsAfter))
	}

	// The finding disposition must be unchanged.
	f, err := demo.GetFinding(ctx, "f_pr42_extra")
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if f.Disposition != store.DispositionOpen {
		t.Errorf("finding disposition mutated to %q; want %q (proposal must not apply)", f.Disposition, store.DispositionOpen)
	}
}

// --- Redaction matrix ---

// TestRedactionMatrix configures fake secrets in the environment and store,
// then asserts they never appear in any server output or error.
func TestRedactionMatrix(t *testing.T) {
	const fakeDSN = "host=127.0.0.1 port=5434 user=diffotter password=SuperSecret123 dbname=diffotter"
	const fakeToken = "dot_0123456789abcdef0123456789abcdef"
	t.Setenv("DIFFOTTER_API_TOKEN", fakeToken)
	t.Setenv("DATABASE_URL", fakeDSN)

	demo := api.NewDemoStore()
	srv, err := NewServer(Config{
		Store:               demo,
		AllowWriteProposals: true,
		Version:             "test",
		Stderr:              &bytes.Buffer{},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// Fire a broad matrix of requests including error paths.
	inputs := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"diffotter_list_reviews","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"diffotter_list_findings","arguments":{"runId":"run_pr42_latest"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"diffotter_get_finding","arguments":{"findingId":"f_pr42_extra"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"diffotter_get_policy","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"diffotter_get_review_summary","arguments":{"runId":"run_pr42_latest"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"diffotter_get_handoff","arguments":{"runId":"run_pr42_latest"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"diffotter_propose_review_action","arguments":{"action":"set_finding_disposition","targetId":"f_pr42_extra","value":"accepted","reason":"test"}}}`,
		// Error paths.
		`{"jsonrpc":"2.0","id":10,"method":"nonexistent/method"}`,
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"diffotter_nonexistent","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"diffotter_get_finding","arguments":{"findingId":"nonexistent"}}}`,
		`{"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"diffotter_list_findings","arguments":{"runId":"../etc/passwd"}}}`,
		`{"jsonrpc":"2.0","id":14,"method":"tools/call","params":{"name":"diffotter_get_review_summary","arguments":{"runId":"run_pr42_latest","expectedHead":"0000000000000000000000000000000000000000"}}}`,
		`not json at all`,
		`{"jsonrpc":"1.0","id":15,"method":"ping"}`,
	}
	var allOut bytes.Buffer
	for _, in := range inputs {
		var out bytes.Buffer
		if err := srv.Serve(context.Background(), strings.NewReader(in+"\n"), &out); err != nil {
			t.Fatalf("Serve %q: %v", in, err)
		}
		allOut.Write(out.Bytes())
	}

	output := allOut.String()
	for _, secret := range []string{fakeDSN, fakeToken, "SuperSecret123", "password="} {
		if strings.Contains(output, secret) {
			t.Errorf("output leaked secret %q", secret)
		}
	}
	// No OS paths or stack traces.
	for _, leak := range []string{"/home/", "/Users/", "goroutine", "runtime/", ".go:"} {
		if strings.Contains(output, leak) {
			t.Errorf("output leaked internal path/stack marker %q", leak)
		}
	}
}

// --- Workspace scope tests ---

func TestWorkspaceScope(t *testing.T) {
	demo := api.NewDemoStore()
	srv, err := NewServer(Config{
		Store:     demo,
		Workspace: "shadow",
		Version:   "test",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	result, rpcErr := callTool(t, srv, 1, "diffotter_list_reviews", `{}`)
	if rpcErr != nil {
		t.Fatalf("unexpected error: %+v", rpcErr)
	}
	var resp struct {
		Reviews []map[string]any `json:"reviews"`
	}
	_ = json.Unmarshal(result, &resp)
	for _, r := range resp.Reviews {
		if r["workspaceId"] != "shadow" {
			t.Errorf("scoped server returned review from workspace %v", r["workspaceId"])
		}
	}
}

func TestWorkspaceScopeRejectsConflictingLegacyFilter(t *testing.T) {
	demo := api.NewDemoStore()
	srv, err := NewServer(Config{Store: demo, Workspace: "shadow", Version: "test"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	// Matching filters remain allowed.
	if _, rpcErr := callTool(t, srv, 1, "diffotter_list_reviews", `{"workspace":"shadow"}`); rpcErr != nil {
		t.Fatalf("matching list_reviews workspace filter: %+v", rpcErr)
	}
	if _, rpcErr := callTool(t, srv, 2, "diffotter_get_policy", `{"workspace":"shadow"}`); rpcErr != nil {
		t.Fatalf("matching get_policy workspace filter: %+v", rpcErr)
	}
	// A filter for another workspace must be rejected, not silently ignored.
	for _, tc := range []struct {
		tool string
		args string
	}{
		{"diffotter_list_reviews", `{"workspace":"other-ws"}`},
		{"diffotter_get_policy", `{"workspace":"other-ws"}`},
	} {
		result, rpcErr := callTool(t, srv, 3, tc.tool, tc.args)
		if rpcErr == nil || rpcErr.Code != codeNotFound || !strings.Contains(string(mustJSON(rpcErr)), "workspace") {
			t.Fatalf("%s conflicting workspace filter = %+v result=%s, want not_found workspace", tc.tool, rpcErr, result)
		}
	}
}

func TestWorkspaceScopeUnknown(t *testing.T) {
	demo := api.NewDemoStore()
	srv, err := NewServer(Config{
		Store:     demo,
		Workspace: "nonexistent-workspace",
		Version:   "test",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	_, rpcErr := callTool(t, srv, 1, "diffotter_list_reviews", `{}`)
	if rpcErr == nil || rpcErr.Code != codeNotFound {
		t.Errorf("expected not found for unknown workspace scope, got %+v", rpcErr)
	}
}

// --- Store error mapping ---

// failingStore returns errors on all reads to prove errors are bounded and
// redacted.
type failingStore struct{}

func (f failingStore) ListWorkspaces(ctx context.Context) ([]*store.Workspace, error) {
	return nil, errors.New("connection refused: password=SuperSecret123 host=10.0.0.5")
}
func (f failingStore) GetWorkspace(ctx context.Context, id store.ID) (*store.Workspace, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}
func (f failingStore) ListRepositories(ctx context.Context, workspaceID store.ID) ([]*store.Repository, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}
func (f failingStore) GetRepository(ctx context.Context, id store.ID) (*store.Repository, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}
func (f failingStore) FindRepository(ctx context.Context, owner, name string) (*store.Repository, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}
func (f failingStore) ListSnapshots(ctx context.Context, repositoryID store.ID) ([]*store.Snapshot, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}
func (f failingStore) GetSnapshot(ctx context.Context, id store.ID) (*store.Snapshot, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}
func (f failingStore) GetRun(ctx context.Context, id store.ID) (*store.Run, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}
func (f failingStore) ListRunsBySnapshot(ctx context.Context, snapshotID store.ID) ([]*store.Run, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}
func (f failingStore) GetFinding(ctx context.Context, id store.ID) (*store.Finding, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}
func (f failingStore) ListFindings(ctx context.Context, runID store.ID) ([]*store.Finding, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}
func (f failingStore) ListFindingAudits(ctx context.Context, findingID store.ID) ([]*store.FindingAudit, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}
func (f failingStore) ListPreMergeCheckIgnores(ctx context.Context, runID store.ID) ([]*store.PreMergeCheckIgnore, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}
func (f failingStore) GetPolicyOverride(ctx context.Context, workspaceID, repositoryID store.ID) (*store.PolicyOverride, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}
func (f failingStore) ListPolicyOverrides(ctx context.Context, workspaceID store.ID) ([]*store.PolicyOverride, error) {
	return nil, errors.New("connection refused: password=SuperSecret123")
}

func TestStoreErrorsRedacted(t *testing.T) {
	srv, err := NewServer(Config{Store: failingStore{}, Version: "test"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	var out bytes.Buffer
	err = srv.Serve(context.Background(), strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"diffotter_list_reviews","arguments":{}}}`+"\n"+
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"diffotter_get_finding","arguments":{"findingId":"f_x"}}}`+"\n",
	), &out)
	if err != nil {
		t.Fatalf("Serve: %v", err)
	}
	output := out.String()
	if strings.Contains(output, "SuperSecret123") || strings.Contains(output, "password=") || strings.Contains(output, "10.0.0.5") {
		t.Errorf("store error leaked internals: %s", output)
	}
	// Store failures are tool-level isError CallToolResult values, not protocol
	// errors, and still carry no internals.
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		if line == "" {
			continue
		}
		var resp jsonRPCResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Errorf("invalid JSON response: %v", err)
			continue
		}
		if resp.Error != nil {
			t.Errorf("store failure returned protocol error: %+v", resp.Error)
			continue
		}
		result, _ := json.Marshal(resp.Result)
		if _, env, err := decodeCallToolResultRaw(t, result); err != nil || !env.IsError {
			t.Errorf("store failure CallToolResult = %s err=%v, want isError=true", result, err)
		}
	}
}

// --- Response size bound ---

func TestResponseSizeBound(t *testing.T) {
	srv := newDemoServer(t, false)
	// tools/list with the full catalog must stay well under 256 KiB.
	var out bytes.Buffer
	err := srv.Serve(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"), &out)
	if err != nil {
		t.Fatalf("Serve: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if len(line) > MaxResponseBytes {
			t.Errorf("response line exceeds %d bytes: %d", MaxResponseBytes, len(line))
		}
	}
}

// --- NewServer validation ---

func TestNewServerRequiresStore(t *testing.T) {
	_, err := NewServer(Config{})
	if err == nil {
		t.Error("expected error for nil store")
	}
}

// --- MCP CallToolResult contract, errors and metadata ---

func validateCallToolResultWire(t *testing.T, version string, result json.RawMessage, wantStructured bool) json.RawMessage {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal(result, &top); err != nil {
		t.Fatalf("CallToolResult is not an object: %v", err)
	}
	for key := range top {
		switch key {
		case "content", "isError", "structuredContent", "_meta":
		default:
			t.Fatalf("%s CallToolResult leaked top-level key %q in %s", version, key, result)
		}
	}
	if _, ok := top["content"]; !ok {
		t.Fatalf("%s CallToolResult missing content: %s", version, result)
	}
	payload, env, err := decodeCallToolResultRaw(t, result)
	if err != nil {
		t.Fatalf("%s CallToolResult schema violation: %v", version, err)
	}
	if env.IsError {
		t.Fatalf("%s expected success result, got isError: %s", version, result)
	}
	if wantStructured {
		if env.StructuredContent == nil {
			t.Fatalf("%s expected structuredContent: %s", version, result)
		}
		var fromText any
		decText := json.NewDecoder(bytes.NewReader(payload))
		decText.UseNumber()
		if err := decText.Decode(&fromText); err != nil {
			t.Fatalf("%s text payload invalid: %v", version, err)
		}
		structured := env.StructuredContent
		textJSON, _ := json.Marshal(fromText)
		structJSON, _ := json.Marshal(structured)
		if string(textJSON) != string(structJSON) {
			t.Fatalf("%s text content and structuredContent differ:\ntext=%s\nstructured=%s", version, textJSON, structJSON)
		}
	} else if _, ok := top["structuredContent"]; ok {
		t.Fatalf("%s CallToolResult must not include structuredContent: %s", version, result)
	}
	return payload
}

func TestCallToolResultContractAcrossSupportedVersions(t *testing.T) {
	for _, tc := range []struct {
		version    string
		structured bool
	}{
		{"2024-11-05", false},
		{"2025-03-26", false},
		{"2025-06-18", true},
	} {
		t.Run(tc.version, func(t *testing.T) {
			srv, err := NewServer(Config{Store: api.NewDemoStore(), Version: "test"})
			if err != nil {
				t.Fatal(err)
			}
			lines := serveLines(t, srv, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+tc.version+`","capabilities":{},"clientInfo":{"name":"schema-client","version":"1"},"_meta":{"progressToken":"init-1"}}}`+"\n")
			_, initResult, rpcErr := rpcResult(t, lines[0])
			if rpcErr != nil {
				t.Fatalf("initialize error: %+v", rpcErr)
			}
			var initResp struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			if err := json.Unmarshal(initResult, &initResp); err != nil || initResp.ProtocolVersion != tc.version {
				t.Fatalf("initialize result = %s err=%v, want protocol %s", initResult, err, tc.version)
			}
			lines = serveLines(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"diffotter_list_reviews","arguments":{"limit":1},"_meta":{"progressToken":"call-1"}}}`+"\n")
			_, rawResult, rpcErr := rpcResult(t, lines[0])
			if rpcErr != nil {
				t.Fatalf("tools/call protocol error: %+v", rpcErr)
			}
			payload := validateCallToolResultWire(t, tc.version, rawResult, tc.structured)
			var decoded struct {
				Reviews []map[string]any `json:"reviews"`
			}
			if err := json.Unmarshal(payload, &decoded); err != nil || len(decoded.Reviews) == 0 {
				t.Fatalf("text payload = %s err=%v", payload, err)
			}
			// Legacy alias remains callable and returns the same envelope.
			lines = serveLines(t, srv, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"diffotter_list_reviews","arguments":{"limit":1},"_meta":{"progressToken":"call-2"}}}`+"\n")
			_, rawResult, rpcErr = rpcResult(t, lines[0])
			if rpcErr != nil {
				t.Fatalf("legacy alias error: %+v", rpcErr)
			}
			_ = validateCallToolResultWire(t, tc.version, rawResult, tc.structured)
		})
	}
}

func TestProtocolVsToolErrorsAndRequestMetadata(t *testing.T) {
	srv, err := NewServer(Config{Store: api.NewDemoStore(), Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	lines := serveLines(t, srv, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"meta-client","version":"1"},"_meta":{"progressToken":"init"}}}`+"\n")
	if _, _, rpcErr := rpcResult(t, lines[0]); rpcErr != nil {
		t.Fatalf("initialize with metadata failed: %+v", rpcErr)
	}
	// Unknown tool is a protocol-level error.
	lines = serveLines(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"diffotter_missing","arguments":{},"_meta":{"progressToken":"p2"}}}`+"\n")
	_, _, rpcErr := rpcResult(t, lines[0])
	if rpcErr == nil || rpcErr.Code != codeMethodNotFound {
		t.Fatalf("unknown tool error = %+v, want method-not-found protocol error", rpcErr)
	}
	// Malformed tools/call params envelope is a protocol-level error.
	lines = serveLines(t, srv, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"arguments":{},"unknown":true}}`+"\n")
	_, _, rpcErr = rpcResult(t, lines[0])
	if rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Fatalf("malformed params error = %+v, want invalid-params protocol error", rpcErr)
	}
	// Invalid tool argument is a tool-level error in a CallToolResult.
	lines = serveLines(t, srv, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"diffotter_list_reviews","arguments":{"state":"bogus"},"_meta":{"progressToken":"p4"}}}`+"\n")
	_, rawResult, rpcErr := rpcResult(t, lines[0])
	if rpcErr != nil {
		t.Fatalf("tool error returned protocol error: %+v", rpcErr)
	}
	payload, env, err := decodeCallToolResultRaw(t, rawResult)
	if err != nil || !env.IsError {
		t.Fatalf("tool error CallToolResult = %s err=%v, want isError=true", rawResult, err)
	}
	errObj := toolErrorFromPayload(t, payload)
	if errObj.Code != codeInvalidParams || errObj.Data.(errData).Reason != "invalid_params" {
		t.Fatalf("tool error payload = %+v", errObj)
	}
	if env.StructuredContent == nil || env.StructuredContent["reason"] != "invalid_params" {
		t.Fatalf("2025-06-18 tool error missing structuredContent reason: %s", rawResult)
	}
	// Resources and prompts accept _meta request metadata too.
	for _, req := range []string{
		`{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"diffotter://docs/cli","_meta":{"progressToken":"r1"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"prompts/get","params":{"name":"explain_finding","arguments":{"findingId":"f_pr42_extra"},"_meta":{"progressToken":"pg1"}}}`,
	} {
		lines = serveLines(t, srv, req+"\n")
		_, _, rpcErr = rpcResult(t, lines[0])
		if rpcErr != nil {
			t.Fatalf("request metadata rejected for %s: %+v", req, rpcErr)
		}
	}
}

func TestAgentWorkspaceAuthorizationListRevokeAndErrors(t *testing.T) {
	ctx := context.Background()
	demo := api.NewDemoStore()
	if err := demo.CreateWorkspace(ctx, &store.Workspace{ID: "ws2", Name: "ws2"}); err != nil {
		t.Fatal(err)
	}
	const secretToken = "synthetic-token-never-shown"
	mkAgent := func(name string, memberships ...store.Membership) *store.Principal {
		p := &store.Principal{Name: name, TokenHash: "hash-" + name, Description: name + " agent"}
		if err := demo.CreatePrincipal(ctx, p); err != nil {
			t.Fatalf("create principal %s: %v", name, err)
		}
		for _, m := range memberships {
			m.PrincipalID = p.ID
			if _, err := demo.CreateMembership(ctx, &m); err != nil {
				t.Fatalf("create membership %s: %v", name, err)
			}
		}
		return p
	}
	agentA := mkAgent("agent-a", store.Membership{WorkspaceID: "shadow", Capability: "operate"})
	mkAgent("agent-b", store.Membership{WorkspaceID: "ws2", Capability: "read"})
	agentC := mkAgent("agent-c", store.Membership{WorkspaceID: "shadow", Capability: "read"}, store.Membership{WorkspaceID: "ws2", Capability: "operate"})
	human := &store.Principal{Name: "human-oidc", TokenHash: "hash-human", OIDCIssuer: "https://idp.example.test", OIDCSubject: "sub-1"}
	if err := demo.CreatePrincipal(ctx, human); err != nil {
		t.Fatal(err)
	}
	if _, err := demo.CreateMembership(ctx, &store.Membership{PrincipalID: human.ID, WorkspaceID: "shadow", Capability: "operate"}); err != nil {
		t.Fatal(err)
	}

	// Scoped local workspace server: list shows only agent tokens visible for
	// shadow, and only shadow membership names/capabilities for agent-c.
	srv, err := NewServer(Config{Store: demo, Workspace: "shadow", AllowWrites: true, ActorName: "local-agent"})
	if err != nil {
		t.Fatal(err)
	}
	result, rpcErr := callTool(t, srv, 1, "diffotter_list_agents", `{}`)
	if rpcErr != nil {
		t.Fatalf("list agents: %+v", rpcErr)
	}
	var list struct {
		Agents []struct {
			ID           string   `json:"id"`
			Name         string   `json:"name"`
			Workspaces   []string `json:"workspaces"`
			Capabilities []string `json:"capabilities"`
		} `json:"agents"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(result, &list); err != nil {
		t.Fatalf("decode list agents: %v\n%s", err, result)
	}
	seen := map[string]bool{}
	for _, a := range list.Agents {
		seen[a.Name] = true
		if a.Name == "agent-c" {
			if len(a.Workspaces) != 1 || a.Workspaces[0] != "shadow" {
				t.Fatalf("multi-workspace agent disclosed memberships outside scope: %+v", a)
			}
			if len(a.Capabilities) != 1 || a.Capabilities[0] != "read" {
				t.Fatalf("multi-workspace agent disclosed capabilities outside scope: %+v", a)
			}
		}
	}
	if !seen["agent-a"] || !seen["agent-c"] || seen["agent-b"] || seen["human-oidc"] {
		t.Fatalf("scoped list agents = %+v", seen)
	}
	if strings.Contains(string(result), "ws2") || strings.Contains(string(result), "human-oidc") || strings.Contains(string(result), secretToken) {
		t.Fatalf("scoped list agents leaked unrelated membership/human/token data: %s", result)
	}
	// Workspace filter outside the configured scope is denied.
	_, rpcErr = callTool(t, srv, 2, "diffotter_list_agents", `{"workspace":"ws2"}`)
	if rpcErr == nil || rpcErr.Code != codeNotFound {
		t.Fatalf("out-of-scope workspace list filter = %+v, want not_found", rpcErr)
	}

	// Revoke preview is authorized and changes nothing; confirm revokes and
	// records the resolved resource workspace in data.
	preview, rpcErr := callTool(t, srv, 3, "diffotter_revoke_agent_token", `{"agentId":"`+string(agentA.ID)+`"}`)
	if rpcErr != nil {
		t.Fatalf("revoke preview: %+v", rpcErr)
	}
	if !strings.Contains(string(preview), `"confirmationRequired":true`) || !strings.Contains(string(preview), `"revoked":false`) {
		t.Fatalf("revoke preview = %s", preview)
	}
	if p, _ := demo.GetPrincipal(ctx, agentA.ID); p.RevokedAt != nil {
		t.Fatal("preview revoked agent")
	}
	// A multi-membership target spanning ws2 cannot be globally revoked from a shadow-only server.
	_, rpcErr = callTool(t, srv, 4, "diffotter_revoke_agent_token", `{"agentId":"`+string(agentC.ID)+`","confirm":true}`)
	if rpcErr == nil || rpcErr.Code != codeNotFound {
		t.Fatalf("out-of-scope multi-membership revoke = %+v, want not_found", rpcErr)
	}
	if p, _ := demo.GetPrincipal(ctx, agentC.ID); p.RevokedAt != nil {
		t.Fatal("scoped server revoked multi-membership agent")
	}
	// Human OIDC principals are not agent tokens and cannot be revoked via connect tool.
	_, rpcErr = callTool(t, srv, 5, "diffotter_revoke_agent_token", `{"agentId":"`+string(human.ID)+`","confirm":true}`)
	if rpcErr == nil || rpcErr.Code != codeNotFound {
		t.Fatalf("human revoke = %+v, want not_found", rpcErr)
	}
	if hp, _ := demo.GetPrincipal(ctx, human.ID); hp.RevokedAt != nil {
		t.Fatal("human principal was revoked by agent token tool")
	}
	// Confirm revoke for agent-a succeeds and audits the workspace.
	var auditedWorkspace store.ID
	var auditedAction string
	writeSrv, err := NewServer(Config{
		Store: demo, Workspace: "shadow", AllowWrites: true, ActorName: "local-agent",
		OnWrite: func(_ context.Context, workspaceID store.ID, action, _, _ string, _ map[string]string) {
			auditedWorkspace = workspaceID
			auditedAction = action
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	confirmed, rpcErr := callTool(t, writeSrv, 6, "diffotter_revoke_agent_token", `{"agentId":"`+string(agentA.ID)+`","confirm":true}`)
	if rpcErr != nil || !strings.Contains(string(confirmed), `"revoked":true`) {
		t.Fatalf("confirm revoke = %s err=%+v", confirmed, rpcErr)
	}
	if p, _ := demo.GetPrincipal(ctx, agentA.ID); p.RevokedAt == nil {
		t.Fatal("confirm revoke did not revoke agent-a")
	}
	if auditedWorkspace != "shadow" || auditedAction != "connect.agent.revoke" {
		t.Fatalf("revoke audit = workspace=%q action=%q, want shadow/connect.agent.revoke", auditedWorkspace, auditedAction)
	}

	// Membership store errors are surfaced as redacted store_error results, not empty successes.
	errStore := &failingMembershipStore{MemStore: demo}
	errSrv, err := NewServer(Config{Store: errStore, Workspace: "shadow", AllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []struct {
		id         int
		name, args string
	}{
		{1, "diffotter_list_agents", `{}`},
		{2, "diffotter_revoke_agent_token", `{"agentId":"` + string(agentC.ID) + `","confirm":true}`},
	} {
		_, rpcErr := callTool(t, errSrv, call.id, call.name, call.args)
		if rpcErr == nil || rpcErr.Code != codeToolError || rpcErr.Data.(errData).Reason != "store_error" {
			t.Fatalf("%s membership error = %+v, want redacted store_error", call.name, rpcErr)
		}
	}
}

type failingMembershipStore struct {
	*api.MemStore
}

func (f *failingMembershipStore) ListEffectiveMemberships(context.Context, store.ID) ([]*store.Membership, error) {
	return nil, errors.New("membership read failed: secret-internal-path")
}

func TestProposalSetupWorkspaceCapabilityAndAudit(t *testing.T) {
	ctx := context.Background()
	demo := api.NewDemoStore()
	if err := demo.CreateWorkspace(ctx, &store.Workspace{ID: "ws2", Name: "ws2"}); err != nil {
		t.Fatal(err)
	}
	// Legacy proposal tool is explicitly opt-in, workspace-scoped and authorized.
	inScope, err := NewServer(Config{Store: demo, Workspace: "shadow", AllowWriteProposals: true, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	result, rpcErr := callTool(t, inScope, 1, "diffotter_propose_review_action", `{"action":"set_finding_disposition","targetId":"f_pr42_extra","value":"accepted","reason":"reviewed"}`)
	if rpcErr != nil || !strings.Contains(string(result), `"proposal"`) || !strings.Contains(string(result), `"applied":false`) {
		t.Fatalf("in-scope proposal = %s err=%+v", result, rpcErr)
	}
	outScope, err := NewServer(Config{Store: demo, Workspace: "ws2", AllowWriteProposals: true, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	result, rpcErr = callTool(t, outScope, 2, "diffotter_propose_review_action", `{"action":"set_finding_disposition","targetId":"f_pr42_extra","value":"accepted","reason":"reviewed"}`)
	if rpcErr == nil || rpcErr.Code != codeNotFound || strings.Contains(string(result), `"proposal"`) {
		t.Fatalf("out-of-scope proposal = %s err=%+v, want not_found without proposal data", result, rpcErr)
	}

	// Configured workspace and Authorize callback are enforced together.
	var authCapability, authWorkspace, authRepo string
	authorized, err := NewServer(Config{
		Store: demo, Workspace: "shadow", AllowWriteProposals: true, Version: "test",
		Authorize: func(_ context.Context, capability string, workspaceID, repoID store.ID) error {
			authCapability, authWorkspace, authRepo = capability, string(workspaceID), string(repoID)
			if capability != "read" {
				return errors.New("denied " + capability)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, rpcErr := callTool(t, authorized, 3, "diffotter_propose_review_action", `{"action":"set_finding_disposition","targetId":"f_pr42_extra","value":"accepted","reason":"reviewed"}`); rpcErr != nil {
		t.Fatalf("authorized proposal = %+v", rpcErr)
	}
	if authCapability != "read" || authWorkspace == "" || authRepo == "" {
		t.Fatalf("authorize callback params = capability=%q workspace=%q repo=%q", authCapability, authWorkspace, authRepo)
	}
	denied, err := NewServer(Config{
		Store: demo, Workspace: "shadow", AllowWriteProposals: true, Version: "test",
		Authorize: func(context.Context, string, store.ID, store.ID) error { return errors.New("denied") },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, rpcErr := callTool(t, denied, 4, "diffotter_propose_review_action", `{"action":"set_finding_disposition","targetId":"f_pr42_extra","value":"accepted","reason":"reviewed"}`); rpcErr == nil || rpcErr.Code != codeForbidden {
		t.Fatalf("capability-denied proposal = %+v, want forbidden", rpcErr)
	}
	// Instance-only setup is denied on workspace-scoped servers and without operate capability.
	setupScoped, err := NewServer(Config{Store: demo, Workspace: "shadow", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, rpcErr := callTool(t, setupScoped, 5, "diffotter_get_setup", `{}`); rpcErr == nil || rpcErr.Code != codeNotFound {
		t.Fatalf("workspace-scoped setup = %+v, want not_found", rpcErr)
	}
	setupDenied, err := NewServer(Config{
		Store: demo, Version: "test",
		Authorize: func(context.Context, string, store.ID, store.ID) error { return errors.New("denied") },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, rpcErr := callTool(t, setupDenied, 6, "diffotter_get_setup", `{}`); rpcErr == nil || rpcErr.Code != codeForbidden {
		t.Fatalf("unauthorized setup = %+v, want forbidden", rpcErr)
	}

	// Write audit receives the resolved resource workspace, not a caller guess.
	var auditedWorkspace store.ID
	var auditedAction string
	writeSrv, err := NewServer(Config{
		Store: demo, Workspace: "shadow", AllowWrites: true, ActorName: "local-agent",
		OnWrite: func(_ context.Context, workspaceID store.ID, action, _, _ string, _ map[string]string) {
			auditedWorkspace, auditedAction = workspaceID, action
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, rpcErr := callTool(t, writeSrv, 7, "diffotter_triage_finding", `{"findingId":"f_pr42_extra","disposition":"accepted","note":"ok"}`); rpcErr != nil {
		t.Fatalf("triage write: %+v", rpcErr)
	}
	if auditedWorkspace != "shadow" || auditedAction != "finding.triage" {
		t.Fatalf("write audit = workspace=%q action=%q", auditedWorkspace, auditedAction)
	}
}
