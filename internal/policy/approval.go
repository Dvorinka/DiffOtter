package policy

import (
	"sort"
	"strings"
)

const DefaultReadyForHumanLabel = "ready-for-human-review"

// ApprovalConfig configures opt-in approval policy evaluation.
type ApprovalConfig struct {
	PublishEnabled            bool
	RepoPublishEnabled        bool
	AutoApproveEnabled        bool
	AutoApprovePolicy         string // all_clean | low_risk_clean
	HumanApprovalFiles        string
	ReadyForHumanLabelEnabled bool
	ReadyForHumanLabel        string
}

// ApprovalInput holds the exact snapshot/run facts evaluated for approval.
type ApprovalInput struct {
	Config           ApprovalConfig
	SnapshotComplete bool
	RunState         string
	Verdict          string
	OpenFindings     int
	BlockingChecks   int
	MergeRiskLevel   int
	MergeRiskKnown   bool
	ChangedFiles     []string
}

// ApprovalDecision is the deterministic outcome of EvaluateApproval.
type ApprovalDecision struct {
	ApproveAllowed            bool     `json:"approveAllowed"`
	ShadowBlocked             bool     `json:"shadowBlocked"`
	EmitReadyForHumanLabel    bool     `json:"emitReadyForHumanLabel"`
	ReadyForHumanLabel        string   `json:"readyForHumanLabel,omitempty"`
	MatchedHumanApprovalFiles []string `json:"matchedHumanApprovalFiles,omitempty"`
	Reason                    string   `json:"reason"`
}

// EvaluateApproval fails closed unless both global and repository publishing
// are enabled AND autoApproveEnabled is true. Clean reviews that still require
// human sign-off emit the configured ready-for-human label intent when enabled.
func EvaluateApproval(in ApprovalInput) ApprovalDecision {
	if !in.Config.PublishEnabled {
		return ApprovalDecision{
			ShadowBlocked: true,
			Reason:        "publish_disabled",
		}
	}
	if !in.Config.RepoPublishEnabled {
		return ApprovalDecision{
			ShadowBlocked: true,
			Reason:        "repo_publish_disabled",
		}
	}
	switch {
	case !in.SnapshotComplete:
		return ApprovalDecision{Reason: "snapshot_incomplete"}
	case in.RunState != "completed":
		return ApprovalDecision{Reason: "run_not_completed"}
	case in.Verdict != "clean":
		return ApprovalDecision{Reason: "verdict_not_clean"}
	case in.OpenFindings > 0:
		return ApprovalDecision{Reason: "open_findings_present"}
	case in.BlockingChecks > 0:
		return ApprovalDecision{Reason: "blocking_checks_present"}
	}

	applyLabel := func(d *ApprovalDecision) {
		if !in.Config.ReadyForHumanLabelEnabled {
			return
		}
		label := strings.TrimSpace(in.Config.ReadyForHumanLabel)
		if label == "" {
			label = DefaultReadyForHumanLabel
		}
		d.EmitReadyForHumanLabel = true
		d.ReadyForHumanLabel = label
	}

	if !in.Config.AutoApproveEnabled {
		d := ApprovalDecision{Reason: "auto_approve_disabled"}
		applyLabel(&d)
		return d
	}

	matched := matchHumanApprovalFiles(in.Config.HumanApprovalFiles, in.ChangedFiles)
	if len(matched) > 0 {
		d := ApprovalDecision{
			MatchedHumanApprovalFiles: matched,
			Reason:                    "human_approval_file_matched",
		}
		applyLabel(&d)
		return d
	}

	pol := strings.ToLower(strings.TrimSpace(in.Config.AutoApprovePolicy))
	switch pol {
	case "", "all_clean":
		return ApprovalDecision{
			ApproveAllowed: true,
			Reason:         "auto_approve_all_clean",
		}
	case "low_risk_clean":
		if !in.MergeRiskKnown || in.MergeRiskLevel < 1 {
			d := ApprovalDecision{Reason: "merge_risk_unknown"}
			applyLabel(&d)
			return d
		}
		if in.MergeRiskLevel <= 2 {
			return ApprovalDecision{
				ApproveAllowed: true,
				Reason:         "auto_approve_low_risk_clean",
			}
		}
		d := ApprovalDecision{Reason: "risk_exceeds_low_risk_clean"}
		applyLabel(&d)
		return d
	default:
		d := ApprovalDecision{Reason: "unsupported_auto_approve_policy"}
		applyLabel(&d)
		return d
	}
}

func matchHumanApprovalFiles(rawGlobs string, changedFiles []string) []string {
	parts := strings.FieldsFunc(rawGlobs, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r'
	})
	var globs []string
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			globs = append(globs, t)
		}
	}
	if len(globs) == 0 || len(changedFiles) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var matched []string
	for _, f := range changedFiles {
		for _, g := range globs {
			if MatchPathGlob(g, f) {
				if !seen[f] {
					seen[f] = true
					matched = append(matched, f)
				}
				break
			}
		}
	}
	sort.Strings(matched)
	return matched
}
