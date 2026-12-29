package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// WithRequestLogger logs completed HTTP requests in text or json format.
// Query strings, headers, bearer tokens, and request/response bodies are never logged.
// Successful health/readiness probes (200 OK on /v1/health and /v1/readyz) are
// suppressed unless includeProbes is enabled via DIFFOTTER_LOG_PROBES=true.
func WithRequestLogger(next http.Handler, format string, out io.Writer) http.Handler {
	mode := strings.ToLower(strings.TrimSpace(format))
	if out == nil || mode == "" || mode == "off" {
		return next
	}
	logProbes := isTruthyEnv("DIFFOTTER_LOG_PROBES")
	var mu sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusResponseWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		code := sw.status
		if code == 0 {
			code = http.StatusOK
		}
		path := r.URL.Path
		if !logProbes && code == http.StatusOK && (path == "/v1/health" || path == "/v1/readyz") {
			return
		}
		durMs := float64(time.Since(start).Microseconds()) / 1000.0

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

func isTruthyEnv(name string) bool {
	// Checked at wrapper creation time so tests can toggle with t.Setenv.
	v := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	return v == "1" || v == "true" || v == "yes"
}
