package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/autoconfig"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

// resolveConfigRepo returns the repository root for config suggest/explain:
// the explicit --repo path, or the Git work tree containing the working
// directory.
func resolveConfigRepo(explicit string, stderr io.Writer) (string, int) {
	root := strings.TrimSpace(explicit)
	if root != "" {
		return root, 0
	}
	discovered, err := snapshot.RepoRoot(".")
	if err != nil {
		printf(stderr, "diffotter: not a git work tree; pass --repo <path>\n")
		return "", 2
	}
	return discovered, 0
}

func runConfigSuggest(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("config suggest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printConfigUsage(stderr) }
	repo := fs.String("repo", "", "")
	format := fs.String("format", "text", "")
	apply := fs.Bool("apply", false, "")
	confirm := fs.Bool("confirm", false, "")
	yes := fs.Bool("yes", false, "")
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
	switch *format {
	case "text", "json":
	default:
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	root, code := resolveConfigRepo(*repo, stderr)
	if code != 0 {
		return code
	}
	report, err := autoconfig.Suggest(root, autoconfig.DefaultOptions())
	if err != nil {
		printf(stderr, "diffotter: suggest: %v\n", err)
		return 2
	}
	if *format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if encErr := enc.Encode(report); encErr != nil {
			printf(stderr, "diffotter: encode suggestion report: %v\n", encErr)
			return 2
		}
	} else {
		write(stdout, renderSuggestText(report))
	}
	if !*apply {
		return 0
	}
	if !*confirm && !*yes {
		printf(stderr, "diffotter: --apply requires --confirm (or --yes); preview only, nothing written\n")
		return 2
	}
	rel, revision, err := autoconfig.Apply(root, report)
	if err != nil {
		printf(stderr, "diffotter: apply refused: %v\n", err)
		return 2
	}
	// Keep stdout machine-readable when --format json is requested: status
	// goes to stderr for both formats so scripts can parse the report alone.
	if *format == "json" {
		printf(stderr, "diffotter: wrote %s (revision %s)\n", rel, revision)
	} else {
		printf(stdout, "diffotter: wrote %s (revision %s)\n", rel, revision)
	}
	return 0
}

func runConfigExplain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("config explain", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printConfigUsage(stderr) }
	repo := fs.String("repo", "", "")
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
	switch *format {
	case "text", "json":
	default:
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	root, code := resolveConfigRepo(*repo, stderr)
	if code != 0 {
		return code
	}
	cfg, err := autoconfig.Explain(root)
	if err != nil {
		printf(stderr, "diffotter: explain: %v\n", err)
		return 2
	}
	if *format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if encErr := enc.Encode(cfg); encErr != nil {
			printf(stderr, "diffotter: encode explain report: %v\n", encErr)
			return 2
		}
	} else {
		write(stdout, renderExplainText(cfg))
	}
	if cfg.PolicyError != "" {
		return 2
	}
	return 0
}

func renderSuggestText(r *autoconfig.Report) string {
	var b strings.Builder
	b.WriteString("DiffOtter config suggestions (preview only; nothing written)\n")
	fmt.Fprintf(&b, "repository: %s\n", cleanText(r.RepoRoot))
	obs := r.Observation
	fmt.Fprintf(&b, "observed: languages %s; tests=%t (%s); ci=%t (%s); scanTruncated=%t\n",
		cleanText(languageSummaryText(obs)), obs.HasTests, cleanText(strings.Join(obs.TestFrameworks, ",")),
		obs.HasCI, cleanText(strings.Join(obs.CISystems, ",")), obs.ScanTruncated)
	if len(obs.GuidelineFiles) > 0 || obs.GuidelineFilesSkipped > 0 {
		b.WriteString("guideline files:\n")
		for _, gf := range obs.GuidelineFiles {
			if gf.Status == autoconfig.GuidelineStatusOK {
				fmt.Fprintf(&b, "  %s: ok (%d bytes, digest %s)\n", cleanText(gf.Path), gf.Bytes, cleanText(gf.Digest))
			} else {
				fmt.Fprintf(&b, "  %s: %s\n", cleanText(gf.Path), cleanText(gf.Reason))
			}
		}
		if obs.GuidelineFilesSkipped > 0 {
			fmt.Fprintf(&b, "  ... %d more not read (guideline file cap)\n", obs.GuidelineFilesSkipped)
		}
	}
	fmt.Fprintf(&b, "suggested profile: %s\n  reason: %s\n", cleanText(r.SuggestedProfile), cleanText(r.ProfileReason))
	if r.ExistingPolicyError != "" {
		fmt.Fprintf(&b, "existing policy error: %s\n", cleanText(r.ExistingPolicyError))
	} else if r.ExistingPolicyPath != "" {
		fmt.Fprintf(&b, "existing policy: %s (explicit settings win over suggestions)\n", cleanText(r.ExistingPolicyPath))
	}
	b.WriteString("settings:\n")
	for i, s := range r.Settings {
		fmt.Fprintf(&b, "  %d. %s = %s [%s]\n", i+1, cleanText(s.Setting), cleanText(s.Value), cleanText(s.Status))
		if s.ExistingValue != "" {
			fmt.Fprintf(&b, "     existing value kept: %s\n", cleanText(s.ExistingValue))
		}
		fmt.Fprintf(&b, "     source: %s\n", cleanText(s.Source))
		fmt.Fprintf(&b, "     why: %s\n", cleanText(s.Explanation))
	}
	b.WriteString("merged policy (preview, not written):\n")
	for _, line := range strings.Split(strings.TrimRight(r.MergedPolicyJSON, "\n"), "\n") {
		fmt.Fprintf(&b, "  %s\n", line)
	}
	if r.Explanation != nil {
		fmt.Fprintf(&b, "effective config now: profile %s (source %s), failOn %s (source %s), minSeverity %s (source %s)\n",
			displayProfile(r.Explanation.Profile), cleanText(r.Explanation.ProfileSource),
			cleanText(r.Explanation.FailOn), cleanText(r.Explanation.FailOnSource),
			cleanText(r.Explanation.MinSeverity), cleanText(r.Explanation.MinSeveritySource))
	}
	if r.NoOp {
		b.WriteString("result: no-op; the policy already matches the suggestions\n")
	} else {
		b.WriteString("result: changes available; re-run with --apply --confirm to write .diffotter.json\n")
	}
	return b.String()
}

func languageSummaryText(obs *autoconfig.Observation) string {
	parts := make([]string, 0, len(obs.Languages))
	for _, l := range obs.Languages {
		parts = append(parts, fmt.Sprintf("%s(%d)", l.Language, l.Files))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, " ")
}

func renderExplainText(cfg *autoconfig.EffectiveConfig) string {
	var b strings.Builder
	b.WriteString("DiffOtter effective config\n")
	fmt.Fprintf(&b, "repository: %s\n", cleanText(cfg.RepoRoot))
	if cfg.PolicyPath == "" {
		b.WriteString("policy file: none (built-in defaults)\n")
	} else {
		fmt.Fprintf(&b, "policy file: %s\n", cleanText(cfg.PolicyPath))
	}
	if cfg.PolicyError != "" {
		fmt.Fprintf(&b, "policy error: %s\n", cleanText(cfg.PolicyError))
	}
	exp := cfg.Explanation
	b.WriteString("layers (lowest to highest precedence):\n")
	for i, layer := range exp.Layers {
		fmt.Fprintf(&b, "  %d. %s:%s profile=%s failOn=%s minSeverity=%s suppressions=%d revision=%s\n",
			i+1, cleanText(layer.Scope), cleanText(layer.Source), displayProfile(layer.Profile),
			cleanText(layer.FailOn), cleanText(layer.MinSeverity), layer.SuppressionCount, cleanText(layer.Revision))
	}
	fmt.Fprintf(&b, "effective profile: %s (source: %s)\n", displayProfile(exp.Profile), cleanText(exp.ProfileSource))
	fmt.Fprintf(&b, "effective failOn: %s (source: %s)\n", cleanText(exp.FailOn), cleanText(exp.FailOnSource))
	fmt.Fprintf(&b, "effective minSeverity: %s (source: %s)\n", cleanText(exp.MinSeverity), cleanText(exp.MinSeveritySource))
	if len(exp.EffectiveSuppressions) > 0 {
		fmt.Fprintf(&b, "effective suppressions: %d\n", len(exp.EffectiveSuppressions))
		for i, s := range exp.EffectiveSuppressions {
			path := s.Path
			if path == "" {
				path = "*"
			}
			fmt.Fprintf(&b, "  %d. category=%s path=%s reason=%s (from %s:%s)\n",
				i+1, cleanText(s.Category), cleanText(path), cleanText(s.Reason), cleanText(s.Scope), cleanText(s.Source))
		}
	}
	return b.String()
}
