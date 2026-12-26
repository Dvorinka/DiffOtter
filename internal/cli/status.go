package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printStatusUsage(w io.Writer) {
	write(w,
		"Usage: diffotter status <run-id> (--dsn <dsn> | --api-url <url>) [--format text|json]",
		"",
		"Inspect one review run's state, verdict, policy source, usage, coverage,",
		"and findings from Postgres (--dsn) or a running DiffOtter API (--api-url).",
		"Exit codes: 0 found, 1 read failed or run not found, 2 invalid input.",
	)
}

type statusReport struct {
	Run      *api.Run       `json:"run"`
	Snapshot *api.Snapshot  `json:"snapshot,omitempty"`
	Findings []*api.Finding `json:"findings"`
}

func runStatus(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printStatusUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	apiURL := fs.String("api-url", "", "")
	configPath := fs.String("config", "", "")
	format := fs.String("format", "text", "")
	if err := fs.Parse(reorderFlagArgs(args, map[string]bool{"dsn": true, "api-url": true, "config": true, "format": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		write(stderr, "diffotter: status requires exactly one <run-id>")
		return 2
	}
	runID := strings.TrimSpace(fs.Arg(0))
	if runID == "" {
		write(stderr, "diffotter: <run-id> must be non-empty")
		return 2
	}
	if *format != "text" && *format != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	opCfg, cfgErr := configstore.LoadEffective(strings.TrimSpace(*configPath))
	if cfgErr != nil {
		printf(stderr, "diffotter: %v\n", cfgErr)
		return 2
	}
	dsnValue := strings.TrimSpace(*dsn)
	apiValue := strings.TrimSpace(*apiURL)
	if dsnValue == "" && apiValue == "" {
		if strings.TrimSpace(opCfg.APIBaseURL) != "" {
			apiValue = strings.TrimSpace(opCfg.APIBaseURL)
		} else if strings.TrimSpace(opCfg.DSN) != "" {
			dsnValue = strings.TrimSpace(opCfg.DSN)
		}
	}
	if (dsnValue == "") == (apiValue == "") {
		write(stderr, "diffotter: specify exactly one of --dsn or --api-url")
		return 2
	}

	var (
		report statusReport
		err    error
	)
	if apiValue != "" {
		report, err = fetchStatusFromAPI(apiValue, opCfg.APIToken, runID)
	} else {
		report, err = fetchStatusFromDB(dsnValue, runID)
	}
	if err != nil {
		printf(stderr, "diffotter: status %s: %v\n", runID, err)
		return 1
	}

	if *format == "json" {
		raw, encErr := json.MarshalIndent(report, "", "  ")
		if encErr != nil {
			printf(stderr, "diffotter: encode status: %v\n", encErr)
			return 1
		}
		write(stdout, string(raw))
		return 0
	}
	write(stdout, fmt.Sprintf("run: %s", report.Run.ID))
	write(stdout, fmt.Sprintf("state: %s", report.Run.State))
	write(stdout, fmt.Sprintf("verdict: %s", report.Run.Verdict))
	if report.Snapshot != nil {
		write(stdout, fmt.Sprintf("snapshot: %s pr=%d base=%s head=%s complete=%t",
			report.Snapshot.ID, report.Snapshot.PullRequestNumber, shortSHA(report.Snapshot.Base), shortSHA(report.Snapshot.Head), report.Snapshot.Complete))
	}
	write(stdout, fmt.Sprintf("policy: %s (source: %s)", report.Run.PolicyRevision, emptyDash(report.Run.PolicySource)))
	if report.Run.Usage != nil {
		write(stdout, fmt.Sprintf("usage: basis=%s usageKnown=%t costKnown=%t", report.Run.Usage.Basis, report.Run.Usage.UsageKnown, report.Run.Usage.CostKnown))
	}
	if report.Run.Coverage != nil {
		write(stdout, fmt.Sprintf("coverage: %d/%d analyzed (%d skipped)", report.Run.Coverage.FilesAnalyzed, report.Run.Coverage.FilesSeen, len(report.Run.Coverage.Skipped)))
	}
	write(stdout, fmt.Sprintf("findings: %d active, %d suppressed", report.Run.FindingsCount, report.Run.SuppressedCount))
	for _, reason := range report.Run.IncompleteReasons {
		write(stdout, "  reason: "+reason)
	}
	return 0
}

func fetchStatusFromAPI(baseURL, token, runID string) (statusReport, error) {
	client := forge.NoRedirectHTTPClient(nil, 15*time.Second)
	base := strings.TrimRight(baseURL, "/")
	token = strings.TrimSpace(token)
	getJSON := func(path string, dst any) error {
		req, err := http.NewRequest(http.MethodGet, base+path, nil)
		if err != nil {
			return err
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("API returned HTTP %d for %s", resp.StatusCode, path)
		}
		return json.NewDecoder(resp.Body).Decode(dst)
	}
	var run api.Run
	if err := getJSON("/v1/runs/"+url.PathEscape(runID), &run); err != nil {
		return statusReport{}, err
	}
	var snap api.Snapshot
	snapPtr := &snap
	if err := getJSON("/v1/snapshots/"+url.PathEscape(run.SnapshotID), &snap); err != nil {
		snapPtr = nil
	}
	var page api.FindingPage
	if err := getJSON("/v1/runs/"+url.PathEscape(runID)+"/findings?limit=100", &page); err != nil {
		return statusReport{}, err
	}
	if page.Findings == nil {
		page.Findings = []*api.Finding{}
	}
	return statusReport{Run: &run, Snapshot: snapPtr, Findings: page.Findings}, nil
}

func fetchStatusFromDB(dsn, runID string) (statusReport, error) {
	pgStore, err := postgres.Open(dsn)
	if err != nil {
		return statusReport{}, errors.New(redactedDSNError(err, dsn))
	}
	defer func() { _ = pgStore.Close() }()
	ctx := context.Background()
	run, err := pgStore.GetRun(ctx, store.ID(runID))
	if err != nil {
		return statusReport{}, err
	}
	snap, err := pgStore.GetSnapshot(ctx, run.SnapshotID)
	if err != nil {
		return statusReport{}, err
	}
	findings, err := pgStore.ListFindings(ctx, run.ID)
	if err != nil {
		return statusReport{}, err
	}
	outRun := &api.Run{
		ID:                string(run.ID),
		SnapshotID:        string(run.SnapshotID),
		PolicyRevision:    run.PolicyRevision,
		PolicySource:      run.PolicySource,
		State:             api.State(run.State),
		Verdict:           api.Verdict(run.Verdict),
		IncompleteReasons: run.IncompleteReasons,
		CreatedAt:         run.CreatedAt,
		CompletedAt:       run.CompletedAt,
	}
	if run.Coverage != nil {
		cov := api.FromReviewCoverage(*run.Coverage)
		outRun.Coverage = &cov
	}
	if run.Usage != nil {
		outRun.Usage = &api.RunUsage{
			Provider:          run.Usage.Provider,
			InputTokens:       run.Usage.InputTokens,
			OutputTokens:      run.Usage.OutputTokens,
			UsageKnown:        run.Usage.UsageKnown,
			UnknownReason:     run.Usage.UnknownReason,
			CostKnown:         run.Usage.CostKnown,
			UnknownCostReason: run.Usage.UnknownCostReason,
			Basis:             run.Usage.Basis,
		}
	}
	outFindings := make([]*api.Finding, 0, len(findings))
	for _, f := range findings {
		if f.Suppressed {
			outRun.SuppressedCount++
			continue
		}
		outRun.FindingsCount++
		ev := make([]api.Evidence, 0, len(f.Evidence))
		for _, a := range f.Evidence {
			ev = append(ev, api.Evidence{Path: a.Path, Side: api.Side(a.Side), StartLine: a.StartLine, EndLine: a.EndLine})
		}
		outFindings = append(outFindings, &api.Finding{
			ID: string(f.ID), RunID: string(f.RunID), Severity: api.Severity(f.Severity),
			Category: f.Category, Message: f.Message, Evidence: ev, Disposition: f.Disposition, Version: f.Version, CreatedAt: f.CreatedAt,
		})
	}
	outSnap := &api.Snapshot{
		ID: string(snap.ID), RepositoryID: string(snap.RepositoryID), PullRequestNumber: snap.PullRequestNumber,
		Mode: api.Mode(snap.Mode), Base: snap.Base, Head: snap.Head, PatchDigest: snap.PatchDigest,
		Complete: snap.Complete, IncompleteReasons: snap.IncompleteReasons, CreatedAt: snap.CreatedAt,
	}
	return statusReport{Run: outRun, Snapshot: outSnap, Findings: outFindings}, nil
}

// reorderFlagArgs moves known flags ahead of positional args so
// `diffotter status <run-id> --api-url ...` matches the documented CLI syntax.
func reorderFlagArgs(args []string, valueFlags map[string]bool) []string {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			name := strings.TrimLeft(arg, "-")
			hasEq := strings.Contains(name, "=")
			if hasEq {
				name, _, _ = strings.Cut(name, "=")
			}
			flags = append(flags, arg)
			if !hasEq && valueFlags[name] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positional = append(positional, arg)
	}
	return append(flags, positional...)
}
