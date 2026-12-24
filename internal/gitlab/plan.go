package gitlab

import (
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// PlanDelivery classifies a verified GitLab delivery using the default
// lifecycle. Supported events with malformed payloads return
// ErrInvalidEventPayload; unsupported event names are ignored with an explicit
// reason. GitLab sends "Merge Request Hook" as the event header value; the
// object_kind field inside the payload is the authoritative discriminator.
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
	case "Merge Request Hook", "merge_request":
		event, err := ParseMergeRequestEvent(delivery.Body)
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
