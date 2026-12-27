package publish

import (
	"context"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// OverrideReader reads stored policy overrides.
type OverrideReader interface {
	GetPolicyOverride(ctx context.Context, workspaceID, repositoryID store.ID) (*store.PolicyOverride, error)
}

// StoredOutput returns the output settings a published review of repo uses:
// the repository override, else the workspace override, else base (the
// operator policy). Every preview and publish path calls it, so what the
// dashboard shows is what reaches the pull request. Output is a whole block,
// so the winning layer is used as it is, like policy.ResolveHierarchy does.
func StoredOutput(ctx context.Context, st any, repo *store.Repository, base *policy.OutputPolicy) *policy.OutputPolicy {
	reader, ok := st.(OverrideReader)
	if !ok || repo == nil {
		return base
	}
	for _, repositoryID := range []store.ID{repo.ID, ""} {
		o, err := reader.GetPolicyOverride(ctx, repo.WorkspaceID, repositoryID)
		if err != nil || o == nil {
			continue
		}
		if p, err := policy.Parse(o.Policy); err == nil && p.Output != nil {
			return p.Output
		}
	}
	return base
}
