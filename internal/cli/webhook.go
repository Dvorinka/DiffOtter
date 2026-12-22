package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

const webhookWebhookSecretEnv = "DIFFOTTER_GITHUB_WEBHOOK_SECRET"

func printWebhookUsage(w io.Writer) {
	write(w,
		"Usage: diffotter webhook <command> [options]",
		"",
		"Commands:",
		"  serve  Run the GitHub webhook ingress endpoint",
		"",
		`Run "diffotter webhook serve --help" for command options.`,
	)
}

func printWebhookServeUsage(w io.Writer) {
	write(w,
		"Usage: diffotter webhook serve (--store <dir> | --dsn <dsn>) [--addr 127.0.0.1:8787] [--max-bytes 10485760]",
		"",
		"Run the GitHub webhook ingress on POST /v1/hooks/github. Deliveries are",
		"verified with DIFFOTTER_GITHUB_WEBHOOK_SECRET and recorded durably in the",
		"store directory or Postgres database before acknowledgement. No GitHub API calls are made.",
		"Exit codes: 0 clean shutdown, 1 listen or serve failure, 2 invalid input or configuration.",
	)
}

type webhookServeConfig struct {
	Addr        string
	StoreDir    string
	DSN         string
	AutoMigrate bool
	MaxBytes    int64
	Secret      []byte
}

func runWebhook(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printWebhookUsage(stderr)
		return 2
	}
	switch args[0] {
	case "serve":
		return runWebhookServe(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		if len(args) > 1 && args[1] == "serve" {
			printWebhookServeUsage(stdout)
			return 0
		}
		printWebhookUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown webhook command %q\n", args[0])
		printWebhookUsage(stderr)
		return 2
	}
}

func runWebhookServe(args []string, stdout, stderr io.Writer) int {
	_ = stdout
	cfg, code := parseWebhookServeConfig(args, stderr)
	if cfg == nil {
		return code
	}
	var deliveryStore github.DeliveryStore
	var readyFn func(context.Context) error
	storeLabel := cfg.StoreDir
	if cfg.DSN != "" {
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
		defer func() { _ = pgStore.Close() }()
		deliveryStore = postgresDeliveryStore{store: pgStore}
		readyFn = func(ctx context.Context) error {
			stats, err := pgStore.DBStats(ctx)
			if err != nil {
				return errors.New("database readiness check failed")
			}
			if stats.PendingMigrations > 0 {
				return errors.New("database migrations pending")
			}
			return nil
		}
		storeLabel = "postgres"
	} else {
		fileStore, err := github.NewFileStore(cfg.StoreDir)
		if err != nil {
			printf(stderr, "diffotter: %v\n", err)
			return 2
		}
		deliveryStore = fileStore
		readyFn = func(context.Context) error {
			if _, err := os.Stat(cfg.StoreDir); err != nil {
				return errors.New("store directory unavailable")
			}
			return nil
		}
	}
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		printf(stderr, "diffotter: listen %s: %v\n", cfg.Addr, err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	printf(
		stderr,
		"diffotter: GitHub webhook ingress listening on http://%s/v1/hooks/github (store %s, max body %d bytes)\n",
		ln.Addr().String(), storeLabel, cfg.MaxBytes,
	)
	handler := &github.Handler{Secret: cfg.Secret, MaxBytes: cfg.MaxBytes, Store: deliveryStore}
	return serveWebhookWithReady(ctx, ln, handler, readyFn, stderr)
}

func parseWebhookServeConfig(args []string, stderr io.Writer) (*webhookServeConfig, int) {
	fs := flag.NewFlagSet("webhook serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printWebhookServeUsage(stderr) }

	addr := fs.String("addr", "127.0.0.1:8787", "")
	storeDir := fs.String("store", "", "")
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	autoMigrate := fs.Bool("auto-migrate", false, "")
	maxBytes := fs.Int64("max-bytes", github.DefaultMaxWebhookBytes, "")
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
	addrValue := strings.TrimSpace(*addr)
	if addrValue == "" {
		write(stderr, "diffotter: --addr requires a non-empty value")
		return nil, 2
	}
	storeValue := strings.TrimSpace(*storeDir)
	dsnValue := strings.TrimSpace(*dsn)
	if storeValue == "" && dsnValue == "" && strings.TrimSpace(opCfg.DSN) != "" {
		dsnValue = strings.TrimSpace(opCfg.DSN)
	}
	if msg := validateStoreFlags(storeValue, dsnValue); msg != "" {
		write(stderr, "diffotter: "+msg)
		return nil, 2
	}
	if *maxBytes <= 0 {
		write(stderr, "diffotter: --max-bytes must be positive")
		return nil, 2
	}
	secret := opCfg.GitHubWebhookSecret
	if secret == "" {
		printf(stderr, "diffotter: %s is required (or set githubWebhookSecret via diffotter setup)\n", webhookWebhookSecretEnv)
		return nil, 2
	}
	return &webhookServeConfig{
		Addr:        addrValue,
		StoreDir:    storeValue,
		DSN:         dsnValue,
		AutoMigrate: *autoMigrate,
		MaxBytes:    *maxBytes,
		Secret:      []byte(secret),
	}, 0
}

func serveWebhook(ctx context.Context, ln net.Listener, handler http.Handler, stderr io.Writer) int {
	return serveWebhookWithReady(ctx, ln, handler, nil, stderr)
}

func serveWebhookWithReady(ctx context.Context, ln net.Listener, handler http.Handler, readyFn func(context.Context) error, stderr io.Writer) int {
	mux := http.NewServeMux()
	mux.Handle("/v1/hooks/github", handler)
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "version": Version})
	})
	mux.HandleFunc("GET /v1/readyz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if readyFn != nil {
			rctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			if err := readyFn(rctx); err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]string{"status": "not_ready", "version": Version, "reason": err.Error()})
				return
			}
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ready", "version": Version})
	})
	srv := &http.Server{
		Handler:           api.WithSecurityHeaders(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			printf(stderr, "diffotter: webhook server: %v\n", err)
			return 1
		}
		return 0
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			_ = srv.Close()
			if serveErr := <-errCh; serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				printf(stderr, "diffotter: webhook server: %v\n", serveErr)
			}
			printf(stderr, "diffotter: webhook shutdown: %v\n", err)
			return 1
		}
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			printf(stderr, "diffotter: webhook server: %v\n", err)
			return 1
		}
		write(stderr, "diffotter: webhook ingress stopped")
		return 0
	}
}
