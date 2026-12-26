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

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func runAgentRPC(t *testing.T, srv *Server, input string) (json.RawMessage, *rpcError) {
	t.Helper()
	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(input+"\n"), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	sc := bufio.NewScanner(&out)
	sc.Buffer(make([]byte, 0, 4096), 512*1024)
	if !sc.Scan() {
		t.Fatalf("no response")
	}
	var resp jsonRPCResponse
	if err := json.Unmarshal(sc.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v\n%s", err, sc.Text())
	}
	res, _ := json.Marshal(resp.Result)
	if resp.Error != nil {
		return res, resp.Error
	}
	if strings.Contains(input, `"method":"tools/call"`) {
		payload, env, err := decodeCallToolResultRaw(t, res)
		if err != nil {
			t.Fatalf("tools/call CallToolResult invalid: %v\n%s", err, res)
		}
		if env.IsError {
			return payload, toolErrorFromPayload(t, payload)
		}
		return payload, nil
	}
	return res, nil
}

func TestStdioDefaultReadOnlyWriteDisabledAndAuthorizedWriteAudited(t *testing.T) {
	demo := api.NewDemoStore()
	srv, err := NewServer(Config{Store: demo, Version: "test", ActorName: "stdio-agent"})
	if err != nil {
		t.Fatal(err)
	}
	// Default stdio is read-only: write tool call is refused and mutates nothing.
	_, rpcErr := runAgentRPC(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"diffotter_triage_finding","arguments":{"findingId":"f_pr42_extra","disposition":"accepted"}}}`)
	if rpcErr == nil || !strings.Contains(string(mustJSON(rpcErr)), "write_disabled") {
		t.Fatalf("read-only stdio triage error = %+v", rpcErr)
	}
	f, _ := demo.GetFinding(context.Background(), "f_pr42_extra")
	if f.Disposition != store.DispositionOpen {
		t.Fatalf("read-only server mutated finding: %q", f.Disposition)
	}

	// With --allow-write equivalent, triage writes and audits with actor identity.
	writeSrv, err := NewServer(Config{Store: demo, Version: "test", AllowWrites: true, ActorName: "stdio-agent"})
	if err != nil {
		t.Fatal(err)
	}
	result, rpcErr := runAgentRPC(t, writeSrv, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"diffotter_triage_finding","arguments":{"findingId":"f_pr42_extra","disposition":"accepted","note":"stdio triage"}}}`)
	if rpcErr != nil {
		t.Fatalf("allow-write triage error = %+v", rpcErr)
	}
	if !strings.Contains(string(result), `"disposition":"accepted"`) || !strings.Contains(string(result), `"audited":true`) {
		t.Fatalf("triage result = %s", result)
	}
	f, _ = demo.GetFinding(context.Background(), "f_pr42_extra")
	if f.Disposition != store.DispositionAccepted {
		t.Fatalf("disposition = %q after allow-write triage", f.Disposition)
	}
	page, err := demo.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "finding.triage", PrincipalID: "stdio-agent"})
	if err != nil || page == nil || len(page.Events) == 0 {
		t.Fatalf("audit entry missing: page=%+v err=%v", page, err)
	}
	if page.Events[0].PrincipalName != "stdio-agent" || page.Events[0].Outcome != store.AuditOutcomeSuccess {
		t.Fatalf("audit event = %+v", page.Events[0])
	}

	// An Authorize callback (scoped token path) denies writes even when AllowWrites is set.
	deniedSrv, err := NewServer(Config{
		Store: demo, Version: "test", AllowWrites: true, ActorName: "read-token",
		Authorize: func(ctx context.Context, capability string, workspaceID, repoID store.ID) error {
			if capability != "read" {
				return errors.New("forbidden")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, rpcErr = runAgentRPC(t, deniedSrv, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"diffotter_triage_finding","arguments":{"findingId":"f_pr42_extra","disposition":"dismissed"}}}`)
	if rpcErr == nil || !strings.Contains(string(mustJSON(rpcErr)), "forbidden") {
		t.Fatalf("authorized read token write error = %+v", rpcErr)
	}
	f, _ = demo.GetFinding(context.Background(), "f_pr42_extra")
	if f.Disposition != store.DispositionAccepted {
		t.Fatalf("denied write mutated finding: %q", f.Disposition)
	}
}

func TestStdioPaginationResourcesPromptsAndToolListSize(t *testing.T) {
	srv, err := NewServer(Config{Store: api.NewDemoStore(), Version: "test", AllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	// tools/list is bounded and carries annotations and examples.
	var out bytes.Buffer
	_ = srv.Serve(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"), &out)
	if out.Len() > MaxResponseBytes {
		t.Fatalf("tools/list response %d bytes exceeds bound", out.Len())
	}
	if !strings.Contains(out.String(), `"readOnlyHint":true`) || !strings.Contains(out.String(), `"destructiveHint":false`) || !strings.Contains(out.String(), `"example":`) {
		t.Fatalf("tools/list missing annotations or examples")
	}
	// Paginated search returns nextCursor.
	result, rpcErr := runAgentRPC(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"diffotter_search_reviews","arguments":{"limit":1}}}`)
	if rpcErr != nil || !strings.Contains(string(result), `"nextCursor":`) {
		t.Fatalf("search_reviews pagination = %s err=%+v", result, rpcErr)
	}
	// Export truncation with continuation.
	result, rpcErr = runAgentRPC(t, srv, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"diffotter_export_review","arguments":{"runId":"run_pr42_latest","format":"markdown","maxBytes":128}}}`)
	if rpcErr != nil || !strings.Contains(string(result), `"truncated":true`) || !strings.Contains(string(result), `"nextOffset":128`) || !strings.Contains(string(result), `"untrustedData":true`) {
		t.Fatalf("export truncation = %s err=%+v", result, rpcErr)
	}
	// Docs resource and review resource.
	result, rpcErr = runAgentRPC(t, srv, `{"jsonrpc":"2.0","id":4,"method":"resources/read","params":{"uri":"diffotter://docs/cli"}}`)
	if rpcErr != nil || !strings.Contains(string(result), "DiffOtter") {
		t.Fatalf("docs cli resource err=%+v", rpcErr)
	}
	result, rpcErr = runAgentRPC(t, srv, `{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"diffotter://reviews/run_pr42_latest/diff"}}`)
	if rpcErr != nil || !strings.Contains(string(result), `\"untrustedData\": true`) {
		t.Fatalf("diff resource missing untrusted marker: %s err=%+v", result, rpcErr)
	}
	// Prompt list/get.
	result, rpcErr = runAgentRPC(t, srv, `{"jsonrpc":"2.0","id":6,"method":"prompts/list"}`)
	if rpcErr != nil || !strings.Contains(string(result), "local_review_export") {
		t.Fatalf("prompts/list err=%+v", rpcErr)
	}
	result, rpcErr = runAgentRPC(t, srv, `{"jsonrpc":"2.0","id":7,"method":"prompts/get","params":{"name":"explain_finding","arguments":{"findingId":"f_pr42_extra"}}}`)
	if rpcErr != nil || !strings.Contains(string(result), "untrusted") {
		t.Fatalf("prompts/get err=%+v result=%s", rpcErr, result)
	}
}
