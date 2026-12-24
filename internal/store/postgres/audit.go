package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

var _ store.AuditStore = (*Store)(nil)

const auditEventColumns = `id, occurred_at, workspace_id, principal_id, principal_name, action, target_type, target_id, outcome, detail, request_id`

func auditNullString(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

// AppendAuditEvent validates and inserts one event. There is intentionally no
// corresponding update or delete method.
func (s *Store) AppendAuditEvent(ctx context.Context, event *store.AuditEvent) error {
	if err := store.NormalizeAuditEvent(event); err != nil {
		return err
	}
	detail, err := json.Marshal(event.Detail)
	if err != nil {
		return fmt.Errorf("%w: marshal audit detail", store.ErrInvalidInput)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO audit_events (
		id, occurred_at, workspace_id, principal_id, principal_name, action,
		target_type, target_id, outcome, detail, request_id
	) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11)`,
		event.ID, event.OccurredAt, auditNullString(string(event.WorkspaceID)),
		auditNullString(string(event.PrincipalID)), auditNullString(event.PrincipalName),
		event.Action, event.TargetType, auditNullString(event.TargetID), event.Outcome,
		string(detail), auditNullString(event.RequestID)); err != nil {
		return fmt.Errorf("append audit event: %w", err)
	}
	return nil
}

func scanAuditEvent(scan func(...any) error) (*store.AuditEvent, error) {
	event := &store.AuditEvent{}
	var workspaceID, principalID, principalName, targetID, requestID sql.NullString
	var detail []byte
	if err := scan(&event.ID, &event.OccurredAt, &workspaceID, &principalID, &principalName,
		&event.Action, &event.TargetType, &targetID, &event.Outcome, &detail, &requestID); err != nil {
		return nil, err
	}
	if workspaceID.Valid {
		event.WorkspaceID = store.ID(workspaceID.String)
	}
	if principalID.Valid {
		event.PrincipalID = store.ID(principalID.String)
	}
	if principalName.Valid {
		event.PrincipalName = principalName.String
	}
	if targetID.Valid {
		event.TargetID = targetID.String
	}
	if requestID.Valid {
		event.RequestID = requestID.String
	}
	if len(detail) > 0 {
		if err := json.Unmarshal(detail, &event.Detail); err != nil {
			return nil, fmt.Errorf("decode audit detail: %w", err)
		}
	}
	if event.Detail == nil {
		event.Detail = map[string]string{}
	}
	return event, nil
}

// ListAuditEvents returns one bounded descending keyset page. All filter values
// are parameterized and the query fetches at most limit+1 rows to set truncation
// metadata without an unbounded count.
func (s *Store) ListAuditEvents(ctx context.Context, filter store.AuditEventFilter) (*store.AuditEventPage, error) {
	if err := store.NormalizeAuditEventFilter(&filter); err != nil {
		return nil, err
	}
	conditions := []string{"TRUE"}
	args := make([]any, 0, 12)
	add := func(condition, value string) {
		args = append(args, value)
		conditions = append(conditions, fmt.Sprintf(condition, len(args)))
	}
	if filter.WorkspaceID != "" {
		add(`workspace_id=$%d`, string(filter.WorkspaceID))
	}
	if filter.PrincipalID != "" {
		add(`principal_id=$%d`, string(filter.PrincipalID))
	}
	if filter.Action != "" {
		add(`action=$%d`, filter.Action)
	}
	if filter.Outcome != "" {
		add(`outcome=$%d`, filter.Outcome)
	}
	if filter.TargetType != "" {
		add(`target_type=$%d`, filter.TargetType)
	}
	if filter.TargetID != "" {
		add(`target_id=$%d`, filter.TargetID)
	}
	if filter.From != nil {
		args = append(args, *filter.From)
		conditions = append(conditions, fmt.Sprintf(`occurred_at >= $%d`, len(args)))
	}
	if filter.To != nil {
		args = append(args, *filter.To)
		conditions = append(conditions, fmt.Sprintf(`occurred_at <= $%d`, len(args)))
	}
	if filter.Before != "" {
		var cursorTime time.Time
		err := s.db.QueryRowContext(ctx, `SELECT occurred_at FROM audit_events WHERE id=$1`, filter.Before).Scan(&cursorTime)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: unknown audit cursor", store.ErrInvalidInput)
		}
		if err != nil {
			return nil, fmt.Errorf("read audit cursor: %w", err)
		}
		args = append(args, cursorTime, filter.Before)
		first := len(args) - 1
		conditions = append(conditions, fmt.Sprintf(`(occurred_at < $%d OR (occurred_at = $%d AND id < $%d))`, first, first, first+1))
	}
	args = append(args, filter.Limit+1)
	query := `SELECT ` + auditEventColumns + ` FROM audit_events WHERE ` + strings.Join(conditions, " AND ") +
		fmt.Sprintf(` ORDER BY occurred_at DESC, id DESC LIMIT $%d`, len(args))
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list audit events: %w", err)
	}
	defer func() { _ = rows.Close() }()
	events := make([]*store.AuditEvent, 0, filter.Limit)
	for rows.Next() {
		event, err := scanAuditEvent(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan audit event: %w", err)
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audit events: %w", err)
	}
	page := &store.AuditEventPage{Events: events}
	if len(events) > filter.Limit {
		page.Events = events[:filter.Limit]
		page.Truncated = true
		page.NextBefore = string(page.Events[len(page.Events)-1].ID)
	}
	return page, nil
}
