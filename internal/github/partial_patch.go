package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const (
	maxPullFilePages           = 100
	maxPullFiles               = 10000
	maxPartialRecoveryFiles    = 20
	maxPartialRecoveryRequests = 40
	maxPartialRecoveryFileSize = 256 * 1024
	maxPartialRecoveryTotal    = 1024 * 1024
	generatedScanBytes         = 2048
)

type recoveryBudget struct {
	files    int
	requests int
	bytes    int64
}

func (b *recoveryBudget) takeRequest() error {
	if b.requests >= maxPartialRecoveryRequests {
		return fmt.Errorf("recovery request budget exceeded")
	}
	b.requests++
	return nil
}

func (b *recoveryBudget) takeFile(size int) error {
	if b.files >= maxPartialRecoveryFiles {
		return fmt.Errorf("recovery file budget exceeded")
	}
	if int64(b.bytes)+int64(size) > maxPartialRecoveryTotal {
		return fmt.Errorf("recovery byte budget exceeded")
	}
	b.files++
	b.bytes += int64(size)
	return nil
}

func missingOutcome(f pullFile, reason, detail string) forge.PatchFileOutcome {
	oldPath := f.PreviousFilename
	if oldPath == "" {
		oldPath = f.Filename
	}
	return forge.PatchFileOutcome{
		Path:    f.Filename,
		OldPath: oldPath,
		Status:  f.Status,
		Reason:  reason,
		Detail:  detail,
	}
}

func isBinaryBytes(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	if !utf8.Valid(data) {
		return true
	}
	for _, b := range data {
		if b == 0 {
			return true
		}
	}
	return false
}

func hasGeneratedMarker(data []byte) bool {
	if len(data) > generatedScanBytes {
		data = data[:generatedScanBytes]
	}
	upper := strings.ToUpper(string(data))
	if strings.Contains(upper, "DO NOT EDIT") && strings.Contains(upper, "GENERATED") {
		return true
	}
	if strings.Contains(upper, "AUTO-GENERATED") || strings.Contains(upper, "@GENERATED") {
		return true
	}
	return false
}

func splitContentLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	text := string(data)
	text = strings.TrimSuffix(text, "\n")
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}

func synthesizeChunk(f pullFile, oldContent, newContent []byte, hasOld, hasNew bool) ([]byte, error) {
	if len(oldContent) > 0 && isBinaryBytes(oldContent) {
		return nil, errors.New(forge.PatchReasonBinary)
	}
	if len(newContent) > 0 && isBinaryBytes(newContent) {
		return nil, errors.New(forge.PatchReasonBinary)
	}
	if hasGeneratedMarker(oldContent) || hasGeneratedMarker(newContent) {
		return nil, errors.New(forge.PatchReasonGenerated)
	}
	oldPath, newPath := f.Filename, f.Filename
	oldHeader, newHeader := "a/"+f.Filename, "b/"+f.Filename
	switch f.Status {
	case "added":
		oldHeader = "/dev/null"
		hasOld = false
		oldContent = nil
	case "removed", "deleted":
		newHeader = "/dev/null"
		hasNew = false
		newContent = nil
	case "renamed", "copied":
		if f.PreviousFilename != "" {
			oldPath = f.PreviousFilename
			oldHeader = "a/" + f.PreviousFilename
		}
	}
	if !hasOld && !hasNew {
		return nil, errors.New(forge.PatchReasonUnavailable)
	}
	oldLines := splitContentLines(oldContent)
	newLines := splitContentLines(newContent)
	if !hasOld {
		oldLines = nil
	}
	if !hasNew {
		newLines = nil
	}
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldLines)-prefix && suffix < len(newLines)-prefix &&
		oldLines[len(oldLines)-1-suffix] == newLines[len(newLines)-1-suffix] {
		suffix++
	}
	if prefix == len(oldLines) && prefix == len(newLines) {
		// Identical content: header-only evidence (for example a pure rename).
		chunk := "diff --git a/" + oldPath + " b/" + newPath + "\n" +
			"--- " + oldHeader + "\n" +
			"+++ " + newHeader + "\n"
		return []byte(chunk), nil
	}
	contextBefore := prefix
	if contextBefore > 3 {
		contextBefore = 3
	}
	contextAfter := suffix
	if contextAfter > 3 {
		contextAfter = 3
	}
	oldMidLen := len(oldLines) - prefix - suffix
	newMidLen := len(newLines) - prefix - suffix
	oldCount := contextBefore + oldMidLen + contextAfter
	newCount := contextBefore + newMidLen + contextAfter
	oldStart := prefix - contextBefore + 1
	newStart := prefix - contextBefore + 1
	if oldCount == 0 {
		oldStart = 0
	}
	if newCount == 0 {
		newStart = 0
	}
	// Build the hunk with exact old/new line numbers. Context lines before and
	// after keep the same line numbers as the source files.
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n", oldPath, newPath)
	fmt.Fprintf(&b, "--- %s\n", oldHeader)
	fmt.Fprintf(&b, "+++ %s\n", newHeader)
	if oldCount == 0 {
		fmt.Fprintf(&b, "@@ -0,0 +%d,%d @@\n", newStart, newCount)
	} else if newCount == 0 {
		fmt.Fprintf(&b, "@@ -%d,%d +0,0 @@\n", oldStart, oldCount)
	} else {
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
	}
	for i := prefix - contextBefore; i < prefix; i++ {
		b.WriteString(" " + oldLines[i] + "\n")
	}
	for i := prefix; i < prefix+oldMidLen; i++ {
		b.WriteString("-" + oldLines[i] + "\n")
	}
	for i := prefix; i < prefix+newMidLen; i++ {
		b.WriteString("+" + newLines[i] + "\n")
	}
	for i := len(oldLines) - suffix; i < len(oldLines)-suffix+contextAfter; i++ {
		b.WriteString(" " + oldLines[i] + "\n")
	}
	return []byte(b.String()), nil
}

func (c *Client) fetchRecoveryContent(ctx context.Context, budget *recoveryBudget, installationID int64, owner, repo, path, ref string) ([]byte, *forge.PatchFileOutcome, error) {
	if strings.TrimSpace(ref) == "" {
		out := forge.PatchFileOutcome{Reason: forge.PatchReasonUnavailable, Detail: "exact head/base SHA unavailable"}
		return nil, &out, nil
	}
	if err := budget.takeRequest(); err != nil {
		out := forge.PatchFileOutcome{Reason: forge.PatchReasonUnavailable, Detail: "recovery request budget exceeded"}
		return nil, &out, nil
	}
	content, err := c.FetchFileAtRef(ctx, installationID, owner, repo, path, ref, maxPartialRecoveryFileSize)
	if err == nil {
		return content.Content, nil, nil
	}
	if errors.Is(err, forge.ErrFileTooLarge) {
		out := forge.PatchFileOutcome{Reason: forge.PatchReasonTooLarge, Detail: fmt.Sprintf("file exceeds recovery cap %d bytes", maxPartialRecoveryFileSize)}
		return nil, &out, nil
	}
	if code, ok := forge.StatusCode(err); ok {
		switch code {
		case http.StatusNotFound:
			out := forge.PatchFileOutcome{Reason: forge.PatchReasonUnavailable, Detail: "file content unavailable at exact SHA (404)"}
			return nil, &out, nil
		case http.StatusUnauthorized, http.StatusForbidden:
			out := forge.PatchFileOutcome{Reason: forge.PatchReasonUnavailable, Detail: fmt.Sprintf("file content refused at exact SHA (HTTP %d)", code)}
			return nil, &out, nil
		default:
			out := forge.PatchFileOutcome{Reason: forge.PatchReasonUnknown, Detail: fmt.Sprintf("file content probe failed (HTTP %d)", code)}
			return nil, &out, nil
		}
	}
	out := forge.PatchFileOutcome{Reason: forge.PatchReasonUnknown, Detail: "file content probe failed"}
	return nil, &out, nil
}

func (c *Client) recoverMissingPatch(ctx context.Context, budget *recoveryBudget, installationID int64, owner, repo string, f pullFile, expectedBase, expectedHead string) ([]byte, forge.PatchFileOutcome) {
	outcome := missingOutcome(f, forge.PatchReasonUnavailable, forge.ErrPatchUnavailable.Error())
	oldPath := outcome.OldPath
	status := f.Status
	needOld := status != "added"
	needNew := status != "removed" && status != "deleted"
	var oldContent, newContent []byte
	if needOld {
		content, fail, err := c.fetchRecoveryContent(ctx, budget, installationID, owner, repo, oldPath, expectedBase)
		if fail != nil {
			outcome.Reason = fail.Reason
			outcome.Detail = fail.Detail
			return nil, outcome
		}
		if err != nil {
			outcome.Reason = forge.PatchReasonUnknown
			outcome.Detail = "file content probe failed"
			return nil, outcome
		}
		oldContent = content
	}
	if needNew {
		content, fail, err := c.fetchRecoveryContent(ctx, budget, installationID, owner, repo, f.Filename, expectedHead)
		if fail != nil {
			outcome.Reason = fail.Reason
			outcome.Detail = fail.Detail
			return nil, outcome
		}
		if err != nil {
			outcome.Reason = forge.PatchReasonUnknown
			outcome.Detail = "file content probe failed"
			return nil, outcome
		}
		newContent = content
	}
	total := len(oldContent) + len(newContent)
	if err := budget.takeFile(total); err != nil {
		outcome.Reason = forge.PatchReasonTooLarge
		outcome.Detail = err.Error()
		outcome.Blocking = true
		return nil, outcome
	}
	chunk, err := synthesizeChunk(f, oldContent, newContent, needOld, needNew)
	if err != nil {
		switch err.Error() {
		case forge.PatchReasonBinary:
			outcome.Reason = forge.PatchReasonBinary
			outcome.Detail = "binary content detected at exact SHA"
		case forge.PatchReasonGenerated:
			outcome.Reason = forge.PatchReasonGenerated
			outcome.Detail = "generated file marker detected at exact SHA"
		default:
			outcome.Reason = forge.PatchReasonUnknown
			outcome.Detail = "text diff could not be reconstructed"
		}
		return nil, outcome
	}
	outcome.Reason = ""
	outcome.Recovered = true
	outcome.Detail = "text recovered from exact reviewed SHAs"
	if (f.Status == "renamed" || f.Status == "copied") && string(oldContent) == string(newContent) {
		outcome.Detail = "pure rename/copy verified at exact reviewed SHAs"
	}
	return chunk, outcome
}

// FetchPullPatchDetailed fetches every page of PR files and returns all
// available textual chunks plus explicit missing-file reasons. A file without
// patch text is classified from observed evidence (binary or generated content
// at the exact reviewed SHAs, bounded recovery of text, an explicit size cap
// or an API refusal); it never discards the other files. When expectedBase or
// expectedHead is set, the pull is re-fetched after processing and any
// base/head/open/draft change fails closed with ErrPullChanged so every
// recovered chunk belongs to one exact pair.
func (c *Client) FetchPullPatchDetailed(ctx context.Context, installationID int64, owner, repo string, number int, expectedBase, expectedHead string) (*forge.PatchResult, error) {
	maxBytes := c.MaxPatchBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxWebhookBytes
	}
	var files []pullFile
	basePath := repoPath(owner, repo, "pulls", strconv.Itoa(number), "files")
	for page := 1; ; page++ {
		if page > maxPullFilePages {
			return nil, fmt.Errorf("%w: pull file pages exceed %d", ErrPatchTooLarge, maxPullFilePages)
		}
		var pageFiles []pullFile
		path := fmt.Sprintf("%s?per_page=100&page=%d", basePath, page)
		if err := c.doGet(ctx, installationID, path, "application/vnd.github+json", &pageFiles); err != nil {
			return nil, err
		}
		files = append(files, pageFiles...)
		if len(files) > maxPullFiles {
			return nil, fmt.Errorf("%w: pull has more than %d changed files", ErrPatchTooLarge, maxPullFiles)
		}
		if len(pageFiles) < 100 {
			break
		}
	}
	result := &forge.PatchResult{}
	budget := &recoveryBudget{}
	var patch strings.Builder
	for _, f := range files {
		outcome := forge.PatchFileOutcome{
			Path:    f.Filename,
			OldPath: f.PreviousFilename,
			Status:  f.Status,
		}
		if outcome.OldPath == "" {
			outcome.OldPath = f.Filename
		}
		var chunk []byte
		if f.Patch == nil && (f.Status == "renamed" || f.Status == "copied") && (expectedBase != "" || expectedHead != "") {
			chunk, outcome = c.recoverMissingPatch(ctx, budget, installationID, owner, repo, f, expectedBase, expectedHead)
		} else {
			if f.Patch == nil && (f.Status == "renamed" || f.Status == "copied") {
				outcome.Detail = "pure rename/copy without textual hunks"
			}
			chunkText, err := fileChunk(f)
			if err == nil {
				chunk = []byte(chunkText)
			} else if errors.Is(err, ErrPatchUnavailable) {
				chunk, outcome = c.recoverMissingPatch(ctx, budget, installationID, owner, repo, f, expectedBase, expectedHead)
			} else {
				outcome.Reason = forge.PatchReasonUnknown
				outcome.Detail = "patch normalization failed"
			}
		}
		if outcome.Reason == "" && chunk != nil {
			if !utf8.Valid(chunk) {
				outcome.Reason = forge.PatchReasonUnknown
				outcome.Detail = "patch text is not UTF-8"
			} else if int64(patch.Len())+int64(len(chunk)) > maxBytes {
				outcome.Reason = forge.PatchReasonTooLarge
				outcome.Detail = fmt.Sprintf("%s: snapshot patch budget %d bytes exceeded", ErrPatchTooLarge.Error(), maxBytes)
				outcome.Blocking = true
			} else {
				patch.Write(chunk)
			}
		}
		result.Files = append(result.Files, outcome)
		if outcome.Reason != "" {
			if forge.PatchReasonSkippable(outcome.Reason) && !outcome.Blocking {
				result.Skipped = append(result.Skipped, outcome)
			} else {
				result.Missing = append(result.Missing, outcome)
			}
		}
	}
	if expectedBase != "" || expectedHead != "" {
		current, err := c.FetchPull(ctx, installationID, owner, repo, number)
		if err != nil {
			return nil, err
		}
		if (expectedHead != "" && current.HeadSHA != expectedHead) ||
			(expectedBase != "" && current.BaseSHA != expectedBase) ||
			current.State != "open" || current.Draft {
			return nil, ErrPullChanged
		}
	}
	result.Patch = []byte(patch.String())
	result.Complete = len(result.Missing) == 0
	return result, nil
}

var _ forge.PartialPatchForge = (*Client)(nil)
