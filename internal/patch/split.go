package patch

import "bytes"

// RawFile is one file section of a unified diff preserved as its exact raw
// bytes. Header covers the "diff --git"/"---"/"+++" metadata lines before the
// first hunk; Hunks contains one raw byte slice per hunk including its "@@"
// header line and body, with original line numbers intact. Raw is the complete
// file section. A file without hunks (for example a pure rename) has
// Header==Raw and no Hunks.
type RawFile struct {
	Raw    []byte
	Header []byte
	Hunks  [][]byte
}

type rawLine struct {
	start int
	end   int
	text  []byte
}

func scanRawLines(data []byte) []rawLine {
	lines := make([]rawLine, 0, bytes.Count(data, []byte{'\n'})+1)
	for pos := 0; pos < len(data); {
		nl := bytes.IndexByte(data[pos:], '\n')
		if nl < 0 {
			lines = append(lines, rawLine{start: pos, end: len(data), text: data[pos:]})
			break
		}
		end := pos + nl + 1
		text := data[pos : pos+nl]
		if len(text) > 0 && text[len(text)-1] == '\r' {
			text = text[:len(text)-1]
		}
		lines = append(lines, rawLine{start: pos, end: end, text: text})
		pos = end
	}
	return lines
}

// SplitRawFiles splits a unified diff into exact per-file raw byte slices.
// Lines before the first "diff --git " header are kept with the first file so
// no input bytes are dropped. The order matches Parse.
func SplitRawFiles(data []byte) []RawFile {
	if len(data) == 0 {
		return nil
	}
	lines := scanRawLines(data)
	starts := make([]int, 0, 4)
	for _, ln := range lines {
		if bytes.HasPrefix(ln.text, []byte("diff --git ")) {
			starts = append(starts, ln.start)
		}
	}
	if len(starts) == 0 {
		return []RawFile{splitRawFile(data)}
	}
	if starts[0] > 0 {
		starts[0] = 0
	}
	files := make([]RawFile, 0, len(starts))
	for i, start := range starts {
		end := len(data)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		files = append(files, splitRawFile(data[start:end]))
	}
	return files
}

func splitRawFile(raw []byte) RawFile {
	lines := scanRawLines(raw)
	hunkStarts := make([]int, 0, 4)
	for _, ln := range lines {
		text := string(ln.text)
		if len(text) >= 3 && text[0] == '@' {
			if _, _, _, _, ok := parseHunkHeader(text); ok {
				hunkStarts = append(hunkStarts, ln.start)
			}
		}
	}
	f := RawFile{Raw: raw}
	if len(hunkStarts) == 0 {
		f.Header = raw
		return f
	}
	f.Header = raw[:hunkStarts[0]]
	f.Hunks = make([][]byte, 0, len(hunkStarts))
	for i, start := range hunkStarts {
		end := len(raw)
		if i+1 < len(hunkStarts) {
			end = hunkStarts[i+1]
		}
		f.Hunks = append(f.Hunks, raw[start:end])
	}
	return f
}
