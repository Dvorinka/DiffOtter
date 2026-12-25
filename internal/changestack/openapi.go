package changestack

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

// methodKeyPattern matches an OpenAPI operation key line such as "get:".
var methodKeyPattern = regexp.MustCompile(`^(?i)(get|put|post|delete|options|head|patch|trace)\s*:`)

// isOpenAPISpec reports whether a changed path is an OpenAPI specification
// file: the file name mentions openapi or swagger, or a path segment is
// "openapi" with a YAML/JSON extension.
func isOpenAPISpec(lower string) bool {
	base := lower
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	if strings.Contains(base, "openapi") || strings.Contains(base, "swagger") {
		return true
	}
	ext := ""
	if i := strings.LastIndex(base, "."); i >= 0 {
		ext = base[i:]
	}
	if ext != ".yaml" && ext != ".yml" && ext != ".json" {
		return false
	}
	for _, seg := range strings.Split(lower, "/") {
		if seg == "openapi" {
			return true
		}
	}
	return false
}

// opKey identifies one operation by method and path within one spec file.
type opKey struct {
	method string
	path   string
}

// opBlock accumulates the visible evidence for one operation key across the
// hunks of one spec file.
type opBlock struct {
	methodOnAdd     bool
	methodOnDelete  bool
	methodOnContext bool
	addText         strings.Builder // context + add lines of the block
	delText         strings.Builder // context + delete lines of the block
	firstAddLine    int
	firstDelLine    int
}

// scanSpecHunks scans the visible hunks of one spec file as a single line
// stream and returns the observed operation blocks plus explicit unparseable
// records. A path key is a trimmed line starting with "/" and ending with
// ":"; a method key is a trimmed HTTP method followed by ":". Lines indent-
// deeper than the method key belong to its operation block. Context lines
// belong to both diff sides, so an operation whose key is context but whose
// body changed is reported as modified. Anything undeterminable is recorded
// explicitly instead of being guessed.
func scanSpecHunks(p string, pf patch.File) (blocks map[opKey]*opBlock, unparseable []review.ChangeUnparseableHunk, hadKeys bool, capped bool) {
	blocks = map[opKey]*opBlock{}
	addUnparseable := func(hunk, reason string) {
		if len(unparseable) >= review.MaxChangeUnparseableHunks {
			capped = true
			return
		}
		unparseable = append(unparseable, review.ChangeUnparseableHunk{Path: p, Hunk: hunk, Reason: reason})
	}
	currentPath := ""
	currentMethod := ""
	opIndent := 0
	var current *opBlock

	flushMethod := func() {
		currentMethod = ""
		current = nil
	}

	for hi := range pf.Hunks {
		h := &pf.Hunks[hi]
		header := h.Header
		if len(header) > review.MaxChangeHunkHeaderBytes {
			header = header[:review.MaxChangeHunkHeaderBytes]
		}
		for _, hl := range h.Lines {
			trimmed := strings.TrimSpace(hl.Text)
			if trimmed == "" {
				continue
			}
			indent := len(hl.Text) - len(strings.TrimLeft(hl.Text, " \t"))
			lineNo := hl.NewLine
			if hl.Kind == "delete" {
				lineNo = hl.OldLine
			}

			if strings.HasPrefix(trimmed, "/") && strings.HasSuffix(trimmed, ":") {
				// Path item key, for example "  /v1/snapshots/{id}:".
				currentPath = unquoteKey(strings.TrimSuffix(trimmed, ":"))
				flushMethod()
				hadKeys = true
				continue
			}
			if m := methodKeyPattern.FindStringSubmatch(trimmed); m != nil {
				hadKeys = true
				method := strings.ToLower(m[1])
				if currentPath == "" {
					addUnparseable(header, fmt.Sprintf("method key %q is visible without a preceding path key in the changed hunks; the operation path is undetermined", method))
					flushMethod()
					continue
				}
				if indent <= opIndent && currentMethod != "" {
					// A key at or above the previous method indent ends
					// that block; this line starts a new one.
					flushMethod()
				}
				currentMethod = method
				opIndent = indent
				key := opKey{method: method, path: currentPath}
				current = blocks[key]
				if current == nil {
					current = &opBlock{}
					blocks[key] = current
				}
				switch hl.Kind {
				case "add":
					current.methodOnAdd = true
					if current.firstAddLine == 0 {
						current.firstAddLine = lineNo
					}
					current.addText.WriteString(trimmed + "\n")
				case "delete":
					current.methodOnDelete = true
					if current.firstDelLine == 0 {
						current.firstDelLine = lineNo
					}
					current.delText.WriteString(trimmed + "\n")
				default:
					current.methodOnContext = true
					current.addText.WriteString(trimmed + "\n")
					current.delText.WriteString(trimmed + "\n")
				}
				continue
			}
			if currentMethod == "" || current == nil {
				continue
			}
			if indent <= opIndent {
				// Left the operation block (for example a path-item
				// level key such as parameters:).
				flushMethod()
				continue
			}
			// Body line of the current operation block.
			switch hl.Kind {
			case "add":
				current.addText.WriteString(trimmed + "\n")
				if current.firstAddLine == 0 {
					current.firstAddLine = lineNo
				}
			case "delete":
				current.delText.WriteString(trimmed + "\n")
				if current.firstDelLine == 0 {
					current.firstDelLine = lineNo
				}
			default:
				current.addText.WriteString(trimmed + "\n")
				current.delText.WriteString(trimmed + "\n")
			}
		}
	}
	return blocks, unparseable, hadKeys, capped
}

// extractAPIOperations detects changed OpenAPI operations in the visible
// hunks of changed specification files. The parser is line-based and bounded;
// missing or unparseable structures are reported explicitly.
func extractAPIOperations(parsed []patch.File, stack *review.ChangeStack) review.ChangeAPIOperationImpact {
	impact := review.ChangeAPIOperationImpact{
		Status:      review.ChangeAnalysisOK,
		SpecFiles:   []string{},
		Operations:  []review.ChangeAPIOperation{},
		Unparseable: []review.ChangeUnparseableHunk{},
	}
	var reasons []string

	for _, pf := range parsed {
		p := displayPath(pf)
		if !isOpenAPISpec(strings.ToLower(p)) || pf.Binary {
			continue
		}
		impact.SpecFiles = append(impact.SpecFiles, p)
		blocks, unparseable, hadKeys, capped := scanSpecHunks(p, pf)
		impact.Unparseable = append(impact.Unparseable, unparseable...)
		if capped {
			impact.Truncated = true
			reasons = append(reasons, fmt.Sprintf("unparseable hunk list capped at %d entries", review.MaxChangeUnparseableHunks))
		}
		if !hadKeys && len(pf.Hunks) > 0 {
			if len(impact.Unparseable) < review.MaxChangeUnparseableHunks {
				impact.Unparseable = append(impact.Unparseable, review.ChangeUnparseableHunk{
					Path:   p,
					Reason: "no OpenAPI path or operation keys are visible in the changed hunks; operation-level impact is not determinable from the visible diff",
				})
			} else {
				impact.Truncated = true
				reasons = append(reasons, fmt.Sprintf("unparseable hunk list capped at %d entries", review.MaxChangeUnparseableHunks))
			}
		}

		ordered := make([]opKey, 0, len(blocks))
		for k := range blocks {
			ordered = append(ordered, k)
		}
		sort.Slice(ordered, func(i, j int) bool {
			if ordered[i].path != ordered[j].path {
				return ordered[i].path < ordered[j].path
			}
			return ordered[i].method < ordered[j].method
		})
		for _, k := range ordered {
			block := blocks[k]
			op := review.ChangeAPIOperation{
				SpecFile:      p,
				Method:        k.method,
				OperationPath: k.path,
			}
			switch {
			case block.methodOnAdd && !block.methodOnContext && !block.methodOnDelete:
				op.Change = "added"
				op.Line = block.firstAddLine
			case block.methodOnDelete && !block.methodOnContext && !block.methodOnAdd:
				op.Change = "removed"
				op.Line = block.firstDelLine
			case block.addText.String() != block.delText.String():
				// The operation existed on both sides (context key or
				// key seen on both sides) and its visible block text
				// changed.
				op.Change = "modified"
				if block.firstAddLine > 0 {
					op.Line = block.firstAddLine
				} else {
					op.Line = block.firstDelLine
				}
			default:
				// Visible block identical on both sides: unchanged.
				continue
			}
			if len(impact.Operations) >= review.MaxChangeAPIOperations {
				impact.Truncated = true
				reasons = append(reasons, fmt.Sprintf("API operation list capped at %d entries", review.MaxChangeAPIOperations))
				break
			}
			impact.Operations = append(impact.Operations, op)
		}
	}

	sort.Strings(impact.SpecFiles)
	if len(impact.SpecFiles) == 0 {
		impact.Reason = "no OpenAPI specification files changed in this diff"
	}
	if len(reasons) > 0 {
		impact.Status = review.ChangeAnalysisPartial
		impact.Reason = strings.Join(boundReasons(reasons), "; ")
		for _, r := range boundReasons(reasons) {
			addTruncation(stack, "api operations: "+r)
		}
	}
	if len(impact.Unparseable) > 0 && impact.Status == review.ChangeAnalysisOK {
		impact.Status = review.ChangeAnalysisPartial
		impact.Reason = fmt.Sprintf("%d hunk(s) could not be fully parsed; see unparseable records", len(impact.Unparseable))
	}
	return impact
}

// unquoteKey removes one layer of single or double quotes from a YAML key.
func unquoteKey(key string) string {
	if len(key) >= 2 {
		if (key[0] == '\'' && key[len(key)-1] == '\'') || (key[0] == '"' && key[len(key)-1] == '"') {
			return key[1 : len(key)-1]
		}
	}
	return key
}
