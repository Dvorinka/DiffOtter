package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printMigrateUsage(w io.Writer) {
	write(w,
		"Usage: diffotter migrate --dsn <dsn> [--format text|json]",
		"",
		"Apply all pending embedded Postgres schema migrations idempotently.",
		"Existing databases prepared via raw SQL are baselined automatically.",
		"Exit codes: 0 schema up to date, 1 migration failure, 2 invalid input.",
	)
}

func runMigrate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printMigrateUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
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
		opCfg, cfgErr := configstore.LoadEffective(strings.TrimSpace(*configPath))
		if cfgErr != nil {
			printf(stderr, "diffotter: %v\n", cfgErr)
			return 2
		}
		dsnValue = strings.TrimSpace(opCfg.DSN)
	}
	if dsnValue == "" {
		write(stderr, "diffotter: --dsn is required")
		return 2
	}
	if *format != "text" && *format != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	applied, err := postgres.Migrate(context.Background(), dsnValue)
	if err != nil {
		printf(stderr, "diffotter: migrate: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	if applied == nil {
		applied = []string{}
	}
	if *format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(map[string]any{"applied": applied, "count": len(applied)}); err != nil {
			printf(stderr, "diffotter: write migrate output: %v\n", err)
			return 1
		}
		return 0
	}
	if len(applied) == 0 {
		write(stdout, "diffotter: schema is up to date (0 migrations applied)")
		return 0
	}
	for _, m := range applied {
		write(stdout, fmt.Sprintf("applied %s", m))
	}
	write(stdout, fmt.Sprintf("diffotter: applied %d migration(s)", len(applied)))
	return 0
}
