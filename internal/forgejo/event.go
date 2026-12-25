package forgejo

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const (
	maxActionLength   = 64
	maxRefLength      = 255
	maxRepoNameLength = 200
	maxTitleLength    = 512
)

// Forgejo action names mapped to the shared forge lifecycle names so the
// default planning in forge.PlanPullRequest applies unchanged. Forgejo (like
// Gitea) uses "synchronized" where GitHub uses "synchronize".
var actionMap = map[string]string{
	"opened":       "opened",
	"reopened":     "reopened",
	"synchronized": "synchronize",
	"closed":       "closed",
	"edited":       "edited",
}

// ParsePullRequestEvent parses and validates a Forgejo pull_request webhook
// delivery body. Forgejo payloads follow the Gitea shape, which is close to
// GitHub's but has no installation object (Forgejo has no GitHub App
// concept); the repository ID serves as the installation identity, matching
// the GitLab project auto-registration pattern. Unknown fields are ignored
// because Forgejo payloads carry much more state than DiffOtter uses; the
// event is only a trigger to fetch current state.
func ParsePullRequestEvent(body []byte) (*forge.PullRequestEvent, error) {
	var raw struct {
		Action     string `json:"action"`
		Number     int    `json:"number"`
		Repository *struct {
			ID       int64  `json:"id"`
			FullName string `json:"full_name"`
		} `json:"repository"`
		PullRequest *struct {
			Number  int    `json:"number"`
			Title   string `json:"title"`
			Body    string `json:"body"`
			HTMLURL string `json:"html_url"`
			State   string `json:"state"`
			Draft   bool   `json:"draft"`
			Merged  bool   `json:"merged"`
			User    *struct {
				Login string `json:"login"`
			} `json:"user"`
			Base *struct {
				Ref string `json:"ref"`
				SHA string `json:"sha"`
			} `json:"base"`
			Head *struct {
				Ref string `json:"ref"`
				SHA string `json:"sha"`
			} `json:"head"`
		} `json:"pull_request"`
		Sender *struct {
			Login string `json:"login"`
		} `json:"sender"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, invalidEvent("payload is not valid JSON")
	}
	if err := validateAction(raw.Action); err != nil {
		return nil, err
	}
	if raw.Repository == nil || raw.Repository.ID <= 0 {
		return nil, invalidEvent("repository.id is required")
	}
	fullName := strings.TrimSpace(raw.Repository.FullName)
	if err := validateFullName(fullName, "repository.full_name"); err != nil {
		return nil, err
	}
	if raw.PullRequest == nil {
		return nil, invalidEvent("pull_request is required")
	}
	pr := raw.PullRequest
	number := pr.Number
	if number <= 0 {
		number = raw.Number
	}
	if number <= 0 {
		return nil, invalidEvent("pull_request.number must be positive")
	}
	if pr.State != "open" && pr.State != "closed" {
		return nil, invalidEvent("pull_request.state must be open or closed, got %q", pr.State)
	}
	if pr.Base == nil || pr.Head == nil {
		return nil, invalidEvent("pull_request base and head are required")
	}
	if err := validateRef(pr.Base.Ref, "pull_request.base.ref"); err != nil {
		return nil, err
	}
	if err := validateRef(pr.Head.Ref, "pull_request.head.ref"); err != nil {
		return nil, err
	}
	if err := validateCommitSHA(pr.Base.SHA, "pull_request.base.sha"); err != nil {
		return nil, err
	}
	if err := validateCommitSHA(pr.Head.SHA, "pull_request.head.sha"); err != nil {
		return nil, err
	}
	mappedAction, ok := actionMap[raw.Action]
	if !ok {
		// Unknown actions are preserved as-is; the planner ignores them.
		mappedAction = raw.Action
	}
	title := strings.TrimSpace(pr.Title)
	if len(title) > maxTitleLength {
		title = title[:maxTitleLength]
	}
	author := ""
	if pr.User != nil {
		author = strings.TrimSpace(pr.User.Login)
	} else if raw.Sender != nil {
		author = strings.TrimSpace(raw.Sender.Login)
	}
	return &forge.PullRequestEvent{
		Action:         mappedAction,
		InstallationID: raw.Repository.ID,
		Repository: forge.Repository{
			ID:       raw.Repository.ID,
			FullName: fullName,
		},
		PullRequest: forge.PullRequest{
			Number:  number,
			Title:   title,
			Author:  author,
			HTMLURL: strings.TrimSpace(pr.HTMLURL),
			State:   pr.State,
			Draft:   pr.Draft,
			Merged:  pr.Merged,
			BaseRef: pr.Base.Ref,
			BaseSHA: pr.Base.SHA,
			HeadRef: pr.Head.Ref,
			HeadSHA: pr.Head.SHA,
		},
	}, nil
}

func invalidEvent(format string, args ...any) error {
	return fmt.Errorf("%w: %s", forge.ErrInvalidEventPayload, fmt.Sprintf(format, args...))
}

func validateAction(action string) error {
	if action == "" || len(action) > maxActionLength {
		return invalidEvent("action must be 1-%d characters", maxActionLength)
	}
	for i := 0; i < len(action); i++ {
		c := action[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
			continue
		}
		return invalidEvent("action %q is not a valid token", action)
	}
	return nil
}

func validateFullName(name, field string) error {
	if name == "" || len(name) > maxRepoNameLength {
		return invalidEvent("%s must be 1-%d characters", field, maxRepoNameLength)
	}
	owner, repoName, ok := strings.Cut(name, "/")
	if !ok || strings.Contains(repoName, "/") || !validRepoPart(owner) || !validRepoPart(repoName) {
		return invalidEvent("%s %q is not owner/name", field, name)
	}
	return nil
}

func validRepoPart(part string) bool {
	if part == "" || len(part) > 100 || part == "." || part == ".." {
		return false
	}
	for i := 0; i < len(part); i++ {
		c := part[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func validateRef(ref, field string) error {
	if ref == "" || len(ref) > maxRefLength {
		return invalidEvent("%s must be 1-%d characters", field, maxRefLength)
	}
	for i := 0; i < len(ref); i++ {
		if ref[i] <= ' ' || ref[i] == 0x7f {
			return invalidEvent("%s contains whitespace or control characters", field)
		}
	}
	return nil
}

func validateCommitSHA(sha, field string) error {
	if len(sha) != 40 && len(sha) != 64 {
		return invalidEvent("%s must be a 40 or 64 character hex commit SHA", field)
	}
	for i := 0; i < len(sha); i++ {
		c := sha[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			continue
		}
		return invalidEvent("%s must be a lowercase hex commit SHA", field)
	}
	return nil
}
