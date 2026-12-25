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

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printRetentionUsage(w io.Writer) {
	write(w,
		"Usage: diffotter retention <subcommand> [options]",
		"",
		"Subcommands:",
		"  prune        --dsn <dsn> [--older-than 30d] [--apply] [--format text|json]",
		"  set          --dsn <dsn> --workspace <id|name> --days <n|off> [--format text|json]",
		"  show         --dsn <dsn> --workspace <id|name> [--format text|json]",
		"  export       --dsn <dsn> --repo <owner/repo> [--format json]",
		"  delete-repo  --dsn <dsn> --repo <owner/repo> --confirm <owner/repo> [--format text|json]",
		"",
		"prune defaults to dry-run and clears old terminal deliveries and",
		"superseded/canceled snapshot patches while preserving metadata, findings,",
		"and audit history. Cutoff precedence: an explicit --older-than overrides",
		"every workspace retention setting with one global window; when omitted,",
		"each workspace's retention_days (set with 'retention set') applies to its",
		"snapshots and the 30-day global default is the fallback. Deliveries are",
		"instance-scoped and always use the global window. export emits a scoped",
		"repository audit bundle with zero secrets or raw webhook payloads.",
		"delete-repo requires exact --confirm match. All subcommands accept",
		"--config <path> as a DSN fallback. Exit codes: 0 ok, 1 database failure,",
		"2 invalid input.",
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

func resolveRetentionDSN(dsnFlag, configFlag string, stderr io.Writer) (string, bool) {
	dsnValue := strings.TrimSpace(dsnFlag)
	if dsnValue != "" {
		return dsnValue, true
	}
	opCfg, err := configstore.LoadEffective(strings.TrimSpace(configFlag))
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return "", false
	}
	dsnValue = strings.TrimSpace(opCfg.DSN)
	if dsnValue == "" {
		write(stderr, "diffotter: --dsn is required")
		return "", false
	}
	return dsnValue, true
}

func runRetention(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printRetentionUsage(stderr)
		return 2
	}
	switch args[0] {
	case "prune":
		return runRetentionPrune(args[1:], stdout, stderr)
	case "set":
		return runRetentionSet(args[1:], stdout, stderr)
	case "show":
		return runRetentionShow(args[1:], stdout, stderr)
	case "export":
		return runRetentionExport(args[1:], stdout, stderr)
	case "delete-repo":
		return runRetentionDeleteRepo(args[1:], stdout, stderr)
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
	configPath := fs.String("config", "", "")
	olderThan := fs.String("older-than", "", "")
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
	dsnValue, ok := resolveRetentionDSN(*dsn, *configPath, stderr)
	if !ok {
		return 2
	}
	if *format != "text" && *format != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	olderThanSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "older-than" {
			olderThanSet = true
		}
	})
	opts := store.PruneOptions{DefaultRetentionDays: store.DefaultRetentionDays, Apply: *apply}
	if olderThanSet {
		dur, err := parseRetentionDuration(*olderThan)
		if err != nil {
			printf(stderr, "diffotter: %v\n", err)
			return 2
		}
		opts.ExplicitOlderThan = &dur
	}
	pgStore, err := postgres.Open(dsnValue)
	if err != nil {
		printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	defer func() { _ = pgStore.Close() }()
	auditEvent := &store.AuditEvent{
		Action: "retention.prune", TargetType: "retention", TargetID: "global",
		Outcome: store.AuditOutcomeFailure,
		Detail:  map[string]string{"apply": strconv.FormatBool(*apply)},
	}
	defer func() { appendCLIAudit(context.Background(), pgStore, auditEvent) }()
	report, err := pgStore.PruneOldData(context.Background(), opts)
	if err != nil {
		printf(stderr, "diffotter: retention prune: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	auditEvent.Outcome = store.AuditOutcomeSuccess
	auditEvent.Detail["count"] = strconv.FormatInt(report.DeliveriesCount+report.PatchesCleared, 10)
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
	write(stdout, fmt.Sprintf("diffotter retention prune (%s, mode %s, cutoff %s): %d terminal deliveries, %d superseded/canceled patches",
		mode, report.RetentionMode, report.Cutoff.Format(time.RFC3339), report.DeliveriesCount, report.PatchesCleared))
	return 0
}

// runRetentionSet sets or clears the per-workspace retention window.
func runRetentionSet(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("retention set", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printRetentionUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	workspace := fs.String("workspace", "", "")
	days := fs.String("days", "", "")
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
	if *format != "text" && *format != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	wsRef := strings.TrimSpace(*workspace)
	if wsRef == "" {
		write(stderr, "diffotter: --workspace is required")
		return 2
	}
	var retention *int
	rawDays := strings.TrimSpace(strings.ToLower(*days))
	switch rawDays {
	case "":
		write(stderr, "diffotter: --days is required (a positive day count or off)")
		return 2
	case "off", "none", "null", "inherit":
		retention = nil
	default:
		n, err := strconv.Atoi(rawDays)
		if err != nil || n < store.MinRetentionDays || n > store.MaxRetentionDays {
			printf(stderr, "diffotter: --days must be between %d and %d or off\n", store.MinRetentionDays, store.MaxRetentionDays)
			return 2
		}
		retention = &n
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
	ctx := context.Background()
	ws, err := pgStore.FindWorkspace(ctx, wsRef)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			printf(stderr, "diffotter: workspace %q not found\n", wsRef)
			return 2
		}
		printf(stderr, "diffotter: find workspace: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	auditEvent := &store.AuditEvent{
		Action: "settings.workspace.retention", TargetType: "workspace", TargetID: string(ws.ID),
		WorkspaceID: ws.ID, Outcome: store.AuditOutcomeFailure,
		Detail: map[string]string{"interface": "cli"},
	}
	defer func() { appendCLIAudit(context.Background(), pgStore, auditEvent) }()
	updated, err := pgStore.SetWorkspaceRetention(ctx, ws.ID, retention)
	if err != nil {
		printf(stderr, "diffotter: set workspace retention: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	auditEvent.Outcome = store.AuditOutcomeSuccess
	if *format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(newWorkspaceRetentionView(updated)); err != nil {
			printf(stderr, "diffotter: write retention output: %v\n", err)
			return 1
		}
		return 0
	}
	write(stdout, formatWorkspaceRetention(updated))
	return 0
}

// runRetentionShow prints the effective retention of one workspace.
func runRetentionShow(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("retention show", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printRetentionUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	workspace := fs.String("workspace", "", "")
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
	if *format != "text" && *format != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	wsRef := strings.TrimSpace(*workspace)
	if wsRef == "" {
		write(stderr, "diffotter: --workspace is required")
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
	ws, err := pgStore.FindWorkspace(context.Background(), wsRef)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			printf(stderr, "diffotter: workspace %q not found\n", wsRef)
			return 2
		}
		printf(stderr, "diffotter: find workspace: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	if *format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(newWorkspaceRetentionView(ws)); err != nil {
			printf(stderr, "diffotter: write retention output: %v\n", err)
			return 1
		}
		return 0
	}
	write(stdout, formatWorkspaceRetention(ws))
	return 0
}

// workspaceRetentionView is the CLI wire form of one workspace's effective
// retention setting.
type workspaceRetentionView struct {
	WorkspaceID   string `json:"workspaceId"`
	WorkspaceName string `json:"workspaceName"`
	RetentionDays *int   `json:"retentionDays"`
	EffectiveDays int    `json:"effectiveDays"`
	Source        string `json:"source"`
}

func newWorkspaceRetentionView(ws *store.Workspace) workspaceRetentionView {
	view := workspaceRetentionView{
		WorkspaceID:   string(ws.ID),
		WorkspaceName: ws.Name,
		RetentionDays: ws.RetentionDays,
		EffectiveDays: store.DefaultRetentionDays,
		Source:        "global-default",
	}
	if ws.RetentionDays != nil {
		days := *ws.RetentionDays
		view.RetentionDays = &days
		view.EffectiveDays = days
		view.Source = "workspace"
	}
	return view
}

func formatWorkspaceRetention(ws *store.Workspace) string {
	view := newWorkspaceRetentionView(ws)
	if view.RetentionDays == nil {
		return fmt.Sprintf("workspace %s (%s): retention inherit (global default %d days)",
			view.WorkspaceName, view.WorkspaceID, view.EffectiveDays)
	}
	return fmt.Sprintf("workspace %s (%s): retention %d days (source %s)",
		view.WorkspaceName, view.WorkspaceID, view.EffectiveDays, view.Source)
}

type retentionExportBundle struct {
	SchemaVersion int                  `json:"schemaVersion"`
	ExportedAt    time.Time            `json:"exportedAt"`
	Repository    *store.Repository    `json:"repository"`
	Snapshots     []*store.Snapshot    `json:"snapshots"`
	Runs          []*store.Run         `json:"runs"`
	Findings      []*store.Finding     `json:"findings"`
	LearnedRules  []*store.LearnedRule `json:"learnedRules"`
}

func runRetentionExport(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("retention export", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printRetentionUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	repoFull := fs.String("repo", "", "")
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
	if *format != "json" {
		printf(stderr, "diffotter: unsupported format %q (want json)\n", *format)
		return 2
	}
	owner, name, ok := strings.Cut(strings.TrimSpace(*repoFull), "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		write(stderr, "diffotter: --repo must be in owner/repo format")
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
	auditEvent := &store.AuditEvent{
		Action: "export.repository", TargetType: "repository", TargetID: strings.TrimSpace(*repoFull),
		Outcome: store.AuditOutcomeFailure, Detail: map[string]string{"format": "json"},
	}
	defer func() { appendCLIAudit(context.Background(), pgStore, auditEvent) }()
	ctx := context.Background()
	repo, err := pgStore.FindRepository(ctx, owner, name)
	if err != nil {
		printf(stderr, "diffotter: find repository %s/%s: %v\n", owner, name, err)
		return 1
	}
	auditEvent.WorkspaceID = repo.WorkspaceID
	auditEvent.TargetID = string(repo.ID)
	auditEvent.Detail["repository"] = repo.FullName
	snaps, err := pgStore.ListSnapshotsMeta(ctx, repo.ID)
	if err != nil {
		printf(stderr, "diffotter: list snapshots: %v\n", err)
		return 1
	}
	runs := make([]*store.Run, 0)
	findings := make([]*store.Finding, 0)
	for _, snap := range snaps {
		snapRuns, err := pgStore.ListRunsBySnapshot(ctx, snap.ID)
		if err != nil {
			printf(stderr, "diffotter: list runs: %v\n", err)
			return 1
		}
		runs = append(runs, snapRuns...)
		for _, r := range snapRuns {
			rf, err := pgStore.ListFindings(ctx, r.ID)
			if err != nil {
				printf(stderr, "diffotter: list findings: %v\n", err)
				return 1
			}
			findings = append(findings, rf...)
		}
	}
	allRules, _ := pgStore.ListLearnedRules(ctx, repo.WorkspaceID)
	repoRules := make([]*store.LearnedRule, 0)
	for _, lr := range allRules {
		if lr.RepositoryID == repo.ID {
			repoRules = append(repoRules, lr)
		}
	}
	bundle := retentionExportBundle{
		SchemaVersion: 1,
		ExportedAt:    time.Now().UTC(),
		Repository:    repo,
		Snapshots:     snaps,
		Runs:          runs,
		Findings:      findings,
		LearnedRules:  repoRules,
	}
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(bundle); err != nil {
		printf(stderr, "diffotter: encode export: %v\n", err)
		return 1
	}
	auditEvent.Outcome = store.AuditOutcomeSuccess
	auditEvent.Detail["count"] = strconv.Itoa(len(snaps) + len(runs) + len(findings))
	return 0
}

func runRetentionDeleteRepo(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("retention delete-repo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printRetentionUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	repoFull := fs.String("repo", "", "")
	confirm := fs.String("confirm", "", "")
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
	if *format != "text" && *format != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	target := strings.TrimSpace(*repoFull)
	owner, name, ok := strings.Cut(target, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		write(stderr, "diffotter: --repo must be in owner/repo format")
		return 2
	}
	if strings.TrimSpace(*confirm) != target {
		printf(stderr, "diffotter: --confirm must exactly match %q to delete repository data\n", target)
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
	auditEvent := &store.AuditEvent{
		Action: "repository.data.delete", TargetType: "repository", TargetID: target,
		Outcome: store.AuditOutcomeFailure, Detail: map[string]string{"repository": target},
	}
	defer func() { appendCLIAudit(context.Background(), pgStore, auditEvent) }()
	ctx := context.Background()
	repo, err := pgStore.FindRepository(ctx, owner, name)
	if err != nil {
		printf(stderr, "diffotter: find repository %s: %v\n", target, err)
		return 1
	}
	auditEvent.WorkspaceID = repo.WorkspaceID
	auditEvent.TargetID = string(repo.ID)
	auditEvent.Detail["repository"] = repo.FullName
	report, err := pgStore.DeleteRepositoryData(ctx, repo.ID)
	if err != nil {
		printf(stderr, "diffotter: delete repository data: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	auditEvent.Outcome = store.AuditOutcomeSuccess
	auditEvent.Detail["count"] = strconv.FormatInt(report.SnapshotsDeleted+report.LearnedRulesDeleted, 10)
	if *format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			printf(stderr, "diffotter: encode delete report: %v\n", err)
			return 1
		}
		return 0
	}
	write(stdout, fmt.Sprintf("diffotter retention delete-repo %s: deleted %d snapshot(s) (with cascading runs/findings/notes/audits) and %d learned rule(s)",
		target, report.SnapshotsDeleted, report.LearnedRulesDeleted))
	return 0
}
