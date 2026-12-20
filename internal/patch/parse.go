// Package patch parses unified diffs produced by Git into per-file added lines
// and visible hunk line bounds used by review engines.
package patch

import (
	"bytes"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// Line is one added line on the new side of a patch.
type Line struct {
	Number int
	Text   string
}

// Hunk is the inclusive line range a unified diff hunk shows on each side.
type Hunk struct {
	OldStart int
	OldCount int
	NewStart int
	NewCount int
}

// File describes the added lines and visible line bounds for one changed file.
type File struct {
	Path    string // new-side path, empty when the file was deleted
	OldPath string // old-side path, empty when the file was added
	Added   []Line
	Hunks   []Hunk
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
	lines := bytes.Split(data, []byte("\n"))
	files := make([]File, 0)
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

	for i, raw := range lines {
		if i == len(lines)-1 && len(raw) == 0 {
			break
		}
		line := strings.TrimSuffix(string(raw), "\r")

		if strings.HasPrefix(line, "diff --git ") {
			finish()
			current = &File{}
			continue
		}
		if m := hunkHeader.FindStringSubmatch(line); m != nil {
			if current == nil {
				current = &File{}
			}
			hunk := Hunk{
				OldStart: atoi(m[1]),
				OldCount: 1,
				NewStart: atoi(m[3]),
				NewCount: 1,
			}
			if m[2] != "" {
				hunk.OldCount = atoi(m[2])
			}
			if m[4] != "" {
				hunk.NewCount = atoi(m[4])
			}
			current.Hunks = append(current.Hunks, hunk)
			oldLine = hunk.OldStart
			newLine = hunk.NewStart
			inHunk = true
			continue
		}
		if inHunk {
			if line == "" {
				inHunk = false
				continue
			}
			switch line[0] {
			case '+':
				if current != nil {
					current.Added = append(current.Added, Line{Number: newLine, Text: line[1:]})
				}
				newLine++
			case '-':
				oldLine++
			case ' ':
				oldLine++
				newLine++
			case '\\':
				// "\ No newline at end of file" carries no line number.
			default:
				inHunk = false
			}
			continue
		}

		switch {
		case strings.HasPrefix(line, "--- "):
			path, isNull := parseHeaderPath(line[len("--- "):], 'a')
			if current == nil {
				current = &File{}
			}
			if !isNull {
				current.OldPath = path
			}
		case strings.HasPrefix(line, "+++ "):
			path, isNull := parseHeaderPath(line[len("+++ "):], 'b')
			if current == nil {
				current = &File{}
			}
			if !isNull {
				current.Path = path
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

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
