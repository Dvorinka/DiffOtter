package store

import (
	"sort"
	"strings"
)

// CompletionCause groups repeated failure or incomplete reasons into one
// actionable bucket for the R50-01 completion health dashboard and CLI stats.
type CompletionCause struct {
	Cause  string `json:"cause"`
	Count  int    `json:"count"`
	Action string `json:"action"`
}

// CompletionHealth summarizes how reliably runs finish across a scope/window.
type CompletionHealth struct {
	Total           int               `json:"total"`
	Completed       int               `json:"completed"`
	CompletedClean  int               `json:"completedClean"`
	NeedsAttention  int               `json:"needsAttention"`
	Partial         int               `json:"partial"`
	Incomplete      int               `json:"incomplete"`
	Failed          int               `json:"failed"`
	Pending         int               `json:"pending"`
	Superseded      int               `json:"superseded"`
	CompletionRate  float64           `json:"completionRate"`
	TopCauses       []CompletionCause `json:"topCauses"`
	HealthyTargetOK bool              `json:"healthyTargetOk"`
}

// CompletionRunFact is the minimal row required to compute CompletionHealth.
type CompletionRunFact struct {
	State             string
	Verdict           string
	SkippedFiles      int
	IncompleteReasons []string
}

// BuildCompletionHealth aggregates run outcomes and groups causes cleanly.
func BuildCompletionHealth(facts []CompletionRunFact) *CompletionHealth {
	h := &CompletionHealth{TopCauses: []CompletionCause{}}
	causeCounts := map[string]int{}
	for _, f := range facts {
		h.Total++
		switch f.State {
		case "completed":
			h.Completed++
			switch f.Verdict {
			case "clean":
				h.CompletedClean++
			case "needs_attention":
				h.NeedsAttention++
			}
			if f.SkippedFiles > 0 {
				h.Partial++
			}
		case "incomplete":
			h.Incomplete++
		case "failed":
			h.Failed++
		case "pending":
			h.Pending++
		case "superseded":
			h.Superseded++
		}
		if f.State == "incomplete" || f.State == "failed" {
			seen := map[string]bool{}
			for _, raw := range f.IncompleteReasons {
				c := normalizeCompletionCause(raw)
				if !seen[c] {
					seen[c] = true
					causeCounts[c]++
				}
			}
			if len(f.IncompleteReasons) == 0 {
				causeCounts["unspecified failure or incomplete run"]++
			}
		}
	}
	eligible := h.Completed + h.Incomplete + h.Failed
	if eligible > 0 {
		h.CompletionRate = float64(h.Completed) * 100 / float64(eligible)
	}
	h.HealthyTargetOK = eligible > 0 && h.CompletionRate >= 95.0
	for cause, count := range causeCounts {
		h.TopCauses = append(h.TopCauses, CompletionCause{
			Cause:  cause,
			Count:  count,
			Action: completionCauseAction(cause),
		})
	}
	sort.Slice(h.TopCauses, func(i, j int) bool {
		if h.TopCauses[i].Count != h.TopCauses[j].Count {
			return h.TopCauses[i].Count > h.TopCauses[j].Count
		}
		return h.TopCauses[i].Cause < h.TopCauses[j].Cause
	})
	if len(h.TopCauses) > 10 {
		h.TopCauses = h.TopCauses[:10]
	}
	return h
}

func normalizeCompletionCause(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(lower, "context deadline exceeded") || strings.Contains(lower, "timeout"):
		return "provider timeout"
	case strings.Contains(lower, "429") || strings.Contains(lower, "rate limit"):
		return "provider rate limit"
	case strings.Contains(lower, "recovery byte budget") || strings.Contains(lower, "recovery request budget") || strings.Contains(lower, "too_large"):
		return "patch recovery budget exceeded"
	case strings.Contains(lower, "max-patch-bytes") || strings.Contains(lower, "exceeds size cap") || strings.Contains(lower, "patch limit"):
		return "patch exceeds provider size cap"
	case strings.Contains(lower, "missing patch") || strings.Contains(lower, "patch unavailable"):
		return "patch unavailable from forge"
	case strings.Contains(lower, "budget limit"):
		return "spend budget limit reached"
	case strings.Contains(lower, "invalid json") || strings.Contains(lower, "missing findings") || strings.Contains(lower, "no choices"):
		return "malformed provider response"
	case strings.Contains(lower, "http 401") || strings.Contains(lower, "http 403"):
		return "provider authentication refused"
	case strings.Contains(lower, "http 5"):
		return "provider server error"
	case strings.Contains(lower, "snapshot marked incomplete") || strings.Contains(lower, "snapshot_incomplete"):
		return "snapshot capture incomplete"
	default:
		if len(raw) > 80 {
			return strings.TrimSpace(raw[:80])
		}
		if strings.TrimSpace(raw) == "" {
			return "unspecified"
		}
		return strings.TrimSpace(raw)
	}
}

func completionCauseAction(cause string) string {
	switch cause {
	case "provider timeout":
		return "Add a faster fallback provider or raise route timeout in Settings -> AI providers."
	case "provider rate limit":
		return "Configure an ordered fallback provider so 429s fail over automatically."
	case "patch recovery budget exceeded":
		return "Split large PRs or review generated/fixture exclusions in Settings -> What to review."
	case "patch exceeds provider size cap":
		return "Enable batching or exclude generated/minified assets from review."
	case "patch unavailable from forge":
		return "Re-check forge token permissions or retry the delivery once GitHub responds."
	case "spend budget limit reached":
		return "Raise the monthly cap or pick a free/local fallback in Settings -> Budget."
	case "malformed provider response":
		return "Switch to a stricter JSON-capable model or add a fallback route."
	case "provider authentication refused":
		return "Rotate or test the provider API key in Settings -> AI providers."
	case "provider server error":
		return "Add a secondary provider for automatic failover on 5xx responses."
	case "snapshot capture incomplete":
		return "Review again once the PR head stops moving or files finish uploading."
	default:
		return "Inspect the run details and worker logs for the exact cause."
	}
}
