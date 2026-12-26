package main

import (
	"fmt"
	"os"

	"github.com/Dvorinka/DiffOtter/internal/coverage"
)

func main() {
	path := "docs/API_COVERAGE.md"
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	if err := os.WriteFile(path, []byte(coverage.Markdown()), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "diffotter coverage:", err)
		os.Exit(1)
	}
	fmt.Println("wrote", path)
}
