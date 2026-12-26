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
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func phase3TokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func mcpCallPayload(t *testing.T, f *teamFixture, token, name string, args map[string]any, expectError bool) (map[string]any, string) {
	t.Helper()
	rec, body := f.do(t, http.MethodPost, "/v1/mcp", token, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("%s HTTP %d: %s", name, rec.Code, body)
	}
	if expectError {
		return nil, apiMCPToolErrorReason(t, body)
	}
	return apiMCPToolSuccess(t, body), ""
}

func TestMCPHTTPAgentToolsWorkspaceAndPrincipalIsolation(t *testing.T) {
	f := newTeamFixture(t)
	op := f.opToken
	createAgent := func(name, workspace string) (id, token string) {
		t.Helper()
		rec, body := f.do(t, http.MethodPost, "/v1/connect/agents", op, map[string]any{"name": name, "workspace": workspace})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", name, rec.Code, body)
		}
		var out struct {
			Agent struct {
				ID string `json:"id"`
			} `json:"agent"`
			Token string `json:"token"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		return out.Agent.ID, out.Token
	}
	agentWS1ID, agentWS1Token := createAgent("phase3-ws1", "ws1")
	agentWS2ID, _ := createAgent("phase3-ws2", "ws2")
	agentMultiID, _ := createAgent("phase3-multi", "ws1")
	if _, err := f.ms.CreateMembership(context.Background(), &store.Membership{
		PrincipalID: store.ID(agentMultiID), WorkspaceID: "ws2", Capability: "operate",
	}); err != nil {
		t.Fatal(err)
	}
	humanOIDC := &store.Principal{Name: "phase3-human-oidc", TokenHash: "hash-phase3-oidc", OIDCIssuer: "https://idp.example.test", OIDCSubject: "user-1"}
	if err := f.ms.CreatePrincipal(context.Background(), humanOIDC); err != nil {
		t.Fatal(err)
	}
	humanSCIM := &store.Principal{Name: "phase3-human-scim", TokenHash: "hash-phase3-scim", ExternalID: "ext-1", DisplayName: "Human SCIM"}
	if err := f.ms.CreatePrincipal(context.Background(), humanSCIM); err != nil {
		t.Fatal(err)
	}
	for _, human := range []*store.Principal{humanOIDC, humanSCIM} {
		if _, err := f.ms.CreateMembership(context.Background(), &store.Membership{PrincipalID: human.ID, WorkspaceID: "ws1", Capability: "operate"}); err != nil {
			t.Fatal(err)
		}
	}

	// REST Connect list excludes human OIDC/SCIM principals and still includes
	// existing agent tokens.
	rec, listBody := f.do(t, http.MethodGet, "/v1/connect/agents", op, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list connect agents = %d %s", rec.Code, listBody)
	}
	var listed struct {
		Agents []struct {
			ID string `json:"id"`
		} `json:"agents"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(listBody, &listed); err != nil {
		t.Fatal(err)
	}
	listedIDs := map[string]bool{}
	for _, a := range listed.Agents {
		listedIDs[a.ID] = true
	}
	for _, want := range []string{agentWS1ID, agentWS2ID, agentMultiID} {
		if !listedIDs[want] {
			t.Fatalf("REST list missing agent %s: %s", want, listBody)
		}
	}
	for _, human := range []*store.Principal{humanOIDC, humanSCIM} {
		if listedIDs[string(human.ID)] || strings.Contains(string(listBody), human.Name) {
			t.Fatalf("REST list exposed human principal %s: %s", human.Name, listBody)
		}
		rec, body := f.do(t, http.MethodDelete, "/v1/connect/agents/"+string(human.ID)+"?confirm=true", op, nil)
		if rec.Code != http.StatusNotFound || strings.Contains(string(body), `"revoked":true`) {
			t.Fatalf("REST revoke human %s = %d %s, want 404", human.Name, rec.Code, body)
		}
		if p, _ := f.ms.GetPrincipal(context.Background(), human.ID); p.RevokedAt != nil {
			t.Fatalf("human principal %s was revoked", human.Name)
		}
	}

	// Scoped operate token (erin, ws1) lists only ws1 memberships of agent
	// tokens; it does not disclose ws2 names or human principals/tokens.
	payload, _ := mcpCallPayload(t, f, f.tokens["erin"], "diffotter_list_agents", map[string]any{}, false)
	agentList, _ := payload["agents"].([]any)
	seen := map[string]map[string]any{}
	for _, raw := range agentList {
		item, _ := raw.(map[string]any)
		seen[item["name"].(string)] = item
	}
	if seen["phase3-ws1"] == nil || seen["phase3-multi"] == nil || seen["phase3-ws2"] != nil {
		t.Fatalf("scoped MCP list agents = %+v", seen)
	}
	multi, _ := seen["phase3-multi"]
	workspaces, _ := multi["workspaces"].([]any)
	caps, _ := multi["capabilities"].([]any)
	if len(workspaces) != 1 || workspaces[0] != "ws1" || len(caps) != 1 || caps[0] != "read" {
		t.Fatalf("multi-membership agent disclosed out-of-scope metadata: %+v", multi)
	}
	for _, name := range []string{"phase3-human-oidc", "phase3-human-scim"} {
		if seen[name] != nil {
			t.Fatalf("MCP list exposed human principal %s", name)
		}
	}
	rec, scopedBody := f.do(t, http.MethodPost, "/v1/mcp", f.tokens["erin"], map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "diffotter_list_agents", "arguments": map[string]any{}},
	})
	if rec.Code != http.StatusOK || strings.Contains(string(scopedBody), "ws2") || strings.Contains(string(scopedBody), "phase3-human") || strings.Contains(string(scopedBody), agentWS1Token) {
		t.Fatalf("scoped MCP list leaked unrelated data: %s", scopedBody)
	}

	// Read-only token cannot list or preview/revoke.
	if _, reason := mcpCallPayload(t, f, f.tokens["alice"], "diffotter_list_agents", map[string]any{}, true); reason != "forbidden" {
		t.Fatalf("read token list reason = %q", reason)
	}
	if _, reason := mcpCallPayload(t, f, f.tokens["alice"], "diffotter_revoke_agent_token", map[string]any{"agentId": agentWS1ID}, true); reason != "forbidden" {
		t.Fatalf("read token revoke preview reason = %q", reason)
	}
	// Preview is authorized for ws1 and changes nothing.
	preview, _ := mcpCallPayload(t, f, f.tokens["erin"], "diffotter_revoke_agent_token", map[string]any{"agentId": agentWS1ID}, false)
	if preview["confirmationRequired"] != true || preview["revoked"] != false {
		t.Fatalf("preview = %+v", preview)
	}
	if p, _ := f.ms.GetPrincipal(context.Background(), store.ID(agentWS1ID)); p.RevokedAt != nil {
		t.Fatal("preview revoked ws1 agent")
	}
	// Multi-membership target cannot be globally revoked from a ws1-only token.
	if _, reason := mcpCallPayload(t, f, f.tokens["erin"], "diffotter_revoke_agent_token", map[string]any{"agentId": agentMultiID, "confirm": true}, true); reason != "not_found" {
		t.Fatalf("multi-membership revoke reason = %q", reason)
	}
	if p, _ := f.ms.GetPrincipal(context.Background(), store.ID(agentMultiID)); p.RevokedAt != nil {
		t.Fatal("ws1 token revoked multi-membership agent")
	}
	// Human principal cannot be revoked through agent tool.
	if _, reason := mcpCallPayload(t, f, f.tokens["erin"], "diffotter_revoke_agent_token", map[string]any{"agentId": string(humanOIDC.ID), "confirm": true}, true); reason != "not_found" {
		t.Fatalf("human revoke reason = %q", reason)
	}
	if p, _ := f.ms.GetPrincipal(context.Background(), humanOIDC.ID); p.RevokedAt != nil {
		t.Fatal("human OIDC principal revoked through agent tool")
	}
	// Confirm revoke succeeds and audits the resolved ws1 workspace.
	confirmed, _ := mcpCallPayload(t, f, f.tokens["erin"], "diffotter_revoke_agent_token", map[string]any{"agentId": agentWS1ID, "confirm": true}, false)
	if confirmed["revoked"] != true {
		t.Fatalf("confirmed revoke = %+v", confirmed)
	}
	if rec, _ := f.do(t, http.MethodGet, "/v1/me", agentWS1Token, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked agent token still accepted: %d", rec.Code)
	}
	page, err := f.ms.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "connect.agent.revoke", PrincipalID: f.ids["erin"], Limit: 10})
	if err != nil || page == nil || len(page.Events) == 0 || page.Events[0].WorkspaceID != "ws1" {
		t.Fatalf("revoke audit = %+v err=%v", page, err)
	}
}

func TestScopedTokenDefaultWorkspaceQueueLearnedRulesAndPolicyOverrides(t *testing.T) {
	f := newTeamFixture(t)
	ctx := context.Background()
	const token = "dot_phase3_single_ws2_secret"
	p := &store.Principal{Name: "phase3-single-ws2", TokenHash: phase3TokenHash(token), Description: "single workspace agent"}
	if err := f.ms.CreatePrincipal(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ms.CreateMembership(ctx, &store.Membership{PrincipalID: p.ID, WorkspaceID: "ws2", Capability: "review"}); err != nil {
		t.Fatal(err)
	}
	f.ms.learnedRules["lr2"] = &store.LearnedRule{ID: "lr2", WorkspaceID: "ws2", Category: "style", Reason: "ws2 rule", Status: store.LearnedRuleProposed, ProposedBy: "operator", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	if _, err := f.ms.SetPolicyOverride(ctx, &store.PolicyOverride{WorkspaceID: "ws2", Policy: json.RawMessage(`{"schemaVersion":1,"minSeverity":"warning","failOn":"warning"}`), UpdatedBy: "operator"}); err != nil {
		t.Fatal(err)
	}
	// Queue, learned rules and workspace policy override work with only the
	// copied Connect URL/token (no workspace query and no workspace argument).
	queue, _ := mcpCallPayload(t, f, token, "diffotter_get_workspace_queue", map[string]any{}, false)
	if queue["workspaceId"] != "ws2" {
		t.Fatalf("default workspace queue = %+v", queue)
	}
	rules, _ := mcpCallPayload(t, f, token, "diffotter_list_learned_rules", map[string]any{}, false)
	if rules["count"] != json.Number("1") || !strings.Contains(fmtJSON(rules), `"id":"lr2"`) {
		t.Fatalf("default workspace learned rules = %+v", rules)
	}
	pol, _ := mcpCallPayload(t, f, token, "diffotter_get_policy", map[string]any{}, false)
	if !strings.Contains(fmtJSON(pol), `"scope":"workspace"`) || !strings.Contains(fmtJSON(pol), `"source":"policy_override"`) {
		t.Fatalf("default workspace policy override = %+v", pol)
	}
	// REST equivalents also default to the single ws2 workspace.
	rec, body := f.do(t, http.MethodGet, "/v1/workspace/queue", token, nil)
	if rec.Code != http.StatusOK || !strings.Contains(string(body), `"workspace":"ws2"`) || !strings.Contains(string(body), `"items"`) {
		t.Fatalf("REST default queue = %d %s", rec.Code, body)
	}
	rec, body = f.do(t, http.MethodPost, "/v1/policy/explain", token, map[string]any{"layers": []map[string]any{{"scope": "workspace", "source": "policy_override", "policyJson": `{"schemaVersion":1,"minSeverity":"warning","failOn":"warning"}`}}})
	if rec.Code != http.StatusOK || !strings.Contains(string(body), `"valid":true`) {
		t.Fatalf("REST policy explain = %d %s", rec.Code, body)
	}

	// Multi-workspace grant is ambiguous: tools require explicit selection and
	// do not silently pick one workspace.
	const multiToken = "dot_phase3_multi_ws_secret"
	multi := &store.Principal{Name: "phase3-multi-ws", TokenHash: phase3TokenHash(multiToken)}
	if err := f.ms.CreatePrincipal(ctx, multi); err != nil {
		t.Fatal(err)
	}
	for _, ws := range []string{"ws1", "ws2"} {
		if _, err := f.ms.CreateMembership(ctx, &store.Membership{PrincipalID: multi.ID, WorkspaceID: store.ID(ws), Capability: "read"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, reason := mcpCallPayload(t, f, multiToken, "diffotter_get_workspace_queue", map[string]any{}, true); reason != "invalid_params" {
		t.Fatalf("multi-workspace default queue reason = %q", reason)
	}
	explicit, _ := mcpCallPayload(t, f, multiToken, "diffotter_get_workspace_queue", map[string]any{"workspace": "ws1"}, false)
	if explicit["workspaceId"] != "ws1" {
		t.Fatalf("multi-workspace explicit queue = %+v", explicit)
	}

	// Repository-only grant must not be broadened to a workspace default.
	const repoToken = "dot_phase3_repo_only_secret"
	repoOnly := &store.Principal{Name: "phase3-repo-only", TokenHash: phase3TokenHash(repoToken)}
	if err := f.ms.CreatePrincipal(ctx, repoOnly); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ms.CreateMembership(ctx, &store.Membership{PrincipalID: repoOnly.ID, WorkspaceID: "ws1", RepositoryID: "r1", Capability: "review"}); err != nil {
		t.Fatal(err)
	}
	if _, reason := mcpCallPayload(t, f, repoToken, "diffotter_get_workspace_queue", map[string]any{}, true); reason != "invalid_params" {
		t.Fatalf("repo-only default queue reason = %q", reason)
	}
	if _, reason := mcpCallPayload(t, f, repoToken, "diffotter_get_workspace_queue", map[string]any{"workspace": "ws1"}, true); reason != "forbidden" {
		t.Fatalf("repo-only explicit queue reason = %q", reason)
	}
	if _, reason := mcpCallPayload(t, f, repoToken, "diffotter_list_learned_rules", map[string]any{"workspace": "ws1"}, true); reason != "forbidden" {
		t.Fatalf("repo-only learned rules reason = %q", reason)
	}
	repoPolicy, _ := mcpCallPayload(t, f, repoToken, "diffotter_get_policy", map[string]any{"repository": "octo/one"}, false)
	if !strings.Contains(fmtJSON(repoPolicy), `"layers"`) {
		t.Fatalf("repo-only repository policy = %+v", repoPolicy)
	}
}

func fmtJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

type failingConnectMembershipStore struct {
	*MemStore
}

func (f *failingConnectMembershipStore) ListEffectiveMemberships(context.Context, store.ID) ([]*store.Membership, error) {
	return nil, context.DeadlineExceeded
}

func TestConnectAPIMembershipErrorsAreRedactedAndNonDisclosing(t *testing.T) {
	ms := NewMemStore()
	ctx := context.Background()
	if err := ms.CreateWorkspace(ctx, &store.Workspace{ID: "ws1", Name: "ws1"}); err != nil {
		t.Fatal(err)
	}
	agent := &store.Principal{Name: "phase3-error-agent", TokenHash: "hash-error-agent"}
	if err := ms.CreatePrincipal(ctx, agent); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.CreateMembership(ctx, &store.Membership{PrincipalID: agent.ID, WorkspaceID: "ws1", Capability: "read"}); err != nil {
		t.Fatal(err)
	}
	storeErr := &failingConnectMembershipStore{MemStore: ms}
	srv := New(storeErr, WithAPIToken("operator-token"), WithTeamMode(true))
	mux := http.NewServeMux()
	srv.Mux(mux)
	do := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewReader(nil))
		req.Header.Set("Authorization", "Bearer operator-token")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/v1/connect/agents", "/v1/connect/agents/" + string(agent.ID)} {
		method := http.MethodGet
		if strings.Contains(path, "/agents/") {
			method = http.MethodDelete
		}
		rec := do(method, path)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("%s %s = %d %s, want 500", method, path, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "context deadline") || strings.Contains(rec.Body.String(), "DeadlineExceeded") || strings.Contains(rec.Body.String(), "ListEffectiveMemberships") {
			t.Fatalf("membership error leaked internals: %s", rec.Body.String())
		}
	}
	if p, _ := ms.GetPrincipal(ctx, agent.ID); p.RevokedAt != nil {
		t.Fatal("membership error still revoked agent")
	}
}
