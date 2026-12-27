package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/publish"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const (
	// workerFinalizeTimeout bounds the separate persistence/finalization
	// context so an expired provider or fetch deadline can never leave a run
	// permanently pending.
	workerFinalizeTimeout = 45 * time.Second
	// workerPendingRunStaleAfter bounds how long a pending run may remain
	// after its delivery/worker is gone before the cleanup pass finalizes it.
	workerPendingRunStaleAfter = 30 * time.Minute
	missingPatchReasonPrefix   = "missing patch "
	maxMissingPatchReasons     = 100
	maxMissingPatchPathBytes   = 512
	maxMissingPatchDetailBytes = 200
)

// formatMissingPatchReason renders one explicit, bounded, parseable snapshot
// incomplete reason for a changed file with no usable textual patch. It never
// contains source content or credentials.
func formatMissingPatchReason(out forge.PatchFileOutcome) string {
	path := strings.TrimSpace(out.Path)
	if path == "" {
		path = "<unknown>"
	}
	if len(path) > maxMissingPatchPathBytes {
		path = path[:maxMissingPatchPathBytes]
	}
	reason := out.Reason
	switch reason {
	case forge.PatchReasonBinary, forge.PatchReasonRename, forge.PatchReasonGenerated,
		forge.PatchReasonTooLarge, forge.PatchReasonUnavailable, forge.PatchReasonUnknown:
	default:
		reason = forge.PatchReasonUnknown
	}
	detail := strings.Join(strings.Fields(out.Detail), " ")
	if len(detail) > maxMissingPatchDetailBytes {
		detail = detail[:maxMissingPatchDetailBytes]
	}
	switch reason {
	case forge.PatchReasonUnavailable:
		if !strings.Contains(detail, "patch unavailable") {
			detail = strings.TrimSpace("patch unavailable: " + detail)
		}
	case forge.PatchReasonTooLarge:
		if !strings.Contains(detail, "patch exceeds size cap") {
			detail = strings.TrimSpace("patch exceeds size cap: " + detail)
		}
	}
	return fmt.Sprintf("%spath=%s reason=%s detail=%s", missingPatchReasonPrefix, strconv.Quote(path), reason, strconv.Quote(detail))
}

func consumeQuotedToken(s string) (string, string, bool) {
	if !strings.HasPrefix(s, `"`) {
		return "", s, false
	}
	for i := 1; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] != '"' {
			continue
		}
		raw := s[:i+1]
		value, err := strconv.Unquote(raw)
		if err != nil {
			return "", s, false
		}
		return value, strings.TrimSpace(s[i+1:]), true
	}
	return "", s, false
}

func parseMissingPatchReason(raw string) (forge.PatchFileOutcome, bool) {
	if !strings.HasPrefix(raw, missingPatchReasonPrefix) {
		return forge.PatchFileOutcome{}, false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(raw, missingPatchReasonPrefix))
	if !strings.HasPrefix(rest, "path=") {
		return forge.PatchFileOutcome{}, false
	}
	path, rest, ok := consumeQuotedToken(strings.TrimPrefix(rest, "path="))
	if !ok || strings.TrimSpace(path) == "" || !strings.HasPrefix(rest, "reason=") {
		return forge.PatchFileOutcome{}, false
	}
	rest = strings.TrimPrefix(rest, "reason=")
	reason := rest
	if idx := strings.IndexByte(rest, ' '); idx >= 0 {
		reason = rest[:idx]
		rest = strings.TrimSpace(rest[idx+1:])
	} else {
		rest = ""
	}
	out := forge.PatchFileOutcome{Path: path, Status: reason}
	switch reason {
	case forge.PatchReasonBinary, forge.PatchReasonRename, forge.PatchReasonGenerated,
		forge.PatchReasonTooLarge, forge.PatchReasonUnavailable, forge.PatchReasonUnknown:
		out.Reason = reason
	default:
		out.Reason = forge.PatchReasonUnknown
	}
	if strings.HasPrefix(rest, "detail=") {
		detail, _, ok := consumeQuotedToken(strings.TrimPrefix(rest, "detail="))
		if ok {
			out.Detail = detail
		}
	}
	return out, true
}

func formatPatchOutcomes(outcomes []forge.PatchFileOutcome) []string {
	reasons := make([]string, 0, len(outcomes))
	seen := map[string]struct{}{}
	for _, out := range outcomes {
		if len(reasons) >= maxMissingPatchReasons {
			reasons = append(reasons, fmt.Sprintf("missing patch result truncated after %d files", maxMissingPatchReasons))
			break
		}
		reason := formatMissingPatchReason(out)
		if _, exists := seen[reason]; exists {
			continue
		}
		seen[reason] = struct{}{}
		reasons = append(reasons, reason)
	}
	return reasons
}

func missingPatchReasonsFromResult(result *forge.PatchResult) []string {
	if result == nil {
		return nil
	}
	reasons := formatPatchOutcomes(result.Missing)
	if result.Reason != "" && len(reasons) < maxMissingPatchReasons {
		reason := "missing patch result: " + strings.Join(strings.Fields(result.Reason), " ")
		found := false
		for _, existing := range reasons {
			if existing == reason {
				found = true
				break
			}
		}
		if !found {
			reasons = append(reasons, reason)
		}
	}
	return reasons
}

func skippedFilesFromResult(result *forge.PatchResult) []string {
	if result == nil {
		return nil
	}
	return formatPatchOutcomes(result.Skipped)
}

func parseMissingPatchReasons(reasons []string) []forge.PatchFileOutcome {
	out := make([]forge.PatchFileOutcome, 0)
	seen := map[string]struct{}{}
	for _, raw := range reasons {
		item, ok := parseMissingPatchReason(raw)
		if !ok {
			continue
		}
		key := item.Path + "\x00" + item.Reason
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, item)
	}
	return out
}

func hasMissingPatchReasons(reasons []string) bool {
	for _, raw := range reasons {
		if _, ok := parseMissingPatchReason(raw); ok {
			return true
		}
	}
	return false
}

func missingPatchSkipReason(out forge.PatchFileOutcome) string {
	detail := strings.TrimSpace(out.Detail)
	if detail == "" {
		detail = "no textual patch available"
	}
	return fmt.Sprintf("missing patch: %s (%s)", out.Reason, detail)
}

// appendHeadReadinessReason records an explicit, head-specific actionable
// status on incomplete or failed stored runs. Never applied to completed runs.
func appendHeadReadinessReason(reasons []string, snap *store.Snapshot, state review.State) []string {
	if state == review.StateCompleted {
		return reasons
	}
	head := ""
	if snap != nil {
		head = strings.TrimSpace(snap.Head)
	}
	if head == "" {
		head = "unknown"
	}
	reason := fmt.Sprintf("review for head %s is %s/unknown; earlier-head results do not cover this head; resolve the listed reasons and rerun", head, state)
	return appendReasonUnique(reasons, reason)
}

func fetchPullPatchBounded(ctx context.Context, f forge.Forge, installationID int64, owner, repo string, number int, base, head string) ([]byte, *forge.PatchResult, error) {
	if pf := forge.AsPartialPatchForge(f); pf != nil {
		result, err := pf.FetchPullPatchDetailed(ctx, installationID, owner, repo, number, base, head)
		if err != nil {
			return nil, nil, err
		}
		return result.Patch, result, nil
	}
	patchBytes, err := f.FetchPullPatch(ctx, installationID, owner, repo, number, base, head)
	if err != nil {
		return nil, nil, err
	}
	return patchBytes, nil, nil
}

func patchResultComplete(result *forge.PatchResult) bool {
	return result == nil || result.Complete
}

// patchResultStatus maps a partial patch fetch to snapshot fields. Binary,
// generated and oversized files are explicit skipped files stored in
// SkippedFiles and counted as partial coverage; only unavailable or unknown
// gaps keep the snapshot incomplete. When a blocking gap exists the skipped
// files are also listed in IncompleteReasons so an incomplete snapshot never
// hides them from coverage.
func patchResultStatus(result *forge.PatchResult) (complete bool, incomplete, skipped []string) {
	if result == nil {
		return true, nil, nil
	}
	complete = result.Complete
	skipped = skippedFilesFromResult(result)
	if complete {
		return true, nil, skipped
	}
	incomplete = missingPatchReasonsFromResult(result)
	seen := make(map[string]struct{}, len(incomplete)+len(skipped))
	for _, item := range incomplete {
		seen[item] = struct{}{}
	}
	for _, item := range skipped {
		if _, exists := seen[item]; exists {
			continue
		}
		seen[item] = struct{}{}
		incomplete = append(incomplete, item)
	}
	return false, incomplete, skipped
}

func patchSnapshotDigest(patchBytes []byte) string {
	sum := sha256.Sum256(patchBytes)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (w *postgresWorker) publishIncompleteStatus(ctx context.Context, repo *store.Repository, snap *store.Snapshot, run *store.Run, result *review.Result) string {
	if w == nil || repo == nil || snap == nil || run == nil || result == nil {
		return ""
	}
	if result.State != review.StateIncomplete && result.State != review.StateFailed {
		return ""
	}
	if !w.publishGloballyEnabled || !repo.PublishEnabled {
		return ""
	}
	if w.autoPublishMode != "advisory_check" && w.autoPublishMode != "both" {
		return ""
	}
	if strings.TrimSpace(snap.Head) == "" || snap.PullRequestNumber <= 0 {
		return ""
	}
	f := w.forgeFor(store.ForgeFromContext(ctx))
	if f == nil {
		return ""
	}
	statusCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workerFinalizeTimeout)
	defer cancel()
	coordinator := publish.New(w.store, f)
	intent, err := coordinator.PublishStatus(statusCtx, publish.Request{
		RunID:          run.ID,
		GlobalEnabled:  w.publishGloballyEnabled,
		ConfirmHeadSHA: snap.Head,
		Actor:          "worker",
	})
	if err != nil {
		switch {
		case errors.Is(err, forge.ErrHeadSuperseded):
			return " status_skip=head_superseded"
		case errors.Is(err, forge.ErrPublishDisabled):
			return " status_skip=publish_disabled"
		case errors.Is(err, forge.ErrMissingWritePermission):
			return " status_skip=missing_write_permission"
		case intent != nil && (intent.State == store.PublishStatePending || intent.State == store.PublishStateUnknown):
			return fmt.Sprintf(" status_pending=%s", intent.State)
		default:
			return fmt.Sprintf(" status_err=%s", boundedErrorCode(err))
		}
	}
	if intent == nil {
		return ""
	}
	switch intent.State {
	case store.PublishStatePublished:
		return fmt.Sprintf(" status=advisory_check:%s", intent.ExternalID)
	case store.PublishStatePending, store.PublishStateUnknown:
		return fmt.Sprintf(" status_pending=%s", intent.State)
	case store.PublishStateSuperseded:
		return " status_skip=head_superseded"
	default:
		return fmt.Sprintf(" status_err=%s", intent.State)
	}
}

func boundedErrorCode(err error) string {
	if err == nil {
		return "unknown"
	}
	text := strings.Join(strings.Fields(err.Error()), " ")
	if text == "" {
		return "unknown"
	}
	if len(text) > 120 {
		text = text[:120]
	}
	return text
}

func (w *postgresWorker) finalizeStalePendingRuns(ctx context.Context) {
	cleanup, ok := w.store.(store.PendingRunCleanupStore)
	if !ok {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workerFinalizeTimeout)
	defer cancel()
	reasons := []string{"pending review expired before completion"}
	finalized, err := cleanup.FinalizeStalePendingRuns(cleanupCtx, time.Now().UTC().Add(-workerPendingRunStaleAfter), reasons)
	if err != nil || len(finalized) == 0 {
		return
	}
	audit, ok := w.store.(store.AuditStore)
	if !ok {
		return
	}
	for _, item := range finalized {
		event := &store.AuditEvent{
			WorkspaceID:   item.WorkspaceID,
			PrincipalID:   "worker",
			PrincipalName: "worker",
			Action:        "run.finalize",
			TargetType:    "run",
			TargetID:      string(item.RunID),
			Outcome:       store.AuditOutcomeFailure,
			Detail: map[string]string{
				"reason":    "pending_run_expired",
				"state":     "failed",
				"interface": "worker",
			},
		}
		auditCtx, auditCancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		_ = audit.AppendAuditEvent(auditCtx, event)
		auditCancel()
	}
}
