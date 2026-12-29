package forge

import (
	"regexp"
	"strconv"
	"strings"
)

// Delivery is a verified, bounded webhook delivery handed to a forge planner.
type Delivery struct {
	Forge      string
	Event      string
	DeliveryID string
	Body       []byte
}

// Repository identifies a forge repository in a webhook payload.
type Repository struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
}

// PullRequest is the bounded pull request state extracted from a delivery.
type PullRequest struct {
	Number  int    `json:"number"`
	Title   string `json:"title,omitempty"`
	Author  string `json:"author,omitempty"`
	HTMLURL string `json:"htmlUrl,omitempty"`
	State   string `json:"state"`
	Draft   bool   `json:"draft"`
	Merged  bool   `json:"merged"`
	BaseRef string `json:"baseRef"`
	BaseSHA string `json:"baseSha"`
	HeadRef string `json:"headRef"`
	HeadSHA string `json:"headSha"`
}

// PullRequestEvent is the normalized subset of a pull_request delivery.
type PullRequestEvent struct {
	Action         string
	InstallationID int64
	Repository     Repository
	PullRequest    PullRequest
}

// ShouldAutoReview reports whether the event should create a review run under
// the default lifecycle: opened, reopened, ready for review, or synchronize
// for an open, non-draft pull request.
func (e *PullRequestEvent) ShouldAutoReview() bool {
	if e == nil || e.PullRequest.Draft || e.PullRequest.State != "open" {
		return false
	}
	switch e.Action {
	case "opened", "reopened", "ready_for_review", "synchronize":
		return true
	default:
		return false
	}
}

// InstallationEvent is the normalized subset of an installation delivery.
type InstallationEvent struct {
	Action              string
	InstallationID      int64
	AccountLogin        string
	AccountType         string
	RepositorySelection string
	Permissions         map[string]string
	Repositories        []Repository
}

// ShouldCancelWork reports whether the installation event removes access to
// the installation and requires pending work to stop.
func (e *InstallationEvent) ShouldCancelWork() bool {
	return e != nil && (e.Action == "deleted" || e.Action == "suspend")
}

// InstallationRepositoriesEvent is the normalized subset of an
// installation_repositories delivery (action: added or removed).
type InstallationRepositoriesEvent struct {
	Action              string
	InstallationID      int64
	RepositorySelection string
	RepositoriesAdded   []Repository
	RepositoriesRemoved []Repository
}

// RepositoryEvent is the normalized subset of a repository delivery
// (for example renamed or deleted).
type RepositoryEvent struct {
	Action         string
	InstallationID int64
	Repository     Repository
	PreviousName   string
}

// Recognized /diffotter PR comment command names. The parser in the forge
// adapters validates them; the worker dispatches on them.
const (
	CommandReview    = "review"
	CommandRerun     = "rerun"
	CommandExplain   = "explain"
	CommandWhy       = "why"
	CommandSummarize = "summarize"
	CommandHelp      = "help"
)

// IssueCommentEvent is the normalized subset of an issue_comment delivery on
// a pull request or issue, used for explicit /diffotter comment commands.
type IssueCommentEvent struct {
	Action            string
	InstallationID    int64
	Repository        Repository
	IssueNumber       int
	IssueState        string
	IsPullRequest     bool
	CommentID         int64
	CommentBody       string
	AuthorAssociation string
	SenderLogin       string
	SenderType        string
	Command           string
	// CommandArg is the validated argument of a command that takes one
	// (explain/why take a bounded finding ID). It is empty for commands
	// without arguments and for unrecognized command lines.
	CommandArg string
}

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
// not perform forge calls or persist state.
type Plan struct {
	Action                   Action
	Reason                   string
	PullRequest              *PullRequestEvent
	Installation             *InstallationEvent
	InstallationRepositories *InstallationRepositoriesEvent
	Repository               *RepositoryEvent
	IssueComment             *IssueCommentEvent
}

// PlanPullRequest classifies a parsed pull request event.
func PlanPullRequest(event *PullRequestEvent) *Plan {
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

// PlanInstallation classifies a parsed installation event.
func PlanInstallation(event *InstallationEvent) *Plan {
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

// PlanInstallationRepositories classifies a parsed installation_repositories event.
func PlanInstallationRepositories(event *InstallationRepositoriesEvent) *Plan {
	return &Plan{
		Action:                   ActionReconcile,
		Reason:                   "installation_repositories " + event.Action,
		InstallationRepositories: event,
	}
}

// PlanRepository classifies a parsed repository event.
func PlanRepository(event *RepositoryEvent) *Plan {
	switch event.Action {
	case "renamed", "transferred", "unarchived":
		return &Plan{
			Action:     ActionReconcile,
			Reason:     "repository " + event.Action,
			Repository: event,
		}
	case "deleted", "archived":
		return &Plan{
			Action:     ActionCancel,
			Reason:     "repository " + event.Action,
			Repository: event,
		}
	default:
		return &Plan{
			Action:     ActionIgnore,
			Reason:     "repository action " + event.Action + " does not alter review state",
			Repository: event,
		}
	}
}

// PlanIssueComment classifies a parsed issue_comment event.
func PlanIssueComment(event *IssueCommentEvent) *Plan {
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

var reLinkedIssueRef = regexp.MustCompile(`(?i)\b(?:fix(?:e[sd])?|close[sd]?|resolve[sd]?)\s+#([1-9][0-9]*)\b`)

// ExtractLinkedIssueNumbers parses unique same-repo issue references such as
// "Fixes #42" or "Closes #17" from pull request text, capped at maxCount.
func ExtractLinkedIssueNumbers(text string, maxCount int) []int {
	if maxCount <= 0 {
		maxCount = 3
	}
	matches := reLinkedIssueRef.FindAllStringSubmatch(text, -1)
	seen := make(map[int]bool, len(matches))
	out := make([]int, 0, min(len(matches), maxCount))
	for _, m := range matches {
		n, err := strconv.Atoi(m[1])
		if err != nil || n <= 0 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
		if len(out) >= maxCount {
			break
		}
	}
	return out
}
