package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

const (
	evalManifestSchemaVersion = 1
	evalMaxManifestBytes      = 1024 * 1024
)

func printEvalUsage(w io.Writer) {
	write(w,
		"Usage: diffotter eval --manifest <path> [--config <path>] [--format text|json]",
		"                    [--engine <name>] [--build <sha>]",
		"                    [--ledger <path>] [--export <path>]",
		"                    [--model <name>] [--provider-url <url>] [--allow-private-http]",
		"                    [--fallback-model <list>] [--fallback-provider-url <url>]",
		"                    [--provider-timeout <d>]",
		"",
		"Run an offline evaluation manifest of pinned local Git cases and compare",
		"the deterministic review result with each case's expected state, verdict,",
		"and findings. With --model, also invokes an explicit OpenAI-compatible",
		"provider (keys from DIFFOTTER_PROVIDER_API_KEY / _FALLBACK_API_KEY).",
		"With --ledger and/or --export it also writes a reproducible",
		"pilot ledger (one row per case and engine) and/or a redacted export;",
		"credentials and secret-shaped values are stripped from the export.",
		"Exit codes: 0 all cases passed, 1 a case failed or errored,",
		"2 invalid input, manifest, or policy.",
	)
}

type evalManifest struct {
	SchemaVersion int        `json:"schemaVersion"`
	Name          string     `json:"name,omitempty"`
	Cases         []evalCase `json:"cases"`
}

type evalCase struct {
	ID     string          `json:"id"`
	Repo   string          `json:"repo"`
	Mode   string          `json:"mode,omitempty"`
	Base   string          `json:"base,omitempty"`
	Paths  []string        `json:"paths,omitempty"`
	Expect evalExpectation `json:"expect"`
}

type evalExpectation struct {
	State    string                `json:"state,omitempty"`
	Verdict  string                `json:"verdict,omitempty"`
	Findings []evalExpectedFinding `json:"findings"`
}

type evalExpectedFinding struct {
	Severity  string `json:"severity"`
	Category  string `json:"category"`
	Path      string `json:"path"`
	Side      string `json:"side,omitempty"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine,omitempty"`
	Message   string `json:"message,omitempty"`
}

type evalActualFinding struct {
	Severity string            `json:"severity"`
	Category string            `json:"category"`
	Message  string            `json:"message"`
	Evidence []review.Evidence `json:"evidence"`
}

type evalCaseReport struct {
	ID          string                `json:"id"`
	Status      string                `json:"status"`
	RunID       string                `json:"runId,omitempty"`
	State       string                `json:"state,omitempty"`
	Verdict     string                `json:"verdict,omitempty"`
	Matched     int                   `json:"matched"`
	Missed      []evalExpectedFinding `json:"missed"`
	Unexpected  []evalActualFinding   `json:"unexpected"`
	Differences []string              `json:"differences"`

	// Rich per-case evidence used to build pilot ledger/export rows. These are
	// excluded from the eval stdout contract so existing output is unchanged.
	Coverage          review.Coverage  `json:"-"`
	PolicyRevision    string           `json:"-"`
	PolicySource      string           `json:"-"`
	IncompleteReasons []string         `json:"-"`
	SuppressedCount   int              `json:"-"`
	MatchedActuals    []review.Finding `json:"-"`
	Base              string           `json:"-"`
	Head              string           `json:"-"`
	PatchDigest       string           `json:"-"`
	Usage             *review.Usage    `json:"-"`
	StartedAt         time.Time        `json:"-"`
	FinishedAt        time.Time        `json:"-"`
	Err               string           `json:"-"`
}

type evalSummary struct {
	Cases      int `json:"cases"`
	Passed     int `json:"passed"`
	Failed     int `json:"failed"`
	Errors     int `json:"errors"`
	Matched    int `json:"matched"`
	Missed     int `json:"missed"`
	Unexpected int `json:"unexpected"`
}

type evalReport struct {
	SchemaVersion int              `json:"schemaVersion"`
	Name          string           `json:"name"`
	OK            bool             `json:"ok"`
	Summary       evalSummary      `json:"summary"`
	Cases         []evalCaseReport `json:"cases"`
}

func runEval(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printEvalUsage(stderr) }

	manifestPath := fs.String("manifest", "", "")
	config := fs.String("config", "", "")
	format := fs.String("format", "text", "")
	engineName := fs.String("engine", "diffotter", "")
	build := fs.String("build", "", "")
	ledger := fs.String("ledger", "", "")
	export := fs.String("export", "", "")
	model := fs.String("model", "", "")
	providerURL := fs.String("provider-url", "", "")
	allowPrivateHTTP := fs.Bool("allow-private-http", envBool("DIFFOTTER_PROVIDER_ALLOW_PRIVATE_HTTP"), "")
	fallbackModel := fs.String("fallback-model", envFallbackModelsRaw(), "")
	fallbackURL := fs.String("fallback-provider-url", "", "")
	providerTimeout := fs.Duration("provider-timeout", defaultProviderTimeout, "")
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
	manifestSet, configSet, modelSet, urlSet := false, false, false, false
	fallbackSet := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "manifest":
			manifestSet = true
		case "config":
			configSet = true
		case "model":
			modelSet = true
		case "provider-url":
			urlSet = true
		case "fallback-model", "fallback-provider-url":
			fallbackSet = true
		}
	})
	manifestFile := strings.TrimSpace(*manifestPath)
	if manifestSet && manifestFile == "" {
		write(stderr, "diffotter: --manifest requires a non-empty path")
		return 2
	}
	if !manifestSet {
		write(stderr, "diffotter: --manifest is required")
		return 2
	}
	configFile := strings.TrimSpace(*config)
	if configSet && configFile == "" {
		write(stderr, "diffotter: --config requires a non-empty path")
		return 2
	}
	switch *format {
	case "text", "json":
	default:
		printf(stderr, "diffotter: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	if strings.TrimSpace(*engineName) == "" {
		write(stderr, "diffotter: --engine requires a non-empty name")
		return 2
	}
	buildSHA := strings.TrimSpace(*build)
	if buildSHA == "" {
		buildSHA = BuildSHA
	}

	modelName := strings.TrimSpace(*model)
	endpoint := strings.TrimSpace(*providerURL)
	if modelSet && modelName == "" {
		write(stderr, "diffotter: --model requires a non-empty model name")
		return 2
	}
	if urlSet && endpoint == "" {
		write(stderr, "diffotter: --provider-url requires a non-empty URL")
		return 2
	}
	if urlSet && modelName == "" {
		write(stderr, "diffotter: --provider-url requires --model to enable a provider")
		return 2
	}
	if fallbackSet && modelName == "" {
		write(stderr, "diffotter: --fallback-model/--fallback-provider-url require --model to enable a provider")
		return 2
	}
	var provider engine.Provider
	if modelName != "" {
		opCfg, cfgErr := configstore.LoadEffective("")
		if cfgErr != nil {
			printf(stderr, "diffotter: %v\n", cfgErr)
			return 2
		}
		if opCfg.ProviderRouteTimeoutErr != "" {
			printf(stderr, "diffotter: DIFFOTTER_PROVIDER_ROUTE_TIMEOUT: %s\n", opCfg.ProviderRouteTimeoutErr)
			return 2
		}
		if opCfg.ProviderRouteTimeoutSeconds < 0 || opCfg.ProviderRouteTimeoutSeconds > 3600 {
			write(stderr, "diffotter: providerRouteTimeoutSeconds must be between 1 and 3600")
			return 2
		}
		if endpoint == "" {
			endpoint = opCfg.ProviderURL
		}
		if endpoint == "" {
			write(stderr, "diffotter: provider endpoint is required: set --provider-url or DIFFOTTER_PROVIDER_URL")
			return 2
		}
		if *providerTimeout <= 0 {
			write(stderr, "diffotter: provider timeout must be positive")
			return 2
		}
		apiKey := opCfg.ProviderAPIKey
		allowPriv := *allowPrivateHTTP
		allowPrivateSet := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "allow-private-http" {
				allowPrivateSet = true
			}
		})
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
			routes = nil
		}
		built, provErr := engine.BuildProviderChain(engine.ProviderChainConfig{
			Endpoint:         endpoint,
			Model:            modelName,
			APIKey:           apiKey,
			Timeout:          *providerTimeout,
			RouteTimeout:     time.Duration(opCfg.ProviderRouteTimeoutSeconds) * time.Second,
			AllowPrivateHTTP: allowPriv,
			FreeOnly:         opCfg.ProviderFreeOnly,
			Routes:           routes,
			FallbackModels:   fbModels,
			FallbackEndpoint: fbURL,
			FallbackAPIKey:   fbKey,
		})
		if provErr != nil {
			printf(stderr, "diffotter: invalid provider config: %v\n", provErr)
			return 2
		}
		provider = built
	}

	var explicitPolicy *policy.Policy
	if configFile != "" {
		loaded, err := policy.Load(configFile)
		if err != nil {
			printf(stderr, "diffotter: policy %s: %v\n", configFile, err)
			return 2
		}
		explicitPolicy = loaded
	}

	data, err := readEvalManifest(manifestFile)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	manifest, err := parseEvalManifest(data)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	baseDir := filepath.Dir(manifestFile)
	if abs, absErr := filepath.Abs(baseDir); absErr == nil {
		baseDir = abs
	}
	manifestAbs, absErr := filepath.Abs(manifestFile)
	if absErr == nil {
		manifestFile = manifestAbs
	}
	meta := pilotMeta{
		Engine:         strings.TrimSpace(*engineName),
		BuildSHA:       buildSHA,
		ManifestDigest: sha256Hex(data),
		ManifestName:   manifest.Name,
		ManifestAbs:    manifestFile,
	}
	pilotRows := make([]pilotRow, 0, len(manifest.Cases))

	report := evalReport{
		SchemaVersion: evalManifestSchemaVersion,
		Name:          manifest.Name,
		OK:            true,
		Cases:         make([]evalCaseReport, 0, len(manifest.Cases)),
	}
	if report.Name == "" {
		report.Name = "eval"
	}
	for _, c := range manifest.Cases {
		caseReport := runEvalCase(c, baseDir, explicitPolicy, configFile, provider)
		pilotRows = append(pilotRows, buildPilotRow(c, caseReport, meta))
		report.Cases = append(report.Cases, caseReport)
		report.Summary.Cases++
		report.Summary.Matched += caseReport.Matched
		report.Summary.Missed += len(caseReport.Missed)
		report.Summary.Unexpected += len(caseReport.Unexpected)
		switch caseReport.Status {
		case "pass":
			report.Summary.Passed++
		case "fail":
			report.Summary.Failed++
			report.OK = false
		default:
			report.Summary.Errors++
			report.OK = false
		}
	}

	if *format == "json" {
		var buf strings.Builder
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			printf(stderr, "diffotter: encode eval report: %v\n", err)
			return 2
		}
		if _, err := io.WriteString(stdout, buf.String()); err != nil {
			printf(stderr, "diffotter: write eval report: %v\n", err)
			return 2
		}
	} else {
		var b strings.Builder
		fmt.Fprintf(&b, "DiffOtter eval: %s\n", cleanText(report.Name))
		fmt.Fprintf(
			&b, "cases: %d (passed %d, failed %d, errors %d)\n",
			report.Summary.Cases, report.Summary.Passed, report.Summary.Failed, report.Summary.Errors,
		)
		fmt.Fprintf(
			&b, "findings: matched %d, missed %d, unexpected %d\n",
			report.Summary.Matched, report.Summary.Missed, report.Summary.Unexpected,
		)
		for _, c := range report.Cases {
			if c.State != "" {
				fmt.Fprintf(
					&b, "%s %s (state %s, verdict %s)\n",
					strings.ToUpper(c.Status), cleanText(c.ID), cleanText(c.State), cleanText(c.Verdict),
				)
			} else {
				fmt.Fprintf(&b, "%s %s\n", strings.ToUpper(c.Status), cleanText(c.ID))
			}
			for _, diff := range c.Differences {
				fmt.Fprintf(&b, "  - %s\n", cleanText(diff))
			}
		}
		if report.OK {
			b.WriteString("result: passed\n")
		} else {
			b.WriteString("result: failed\n")
		}
		if _, err := io.WriteString(stdout, b.String()); err != nil {
			printf(stderr, "diffotter: write eval report: %v\n", err)
			return 2
		}
	}
	if *ledger != "" || *export != "" {
		if err := writePilotArtifacts(*ledger, *export, pilotRows, meta, time.Now()); err != nil {
			printf(stderr, "diffotter: %v\n", err)
			return 2
		}
	}
	if !report.OK {
		return 1
	}
	return 0
}

func readEvalManifest(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("eval manifest %s: %w", path, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("eval manifest %s is a directory", path)
	}
	if info.Size() > evalMaxManifestBytes {
		return nil, fmt.Errorf(
			"eval manifest %s is %d bytes (limit %d)", path, info.Size(), evalMaxManifestBytes,
		)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("eval manifest %s: %w", path, err)
	}
	return data, nil
}

func parseEvalManifest(data []byte) (*evalManifest, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var m evalManifest
	if err := dec.Decode(&m); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("invalid eval manifest: file is empty")
		}
		return nil, fmt.Errorf("invalid eval manifest: %v", err)
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("invalid eval manifest: trailing data after the JSON object")
	}

	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	if m.SchemaVersion != evalManifestSchemaVersion {
		add("schemaVersion %d is not supported (want %d)", m.SchemaVersion, evalManifestSchemaVersion)
	}
	if len(m.Cases) == 0 {
		add("cases must contain at least one case")
	}
	seenIDs := map[string]struct{}{}
	for i, c := range m.Cases {
		prefix := fmt.Sprintf("cases[%d]", i)
		if strings.TrimSpace(c.ID) == "" {
			add("%s.id is required", prefix)
		} else if _, exists := seenIDs[c.ID]; exists {
			add("%s.id %q is duplicated", prefix, c.ID)
		} else {
			seenIDs[c.ID] = struct{}{}
		}
		if strings.TrimSpace(c.Repo) == "" {
			add("%s.repo is required", prefix)
		}
		mode := c.Mode
		if mode == "" {
			mode = string(snapshot.ModeWorkingTree)
		}
		switch mode {
		case string(snapshot.ModeWorkingTree), string(snapshot.ModeStaged):
			if strings.TrimSpace(c.Base) != "" {
				add("%s.base is only valid when mode is %q", prefix, snapshot.ModeBase)
			}
		case string(snapshot.ModeBase):
			if strings.TrimSpace(c.Base) == "" {
				add("%s.base is required when mode is %q", prefix, snapshot.ModeBase)
			}
		default:
			add("%s.mode %q is not supported (want working-tree, staged, or base)", prefix, c.Mode)
		}
		state := c.Expect.State
		if state == "" {
			state = string(review.StateCompleted)
		}
		switch state {
		case string(review.StateCompleted), string(review.StateIncomplete), string(review.StateFailed):
		default:
			add("%s.expect.state %q is not supported (want completed, incomplete, or failed)", prefix, c.Expect.State)
		}
		switch c.Expect.Verdict {
		case "", string(review.VerdictClean), string(review.VerdictNeedsAttention), string(review.VerdictUnknown):
		default:
			add("%s.expect.verdict %q is not supported (want clean, needs_attention, or unknown)", prefix, c.Expect.Verdict)
		}
		for j, f := range c.Expect.Findings {
			fp := fmt.Sprintf("%s.expect.findings[%d]", prefix, j)
			switch review.Severity(f.Severity) {
			case review.SeverityInfo, review.SeverityWarning, review.SeverityError:
			default:
				add("%s.severity %q is not supported (want info, warning, or error)", fp, f.Severity)
			}
			if strings.TrimSpace(f.Category) == "" {
				add("%s.category is required", fp)
			}
			if strings.TrimSpace(f.Path) == "" {
				add("%s.path is required", fp)
			}
			switch f.Side {
			case "", string(review.SideNew), string(review.SideOld):
			default:
				add("%s.side %q is not supported (want new or old)", fp, f.Side)
			}
			if f.StartLine < 1 {
				add("%s.startLine must be >= 1", fp)
			}
			if f.EndLine != 0 && f.EndLine < f.StartLine {
				add("%s.endLine %d is before startLine %d", fp, f.EndLine, f.StartLine)
			}
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("invalid eval manifest: %s", strings.Join(problems, "; "))
	}
	return &m, nil
}

func runEvalCase(c evalCase, baseDir string, explicitPolicy *policy.Policy, explicitPolicyPath string, provider engine.Provider) evalCaseReport {
	report := evalCaseReport{
		ID:          c.ID,
		Status:      "pass",
		Matched:     0,
		Missed:      []evalExpectedFinding{},
		Unexpected:  []evalActualFinding{},
		Differences: []string{},
	}
	report.StartedAt = time.Now()
	repoDir := c.Repo
	if !filepath.IsAbs(repoDir) {
		repoDir = filepath.Join(baseDir, repoDir)
	}
	mode := snapshot.ModeWorkingTree
	if c.Mode != "" {
		mode = snapshot.Mode(c.Mode)
	}
	snap, err := snapshot.Capture(snapshot.Options{
		Dir:     repoDir,
		Mode:    mode,
		BaseRef: c.Base,
		Paths:   c.Paths,
	})
	if err != nil {
		report.Status = "error"
		report.Differences = append(report.Differences, "capture failed: "+err.Error())
		report.FinishedAt = time.Now()
		report.Err = err.Error()
		return report
	}

	activePolicy := explicitPolicy
	effectivePolicyPath := explicitPolicyPath
	if activePolicy == nil {
		policyPath, discoverErr := policy.Discover(snap.RepoRoot, snap.RepoRoot)
		if discoverErr != nil {
			report.Status = "error"
			report.Differences = append(report.Differences, "policy discovery failed: "+discoverErr.Error())
			report.FinishedAt = time.Now()
			report.Err = discoverErr.Error()
			return report
		}
		if policyPath != "" {
			loaded, loadErr := policy.Load(policyPath)
			if loadErr != nil {
				report.Status = "error"
				report.Differences = append(report.Differences, "policy load failed: "+loadErr.Error())
				report.FinishedAt = time.Now()
				report.Err = loadErr.Error()
				return report
			}
			activePolicy = loaded
			effectivePolicyPath = policyPath
		} else {
			effectivePolicyPath = "built-in"
		}
	}

	result := engine.Run(context.Background(), snap, engine.Options{Provider: provider, Policy: activePolicy, PolicySource: effectivePolicyPath})
	report.RunID = result.RunID
	report.State = string(result.State)
	report.Verdict = string(result.Verdict)
	report.Coverage = result.Coverage
	report.PolicyRevision = result.PolicyRevision
	report.PolicySource = result.PolicySource
	report.IncompleteReasons = result.IncompleteReasons
	report.SuppressedCount = len(result.Suppressed)
	report.Base = snap.Base
	report.Head = snap.Head
	report.PatchDigest = snap.PatchDigest
	report.Usage = result.Usage

	expectedState := c.Expect.State
	if expectedState == "" {
		expectedState = string(review.StateCompleted)
	}
	if string(result.State) != expectedState {
		report.Differences = append(report.Differences, fmt.Sprintf(
			"state: expected %s, got %s", expectedState, result.State,
		))
	}
	if c.Expect.Verdict != "" && string(result.Verdict) != c.Expect.Verdict {
		report.Differences = append(report.Differences, fmt.Sprintf(
			"verdict: expected %s, got %s", c.Expect.Verdict, result.Verdict,
		))
	}

	used := make([]bool, len(result.Findings))
	for _, expected := range c.Expect.Findings {
		matched := false
		for i, actual := range result.Findings {
			if used[i] || !findingMatchesExpected(actual, expected) {
				continue
			}
			used[i] = true
			matched = true
			report.Matched++
			report.MatchedActuals = append(report.MatchedActuals, actual)
			break
		}
		if matched {
			continue
		}
		report.Missed = append(report.Missed, expected)
		report.Differences = append(report.Differences, "missing finding: "+formatExpectedFinding(expected))
	}
	for i, actual := range result.Findings {
		if used[i] {
			continue
		}
		report.Unexpected = append(report.Unexpected, evalActualFinding{
			Severity: string(actual.Severity),
			Category: actual.Category,
			Message:  actual.Message,
			Evidence: actual.Evidence,
		})
		report.Differences = append(report.Differences, "unexpected finding: "+formatActualFinding(actual))
	}
	if len(report.Differences) > 0 {
		report.Status = "fail"
	}
	report.FinishedAt = time.Now()
	return report
}

func findingMatchesExpected(actual review.Finding, expected evalExpectedFinding) bool {
	if string(actual.Severity) != expected.Severity || actual.Category != expected.Category {
		return false
	}
	if expected.Message != "" && actual.Message != expected.Message {
		return false
	}
	side := expected.Side
	if side == "" {
		side = string(review.SideNew)
	}
	endLine := expected.EndLine
	if endLine == 0 {
		endLine = expected.StartLine
	}
	for _, anchor := range actual.Evidence {
		if anchor.Path == expected.Path &&
			string(anchor.Side) == side &&
			anchor.StartLine == expected.StartLine &&
			anchor.EndLine == endLine {
			return true
		}
	}
	return false
}

func formatExpectedFinding(f evalExpectedFinding) string {
	side := f.Side
	if side == "" {
		side = string(review.SideNew)
	}
	endLine := f.EndLine
	if endLine == 0 {
		endLine = f.StartLine
	}
	return fmt.Sprintf("[%s] %s %s (%s) %s", f.Severity, f.Category, f.Path, side, lineRange(f.StartLine, endLine))
}

func formatActualFinding(f review.Finding) string {
	anchor := review.Evidence{}
	if len(f.Evidence) > 0 {
		anchor = f.Evidence[0]
	}
	return fmt.Sprintf(
		"[%s] %s %s (%s) %s: %s",
		f.Severity, f.Category, anchor.Path, anchor.Side, lineRange(anchor.StartLine, anchor.EndLine), f.Message,
	)
}

func lineRange(start, end int) string {
	if start == end {
		return fmt.Sprintf("line %d", start)
	}
	return fmt.Sprintf("lines %d-%d", start, end)
}
