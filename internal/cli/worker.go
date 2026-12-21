package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printWorkerUsage(w io.Writer) {
	write(w,
		"Usage: diffotter worker (--store <dir> | --dsn <dsn>)",
		"",
		"Read stored GitHub deliveries from --store or Postgres (--dsn) and classify each into a",
		"review, ignore, or cancel action. With --dsn, review deliveries persist an",
		"incomplete snapshot and pending run (superseding stale heads for the same",
		"pull request), cancel deliveries cancel pending runs, and installation",
		"deliveries register their repositories. When GitHub API credentials are",
		"configured (DIFFOTTER_GITHUB_APP_ID with DIFFOTTER_GITHUB_APP_PRIVATE_KEY",
		"or _FILE, or DIFFOTTER_GITHUB_TOKEN), the current pull request state is",
		"rechecked and its bounded patch fetched read-only. --model (or",
		"DIFFOTTER_PROVIDER_MODEL) additionally runs the configured provider",
		"(--provider-url or DIFFOTTER_PROVIDER_URL, key from",
		"DIFFOTTER_PROVIDER_API_KEY) on fetched patches. Prints one line",
		"per delivery and a summary. Exit codes: 0 all deliveries",
		"processed, 1 a delivery failed to plan, 2 invalid input or configuration.",
	)
}

type workerConfig struct {
	StoreDir        string
	DSN             string
	MaxPatchBytes   int64
	Model           string
	ProviderURL     string
	ProviderTimeout time.Duration
}

func runWorker(args []string, stdout, stderr io.Writer) int {
	cfg, code := parseWorkerConfig(args, stderr)
	if cfg == nil {
		return code
	}
	ctx := context.Background()
	var deliveries []*github.Delivery
	var err error
	var worker *postgresWorker
	if cfg.DSN != "" {
		pgStore, openErr := postgres.Open(cfg.DSN)
		if openErr != nil {
			printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(openErr, cfg.DSN))
			return 2
		}
		defer func() { _ = pgStore.Close() }()
		ghClient, clientErr := githubClientFromEnv(cfg.MaxPatchBytes)
		if clientErr != nil {
			printf(stderr, "diffotter: %v\n", clientErr)
			return 2
		}
		provider, providerErr := workerProvider(cfg, stderr)
		if providerErr != nil {
			return 2
		}
		worker = &postgresWorker{store: pgStore, github: ghClient, provider: provider}
		deliveries, err = listPostgresDeliveries(ctx, pgStore)
	} else {
		fileStore, openErr := github.NewFileStore(cfg.StoreDir)
		if openErr != nil {
			printf(stderr, "diffotter: %v\n", openErr)
			return 2
		}
		deliveries, err = fileStore.List(ctx)
	}
	if err != nil {
		printf(stderr, "diffotter: list deliveries: %v\n", err)
		return 1
	}
	review, ignore, cancel, failed := 0, 0, 0, 0
	for _, d := range deliveries {
		plan, err := github.PlanDelivery(d)
		if err != nil {
			printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, err)
			failed++
			continue
		}
		line := formatPlan(d, plan)
		if worker != nil {
			switch plan.Action {
			case github.ActionReview:
				snapshotID, runID, suffix, applyErr := worker.applyReview(ctx, d, plan)
				if applyErr != nil {
					printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, applyErr)
					failed++
					continue
				}
				if snapshotID != "" {
					line += fmt.Sprintf(" snapshot=%s run=%s", snapshotID, runID)
				}
				line += suffix
			case github.ActionCancel:
				n, applyErr := worker.applyCancel(ctx, plan)
				if applyErr != nil {
					printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, applyErr)
					failed++
					continue
				}
				line += fmt.Sprintf(" canceled=%d", n)
			default:
				if plan.Installation != nil {
					n, applyErr := worker.applyInstallation(ctx, plan)
					if applyErr != nil {
						printf(stderr, "diffotter: delivery %s: %v\n", d.DeliveryID, applyErr)
						failed++
						continue
					}
					line += fmt.Sprintf(" repositories=%d", n)
				}
			}
		}
		write(stdout, line)
		switch plan.Action {
		case github.ActionReview:
			review++
		case github.ActionCancel:
			cancel++
		default:
			ignore++
		}
	}
	write(stdout, fmt.Sprintf("diffotter: processed %d deliveries: %d review, %d ignore, %d cancel", len(deliveries), review, ignore, cancel))
	if failed > 0 {
		return 1
	}
	return 0
}

func workerProvider(cfg *workerConfig, stderr io.Writer) (engine.Provider, error) {
	if cfg.Model == "" {
		return nil, nil
	}
	endpoint := strings.TrimSpace(cfg.ProviderURL)
	if endpoint == "" {
		endpoint = strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_URL"))
	}
	if endpoint == "" {
		write(stderr, "diffotter: provider endpoint is required: set --provider-url or DIFFOTTER_PROVIDER_URL")
		return nil, errors.New("provider endpoint is required")
	}
	apiKey := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_API_KEY"))
	client, err := engine.NewOpenAICompatible(engine.OpenAIConfig{
		Endpoint: endpoint,
		Model:    cfg.Model,
		APIKey:   apiKey,
		Timeout:  cfg.ProviderTimeout,
	})
	if err != nil {
		printf(stderr, "diffotter: invalid provider config: %v\n", err)
		return nil, err
	}
	auth := "no API key attached"
	if apiKey != "" {
		auth = "API key from DIFFOTTER_PROVIDER_API_KEY attached"
	}
	printf(stderr, "diffotter: provider requests: POST %s model %s (%s); sends snapshot identifiers and patches\n", endpoint, cfg.Model, auth)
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
	maxPatchBytes := fs.Int64("max-patch-bytes", github.DefaultMaxWebhookBytes, "")
	model := fs.String("model", strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_MODEL")), "")
	providerURL := fs.String("provider-url", "", "")
	providerTimeout := fs.Duration("provider-timeout", defaultProviderTimeout, "")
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
	storeValue := strings.TrimSpace(*storeDir)
	dsnValue := strings.TrimSpace(*dsn)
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
	if modelValue != "" && dsnValue == "" {
		write(stderr, "diffotter: --model requires --dsn")
		return nil, 2
	}
	return &workerConfig{
		StoreDir:        storeValue,
		DSN:             dsnValue,
		MaxPatchBytes:   *maxPatchBytes,
		Model:           modelValue,
		ProviderURL:     strings.TrimSpace(*providerURL),
		ProviderTimeout: *providerTimeout,
	}, 0
}
