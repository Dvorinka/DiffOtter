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

	"github.com/Dvorinka/DiffOtter/internal/azuredevops"
	"github.com/Dvorinka/DiffOtter/internal/bitbucket"
	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/forgejo"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/gitlab"
	"github.com/Dvorinka/DiffOtter/internal/localcommand"
	"github.com/Dvorinka/DiffOtter/internal/outbox"
	"github.com/Dvorinka/DiffOtter/internal/parcelot"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/sarifingest"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

// Postgres worker claim bounds: one pass processes at most workerClaimBatch
// deliveries one at a time; a crashed claim becomes reclaimable after
// workerClaimStaleAfter, processing is bounded below that lease, and
// processing gives up (dead) after workerMaxAttempts claims. The lease sits
// above the slowest accepted free-provider fallback chain (two slow free
// models at --provider-timeout 180s plus fast 429/404 rejections).
const (
	workerClaimBatch      = 100
	workerMaxAttempts     = 3
	workerClaimStaleAfter = 15 * time.Minute
	workerClaimTimeout    = 13 * time.Minute
	workerMarkTimeout     = 10 * time.Second
)

// workerRetryDelay spaces retries after reported failures: one minute after
// the first and five minutes after the second.
func workerRetryDelay(attempt int) time.Duration {
	if attempt <= 1 {
		return time.Minute
	}
	return 5 * time.Minute
}

type deliveryCounts struct {
	review, ignore, cancel, reconcile, deferred, failed int
}

func (c deliveryCounts) summary(total int) string {
	return fmt.Sprintf("diffotter: processed %d deliveries: %d review, %d ignore, %d cancel, %d reconcile, %d deferred",
		total, c.review, c.ignore, c.cancel, c.reconcile, c.deferred)
}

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
		"--provider-url or DIFFOTTER_PROVIDER_URL, key from",
		"DIFFOTTER_PROVIDER_API_KEY) on fetched patches; --local-command <cmd> runs an",
		"operator-configured local review command instead (mutually exclusive with",
		"--model). --provider-route-timeout <d> bounds each complete provider route",
		"attempt (default: the provider timeout). Optional --allow-private-http,",
		"--fallback-model, and --fallback-provider-url configure private-LAN HTTP and",
		"fallback chains. --sarif-in <path> ingests external SARIF 2.1.0 results",
		"read-only (bounded, no tools executed) when forming review runs.",
		"Auto-publishing is off by default (shadow mode) and requires",
		"both --publish-enabled (DIFFOTTER_PUBLISH_ENABLED=true), repo opt-in, and",
		"--auto-publish-mode (advisory_check, review_comment, or both). Optional",
		"advisory support flags: --support-model <name> (or",
		"DIFFOTTER_SUPPORT_MODEL / DIFFOTTER_SUPPORT_PROVIDER=jev),",
		"--support-url <url>, --support-timeout <d>, --support-max-findings <n>,",
		"and --support-allow-private-http configure an advisory-only supporting",
		"decision model that never suppresses findings or changes the verdict.",
		"Prints one line per delivery and a summary. Exit codes: 0 all deliveries",
		"processed, 1 a delivery failed to plan, 2 invalid input or configuration.",
	)
}

type workerConfig struct {
	StoreDir             string
	DSN                  string
	ConfigPath           string
	OperatorConfig       configstore.Config
	AutoMigrate          bool
	Watch                bool
	PollInterval         time.Duration
	PolicyPath           string
	SARIFPath            string
	MaxPatchBytes        int64
	Model                string
	LocalCommand         string
	LocalCommandTimeout  time.Duration
	ProviderURL          string
	ProviderTimeout      time.Duration
	ProviderRouteTimeout time.Duration
	AllowPrivateHTTP     bool
	ProviderFreeOnly     bool
	ProviderRoutes       []configstore.ProviderRoute
	FallbackModels       []string
	FallbackProviderURL  string
	AutoFixPR            bool
	PublishEnabled       bool
	AutoPublishMode      string
	SupportProvider      string
	SupportURL           string
	SupportModel         string
	SupportTimeout       time.Duration
	SupportMaxFindings   int
	SupportAllowPrivate  bool
	SupportZDR           *bool
	SupportProviderOnly  []string
}

func runWorker(args []string, stdout, stderr io.Writer) int {
	cfg, code := parseWorkerConfig(args, stderr)
	if cfg == nil {
		return code
	}
	// Opt-in tool bridges: the Parcelot scan import and the signed outbound
	// webhook outbox. Unset configuration means zero network calls and zero
	// behavior change; invalid configuration fails explicitly at startup.
	parcelotCfg := parcelot.Config{
		URL:     cfg.OperatorConfig.ParcelotURL,
		Token:   cfg.OperatorConfig.ParcelotToken,
		Project: cfg.OperatorConfig.ParcelotProject,
		File:    cfg.OperatorConfig.ParcelotFile,
	}
	var parcelotPtr *parcelot.Config
	if parcelotCfg.Enabled() {
		if err := parcelotCfg.Validate(); err != nil {
			printf(stderr, "diffotter: invalid parcelot configuration: %v\n", err)
			return 2
		}
		parcelotPtr = &parcelotCfg
	}
	outboxDests, outboxErr := outbox.LoadDestinations(cfg.OperatorConfig)
	if outboxErr != nil {
		printf(stderr, "diffotter: invalid outbox configuration: %v\n", outboxErr)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var sarifInput []byte
	if cfg.SARIFPath != "" {
		data, readErr := sarifingest.ReadFile(cfg.SARIFPath)
		if readErr != nil {
			printf(stderr, "diffotter: %v\n", readErr)
			return 2
		}
		if _, parseErr := sarifingest.Parse(data); parseErr != nil {
			printf(stderr, "diffotter: invalid sarif input %s: %v\n", cfg.SARIFPath, parseErr)
			return 2
		}
		sarifInput = data
	}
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
		pgStore.SetNotifyEvents(true)
		pgStore.SetNotifyBatching(true)
		ghClient, clientErr := githubClientFromConfig(cfg.OperatorConfig, cfg.MaxPatchBytes)
		if clientErr != nil {
			printf(stderr, "diffotter: %v\n", clientErr)
			return 2
		}
		glClient, glClientErr := gitlabClientFromConfig(cfg.OperatorConfig, cfg.MaxPatchBytes)
		if glClientErr != nil {
			printf(stderr, "diffotter: %v\n", glClientErr)
			return 2
		}
		fjClient, fjClientErr := forgejoClientFromConfig(cfg.OperatorConfig, cfg.MaxPatchBytes)
		if fjClientErr != nil {
			printf(stderr, "diffotter: %v\n", fjClientErr)
			return 2
		}
		bbClient, bbClientErr := bitbucketClientFromConfig(cfg.OperatorConfig, cfg.MaxPatchBytes)
		if bbClientErr != nil {
			printf(stderr, "diffotter: %v\n", bbClientErr)
			return 2
		}
		azClient, azClientErr := azureDevOpsClientFromConfig(cfg.OperatorConfig, cfg.MaxPatchBytes)
		if azClientErr != nil {
			printf(stderr, "diffotter: %v\n", azClientErr)
			return 2
		}
		forges := map[string]forge.Forge{}
		if ghClient != nil {
			forges[forge.GitHub] = ghClient
		}
		if glClient != nil {
			forges[forge.GitLab] = glClient
		}
		if fjClient != nil {
			forges[forge.Forgejo] = fjClient
		}
		if bbClient != nil {
			forges[forge.Bitbucket] = bbClient
		}
		if azClient != nil {
			forges[forge.AzureDevOps] = azClient
		}
		provider, providerErr := workerProvider(cfg, stderr)
		if providerErr != nil {
			return 2
		}
		if setter, ok := provider.(interface {
			SetAttemptObserver(engine.ProviderAttemptObserver)
		}); ok {
			if ps, ok := any(pgStore).(store.ProviderRegistryStore); ok {
				setter.SetAttemptObserver(legacyProviderAttemptObserver(ps, cfg.ProviderFreeOnly))
			}
		}
		if cfg.ProviderFreeOnly && workerSupportConfigured(cfg) {
			write(stderr, "diffotter: support model is disabled in provider free-only mode (no paid support paths)")
			return 2
		}
		supportVerifier, supportErr := buildSupportVerifier(supportBuildConfig{
			Provider:         cfg.SupportProvider,
			URL:              cfg.SupportURL,
			Model:            cfg.SupportModel,
			APIKey:           cfg.OperatorConfig.SupportAPIKey,
			ProviderAPIKey:   cfg.OperatorConfig.ProviderAPIKey,
			ProviderURL:      cfg.OperatorConfig.ProviderURL,
			Timeout:          cfg.SupportTimeout,
			MaxFindings:      cfg.SupportMaxFindings,
			AllowPrivateHTTP: cfg.SupportAllowPrivate,
			ZDR:              cfg.SupportZDR,
			ProviderOnly:     cfg.SupportProviderOnly,
		})
		if supportErr != nil {
			printf(stderr, "diffotter: invalid support model configuration: %v\n", supportErr)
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
			forge:                  forgeIfConfigured(ghClient),
			forges:                 forges,
			provider:               provider,
			supportVerifier:        supportVerifier,
			policy:                 workerPolicy,
			policySource:           policySource,
			sarifInput:             sarifInput,
			parcelotConfig:         parcelotPtr,
			outboxDests:            outboxDests,
			publishGloballyEnabled: cfg.PublishEnabled,
			autoPublishMode:        cfg.AutoPublishMode,
			autoFixPR:              cfg.AutoFixPR,
			dashboardURL:           strings.TrimSpace(cfg.OperatorConfig.APIBaseURL),
			watch:                  cfg.Watch,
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
	var counts deliveryCounts
	processDeliveries(ctx, nil, deliveries, nil, stdout, stderr, &counts)
	write(stdout, counts.summary(len(deliveries)))
	if counts.failed > 0 {
		return 1
	}
	return 0
}

func runWorkerPass(ctx context.Context, worker *postgresWorker, pgStore *postgres.Store, stdout, stderr io.Writer) (total int, failed int, err error) {
	var counts deliveryCounts
	defer func() {
		if flushErr := worker.flushProgress(ctx); flushErr != nil {
			printf(stderr, "diffotter: record progress: %v\n", flushErr)
			if err == nil {
				err = flushErr
			}
		}
		if notifyErr := pgStore.FlushEvents(ctx); notifyErr != nil {
			printf(stderr, "diffotter: publish events: %v\n", notifyErr)
		}
	}()
	total = 0
	worker.finalizeStalePendingRuns(ctx)
	total += worker.executeQueuedFullRuns(ctx, stdout, stderr)
	for total < workerClaimBatch {
		claimed, claimErr := pgStore.ClaimDeliveries(ctx, 1, workerMaxAttempts, workerClaimStaleAfter)
		if claimErr != nil {
			return total, counts.failed, claimErr
		}
		if len(claimed) == 0 {
			break
		}
		d := claimed[0]
		delivery := &forge.Delivery{Forge: d.Forge, Event: d.Event, DeliveryID: d.DeliveryID, Body: d.Body}
		procCtx, cancel := context.WithTimeout(ctx, workerClaimTimeout)
		procCtx = store.WithForge(procCtx, d.Forge)
		processDeliveries(procCtx, worker, []*forge.Delivery{delivery}, []*store.Delivery{d}, stdout, stderr, &counts)
		cancel()
		total++
	}
	if len(worker.outboxDests) > 0 {
		if outboxStore, ok := worker.store.(store.OutboxStore); ok {
			drainResult, drainErr := outbox.Drain(ctx, outboxStore, worker.outboxDests, outbox.DrainOptions{})
			if drainErr != nil {
				printf(stderr, "diffotter: outbox drain: %v\n", drainErr)
			} else if drainResult.Claimed > 0 {
				printf(stdout, "outbox: claimed=%d delivered=%d retried=%d dead=%d failed=%d\n",
					drainResult.Claimed, drainResult.Delivered, drainResult.Retried, drainResult.Dead, drainResult.Failed)
			}
		}
	}
	if total > 0 || !worker.watch {
		write(stdout, counts.summary(total))
	}
	return total, counts.failed, nil
}

// processDeliveries processes each delivery and writes its outcome line.
// deliveries and claims align by index when claims is non-nil. It does not
// write the pass summary; callers write one summary with the accumulated
// counts.
func processDeliveries(ctx context.Context, worker *postgresWorker, deliveries []*forge.Delivery, claims []*store.Delivery, stdout, stderr io.Writer, counts *deliveryCounts) {
	markLost := func(d *forge.Delivery, mark func(context.Context) error) (bool, error) {
		markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workerMarkTimeout)
		defer cancel()
		err := mark(markCtx)
		if errors.Is(err, store.ErrClaimLost) {
			printf(stderr, "diffotter: delivery %s: claim lost\n", d.DeliveryID)
			return true, nil
		}
		return false, err
	}
	for i, d := range deliveries {
		var claim *store.Delivery
		if claims != nil {
			claim = claims[i]
		}
		callCtx := ctx
		if d.Forge != "" {
			callCtx = store.WithForge(ctx, d.Forge)
		}
		failDelivery := func(cause error) {
			if worker != nil && claim != nil {
				lost, markErr := markLost(d, func(markCtx context.Context) error {
					return worker.store.MarkDeliveryFailed(markCtx, claim.ID, claim.Attempts, cause.Error(), workerMaxAttempts, workerRetryDelay(claim.Attempts))
				})
				if lost {
					counts.failed++
					return
				}
				printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, cause)
				if markErr != nil {
					printf(stderr, "diffotter: delivery %s: record failure: %v\n", d.DeliveryID, markErr)
				}
			} else {
				printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, cause)
			}
			counts.failed++
		}
		plan, err := planDelivery(worker, d)
		if err != nil {
			failDelivery(err)
			continue
		}
		line := formatPlan(d, plan)
		deferredOutcome := false
		if worker != nil {
			attempt := 0
			if claim != nil {
				attempt = claim.Attempts
			}
			switch plan.Action {
			case forge.ActionReview:
				outcome, applyErr := worker.applyReview(callCtx, d, plan, attempt)
				if applyErr != nil {
					failDelivery(applyErr)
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
			case forge.ActionCommand:
				var outcome reviewOutcome
				var applyErr error
				switch plan.IssueComment.Command {
				case forge.CommandExplain, forge.CommandWhy, forge.CommandSummarize, forge.CommandHelp:
					outcome, applyErr = worker.applyQueryCommand(callCtx, d, plan)
				default:
					// review and rerun keep their exact existing behavior.
					outcome, applyErr = worker.applyCommand(callCtx, d, plan)
				}
				if applyErr != nil {
					failDelivery(applyErr)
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
			case forge.ActionReconcile:
				switch {
				case plan.InstallationRepositories != nil:
					n, applyErr := worker.applyInstallationRepositories(callCtx, d.DeliveryID, plan)
					if applyErr != nil {
						failDelivery(applyErr)
						continue
					}
					line += fmt.Sprintf(" repositories=%d", n)
				case plan.Repository != nil:
					if applyErr := worker.applyRepositoryRename(callCtx, d.DeliveryID, plan); applyErr != nil {
						failDelivery(applyErr)
						continue
					}
					line += fmt.Sprintf(" repository=%s", plan.Repository.Repository.FullName)
				default:
					n, applyErr := worker.applyInstallation(callCtx, d.DeliveryID, plan)
					if applyErr != nil {
						failDelivery(applyErr)
						continue
					}
					line += fmt.Sprintf(" repositories=%d", n)
				}
			case forge.ActionCancel:
				var (
					n        int
					applyErr error
				)
				if plan.Repository != nil {
					n, applyErr = worker.applyRepositoryDelete(callCtx, d.DeliveryID, plan)
				} else {
					n, applyErr = worker.applyCancel(callCtx, d.DeliveryID, plan)
				}
				if applyErr != nil {
					failDelivery(applyErr)
					continue
				}
				line += fmt.Sprintf(" canceled=%d", n)
			case forge.ActionIgnore:
				if plan.PullRequest != nil && (plan.PullRequest.Action == "closed" || plan.PullRequest.Action == "converted_to_draft") {
					n, cancelErr := worker.cancelPendingPRRuns(callCtx, plan.PullRequest)
					if cancelErr != nil {
						failDelivery(cancelErr)
						continue
					}
					if n > 0 {
						line += fmt.Sprintf(" canceled_pr_runs=%d", n)
					}
				}
			}
		}
		if worker != nil {
			lost, markErr := markLost(d, func(markCtx context.Context) error {
				if claim == nil {
					return fmt.Errorf("missing claim for delivery %s", d.DeliveryID)
				}
				return worker.store.MarkDeliveryDone(markCtx, claim.ID, claim.Attempts)
			})
			if lost {
				counts.failed++
				continue
			}
			if markErr != nil {
				printf(stderr, "diffotter: delivery %s: record done: %v\n", d.DeliveryID, markErr)
				counts.failed++
				continue
			}
		}
		write(stdout, line)
		switch plan.Action {
		case forge.ActionReview, forge.ActionCommand:
			if deferredOutcome {
				counts.deferred++
			} else {
				counts.review++
			}
		case forge.ActionReconcile:
			if worker != nil {
				counts.reconcile++
			} else {
				counts.ignore++
			}
		case forge.ActionCancel:
			counts.cancel++
		default:
			counts.ignore++
		}
	}
}

// workerSupportConfigured reports whether either stored or flag-resolved
// support settings would enable a support model request.
func workerSupportConfigured(cfg *workerConfig) bool {
	return supportSettingsConfigured(cfg.OperatorConfig) ||
		strings.TrimSpace(cfg.SupportProvider) != "" ||
		strings.TrimSpace(cfg.SupportURL) != "" ||
		strings.TrimSpace(cfg.SupportModel) != "" ||
		cfg.SupportAllowPrivate ||
		len(cfg.SupportProviderOnly) > 0
}

func workerProvider(cfg *workerConfig, stderr io.Writer) (engine.Provider, error) {
	if cfg.Model == "" && cfg.LocalCommand == "" {
		return nil, nil
	}
	if cfg.Model != "" && cfg.LocalCommand != "" {
		write(stderr, "diffotter: --local-command and --model are mutually exclusive")
		return nil, errors.New("local-command and model are mutually exclusive")
	}
	if cfg.LocalCommand != "" {
		timeout := cfg.LocalCommandTimeout
		if timeout <= 0 {
			timeout = localcommand.DefaultTimeout
		}
		lc := localcommand.New(localcommand.Config{
			Command: cfg.LocalCommand,
			Timeout: timeout,
		})
		printf(stderr, "diffotter: provider requests: %s (timeout %v); sends snapshot identifiers and patches\n", lc.ID(), timeout)
		return lc, nil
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
	apiKeyFile := ""
	if strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_API_KEY")) == "" {
		apiKeyFile = strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_API_KEY_FILE"))
	}
	fbURL := strings.TrimSpace(cfg.FallbackProviderURL)
	if fbURL == "" {
		fbURL = strings.TrimSpace(cfg.OperatorConfig.FallbackURL)
	}
	fbKey := strings.TrimSpace(cfg.OperatorConfig.FallbackAPIKey)
	client, err := engine.BuildProviderChain(engine.ProviderChainConfig{
		Endpoint:         endpoint,
		Model:            cfg.Model,
		APIKey:           apiKey,
		APIKeyFile:       apiKeyFile,
		Timeout:          cfg.ProviderTimeout,
		RouteTimeout:     cfg.ProviderRouteTimeout,
		AllowPrivateHTTP: cfg.AllowPrivateHTTP,
		FreeOnly:         cfg.ProviderFreeOnly,
		Routes:           cfg.ProviderRoutes,
		FallbackModels:   cfg.FallbackModels,
		FallbackEndpoint: fbURL,
		FallbackAPIKey:   fbKey,
	})
	if err != nil {
		printf(stderr, "diffotter: invalid provider config: %v\n", err)
		return nil, err
	}
	auth := "no API key attached"
	if apiKey != "" {
		auth = "API key from DIFFOTTER_PROVIDER_API_KEY attached"
	}
	fbNote := ""
	if len(cfg.ProviderRoutes) > 0 {
		fbNote = fmt.Sprintf(", %d route node(s)", len(cfg.ProviderRoutes))
	} else if len(cfg.FallbackModels) > 0 {
		fbNote = fmt.Sprintf(", %d fallback model(s)", len(cfg.FallbackModels))
	}
	if cfg.ProviderFreeOnly {
		fbNote += ", free-only"
	}
	printf(stderr, "diffotter: provider requests: POST %s model %s%s (%s); sends snapshot identifiers and patches\n", endpoint, cfg.Model, fbNote, auth)
	return client, nil
}

func planDelivery(worker *postgresWorker, d *forge.Delivery) (*forge.Plan, error) {
	if worker != nil {
		if f := worker.forgeFor(d.Forge); f != nil {
			return f.PlanDelivery(d)
		}
	}
	if d.Forge == forge.GitLab {
		return gitlab.PlanDelivery(d)
	}
	if d.Forge == forge.Forgejo {
		return forgejo.PlanDelivery(d)
	}
	if d.Forge == forge.Bitbucket {
		return bitbucket.PlanDelivery(d)
	}
	if d.Forge == forge.AzureDevOps {
		return azuredevops.PlanDelivery(d)
	}
	return github.PlanDelivery(d)
}

func formatPlan(d *forge.Delivery, p *forge.Plan) string {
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
	sarifIn := fs.String("sarif-in", "", "")
	maxPatchBytes := fs.Int64("max-patch-bytes", github.DefaultMaxWebhookBytes, "")
	model := fs.String("model", "", "")
	localCommand := fs.String("local-command", "", "")
	localCommandTimeout := fs.Duration("local-command-timeout", 0, "")
	providerURL := fs.String("provider-url", "", "")
	providerTimeout := fs.Duration("provider-timeout", defaultProviderTimeout, "")
	providerRouteTimeout := fs.Duration("provider-route-timeout", 0, "")
	allowPrivateHTTP := fs.Bool("allow-private-http", false, "")
	fallbackModel := fs.String("fallback-model", "", "")
	fallbackURL := fs.String("fallback-provider-url", "", "")
	supportModel := fs.String("support-model", "", "")
	supportURL := fs.String("support-url", "", "")
	supportTimeout := fs.Duration("support-timeout", 0, "")
	supportMaxFindings := fs.Int("support-max-findings", 0, "")
	supportAllowPrivate := fs.Bool("support-allow-private-http", false, "")
	publishEnabled := fs.Bool("publish-enabled", false, "")
	autoPublishMode := fs.String("auto-publish-mode", "", "")
	autoFixPR := fs.Bool("auto-fix-pr", false, "")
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
	routeTimeout := *providerRouteTimeout
	if setFlags["provider-route-timeout"] {
		if routeTimeout <= 0 {
			write(stderr, "diffotter: --provider-route-timeout must be positive")
			return nil, 2
		}
	} else if opCfg.ProviderRouteTimeoutErr != "" {
		write(stderr, "diffotter: DIFFOTTER_PROVIDER_ROUTE_TIMEOUT: "+opCfg.ProviderRouteTimeoutErr)
		return nil, 2
	} else if opCfg.ProviderRouteTimeoutSeconds < 0 || opCfg.ProviderRouteTimeoutSeconds > 3600 {
		write(stderr, "diffotter: providerRouteTimeoutSeconds must be between 1 and 3600")
		return nil, 2
	} else if opCfg.ProviderRouteTimeoutSeconds > 0 {
		routeTimeout = time.Duration(opCfg.ProviderRouteTimeoutSeconds) * time.Second
	}
	modelValue := strings.TrimSpace(*model)
	localCommandValue := strings.TrimSpace(*localCommand)
	if !setFlags["model"] && dsnValue != "" && localCommandValue == "" {
		modelValue = opCfg.ProviderModel
	}
	if setFlags["local-command"] && localCommandValue == "" {
		write(stderr, "diffotter: --local-command requires a non-empty command")
		return nil, 2
	}
	if setFlags["local-command-timeout"] && !setFlags["local-command"] {
		write(stderr, "diffotter: --local-command-timeout requires --local-command")
		return nil, 2
	}
	if setFlags["local-command-timeout"] && *localCommandTimeout <= 0 {
		write(stderr, "diffotter: --local-command-timeout must be positive")
		return nil, 2
	}
	if modelValue != "" && localCommandValue != "" {
		write(stderr, "diffotter: --local-command and --model are mutually exclusive")
		return nil, 2
	}
	if modelValue != "" && dsnValue == "" {
		write(stderr, "diffotter: --model requires --dsn")
		return nil, 2
	}
	if localCommandValue != "" && dsnValue == "" {
		write(stderr, "diffotter: --local-command requires --dsn")
		return nil, 2
	}
	if supportURLFlagSet := setFlags["support-url"]; supportURLFlagSet && strings.TrimSpace(*supportURL) == "" {
		write(stderr, "diffotter: --support-url requires a non-empty URL")
		return nil, 2
	}
	if setFlags["support-model"] && strings.TrimSpace(*supportModel) == "" {
		write(stderr, "diffotter: --support-model requires a non-empty model name or jev")
		return nil, 2
	}
	supportModelValue := strings.TrimSpace(*supportModel)
	if !setFlags["support-model"] {
		supportModelValue = strings.TrimSpace(opCfg.SupportModel)
	}
	supportURLValue := strings.TrimSpace(*supportURL)
	if !setFlags["support-url"] {
		supportURLValue = strings.TrimSpace(opCfg.SupportURL)
	}
	if setFlags["support-url"] && !setFlags["support-model"] && supportModelValue == "" && strings.TrimSpace(opCfg.SupportProvider) == "" {
		write(stderr, "diffotter: --support-url requires --support-model")
		return nil, 2
	}
	if setFlags["support-timeout"] && *supportTimeout <= 0 {
		write(stderr, "diffotter: --support-timeout must be positive")
		return nil, 2
	}
	if setFlags["support-max-findings"] && *supportMaxFindings <= 0 {
		write(stderr, "diffotter: --support-max-findings must be positive")
		return nil, 2
	}
	supportAllowPriv := *supportAllowPrivate
	if !setFlags["support-allow-private-http"] {
		supportAllowPriv = opCfg.SupportAllowPrivate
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
	sarifPath := strings.TrimSpace(*sarifIn)
	if setFlags["sarif-in"] && sarifPath == "" {
		write(stderr, "diffotter: --sarif-in requires a non-empty path")
		return nil, 2
	}
	if sarifPath != "" && dsnValue == "" {
		write(stderr, "diffotter: --sarif-in requires --dsn")
		return nil, 2
	}
	allowPriv := *allowPrivateHTTP
	if !setFlags["allow-private-http"] {
		allowPriv = opCfg.ProviderAllowPrivate
	}
	fbModels := splitCSV(*fallbackModel)
	routes := opCfg.ProviderRoutes
	if !setFlags["fallback-model"] {
		fbModels = opCfg.FallbackModels
	} else {
		// Explicit CLI fallback models replace the configured route tree.
		routes = nil
	}
	pubEnabled := *publishEnabled
	if !setFlags["publish-enabled"] {
		pubEnabled = opCfg.PublishEnabled
	}
	autoMode := strings.ToLower(strings.TrimSpace(*autoPublishMode))
	if !setFlags["auto-publish-mode"] {
		autoMode = opCfg.AutoPublishMode
	}
	fixPR := opCfg.AutoFixPRAllowed()
	if setFlags["auto-fix-pr"] {
		fixPR = *autoFixPR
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
		StoreDir:             storeValue,
		DSN:                  dsnValue,
		ConfigPath:           cfgPath,
		OperatorConfig:       opCfg,
		AutoMigrate:          *autoMigrate,
		Watch:                *watch,
		PollInterval:         *pollInterval,
		PolicyPath:           strings.TrimSpace(*policyPath),
		SARIFPath:            sarifPath,
		MaxPatchBytes:        *maxPatchBytes,
		Model:                modelValue,
		LocalCommand:         localCommandValue,
		LocalCommandTimeout:  *localCommandTimeout,
		ProviderURL:          strings.TrimSpace(*providerURL),
		ProviderTimeout:      *providerTimeout,
		ProviderRouteTimeout: routeTimeout,
		AllowPrivateHTTP:     allowPriv,
		ProviderFreeOnly:     opCfg.ProviderFreeOnly,
		ProviderRoutes:       routes,
		FallbackModels:       fbModels,
		FallbackProviderURL:  strings.TrimSpace(*fallbackURL),
		PublishEnabled:       pubEnabled,
		AutoPublishMode:      autoMode,
		AutoFixPR:            fixPR,
		SupportProvider:      opCfg.SupportProvider,
		SupportURL:           supportURLValue,
		SupportModel:         supportModelValue,
		SupportTimeout:       *supportTimeout,
		SupportMaxFindings:   *supportMaxFindings,
		SupportAllowPrivate:  supportAllowPriv,
		SupportZDR:           opCfg.SupportZDR,
		SupportProviderOnly:  opCfg.SupportProviderOnly,
	}, 0
}
