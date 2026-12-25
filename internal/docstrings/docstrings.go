// Package docstrings generates deterministic, reviewable Go docstring
// suggestions for changed functions. Suggestions are data only for human
// approval: this package never edits files, runs Git, commits or pushes.
package docstrings

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"regexp"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

const contextLines = 3

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})\b`),
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
	regexp.MustCompile(`\b(?:sk|rk)_live_[0-9A-Za-z]{16,}\b`),
	regexp.MustCompile(`\bsk-(?:proj-|ant-)?[A-Za-z0-9_-]{20,}\b`),
	regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`),
	regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
}

// Generate inspects visible new-side Go hunks and returns deterministic
// docstring suggestions for changed top-level functions that have no visible
// doc comment. Only Go files are supported (other languages are not analysed);
// test files are skipped. Output is path/line/symbol sorted and bounded.
func Generate(parsed []patch.File) []review.DocstringSuggestion {
	var out []review.DocstringSuggestion
	seen := map[string]struct{}{}
	for _, file := range parsed {
		if file.Binary || file.Path == "" || !strings.HasSuffix(file.Path, ".go") || strings.HasSuffix(file.Path, "_test.go") {
			continue
		}
		if len(file.Added) == 0 {
			continue
		}
		added := make(map[int]bool, len(file.Added))
		for _, line := range file.Added {
			added[line.Number] = true
		}
		for _, hunk := range file.Hunks {
			for _, decl := range visibleFuncs(file.Path, hunk) {
				if decl.docPresent || !decl.changed(added) {
					continue
				}
				line := decl.declLine
				if line < 1 || !file.HasNewRange(line, line) {
					continue
				}
				doc := buildDocComment(decl.name, decl.signature)
				diff, err := buildInsertionHunk(file, file.Path, line, []string{doc})
				if err != nil {
					continue
				}
				suggestion := review.DocstringSuggestion{
					Title:     fmt.Sprintf("Add Go doc comment for %s", decl.name),
					Summary:   fmt.Sprintf("Changed Go function %s has no visible doc comment; deterministic template derived from its signature.", decl.name),
					Path:      file.Path,
					Side:      review.SideNew,
					StartLine: line,
					EndLine:   line,
					Symbol:    decl.name,
					Language:  "go",
					Signature: decl.signature,
					Docstring: doc,
					Diff:      diff,
				}
				if err := validateSuggestion(suggestion, file); err != nil {
					continue
				}
				key := fmt.Sprintf("%s|%d|%s", file.Path, line, decl.name)
				if _, dup := seen[key]; dup {
					continue
				}
				seen[key] = struct{}{}
				out = append(out, suggestion)
				if len(out) >= review.MaxDocstringSuggestions {
					break
				}
			}
			if len(out) >= review.MaxDocstringSuggestions {
				break
			}
		}
		if len(out) >= review.MaxDocstringSuggestions {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		if out[i].StartLine != out[j].StartLine {
			return out[i].StartLine < out[j].StartLine
		}
		return out[i].Symbol < out[j].Symbol
	})
	if len(out) > review.MaxDocstringSuggestions {
		out = out[:review.MaxDocstringSuggestions]
	}
	return out
}

type funcDecl struct {
	name       string
	signature  string
	declLine   int
	endLine    int
	docPresent bool
}

func (d funcDecl) changed(added map[int]bool) bool {
	for line := range added {
		if line >= d.declLine && line <= d.endLine {
			return true
		}
	}
	return added[d.declLine]
}

// visibleFuncs parses the hunk's new-side lines as a Go snippet and maps AST
// line numbers back to real new-side line numbers. Partial hunks without a
// parseable top-level declaration are skipped rather than guessed.
func visibleFuncs(_ string, hunk patch.Hunk) []funcDecl {
	var lines []string
	var numbers []int
	for _, hl := range hunk.Lines {
		if hl.Kind == "delete" || hl.NewLine <= 0 {
			continue
		}
		lines = append(lines, hl.Text)
		numbers = append(numbers, hl.NewLine)
	}
	if len(lines) == 0 {
		return nil
	}
	lineMap := map[int]int{}
	offset := 0
	if !strings.HasPrefix(strings.TrimSpace(lines[0]), "package ") {
		offset = 1
	}
	var src strings.Builder
	if offset == 1 {
		src.WriteString("package diffotter_hunk\n")
	}
	for i, text := range lines {
		lineMap[i+1+offset] = numbers[i]
		src.WriteString(text)
		src.WriteByte('\n')
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "snippet.go", src.String(), parser.ParseComments)
	if err != nil {
		return nil
	}
	realLine := func(p token.Pos) int {
		if !p.IsValid() {
			return 0
		}
		pos := fset.Position(p)
		if v, ok := lineMap[pos.Line]; ok {
			return v
		}
		return 0
	}
	var out []funcDecl
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name == nil || fn.Name.Name == "" || strings.EqualFold(fn.Name.Name, "init") {
			continue
		}
		start := realLine(fn.Pos())
		end := realLine(fn.End())
		if start <= 0 {
			continue
		}
		if end <= 0 {
			end = start
		}
		sigDecl := *fn
		sigDecl.Body = nil
		sigDecl.Doc = nil
		var sigBuf bytes.Buffer
		if err := printer.Fprint(&sigBuf, fset, &sigDecl); err != nil {
			continue
		}
		signature := strings.TrimSpace(sigBuf.String())
		if len(signature) > review.MaxDocstringSignatureBytes {
			signature = signature[:review.MaxDocstringSignatureBytes]
		}
		out = append(out, funcDecl{
			name:       fn.Name.Name,
			signature:  signature,
			declLine:   start,
			endLine:    end,
			docPresent: fn.Doc != nil,
		})
	}
	return out
}

func buildDocComment(name, signature string) string {
	doc := fmt.Sprintf("// %s documents the function with signature: %s.", name, signature)
	if len(doc) > review.MaxDocstringTextBytes {
		doc = doc[:review.MaxDocstringTextBytes-3] + "..."
	}
	return doc
}

func buildInsertionHunk(file patch.File, path string, line int, inserted []string) (string, error) {
	type numberedLine struct {
		number int
		text   string
	}
	var hunkLines []numberedLine
	found := false
	for _, h := range file.Hunks {
		if h.NewCount == 0 || line < h.NewStart || line >= h.NewStart+h.NewCount {
			continue
		}
		for _, hl := range h.Lines {
			if hl.Kind == "delete" || hl.NewLine <= 0 {
				continue
			}
			hunkLines = append(hunkLines, numberedLine{number: hl.NewLine, text: hl.Text})
			if hl.NewLine == line {
				found = true
			}
		}
		break
	}
	if !found {
		return "", fmt.Errorf("line %d is not a visible new-side line", line)
	}
	target := -1
	for i, l := range hunkLines {
		if l.number == line {
			target = i
			break
		}
	}
	if target < 0 {
		return "", fmt.Errorf("line %d not found", line)
	}
	lo := target - contextLines
	if lo < 0 {
		lo = 0
	}
	hi := target + contextLines + 1
	if hi > len(hunkLines) {
		hi = len(hunkLines)
	}
	window := hunkLines[lo:hi]
	oldStart := window[0].number
	oldCount := len(window)
	newCount := oldCount + len(inserted)
	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n", path)
	fmt.Fprintf(&b, "+++ b/%s\n", path)
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, oldStart, newCount)
	for _, l := range window {
		if l.number == line {
			for _, ins := range inserted {
				fmt.Fprintf(&b, "+%s\n", ins)
			}
		}
		fmt.Fprintf(&b, " %s\n", l.text)
	}
	return b.String(), nil
}

func validateSuggestion(d review.DocstringSuggestion, file patch.File) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if d.Path != file.Path {
		return fmt.Errorf("path mismatch")
	}
	if d.StartLine != d.EndLine || !file.HasNewRange(d.StartLine, d.EndLine) {
		return fmt.Errorf("line not visible")
	}
	if strings.HasPrefix(d.Path, "/") || strings.Contains(d.Path, "..") || strings.Contains(d.Path, "\\") {
		return fmt.Errorf("unsafe path")
	}
	lines := strings.Split(strings.TrimRight(d.Diff, "\n"), "\n")
	if len(lines) < 4 || lines[0] != "--- a/"+d.Path || lines[1] != "+++ b/"+d.Path || !strings.HasPrefix(lines[2], "@@ -") {
		return fmt.Errorf("malformed diff")
	}
	headers := 0
	for _, line := range lines[2:] {
		if strings.HasPrefix(line, "@@") {
			headers++
			continue
		}
		if strings.HasPrefix(line, "diff --git") || strings.HasPrefix(line, "rename ") || strings.HasPrefix(line, "Binary files") {
			return fmt.Errorf("malformed diff header")
		}
		if line == "" {
			continue
		}
		switch line[0] {
		case ' ', '+', '-':
		default:
			return fmt.Errorf("malformed diff line")
		}
	}
	if headers != 1 {
		return fmt.Errorf("expected one hunk")
	}
	for _, field := range []string{d.Title, d.Summary, d.Signature, d.Docstring, d.Diff} {
		for _, re := range secretPatterns {
			if re.MatchString(field) {
				return fmt.Errorf("secret material")
			}
		}
	}
	return nil
}
