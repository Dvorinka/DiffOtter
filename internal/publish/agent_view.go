package publish

import (
	"encoding/json"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// Agent view bounds. The least severe findings are dropped until the JSON fits, and
// the document says how many are missing.
const (
	agentViewSchemaVersion = 1
	maxAgentViewBytes      = 16000
	maxAgentFindings       = 50
	maxAgentEvidence       = 3
	maxAgentSkipped        = 10
)

// agentView is the machine-readable copy of one published review. Field names
// follow review.Result, so an agent reads both the same way.
type agentView struct {
	Kind          string          `json:"kind"`
	SchemaVersion int             `json:"schemaVersion"`
	Notice        string          `json:"notice"`
	Repository    string          `json:"repository"`
	PullRequest   int64           `json:"pullRequest"`
	RunID         string          `json:"runId"`
	Snapshot      agentSnapshot   `json:"snapshot"`
	State         review.State    `json:"state"`
	Conclusion    string          `json:"conclusion"`
	Incomplete    []string        `json:"incompleteReasons,omitempty"`
	MergeRisk     *agentMergeRisk `json:"mergeRisk,omitempty"`
	Coverage      *agentCoverage  `json:"coverage"`
	Checks        []agentCheck    `json:"preMergeChecks,omitempty"`
	Findings      []agentFinding  `json:"findings"`
	Omitted       int             `json:"findingsOmitted,omitempty"`
	Suppressed    int             `json:"findingsSuppressed,omitempty"`
	Dismissed     int             `json:"findingsDismissed,omitempty"`
}

type agentSnapshot struct {
	Base string `json:"base"`
	Head string `json:"head"`
}

type agentMergeRisk struct {
	Level     int      `json:"level,omitempty"`
	LevelName string   `json:"levelName"`
	Score     int      `json:"score"`
	Reasons   []string `json:"reasons,omitempty"`
}

type agentCoverage struct {
	FilesSeen      int                  `json:"filesSeen"`
	FilesAnalyzed  int                  `json:"filesAnalyzed"`
	Skipped        []review.SkippedFile `json:"skipped"`
	SkippedOmitted int                  `json:"skippedOmitted,omitempty"`
}

type agentCheck struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Detail  string `json:"detail,omitempty"`
	Ignored bool   `json:"ignored,omitempty"`
}

type agentFinding struct {
	ID          string            `json:"id"`
	Severity    review.Severity   `json:"severity"`
	Category    string            `json:"category"`
	Message     string            `json:"message"`
	Evidence    []review.Evidence `json:"evidence"`
	Disposition string            `json:"disposition"`
	Fix         *agentFix         `json:"fix,omitempty"`
}

// agentFix replaces exactly the line in evidence[0]. An empty replacement
// deletes that line.
type agentFix struct {
	Summary     string   `json:"summary,omitempty"`
	Replacement []string `json:"replacement"`
}

// agentConclusion never reports a review as free of findings unless the run
// is complete and every file was analyzed.
func agentConclusion(complete bool, cov *review.Coverage, coverageFull bool, open, recorded int) string {
	switch {
	case !complete:
		return "incomplete"
	case open > 0:
		return "needs_attention"
	case cov == nil:
		return "coverage_unavailable"
	case !coverageFull:
		return "coverage_partial"
	case recorded > 0:
		return "all_findings_decided"
	default:
		return "no_actionable_findings"
	}
}

func agentText(s string, maxBytes int) string {
	return clipText(review.CleanText(s), maxBytes)
}

func agentCoverageOf(cov *review.Coverage, skippedSorted []review.SkippedFile) *agentCoverage {
	if cov == nil {
		return nil
	}
	out := &agentCoverage{FilesSeen: cov.FilesSeen, FilesAnalyzed: cov.FilesAnalyzed, Skipped: []review.SkippedFile{}}
	for _, sf := range skippedSorted[:min(len(skippedSorted), maxAgentSkipped)] {
		out.Skipped = append(out.Skipped, review.SkippedFile{Path: agentText(sf.Path, review.MaxChangePathBytes), Reason: agentText(sf.Reason, maxFieldReasonBytes)})
	}
	out.SkippedOmitted = len(skippedSorted) - len(out.Skipped)
	return out
}

func agentFindingOf(in ReviewBodyInput, parsed []patch.File, f *store.Finding) agentFinding {
	out := agentFinding{
		ID: agentText(string(f.ID), maxFieldIDBytes), Severity: f.Severity, Category: agentText(f.Category, maxFieldCategoryBytes),
		Message: agentText(f.Message, maxFieldMessageBytes), Evidence: []review.Evidence{}, Disposition: string(f.Disposition),
	}
	if out.Disposition == "" {
		out.Disposition = string(store.DispositionOpen)
	}
	for _, ev := range f.Evidence[:min(len(f.Evidence), maxAgentEvidence)] {
		ev.Path = agentText(ev.Path, review.MaxChangePathBytes)
		out.Evidence = append(out.Evidence, ev)
	}
	if replacement, ok := exactLineFix(in, parsed, f); ok {
		out.Fix = &agentFix{Summary: agentText(f.Suggestions[0].Summary, maxFieldReasonBytes), Replacement: replacement}
	}
	return out
}

// renderAgentView renders view as a collapsed JSON block of at most maxBytes,
// or an empty string when not even the summary fits. Each finding takes one
// line, which keeps a full review short and easy to search.
func renderAgentView(view agentView, maxBytes int) string {
	const open, end, noFindings = "<details>\n<summary>Agent view (JSON)</summary>\n\n```json\n", "\n```\n</details>", "\n  \"findings\": []"
	rows := make([]string, 0, maxAgentFindings)
	total := len(view.Findings)
	for _, f := range view.Findings[:min(total, maxAgentFindings)] {
		raw, err := json.Marshal(f)
		if err != nil {
			return ""
		}
		rows = append(rows, "    "+string(raw))
	}
	view.Findings = []agentFinding{}
	for {
		view.Omitted = total - len(rows)
		raw, err := json.MarshalIndent(view, "", "  ")
		if err != nil {
			return ""
		}
		doc := string(raw)
		if len(rows) > 0 {
			doc = strings.Replace(doc, noFindings, "\n  \"findings\": [\n"+strings.Join(rows, ",\n")+"\n  ]", 1)
		}
		// encoding/json escapes angle brackets, so no value can open a comment.
		// Escaping fences too keeps the block a plain three-backtick fence.
		out := open + strings.ReplaceAll(doc, "```", "\\u0060\\u0060\\u0060") + end
		if len(out) <= maxBytes {
			return out
		}
		if len(rows) == 0 {
			return ""
		}
		rows = rows[:len(rows)-1]
	}
}
