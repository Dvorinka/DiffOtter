package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/mira"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

// Postgres worker claim bounds: one pass claims at most workerClaimBatch
// deliveries; a crashed claim becomes reclaimable after
// workerClaimStaleAfter, and processing gives up (dead) after
// workerMaxAttempts claims.
const (
	workerClaimBatch      = 100
	workerMaxAttempts     = 3
	workerClaimStaleAfter = 5 * time.Minute
)

func printWorkerUsage(w io.Writer) {
	write(w,
		"Usage: diffotter worker (--store <dir> | --dsn <dsn>) [--watch] [--poll-interval 3s] [--auto-migrate]",
		"",
		"Read stored GitHub deliveries from --store or Postgres (--dsn) and classify each into a",
		"review, ignore, or cancel action. With --dsn, review deliveries persist an",
		"incomplete snapshot and pending run (superseding stale heads for the same",
		"pull request), cancel deliveries cancel pending runs, and installation",
		"deliveries reconcile their repositories and access state. Review and",
		"installation deliveries are deferred (and still recorded) when the",
		"repository is outside the installation, inactive, or a required permission",
		"is not recorded; they create no snapshot or run. --policy applies an",
		"operator policy file to worker runs and records its source and revision;",
		"without it the built-in rules are used. When GitHub API credentials are",
		"configured (DIFFOTTER_GITHUB_APP_ID with DIFFOTTER_GITHUB_APP_PRIVATE_KEY",
		"or _FILE, or DIFFOTTER_GITHUB_TOKEN), the current pull request state is",
		"rechecked and its bounded patch fetched read-only. --model (or",
		"DIFFOTTER_PROVIDER_MODEL) additionally runs the configured provider",
		"--mira runs the local Mira review adapter instead (mutually exclusive with --model).",
		"(--provider-url or DIFFOTTER_PROVIDER_URL, key from",
		"DIFFOTTER_PROVIDER_API_KEY) on fetched patches. Optional --allow-private-http,",
		"--fallback-model, and --fallback-provider-url configure private-LAN HTTP and",
		"fallback chains. Auto-publishing is off by default (shadow mode) and requires",
		"both --publish-enabled (DIFFOTTER_PUBLISH_ENABLED=true), repo opt-in, and",
		"--auto-publish-mode (advisory_check, review_comment, or both). Prints one line",
		"per delivery and a summary. Exit codes: 0 all deliveries",
		"processed, 1 a delivery failed to plan, 2 invalid input or configuration.",
	)
}

type workerConfig struct {
	StoreDir            string
	DSN                 string
	ConfigPath          string
	OperatorConfig      configstore.Config
	AutoMigrate         bool
	Watch               bool
	PollInterval        time.Duration
	PolicyPath          string
	MaxPatchBytes       int64
	Model               string
	Mira                bool
	MiraCommand         string
	MiraTimeout         time.Duration
	ProviderURL         string
	ProviderTimeout     time.Duration
	AllowPrivateHTTP    bool
	FallbackModels      []string
	FallbackProviderURL string
	PublishEnabled      bool
	AutoPublishMode     string
}

func runWorker(args []string, stdout, stderr io.Writer) int {
	cfg, code := parseWorkerConfig(args, stderr)
	if cfg == nil {
		return code
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if cfg.DSN != "" {
		if cfg.AutoMigrate {
			if _, migErr := postgres.Migrate(ctx, cfg.DSN); migErr != nil {
				printf(stderr, "diffotter: auto-migrate: %s\n", redactedDSNError(migErr, cfg.DSN))
				return 2
			}
		}
		pgStore, openErr := postgres.Open(cfg.DSN)
		if openErr != nil {
			printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(openErr, cfg.DSN))
			return 2
		}
		defer func() { _ = pgStore.Close() }()
		ghClient, clientErr := githubClientFromConfig(cfg.OperatorConfig, cfg.MaxPatchBytes)
		if clientErr != nil {
			printf(stderr, "diffotter: %v\n", clientErr)
			return 2
		}
		provider, providerErr := workerProvider(cfg, stderr)
		if providerErr != nil {
			return 2
		}
		workerPolicy := (*policy.Policy)(nil)
		policySource := "built-in"
		if cfg.PolicyPath != "" {
			loaded, loadErr := policy.Load(cfg.PolicyPath)
			if loadErr != nil {
				printf(stderr, "diffotter: policy %s: %v\n", cfg.PolicyPath, loadErr)
				return 2
			}
			workerPolicy = loaded
			policySource = cfg.PolicyPath
		}
		worker := &postgresWorker{
			store:                  pgStore,
			github:                 ghClient,
			provider:               provider,
			policy:                 workerPolicy,
			policySource:           policySource,
			publishGloballyEnabled: cfg.PublishEnabled,
			autoPublishMode:        cfg.AutoPublishMode,
		}
		if !cfg.Watch {
			count, failed, err := runWorkerPass(ctx, worker, pgStore, stdout, stderr)
			if err != nil {
				printf(stderr, "diffotter: list deliveries: %v\n", err)
				return 1
			}
			_ = count
			if failed > 0 {
				return 1
			}
			return 0
		}
		printf(stderr, "diffotter: worker watching Postgres deliveries (poll interval %s)\n", cfg.PollInterval)
		for {
			count, _, err := runWorkerPass(ctx, worker, pgStore, stdout, stderr)
			if err != nil {
				printf(stderr, "diffotter: worker pass: %v\n", err)
			}
			if count > 0 && err == nil {
				// Drain queued work immediately without sleeping.
				if ctx.Err() != nil {
					write(stderr, "diffotter: worker stopped")
					return 0
				}
				continue
			}
			select {
			case <-ctx.Done():
				write(stderr, "diffotter: worker stopped")
				return 0
			case <-time.After(cfg.PollInterval):
			}
		}
	}
	fileStore, openErr := github.NewFileStore(cfg.StoreDir)
	if openErr != nil {
		printf(stderr, "diffotter: %v\n", openErr)
		return 2
	}
	deliveries, err := fileStore.List(ctx)
	if err != nil {
		printf(stderr, "diffotter: list deliveries: %v\n", err)
		return 1
	}
	failed := processDeliveries(ctx, nil, deliveries, nil, stdout, stderr)
	if failed > 0 {
		return 1
	}
	return 0
}

func runWorkerPass(ctx context.Context, worker *postgresWorker, pgStore *postgres.Store, stdout, stderr io.Writer) (int, int, error) {
	claimed, err := pgStore.ClaimDeliveries(ctx, workerClaimBatch, workerClaimStaleAfter)
	if err != nil {
		return 0, 0, err
	}
	if len(claimed) == 0 {
		if worker == nil {
			write(stdout, "diffotter: processed 0 deliveries: 0 review, 0 ignore, 0 cancel, 0 reconcile, 0 deferred")
		}
		return 0, 0, nil
	}
	claimedIDs := make([]store.ID, 0, len(claimed))
	deliveries := make([]*github.Delivery, 0, len(claimed))
	for _, d := range claimed {
		claimedIDs = append(claimedIDs, d.ID)
		deliveries = append(deliveries, &github.Delivery{Event: d.Event, DeliveryID: d.DeliveryID, Body: d.Body})
	}
	failed := processDeliveries(ctx, worker, deliveries, claimedIDs, stdout, stderr)
	return len(deliveries), failed, nil
}

func processDeliveries(ctx context.Context, worker *postgresWorker, deliveries []*github.Delivery, claimedIDs []store.ID, stdout, stderr io.Writer) int {
	review, ignore, cancel, reconcile, deferred, failed := 0, 0, 0, 0, 0, 0
	markFailed := func(i int, cause error) {
		if worker == nil {
			return
		}
		if markErr := worker.store.MarkDeliveryFailed(ctx, claimedIDs[i], cause.Error(), workerMaxAttempts); markErr != nil {
			printf(stderr, "diffotter: delivery %s: record failure: %v\n", deliveries[i].DeliveryID, markErr)
		}
	}
	for i, d := range deliveries {
		plan, err := github.PlanDelivery(d)
		if err != nil {
			printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, err)
			markFailed(i, err)
			failed++
			continue
		}
		line := formatPlan(d, plan)
		deferredOutcome := false
		if worker != nil {
			switch plan.Action {
			case github.ActionReview:
				outcome, applyErr := worker.applyReview(ctx, d, plan)
				if applyErr != nil {
					printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, applyErr)
					markFailed(i, applyErr)
					failed++
					continue
				}
				if outcome.deferred {
					deferredOutcome = true
					line += outcome.suffix
					break
				}
				if outcome.snapshotID != "" {
					line += fmt.Sprintf(" snapshot=%s run=%s", outcome.snapshotID, outcome.runID)
				}
				line += outcome.suffix
			case github.ActionCommand:
				outcome, applyErr := worker.applyCommand(ctx, d, plan)
				if applyErr != nil {
					printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, applyErr)
					markFailed(i, applyErr)
					failed++
					continue
				}
				if outcome.deferred {
					deferredOutcome = true
					line += outcome.suffix
					break
				}
				if outcome.snapshotID != "" {
					line += fmt.Sprintf(" snapshot=%s run=%s", outcome.snapshotID, outcome.runID)
				}
				line += outcome.suffix
			case github.ActionReconcile:
				switch {
				case plan.InstallationRepositories != nil:
					n, applyErr := worker.applyInstallationRepositories(ctx, d.DeliveryID, plan)
					if applyErr != nil {
						printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, applyErr)
						markFailed(i, applyErr)
						failed++
						continue
					}
					line += fmt.Sprintf(" repositories=%d", n)
				case plan.Repository != nil:
					if applyErr := worker.applyRepositoryRename(ctx, d.DeliveryID, plan); applyErr != nil {
						printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, applyErr)
						markFailed(i, applyErr)
						failed++
						continue
					}
					line += fmt.Sprintf(" repository=%s", plan.Repository.Repository.FullName)
				default:
					n, applyErr := worker.applyInstallation(ctx, d.DeliveryID, plan)
					if applyErr != nil {
						printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, applyErr)
						markFailed(i, applyErr)
						failed++
						continue
					}
					line += fmt.Sprintf(" repositories=%d", n)
				}
			case github.ActionCancel:
				var (
					n        int
					applyErr error
				)
				if plan.Repository != nil {
					n, applyErr = worker.applyRepositoryDelete(ctx, d.DeliveryID, plan)
				} else {
					n, applyErr = worker.applyCancel(ctx, d.DeliveryID, plan)
				}
				if applyErr != nil {
					printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, applyErr)
					markFailed(i, applyErr)
					failed++
					continue
				}
				line += fmt.Sprintf(" canceled=%d", n)
			case github.ActionIgnore:
				if plan.PullRequest != nil && (plan.PullRequest.Action == "closed" || plan.PullRequest.Action == "converted_to_draft") {
					n, cancelErr := worker.cancelPendingPRRuns(ctx, plan.PullRequest)
					if cancelErr != nil {
						printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, cancelErr)
						markFailed(i, cancelErr)
						failed++
						continue
					}
					if n > 0 {
						line += fmt.Sprintf(" canceled_pr_runs=%d", n)
					}
				}
			}
		}
		if worker != nil {
			if markErr := worker.store.MarkDeliveryDone(ctx, claimedIDs[i]); markErr != nil {
				printf(stderr, "diffotter: delivery %s: record done: %v\n", d.DeliveryID, markErr)
				failed++
				continue
			}
		}
		write(stdout, line)
		switch plan.Action {
		case github.ActionReview, github.ActionCommand:
			if deferredOutcome {
				deferred++
			} else {
				review++
			}
		case github.ActionReconcile:
			if worker != nil {
				reconcile++
			} else {
				ignore++
			}
		case github.ActionCancel:
			cancel++
		default:
			ignore++
		}
	}
	write(stdout, fmt.Sprintf("diffotter: processed %d deliveries: %d review, %d ignore, %d cancel, %d reconcile, %d deferred", len(deliveries), review, ignore, cancel, reconcile, deferred))
	return failed
}

func workerProvider(cfg *workerConfig, stderr io.Writer) (engine.Provider, error) {
	if cfg.Model == "" && !cfg.Mira {
		return nil, nil
	}
	if cfg.Model != "" && cfg.Mira {
		write(stderr, "diffotter: --mira and --model are mutually exclusive")
		return nil, errors.New("mira and model are mutually exclusive")
	}
	if cfg.Mira {
		timeout := cfg.MiraTimeout
		if timeout <= 0 {
			timeout = mira.DefaultTimeout
		}
		return mira.New(mira.Config{
			Command: cfg.MiraCommand,
			Timeout: timeout,
		}), nil
	}
	endpoint := strings.TrimSpace(cfg.ProviderURL)
	if endpoint == "" {
		endpoint = strings.TrimSpace(cfg.OperatorConfig.ProviderURL)
	}
	if endpoint == "" {
		write(stderr, "diffotter: provider endpoint is required: set --provider-url or DIFFOTTER_PROVIDER_URL")
		return nil, errors.New("provider endpoint is required")
	}
	apiKey := strings.TrimSpace(cfg.OperatorConfig.ProviderAPIKey)
	fbURL := strings.TrimSpace(cfg.FallbackProviderURL)
	if fbURL == "" {
		fbURL = strings.TrimSpace(cfg.OperatorConfig.FallbackURL)
	}
	fbKey := strings.TrimSpace(cfg.OperatorConfig.FallbackAPIKey)
	client, err := buildOpenAIProvider(endpoint, cfg.Model, apiKey, cfg.ProviderTimeout, cfg.AllowPrivateHTTP, cfg.FallbackModels, fbURL, fbKey)
	if err != nil {
		printf(stderr, "diffotter: invalid provider config: %v\n", err)
		return nil, err
	}
	auth := "no API key attached"
	if apiKey != "" {
		auth = "API key from DIFFOTTER_PROVIDER_API_KEY attached"
	}
	fbNote := ""
	if len(cfg.FallbackModels) > 0 {
		fbNote = fmt.Sprintf(", %d fallback model(s)", len(cfg.FallbackModels))
	}
	printf(stderr, "diffotter: provider requests: POST %s model %s%s (%s); sends snapshot identifiers and patches\n", endpoint, cfg.Model, fbNote, auth)
	return client, nil
}

func formatPlan(d *github.Delivery, p *github.Plan) string {
	return fmt.Sprintf("delivery %s event=%s action=%s reason=%s", d.DeliveryID, d.Event, p.Action, p.Reason)
}

func parseWorkerConfig(args []string, stderr io.Writer) (*workerConfig, int) {
	fs := flag.NewFlagSet("worker", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printWorkerUsage(stderr) }
	storeDir := fs.String("store", "", "")
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	autoMigrate := fs.Bool("auto-migrate", false, "")
	watch := fs.Bool("watch", false, "")
	pollInterval := fs.Duration("poll-interval", 3*time.Second, "")
	policyPath := fs.String("policy", "", "")
	maxPatchBytes := fs.Int64("max-patch-bytes", github.DefaultMaxWebhookBytes, "")
	model := fs.String("model", "", "")
	mira := fs.Bool("mira", false, "")
	miraCommand := fs.String("mira-command", "", "")
	miraTimeout := fs.Duration("mira-timeout", 0, "")
	providerURL := fs.String("provider-url", "", "")
	providerTimeout := fs.Duration("provider-timeout", defaultProviderTimeout, "")
	allowPrivateHTTP := fs.Bool("allow-private-http", false, "")
	fallbackModel := fs.String("fallback-model", "", "")
	fallbackURL := fs.String("fallback-provider-url", "", "")
	publishEnabled := fs.Bool("publish-enabled", false, "")
	autoPublishMode := fs.String("auto-publish-mode", "", "")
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
	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
	cfgPath := strings.TrimSpace(*configPath)
	if cfgPath == "" {
		cfgPath = configstore.DefaultPath()
	}
	opCfg, cfgErr := configstore.LoadEffective(cfgPath)
	if cfgErr != nil {
		printf(stderr, "diffotter: %v\n", cfgErr)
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
	if *maxPatchBytes <= 0 {
		write(stderr, "diffotter: --max-patch-bytes must be positive")
		return nil, 2
	}
	if *providerTimeout <= 0 {
		write(stderr, "diffotter: --provider-timeout must be positive")
		return nil, 2
	}
	modelValue := strings.TrimSpace(*model)
	if !setFlags["model"] && dsnValue != "" && !*mira {
		modelValue = opCfg.ProviderModel
	}
	if modelValue != "" && dsnValue == "" {
		write(stderr, "diffotter: --model requires --dsn")
		return nil, 2
	}
	if *mira && dsnValue == "" {
		write(stderr, "diffotter: --mira requires --dsn")
		return nil, 2
	}
	if *watch && dsnValue == "" {
		write(stderr, "diffotter: --watch requires --dsn")
		return nil, 2
	}
	if *pollInterval <= 0 {
		write(stderr, "diffotter: --poll-interval must be positive")
		return nil, 2
	}
	if strings.TrimSpace(*policyPath) != "" && dsnValue == "" {
		write(stderr, "diffotter: --policy requires --dsn")
		return nil, 2
	}
	allowPriv := *allowPrivateHTTP
	if !setFlags["allow-private-http"] {
		allowPriv = opCfg.ProviderAllowPrivate
	}
	fbModels := splitCSV(*fallbackModel)
	if !setFlags["fallback-model"] {
		fbModels = opCfg.FallbackModels
	}
	pubEnabled := *publishEnabled
	if !setFlags["publish-enabled"] {
		pubEnabled = opCfg.PublishEnabled
	}
	autoMode := strings.ToLower(strings.TrimSpace(*autoPublishMode))
	if !setFlags["auto-publish-mode"] {
		autoMode = opCfg.AutoPublishMode
	}
	switch autoMode {
	case "", "off":
		autoMode = "off"
	case "advisory_check", "review_comment", "both":
	default:
		printf(stderr, "diffotter: unsupported --auto-publish-mode %q (want off, advisory_check, review_comment, or both)\n", autoMode)
		return nil, 2
	}
	return &workerConfig{
		StoreDir:            storeValue,
		DSN:                 dsnValue,
		ConfigPath:          cfgPath,
		OperatorConfig:      opCfg,
		AutoMigrate:         *autoMigrate,
		Watch:               *watch,
		PollInterval:        *pollInterval,
		PolicyPath:          strings.TrimSpace(*policyPath),
		MaxPatchBytes:       *maxPatchBytes,
		Model:               modelValue,
		Mira:                *mira,
		MiraCommand:         strings.TrimSpace(*miraCommand),
		MiraTimeout:         *miraTimeout,
		ProviderURL:         strings.TrimSpace(*providerURL),
		ProviderTimeout:     *providerTimeout,
		AllowPrivateHTTP:    allowPriv,
		FallbackModels:      fbModels,
		FallbackProviderURL: strings.TrimSpace(*fallbackURL),
		PublishEnabled:      pubEnabled,
		AutoPublishMode:     autoMode,
	}, 0
}
