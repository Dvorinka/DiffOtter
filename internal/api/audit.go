package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

const (
	auditAPIListDefault = 100
	auditAPIListMax     = 100
	auditAPIExportMax   = store.AuditMaxLimit
)

func toAPIAuditEvent(event *store.AuditEvent) *AuditEvent {
	if event == nil {
		return nil
	}
	detail := make(map[string]string, len(event.Detail))
	for key, value := range event.Detail {
		detail[key] = value
	}
	return &AuditEvent{
		ID:            string(event.ID),
		OccurredAt:    event.OccurredAt,
		WorkspaceID:   string(event.WorkspaceID),
		PrincipalID:   string(event.PrincipalID),
		PrincipalName: event.PrincipalName,
		Action:        event.Action,
		TargetType:    event.TargetType,
		TargetID:      event.TargetID,
		Outcome:       event.Outcome,
		Detail:        detail,
		RequestID:     event.RequestID,
	}
}

// NewAuditEventPage converts a store page to the OpenAPI wire contract and
// preserves non-nil empty event lists and explicit truncation metadata.
func NewAuditEventPage(page *store.AuditEventPage, limit int) *AuditEventPage {
	out := &AuditEventPage{Events: []*AuditEvent{}, Limit: limit}
	if page == nil {
		return out
	}
	out.Events = make([]*AuditEvent, 0, len(page.Events))
	for _, event := range page.Events {
		out.Events = append(out.Events, toAPIAuditEvent(event))
	}
	out.Count = len(out.Events)
	out.NextBefore = page.NextBefore
	out.Truncated = page.Truncated
	return out
}

func parseAuditFilter(r *http.Request, defaultLimit, maxLimit int) (store.AuditEventFilter, error) {
	filter := store.AuditEventFilter{
		WorkspaceID: store.ID(strings.TrimSpace(r.URL.Query().Get("workspace"))),
		PrincipalID: store.ID(strings.TrimSpace(r.URL.Query().Get("principal"))),
		Action:      strings.TrimSpace(r.URL.Query().Get("action")),
		Outcome:     strings.TrimSpace(r.URL.Query().Get("outcome")),
		TargetType:  strings.TrimSpace(r.URL.Query().Get("targetType")),
		TargetID:    strings.TrimSpace(r.URL.Query().Get("targetId")),
		Before:      strings.TrimSpace(r.URL.Query().Get("before")),
		Limit:       defaultLimit,
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > maxLimit {
			return filter, fmt.Errorf("limit must be an integer between 1 and %d", maxLimit)
		}
		filter.Limit = limit
	}
	from, to, err := store.ParseAuditEventRange(r.URL.Query().Get("from"), r.URL.Query().Get("to"))
	if err != nil {
		return filter, err
	}
	filter.From = from
	filter.To = to
	if err := store.NormalizeAuditEventFilter(&filter); err != nil {
		return filter, err
	}
	return filter, nil
}

func (s *Server) auditStore() (store.AuditStore, bool) {
	audit, ok := s.store.(store.AuditStore)
	return audit, ok
}

func writeAuditStoreError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrInvalidInput) {
		writeProblem(w, InvalidInput(routeOf(r), "invalid audit filter or cursor"))
		return
	}
	writeProblem(w, internalServerError(routeOf(r), "audit store read failed"))
}

func (s *Server) handleListAuditEvents(w http.ResponseWriter, r *http.Request) {
	filter, err := parseAuditFilter(r, auditAPIListDefault, auditAPIListMax)
	if err != nil {
		writeProblem(w, InvalidInput(routeOf(r), err.Error()))
		return
	}
	audit, ok := s.auditStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "audit storage is not supported"))
		return
	}
	page, err := audit.ListAuditEvents(r.Context(), filter)
	if err != nil {
		writeAuditStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, NewAuditEventPage(page, filter.Limit))
}

func (s *Server) handleExportAuditEvents(w http.ResponseWriter, r *http.Request) {
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "json"
	}
	if format != "json" {
		writeProblem(w, InvalidInput(routeOf(r), "audit export format must be json"))
		return
	}
	filter, err := parseAuditFilter(r, auditAPIExportMax, auditAPIExportMax)
	if err != nil {
		writeProblem(w, InvalidInput(routeOf(r), err.Error()))
		return
	}
	event := s.newAuditEvent(r, "export.audit", "audit", "global", store.AuditOutcomeFailure)
	event.WorkspaceID = filter.WorkspaceID
	event.Detail = map[string]string{"format": "json", "interface": "http"}
	defer func() { s.recordAudit(r, event) }()

	audit, ok := s.auditStore()
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "audit storage is not supported"))
		return
	}
	page, err := audit.ListAuditEvents(r.Context(), filter)
	if err != nil {
		writeAuditStoreError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="diffotter-audit-events.json"`)
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(NewAuditEventPage(page, filter.Limit)); err != nil {
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.Detail["count"] = strconv.Itoa(len(page.Events))
	event.Detail["state"] = strconv.FormatBool(page.Truncated)
}

func safeAuditRequestID(r *http.Request) string {
	value := strings.TrimSpace(r.Header.Get("X-Request-ID"))
	if value == "" {
		return ""
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == ':' {
			continue
		}
		return ""
	}
	return value
}

func (s *Server) newAuditEvent(r *http.Request, action, targetType, targetID, outcome string) *store.AuditEvent {
	return s.newAuditEventForCaller(r, callerFromContext(r.Context()), action, targetType, targetID, outcome)
}

func (s *Server) newAuditEventForCaller(r *http.Request, caller *caller, action, targetType, targetID, outcome string) *store.AuditEvent {
	event := &store.AuditEvent{
		WorkspaceID: store.ID(workspaceFromContext(r.Context())),
		Action:      action,
		TargetType:  targetType,
		TargetID:    targetID,
		Outcome:     outcome,
		RequestID:   safeAuditRequestID(r),
		Detail:      map[string]string{},
	}
	if caller != nil {
		event.PrincipalID = store.ID(caller.ID)
		event.PrincipalName = caller.Name
	} else if !s.teamMode {
		event.PrincipalID = "operator"
		event.PrincipalName = "operator"
	}
	return event
}

// recordAudit appends on a best-effort basis. Audit failure never changes the
// primary response, and no raw append error is logged because driver errors can
// contain DSNs or other sensitive values.
func (s *Server) recordAudit(r *http.Request, event *store.AuditEvent) {
	if event == nil {
		return
	}
	audit, ok := s.auditStore()
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	_ = audit.AppendAuditEvent(ctx, event)
}

// auditStatusWriter records a status for non-streaming provisioning routes.
type auditStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *auditStatusWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *auditStatusWriter) Write(payload []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(payload)
}
