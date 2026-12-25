package impact

import (
	"strings"
	"testing"
)

func TestParseOperations(t *testing.T) {
	ops, err := ParseOperations([]byte(fixtureOpenAPIBase))
	if err != nil {
		t.Fatalf("ParseOperations: %v", err)
	}
	if len(ops) != 2 {
		t.Fatalf("len(ops) = %d, want 2: %v", len(ops), ops)
	}
	if _, ok := ops["get /v1/x"]; !ok {
		t.Fatalf("missing get /v1/x: %v", ops)
	}
	if _, ok := ops["get /v1/y"]; !ok {
		t.Fatalf("missing get /v1/y: %v", ops)
	}
}

func TestParseOperationsQuotedPathAndMethods(t *testing.T) {
	doc := `openapi: 3.0.3
paths:
  '/v1/quoted':
    get:
      summary: q
    post:
      summary: p
    parameters:
      - in: query
        name: q
  /v1/plain:
    delete:
      summary: d
components:
  schemas: {}
`
	ops, err := ParseOperations([]byte(doc))
	if err != nil {
		t.Fatalf("ParseOperations: %v", err)
	}
	for _, key := range []string{"get /v1/quoted", "post /v1/quoted", "delete /v1/plain"} {
		if _, ok := ops[key]; !ok {
			t.Fatalf("missing %q: %v", key, ops)
		}
	}
	if len(ops) != 3 {
		t.Fatalf("len(ops) = %d, want 3 (parameters must not be an operation): %v", len(ops), ops)
	}
}

func TestParseOperationsErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		doc  string
	}{
		{"no paths", "openapi: 3.0.3\ninfo:\n  title: x\n"},
		{"unsupported layout", "paths:\n    /v1/x:\n        get:\n          summary: x\n"},
		{"path entry not a key", "paths:\n  /v1/x\n    get:\n      summary: x\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseOperations([]byte(tc.doc)); err == nil {
				t.Fatalf("ParseOperations succeeded, want error")
			}
		})
	}
}

func TestParseOperationsEmptyPaths(t *testing.T) {
	ops, err := ParseOperations([]byte("openapi: 3.0.3\npaths: {}\n"))
	if err != nil {
		t.Fatalf("ParseOperations: %v", err)
	}
	if len(ops) != 0 {
		t.Fatalf("len(ops) = %d, want 0", len(ops))
	}
}

func TestDiffOperations(t *testing.T) {
	base := map[string]string{
		"get /v1/a":  "block-a\n",
		"get /v1/b":  "block-b\n",
		"post /v1/c": "block-c\n",
	}
	head := map[string]string{
		"get /v1/a":    "block-a-changed\n",
		"get /v1/b":    "block-b\n",
		"delete /v1/d": "block-d\n",
	}
	added, removed, changed := DiffOperations(base, head)
	if len(added) != 1 || added[0] != (Operation{Method: "delete", Path: "/v1/d"}) {
		t.Fatalf("added = %+v", added)
	}
	if len(removed) != 1 || removed[0] != (Operation{Method: "post", Path: "/v1/c"}) {
		t.Fatalf("removed = %+v", removed)
	}
	if len(changed) != 1 || changed[0] != (Operation{Method: "get", Path: "/v1/a"}) {
		t.Fatalf("changed = %+v", changed)
	}
}

func TestNormaliseBlockIgnoresCommentsAndBlankLines(t *testing.T) {
	a := "    get:\n      summary: x\n\n      # comment\n      responses:\n"
	b := "    get:\n      summary: x\n      responses:\n"
	if normaliseBlock(a) != normaliseBlock(b) {
		t.Fatalf("normaliseBlock must ignore blank lines and comments:\n%q\n%q", normaliseBlock(a), normaliseBlock(b))
	}
	if normaliseBlock(a) == normaliseBlock("    get:\n      summary: y\n") {
		t.Fatalf("normaliseBlock must keep real differences")
	}
}

func TestRenderTextDeterministicSections(t *testing.T) {
	report := &Report{
		SchemaVersion: SchemaVersion,
		Repository:    "/tmp/x",
		Base:          Ref{Ref: "b", SHA: "aaa"},
		Head:          Ref{Ref: "h", SHA: "bbb"},
		GoPackages: GoPackagesReport{
			Status: "ok", Method: "m",
			Changed:    []GoPackageChange{},
			Dependents: []Dependent{},
			Unresolved: []Unresolved{},
		},
		APIOperations: APIOperationsReport{
			Status: "ok", Method: "m",
			Added: []Operation{}, Removed: []Operation{}, Changed: []Operation{},
		},
		Migrations:  MigrationsReport{Changed: []MigrationChange{}, Gaps: []int{}, Duplicates: []string{}, SequenceOK: true},
		NotAnalysed: []NotAnalysedGroup{},
	}
	text := RenderText(report)
	for _, want := range []string{"impact: base aaa (b) .. head bbb (h)", "go packages [ok]:", "api operations [ok]:", "migrations:", "not analysed:"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text output missing %q:\n%s", want, text)
		}
	}
}
