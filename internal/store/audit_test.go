package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAuditEventNormalizationRedactsAndBounds(t *testing.T) {
	event := &AuditEvent{
		Action:        "auth.oidc.login",
		TargetType:    "session",
		TargetID:      "oidc",
		Outcome:       AuditOutcomeFailure,
		PrincipalName: "alice",
		Detail: map[string]string{
			"reason": "token=dot_super_secret",
			"format": "json",
			"token":  "dot_super_secret",
			"route":  "/v1/audit-events?access_token=super_secret",
			"mode":   "diff --git a/a.go b/a.go",
		},
	}
	if err := NormalizeAuditEvent(event); err != nil {
		t.Fatalf("NormalizeAuditEvent: %v", err)
	}
	if event.ID == "" || event.OccurredAt.IsZero() {
		t.Fatalf("identity/time not populated: %+v", event)
	}
	if event.Detail["reason"] != "[redacted]" || event.Detail["route"] != "[redacted]" || event.Detail["mode"] != "[redacted]" {
		t.Fatalf("sensitive values not redacted: %+v", event.Detail)
	}
	if _, ok := event.Detail["token"]; ok {
		t.Fatalf("sensitive key retained: %+v", event.Detail)
	}
	if event.Detail["format"] != "json" {
		t.Fatalf("safe detail lost: %+v", event.Detail)
	}
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"super_secret", "diff --git", "access_token"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("event contains %q: %s", forbidden, raw)
		}
	}
}

func TestAuditEventValidationRejectsMalformedAndOversizedInput(t *testing.T) {
	valid := func() *AuditEvent {
		return &AuditEvent{Action: "export.run", TargetType: "run", TargetID: "run1", Outcome: AuditOutcomeSuccess}
	}
	tests := []struct {
		name   string
		mutate func(*AuditEvent)
	}{
		{"missing action", func(e *AuditEvent) { e.Action = "" }},
		{"bad action", func(e *AuditEvent) { e.Action = "Export Run" }},
		{"long action", func(e *AuditEvent) { e.Action = strings.Repeat("a", 65) }},
		{"bad outcome", func(e *AuditEvent) { e.Outcome = "unknown" }},
		{"long target", func(e *AuditEvent) { e.TargetID = strings.Repeat("x", 257) }},
		{"control character", func(e *AuditEvent) { e.PrincipalName = "alice\n" }},
		{"oversized metadata", func(e *AuditEvent) {
			e.Detail = map[string]string{}
			for _, key := range []string{"format", "mode", "state", "reason", "capability", "method", "route", "status", "result", "count", "repository", "workspace", "setting", "interface", "apply", "provider", "forge", "target"} {
				e.Detail[key] = strings.Repeat("x", 256)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			event := valid()
			tc.mutate(event)
			if err := NormalizeAuditEvent(event); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
		})
	}

	filter := AuditEventFilter{Limit: AuditMaxLimit + 1}
	if err := NormalizeAuditEventFilter(&filter); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("oversized filter limit error = %v", err)
	}
	from := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	to := from.Add(-time.Hour)
	filter = AuditEventFilter{From: &from, To: &to}
	if err := NormalizeAuditEventFilter(&filter); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("reversed filter error = %v", err)
	}
}

func TestParseAuditEventRange(t *testing.T) {
	from, to, err := ParseAuditEventRange("2026-12-01", "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if from == nil || to == nil || from.Format(time.RFC3339) != "2026-12-01T00:00:00Z" || to.Format(time.RFC3339) != "2026-12-02T23:59:59Z" {
		t.Fatalf("range = %v to %v", from, to)
	}
	if _, _, err := ParseAuditEventRange("not-a-time", ""); err == nil {
		t.Fatal("malformed from accepted")
	}
	if _, _, err := ParseAuditEventRange("2026-12-03", "2026-12-02"); err == nil {
		t.Fatal("reversed range accepted")
	}
}
