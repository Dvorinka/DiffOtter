package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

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
	if res.code != 200 || !strings.Contains(string(res.body), `"reason":"forbidden"`) {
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
	if res.code != 200 || !strings.Contains(string(res.body), `"disposition":"accepted"`) {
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
	if page.Events[0].PrincipalName != "bob" || page.Events[0].Outcome != store.AuditOutcomeSuccess {
		t.Fatalf("audit event identity/outcome = %+v", page.Events[0])
	}

	// Review token cannot operate (checks rerun requires operate).
	res = call(reviewTok, "diffotter_rerun_checks", map[string]any{"runId": "run1"})
	if res.code != 200 || !strings.Contains(string(res.body), `"reason":"forbidden"`) {
		t.Fatalf("review token rerun checks = %d %s", res.code, res.body)
	}

	// Review token cannot publish (publish requires operate).
	res = call(reviewTok, "diffotter_publish_review", map[string]any{"runId": "run1", "mode": "review_comment", "confirm": false})
	if res.code != 200 || !strings.Contains(string(res.body), `"reason":"forbidden"`) {
		t.Fatalf("review token publish preview = %d %s", res.code, res.body)
	}
	// Operate token gets a preview without confirm=true, and shadow publish stays refused.
	operateTok := f.tokens["erin"]
	res = call(operateTok, "diffotter_publish_review", map[string]any{"runId": "run1", "mode": "review_comment", "confirm": false})
	if res.code != 200 || !strings.Contains(string(res.body), `"confirmationRequired":true`) || strings.Contains(string(res.body), `"published":true`) {
		t.Fatalf("publish preview = %d %s", res.code, res.body)
	}
	res = call(operateTok, "diffotter_publish_review", map[string]any{"runId": "run1", "mode": "review_comment", "confirm": true})
	if res.code != 200 || strings.Contains(string(res.body), `"published":true`) {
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
	if rec.Code != 200 || !strings.Contains(string(body), `"reason":"forbidden"`) {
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
