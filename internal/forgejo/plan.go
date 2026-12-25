package forgejo

import (
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// PlanDelivery classifies a verified Forgejo delivery using the default
// lifecycle. Supported events with malformed payloads return
// ErrInvalidEventPayload; unsupported event names are ignored with an explicit
// reason. Forgejo sends "pull_request" as the event header value.
func PlanDelivery(delivery *forge.Delivery) (*forge.Plan, error) {
	if delivery == nil {
		return nil, forge.ErrInvalidEventPayload
	}
	if strings.TrimSpace(delivery.Event) == "" {
		return nil, forge.ErrInvalidEventPayload
	}
	if strings.TrimSpace(delivery.DeliveryID) == "" {
		return nil, forge.ErrInvalidEventPayload
	}
	if len(delivery.Body) == 0 {
		return nil, forge.ErrInvalidEventPayload
	}
	switch delivery.Event {
	case "pull_request":
		event, err := ParsePullRequestEvent(delivery.Body)
		if err != nil {
			return nil, err
		}
		return forge.PlanPullRequest(event), nil
	default:
		return &forge.Plan{
			Action: forge.ActionIgnore,
			Reason: "unsupported event " + delivery.Event,
		}, nil
	}
}
