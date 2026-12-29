package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

const DefaultSentryURL = "https://sentry.io"

// SentryConfig configures the opt-in read-only Sentry REST connector.
type SentryConfig struct {
	Enabled          bool
	BaseURL          string
	Org              string
	Project          string
	AuthToken        string
	AllowPrivateHTTP bool
}

// FetchSentryErrors queries unresolved Sentry issues read-only and notes any
// matches against changedFiles. Zero network calls occur when Enabled is false.
func FetchSentryErrors(ctx context.Context, cfg SentryConfig, changedFiles []string, client *http.Client) ([]ErrorContext, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = DefaultSentryURL
	}
	parsed, err := ValidateBaseURL(base, cfg.AllowPrivateHTTP)
	if err != nil {
		return nil, err
	}
	org := strings.TrimSpace(cfg.Org)
	project := strings.TrimSpace(cfg.Project)
	if org == "" || project == "" {
		return nil, errors.New("sentry org and project are required when enabled")
	}
	if strings.TrimSpace(cfg.AuthToken) == "" {
		return nil, errors.New("sentry auth token is required when enabled")
	}
	u := *parsed
	u.Path = strings.TrimSuffix(u.Path, "/") + "/api/0/projects/" + url.PathEscape(org) + "/" + url.PathEscape(project) + "/issues/"
	q := u.Query()
	q.Set("query", "is:unresolved")
	q.Set("limit", "10")
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("sentry request could not be built")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.AuthToken)
	body, err := doBoundedRequest(ctx, client, req, "sentry", parsed.Hostname(), cfg.AuthToken)
	if err != nil {
		return nil, err
	}
	var items []struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		Culprit   string `json:"culprit"`
		Level     string `json:"level"`
		Count     any    `json:"count"`
		Permalink string `json:"permalink"`
		LastSeen  string `json:"lastSeen"`
	}
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, errors.New("sentry response is not valid JSON")
	}
	out := make([]ErrorContext, 0, len(items))
	for _, item := range items {
		ec := ErrorContext{
			Provider: "sentry",
			ID:       item.ID,
			Title:    clipText(item.Title, 240),
			Culprit:  clipText(item.Culprit, 200),
			Level:    item.Level,
			Count:    parseFlexInt(item.Count),
			URL:      item.Permalink,
		}
		if t, err := time.Parse(time.RFC3339, item.LastSeen); err == nil {
			ec.LastSeen = t.UTC()
		}
		haystack := strings.ToLower(item.Title + " " + item.Culprit)
		for _, cf := range changedFiles {
			baseName := strings.ToLower(path.Base(cf))
			fullLower := strings.ToLower(cf)
			if (fullLower != "" && strings.Contains(haystack, fullLower)) || (len(baseName) >= 5 && strings.Contains(haystack, baseName)) {
				ec.MatchedOn = append(ec.MatchedOn, cf)
			}
		}
		out = append(out, ec)
	}
	return out, nil
}

func parseFlexInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	default:
		return 0
	}
}
