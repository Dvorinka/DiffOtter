package github

import (
	"errors"
	"strings"
	"testing"
)

const testDeliveryID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func delivery(event string, body []byte) *Delivery {
	return &Delivery{Event: event, DeliveryID: testDeliveryID, Body: body}
}

func TestPlanDeliveryRejectsInvalidDelivery(t *testing.T) {
	if _, err := PlanDelivery(nil); err == nil || err.Error() != "delivery is nil" {
		t.Fatalf("PlanDelivery(nil) err = %v, want delivery is nil", err)
	}

	cases := []struct {
		name string
		d    *Delivery
		want error
	}{
		{"empty event", &Delivery{DeliveryID: testDeliveryID, Body: []byte(`{}`)}, ErrMissingEvent},
		{"empty delivery id", &Delivery{Event: "pull_request", Body: []byte(`{}`)}, ErrMissingDelivery},
		{"non-object body", &Delivery{Event: "pull_request", DeliveryID: testDeliveryID, Body: []byte(`[1,2]`)}, ErrInvalidPayload},
		{"invalid json body", &Delivery{Event: "pull_request", DeliveryID: testDeliveryID, Body: []byte(`not json`)}, ErrInvalidPayload},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := PlanDelivery(tc.d)
			if !errors.Is(err, tc.want) {
				t.Fatalf("PlanDelivery() err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestPlanDeliveryUnsupportedEventIgnored(t *testing.T) {
	d := delivery("push", []byte(`{"action":"created"}`))
	plan, err := PlanDelivery(d)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != ActionIgnore {
		t.Fatalf("plan.Action = %q, want %q", plan.Action, ActionIgnore)
	}
	if !strings.Contains(plan.Reason, "unsupported event push") {
		t.Fatalf("plan.Reason = %q, want unsupported event push", plan.Reason)
	}
}

func TestPlanDeliveryPullRequestAutoReviews(t *testing.T) {
	cases := []struct {
		action string
		draft  bool
		state  string
	}{
		{"opened", false, "open"},
		{"reopened", false, "open"},
		{"ready_for_review", false, "open"},
		{"synchronize", false, "open"},
	}
	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			d := delivery("pull_request", pullRequestPayload(tc.action, tc.draft, false, tc.state))
			plan, err := PlanDelivery(d)
			if err != nil {
				t.Fatalf("PlanDelivery() error = %v", err)
			}
			if plan.Action != ActionReview {
				t.Fatalf("plan.Action = %q, want %q", plan.Action, ActionReview)
			}
			if !strings.Contains(plan.Reason, "pull_request "+tc.action) {
				t.Fatalf("plan.Reason = %q, want pull_request %s", plan.Reason, tc.action)
			}
			if plan.PullRequest == nil {
				t.Fatal("plan.PullRequest is nil")
			}
			if plan.PullRequest.PullRequest.Number != 42 {
				t.Fatalf("plan.PullRequest.Number = %d, want 42", plan.PullRequest.PullRequest.Number)
			}
		})
	}
}

func TestPlanDeliveryPullRequestIgnored(t *testing.T) {
	cases := []struct {
		name   string
		draft  bool
		state  string
		action string
		want   string
	}{
		{"draft", true, "open", "opened", "pull request is draft"},
		{"closed", false, "closed", "closed", "pull request is closed"},
		{"other action", false, "open", "edited", "pull_request action edited does not trigger review"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := delivery("pull_request", pullRequestPayload(tc.action, tc.draft, false, tc.state))
			plan, err := PlanDelivery(d)
			if err != nil {
				t.Fatalf("PlanDelivery() error = %v", err)
			}
			if plan.Action != ActionIgnore {
				t.Fatalf("plan.Action = %q, want %q", plan.Action, ActionIgnore)
			}
			if !strings.Contains(plan.Reason, tc.want) {
				t.Fatalf("plan.Reason = %q, want %q", plan.Reason, tc.want)
			}
			if plan.PullRequest == nil {
				t.Fatal("plan.PullRequest is nil")
			}
		})
	}
}

func TestPlanDeliveryPullRequestMalformedPayload(t *testing.T) {
	d := &Delivery{Event: "pull_request", DeliveryID: testDeliveryID, Body: []byte(`{"action":"opened"}`)}
	_, err := PlanDelivery(d)
	if !errors.Is(err, ErrInvalidEventPayload) {
		t.Fatalf("PlanDelivery() err = %v, want %v", err, ErrInvalidEventPayload)
	}
}

func TestPlanDeliveryInstallationCancel(t *testing.T) {
	cases := []struct {
		action string
		want   string
	}{
		{"deleted", "installation deleted"},
		{"suspend", "installation suspend"},
	}
	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			body := []byte(`{"action":` + strQuote(tc.action) + `,"installation":{"id":7},"repository_selection":"all","repositories":[]}`)
			d := delivery("installation", body)
			plan, err := PlanDelivery(d)
			if err != nil {
				t.Fatalf("PlanDelivery() error = %v", err)
			}
			if plan.Action != ActionCancel {
				t.Fatalf("plan.Action = %q, want %q", plan.Action, ActionCancel)
			}
			if !strings.Contains(plan.Reason, tc.want) {
				t.Fatalf("plan.Reason = %q, want %q", plan.Reason, tc.want)
			}
			if plan.Installation == nil {
				t.Fatal("plan.Installation is nil")
			}
		})
	}
}

func TestPlanDeliveryInstallationIgnored(t *testing.T) {
	body := []byte(`{"action":"created","installation":{"id":7},"repository_selection":"all","repositories":[]}`)
	d := delivery("installation", body)
	plan, err := PlanDelivery(d)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != ActionIgnore {
		t.Fatalf("plan.Action = %q, want %q", plan.Action, ActionIgnore)
	}
	if !strings.Contains(plan.Reason, "installation action created does not cancel work") {
		t.Fatalf("plan.Reason = %q, want cancel message", plan.Reason)
	}
}

func strQuote(s string) string {
	return `"` + s + `"`
}
