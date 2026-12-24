package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/handoff"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printHandoffUsage(w io.Writer) {
	write(w,
		"Usage: diffotter handoff <export|verify> [options]",
		"",
		"Supervised handoff bundles for coding agents. DiffOtter never runs an",
		"agent and never applies a patch; the bundle is data for a human-",
		"supervised coding agent.",
		"",
		"Subcommands:",
		"  export   Bundle accepted findings, exact head/base, evidence and the",
		"           remediation brief into a checksummed JSON handoff file",
		"  verify   Validate a bundle's format, checksum and head freshness",
		"",
		`Run "diffotter handoff export --help" or "diffotter handoff verify --help" for options.`,
	)
}

func printHandoffExportUsage(w io.Writer) {
	write(w,
		"Usage: diffotter handoff export --run <run-id> --dsn <dsn> [--output <path>] [--format json]",
		"",
		"Bundle only the accepted findings of one completed run, the exact",
		"base/head SHAs, repository identity, snapshot/run/policy identity,",
		"evidence anchors and the remediation brief into a deterministic JSON",
		"file with a SHA-256 integrity digest over the payload.",
		"",
		"The export refuses runs that are not completed, snapshots that are",
		"incomplete or lack an exact head, and runs with no accepted findings,",
		"so an incomplete or non-current review never silently exports a clean-",
		"looking handoff. The bundle is bounded (256 KiB, 100 findings).",
		"",
		"--output defaults to stdout. --format accepts only json.",
		"Exit codes: 0 exported, 1 refused (no accepted findings, stale or",
		"incomplete run, store read failed), 2 invalid input or configuration.",
	)
}

func printHandoffVerifyUsage(w io.Writer) {
	write(w,
		"Usage: diffotter handoff verify <file> [--head <sha> | --repo <path> | --dsn <dsn>] [--format text|json]",
		"",
		"Validate a handoff bundle's format and SHA-256 integrity digest, then",
		"refuse it when the head has moved, the bundle is stale, tampered,",
		"malformed, or names a different repository.",
		"",
		"Current-head precedence (first match wins):",
		"  1. --head <sha>        explicit expected current head",
		"  2. --repo <path>       local git checkout; HEAD is resolved read-only",
		"  3. --dsn <dsn>         latest stored snapshot head for the bundle's",
		"                         repository in Postgres",
		"When no current head source can be established the verification fails",
		"closed rather than claiming freshness.",
		"",
		"--repo also checks the repository identity when the checkout has a",
		"remote whose owner/name matches the bundle. --dsn resolves the",
		"repository from the bundle's fullName.",
		"",
		"Exit codes: 0 verified fresh, 1 refused (stale, tampered, invalid,",
		"repository mismatch, no current head), 2 invalid input or configuration.",
	)
}

func runHandoff(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printHandoffUsage(stderr)
		return 2
	}
	switch args[0] {
	case "export":
		return runHandoffExport(args[1:], stdout, stderr)
	case "verify":
		return runHandoffVerify(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printHandoffUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown handoff subcommand %q\n", args[0])
		printHandoffUsage(stderr)
		return 2
	}
}

func runHandoffExport(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("handoff export", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printHandoffExportUsage(stderr) }
	runID := fs.String("run", "", "")
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	output := fs.String("output", "", "")
	format := fs.String("format", "json", "")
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
	runIDValue := strings.TrimSpace(*runID)
	if runIDValue == "" {
		write(stderr, "diffotter: --run is required")
		return 2
	}
	formatValue := strings.ToLower(strings.TrimSpace(*format))
	if formatValue != "json" {
		printf(stderr, "diffotter: unsupported format %q: want json\n", formatValue)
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
	auditEvent := &store.AuditEvent{
		Action: "export.handoff", TargetType: "run", TargetID: runIDValue,
		Outcome: store.AuditOutcomeFailure, Detail: map[string]string{"format": "json"},
	}
	defer func() { appendCLIAudit(context.Background(), pgStore, auditEvent) }()

	ctx := context.Background()
	run, err := pgStore.GetRun(ctx, store.ID(runIDValue))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			printf(stderr, "diffotter: run %q not found\n", runIDValue)
		} else {
			printf(stderr, "diffotter: get run: %s\n", redactedDSNError(err, dsnValue))
		}
		return 1
	}
	snap, err := pgStore.GetSnapshot(ctx, run.SnapshotID)
	if err != nil {
		printf(stderr, "diffotter: get snapshot: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	repo, err := pgStore.GetRepository(ctx, snap.RepositoryID)
	if err != nil {
		printf(stderr, "diffotter: get repository: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}
	auditEvent.WorkspaceID = repo.WorkspaceID
	auditEvent.Detail["repository"] = repo.FullName
	findings, err := pgStore.ListFindings(ctx, run.ID)
	if err != nil {
		printf(stderr, "diffotter: list findings: %s\n", redactedDSNError(err, dsnValue))
		return 1
	}

	bundle, err := handoff.Build(handoff.BuildInput{
		Repository: repo,
		Snapshot:   snap,
		Run:        run,
		Findings:   findings,
		Patch:      snap.Patch,
		Version:    Version,
	})
	if err != nil {
		switch {
		case errors.Is(err, handoff.ErrNoAcceptedFindings):
			printf(stderr, "diffotter: run %s has no accepted findings to hand off\n", runIDValue)
		case errors.Is(err, handoff.ErrRunNotCurrent):
			printf(stderr, "diffotter: run %s state=%s is not completed\n", runIDValue, run.State)
		case errors.Is(err, handoff.ErrSnapshotIncomplete):
			printf(stderr, "diffotter: snapshot %s is incomplete: %v\n", snap.ID, snap.IncompleteReasons)
		case errors.Is(err, handoff.ErrMissingHead):
			printf(stderr, "diffotter: snapshot %s has no exact head SHA\n", snap.ID)
		default:
			printf(stderr, "diffotter: build handoff: %v\n", err)
		}
		return 1
	}

	raw, err := handoff.Encode(bundle)
	if err != nil {
		printf(stderr, "diffotter: encode handoff: %v\n", err)
		return 1
	}
	outPath := strings.TrimSpace(*output)
	if outPath == "" || outPath == "-" {
		if _, err := stdout.Write(raw); err != nil {
			printf(stderr, "diffotter: write stdout: %v\n", err)
			return 1
		}
		auditEvent.Outcome = store.AuditOutcomeSuccess
		auditEvent.Detail["count"] = fmt.Sprintf("%d", len(bundle.Findings))
		return 0
	}
	if err := os.WriteFile(outPath, raw, 0o600); err != nil {
		printf(stderr, "diffotter: write %s: %v\n", outPath, err)
		return 1
	}
	printf(stderr, "diffotter: wrote handoff for run %s (head %s, %d findings) to %s\n",
		runIDValue, shortSHA(bundle.Snapshot.Head), len(bundle.Findings), outPath)
	auditEvent.Outcome = store.AuditOutcomeSuccess
	auditEvent.Detail["count"] = fmt.Sprintf("%d", len(bundle.Findings))
	return 0
}

func runHandoffVerify(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("handoff verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printHandoffVerifyUsage(stderr) }
	head := fs.String("head", "", "")
	repoPath := fs.String("repo", "", "")
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	format := fs.String("format", "text", "")
	if err := fs.Parse(reorderFlagArgs(args, map[string]bool{
		"head": true, "repo": true, "dsn": true, "config": true, "format": true,
	})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		write(stderr, "diffotter: handoff verify requires exactly one <file>")
		return 2
	}
	filePath := strings.TrimSpace(fs.Arg(0))
	if filePath == "" {
		write(stderr, "diffotter: <file> must be non-empty")
		return 2
	}
	formatValue := strings.ToLower(strings.TrimSpace(*format))
	if formatValue != "text" && formatValue != "json" {
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", formatValue)
		return 2
	}

	raw, err := os.ReadFile(filePath)
	if err != nil {
		printf(stderr, "diffotter: read %s: %v\n", filePath, err)
		return 2
	}
	bundle, err := handoff.Decode(raw)
	if err != nil {
		res := handoff.VerifyResult{
			OK:     false,
			Status: "invalid",
			Detail: err.Error(),
		}
		return writeVerifyResult(res, formatValue, stdout, stderr)
	}

	// Resolve the current head by precedence: --head, --repo, --dsn.
	var currentHead, currentRepo string
	headValue := strings.TrimSpace(*head)
	repoValue := strings.TrimSpace(*repoPath)
	dsnValue := strings.TrimSpace(*dsn)

	switch {
	case headValue != "":
		currentHead = headValue
		if repoValue != "" {
			currentRepo = resolveRepoIdentity(repoValue, stderr)
		}
	case repoValue != "":
		currentHead, currentRepo = resolveLocalGitHead(repoValue, stderr)
		if currentHead == "" {
			res := handoff.VerifyResult{
				OK:               false,
				Status:           "no_current_head",
				Detail:           fmt.Sprintf("cannot resolve HEAD in %s", repoValue),
				BundleHead:       bundle.Snapshot.Head,
				BundleRepository: bundle.Repository.FullName,
			}
			return writeVerifyResult(res, formatValue, stdout, stderr)
		}
	case dsnValue != "":
		if dsnValue == "" {
			opCfg, cfgErr := configstore.LoadEffective(strings.TrimSpace(*configPath))
			if cfgErr != nil {
				printf(stderr, "diffotter: %v\n", cfgErr)
				return 2
			}
			dsnValue = strings.TrimSpace(opCfg.DSN)
		}
		if dsnValue == "" {
			write(stderr, "diffotter: --dsn is required when neither --head nor --repo is given")
			return 2
		}
		currentHead, currentRepo = resolveDBLatestHead(dsnValue, bundle.Repository.FullName, stderr)
		if currentHead == "" {
			res := handoff.VerifyResult{
				OK:               false,
				Status:           "no_current_head",
				Detail:           fmt.Sprintf("no stored snapshot found for repository %s", bundle.Repository.FullName),
				BundleHead:       bundle.Snapshot.Head,
				BundleRepository: bundle.Repository.FullName,
			}
			return writeVerifyResult(res, formatValue, stdout, stderr)
		}
	default:
		// Try operator config DSN as a fallback before failing closed.
		opCfg, cfgErr := configstore.LoadEffective(strings.TrimSpace(*configPath))
		if cfgErr == nil && strings.TrimSpace(opCfg.DSN) != "" {
			dsnValue = strings.TrimSpace(opCfg.DSN)
			currentHead, currentRepo = resolveDBLatestHead(dsnValue, bundle.Repository.FullName, stderr)
		}
		if currentHead == "" {
			res := handoff.VerifyResult{
				OK:               false,
				Status:           "no_current_head",
				Detail:           "no current head source established; pass --head, --repo or --dsn",
				BundleHead:       bundle.Snapshot.Head,
				BundleRepository: bundle.Repository.FullName,
			}
			return writeVerifyResult(res, formatValue, stdout, stderr)
		}
	}

	res := handoff.Verify(bundle, currentHead, currentRepo)
	return writeVerifyResult(res, formatValue, stdout, stderr)
}

func writeVerifyResult(res handoff.VerifyResult, format string, stdout, stderr io.Writer) int {
	if format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			printf(stderr, "diffotter: write json: %v\n", err)
			return 1
		}
	} else {
		status := res.Status
		if res.OK {
			status = "verified"
		}
		write(stdout, fmt.Sprintf("status: %s", status))
		write(stdout, fmt.Sprintf("detail: %s", res.Detail))
		if res.BundleHead != "" {
			write(stdout, fmt.Sprintf("bundle head: %s", res.BundleHead))
		}
		if res.CurrentHead != "" {
			write(stdout, fmt.Sprintf("current head: %s", res.CurrentHead))
		}
		if res.BundleRepository != "" {
			write(stdout, fmt.Sprintf("repository: %s", res.BundleRepository))
		}
	}
	if res.OK {
		return 0
	}
	return 1
}

// resolveLocalGitHead reads HEAD from a local git checkout without modifying
// it. It returns the head SHA and, when a remote origin URL names a
// recognizable owner/repo, the repository full name.
func resolveLocalGitHead(repoPath string, stderr io.Writer) (head, repoFullName string) {
	cmd := exec.Command("git", "-C", repoPath, "rev-parse", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		printf(stderr, "diffotter: git rev-parse HEAD in %s: %v\n", repoPath, err)
		return "", ""
	}
	head = strings.TrimSpace(string(out))

	remoteCmd := exec.Command("git", "-C", repoPath, "remote", "get-url", "origin")
	remoteOut, err := remoteCmd.Output()
	if err == nil {
		repoFullName = parseRepoFromURL(strings.TrimSpace(string(remoteOut)))
	}
	return head, repoFullName
}

// resolveRepoIdentity returns just the repository identity from a local
// checkout, used when --head is explicit but --repo also names a checkout.
func resolveRepoIdentity(repoPath string, stderr io.Writer) string {
	remoteCmd := exec.Command("git", "-C", repoPath, "remote", "get-url", "origin")
	remoteOut, err := remoteCmd.Output()
	if err != nil {
		return ""
	}
	return parseRepoFromURL(strings.TrimSpace(string(remoteOut)))
}

// parseRepoFromURL extracts owner/repo from common git remote URL shapes.
func parseRepoFromURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// git@host:owner/repo.git
	if strings.HasPrefix(raw, "git@") {
		if idx := strings.Index(raw, ":"); idx >= 0 {
			path := strings.TrimSuffix(raw[idx+1:], ".git")
			return path
		}
	}
	// https://host/owner/repo.git or ssh://git@host/owner/repo.git
	if idx := strings.Index(raw, "://"); idx >= 0 {
		rest := raw[idx+3:]
		if slash := strings.Index(rest, "/"); slash >= 0 {
			path := strings.TrimSuffix(rest[slash+1:], ".git")
			return path
		}
	}
	// owner/repo (already short)
	path := strings.TrimSuffix(raw, ".git")
	if strings.Count(path, "/") == 1 {
		return path
	}
	return ""
}

// resolveDBLatestHead finds the latest stored snapshot head for a repository
// full name in Postgres.
func resolveDBLatestHead(dsn, repoFullName string, stderr io.Writer) (head, repoIdentity string) {
	pgStore, err := postgres.Open(dsn)
	if err != nil {
		printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, dsn))
		return "", ""
	}
	defer func() { _ = pgStore.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	repo, err := pgStore.FindRepository(ctx, splitOwner(repoFullName), splitName(repoFullName))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			printf(stderr, "diffotter: find repository %s: %s\n", repoFullName, redactedDSNError(err, dsn))
		}
		return "", ""
	}
	snapshots, err := pgStore.ListSnapshots(ctx, repo.ID)
	if err != nil {
		printf(stderr, "diffotter: list snapshots: %s\n", redactedDSNError(err, dsn))
		return "", ""
	}
	if len(snapshots) == 0 {
		return "", repo.FullName
	}
	// ListSnapshots returns newest first; take the first complete snapshot
	// with an exact head, failing closed if none qualifies.
	for _, s := range snapshots {
		if s.Complete && strings.TrimSpace(s.Head) != "" {
			return s.Head, repo.FullName
		}
	}
	return "", repo.FullName
}

func splitOwner(fullName string) string {
	parts := strings.SplitN(fullName, "/", 2)
	if len(parts) != 2 {
		return fullName
	}
	return parts[0]
}

func splitName(fullName string) string {
	parts := strings.SplitN(fullName, "/", 2)
	if len(parts) != 2 {
		return ""
	}
	return parts[1]
}
