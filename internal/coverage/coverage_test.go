package coverage

import (
	"os"
	"strings"
	"testing"
)

func TestCoverageRegistryAndOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatalf("read openapi: %v", err)
	}
	ops := ParseOpenAPIOperations(string(raw))
	if len(ops) < 70 {
		t.Fatalf("parsed %d openapi operations, expected at least 70", len(ops))
	}
	// Validate openapi ops are a subset of the registry (SCIM routes exist on
	// the router but are intentionally not in the OpenAPI contract).
	reg := map[string]bool{}
	for _, e := range Registry() {
		reg[e.Operation] = true
	}
	for _, op := range ops {
		if !reg[op] {
			t.Errorf("openapi operation %s has no coverage decision", op)
		}
	}
	// Validate the full registry self-consistency on its own operation set.
	all := make([]string, 0, len(Registry()))
	for _, e := range Registry() {
		all = append(all, e.Operation)
	}
	if err := Validate(all); err != nil {
		t.Fatal(err)
	}
}

func TestCoverageDocsFresh(t *testing.T) {
	got, err := os.ReadFile("../../docs/API_COVERAGE.md")
	if err != nil {
		t.Fatalf("read docs/API_COVERAGE.md (run `just coverage`): %v", err)
	}
	want := Markdown()
	if strings.TrimSpace(string(got)) != strings.TrimSpace(want) {
		t.Fatalf("docs/API_COVERAGE.md is stale; run `just coverage` (or `go run ./cmd/coverage`)")
	}
}

func TestCoverageRejectsUnmappedOperation(t *testing.T) {
	err := Validate([]string{"GET /v1/health", "POST /v1/brand-new-route"})
	if err == nil || !strings.Contains(err.Error(), "POST /v1/brand-new-route") {
		t.Fatalf("expected unmapped-route error, got %v", err)
	}
}
