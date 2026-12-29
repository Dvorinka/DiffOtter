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
		if len(args) > 1 && (args[1] == "server" || args[1] == "store") {
			return runReviewRemote(args[1:], stdout, stderr)
		}
		return runReview(args[1:], stdout, stderr)
	case "config":
		return runConfig(args[1:], stdout, stderr)
	case "doctor":
		return runDoctor(args[1:], stdout, stderr)
	case "setup":
		if len(args) > 1 && args[1] == "remote" {
			return runSetupRemote(args[2:], stdout, stderr)
		}
		return runSetup(args[1:], stdout, stderr)
	case "eval":
		return runEval(args[1:], stdout, stderr)
	case "pilot":
		if len(args) > 1 && args[1] == "server-compare" {
			return runPilotServerCompare(args[2:], stdout, stderr)
		}
		return runPilot(args[1:], stdout, stderr)
	case "webhook":
		return runWebhook(args[1:], stdout, stderr)
	case "worker":
		return runWorker(args[1:], stdout, stderr)
	case "snapshots":
		if len(args) > 1 {
			switch args[1] {
			case "show", "diff", "summary", "since", "file-reviews", "notes", "mark", "note":
				return runSnapshotsRemote(args[1:], stdout, stderr)
			}
		}
		return runSnapshots(args[1:], stdout, stderr)
	case "usage":
		return runUsageExport(args[1:], stdout, stderr)
	case "audit":
		return runAudit(args[1:], stdout, stderr)
	case "installations":
		if len(args) > 1 {
			switch args[1] {
			case "list", "show", "repositories":
				return runInstallationsRemote(args[1:], stdout, stderr)
			}
		}
		return runInstallations(args[1:], stdout, stderr)
	case "deliveries":
		if len(args) > 1 && args[1] == "list" {
			return runDeliveriesRemote(args[1:], stdout, stderr)
		}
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
	case "login":
		return runLogin(args[1:], stdout, stderr)
	case "logout":
		return runLogout(args[1:], stdout, stderr)
	case "whoami":
		return runWhoami(args[1:], stdout, stderr)
	case "profile":
		return runProfile(args[1:], stdout, stderr)
	case "server":
		return runServer(args[1:], stdout, stderr)
	case "events":
		return runEvents(args[1:], stdout, stderr)
	case "local":
		return runLocal(args[1:], stdout, stderr)
	case "repos":
		return runRepos(args[1:], stdout, stderr)
	case "runs":
		return runRuns(args[1:], stdout, stderr)
	case "findings":
		return runFindings(args[1:], stdout, stderr)
	case "notes":
		return runNotes(args[1:], stdout, stderr)
	case "policy":
		return runPolicy(args[1:], stdout, stderr)
	case "workspace":
		return runWorkspace(args[1:], stdout, stderr)
	case "settings":
		return runSettingsV3(args[1:], stdout, stderr)
	case "providers":
		return runProviders(args[1:], stdout, stderr)
	case "rules":
		return runRules(args[1:], stdout, stderr)
	case "budget":
		return runBudget(args[1:], stdout, stderr)
	case "stats":
		return runStats(args[1:], stdout, stderr)
	case "stack":
		return runStack(args[1:], stdout, stderr)
	case "connect":
		return runConnect(args[1:], stdout, stderr)
	case "version", "--version", "-V":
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
		"  mcp       Run the local stdio MCP server or install a supported MCP client config",
		"  login     Store and verify a server profile (token from env or stdin, never an argument)",
		"  logout    Clear the stored token for a server profile",
		"  whoami    Show the authenticated identity and capability for the selected profile",
		"  profile   List, show, select or remove server profiles",
		"  server    Call server health, readyz, meta, sovereignty or metrics",
		"  events    Stream workspace events (events watch)",
		"  local     Refresh a local checkout or review its diff on the server",
		"  repos     List, inspect, export, set or delete repository data",
		"  runs      Inspect, export, ask, watch, rerun checks or publish a run",
		"  findings  Show, inspect audits or triage one finding",
		"  notes     Update an inline review note body or resolved state",
		"  policy    Analyzers, policy validation/explanation, suggestions and learnings",
		"  workspace Digest, posture, usage, queue, saved views and retention",
		"  settings  Runtime settings list/get/set/unset/sync/diff/schema and studio",
		"  providers Manage AI providers, routing order, tests, and models",
		"  rules     List custom rules or draft shadow_only rules from past reviews",
		"  budget    Show or set monthly and per-PR spend budgets",
		"  stats     Review completion health, usage, spend, and rule alerts",
		"  stack     Detect local Git branch stacks rooted at --base",
		"  connect   Manage scoped agent tokens and last-connected agents",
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
		if len(args) > 1 && args[1] == "install" {
			printMcpInstallUsage(stdout)
			return 0
		}
		printMcpUsage(stdout)
		return 0
	case "login":
		printLoginUsage(stdout)
		return 0
	case "logout":
		printLogoutUsage(stdout)
		return 0
	case "whoami":
		printWhoamiUsage(stdout)
		return 0
	case "profile":
		printProfileUsage(stdout)
		return 0
	case "server", "events", "local", "repos", "runs", "findings", "notes", "policy", "workspace", "settings", "connect":
		// Each noun handler prints its subcommand usage on missing/help arguments.
		printf(stdout, "Usage: diffotter %s <subcommand> [options]\nRun \"diffotter %s help\" or \"diffotter %s <subcommand> --help\" for options and examples.\n", args[0], args[0], args[0])
		return 0
	case "providers":
		printProvidersUsage(stdout)
		return 0
	case "rules":
		printRulesUsage(stdout)
		return 0
	case "budget":
		printBudgetUsage(stdout)
		return 0
	case "stats":
		printStatsUsage(stdout)
		return 0
	case "stack":
		printStackUsage(stdout)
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
