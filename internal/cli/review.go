package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/mira"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

const defaultProviderTimeout = 60 * time.Second

func printReviewUsage(w io.Writer) {
	write(w,
		"Usage: diffotter review [--working-tree | --staged | --base <ref>] [options] [-- <path>...]",
		"",
		"Review local changes and write a versioned result to stdout.",
		"With no selector, reviews tracked unstaged changes against the index.",
		"Runs offline deterministic checks by default; --model explicitly opts into a provider.",
		"",
		"Options:",
		"  --working-tree          review tracked unstaged changes (default scope)",
		"  --staged                review the index against HEAD, including staged new files",
		"  --base <ref>            review committed HEAD against its merge base with the local ref",
		"  --format <format>       text, json, markdown, sarif, or prompt (default text)",
		"  --fail-on <severity>    none, info, warning, or error (default none, or policy failOn)",
		"  --config <path>         policy file (default: discover .diffotter.json up to repo root)",
		"  --model <name>          enable an explicit OpenAI-compatible provider",
		"  --mira                enable the local Mira review adapter (mutually exclusive with --model)",
		"  --mira-command <cmd>  Mira review command (default: mira review)",
		"  --mira-timeout <d>    Mira command timeout (default 60s)",
		"  --provider-url <url>    full chat completions endpoint (or DIFFOTTER_PROVIDER_URL)",
		"  --allow-private-http    allow plain HTTP for RFC1918/private LAN IPs (or DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP)",
		"  --fallback-model <list> comma-separated fallback model(s) (or DIFFOTTER_PROVIDER_FALLBACK_MODELS)",
		"  --fallback-provider-url <url> optional chat completions URL for fallback model(s)",
		"  --provider-timeout <d>  provider request timeout (default 60s)",
		"  --max-patch-bytes <n>   provider patch input limit in bytes (default 131072)",
		"  --max-findings <n>      provider finding limit per run (default 50)",
		"  -h, --help              show this help",
		"",
		"Provider API keys are read from DIFFOTTER_PROVIDER_API_KEY (and optional",
		"DIFFOTTER_PROVIDER_FALLBACK_API_KEY) and are never printed.",
		"Exit codes: 0 complete below threshold, 1 threshold reached, 2 invalid input or config,",
		"3 incomplete or failed review, or an output/capture failure.",
	)
}

func runReview(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printReviewUsage(stderr) }

	workingTree := fs.Bool("working-tree", false, "")
	staged := fs.Bool("staged", false, "")
	base := fs.String("base", "", "")
	format := fs.String("format", "text", "")
	failOn := fs.String("fail-on", "none", "")
	config := fs.String("config", "", "")
	model := fs.String("model", "", "")
	miraEnabled := fs.Bool("mira", false, "")
	miraCommand := fs.String("mira-command", "", "")
	miraTimeout := fs.Duration("mira-timeout", 0, "")
	providerURL := fs.String("provider-url", "", "")
	allowPrivateHTTP := fs.Bool("allow-private-http", envBool("DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP"), "")
	fallbackModel := fs.String("fallback-model", envFallbackModelsRaw(), "")
	fallbackURL := fs.String("fallback-provider-url", "", "")
	providerTimeout := fs.Duration("provider-timeout", defaultProviderTimeout, "")
	maxPatchBytes := fs.Int("max-patch-bytes", engine.MaxProviderPatchBytes, "")
	maxFindings := fs.Int("max-findings", engine.MaxProviderFindings, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	workingSet, baseSet := false, false
	modelSet, urlSet := false, false
	fallbackSet := false
	failOnSet, configSet := false, false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "working-tree":
			workingSet = true
		case "base":
			baseSet = true
		case "model":
			modelSet = true
		case "provider-url":
			urlSet = true
		case "fallback-model", "fallback-provider-url":
			fallbackSet = true
		case "fail-on":
			failOnSet = true
		case "config":
			configSet = true
		}
	})

	if workingSet && !*workingTree {
		write(stderr, "diffotter: --working-tree does not accept false; omit it for the default scope")
		return 2
	}
	wtSelected := workingSet && *workingTree
	selectorCount := 0
	if wtSelected {
		selectorCount++
	}
	if *staged {
		selectorCount++
	}
	if baseSet {
		selectorCount++
	}
	if selectorCount > 1 {
		write(stderr, "diffotter: --working-tree, --staged, and --base are mutually exclusive")
		return 2
	}
	baseRef := strings.TrimSpace(*base)
	if baseSet && baseRef == "" {
		write(stderr, "diffotter: base ref is required")
		return 2
	}

	switch *format {
	case "text", "json", "markdown", "sarif", "prompt":
	default:
		printf(stderr, "diffotter: unsupported format %q (want text, json, markdown, sarif, or prompt)\n", *format)
		return 2
	}
	switch *failOn {
	case "none", "info", "warning", "error":
	default:
		printf(stderr, "diffotter: unsupported --fail-on %q (want none, info, warning, or error)\n", *failOn)
		return 2
	}

	configPath := strings.TrimSpace(*config)
	if configSet && configPath == "" {
		write(stderr, "diffotter: --config requires a non-empty path")
		return 2
	}
	activePolicy, policyPath, err := loadPolicy(configPath)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	policySource := "built-in"
	if activePolicy != nil {
		if policyPath != "" {
			policySource = policyPath
		} else {
			policySource = "policy"
		}
	}
	threshold := *failOn
	if !failOnSet && activePolicy != nil {
		threshold = activePolicy.EffectiveFailOn()
	}

	modelName := strings.TrimSpace(*model)
	modelRequested := modelName != ""
	if modelSet && !modelRequested {
		write(stderr, "diffotter: --model requires a non-empty model name")
		return 2
	}
	if *miraEnabled && modelRequested {
		write(stderr, "diffotter: --mira and --model are mutually exclusive")
		return 2
	}
	if *miraEnabled && urlSet {
		write(stderr, "diffotter: --provider-url requires --model to enable a provider")
		return 2
	}
	endpoint := strings.TrimSpace(*providerURL)
	if urlSet && endpoint == "" {
		write(stderr, "diffotter: --provider-url requires a non-empty URL")
		return 2
	}
	if !modelRequested && urlSet {
		write(stderr, "diffotter: --provider-url requires --model to enable a provider")
		return 2
	}
	if !modelRequested && fallbackSet {
		write(stderr, "diffotter: --fallback-model/--fallback-provider-url require --model to enable a provider")
		return 2
	}
	if *maxPatchBytes <= 0 {
		write(stderr, "diffotter: --max-patch-bytes must be positive")
		return 2
	}
	if *maxFindings <= 0 {
		write(stderr, "diffotter: --max-findings must be positive")
		return 2
	}
	budgets := engine.Budgets{MaxPatchBytes: *maxPatchBytes, MaxFindings: *maxFindings}

	var provider engine.Provider
	apiKey := ""
	pTimeout := *providerTimeout
	if modelRequested {
		if endpoint == "" {
			endpoint = strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_URL"))
		}
		if endpoint == "" {
			write(stderr, "diffotter: provider endpoint is required: set --provider-url or DIFFOTTER_PROVIDER_URL")
			return 2
		}
		if pTimeout <= 0 {
			write(stderr, "diffotter: provider timeout must be positive")
			return 2
		}
		apiKey = strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_API_KEY"))
		fbURL := strings.TrimSpace(*fallbackURL)
		if fbURL == "" {
			fbURL = strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_URL"))
		}
		fbKey := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_API_KEY"))
		client, err := buildOpenAIProvider(endpoint, modelName, apiKey, pTimeout, *allowPrivateHTTP, splitCSV(*fallbackModel), fbURL, fbKey)
		if err != nil {
			printf(stderr, "diffotter: invalid provider config: %v\n", err)
			return 2
		}
		provider = client
	}
	if *miraEnabled {
		mtimeout := *miraTimeout
		if mtimeout <= 0 {
			mtimeout = mira.DefaultTimeout
		}
		provider = mira.New(mira.Config{
			Command: strings.TrimSpace(*miraCommand),
			Timeout: mtimeout,
		})
	}

	mode := snapshot.ModeWorkingTree
	switch {
	case *staged:
		mode = snapshot.ModeStaged
	case baseSet:
		mode = snapshot.ModeBase
	case wtSelected:
		mode = snapshot.ModeWorkingTree
	}

	snap, err := captureSnapshot(snapshot.Options{
		Mode:    mode,
		BaseRef: baseRef,
		Paths:   fs.Args(),
	})
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		var inputErr *snapshot.InputError
		if errors.As(err, &inputErr) {
			return 2
		}
		return 3
	}

	if provider != nil && snap.Complete && budgets.PatchIssue(snap.Patch) == "" {
		if *miraEnabled {
			mtimeout := *miraTimeout
			if mtimeout <= 0 {
				mtimeout = mira.DefaultTimeout
			}
			printf(
				stderr,
				"diffotter: provider request: %s (timeout %v); sends snapshot identifiers and the %d-byte patch\n",
				provider.ID(), mtimeout, len(snap.Patch),
			)
		} else {
			auth := "no API key attached"
			if apiKey != "" {
				auth = "API key from DIFFOTTER_PROVIDER_API_KEY attached"
			}
			printf(
				stderr,
				"diffotter: provider request: POST %s model %s (%s); sends snapshot identifiers and the %d-byte patch\n",
				endpoint, modelName, auth, len(snap.Patch),
			)
		}
	}

	result := engine.Run(context.Background(), snap, engine.Options{Provider: provider, Policy: activePolicy, PolicySource: policySource, Budgets: budgets})
	var errOut error
	if *format == "prompt" {
		errOut = writeReviewPrompt(stdout, result, snap.Patch)
	} else {
		errOut = writeReviewOutput(stdout, *format, result)
	}
	if errOut != nil {
		printf(stderr, "diffotter: write review: %v\n", errOut)
		return 3
	}
	return reviewExitCode(result, threshold)
}

// loadPolicy loads an explicit policy path, or discovers .diffotter.json from
// the working directory up to the repository root. A missing default policy
// is not an error.
func loadPolicy(explicitPath string) (*policy.Policy, string, error) {
	if explicitPath != "" {
		p, err := policy.Load(explicitPath)
		if err != nil {
			return nil, explicitPath, fmt.Errorf("policy %s: %w", explicitPath, err)
		}
		return p, explicitPath, nil
	}
	root, err := snapshot.RepoRoot("")
	if err != nil {
		return nil, "", nil
	}
	path, err := policy.Discover(".", root)
	if err != nil {
		return nil, "", fmt.Errorf("policy discovery: %w", err)
	}
	if path == "" {
		return nil, "", nil
	}
	p, err := policy.Load(path)
	if err != nil {
		return nil, path, fmt.Errorf("policy %s: %w", path, err)
	}
	return p, path, nil
}

func writeReviewPrompt(w io.Writer, result review.Result, patchBytes []byte) error {
	if err := review.Validate(result); err != nil {
		return fmt.Errorf("invalid review result: %w", err)
	}
	text := review.RenderAgentPrompt(result, patchBytes)
	n, err := io.WriteString(w, text)
	if err != nil {
		return err
	}
	if n != len(text) {
		return io.ErrShortWrite
	}
	return nil
}

func writeReviewOutput(w io.Writer, format string, result review.Result) error {
	if err := review.Validate(result); err != nil {
		return fmt.Errorf("invalid review result: %w", err)
	}
	var buf bytes.Buffer
	switch format {
	case "text":
		buf.WriteString(renderReviewText(result))
	case "markdown":
		buf.WriteString(renderReviewMarkdown(result))
	case "json":
		if err := review.EncodeJSON(&buf, result); err != nil {
			return err
		}
	case "sarif":
		encoded, err := renderSARIF(result)
		if err != nil {
			return err
		}
		buf.Write(encoded)
	default:
		return fmt.Errorf("unsupported format %q", format)
	}
	written, err := w.Write(buf.Bytes())
	if err != nil {
		return err
	}
	if written != buf.Len() {
		return io.ErrShortWrite
	}
	return nil
}

func reviewExitCode(result review.Result, failOn string) int {
	if result.State != review.StateCompleted {
		return 3
	}
	if failOn == "none" {
		return 0
	}
	threshold := severityOrder(failOn)
	for _, finding := range result.Findings {
		if severityOrder(string(finding.Severity)) >= threshold {
			return 1
		}
	}
	return 0
}

func severityOrder(severity string) int {
	switch severity {
	case "info":
		return 1
	case "warning":
		return 2
	case "error":
		return 3
	default:
		return 0
	}
}

func envBool(key string) bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv(key)), "true")
}

func envFallbackModelsRaw() string {
	if v := strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_MODELS")); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_FALLBACK_MODEL"))
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func buildOpenAIProvider(
	endpoint, model, apiKey string,
	timeout time.Duration,
	allowPrivateHTTP bool,
	fallbackModels []string,
	fallbackURL, fallbackAPIKey string,
) (engine.Provider, error) {
	primary, err := engine.NewOpenAICompatible(engine.OpenAIConfig{
		Endpoint:         endpoint,
		Model:            model,
		APIKey:           apiKey,
		Timeout:          timeout,
		AllowPrivateHTTP: allowPrivateHTTP,
	})
	if err != nil {
		return nil, err
	}
	if len(fallbackModels) == 0 {
		return primary, nil
	}
	fbEndpoint := strings.TrimSpace(fallbackURL)
	if fbEndpoint == "" {
		fbEndpoint = endpoint
	}
	fbKey := strings.TrimSpace(fallbackAPIKey)
	if fbKey == "" {
		// The primary key may only be reused on the primary endpoint itself.
		// Sending it to a different (possibly private-LAN) fallback host would
		// leak the primary credential to that host.
		if endpointHostKey(fbEndpoint) != endpointHostKey(endpoint) {
			if apiKey != "" {
				return nil, errors.New("fallback endpoint differs from primary endpoint: set DIFFOTTER_PROVIDER_FALLBACK_API_KEY (the primary API key is never sent to a different endpoint)")
			}
		} else {
			fbKey = apiKey
		}
	} else if fbKey == apiKey && apiKey != "" && endpointHostKey(fbEndpoint) != endpointHostKey(endpoint) {
		return nil, errors.New("fallback API key must differ from the primary API key when the fallback endpoint differs from the primary endpoint")
	}
	chain := make([]engine.Provider, 0, 1+len(fallbackModels))
	chain = append(chain, primary)
	for _, fbModel := range fallbackModels {
		fb, err := engine.NewOpenAICompatible(engine.OpenAIConfig{
			Endpoint:         fbEndpoint,
			Model:            fbModel,
			APIKey:           fbKey,
			Timeout:          timeout,
			AllowPrivateHTTP: allowPrivateHTTP,
		})
		if err != nil {
			return nil, fmt.Errorf("fallback model %q: %w", fbModel, err)
		}
		chain = append(chain, fb)
	}
	return engine.NewFallbackProvider(chain...)
}

// endpointHostKey reduces an endpoint URL to scheme+host for comparison.
// Unparseable values compare by their raw string (and will be rejected by
// NewOpenAICompatible before any request is made).
func endpointHostKey(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return strings.TrimSpace(raw)
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
}
