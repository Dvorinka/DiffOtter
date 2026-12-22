package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// WithRequestLogger logs completed HTTP requests in text or json format.
// Query strings, headers, bearer tokens, and request/response bodies are never logged.
func WithRequestLogger(next http.Handler, format string, out io.Writer) http.Handler {
	mode := strings.ToLower(strings.TrimSpace(format))
	if out == nil || mode == "" || mode == "off" {
		return next
	}
	var mu sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusResponseWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		code := sw.status
		if code == 0 {
			code = http.StatusOK
		}
		durMs := float64(time.Since(start).Microseconds()) / 1000.0
		path := r.URL.Path

		mu.Lock()
		defer mu.Unlock()
		if mode == "json" {
			entry := struct {
				Time       string  `json:"time"`
				Method     string  `json:"method"`
				Path       string  `json:"path"`
				Status     int     `json:"status"`
				Bytes      int64   `json:"bytes"`
				DurationMs float64 `json:"durationMs"`
			}{
				Time:       start.UTC().Format(time.RFC3339),
				Method:     r.Method,
				Path:       path,
				Status:     code,
				Bytes:      sw.bytes,
				DurationMs: durMs,
			}
			_ = json.NewEncoder(out).Encode(entry)
			return
		}
		_, _ = fmt.Fprintf(out, "http method=%s path=%s status=%d bytes=%d duration_ms=%.2f\n", r.Method, path, code, sw.bytes, durMs)
	})
}
