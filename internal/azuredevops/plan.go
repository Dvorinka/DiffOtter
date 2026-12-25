package azuredevops

import (
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// PlanDelivery classifies a verified Azure DevOps service hook delivery using
// the shared pull request lifecycle. Supported git.pullrequest.{created,
// updated,merged} events map to opened/synchronize/closed; unsupported events
// are ignored with an explicit reason.
func PlanDelivery(delivery *forge.Delivery) (*forge.Plan, error) {
	if delivery == nil {
		return nil, forge.ErrInvalidEventPayload
	}
	eventType := strings.TrimSpace(delivery.Event)
	if eventType == "" || strings.TrimSpace(delivery.DeliveryID) == "" || len(delivery.Body) == 0 {
		return nil, forge.ErrInvalidEventPayload
	}
	switch eventType {
	case "git.pullrequest.created", "git.pullrequest.updated", "git.pullrequest.merged":
		event, err := ParsePullRequestEvent(delivery.Body, eventType)
		if err != nil {
			return nil, err
		}
		return forge.PlanPullRequest(event), nil
	default:
		return &forge.Plan{Action: forge.ActionIgnore, Reason: "unsupported event " + eventType}, nil
	}
}
