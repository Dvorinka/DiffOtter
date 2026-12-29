package policy

import (
	"reflect"
	"testing"
)

func baseCleanApprovalInput() ApprovalInput {
	return ApprovalInput{
		Config: ApprovalConfig{
			PublishEnabled:            true,
			RepoPublishEnabled:        true,
			AutoApproveEnabled:        true,
			AutoApprovePolicy:         "all_clean",
			ReadyForHumanLabelEnabled: true,
		},
		SnapshotComplete: true,
		RunState:         "completed",
		Verdict:          "clean",
		MergeRiskLevel:   1,
		MergeRiskKnown:   true,
		ChangedFiles:     []string{"internal/app/main.go"},
	}
}

func TestEvaluateApprovalShadowAndGates(t *testing.T) {
	// Global publish disabled -> shadow blocked, no label emitted.
	in := baseCleanApprovalInput()
	in.Config.PublishEnabled = false
	d := EvaluateApproval(in)
	if d.ApproveAllowed || !d.ShadowBlocked || d.EmitReadyForHumanLabel || d.Reason != "publish_disabled" {
		t.Fatalf("expected global shadow refusal: %+v", d)
	}

	// Repo publish disabled -> shadow blocked, no label emitted.
	in = baseCleanApprovalInput()
	in.Config.RepoPublishEnabled = false
	d = EvaluateApproval(in)
	if d.ApproveAllowed || !d.ShadowBlocked || d.EmitReadyForHumanLabel || d.Reason != "repo_publish_disabled" {
		t.Fatalf("expected repo shadow refusal: %+v", d)
	}

	// Auto-approve disabled on clean review -> reject approval, emit ready label.
	in = baseCleanApprovalInput()
	in.Config.AutoApproveEnabled = false
	d = EvaluateApproval(in)
	if d.ApproveAllowed || d.ShadowBlocked || !d.EmitReadyForHumanLabel || d.ReadyForHumanLabel != DefaultReadyForHumanLabel || d.Reason != "auto_approve_disabled" {
		t.Fatalf("unexpected auto_approve_disabled decision: %+v", d)
	}

	// Non-clean states never approve and never emit ready-for-human label.
	for _, mut := range []struct {
		name   string
		apply  func(*ApprovalInput)
		reason string
	}{
		{"incomplete", func(a *ApprovalInput) { a.SnapshotComplete = false }, "snapshot_incomplete"},
		{"not_completed", func(a *ApprovalInput) { a.RunState = "failed" }, "run_not_completed"},
		{"attention", func(a *ApprovalInput) { a.Verdict = "needs_attention" }, "verdict_not_clean"},
		{"open_findings", func(a *ApprovalInput) { a.OpenFindings = 1 }, "open_findings_present"},
		{"blocking_checks", func(a *ApprovalInput) { a.BlockingChecks = 1 }, "blocking_checks_present"},
	} {
		in = baseCleanApprovalInput()
		mut.apply(&in)
		d = EvaluateApproval(in)
		if d.ApproveAllowed || d.EmitReadyForHumanLabel || d.Reason != mut.reason {
			t.Fatalf("case %s: got %+v, want reason %q", mut.name, d, mut.reason)
		}
	}
}

func TestEvaluateApprovalPoliciesAndHumanFiles(t *testing.T) {
	// all_clean approves without label.
	in := baseCleanApprovalInput()
	d := EvaluateApproval(in)
	if !d.ApproveAllowed || d.EmitReadyForHumanLabel || d.Reason != "auto_approve_all_clean" {
		t.Fatalf("expected all_clean approval: %+v", d)
	}

	// low_risk_clean approves level 2, rejects level 3 and unknown risk.
	in = baseCleanApprovalInput()
	in.Config.AutoApprovePolicy = "low_risk_clean"
	in.MergeRiskLevel = 2
	if d = EvaluateApproval(in); !d.ApproveAllowed || d.Reason != "auto_approve_low_risk_clean" {
		t.Fatalf("expected level 2 low_risk_clean approval: %+v", d)
	}
	in.MergeRiskLevel = 3
	if d = EvaluateApproval(in); d.ApproveAllowed || !d.EmitReadyForHumanLabel || d.Reason != "risk_exceeds_low_risk_clean" {
		t.Fatalf("expected level 3 rejection with label: %+v", d)
	}
	in.MergeRiskKnown = false
	if d = EvaluateApproval(in); d.ApproveAllowed || !d.EmitReadyForHumanLabel || d.Reason != "merge_risk_unknown" {
		t.Fatalf("expected unknown risk rejection with label: %+v", d)
	}

	// humanApprovalFiles blocks approval and reports matched sorted files.
	in = baseCleanApprovalInput()
	in.Config.HumanApprovalFiles = "auth/**, *.sql"
	in.Config.ReadyForHumanLabel = "needs-human"
	in.ChangedFiles = []string{"db/001.sql", "auth/oauth.go", "README.md"}
	d = EvaluateApproval(in)
	if d.ApproveAllowed || !d.EmitReadyForHumanLabel || d.ReadyForHumanLabel != "needs-human" || d.Reason != "human_approval_file_matched" {
		t.Fatalf("expected human approval file match: %+v", d)
	}
	if !reflect.DeepEqual(d.MatchedHumanApprovalFiles, []string{"auth/oauth.go", "db/001.sql"}) {
		t.Fatalf("unexpected matched files: %v", d.MatchedHumanApprovalFiles)
	}

	// Unsupported policy fails closed.
	in = baseCleanApprovalInput()
	in.Config.AutoApprovePolicy = "bogus"
	if d = EvaluateApproval(in); d.ApproveAllowed || !d.EmitReadyForHumanLabel || d.Reason != "unsupported_auto_approve_policy" {
		t.Fatalf("expected unsupported policy rejection: %+v", d)
	}
}
