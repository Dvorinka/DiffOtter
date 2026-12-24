package forgejo

import (
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

func TestPlanDeliveryPullRequestOpened(t *testing.T) {
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "pull_request",
		DeliveryID: "uuid-1",
		Body:       []byte(validPRPayload("opened", "open", false)),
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
}

func TestPlanDeliveryPullRequestSynchronized(t *testing.T) {
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "pull_request",
		DeliveryID: "uuid-2",
		Body:       []byte(validPRPayload("synchronized", "open", false)),
	}
	plan, err := PlanDelivery(delivery)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != forge.ActionReview {
		t.Errorf("Action = %q, want %q", plan.Action, forge.ActionReview)
	}
}

func TestPlanDeliveryPullRequestClosed(t *testing.T) {
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "pull_request",
		DeliveryID: "uuid-3",
		Body:       []byte(validPRPayload("closed", "closed", false)),
	}
	plan, err := PlanDelivery(delivery)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != forge.ActionIgnore {
		t.Errorf("Action = %q, want %q", plan.Action, forge.ActionIgnore)
	}
}

func TestPlanDeliveryPullRequestDraft(t *testing.T) {
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "pull_request",
		DeliveryID: "uuid-4",
		Body:       []byte(validPRPayload("opened", "open", true)),
	}
	plan, err := PlanDelivery(delivery)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != forge.ActionIgnore {
		t.Errorf("Action = %q, want %q (draft)", plan.Action, forge.ActionIgnore)
	}
}

func TestPlanDeliveryUnsupportedEvent(t *testing.T) {
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "push",
		DeliveryID: "uuid-5",
		Body:       []byte(`{"ref":"refs/heads/main"}`),
	}
	plan, err := PlanDelivery(delivery)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != forge.ActionIgnore {
		t.Errorf("Action = %q, want %q", plan.Action, forge.ActionIgnore)
	}
	if plan.Reason == "" {
		t.Error("Reason is empty for unsupported event")
	}
}

func TestPlanDeliveryNilDelivery(t *testing.T) {
	if _, err := PlanDelivery(nil); err == nil {
		t.Fatal("PlanDelivery(nil) expected error")
	}
}

func TestPlanDeliveryEmptyEvent(t *testing.T) {
	delivery := &forge.Delivery{Forge: Forge, DeliveryID: "uuid", Body: []byte("{}")}
	if _, err := PlanDelivery(delivery); err == nil {
		t.Fatal("PlanDelivery() expected error for empty event")
	}
}

func TestPlanDeliveryEmptyDeliveryID(t *testing.T) {
	delivery := &forge.Delivery{Forge: Forge, Event: "pull_request", Body: []byte("{}")}
	if _, err := PlanDelivery(delivery); err == nil {
		t.Fatal("PlanDelivery() expected error for empty delivery ID")
	}
}

func TestPlanDeliveryEmptyBody(t *testing.T) {
	delivery := &forge.Delivery{Forge: Forge, Event: "pull_request", DeliveryID: "uuid"}
	if _, err := PlanDelivery(delivery); err == nil {
		t.Fatal("PlanDelivery() expected error for empty body")
	}
}

func TestPlanDeliveryMalformedPayload(t *testing.T) {
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "pull_request",
		DeliveryID: "uuid-6",
		Body:       []byte("{not json"),
	}
	if _, err := PlanDelivery(delivery); err == nil {
		t.Fatal("PlanDelivery() expected error for malformed payload")
	}
}

func TestClientPlanDelivery(t *testing.T) {
	client := &Client{}
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "pull_request",
		DeliveryID: "uuid-7",
		Body:       []byte(validPRPayload("opened", "open", false)),
	}
	plan, err := client.PlanDelivery(delivery)
	if err != nil {
		t.Fatalf("Client.PlanDelivery() error = %v", err)
	}
	if plan.Action != forge.ActionReview {
		t.Errorf("Action = %q, want %q", plan.Action, forge.ActionReview)
	}
}
