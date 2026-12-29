package docsgen

// CLICommand describes one CLI command or subcommand for generated docs.
type CLICommand struct {
	Command string
	Syntax  string
	Summary string
}

// CLICatalog is the generated command surface. Tests verify every CLI command
// named in the API coverage map matches one of these top-level commands.
var CLICatalog = []CLICommand{
	{"init", "diffotter init [--output <path>] [--preset standard|strict] [--profile quiet|chill|assertive] [--fail-on <sev>] [--min-severity <sev>] [--force]", "Create a starter .diffotter.json policy."},
	{"diff", "diffotter diff [--staged|--base <ref>] [-- <path>...]", "Write a unified diff for local changes."},
	{"review", "diffotter review [--working-tree|--staged|--base <ref>|--pr <target>] [options]", "Review local changes, a PR, or (server/store) a patch via the API."},
	{"config", "diffotter config <validate|suggest|explain> [options]", "Validate, explain, or suggest the local review policy."},
	{"doctor", "diffotter doctor [--online|--offline] [--dsn <dsn>] [--config <path>] [--format text|json]", "Check Git, policy, database, provider, profile and egress configuration."},
	{"setup", "diffotter setup [options] | diffotter setup remote <get|set|verify>", "Configure/verify a local instance or call the server setup endpoints."},
	{"eval", "diffotter eval --manifest <path> [options]", "Run an offline evaluation manifest."},
	{"pilot", "diffotter pilot <pair|compare|annotate|server-compare> [options]", "Pair, compare, annotate, or server-compare pilot ledgers."},
	{"webhook", "diffotter webhook serve [options]", "Run the multi-forge webhook ingress endpoint."},
	{"worker", "diffotter worker (--store <dir>|--dsn <dsn>) [options]", "Process stored forge deliveries."},
	{"snapshots", "diffotter snapshots [--dsn <dsn>] | diffotter snapshots <show|diff|summary|since|file-reviews|notes|mark|note> <id>", "List stored snapshots or query snapshot operations over the API."},
	{"usage", "diffotter usage --dsn <dsn> [options]", "Export recorded run usage and cost."},
	{"audit", "diffotter audit <list|export> --dsn <dsn> [options]", "List or export append-only audit events."},
	{"installations", "diffotter installations [--dsn <dsn>] | diffotter installations <list|show|repositories> [id]", "Inspect GitHub App installations from Postgres or the API."},
	{"deliveries", "diffotter deliveries <retry> --dsn <dsn> | diffotter deliveries list", "Retry a dead delivery or list deliveries over the API."},
	{"principal", "diffotter principal <create|grant|list|revoke|link|unlink> [options]", "Manage named team principals and memberships."},
	{"migrate", "diffotter migrate --dsn <dsn>", "Apply embedded Postgres migrations."},
	{"retention", "diffotter retention <prune|set|show|export|delete-repo> [options]", "Prune data, set/show retention or delete repository data."},
	{"api", "diffotter api serve (--dsn|--demo|--local) [options]", "Serve the authenticated API and embedded Review Desk."},
	{"ui", "diffotter ui [--demo|--local|--dsn <dsn>] [options]", "Alias for `api serve` defaulting to local capture."},
	{"status", "diffotter status <run-id> (--dsn|--api-url) [--format text|json]", "Inspect one run's state, verdict and findings."},
	{"handoff", "diffotter handoff <export|verify> [options]", "Export or verify a supervised handoff bundle."},
	{"impact", "diffotter impact --base <ref> [--head <ref>] [options]", "Report deterministic change impact between local refs."},
	{"release-notes", "diffotter release-notes --from <tag> --to <tag> [options]", "Write deterministic release notes."},
	{"checks", "diffotter checks <rerun|ignore> [options]", "Rerun merge risk/pre-merge checks or ignore one check via DSN."},
	{"verify", "diffotter verify <suggest|run> [options]", "Inspect or run opt-in local verification scenarios."},
	{"tools", "diffotter tools parcelot fetch [options]", "Fetch/normalize an opt-in Parcelot export."},
	{"outbox", "diffotter outbox <list|drain|retry> [options]", "Operate the signed outbound webhook outbox."},
	{"mcp", "diffotter mcp <serve|install> [options]", "Run the local stdio MCP server or install a client config safely."},
	{"hook", "diffotter hook <install|uninstall|status> [--repo <path>] [--hook <pre-commit|pre-push>] [--fail-on <severity>] [--force]", "Manage managed offline Git hooks; --fail-on is valid with install."},
	{"quality", "diffotter quality report [options]", "Run the offline synthetic review-quality calibration report."},
	{"version", "diffotter version [--format text|json]", "Print binary version and supported result schema versions."},
	{"completion", "diffotter completion <bash|zsh|fish>", "Generate shell completion scripts."},
	{"help", "diffotter help [command]", "Show help."},
	// Phase 2 agent-surface commands.
	{"login", "diffotter login --server <url> [--profile <name>] [--workspace <name>] [--json] [--no-verify]", "Store and verify a server profile; token from DIFFOTTER_API_TOKEN or stdin only."},
	{"logout", "diffotter logout [--profile <name>] [--json]", "Clear the stored token for a server profile."},
	{"whoami", "diffotter whoami [--profile <name>] [--json]", "Show the authenticated identity, capability and team mode."},
	{"profile", "diffotter profile <list|show|use|remove> [options]", "Manage multi-server profiles without printing tokens."},
	{"server", "diffotter server <health|readyz|meta|sovereignty|metrics> [--json]", "Call public probes and server posture endpoints."},
	{"events", "diffotter events watch [--max <n>] [--timeout <d>] [--json]", "Stream workspace events from GET /v1/events/stream."},
	{"local", "diffotter local <refresh|review> [options]", "Refresh a local checkout or review its diff on the server."},
	{"repos", "diffotter repos <list|show|posture|pulls|pull|set|export|delete-data> [options]", "Inspect, export, configure or delete repository data."},
	{"runs", "diffotter runs <list|show|findings|export|ask|publish-intents|publish-preview|publish|recreate|rerun-checks|ignore-check|watch> [options]", "Inspect, watch, export, triage checks or publish runs."},
	{"findings", "diffotter findings <show|audits|triage> [options]", "Show, inspect audits or triage one finding."},
	{"notes", "diffotter notes update <noteId> [--body <text>] [--resolved true|false] [--json]", "Update an inline review note body or resolved state."},
	{"policy", "diffotter policy <analyzers|validate|explain|suggestions|apply-suggestions|learnings> [options]", "Inspect policy metadata, validate/explain policy, suggestions and learned rules."},
	{"workspace", "diffotter workspace <cockpit|digest|posture|usage|queue|queue-views|retention> [options]", "Workspace cockpit, analytics, triage queue, saved views and retention (including remote retention prune preview/apply)."},
	{"settings", "diffotter settings <list|get|set|unset|sync|diff|schema|studio> [options]", "Manage runtime settings registry, managed ENV sync, and Review Settings Studio overrides."},
	{"providers", "diffotter providers <list|presets|add|test|order|remove|models> [options]", "Manage AI providers, presets, fallback order, connectivity probes, and model prices."},
	{"rules", "diffotter rules <list|learn> [options]", "List custom rules or deterministically draft shadow_only rules from past reviews."},
	{"budget", "diffotter budget <show|set> [options]", "Show or configure monthly and per-PR spend budgets."},
	{"stats", "diffotter stats [--demo|--api-url <url>] [--from <date>] [--to <date>] [--project <id>] [--format text|json]", "Show completion health, spend/token usage, and rule signal stats."},
	{"stack", "diffotter stack [--base <ref>] [--format text|json]", "Detect local Git branch stacks rooted at base."},
	{"connect", "diffotter connect <list|create|revoke> [options]", "Manage scoped agent tokens; tokens default read-only and are shown once."},
}
