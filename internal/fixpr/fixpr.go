// Package fixpr applies DiffOtter deterministic fix suggestions to file
// content and builds the bounded title/body of an automatic fix pull request.
// It never writes to a forge; callers hand the applied files to a forge
// client that enforces publishing gates.
package fixpr

import (
	"errors"
	"fmt"
	"strings"
)

// MaxHunks bounds the hunks accepted from one suggestion diff.
const MaxHunks = 4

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

// ParseDiff parses a single-file unified diff with one or more hunks. It
// rejects multi-file diffs, binary markers and header injection.
func ParseDiff(diff string) ([]Hunk, error) {
	lines := strings.Split(strings.TrimRight(diff, "\n"), "\n")
	if len(lines) < 3 {
		return nil, errors.New("suggestion diff is too short")
	}
	if !strings.HasPrefix(lines[0], "--- a/") || !strings.HasPrefix(lines[1], "+++ b/") {
		return nil, errors.New("suggestion diff must start with --- a/ and +++ b/ headers")
	}
	var hunks []Hunk
	var cur *Hunk
	for _, raw := range lines[2:] {
		if strings.HasPrefix(raw, "@@ ") {
			if len(hunks) >= MaxHunks {
				return nil, fmt.Errorf("suggestion diff has more than %d hunks", MaxHunks)
			}
			os, oc, ns, nc, err := parseHunkHeader(raw)
			if err != nil {
				return nil, err
			}
			hunks = append(hunks, Hunk{OldStart: os, OldCount: oc, NewStart: ns, NewCount: nc})
			cur = &hunks[len(hunks)-1]
			continue
		}
		if cur == nil {
			return nil, errors.New("suggestion diff has content before its first hunk")
		}
		if raw == "" {
			return nil, errors.New("suggestion diff contains an empty line outside the hunk grammar")
		}
		kind := raw[0]
		if kind != ' ' && kind != '-' && kind != '+' {
			return nil, fmt.Errorf("suggestion diff has unsupported line prefix %q", kind)
		}
		cur.Lines = append(cur.Lines, HunkLine{Kind: kind, Text: raw[1:]})
	}
	if len(hunks) == 0 {
		return nil, errors.New("suggestion diff has no hunks")
	}
	for _, h := range hunks {
		oldN, newN := h.counts()
		if oldN != h.OldCount || newN != h.NewCount {
			return nil, fmt.Errorf("suggestion diff hunk counts do not match (%d/%d vs claimed %d/%d)", oldN, newN, h.OldCount, h.NewCount)
		}
	}
	return hunks, nil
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
	// @@ -oldStart,oldCount +newStart,newCount @@ optional section
	rest := strings.TrimPrefix(line, "@@ ")
	end := strings.Index(rest, " @@")
	if end < 0 {
		return 0, 0, 0, 0, errors.New("malformed hunk header")
	}
	fields := strings.Fields(rest[:end])
	if len(fields) != 2 {
		return 0, 0, 0, 0, errors.New("malformed hunk header ranges")
	}
	if _, err := fmt.Sscanf(strings.TrimPrefix(fields[0], "-"), "%d,%d", &os, &oc); err != nil {
		return 0, 0, 0, 0, fmt.Errorf("malformed old range in hunk header: %w", err)
	}
	if _, err := fmt.Sscanf(strings.TrimPrefix(fields[1], "+"), "%d,%d", &ns, &nc); err != nil {
		return 0, 0, 0, 0, fmt.Errorf("malformed new range in hunk header: %w", err)
	}
	if os < 1 || ns < 1 || oc < 0 || nc < 0 {
		return 0, 0, 0, 0, errors.New("hunk header ranges out of bounds")
	}
	return os, oc, ns, nc, nil
}

// Apply applies every hunk in diff to content. Hunks must match the current
// file content; mismatch returns an error so callers can skip that suggestion
// instead of corrupting the file.
func Apply(content []byte, diff string) ([]byte, error) {
	hunks, err := ParseDiff(diff)
	if err != nil {
		return nil, err
	}
	text := string(content)
	lines := strings.Split(text, "\n")
	offset := 0
	for _, h := range hunks {
		var oldLines, newLines []string
		for _, l := range h.Lines {
			switch l.Kind {
			case ' ':
				oldLines = append(oldLines, l.Text)
				newLines = append(newLines, l.Text)
			case '-':
				oldLines = append(oldLines, l.Text)
			case '+':
				newLines = append(newLines, l.Text)
			}
		}
		want := h.OldStart - 1 + offset
		idx := locateLines(lines, oldLines, want)
		if idx < 0 {
			return nil, fmt.Errorf("suggestion no longer matches the head file near line %d", h.OldStart)
		}
		next := make([]string, 0, len(lines)-len(oldLines)+len(newLines))
		next = append(next, lines[:idx]...)
		next = append(next, newLines...)
		next = append(next, lines[idx+len(oldLines):]...)
		offset += len(newLines) - len(oldLines)
		lines = next
	}
	return []byte(strings.Join(lines, "\n")), nil
}

// locateLines searches near want (within 40 lines each way, then the whole
// file) for an exact match of oldLines.
func locateLines(lines, oldLines []string, want int) int {
	if len(oldLines) == 0 {
		return -1
	}
	matchAt := func(i int) bool {
		if i < 0 || i+len(oldLines) > len(lines) {
			return false
		}
		for j, l := range oldLines {
			if lines[i+j] != l {
				return false
			}
		}
		return true
	}
	lo := want - 40
	if lo < 0 {
		lo = 0
	}
	hi := want + 40
	if hi > len(lines)-len(oldLines)+1 {
		hi = len(lines) - len(oldLines) + 1
	}
	for i := want; i >= lo; i-- {
		if matchAt(i) {
			return i
		}
	}
	for i := want + 1; i < hi; i++ {
		if matchAt(i) {
			return i
		}
	}
	for i := 0; i < len(lines); i++ {
		if matchAt(i) {
			return i
		}
	}
	return -1
}
