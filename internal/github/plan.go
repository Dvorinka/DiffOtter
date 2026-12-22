package github

import (
	"errors"
	"strings"
)

// Action is the side-effect-free decision for a verified delivery.
type Action string

const (
	// ActionReview requests a review run for the current pull request state.
	ActionReview Action = "review"
	// ActionCommand requests a manual review/rerun triggered by an authorized PR comment.
	ActionCommand Action = "command"
	// ActionIgnore records the delivery without scheduling work.
	ActionIgnore Action = "ignore"
	// ActionReconcile registers or reactivates an installation and its
	// repositories from the authoritative event payload.
	ActionReconcile Action = "install"
	// ActionCancel stops pending work for a removed or suspended installation.
	ActionCancel Action = "cancel"
)

// Plan is the deterministic classification of one verified delivery. It does
// not perform GitHub calls or persist state.
type Plan struct {
	Action                   Action
	Reason                   string
	PullRequest              *PullRequestEvent
	Installation             *InstallationEvent
	InstallationRepositories *InstallationRepositoriesEvent
	Repository               *RepositoryEvent
	IssueComment             *IssueCommentEvent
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
	case "installation_repositories":
		event, err := ParseInstallationRepositoriesEvent(delivery.Body)
		if err != nil {
			return nil, err
		}
		return &Plan{
			Action:                   ActionReconcile,
			Reason:                   "installation_repositories " + event.Action,
			InstallationRepositories: event,
		}, nil
	case "repository":
		event, err := ParseRepositoryEvent(delivery.Body)
		if err != nil {
			return nil, err
		}
		switch event.Action {
		case "renamed":
			return &Plan{
				Action:     ActionReconcile,
				Reason:     "repository renamed",
				Repository: event,
			}, nil
		case "deleted":
			return &Plan{
				Action:     ActionCancel,
				Reason:     "repository deleted",
				Repository: event,
			}, nil
		default:
			return &Plan{
				Action:     ActionIgnore,
				Reason:     "repository action " + event.Action + " does not alter review state",
				Repository: event,
			}, nil
		}
	case "issue_comment":
		event, err := ParseIssueCommentEvent(delivery.Body)
		if err != nil {
			return nil, err
		}
		return planIssueComment(event), nil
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
	plan.Action = ActionReconcile
	plan.Reason = "installation " + event.Action
	return plan
}

func planIssueComment(event *IssueCommentEvent) *Plan {
	plan := &Plan{Action: ActionIgnore, IssueComment: event}
	switch {
	case event.Action != "created":
		plan.Reason = "issue_comment action " + event.Action + " does not trigger commands"
	case !event.IsPullRequest:
		plan.Reason = "comment is not on a pull request"
	case event.IssueState != "open":
		plan.Reason = "pull request is not open"
	case strings.EqualFold(event.SenderType, "Bot") || strings.HasSuffix(strings.ToLower(event.SenderLogin), "[bot]"):
		plan.Reason = "sender is a bot"
	case event.Command == "":
		plan.Reason = "no diffotter command found"
	case event.AuthorAssociation != "OWNER" && event.AuthorAssociation != "MEMBER" && event.AuthorAssociation != "COLLABORATOR":
		plan.Reason = "comment author is not authorized"
	default:
		plan.Action = ActionCommand
		plan.Reason = "issue_comment " + event.Command
	}
	return plan
}

var _ = errors.Is
