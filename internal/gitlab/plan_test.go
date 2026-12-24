package gitlab

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

func TestPlanDeliveryMergeRequestHook(t *testing.T) {
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "Merge Request Hook",
		DeliveryID: "550e8400-e29b-41d4-a716-446655440000",
		Body:       []byte(validMRPayload),
	}
	plan, err := PlanDelivery(delivery)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != forge.ActionReview {
		t.Errorf("Action = %q, want %q", plan.Action, forge.ActionReview)
	}
	if plan.PullRequest == nil {
		t.Fatal("PullRequest is nil")
	}
	if plan.PullRequest.PullRequest.Number != 42 {
		t.Errorf("PullRequest.Number = %d, want 42", plan.PullRequest.PullRequest.Number)
	}
}

func TestPlanDeliveryMergeRequestHookLowercase(t *testing.T) {
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "merge_request",
		DeliveryID: "550e8400-e29b-41d4-a716-446655440000",
		Body:       []byte(validMRPayload),
	}
	plan, err := PlanDelivery(delivery)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != forge.ActionReview {
		t.Errorf("Action = %q, want %q", plan.Action, forge.ActionReview)
	}
}

func TestPlanDeliveryClosedMRCancelsPending(t *testing.T) {
	payload := strings.Replace(validMRPayload, `"action": "open"`, `"action": "close"`, 1)
	payload = strings.Replace(payload, `"state": "opened"`, `"state": "closed"`, 1)
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "Merge Request Hook",
		DeliveryID: "550e8400-e29b-41d4-a716-446655440000",
		Body:       []byte(payload),
	}
	plan, err := PlanDelivery(delivery)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != forge.ActionIgnore {
		t.Errorf("Action = %q, want %q", plan.Action, forge.ActionIgnore)
	}
	// The worker checks for "closed" action to cancel pending runs.
	if plan.PullRequest == nil || plan.PullRequest.Action != "closed" {
		t.Errorf("PullRequest.Action = %q, want %q", plan.PullRequest.Action, "closed")
	}
}

func TestPlanDeliveryDraftMR(t *testing.T) {
	payload := strings.Replace(validMRPayload, `"action": "open"`, `"action": "draft"`, 1)
	payload = strings.Replace(payload, `"draft": false`, `"draft": true`, 1)
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "Merge Request Hook",
		DeliveryID: "550e8400-e29b-41d4-a716-446655440000",
		Body:       []byte(payload),
	}
	plan, err := PlanDelivery(delivery)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != forge.ActionIgnore {
		t.Errorf("Action = %q, want %q", plan.Action, forge.ActionIgnore)
	}
}

func TestPlanDeliveryUnsupportedEvent(t *testing.T) {
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "Push Hook",
		DeliveryID: "550e8400-e29b-41d4-a716-446655440000",
		Body:       []byte(`{"object_kind":"push"}`),
	}
	plan, err := PlanDelivery(delivery)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != forge.ActionIgnore {
		t.Errorf("Action = %q, want %q", plan.Action, forge.ActionIgnore)
	}
	if !strings.Contains(plan.Reason, "unsupported event") {
		t.Errorf("Reason = %q, want containing %q", plan.Reason, "unsupported event")
	}
}

func TestPlanDeliveryErrors(t *testing.T) {
	cases := []struct {
		name     string
		delivery *forge.Delivery
	}{
		{"nil delivery", nil},
		{"empty event", &forge.Delivery{Forge: Forge, DeliveryID: "abc", Body: []byte("{}")}},
		{"empty delivery ID", &forge.Delivery{Forge: Forge, Event: "Merge Request Hook", Body: []byte("{}")}},
		{"empty body", &forge.Delivery{Forge: Forge, Event: "Merge Request Hook", DeliveryID: "abc"}},
		{"malformed MR payload", &forge.Delivery{Forge: Forge, Event: "Merge Request Hook", DeliveryID: "abc", Body: []byte("{not json")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := PlanDelivery(tc.delivery)
			if err == nil {
				t.Fatal("PlanDelivery() = nil error, want error")
			}
		})
	}
}
