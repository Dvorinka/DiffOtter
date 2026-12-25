package api

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

const (
	setupHTTPTimeout       = 15 * time.Second
	defaultProviderTimeout = 60 * time.Second
)

// ID extractors for api contract types (used by paginate).
func apiInstallationID(x *Installation) string { return fmt.Sprintf("%d", x.ID) }

func apiRepositoryID(x *Repository) string { return x.ID }

func apiPullRevisionID(x *PullRequestRevision) string { return x.SnapshotID }

func apiRunID(x *Run) string { return x.ID }

func apiFindingID(x *Finding) string { return x.ID }

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.metaMu.RLock()
	ver := s.meta.Version
	s.metaMu.RUnlock()
	writeJSON(w, http.StatusOK, healthResponse{Status: "ok", Version: ver})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	s.metaMu.RLock()
	ver := s.meta.Version
	s.metaMu.RUnlock()
	dbr, ok := s.store.(dbStatsReader)
	if !ok {
		writeJSON(w, http.StatusOK, ReadyResponse{Status: "ready", Version: ver})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	stats, err := dbr.DBStats(ctx)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, ReadyResponse{
			Status:  "not_ready",
			Version: ver,
			Reason:  "database readiness check failed",
		})
		return
	}
	if stats.PendingMigrations > 0 {
		writeJSON(w, http.StatusServiceUnavailable, ReadyResponse{
			Status:            "not_ready",
			Version:           ver,
			Reason:            fmt.Sprintf("%d migration(s) pending", stats.PendingMigrations),
			AppliedMigrations: stats.AppliedMigrations,
			PendingMigrations: stats.PendingMigrations,
		})
		return
	}
	writeJSON(w, http.StatusOK, ReadyResponse{
		Status:            "ready",
		Version:           ver,
		AppliedMigrations: stats.AppliedMigrations,
		PendingMigrations: 0,
	})
}
