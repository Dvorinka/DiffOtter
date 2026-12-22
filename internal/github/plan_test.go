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

func TestPlanDeliveryInstallationReconciles(t *testing.T) {
	body := []byte(`{"action":"created","installation":{"id":7,"account":{"login":"octo-org","type":"Organization"},"permissions":{"metadata":"read"}},"repository_selection":"all","repositories":[]}`)
	d := delivery("installation", body)
	plan, err := PlanDelivery(d)
	if err != nil {
		t.Fatalf("PlanDelivery() error = %v", err)
	}
	if plan.Action != ActionReconcile {
		t.Fatalf("plan.Action = %q, want %q", plan.Action, ActionReconcile)
	}
	if !strings.Contains(plan.Reason, "installation created") {
		t.Fatalf("plan.Reason = %q, want creation reason", plan.Reason)
	}
	if plan.Installation == nil || plan.Installation.AccountLogin != "octo-org" ||
		plan.Installation.Permissions["metadata"] != "read" {
		t.Fatalf("plan.Installation = %+v", plan.Installation)
	}
}

func strQuote(s string) string {
	return `"` + s + `"`
}

func TestPlanDeliveryInstallationRepositoriesAndRepository(t *testing.T) {
	addBody := []byte(`{"action":"added","installation":{"id":7},"repository_selection":"selected","repositories_added":[{"id":1,"full_name":"octo/one"}]}`)
	plan, err := PlanDelivery(delivery("installation_repositories", addBody))
	if err != nil {
		t.Fatalf("installation_repositories plan error = %v", err)
	}
	if plan.Action != ActionReconcile || plan.InstallationRepositories == nil || plan.Reason != "installation_repositories added" {
		t.Fatalf("unexpected plan: %+v", plan)
	}

	renameBody := []byte(`{"action":"renamed","installation":{"id":7},"repository":{"id":1,"full_name":"octo/two"},"changes":{"repository":{"name":{"from":"one"}}}}`)
	plan, err = PlanDelivery(delivery("repository", renameBody))
	if err != nil || plan.Action != ActionReconcile || plan.Reason != "repository renamed" || plan.Repository == nil {
		t.Fatalf("repository renamed plan = %+v, err = %v", plan, err)
	}

	deleteBody := []byte(`{"action":"deleted","installation":{"id":7},"repository":{"id":1,"full_name":"octo/two"}}`)
	plan, err = PlanDelivery(delivery("repository", deleteBody))
	if err != nil || plan.Action != ActionCancel || plan.Reason != "repository deleted" || plan.Repository == nil {
		t.Fatalf("repository deleted plan = %+v, err = %v", plan, err)
	}

	otherBody := []byte(`{"action":"publicized","installation":{"id":7},"repository":{"id":1,"full_name":"octo/two"}}`)
	plan, err = PlanDelivery(delivery("repository", otherBody))
	if err != nil || plan.Action != ActionIgnore {
		t.Fatalf("repository publicized plan = %+v, err = %v", plan, err)
	}
}
