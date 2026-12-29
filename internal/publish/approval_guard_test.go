package publish

import (
	"errors"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/policy"
)

func TestEvaluateApprovalGuardRefusesShadowMode(t *testing.T) {
	in := policy.ApprovalInput{
		Config: policy.ApprovalConfig{
			PublishEnabled:     false,
			RepoPublishEnabled: true,
			AutoApproveEnabled: true,
			AutoApprovePolicy:  "all_clean",
		},
		SnapshotComplete: true,
		RunState:         "completed",
		Verdict:          "clean",
	}
	d, err := EvaluateApprovalGuard(in)
	if !errors.Is(err, forge.ErrPublishDisabled) || d.ApproveAllowed || !d.ShadowBlocked {
		t.Fatalf("expected ErrPublishDisabled in shadow mode, got d=%+v err=%v", d, err)
	}

	in.Config.PublishEnabled = true
	in.Config.RepoPublishEnabled = false
	d, err = EvaluateApprovalGuard(in)
	if !errors.Is(err, forge.ErrPublishDisabled) || d.ApproveAllowed || !d.ShadowBlocked {
		t.Fatalf("expected ErrPublishDisabled when repo disabled, got d=%+v err=%v", d, err)
	}

	in.Config.RepoPublishEnabled = true
	d, err = EvaluateApprovalGuard(in)
	if err != nil || !d.ApproveAllowed {
		t.Fatalf("expected approval allowed when both publish flags and autoApprove are enabled, got d=%+v err=%v", d, err)
	}
}
