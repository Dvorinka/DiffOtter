// Package fixpr applies DiffOtter deterministic fix suggestions to file
// content and builds the bounded title/body of an automatic fix pull request.
// It never writes to a forge; callers hand the applied files to a forge
// client that enforces publishing gates.
package fixpr

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// MaxHunks bounds the hunks accepted from one suggestion diff.
const MaxHunks = 4

// MaxDiffBytes and MaxDiffLines bound one suggestion diff before parsing so
// malformed or oversized stored rows cannot exhaust memory or CPU.
const (
	MaxDiffBytes = 64 * 1024
	MaxDiffLines = 512
	MaxLineNo    = 10_000_000
)

// Hunk is one parsed unified diff hunk.
type Hunk struct {
	OldStart int
	OldCount int
	NewStart int
	NewCount int
	Lines    []HunkLine
}

// HunkLine is one line inside a hunk: ' ' context, '-' delete, '+' add.
type HunkLine struct {
	Kind byte
	Text string
}

// Edit is one independent suggestion applied atomically with its siblings for
// the same file. Key is an opaque caller identifier returned in the result;
// Path must match the target path; Diff is one single-file unified diff.
type Edit struct {
	Key  string
	Path string
	Diff string
}

// Conflict reports why one suggestion could not be applied atomically. Key is
// the caller's Edit.Key; Reason is bounded and safe to show in a PR body.
type Conflict struct {
	Key    string
	Reason string
}

// AtomicResult is the outcome of applying a group of suggestions from one
// common base file. Applied holds the keys of suggestions included in Content;
// Conflicts holds suggestions skipped because they were stale, malformed,
// path-mismatched, no-ops, or overlapped an already accepted suggestion.
type AtomicResult struct {
	Content   []byte
	Applied   []string
	Conflicts []Conflict
}

// ParseDiff parses a single-file unified diff with one or more hunks. It
// rejects multi-file diffs, binary markers, oversized input, header injection
// and unsafe paths.
func ParseDiff(diff string) ([]Hunk, error) {
	_, hunks, err := parseDiff(diff)
	return hunks, err
}

func parseDiff(diff string) (path string, hunks []Hunk, err error) {
	if len(diff) > MaxDiffBytes {
		return "", nil, fmt.Errorf("suggestion diff is %d bytes (limit %d)", len(diff), MaxDiffBytes)
	}
	if strings.ContainsRune(diff, '\x00') {
		return "", nil, errors.New("suggestion diff contains a NUL byte")
	}
	// Normalize CRLF diff output while preserving the target file's own line
	// ending style when Apply writes the result.
	diff = strings.ReplaceAll(diff, "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(diff, "\n"), "\n")
	if len(lines) < 3 {
		return "", nil, errors.New("suggestion diff is too short")
	}
	if len(lines) > MaxDiffLines {
		return "", nil, fmt.Errorf("suggestion diff has %d lines (limit %d)", len(lines), MaxDiffLines)
	}
	if !strings.HasPrefix(lines[0], "--- a/") || !strings.HasPrefix(lines[1], "+++ b/") {
		return "", nil, errors.New("suggestion diff must start with --- a/ and +++ b/ headers")
	}
	oldPath := strings.TrimPrefix(lines[0], "--- a/")
	newPath := strings.TrimPrefix(lines[1], "+++ b/")
	if oldPath != newPath {
		return "", nil, errors.New("suggestion diff headers name different files")
	}
	if err := validateRepoPath(oldPath); err != nil {
		return "", nil, err
	}
	for _, raw := range lines[2:] {
		if strings.HasPrefix(raw, "@@ ") {
			if len(hunks) >= MaxHunks {
				return "", nil, fmt.Errorf("suggestion diff has more than %d hunks", MaxHunks)
			}
			os, oc, ns, nc, err := parseHunkHeader(raw)
			if err != nil {
				return "", nil, err
			}
			hunks = append(hunks, Hunk{OldStart: os, OldCount: oc, NewStart: ns, NewCount: nc})
			continue
		}
		if len(hunks) == 0 {
			return "", nil, errors.New("suggestion diff has content before its first hunk")
		}
		if strings.HasPrefix(raw, "--- ") || strings.HasPrefix(raw, "+++ ") || strings.HasPrefix(raw, "diff --git") {
			return "", nil, errors.New("suggestion diff contains another file header")
		}
		// Empty lines inside a hunk are accepted as empty context lines for
		// compatibility with diffs whose trailing spaces were stripped.
		if raw == "" {
			hunks[len(hunks)-1].Lines = append(hunks[len(hunks)-1].Lines, HunkLine{Kind: ' ', Text: ""})
			continue
		}
		kind := raw[0]
		if kind != ' ' && kind != '-' && kind != '+' {
			return "", nil, fmt.Errorf("suggestion diff has unsupported line prefix %q", kind)
		}
		hunks[len(hunks)-1].Lines = append(hunks[len(hunks)-1].Lines, HunkLine{Kind: kind, Text: raw[1:]})
	}
	if len(hunks) == 0 {
		return "", nil, errors.New("suggestion diff has no hunks")
	}
	for _, h := range hunks {
		oldN, newN := h.counts()
		if oldN != h.OldCount || newN != h.NewCount {
			return "", nil, fmt.Errorf("suggestion diff hunk counts do not match (%d/%d vs claimed %d/%d)", oldN, newN, h.OldCount, h.NewCount)
		}
	}
	// Hunks must be ordered and disjoint within one single-file diff.
	for i := 1; i < len(hunks); i++ {
		prev, cur := hunks[i-1], hunks[i]
		prevEnd := prev.OldStart + prev.OldCount
		if prev.OldCount > 0 {
			prevEnd = prev.OldStart - 1 + prev.OldCount
		}
		curStart := cur.OldStart
		if cur.OldCount > 0 {
			curStart = cur.OldStart - 1
		}
		if curStart < prevEnd {
			return "", nil, errors.New("suggestion diff hunks overlap or are out of order")
		}
	}
	return oldPath, hunks, nil
}

func (h Hunk) counts() (oldN, newN int) {
	for _, l := range h.Lines {
		switch l.Kind {
		case ' ':
			oldN++
			newN++
		case '-':
			oldN++
		case '+':
			newN++
		}
	}
	return oldN, newN
}

func parseHunkHeader(line string) (os, oc, ns, nc int, err error) {
	// @@ -oldStart[,oldCount] +newStart[,newCount] @@ optional section
	rest := strings.TrimPrefix(line, "@@ ")
	end := strings.Index(rest, " @@")
	if end < 0 {
		return 0, 0, 0, 0, errors.New("malformed hunk header")
	}
	fields := strings.Fields(rest[:end])
	if len(fields) != 2 {
		return 0, 0, 0, 0, errors.New("malformed hunk header ranges")
	}
	os, oc, err = parseHunkRange(fields[0], '-')
	if err != nil {
		return 0, 0, 0, 0, fmt.Errorf("malformed old range in hunk header: %w", err)
	}
	ns, nc, err = parseHunkRange(fields[1], '+')
	if err != nil {
		return 0, 0, 0, 0, fmt.Errorf("malformed new range in hunk header: %w", err)
	}
	if os < 0 || ns < 0 || oc < 0 || nc < 0 || os > MaxLineNo || ns > MaxLineNo || oc > MaxLineNo || nc > MaxLineNo {
		return 0, 0, 0, 0, errors.New("hunk header ranges out of bounds")
	}
	if (oc == 0 && os != 0 && os < 1) || (oc > 0 && os < 1) || (nc == 0 && ns != 0 && ns < 1) || (nc > 0 && ns < 1) {
		return 0, 0, 0, 0, errors.New("hunk header ranges out of bounds")
	}
	return os, oc, ns, nc, nil
}

func parseHunkRange(field string, prefix byte) (start, count int, err error) {
	if field == "" || field[0] != prefix {
		return 0, 0, errors.New("range prefix is missing")
	}
	body := field[1:]
	parts := strings.Split(body, ",")
	if len(parts) > 2 || len(parts) == 0 || parts[0] == "" {
		return 0, 0, errors.New("range syntax is invalid")
	}
	start, err = strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, err
	}
	count = 1
	if len(parts) == 2 {
		if parts[1] == "" {
			return 0, 0, errors.New("range count is empty")
		}
		count, err = strconv.Atoi(parts[1])
		if err != nil {
			return 0, 0, err
		}
	}
	return start, count, nil
}

func validateRepoPath(path string) error {
	if path == "" {
		return errors.New("suggestion path is required")
	}
	if len(path) > 512 {
		return fmt.Errorf("suggestion path exceeds 512 bytes")
	}
	if strings.HasPrefix(path, "/") || strings.Contains(path, "\\") {
		return fmt.Errorf("suggestion path %q is not a safe repository-relative path", path)
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return fmt.Errorf("suggestion path %q is not a safe repository-relative path", path)
		}
	}
	for _, r := range path {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("suggestion path contains control characters")
		}
	}
	return nil
}

// Apply applies every hunk in diff to content. Hunks must match the head file
// at their declared anchor; mismatch returns an error so callers can skip that
// suggestion instead of corrupting the file. The content's line ending style
// is preserved.
func Apply(content []byte, diff string) ([]byte, error) {
	_, hunks, err := parseDiff(diff)
	if err != nil {
		return nil, err
	}
	edits, conflictReason := collectHunks(hunks, content)
	if conflictReason != "" {
		return nil, errors.New(conflictReason)
	}
	if len(edits) == 0 {
		return nil, errors.New("suggestion makes no changes")
	}
	out, _ := applyLineEdits(content, edits)
	return out, nil
}

// ApplyForPath applies one suggestion only when its diff headers name path.
func ApplyForPath(content []byte, path, diff string) ([]byte, error) {
	if err := validateRepoPath(path); err != nil {
		return nil, err
	}
	gotPath, hunks, err := parseDiff(diff)
	if err != nil {
		return nil, err
	}
	if gotPath != path {
		return nil, fmt.Errorf("suggestion path %q does not match target path %q", gotPath, path)
	}
	edits, conflictReason := collectHunks(hunks, content)
	if conflictReason != "" {
		return nil, errors.New(conflictReason)
	}
	if len(edits) == 0 {
		return nil, errors.New("suggestion makes no changes")
	}
	out, _ := applyLineEdits(content, edits)
	return out, nil
}

type lineEdit struct {
	key     string
	start   int // 0-based index in base lines (inclusive)
	end     int // 0-based index in base lines (exclusive)
	replace []string
}

// ApplyAtomic applies independent suggestions for one path from one common
// base. All non-conflicting suggestions are applied together, preserving
// adjacent/overlapping context edits; conflicting, stale, malformed or
// path-mismatched suggestions are skipped and reported in Conflicts.
func ApplyAtomic(content []byte, path string, edits []Edit) AtomicResult {
	result := AtomicResult{Content: content}
	if err := validateRepoPath(path); err != nil {
		for _, e := range edits {
			result.Conflicts = append(result.Conflicts, Conflict{Key: e.Key, Reason: err.Error()})
		}
		return result
	}
	baseLines, crlf := splitContent(content)
	accepted := make([]lineEdit, 0, len(edits))
	for _, e := range edits {
		if e.Path != "" && e.Path != path {
			result.Conflicts = append(result.Conflicts, Conflict{Key: e.Key, Reason: fmt.Sprintf("suggestion path %q does not match target path %q", e.Path, path)})
			continue
		}
		gotPath, hunks, err := parseDiff(e.Diff)
		if err != nil {
			result.Conflicts = append(result.Conflicts, Conflict{Key: e.Key, Reason: "invalid suggestion diff: " + err.Error()})
			continue
		}
		if gotPath != path {
			result.Conflicts = append(result.Conflicts, Conflict{Key: e.Key, Reason: fmt.Sprintf("suggestion diff path %q does not match target path %q", gotPath, path)})
			continue
		}
		candidate, reason := collectHunksWithLines(hunks, baseLines)
		if reason != "" {
			result.Conflicts = append(result.Conflicts, Conflict{Key: e.Key, Reason: reason})
			continue
		}
		for i := range candidate {
			candidate[i].key = e.Key
		}
		// A single suggestion can contain overlapping hunks; reject it whole.
		if reason := checkInternalOverlaps(candidate); reason != "" {
			result.Conflicts = append(result.Conflicts, Conflict{Key: e.Key, Reason: reason})
			continue
		}
		if reason := checkOverlaps(candidate, accepted); reason != "" {
			result.Conflicts = append(result.Conflicts, Conflict{Key: e.Key, Reason: reason})
			continue
		}
		accepted = append(accepted, candidate...)
		result.Applied = append(result.Applied, e.Key)
	}
	if len(accepted) == 0 {
		return result
	}
	sort.SliceStable(accepted, func(i, j int) bool {
		if accepted[i].start != accepted[j].start {
			return accepted[i].start < accepted[j].start
		}
		if accepted[i].end != accepted[j].end {
			return accepted[i].end < accepted[j].end
		}
		return accepted[i].key < accepted[j].key
	})
	lines := baseLines
	var out []string
	cursor := 0
	for _, edit := range accepted {
		if edit.start < cursor {
			// Should be unreachable after overlap validation.
			continue
		}
		out = append(out, lines[cursor:edit.start]...)
		out = append(out, edit.replace...)
		cursor = edit.end
	}
	out = append(out, lines[cursor:]...)
	return AtomicResult{
		Content:   joinContent(out, crlf),
		Applied:   result.Applied,
		Conflicts: result.Conflicts,
	}
}

func checkInternalOverlaps(candidate []lineEdit) string {
	for i := 0; i < len(candidate); i++ {
		for j := i + 1; j < len(candidate); j++ {
			if editsOverlap(candidate[i], candidate[j]) {
				return "suggestion contains overlapping hunks"
			}
		}
	}
	return ""
}

func checkOverlaps(candidate, accepted []lineEdit) string {
	for _, c := range candidate {
		for _, a := range accepted {
			if editsOverlap(c, a) {
				line := c.start + 1
				if a.start > c.start {
					line = a.start + 1
				}
				if c.start == c.end && a.start == a.end && c.start == a.start {
					line = c.start
				}
				if line < 1 {
					line = 1
				}
				return fmt.Sprintf("conflicts with another suggestion near line %d", line)
			}
		}
	}
	return ""
}

func editsOverlap(a, b lineEdit) bool {
	aInsert := a.start == a.end
	bInsert := b.start == b.end
	if aInsert && bInsert {
		return a.start == b.start
	}
	if aInsert {
		return b.start <= a.start && a.start <= b.end
	}
	if bInsert {
		return a.start <= b.start && b.start <= a.end
	}
	return a.start < b.end && b.start < a.end
}

// collectHunks validates all hunks against content and returns only the
// changed-line runs, not the surrounding context, so adjacent suggestions do
// not overlap merely because their context windows do.
func collectHunks(hunks []Hunk, content []byte) ([]lineEdit, string) {
	lines, _ := splitContent(content)
	return collectHunksWithLines(hunks, lines)
}

func collectHunksWithLines(hunks []Hunk, baseLines []string) ([]lineEdit, string) {
	var edits []lineEdit
	for _, h := range hunks {
		var oldLines []string
		for _, l := range h.Lines {
			if l.Kind == ' ' || l.Kind == '-' {
				oldLines = append(oldLines, l.Text)
			}
		}
		start := h.OldStart - 1
		if h.OldCount == 0 {
			start = h.OldStart
		}
		if start < 0 || start > len(baseLines) {
			return nil, fmt.Sprintf("suggestion no longer matches the head file near line %d", maxInt(1, h.OldStart))
		}
		end := start + len(oldLines)
		if end > len(baseLines) {
			return nil, fmt.Sprintf("suggestion no longer matches the head file near line %d", maxInt(1, h.OldStart))
		}
		for i, want := range oldLines {
			if baseLines[start+i] != want {
				return nil, fmt.Sprintf("suggestion no longer matches the head file near line %d", maxInt(1, h.OldStart))
			}
		}
		// Walk the hunk and extract contiguous changed runs relative to the
		// common base line indexes.
		oldIdx := start
		runStart := -1
		runEnd := -1
		var replacement []string
		flush := func() {
			if runStart < 0 {
				return
			}
			if !stringSlicesEqual(baseLines[runStart:runEnd], replacement) {
				edits = append(edits, lineEdit{start: runStart, end: runEnd, replace: append([]string(nil), replacement...)})
			}
			runStart, runEnd = -1, -1
			replacement = nil
		}
		for _, l := range h.Lines {
			switch l.Kind {
			case ' ':
				flush()
				oldIdx++
			case '-':
				if runStart < 0 {
					runStart = oldIdx
					runEnd = oldIdx
				}
				oldIdx++
				runEnd = oldIdx
			case '+':
				if runStart < 0 {
					runStart = oldIdx
					runEnd = oldIdx
				}
				replacement = append(replacement, l.Text)
			}
		}
		flush()
	}
	if len(edits) == 0 {
		return nil, "suggestion makes no changes"
	}
	return edits, ""
}

func splitContent(content []byte) ([]string, bool) {
	text := string(content)
	crlf := strings.Contains(text, "\r\n")
	if crlf {
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	return strings.Split(text, "\n"), crlf
}

func joinContent(lines []string, crlf bool) []byte {
	text := strings.Join(lines, "\n")
	if crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	return []byte(text)
}

func applyLineEdits(content []byte, edits []lineEdit) ([]byte, bool) {
	lines, crlf := splitContent(content)
	sort.SliceStable(edits, func(i, j int) bool {
		if edits[i].start != edits[j].start {
			return edits[i].start < edits[j].start
		}
		return edits[i].end < edits[j].end
	})
	var out []string
	cursor := 0
	for _, edit := range edits {
		if edit.start < cursor {
			continue
		}
		out = append(out, lines[cursor:edit.start]...)
		out = append(out, edit.replace...)
		cursor = edit.end
	}
	out = append(out, lines[cursor:]...)
	return joinContent(out, crlf), true
}

func stringSlicesEqual(a, b []string) bool {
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

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
