package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func printConfigUsage(w io.Writer) {
	write(w,
		"Usage: diffotter config validate [--config <path>] [--format text|json]",
		"       diffotter config suggest [--repo <path>] [--format text|json] [--apply --confirm]",
		"       diffotter config explain [--repo <path>] [--format text|json]",
		"",
		"Validate the local review policy and report effective settings with sources.",
		"Without --config, discovers .diffotter.json from the working directory up to",
		"the repository root. Unrecognized or disallowed keys are reported as errors.",
		"",
		"suggest inspects the repository read-only and previews deterministic",
		"suggestions (profile, path instructions, settings) with per-setting sources.",
		"Nothing is written unless --apply is given together with --confirm (or --yes).",
		"explain resolves the built-in and repository policy layers and reports the",
		"effective profile, failOn, and minSeverity with their sources.",
		"Exit codes: 0 success, 2 invalid policy, missing file, refused apply, or invalid input.",
	)
}

type policyReport struct {
	Valid             bool                  `json:"valid"`
	Source            string                `json:"source,omitempty"`
	PolicyRevision    string                `json:"policyRevision"`
	Profile           string                `json:"profile"`
	ProfileSource     string                `json:"profileSource"`
	FailOn            string                `json:"failOn"`
	FailOnSource      string                `json:"failOnSource"`
	MinSeverity       string                `json:"minSeverity"`
	MinSeveritySource string                `json:"minSeveritySource"`
	Suppressions      []policy.Suppression  `json:"suppressions"`
	Context           *policy.ContextPolicy `json:"context,omitempty"`
	Output            *policy.OutputPolicy  `json:"output,omitempty"`
	Errors            []string              `json:"errors"`
}

func runConfig(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printConfigUsage(stderr)
		return 2
	}
	switch args[0] {
	case "validate":
		return runConfigValidate(args[1:], stdout, stderr)
	case "suggest":
		return runConfigSuggest(args[1:], stdout, stderr)
	case "explain":
		return runConfigExplain(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printConfigUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown config command %q\n", args[0])
		printConfigUsage(stderr)
		return 2
	}
}

func runConfigValidate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("config validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printConfigUsage(stderr) }
	config := fs.String("config", "", "")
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
	configSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			configSet = true
		}
	})
	explicit := strings.TrimSpace(*config)
	if configSet && explicit == "" {
		write(stderr, "diffotter: --config requires a non-empty path")
		return 2
	}

	report := policyReport{
		ProfileSource:     "default",
		FailOn:            "none",
		FailOnSource:      "default",
		MinSeverity:       "info",
		MinSeveritySource: "default",
		Suppressions:      []policy.Suppression{},
		Errors:            []string{},
	}

	var (
		p    *policy.Policy
		path string
		err  error
	)
	if explicit != "" {
		path = explicit
		p, err = policy.Load(explicit)
		if err != nil && errors.Is(err, os.ErrNotExist) {
			err = fmt.Errorf("policy file not found")
		}
	} else {
		root, rootErr := snapshot.RepoRoot("")
		if rootErr != nil {
			err = fmt.Errorf("no policy file given and not a git work tree; pass --config <path>")
		} else {
			path, err = policy.Discover(".", root)
			if err == nil && path != "" {
				p, err = policy.Load(path)
			}
		}
	}
	if err != nil {
		var validation *policy.ValidationError
		if errors.As(err, &validation) {
			report.Errors = append(report.Errors, validation.Problems...)
		} else {
			report.Errors = append(report.Errors, err.Error())
		}
	}
	if err == nil {
		report.Valid = true
	}
	if p != nil {
		report.Profile = p.Profile
		if p.Profile != "" {
			report.ProfileSource = "policy"
		}
		report.FailOn = p.EffectiveFailOn()
		if p.FailOn != "" {
			report.FailOnSource = "policy"
		} else if p.Profile != "" && p.EffectiveFailOn() != "none" {
			report.FailOnSource = "profile"
		}
		report.MinSeverity = p.EffectiveMinSeverity()
		if p.MinSeverity != "" {
			report.MinSeveritySource = "policy"
		} else if p.Profile != "" {
			report.MinSeveritySource = "profile"
		}
		report.Suppressions = p.Suppressions
		report.Context = p.Context
		report.Output = p.Output
	}
	report.Source = path
	report.PolicyRevision = engine.PolicyRevisionFor(p)
	if !report.Valid {
		report.PolicyRevision = ""
	}

	var out []byte
	if *format == "json" {
		var buf strings.Builder
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if encErr := enc.Encode(report); encErr != nil {
			printf(stderr, "diffotter: encode config report: %v\n", encErr)
			return 2
		}
		out = []byte(buf.String())
	} else {
		out = []byte(renderPolicyReportText(report))
	}
	if _, writeErr := stdout.Write(out); writeErr != nil {
		printf(stderr, "diffotter: write config report: %v\n", writeErr)
		return 2
	}
	if !report.Valid {
		return 2
	}
	return 0
}

func displayProfile(profile string) string {
	if strings.TrimSpace(profile) == "" {
		return "none"
	}
	return cleanText(profile)
}

func renderPolicyReportText(r policyReport) string {
	var b strings.Builder
	b.WriteString("DiffOtter policy\n")
	source := r.Source
	if source == "" {
		source = "none (built-in defaults)"
	}
	fmt.Fprintf(&b, "source: %s\n", cleanText(source))
	if r.Valid {
		b.WriteString("status: valid\n")
		fmt.Fprintf(&b, "policy revision: %s\n", cleanText(r.PolicyRevision))
	} else {
		b.WriteString("status: invalid\n")
	}
	fmt.Fprintf(&b, "effective profile: %s (source: %s)\n", displayProfile(r.Profile), cleanText(r.ProfileSource))
	fmt.Fprintf(&b, "effective failOn: %s (source: %s)\n", cleanText(r.FailOn), cleanText(r.FailOnSource))
	fmt.Fprintf(&b, "effective minSeverity: %s (source: %s)\n", cleanText(r.MinSeverity), cleanText(r.MinSeveritySource))
	if r.Valid {
		fmt.Fprintf(&b, "suppressions: %d\n", len(r.Suppressions))
		for i, s := range r.Suppressions {
			path := s.Path
			if path == "" {
				path = "*"
			}
			fmt.Fprintf(
				&b, "  %d. category=%s path=%s reason=%s\n",
				i+1, cleanText(s.Category), cleanText(path), cleanText(s.Reason),
			)
		}
		if r.Output != nil {
			flags := r.Output.EffectiveSections()
			fmt.Fprintf(&b, "output customization: sections summary=%t walkthrough=%t mergeRisk=%t preMergeChecks=%t coverage=%t findings=%t suggestions=%t finishingTouches=%t\n",
				flags.Summary, flags.Walkthrough, flags.MergeRisk, flags.PreMergeChecks, flags.Coverage, flags.Findings, flags.Suggestions, flags.FinishingTouches)
			if r.Output.Tone != "" {
				fmt.Fprintf(&b, "  tone: %s\n", cleanText(r.Output.Tone))
			}
			if r.Output.Language != "" {
				fmt.Fprintf(&b, "  language: %s\n", cleanText(r.Output.Language))
			}
			if r.Output.FormattingNotes != "" {
				fmt.Fprintf(&b, "  formatting notes: %s\n", cleanText(r.Output.FormattingNotes))
			}
			if r.Output.PRMessageTemplate != "" {
				fmt.Fprintf(&b, "  pr message template: %d bytes\n", len(r.Output.PRMessageTemplate))
			}
			if r.Output.InlineCommentTemplate != "" {
				fmt.Fprintf(&b, "  inline comment template: %d bytes\n", len(r.Output.InlineCommentTemplate))
			}
			if a := r.Output.Appearance; a != nil {
				fmt.Fprintf(&b, "  appearance: look=%s heroImage=%t codeContext=%t applySuggestions=%t agentView=%t charts=%t\n", cmp.Or(a.Look, "custom"), a.SafeBaseURL() != "" && a.ShowArtwork(), a.ShowCodeContext(), a.AllowApplySuggestions(), a.ShowAgentView(), a.SafeBaseURL() != "" && a.ShowCharts())
			}
			if len(r.Output.PathInstructions) > 0 {
				fmt.Fprintf(&b, "  path instructions: %d\n", len(r.Output.PathInstructions))
			}
		}
		if r.Context != nil && len(r.Context.Repositories) > 0 {
			fmt.Fprintf(&b, "context repositories: %d (related files are fetched read-only for provider runs, labeled untrusted, and recorded in run coverage)\n", len(r.Context.Repositories))
			for i, repo := range r.Context.Repositories {
				fmt.Fprintf(&b, "  %d. repository=%s files=%d\n", i+1, cleanText(repo.Repository), len(repo.Files))
				for _, file := range repo.Files {
					fmt.Fprintf(&b, "     - %s\n", cleanText(file))
				}
			}
		}
	}
	if len(r.Errors) > 0 {
		b.WriteString("errors:\n")
		for _, problem := range r.Errors {
			fmt.Fprintf(&b, "- %s\n", cleanText(problem))
		}
	}
	return b.String()
}
