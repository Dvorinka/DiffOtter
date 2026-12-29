package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	hookStartMarker = "# >>> diffotter hook >>>"
	hookEndMarker   = "# <<< diffotter hook <<<"
)

var managedHooks = []string{"pre-commit", "pre-push"}

func hookBlock(name, failOn string) []string {
	failFlag := ""
	if failOn != "" {
		failFlag = " --fail-on " + failOn
	}
	switch name {
	case "pre-commit":
		return []string{
			hookStartMarker,
			"# Managed by diffotter hook. Changes inside this block are replaced on install.",
			"diffotter review --staged" + failFlag + " --quiet || exit $?",
			hookEndMarker,
		}
	default:
		return []string{
			hookStartMarker,
			"# Managed by diffotter hook. Changes inside this block are replaced on install.",
			`base="$(git rev-parse --abbrev-ref --symbolic-full-name @{u} 2>/dev/null || git rev-parse --verify -q HEAD~1 2>/dev/null || true)"`,
			`if [ -n "$base" ]; then`,
			`  diffotter review --base "$base"` + failFlag + ` --quiet || exit $?`,
			`fi`,
			hookEndMarker,
		}
	}
}

func printHookUsage(w io.Writer) {
	write(w,
		"Usage: diffotter hook <install|uninstall|status> [options]",
		"",
		"Manage idempotent, marker-delimited offline Git hooks for local review.",
		"Hooks run `diffotter review` without any model or network provider.",
		"",
		"Subcommands:",
		"  install    Install or update the managed hook block",
		"  uninstall  Remove the managed hook block",
		"  status     Report whether each hook is installed, missing, or foreign",
		"",
		"Options:",
		"  --repo <path>          Git checkout to manage (default current directory)",
		"  --hook <name>          pre-commit, pre-push, or comma-separated list (default both)",
		"  --fail-on <severity>   With install, pass --fail-on (none, info, warning, or error) to diffotter review",
		"  --force                With install, append to an existing foreign hook instead of refusing",
		"",
		"Foreign hooks without DiffOtter markers are never overwritten unless --force is given;",
		"--force preserves the existing hook body and appends the managed block.",
		"Status exits 0 when every requested hook is installed and 1 otherwise.",
		"Exit codes: 0 success, 1 refused or not installed, 2 invalid input.",
	)
}

func runHook(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printHookUsage(stderr)
		return 2
	}
	switch args[0] {
	case "install":
		return runHookAction("install", args[1:], stdout, stderr)
	case "uninstall":
		return runHookAction("uninstall", args[1:], stdout, stderr)
	case "status":
		return runHookAction("status", args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printHookUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown hook subcommand %q\n", args[0])
		printHookUsage(stderr)
		return 2
	}
}

func parseHookSelection(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return append([]string(nil), managedHooks...), nil
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		name := strings.TrimSpace(part)
		if name != "pre-commit" && name != "pre-push" {
			return nil, fmt.Errorf("unsupported hook %q (want pre-commit or pre-push)", name)
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no hook selected")
	}
	return out, nil
}

func runHookAction(action string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("hook "+action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printHookUsage(stderr) }
	repo := fs.String("repo", ".", "")
	hookSel := fs.String("hook", "", "")
	failOn := fs.String("fail-on", "", "")
	force := fs.Bool("force", false, "")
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
	if action != "install" && *force {
		write(stderr, "diffotter: --force is only valid with install")
		return 2
	}
	failOnSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "fail-on" {
			failOnSet = true
		}
	})
	if action != "install" && failOnSet {
		write(stderr, "diffotter: --fail-on is only valid with install")
		return 2
	}
	failOnValue := strings.ToLower(strings.TrimSpace(*failOn))
	if failOnSet {
		switch failOnValue {
		case "none", "info", "warning", "error":
		default:
			printf(stderr, "diffotter: unsupported --fail-on %q (want none, info, warning, or error)\n", *failOn)
			return 2
		}
	}
	hooks, err := parseHookSelection(*hookSel)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	dir, err := resolveHooksDir(*repo)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}

	switch action {
	case "install":
		if err := os.MkdirAll(dir, 0o755); err != nil {
			printf(stderr, "diffotter: create hooks directory: %v\n", err)
			return 1
		}
		for _, name := range hooks {
			status, err := installHook(filepath.Join(dir, name), name, failOnValue, *force)
			if err != nil {
				printf(stderr, "diffotter: %s: %v\n", name, err)
				return 1
			}
			printf(stdout, "%s: %s\n", name, status)
		}
		return 0
	case "uninstall":
		for _, name := range hooks {
			status, err := uninstallHook(filepath.Join(dir, name))
			if err != nil {
				printf(stderr, "diffotter: %s: %v\n", name, err)
				return 1
			}
			printf(stdout, "%s: %s\n", name, status)
		}
		return 0
	default:
		code := 0
		for _, name := range hooks {
			status, err := hookStatus(filepath.Join(dir, name))
			if err != nil {
				printf(stderr, "diffotter: %s: %v\n", name, err)
				return 1
			}
			printf(stdout, "%s: %s\n", name, status)
			if status != "installed" {
				code = 1
			}
		}
		return code
	}
}

func resolveHooksDir(repo string) (string, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		repo = "."
	}
	abs, err := filepath.Abs(repo)
	if err != nil {
		return "", fmt.Errorf("resolve repository path: %w", err)
	}
	// Respect core.hooksPath when configured; otherwise use the common git dir.
	if out, err := exec.Command("git", "-C", abs, "config", "--get", "core.hooksPath").Output(); err == nil {
		hooksPath := strings.TrimSpace(string(out))
		if hooksPath != "" {
			if !filepath.IsAbs(hooksPath) {
				hooksPath = filepath.Join(abs, hooksPath)
			}
			return hooksPath, nil
		}
	}
	out, err := exec.Command("git", "-C", abs, "rev-parse", "--git-common-dir").Output()
	if err != nil {
		return "", errors.New("not a Git repository")
	}
	common := strings.TrimSpace(string(out))
	if common == "" {
		return "", errors.New("not a Git repository")
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(abs, common)
	}
	return filepath.Join(common, "hooks"), nil
}

func readHookLines(path string) (lines []string, exists bool, mode os.FileMode, err error) {
	info, lerr := os.Lstat(path)
	if errors.Is(lerr, os.ErrNotExist) {
		return nil, false, 0o755, nil
	}
	if lerr != nil {
		return nil, false, 0, lerr
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, false, 0, errors.New("refusing to modify symlink hook")
	}
	if info.IsDir() {
		return nil, false, 0, errors.New("hook path is a directory")
	}
	data, rerr := os.ReadFile(path)
	if rerr != nil {
		return nil, false, 0, rerr
	}
	raw := strings.ReplaceAll(string(data), "\r\n", "\n")
	raw = strings.TrimSuffix(raw, "\n")
	if raw == "" {
		return []string{}, true, info.Mode().Perm(), nil
	}
	return strings.Split(raw, "\n"), true, info.Mode().Perm(), nil
}

// findManagedBlock returns the inclusive start and end line indexes of the
// managed block. found is false when neither marker exists; malformed is true
// when only one marker exists or they are out of order.
func findManagedBlock(lines []string) (start, end int, state string) {
	start, end = -1, -1
	startCount, endCount := 0, 0
	for i, line := range lines {
		switch strings.TrimSpace(line) {
		case hookStartMarker:
			startCount++
			if start == -1 {
				start = i
			}
		case hookEndMarker:
			endCount++
			end = i
		}
	}
	if start == -1 && end == -1 {
		return -1, -1, "none"
	}
	if startCount != 1 || endCount != 1 || start > end {
		return -1, -1, "malformed"
	}
	return start, end, "found"
}

func writeHookFile(path string, lines []string, mode os.FileMode) error {
	content := strings.Join(lines, "\n") + "\n"
	if mode == 0 {
		mode = 0o755
	}
	mode |= 0o111
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".diffotter-hook-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(mode.Perm()); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

func installHook(path, name, failOn string, force bool) (string, error) {
	lines, exists, mode, err := readHookLines(path)
	if err != nil {
		return "", err
	}
	block := hookBlock(name, failOn)
	if !exists {
		return "installed", writeHookFile(path, append([]string{"#!/bin/sh"}, block...), 0o755)
	}
	start, end, state := findManagedBlock(lines)
	switch state {
	case "found":
		updated := append([]string{}, lines[:start]...)
		updated = append(updated, block...)
		updated = append(updated, lines[end+1:]...)
		if err := writeHookFile(path, updated, mode); err != nil {
			return "", err
		}
		return "updated", nil
	case "malformed":
		return "", errors.New("hook contains a malformed diffotter marker; fix or remove it first")
	default: // foreign hook
		if !force {
			return "", errors.New("existing foreign hook is not managed by diffotter; re-run with --force to append the managed block")
		}
		updated := append([]string{}, lines...)
		if len(updated) == 0 || !strings.HasPrefix(updated[0], "#!") {
			updated = append([]string{"#!/bin/sh"}, updated...)
		}
		updated = append(updated, block...)
		if err := writeHookFile(path, updated, mode); err != nil {
			return "", err
		}
		return "appended", nil
	}
}

func uninstallHook(path string) (string, error) {
	lines, exists, mode, err := readHookLines(path)
	if err != nil {
		return "", err
	}
	if !exists {
		return "not installed", nil
	}
	start, end, state := findManagedBlock(lines)
	if state != "found" {
		return "unchanged (no diffotter block)", nil
	}
	remaining := append([]string{}, lines[:start]...)
	remaining = append(remaining, lines[end+1:]...)
	keep := false
	for _, line := range remaining {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#!") {
			continue
		}
		keep = true
		break
	}
	if !keep {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		return "uninstalled", nil
	}
	if err := writeHookFile(path, remaining, mode); err != nil {
		return "", err
	}
	return "uninstalled (other hook content preserved)", nil
}

func hookStatus(path string) (string, error) {
	lines, exists, _, err := readHookLines(path)
	if err != nil {
		return "", err
	}
	if !exists {
		return "not installed", nil
	}
	_, _, state := findManagedBlock(lines)
	switch state {
	case "found":
		return "installed", nil
	case "malformed":
		return "malformed", nil
	default:
		return "foreign hook", nil
	}
}
