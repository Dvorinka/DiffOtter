package api

import (
	"os"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/coverage"
)

func TestAPICoverageMapRouteTable(t *testing.T) {
	s := &Server{}
	ops := make([]string, 0)
	for _, route := range s.routeTable() {
		ops = append(ops, route.pattern)
	}
	if err := coverage.Validate(ops); err != nil {
		t.Fatal(err)
	}
	// Every OpenAPI operation must exist in the route table too.
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatalf("read openapi: %v", err)
	}
	have := map[string]bool{}
	for _, op := range ops {
		have[op] = true
	}
	for _, op := range coverage.ParseOpenAPIOperations(string(raw)) {
		if !have[op] {
			t.Errorf("openapi operation %s is missing from the HTTP route table", op)
		}
	}
	// The generated docs must match the registry.
	doc, err := os.ReadFile("../../docs/API_COVERAGE.md")
	if err != nil {
		t.Fatalf("read docs/API_COVERAGE.md: %v", err)
	}
	if strings.TrimSpace(string(doc)) != strings.TrimSpace(coverage.Markdown()) {
		t.Fatalf("docs/API_COVERAGE.md is stale; run `just coverage`")
	}
}
