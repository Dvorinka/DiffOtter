package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printRetentionUsage(w io.Writer) {
	write(w,
		"Usage: diffotter retention prune --dsn <dsn> [--older-than 30d] [--apply] [--format text|json]",
		"",
		"Dry-run by default: reports terminal deliveries and superseded/canceled",
		"snapshot patches older than the cutoff. Pass --apply to delete/clear them.",
		"Snapshot metadata, findings, and audit history are always preserved.",
		"Exit codes: 0 complete, 1 database failure, 2 invalid input.",
	)
}

func parseRetentionDuration(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if strings.HasSuffix(s, "d") {
		daysStr := strings.TrimSuffix(s, "d")
		days, err := strconv.Atoi(daysStr)
		if err != nil || days <= 0 {
			return 0, fmt.Errorf("invalid duration %q (use e.g. 30d or 720h)", raw)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid duration %q (use e.g. 30d or 720h)", raw)
	}
	return d, nil
}

func runRetention(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printRetentionUsage(stderr)
		return 2
	}
	switch args[0] {
	case "prune":
		return runRetentionPrune(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printRetentionUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown retention subcommand %q\n", args[0])
		printRetentionUsage(stderr)
		return 2
	}
}

func runRetentionPrune(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("retention prune", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printRetentionUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	olderThan := fs.String("older-than", "30d", "")
	apply := fs.Bool("apply", false, "")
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
	dsnValue := strings.TrimSpace(*dsn)
	if dsnValue == "" {
		write(stderr, "diffotter: --dsn is required")
		return 2
	}
	if *format != "text" && *format != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	dur, err := parseRetentionDuration(*olderThan)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	pgStore, err := postgres.Open(dsnValue)
	if err != nil {
		printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	defer func() { _ = pgStore.Close() }()
	report, err := pgStore.PruneOldData(context.Background(), time.Now().UTC().Add(-dur), *apply)
	if err != nil {
		printf(stderr, "diffotter: retention prune: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	if *format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			printf(stderr, "diffotter: write retention output: %v\n", err)
			return 1
		}
		return 0
	}
	mode := "dry-run"
	if !report.DryRun {
		mode = "applied"
	}
	write(stdout, fmt.Sprintf("diffotter retention prune (%s, cutoff %s): %d terminal deliveries, %d superseded/canceled patches",
		mode, report.Cutoff.Format(time.RFC3339), report.DeliveriesCount, report.PatchesCleared))
	return 0
}
