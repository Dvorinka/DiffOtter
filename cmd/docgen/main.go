package main

import (
	"fmt"
	"os"

	"github.com/Dvorinka/DiffOtter/internal/docsgen"
)

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	if err := docsgen.WriteAll(root); err != nil {
		fmt.Fprintln(os.Stderr, "diffotter docgen:", err)
		os.Exit(1)
	}
	fmt.Println("generated docs/cli.md block, docs/mcp.md, llms.txt and embedded MCP docs")
}
