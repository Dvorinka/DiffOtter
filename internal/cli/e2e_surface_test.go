package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func e2eFixturePatch(t *testing.T) (repo, patch string) {
	t.Helper()
	repo = newTestRepo(t)
	writeFile(t, repo, "app.js", "export function run(value) {\n  return value;\n}\n")
	commitAll(t, repo, "initial")
	writeFile(t, repo, "app.js", "export function run(value) {\n  debugger;\n  return eval(value);\n}\n")
	snap, err := snapshot.Capture(snapshot.Options{Dir: repo, Mode: snapshot.ModeWorkingTree})
	if err != nil {
		t.Fatalf("capture fixture patch: %v", err)
	}
	if len(snap.Patch) == 0 {
		t.Fatal("fixture patch is empty")
	}
	return repo, string(snap.Patch)
}

func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

type e2eServer struct {
	baseURL string
	token   string
	addr    string
	cmd     *exec.Cmd
}

func startE2EServer(t *testing.T, binPath, dsn, cfgDir string) *e2eServer {
	t.Helper()
	addr := freeLoopbackAddr(t)
	token := "e2e-operator-token"
	cmd := exec.Command(binPath, "api", "serve", "--dsn", dsn, "--listen", addr, "--auto-migrate", "--log-format", "off", "--config", filepath.Join(cfgDir, ".diffotter.config.json"))
	cmd.Env = filteredEnv(
		"DIFFOTTER_API_TOKEN="+token,
		"DIFFOTTER_CONFIG="+filepath.Join(cfgDir, ".diffotter.config.json"),
		"DIFFOTTER_TEAM_MODE=false",
		"DIFFOTTER_PROFILES_FILE="+filepath.Join(cfgDir, "profiles.json"),
		"DIFFOTTER_API_URL=",
		"DIFFOTTER_WORKSPACE=",
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start api serve: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})
	baseURL := "http://" + addr
	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get(baseURL + "/v1/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not become healthy: %v\n%s", err, out.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	return &e2eServer{baseURL: baseURL, token: token, addr: addr, cmd: cmd}
}

type e2eRPCClient struct {
	base   string
	token  string
	client *http.Client
	nextID int
}

func (c *e2eRPCClient) call(t *testing.T, method string, params any) map[string]any {
	t.Helper()
	c.nextID++
	reqBody := map[string]any{"jsonrpc": "2.0", "id": c.nextID, "method": method}
	if params != nil {
		reqBody["params"] = params
	}
	raw, _ := json.Marshal(reqBody)
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(c.base, "/")+"/v1/mcp", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-DiffOtter-Client", "e2e-http-client")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s HTTP %d: %s", method, resp.StatusCode, body)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%s decode: %v\n%s", method, err, body)
	}
	if errObj, ok := out["error"]; ok && errObj != nil {
		t.Fatalf("%s RPC error: %v", method, errObj)
	}
	result, _ := out["result"].(map[string]any)
	if result == nil {
		t.Fatalf("%s missing result: %s", method, body)
	}
	return result
}

// decodeE2EToolWire validates the MCP CallToolResult envelope independently of
// the server implementation and returns the decoded text payload.
func decodeE2EToolWire(t *testing.T, result map[string]any, version string) map[string]any {
	t.Helper()
	for key := range result {
		switch key {
		case "content", "isError", "structuredContent", "_meta":
		default:
			t.Fatalf("%s CallToolResult leaked top-level key %q: %+v", version, key, result)
		}
	}
	content, ok := result["content"].([]any)
	if !ok || len(content) == 0 {
		t.Fatalf("%s CallToolResult content missing: %+v", version, result)
	}
	block, _ := content[0].(map[string]any)
	if block["type"] != "text" {
		t.Fatalf("%s CallToolResult first content type = %v", version, block["type"])
	}
	text, _ := block["text"].(string)
	var payload map[string]any
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("%s CallToolResult text is not JSON: %v\n%s", version, err, text)
	}
	if isError, ok := result["isError"].(bool); ok && isError {
		t.Fatalf("%s unexpected tool error: %s", version, text)
	}
	structured, hasStructured := result["structuredContent"].(map[string]any)
	if version == "2025-06-18" {
		if !hasStructured || structured == nil {
			t.Fatalf("%s expected structuredContent: %+v", version, result)
		}
		a, _ := json.Marshal(payload)
		b, _ := json.Marshal(structured)
		if string(a) != string(b) {
			t.Fatalf("%s text payload differs from structuredContent:\ntext=%s\nstructured=%s", version, a, b)
		}
	} else if _, exists := result["structuredContent"]; exists {
		t.Fatalf("%s must not include structuredContent: %+v", version, result)
	}
	return payload
}

func (c *e2eRPCClient) tool(t *testing.T, name string, args map[string]any) map[string]any {
	t.Helper()
	res := c.call(t, "tools/call", map[string]any{"name": name, "arguments": args})
	return decodeE2EToolWire(t, res, "2025-03-26")
}

func (c *e2eRPCClient) notify(t *testing.T, method string) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	req, _ := http.NewRequest(http.MethodPost, strings.TrimRight(c.base, "/")+"/v1/mcp", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("%s status %d, want 202", method, resp.StatusCode)
	}
}

func cliCommand(t *testing.T, binPath, dir string, env []string, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(binPath, args...)
	cmd.Dir = dir
	cmd.Env = env
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("run %v: %v", args, err)
		}
	}
	return code, out.String(), errOut.String()
}

type stdioRPC struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	sc     *bufio.Scanner
	stderr *bytes.Buffer
	id     int
}

func startStdioRPC(t *testing.T, binPath, dsn, cfgPath string) *stdioRPC {
	t.Helper()
	cmd := exec.Command(binPath, "mcp", "serve", "--dsn", dsn, "--allow-write", "--config", cfgPath)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start stdio mcp: %v", err)
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 4096), 1024*1024)
	c := &stdioRPC{cmd: cmd, stdin: stdin, sc: sc, stderr: &stderr}
	t.Cleanup(func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})
	return c
}

func (c *stdioRPC) call(t *testing.T, method string, params any) map[string]any {
	t.Helper()
	c.id++
	req := map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method}
	if params != nil {
		req["params"] = params
	}
	raw, _ := json.Marshal(req)
	if _, err := c.stdin.Write(append(raw, '\n')); err != nil {
		t.Fatalf("stdio write: %v stderr=%s", err, c.stderr.String())
	}
	if !c.sc.Scan() {
		t.Fatalf("stdio no response for %s; stderr=%s err=%v", method, c.stderr.String(), c.sc.Err())
	}
	var resp struct {
		Result map[string]any `json:"result"`
		Error  any            `json:"error"`
	}
	if err := json.Unmarshal(c.sc.Bytes(), &resp); err != nil {
		t.Fatalf("stdio decode: %v\n%s", err, c.sc.Text())
	}
	if resp.Error != nil {
		t.Fatalf("stdio RPC error for %s: %v", method, resp.Error)
	}
	return resp.Result
}

func (c *stdioRPC) tool(t *testing.T, name string, args map[string]any) map[string]any {
	t.Helper()
	res := c.call(t, "tools/call", map[string]any{"name": name, "arguments": args})
	return decodeE2EToolWire(t, res, "2025-03-26")
}

func TestE2EReviewTriageExportSurfaces(t *testing.T) {
	dsn := createTestDatabase(t)
	ctx := context.Background()
	if _, err := postgres.Migrate(ctx, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pgStore, err := postgres.Open(dsn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = pgStore.Close() })
	repoDir, patchText := e2eFixturePatch(t)
	binPath := buildDiffOtter(t)
	cfgDir := t.TempDir()
	srv := startE2EServer(t, binPath, dsn, cfgDir)

	// ---- Flow 1: ONLY the CLI (real server over HTTP) ----
	env := filteredEnv(
		"DIFFOTTER_PROFILES_FILE="+filepath.Join(cfgDir, "profiles.json"),
		"DIFFOTTER_CONFIG="+filepath.Join(cfgDir, ".diffotter.config.json"),
		"DIFFOTTER_API_URL="+srv.baseURL,
		"DIFFOTTER_API_TOKEN="+srv.token,
		"DIFFOTTER_WORKSPACE=",
		"DIFFOTTER_PROFILE=",
	)
	code, out, errOut := cliCommand(t, binPath, repoDir, env, "local", "review", "--repo", "local/e2e-cli", "--workspace", "cliws", "--json")
	if code != 0 {
		t.Fatalf("CLI local review: code=%d err=%s out=%s", code, errOut, out)
	}
	var cliReview struct {
		RunID    string `json:"runId"`
		Snapshot string `json:"snapshotId"`
		Findings []struct {
			ID string `json:"id"`
		} `json:"findings"`
		FindingCount int `json:"findingCount"`
	}
	if err := json.Unmarshal([]byte(out), &cliReview); err != nil {
		t.Fatalf("decode CLI review: %v\n%s", err, out)
	}
	if cliReview.RunID == "" || cliReview.FindingCount < 1 || len(cliReview.Findings) == 0 {
		t.Fatalf("CLI review result = %+v", cliReview)
	}
	findingID := cliReview.Findings[0].ID
	code, out, errOut = cliCommand(t, binPath, repoDir, env, "findings", "triage", findingID, "--disposition", "accepted", "--note", "cli e2e triage", "--json")
	if code != 0 || !strings.Contains(out, `"disposition": "accepted"`) {
		t.Fatalf("CLI triage: code=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = cliCommand(t, binPath, repoDir, env, "runs", "export", cliReview.RunID, "--format", "sarif", "--json")
	if code != 0 {
		t.Fatalf("CLI export: code=%d err=%s out=%s", code, errOut, out)
	}
	var exportResp struct {
		Format  string `json:"format"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal([]byte(out), &exportResp); err != nil {
		t.Fatalf("decode CLI export: %v\n%s", err, out)
	}
	if exportResp.Format != "sarif" || !strings.Contains(exportResp.Content, `"version": "2.1.0"`) || !strings.Contains(exportResp.Content, findingID) {
		t.Fatalf("CLI export content mismatch: format=%s len=%d", exportResp.Format, len(exportResp.Content))
	}
	cliRun, err := pgStore.GetRun(ctx, store.ID(cliReview.RunID))
	if err != nil || cliRun.State != "completed" {
		t.Fatalf("CLI stored run = %+v err=%v", cliRun, err)
	}
	cliFindings, err := pgStore.ListFindings(ctx, store.ID(cliReview.RunID))
	if err != nil || len(cliFindings) == 0 {
		t.Fatalf("CLI stored findings = %v err=%v", cliFindings, err)
	}
	if cliFindings[0].Disposition != store.DispositionAccepted {
		t.Fatalf("CLI triage not persisted: %+v", cliFindings[0])
	}
	t.Logf("E2E CLI: run=%s snapshot=%s findings=%d triaged=%s exportBytes=%d", cliReview.RunID, cliReview.Snapshot, cliReview.FindingCount, findingID, len(exportResp.Content))

	// Provision a scoped review token for the HTTP MCP workspace.
	if err := pgStore.CreateWorkspace(ctx, &store.Workspace{ID: "mcphttp", Name: "mcphttp"}); err != nil {
		t.Fatalf("create mcphttp workspace: %v", err)
	}

	// ---- Flow 2: ONLY Streamable HTTP MCP with a scoped review token ----
	createBody, _ := json.Marshal(map[string]any{"name": "http-e2e-agent", "description": "http e2e", "workspace": "mcphttp", "capability": "review"})
	req, _ := http.NewRequest(http.MethodPost, srv.baseURL+"/v1/connect/agents", bytes.NewReader(createBody))
	req.Header.Set("Authorization", "Bearer "+srv.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("create agent token: %v", err)
	}
	createRaw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create agent token HTTP %d: %s", resp.StatusCode, createRaw)
	}
	var created struct {
		Agent struct {
			ID string `json:"id"`
		} `json:"agent"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(createRaw, &created); err != nil || created.Token == "" {
		t.Fatalf("decode agent create: %v %s", err, createRaw)
	}
	httpClient := &e2eRPCClient{base: srv.baseURL, token: created.Token, client: http.DefaultClient}
	initRes := httpClient.call(t, "initialize", map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "http-e2e-mcp", "version": "1"}})
	if initRes["protocolVersion"] != "2025-03-26" {
		t.Fatalf("HTTP MCP initialize = %+v", initRes)
	}
	httpClient.notify(t, "notifications/initialized")
	reviewRes := httpClient.tool(t, "diffotter_review_patch", map[string]any{"patch": patchText, "repository": "local/http-e2e", "workspace": "mcphttp"})
	httpRunID, _ := reviewRes["runId"].(string)
	httpSnapshotID, _ := reviewRes["snapshotId"].(string)
	httpFindings, _ := reviewRes["findings"].([]any)
	if httpRunID == "" || len(httpFindings) == 0 {
		t.Fatalf("HTTP MCP review_patch = %+v", reviewRes)
	}
	httpFindingID, _ := httpFindings[0].(map[string]any)["id"].(string)
	triageRes := httpClient.tool(t, "diffotter_triage_finding", map[string]any{"findingId": httpFindingID, "disposition": "accepted", "note": "http mcp e2e"})
	if triageRes["disposition"] != "accepted" {
		t.Fatalf("HTTP MCP triage = %+v", triageRes)
	}
	exportRes := httpClient.tool(t, "diffotter_export_review", map[string]any{"runId": httpRunID, "format": "sarif", "maxBytes": 65536})
	exportContent, _ := exportRes["content"].(string)
	if !strings.Contains(exportContent, `"version": "2.1.0"`) || !strings.Contains(exportContent, httpFindingID) {
		t.Fatalf("HTTP MCP export = %+v", exportRes)
	}
	if !strings.Contains(fmt.Sprint(exportRes["untrustedData"]), "true") {
		t.Fatalf("HTTP MCP export missing untrusted marker: %+v", exportRes)
	}
	// Independently validate the 2025-06-18 wire envelope through HTTP using
	// the negotiated protocol header.
	structuredReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 77, "method": "tools/call",
		"params": map[string]any{"name": "diffotter_search_reviews", "arguments": map[string]any{"limit": 1}, "_meta": map[string]any{"progressToken": "e2e-77"}},
	})
	req, _ = http.NewRequest(http.MethodPost, srv.baseURL+"/v1/mcp", bytes.NewReader(structuredReq))
	req.Header.Set("Authorization", "Bearer "+created.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("HTTP MCP 2025-06-18 request: %v", err)
	}
	structuredRaw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HTTP MCP 2025-06-18 status %d: %s", resp.StatusCode, structuredRaw)
	}
	var structuredResp struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(structuredRaw, &structuredResp); err != nil {
		t.Fatalf("decode 2025-06-18 MCP response: %v\n%s", err, structuredRaw)
	}
	structuredPayload := decodeE2EToolWire(t, structuredResp.Result, "2025-06-18")
	if structuredPayload["reviews"] == nil {
		t.Fatalf("2025-06-18 structured payload missing reviews: %+v", structuredPayload)
	}
	// REST POST /v1/reviews keeps its original body (no MCP wrapper).
	restBody, _ := json.Marshal(map[string]any{"patch": patchText, "repository": "local/rest-e2e", "workspace": "cliws"})
	req, _ = http.NewRequest(http.MethodPost, srv.baseURL+"/v1/reviews", bytes.NewReader(restBody))
	req.Header.Set("Authorization", "Bearer "+srv.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("REST POST /v1/reviews: %v", err)
	}
	restRaw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("REST POST /v1/reviews status %d: %s", resp.StatusCode, restRaw)
	}
	var restPayload map[string]any
	if err := json.Unmarshal(restRaw, &restPayload); err != nil {
		t.Fatalf("decode REST review: %v\n%s", err, restRaw)
	}
	if restPayload["runId"] == nil || restPayload["snapshotId"] == nil || restPayload["content"] != nil || restPayload["structuredContent"] != nil || restPayload["isError"] != nil {
		t.Fatalf("REST POST /v1/reviews wire body = %s", restRaw)
	}
	httpRun, err := pgStore.GetRun(ctx, store.ID(httpRunID))
	if err != nil || httpRun.State != "completed" {
		t.Fatalf("HTTP MCP stored run = %+v err=%v", httpRun, err)
	}
	httpStored, err := pgStore.ListFindings(ctx, store.ID(httpRunID))
	if err != nil || len(httpStored) == 0 || httpStored[0].Disposition != store.DispositionAccepted {
		t.Fatalf("HTTP MCP stored findings = %+v err=%v", httpStored, err)
	}
	auditPage, err := pgStore.ListAuditEvents(ctx, store.AuditEventFilter{Action: "finding.triage", PrincipalID: store.ID(created.Agent.ID), Limit: 10})
	if err != nil || auditPage == nil || len(auditPage.Events) == 0 {
		t.Fatalf("HTTP MCP write audit missing token identity: %+v err=%v", auditPage, err)
	}
	// Last-connected timestamp recorded by the scoped token on /v1/mcp.
	req, _ = http.NewRequest(http.MethodGet, srv.baseURL+"/v1/connect/agents", nil)
	req.Header.Set("Authorization", "Bearer "+srv.token)
	resp, _ = http.DefaultClient.Do(req)
	listRaw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(listRaw), `"lastConnectedAt":`) || !strings.Contains(string(listRaw), `"lastClient":"e2e-http-client"`) {
		t.Fatalf("HTTP MCP connection not recorded: %s", listRaw)
	}
	t.Logf("E2E HTTP MCP: run=%s snapshot=%s findings=%d triaged=%s exportBytes=%d", httpRunID, httpSnapshotID, len(httpStored), httpFindingID, len(exportContent))

	// ---- Flow 3: ONLY stdio MCP (real subprocess) ----
	stdio := startStdioRPC(t, binPath, dsn, filepath.Join(cfgDir, ".diffotter.config.json"))
	initStdio := stdio.call(t, "initialize", map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "stdio-e2e-client", "version": "1"}})
	if initStdio["protocolVersion"] != "2025-03-26" {
		t.Fatalf("stdio initialize = %+v", initStdio)
	}
	// notifications/initialized is a notification: write without expecting a line.
	if _, err := stdio.stdin.Write([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	stdioReview := stdio.tool(t, "diffotter_review_patch", map[string]any{"patch": patchText, "repository": "local/stdio-e2e", "workspace": "stdio"})
	stdioRunID, _ := stdioReview["runId"].(string)
	stdioFindings, _ := stdioReview["findings"].([]any)
	if stdioRunID == "" || len(stdioFindings) == 0 {
		t.Fatalf("stdio review_patch = %+v", stdioReview)
	}
	stdioFindingID, _ := stdioFindings[0].(map[string]any)["id"].(string)
	stdioTriage := stdio.tool(t, "diffotter_triage_finding", map[string]any{"findingId": stdioFindingID, "disposition": "accepted", "note": "stdio e2e"})
	if stdioTriage["disposition"] != "accepted" {
		t.Fatalf("stdio triage = %+v", stdioTriage)
	}
	stdioExport := stdio.tool(t, "diffotter_export_review", map[string]any{"runId": stdioRunID, "format": "handoff", "maxBytes": 65536})
	stdioContent, _ := stdioExport["content"].(string)
	if !strings.Contains(stdioContent, `"schemaVersion"`) || !strings.Contains(stdioContent, stdioFindingID) {
		t.Fatalf("stdio handoff export = %+v", stdioExport)
	}
	if err := stdio.stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := stdio.cmd.Wait(); err != nil {
		t.Fatalf("stdio mcp exit: %v stderr=%s", err, stdio.stderr.String())
	}
	stdioRun, err := pgStore.GetRun(ctx, store.ID(stdioRunID))
	if err != nil || stdioRun.State != "completed" {
		t.Fatalf("stdio stored run = %+v err=%v", stdioRun, err)
	}
	stdioStored, err := pgStore.ListFindings(ctx, store.ID(stdioRunID))
	if err != nil || len(stdioStored) == 0 || stdioStored[0].Disposition != store.DispositionAccepted {
		t.Fatalf("stdio stored findings = %+v err=%v", stdioStored, err)
	}
	auditStdio, err := pgStore.ListAuditEvents(ctx, store.AuditEventFilter{Action: "finding.triage", PrincipalID: "stdio-mcp-agent", Limit: 10})
	if err != nil || auditStdio == nil || len(auditStdio.Events) == 0 {
		t.Fatalf("stdio write audit missing: %+v err=%v", auditStdio, err)
	}
	t.Logf("E2E stdio MCP: run=%s findings=%d triaged=%s handoffBytes=%d", stdioRunID, len(stdioStored), stdioFindingID, len(stdioContent))
}
