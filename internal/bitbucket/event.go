package bitbucket

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const (
	maxEventKeyLength = 128
	maxRefLength      = 255
	maxRepoNameLength = 200
	maxTitleLength    = 512
	maxUUIDLength     = 64
)

// Bitbucket Cloud X-Event-Key values mapped to the shared forge lifecycle
// action names so the default planning in forge.PlanPullRequest applies
// unchanged. Bitbucket Cloud has no draft pull request concept; Draft is
// always false.
// See https://support.atlassian.com/bitbucket-cloud/docs/event-payloads/
var eventKeyActionMap = map[string]string{
	"pullrequest:created":   "opened",
	"pullrequest:updated":   "synchronize",
	"pullrequest:fulfilled": "closed",
	"pullrequest:rejected":  "closed",
}

// Bitbucket Cloud pull request states mapped to the shared open/closed model.
var stateMap = map[string]string{
	"OPEN":       "open",
	"MERGED":     "closed",
	"DECLINED":   "closed",
	"SUPERSEDED": "closed",
}

// installationIDFromUUID derives a deterministic positive int64 from a
// Bitbucket Cloud repository UUID (for example "{2e4c5f...}"). Bitbucket
// Cloud has no numeric repository ID and no installation concept; the
// repository UUID is the stable identity, so the first 8 bytes of its
// SHA-256 digest (sign bit cleared) serve as the installation and repository
// identity, matching the GitLab/Forgejo auto-registration pattern.
func installationIDFromUUID(uuid string) int64 {
	sum := sha256.Sum256([]byte(strings.TrimSpace(uuid)))
	n := binary.BigEndian.Uint64(sum[:8])
	n &= 0x7FFFFFFFFFFFFFFF // clear sign bit to keep the value positive
	if n == 0 {
		n = 1
	}
	return int64(n)
}

// ParsePullRequestEvent parses and validates a Bitbucket Cloud pull request
// webhook delivery body. The X-Event-Key header value (for example
// "pullrequest:created") is passed as eventKey and mapped to the shared
// lifecycle action. Unknown fields are ignored because Bitbucket payloads
// carry much more state than DiffOtter uses; the event is only a trigger to
// fetch current state.
// See https://support.atlassian.com/bitbucket-cloud/docs/event-payloads/
func ParsePullRequestEvent(body []byte, eventKey string) (*forge.PullRequestEvent, error) {
	var raw struct {
		Repository *struct {
			UUID     string `json:"uuid"`
			FullName string `json:"full_name"`
		} `json:"repository"`
		PullRequest *struct {
			ID          int    `json:"id"`
			Title       string `json:"title"`
			Description string `json:"description"`
			State       string `json:"state"`
			Author      *struct {
				DisplayName string `json:"display_name"`
				Username    string `json:"username"`
				Nickname    string `json:"nickname"`
			} `json:"author"`
			Source *struct {
				Branch *struct {
					Name string `json:"name"`
				} `json:"branch"`
				Commit *struct {
					Hash string `json:"hash"`
				} `json:"commit"`
			} `json:"source"`
			Destination *struct {
				Branch *struct {
					Name string `json:"name"`
				} `json:"branch"`
				Commit *struct {
					Hash string `json:"hash"`
				} `json:"commit"`
			} `json:"destination"`
			Links *struct {
				HTML *struct {
					Href string `json:"href"`
				} `json:"html"`
			} `json:"links"`
		} `json:"pullrequest"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, invalidEvent("payload is not valid JSON")
	}
	if eventKey == "" || len(eventKey) > maxEventKeyLength {
		return nil, invalidEvent("event key must be 1-%d characters", maxEventKeyLength)
	}
	mappedAction, ok := eventKeyActionMap[eventKey]
	if !ok {
		// Unknown event keys are preserved as-is; the planner ignores them.
		mappedAction = eventKey
	}
	if raw.Repository == nil {
		return nil, invalidEvent("repository is required")
	}
	repoUUID := strings.TrimSpace(raw.Repository.UUID)
	if repoUUID == "" || len(repoUUID) > maxUUIDLength {
		return nil, invalidEvent("repository.uuid must be 1-%d characters", maxUUIDLength)
	}
	fullName := strings.TrimSpace(raw.Repository.FullName)
	if err := validateFullName(fullName, "repository.full_name"); err != nil {
		return nil, err
	}
	if raw.PullRequest == nil {
		return nil, invalidEvent("pullrequest is required")
	}
	pr := raw.PullRequest
	if pr.ID <= 0 {
		return nil, invalidEvent("pullrequest.id must be positive")
	}
	state := strings.ToUpper(strings.TrimSpace(pr.State))
	mappedState, ok := stateMap[state]
	if !ok {
		return nil, invalidEvent("pullrequest.state %q is not recognized", pr.State)
	}
	if pr.Source == nil || pr.Source.Branch == nil || pr.Source.Commit == nil {
		return nil, invalidEvent("pullrequest.source branch and commit are required")
	}
	if pr.Destination == nil || pr.Destination.Branch == nil || pr.Destination.Commit == nil {
		return nil, invalidEvent("pullrequest.destination branch and commit are required")
	}
	if err := validateRef(pr.Source.Branch.Name, "pullrequest.source.branch.name"); err != nil {
		return nil, err
	}
	if err := validateRef(pr.Destination.Branch.Name, "pullrequest.destination.branch.name"); err != nil {
		return nil, err
	}
	headSHA := strings.TrimSpace(pr.Source.Commit.Hash)
	if err := validateCommitSHA(headSHA, "pullrequest.source.commit.hash"); err != nil {
		return nil, err
	}
	baseSHA := strings.TrimSpace(pr.Destination.Commit.Hash)
	if err := validateCommitSHA(baseSHA, "pullrequest.destination.commit.hash"); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(pr.Title)
	if len(title) > maxTitleLength {
		title = title[:maxTitleLength]
	}
	author := ""
	if pr.Author != nil {
		author = firstNonEmpty(pr.Author.Username, pr.Author.Nickname, pr.Author.DisplayName)
	}
	htmlURL := ""
	if pr.Links != nil && pr.Links.HTML != nil {
		htmlURL = strings.TrimSpace(pr.Links.HTML.Href)
	}
	installationID := installationIDFromUUID(repoUUID)
	return &forge.PullRequestEvent{
		Action:         mappedAction,
		InstallationID: installationID,
		Repository: forge.Repository{
			ID:       installationID,
			FullName: fullName,
		},
		PullRequest: forge.PullRequest{
			Number:  pr.ID,
			Title:   title,
			Author:  author,
			HTMLURL: htmlURL,
			State:   mappedState,
			Draft:   false, // Bitbucket Cloud has no draft pull request concept
			Merged:  state == "MERGED",
			BaseRef: pr.Destination.Branch.Name,
			BaseSHA: baseSHA,
			HeadRef: pr.Source.Branch.Name,
			HeadSHA: headSHA,
		},
	}, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func invalidEvent(format string, args ...any) error {
	return fmt.Errorf("%w: %s", forge.ErrInvalidEventPayload, fmt.Sprintf(format, args...))
}

func validateFullName(name, field string) error {
	if name == "" || len(name) > maxRepoNameLength {
		return invalidEvent("%s must be 1-%d characters", field, maxRepoNameLength)
	}
	owner, repoName, ok := strings.Cut(name, "/")
	if !ok || strings.Contains(repoName, "/") || !validRepoPart(owner) || !validRepoPart(repoName) {
		return invalidEvent("%s %q is not workspace/repo_slug", field, name)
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
