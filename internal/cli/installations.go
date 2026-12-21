package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printInstallationsUsage(w io.Writer) {
	write(w,
		"Usage: diffotter installations --dsn <dsn>",
		"",
		"List GitHub App installations registered by `worker --dsn` in the shadow",
		"workspace: repositories, repository selection, stored delivery event",
		"counts with the last event seen, and snapshot counts. Read-only; no",
		"GitHub API calls are made and token scope or missing permissions are not",
		"shown because the shadow store does not record them. Exit codes: 0",
		"listed, 1 a store read failed, 2 invalid input or configuration.",
	)
}

type installationSummary struct {
	id            int64
	repositories  []string
	selections    map[string]struct{}
	events        int
	lastEvent     string
	lastAction    string
	lastAt        string
	snapshotCount int
	pendingRuns   int
	terminalRuns  int
}

func runInstallations(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("installations", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printInstallationsUsage(stderr) }
	dsn := fs.String("dsn", "", "")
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
		write(stdout, "diffotter: processed 0 installations")
		return 0
	}
	repos, err := pgStore.ListRepositories(ctx, shadow.ID)
	if err != nil {
		printf(stderr, "diffotter: list repositories: %v\n", err)
		return 1
	}

	byID := make(map[int64]*installationSummary)
	for _, repo := range repos {
		summary := byID[repo.InstallationID]
		if summary == nil {
			summary = &installationSummary{id: repo.InstallationID, selections: make(map[string]struct{})}
			byID[repo.InstallationID] = summary
		}
		summary.repositories = append(summary.repositories, repo.FullName)
		summary.selections[repo.RepositorySelection] = struct{}{}
		snapshots, err := pgStore.ListSnapshots(ctx, repo.ID)
		if err != nil {
			printf(stderr, "diffotter: list snapshots: %v\n", err)
			return 1
		}
		summary.snapshotCount += len(snapshots)
		for _, snap := range snapshots {
			runs, err := pgStore.ListRunsBySnapshot(ctx, snap.ID)
			if err != nil {
				printf(stderr, "diffotter: list runs: %v\n", err)
				return 1
			}
			if len(runs) == 0 {
				continue
			}
			if runs[len(runs)-1].State == review.StatePending {
				summary.pendingRuns++
			} else {
				summary.terminalRuns++
			}
		}
	}

	deliveries, err := pgStore.ListDeliveries(ctx)
	if err != nil {
		printf(stderr, "diffotter: list deliveries: %v\n", err)
		return 1
	}
	for _, d := range deliveries {
		var raw struct {
			Action       string `json:"action"`
			Installation *struct {
				ID int64 `json:"id"`
			} `json:"installation"`
		}
		if err := json.Unmarshal(d.Body, &raw); err != nil || raw.Installation == nil || raw.Installation.ID == 0 {
			continue
		}
		summary := byID[raw.Installation.ID]
		if summary == nil {
			continue
		}
		summary.events++
		summary.lastEvent = d.Event
		summary.lastAction = raw.Action
		summary.lastAt = d.CreatedAt.Format("2006-01-02T15:04:05Z")
	}

	ids := make([]int64, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		s := byID[id]
		selections := make([]string, 0, len(s.selections))
		for sel := range s.selections {
			selections = append(selections, sel)
		}
		sort.Strings(selections)
		sort.Strings(s.repositories)
		write(stdout, fmt.Sprintf("installation %d repos=%d (%s) selection=%s events=%d last_event=%s last_action=%s last_at=%s snapshots=%d runs_pending=%d runs_terminal=%d",
			s.id, len(s.repositories), strings.Join(s.repositories, ","), strings.Join(selections, ","),
			s.events, emptyDash(s.lastEvent), emptyDash(s.lastAction), emptyDash(s.lastAt),
			s.snapshotCount, s.pendingRuns, s.terminalRuns))
	}
	write(stdout, fmt.Sprintf("diffotter: processed %d installations", len(ids)))
	return 0
}

func emptyDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
