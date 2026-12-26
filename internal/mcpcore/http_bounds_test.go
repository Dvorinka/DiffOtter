package mcpcore

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPResponseBoundSingleAndRawParity(t *testing.T) {
	huge := strings.Repeat("x", MaxResponseBytes)

	single := httptest.NewRecorder()
	writeRPC(single, http.StatusOK, &Response{JSONRPC: "2.0", ID: json.RawMessage(`42`), Result: huge})

	raw := httptest.NewRecorder()
	writeJSONRaw(raw, http.StatusOK, []any{map[string]any{"jsonrpc": "2.0", "id": 1, "result": huge}})

	for name, rec := range map[string]*httptest.ResponseRecorder{"single": single, "raw": raw} {
		body := rec.Body.Bytes()
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", name, rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json" {
			t.Fatalf("%s content type = %q", name, got)
		}
		if len(body) > MaxResponseBytes {
			t.Fatalf("%s response = %d bytes, want <= %d", name, len(body), MaxResponseBytes)
		}
		if !json.Valid(body) {
			t.Fatalf("%s response is invalid JSON: %s", name, body)
		}
		var resp struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Error   *Error          `json:"error"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("%s decode: %v", name, err)
		}
		if resp.Error == nil || resp.Error.Code != CodeResponseTooBig || resp.Error.Message != "response exceeds the 256 KiB bound" {
			t.Fatalf("%s fallback = %+v body=%s", name, resp.Error, body)
		}
		if !strings.Contains(string(body), `"reason":"response_too_large"`) {
			t.Fatalf("%s fallback missing reason: %s", name, body)
		}
	}
}
