package mcpcore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// MaxHTTPRequestBytes bounds one Streamable HTTP request body. A review_patch
// tool call carries up to 512 KiB of unified diff text inside its JSON body.
const MaxHTTPRequestBytes = 768 * 1024

// HTTPHandler returns the MCP Streamable HTTP handler. Authentication and
// workspace scoping happen in the calling HTTP router before this handler.
func (s *Server) HTTPHandler() http.Handler {
	return http.HandlerFunc(s.ServeHTTP)
}

// ServeHTTP implements the MCP Streamable HTTP transport (JSON responses over
// POST; no server-initiated SSE stream, GET/DELETE return 405).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeHTTPProblem(w, http.StatusMethodNotAllowed, "MCP Streamable HTTP endpoint accepts POST only; no server-initiated SSE stream is offered")
		return
	}
	accept := strings.ToLower(r.Header.Get("Accept"))
	if accept != "" && !strings.Contains(accept, "application/json") && !strings.Contains(accept, "text/event-stream") && !strings.Contains(accept, "*/*") {
		writeHTTPProblem(w, http.StatusNotAcceptable, "Accept must include application/json")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxHTTPRequestBytes+1))
	if err != nil {
		writeHTTPProblem(w, http.StatusBadRequest, "could not read request body")
		return
	}
	if len(body) > MaxHTTPRequestBytes {
		writeHTTPProblem(w, http.StatusRequestEntityTooLarge, "request exceeds 768 KiB bound")
		return
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		writeHTTPProblem(w, http.StatusBadRequest, "empty request body")
		return
	}
	if headerVersion := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version")); headerVersion != "" {
		supported := false
		for _, v := range supportedProtocolVersions {
			if v == headerVersion {
				supported = true
				break
			}
		}
		if !supported {
			writeRPC(w, http.StatusBadRequest, errorResponse(requestIDFromBody(trimmed), CodeInvalidRequest, "unsupported MCP-Protocol-Version", "invalid_protocol_version"))
			return
		}
		s.negotiatedProtocol = headerVersion
	}
	ctx := r.Context()
	if trimmed[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			writeRPC(w, http.StatusBadRequest, errorResponse(json.RawMessage("null"), CodeParseError, "invalid JSON", "parse_error"))
			return
		}
		if len(batch) == 0 {
			writeRPC(w, http.StatusBadRequest, errorResponse(json.RawMessage("null"), CodeInvalidRequest, "empty batch", "invalid_request"))
			return
		}
		var out []*Response
		for _, item := range batch {
			if resp := s.handleMessage(ctx, item); resp != nil {
				out = append(out, resp)
			}
		}
		if len(out) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSONRaw(w, http.StatusOK, out)
		return
	}
	resp := s.handleMessage(ctx, trimmed)
	if resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeRPC(w, http.StatusOK, resp)
}

func writeRPC(w http.ResponseWriter, status int, resp *Response) {
	raw, err := json.Marshal(resp)
	if err != nil {
		writeRPC(w, http.StatusInternalServerError, errorResponse(resp.ID, CodeInternalError, "encode failed", "encode_failed"))
		return
	}
	if len(raw) > MaxResponseBytes {
		fallback := errorResponse(resp.ID, CodeResponseTooBig, "response exceeds the 256 KiB bound", "response_too_large")
		raw, _ = json.Marshal(fallback)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func writeJSONRaw(w http.ResponseWriter, status int, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		writeRPC(w, http.StatusInternalServerError, errorResponse(json.RawMessage("null"), CodeInternalError, "encode failed", "encode_failed"))
		return
	}
	if len(raw) > MaxResponseBytes {
		fallback := errorResponse(json.RawMessage("null"), CodeResponseTooBig, "response exceeds the 256 KiB bound", "response_too_large")
		raw, err = json.Marshal(fallback)
		if err != nil {
			raw = []byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32004,"message":"response exceeds the 256 KiB bound","data":{"reason":"response_too_large"}}}`)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func writeHTTPProblem(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type": "about:blank", "title": http.StatusText(status), "status": status, "detail": detail,
	})
}

// RawRequest executes one raw JSON-RPC request body against the server and
// returns the response value (used by tests and transports).
func (s *Server) RawRequest(ctx context.Context, raw []byte) *Response {
	return s.handleMessage(ctx, bytes.TrimSpace(raw))
}

func requestIDFromBody(trimmed []byte) json.RawMessage {
	if len(trimmed) == 0 {
		return json.RawMessage("null")
	}
	if trimmed[0] == '[' {
		var batch []json.RawMessage
		if json.Unmarshal(trimmed, &batch) == nil && len(batch) > 0 {
			trimmed = bytes.TrimSpace(batch[0])
		}
	}
	var envelope struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(trimmed, &envelope) == nil && len(envelope.ID) > 0 {
		return envelope.ID
	}
	return json.RawMessage("null")
}

var _ = fmt.Sprintf
