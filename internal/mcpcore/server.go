// Package mcpserver implements an opt-in local stdio MCP (Model Context
// Protocol) server for DiffOtter (roadmap slice R30-20). It speaks JSON-RPC
// 2.0 over newline-delimited stdio messages per the MCP stdio convention and
// exposes a bounded set of read-only review tools backed by an explicitly
// provided local store (Postgres DSN or in-memory demo data).
//
// Design invariants:
//
//   - Read-only by construction: the server only calls read methods on the
//     store. No store writes, no file writes, no network calls, no command
//     execution. The optional write-proposal tool (default absent) returns a
//     bounded proposal payload for a human to apply in DiffOtter; it never
//     mutates anything.
//   - Bounded: every request line is capped (64 KiB), every response is
//     capped (256 KiB), list limits are capped, IDs match a strict regex,
//     and unknown JSON fields are rejected.
//   - Redacted: errors never echo DSNs, tokens, secrets, raw source, stack
//     traces or OS paths. Diagnostics go to stderr only, redacted.
//   - Offline: the server makes no network calls by itself. It reads from
//     the store it was explicitly given and writes JSON-RPC to stdout.
package mcpcore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

// Protocol bounds.
const (
	// MaxRequestBytes bounds one incoming JSON-RPC message line (64 KiB).
	MaxRequestBytes = 64 * 1024
	// MaxResponseBytes bounds one outgoing JSON-RPC message (256 KiB).
	MaxResponseBytes = 256 * 1024
	// MaxIDLength bounds a JSON-RPC id value in characters; the raw check
	// allows up to 8 extra bytes for JSON quotes and escaping.
	MaxIDLength = 128
)

// MCP protocol versions supported by the server.
const (
	ProtocolVersion2025_06_18 = "2025-06-18"
	ProtocolVersion2025_03_26 = "2025-03-26"
	ProtocolVersion2024_11_05 = "2024-11-05"
)

// Supported MCP protocol versions, newest first. The server negotiates the
// highest mutually supported version.
var supportedProtocolVersions = []string{
	ProtocolVersion2025_06_18,
	ProtocolVersion2025_03_26,
	ProtocolVersion2024_11_05,
}

// LatestProtocolVersion is the newest protocol version this server speaks.
const LatestProtocolVersion = ProtocolVersion2025_06_18

// ServerName and ServerVersion identify this server in initialize.
const (
	ServerName    = "diffotter"
	ServerVersion = "2.3.1"
)

// JSON-RPC 2.0 error codes.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
	// Server-defined error codes (bounded to the -32000..-32099 range).
	CodeToolError      = -32001
	CodeStaleHead      = -32002
	CodeNotFound       = -32003
	CodeResponseTooBig = -32004
	CodeForbidden      = -32005
	CodeConflict       = -32006
)

// idPattern bounds every caller-supplied identifier (run IDs, snapshot IDs,
// finding IDs, workspace names, etc.) to a safe charset and length.
var idPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

// shaPattern bounds an expected git SHA (40-char SHA-1 or 64-char SHA-256
// lowercase hex chars; abbreviated forms are rejected: exact SHAs only).
var shaPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// jsonRPCRequest is one incoming JSON-RPC 2.0 request or notification.
type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// Response is one outgoing JSON-RPC 2.0 response.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Error is a JSON-RPC 2.0 error object. The message is always a safe,
// redacted, human-readable reason; data carries a stable machine code.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// ErrData carries a stable machine-readable reason alongside an RPC error.
type ErrData struct {
	Reason string `json:"reason"`
}

// Store is the read-only store surface the MCP server needs. It is a strict
// subset of store.Store: only read methods. The server never calls a write
// method, and the CLI wiring passes a read-only wrapper as defense in depth.
type Store interface {
	ListWorkspaces(ctx context.Context) ([]*store.Workspace, error)
	GetWorkspace(ctx context.Context, id store.ID) (*store.Workspace, error)
	ListRepositories(ctx context.Context, workspaceID store.ID) ([]*store.Repository, error)
	GetRepository(ctx context.Context, id store.ID) (*store.Repository, error)
	FindRepository(ctx context.Context, owner, name string) (*store.Repository, error)
	ListSnapshots(ctx context.Context, repositoryID store.ID) ([]*store.Snapshot, error)
	GetSnapshot(ctx context.Context, id store.ID) (*store.Snapshot, error)
	GetRun(ctx context.Context, id store.ID) (*store.Run, error)
	ListRunsBySnapshot(ctx context.Context, snapshotID store.ID) ([]*store.Run, error)
	GetFinding(ctx context.Context, id store.ID) (*store.Finding, error)
	ListFindings(ctx context.Context, runID store.ID) ([]*store.Finding, error)
	ListFindingAudits(ctx context.Context, findingID store.ID) ([]*store.FindingAudit, error)
	ListPreMergeCheckIgnores(ctx context.Context, runID store.ID) ([]*store.PreMergeCheckIgnore, error)
	// Policy overrides (R30-18). Optional: stores without support return
	// ErrNotFound from GetPolicyOverride / empty from ListPolicyOverrides.
	GetPolicyOverride(ctx context.Context, workspaceID, repositoryID store.ID) (*store.PolicyOverride, error)
	ListPolicyOverrides(ctx context.Context, workspaceID store.ID) ([]*store.PolicyOverride, error)
}

// Config configures one MCP server instance.
type Config struct {
	// Store is the explicitly provided store (Postgres or in-memory). Required.
	Store Store
	// Workspace optionally scopes every tool to one workspace ID or name.
	// Empty means all workspaces visible to the store (or the authenticated
	// caller's authorized workspaces on HTTP).
	Workspace string
	// AllowWriteProposals adds the legacy propose_review_action tool. Default
	// false: the tool is absent from tools/list and calls are refused.
	AllowWriteProposals bool
	// AllowWrites enables triage, notes, checks and review writes. Default
	// false: the server is read-only. Tokens over HTTP are additionally
	// checked against the authenticated caller's capability.
	AllowWrites bool
	// Authorize is called before every tool call with the required capability
	// ("read", "review" or "operate"), workspace ID and optional repository ID.
	// HTTP wires the API route/workspace capability policy. Nil keeps local
	// scope checks only.
	Authorize func(ctx context.Context, capability string, workspaceID, repoID store.ID) error
	// OnWrite records one audit entry for an agent write with the resolved
	// resource workspace. HTTP wires the API audit log using the token
	// identity. Nil falls back to the store AuditStore with ActorName.
	OnWrite func(ctx context.Context, workspaceID store.ID, action, targetType, targetID string, detail map[string]string)
	// RecordConnection records the last-connected timestamp and client name
	// for an authenticated agent on initialize.
	RecordConnection func(ctx context.Context, client string)
	// ActorName is the attribution recorded for local stdio writes.
	ActorName string
	// UIBaseURL optionally prefixes relative Review Desk links.
	UIBaseURL string
	// ConfigPath is the operator config file read (redacted) by get_setup.
	ConfigPath string
	// PublishRun is the HTTP server publisher callback. Nil means publishing
	// is unavailable (stdio/local servers never publish).
	PublishRun func(ctx context.Context, runID, mode, confirmHeadSHA string) (any, *Error)
	// Version is the DiffOtter binary version reported in serverInfo.
	Version string
	// Stderr receives redacted diagnostic lines. Never stdout.
	Stderr io.Writer
}

// Server is one MCP server instance (stdio or Streamable HTTP).
type Server struct {
	cfg                Config
	tools              []toolDef
	initialized        bool
	negotiatedProtocol string
}

// NewServer builds a server over the given config. It validates the config
// and precomputes the tool list.
func NewServer(cfg Config) (*Server, error) {
	if cfg.Store == nil {
		return nil, errors.New("mcpserver: Store is required")
	}
	if cfg.Version == "" {
		cfg.Version = ServerVersion
	}
	if cfg.ActorName == "" {
		cfg.ActorName = "mcp-agent"
	}
	s := &Server{cfg: cfg}
	s.tools = buildTools(cfg)
	return s, nil
}

// Serve reads newline-delimited JSON-RPC requests from r and writes responses
// to w until EOF or a fatal error. It returns nil on clean EOF. Diagnostics
// go to cfg.Stderr only, redacted.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	// Bound each line; bufio.Scanner errors on over-long lines, which we map
	// to a parse error response when possible, then stop.
	scanner.Buffer(make([]byte, 0, 4096), MaxRequestBytes+1)
	writer := bufio.NewWriter(w)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) > MaxRequestBytes {
			s.writeError(writer, json.RawMessage("null"), CodeInvalidRequest, "request exceeds the 64 KiB bound", "request_too_large")
			_ = writer.Flush()
			continue
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		resp := s.handleMessage(ctx, trimmed)
		if resp == nil {
			continue // notification: no response
		}
		if err := s.writeResponse(writer, resp); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		// A line over the scanner buffer manifests as bufio.ErrTooLong.
		if errors.Is(err, bufio.ErrTooLong) {
			s.writeError(writer, json.RawMessage("null"), CodeParseError, "request line exceeds the 64 KiB bound", "request_too_large")
			_ = writer.Flush()
			return nil
		}
		return fmt.Errorf("mcpserver: read: %w", err)
	}
	return writer.Flush()
}

// handleMessage parses and dispatches one raw JSON-RPC message. It returns
// nil for notifications (no id) that are successfully processed.
func (s *Server) handleMessage(ctx context.Context, raw []byte) *Response {
	var req jsonRPCRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return errorResponse(json.RawMessage("null"), CodeParseError, "invalid JSON", "parse_error")
	}
	// Reject trailing data after the JSON value.
	if dec.More() {
		return errorResponse(json.RawMessage("null"), CodeParseError, "invalid JSON: trailing data", "parse_error")
	}

	// Validate the JSON-RPC envelope.
	if req.JSONRPC != "2.0" {
		return errorResponse(req.ID, CodeInvalidRequest, "jsonrpc must be \"2.0\"", "invalid_request")
	}
	if req.Method == "" {
		return errorResponse(req.ID, CodeInvalidRequest, "method is required", "invalid_request")
	}
	// handleMessage processes one JSON-RPC message object. Stdio passes each
	// line directly (a JSON array is a parse error there); Streamable HTTP
	// splits valid batch arrays in ServeHTTP and dispatches each entry here.
	if len(req.ID) > MaxIDLength+8 { // raw JSON including quotes
		return errorResponse(req.ID, CodeInvalidRequest, "id is too long", "invalid_request")
	}

	isNotification := len(req.ID) == 0 || string(req.ID) == "null"

	var resp *Response
	switch req.Method {
	case "initialize":
		resp = s.handleInitialize(ctx, req)
	case "notifications/initialized":
		s.initialized = true
		return nil // notification: never a response
	case "ping":
		if isNotification {
			return nil
		}
		return &Response{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		if isNotification {
			return nil
		}
		return s.handleToolsList(req)
	case "tools/call":
		if isNotification {
			return nil
		}
		return s.handleToolsCall(ctx, req)
	case "resources/list":
		if isNotification {
			return nil
		}
		return s.handleResourcesList(ctx, req)
	case "resources/templates/list":
		if isNotification {
			return nil
		}
		return s.handleResourceTemplatesList(req)
	case "resources/read":
		if isNotification {
			return nil
		}
		return s.handleResourcesRead(ctx, req)
	case "prompts/list":
		if isNotification {
			return nil
		}
		return s.handlePromptsList(req)
	case "prompts/get":
		if isNotification {
			return nil
		}
		return s.handlePromptsGet(ctx, req)
	default:
		if isNotification {
			return nil
		}
		return errorResponse(req.ID, CodeMethodNotFound, "method not found", "method_not_found")
	}
	if isNotification {
		return nil
	}
	return resp
}

// handleInitialize negotiates the protocol version and returns serverInfo
// and capabilities.
func (s *Server) handleInitialize(ctx context.Context, req jsonRPCRequest) *Response {
	var params struct {
		ProtocolVersion string         `json:"protocolVersion"`
		Capabilities    map[string]any `json:"capabilities"`
		ClientInfo      map[string]any `json:"clientInfo"`
		Meta            map[string]any `json:"_meta"`
	}
	if len(req.Params) > 0 {
		dec := json.NewDecoder(bytes.NewReader(req.Params))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&params); err != nil {
			return errorResponse(req.ID, CodeInvalidParams, "invalid initialize params", "invalid_params")
		}
	}

	// Negotiate: pick the highest version we support that the client offered.
	version := LatestProtocolVersion
	if params.ProtocolVersion != "" {
		version = ""
		for _, v := range supportedProtocolVersions {
			if v == params.ProtocolVersion {
				version = v
				break
			}
		}
		if version == "" {
			// Fall back to the latest we support; the client decides whether
			// to proceed. This mirrors MCP convention.
			version = LatestProtocolVersion
		}
	}

	s.negotiatedProtocol = version
	clientName := "mcp-client"
	if name, ok := params.ClientInfo["name"].(string); ok && strings.TrimSpace(name) != "" {
		clientName = sanitizeClientName(name)
	}
	if s.cfg.RecordConnection != nil {
		s.cfg.RecordConnection(ctx, clientName)
	}
	return &Response{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"protocolVersion": version,
			"serverInfo": map[string]any{
				"name":    ServerName,
				"version": s.cfg.Version,
			},
			"capabilities": map[string]any{
				"tools": map[string]any{
					"listChanged": false,
				},
				"resources": map[string]any{
					"subscribe":   false,
					"listChanged": false,
				},
				"prompts": map[string]any{
					"listChanged": false,
				},
			},
		},
	}
}

// handleToolsList returns the bounded tool catalog with standard annotations.
func (s *Server) handleToolsList(req jsonRPCRequest) *Response {
	list := make([]map[string]any, 0, len(s.tools))
	for _, t := range s.tools {
		entry := map[string]any{
			"name":        t.name,
			"description": t.description,
			"inputSchema": t.inputSchema,
			"annotations": map[string]any{
				"readOnlyHint":    t.readOnly,
				"destructiveHint": t.destructive,
				"idempotentHint":  t.idempotent,
				"openWorldHint":   false,
			},
		}
		if t.title != "" {
			entry["title"] = t.title
		}
		list = append(list, entry)
	}
	return &Response{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"tools": list,
		},
	}
}

// handleToolsCall dispatches one tool invocation with strict validation.
func (s *Server) handleToolsCall(ctx context.Context, req jsonRPCRequest) *Response {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Meta      map[string]any  `json:"_meta"`
	}
	if len(req.Params) == 0 {
		return errorResponse(req.ID, CodeInvalidParams, "params with name are required", "invalid_params")
	}
	dec := json.NewDecoder(bytes.NewReader(req.Params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid tools/call params", "invalid_params")
	}
	if params.Name == "" {
		return errorResponse(req.ID, CodeInvalidParams, "tool name is required", "invalid_params")
	}

	def := s.findTool(params.Name)
	if def == nil {
		return errorResponse(req.ID, CodeMethodNotFound, "unknown tool", "unknown_tool")
	}

	result, rpcErr := def.call(ctx, s, params.Arguments)
	if rpcErr != nil {
		return s.callToolResult(req.ID, toolErrorPayload(rpcErr), true)
	}
	return s.callToolResult(req.ID, result, false)
}

// CallTool invokes one registered tool and returns its raw structured payload
// and tool error. REST adapters use it to preserve their original response
// bodies; MCP transports wrap the payload in CallToolResult via handleToolsCall.
func (s *Server) CallTool(ctx context.Context, name string, arguments json.RawMessage) (any, *Error) {
	def := s.findTool(name)
	if def == nil {
		return nil, toolError(nil, CodeMethodNotFound, "unknown tool", "unknown_tool")
	}
	return def.call(ctx, s, arguments)
}

// callProtocolVersion returns the negotiated protocol or the MCP backwards
// compatible default (2025-03-26) for transports without session state.
func (s *Server) callProtocolVersion() string {
	if s.negotiatedProtocol != "" {
		return s.negotiatedProtocol
	}
	return ProtocolVersion2025_03_26
}

func (s *Server) supportsStructuredContent() bool {
	return s.callProtocolVersion() == ProtocolVersion2025_06_18
}

// callToolResult encodes the MCP CallToolResult contract. Text content carries
// the JSON payload for every supported version; structuredContent is added only
// for versions that define it and when the complete bounded response fits.
func (s *Server) callToolResult(id json.RawMessage, payload any, isError bool) *Response {
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return errorResponse(id, CodeInternalError, "tool result encode failed", "encode_failed")
	}
	content := []map[string]any{{"type": "text", "text": string(rawPayload)}}
	result := map[string]any{"content": content}
	if isError {
		result["isError"] = true
	}
	if s.supportsStructuredContent() {
		dec := json.NewDecoder(bytes.NewReader(rawPayload))
		dec.UseNumber()
		var object map[string]any
		if err := dec.Decode(&object); err == nil && object != nil {
			candidate := map[string]any{"content": content, "structuredContent": object}
			if isError {
				candidate["isError"] = true
			}
			encoded, merr := json.Marshal(&Response{JSONRPC: "2.0", ID: id, Result: candidate})
			if merr == nil && len(encoded) <= MaxResponseBytes {
				result = candidate
			}
		}
	}
	return &Response{JSONRPC: "2.0", ID: id, Result: result}
}

// toolErrorPayload is the structured content returned inside an isError
// CallToolResult for a tool execution failure.
func toolErrorPayload(e *Error) map[string]any {
	if e == nil {
		e = toolError(nil, CodeToolError, "tool failed", "tool_error")
	}
	errorObj := map[string]any{"code": e.Code, "message": e.Message}
	payload := map[string]any{"error": errorObj, "code": e.Code, "message": e.Message}
	reason := ""
	switch data := e.Data.(type) {
	case ErrData:
		reason = data.Reason
	case *ErrData:
		if data != nil {
			reason = data.Reason
		}
	}
	if reason != "" {
		errorObj["reason"] = reason
		payload["reason"] = reason
	}
	return payload
}

// findTool returns the tool definition by name, or nil.
func (s *Server) findTool(name string) *toolDef {
	for i := range s.tools {
		if s.tools[i].name == name {
			return &s.tools[i]
		}
	}
	return nil
}

// writeResponse serializes one response, enforcing the response size bound.
func (s *Server) writeResponse(w *bufio.Writer, resp *Response) error {
	raw, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("mcpserver: marshal response: %w", err)
	}
	if len(raw) > MaxResponseBytes {
		// Replace with a bounded error response.
		fallback := errorResponse(resp.ID, CodeResponseTooBig, "response exceeds the 256 KiB bound", "response_too_large")
		raw, err = json.Marshal(fallback)
		if err != nil {
			return fmt.Errorf("mcpserver: marshal fallback: %w", err)
		}
	}
	if _, err := w.Write(raw); err != nil {
		return fmt.Errorf("mcpserver: write: %w", err)
	}
	if err := w.WriteByte('\n'); err != nil {
		return fmt.Errorf("mcpserver: write newline: %w", err)
	}
	return w.Flush()
}

// writeError writes a bounded error response directly.
func (s *Server) writeError(w *bufio.Writer, id json.RawMessage, code int, message, reason string) {
	resp := errorResponse(id, code, message, reason)
	raw, err := json.Marshal(resp)
	if err != nil {
		return
	}
	_, _ = w.Write(raw)
	_ = w.WriteByte('\n')
}

// errorResponse builds a JSON-RPC error response with a stable reason code.
func errorResponse(id json.RawMessage, code int, message, reason string) *Response {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &Response{
		JSONRPC: "2.0",
		ID:      id,
		Error: &Error{
			Code:    code,
			Message: message,
			Data:    ErrData{Reason: reason},
		},
	}
}

// toolError builds a tool-level error. Tool failures are returned inside a
// CallToolResult with isError=true and stable reason data; protocol-level
// failures (bad envelope, unknown tool, unsupported protocol) use errorResponse.
func toolError(id json.RawMessage, code int, message, reason string) *Error {
	return &Error{
		Code:    code,
		Message: message,
		Data:    ErrData{Reason: reason},
	}
}

// validateID checks one caller-supplied identifier against the strict pattern.
func validateID(value, field string) error {
	if value == "" {
		return fmt.Errorf("%s is required", field)
	}
	if !idPattern.MatchString(value) {
		return fmt.Errorf("%s has an invalid format", field)
	}
	return nil
}

// validateSHA checks an expected git SHA (exact 40 lowercase hex).
func validateSHA(value, field string) error {
	if value == "" {
		return nil // optional
	}
	if !shaPattern.MatchString(value) {
		return fmt.Errorf("%s must be an exact 40-character lowercase hex SHA", field)
	}
	return nil
}

// resolveWorkspace resolves the configured workspace scope (ID or name) to a
// workspace ID. Empty config means no scope (all workspaces).
func (s *Server) resolveWorkspace(ctx context.Context) (store.ID, error) {
	scope := strings.TrimSpace(s.cfg.Workspace)
	if scope == "" {
		return "", nil
	}
	// Try as ID first, then as name.
	if ws, err := s.cfg.Store.GetWorkspace(ctx, store.ID(scope)); err == nil && ws != nil {
		return ws.ID, nil
	}
	workspaces, err := s.cfg.Store.ListWorkspaces(ctx)
	if err != nil {
		return "", errStoreRead
	}
	for _, ws := range workspaces {
		if ws.Name == scope {
			return ws.ID, nil
		}
	}
	return "", errWorkspaceNotFound
}

// Scope errors use stable sentinel values so tool handlers map them to
// bounded RPC errors without leaking internals.
var (
	errStoreRead         = errors.New("store read failed")
	errWorkspaceNotFound = errors.New("workspace not found")
)
