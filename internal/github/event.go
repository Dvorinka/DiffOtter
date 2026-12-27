package github

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const (
	maxActionLength     = 64
	maxRefLength        = 255
	maxRepoNameLength   = 200
	maxRepositoryLength = 5000

	// maxCommandBodyBytes caps the comment body scanned for commands. GitHub
	// itself caps comment bodies at 65536 characters; a larger body is
	// treated as carrying no command rather than scanned without bound.
	maxCommandBodyBytes = 65536
	// maxFindingIDLength bounds a finding ID argument.
	maxFindingIDLength = 64
)

// findingIDPattern is the strictly bounded shape of a finding ID argument:
// lowercase alphanumerics, underscore and dash only, starting with an
// alphanumeric. It excludes whitespace, control characters, URL and path
// separators, Markdown metacharacters and HTML, so an argument can never
// smuggle prompt text, shell syntax or markup into a reply.
var findingIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ParseDiffOtterCommand scans a PR comment body for the first recognized
// /diffotter or @diffotter command starting a plain-text line. Lines inside
// fenced code blocks (``` or ~~~) are never commands. Matching is
// case-insensitive and only exact tokens are recognized:
//
//   - review, rerun: no argument; any trailing text is ignored (unchanged
//     legacy behavior).
//   - summarize, help: no argument; trailing garbage makes the line
//     unrecognized.
//   - explain, why: exactly one bounded finding ID argument; a missing,
//     malformed or extra argument makes the line unrecognized.
//
// It returns the command name and its validated argument. Comment text is
// never executed or interpolated anywhere; the argument is only ever compared
// against stored finding IDs.
func ParseDiffOtterCommand(body string) (name, arg string) {
	if len(body) > maxCommandBodyBytes {
		return "", ""
	}
	inFence := false
	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.ToLower(strings.TrimSpace(rawLine))
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		for _, prefix := range []string{"/diffotter ", "@diffotter "} {
			if !strings.HasPrefix(line, prefix) {
				continue
			}
			rest := strings.TrimSpace(strings.TrimPrefix(line, prefix))
			token, remainder, _ := strings.Cut(rest, " ")
			switch token {
			case forge.CommandReview, forge.CommandRerun:
				return token, ""
			case forge.CommandSummarize, forge.CommandHelp:
				if strings.TrimSpace(remainder) == "" {
					return token, ""
				}
			case forge.CommandExplain, forge.CommandWhy:
				candidate := strings.TrimSpace(remainder)
				if candidate == "" || strings.Contains(candidate, " ") || strings.Contains(candidate, "\t") {
					continue
				}
				if len(candidate) > maxFindingIDLength || !findingIDPattern.MatchString(candidate) {
					continue
				}
				return token, candidate
			}
		}
	}
	return "", ""
}

// ParseIssueCommentEvent parses and validates an issue_comment delivery body.
func ParseIssueCommentEvent(body []byte) (*IssueCommentEvent, error) {
	var raw struct {
		Action       string `json:"action"`
		Installation *struct {
			ID int64 `json:"id"`
		} `json:"installation"`
		Repository *Repository `json:"repository"`
		Issue      *struct {
			Number      int    `json:"number"`
			State       string `json:"state"`
			PullRequest *struct {
				URL string `json:"url"`
			} `json:"pull_request"`
		} `json:"issue"`
		Comment *struct {
			ID                int64  `json:"id"`
			Body              string `json:"body"`
			AuthorAssociation string `json:"author_association"`
		} `json:"comment"`
		Sender *struct {
			Login string `json:"login"`
			Type  string `json:"type"`
		} `json:"sender"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, invalidEvent("payload is not valid JSON")
	}
	if err := validateAction(raw.Action); err != nil {
		return nil, err
	}
	if raw.Installation == nil || raw.Installation.ID <= 0 {
		return nil, invalidEvent("installation.id is required")
	}
	if raw.Repository == nil {
		return nil, invalidEvent("repository is required")
	}
	if err := validateRepository(*raw.Repository, "repository"); err != nil {
		return nil, err
	}
	if raw.Issue == nil || raw.Issue.Number <= 0 {
		return nil, invalidEvent("issue.number must be positive")
	}
	if raw.Comment == nil {
		return nil, invalidEvent("comment is required")
	}
	senderLogin := ""
	senderType := ""
	if raw.Sender != nil {
		senderLogin = strings.TrimSpace(raw.Sender.Login)
		senderType = strings.TrimSpace(raw.Sender.Type)
	}
	command, commandArg := ParseDiffOtterCommand(raw.Comment.Body)
	return &IssueCommentEvent{
		Action:            raw.Action,
		InstallationID:    raw.Installation.ID,
		Repository:        *raw.Repository,
		IssueNumber:       raw.Issue.Number,
		IssueState:        raw.Issue.State,
		IsPullRequest:     raw.Issue.PullRequest != nil,
		CommentID:         raw.Comment.ID,
		CommentBody:       raw.Comment.Body,
		AuthorAssociation: strings.ToUpper(strings.TrimSpace(raw.Comment.AuthorAssociation)),
		SenderLogin:       senderLogin,
		SenderType:        senderType,
		Command:           command,
		CommandArg:        commandArg,
	}, nil
}

// ParsePullRequestEvent parses and validates a pull_request delivery body.
// Unknown fields are ignored because GitHub payloads carry much more state
// than DiffOtter uses; the event is only a trigger to fetch current state.
func ParsePullRequestEvent(body []byte) (*PullRequestEvent, error) {
	var raw struct {
		Action       string `json:"action"`
		Installation *struct {
			ID int64 `json:"id"`
		} `json:"installation"`
		Repository  *Repository `json:"repository"`
		PullRequest *struct {
			Number  int    `json:"number"`
			Title   string `json:"title"`
			HTMLURL string `json:"html_url"`
			User    *struct {
				Login string `json:"login"`
			} `json:"user"`
			State  string `json:"state"`
			Draft  bool   `json:"draft"`
			Merged bool   `json:"merged"`
			Base   *struct {
				Ref string `json:"ref"`
				SHA string `json:"sha"`
			} `json:"base"`
			Head *struct {
				Ref string `json:"ref"`
				SHA string `json:"sha"`
			} `json:"head"`
		} `json:"pull_request"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, invalidEvent("payload is not valid JSON")
	}
	if err := validateAction(raw.Action); err != nil {
		return nil, err
	}
	if raw.Installation == nil || raw.Installation.ID <= 0 {
		return nil, invalidEvent("installation.id is required")
	}
	if raw.Repository == nil {
		return nil, invalidEvent("repository is required")
	}
	if err := validateRepository(*raw.Repository, "repository"); err != nil {
		return nil, err
	}
	if raw.PullRequest == nil {
		return nil, invalidEvent("pull_request is required")
	}
	if raw.PullRequest.Number <= 0 {
		return nil, invalidEvent("pull_request.number must be positive")
	}
	if raw.PullRequest.State != "open" && raw.PullRequest.State != "closed" {
		return nil, invalidEvent("pull_request.state must be open or closed")
	}
	if raw.PullRequest.Base == nil || raw.PullRequest.Head == nil {
		return nil, invalidEvent("pull_request base and head are required")
	}
	if err := validateRef(raw.PullRequest.Base.Ref, "pull_request.base.ref"); err != nil {
		return nil, err
	}
	if err := validateRef(raw.PullRequest.Head.Ref, "pull_request.head.ref"); err != nil {
		return nil, err
	}
	if err := validateCommitSHA(raw.PullRequest.Base.SHA, "pull_request.base.sha"); err != nil {
		return nil, err
	}
	if err := validateCommitSHA(raw.PullRequest.Head.SHA, "pull_request.head.sha"); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(raw.PullRequest.Title)
	if len(title) > 512 {
		title = title[:512]
	}
	author := ""
	if raw.PullRequest.User != nil {
		author = strings.TrimSpace(raw.PullRequest.User.Login)
	}
	return &PullRequestEvent{
		Action:         raw.Action,
		InstallationID: raw.Installation.ID,
		Repository:     *raw.Repository,
		PullRequest: PullRequest{
			Number:  raw.PullRequest.Number,
			Title:   title,
			Author:  author,
			HTMLURL: strings.TrimSpace(raw.PullRequest.HTMLURL),
			State:   raw.PullRequest.State,
			Draft:   raw.PullRequest.Draft,
			Merged:  raw.PullRequest.Merged,
			BaseRef: raw.PullRequest.Base.Ref,
			BaseSHA: raw.PullRequest.Base.SHA,
			HeadRef: raw.PullRequest.Head.Ref,
			HeadSHA: raw.PullRequest.Head.SHA,
		},
	}, nil
}

// ParseInstallationEvent parses and validates an installation delivery body.
func ParseInstallationEvent(body []byte) (*InstallationEvent, error) {
	var raw struct {
		Action       string `json:"action"`
		Installation *struct {
			ID      int64 `json:"id"`
			Account *struct {
				Login string `json:"login"`
				Type  string `json:"type"`
			} `json:"account"`
			Permissions         map[string]string `json:"permissions"`
			RepositorySelection string            `json:"repository_selection"`
		} `json:"installation"`
		RepositorySelection string            `json:"repository_selection"`
		Permissions         map[string]string `json:"permissions"`
		Repositories        []Repository      `json:"repositories"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, invalidEvent("payload is not valid JSON")
	}
	if err := validateAction(raw.Action); err != nil {
		return nil, err
	}
	if raw.Installation == nil || raw.Installation.ID <= 0 {
		return nil, invalidEvent("installation.id is required")
	}
	switch raw.RepositorySelection {
	case "", "all", "selected":
	default:
		return nil, invalidEvent("repository_selection must be all or selected")
	}
	if len(raw.Repositories) > maxRepositoryLength {
		return nil, invalidEvent("repositories exceeds %d entries", maxRepositoryLength)
	}
	seen := make(map[int64]struct{}, len(raw.Repositories))
	for i, repo := range raw.Repositories {
		if err := validateRepository(repo, fmt.Sprintf("repositories[%d]", i)); err != nil {
			return nil, err
		}
		if _, exists := seen[repo.ID]; exists {
			return nil, invalidEvent("repositories[%d].id %d is duplicated", i, repo.ID)
		}
		seen[repo.ID] = struct{}{}
	}
	selection := raw.RepositorySelection
	if selection == "" {
		selection = raw.Installation.RepositorySelection
	}
	permissions := raw.Permissions
	if permissions == nil {
		permissions = raw.Installation.Permissions
	}
	accountLogin := ""
	accountType := ""
	if raw.Installation.Account != nil {
		accountLogin = raw.Installation.Account.Login
		accountType = raw.Installation.Account.Type
	}
	return &InstallationEvent{
		Action:              raw.Action,
		InstallationID:      raw.Installation.ID,
		AccountLogin:        accountLogin,
		AccountType:         accountType,
		RepositorySelection: selection,
		Permissions:         permissions,
		Repositories:        raw.Repositories,
	}, nil
}

// ParseInstallationRepositoriesEvent parses and validates an
// installation_repositories delivery body.
func ParseInstallationRepositoriesEvent(body []byte) (*InstallationRepositoriesEvent, error) {
	var raw struct {
		Action       string `json:"action"`
		Installation *struct {
			ID int64 `json:"id"`
		} `json:"installation"`
		RepositorySelection string       `json:"repository_selection"`
		RepositoriesAdded   []Repository `json:"repositories_added"`
		RepositoriesRemoved []Repository `json:"repositories_removed"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, invalidEvent("payload is not valid JSON")
	}
	if err := validateAction(raw.Action); err != nil {
		return nil, err
	}
	if raw.Installation == nil || raw.Installation.ID <= 0 {
		return nil, invalidEvent("installation.id is required")
	}
	switch raw.RepositorySelection {
	case "", "all", "selected":
	default:
		return nil, invalidEvent("repository_selection must be all or selected")
	}
	if err := validateRepositorySlice(raw.RepositoriesAdded, "repositories_added"); err != nil {
		return nil, err
	}
	if err := validateRepositorySlice(raw.RepositoriesRemoved, "repositories_removed"); err != nil {
		return nil, err
	}
	return &InstallationRepositoriesEvent{
		Action:              raw.Action,
		InstallationID:      raw.Installation.ID,
		RepositorySelection: raw.RepositorySelection,
		RepositoriesAdded:   raw.RepositoriesAdded,
		RepositoriesRemoved: raw.RepositoriesRemoved,
	}, nil
}

// ParseRepositoryEvent parses and validates a repository delivery body.
func ParseRepositoryEvent(body []byte) (*RepositoryEvent, error) {
	var raw struct {
		Action       string `json:"action"`
		Installation *struct {
			ID int64 `json:"id"`
		} `json:"installation"`
		Repository *Repository `json:"repository"`
		Changes    *struct {
			Repository *struct {
				Name *struct {
					From string `json:"from"`
				} `json:"name"`
			} `json:"repository"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, invalidEvent("payload is not valid JSON")
	}
	if err := validateAction(raw.Action); err != nil {
		return nil, err
	}
	if raw.Installation == nil || raw.Installation.ID <= 0 {
		return nil, invalidEvent("installation.id is required")
	}
	if raw.Repository == nil {
		return nil, invalidEvent("repository is required")
	}
	if err := validateRepository(*raw.Repository, "repository"); err != nil {
		return nil, err
	}
	previousName := ""
	if raw.Changes != nil && raw.Changes.Repository != nil && raw.Changes.Repository.Name != nil {
		previousName = strings.TrimSpace(raw.Changes.Repository.Name.From)
	}
	return &RepositoryEvent{
		Action:         raw.Action,
		InstallationID: raw.Installation.ID,
		Repository:     *raw.Repository,
		PreviousName:   previousName,
	}, nil
}

func validateRepositorySlice(repos []Repository, field string) error {
	if len(repos) > maxRepositoryLength {
		return invalidEvent("%s exceeds %d entries", field, maxRepositoryLength)
	}
	seen := make(map[int64]struct{}, len(repos))
	for i, repo := range repos {
		if err := validateRepository(repo, fmt.Sprintf("%s[%d]", field, i)); err != nil {
			return err
		}
		if _, exists := seen[repo.ID]; exists {
			return invalidEvent("%s[%d].id %d is duplicated", field, i, repo.ID)
		}
		seen[repo.ID] = struct{}{}
	}
	return nil
}

func invalidEvent(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidEventPayload, fmt.Sprintf(format, args...))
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

func validateRepository(repo Repository, field string) error {
	if repo.ID <= 0 {
		return invalidEvent("%s.id must be positive", field)
	}
	name := repo.FullName
	if name == "" || len(name) > maxRepoNameLength {
		return invalidEvent("%s.full_name must be 1-%d characters", field, maxRepoNameLength)
	}
	owner, repoName, ok := strings.Cut(name, "/")
	if !ok || strings.Contains(repoName, "/") || !validRepoPart(owner) || !validRepoPart(repoName) {
		return invalidEvent("%s.full_name %q is not owner/name", field, name)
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
