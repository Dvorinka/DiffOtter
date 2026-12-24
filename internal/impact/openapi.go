package impact

import (
	"fmt"
	"sort"
	"strings"
)

// httpMethods are the OpenAPI operation keys recognised under a path item.
var httpMethods = map[string]bool{
	"get": true, "put": true, "post": true, "delete": true,
	"options": true, "head": true, "patch": true, "trace": true,
}

// Operation identifies one API operation by method and path.
type Operation struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

// ParseOperations extracts the operation set of an OpenAPI document with a
// line-based parser for the paths section. It returns a map of
// "method path" to the normalised YAML block text of the operation, used to
// detect textual changes. It is not a full YAML parser: documents whose
// paths section does not follow the standard two-space indent layout, or
// that use flow style, are reported unparseable rather than guessed.
func ParseOperations(data []byte) (map[string]string, error) {
	lines := strings.Split(string(data), "\n")
	inPaths := false
	var currentPath string
	var currentOp strings.Builder
	var currentKey string
	ops := map[string]string{}
	pathKeys := 0
	contentLines := 0

	flush := func() {
		if currentKey != "" {
			ops[currentKey] = normaliseBlock(currentOp.String())
		}
		currentKey = ""
		currentOp.Reset()
	}

	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			if currentKey != "" {
				currentOp.WriteString(raw)
				currentOp.WriteString("\n")
			}
			continue
		}
		if !inPaths {
			if indent == 0 && strings.HasPrefix(trimmed, "paths:") {
				inPaths = true
			}
			continue
		}
		if indent == 0 {
			// Left the paths section.
			flush()
			break
		}
		contentLines++
		if indent == 2 {
			// Path item key.
			flush()
			key := strings.TrimSuffix(trimmed, ":")
			if key == trimmed {
				return nil, fmt.Errorf("paths entry %q is not a key", trimmed)
			}
			currentPath = unquoteYAMLKey(key)
			if currentPath == "" {
				return nil, fmt.Errorf("paths entry %q has an empty path", trimmed)
			}
			pathKeys++
			continue
		}
		if indent == 4 && currentPath != "" {
			key := strings.TrimSuffix(trimmed, ":")
			if key == trimmed {
				// Not a key line (for example a list item); belongs to the
				// previous operation block only when one is open.
				if currentKey != "" {
					currentOp.WriteString(raw)
					currentOp.WriteString("\n")
				}
				continue
			}
			if !httpMethods[strings.ToLower(key)] {
				// Path-item level key such as parameters or summary: it ends
				// the previous operation block but is not an operation.
				flush()
				continue
			}
			flush()
			method := strings.ToLower(key)
			currentKey = method + " " + currentPath
			currentOp.WriteString(raw)
			currentOp.WriteString("\n")
			continue
		}
		if currentKey != "" {
			currentOp.WriteString(raw)
			currentOp.WriteString("\n")
		}
	}
	flush()
	if !inPaths {
		return nil, fmt.Errorf("no top-level paths section found")
	}
	if contentLines > 0 && pathKeys == 0 {
		return nil, fmt.Errorf("unsupported paths section layout: no path keys at two-space indent")
	}
	return ops, nil
}

// unquoteYAMLKey removes one layer of single or double quotes from a YAML
// key.
func unquoteYAMLKey(key string) string {
	if len(key) >= 2 {
		if (key[0] == '\'' && key[len(key)-1] == '\'') || (key[0] == '"' && key[len(key)-1] == '"') {
			return key[1 : len(key)-1]
		}
	}
	return key
}

// normaliseBlock makes operation block comparison stable against trailing
// whitespace, blank lines and full-line comments. Semantic equivalence is
// not computed; any remaining textual difference is reported as changed.
func normaliseBlock(block string) string {
	var b strings.Builder
	for _, line := range strings.Split(block, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		b.WriteString(strings.TrimRight(line, " \t"))
		b.WriteString("\n")
	}
	return b.String()
}

// DiffOperations compares operation sets at base and head and returns added,
// removed and textually changed operations, each sorted by path then method.
func DiffOperations(base, head map[string]string) (added, removed, changed []Operation) {
	for key, headBlock := range head {
		baseBlock, ok := base[key]
		if !ok {
			added = append(added, splitOpKey(key))
			continue
		}
		if baseBlock != headBlock {
			changed = append(changed, splitOpKey(key))
		}
	}
	for key := range base {
		if _, ok := head[key]; !ok {
			removed = append(removed, splitOpKey(key))
		}
	}
	sortOps(added)
	sortOps(removed)
	sortOps(changed)
	return added, removed, changed
}

func splitOpKey(key string) Operation {
	method, path, _ := strings.Cut(key, " ")
	return Operation{Method: method, Path: path}
}

func sortOps(ops []Operation) {
	sort.Slice(ops, func(i, j int) bool {
		if ops[i].Path != ops[j].Path {
			return ops[i].Path < ops[j].Path
		}
		return ops[i].Method < ops[j].Method
	})
}
