package azuredevops

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const (
	maxEventKeyLength = 128
	maxRefLength      = 255
	maxRepoNameLength = 200
	maxTitleLength    = 512
	maxRepoIDLength   = 64
)

var commitSHARe = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

var eventActionMap = map[string]string{
	"git.pullrequest.created": "opened",
	"git.pullrequest.updated": "synchronize",
	"git.pullrequest.merged":  "closed",
}

var statusMap = map[string]string{
	"active":    "open",
	"completed": "closed",
	"abandoned": "closed",
}

// ParsePullRequestEvent parses and validates an Azure DevOps Repositories
// pull request service hook payload. The eventType is read from the body and
// must match the delivery event. Base and head SHAs come from
// lastMergeTargetCommit and lastMergeSourceCommit commitId fields.
// See https://learn.microsoft.com/azure/devops/service-hooks/events
func ParsePullRequestEvent(body []byte, eventType string) (*forge.PullRequestEvent, error) {
	var raw struct {
		EventType string `json:"eventType"`
		Resource  *struct {
			Repository *struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Project *struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"project"`
			} `json:"repository"`
			PullRequestID int    `json:"pullRequestId"`
			Title         string `json:"title"`
			Description   string `json:"description"`
			Status        string `json:"status"`
			IsDraft       bool   `json:"isDraft"`
			CreatedBy     *struct {
				DisplayName string `json:"displayName"`
				UniqueName  string `json:"uniqueName"`
			} `json:"createdBy"`
			SourceRefName         string `json:"sourceRefName"`
			TargetRefName         string `json:"targetRefName"`
			LastMergeSourceCommit *struct {
				CommitID string `json:"commitId"`
			} `json:"lastMergeSourceCommit"`
			LastMergeTargetCommit *struct {
				CommitID string `json:"commitId"`
			} `json:"lastMergeTargetCommit"`
		} `json:"resource"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, forge.ErrInvalidEventPayload
	}
	if eventType == "" {
		eventType = strings.TrimSpace(raw.EventType)
	}
	if eventType == "" || len(eventType) > maxEventKeyLength {
		return nil, forge.ErrInvalidEventPayload
	}
	if raw.EventType != "" && strings.TrimSpace(raw.EventType) != eventType {
		return nil, forge.ErrInvalidEventPayload
	}
	mappedAction, ok := eventActionMap[eventType]
	if !ok {
		mappedAction = eventType
	}
	res := raw.Resource
	if res == nil || res.Repository == nil {
		return nil, forge.ErrInvalidEventPayload
	}
	if res.PullRequestID <= 0 {
		return nil, forge.ErrInvalidEventPayload
	}
	repoID := strings.TrimSpace(res.Repository.ID)
	if repoID == "" || len(repoID) > maxRepoIDLength {
		return nil, forge.ErrInvalidEventPayload
	}
	repoName := strings.TrimSpace(res.Repository.Name)
	if repoName == "" || len(repoName) > maxRepoNameLength {
		return nil, forge.ErrInvalidEventPayload
	}
	projectName := ""
	if res.Repository.Project != nil {
		projectName = strings.TrimSpace(res.Repository.Project.Name)
		if projectName == "" {
			projectName = strings.TrimSpace(res.Repository.Project.ID)
		}
	}
	if projectName == "" || len(projectName) > maxRepoNameLength {
		return nil, forge.ErrInvalidEventPayload
	}
	state, ok := statusMap[strings.ToLower(strings.TrimSpace(res.Status))]
	if !ok {
		return nil, forge.ErrInvalidEventPayload
	}
	if mappedAction == "closed" && state != "closed" {
		// A merged event whose payload still says active is inconsistent.
		return nil, forge.ErrInvalidEventPayload
	}
	if mappedAction == "synchronize" && state != "open" {
		mappedAction = "closed"
	}
	sourceRef := strings.TrimSpace(res.SourceRefName)
	targetRef := strings.TrimSpace(res.TargetRefName)
	if sourceRef == "" || len(sourceRef) > maxRefLength || targetRef == "" || len(targetRef) > maxRefLength {
		return nil, forge.ErrInvalidEventPayload
	}
	sourceRef = strings.TrimPrefix(sourceRef, "refs/heads/")
	targetRef = strings.TrimPrefix(targetRef, "refs/heads/")
	if sourceRef == "" || targetRef == "" {
		return nil, forge.ErrInvalidEventPayload
	}
	if res.LastMergeSourceCommit == nil || res.LastMergeTargetCommit == nil {
		return nil, forge.ErrInvalidEventPayload
	}
	headSHA := strings.ToLower(strings.TrimSpace(res.LastMergeSourceCommit.CommitID))
	baseSHA := strings.ToLower(strings.TrimSpace(res.LastMergeTargetCommit.CommitID))
	if !commitSHARe.MatchString(headSHA) || !commitSHARe.MatchString(baseSHA) {
		return nil, forge.ErrInvalidEventPayload
	}
	title := strings.TrimSpace(res.Title)
	if len(title) > maxTitleLength {
		title = title[:maxTitleLength]
	}
	author := ""
	if res.CreatedBy != nil {
		author = firstNonEmpty(res.CreatedBy.DisplayName, res.CreatedBy.UniqueName)
	}
	installationID := InstallationIDFromRepositoryID(repoID)
	fullName := projectName + "/" + repoName
	return &forge.PullRequestEvent{
		Action:         mappedAction,
		InstallationID: installationID,
		Repository:     forge.Repository{ID: installationID, FullName: fullName},
		PullRequest: forge.PullRequest{
			Number:  res.PullRequestID,
			Title:   title,
			Author:  author,
			State:   state,
			Draft:   res.IsDraft,
			Merged:  mappedAction == "closed" && strings.Contains(eventType, "merged"),
			BaseRef: targetRef,
			BaseSHA: baseSHA,
			HeadRef: sourceRef,
			HeadSHA: headSHA,
		},
	}, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
