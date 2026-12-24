package store

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// Audit outcome values describe authorization decisions and operation results.
	AuditOutcomeAllow   = "allow"
	AuditOutcomeDeny    = "deny"
	AuditOutcomeSuccess = "success"
	AuditOutcomeFailure = "failure"

	// AuditDefaultLimit and AuditMaxLimit bound every store read. API list and
	// export surfaces choose smaller limits within this store-wide maximum.
	AuditDefaultLimit   = 100
	AuditMaxLimit       = 5000
	AuditMaxDetailBytes = 4096
)

// AuditEvent is one append-only operational history record. Workspace,
// principal and target identifiers are snapshots, not foreign keys, so deleting
// operational data never deletes its history. Detail contains only bounded,
// allowlisted operational metadata, never request bodies, source or credentials.
type AuditEvent struct {
	ID            ID                `json:"id"`
	OccurredAt    time.Time         `json:"occurredAt"`
	WorkspaceID   ID                `json:"workspaceId,omitempty"`
	PrincipalID   ID                `json:"principalId,omitempty"`
	PrincipalName string            `json:"principalName,omitempty"`
	Action        string            `json:"action"`
	TargetType    string            `json:"targetType"`
	TargetID      string            `json:"targetId,omitempty"`
	Outcome       string            `json:"outcome"`
	Detail        map[string]string `json:"detail,omitempty"`
	RequestID     string            `json:"requestId,omitempty"`
}

// AuditEventFilter bounds and filters an audit read. Before is the ID of the
// last event from the previous descending page. From and To are inclusive.
type AuditEventFilter struct {
	WorkspaceID ID
	PrincipalID ID
	Action      string
	Outcome     string
	TargetType  string
	TargetID    string
	From        *time.Time
	To          *time.Time
	Before      string
	Limit       int
}

// AuditEventPage is one bounded descending page. Truncated is true when more
// matching events exist and NextBefore can be used to retrieve the next page.
type AuditEventPage struct {
	Events     []*AuditEvent `json:"events"`
	NextBefore string        `json:"nextBefore,omitempty"`
	Truncated  bool          `json:"truncated"`
}

// AuditStore is the additive append/list persistence surface for operational
// audit history. It deliberately has no update or delete operation.
type AuditStore interface {
	AppendAuditEvent(ctx Context, event *AuditEvent) error
	ListAuditEvents(ctx Context, filter AuditEventFilter) (*AuditEventPage, error)
}

var auditActionPattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)

var auditDetailKeys = map[string]struct{}{
	"format": {}, "mode": {}, "state": {}, "reason": {}, "capability": {},
	"method": {}, "route": {}, "status": {}, "result": {}, "count": {},
	"repository": {}, "workspace": {}, "setting": {}, "interface": {},
	"apply": {}, "provider": {}, "forge": {}, "target": {},
}

func auditInvalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, args...))
}

func cleanAuditText(raw string, maxRunes int, required bool, field string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", auditInvalid("%s is not valid UTF-8", field)
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", auditInvalid("%s contains control characters", field)
		}
	}
	value := strings.TrimSpace(raw)
	if required && value == "" {
		return "", auditInvalid("%s is required", field)
	}
	if utf8.RuneCountInString(value) > maxRunes {
		return "", auditInvalid("%s exceeds %d characters", field, maxRunes)
	}
	return value, nil
}

func cleanAuditOptional(raw string, maxRunes int, field string) (string, error) {
	return cleanAuditText(raw, maxRunes, false, field)
}

func cleanAuditID(raw ID, maxRunes int, field string) (ID, error) {
	value, err := cleanAuditOptional(string(raw), maxRunes, field)
	return ID(value), err
}

func redactAuditDetailValue(raw string) string {
	if !utf8.ValidString(raw) {
		return "[redacted]"
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "[redacted]"
		}
	}
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	lower := strings.ToLower(value)
	markers := []string{
		"bearer ", "dot_", "postgres://", "postgresql://", "password", "secret",
		"token", "cookie", "authorization", "credential", "dsn", "api_key", "apikey",
		"-----begin", "diff --git", "@@ -", "--- a/", "+++ b/", "package ", "func ",
		"import ", "#include", "<?php", "<script", "console.log", "\"patch\"", "\"body\"",
	}
	for _, marker := range markers {
		if strings.Contains(lower, marker) {
			return "[redacted]"
		}
	}
	// Operational codes and identifiers do not need assignment, JSON, query
	// strings, quotes or shell metacharacters. Rejecting them keeps raw request
	// bodies, DSNs, source fragments and command text out of audit metadata.
	if strings.ContainsAny(value, "=;{}[]\"'\\`?&#") {
		return "[redacted]"
	}
	runes := []rune(value)
	if len(runes) > 256 {
		value = string(runes[:256])
	}
	return value
}

// NormalizeAuditEvent validates and populates event in place. Required fields
// that are malformed or oversized are rejected. Detail keys outside the small
// operational allowlist are dropped, unsafe values are redacted, and values are
// truncated to 256 characters before the total JSON size is checked.
func NormalizeAuditEvent(event *AuditEvent) error {
	if event == nil {
		return auditInvalid("audit event is required")
	}
	var err error
	if event.ID, err = cleanAuditID(event.ID, 128, "audit event ID"); err != nil {
		return err
	}
	if event.ID == "" {
		event.ID = NewID("ae_")
	}
	if event.OccurredAt.IsZero() {
		event.OccurredAt = time.Now().UTC()
	} else {
		event.OccurredAt = event.OccurredAt.UTC()
	}
	if event.WorkspaceID, err = cleanAuditID(event.WorkspaceID, 128, "workspace ID"); err != nil {
		return err
	}
	if event.PrincipalID, err = cleanAuditID(event.PrincipalID, 128, "principal ID"); err != nil {
		return err
	}
	if event.PrincipalName, err = cleanAuditOptional(event.PrincipalName, 256, "principal name"); err != nil {
		return err
	}
	if event.Action, err = cleanAuditText(event.Action, 64, true, "action"); err != nil {
		return err
	}
	if !auditActionPattern.MatchString(event.Action) {
		return auditInvalid("action has invalid format")
	}
	if event.TargetType, err = cleanAuditText(event.TargetType, 64, true, "target type"); err != nil {
		return err
	}
	if !auditActionPattern.MatchString(event.TargetType) {
		return auditInvalid("target type has invalid format")
	}
	if event.TargetID, err = cleanAuditOptional(event.TargetID, 256, "target ID"); err != nil {
		return err
	}
	if event.Outcome, err = cleanAuditText(event.Outcome, 16, true, "outcome"); err != nil {
		return err
	}
	switch event.Outcome {
	case AuditOutcomeAllow, AuditOutcomeDeny, AuditOutcomeSuccess, AuditOutcomeFailure:
	default:
		return auditInvalid("outcome is invalid")
	}
	if event.RequestID, err = cleanAuditOptional(event.RequestID, 128, "request ID"); err != nil {
		return err
	}

	detail := make(map[string]string)
	for key, raw := range event.Detail {
		if _, ok := auditDetailKeys[key]; !ok {
			continue
		}
		if value := redactAuditDetailValue(raw); value != "" {
			detail[key] = value
		}
	}
	encoded, err := json.Marshal(detail)
	if err != nil {
		return auditInvalid("detail is invalid")
	}
	if len(encoded) > AuditMaxDetailBytes {
		return auditInvalid("detail exceeds %d bytes", AuditMaxDetailBytes)
	}
	event.Detail = detail
	return nil
}

// NormalizeAuditEventFilter validates filter in place and applies the default
// limit. Store implementations must call it before reading.
func NormalizeAuditEventFilter(filter *AuditEventFilter) error {
	if filter == nil {
		return auditInvalid("audit filter is required")
	}
	var err error
	if filter.WorkspaceID, err = cleanAuditID(filter.WorkspaceID, 128, "workspace ID"); err != nil {
		return err
	}
	if filter.PrincipalID, err = cleanAuditID(filter.PrincipalID, 128, "principal ID"); err != nil {
		return err
	}
	if filter.Action, err = cleanAuditOptional(filter.Action, 64, "action"); err != nil {
		return err
	}
	if filter.Action != "" && !auditActionPattern.MatchString(filter.Action) {
		return auditInvalid("action has invalid format")
	}
	if filter.Outcome, err = cleanAuditOptional(filter.Outcome, 16, "outcome"); err != nil {
		return err
	}
	if filter.Outcome != "" {
		switch filter.Outcome {
		case AuditOutcomeAllow, AuditOutcomeDeny, AuditOutcomeSuccess, AuditOutcomeFailure:
		default:
			return auditInvalid("outcome is invalid")
		}
	}
	if filter.TargetType, err = cleanAuditOptional(filter.TargetType, 64, "target type"); err != nil {
		return err
	}
	if filter.TargetType != "" && !auditActionPattern.MatchString(filter.TargetType) {
		return auditInvalid("target type has invalid format")
	}
	if filter.TargetID, err = cleanAuditOptional(filter.TargetID, 256, "target ID"); err != nil {
		return err
	}
	if filter.Before, err = cleanAuditOptional(filter.Before, 128, "audit cursor"); err != nil {
		return err
	}
	if filter.From != nil {
		value := filter.From.UTC()
		filter.From = &value
	}
	if filter.To != nil {
		value := filter.To.UTC()
		filter.To = &value
	}
	if filter.From != nil && filter.To != nil && filter.From.After(*filter.To) {
		return auditInvalid("from is after to")
	}
	if filter.Limit == 0 {
		filter.Limit = AuditDefaultLimit
	}
	if filter.Limit < 1 || filter.Limit > AuditMaxLimit {
		return auditInvalid("limit must be between 1 and %d", AuditMaxLimit)
	}
	return nil
}

// ParseAuditEventRange parses optional inclusive from/to bounds. Each bound
// accepts RFC3339 or YYYY-MM-DD; date-only To values include the whole UTC day.
// Empty bounds remain nil, so audit reads default to all history rather than a
// usage-style rolling window.
func ParseAuditEventRange(fromRaw, toRaw string) (*time.Time, *time.Time, error) {
	from, err := parseAuditBound(fromRaw, true)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid from: %w", err)
	}
	to, err := parseAuditBound(toRaw, false)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid to: %w", err)
	}
	if from != nil && to != nil && from.After(*to) {
		return nil, nil, auditInvalid("from is after to")
	}
	return from, to, nil
}

func parseAuditBound(raw string, isFrom bool) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if value, err := time.Parse("2006-01-02", raw); err == nil {
		if !isFrom {
			value = value.Add(24*time.Hour - time.Nanosecond)
		}
		return &value, nil
	}
	value, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, auditInvalid("expected RFC3339 or YYYY-MM-DD")
	}
	value = value.UTC()
	return &value, nil
}
