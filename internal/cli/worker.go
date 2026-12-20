package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/github"
)

func printWorkerUsage(w io.Writer) {
	write(w,
		"Usage: diffotter worker --store <dir>",
		"",
		"Read stored GitHub deliveries from --store and classify each into a",
		"review, ignore, or cancel action. Prints one line per delivery and a",
		"summary. No GitHub API calls are made. Exit codes: 0 all deliveries",
		"processed, 1 a delivery failed to plan, 2 invalid input or configuration.",
	)
}

type workerConfig struct {
	StoreDir string
}

func runWorker(args []string, stdout, stderr io.Writer) int {
	cfg, code := parseWorkerConfig(args, stderr)
	if cfg == nil {
		return code
	}
	store, err := github.NewFileStore(cfg.StoreDir)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	ctx := context.Background()
	deliveries, err := store.List(ctx)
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
		write(stdout, formatPlan(d, plan))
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

func formatPlan(d *github.Delivery, p *github.Plan) string {
	return fmt.Sprintf("delivery %s event=%s action=%s reason=%s", d.DeliveryID, d.Event, p.Action, p.Reason)
}

func parseWorkerConfig(args []string, stderr io.Writer) (*workerConfig, int) {
	fs := flag.NewFlagSet("worker", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printWorkerUsage(stderr) }
	storeDir := fs.String("store", "", "")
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
	if storeValue == "" {
		write(stderr, "diffotter: --store is required")
		return nil, 2
	}
	return &workerConfig{StoreDir: storeValue}, 0
}
