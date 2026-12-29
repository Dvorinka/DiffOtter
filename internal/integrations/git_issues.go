package integrations

import (
	"context"
	"fmt"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// GitIssuesConfig controls opt-in read-only linked issue fetches via forge.Forge.
type GitIssuesConfig struct {
	Enabled        bool
	InstallationID int64
	Owner          string
	Repo           string
}

// FetchGitIssues returns nil, nil immediately when disabled or forge is nil.
func FetchGitIssues(ctx context.Context, f forge.Forge, cfg GitIssuesConfig, prText string) ([]IssueContext, error) {
	if !cfg.Enabled || f == nil {
		return nil, nil
	}
	nums := forge.ExtractLinkedIssueNumbers(prText, 5)
	if len(nums) == 0 {
		return nil, nil
	}
	out := make([]IssueContext, 0, len(nums))
	var firstErr error
	for _, n := range nums {
		iss, err := f.FetchIssue(ctx, cfg.InstallationID, cfg.Owner, cfg.Repo, n)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if iss == nil {
			continue
		}
		out = append(out, IssueContext{
			Provider:    "git_issues",
			Key:         fmt.Sprintf("#%d", iss.Number),
			Title:       clipText(iss.Title, 240),
			State:       iss.State,
			URL:         iss.HTMLURL,
			Labels:      iss.Labels,
			Description: clipText(iss.BodyExcerpt, 4000),
			Criteria:    ExtractAcceptanceCriteria(iss.Title, iss.BodyExcerpt),
		})
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}
