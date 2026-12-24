package bitbucket

import (
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// PlanDelivery classifies a verified Bitbucket Cloud delivery using the
// default lifecycle. Supported events with malformed payloads return
// ErrInvalidEventPayload; unsupported event names are ignored with an explicit
// reason. Bitbucket Cloud sends the event key (for example
// "pullrequest:created") in the X-Event-Key header.
func PlanDelivery(delivery *forge.Delivery) (*forge.Plan, error) {
	if delivery == nil {
		return nil, forge.ErrInvalidEventPayload
	}
	eventKey := strings.TrimSpace(delivery.Event)
	if eventKey == "" {
		return nil, forge.ErrInvalidEventPayload
	}
	if strings.TrimSpace(delivery.DeliveryID) == "" {
		return nil, forge.ErrInvalidEventPayload
	}
	if len(delivery.Body) == 0 {
		return nil, forge.ErrInvalidEventPayload
	}
	switch eventKey {
	case "pullrequest:created", "pullrequest:updated", "pullrequest:fulfilled", "pullrequest:rejected":
		event, err := ParsePullRequestEvent(delivery.Body, eventKey)
		if err != nil {
			return nil, err
		}
		return forge.PlanPullRequest(event), nil
	default:
		return &forge.Plan{
			Action: forge.ActionIgnore,
			Reason: "unsupported event " + eventKey,
		}, nil
	}
}
