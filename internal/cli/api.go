// Package cli provides the `diffotter api` and `diffotter ui` commands that
// serve the read/workspace API and embedded React Review Desk.
package cli

import (
	"context"
	"errors"
	"flag"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
	"github.com/Dvorinka/DiffOtter/internal/webui"
)

func printApiUsage(w io.Writer) {
	write(w,
		"Usage: diffotter api <subcommand>",
		"",
		"Subcommands:",
		"  serve    Run the read API and Review Desk HTTP server",
		"",
		`Run "diffotter api serve --help" for subcommand options.`,
	)
}

func printApiServeUsage(w io.Writer) {
	write(w,
		"Usage: diffotter api serve (--dsn <dsn> | --demo | --local) [options]",
		"",
		"Serve the authenticated, workspace-scoped API and embedded Review Desk UI.",
		"Select exactly one data source: --dsn (Postgres), --demo (synthetic sample",
		"data covering all inbox states), or --local (capture this Git checkout).",
		"",
		"  --dsn <dsn>          Postgres data source name (or dsn in config file)",
		"  --config <path>      Operator config file (default DIFFOTTER_CONFIG or .diffotter.config.json)",
		"  --auto-migrate       Apply embedded Postgres migrations on startup (with --dsn)",
		"  --demo               Serve labeled synthetic sample data in memory",
		"  --local              Capture the current local Git checkout in memory",
		"  --staged             With --local, capture staged index changes",
		"  --base <ref>         With --local, compare HEAD against local base ref",
		"  --policy <path>      With --local, load an explicit policy JSON file",
		"  --listen <addr>      HTTP listen address (default 127.0.0.1:8080)",
		"  --cors-origin <url>  Optional allowed CORS origin for local dev",
		"  --log-format <fmt>   Request log format: text, json, or off (default text)",
		"",
		"Set DIFFOTTER_API_TOKEN to require bearer auth on all non-health API routes.",
		"Exit codes: 0 server stopped, 1 serve failure, 2 invalid input or config.",
	)
}

func printUIUsage(w io.Writer) {
	write(w,
		"Usage: diffotter ui [--demo | --local | --dsn <dsn>] [options]",
		"",
		"Launch the DiffOtter Review Desk web UI. Defaults to --local when no source",
		"flag is supplied. Accepts the same flags as `diffotter api serve`.",
	)
}

func runApi(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printApiUsage(stderr)
		return 2
	}
	switch args[0] {
	case "serve":
		return runApiServe(args[1:], false, stdout, stderr)
	case "help", "-h", "--help":
		printApiUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown api subcommand %q\n", args[0])
		printApiUsage(stderr)
		return 2
	}
}

func runUI(args []string, stdout, stderr io.Writer) int {
	for _, arg := range args {
		if arg == "-h" || arg == "--help" || arg == "help" {
			printUIUsage(stdout)
			return 0
		}
	}
	return runApiServe(args, true, stdout, stderr)
}

type apiServeConfig struct {
	DSN            string
	ConfigPath     string
	OperatorConfig configstore.Config
	AutoMigrate    bool
	Demo           bool
	Local          bool
	Staged         bool
	BaseRef        string
	PolicyPath     string
	Listen         string
	CORSOrigin     string
	LogFormat      string
}

func parseApiServeConfig(args []string, defaultLocal bool, stderr io.Writer) (*apiServeConfig, int) {
	fs := flag.NewFlagSet("api serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	autoMigrate := fs.Bool("auto-migrate", false, "")
	demo := fs.Bool("demo", false, "")
	local := fs.Bool("local", false, "")
	staged := fs.Bool("staged", false, "")
	baseRef := fs.String("base", "", "")
	policyPath := fs.String("policy", "", "")
	listen := fs.String("listen", "127.0.0.1:8080", "")
	corsOrigin := fs.String("cors-origin", "", "")
	logFormat := fs.String("log-format", "text", "")
	fs.Usage = func() {
		if defaultLocal {
			printUIUsage(stderr)
		} else {
			printApiServeUsage(stderr)
		}
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, 0
		}
		return nil, 2
	}
	if fs.NArg() != 0 {
		printf(stderr, "diffotter: unexpected argument %q\n", fs.Arg(0))
		return nil, 2
	}
	cfgPath := strings.TrimSpace(*configPath)
	if cfgPath == "" {
		cfgPath = configstore.DefaultPath()
	}
	opCfg, cfgErr := configstore.LoadEffective(cfgPath)
	if cfgErr != nil {
		printf(stderr, "diffotter: %v\n", cfgErr)
		return nil, 2
	}
	dsnValue := strings.TrimSpace(*dsn)
	if !defaultLocal && dsnValue == "" && !*demo && !*local && strings.TrimSpace(opCfg.DSN) != "" {
		dsnValue = strings.TrimSpace(opCfg.DSN)
	}
	if defaultLocal && dsnValue == "" && !*demo && !*local {
		*local = true
	}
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
		return nil, 2
	}
	if *staged && strings.TrimSpace(*baseRef) != "" {
		write(stderr, "diffotter: --staged and --base are mutually exclusive")
		return nil, 2
	}
	listenAddr := strings.TrimSpace(*listen)
	if listenAddr == "" {
		listenAddr = "127.0.0.1:8080"
	}
	logFmt := strings.ToLower(strings.TrimSpace(*logFormat))
	switch logFmt {
	case "text", "json", "off":
	default:
		printf(stderr, "diffotter: unsupported --log-format %q (want text, json, or off)\n", *logFormat)
		return nil, 2
	}
	return &apiServeConfig{
		DSN:            dsnValue,
		ConfigPath:     cfgPath,
		OperatorConfig: opCfg,
		AutoMigrate:    *autoMigrate,
		Demo:           *demo,
		Local:          *local,
		Staged:         *staged,
		BaseRef:        strings.TrimSpace(*baseRef),
		PolicyPath:     strings.TrimSpace(*policyPath),
		Listen:         listenAddr,
		CORSOrigin:     strings.TrimSpace(*corsOrigin),
		LogFormat:      logFmt,
	}, 0
}

func runApiServe(args []string, defaultLocal bool, stdout, stderr io.Writer) int {
	cfg, code := parseApiServeConfig(args, defaultLocal, stderr)
	if cfg == nil {
		return code
	}

	var (
		store  api.ReadStore
		meta   api.ServerMeta
		closer func()
	)
	switch {
	case cfg.Demo:
		store = api.NewDemoStore()
		meta = api.ServerMeta{
			Mode:       "demo",
			SampleData: true,
			ShadowOnly: true,
			Version:    Version,
			Workspace:  "shadow",
		}
	case cfg.Local:
		mode := snapshot.ModeWorkingTree
		if cfg.Staged {
			mode = snapshot.ModeStaged
		} else if cfg.BaseRef != "" {
			mode = snapshot.ModeBase
		}
		localStore, err := api.NewLocalStore(snapshot.Options{
			Mode:    mode,
			BaseRef: cfg.BaseRef,
		}, cfg.PolicyPath)
		if err != nil {
			printf(stderr, "diffotter: capture local repository: %v\n", err)
			return 2
		}
		store = localStore
		repoName := ""
		if repos, rerr := localStore.ListRepositories(context.Background(), "local"); rerr == nil && len(repos) > 0 {
			repoName = repos[0].FullName
		}
		meta = api.ServerMeta{
			Mode:         "local",
			SampleData:   false,
			ShadowOnly:   true,
			Version:      Version,
			Workspace:    "local",
			LocalMode:    string(mode),
			LocalBaseRef: cfg.BaseRef,
			RepoName:     repoName,
		}
	default:
		if cfg.AutoMigrate {
			if _, migErr := postgres.Migrate(context.Background(), cfg.DSN); migErr != nil {
				printf(stderr, "diffotter: auto-migrate: %s\n", redactedDSNError(migErr, cfg.DSN))
				return 2
			}
		}
		pgStore, err := postgres.Open(cfg.DSN)
		if err != nil {
			printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, cfg.DSN))
			return 2
		}
		closer = func() { _ = pgStore.Close() }
		store = pgStore
		autoPublish := cfg.OperatorConfig.AutoPublishMode
		if autoPublish == "" {
			autoPublish = "off"
		}
		meta = api.ServerMeta{
			Mode:            "postgres",
			SampleData:      false,
			ShadowOnly:      true,
			Version:         Version,
			Workspace:       "shadow",
			AutoPublishMode: autoPublish,
			FallbackModels:  cfg.OperatorConfig.FallbackModels,
		}
	}
	if closer != nil {
		defer closer()
	}

	publishEnabled := cfg.OperatorConfig.PublishEnabled
	var ghClient *github.Client
	if publishEnabled {
		var ghErr error
		ghClient, ghErr = githubClientFromConfig(cfg.OperatorConfig, github.DefaultMaxWebhookBytes)
		if ghErr != nil {
			printf(stderr, "diffotter: invalid GitHub publisher config: %v\n", ghErr)
			return 2
		}
	}
	server := api.New(
		store,
		api.WithMeta(meta),
		api.WithAPIToken(cfg.OperatorConfig.APIToken),
		api.WithPublisher(ghClient, publishEnabled),
		api.WithConfigPath(cfg.ConfigPath),
	)
	mux := http.NewServeMux()
	server.Mux(mux)
	if uiHandler, err := webui.Handler(); err == nil {
		mux.Handle("/", uiHandler)
	}

	handler := withCORS(
		api.WithSecurityHeaders(
			server.WithMetrics(
				api.WithRequestLogger(api.WithGzip(mux), cfg.LogFormat, stderr),
			),
		),
		cfg.CORSOrigin,
	)
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errCh := make(chan error, 1)
	printf(stdout, "diffotter: %s API and Review Desk listening on http://%s\n", meta.Mode, cfg.Listen)
	go func() { errCh <- srv.ListenAndServe() }()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			printf(stderr, "diffotter: read API server: %v\n", err)
			return 1
		}
		return 0
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			_ = srv.Close()
			printf(stderr, "diffotter: read API shutdown: %v\n", err)
			return 1
		}
		return 0
	}
}

func withCORS(next http.Handler, origin string) http.Handler {
	if origin == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
