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
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printInstallationsUsage(w io.Writer) {
	write(w,
		"Usage: diffotter installations --dsn <dsn>",
		"",
		"List GitHub App installations reconciled by `worker --dsn` in the shadow",
		"workspace: account/access state, repository selection, recorded permission",
		"health (metadata, contents and pull_requests must be read or write),",
		"repositories with active/inactive counts, stored delivery event counts with",
		"the last event seen, last success/error and snapshot counts. Read-only; no",
		"GitHub API calls are made and token scope is not re-validated, so health",
		"reflects the last installation event and can be stale. Exit codes: 0",
		"listed, 1 a store read failed, 2 invalid input or configuration.",
	)
}

type installationSummary struct {
	id                   int64
	account              string
	access               string
	selection            string
	permissions          string
	repositories         []string
	activeRepositories   int
	inactiveRepositories int
	events               int
	lastEvent            string
	lastAction           string
	lastAt               string
	lastSuccess          string
	lastError            string
	snapshotCount        int
	pendingRuns          int
	terminalRuns         int
}

func installationPermissionHealth(permissions map[string]string) string {
	if len(permissions) == 0 {
		return "unknown"
	}
	for _, name := range []string{"metadata", "contents", "pull_requests"} {
		if value := permissions[name]; value != "read" && value != "write" {
			return "missing:" + name
		}
	}
	return "ok"
}

func formatTime(value *time.Time) string {
	if value == nil {
		return "-"
	}
	return value.Format(time.RFC3339)
}

func runInstallations(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("installations", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printInstallationsUsage(stderr) }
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
		write(stdout, "diffotter: processed 0 installations")
		return 0
	}
	installations, err := pgStore.ListInstallations(ctx)
	if err != nil {
		printf(stderr, "diffotter: list installations: %v\n", err)
		return 1
	}
	repos, err := pgStore.ListRepositories(ctx, shadow.ID)
	if err != nil {
		printf(stderr, "diffotter: list repositories: %v\n", err)
		return 1
	}

	byID := make(map[int64]*installationSummary, len(installations))
	for _, installation := range installations {
		byID[installation.ID] = &installationSummary{
			id:          installation.ID,
			account:     installation.AccountLogin,
			access:      installation.AccessState,
			selection:   installation.RepositorySelection,
			permissions: installationPermissionHealth(installation.Permissions),
			lastSuccess: formatTime(installation.LastSuccessAt),
			lastError:   installation.LastError,
		}
	}
	summaryFor := func(id int64) *installationSummary {
		summary := byID[id]
		if summary == nil {
			summary = &installationSummary{
				id:          id,
				account:     "-",
				access:      store.InstallationUnknown,
				selection:   "unknown",
				permissions: "unknown",
				lastSuccess: "-",
				lastError:   "-",
			}
			byID[id] = summary
		}
		return summary
	}
	for _, repo := range repos {
		summary := summaryFor(repo.InstallationID)
		summary.repositories = append(summary.repositories, repo.FullName)
		if repo.AccessState == store.RepositoryActive {
			summary.activeRepositories++
		} else {
			summary.inactiveRepositories++
		}
		snapshots, err := pgStore.ListSnapshotsMeta(ctx, repo.ID)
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
		summary := summaryFor(raw.Installation.ID)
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
		sort.Strings(s.repositories)
		write(stdout, fmt.Sprintf("installation %d account=%s access=%s selection=%s permissions=%s repos=%d (%s) active=%d inactive=%d events=%d last_event=%s last_action=%s last_at=%s last_success=%s last_error=%s snapshots=%d runs_pending=%d runs_terminal=%d",
			s.id, s.account, s.access, s.selection, s.permissions, len(s.repositories), strings.Join(s.repositories, ","),
			s.activeRepositories, s.inactiveRepositories, s.events,
			emptyDash(s.lastEvent), emptyDash(s.lastAction), emptyDash(s.lastAt),
			s.lastSuccess, emptyDash(s.lastError),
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
