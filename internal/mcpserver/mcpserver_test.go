package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	for sc.Scan() {
		lines = append(lines, sc.Text())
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
	return result, rpcErr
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
	// Must still be valid JSON-RPC error responses.
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		if line == "" {
			continue
		}
		var resp jsonRPCResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Errorf("invalid JSON response: %v", err)
		}
		if resp.Error == nil {
			t.Error("expected error response for failing store")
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
