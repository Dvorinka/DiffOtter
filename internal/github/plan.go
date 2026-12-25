package github

import "github.com/Dvorinka/DiffOtter/internal/forge"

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
		return forge.PlanPullRequest(event), nil
	case "installation":
		event, err := ParseInstallationEvent(delivery.Body)
		if err != nil {
			return nil, err
		}
		return forge.PlanInstallation(event), nil
	case "installation_repositories":
		event, err := ParseInstallationRepositoriesEvent(delivery.Body)
		if err != nil {
			return nil, err
		}
		return forge.PlanInstallationRepositories(event), nil
	case "repository":
		event, err := ParseRepositoryEvent(delivery.Body)
		if err != nil {
			return nil, err
		}
		return forge.PlanRepository(event), nil
	case "issue_comment":
		event, err := ParseIssueCommentEvent(delivery.Body)
		if err != nil {
			return nil, err
		}
		return forge.PlanIssueComment(event), nil
	default:
		return &Plan{
			Action: ActionIgnore,
			Reason: "unsupported event " + delivery.Event,
		}, nil
	}
}
