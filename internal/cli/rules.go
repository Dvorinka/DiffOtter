package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/rules"
	"github.com/Dvorinka/DiffOtter/internal/settings"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printRulesUsage(w io.Writer) {
	write(w,
		"Usage: diffotter rules <list|learn> [options]",
		"",
		"Subcommands:",
		"  list    List custom rules, built-in library rules, and noise stats",
		"  learn   Scan past findings/notes and draft shadow_only rule candidates",
	)
}

func runRules(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printRulesUsage(stdout)
		return 0
	}
	verb := args[0]
	fs := flag.NewFlagSet("rules "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	var dsn, repository, excludeAuthors string
	var windowDays int
	var demo bool
	fs.StringVar(&dsn, "dsn", "", "")
	fs.StringVar(&repository, "repository", "", "")
	fs.StringVar(&excludeAuthors, "exclude-authors", "", "")
	fs.IntVar(&windowDays, "window-days", 90, "")
	fs.BoolVar(&demo, "demo", false, "")
	if err := fs.Parse(reorderFS(args[1:], fs)); err != nil {
		if err == flag.ErrHelp {
			printRulesUsage(stdout)
			return 0
		}
		return 2
	}

	if verb != "list" && verb != "learn" {
		printf(stderr, "diffotter: unknown rules subcommand %q\n", verb)
		printRulesUsage(stderr)
		return 2
	}

	// Offline demo mode.
	if demo {
		ds := api.NewDemoStore()
		ctx := context.Background()
		ws := c.workspace
		if ws == "" {
			ws = "shadow"
		}
		if verb == "list" {
			list, _ := ds.ListCustomRules(ctx, ws)
			stats, _ := ds.ListRuleStats(ctx, ws)
			return emitRemote(stdout, c.jsonOut, map[string]any{
				"rules": list, "library": rules.BuiltinLibrary(), "stats": stats,
			}, []string{fmt.Sprintf("%d custom rule(s), %d library rule(s)", len(list), len(rules.BuiltinLibrary()))})
		}
		return runRulesLearnLocal(ctx, ds, ds, ws, repository, windowDays, settings.ParseCSV(excludeAuthors), c.dryRun, c.jsonOut, time.Date(2026, 12, 21, 15, 30, 0, 0, time.UTC), stdout, stderr)
	}

	// Direct Postgres mode when --dsn or DIFFOTTER_DSN is set without --api-url/--profile.
	effectiveDSN := dsn
	if effectiveDSN == "" && c.apiURL == "" && c.server == "" && os.Getenv("DIFFOTTER_API_URL") == "" {
		effectiveDSN = os.Getenv("DIFFOTTER_DSN")
	}
	if effectiveDSN != "" {
		pg, err := postgres.Open(effectiveDSN)
		if err != nil {
			printf(stderr, "diffotter: open postgres: %s\n", redactedDSNError(err, effectiveDSN))
			return 1
		}
		defer func() { _ = pg.Close() }()
		ctx := context.Background()
		ws := c.workspace
		if verb == "list" {
			list, err := pg.ListCustomRules(ctx, ws)
			if err != nil {
				printf(stderr, "diffotter: list rules: %v\n", err)
				return 1
			}
			stats, _ := pg.ListRuleStats(ctx, ws)
			return emitRemote(stdout, c.jsonOut, map[string]any{
				"rules": list, "library": rules.BuiltinLibrary(), "stats": stats,
			}, []string{fmt.Sprintf("%d custom rule(s), %d library rule(s)", len(list), len(rules.BuiltinLibrary()))})
		}
		return runRulesLearnLocal(ctx, pg, pg, ws, repository, windowDays, settings.ParseCSV(excludeAuthors), c.dryRun, c.jsonOut, time.Now().UTC(), stdout, stderr)
	}

	// Remote API mode.
	rc, err := c.connect()
	if err != nil {
		return remoteError(stderr, "rules "+verb, err)
	}
	q := url.Values{}
	if c.workspace != "" {
		q.Set("workspace", c.workspace)
	}
	if verb == "list" {
		var out any
		if err := rc.getJSON("/v1/rules", q, &out); err != nil {
			return remoteError(stderr, "rules list", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	}
	if repository != "" {
		q.Set("repository", repository)
	}
	body := map[string]any{"dryRun": c.dryRun}
	if windowDays > 0 {
		body["windowDays"] = windowDays
	}
	if strings.TrimSpace(excludeAuthors) != "" {
		body["excludedAuthors"] = settings.ParseCSV(excludeAuthors)
	}
	var out any
	if err := rc.doJSON(http.MethodPost, "/v1/rules/learn-from-reviews", q, body, &out); err != nil {
		return remoteError(stderr, "rules learn", err)
	}
	return emitRemote(stdout, c.jsonOut, out, nil)
}

func runRulesLearnLocal(ctx context.Context, rr store.RulesAndRuntimeStore, cs store.CockpitStore, ws, repo string, windowDays int, excluded []string, dryRun, jsonOut bool, now time.Time, stdout, stderr io.Writer) int {
	if windowDays <= 0 {
		windowDays = rules.DefaultLearnWindowDays
	}
	cutoff := now.Add(-time.Duration(windowDays) * 24 * time.Hour)
	findings, notes, err := cs.CollectPastReviewSignals(ctx, ws, repo, cutoff)
	if err != nil {
		printf(stderr, "diffotter: collect review signals: %v\n", err)
		return 1
	}
	existing := map[string]bool{}
	if list, err := rr.ListCustomRules(ctx, ws); err == nil {
		for _, r := range list {
			if r.RuleKey != "" {
				existing[r.RuleKey] = true
			}
		}
	}
	candidates, summary := rules.LearnFromReviews(findings, notes, rules.LearnOptions{
		WindowDays:       windowDays,
		ExcludedAuthors:  excluded,
		ExistingRuleKeys: existing,
		Now:              now,
	})
	drafted := []*store.CustomRule{}
	if !dryRun {
		for _, c := range candidates {
			rec := &store.CustomRule{
				WorkspaceID:  ws,
				RepositoryID: repo,
				RuleKey:      c.RuleKey,
				Title:        c.Title,
				Category:     c.Category,
				Severity:     c.Severity,
				PathPattern:  c.PathPattern,
				Instruction:  c.Instruction,
				Mode:         "shadow_only",
				Source:       "learned_reviews",
				PausedReason: c.Attribution,
				Enabled:      false,
			}
			if err := rr.SaveCustomRule(ctx, rec); err != nil {
				printf(stderr, "diffotter: save learned rule: %v\n", err)
				return 1
			}
			drafted = append(drafted, rec)
		}
	}
	lines := []string{fmt.Sprintf("Drafted %d shadow_only rule candidate(s) (window=%dd dryRun=%t)", len(candidates), windowDays, dryRun)}
	return emitRemote(stdout, jsonOut, map[string]any{
		"workspace":  ws,
		"repository": repo,
		"dryRun":     dryRun,
		"drafted":    drafted,
		"candidates": candidates,
		"summary":    summary,
	}, lines)
}
