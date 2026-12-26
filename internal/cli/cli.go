// Package cli implements the diffotter command-line interface.
package cli

import (
	"fmt"
	"io"
)

// Run executes one CLI command and returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	switch args[0] {
	case "init":
		return runInit(args[1:], stdout, stderr)
	case "diff":
		return runDiff(args[1:], stdout, stderr)
	case "review":
		return runReview(args[1:], stdout, stderr)
	case "config":
		return runConfig(args[1:], stdout, stderr)
	case "doctor":
		return runDoctor(args[1:], stdout, stderr)
	case "setup":
		return runSetup(args[1:], stdout, stderr)
	case "eval":
		return runEval(args[1:], stdout, stderr)
	case "pilot":
		return runPilot(args[1:], stdout, stderr)
	case "webhook":
		return runWebhook(args[1:], stdout, stderr)
	case "worker":
		return runWorker(args[1:], stdout, stderr)
	case "snapshots":
		return runSnapshots(args[1:], stdout, stderr)
	case "usage":
		return runUsageExport(args[1:], stdout, stderr)
	case "audit":
		return runAudit(args[1:], stdout, stderr)
	case "installations":
		return runInstallations(args[1:], stdout, stderr)
	case "deliveries":
		return runDeliveries(args[1:], stdout, stderr)
	case "principal":
		return runPrincipal(args[1:], stdout, stderr)
	case "migrate":
		return runMigrate(args[1:], stdout, stderr)
	case "retention":
		return runRetention(args[1:], stdout, stderr)
	case "api":
		return runApi(args[1:], stdout, stderr)
	case "ui":
		return runUI(args[1:], stdout, stderr)
	case "status":
		return runStatus(args[1:], stdout, stderr)
	case "handoff":
		return runHandoff(args[1:], stdout, stderr)
	case "impact":
		return runImpact(args[1:], stdout, stderr)
	case "release-notes":
		return runReleaseNotes(args[1:], stdout, stderr)
	case "checks":
		return runChecks(args[1:], stdout, stderr)
	case "verify":
		return runVerify(args[1:], stdout, stderr)
	case "tools":
		return runTools(args[1:], stdout, stderr)
	case "outbox":
		return runOutbox(args[1:], stdout, stderr)
	case "mcp":
		return runMcp(args[1:], stdout, stderr)
	case "hook":
		return runHook(args[1:], stdout, stderr)
	case "quality":
		return runQuality(args[1:], stdout, stderr)
	case "version":
		return runVersion(args[1:], stdout, stderr)
	case "completion":
		return runCompletion(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		return runHelp(args[1:], stdout, stderr)
	default:
		printf(stderr, "diffotter: unknown command %q\n", args[0])
		printUsage(stderr)
		return 2
	}
}

// write prints human-facing lines, ignoring output errors on streams where no
// recovery is possible. Machine output paths check their writes.
func write(w io.Writer, lines ...string) {
	for _, line := range lines {
		_, _ = fmt.Fprintln(w, line)
	}
}

func printf(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func printUsage(w io.Writer) {
	write(w,
		"Usage: diffotter <command> [options]",
		"",
		"Commands:",
		"  init     Create a starter .diffotter.json policy file",
		"  diff     Write a unified diff for local changes",
		"  review   Review local changes and emit a versioned result",
		"  config   Validate, explain, or suggest the local review policy",
		"  doctor   Check local Git, policy, and provider setup",
		"  setup    Verify provider, GitHub App, and database configuration end to end",
		"  eval     Run an offline evaluation manifest of pinned local cases",
		"  pilot    Pilot harness: pair eval ledgers by case",
		"  webhook  Run the GitHub webhook ingress endpoint",
		"  worker   Classify stored GitHub deliveries",
		"  snapshots List stored snapshots with latest run state",
		"  usage     Export recorded run usage and cost by repository, provider and day",
		"  audit     List or export append-only operational audit events",
		"  installations List registered GitHub App installations",
		"  deliveries Retry a dead stored delivery",
		"  principal Manage named team principals and memberships",
		"  migrate  Apply pending embedded Postgres schema migrations",
		"  retention Prune old terminal deliveries and superseded patches",
		"  api       Serve the authenticated read API (api serve --dsn|--demo|--local)",
		"  ui        Launch the embedded DiffOtter Review Desk web UI",
		"  status    Inspect a review run via --dsn or --api-url",
		"  handoff   Export or verify a supervised handoff bundle for coding agents",
		"  impact    Report change impact between two local Git refs",
		"  release-notes Write deterministic release notes between two tags",
		"  checks    Rerun merge risk and pre-merge checks, or ignore a check",
		"  verify    Run opt-in local verification scenarios with bounded evidence",
		"  tools     Opt-in tool bridges (parcelot fetch)",
		"  outbox    List, drain or retry the signed outbound webhook outbox",
		"  mcp       Run the opt-in local stdio MCP review server",
		"  hook      Install, remove, or inspect managed offline Git hooks",
		"  quality   Run the offline synthetic review-quality calibration report",
		"  version  Print the version and supported result schema versions",
		"  completion Generate shell completion script (bash, zsh, fish)",
		"",
		`Run "diffotter <command> --help" for command options.`,
	)
}

func runHelp(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}
	switch args[0] {
	case "init":
		printInitUsage(stdout)
		return 0
	case "diff":
		printDiffUsage(stdout)
		return 0
	case "review":
		printReviewUsage(stdout)
		return 0
	case "config":
		printConfigUsage(stdout)
		return 0
	case "doctor":
		printDoctorUsage(stdout)
		return 0
	case "setup":
		printSetupUsage(stdout)
		return 0
	case "eval":
		printEvalUsage(stdout)
		return 0
	case "pilot":
		printPilotUsage(stdout)
		return 0
	case "webhook":
		if len(args) > 1 && args[1] == "serve" {
			printWebhookServeUsage(stdout)
			return 0
		}
		printWebhookUsage(stdout)
		return 0
	case "worker":
		printWorkerUsage(stdout)
		return 0
	case "snapshots":
		printSnapshotsUsage(stdout)
		return 0
	case "usage":
		printUsageExportUsage(stdout)
		return 0
	case "audit":
		printAuditUsage(stdout)
		return 0
	case "installations":
		printInstallationsUsage(stdout)
		return 0
	case "deliveries":
		printDeliveriesUsage(stdout)
		return 0
	case "principal":
		printPrincipalUsage(stdout)
		return 0
	case "migrate":
		printMigrateUsage(stdout)
		return 0
	case "retention":
		printRetentionUsage(stdout)
		return 0
	case "api":
		if len(args) > 1 && args[1] == "serve" {
			printApiServeUsage(stdout)
			return 0
		}
		printApiUsage(stdout)
		return 0
	case "ui":
		printUIUsage(stdout)
		return 0
	case "status":
		printStatusUsage(stdout)
		return 0
	case "handoff":
		if len(args) > 1 && args[1] == "export" {
			printHandoffExportUsage(stdout)
			return 0
		}
		if len(args) > 1 && args[1] == "verify" {
			printHandoffVerifyUsage(stdout)
			return 0
		}
		printHandoffUsage(stdout)
		return 0
	case "impact":
		printImpactUsage(stdout)
		return 0
	case "release-notes":
		printReleaseNotesUsage(stdout)
		return 0
	case "checks":
		printChecksUsage(stdout)
		return 0
	case "verify":
		printVerifyUsage(stdout)
		return 0
	case "tools":
		if len(args) > 1 && args[1] == "parcelot" {
			printToolsParcelotUsage(stdout)
			return 0
		}
		printToolsUsage(stdout)
		return 0
	case "outbox":
		printOutboxUsage(stdout)
		return 0
	case "mcp":
		if len(args) > 1 && args[1] == "serve" {
			printMcpServeUsage(stdout)
			return 0
		}
		printMcpUsage(stdout)
		return 0
	case "hook":
		printHookUsage(stdout)
		return 0
	case "quality":
		printQualityUsage(stdout)
		return 0
	case "version":
		printVersionUsage(stdout)
		return 0
	case "completion":
		printCompletionUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown help topic %q\n", args[0])
		return 2
	}
}
