package cli

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/mcpserver"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printMcpUsage(w io.Writer) {
	write(w,
		"Usage: diffotter mcp <subcommand>",
		"",
		"Subcommands:",
		"  serve    Run `diffotter mcp serve` (local stdio MCP server with task-shaped tools, resources and prompts)",
		"  install  `diffotter mcp install` previews and writes DiffOtter into a supported MCP client config",
		"",
		`Run "diffotter mcp <subcommand> --help" for subcommand options.`,
	)
}

func printMcpServeUsage(w io.Writer) {
	write(w,
		"Usage: diffotter mcp serve (--dsn <dsn> | --demo | --local) [options]",
		"",
		"Run the opt-in local stdio MCP (Model Context Protocol) review server.",
		"The server speaks JSON-RPC 2.0 over newline-delimited stdio and exposes",
		"bounded read-only tools over the stored review data. It makes no network",
		"calls, writes no files, and never mutates the store.",
		"",
		"Select exactly one data source:",
		"  --dsn <dsn>       Postgres data source name (or dsn in config file)",
		"  --demo            Synthetic sample data in memory (no database)",
		"  --local           Capture the current local Git checkout in memory (read-only)",
		"",
		"Local options (only with --local):",
		"  --state-file <path>        Load local human review state from a JSON file",
		"                             (default DIFFOTTER_LOCAL_STATE_FILE when set)",
		"  --state-file-quarantine    Rename a corrupt state file to <path>.bak instead of failing",
		"  --staged                   Capture staged index changes instead of the working tree",
		"  --base <ref>               Compare HEAD against a local base ref",
		"  --policy <path>            Load an explicit policy JSON file",
		"",
		"Options:",
		"  --config <path>   Operator config file (default DIFFOTTER_CONFIG or .diffotter.config.json)",
		"  --workspace <id>  Scope all tools to one workspace ID or name",
		"  --allow-write     Enable write tools (triage, notes, checks, review_patch,",
		"                    publish preview). Default off: the server is read-only",
		"                    and write tools return write_disabled. Over Streamable",
		"                    HTTP, scoped token capabilities are always enforced.",
		"  --allow-write-proposals",
		"                    Add the legacy diffotter_propose_review_action tool,",
		"                    which returns a bounded proposal payload for a human",
		"                    to apply in DiffOtter. Default off. It never mutates.",
		"",
		"stdout carries JSON-RPC responses only. Diagnostics go to stderr,",
		"redacted. SIGINT or stdin EOF exits 0.",
		"",
		"Exit codes: 0 clean exit, 1 serve failure, 2 invalid input or config.",
	)
}

func runMcp(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printMcpUsage(stderr)
		return 2
	}
	switch args[0] {
	case "serve":
		return runMcpServe(args[1:], stdout, stderr)
	case "install":
		return runMcpInstall(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printMcpUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown mcp subcommand %q\n", args[0])
		printMcpUsage(stderr)
		return 2
	}
}

func runMcpServe(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mcp serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printMcpServeUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	demo := fs.Bool("demo", false, "")
	local := fs.Bool("local", false, "")
	stateFile := fs.String("state-file", "", "")
	stateFileQuarantine := fs.Bool("state-file-quarantine", false, "")
	staged := fs.Bool("staged", false, "")
	baseRef := fs.String("base", "", "")
	policyPath := fs.String("policy", "", "")
	workspace := fs.String("workspace", "", "")
	allowWriteProposals := fs.Bool("allow-write-proposals", false, "")
	allowWrite := fs.Bool("allow-write", false, "")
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

	// Resolve DSN with the same precedence as other DB commands: explicit
	// flag, then operator config file / env.
	dsnValue := strings.TrimSpace(*dsn)
	if dsnValue == "" && !*demo && !*local {
		cfgPath := strings.TrimSpace(*configPath)
		if cfgPath == "" {
			cfgPath = configstore.DefaultPath()
		}
		opCfg, cfgErr := configstore.LoadEffective(cfgPath)
		if cfgErr != nil {
			printf(stderr, "diffotter: %v\n", cfgErr)
			return 2
		}
		dsnValue = strings.TrimSpace(opCfg.DSN)
	}

	stateFilePath := strings.TrimSpace(*stateFile)
	if stateFilePath == "" && *local {
		stateFilePath = strings.TrimSpace(os.Getenv("DIFFOTTER_LOCAL_STATE_FILE"))
	}
	if (stateFilePath != "" || *stateFileQuarantine || *staged || strings.TrimSpace(*baseRef) != "" || strings.TrimSpace(*policyPath) != "") && !*local {
		write(stderr, "diffotter: --state-file, --state-file-quarantine, --staged, --base and --policy require --local")
		return 2
	}
	if *staged && strings.TrimSpace(*baseRef) != "" {
		write(stderr, "diffotter: --staged and --base are mutually exclusive")
		return 2
	}
	if *stateFileQuarantine && stateFilePath == "" {
		write(stderr, "diffotter: --state-file-quarantine requires --state-file (or DIFFOTTER_LOCAL_STATE_FILE)")
		return 2
	}

	// Exactly one source.
	sources := 0
	if dsnValue != "" {
		sources++
	}
	if *demo {
		sources++
	}
	if *local {
		sources++
	}
	if sources != 1 {
		write(stderr, "diffotter: specify exactly one of --dsn, --demo, or --local")
		return 2
	}

	// Build the read store.
	var readStore mcpserver.Store
	var closer func()
	switch {
	case *demo:
		readStore = api.NewDemoStore()
	case *local:
		mode := snapshot.ModeWorkingTree
		if *staged {
			mode = snapshot.ModeStaged
		} else if strings.TrimSpace(*baseRef) != "" {
			mode = snapshot.ModeBase
		}
		localStore, err := api.NewLocalStore(snapshot.Options{
			Mode:    mode,
			BaseRef: strings.TrimSpace(*baseRef),
		}, strings.TrimSpace(*policyPath))
		if err != nil {
			// Redacted: never echo raw OS paths or Git internals.
			write(stderr, "diffotter: local checkout capture failed")
			return 2
		}
		if stateFilePath != "" {
			quarantined, attachErr := localStore.AttachLocalStateFileWithOptions(stateFilePath, *stateFileQuarantine)
			if attachErr != nil {
				// Redacted: never echo state paths or file contents.
				write(stderr, "diffotter: local state file could not be loaded")
				return 2
			}
			if quarantined {
				write(stderr, "diffotter: warning: corrupt local state file quarantined as .bak")
			}
		}
		readStore = localStore
	default:
		pgStore, err := postgres.Open(dsnValue)
		if err != nil {
			printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, dsnValue))
			return 2
		}
		closer = func() { _ = pgStore.Close() }
		readStore = pgStore
	}
	if closer != nil {
		defer closer()
	}

	wsScope := strings.TrimSpace(*workspace)
	if wsScope != "" && !validMcpID(wsScope) {
		write(stderr, "diffotter: --workspace has an invalid format")
		return 2
	}

	resolvedConfigPath := strings.TrimSpace(*configPath)
	if resolvedConfigPath == "" {
		resolvedConfigPath = configstore.DefaultPath()
	}
	srv, err := mcpserver.NewServer(mcpserver.Config{
		Store:               readStore,
		Workspace:           wsScope,
		AllowWriteProposals: *allowWriteProposals,
		AllowWrites:         *allowWrite,
		ActorName:           "stdio-mcp-agent",
		ConfigPath:          resolvedConfigPath,
		Version:             Version,
		Stderr:              stderr,
	})
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}

	// Serve stdin/stdout until EOF or SIGINT. stdout carries JSON-RPC only.
	// The command always reads the process stdin and writes the process
	// stdout (or the injected stdout in tests); MCP stdio is a subprocess
	// contract, so in-process tests drive mcpserver.Server.Serve directly.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err = srv.Serve(ctx, os.Stdin, stdout)
	if err != nil {
		// Redacted: never echo DSN or internals.
		printf(stderr, "diffotter: mcp serve: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	return 0
}

// validMcpID reports whether v matches the MCP server ID pattern.
func validMcpID(v string) bool {
	if v == "" || len(v) > 128 {
		return false
	}
	for _, r := range v {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_'
		if !ok {
			return false
		}
	}
	return true
}
