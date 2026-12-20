package main

import (
	"os"

	"github.com/Dvorinka/DiffOtter/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
