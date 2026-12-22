package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printSnapshotsUsage(w io.Writer) {
	write(w,
		"Usage: diffotter snapshots --dsn <dsn>",
		"",
		"List snapshots stored by `worker --dsn` in the shadow workspace, newest",
		"head per pull request marked latest=true. Each line shows the snapshot",
		"completeness, incomplete reasons, and latest run state, followed by the",
		"latest run's findings indented underneath. Read-only; no",
		"GitHub API calls are made. Exit codes: 0 listed, 1 a store read failed,",
		"2 invalid input or configuration.",
	)
}

func runSnapshots(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("snapshots", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printSnapshotsUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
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
	dsnValue := strings.TrimSpace(*dsn)
	if dsnValue == "" {
		opCfg, cfgErr := configstore.LoadEffective(strings.TrimSpace(*configPath))
		if cfgErr != nil {
			printf(stderr, "diffotter: %v\n", cfgErr)
			return 2
		}
		dsnValue = strings.TrimSpace(opCfg.DSN)
	}
	if dsnValue == "" {
		write(stderr, "diffotter: --dsn is required")
		return 2
	}
	pgStore, err := postgres.Open(dsnValue)
	if err != nil {
		printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, dsnValue))
		return 2
	}
	defer func() { _ = pgStore.Close() }()

	ctx := context.Background()
	workspaces, err := pgStore.ListWorkspaces(ctx)
	if err != nil {
		printf(stderr, "diffotter: list workspaces: %v\n", err)
		return 1
	}
	var shadow *store.Workspace
	for _, ws := range workspaces {
		if ws.Name == shadowWorkspaceName {
			shadow = ws
			break
		}
	}
	if shadow == nil {
		write(stdout, "diffotter: processed 0 snapshots")
		return 0
	}
	repos, err := pgStore.ListRepositories(ctx, shadow.ID)
	if err != nil {
		printf(stderr, "diffotter: list repositories: %v\n", err)
		return 1
	}
	count := 0
	for _, repo := range repos {
		snapshots, err := pgStore.ListSnapshotsMeta(ctx, repo.ID)
		if err != nil {
			printf(stderr, "diffotter: list snapshots: %v\n", err)
			return 1
		}
		latestByPR := make(map[int64]store.ID)
		for _, s := range snapshots {
			latestByPR[s.PullRequestNumber] = s.ID
		}
		for _, s := range snapshots {
			runs, err := pgStore.ListRunsBySnapshot(ctx, s.ID)
			if err != nil {
				printf(stderr, "diffotter: list runs: %v\n", err)
				return 1
			}
			runState := "none"
			var findings []*store.Finding
			if len(runs) > 0 {
				latestRun := runs[len(runs)-1]
				runState = string(latestRun.State)
				findings, err = pgStore.ListFindings(ctx, latestRun.ID)
				if err != nil {
					printf(stderr, "diffotter: list findings: %v\n", err)
					return 1
				}
			}
			line := fmt.Sprintf("snapshot %s repo=%s pr=%d head=%s complete=%t latest=%t run=%s findings=%d",
				s.ID, repo.FullName, s.PullRequestNumber, shortSHA(s.Head), s.Complete,
				latestByPR[s.PullRequestNumber] == s.ID, runState, len(findings))
			if len(s.IncompleteReasons) > 0 {
				line += fmt.Sprintf(" reasons=[%s]", strings.Join(s.IncompleteReasons, ";"))
			}
			write(stdout, line)
			for _, f := range findings {
				write(stdout, formatFinding(f))
			}
			count++
		}
	}
	write(stdout, fmt.Sprintf("diffotter: processed %d snapshots", count))
	return 0
}

func formatFinding(f *store.Finding) string {
	path := "-"
	side := "-"
	lines := "-"
	if len(f.Evidence) > 0 {
		ev := f.Evidence[0]
		path = ev.Path
		side = string(ev.Side)
		lines = fmt.Sprintf("%d-%d", ev.StartLine, ev.EndLine)
	}
	line := fmt.Sprintf("  finding severity=%s category=%s path=%s side=%s lines=%s suppressed=%t message=%s",
		f.Severity, f.Category, path, side, lines, f.Suppressed, f.Message)
	return line
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
