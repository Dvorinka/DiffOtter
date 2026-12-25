package changestack

import (
	"fmt"
	"go/ast"
	"go/token"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

type goSymbolFileWork struct {
	path   string
	file   patch.File
	hunks  []int
	result []goSymbolHunkResult
}

type goSymbolHunkResult struct {
	symbols     []review.ChangeGoSymbol
	unparseable *review.ChangeUnparseableHunk
}

// extractGoSymbols detects changed Go declarations on added new-side lines of
// visible hunks. Each hunk is parsed as Go source (raw, with a package
// clause, or wrapped in a function body); hunks that parse yield AST-based
// symbols, hunks that do not parse fall back to declaration patterns and are
// recorded explicitly when nothing could be determined. Parsing runs across
// files in parallel; caps and merging stay strictly sequential in input order.
func extractGoSymbols(parsed []patch.File, stack *review.ChangeStack, cache *GoParseCache) review.ChangeGoSymbolImpact {
	impact := review.ChangeGoSymbolImpact{
		Status:      review.ChangeAnalysisOK,
		Symbols:     []review.ChangeGoSymbol{},
		Unparseable: []review.ChangeUnparseableHunk{},
	}
	var reasons []string
	seenSymbols := map[string]struct{}{}

	// First pass: apply file caps and collect parse work in deterministic
	// input order.
	var work []*goSymbolFileWork
	for _, pf := range parsed {
		p := displayPath(pf)
		if !strings.HasSuffix(strings.ToLower(p), ".go") || pf.Binary {
			continue
		}
		if pf.Path == "" {
			// Deleted Go file: no new-side hunks exist.
			impact.DeletedFilesSkipped++
			continue
		}
		if impact.FilesScanned >= review.MaxChangeGoSymbolFiles {
			impact.Truncated = true
			reasons = append(reasons, fmt.Sprintf("Go symbol scan capped at %d files", review.MaxChangeGoSymbolFiles))
			break
		}
		hasNewSide := false
		for _, h := range pf.Hunks {
			if h.NewCount > 0 {
				hasNewSide = true
				break
			}
		}
		if !hasNewSide {
			impact.DeletedFilesSkipped++
			continue
		}
		impact.FilesScanned++
		w := &goSymbolFileWork{path: p, file: pf}
		for hi := range pf.Hunks {
			if pf.Hunks[hi].NewCount > 0 {
				w.hunks = append(w.hunks, hi)
			}
		}
		w.result = make([]goSymbolHunkResult, len(w.hunks))
		work = append(work, w)
	}

	// Parse files concurrently; each work item writes only its own row.
	if len(work) > 1 {
		workers := runtime.GOMAXPROCS(0)
		if workers > len(work) {
			workers = len(work)
		}
		if workers > 8 {
			workers = 8
		}
		jobs := make(chan int, len(work))
		for i := range work {
			jobs <- i
		}
		close(jobs)
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for idx := range jobs {
					w := work[idx]
					for k, hi := range w.hunks {
						syms, unparseable := extractHunkSymbols(w.path, &w.file.Hunks[hi], cache)
						w.result[k] = goSymbolHunkResult{symbols: syms, unparseable: unparseable}
					}
				}
			}()
		}
		wg.Wait()
	} else if len(work) == 1 {
		w := work[0]
		for k, hi := range w.hunks {
			syms, unparseable := extractHunkSymbols(w.path, &w.file.Hunks[hi], cache)
			w.result[k] = goSymbolHunkResult{symbols: syms, unparseable: unparseable}
		}
	}

	// Merge in the original sequential order so caps, duplicate filtering and
	// truncation reasons stay byte-identical.
	for _, w := range work {
		fileSymbols := 0
		for _, res := range w.result {
			for _, s := range res.symbols {
				if fileSymbols >= review.MaxChangeGoSymbolsPerFile || len(impact.Symbols) >= review.MaxChangeGoSymbols {
					impact.Truncated = true
					reasons = append(reasons, fmt.Sprintf("Go symbol list capped at %d entries", review.MaxChangeGoSymbols))
					break
				}
				key := fmt.Sprintf("%s|%s|%s|%d", s.Path, s.Kind, s.Name, s.Line)
				if _, dup := seenSymbols[key]; dup {
					continue
				}
				seenSymbols[key] = struct{}{}
				impact.Symbols = append(impact.Symbols, s)
				fileSymbols++
			}
			if res.unparseable != nil {
				if len(impact.Unparseable) >= review.MaxChangeUnparseableHunks {
					impact.Truncated = true
					reasons = append(reasons, fmt.Sprintf("unparseable hunk list capped at %d entries", review.MaxChangeUnparseableHunks))
					continue
				}
				impact.Unparseable = append(impact.Unparseable, *res.unparseable)
			}
		}
	}

	if len(reasons) > 0 {
		impact.Status = review.ChangeAnalysisPartial
		impact.Reason = strings.Join(boundReasons(reasons), "; ")
		for _, r := range boundReasons(reasons) {
			addTruncation(stack, "go symbols: "+r)
		}
	}
	if len(impact.Unparseable) > 0 && impact.Status == review.ChangeAnalysisOK {
		impact.Status = review.ChangeAnalysisPartial
		impact.Reason = fmt.Sprintf("%d hunk(s) could not be fully parsed; see unparseable records", len(impact.Unparseable))
	}
	if impact.FilesScanned == 0 && impact.DeletedFilesSkipped == 0 {
		impact.Reason = "no Go files changed in this diff"
	} else if impact.FilesScanned == 0 && impact.DeletedFilesSkipped > 0 {
		impact.Reason = fmt.Sprintf("only deleted Go file(s) changed (%d); removed declarations are not enumerated", impact.DeletedFilesSkipped)
	}
	// Deterministic symbol order: path, line, kind, name.
	sortSymbols(impact.Symbols)
	return impact
}

// hunkNewSide holds the new-side visible lines of one hunk with the mapping
// from synthetic parse line to real new-side line, plus the added-line set.
type hunkNewSide struct {
	lines    []string
	kinds    []string
	lineMap  map[int]int // synthetic line -> real new-side line
	addedSet map[int]bool
}

func newSideOf(h *patch.Hunk) hunkNewSide {
	capN := len(h.Lines)
	ns := hunkNewSide{
		lines:    make([]string, 0, capN),
		kinds:    make([]string, 0, capN),
		lineMap:  make(map[int]int, capN),
		addedSet: make(map[int]bool, capN),
	}
	for _, hl := range h.Lines {
		if hl.Kind == "delete" || hl.NewLine <= 0 {
			continue
		}
		ns.lines = append(ns.lines, hl.Text)
		ns.kinds = append(ns.kinds, hl.Kind)
		ns.lineMap[len(ns.lines)] = hl.NewLine
		if hl.Kind == "add" {
			ns.addedSet[hl.NewLine] = true
		}
	}
	return ns
}

// maxTrimContextClosers bounds the parse-recovery attempts that drop trailing
// context-only closer lines (never added lines) when a hunk shows the end of
// an enclosing function and the function-body wrapper would be unbalanced.
const maxTrimContextClosers = 3

// isCloserLine reports whether a trimmed line is a bare closing token.
func hasPackageClause(lines []string) bool {
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "package ") || trimmed == "package" {
			return true
		}
	}
	return false
}

func isCloserLine(trimmed string) bool {
	switch trimmed {
	case "}", ")", "]", "},", "),", "],":
		return true
	}
	return false
}

// extractHunkSymbols extracts changed declarations from one hunk. It returns
// the symbols found and, when the hunk could not be fully analysed, an
// explicit unparseable record.
func extractHunkSymbols(path string, h *patch.Hunk, cache *GoParseCache) ([]review.ChangeGoSymbol, *review.ChangeUnparseableHunk) {
	ns := newSideOf(h)
	if len(ns.lines) == 0 {
		return nil, nil
	}
	header := h.Header
	if len(header) > review.MaxChangeHunkHeaderBytes {
		header = header[:review.MaxChangeHunkHeaderBytes]
	}

	// Parse attempts, in order: raw snippet, package-clause prefix, function
	// body wrap, then bounded recovery wraps that drop trailing context-only
	// closer lines (a hunk showing the end of an enclosing function otherwise
	// unbalances the wrapper). Added lines are never dropped.
	attempts := make([]struct {
		prefix string
		suffix string
		shift  int
		trim   int
	}, 0, 7)
	// A raw snippet only parses when it carries a package clause; skip the
	// guaranteed-failing raw attempt for ordinary partial hunks.
	if hasPackageClause(ns.lines) {
		attempts = append(attempts, struct {
			prefix string
			suffix string
			shift  int
			trim   int
		}{"", "", 0, 0})
	}
	attempts = append(attempts,
		struct {
			prefix string
			suffix string
			shift  int
			trim   int
		}{"package " + SyntheticParsePackage + "\n", "", 1, 0},
		struct {
			prefix string
			suffix string
			shift  int
			trim   int
		}{"package " + SyntheticParsePackage + "\nfunc _() {\n", "}\n", 2, 0},
	)
	for trim := 1; trim <= maxTrimContextClosers; trim++ {
		if len(ns.lines)-trim < 1 {
			break
		}
		ok := true
		for k := len(ns.lines) - trim; k < len(ns.lines); k++ {
			if ns.kinds[k] != "context" || !isCloserLine(strings.TrimSpace(ns.lines[k])) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		attempts = append(attempts, struct {
			prefix string
			suffix string
			shift  int
			trim   int
		}{"package " + SyntheticParsePackage + "\nfunc _() {\n", "}\n", 2, trim})
	}
	for _, attempt := range attempts {
		kept := ns.lines
		if attempt.trim > 0 {
			kept = ns.lines[:len(ns.lines)-attempt.trim]
		}
		src := attempt.prefix + strings.Join(kept, "\n") + "\n" + attempt.suffix
		fset, f, ok := cache.Parse(src)
		if !ok {
			continue
		}
		lineMap := ns.lineMap
		if attempt.shift != 0 || attempt.trim != 0 {
			lineMap = make(map[int]int, len(kept))
			for synth, real := range ns.lineMap {
				if synth > len(kept) {
					continue
				}
				lineMap[synth+attempt.shift] = real
			}
		}
		syms := collectASTSymbols(fset, f, lineMap, ns.addedSet, path)
		return syms, nil
	}

	// Pattern fallback on added lines only.
	syms := patternSymbols(path, ns)
	if len(syms) > 0 {
		return syms, &review.ChangeUnparseableHunk{
			Path:   path,
			Hunk:   header,
			Reason: "new-side hunk lines do not parse as Go source; declarations were detected by patterns only (partial analysis)",
		}
	}
	return nil, &review.ChangeUnparseableHunk{
		Path:   path,
		Hunk:   header,
		Reason: "new-side hunk lines do not parse as Go source and no declaration pattern matched on added lines; hunk skipped",
	}
}

// collectASTSymbols walks a parsed snippet and records declarations whose
// position maps to an added new-side line.
func collectASTSymbols(fset *token.FileSet, f *ast.File, lineMap map[int]int, addedSet map[int]bool, path string) []review.ChangeGoSymbol {
	mapLine := func(pos token.Pos) int {
		p := fset.Position(pos)
		if real, ok := lineMap[p.Line]; ok {
			return real
		}
		return 0
	}
	var out []review.ChangeGoSymbol
	add := func(name, kind, receiver string, pos token.Pos) {
		line := mapLine(pos)
		if line <= 0 || !addedSet[line] {
			return
		}
		out = append(out, review.ChangeGoSymbol{
			Path:     path,
			Name:     name,
			Kind:     kind,
			Exported: isExportedName(name),
			Line:     line,
			Receiver: receiver,
			Source:   "ast",
		})
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.FuncDecl:
			kind := "func"
			receiver := ""
			if node.Recv != nil && len(node.Recv.List) > 0 {
				kind = "method"
				receiver = receiverString(node.Recv.List[0].Type)
			}
			add(node.Name.Name, kind, receiver, node.Pos())
			// Do not descend into the body: nested declarations are
			// collected via GenDecl below.
			return true
		case *ast.GenDecl:
			for _, spec := range node.Specs {
				switch sp := spec.(type) {
				case *ast.TypeSpec:
					add(sp.Name.Name, "type", "", sp.Pos())
				case *ast.ValueSpec:
					kind := "var"
					if node.Tok == token.CONST {
						kind = "const"
					}
					for _, name := range sp.Names {
						add(name.Name, kind, "", sp.Pos())
					}
				}
			}
		}
		return true
	})
	return out
}

// receiverString renders a method receiver type expression.
func receiverString(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return "*" + receiverString(t.X)
	case *ast.IndexExpr:
		return receiverString(t.X) + "[...]"
	case *ast.IndexListExpr:
		return receiverString(t.X) + "[...]"
	case *ast.SelectorExpr:
		return receiverString(t.X) + "." + t.Sel.Name
	}
	return ""
}

// isExportedName reports whether a Go identifier is exported.
func isExportedName(name string) bool {
	r, _ := utf8.DecodeRuneInString(name)
	return unicode.IsUpper(r)
}

var (
	funcPattern  = regexp.MustCompile(`^func\s+(?:\(([^)]*)\)\s*)?([A-Za-z_][A-Za-z0-9_]*)`)
	typePattern  = regexp.MustCompile(`^type\s+([A-Za-z_][A-Za-z0-9_]*)`)
	valuePattern = regexp.MustCompile(`^(var|const)\s+([A-Za-z_][A-Za-z0-9_]*)`)
)

// patternSymbols detects declarations on added lines when the hunk does not
// parse as Go source.
func patternSymbols(path string, ns hunkNewSide) []review.ChangeGoSymbol {
	var out []review.ChangeGoSymbol
	for synth, text := range ns.lines {
		real := ns.lineMap[synth+1]
		if !ns.addedSet[real] {
			continue
		}
		trimmed := strings.TrimSpace(text)
		if m := funcPattern.FindStringSubmatch(trimmed); m != nil {
			kind := "func"
			receiver := ""
			if m[1] != "" {
				kind = "method"
				receiver = strings.TrimSpace(m[1])
				// Keep only the type part of "name *Type" receivers.
				fields := strings.Fields(receiver)
				receiver = fields[len(fields)-1]
			}
			out = append(out, review.ChangeGoSymbol{
				Path: path, Name: m[2], Kind: kind, Exported: isExportedName(m[2]),
				Line: real, Receiver: receiver, Source: "pattern",
			})
			continue
		}
		if m := typePattern.FindStringSubmatch(trimmed); m != nil {
			out = append(out, review.ChangeGoSymbol{
				Path: path, Name: m[1], Kind: "type", Exported: isExportedName(m[1]),
				Line: real, Source: "pattern",
			})
			continue
		}
		if m := valuePattern.FindStringSubmatch(trimmed); m != nil {
			out = append(out, review.ChangeGoSymbol{
				Path: path, Name: m[2], Kind: m[1], Exported: isExportedName(m[2]),
				Line: real, Source: "pattern",
			})
		}
	}
	return out
}

// sortSymbols orders symbols deterministically by path, line, kind, name.
func sortSymbols(symbols []review.ChangeGoSymbol) {
	sort.Slice(symbols, func(i, j int) bool { return symbolLess(symbols[i], symbols[j]) })
}

func symbolLess(a, b review.ChangeGoSymbol) bool {
	if a.Path != b.Path {
		return a.Path < b.Path
	}
	if a.Line != b.Line {
		return a.Line < b.Line
	}
	if a.Kind != b.Kind {
		return a.Kind < b.Kind
	}
	return a.Name < b.Name
}
