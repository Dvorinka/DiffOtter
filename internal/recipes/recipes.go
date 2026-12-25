// Package recipes builds named, opt-in finishing-touch recipes from stored
// review facts (parsed snapshot files, findings, existing deterministic
// suggestions and docstrings, PR metadata when available). Recipes are
// deterministic, human-requested only, and never executed or applied by
// DiffOtter: a patch-kind recipe emits validated unified diff hunks for a
// human to copy and apply manually, and a prompt-kind recipe emits a bounded
// supervised agent prompt for a human to review and run themselves. This
// package contains no file-write, apply, exec, commit, push, or network code
// path.
package recipes

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

// isTestPath reports whether a repository-relative path looks like a test
// file. Mirrors engine.IsTestPath to avoid a circular import.
func isTestPath(p string) bool {
	lower := strings.ToLower(p)
	return strings.HasSuffix(lower, "_test.go") ||
		strings.Contains(lower, ".test.") ||
		strings.Contains(lower, ".spec.") ||
		strings.HasPrefix(lower, "tests/")
}

// isCodePath reports whether a repository-relative path is a supported code
// file. Mirrors engine.IsCodePath to avoid a circular import.
func isCodePath(p string) bool {
	switch filepath.Ext(strings.ToLower(p)) {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".py", ".rs", ".java", ".sql":
		return true
	default:
		return false
	}
}

// contextLines is the number of surrounding new-side lines included on each
// side of a changed line in an emitted patch hunk, matching the suggest
// package so standard patch tools can locate the target.
const contextLines = 3

// maxHunksPerRecipe bounds the patch hunks one recipe emits.
const maxHunksPerRecipe = 20

// maxPromptFiles bounds the files listed in one prompt recipe.
const maxPromptFiles = 30

// Secret patterns reused from the suggest package so a recipe never embeds
// credential material.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})\b`),
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
	regexp.MustCompile(`\b(?:sk|rk)_live_[0-9A-Za-z]{16,}\b`),
	regexp.MustCompile(`\bsk-(?:proj-|ant-)?[A-Za-z0-9_-]{20,}\b`),
	regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`),
	regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
}

// Input carries the stored review facts a recipe run needs. All fields are
// derived from the captured snapshot and stored run; nothing is fetched.
type Input struct {
	// Parsed is the parsed unified diff of the captured snapshot.
	Parsed []patch.File
	// Findings are the active review findings for the run.
	Findings []review.Finding
	// Docstrings are the existing deterministic docstring suggestions (R30-07).
	Docstrings []review.DocstringSuggestion
	// Complete reports whether the snapshot and run are complete. Incomplete
	// snapshots report explicit caveats and never pretend clean.
	Complete bool
	// IncompleteReasons lists the explicit reasons the snapshot or run is
	// incomplete, when Complete is false.
	IncompleteReasons []string
	// HeadSHA is the exact reviewed head commit, when available.
	HeadSHA string
	// BaseSHA is the exact reviewed base commit, when available.
	BaseSHA string
	// RepoFullName is the repository identity, when available.
	RepoFullName string
	// PullNumber is the pull request number, when available (0 for local runs).
	PullNumber int64
	// PRTitle is the bounded pull request title, when available.
	PRTitle string
	// Policy is the effective finishing-touches policy section.
	Policy *policy.FinishingTouchesPolicy
}

// recipe defines one named finishing-touch recipe.
type recipe struct {
	name         string
	title        string
	kind         string
	summary      string
	instructions string
	build        func(in Input, customInstructions string) review.FinishingTouchRecipe
}

// recipes lists the supported named recipes in deterministic order.
var recipes = []recipe{
	{
		name:         policy.RecipeFormatCleanup,
		title:        "Format cleanup",
		kind:         review.FinishingTouchKindPatch,
		summary:      "Trim trailing whitespace on visible added lines.",
		instructions: "Review each hunk and apply it manually. Only visible added lines with trailing whitespace are included; clean files are skipped.",
		build:        buildFormatCleanup,
	},
	{
		name:         policy.RecipeImportCleanup,
		title:        "Import cleanup",
		kind:         review.FinishingTouchKindPrompt,
		summary:      "Supervised prompt listing changed files with import lines to review for unused imports.",
		instructions: "Review the listed files and import lines, remove only imports you confirm are unused, and run the project tests afterwards. DiffOtter does not modify files.",
		build:        buildImportCleanup,
	},
	{
		name:         policy.RecipeDocstringScaffold,
		title:        "Docstring scaffold",
		kind:         review.FinishingTouchKindPatch,
		summary:      "Reuse deterministic docstring suggestions as reviewable patch hunks.",
		instructions: "Review each suggested doc comment and apply the hunks manually. Skip any suggestion that does not match your documentation style.",
		build:        buildDocstringScaffold,
	},
	{
		name:         policy.RecipeTestScaffold,
		title:        "Test scaffold",
		kind:         review.FinishingTouchKindPrompt,
		summary:      "Supervised prompt listing changed code files that lack test updates, with suggested test paths.",
		instructions: "Add focused tests for the listed changed code files at the suggested paths. DiffOtter never fabricates coverage; verify each suggestion against the actual change.",
		build:        buildTestScaffold,
	},
	{
		name:         policy.RecipeChangelogEntry,
		title:        "Changelog entry",
		kind:         review.FinishingTouchKindPrompt,
		summary:      "Supervised prompt with a deterministic suggested changelog entry anchored to snapshot facts.",
		instructions: "Review the suggested entry, edit it to match your changelog format, and add it manually. DiffOtter never writes files.",
		build:        buildChangelogEntry,
	},
}

// Generate builds the finishing-touch recipe results for the given input.
// When the policy is nil or disabled, it returns nil so default output is
// unchanged. Results are deterministic: recipes are processed in fixed order
// and all output is sorted and bounded.
func Generate(in Input) []review.FinishingTouchRecipe {
	if in.Policy == nil || !in.Policy.Enabled {
		return nil
	}
	enabled := in.Policy.EffectiveRecipes()
	if len(enabled) == 0 {
		return nil
	}
	enabledSet := make(map[string]struct{}, len(enabled))
	for _, name := range enabled {
		enabledSet[name] = struct{}{}
	}
	var out []review.FinishingTouchRecipe
	for _, r := range recipes {
		if _, ok := enabledSet[r.name]; !ok {
			continue
		}
		custom := ""
		if in.Policy.Instructions != nil {
			custom = in.Policy.Instructions[r.name]
		}
		result := r.build(in, custom)
		result.ID = "recipe_" + r.name
		result.Name = r.name
		result.Kind = r.kind
		if result.Title == "" {
			result.Title = r.title
		}
		if result.Instructions == "" {
			result.Instructions = r.instructions
		}
		if custom != "" {
			result.CustomInstructions = custom
		}
		if err := result.Validate(); err != nil {
			// A recipe that fails validation is reported as skipped with the
			// explicit reason rather than silently dropped.
			out = append(out, review.FinishingTouchRecipe{
				ID:         "recipe_" + r.name,
				Name:       r.name,
				Title:      r.title,
				Kind:       r.kind,
				Status:     review.FinishingTouchStatusSkipped,
				Summary:    r.summary,
				SkipReason: fmt.Sprintf("recipe output failed validation: %v", err),
			})
			continue
		}
		out = append(out, result)
	}
	return out
}

// incompleteCaveat returns the explicit caveat prefix for incomplete
// snapshots, or an empty string when the snapshot is complete.
func incompleteCaveat(in Input) string {
	if in.Complete {
		return ""
	}
	reasons := in.IncompleteReasons
	if len(reasons) == 0 {
		reasons = []string{"snapshot or run marked incomplete"}
	}
	return fmt.Sprintf("Caveat: this snapshot is incomplete (%s); results describe only captured facts and must not be treated as clean. ",
		strings.Join(reasons, "; "))
}

// --- format-cleanup (patch) ---

var trailingWhitespaceRe = regexp.MustCompile(`[ \t]+$`)

// buildFormatCleanup scans visible added lines for trailing whitespace and
// emits validated patch hunks that trim it. Files with no trailing whitespace
// on added lines, binary files, and deleted files are skipped.
func buildFormatCleanup(in Input, custom string) review.FinishingTouchRecipe {
	base := review.FinishingTouchRecipe{
		Title:  "Format cleanup",
		Status: review.FinishingTouchStatusAvailable,
	}
	if !in.Complete {
		base.Status = review.FinishingTouchStatusSkipped
		base.SkipReason = "snapshot or run is incomplete; format cleanup requires a complete snapshot"
		base.Summary = incompleteCaveat(in) + "Format cleanup skipped."
		return base
	}
	type hunkTarget struct {
		path    string
		line    int
		oldText string
		newText string
	}
	var targets []hunkTarget
	var files []string
	for _, file := range in.Parsed {
		if file.Binary || file.Path == "" || len(file.Added) == 0 {
			continue
		}
		fileHasTarget := false
		for _, added := range file.Added {
			if !trailingWhitespaceRe.MatchString(added.Text) {
				continue
			}
			trimmed := trailingWhitespaceRe.ReplaceAllString(added.Text, "")
			if trimmed == added.Text {
				continue
			}
			if !file.HasNewRange(added.Number, added.Number) {
				continue
			}
			targets = append(targets, hunkTarget{
				path:    file.Path,
				line:    added.Number,
				oldText: added.Text,
				newText: trimmed,
			})
			fileHasTarget = true
			if len(targets) >= maxHunksPerRecipe {
				break
			}
		}
		if fileHasTarget {
			files = append(files, file.Path)
		}
		if len(targets) >= maxHunksPerRecipe {
			break
		}
	}
	if len(targets) == 0 {
		base.Status = review.FinishingTouchStatusSkipped
		base.SkipReason = "no visible added lines with trailing whitespace found"
		base.Summary = "All visible added lines are free of trailing whitespace."
		return base
	}
	byPath := make(map[string]patch.File, len(in.Parsed))
	for _, f := range in.Parsed {
		if f.Path != "" {
			byPath[f.Path] = f
		}
	}
	var hunks []review.FinishingTouchPatchHunk
	for _, t := range targets {
		file, ok := byPath[t.path]
		if !ok {
			continue
		}
		diff, err := buildSingleLineHunk(file, t.path, t.line, t.oldText, &t.newText)
		if err != nil {
			continue
		}
		if err := validateRecipeDiff(diff, t.path); err != nil {
			continue
		}
		if containsSecret(diff) {
			continue
		}
		hunks = append(hunks, review.FinishingTouchPatchHunk{
			Path:      t.path,
			StartLine: t.line,
			EndLine:   t.line,
			Diff:      diff,
		})
	}
	if len(hunks) == 0 {
		base.Status = review.FinishingTouchStatusSkipped
		base.SkipReason = "no valid patch hunks could be built for the detected trailing whitespace"
		base.Summary = "Trailing whitespace was detected but no valid reviewable hunks could be constructed."
		return base
	}
	sort.Slice(hunks, func(i, j int) bool {
		if hunks[i].Path != hunks[j].Path {
			return hunks[i].Path < hunks[j].Path
		}
		return hunks[i].StartLine < hunks[j].StartLine
	})
	sort.Strings(files)
	base.Status = review.FinishingTouchStatusAvailable
	base.Summary = fmt.Sprintf("%sTrim trailing whitespace on %d added line(s) across %d file(s). Human approval only; never applied automatically.", incompleteCaveat(in), len(hunks), len(files))
	base.Files = files
	base.PatchHunks = hunks
	return base
}

// --- import-cleanup (prompt) ---

var importLineRe = regexp.MustCompile(`^\s*(import\s|from\s+\S+\s+import\s|#include\s|use\s+\S+;|require\s*\()`)

// buildImportCleanup emits a supervised prompt listing changed code files
// with their visible import lines for a human to review for unused imports.
func buildImportCleanup(in Input, custom string) review.FinishingTouchRecipe {
	base := review.FinishingTouchRecipe{
		Title:  "Import cleanup",
		Status: review.FinishingTouchStatusAvailable,
	}
	if !in.Complete {
		base.Status = review.FinishingTouchStatusSkipped
		base.SkipReason = "snapshot or run is incomplete; import cleanup requires a complete snapshot"
		base.Summary = incompleteCaveat(in) + "Import cleanup skipped."
		return base
	}
	type fileImports struct {
		path  string
		lines []string
	}
	var entries []fileImports
	for _, file := range in.Parsed {
		if file.Binary || file.Path == "" || !isCodePath(file.Path) || isTestPath(file.Path) {
			continue
		}
		var importLines []string
		for _, added := range file.Added {
			if importLineRe.MatchString(added.Text) {
				importLines = append(importLines, fmt.Sprintf("line %d: %s", added.Number, strings.TrimSpace(added.Text)))
				if len(importLines) >= 10 {
					break
				}
			}
		}
		if len(importLines) > 0 {
			entries = append(entries, fileImports{path: file.Path, lines: importLines})
			if len(entries) >= maxPromptFiles {
				break
			}
		}
	}
	if len(entries) == 0 {
		base.Status = review.FinishingTouchStatusSkipped
		base.SkipReason = "no changed code files with visible added import lines found"
		base.Summary = "No added import lines are visible in the changed code files."
		return base
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	var b strings.Builder
	b.WriteString(incompleteCaveat(in))
	b.WriteString("Review the following changed files for unused imports. ")
	b.WriteString("Only remove imports you confirm are unused, then run the project tests. ")
	b.WriteString("This is a supervised prompt for a human or a human-driven coding agent; DiffOtter does not modify files, commit, or push.\n\n")
	var files []string
	for _, e := range entries {
		files = append(files, e.path)
		fmt.Fprintf(&b, "## %s\n", e.path)
		for _, line := range e.lines {
			fmt.Fprintf(&b, "- %s\n", line)
		}
		b.WriteString("\n")
	}
	if custom != "" {
		fmt.Fprintf(&b, "Additional instructions: %s\n", custom)
	}
	prompt := b.String()
	if len(prompt) > review.MaxFinishingTouchPromptBytes {
		prompt = prompt[:review.MaxFinishingTouchPromptBytes]
	}
	base.Status = review.FinishingTouchStatusAvailable
	base.Summary = fmt.Sprintf("%sReview added import lines in %d file(s) for unused imports. Human approval only; never applied automatically.", incompleteCaveat(in), len(entries))
	base.Files = files
	base.PromptText = prompt
	return base
}

// --- docstring-scaffold (patch) ---

// buildDocstringScaffold reuses the existing deterministic docstring
// suggestions (R30-07) as reviewable patch hunks. When no docstring
// suggestions exist, the recipe is skipped with an explicit reason.
func buildDocstringScaffold(in Input, custom string) review.FinishingTouchRecipe {
	base := review.FinishingTouchRecipe{
		Title:  "Docstring scaffold",
		Status: review.FinishingTouchStatusAvailable,
	}
	if !in.Complete {
		base.Status = review.FinishingTouchStatusSkipped
		base.SkipReason = "snapshot or run is incomplete; docstring scaffold requires a complete snapshot"
		base.Summary = incompleteCaveat(in) + "Docstring scaffold skipped."
		return base
	}
	if len(in.Docstrings) == 0 {
		base.Status = review.FinishingTouchStatusSkipped
		base.SkipReason = "no deterministic docstring suggestions are available for this run (enable docstrings.enabled or add changed Go functions without doc comments)"
		base.Summary = "No docstring suggestions were generated for this run."
		return base
	}
	byPath := make(map[string]patch.File, len(in.Parsed))
	for _, f := range in.Parsed {
		if f.Path != "" {
			byPath[f.Path] = f
		}
	}
	var hunks []review.FinishingTouchPatchHunk
	var files []string
	seenFiles := make(map[string]struct{})
	for _, d := range in.Docstrings {
		if len(hunks) >= maxHunksPerRecipe {
			break
		}
		file, ok := byPath[d.Path]
		if !ok {
			continue
		}
		if !file.HasNewRange(d.StartLine, d.EndLine) {
			continue
		}
		if err := validateRecipeDiff(d.Diff, d.Path); err != nil {
			continue
		}
		if containsSecret(d.Diff) {
			continue
		}
		hunks = append(hunks, review.FinishingTouchPatchHunk{
			Path:      d.Path,
			StartLine: d.StartLine,
			EndLine:   d.EndLine,
			Diff:      d.Diff,
		})
		if _, seen := seenFiles[d.Path]; !seen {
			seenFiles[d.Path] = struct{}{}
			files = append(files, d.Path)
		}
	}
	if len(hunks) == 0 {
		base.Status = review.FinishingTouchStatusSkipped
		base.SkipReason = "docstring suggestions exist but none produced valid reviewable patch hunks"
		base.Summary = "Docstring suggestions could not be converted to valid reviewable hunks."
		return base
	}
	sort.Slice(hunks, func(i, j int) bool {
		if hunks[i].Path != hunks[j].Path {
			return hunks[i].Path < hunks[j].Path
		}
		return hunks[i].StartLine < hunks[j].StartLine
	})
	sort.Strings(files)
	base.Status = review.FinishingTouchStatusAvailable
	base.Summary = fmt.Sprintf("%sApply %d deterministic docstring suggestion(s) across %d file(s) as reviewable patch hunks. Human approval only; never applied automatically.", incompleteCaveat(in), len(hunks), len(files))
	base.Files = files
	base.PatchHunks = hunks
	return base
}

// --- test-scaffold (prompt) ---

// buildTestScaffold emits a supervised prompt listing changed code files that
// lack corresponding test updates, with suggested test file paths. It never
// fabricates coverage.
func buildTestScaffold(in Input, custom string) review.FinishingTouchRecipe {
	base := review.FinishingTouchRecipe{
		Title:  "Test scaffold",
		Status: review.FinishingTouchStatusAvailable,
	}
	if !in.Complete {
		base.Status = review.FinishingTouchStatusSkipped
		base.SkipReason = "snapshot or run is incomplete; test scaffold requires a complete snapshot"
		base.Summary = incompleteCaveat(in) + "Test scaffold skipped."
		return base
	}
	changedTests := make(map[string]struct{})
	var codeFiles []string
	for _, file := range in.Parsed {
		if file.Binary {
			continue
		}
		p := file.Path
		if p == "" {
			p = file.OldPath
		}
		if p == "" {
			continue
		}
		if isTestPath(p) {
			changedTests[p] = struct{}{}
			continue
		}
		if isCodePath(p) && file.Path != "" {
			codeFiles = append(codeFiles, p)
		}
	}
	sort.Strings(codeFiles)
	var lacking []string
	for _, p := range codeFiles {
		if suggestion := suggestTestPath(p); !hasMatchingTest(suggestion, changedTests) {
			lacking = append(lacking, p)
			if len(lacking) >= maxPromptFiles {
				break
			}
		}
	}
	if len(lacking) == 0 {
		base.Status = review.FinishingTouchStatusSkipped
		base.SkipReason = "every changed code file already has a matching changed test file, or no code files changed"
		base.Summary = "No changed code files lack test updates."
		return base
	}
	var b strings.Builder
	b.WriteString(incompleteCaveat(in))
	b.WriteString("The following changed code files have no matching changed test file. ")
	b.WriteString("Add focused tests at the suggested paths. DiffOtter never fabricates coverage; verify each suggestion against the actual change.\n\n")
	var files []string
	for _, p := range lacking {
		files = append(files, p)
		fmt.Fprintf(&b, "- `%s` -> suggested test: `%s`\n", p, suggestTestPath(p))
	}
	if custom != "" {
		fmt.Fprintf(&b, "\nAdditional instructions: %s\n", custom)
	}
	prompt := b.String()
	if len(prompt) > review.MaxFinishingTouchPromptBytes {
		prompt = prompt[:review.MaxFinishingTouchPromptBytes]
	}
	base.Status = review.FinishingTouchStatusAvailable
	base.Summary = fmt.Sprintf("%s%d changed code file(s) lack matching test updates. Human approval only; never applied automatically.", incompleteCaveat(in), len(lacking))
	base.Files = files
	base.PromptText = prompt
	return base
}

// suggestTestPath returns a deterministic suggested test file path for a
// changed code file.
func suggestTestPath(codePath string) string {
	lower := strings.ToLower(codePath)
	switch {
	case strings.HasSuffix(lower, ".go"):
		return strings.TrimSuffix(codePath, ".go") + "_test.go"
	case strings.HasSuffix(lower, ".ts"), strings.HasSuffix(lower, ".tsx"):
		ext := lower[strings.LastIndex(lower, "."):]
		return strings.TrimSuffix(codePath, ext) + ".test" + ext
	case strings.HasSuffix(lower, ".js"), strings.HasSuffix(lower, ".jsx"):
		ext := lower[strings.LastIndex(lower, "."):]
		return strings.TrimSuffix(codePath, ext) + ".test" + ext
	case strings.HasSuffix(lower, ".py"):
		dir := codePath
		if idx := strings.LastIndex(dir, "/"); idx >= 0 {
			dir = dir[:idx+1]
		} else {
			dir = ""
		}
		base := codePath
		if idx := strings.LastIndex(base, "/"); idx >= 0 {
			base = base[idx+1:]
		}
		return dir + "test_" + base
	default:
		return codePath + ".test"
	}
}

// hasMatchingTest reports whether any changed test path matches the suggested
// test path for a code file.
func hasMatchingTest(suggested string, changedTests map[string]struct{}) bool {
	if _, ok := changedTests[suggested]; ok {
		return true
	}
	// Also accept common alternative test locations.
	lower := strings.ToLower(suggested)
	for t := range changedTests {
		tl := strings.ToLower(t)
		if tl == lower {
			return true
		}
		// e.g. tests/foo_test.go matches src/foo_test.go by basename.
		if baseName(tl) == baseName(lower) {
			return true
		}
	}
	return false
}

func baseName(p string) string {
	if idx := strings.LastIndex(p, "/"); idx >= 0 {
		return p[idx+1:]
	}
	return p
}

// --- changelog-entry (prompt) ---

// buildChangelogEntry emits a supervised prompt with a deterministic suggested
// changelog entry anchored to snapshot and PR facts. It never writes files.
func buildChangelogEntry(in Input, custom string) review.FinishingTouchRecipe {
	base := review.FinishingTouchRecipe{
		Title:  "Changelog entry",
		Status: review.FinishingTouchStatusAvailable,
	}
	if !in.Complete {
		base.Status = review.FinishingTouchStatusSkipped
		base.SkipReason = "snapshot or run is incomplete; changelog entry requires a complete snapshot"
		base.Summary = incompleteCaveat(in) + "Changelog entry skipped."
		return base
	}
	if len(in.Parsed) == 0 {
		base.Status = review.FinishingTouchStatusSkipped
		base.SkipReason = "no changed files are visible in the snapshot"
		base.Summary = "No changed files to describe in a changelog entry."
		return base
	}
	var paths []string
	for _, file := range in.Parsed {
		p := file.Path
		if p == "" {
			p = file.OldPath
		}
		if p != "" {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	if len(paths) > 10 {
		paths = paths[:10]
	}
	var b strings.Builder
	b.WriteString(incompleteCaveat(in))
	b.WriteString("Suggested changelog entry (review, edit to match your format, and add manually; DiffOtter never writes files):\n\n")
	identity := in.RepoFullName
	if identity == "" {
		identity = "this repository"
	}
	if in.PullNumber > 0 {
		fmt.Fprintf(&b, "- %s PR #%d", identity, in.PullNumber)
	} else {
		fmt.Fprintf(&b, "- %s change", identity)
	}
	if in.PRTitle != "" {
		fmt.Fprintf(&b, ": %s", strings.TrimSpace(in.PRTitle))
	}
	b.WriteString("\n")
	if in.HeadSHA != "" {
		short := in.HeadSHA
		if len(short) > 12 {
			short = short[:12]
		}
		fmt.Fprintf(&b, "  (head %s", short)
		if in.BaseSHA != "" {
			base12 := in.BaseSHA
			if len(base12) > 12 {
				base12 = base12[:12]
			}
			fmt.Fprintf(&b, ", base %s", base12)
		}
		b.WriteString(")\n")
	}
	fmt.Fprintf(&b, "  Changed files: %s\n", strings.Join(paths, ", "))
	if custom != "" {
		fmt.Fprintf(&b, "\nAdditional instructions: %s\n", custom)
	}
	prompt := b.String()
	if len(prompt) > review.MaxFinishingTouchPromptBytes {
		prompt = prompt[:review.MaxFinishingTouchPromptBytes]
	}
	base.Status = review.FinishingTouchStatusAvailable
	base.Summary = fmt.Sprintf("%sDeterministic suggested changelog entry anchored to %d changed file(s). Human approval only; never applied automatically.", incompleteCaveat(in), len(paths))
	base.Files = paths
	base.PromptText = prompt
	return base
}

// --- shared hunk building and validation (mirrors internal/suggest) ---

// buildSingleLineHunk constructs a single unified diff hunk (with ---/+++
// headers) that replaces the new-side line at newLine in the head file.
// Up to contextLines surrounding new-side lines are included as context.
func buildSingleLineHunk(file patch.File, path string, newLine int, oldText string, newText *string) (string, error) {
	type numberedLine struct {
		number int
		text   string
	}
	var hunkLines []numberedLine
	found := false
	for _, h := range file.Hunks {
		if h.NewCount == 0 || newLine < h.NewStart || newLine >= h.NewStart+h.NewCount {
			continue
		}
		for _, hl := range h.Lines {
			if hl.Kind == "delete" {
				continue
			}
			hunkLines = append(hunkLines, numberedLine{number: hl.NewLine, text: hl.Text})
			if hl.NewLine == newLine {
				found = true
			}
		}
		break
	}
	if !found {
		return "", fmt.Errorf("line %d is not a visible new-side line in any hunk", newLine)
	}
	target := -1
	for i, l := range hunkLines {
		if l.number == newLine {
			target = i
			break
		}
	}
	if target < 0 {
		return "", fmt.Errorf("line %d not found among new-side hunk lines", newLine)
	}
	lo := target - contextLines
	if lo < 0 {
		lo = 0
	}
	hi := target + contextLines + 1
	if hi > len(hunkLines) {
		hi = len(hunkLines)
	}
	window := hunkLines[lo:hi]
	oldStart := window[0].number
	newStart := window[0].number
	oldCount := 0
	newCount := 0
	for _, l := range window {
		if l.number == newLine {
			oldCount++
			if newText != nil {
				newCount++
			}
			continue
		}
		oldCount++
		newCount++
	}
	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n", path)
	fmt.Fprintf(&b, "+++ b/%s\n", path)
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
	for _, l := range window {
		if l.number == newLine {
			fmt.Fprintf(&b, "-%s\n", oldText)
			if newText != nil {
				fmt.Fprintf(&b, "+%s\n", *newText)
			}
			continue
		}
		fmt.Fprintf(&b, " %s\n", l.text)
	}
	return b.String(), nil
}

// validateRecipeDiff checks that diff is exactly one unified diff hunk with
// ---/+++ headers for the given repository-relative path, mirroring the
// suggest package validation.
func validateRecipeDiff(diff, path string) error {
	lines := strings.Split(strings.TrimRight(diff, "\n"), "\n")
	if len(lines) < 3 {
		return fmt.Errorf("diff is too short to be a unified diff hunk")
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "diff --git") {
			return fmt.Errorf("diff must not contain diff --git headers")
		}
		if strings.HasPrefix(line, "rename from") || strings.HasPrefix(line, "rename to") ||
			strings.HasPrefix(line, "new file mode") || strings.HasPrefix(line, "deleted file mode") {
			return fmt.Errorf("diff must not contain file mode or rename headers")
		}
		if strings.HasPrefix(line, "Binary files") || strings.HasPrefix(line, "GIT binary patch") {
			return fmt.Errorf("diff must not contain binary content")
		}
	}
	wantOld := "--- a/" + path
	wantNew := "+++ b/" + path
	if lines[0] != wantOld {
		return fmt.Errorf("diff old header %q does not match %q", lines[0], wantOld)
	}
	if lines[1] != wantNew {
		return fmt.Errorf("diff new header %q does not match %q", lines[1], wantNew)
	}
	if strings.HasPrefix(path, "/") || strings.Contains(path, "..") || strings.Contains(path, "\\") {
		return fmt.Errorf("path %q is not a safe repository-relative path", path)
	}
	hunkHeaders := 0
	for _, line := range lines[2:] {
		if strings.HasPrefix(line, "@@") {
			hunkHeaders++
		}
	}
	if hunkHeaders != 1 {
		return fmt.Errorf("diff must contain exactly one hunk header, found %d", hunkHeaders)
	}
	if !strings.HasPrefix(lines[2], "@@ -") {
		return fmt.Errorf("diff line 3 is not a hunk header: %q", lines[2])
	}
	for _, line := range lines[3:] {
		if line == "" {
			continue
		}
		switch line[0] {
		case ' ', '+', '-':
		default:
			return fmt.Errorf("diff contains a malformed line: %q", line)
		}
	}
	return nil
}

// containsSecret reports whether any secret pattern matches the text.
func containsSecret(text string) bool {
	for _, re := range secretPatterns {
		if re.MatchString(text) {
			return true
		}
	}
	return false
}
