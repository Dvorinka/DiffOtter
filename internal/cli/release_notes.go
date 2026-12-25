package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/impact"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printReleaseNotesUsage(w io.Writer) {
	write(w,
		"Usage: diffotter release-notes --from <tag> --to <tag> [--repo <path>] [--dsn <dsn>] [--format text|markdown|json]",
		"",
		"Write deterministic release notes for the commit range between two",
		"local Git tags. The worktree and index are never modified.",
		"",
		"Commits in from..to are grouped into features, fixes, performance,",
		"docs, tests, refactors/chores and other by conventional commit prefix",
		"when present (otherwise other), each linked to its commit hash and",
		"subject in chronological then hash order. No author identities are",
		"read and no per-developer ranking or aggregation is produced.",
		"Migration files under internal/store/migrations touched in the range",
		"are listed with the commit and status that touched each.",
		"",
		"With --dsn (or a DSN in the operator config), open findings stored in",
		"Postgres whose snapshot head commit is in the range are included:",
		"findings whose disposition is neither dismissed nor resolved",
		"(untriaged, open or accepted). Messages are truncated, only the first",
		"evidence path is shown, at most 200 findings are listed, and no source",
		"text or secrets are emitted. Without a DSN the findings section is",
		"explicitly reported as not included. A configured DSN that fails to",
		"read exits 1 rather than degrading silently.",
		"",
		"Output is deterministic: no generation timestamps, sorted lists,",
		"stable JSON schemaVersion 1, so repeated runs over unchanged tags are",
		"byte-identical. --repo defaults to the current directory; --format",
		"defaults to text. Exit codes: 0 notes written, 1 a Git or store",
		"operation failed, 2 invalid input (bad flags, unknown tag, from not an",
		"ancestor of to, not a Git work tree).",
	)
}

func runReleaseNotes(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("release-notes", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printReleaseNotesUsage(stderr) }
	from := fs.String("from", "", "")
	to := fs.String("to", "", "")
	repo := fs.String("repo", "", "")
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	format := fs.String("format", "text", "")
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
	formatValue := strings.ToLower(strings.TrimSpace(*format))
	if formatValue != "text" && formatValue != "markdown" && formatValue != "json" {
		printf(stderr, "diffotter: unsupported format %q: want text, markdown or json\n", formatValue)
		return 2
	}
	fromValue := strings.TrimSpace(*from)
	toValue := strings.TrimSpace(*to)
	if fromValue == "" || toValue == "" {
		write(stderr, "diffotter: --from and --to are required")
		return 2
	}

	repoValue := strings.TrimSpace(*repo)
	if repoValue == "" {
		repoValue = "."
	}
	abs, err := filepath.Abs(repoValue)
	if err != nil {
		printf(stderr, "diffotter: resolve repo path: %v\n", err)
		return 2
	}
	g := impact.Git{Dir: abs}
	if err := g.RequireRepository(); err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}

	notes, err := impact.BuildReleaseNotes(g, abs, fromValue, toValue)
	if err != nil {
		if errors.Is(err, impact.ErrInvalidInput) {
			printf(stderr, "diffotter: %v\n", err)
			return 2
		}
		printf(stderr, "diffotter: release notes failed: %v\n", err)
		return 1
	}

	// Resolve the DSN: explicit flag, then operator config. No DSN means the
	// findings section is explicitly not included.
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
		notes.OpenFindings = impact.OpenFindings{
			Included: false,
			Reason:   "no --dsn provided and no DSN in the operator config",
			Findings: []impact.FindingNote{},
		}
	} else {
		pgStore, err := postgres.Open(dsnValue)
		if err != nil {
			printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, dsnValue))
			return 1
		}
		defer func() { _ = pgStore.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		headSHAs := map[string]bool{}
		entries, err := g.LogRange(notes.From.SHA, notes.To.SHA, "", false)
		if err != nil {
			printf(stderr, "diffotter: list range commits: %v\n", err)
			return 1
		}
		for _, e := range entries {
			headSHAs[e.SHA] = true
		}
		findings, truncated, err := impact.CollectOpenFindings(ctx, pgStore, headSHAs)
		if err != nil {
			printf(stderr, "diffotter: read open findings: %s\n", redactedDSNError(err, dsnValue))
			return 1
		}
		notes.OpenFindings = impact.OpenFindings{
			Included:   true,
			Definition: impact.OpenFindingsDefinition,
			Truncated:  truncated,
			Findings:   findings,
		}
	}

	switch formatValue {
	case "json":
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(notes); err != nil {
			printf(stderr, "diffotter: write json: %v\n", err)
			return 1
		}
	case "markdown":
		if _, err := io.WriteString(stdout, impact.RenderNotesMarkdown(notes)); err != nil {
			printf(stderr, "diffotter: write markdown: %v\n", err)
			return 1
		}
	default:
		if _, err := io.WriteString(stdout, impact.RenderNotesText(notes)); err != nil {
			printf(stderr, "diffotter: write text: %v\n", err)
			return 1
		}
	}
	return 0
}
