package gitlab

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
	maxSHAIndexLength = 128
)

// gitLab action names mapped to the shared forge lifecycle names so the
// default planning in forge.PlanPullRequest applies unchanged.
var actionMap = map[string]string{
	"open":   "opened",
	"reopen": "reopened",
	"update": "synchronize",
	"ready":  "ready_for_review",
	"close":  "closed",
	"merge":  "closed",
	"draft":  "converted_to_draft",
}

// gitLab state names mapped to the shared open/closed model.
var stateMap = map[string]string{
	"opened": "open",
	"closed": "closed",
	"merged": "closed",
	"locked": "closed",
}

// ParseMergeRequestEvent parses and validates a GitLab merge request webhook
// delivery body. Unknown fields are ignored because GitLab payloads carry much
// more state than DiffOtter uses; the event is only a trigger to fetch current
// state. The webhook carries the head SHA (last_commit.id) but not the base
// SHA; the base is resolved from the API diff_refs during fetch, so
// PullRequest.BaseSHA is left empty and the worker only compares the head.
func ParseMergeRequestEvent(body []byte) (*forge.PullRequestEvent, error) {
	var raw struct {
		ObjectKind string `json:"object_kind"`
		Project    *struct {
			ID                int64  `json:"id"`
			PathWithNamespace string `json:"path_with_namespace"`
			WebURL            string `json:"web_url"`
		} `json:"project"`
		ObjectAttributes *struct {
			IID            int    `json:"iid"`
			Title          string `json:"title"`
			State          string `json:"state"`
			Draft          bool   `json:"draft"`
			WorkInProgress bool   `json:"work_in_progress"`
			Action         string `json:"action"`
			URL            string `json:"url"`
			SourceBranch   string `json:"source_branch"`
			TargetBranch   string `json:"target_branch"`
			LastCommit     *struct {
				ID string `json:"id"`
			} `json:"last_commit"`
			Author *struct {
				Username string `json:"username"`
			} `json:"author"`
		} `json:"object_attributes"`
		User *struct {
			Username string `json:"username"`
		} `json:"user"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, invalidEvent("payload is not valid JSON")
	}
	if raw.ObjectKind != "merge_request" {
		return nil, invalidEvent("object_kind must be merge_request, got %q", raw.ObjectKind)
	}
	if raw.Project == nil || raw.Project.ID <= 0 {
		return nil, invalidEvent("project.id is required")
	}
	fullName := strings.TrimSpace(raw.Project.PathWithNamespace)
	if err := validateFullName(fullName, "project.path_with_namespace"); err != nil {
		return nil, err
	}
	if raw.ObjectAttributes == nil {
		return nil, invalidEvent("object_attributes is required")
	}
	attrs := raw.ObjectAttributes
	if attrs.IID <= 0 {
		return nil, invalidEvent("object_attributes.iid must be positive")
	}
	action := strings.TrimSpace(attrs.Action)
	if action == "" || len(action) > maxActionLength {
		return nil, invalidEvent("object_attributes.action must be 1-%d characters", maxActionLength)
	}
	mappedAction, ok := actionMap[action]
	if !ok {
		// Unknown actions are preserved as-is; the planner ignores them.
		mappedAction = action
	}
	state := strings.TrimSpace(attrs.State)
	mappedState, ok := stateMap[state]
	if !ok {
		return nil, invalidEvent("object_attributes.state %q is not recognized", state)
	}
	if err := validateRef(attrs.SourceBranch, "object_attributes.source_branch"); err != nil {
		return nil, err
	}
	if err := validateRef(attrs.TargetBranch, "object_attributes.target_branch"); err != nil {
		return nil, err
	}
	headSHA := ""
	if attrs.LastCommit != nil {
		headSHA = strings.TrimSpace(attrs.LastCommit.ID)
	}
	if headSHA != "" {
		if err := validateCommitSHA(headSHA, "object_attributes.last_commit.id"); err != nil {
			return nil, err
		}
	}
	title := strings.TrimSpace(attrs.Title)
	if len(title) > maxTitleLength {
		title = title[:maxTitleLength]
	}
	author := ""
	if attrs.Author != nil {
		author = strings.TrimSpace(attrs.Author.Username)
	} else if raw.User != nil {
		author = strings.TrimSpace(raw.User.Username)
	}
	draft := attrs.Draft || attrs.WorkInProgress
	return &forge.PullRequestEvent{
		Action:         mappedAction,
		InstallationID: raw.Project.ID,
		Repository: forge.Repository{
			ID:       raw.Project.ID,
			FullName: fullName,
		},
		PullRequest: forge.PullRequest{
			Number:  attrs.IID,
			Title:   title,
			Author:  author,
			HTMLURL: strings.TrimSpace(attrs.URL),
			State:   mappedState,
			Draft:   draft,
			Merged:  state == "merged",
			BaseRef: attrs.TargetBranch,
			BaseSHA: "",
			HeadRef: attrs.SourceBranch,
			HeadSHA: headSHA,
		},
	}, nil
}

func invalidEvent(format string, args ...any) error {
	return fmt.Errorf("%w: %s", forge.ErrInvalidEventPayload, fmt.Sprintf(format, args...))
}

func validateFullName(name, field string) error {
	if name == "" || len(name) > maxRepoNameLength {
		return invalidEvent("%s must be 1-%d characters", field, maxRepoNameLength)
	}
	parts := strings.Split(name, "/")
	if len(parts) < 2 {
		return invalidEvent("%s %q is not owner/name", field, name)
	}
	for _, part := range parts {
		if !validRepoPart(part) {
			return invalidEvent("%s %q has an invalid path segment", field, name)
		}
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
