package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/prereview"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printChecksUsage(w io.Writer) {
	write(w,
		"Usage: diffotter checks rerun --run <run-id> [--policy <path>] [--dsn <dsn>] [--format text|json]",
		"       diffotter checks ignore --run <run-id> --check <check-id> --reason <text> [--dsn <dsn>] [--format text|json]",
		"",
		"Subcommands:",
		"  rerun   Recompute the deterministic merge risk and configured pre-merge",
		"          checks for one stored run from stored snapshot and run facts.",
		"          --policy optionally supplies a .diffotter.json policy file whose",
		"          preMergeChecks section configures the recomputed checks; when",
		"          absent no checks are configured. Never publishes, merges or",
		"          executes anything.",
		"  ignore  Record a durable ignore for one stored pre-merge check result.",
		"          --reason is required and bounded (1..2000 bytes). The actor is",
		"          the CLI operator; an ignored check keeps its status and is",
		"          never converted to pass.",
		"",
		"Both subcommands accept --config <path> as a DSN fallback, write",
		"machine-readable JSON to stdout with --format json, and record a",
		"checks.rerun or checks.ignore audit event. Exit codes: 0 ok, 1 store or",
		"output failure, 2 invalid input or configuration.",
	)
}

func runChecks(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printChecksUsage(stderr)
		return 2
	}
	switch args[0] {
	case "rerun":
		return runChecksRerun(args[1:], stdout, stderr)
	case "ignore":
		return runChecksIgnore(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printChecksUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown checks subcommand %q\n", args[0])
		printChecksUsage(stderr)
		return 2
	}
}

// checksCLIOutput is the machine-readable JSON stdout contract for the
// checks subcommands.
type checksCLIOutput struct {
	RunID          string                       `json:"runId"`
	MergeRisk      *review.MergeRisk            `json:"mergeRisk,omitempty"`
	PreMergeChecks []review.PreMergeCheckResult `json:"preMergeChecks"`
}

// storedFactsForRun builds the deterministic evaluation facts for one
// stored run from its snapshot, state, coverage and findings.
func storedFactsForRun(ctx context.Context, pgStore *postgres.Store, run *store.Run) (prereview.Facts, *store.Snapshot, error) {
	snap, err := pgStore.GetSnapshot(ctx, run.SnapshotID)
	if err != nil {
		return prereview.Facts{}, nil, err
	}
	stored, err := pgStore.ListFindings(ctx, run.ID)
	if err != nil {
		return prereview.Facts{}, nil, err
	}
	findings := make([]review.Finding, 0, len(stored))
	for _, f := range stored {
		if f.Suppressed {
			continue
		}
		findings = append(findings, review.Finding{
			ID:       string(f.ID),
			Severity: f.Severity,
			Category: f.Category,
			Message:  f.Message,
			Evidence: f.Evidence,
		})
	}
	var coverage review.Coverage
	if run.Coverage != nil {
		coverage = *run.Coverage
	}
	facts := prereview.FactsFromParts(
		snap.Patch, snap.Complete, snap.IncompleteReasons,
		run.State, coverage, findings, run.IncompleteReasons,
		snap.PRTitle, snap.PRBody, len(snap.IssueContext), snap.PullRequestNumber > 0,
	)
	return facts, snap, nil
}

func runChecksRerun(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("checks rerun", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printChecksUsage(stderr) }
	runID := fs.String("run", "", "")
	policyPath := fs.String("policy", "", "")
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
	formatValue := strings.ToLower(strings.TrimSpace(*format))
	if formatValue != "text" && formatValue != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", formatValue)
		return 2
	}
	if strings.TrimSpace(*runID) == "" {
		printf(stderr, "diffotter: --run is required\n")
		return 2
	}
	var checksPolicy *policy.PreMergeChecksPolicy
	if strings.TrimSpace(*policyPath) != "" {
		loaded, err := policy.Load(strings.TrimSpace(*policyPath))
		if err != nil {
			printf(stderr, "diffotter: load policy: %v\n", err)
			return 2
		}
		checksPolicy = loaded.PreMergeChecks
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

	run, err := pgStore.GetRun(ctx, store.ID(strings.TrimSpace(*runID)))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			printf(stderr, "diffotter: run %q not found\n", strings.TrimSpace(*runID))
			return 1
		}
		printf(stderr, "diffotter: get run: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	facts, _, err := storedFactsForRun(ctx, pgStore, run)
	if err != nil {
		printf(stderr, "diffotter: read stored facts: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	risk := prereview.EvaluateRisk(facts)
	checks := prereview.EvaluateChecks(checksPolicy, facts)
	if err := pgStore.UpdateRunPreReview(ctx, run.ID, &risk, checks); err != nil {
		printf(stderr, "diffotter: update run prereview: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	appendCLIAudit(ctx, pgStore, &store.AuditEvent{
		Action:     "checks.rerun",
		TargetType: "run",
		TargetID:   string(run.ID),
		Outcome:    store.AuditOutcomeSuccess,
		Detail:     map[string]string{"interface": "cli"},
	})
	out := checksCLIOutput{RunID: string(run.ID), MergeRisk: &risk, PreMergeChecks: checks}
	if out.PreMergeChecks == nil {
		out.PreMergeChecks = []review.PreMergeCheckResult{}
	}
	return writeChecksOutput(out, formatValue, stdout, stderr)
}

func runChecksIgnore(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("checks ignore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printChecksUsage(stderr) }
	runID := fs.String("run", "", "")
	checkID := fs.String("check", "", "")
	reason := fs.String("reason", "", "")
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
	formatValue := strings.ToLower(strings.TrimSpace(*format))
	if formatValue != "text" && formatValue != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", formatValue)
		return 2
	}
	runValue := strings.TrimSpace(*runID)
	checkValue := strings.TrimSpace(*checkID)
	reasonValue := strings.TrimSpace(*reason)
	if runValue == "" {
		printf(stderr, "diffotter: --run is required\n")
		return 2
	}
	if checkValue == "" {
		printf(stderr, "diffotter: --check is required\n")
		return 2
	}
	if reasonValue == "" {
		printf(stderr, "diffotter: --reason is required\n")
		return 2
	}
	if len(reasonValue) > review.MaxPreMergeIgnoreReasonBytes {
		printf(stderr, "diffotter: --reason exceeds %d bytes\n", review.MaxPreMergeIgnoreReasonBytes)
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
	ctx := context.Background()

	run, err := pgStore.GetRun(ctx, store.ID(runValue))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			printf(stderr, "diffotter: run %q not found\n", runValue)
			return 1
		}
		printf(stderr, "diffotter: get run: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	found := false
	for _, c := range run.PreMergeChecks {
		if c.ID == checkValue {
			found = true
			break
		}
	}
	if !found {
		printf(stderr, "diffotter: check %q not found in the stored results for run %q\n", checkValue, runValue)
		return 1
	}
	// The CLI acts as the verified operator principal; the actor is never
	// taken from the command line.
	ignore := &store.PreMergeCheckIgnore{
		RunID:   run.ID,
		CheckID: checkValue,
		Actor:   "operator",
		Reason:  reasonValue,
	}
	if _, err := pgStore.IgnorePreMergeCheck(ctx, ignore); err != nil {
		printf(stderr, "diffotter: ignore check: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	appendCLIAudit(ctx, pgStore, &store.AuditEvent{
		Action:     "checks.ignore",
		TargetType: "run",
		TargetID:   string(run.ID),
		Outcome:    store.AuditOutcomeSuccess,
		Detail:     map[string]string{"interface": "cli", "checkId": checkValue},
	})
	updated, err := pgStore.GetRun(ctx, run.ID)
	if err != nil {
		printf(stderr, "diffotter: get run: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	ignores, err := pgStore.ListPreMergeCheckIgnores(ctx, run.ID)
	if err != nil {
		printf(stderr, "diffotter: list ignores: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	checks := mergeCLIIgnores(updated.PreMergeChecks, ignores)
	out := checksCLIOutput{RunID: string(run.ID), MergeRisk: updated.MergeRisk, PreMergeChecks: checks}
	if out.PreMergeChecks == nil {
		out.PreMergeChecks = []review.PreMergeCheckResult{}
	}
	return writeChecksOutput(out, formatValue, stdout, stderr)
}

// mergeCLIIgnores merges durable ignores into stored check results for CLI
// output. Statuses are never changed.
func mergeCLIIgnores(checks []review.PreMergeCheckResult, ignores []*store.PreMergeCheckIgnore) []review.PreMergeCheckResult {
	if len(checks) == 0 {
		return nil
	}
	byCheck := map[string]*store.PreMergeCheckIgnore{}
	for _, ig := range ignores {
		byCheck[ig.CheckID] = ig
	}
	out := make([]review.PreMergeCheckResult, len(checks))
	for i, c := range checks {
		out[i] = c
		if ig, ok := byCheck[c.ID]; ok {
			out[i].Ignored = &review.PreMergeCheckIgnore{
				Reason:    ig.Reason,
				Actor:     ig.Actor,
				ActorID:   string(ig.ActorID),
				CreatedAt: ig.CreatedAt,
			}
		}
	}
	return out
}

func writeChecksOutput(out checksCLIOutput, format string, stdout, stderr io.Writer) int {
	if format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			printf(stderr, "diffotter: write json: %v\n", err)
			return 1
		}
		return 0
	}
	write(stdout, fmt.Sprintf("run: %s", out.RunID))
	if out.MergeRisk != nil {
		write(stdout, fmt.Sprintf("merge risk: Level %d (%s) score=%d",
			out.MergeRisk.Level, out.MergeRisk.LevelName, out.MergeRisk.Score))
		for _, reason := range out.MergeRisk.Reasons {
			write(stdout, fmt.Sprintf("  - %s", reason))
		}
	}
	if len(out.PreMergeChecks) == 0 {
		write(stdout, "pre-merge checks: none configured")
	} else {
		write(stdout, fmt.Sprintf("pre-merge checks: %d", len(out.PreMergeChecks)))
		for _, c := range out.PreMergeChecks {
			line := fmt.Sprintf("  - [%s] %s (mode %s): %s", c.Status, c.Title, c.Mode, c.Detail)
			if c.Ignored != nil {
				line += fmt.Sprintf(" [ignored by %s: %s]", c.Ignored.Actor, c.Ignored.Reason)
			}
			write(stdout, line)
		}
	}
	return 0
}
