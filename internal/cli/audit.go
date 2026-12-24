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

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printAuditUsage(w io.Writer) {
	write(w,
		"Usage: diffotter audit list [options]",
		"       diffotter audit export [options]",
		"",
		"Subcommands:",
		"  list    --dsn <dsn> [--format text|json] [--limit <1..100>] [filters]",
		"  export  --dsn <dsn> [--format json] [--limit <1..5000>] [filters]",
		"",
		"Filters: --workspace <id> --principal <id> --action <action>",
		"  --outcome <allow|deny|success|failure> --target-type <type>",
		"  --target-id <id> --from <rfc3339|date> --to <rfc3339|date>",
		"  --before <event-id>",
		"",
		"Reads append-only sanitized audit history directly from Postgres. Pages",
		"are newest first. JSON includes count, limit, truncated and nextBefore;",
		"use --before with nextBefore to continue. Export is bounded and records",
		"its own export.audit event after success. Dates are inclusive UTC bounds.",
		"All subcommands accept --config <path> as a DSN fallback. Exit codes: 0",
		"ok, 1 store or output failure, 2 invalid input or configuration.",
	)
}

func runAudit(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printAuditUsage(stderr)
		return 2
	}
	switch args[0] {
	case "list":
		return runAuditCommand(args[1:], false, stdout, stderr)
	case "export":
		return runAuditCommand(args[1:], true, stdout, stderr)
	case "help", "-h", "--help":
		printAuditUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown audit subcommand %q\n", args[0])
		printAuditUsage(stderr)
		return 2
	}
}

func appendCLIAudit(ctx context.Context, audit store.AuditStore, event *store.AuditEvent) {
	if audit == nil || event == nil {
		return
	}
	if event.PrincipalID == "" {
		event.PrincipalID = "operator"
	}
	if event.PrincipalName == "" {
		event.PrincipalName = "operator"
	}
	if event.Detail == nil {
		event.Detail = map[string]string{}
	}
	if event.Detail["interface"] == "" {
		event.Detail["interface"] = "cli"
	}
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = audit.AppendAuditEvent(bounded, event)
}

func runAuditCommand(args []string, export bool, stdout, stderr io.Writer) int {
	name := "audit list"
	defaultFormat := "text"
	defaultLimit := 100
	maxLimit := 100
	if export {
		name = "audit export"
		defaultFormat = "json"
		defaultLimit = store.AuditMaxLimit
		maxLimit = store.AuditMaxLimit
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printAuditUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	workspace := fs.String("workspace", "", "")
	principal := fs.String("principal", "", "")
	action := fs.String("action", "", "")
	outcome := fs.String("outcome", "", "")
	targetType := fs.String("target-type", "", "")
	targetID := fs.String("target-id", "", "")
	from := fs.String("from", "", "")
	to := fs.String("to", "", "")
	before := fs.String("before", "", "")
	limitRaw := fs.String("limit", "", "")
	format := fs.String("format", defaultFormat, "")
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
	if export && formatValue != "json" {
		printf(stderr, "diffotter: unsupported format %q (want json)\n", formatValue)
		return 2
	}
	if !export && formatValue != "text" && formatValue != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", formatValue)
		return 2
	}
	limit := defaultLimit
	if strings.TrimSpace(*limitRaw) != "" {
		parsed, err := strconv.Atoi(strings.TrimSpace(*limitRaw))
		if err != nil || parsed < 1 || parsed > maxLimit {
			printf(stderr, "diffotter: --limit must be an integer between 1 and %d\n", maxLimit)
			return 2
		}
		limit = parsed
	}
	fromTime, toTime, err := store.ParseAuditEventRange(*from, *to)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	filter := store.AuditEventFilter{
		WorkspaceID: store.ID(strings.TrimSpace(*workspace)),
		PrincipalID: store.ID(strings.TrimSpace(*principal)),
		Action:      strings.TrimSpace(*action),
		Outcome:     strings.TrimSpace(*outcome),
		TargetType:  strings.TrimSpace(*targetType),
		TargetID:    strings.TrimSpace(*targetID),
		From:        fromTime,
		To:          toTime,
		Before:      strings.TrimSpace(*before),
		Limit:       limit,
	}
	if err := store.NormalizeAuditEventFilter(&filter); err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	dsnValue, ok := resolveRetentionDSN(*dsn, *configPath, stderr)
	if !ok {
		return 2
	}
	pgStore, err := postgres.Open(dsnValue)
	if err != nil {
		printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	defer func() { _ = pgStore.Close() }()

	var auditEvent *store.AuditEvent
	if export {
		auditEvent = &store.AuditEvent{
			WorkspaceID: filter.WorkspaceID,
			Action:      "export.audit",
			TargetType:  "audit",
			TargetID:    "global",
			Outcome:     store.AuditOutcomeFailure,
			Detail:      map[string]string{"format": "json"},
		}
		defer func() { appendCLIAudit(context.Background(), pgStore, auditEvent) }()
	}
	page, err := pgStore.ListAuditEvents(context.Background(), filter)
	if err != nil {
		printf(stderr, "diffotter: list audit events: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	wire := api.NewAuditEventPage(page, filter.Limit)
	if formatValue == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(wire); err != nil {
			printf(stderr, "diffotter: write audit output: %v\n", err)
			return 1
		}
	} else {
		for _, event := range wire.Events {
			write(stdout, fmt.Sprintf("%s %s %s %s principal=%s target=%s/%s workspace=%s",
				event.ID, event.OccurredAt.UTC().Format(time.RFC3339), cleanText(event.Action),
				cleanText(event.Outcome), cleanText(event.PrincipalName), cleanText(event.TargetType),
				cleanText(event.TargetID), cleanText(event.WorkspaceID)))
		}
	}
	if export {
		auditEvent.Outcome = store.AuditOutcomeSuccess
		auditEvent.Detail["count"] = strconv.Itoa(wire.Count)
		auditEvent.Detail["result"] = "complete"
		if wire.Truncated {
			auditEvent.Detail["result"] = "truncated"
		}
	}
	return 0
}
