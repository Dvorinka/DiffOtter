package docsgen

import (
	"os"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/coverage"
)

func TestGeneratedDocsFresh(t *testing.T) {
	root := "../.."
	mcpDoc, err := os.ReadFile(root + "/docs/mcp.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(mcpDoc)) != strings.TrimSpace(GenerateMCPDoc()) {
		t.Fatal("docs/mcp.md is stale; run `go run ./cmd/docgen` (or `just docs-gen`)")
	}
	llms, err := os.ReadFile(root + "/llms.txt")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(llms)) != strings.TrimSpace(GenerateLLMsTxt()) {
		t.Fatal("llms.txt is stale; run `just docs-gen`")
	}
	cliDoc, err := os.ReadFile(root + "/docs/cli.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cliDoc), GenerateCLIBlock()) {
		t.Fatal("docs/cli.md generated command block is stale; run `just docs-gen`")
	}
	for _, pair := range [][2]string{{"cli.md", "docs/cli.md"}, {"mcp.md", "docs/mcp.md"}, {"llms.txt", "llms.txt"}} {
		embedded, err := os.ReadFile(root + "/internal/mcpcore/embedded_docs/" + pair[0])
		if err != nil {
			t.Fatal(err)
		}
		source, err := os.ReadFile(root + "/" + pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if string(embedded) != string(source) {
			t.Fatalf("embedded MCP doc %s is out of sync with %s", pair[0], pair[1])
		}
	}
}

func TestCoverageCLICommandsAreCatalogued(t *testing.T) {
	if err := ValidateCoverageCommands(); err != nil {
		t.Fatal(err)
	}
}

func TestMCPDocCoversLegacyAliasesAndTools(t *testing.T) {
	doc := GenerateMCPDoc()
	for _, want := range []string{"diffotter_list_reviews", "diffotter_search_reviews", "diffotter_publish_review", "diffotter_list_agents", "POST /v1/mcp", "diffotter://reviews/{id}/{kind}", "triage_review"} {
		if !strings.Contains(doc, want) {
			t.Errorf("generated MCP doc missing %q", want)
		}
	}
}

func TestValidateCLICommandEnforcesRealPathsAndFlags(t *testing.T) {
	for _, entry := range coverage.Registry() {
		if entry.CLI == "" {
			continue
		}
		if err := ValidateCLICommand(entry.CLI); err != nil {
			t.Fatalf("coverage CLI %q invalid: %v", entry.CLI, err)
		}
	}
	for _, command := range []string{
		"diffotter workspace retention prune --yes",
		"diffotter workspace retention prune --dry-run --older-than 7d",
		"diffotter workspace retention prune --json --older-than 7d --dry-run",
		"diffotter repos delete-data --confirm owner/repo --yes",
	} {
		if err := ValidateCLICommand(command); err != nil {
			t.Errorf("valid command %q rejected: %v", command, err)
		}
	}
	for _, command := range []string{
		"diffotter retention prune --yes",
		"diffotter connect bogus --yes",
		"diffotter connect revoke --frobnicate",
		"diffotter connect revoke --yes stray",
		"diffotter workspace retention prune --older-than",
		"diffotter repos delete-data --confirm owner/repo --frobnicate",
		"diffotter policy learnings update --apply",
	} {
		if err := ValidateCLICommand(command); err == nil {
			t.Errorf("invalid command %q was accepted", command)
		}
	}
}
