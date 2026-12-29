package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
)

const DefaultLinearEndpoint = "https://api.linear.app/graphql"

// LinearConfig configures the opt-in read-only Linear GraphQL connector.
type LinearConfig struct {
	Enabled          bool
	Endpoint         string
	APIKey           string
	TeamKey          string
	AllowPrivateHTTP bool
}

// FetchLinearIssues fetches linked Linear issues via a read-only GraphQL query.
// It performs zero network calls when Enabled is false.
func FetchLinearIssues(ctx context.Context, cfg LinearConfig, prText string, client *http.Client) ([]IssueContext, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		endpoint = DefaultLinearEndpoint
	}
	parsed, err := ValidateBaseURL(endpoint, cfg.AllowPrivateHTTP)
	if err != nil {
		return nil, err
	}
	keys := extractProjectIssueKeys(prText, cfg.TeamKey, 5)
	if len(keys) == 0 {
		return nil, nil
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("linear api key is required when enabled")
	}
	out := make([]IssueContext, 0, len(keys))
	var firstErr error
	const query = `query IssueContext($id: String!) { issue(id: $id) { identifier title description url state { name } labels { nodes { name } } } }`
	for _, key := range keys {
		payload, _ := json.Marshal(map[string]any{
			"query":     query,
			"variables": map[string]string{"id": key},
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, parsed.String(), bytes.NewReader(payload))
		if err != nil {
			return nil, errors.New("linear request could not be built")
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", cfg.APIKey)
		body, err := doBoundedRequest(ctx, client, req, "linear", parsed.Hostname(), cfg.APIKey)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		var resp struct {
			Data struct {
				Issue *struct {
					Identifier  string `json:"identifier"`
					Title       string `json:"title"`
					Description string `json:"description"`
					URL         string `json:"url"`
					State       *struct {
						Name string `json:"name"`
					} `json:"state"`
					Labels *struct {
						Nodes []struct {
							Name string `json:"name"`
						} `json:"nodes"`
					} `json:"labels"`
				} `json:"issue"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			if firstErr == nil {
				firstErr = errors.New("linear response is not valid JSON")
			}
			continue
		}
		iss := resp.Data.Issue
		if iss == nil {
			continue
		}
		state := ""
		if iss.State != nil {
			state = iss.State.Name
		}
		var labels []string
		if iss.Labels != nil {
			for _, n := range iss.Labels.Nodes {
				if n.Name != "" {
					labels = append(labels, n.Name)
				}
			}
		}
		idKey := iss.Identifier
		if idKey == "" {
			idKey = key
		}
		out = append(out, IssueContext{
			Provider:    "linear",
			Key:         idKey,
			Title:       clipText(iss.Title, 240),
			State:       state,
			URL:         iss.URL,
			Labels:      labels,
			Description: clipText(iss.Description, 4000),
			Criteria:    ExtractAcceptanceCriteria(iss.Title, iss.Description),
		})
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

func extractProjectIssueKeys(text, prefix string, maxKeys int) []string {
	p := strings.ToUpper(strings.TrimSpace(prefix))
	if p == "" {
		return nil
	}
	re, err := regexp.Compile(`\b` + regexp.QuoteMeta(p) + `-[0-9]{1,8}\b`)
	if err != nil {
		return nil
	}
	matches := re.FindAllString(strings.ToUpper(text), -1)
	seen := map[string]bool{}
	var out []string
	for _, m := range matches {
		if seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
		if maxKeys > 0 && len(out) >= maxKeys {
			break
		}
	}
	return out
}
