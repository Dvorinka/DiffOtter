package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/impact"
)

func printImpactUsage(w io.Writer) {
	write(w,
		"Usage: diffotter impact --base <ref> [--head <ref>] [--repo <path>] [--format text|json]",
		"",
		"Report the deterministic, read-only change impact between two local",
		"Git refs. The worktree and index are never modified; every Git command",
		"is a read run with optional locks disabled.",
		"",
		"The report lists:",
		"  - changed Go packages with added/modified/deleted status, mapped with",
		"    go list over a temporary git archive of the ref (no network), plus",
		"    their direct and transitive dependents from the same import graph;",
		"  - changed API operations by diffing api/openapi.yaml at both refs;",
		"  - changed migration files under internal/store/migrations with their",
		"    numeric order, plus gap and duplicate checks on the head sequence;",
		"  - every other changed file grouped by extension as not analysed.",
		"",
		"Unavailable or incomplete sub-analysis (missing go toolchain, missing",
		"or unparseable OpenAPI document, unmapped packages) is reported",
		"explicitly in the output, never silently omitted or guessed. Output is",
		"deterministic: no timestamps, sorted lists, stable JSON schemaVersion",
		"1, so repeated runs over unchanged refs are byte-identical.",
		"",
		"--base is required; --head defaults to HEAD; --repo defaults to the",
		"current directory. --format defaults to text; json emits the report.",
		"Exit codes: 0 report produced (unavailable sections are marked in the",
		"report), 1 a Git or tooling operation failed, 2 invalid input (bad",
		"flags, missing or invalid ref, not a Git work tree).",
	)
}

func runImpact(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("impact", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printImpactUsage(stderr) }
	base := fs.String("base", "", "")
	head := fs.String("head", "", "")
	repo := fs.String("repo", "", "")
	format := fs.String("format", "text", "")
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
	formatValue := strings.ToLower(strings.TrimSpace(*format))
	if formatValue != "text" && formatValue != "json" {
		printf(stderr, "diffotter: unsupported format %q: want text or json\n", formatValue)
		return 2
	}
	baseValue := strings.TrimSpace(*base)
	if baseValue == "" {
		write(stderr, "diffotter: --base is required")
		return 2
	}

	report, err := impact.Analyze(impact.Options{
		Repo: strings.TrimSpace(*repo),
		Base: baseValue,
		Head: strings.TrimSpace(*head),
	})
	if err != nil {
		if errors.Is(err, impact.ErrInvalidInput) {
			printf(stderr, "diffotter: %v\n", err)
			return 2
		}
		printf(stderr, "diffotter: impact analysis failed: %v\n", err)
		return 1
	}

	if formatValue == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			printf(stderr, "diffotter: write json: %v\n", err)
			return 1
		}
		return 0
	}
	if _, err := io.WriteString(stdout, impact.RenderText(report)); err != nil {
		printf(stderr, "diffotter: write text: %v\n", err)
		return 1
	}
	return 0
}
