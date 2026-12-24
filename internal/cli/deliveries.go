package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printDeliveriesUsage(w io.Writer) {
	write(w,
		"Usage: diffotter deliveries <subcommand> [options]",
		"",
		"Subcommands:",
		"  retry <delivery-id> --dsn <dsn>",
		"",
		"retry moves one dead delivery back to pending and resets its attempt",
		"counter so the next worker pass claims it. Any other delivery state is",
		"refused. Accepts --config <path> as a DSN fallback. Exit codes: 0 ok,",
		"1 database failure or delivery not dead, 2 invalid input.",
	)
}

func runDeliveries(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printDeliveriesUsage(stderr)
		return 2
	}
	switch args[0] {
	case "retry":
		return runDeliveriesRetry(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printDeliveriesUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown deliveries subcommand %q\n", args[0])
		printDeliveriesUsage(stderr)
		return 2
	}
}

func runDeliveriesRetry(args []string, stdout, stderr io.Writer) int {
	// Accept flags before or after the delivery ID, matching the documented
	// `deliveries retry <delivery-id> --dsn <dsn>` form.
	var dsnValue, configPath string
	var positionals []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			positionals = append(positionals, args[i+1:]...)
			i = len(args)
		case arg == "-h" || arg == "--help":
			printDeliveriesUsage(stderr)
			return 0
		case arg == "--dsn":
			if i+1 >= len(args) {
				write(stderr, "diffotter: --dsn requires a value")
				return 2
			}
			i++
			dsnValue = args[i]
		case strings.HasPrefix(arg, "--dsn="):
			dsnValue = strings.TrimPrefix(arg, "--dsn=")
		case arg == "--config":
			if i+1 >= len(args) {
				write(stderr, "diffotter: --config requires a value")
				return 2
			}
			i++
			configPath = args[i]
		case strings.HasPrefix(arg, "--config="):
			configPath = strings.TrimPrefix(arg, "--config=")
		case strings.HasPrefix(arg, "-"):
			printf(stderr, "diffotter: unknown flag %q\n", arg)
			printDeliveriesUsage(stderr)
			return 2
		default:
			positionals = append(positionals, arg)
		}
	}
	if len(positionals) != 1 {
		write(stderr, "diffotter: deliveries retry requires exactly one delivery ID")
		printDeliveriesUsage(stderr)
		return 2
	}
	deliveryID := strings.TrimSpace(positionals[0])
	if deliveryID == "" {
		write(stderr, "diffotter: delivery ID is required")
		return 2
	}
	dsnValue = strings.TrimSpace(dsnValue)
	if dsnValue == "" {
		opCfg, cfgErr := configstore.LoadEffective(strings.TrimSpace(configPath))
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
	pgStore, err := postgres.Open(dsnValue)
	if err != nil {
		printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, dsnValue))
		return 2
	}
	defer func() { _ = pgStore.Close() }()
	if err := pgStore.RetryDelivery(context.Background(), deliveryID); err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			printf(stderr, "diffotter: delivery %s not found\n", deliveryID)
		case errors.Is(err, store.ErrInvalidInput):
			printf(stderr, "diffotter: %v\n", err)
		default:
			printf(stderr, "diffotter: retry delivery: %v\n", err)
		}
		return 1
	}
	write(stdout, fmt.Sprintf("delivery %s state=pending attempts=0", deliveryID))
	return 0
}
