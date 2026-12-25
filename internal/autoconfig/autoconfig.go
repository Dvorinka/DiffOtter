// Package autoconfig derives deterministic, bounded review-policy suggestions
// from observed repository layout. It is read-only by construction: inspection
// and preview never write configuration, never enable provider or model
// egress, and never change publishing or shadow defaults. Writing the merged
// policy happens only through Apply, which callers must gate behind an
// explicit human confirmation.
//
// Determinism contract: inspection walks the repository in lexical order,
// reads no network, uses no timestamps or randomness, and bounds every read.
// Two runs over an unchanged repository produce byte-identical reports.
package autoconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/policy"
)

// Options bounds every read inspection performs. The zero value is not
// usable; call DefaultOptions.
type Options struct {
	// MaxScanEntries bounds the number of directory entries the walk visits
	// before it stops and reports ScanTruncated.
	MaxScanEntries int
	// MaxGuidelineBytes bounds one guideline file read.
	MaxGuidelineBytes int64
	// MaxGuidelineFiles bounds how many guideline files are read and listed.
	MaxGuidelineFiles int
	// MaxTotalGuidelineBytes bounds the sum of all guideline file reads.
	MaxTotalGuidelineBytes int64
	// MaxLanguages bounds the reported language shares.
	MaxLanguages int
}

// DefaultOptions returns the production inspection bounds.
func DefaultOptions() Options {
	return Options{
		MaxScanEntries:         20000,
		MaxGuidelineBytes:      32 * 1024,
		MaxGuidelineFiles:      8,
		MaxTotalGuidelineBytes: 128 * 1024,
		MaxLanguages:           8,
	}
}

// Guideline file statuses.
const (
	GuidelineStatusOK      = "ok"
	GuidelineStatusRefused = "refused"
)

// Setting statuses describing merge behavior against an existing policy.
const (
	// SettingStatusSuggested means the setting would be added by apply.
	SettingStatusSuggested = "suggested"
	// SettingStatusKeptExisting means an explicit existing value wins and the
	// suggestion is not applied.
	SettingStatusKeptExisting = "kept-existing"
	// SettingStatusAlreadyPresent means the existing policy already carries
	// the suggested value, so apply changes nothing for this setting.
	SettingStatusAlreadyPresent = "already-present"
)

// GuidelineFile describes one detected guideline file. Content is never
// echoed: only the repository-relative path, size, status, refusal reason,
// and a content digest are reported.
type GuidelineFile struct {
	Path   string `json:"path"`
	Bytes  int    `json:"bytes"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	Digest string `json:"digest,omitempty"`
}

// LanguageShare counts files per detected language.
type LanguageShare struct {
	Language string `json:"language"`
	Files    int    `json:"files"`
}

// Observation is the deterministic result of bounded repository inspection.
type Observation struct {
	Languages             []LanguageShare `json:"languages"`
	HasTests              bool            `json:"hasTests"`
	HasCI                 bool            `json:"hasCI"`
	TestFrameworks        []string        `json:"testFrameworks"`
	CISystems             []string        `json:"ciSystems"`
	GuidelineFiles        []GuidelineFile `json:"guidelineFiles"`
	GuidelineFilesSkipped int             `json:"guidelineFilesSkipped"`
	ScanTruncated         bool            `json:"scanTruncated"`

	// hints carries directory observations used only by suggestion building;
	// it is deliberately excluded from the JSON contract.
	hints layoutHints
}

// layoutHints records directory layout facts used by suggestion building.
type layoutHints struct {
	migrationsDir   string
	docsMarkdown    bool
	githubWorkflows bool
}

// SettingSuggestion is one suggested policy setting with its source,
// explanation, and merge status against the existing policy.
type SettingSuggestion struct {
	Setting       string `json:"setting"`
	Value         string `json:"value"`
	Status        string `json:"status"`
	ExistingValue string `json:"existingValue,omitempty"`
	Source        string `json:"source"`
	Explanation   string `json:"explanation"`
}

// Report is the full read-only suggestion preview for one repository.
type Report struct {
	RepoRoot            string                    `json:"repoRoot"`
	Observation         *Observation              `json:"observation"`
	SuggestedProfile    string                    `json:"suggestedProfile"`
	ProfileReason       string                    `json:"profileReason"`
	Settings            []SettingSuggestion       `json:"settings"`
	SuggestedPolicy     *policy.Policy            `json:"suggestedPolicy"`
	ExistingPolicy      *policy.Policy            `json:"existingPolicy,omitempty"`
	ExistingPolicyPath  string                    `json:"existingPolicyPath,omitempty"`
	ExistingPolicyError string                    `json:"existingPolicyError,omitempty"`
	MergedPolicy        *policy.Policy            `json:"mergedPolicy"`
	MergedPolicyJSON    string                    `json:"mergedPolicyJson"`
	NoOp                bool                      `json:"noOp"`
	Explanation         *policy.PolicyExplanation `json:"explanation"`
}

// EffectiveConfig describes the current effective policy across the built-in
// and repository layers, with per-setting sources.
type EffectiveConfig struct {
	RepoRoot    string                    `json:"repoRoot"`
	PolicyPath  string                    `json:"policyPath,omitempty"`
	PolicyError string                    `json:"policyError,omitempty"`
	Explanation *policy.PolicyExplanation `json:"explanation"`
}

// skippedDirs are never descended into during inspection.
var skippedDirs = map[string]struct{}{
	".git": {}, "node_modules": {}, "vendor": {}, "dist": {}, "build": {},
	"target": {}, "out": {}, "coverage": {}, "__pycache__": {}, ".venv": {},
	"venv": {}, ".tox": {}, ".next": {}, ".idea": {}, ".vscode": {},
}

// languageByExtension maps file extensions to language names.
var languageByExtension = map[string]string{
	".go": "Go", ".py": "Python", ".ts": "TypeScript", ".tsx": "TypeScript",
	".js": "JavaScript", ".jsx": "JavaScript", ".mjs": "JavaScript", ".cjs": "JavaScript",
	".rs": "Rust", ".java": "Java", ".rb": "Ruby", ".php": "PHP",
	".cs": "C#", ".c": "C", ".h": "C", ".cpp": "C++", ".hpp": "C++",
	".cc": "C++", ".swift": "Swift", ".kt": "Kotlin", ".kts": "Kotlin",
	".scala": "Scala", ".ex": "Elixir", ".exs": "Elixir", ".erl": "Erlang",
	".lua": "Lua", ".sh": "Shell", ".bash": "Shell", ".sql": "SQL",
	".vue": "Vue", ".svelte": "Svelte", ".dart": "Dart",
}

// testFileSuffixes mark test files by exact suffix match on the base name.
var testFileSuffixes = []string{
	"_test.go", ".test.ts", ".test.tsx", ".test.js", ".test.jsx", ".test.mjs",
	".spec.ts", ".spec.tsx", ".spec.js", ".spec.jsx", "_test.py", "_test.rb",
	"_spec.rb", "Test.php", "_test.rs",
}

// testDirNames mark directories whose presence implies a test convention.
var testDirNames = map[string]struct{}{
	"test": {}, "tests": {}, "__tests__": {}, "spec": {}, "specs": {},
}

// rootGuidelineNames are guideline files looked for at the repository root,
// in this fixed order.
var rootGuidelineNames = []string{
	"AGENTS.md", "CLAUDE.md", "CONTRIBUTING.md", "CODE_OF_CONDUCT.md", "SECURITY.md",
}

// ciDetectors map exact repository-relative paths or directories to CI system
// names, checked in this fixed order.
var ciDetectors = []struct {
	path   string
	dir    bool
	system string
}{
	{".github/workflows", true, "github-actions"},
	{".gitlab-ci.yml", false, "gitlab-ci"},
	{".circleci/config.yml", false, "circleci"},
	{"azure-pipelines.yml", false, "azure-pipelines"},
	{"bitbucket-pipelines.yml", false, "bitbucket-pipelines"},
	{"Jenkinsfile", false, "jenkins"},
	{".buildkite", true, "buildkite"},
}

// errScanCap aborts the directory walk once MaxScanEntries is exceeded.
var errScanCap = errors.New("scan entry cap reached")

// Inspect walks repoRoot within opts bounds and reports observed language,
// test, CI, and guideline conventions. It reads no file content except
// bounded guideline reads, follows no symlinks, and makes no network calls.
func Inspect(repoRoot string, opts Options) (*Observation, error) {
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	obs := &Observation{
		Languages:      []LanguageShare{},
		TestFrameworks: []string{},
		CISystems:      []string{},
		GuidelineFiles: []GuidelineFile{},
	}
	langCounts := make(map[string]int)
	testFrameworks := make(map[string]struct{})
	ciSystems := make(map[string]struct{})
	entries := 0

	walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if path == root {
				return nil
			}
			if _, skip := skippedDirs[d.Name()]; skip {
				return filepath.SkipDir
			}
			entries++
			if entries > opts.MaxScanEntries {
				obs.ScanTruncated = true
				return errScanCap
			}
			if _, isTestDir := testDirNames[d.Name()]; isTestDir {
				obs.HasTests = true
			}
			switch d.Name() {
			case "migrations", "migrate":
				if obs.hints.migrationsDir == "" || rel < obs.hints.migrationsDir {
					obs.hints.migrationsDir = rel
				}
			case ".github":
				// The workflows child is detected when visited.
			}
			for _, det := range ciDetectors {
				if det.dir && rel == det.path {
					ciSystems[det.system] = struct{}{}
					obs.HasCI = true
					if det.system == "github-actions" {
						obs.hints.githubWorkflows = true
					}
				}
			}
			return nil
		}
		entries++
		if entries > opts.MaxScanEntries {
			obs.ScanTruncated = true
			return errScanCap
		}
		name := d.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if lang, ok := languageByExtension[ext]; ok {
			langCounts[lang]++
		}
		if isTestFile(name) {
			obs.HasTests = true
			addTestFramework(testFrameworks, name, ext)
		}
		if ext == ".md" && filepath.ToSlash(filepath.Dir(rel)) == "docs" {
			obs.hints.docsMarkdown = true
		}
		for _, det := range ciDetectors {
			if !det.dir && rel == det.path {
				ciSystems[det.system] = struct{}{}
				obs.HasCI = true
			}
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, errScanCap) {
		return nil, walkErr
	}

	for lang, count := range langCounts {
		obs.Languages = append(obs.Languages, LanguageShare{Language: lang, Files: count})
	}
	sort.Slice(obs.Languages, func(i, j int) bool {
		if obs.Languages[i].Files != obs.Languages[j].Files {
			return obs.Languages[i].Files > obs.Languages[j].Files
		}
		return obs.Languages[i].Language < obs.Languages[j].Language
	})
	if len(obs.Languages) > opts.MaxLanguages {
		obs.Languages = obs.Languages[:opts.MaxLanguages]
	}
	for fw := range testFrameworks {
		obs.TestFrameworks = append(obs.TestFrameworks, fw)
	}
	sort.Strings(obs.TestFrameworks)
	for system := range ciSystems {
		obs.CISystems = append(obs.CISystems, system)
	}
	sort.Strings(obs.CISystems)

	obs.GuidelineFiles, obs.GuidelineFilesSkipped = readGuidelines(root, opts)
	return obs, nil
}

func isTestFile(name string) bool {
	for _, suffix := range testFileSuffixes {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return strings.HasPrefix(name, "test_") && strings.HasSuffix(name, ".py")
}

func addTestFramework(frameworks map[string]struct{}, name, ext string) {
	switch {
	case strings.HasSuffix(name, "_test.go"):
		frameworks["go-test"] = struct{}{}
	case strings.HasSuffix(name, "_test.rs"):
		frameworks["cargo-test"] = struct{}{}
	case strings.HasSuffix(name, "_test.py") || (strings.HasPrefix(name, "test_") && ext == ".py"):
		frameworks["pytest"] = struct{}{}
	case strings.HasSuffix(name, "_spec.rb") || strings.HasSuffix(name, "_test.rb"):
		frameworks["rspec"] = struct{}{}
	case strings.HasSuffix(name, "Test.php"):
		frameworks["phpunit"] = struct{}{}
	case strings.Contains(name, ".test.") || strings.Contains(name, ".spec."):
		frameworks["js-test"] = struct{}{}
	}
}

// readGuidelines reads the bounded guideline file set in deterministic order:
// root guideline names first, then docs/*.md in lexical order. Unsafe,
// oversized, non-UTF8, or unreadable files are refused with an explicit
// reason; content is never returned, only a digest.
func readGuidelines(root string, opts Options) ([]GuidelineFile, int) {
	candidates := append([]string(nil), rootGuidelineNames...)
	docsEntries, err := os.ReadDir(filepath.Join(root, "docs"))
	if err == nil {
		var docsMD []string
		for _, e := range docsEntries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			docsMD = append(docsMD, "docs/"+e.Name())
		}
		sort.Strings(docsMD)
		candidates = append(candidates, docsMD...)
	}
	files := make([]GuidelineFile, 0, len(candidates))
	skipped := 0
	var totalBytes int64
	for _, rel := range candidates {
		// Candidates that do not exist are not detections and are not
		// listed; only present but unsafe or malformed files are refused.
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			continue
		}
		if len(files) >= opts.MaxGuidelineFiles {
			skipped++
			continue
		}
		files = append(files, readOneGuideline(root, rel, opts, &totalBytes))
	}
	return files, skipped
}

func readOneGuideline(root, rel string, opts Options, totalBytes *int64) GuidelineFile {
	gf := GuidelineFile{Path: rel, Status: GuidelineStatusRefused}
	full := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Lstat(full)
	if err != nil {
		gf.Reason = "refused: unreadable"
		return gf
	}
	if info.Mode()&os.ModeSymlink != 0 {
		gf.Reason = "refused: symlink"
		return gf
	}
	if !info.Mode().IsRegular() {
		gf.Reason = "refused: not a regular file"
		return gf
	}
	gf.Bytes = int(info.Size())
	if info.Size() > opts.MaxGuidelineBytes {
		gf.Reason = fmt.Sprintf("refused: oversized (%d bytes, limit %d)", info.Size(), opts.MaxGuidelineBytes)
		return gf
	}
	if *totalBytes+info.Size() > opts.MaxTotalGuidelineBytes {
		gf.Reason = fmt.Sprintf("refused: total guideline read cap (%d bytes) exceeded", opts.MaxTotalGuidelineBytes)
		return gf
	}
	data, err := os.ReadFile(full)
	if err != nil {
		gf.Reason = "refused: unreadable"
		return gf
	}
	if !utf8.Valid(data) {
		gf.Reason = "refused: not valid UTF-8"
		return gf
	}
	*totalBytes += info.Size()
	sum := sha256.Sum256(data)
	gf.Status = GuidelineStatusOK
	gf.Digest = hex.EncodeToString(sum[:8])
	return gf
}

// Suggest inspects repoRoot, loads any existing .diffotter.json, and builds
// the deterministic suggestion preview. It never writes anything.
func Suggest(repoRoot string, opts Options) (*Report, error) {
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return nil, err
	}
	obs, err := Inspect(root, opts)
	if err != nil {
		return nil, err
	}
	effective, err := Explain(root)
	if err != nil {
		return nil, err
	}
	report := &Report{
		RepoRoot:    root,
		Observation: obs,
		Settings:    []SettingSuggestion{},
		Explanation: effective.Explanation,
	}
	if effective.PolicyError != "" {
		report.ExistingPolicyError = effective.PolicyError
	}
	if effective.PolicyPath != "" && effective.PolicyError == "" {
		report.ExistingPolicyPath = effective.PolicyPath
		report.ExistingPolicy, _ = policy.Load(filepath.Join(root, filepath.FromSlash(effective.PolicyPath)))
	}
	report.buildSuggestions()
	report.MergedPolicy = MergePolicies(report.ExistingPolicy, report.SuggestedPolicy)
	if err := report.MergedPolicy.Validate(); err != nil {
		return nil, fmt.Errorf("merged policy invalid: %w", err)
	}
	encoded, err := json.MarshalIndent(report.MergedPolicy, "", "  ")
	if err != nil {
		return nil, err
	}
	report.MergedPolicyJSON = string(encoded) + "\n"
	report.NoOp = len(report.Settings) == 0 ||
		(report.ExistingPolicy != nil && policiesEqual(report.MergedPolicy, report.ExistingPolicy))
	return report, nil
}

// Explain loads the repository policy file when present and resolves the
// effective configuration across the built-in and repository layers.
func Explain(repoRoot string) (*EffectiveConfig, error) {
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return nil, err
	}
	cfg := &EffectiveConfig{RepoRoot: root}
	layers := []policy.PolicyLayer{
		{Scope: "built-in", Source: "defaults", Policy: &policy.Policy{SchemaVersion: policy.SchemaVersion}},
	}
	candidate := filepath.Join(root, policy.FileName)
	if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
		cfg.PolicyPath = policy.FileName
		p, loadErr := policy.Load(candidate)
		if loadErr != nil {
			cfg.PolicyError = loadErr.Error()
		} else {
			layers = append(layers, policy.PolicyLayer{
				Scope: "repository", Source: policy.FileName, Policy: p,
			})
		}
	}
	explanation := policy.ResolveHierarchy(layers...)
	cfg.Explanation = &explanation
	return cfg, nil
}

// buildSuggestions derives the suggested profile, settings, and additive
// policy block from the observation, and records per-setting merge status
// against the existing policy.
func (r *Report) buildSuggestions() {
	obs := r.Observation
	profile, reason := suggestProfile(obs)
	r.SuggestedProfile = profile
	r.ProfileReason = reason
	suggested := &policy.Policy{SchemaVersion: policy.SchemaVersion, Profile: profile}

	profileStatus := SettingStatusSuggested
	profileExisting := ""
	if r.ExistingPolicy != nil && r.ExistingPolicy.Profile != "" {
		profileExisting = r.ExistingPolicy.Profile
		if r.ExistingPolicy.Profile == profile {
			profileStatus = SettingStatusAlreadyPresent
		} else {
			profileStatus = SettingStatusKeptExisting
		}
	}
	r.Settings = append(r.Settings, SettingSuggestion{
		Setting:       "profile",
		Value:         profile,
		Status:        profileStatus,
		ExistingValue: profileExisting,
		Source:        profileEvidence(obs),
		Explanation:   reason,
	})

	if goFiles := languageFiles(obs, "Go"); goFiles > 0 {
		suggested.Docstrings = &policy.DocstringsPolicy{Enabled: true}
		status := SettingStatusSuggested
		existingValue := ""
		if r.ExistingPolicy != nil && r.ExistingPolicy.Docstrings != nil {
			status = SettingStatusKeptExisting
			existingValue = fmt.Sprintf("%t", r.ExistingPolicy.Docstrings.Enabled)
		}
		r.Settings = append(r.Settings, SettingSuggestion{
			Setting:       "docstrings.enabled",
			Value:         "true",
			Status:        status,
			ExistingValue: existingValue,
			Source:        fmt.Sprintf("%d Go files detected", goFiles),
			Explanation:   "Opt-in deterministic Go docstring suggestions for changed functions; remains off unless explicitly applied.",
		})
	}

	for _, hint := range pathInstructionHints(obs.hints) {
		if suggested.Output == nil {
			suggested.Output = &policy.OutputPolicy{}
		}
		suggested.Output.PathInstructions = append(suggested.Output.PathInstructions, policy.PathInstruction{
			Pattern: hint.pattern, Instruction: hint.instruction,
		})
		status := SettingStatusSuggested
		existingValue := ""
		if r.ExistingPolicy != nil && r.ExistingPolicy.Output != nil {
			for _, pi := range r.ExistingPolicy.Output.PathInstructions {
				if pi.Pattern == hint.pattern {
					status = SettingStatusAlreadyPresent
					existingValue = pi.Instruction
					break
				}
			}
		}
		r.Settings = append(r.Settings, SettingSuggestion{
			Setting:       fmt.Sprintf("output.pathInstructions[%s]", hint.pattern),
			Value:         hint.instruction,
			Status:        status,
			ExistingValue: existingValue,
			Source:        hint.source,
			Explanation:   hint.instruction,
		})
	}
	if err := suggested.Validate(); err != nil {
		// Construction above only emits validated patterns; a failure here
		// means a heuristic produced something unacceptable, so suggest
		// nothing rather than an invalid block.
		r.SuggestedPolicy = &policy.Policy{SchemaVersion: policy.SchemaVersion}
		r.Settings = nil
		return
	}
	r.SuggestedPolicy = suggested
}

// suggestProfile implements the documented deterministic profile heuristic:
//   - assertive when tests, CI, and at least one readable guideline file are
//     all detected (a verified repository keeps every finding active);
//   - quiet when neither tests nor CI are detected (only errors stay active
//     until verification exists);
//   - chill otherwise (the middle default).
func suggestProfile(obs *Observation) (string, string) {
	guidelinesOK := 0
	for _, gf := range obs.GuidelineFiles {
		if gf.Status == GuidelineStatusOK {
			guidelinesOK++
		}
	}
	switch {
	case obs.HasTests && obs.HasCI && guidelinesOK > 0:
		return policy.ProfileAssertive,
			"tests, CI, and guideline files detected: a verified repository keeps every finding active"
	case !obs.HasTests && !obs.HasCI:
		return policy.ProfileQuiet,
			"no tests or CI detected: only error findings stay active until verification exists"
	default:
		return policy.ProfileChill,
			"tests or CI detected without a full guideline set: warnings and errors stay active"
	}
}

func profileEvidence(obs *Observation) string {
	return fmt.Sprintf("tests=%t ci=%t guidelines=%d languages=%s",
		obs.HasTests, obs.HasCI, len(obs.GuidelineFiles), languageSummary(obs))
}

func languageSummary(obs *Observation) string {
	parts := make([]string, 0, len(obs.Languages))
	for _, l := range obs.Languages {
		parts = append(parts, fmt.Sprintf("%s(%d)", l.Language, l.Files))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, " ")
}

func languageFiles(obs *Observation, language string) int {
	for _, l := range obs.Languages {
		if l.Language == language {
			return l.Files
		}
	}
	return 0
}

type pathHint struct {
	pattern     string
	instruction string
	source      string
}

// pathInstructionHints returns validated path instruction suggestions in a
// fixed deterministic order: migrations, CI workflows, then docs.
func pathInstructionHints(hints layoutHints) []pathHint {
	var out []pathHint
	if hints.migrationsDir != "" {
		out = append(out, pathHint{
			pattern:     hints.migrationsDir + "/*.sql",
			instruction: "Migration changes: verify backward compatibility, rollback safety, and bounded backfills.",
			source:      fmt.Sprintf("migrations directory detected at %s", hints.migrationsDir),
		})
	}
	if hints.githubWorkflows {
		out = append(out, pathHint{
			pattern:     ".github/workflows/*",
			instruction: "CI workflow changes: verify triggers, permissions, and secret handling.",
			source:      "CI workflow directory detected at .github/workflows",
		})
	}
	if hints.docsMarkdown {
		out = append(out, pathHint{
			pattern:     "docs/*.md",
			instruction: "Documentation changes: keep commands and examples in sync with behavior.",
			source:      "markdown files detected in docs/",
		})
	}
	return out
}

// MergePolicies merges the additive suggestion block into the existing
// policy. Existing explicit settings always win: a configured profile,
// docstrings block, or output field is never overridden, and suggested path
// instructions are appended only for patterns the existing policy does not
// already carry, up to the policy cap.
func MergePolicies(existing, suggested *policy.Policy) *policy.Policy {
	merged := &policy.Policy{SchemaVersion: policy.SchemaVersion}
	if existing != nil {
		*merged = *existing
		merged.SchemaVersion = policy.SchemaVersion
		if existing.Suppressions != nil {
			merged.Suppressions = append([]policy.Suppression(nil), existing.Suppressions...)
		}
	}
	if suggested == nil {
		return merged
	}
	if merged.Profile == "" && suggested.Profile != "" {
		merged.Profile = suggested.Profile
	}
	if merged.Docstrings == nil && suggested.Docstrings != nil {
		docstrings := *suggested.Docstrings
		merged.Docstrings = &docstrings
	}
	if suggested.Output != nil {
		if merged.Output == nil {
			output := *suggested.Output
			output.PathInstructions = append([]policy.PathInstruction(nil), suggested.Output.PathInstructions...)
			merged.Output = &output
		} else {
			output := *merged.Output
			output.PathInstructions = append([]policy.PathInstruction(nil), merged.Output.PathInstructions...)
			seen := make(map[string]struct{}, len(output.PathInstructions))
			for _, pi := range output.PathInstructions {
				seen[pi.Pattern] = struct{}{}
			}
			for _, pi := range suggested.Output.PathInstructions {
				if len(output.PathInstructions) >= policy.MaxOutputPathInstructions {
					break
				}
				if _, dup := seen[pi.Pattern]; dup {
					continue
				}
				seen[pi.Pattern] = struct{}{}
				output.PathInstructions = append(output.PathInstructions, pi)
			}
			merged.Output = &output
		}
	}
	return merged
}

func policiesEqual(a, b *policy.Policy) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ja) == string(jb)
}

// Apply writes the report's merged policy to <repoRoot>/.diffotter.json
// atomically (temporary file plus rename in the same directory). It refuses
// to write when the report is a no-op, when the existing policy is invalid,
// when the target is a symlink or non-regular file, or when the merged policy
// fails validation. Preview paths never call Apply.
func Apply(repoRoot string, report *Report) (string, string, error) {
	if report == nil {
		return "", "", errors.New("no suggestion report")
	}
	if report.NoOp {
		return "", "", errors.New("nothing to apply; the policy already matches the suggestions")
	}
	if report.ExistingPolicyError != "" {
		return "", "", fmt.Errorf("existing policy is invalid: %s", report.ExistingPolicyError)
	}
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", "", err
	}
	if report.MergedPolicy == nil {
		return "", "", errors.New("no merged policy to apply")
	}
	if err := report.MergedPolicy.Validate(); err != nil {
		return "", "", fmt.Errorf("merged policy invalid: %w", err)
	}
	encoded, err := json.MarshalIndent(report.MergedPolicy, "", "  ")
	if err != nil {
		return "", "", err
	}
	encoded = append(encoded, '\n')
	// Round-trip through the strict parser so a write can never land a
	// policy this build would reject.
	if _, err := policy.Parse(encoded); err != nil {
		return "", "", fmt.Errorf("merged policy does not round-trip: %w", err)
	}
	target := filepath.Join(root, policy.FileName)
	if info, statErr := os.Lstat(target); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", "", errors.New("refusing to write through a symlinked .diffotter.json")
		}
		if !info.Mode().IsRegular() {
			return "", "", errors.New("refusing to overwrite a non-regular .diffotter.json")
		}
		// Re-check the on-disk state so a stale report can never overwrite
		// a policy that already matches the merge result.
		if current, loadErr := policy.Load(target); loadErr == nil && policiesEqual(current, report.MergedPolicy) {
			return "", "", errors.New("nothing to apply; the policy already matches the suggestions")
		}
	}
	tmp, err := os.CreateTemp(root, ".diffotter.json.tmp-")
	if err != nil {
		return "", "", err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return "", "", err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return "", "", err
	}
	if err := tmp.Close(); err != nil {
		return "", "", err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return "", "", err
	}
	return policy.FileName, report.MergedPolicy.Revision(), nil
}
