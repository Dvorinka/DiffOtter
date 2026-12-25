package changestack

import (
	"go/ast"
	"go/parser"
	"go/token"
	"sync"
)

// SyntheticParsePackage is the package clause used when a partial hunk is
// parsed as Go source without its original package declaration.
const SyntheticParsePackage = "changestack"

type goParsedSource struct {
	fset *token.FileSet
	file *ast.File
}

// GoParseCache memoizes Go parser results keyed by exact synthetic source so
// callers that inspect the same hunk (engine AST checks and change-stack symbol
// extraction) parse it once. A nil entry records a source that did not parse.
// It is safe for concurrent use.
type GoParseCache struct {
	mu      sync.RWMutex
	entries map[string]*goParsedSource
}

// NewGoParseCache returns an empty parse cache.
func NewGoParseCache() *GoParseCache {
	return &GoParseCache{entries: map[string]*goParsedSource{}}
}

// Parse returns the cached parse result for src, parsing it once on a miss.
// A nil cache parses without storing.
func (c *GoParseCache) Parse(src string) (*token.FileSet, *ast.File, bool) {
	if c != nil {
		c.mu.RLock()
		hit, ok := c.entries[src]
		c.mu.RUnlock()
		if ok {
			if hit == nil {
				return nil, nil, false
			}
			return hit.fset, hit.file, true
		}
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "snippet.go", src, parser.SkipObjectResolution)
	if c != nil {
		entry := (*goParsedSource)(nil)
		if err == nil {
			entry = &goParsedSource{fset: fset, file: f}
		}
		c.mu.Lock()
		if _, exists := c.entries[src]; !exists {
			c.entries[src] = entry
		}
		c.mu.Unlock()
	}
	if err != nil {
		return nil, nil, false
	}
	return fset, f, true
}
