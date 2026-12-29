package api

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

type httpMetrics struct {
	req2xx   atomic.Uint64
	req3xx   atomic.Uint64
	req4xx   atomic.Uint64
	req5xx   atomic.Uint64
	inFlight atomic.Int64
}

type statusResponseWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *statusResponseWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

func (w *statusResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusResponseWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// WithMetrics records per-status-class HTTP request counts without external dependencies.
func (s *Server) WithMetrics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.metrics.inFlight.Add(1)
		defer s.metrics.inFlight.Add(-1)
		sw := &statusResponseWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		code := sw.status
		if code == 0 {
			code = http.StatusOK
		}
		switch {
		case code >= 200 && code < 300:
			s.metrics.req2xx.Add(1)
		case code >= 300 && code < 400:
			s.metrics.req3xx.Add(1)
		case code >= 400 && code < 500:
			s.metrics.req4xx.Add(1)
		case code >= 500:
			s.metrics.req5xx.Add(1)
		}
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	s.metaMu.RLock()
	ver := s.meta.Version
	mode := s.meta.Mode
	s.metaMu.RUnlock()

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)

	_, _ = fmt.Fprintf(w, "# HELP diffotter_info DiffOtter server metadata.\n")
	_, _ = fmt.Fprintf(w, "# TYPE diffotter_info gauge\n")
	_, _ = fmt.Fprintf(w, "diffotter_info{version=%q,mode=%q} 1\n", ver, mode)

	_, _ = fmt.Fprintf(w, "# HELP diffotter_http_requests_total HTTP requests handled by status class.\n")
	_, _ = fmt.Fprintf(w, "# TYPE diffotter_http_requests_total counter\n")
	_, _ = fmt.Fprintf(w, "diffotter_http_requests_total{status_class=\"2xx\"} %d\n", s.metrics.req2xx.Load())
	_, _ = fmt.Fprintf(w, "diffotter_http_requests_total{status_class=\"3xx\"} %d\n", s.metrics.req3xx.Load())
	_, _ = fmt.Fprintf(w, "diffotter_http_requests_total{status_class=\"4xx\"} %d\n", s.metrics.req4xx.Load())
	_, _ = fmt.Fprintf(w, "diffotter_http_requests_total{status_class=\"5xx\"} %d\n", s.metrics.req5xx.Load())
	_, _ = fmt.Fprintf(w, "# HELP diffotter_http_requests_in_flight HTTP requests currently in flight.\n")
	_, _ = fmt.Fprintf(w, "# TYPE diffotter_http_requests_in_flight gauge\n")
	_, _ = fmt.Fprintf(w, "diffotter_http_requests_in_flight %d\n", s.metrics.inFlight.Load())

	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	if dbr, ok := s.store.(dbStatsReader); ok {
		if stats, err := dbr.DBStats(ctx); err == nil && stats != nil {
			_, _ = fmt.Fprintf(w, "# HELP diffotter_migrations_applied Applied Postgres schema migrations.\n")
			_, _ = fmt.Fprintf(w, "# TYPE diffotter_migrations_applied gauge\n")
			_, _ = fmt.Fprintf(w, "diffotter_migrations_applied %d\n", stats.AppliedMigrations)
			_, _ = fmt.Fprintf(w, "# HELP diffotter_migrations_pending Pending Postgres schema migrations.\n")
			_, _ = fmt.Fprintf(w, "# TYPE diffotter_migrations_pending gauge\n")
			_, _ = fmt.Fprintf(w, "diffotter_migrations_pending %d\n", stats.PendingMigrations)
			_, _ = fmt.Fprintf(w, "# HELP diffotter_deliveries Stored webhook deliveries by work_state.\n")
			_, _ = fmt.Fprintf(w, "# TYPE diffotter_deliveries gauge\n")
			_, _ = fmt.Fprintf(w, "diffotter_deliveries{work_state=\"pending\"} %d\n", stats.PendingDeliveries)
			_, _ = fmt.Fprintf(w, "diffotter_deliveries{work_state=\"claimed\"} %d\n", stats.ClaimedDeliveries)
			_, _ = fmt.Fprintf(w, "diffotter_deliveries{work_state=\"dead\"} %d\n", stats.DeadDeliveries)
			workInFlight := stats.PendingDeliveries + stats.ClaimedDeliveries
			workerBusy := 0
			if workInFlight > 0 {
				workerBusy = 1
			}
			_, _ = fmt.Fprintf(w, "# HELP diffotter_work_in_flight Pending and claimed deliveries awaiting completion.\n")
			_, _ = fmt.Fprintf(w, "# TYPE diffotter_work_in_flight gauge\n")
			_, _ = fmt.Fprintf(w, "diffotter_work_in_flight %d\n", workInFlight)
			_, _ = fmt.Fprintf(w, "# HELP diffotter_worker_busy Whether any delivery is pending or claimed (1 or 0).\n")
			_, _ = fmt.Fprintf(w, "# TYPE diffotter_worker_busy gauge\n")
			_, _ = fmt.Fprintf(w, "diffotter_worker_busy %d\n", workerBusy)
		}
	}

	if insts, err := s.store.ListInstallations(ctx); err == nil {
		counts := map[string]int{
			store.InstallationActive:    0,
			store.InstallationSuspended: 0,
			store.InstallationDeleted:   0,
			store.InstallationUnknown:   0,
		}
		for _, in := range insts {
			st := in.AccessState
			if _, ok := counts[st]; !ok {
				st = store.InstallationUnknown
			}
			counts[st]++
		}
		_, _ = fmt.Fprintf(w, "# HELP diffotter_installations_total Tracked GitHub App installations by access_state.\n")
		_, _ = fmt.Fprintf(w, "# TYPE diffotter_installations_total gauge\n")
		for _, state := range []string{store.InstallationActive, store.InstallationSuspended, store.InstallationDeleted, store.InstallationUnknown} {
			_, _ = fmt.Fprintf(w, "diffotter_installations_total{access_state=%q} %d\n", state, counts[state])
		}
	}

	if repos, err := s.store.ListRepositories(ctx, ""); err == nil {
		counts := map[string]int{
			store.RepositoryActive:   0,
			store.RepositoryInactive: 0,
			store.RepositoryUnknown:  0,
		}
		for _, repo := range repos {
			st := repo.AccessState
			if _, ok := counts[st]; !ok {
				st = store.RepositoryUnknown
			}
			counts[st]++
		}
		_, _ = fmt.Fprintf(w, "# HELP diffotter_repositories_total Tracked repositories by access_state.\n")
		_, _ = fmt.Fprintf(w, "# TYPE diffotter_repositories_total gauge\n")
		for _, state := range []string{store.RepositoryActive, store.RepositoryInactive, store.RepositoryUnknown} {
			_, _ = fmt.Fprintf(w, "diffotter_repositories_total{access_state=%q} %d\n", state, counts[state])
		}
	}
}
