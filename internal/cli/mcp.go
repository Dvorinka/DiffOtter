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
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printMcpUsage(w io.Writer) {
	write(w,
		"Usage: diffotter mcp <subcommand>",
		"",
		"Subcommands:",
		"  serve    Run the opt-in local stdio MCP review server",
		"",
		`Run "diffotter mcp serve --help" for subcommand options.`,
	)
}

func printMcpServeUsage(w io.Writer) {
	write(w,
		"Usage: diffotter mcp serve (--dsn <dsn> | --demo) [options]",
		"",
		"Run the opt-in local stdio MCP (Model Context Protocol) review server.",
		"The server speaks JSON-RPC 2.0 over newline-delimited stdio and exposes",
		"bounded read-only tools over the stored review data. It makes no network",
		"calls, writes no files, and never mutates the store.",
		"",
		"Select exactly one data source:",
		"  --dsn <dsn>       Postgres data source name (or dsn in config file)",
		"  --demo            Synthetic sample data in memory (no database)",
		"",
		"Options:",
		"  --config <path>   Operator config file (default DIFFOTTER_CONFIG or .diffotter.config.json)",
		"  --workspace <id>  Scope all tools to one workspace ID or name",
		"  --allow-write-proposals",
		"                    Add the diffotter_propose_review_action tool, which",
		"                    returns a bounded proposal payload for a human to",
		"                    apply in DiffOtter. Default off: the tool is absent",
		"                    and calls are refused. It never mutates anything.",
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
	workspace := fs.String("workspace", "", "")
	allowWriteProposals := fs.Bool("allow-write-proposals", false, "")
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
	if dsnValue == "" && !*demo {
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

	// Exactly one source.
	sources := 0
	if dsnValue != "" {
		sources++
	}
	if *demo {
		sources++
	}
	if sources != 1 {
		write(stderr, "diffotter: specify exactly one of --dsn or --demo")
		return 2
	}

	// Build the read store.
	var readStore mcpserver.Store
	var closer func()
	if *demo {
		readStore = api.NewDemoStore()
	} else {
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

	srv, err := mcpserver.NewServer(mcpserver.Config{
		Store:               readStore,
		Workspace:           wsScope,
		AllowWriteProposals: *allowWriteProposals,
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
