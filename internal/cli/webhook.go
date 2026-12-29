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
	"github.com/Dvorinka/DiffOtter/internal/azuredevops"
	"github.com/Dvorinka/DiffOtter/internal/bitbucket"
	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/forgejo"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/gitlab"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

const webhookWebhookSecretEnv = "DIFFOTTER_GITHUB_WEBHOOK_SECRET"

func printWebhookUsage(w io.Writer) {
	write(w,
		"Usage: diffotter webhook <command> [options]",
		"",
		"Commands:",
		"  serve  Run the GitHub, GitLab, Forgejo, Bitbucket Cloud and Azure DevOps webhook ingress endpoints",
		"",
		`Run "diffotter webhook serve --help" for command options.`,
	)
}

func printWebhookServeUsage(w io.Writer) {
	write(w,
		"Usage: diffotter webhook serve (--store <dir> | --dsn <dsn>) [--addr 127.0.0.1:8787] [--max-bytes 10485760]",
		"",
		"Run the webhook ingress on POST /v1/hooks/github, /v1/hooks/gitlab, /v1/hooks/forgejo, /v1/hooks/bitbucket and /v1/hooks/azuredevops.",
		"GitHub deliveries are verified with DIFFOTTER_GITHUB_WEBHOOK_SECRET (HMAC-SHA256);",
		"GitLab deliveries are verified with DIFFOTTER_GITLAB_WEBHOOK_SECRET (X-Gitlab-Token);",
		"Forgejo deliveries are verified with DIFFOTTER_FORGEJO_WEBHOOK_SECRET (HMAC-SHA256);",
		"Bitbucket Cloud deliveries are verified with DIFFOTTER_BITBUCKET_WEBHOOK_SECRET (HMAC-SHA256, X-Hub-Signature);",
		"Azure DevOps deliveries are verified with DIFFOTTER_AZUREDEVOPS_WEBHOOK_SECRET (Basic auth and/or HMAC-SHA256).",
		"Deliveries are recorded durably in the store directory or Postgres database before",
		"acknowledgement. No forge API calls are made.",
		"Exit codes: 0 clean shutdown, 1 listen or serve failure, 2 invalid input or configuration.",
	)
}

type webhookServeConfig struct {
	Addr              string
	StoreDir          string
	DSN               string
	AutoMigrate       bool
	MaxBytes          int64
	Secret            []byte
	GitLabSecret      []byte
	ForgejoSecret     []byte
	BitbucketSecret   []byte
	AzureDevOpsSecret []byte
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
	var gitlabDeliveryStore gitlab.DeliveryStore
	var forgejoDeliveryStore forgejo.DeliveryStore
	var bitbucketDeliveryStore bitbucket.DeliveryStore
	var azureDevOpsDeliveryStore azuredevops.DeliveryStore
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
		deliveryStore = postgresDeliveryStore{store: pgStore, forge: store.ForgeGitHub}
		gitlabDeliveryStore = postgresDeliveryStore{store: pgStore, forge: store.ForgeGitLab}
		forgejoDeliveryStore = postgresDeliveryStore{store: pgStore, forge: store.ForgeForgejo}
		bitbucketDeliveryStore = postgresDeliveryStore{store: pgStore, forge: store.ForgeBitbucket}
		azureDevOpsDeliveryStore = postgresDeliveryStore{store: pgStore, forge: store.ForgeAzureDevOps}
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
		gitlabDeliveryStore = fileStore
		forgejoDeliveryStore = fileStore
		bitbucketDeliveryStore = fileStore
		azureDevOpsDeliveryStore = fileStore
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
		"diffotter: webhook ingress listening on http://%s/v1/hooks/github, /v1/hooks/gitlab, /v1/hooks/forgejo, /v1/hooks/bitbucket and /v1/hooks/azuredevops (store %s, max body %d bytes)\n",
		ln.Addr().String(), storeLabel, cfg.MaxBytes,
	)
	handler := &github.Handler{Secret: cfg.Secret, MaxBytes: cfg.MaxBytes, Store: deliveryStore}
	gitlabHandler := &gitlab.Handler{Secret: cfg.GitLabSecret, MaxBytes: cfg.MaxBytes, Store: gitlabDeliveryStore}
	forgejoHandler := &forgejo.Handler{Secret: cfg.ForgejoSecret, MaxBytes: cfg.MaxBytes, Store: forgejoDeliveryStore}
	bitbucketHandler := &bitbucket.Handler{Secret: cfg.BitbucketSecret, MaxBytes: cfg.MaxBytes, Store: bitbucketDeliveryStore}
	azureDevOpsHandler := &azuredevops.Handler{Secret: cfg.AzureDevOpsSecret, MaxBytes: cfg.MaxBytes, Store: azureDevOpsDeliveryStore}
	return serveWebhookWithReady(ctx, ln, handler, gitlabHandler, forgejoHandler, bitbucketHandler, azureDevOpsHandler, readyFn, stderr)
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
	gitlabSecret := opCfg.GitLabWebhookSecret
	forgejoSecret := opCfg.ForgejoWebhookSecret
	bitbucketSecret := opCfg.BitbucketWebhookSecret
	azureDevOpsSecret := opCfg.AzureDevOpsWebhookSecret
	if secret == "" && gitlabSecret == "" && forgejoSecret == "" && bitbucketSecret == "" && azureDevOpsSecret == "" {
		printf(stderr, "diffotter: %s, DIFFOTTER_GITLAB_WEBHOOK_SECRET, DIFFOTTER_FORGEJO_WEBHOOK_SECRET, DIFFOTTER_BITBUCKET_WEBHOOK_SECRET or DIFFOTTER_AZUREDEVOPS_WEBHOOK_SECRET is required (or configure via diffotter setup)\n", webhookWebhookSecretEnv)
		return nil, 2
	}
	return &webhookServeConfig{
		Addr:              addrValue,
		StoreDir:          storeValue,
		DSN:               dsnValue,
		AutoMigrate:       *autoMigrate,
		MaxBytes:          *maxBytes,
		Secret:            []byte(secret),
		GitLabSecret:      []byte(gitlabSecret),
		ForgejoSecret:     []byte(forgejoSecret),
		BitbucketSecret:   []byte(bitbucketSecret),
		AzureDevOpsSecret: []byte(azureDevOpsSecret),
	}, 0
}

func serveWebhook(ctx context.Context, ln net.Listener, handler http.Handler, stderr io.Writer) int {
	return serveWebhookWithReady(ctx, ln, handler, nil, nil, nil, nil, nil, stderr)
}

func serveWebhookWithReady(ctx context.Context, ln net.Listener, handler http.Handler, gitlabHandler http.Handler, forgejoHandler http.Handler, bitbucketHandler http.Handler, azureDevOpsHandler http.Handler, readyFn func(context.Context) error, stderr io.Writer) int {
	mux := http.NewServeMux()
	if handler != nil {
		mux.Handle("/v1/hooks/github", handler)
	}
	if gitlabHandler != nil {
		mux.Handle("/v1/hooks/gitlab", gitlabHandler)
	}
	if forgejoHandler != nil {
		mux.Handle("/v1/hooks/forgejo", forgejoHandler)
	}
	if bitbucketHandler != nil {
		mux.Handle("/v1/hooks/bitbucket", bitbucketHandler)
	}
	if azureDevOpsHandler != nil {
		mux.Handle("/v1/hooks/azuredevops", azureDevOpsHandler)
	}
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
		Handler:           withWebhookLogger(api.WithSecurityHeaders(mux), stderr),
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

type webhookStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *webhookStatusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func withWebhookLogger(next http.Handler, out io.Writer) http.Handler {
	if out == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/v1/hooks/") {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		sw := &webhookStatusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		deliveryID := strings.TrimSpace(r.Header.Get("X-GitHub-Delivery"))
		if deliveryID == "" {
			deliveryID = strings.TrimSpace(r.Header.Get("X-Gitlab-Event-UUID"))
		}
		if deliveryID == "" {
			deliveryID = strings.TrimSpace(r.Header.Get("X-Gitea-Delivery"))
		}
		if deliveryID == "" {
			deliveryID = strings.TrimSpace(r.Header.Get("X-Request-UUID"))
		}
		event := strings.TrimSpace(r.Header.Get("X-GitHub-Event"))
		if event == "" {
			event = strings.TrimSpace(r.Header.Get("X-Gitlab-Event"))
		}
		if event == "" {
			event = strings.TrimSpace(r.Header.Get("X-Gitea-Event"))
		}
		if event == "" {
			event = strings.TrimSpace(r.Header.Get("X-Event-Key"))
		}
		if len(deliveryID) > 64 {
			deliveryID = deliveryID[:64]
		}
		if len(event) > 64 {
			event = event[:64]
		}
		if deliveryID == "" {
			deliveryID = "-"
		}
		if event == "" {
			event = "-"
		}
		dup := sw.status == http.StatusOK
		printf(out, "webhook path=%s event=%s delivery=%s status=%d duplicate=%t duration_ms=%d\n",
			r.URL.Path, sanitizeLogToken(event), sanitizeLogToken(deliveryID), sw.status, dup, time.Since(start).Milliseconds())
	})
}

func sanitizeLogToken(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == ':' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}
