package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/policy"
)

func printInitUsage(w io.Writer) {
	write(w,
		"Usage: diffotter init [options]",
		"",
		"Create a starter v1 .diffotter.json policy file for local and CI reviews.",
		"",
		"  --output <path>        Destination path (default .diffotter.json)",
		"  --preset <name>        Preset: standard (failOn warning) or strict (failOn info)",
		"  --fail-on <severity>   Override failOn: none, info, warning, or error",
		"  --force                Overwrite an existing policy file",
		"",
		"Exit codes: 0 created, 2 invalid input or destination exists without --force.",
	)
}

func runInit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printInitUsage(stderr) }

	output := fs.String("output", policy.FileName, "")
	preset := fs.String("preset", "standard", "")
	failOn := fs.String("fail-on", "", "")
	force := fs.Bool("force", false, "")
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
	dest := strings.TrimSpace(*output)
	if dest == "" {
		write(stderr, "diffotter: --output requires a non-empty path")
		return 2
	}

	var p policy.Policy
	switch strings.ToLower(strings.TrimSpace(*preset)) {
	case "standard":
		p = policy.Policy{
			SchemaVersion: policy.SchemaVersion,
			FailOn:        "warning",
			Suppressions:  []policy.Suppression{},
		}
	case "strict":
		p = policy.Policy{
			SchemaVersion: policy.SchemaVersion,
			FailOn:        "info",
			Suppressions:  []policy.Suppression{},
		}
	default:
		printf(stderr, "diffotter: unsupported preset %q (want standard or strict)\n", *preset)
		return 2
	}
	if override := strings.TrimSpace(*failOn); override != "" {
		p.FailOn = override
	}
	if err := p.Validate(); err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}

	if _, err := os.Stat(dest); err == nil && !*force {
		printf(stderr, "diffotter: %s already exists (pass --force to overwrite)\n", dest)
		return 2
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		printf(stderr, "diffotter: marshal policy: %v\n", err)
		return 1
	}
	data = append(data, '\n')
	if _, err := policy.Parse(data); err != nil {
		printf(stderr, "diffotter: generated policy failed validation: %v\n", err)
		return 1
	}
	if dir := filepath.Dir(dest); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			printf(stderr, "diffotter: create parent directory: %v\n", err)
			return 1
		}
	}
	if err := os.WriteFile(dest, data, 0o644); err != nil {
		printf(stderr, "diffotter: write %s: %v\n", dest, err)
		return 1
	}
	write(stdout,
		fmt.Sprintf("Created %s (preset=%s, failOn=%s)", dest, strings.ToLower(strings.TrimSpace(*preset)), p.EffectiveFailOn()),
		"Next steps:",
		"  diffotter config validate",
		"  diffotter review --staged",
		"  diffotter ui --local",
	)
	return 0
}
