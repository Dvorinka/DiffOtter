package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"io"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

// Version can be overridden at build time with -ldflags
// "-X github.com/Dvorinka/DiffOtter/internal/cli.Version=<version>".
var Version = "2.3.1"

// BuildSHA can be overridden at build time with -ldflags
// "-X github.com/Dvorinka/DiffOtter/internal/cli.BuildSHA=<sha>". It is
// recorded in pilot ledger and export rows so a run is reproducible.
var BuildSHA = "unknown"

func printVersionUsage(w io.Writer) {
	write(w,
		"Usage: diffotter version [--format text|json] [--json]",
		"",
		"Print the binary version and supported review result schema versions.",
	)
}

func runVersion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printVersionUsage(stderr) }

	format := fs.String("format", "text", "")
	jsonFlag := fs.Bool("json", false, "shorthand for --format json")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		printf(stderr, "diffotter: unexpected argument %q\n", fs.Arg(0))
		return 2
	}

	selectedFormat := *format
	if *jsonFlag {
		selectedFormat = "json"
	}
	switch selectedFormat {
	case "text":
		printf(stdout, "diffotter %s\nresult schema: %d\n", Version, review.SchemaVersion)
	case "json":
		out := struct {
			Version              string `json:"version"`
			ResultSchemaVersions []int  `json:"resultSchemaVersions"`
		}{
			Version:              Version,
			ResultSchemaVersions: review.SupportedSchemaVersions(),
		}
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(out); err != nil {
			printf(stderr, "diffotter: write version: %v\n", err)
			return 1
		}
	default:
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	return 0
}
