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
package mcpserver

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
	// MaxBatchEntries bounds a JSON-RPC batch array (we accept only single
	// requests; a batch is refused as invalid request).
	MaxIDLength = 128
)

// Supported MCP protocol versions, newest first. The server negotiates the
// highest mutually supported version.
var supportedProtocolVersions = []string{
	"2025-03-26",
	"2024-11-05",
}

// LatestProtocolVersion is the newest protocol version this server speaks.
const LatestProtocolVersion = "2025-03-26"

// ServerName and ServerVersion identify this server in initialize.
const (
	ServerName    = "diffotter"
	ServerVersion = "2.0.0"
)

// JSON-RPC 2.0 error codes.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
	// Server-defined error codes (bounded to the -32000..-32099 range).
	codeToolError      = -32001
	codeStaleHead      = -32002
	codeNotFound       = -32003
	codeResponseTooBig = -32004
)

// idPattern bounds every caller-supplied identifier (run IDs, snapshot IDs,
// finding IDs, workspace names, etc.) to a safe charset and length.
var idPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

// shaPattern bounds an expected git SHA (40 lowercase hex chars, or 7-40 for
// abbreviated forms which we reject: exact SHAs only).
var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// jsonRPCRequest is one incoming JSON-RPC 2.0 request or notification.
type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// jsonRPCResponse is one outgoing JSON-RPC 2.0 response.
type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// rpcError is a JSON-RPC 2.0 error object. The message is always a safe,
// redacted, human-readable reason; data carries a stable machine code.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// errData carries a stable machine-readable reason alongside an RPC error.
type errData struct {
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
	// Store is the explicitly provided local read store (Postgres or demo
	// in-memory). Required.
	Store Store
	// Workspace optionally scopes every tool to one workspace ID or name.
	// Empty means all workspaces visible to the store.
	Workspace string
	// AllowWriteProposals adds the propose_review_action tool. Default false:
	// the tool is absent from tools/list and calls are refused.
	AllowWriteProposals bool
	// Version is the DiffOtter binary version reported in serverInfo.
	Version string
	// Stderr receives redacted diagnostic lines. Never stdout.
	Stderr io.Writer
}

// Server is one MCP stdio server instance.
type Server struct {
	cfg         Config
	tools       []toolDef
	initialized bool
}

// NewServer builds a server over the given config. It validates the config
// and precomputes the tool list (which depends on AllowWriteProposals).
func NewServer(cfg Config) (*Server, error) {
	if cfg.Store == nil {
		return nil, errors.New("mcpserver: Store is required")
	}
	if cfg.Version == "" {
		cfg.Version = ServerVersion
	}
	s := &Server{cfg: cfg}
	s.tools = buildTools(cfg.AllowWriteProposals)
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
			s.writeError(writer, json.RawMessage("null"), codeInvalidRequest, "request exceeds the 64 KiB bound", "request_too_large")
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
			s.writeError(writer, json.RawMessage("null"), codeParseError, "request line exceeds the 64 KiB bound", "request_too_large")
			_ = writer.Flush()
			return nil
		}
		return fmt.Errorf("mcpserver: read: %w", err)
	}
	return writer.Flush()
}

// handleMessage parses and dispatches one raw JSON-RPC message. It returns
// nil for notifications (no id) that are successfully processed.
func (s *Server) handleMessage(ctx context.Context, raw []byte) *jsonRPCResponse {
	var req jsonRPCRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return errorResponse(json.RawMessage("null"), codeParseError, "invalid JSON", "parse_error")
	}
	// Reject trailing data after the JSON value.
	if dec.More() {
		return errorResponse(json.RawMessage("null"), codeParseError, "invalid JSON: trailing data", "parse_error")
	}

	// Validate the JSON-RPC envelope.
	if req.JSONRPC != "2.0" {
		return errorResponse(req.ID, codeInvalidRequest, "jsonrpc must be \"2.0\"", "invalid_request")
	}
	if req.Method == "" {
		return errorResponse(req.ID, codeInvalidRequest, "method is required", "invalid_request")
	}
	// Batch arrays are refused: decode into the struct would have failed for
	// a JSON array, but guard anyway.
	if len(req.ID) > MaxIDLength+8 { // raw JSON including quotes
		return errorResponse(req.ID, codeInvalidRequest, "id is too long", "invalid_request")
	}

	isNotification := len(req.ID) == 0 || string(req.ID) == "null"

	switch req.Method {
	case "initialize":
		resp := s.handleInitialize(req)
		if isNotification {
			return nil
		}
		return resp
	case "notifications/initialized":
		s.initialized = true
		return nil // notification: never a response
	case "ping":
		if isNotification {
			return nil
		}
		return &jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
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
	default:
		if isNotification {
			return nil
		}
		return errorResponse(req.ID, codeMethodNotFound, "method not found", "method_not_found")
	}
}

// handleInitialize negotiates the protocol version and returns serverInfo
// and capabilities.
func (s *Server) handleInitialize(req jsonRPCRequest) *jsonRPCResponse {
	var params struct {
		ProtocolVersion string         `json:"protocolVersion"`
		Capabilities    map[string]any `json:"capabilities"`
		ClientInfo      map[string]any `json:"clientInfo"`
	}
	if len(req.Params) > 0 {
		dec := json.NewDecoder(bytes.NewReader(req.Params))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&params); err != nil {
			return errorResponse(req.ID, codeInvalidParams, "invalid initialize params", "invalid_params")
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

	return &jsonRPCResponse{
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
			},
		},
	}
}

// handleToolsList returns the bounded tool catalog.
func (s *Server) handleToolsList(req jsonRPCRequest) *jsonRPCResponse {
	list := make([]map[string]any, 0, len(s.tools))
	for _, t := range s.tools {
		list = append(list, map[string]any{
			"name":        t.name,
			"description": t.description,
			"inputSchema": t.inputSchema,
		})
	}
	return &jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"tools": list,
		},
	}
}

// handleToolsCall dispatches one tool invocation with strict validation.
func (s *Server) handleToolsCall(ctx context.Context, req jsonRPCRequest) *jsonRPCResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if len(req.Params) == 0 {
		return errorResponse(req.ID, codeInvalidParams, "params with name are required", "invalid_params")
	}
	dec := json.NewDecoder(bytes.NewReader(req.Params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&params); err != nil {
		return errorResponse(req.ID, codeInvalidParams, "invalid tools/call params", "invalid_params")
	}
	if params.Name == "" {
		return errorResponse(req.ID, codeInvalidParams, "tool name is required", "invalid_params")
	}

	def := s.findTool(params.Name)
	if def == nil {
		return errorResponse(req.ID, codeMethodNotFound, "unknown tool", "unknown_tool")
	}

	result, rpcErr := def.call(ctx, s, params.Arguments)
	if rpcErr != nil {
		return &jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr}
	}
	return &jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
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
func (s *Server) writeResponse(w *bufio.Writer, resp *jsonRPCResponse) error {
	raw, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("mcpserver: marshal response: %w", err)
	}
	if len(raw) > MaxResponseBytes {
		// Replace with a bounded error response.
		fallback := errorResponse(resp.ID, codeResponseTooBig, "response exceeds the 256 KiB bound", "response_too_large")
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
func errorResponse(id json.RawMessage, code int, message, reason string) *jsonRPCResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &rpcError{
			Code:    code,
			Message: message,
			Data:    errData{Reason: reason},
		},
	}
}

// toolError builds a tool-level error (returned as a normal JSON-RPC result
// with isError=true per MCP convention, or as an RPC error for protocol-level
// failures). We use RPC errors with stable reason codes for everything so
// clients can rely on error.code.
func toolError(id json.RawMessage, code int, message, reason string) *rpcError {
	return &rpcError{
		Code:    code,
		Message: message,
		Data:    errData{Reason: reason},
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
