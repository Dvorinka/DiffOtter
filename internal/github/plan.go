package github

import "errors"

// Action is the side-effect-free decision for a verified delivery.
type Action string

const (
	// ActionReview requests a review run for the current pull request state.
	ActionReview Action = "review"
	// ActionIgnore records the delivery without scheduling work.
	ActionIgnore Action = "ignore"
	// ActionCancel stops pending work for a removed or suspended installation.
	ActionCancel Action = "cancel"
)

// Plan is the deterministic classification of one verified delivery. It does
// not perform GitHub calls or persist state.
type Plan struct {
	Action       Action
	Reason       string
	PullRequest  *PullRequestEvent
	Installation *InstallationEvent
}

// PlanDelivery classifies a verified delivery using the default lifecycle.
// Supported events with malformed payloads return ErrInvalidEventPayload;
// unsupported event names are ignored with an explicit reason.
func PlanDelivery(delivery *Delivery) (*Plan, error) {
	if err := validateDelivery(delivery); err != nil {
		return nil, err
	}
	switch delivery.Event {
	case "pull_request":
		event, err := ParsePullRequestEvent(delivery.Body)
		if err != nil {
			return nil, err
		}
		return planPullRequest(event), nil
	case "installation":
		event, err := ParseInstallationEvent(delivery.Body)
		if err != nil {
			return nil, err
		}
		return planInstallation(event), nil
	default:
		return &Plan{
			Action: ActionIgnore,
			Reason: "unsupported event " + delivery.Event,
		}, nil
	}
}

func planPullRequest(event *PullRequestEvent) *Plan {
	plan := &Plan{PullRequest: event}
	if event.ShouldAutoReview() {
		plan.Action = ActionReview
		plan.Reason = "pull_request " + event.Action
		return plan
	}
	plan.Action = ActionIgnore
	switch {
	case event.PullRequest.Draft:
		plan.Reason = "pull request is draft"
	case event.PullRequest.State != "open":
		plan.Reason = "pull request is closed"
	default:
		plan.Reason = "pull_request action " + event.Action + " does not trigger review"
	}
	return plan
}

func planInstallation(event *InstallationEvent) *Plan {
	plan := &Plan{Installation: event}
	if event.ShouldCancelWork() {
		plan.Action = ActionCancel
		plan.Reason = "installation " + event.Action
		return plan
	}
	plan.Action = ActionIgnore
	plan.Reason = "installation action " + event.Action + " does not cancel work"
	return plan
}

var _ = errors.Is
