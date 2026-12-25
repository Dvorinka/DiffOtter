package cli

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/parcelot"
)

func printToolsUsage(w io.Writer) {
	write(w,
		"Usage: diffotter tools <tool> <subcommand> [options]",
		"",
		"Tools:",
		"  parcelot fetch   Fetch or read the configured Parcelot export and print the",
		"                   normalized SARIF or a JSON summary (never auto-ingests)",
		"",
		`Run "diffotter tools parcelot fetch --help" for command options.`,
	)
}

func runTools(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printToolsUsage(stderr)
		return 2
	}
	switch args[0] {
	case "parcelot":
		return runToolsParcelot(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printToolsUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown tools topic %q\n", args[0])
		printToolsUsage(stderr)
		return 2
	}
}

func printToolsParcelotUsage(w io.Writer) {
	write(w,
		"Usage: diffotter tools parcelot <subcommand> [options]",
		"",
		"Subcommands:",
		"  fetch [--project <id>] [--file <path>] [--format sarif|json] [--output <path>] [--config <path>]",
		"",
		"fetch reads the opt-in Parcelot bridge source: the exported file when",
		"--file (or DIFFOTTER_PARCELOT_FILE / parcelotFile) is set, otherwise the",
		"pinned HTTPS API (DIFFOTTER_PARCELOT_URL with DIFFOTTER_PARCELOT_PROJECT and",
		"optional DIFFOTTER_PARCELOT_TOKEN). It normalizes the bounded export into",
		"SARIF 2.1.0 compatible with --sarif-in ingestion and prints it (sarif) or a",
		"JSON summary (json). Nothing is ingested or written unless --output names a",
		"file explicitly. The token is sent only to the pinned URL and never printed.",
		"Exit codes: 0 ok, 1 fetch or normalization failure, 2 invalid input or the",
		"bridge is not configured.",
	)
}

func runToolsParcelot(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printToolsParcelotUsage(stderr)
		return 2
	}
	switch args[0] {
	case "fetch":
		return runToolsParcelotFetch(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printToolsParcelotUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown tools parcelot subcommand %q\n", args[0])
		printToolsParcelotUsage(stderr)
		return 2
	}
}

func runToolsParcelotFetch(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tools parcelot fetch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printToolsParcelotUsage(stderr) }
	project := fs.String("project", "", "")
	file := fs.String("file", "", "")
	format := fs.String("format", "sarif", "")
	output := fs.String("output", "", "")
	configPath := fs.String("config", "", "")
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
	switch *format {
	case "sarif", "json":
	default:
		printf(stderr, "diffotter: unsupported format %q (want sarif or json)\n", *format)
		return 2
	}
	cfgPath := strings.TrimSpace(*configPath)
	if cfgPath == "" {
		cfgPath = configstore.DefaultPath()
	}
	opCfg, err := configstore.LoadEffective(cfgPath)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	bridge := parcelot.Config{
		URL:     opCfg.ParcelotURL,
		Token:   opCfg.ParcelotToken,
		Project: opCfg.ParcelotProject,
		File:    opCfg.ParcelotFile,
	}
	if v := strings.TrimSpace(*project); v != "" {
		bridge.Project = v
	}
	if v := strings.TrimSpace(*file); v != "" {
		bridge.File = v
		bridge.URL = ""
	}
	if !bridge.Enabled() {
		write(stderr, "diffotter: parcelot bridge is not configured (set DIFFOTTER_PARCELOT_URL with DIFFOTTER_PARCELOT_PROJECT, or DIFFOTTER_PARCELOT_FILE, or pass --file)")
		return 2
	}
	if err := bridge.Validate(); err != nil {
		printf(stderr, "diffotter: invalid parcelot configuration: %v\n", err)
		return 2
	}
	exp, err := parcelot.Load(context.Background(), bridge, nil)
	if err != nil {
		printf(stderr, "diffotter: parcelot fetch failed: %v\n", err)
		return 1
	}
	var data []byte
	if *format == "json" {
		data, err = parcelot.Summarize(exp)
	} else {
		data, err = parcelot.Normalize(exp)
	}
	if err != nil {
		printf(stderr, "diffotter: parcelot normalization failed: %v\n", err)
		return 1
	}
	outPath := strings.TrimSpace(*output)
	if outPath != "" {
		if err := os.WriteFile(outPath, data, 0o600); err != nil {
			printf(stderr, "diffotter: write output %s: %v\n", outPath, err)
			return 1
		}
		printf(stderr, "diffotter: wrote %d bytes to %s\n", len(data), outPath)
		return 0
	}
	if _, err := stdout.Write(data); err != nil {
		printf(stderr, "diffotter: write output: %v\n", err)
		return 1
	}
	if *format == "sarif" && len(data) > 0 && data[len(data)-1] != '\n' {
		write(stdout, "")
	}
	return 0
}
