package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/localcommand"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/sarifingest"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

const defaultProviderTimeout = 60 * time.Second

func printReviewUsage(w io.Writer) {
	write(w,
		"Usage: diffotter review [--working-tree | --staged | --base <ref> | --pr <url|owner/repo#n>] [options] [-- <path>...]",
		"",
		"Review local changes and write a versioned result to stdout.",
		"With no selector, reviews tracked unstaged changes against the index.",
		"Runs offline deterministic checks by default; --model or --local-command explicitly opts into a provider.",
		"With --pr, fetches or reruns a pull request review through a running DiffOtter API.",
		"",
		"Options:",
		"  --working-tree          review tracked unstaged changes (default scope)",
		"  --staged                review the index against HEAD, including staged new files",
		"  --base <ref>            review committed HEAD against its merge base with the local ref",
		"  --pr <target>           review a PR via API (GitHub URL or owner/repo#number)",
		"  --api-url <url>         DiffOtter API URL for --pr (or DIFFOTTER_API_URL)",
		"  --workspace <name>      workspace scope for --pr",
		"  --rerun                 trigger a fresh run on the snapshot before rendering (--pr)",
		"  --format <format>       text, json, markdown, sarif, or prompt (default text)",
		"  --fail-on <severity>    none, info, warning, or error (default none, or policy failOn)",
		"  --config <path>         policy file (default: discover .diffotter.json up to repo root)",
		"  --sarif-in <path>       ingest external SARIF 2.1.0 results (read-only, bounded; no tools run)",
		"  --model <name>          enable an explicit OpenAI-compatible provider",
		"  --local-command <cmd>   run an operator-configured local review command (mutually exclusive with --model)",
		"  --local-command-timeout <d>  local command timeout (default 60s)",
		"  --provider-url <url>    full chat completions endpoint (or DIFFOTTER_PROVIDER_URL)",
		"  --allow-private-http    allow plain HTTP for RFC1918/private LAN IPs (or DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP)",
		"  --fallback-model <list> comma-separated fallback model(s) (or DIFFOTTER_PROVIDER_FALLBACK_MODELS)",
		"  --fallback-provider-url <url> optional chat completions URL for fallback model(s)",
		"  --provider-timeout <d>  provider request timeout (default 60s)",
		"  --support-model <name>  optional advisory supporting decision model (jev or model name)",
		"  --support-url <url>     Decisions-compatible support endpoint (requires --support-model)",
		"  --support-timeout <d>   support model timeout (default 5s)",
		"  --support-max-findings <n>  max active findings checked by support model (default 24)",
		"  --support-allow-private-http  allow plain HTTP support endpoint on private LAN IPs",
		"  --max-patch-bytes <n>   provider patch input limit in bytes (default 131072)",
		"  --max-findings <n>      provider finding limit per run (default 50)",
		"  -q, --quiet             suppress non-error informational notices on stderr",
		"  --compact               emit compact text summary lines",
		"  -h, --help              show this help",
		"",
		"Provider API keys are read from DIFFOTTER_PROVIDER_API_KEY (and optional",
		"DIFFOTTER_PROVIDER_FALLBACK_API_KEY) and are never printed. Supporting",
		"decision model assessments are advisory only: they never suppress findings,",
		"change severity, or change verdicts, and are rejected together with --pr.",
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
	prTarget := fs.String("pr", "", "")
	apiURL := fs.String("api-url", "", "")
	workspace := fs.String("workspace", "", "")
	rerun := fs.Bool("rerun", false, "")
	format := fs.String("format", "text", "")
	failOn := fs.String("fail-on", "none", "")
	config := fs.String("config", "", "")
	sarifIn := fs.String("sarif-in", "", "")
	model := fs.String("model", "", "")
	localCommand := fs.String("local-command", "", "")
	localCommandTimeout := fs.Duration("local-command-timeout", 0, "")
	providerURL := fs.String("provider-url", "", "")
	allowPrivateHTTP := fs.Bool("allow-private-http", envBool("DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP"), "")
	fallbackModel := fs.String("fallback-model", envFallbackModelsRaw(), "")
	fallbackURL := fs.String("fallback-provider-url", "", "")
	providerTimeout := fs.Duration("provider-timeout", defaultProviderTimeout, "")
	supportModel := fs.String("support-model", "", "")
	supportURL := fs.String("support-url", "", "")
	supportTimeout := fs.Duration("support-timeout", 0, "")
	supportMaxFindings := fs.Int("support-max-findings", 0, "")
	supportAllowPrivate := fs.Bool("support-allow-private-http", false, "")
	maxPatchBytes := fs.Int("max-patch-bytes", engine.MaxProviderPatchBytes, "")
	maxFindings := fs.Int("max-findings", engine.MaxProviderFindings, "")
	quiet := fs.Bool("quiet", false, "")
	quietShort := fs.Bool("q", false, "")
	compact := fs.Bool("compact", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	isQuiet := *quiet || *quietShort

	workingSet, baseSet, prSet := false, false, false
	modelSet, urlSet := false, false
	fallbackSet, allowPrivateSet := false, false
	failOnSet, configSet, sarifSet := false, false, false
	localCommandSet, localCommandTimeoutSet := false, false
	supportModelSet, supportURLSet := false, false
	supportTimeoutSet, supportMaxFindingsSet, supportAllowPrivateSet := false, false, false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "working-tree":
			workingSet = true
		case "base":
			baseSet = true
		case "pr":
			prSet = true
		case "model":
			modelSet = true
		case "local-command":
			localCommandSet = true
		case "local-command-timeout":
			localCommandTimeoutSet = true
		case "provider-url":
			urlSet = true
		case "fallback-model", "fallback-provider-url":
			fallbackSet = true
		case "allow-private-http":
			allowPrivateSet = true
		case "support-model":
			supportModelSet = true
		case "support-url":
			supportURLSet = true
		case "support-timeout":
			supportTimeoutSet = true
		case "support-max-findings":
			supportMaxFindingsSet = true
		case "support-allow-private-http":
			supportAllowPrivateSet = true
		case "fail-on":
			failOnSet = true
		case "config":
			configSet = true
		case "sarif-in":
			sarifSet = true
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
	if prSet {
		selectorCount++
	}
	if selectorCount > 1 {
		write(stderr, "diffotter: --working-tree, --staged, --base, and --pr are mutually exclusive")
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

	sarifPath := strings.TrimSpace(*sarifIn)
	if sarifSet && sarifPath == "" {
		write(stderr, "diffotter: --sarif-in requires a non-empty path")
		return 2
	}
	if prSet {
		if modelSet || urlSet || fallbackSet || sarifSet || localCommandSet || localCommandTimeoutSet || supportModelSet || supportURLSet || supportTimeoutSet || supportMaxFindingsSet || supportAllowPrivateSet || fs.NArg() > 0 {
			write(stderr, "diffotter: --pr cannot be combined with --model, --local-command, provider, support, sarif flags, or path filters")
			return 2
		}
		return runReviewPR(prReviewOptions{
			Target:    *prTarget,
			APIURL:    *apiURL,
			Workspace: *workspace,
			Format:    *format,
			FailOn:    *failOn,
			Rerun:     *rerun,
			Quiet:     isQuiet,
		}, stdout, stderr)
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
	localCommandValue := strings.TrimSpace(*localCommand)
	if localCommandSet && localCommandValue == "" {
		write(stderr, "diffotter: --local-command requires a non-empty command")
		return 2
	}
	if localCommandTimeoutSet && !localCommandSet {
		write(stderr, "diffotter: --local-command-timeout requires --local-command")
		return 2
	}
	if localCommandTimeoutSet && *localCommandTimeout <= 0 {
		write(stderr, "diffotter: --local-command-timeout must be positive")
		return 2
	}
	if localCommandValue != "" && modelRequested {
		write(stderr, "diffotter: --local-command and --model are mutually exclusive")
		return 2
	}
	if localCommandValue != "" && urlSet {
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
	if supportURLSet && !supportModelSet {
		write(stderr, "diffotter: --support-url requires --support-model")
		return 2
	}
	if supportModelSet && strings.TrimSpace(*supportModel) == "" {
		write(stderr, "diffotter: --support-model requires a non-empty model name or jev")
		return 2
	}
	if supportURLSet && strings.TrimSpace(*supportURL) == "" {
		write(stderr, "diffotter: --support-url requires a non-empty URL")
		return 2
	}
	if supportTimeoutSet && *supportTimeout <= 0 {
		write(stderr, "diffotter: --support-timeout must be positive")
		return 2
	}
	if supportMaxFindingsSet && *supportMaxFindings <= 0 {
		write(stderr, "diffotter: --support-max-findings must be positive")
		return 2
	}
	budgets := engine.Budgets{MaxPatchBytes: *maxPatchBytes, MaxFindings: *maxFindings}

	var sarifInput []byte
	if sarifPath != "" {
		data, readErr := sarifingest.ReadFile(sarifPath)
		if readErr != nil {
			printf(stderr, "diffotter: %v\n", readErr)
			return 2
		}
		if _, parseErr := sarifingest.Parse(data); parseErr != nil {
			printf(stderr, "diffotter: invalid sarif input %s: %v\n", sarifPath, parseErr)
			return 2
		}
		sarifInput = data
	}

	var provider engine.Provider
	apiKey := ""
	pTimeout := *providerTimeout
	opCfg := configstore.Config{}
	opCfgLoaded := false
	loadOpCfg := func() error {
		if opCfgLoaded {
			return nil
		}
		loaded, loadErr := configstore.LoadEffective("")
		if loadErr != nil {
			return loadErr
		}
		opCfg = loaded
		opCfgLoaded = true
		if opCfg.ProviderRouteTimeoutErr != "" {
			return fmt.Errorf("DIFFOTTER_PROVIDER_ROUTE_TIMEOUT: %s", opCfg.ProviderRouteTimeoutErr)
		}
		if opCfg.ProviderRouteTimeoutSeconds < 0 || opCfg.ProviderRouteTimeoutSeconds > 3600 {
			return fmt.Errorf("providerRouteTimeoutSeconds must be between 1 and 3600")
		}
		return nil
	}
	if modelRequested {
		// Never auto-enable a provider from configstore; only consult it when
		// the caller explicitly opted in with --model.
		if cfgErr := loadOpCfg(); cfgErr != nil {
			printf(stderr, "diffotter: %v\n", cfgErr)
			return 2
		}
		if endpoint == "" {
			endpoint = opCfg.ProviderURL
		}
		if endpoint == "" {
			write(stderr, "diffotter: provider endpoint is required: set --provider-url or DIFFOTTER_PROVIDER_URL")
			return 2
		}
		if pTimeout <= 0 {
			write(stderr, "diffotter: provider timeout must be positive")
			return 2
		}
		routeTimeout := time.Duration(opCfg.ProviderRouteTimeoutSeconds) * time.Second
		apiKey = opCfg.ProviderAPIKey
		apiKeyFile := ""
		if strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_API_KEY")) == "" {
			apiKeyFile = strings.TrimSpace(os.Getenv("DIFFOTTER_PROVIDER_API_KEY_FILE"))
		}
		allowPriv := *allowPrivateHTTP
		if !allowPrivateSet {
			allowPriv = opCfg.ProviderAllowPrivate
		}
		fbModels := splitCSV(*fallbackModel)
		if !fallbackSet && len(fbModels) == 0 {
			fbModels = opCfg.FallbackModels
		}
		fbURL := strings.TrimSpace(*fallbackURL)
		if fbURL == "" {
			fbURL = opCfg.FallbackURL
		}
		fbKey := opCfg.FallbackAPIKey
		routes := opCfg.ProviderRoutes
		if fallbackSet {
			// Explicit CLI fallback models replace the configured route tree.
			routes = nil
		}
		client, err := engine.BuildProviderChain(engine.ProviderChainConfig{
			Endpoint:         endpoint,
			Model:            modelName,
			APIKey:           apiKey,
			APIKeyFile:       apiKeyFile,
			Timeout:          pTimeout,
			RouteTimeout:     routeTimeout,
			AllowPrivateHTTP: allowPriv,
			FreeOnly:         opCfg.ProviderFreeOnly,
			Routes:           routes,
			FallbackModels:   fbModels,
			FallbackEndpoint: fbURL,
			FallbackAPIKey:   fbKey,
		})
		if err != nil {
			printf(stderr, "diffotter: invalid provider config: %v\n", err)
			return 2
		}
		provider = client
	}
	if localCommandValue != "" {
		lcTimeout := *localCommandTimeout
		if lcTimeout <= 0 {
			lcTimeout = localcommand.DefaultTimeout
		}
		provider = localcommand.New(localcommand.Config{
			Command: localCommandValue,
			Timeout: lcTimeout,
		})
	}
	var supportVerifier engine.SupportVerifier
	if supportModelSet {
		if cfgErr := loadOpCfg(); cfgErr != nil {
			printf(stderr, "diffotter: %v\n", cfgErr)
			return 2
		}
		if opCfg.ProviderFreeOnly {
			write(stderr, "diffotter: support model is disabled in provider free-only mode (no paid support paths)")
			return 2
		}
		supportEndpoint := strings.TrimSpace(*supportURL)
		if !supportURLSet {
			supportEndpoint = opCfg.SupportURL
		}
		supportAllowPriv := *supportAllowPrivate
		if !supportAllowPrivateSet {
			supportAllowPriv = opCfg.SupportAllowPrivate
		}
		verifier, err := buildSupportVerifier(supportBuildConfigFromOperator(
			opCfg, opCfg.SupportProvider, supportEndpoint, strings.TrimSpace(*supportModel),
			*supportTimeout, *supportMaxFindings, supportAllowPriv,
		))
		if err != nil {
			printf(stderr, "diffotter: invalid support model config: %v\n", err)
			return 2
		}
		supportVerifier = verifier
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

	if !isQuiet && provider != nil && snap.Complete && budgets.PatchIssue(snap.Patch) == "" {
		if localCommandValue != "" {
			lcTimeout := *localCommandTimeout
			if lcTimeout <= 0 {
				lcTimeout = localcommand.DefaultTimeout
			}
			printf(
				stderr,
				"diffotter: provider request: %s (timeout %v); sends snapshot identifiers and the %d-byte patch\n",
				provider.ID(), lcTimeout, len(snap.Patch),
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

	if !isQuiet && supportVerifier != nil && snap.Complete {
		printf(stderr, "diffotter: support model: %s (advisory only; sends bounded finding excerpts)\n", supportVerifier.ID())
	}

	useAgentInstructions := envBool("DIFFOTTER_USE_AGENT_INSTRUCTIONS")
	var reviewCategories []string
	if rawCats := strings.TrimSpace(os.Getenv("DIFFOTTER_REVIEW_CATEGORIES")); rawCats != "" {
		reviewCategories = policy.ParseCategoryList(rawCats)
	}
	result := engine.Run(context.Background(), snap, engine.Options{
		Provider:             provider,
		Policy:               activePolicy,
		PolicySource:         policySource,
		Budgets:              budgets,
		SARIFInput:           sarifInput,
		SupportVerifier:      supportVerifier,
		UseAgentInstructions: useAgentInstructions,
		ReviewCategories:     reviewCategories,
	})
	var errOut error
	if *format == "prompt" {
		errOut = writeReviewPrompt(stdout, result, snap.Patch)
	} else if *format == "text" && *compact {
		if err := review.Validate(result); err != nil {
			errOut = fmt.Errorf("invalid review result: %w", err)
		} else {
			_, errOut = io.WriteString(stdout, renderReviewCompact(result))
		}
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
	return engine.BuildProviderChain(engine.ProviderChainConfig{
		Endpoint:         endpoint,
		Model:            model,
		APIKey:           apiKey,
		Timeout:          timeout,
		AllowPrivateHTTP: allowPrivateHTTP,
		FallbackModels:   fallbackModels,
		FallbackEndpoint: fallbackURL,
		FallbackAPIKey:   fallbackAPIKey,
	})
}
