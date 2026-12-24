package api

import (
	"context"
	"fmt"
	"sort"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

var _ store.AuditStore = (*MemStore)(nil)

func cloneAuditEvent(event *store.AuditEvent) *store.AuditEvent {
	if event == nil {
		return nil
	}
	cp := *event
	cp.Detail = make(map[string]string, len(event.Detail))
	for key, value := range event.Detail {
		cp.Detail[key] = value
	}
	return &cp
}

// AppendAuditEvent validates and appends one in-memory event. Repository data
// deletion never touches this slice.
func (m *MemStore) AppendAuditEvent(_ context.Context, event *store.AuditEvent) error {
	if err := store.NormalizeAuditEvent(event); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.auditEvents = append(m.auditEvents, cloneAuditEvent(event))
	return nil
}

func auditEventMatches(event *store.AuditEvent, filter store.AuditEventFilter) bool {
	if filter.WorkspaceID != "" && event.WorkspaceID != filter.WorkspaceID {
		return false
	}
	if filter.PrincipalID != "" && event.PrincipalID != filter.PrincipalID {
		return false
	}
	if filter.Action != "" && event.Action != filter.Action {
		return false
	}
	if filter.Outcome != "" && event.Outcome != filter.Outcome {
		return false
	}
	if filter.TargetType != "" && event.TargetType != filter.TargetType {
		return false
	}
	if filter.TargetID != "" && event.TargetID != filter.TargetID {
		return false
	}
	if filter.From != nil && event.OccurredAt.Before(*filter.From) {
		return false
	}
	if filter.To != nil && event.OccurredAt.After(*filter.To) {
		return false
	}
	return true
}

func auditEventPrecedes(candidate, cursor *store.AuditEvent) bool {
	if candidate.OccurredAt.Equal(cursor.OccurredAt) {
		return candidate.ID < cursor.ID
	}
	return candidate.OccurredAt.Before(cursor.OccurredAt)
}

// ListAuditEvents applies the same filters, descending order and keyset cursor
// semantics as the Postgres implementation.
func (m *MemStore) ListAuditEvents(_ context.Context, filter store.AuditEventFilter) (*store.AuditEventPage, error) {
	if err := store.NormalizeAuditEventFilter(&filter); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var cursor *store.AuditEvent
	if filter.Before != "" {
		for _, event := range m.auditEvents {
			if event.ID == store.ID(filter.Before) {
				cursor = event
				break
			}
		}
		if cursor == nil {
			return nil, fmt.Errorf("%w: unknown audit cursor", store.ErrInvalidInput)
		}
	}
	events := make([]*store.AuditEvent, 0)
	for _, event := range m.auditEvents {
		if !auditEventMatches(event, filter) {
			continue
		}
		if cursor != nil && !auditEventPrecedes(event, cursor) {
			continue
		}
		events = append(events, cloneAuditEvent(event))
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].OccurredAt.Equal(events[j].OccurredAt) {
			return events[i].ID > events[j].ID
		}
		return events[i].OccurredAt.After(events[j].OccurredAt)
	})
	page := &store.AuditEventPage{Events: events}
	if len(events) > filter.Limit {
		page.Events = events[:filter.Limit]
		page.Truncated = true
		page.NextBefore = string(page.Events[len(page.Events)-1].ID)
	}
	if page.Events == nil {
		page.Events = []*store.AuditEvent{}
	}
	return page, nil
}
