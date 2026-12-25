package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
	"github.com/Dvorinka/DiffOtter/internal/verify"
)

func printVerifyUsage(w io.Writer) {
	write(w,
		"Usage: diffotter verify suggest [--repo <path>] [--format text|json] [--output <path>] [--snapshot <id> [--dsn <dsn>]]",
		"       diffotter verify run --scenario <id> --config <path> [--repo <path>] [--format text|json] [--output <path>] [--allow-network] [--expect-head <sha>] [--base <ref>] [--snapshot <id> [--dsn <dsn>]]",
		"",
		"Opt-in local verification scenarios. DiffOtter never auto-loads scenario",
		"configuration from repository policy: the config file must be passed",
		"explicitly via --config so pull requests cannot inject commands.",
		"",
		"Subcommands:",
		"  suggest  Inspect the local repository layout deterministically (bounded",
		"           reads, no network, no execution) and emit suggested scenario",
		"           scaffolds with explicit command allowlist entries and reasons.",
		"           Never executes anything. Never writes unless --output is passed.",
		"           With --snapshot <id> [--dsn <dsn>], derives hints from stored",
		"           snapshot changed files; stale or missing snapshots are reported.",
		"  run      Execute ONLY the named configured scenario via exec with argv",
		"           passed directly (no shell), bounded timeout, per-stream output",
		"           caps, secret redaction, and deterministic pass/fail evidence",
		"           tied to exact base/head Git SHAs. HEAD is re-checked after the",
		"           run; if it moved the evidence is marked stale and never passes.",
		"",
		"Config schema (strict JSON, schemaVersion 1, <=64 KiB, unknown keys",
		"rejected):",
		"  allowedExecutables  explicit allowlist; each scenario argv[0] must match",
		"                      an entry exactly (default empty = deny all)",
		"  scenarios           id (^[a-z0-9][a-z0-9_-]{0,63}$, unique), title,",
		"                      argv (<=32 args, each <=2048 bytes, no shell),",
		"                      cwd (repository-relative, no absolute/.. /symlink",
		"                      escape), timeoutSeconds (default 60, max 300),",
		"                      maxOutputBytes (default 65536, max 1048576),",
		"                      network (default false; true requires --allow-network)",
		"",
		"Configured commands execute locally under operator control. DiffOtter",
		"itself performs no network calls; network=true requires --allow-network",
		"or is refused. The child inherits the operator environment; captured",
		"stdout/stderr and evidence are redacted for secret-like patterns and",
		"sensitive environment values.",
		"",
		"Exit codes: 0 scenario pass, 1 scenario fail/timeout/stale/error,",
		"2 invalid input or config. Incomplete or failed setup is always",
		"explicit, never clean.",
	)
}

func runVerify(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printVerifyUsage(stderr)
		return 2
	}
	switch args[0] {
	case "suggest":
		return runVerifySuggest(args[1:], stdout, stderr)
	case "run":
		return runVerifyRun(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printVerifyUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown verify subcommand %q\n", args[0])
		printVerifyUsage(stderr)
		return 2
	}
}

func runVerifySuggest(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("verify suggest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printVerifyUsage(stderr) }
	repo := fs.String("repo", "", "")
	format := fs.String("format", "text", "")
	output := fs.String("output", "", "")
	snapshotID := fs.String("snapshot", "", "")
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
	formatValue := strings.ToLower(strings.TrimSpace(*format))
	if formatValue != "text" && formatValue != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", formatValue)
		return 2
	}

	var changedFiles []string
	snapshotIDValue := strings.TrimSpace(*snapshotID)
	if snapshotIDValue != "" {
		dsnValue, ok := resolveRetentionDSN(*dsn, *configPath, stderr)
		if !ok {
			return 2
		}
		pgStore, err := postgres.Open(dsnValue)
		if err != nil {
			printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, dsnValue))
			return 1
		}
		defer func() { _ = pgStore.Close() }()
		ctx := context.Background()
		snap, err := pgStore.GetSnapshot(ctx, store.ID(snapshotIDValue))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				printf(stderr, "diffotter: snapshot %q not found\n", snapshotIDValue)
				return 1
			}
			printf(stderr, "diffotter: get snapshot: %s\n", redactedDSNError(err, dsnValue))
			return 1
		}
		if !snap.Complete {
			printf(stderr, "diffotter: snapshot %q is incomplete; refusing to derive hints from it\n", snapshotIDValue)
			return 1
		}
		g := verify.Git{Dir: strings.TrimSpace(*repo)}
		if strings.TrimSpace(*repo) == "" {
			g.Dir = "."
		}
		files, err := g.ChangedFiles(snap.Base, snap.Head)
		if err != nil {
			printf(stderr, "diffotter: read snapshot changed files: %v\n", err)
			return 1
		}
		changedFiles = files
	}

	report, err := verify.Suggest(verify.SuggestOptions{
		Repo:         strings.TrimSpace(*repo),
		SnapshotID:   snapshotIDValue,
		ChangedFiles: changedFiles,
	})
	if err != nil {
		if errors.Is(err, verify.ErrInvalidConfig) {
			printf(stderr, "diffotter: %v\n", err)
			return 2
		}
		printf(stderr, "diffotter: suggest failed: %v\n", err)
		return 1
	}

	var data []byte
	if formatValue == "json" {
		data, err = json.MarshalIndent(report, "", "  ")
		if err != nil {
			printf(stderr, "diffotter: encode json: %v\n", err)
			return 1
		}
		data = append(data, '\n')
	} else {
		data = []byte(verify.RenderSuggestText(report))
	}

	outputValue := strings.TrimSpace(*output)
	if outputValue != "" {
		if err := os.WriteFile(outputValue, data, 0o644); err != nil {
			printf(stderr, "diffotter: write output: %v\n", err)
			return 1
		}
		printf(stderr, "diffotter: suggestions written to %s (requires human review before use)\n", outputValue)
		return 0
	}
	if _, err := stdout.Write(data); err != nil {
		printf(stderr, "diffotter: write stdout: %v\n", err)
		return 1
	}
	if formatValue == "text" {
		write(stderr, "diffotter: preview only - no file written; pass --output to save for human review")
	}
	return 0
}

func runVerifyRun(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("verify run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printVerifyUsage(stderr) }
	scenarioID := fs.String("scenario", "", "")
	configPath := fs.String("config", "", "")
	repo := fs.String("repo", "", "")
	format := fs.String("format", "text", "")
	output := fs.String("output", "", "")
	allowNetwork := fs.Bool("allow-network", false, "")
	expectHead := fs.String("expect-head", "", "")
	base := fs.String("base", "", "")
	snapshotID := fs.String("snapshot", "", "")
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
	formatValue := strings.ToLower(strings.TrimSpace(*format))
	if formatValue != "text" && formatValue != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", formatValue)
		return 2
	}
	if strings.TrimSpace(*scenarioID) == "" {
		printf(stderr, "diffotter: --scenario is required\n")
		return 2
	}
	if strings.TrimSpace(*configPath) == "" {
		printf(stderr, "diffotter: --config is required (scenario config is never auto-loaded)\n")
		return 2
	}

	var snapshotBase, snapshotHead string
	snapshotIDValue := strings.TrimSpace(*snapshotID)
	if snapshotIDValue != "" {
		dsnValue, ok := resolveRetentionDSN(*dsn, *configPath, stderr)
		if !ok {
			return 2
		}
		pgStore, err := postgres.Open(dsnValue)
		if err != nil {
			printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, dsnValue))
			return 1
		}
		defer func() { _ = pgStore.Close() }()
		ctx := context.Background()
		snap, err := pgStore.GetSnapshot(ctx, store.ID(snapshotIDValue))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				printf(stderr, "diffotter: snapshot %q not found\n", snapshotIDValue)
				return 1
			}
			printf(stderr, "diffotter: get snapshot: %s\n", redactedDSNError(err, dsnValue))
			return 1
		}
		snapshotBase = snap.Base
		snapshotHead = snap.Head
	}

	evidence, err := verify.Run(context.Background(), verify.RunOptions{
		Repo:         strings.TrimSpace(*repo),
		ConfigPath:   strings.TrimSpace(*configPath),
		ScenarioID:   strings.TrimSpace(*scenarioID),
		Base:         strings.TrimSpace(*base),
		ExpectHead:   strings.TrimSpace(*expectHead),
		AllowNetwork: *allowNetwork,
		SnapshotID:   snapshotIDValue,
		SnapshotBase: snapshotBase,
		SnapshotHead: snapshotHead,
	})
	if err != nil {
		switch {
		case errors.Is(err, verify.ErrInvalidConfig),
			errors.Is(err, verify.ErrScenarioNotFound),
			errors.Is(err, verify.ErrNotAllowed):
			printf(stderr, "diffotter: %v\n", err)
			return 2
		case errors.Is(err, verify.ErrStaleHead):
			printf(stderr, "diffotter: %v\n", err)
			return 1
		default:
			printf(stderr, "diffotter: verify run failed: %v\n", err)
			return 1
		}
	}

	outputValue := strings.TrimSpace(*output)
	if outputValue != "" {
		if err := verify.WriteOutput(outputValue, evidence, formatValue); err != nil {
			printf(stderr, "diffotter: write output: %v\n", err)
			return 1
		}
	}

	if formatValue == "json" {
		if err := verify.WriteEvidence(stdout, evidence); err != nil {
			printf(stderr, "diffotter: write json: %v\n", err)
			return 1
		}
	} else {
		if _, err := io.WriteString(stdout, verify.RenderText(evidence)); err != nil {
			printf(stderr, "diffotter: write text: %v\n", err)
			return 1
		}
	}
	return verify.ExitCodeForEvidence(evidence)
}
