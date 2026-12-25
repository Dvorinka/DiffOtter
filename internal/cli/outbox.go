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
	"github.com/Dvorinka/DiffOtter/internal/outbox"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printOutboxUsage(w io.Writer) {
	write(w,
		"Usage: diffotter outbox <subcommand> [options]",
		"",
		"Subcommands:",
		"  list [--dsn <dsn>] [--config <path>] [--format text|json] [--limit <n>]",
		"  drain [--dsn <dsn>] [--config <path>] [--format text|json] [--limit <n>]",
		"  retry <item-id> [--dsn <dsn>] [--config <path>] [--format text|json]",
		"",
		"The signed outbound webhook outbox is opt-in: destinations come from",
		"DIFFOTTER_OUTBOX_DESTINATIONS (JSON array) or the operator config file",
		"(outboxDestinations). With no destinations configured nothing is",
		"enqueued and no network call is made. list shows delivery metadata",
		"(never payloads or secrets). drain delivers due items to the configured",
		"destinations with HMAC-SHA256 signatures, bounded retries and",
		"dead-letter. retry moves one dead item back to pending with attempts",
		"reset. Exit codes: 0 ok, 1 database or delivery failure, 2 invalid",
		"input or no destinations configured.",
	)
}

func runOutbox(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printOutboxUsage(stderr)
		return 2
	}
	switch args[0] {
	case "list":
		return runOutboxList(args[1:], stdout, stderr)
	case "drain":
		return runOutboxDrain(args[1:], stdout, stderr)
	case "retry":
		return runOutboxRetry(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printOutboxUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown outbox subcommand %q\n", args[0])
		printOutboxUsage(stderr)
		return 2
	}
}

// openOutboxStore opens the Postgres store for outbox commands, resolving
// the DSN from --dsn, then the operator config.
func openOutboxStore(dsnFlag, configPath string, stderr io.Writer) (*postgres.Store, int) {
	cfgPath := strings.TrimSpace(configPath)
	if cfgPath == "" {
		cfgPath = configstore.DefaultPath()
	}
	opCfg, err := configstore.LoadEffective(cfgPath)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return nil, 2
	}
	dsn := strings.TrimSpace(dsnFlag)
	if dsn == "" {
		dsn = strings.TrimSpace(opCfg.DSN)
	}
	if dsn == "" {
		write(stderr, "diffotter: outbox requires --dsn or a configured DSN")
		return nil, 2
	}
	pgStore, err := postgres.Open(dsn)
	if err != nil {
		printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, dsn))
		return nil, 2
	}
	return pgStore, 0
}

// outboxItemJSON is the metadata-only listing shape; payloads and secrets
// never appear in CLI output.
type outboxItemJSON struct {
	ID             string  `json:"id"`
	DestinationID  string  `json:"destinationId"`
	DestinationURL string  `json:"destinationUrl"`
	EventType      string  `json:"eventType"`
	State          string  `json:"state"`
	Attempts       int     `json:"attempts"`
	LastError      string  `json:"lastError,omitempty"`
	CreatedAt      string  `json:"createdAt"`
	DeliveredAt    *string `json:"deliveredAt,omitempty"`
}

func outboxItemView(item *store.OutboxItem) outboxItemJSON {
	view := outboxItemJSON{
		ID:             string(item.ID),
		DestinationID:  item.DestinationID,
		DestinationURL: item.DestinationURL,
		EventType:      item.EventType,
		State:          item.State,
		Attempts:       item.Attempts,
		LastError:      item.LastError,
		CreatedAt:      item.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
	}
	if item.DeliveredAt != nil {
		formatted := item.DeliveredAt.UTC().Format("2006-01-02T15:04:05Z")
		view.DeliveredAt = &formatted
	}
	return view
}

func runOutboxList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("outbox list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printOutboxUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	format := fs.String("format", "text", "")
	limit := fs.Int("limit", 50, "")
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
	case "text", "json":
	default:
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	if *limit <= 0 || *limit > 500 {
		write(stderr, "diffotter: --limit must be between 1 and 500")
		return 2
	}
	pgStore, code := openOutboxStore(*dsn, *configPath, stderr)
	if pgStore == nil {
		return code
	}
	defer func() { _ = pgStore.Close() }()
	items, err := pgStore.ListOutbox(context.Background(), *limit)
	if err != nil {
		printf(stderr, "diffotter: list outbox: %v\n", err)
		return 1
	}
	if *format == "json" {
		views := make([]outboxItemJSON, 0, len(items))
		for _, item := range items {
			views = append(views, outboxItemView(item))
		}
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(views); err != nil {
			printf(stderr, "diffotter: write outbox list: %v\n", err)
			return 2
		}
		return 0
	}
	for _, item := range items {
		line := fmt.Sprintf("%s dst=%s event=%s state=%s attempts=%d created=%s",
			item.ID, item.DestinationID, item.EventType, item.State, item.Attempts,
			item.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"))
		if item.LastError != "" {
			line += fmt.Sprintf(" error=%q", item.LastError)
		}
		write(stdout, line)
	}
	printf(stdout, "outbox: %d item(s)\n", len(items))
	return 0
}

func runOutboxDrain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("outbox drain", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printOutboxUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	format := fs.String("format", "text", "")
	limit := fs.Int("limit", outbox.MaxItemsPerDrain, "")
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
	case "text", "json":
	default:
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	if *limit <= 0 || *limit > outbox.MaxItemsPerDrain {
		printf(stderr, "diffotter: --limit must be between 1 and %d\n", outbox.MaxItemsPerDrain)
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
	dests, err := outbox.LoadDestinations(opCfg)
	if err != nil {
		printf(stderr, "diffotter: invalid outbox configuration: %v\n", err)
		return 2
	}
	if len(dests) == 0 {
		write(stderr, "diffotter: no outbox destinations configured (set DIFFOTTER_OUTBOX_DESTINATIONS or outboxDestinations)")
		return 2
	}
	pgStore, code := openOutboxStore(*dsn, *configPath, stderr)
	if pgStore == nil {
		return code
	}
	defer func() { _ = pgStore.Close() }()
	result, err := outbox.Drain(context.Background(), pgStore, dests, outbox.DrainOptions{Limit: *limit})
	if err != nil {
		printf(stderr, "diffotter: outbox drain: %v\n", err)
		return 1
	}
	if *format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(result); err != nil {
			printf(stderr, "diffotter: write drain result: %v\n", err)
			return 2
		}
	} else {
		printf(stdout, "outbox: claimed=%d delivered=%d retried=%d dead=%d failed=%d\n",
			result.Claimed, result.Delivered, result.Retried, result.Dead, result.Failed)
	}
	if result.Failed > 0 {
		return 1
	}
	return 0
}

func runOutboxRetry(args []string, stdout, stderr io.Writer) int {
	// Accept flags before or after the item ID, matching the documented
	// `outbox retry <item-id> --dsn <dsn>` form and the deliveries retry
	// argument loop.
	var dsnValue, configPath, format string
	var positionals []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			positionals = append(positionals, args[i+1:]...)
			i = len(args)
		case arg == "-h" || arg == "--help":
			printOutboxUsage(stderr)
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
		case arg == "--format":
			if i+1 >= len(args) {
				write(stderr, "diffotter: --format requires a value")
				return 2
			}
			i++
			format = args[i]
		case strings.HasPrefix(arg, "--format="):
			format = strings.TrimPrefix(arg, "--format=")
		case strings.HasPrefix(arg, "-"):
			printf(stderr, "diffotter: unknown flag %q\n", arg)
			printOutboxUsage(stderr)
			return 2
		default:
			positionals = append(positionals, arg)
		}
	}
	if len(positionals) != 1 {
		write(stderr, "diffotter: outbox retry requires exactly one item ID")
		printOutboxUsage(stderr)
		return 2
	}
	if format == "" {
		format = "text"
	}
	switch format {
	case "text", "json":
	default:
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", format)
		return 2
	}
	pgStore, code := openOutboxStore(dsnValue, configPath, stderr)
	if pgStore == nil {
		return code
	}
	defer func() { _ = pgStore.Close() }()
	id := store.ID(strings.TrimSpace(positionals[0]))
	if id == "" {
		write(stderr, "diffotter: outbox item ID is required")
		return 2
	}
	if err := pgStore.RetryOutbox(context.Background(), id); err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			printf(stderr, "diffotter: outbox item %s not found\n", id)
		case errors.Is(err, store.ErrInvalidInput):
			printf(stderr, "diffotter: %v\n", err)
		default:
			printf(stderr, "diffotter: retry outbox item %s: %v\n", id, err)
		}
		return 1
	}
	if format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(map[string]string{"id": string(id), "state": store.OutboxStatePending}); err != nil {
			printf(stderr, "diffotter: write retry result: %v\n", err)
			return 2
		}
	} else {
		printf(stdout, "outbox: item %s moved to pending (attempts reset)\n", id)
	}
	return 0
}
