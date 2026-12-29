package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWithRequestLoggerSuppressesSuccessfulProbes(t *testing.T) {
	var buf bytes.Buffer
	h := WithRequestLogger(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/readyz" && r.URL.Query().Get("fail") == "1" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}), "text", &buf)

	for _, path := range []string{"/v1/health", "/v1/readyz"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	if buf.Len() != 0 {
		t.Fatalf("expected 200 probes to be suppressed, got %q", buf.String())
	}

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/readyz?fail=1", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/meta", nil))
	out := buf.String()
	if !strings.Contains(out, "path=/v1/readyz status=503") {
		t.Fatalf("expected 503 probe to be logged, got %q", out)
	}
	if !strings.Contains(out, "path=/v1/meta status=200") {
		t.Fatalf("expected /v1/meta to be logged, got %q", out)
	}

	buf.Reset()
	t.Setenv("DIFFOTTER_LOG_PROBES", "true")
	hAll := WithRequestLogger(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), "text", &buf)
	hAll.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/health", nil))
	if !strings.Contains(buf.String(), "path=/v1/health status=200") {
		t.Fatalf("expected DIFFOTTER_LOG_PROBES=true to log probe, got %q", buf.String())
	}
}
