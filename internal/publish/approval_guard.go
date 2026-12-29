package publish

import (
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/policy"
)

// EvaluateApprovalGuard enforces the shared shadow-mode refusal invariant on
// top of policy.EvaluateApproval.
func EvaluateApprovalGuard(in policy.ApprovalInput) (policy.ApprovalDecision, error) {
	decision := policy.EvaluateApproval(in)
	if decision.ShadowBlocked {
		return decision, forge.ErrPublishDisabled
	}
	return decision, nil
}
