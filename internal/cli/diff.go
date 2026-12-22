package cli

import (
	"errors"
	"flag"
	"io"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func printDiffUsage(w io.Writer) {
	write(w,
		"Usage: diffotter diff [--staged | --base <ref>] [-- <path>...]",
		"",
		"Write a unified diff of local changes to stdout.",
		"With no selector, diffs tracked unstaged changes against the index.",
		"Capture is read-only: optional locks, external diff tools, and textconv are disabled.",
		"",
		"Options:",
		"  --staged        diff the index against HEAD, including staged new files",
		"  --base <ref>    diff HEAD against its merge base with the local ref",
		"  -h, --help      show this help",
	)
}

// captureSnapshot is a test seam for exercising incomplete snapshot handling.
var captureSnapshot = snapshot.Capture

func runDiff(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printDiffUsage(stderr) }

	staged := fs.Bool("staged", false, "")
	base := fs.String("base", "", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	baseSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "base" {
			baseSet = true
		}
	})
	if *staged && baseSet {
		write(stderr, "diffotter: --staged and --base are mutually exclusive")
		return 2
	}
	baseRef := strings.TrimSpace(*base)
	if baseSet && baseRef == "" {
		write(stderr, "diffotter: base ref is required")
		return 2
	}

	mode := snapshot.ModeWorkingTree
	switch {
	case *staged:
		mode = snapshot.ModeStaged
	case baseSet:
		mode = snapshot.ModeBase
	}

	snap, err := captureSnapshot(snapshot.Options{
		Mode:    mode,
		BaseRef: baseRef,
		Paths:   fs.Args(),
	})
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		var inputErr *snapshot.InputError
		if errors.As(err, &inputErr) {
			return 2
		}
		return 1
	}
	if !snap.Complete {
		printf(
			stderr,
			"diffotter: snapshot incomplete: %s; retry when the checkout is stable\n",
			strings.Join(snap.IncompleteReasons, "; "),
		)
		return 1
	}
	if _, err := stdout.Write(snap.Patch); err != nil {
		printf(stderr, "diffotter: write diff: %v\n", err)
		return 1
	}
	return 0
}
