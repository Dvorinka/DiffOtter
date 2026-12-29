package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// JiraConfig configures the opt-in read-only Jira REST connector.
type JiraConfig struct {
	Enabled          bool
	BaseURL          string
	ProjectKey       string
	APIToken         string
	AllowPrivateHTTP bool
}

// FetchJiraIssues fetches linked Jira issues read-only via REST v3.
// Zero network calls occur when Enabled is false.
func FetchJiraIssues(ctx context.Context, cfg JiraConfig, prText string, client *http.Client) ([]IssueContext, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	parsed, err := ValidateBaseURL(cfg.BaseURL, cfg.AllowPrivateHTTP)
	if err != nil {
		return nil, err
	}
	keys := extractProjectIssueKeys(prText, cfg.ProjectKey, 5)
	if len(keys) == 0 {
		return nil, nil
	}
	if strings.TrimSpace(cfg.APIToken) == "" {
		return nil, errors.New("jira api token is required when enabled")
	}
	out := make([]IssueContext, 0, len(keys))
	var firstErr error
	for _, key := range keys {
		u := *parsed
		u.Path = strings.TrimSuffix(u.Path, "/") + "/rest/api/3/issue/" + url.PathEscape(key)
		q := u.Query()
		q.Set("fields", "summary,description,status,labels")
		u.RawQuery = q.Encode()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, errors.New("jira request could not be built")
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer "+cfg.APIToken)
		body, err := doBoundedRequest(ctx, client, req, "jira", parsed.Hostname(), cfg.APIToken)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		var resp struct {
			Key    string `json:"key"`
			Fields struct {
				Summary     string          `json:"summary"`
				Description json.RawMessage `json:"description"`
				Status      *struct {
					Name string `json:"name"`
				} `json:"status"`
				Labels []string `json:"labels"`
			} `json:"fields"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			if firstErr == nil {
				firstErr = errors.New("jira response is not valid JSON")
			}
			continue
		}
		desc := extractJiraDescription(resp.Fields.Description)
		state := ""
		if resp.Fields.Status != nil {
			state = resp.Fields.Status.Name
		}
		issueKey := resp.Key
		if issueKey == "" {
			issueKey = key
		}
		out = append(out, IssueContext{
			Provider:    "jira",
			Key:         issueKey,
			Title:       clipText(resp.Fields.Summary, 240),
			State:       state,
			Labels:      resp.Fields.Labels,
			Description: clipText(desc, 4000),
			Criteria:    ExtractAcceptanceCriteria(resp.Fields.Summary, desc),
		})
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// extractJiraDescription accepts either a plain JSON string or Atlassian Document Format (ADF).
func extractJiraDescription(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	if strings.HasPrefix(trimmed, `"`) {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return s
		}
		return ""
	}
	var node any
	if err := json.Unmarshal(raw, &node); err != nil {
		return ""
	}
	var parts []string
	collectADFText(node, &parts, 0)
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func collectADFText(node any, out *[]string, depth int) {
	if depth > 16 || len(*out) > 200 {
		return
	}
	switch v := node.(type) {
	case map[string]any:
		if txt, ok := v["text"].(string); ok && strings.TrimSpace(txt) != "" {
			*out = append(*out, txt)
		}
		if content, ok := v["content"].([]any); ok {
			for _, child := range content {
				collectADFText(child, out, depth+1)
			}
		}
	case []any:
		for _, child := range v {
			collectADFText(child, out, depth+1)
		}
	}
}
