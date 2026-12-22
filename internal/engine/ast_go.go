package engine

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

type astCandidate struct {
	line     int
	severity review.Severity
	category string
	message  string
}

func goASTFindings(file patch.File) []astCandidate {
	if !strings.HasSuffix(file.Path, ".go") || len(file.Added) == 0 {
		return nil
	}
	isTest := strings.HasSuffix(file.Path, "_test.go")
	addedSet := make(map[int]bool, len(file.Added))
	for _, line := range file.Added {
		addedSet[line.Number] = true
	}

	var out []astCandidate
	seen := make(map[string]struct{})
	add := func(c astCandidate) {
		if !addedSet[c.line] {
			return
		}
		key := fmt.Sprintf("%s|%s|%d", c.category, c.message, c.line)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, c)
	}

	// Whole-file parse when this is a newly added Go file.
	if file.OldPath == "" && len(file.Hunks) == 1 {
		var src strings.Builder
		lineMap := make(map[int]int, len(file.Hunks[0].Lines))
		synthLine := 0
		for _, hl := range file.Hunks[0].Lines {
			if hl.Kind == "delete" || hl.NewLine <= 0 {
				continue
			}
			synthLine++
			lineMap[synthLine] = hl.NewLine
			src.WriteString(hl.Text)
			src.WriteByte('\n')
		}
		if fset, parsedFile, ok := parseGoSnippet(src.String(), false); ok {
			for _, c := range inspectGoAST(fset, parsedFile, lineMap, isTest) {
				add(c)
			}
			return out
		}
	}

	// Fallback: inspect each hunk wrapped inside a synthetic function body so
	// partial Go diffs still parse cleanly with exact line-number mapping.
	for _, hunk := range file.Hunks {
		var src strings.Builder
		lineMap := make(map[int]int, len(hunk.Lines))
		synthLine := 2 // header lines below
		for _, hl := range hunk.Lines {
			if hl.Kind == "delete" || hl.NewLine <= 0 {
				continue
			}
			synthLine++
			lineMap[synthLine] = hl.NewLine
			src.WriteString(hl.Text)
			src.WriteByte('\n')
		}
		if synthLine == 2 {
			continue
		}
		// Try raw file snippet first in case the hunk contains declarations.
		rawLines := make(map[int]int, len(lineMap))
		for k, v := range lineMap {
			rawLines[k-2] = v
		}
		if fset, parsedFile, ok := parseGoSnippet(src.String(), false); ok {
			for _, c := range inspectGoAST(fset, parsedFile, rawLines, isTest) {
				add(c)
			}
			continue
		}
		if fset, parsedFile, ok := parseGoSnippet(src.String(), true); ok {
			for _, c := range inspectGoAST(fset, parsedFile, lineMap, isTest) {
				add(c)
			}
		}
	}
	return out
}

func parseGoSnippet(body string, wrapFunc bool) (*token.FileSet, *ast.File, bool) {
	src := body
	if wrapFunc {
		src = "package diffotter_hunk\nfunc _() {\n" + body + "}\n"
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "snippet.go", src, 0)
	if err != nil {
		return nil, nil, false
	}
	return fset, f, true
}

func inspectGoAST(fset *token.FileSet, file *ast.File, lineMap map[int]int, isTest bool) []astCandidate {
	var out []astCandidate
	mapLine := func(pos token.Pos) int {
		p := fset.Position(pos)
		if realLine, ok := lineMap[p.Line]; ok {
			return realLine
		}
		return 0
	}

	var walk func(n ast.Node, loopDepth int, hasCtxParam bool)
	walk = func(n ast.Node, loopDepth int, hasCtxParam bool) {
		if n == nil {
			return
		}
		switch node := n.(type) {
		case *ast.FuncDecl:
			fnHasCtx := funcHasContextParam(node.Type)
			if node.Body != nil {
				checkUncheckedRowsErr(node.Body, mapLine, &out)
				ast.Inspect(node.Body, func(child ast.Node) bool {
					if child == node.Body {
						return true
					}
					walk(child, 0, fnHasCtx)
					return false
				})
			}
			return
		case *ast.FuncLit:
			// A defer or time.After inside an anonymous function runs per call,
			// not across the enclosing loop.
			litHasCtx := funcHasContextParam(node.Type)
			if node.Body != nil {
				checkUncheckedRowsErr(node.Body, mapLine, &out)
				ast.Inspect(node.Body, func(child ast.Node) bool {
					if child == node.Body {
						return true
					}
					walk(child, 0, litHasCtx)
					return false
				})
			}
			return
		case *ast.ForStmt:
			if node.Body != nil {
				ast.Inspect(node.Body, func(child ast.Node) bool {
					if child == node.Body {
						return true
					}
					walk(child, loopDepth+1, hasCtxParam)
					return false
				})
			}
			return
		case *ast.RangeStmt:
			if node.Body != nil {
				ast.Inspect(node.Body, func(child ast.Node) bool {
					if child == node.Body {
						return true
					}
					walk(child, loopDepth+1, hasCtxParam)
					return false
				})
			}
			return
		case *ast.DeferStmt:
			if loopDepth > 0 {
				if line := mapLine(node.Pos()); line > 0 {
					out = append(out, astCandidate{
						line:     line,
						severity: review.SeverityWarning,
						category: "correctness",
						message:  "defer inside loop delays cleanup until the enclosing function returns.",
					})
				}
			}
		case *ast.IfStmt:
			if isEmptyErrBranch(node) {
				if line := mapLine(node.Pos()); line > 0 {
					out = append(out, astCandidate{
						line:     line,
						severity: review.SeverityWarning,
						category: "correctness",
						message:  "Empty `if err != nil` branch swallows the error silently.",
					})
				}
			}
		case *ast.CompositeLit:
			if !isTest && isHTTPClientWithoutTimeout(node) {
				if line := mapLine(node.Pos()); line > 0 {
					out = append(out, astCandidate{
						line:     line,
						severity: review.SeverityWarning,
						category: "reliability",
						message:  "http.Client literal omits Timeout; requests can hang indefinitely.",
					})
				}
			}
		case *ast.SelectorExpr:
			if !isTest && isWeakTLSVersion(node) {
				if line := mapLine(node.Pos()); line > 0 {
					out = append(out, astCandidate{
						line:     line,
						severity: review.SeverityWarning,
						category: "security",
						message:  "Weak TLS MinVersion (SSLv3/TLS 1.0/TLS 1.1) allows downgrade attacks; use tls.VersionTLS12 or newer.",
					})
				}
			}
		case *ast.CallExpr:
			if sqlCallDynamicQuery(node) {
				if line := mapLine(node.Pos()); line > 0 {
					out = append(out, astCandidate{
						line:     line,
						severity: review.SeverityError,
						category: "security",
						message:  "SQL query is constructed via string concatenation or fmt.Sprintf; use parameterized arguments.",
					})
				}
			}
			if execShellConcat(node) {
				if line := mapLine(node.Pos()); line > 0 {
					out = append(out, astCandidate{
						line:     line,
						severity: review.SeverityError,
						category: "security",
						message:  "exec.Command invokes a shell with a dynamically concatenated command string; pass direct binary arguments.",
					})
				}
			}
			if !isTest && isHTTPListenNoTimeout(node) {
				if line := mapLine(node.Pos()); line > 0 {
					out = append(out, astCandidate{
						line:     line,
						severity: review.SeverityWarning,
						category: "reliability",
						message:  "http.ListenAndServe uses no ReadHeaderTimeout/ReadTimeout; prefer an explicit http.Server.",
					})
				}
			}
			if !isTest && hasCtxParam && isContextBackgroundCall(node) {
				if line := mapLine(node.Pos()); line > 0 {
					out = append(out, astCandidate{
						line:     line,
						severity: review.SeverityWarning,
						category: "correctness",
						message:  "context.Background() or context.TODO() used inside a function that already receives a context.Context; propagate the caller context.",
					})
				}
			}
			if !isTest && loopDepth > 0 && isTimeAfterCall(node) {
				if line := mapLine(node.Pos()); line > 0 {
					out = append(out, astCandidate{
						line:     line,
						severity: review.SeverityWarning,
						category: "reliability",
						message:  "time.After() inside loop leaks timers until they fire; reuse a time.NewTimer instead.",
					})
				}
			}
		}

		ast.Inspect(n, func(child ast.Node) bool {
			if child == n {
				return true
			}
			walk(child, loopDepth, hasCtxParam)
			return false
		})
	}
	walk(file, 0, false)
	return out
}

func funcHasContextParam(ft *ast.FuncType) bool {
	if ft == nil || ft.Params == nil {
		return false
	}
	for _, field := range ft.Params.List {
		sel, ok := field.Type.(*ast.SelectorExpr)
		if !ok {
			continue
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "context" && sel.Sel.Name == "Context" {
			return true
		}
	}
	return false
}

func isContextBackgroundCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || (sel.Sel.Name != "Background" && sel.Sel.Name != "TODO") {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "context"
}

func isTimeAfterCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "After" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "time"
}

func checkUncheckedRowsErr(body *ast.BlockStmt, mapLine func(token.Pos) int, out *[]astCandidate) {
	checked := map[string]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if ok && sel.Sel.Name == "Err" {
			if id, ok := sel.X.(*ast.Ident); ok {
				checked[id.Name] = true
			}
		}
		return true
	})
	reported := map[string]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		forStmt, ok := n.(*ast.ForStmt)
		if !ok {
			return true
		}
		call, ok := forStmt.Cond.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Next" {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || checked[id.Name] || reported[id.Name] {
			return true
		}
		reported[id.Name] = true
		if line := mapLine(forStmt.Pos()); line > 0 {
			*out = append(*out, astCandidate{
				line:     line,
				severity: review.SeverityWarning,
				category: "correctness",
				message:  fmt.Sprintf("Loop calls %s.Next() without checking %s.Err() in the same function.", id.Name, id.Name),
			})
		}
		return true
	})
}

func isEmptyErrBranch(node *ast.IfStmt) bool {
	if node.Else != nil || node.Body == nil || len(node.Body.List) != 0 {
		return false
	}
	bin, ok := node.Cond.(*ast.BinaryExpr)
	if !ok || bin.Op != token.NEQ {
		return false
	}
	xIdent, xOk := bin.X.(*ast.Ident)
	yIdent, yOk := bin.Y.(*ast.Ident)
	return xOk && yOk && xIdent.Name == "err" && yIdent.Name == "nil"
}

func isHTTPClientWithoutTimeout(lit *ast.CompositeLit) bool {
	sel, ok := lit.Type.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Client" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "http" {
		return false
	}
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Timeout" {
				return false
			}
		}
	}
	return true
}

func isHTTPListenNoTimeout(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || (sel.Sel.Name != "ListenAndServe" && sel.Sel.Name != "ListenAndServeTLS") {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "http"
}

func sqlCallDynamicQuery(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	var queryArgIdx int
	switch sel.Sel.Name {
	case "Query", "QueryRow", "Exec":
		queryArgIdx = 0
	case "QueryContext", "QueryRowContext", "ExecContext":
		queryArgIdx = 1
	default:
		return false
	}
	if len(call.Args) <= queryArgIdx {
		return false
	}
	arg := call.Args[queryArgIdx]
	switch expr := arg.(type) {
	case *ast.BinaryExpr:
		return expr.Op == token.ADD
	case *ast.CallExpr:
		if fsel, ok := expr.Fun.(*ast.SelectorExpr); ok && fsel.Sel.Name == "Sprintf" {
			if pkg, ok := fsel.X.(*ast.Ident); ok && pkg.Name == "fmt" {
				return true
			}
		}
	}
	return false
}

func isWeakTLSVersion(sel *ast.SelectorExpr) bool {
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "tls" {
		return false
	}
	switch sel.Sel.Name {
	case "VersionSSL30", "VersionTLS10", "VersionTLS11":
		return true
	}
	return false
}

func stringLiteralValue(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	v := lit.Value
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return v[1 : len(v)-1], true
	}
	return "", false
}

func isDynamicStringExpr(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.BinaryExpr:
		return e.Op == token.ADD
	case *ast.CallExpr:
		if fsel, ok := e.Fun.(*ast.SelectorExpr); ok && fsel.Sel.Name == "Sprintf" {
			if pkg, ok := fsel.X.(*ast.Ident); ok && pkg.Name == "fmt" {
				return true
			}
		}
	}
	return false
}

func execShellConcat(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "exec" {
		return false
	}
	var startIdx int
	switch sel.Sel.Name {
	case "Command":
		startIdx = 0
	case "CommandContext":
		startIdx = 1
	default:
		return false
	}
	if len(call.Args) < startIdx+3 {
		return false
	}
	shell, ok := stringLiteralValue(call.Args[startIdx])
	if !ok || (shell != "sh" && shell != "bash" && shell != "/bin/sh" && shell != "/bin/bash") {
		return false
	}
	flag, ok := stringLiteralValue(call.Args[startIdx+1])
	if !ok || flag != "-c" {
		return false
	}
	return isDynamicStringExpr(call.Args[startIdx+2])
}
