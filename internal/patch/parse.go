// Package patch parses unified diffs produced by Git into per-file added lines
// and visible hunk line bounds used by review engines.
package patch

import (
	"errors"
	"strconv"
	"strings"
)

// parseHunkHeader parses a unified diff hunk header ("@@ -a[,b] +c[,d] @@...")
// without regular expression overhead.
func parseHunkHeader(line string) (oldStart, oldCount, newStart, newCount int, ok bool) {
	if len(line) < 7 || line[0] != '@' || line[1] != '@' || line[2] != ' ' || line[3] != '-' {
		return 0, 0, 0, 0, false
	}
	i := 4
	oldStart, i, ok = scanDigits(line, i)
	if !ok {
		return 0, 0, 0, 0, false
	}
	oldCount = 1
	if i < len(line) && line[i] == ',' {
		i++
		oldCount, i, ok = scanDigits(line, i)
		if !ok {
			return 0, 0, 0, 0, false
		}
	}
	if i+2 >= len(line) || line[i] != ' ' || line[i+1] != '+' {
		return 0, 0, 0, 0, false
	}
	i += 2
	newStart, i, ok = scanDigits(line, i)
	if !ok {
		return 0, 0, 0, 0, false
	}
	newCount = 1
	if i < len(line) && line[i] == ',' {
		i++
		newCount, i, ok = scanDigits(line, i)
		if !ok {
			return 0, 0, 0, 0, false
		}
	}
	if i+3 > len(line) || line[i] != ' ' || line[i+1] != '@' || line[i+2] != '@' {
		return 0, 0, 0, 0, false
	}
	return oldStart, oldCount, newStart, newCount, true
}

func scanDigits(s string, i int) (int, int, bool) {
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0, i, false
	}
	n, err := strconv.Atoi(s[start:i])
	if err != nil {
		return 0, i, false
	}
	return n, i, true
}

// Line is one added line on the new side of a patch.
type Line struct {
	Number int
	Text   string
}

// HunkLine is one structured line inside a unified diff hunk.
type HunkLine struct {
	Kind    string `json:"kind"`              // "context", "add", or "delete"
	OldLine int    `json:"oldLine,omitempty"` // 0 for added lines
	NewLine int    `json:"newLine,omitempty"` // 0 for deleted lines
	Text    string `json:"text"`
}

// Hunk is the inclusive line range a unified diff hunk shows on each side.
type Hunk struct {
	Header   string     `json:"header,omitempty"`
	OldStart int        `json:"oldStart"`
	OldCount int        `json:"oldCount"`
	NewStart int        `json:"newStart"`
	NewCount int        `json:"newCount"`
	Lines    []HunkLine `json:"lines,omitempty"`
}

// File describes the added lines and visible line bounds for one changed file.
type File struct {
	Path       string // new-side path, empty when the file was deleted
	OldPath    string // old-side path, empty when the file was added
	BinaryPath string // original path recorded from "Binary files a/... and b/... differ"
	Binary     bool
	Deleted    int
	Added      []Line
	Hunks      []Hunk
}

// HasNewRange reports whether start..end is visible in a new-side hunk.
func (f File) HasNewRange(start, end int) bool {
	if start < 1 || end < start {
		return false
	}
	for _, hunk := range f.Hunks {
		if hunk.NewCount > 0 && start >= hunk.NewStart && end < hunk.NewStart+hunk.NewCount {
			return true
		}
	}
	return false
}

// HasOldRange reports whether start..end is visible in an old-side hunk.
func (f File) HasOldRange(start, end int) bool {
	if start < 1 || end < start {
		return false
	}
	for _, hunk := range f.Hunks {
		if hunk.OldCount > 0 && start >= hunk.OldStart && end < hunk.OldStart+hunk.OldCount {
			return true
		}
	}
	return false
}

// Parse parses a unified diff. Binary entries and deleted files have no added lines.
func Parse(data []byte) []File {
	text := string(data)
	files := make([]File, 0, 4)
	var current *File
	inHunk := false
	oldLine, newLine := 0, 0

	finish := func() {
		if current != nil {
			files = append(files, *current)
			current = nil
		}
		inHunk = false
	}

	pos := 0
	n := len(text)
	for pos < n {
		nl := strings.IndexByte(text[pos:], '\n')
		var line string
		if nl < 0 {
			line = text[pos:]
			pos = n
		} else {
			line = text[pos : pos+nl]
			pos += nl + 1
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}

		if len(line) >= 11 && line[0] == 'd' && strings.HasPrefix(line, "diff --git ") {
			finish()
			current = &File{}
			continue
		}
		if len(line) >= 7 && line[0] == '@' {
			if os, oc, ns, nc, ok := parseHunkHeader(line); ok {
				if current == nil {
					current = &File{}
				}
				capLines := oc + nc
				if capLines > 4096 {
					capLines = 4096
				} else if capLines < 0 {
					capLines = 0
				}
				hunk := Hunk{
					Header:   line,
					OldStart: os,
					OldCount: oc,
					NewStart: ns,
					NewCount: nc,
					Lines:    make([]HunkLine, 0, capLines),
				}
				current.Hunks = append(current.Hunks, hunk)
				oldLine = os
				newLine = ns
				inHunk = true
				continue
			}
		}
		if inHunk {
			if line == "" {
				inHunk = false
				continue
			}
			var activeHunk *Hunk
			if current != nil && len(current.Hunks) > 0 {
				activeHunk = &current.Hunks[len(current.Hunks)-1]
			}
			switch line[0] {
			case '+':
				if current != nil {
					current.Added = append(current.Added, Line{Number: newLine, Text: line[1:]})
				}
				if activeHunk != nil {
					activeHunk.Lines = append(activeHunk.Lines, HunkLine{Kind: "add", NewLine: newLine, Text: line[1:]})
				}
				newLine++
			case '-':
				if current != nil {
					current.Deleted++
				}
				if activeHunk != nil {
					activeHunk.Lines = append(activeHunk.Lines, HunkLine{Kind: "delete", OldLine: oldLine, Text: line[1:]})
				}
				oldLine++
			case ' ':
				if activeHunk != nil {
					activeHunk.Lines = append(activeHunk.Lines, HunkLine{Kind: "context", OldLine: oldLine, NewLine: newLine, Text: line[1:]})
				}
				oldLine++
				newLine++
			case '\\':
				// "\ No newline at end of file" carries no line number.
			default:
				inHunk = false
			}
			continue
		}

		if len(line) < 4 {
			continue
		}
		switch line[0] {
		case 'B':
			if strings.HasPrefix(line, "Binary files ") && strings.HasSuffix(line, " differ") {
				if current == nil {
					current = &File{}
				}
				current.Binary = true
				if rest, ok := strings.CutPrefix(line, "Binary files "); ok {
					rest = strings.TrimSuffix(rest, " differ")
					if _, right, ok := strings.Cut(rest, " and "); ok && right != "/dev/null" {
						p, _ := parseHeaderPath(right, 'b')
						current.BinaryPath = p
					}
				}
			}
		case '-':
			if strings.HasPrefix(line, "--- ") {
				path, isNull := parseHeaderPath(line[len("--- "):], 'a')
				if current == nil {
					current = &File{}
				}
				if !isNull {
					current.OldPath = path
				}
			}
		case '+':
			if strings.HasPrefix(line, "+++ ") {
				path, isNull := parseHeaderPath(line[len("+++ "):], 'b')
				if current == nil {
					current = &File{}
				}
				if !isNull {
					current.Path = path
				}
			}
		}
	}
	finish()
	return files
}

func parseHeaderPath(raw string, prefix byte) (string, bool) {
	raw = strings.TrimSuffix(raw, "\r")
	// Git appends a tab to disambiguate header paths containing spaces.
	raw = strings.TrimSuffix(raw, "\t")
	if raw == "/dev/null" {
		return "", true
	}
	if strings.HasPrefix(raw, `"`) {
		if decoded, err := unquoteGitPath(raw); err == nil {
			raw = decoded
		}
	}
	want := string(prefix) + "/"
	if strings.HasPrefix(raw, want) {
		return raw[len(want):], false
	}
	return raw, false
}

// unquoteGitPath decodes Git's C-style quoted path into the original bytes.
func unquoteGitPath(s string) (string, error) {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", errors.New("path is not C-quoted")
	}
	out := make([]byte, 0, len(s)-2)
	end := len(s) - 1
	for i := 1; i < end; {
		c := s[i]
		i++
		if c != '\\' {
			out = append(out, c)
			continue
		}
		if i >= end {
			return "", errors.New("truncated escape in quoted path")
		}
		esc := s[i]
		i++
		switch esc {
		case 'a':
			out = append(out, '\a')
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'v':
			out = append(out, '\v')
		case '\\', '"':
			out = append(out, esc)
		case '0', '1', '2', '3', '4', '5', '6', '7':
			value := int(esc - '0')
			for n := 1; n < 3 && i < end && s[i] >= '0' && s[i] <= '7'; n++ {
				value = value*8 + int(s[i]-'0')
				i++
			}
			out = append(out, byte(value))
		default:
			return "", errors.New("unsupported escape in quoted path")
		}
	}
	return string(out), nil
}
