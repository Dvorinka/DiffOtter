package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printUsageExportUsage(w io.Writer) {
	write(w,
		"Usage: diffotter usage --dsn <dsn> [--workspace <id|name>] [--from <rfc3339|date>] [--to <rfc3339|date>] [--format json|csv]",
		"",
		"Export recorded run usage and cost summed by repository, provider and",
		"UTC day over an inclusive window, read directly from Postgres. Rows are",
		"sorted by day, repository, provider. Unknown usage or cost is counted in",
		"its own unknown column and is never added to the known token or cost",
		"sums. from/to accept an RFC3339 timestamp or a YYYY-MM-DD date and are",
		"inclusive; a date-only from means 00:00:00Z that day and a date-only to",
		"means the end of that UTC day. When to is omitted it defaults to the end",
		"of the current UTC day; when from is omitted it defaults to 00:00:00Z on",
		"the UTC day 29 days before the to day (a 30-day window). Invalid or",
		"reversed ranges exit 2. --workspace selects one workspace by id or name;",
		"when omitted all workspaces are aggregated and labeled",
		"\"(all workspaces)\". --format defaults to json; csv uses CRLF line",
		"endings, a header row, a final TOTAL row, and neutralises formula",
		"injection in text cells with a leading single quote. Exit codes: 0",
		"exported, 1 a store read failed, 2 invalid input or configuration.",
	)
}

func runUsageExport(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("usage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printUsageExportUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	workspace := fs.String("workspace", "", "")
	from := fs.String("from", "", "")
	to := fs.String("to", "", "")
	format := fs.String("format", "json", "")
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
	if formatValue == "" {
		formatValue = "json"
	}
	if formatValue != "json" && formatValue != "csv" {
		printf(stderr, "diffotter: unsupported format %q: want json or csv\n", formatValue)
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
	rng, err := store.ParseUsageRange(*from, *to, time.Now())
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	pgStore, err := postgres.Open(dsnValue)
	if err != nil {
		printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, dsnValue))
		return 2
	}
	defer func() { _ = pgStore.Close() }()
	auditEvent := &store.AuditEvent{
		Action: "export.usage", TargetType: "workspace", TargetID: "global",
		Outcome: store.AuditOutcomeFailure, Detail: map[string]string{"format": formatValue},
	}
	defer func() { appendCLIAudit(context.Background(), pgStore, auditEvent) }()

	ctx := context.Background()
	var workspaceID store.ID
	workspaceLabel := "(all workspaces)"
	workspaceArg := strings.TrimSpace(*workspace)
	if workspaceArg != "" {
		ws, err := pgStore.FindWorkspace(ctx, workspaceArg)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				printf(stderr, "diffotter: workspace %q not found\n", workspaceArg)
			} else {
				printf(stderr, "diffotter: get workspace: %s\n", redactedDSNError(err, dsnValue))
			}
			return 1
		}
		workspaceID = ws.ID
		workspaceLabel = workspaceArg
	}
	if workspaceID != "" {
		auditEvent.WorkspaceID = workspaceID
		auditEvent.TargetID = string(workspaceID)
	}
	rows, err := pgStore.AggregateRunUsage(ctx, workspaceID, rng.From, rng.To)
	if err != nil {
		printf(stderr, "diffotter: aggregate usage: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	export := api.NewUsageExport(workspaceLabel, rng, rows)
	if formatValue == "csv" {
		if err := api.WriteUsageCSV(stdout, export); err != nil {
			printf(stderr, "diffotter: write csv: %v\n", err)
			return 1
		}
		auditEvent.Outcome = store.AuditOutcomeSuccess
		auditEvent.Detail["count"] = strconv.Itoa(len(export.Rows))
		return 0
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(export); err != nil {
		printf(stderr, "diffotter: write json: %v\n", err)
		return 1
	}
	auditEvent.Outcome = store.AuditOutcomeSuccess
	auditEvent.Detail["count"] = strconv.Itoa(len(export.Rows))
	return 0
}
