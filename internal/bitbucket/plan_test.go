package bitbucket

import (
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

func TestPlanDeliveryCreated(t *testing.T) {
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "pullrequest:created",
		DeliveryID: "uuid-1",
		Body:       []byte(testPRPayload),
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

func TestPlanDeliveryUpdated(t *testing.T) {
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "pullrequest:updated",
		DeliveryID: "uuid-2",
		Body:       []byte(testPRPayload),
	}
	plan, err := PlanDelivery(delivery)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != forge.ActionReview {
		t.Errorf("Action = %q, want %q", plan.Action, forge.ActionReview)
	}
}

func TestPlanDeliveryFulfilled(t *testing.T) {
	payload := []byte(`{
		"repository": {"uuid": "{abc}", "full_name": "workspace/repo"},
		"pullrequest": {
			"id": 42, "title": "T", "state": "MERGED",
			"source": {"branch": {"name": "feature"}, "commit": {"hash": "2222222222222222222222222222222222222222"}},
			"destination": {"branch": {"name": "main"}, "commit": {"hash": "1111111111111111111111111111111111111111"}}
		}
	}`)
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "pullrequest:fulfilled",
		DeliveryID: "uuid-3",
		Body:       payload,
	}
	plan, err := PlanDelivery(delivery)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	// A merged PR is closed, so it should not trigger a review.
	if plan.Action != forge.ActionIgnore {
		t.Errorf("Action = %q, want %q", plan.Action, forge.ActionIgnore)
	}
}

func TestPlanDeliveryUnsupportedEvent(t *testing.T) {
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "repo:push",
		DeliveryID: "uuid-4",
		Body:       []byte(`{"repository": {"uuid": "{abc}", "full_name": "workspace/repo"}}`),
	}
	plan, err := PlanDelivery(delivery)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != forge.ActionIgnore {
		t.Errorf("Action = %q, want %q", plan.Action, forge.ActionIgnore)
	}
}

func TestPlanDeliveryNilDelivery(t *testing.T) {
	if _, err := PlanDelivery(nil); err == nil {
		t.Fatal("PlanDelivery(nil) succeeded, want error")
	}
}

func TestPlanDeliveryEmptyEvent(t *testing.T) {
	delivery := &forge.Delivery{Forge: Forge, Event: "", DeliveryID: "uuid", Body: []byte(testPRPayload)}
	if _, err := PlanDelivery(delivery); err == nil {
		t.Fatal("PlanDelivery() succeeded, want error")
	}
}

func TestPlanDeliveryEmptyBody(t *testing.T) {
	delivery := &forge.Delivery{Forge: Forge, Event: "pullrequest:created", DeliveryID: "uuid", Body: nil}
	if _, err := PlanDelivery(delivery); err == nil {
		t.Fatal("PlanDelivery() succeeded, want error")
	}
}

func TestPlanDeliveryMalformedPayload(t *testing.T) {
	delivery := &forge.Delivery{
		Forge:      Forge,
		Event:      "pullrequest:created",
		DeliveryID: "uuid-5",
		Body:       []byte("{not json"),
	}
	if _, err := PlanDelivery(delivery); err == nil {
		t.Fatal("PlanDelivery() succeeded, want error")
	}
}
