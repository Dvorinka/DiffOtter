package api

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/settings"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func (s *Server) envFilePath() string {
	return settings.DefaultEnvFilePath(s.configPath)
}

func (s *Server) loadRuntimeOverrides(r *http.Request) (map[string]string, map[string]bool) {
	overrides := map[string]string{}
	secrets := map[string]bool{}
	if rr, ok := s.store.(store.RulesAndRuntimeStore); ok {
		if rows, err := rr.ListRuntimeSettings(r.Context()); err == nil {
			for _, row := range rows {
				overrides[row.Key] = row.Value
				if row.Secret {
					secrets[row.Key] = true
				}
			}
		}
	}
	return overrides, secrets
}

func (s *Server) handleGetSettingsSchema(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"fields": settings.Registry(),
		"count":  len(settings.Registry()),
	})
}

func (s *Server) handleGetRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	overrides, _ := s.loadRuntimeOverrides(r)
	envPath := s.envFilePath()
	var managed map[string]string
	var syncStatus settings.SyncStatus
	if envPath != "" {
		var err error
		managed, err = settings.ReadEnvFile(envPath)
		if err != nil {
			syncStatus = settings.SyncStatus{State: "error", Path: envPath, Reason: err.Error()}
		} else {
			_, syncStatus = settings.DiffManagedEnv(envPath, overrides)
		}
	} else {
		syncStatus = settings.SyncStatus{State: "disabled", Reason: "no managed ENV file configured"}
	}
	fields := settings.Resolve(overrides, os.LookupEnv, managed)
	writeJSON(w, http.StatusOK, map[string]any{
		"fields":  fields,
		"envSync": syncStatus,
		"envFile": envPath,
		"count":   len(fields),
	})
}

func (s *Server) handlePatchRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	rr, ok := s.store.(store.RulesAndRuntimeStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support runtime settings"))
		return
	}
	var req struct {
		Values map[string]string `json:"values"`
		DryRun bool              `json:"dryRun,omitempty"`
	}
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	if len(req.Values) == 0 {
		writeProblem(w, InvalidInput(routeOf(r), "values map is required"))
		return
	}
	// Validate every key before mutating anything.
	for k, v := range req.Values {
		schema, exists := settings.Lookup(k)
		if !exists {
			writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("unknown setting %q", k)))
			return
		}
		if err := settings.ValidateValue(schema, v); err != nil {
			writeProblem(w, InvalidInput(routeOf(r), err.Error()))
			return
		}
	}
	if req.DryRun {
		keys := make([]string, 0, len(req.Values))
		for k := range req.Values {
			keys = append(keys, k)
		}
		writeJSON(w, http.StatusOK, map[string]any{"dryRun": true, "keys": keys, "valid": true})
		return
	}
	actor := s.actorName(r, "operator")
	restartNeeded := []string{}
	for k, v := range req.Values {
		schema, _ := settings.Lookup(k)
		// Empty secret placeholder preserves the existing secret value.
		if schema.Secret && (strings.TrimSpace(v) == "" || v == "***") {
			continue
		}
		if err := rr.UpsertRuntimeSetting(r.Context(), &store.RuntimeSetting{
			Key:       k,
			Value:     v,
			Secret:    schema.Secret,
			UpdatedBy: actor,
		}); err != nil {
			writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("save setting %q: %v", k, err)))
			return
		}
		if !schema.HotReload {
			restartNeeded = append(restartNeeded, k)
		}
		ev := s.newAuditEvent(r, "settings.update", "setting", k, store.AuditOutcomeSuccess)
		ev.Detail["secret"] = strconv.FormatBool(schema.Secret)
		ev.Detail["hotReload"] = strconv.FormatBool(schema.HotReload)
		s.recordAudit(r, ev)
	}
	overrides, _ := s.loadRuntimeOverrides(r)
	envPath := s.envFilePath()
	syncStatus := settings.SyncManagedEnv(envPath, overrides)
	managed, _ := settings.ReadEnvFile(envPath)
	fields := settings.Resolve(overrides, os.LookupEnv, managed)
	writeJSON(w, http.StatusOK, map[string]any{
		"fields":          fields,
		"envSync":         syncStatus,
		"restartRequired": restartNeeded,
	})
}

func (s *Server) handleDeleteRuntimeSetting(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	rr, ok := s.store.(store.RulesAndRuntimeStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support runtime settings"))
		return
	}
	key := pathValue(r, "key")
	schema, exists := settings.Lookup(key)
	if !exists {
		writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("setting %q not found", key)))
		return
	}
	if schema.BootstrapOnly {
		writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("setting %q is bootstrap-only", key)))
		return
	}
	if err := rr.DeleteRuntimeSetting(r.Context(), key); err != nil {
		writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("override %q not found", key)))
		return
	}
	ev := s.newAuditEvent(r, "settings.unset", "setting", key, store.AuditOutcomeSuccess)
	s.recordAudit(r, ev)
	overrides, _ := s.loadRuntimeOverrides(r)
	envPath := s.envFilePath()
	syncStatus := settings.SyncManagedEnv(envPath, overrides)
	managed, _ := settings.ReadEnvFile(envPath)
	writeJSON(w, http.StatusOK, map[string]any{
		"unset":   key,
		"envSync": syncStatus,
		"fields":  settings.Resolve(overrides, os.LookupEnv, managed),
	})
}

func (s *Server) handleSyncRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	overrides, _ := s.loadRuntimeOverrides(r)
	envPath := s.envFilePath()
	syncStatus := settings.SyncManagedEnv(envPath, overrides)
	ev := s.newAuditEvent(r, "settings.sync", "env_file", envPath, store.AuditOutcomeSuccess)
	ev.Detail["state"] = syncStatus.State
	s.recordAudit(r, ev)
	writeJSON(w, http.StatusOK, map[string]any{
		"envSync": syncStatus,
		"envFile": envPath,
	})
}

func (s *Server) handleDiffRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	if _, prob := s.authRequired(r); prob != nil {
		writeProblem(w, prob)
		return
	}
	overrides, _ := s.loadRuntimeOverrides(r)
	envPath := s.envFilePath()
	drift, syncStatus := settings.DiffManagedEnv(envPath, overrides)
	if drift == nil {
		drift = []settings.DriftEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"drift":   drift,
		"envSync": syncStatus,
		"envFile": envPath,
		"count":   len(drift),
	})
}
