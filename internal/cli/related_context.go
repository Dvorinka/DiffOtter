package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// Related-context fetch bounds. The policy already bounds repository count
// (3) and files per repository (8); these caps bound bytes and time.
const (
	// relatedContextFetchTimeout bounds the whole related-context batch.
	relatedContextFetchTimeout = 60 * time.Second
	// relatedContextMaxFileBytes caps one fetched related file.
	relatedContextMaxFileBytes = forge.DefaultMaxFileBytes
	// relatedContextMaxTotalBytes caps the sum of all fetched related files
	// in one run.
	relatedContextMaxTotalBytes = 256 * 1024
	// relatedContextMaxReasonBytes bounds one recorded skip reason.
	relatedContextMaxReasonBytes = 200
)

// relatedContextResult is the outcome of resolving and fetching the
// policy-named related repositories for one run.
type relatedContextResult struct {
	// items are successfully fetched files passed to the engine under
	// explicit untrusted delimiters. Their raw content is never persisted.
	items []engine.RelatedContextItem
	// records cover every policy-requested file, fetched or skipped.
	records []review.RelatedFileRecord
	// reasons are incomplete reasons for skipped files when a provider run
	// promised the context, so a bounded failure never reads as clean.
	reasons []string
	// fetched counts successfully fetched files for the outcome suffix.
	fetched int
}

// fetchRelatedContext resolves the policy's related repositories strictly
// inside the reviewed repository's workspace and installation, then fetches
// the explicitly requested files read-only through the forge adapter's
// bounded FileFetcher capability. A repository outside that scope, inactive,
// or behind missing recorded permissions is refused with zero fetch. When no
// review provider is configured nothing is fetched: the context exists only
// to inform a model review, and each requested file is recorded as skipped.
func (w *postgresWorker) fetchRelatedContext(ctx context.Context, repo *store.Repository, inst *store.Installation, effPolicy *policy.Policy) relatedContextResult {
	var out relatedContextResult
	if effPolicy == nil || effPolicy.Context == nil || len(effPolicy.Context.Repositories) == 0 {
		return out
	}
	requested := effPolicy.Context.Repositories

	skipAll := func(reason string) {
		for _, entry := range requested {
			for _, file := range entry.Files {
				out.records = append(out.records, review.RelatedFileRecord{
					Repository: entry.Repository,
					Path:       file,
					Status:     review.RelatedFileSkipped,
					Reason:     reason,
				})
			}
		}
	}

	// The context only informs a model review; without a provider there is
	// no consumer, so no related-repository requests are made.
	if w.provider == nil {
		skipAll("provider_not_configured")
		return out
	}
	f := w.forgeFor(store.ForgeFromContext(ctx))
	fetcher := forge.AsFileFetcher(f)
	if fetcher == nil {
		skipAll("forge_file_fetch_not_configured")
		out.reasons = append(out.reasons, "related context skipped: forge file fetch is not configured")
		return out
	}

	// Resolve candidate repositories once, inside the workspace scope.
	workspaceRepos, err := w.store.ListRepositories(ctx, repo.WorkspaceID)
	if err != nil {
		skipAll("workspace_lookup_failed")
		out.reasons = append(out.reasons, "related context skipped: workspace repository lookup failed")
		return out
	}

	// Defense in depth: the reviewed delivery already passed these gates,
	// but the fetch re-checks them so a stale or crafted call cannot read
	// through an inactive installation or missing recorded permissions.
	if inst == nil || inst.AccessState != store.InstallationActive {
		skipAll("installation_not_active")
		out.reasons = append(out.reasons, "related context skipped: installation is not active")
		return out
	}
	if missing := missingRequiredPermission(inst.Permissions); missing != "" {
		skipAll("permission_missing")
		out.reasons = append(out.reasons, "related context skipped: "+missing)
		return out
	}

	fetchCtx, cancel := context.WithTimeout(ctx, relatedContextFetchTimeout)
	defer cancel()
	totalBytes := 0
	for _, entry := range requested {
		related := resolveRelatedRepository(workspaceRepos, repo, entry.Repository)
		if related == nil {
			reason := "repository_not_in_workspace_scope"
			for _, candidate := range workspaceRepos {
				if candidate.FullName == entry.Repository && candidate.InstallationID != repo.InstallationID {
					reason = "repository_in_another_installation"
					break
				}
			}
			for _, file := range entry.Files {
				out.records = append(out.records, review.RelatedFileRecord{
					Repository: entry.Repository,
					Path:       file,
					Status:     review.RelatedFileSkipped,
					Reason:     reason,
				})
			}
			out.reasons = append(out.reasons, fmt.Sprintf("related context %s skipped: %s", entry.Repository, reason))
			continue
		}
		if related.AccessState != store.RepositoryActive {
			for _, file := range entry.Files {
				out.records = append(out.records, review.RelatedFileRecord{
					Repository: entry.Repository,
					Path:       file,
					Status:     review.RelatedFileSkipped,
					Reason:     "repository_not_active",
				})
			}
			out.reasons = append(out.reasons, fmt.Sprintf("related context %s skipped: repository_not_active", entry.Repository))
			continue
		}
		owner, name := splitForgeNamespace(related.FullName)
		for _, file := range entry.Files {
			record := review.RelatedFileRecord{Repository: entry.Repository, Path: file}
			remaining := relatedContextMaxTotalBytes - totalBytes
			if remaining <= 0 {
				record.Status = review.RelatedFileSkipped
				record.Reason = "byte_budget_exhausted"
				out.records = append(out.records, record)
				out.reasons = append(out.reasons, fmt.Sprintf("related context %s:%s skipped: byte_budget_exhausted", entry.Repository, file))
				continue
			}
			capBytes := int64(relatedContextMaxFileBytes)
			if capBytes > int64(remaining) {
				capBytes = int64(remaining)
			}
			fc, fetchErr := fetcher.FetchFile(fetchCtx, inst.ID, owner, name, file, capBytes)
			switch {
			case fetchErr == nil && fc != nil:
				out.items = append(out.items, engine.RelatedContextItem{
					Repository: entry.Repository,
					Path:       file,
					Content:    fc.Content,
					Digest:     fc.Digest,
				})
				record.Status = review.RelatedFileFetched
				record.Bytes = len(fc.Content)
				record.Digest = fc.Digest
				out.fetched++
				totalBytes += len(fc.Content)
			case errors.Is(fetchErr, forge.ErrFileTooLarge):
				record.Status = review.RelatedFileSkipped
				if capBytes < relatedContextMaxFileBytes {
					record.Reason = "byte_budget_exhausted"
				} else {
					record.Reason = "file_too_large"
				}
				out.reasons = append(out.reasons, fmt.Sprintf("related context %s:%s skipped: %s", entry.Repository, file, record.Reason))
			case isNotFoundStatus(fetchErr):
				record.Status = review.RelatedFileSkipped
				record.Reason = "file_not_found"
				out.reasons = append(out.reasons, fmt.Sprintf("related context %s:%s skipped: file_not_found", entry.Repository, file))
			default:
				record.Status = review.RelatedFileSkipped
				detail := "empty response"
				if fetchErr != nil {
					detail = truncateReason(fetchErr.Error())
				}
				record.Reason = "fetch_failed: " + detail
				out.reasons = append(out.reasons, fmt.Sprintf("related context %s:%s skipped: fetch_failed", entry.Repository, file))
			}
			out.records = append(out.records, record)
		}
	}
	return out
}

// resolveRelatedRepository finds the named repository inside the reviewed
// repository's workspace and installation scope. It returns nil when the name
// is outside that scope, which the caller records as a refusal.
func resolveRelatedRepository(workspaceRepos []*store.Repository, repo *store.Repository, fullName string) *store.Repository {
	wantForge := repo.Forge
	if wantForge == "" {
		wantForge = store.ForgeGitHub
	}
	for _, candidate := range workspaceRepos {
		if candidate.FullName != fullName {
			continue
		}
		candidateForge := candidate.Forge
		if candidateForge == "" {
			candidateForge = store.ForgeGitHub
		}
		if candidateForge != wantForge {
			continue
		}
		if candidate.InstallationID != repo.InstallationID {
			continue
		}
		return candidate
	}
	return nil
}

// isNotFoundStatus reports whether err is a forge 404 status error.
func isNotFoundStatus(err error) bool {
	code, ok := forge.StatusCode(err)
	return ok && code == 404
}

// truncateReason bounds one recorded error reason.
func truncateReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if len(reason) > relatedContextMaxReasonBytes {
		return reason[:relatedContextMaxReasonBytes] + "..."
	}
	return reason
}

// appendReasonUnique appends reason to reasons when it is not already present.
func appendReasonUnique(reasons []string, reason string) []string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return reasons
	}
	for _, existing := range reasons {
		if existing == reason {
			return reasons
		}
	}
	return append(reasons, reason)
}
