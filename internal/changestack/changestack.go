// Package changestack deterministically computes the change-stack and impact
// view for one review from captured snapshot facts: the parsed patch files,
// the findings, the completeness flag and, when a local checkout root is
// available, a bounded local scan for direct dependents.
//
// The computation uses no timestamps, randomness, network or model. Every
// changed file is grouped into exactly one ordered review layer. Impact
// sections that cannot run (unsupported languages, missing local checkout,
// unparseable hunks) are reported as not_analysed or partial with explicit
// reasons; nothing is invented.
package changestack

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

// Input is the bounded deterministic input for Compute.
type Input struct {
	// Parsed is the parsed patch of the captured snapshot.
	Parsed []patch.File
	// FindingCounts maps a changed file path to its active finding count.
	FindingCounts map[string]int
	// Complete is true only when the snapshot and run are complete.
	Complete bool
	// IncompleteReasons lists the explicit reasons the input is incomplete.
	IncompleteReasons []string
	// RepoRoot optionally points at a local checkout for the bounded direct
	// dependent scan. Empty means no local checkout is available.
	RepoRoot string
	// MaxScanFiles and MaxScanBytes optionally override the local scan caps
	// (zero values use the documented defaults). Tests use small values.
	MaxScanFiles int
	MaxScanBytes int64
	// GoParseCache optionally reuses already-parsed Go snippets from the
	// caller (for example the engine's per-file AST analysis) so the same
	// hunk source is not parsed twice. Nil disables caching.
	GoParseCache *GoParseCache
}

// layerDef is one fixed review layer in display order.
type layerDef struct {
	id    string
	title string
}

// layerDefs is the fixed layer order. Every changed file lands in exactly
// one of these layers; only non-empty layers are emitted.
var layerDefs = []layerDef{
	{review.ChangeLayerData, "Data and migrations"},
	{review.ChangeLayerAPI, "API and interfaces"},
	{review.ChangeLayerUI, "UI and frontend"},
	{review.ChangeLayerRuntime, "Runtime and core"},
	{review.ChangeLayerTests, "Tests"},
	{review.ChangeLayerDocs, "Docs, config and assets"},
}

// Compute builds the deterministic change stack for one review.
func Compute(ctx context.Context, in Input) review.ChangeStack {
	stack := review.ChangeStack{
		Layers:            []review.ChangeLayer{},
		Complete:          in.Complete,
		IncompleteReasons: boundReasons(in.IncompleteReasons),
	}
	if stack.IncompleteReasons == nil {
		stack.IncompleteReasons = []string{}
	}

	grouped, dupes := groupFiles(in)
	for _, reason := range dupes {
		addTruncation(&stack, reason)
	}
	stack.Layers = buildLayers(grouped, in.FindingCounts, &stack)

	goImpact := extractGoSymbols(in.Parsed, &stack, in.GoParseCache)
	apiImpact := extractAPIOperations(in.Parsed, &stack)
	stack.Impact.GoSymbols = goImpact
	stack.Impact.APIOperations = apiImpact
	stack.Impact.Migrations = migrationImpact(grouped)
	stack.Impact.ConfigSecurity = configSecurityImpact(grouped)
	stack.Impact.BlastRadius = blastRadius(grouped)
	stack.Impact.DirectDependents = scanDirectDependents(ctx, in, goImpact, apiImpact, &stack)
	stack.Unsupported = unsupportedLanguages(grouped)
	stack.Explain = buildExplain(&stack, grouped)
	return stack
}

// groupedFile is one changed file with its derived facts.
type groupedFile struct {
	path      string
	oldPath   string
	status    string
	added     int
	deleted   int
	binary    bool
	layer     string
	test      bool
	sensitive bool
	migration bool
}

// groupFiles assigns every parsed patch file to exactly one layer. Duplicate
// patch entries for the same path are ignored with an explicit reason so the
// no-duplicate invariant holds even for malformed input.
func groupFiles(in Input) ([]groupedFile, []string) {
	seen := make(map[string]struct{}, len(in.Parsed))
	var out []groupedFile
	var reasons []string
	for _, pf := range in.Parsed {
		p := displayPath(pf)
		if p == "" {
			continue
		}
		if len(p) > review.MaxChangePathBytes {
			p = p[:review.MaxChangePathBytes]
		}
		if _, dup := seen[p]; dup {
			reasons = append(reasons, fmt.Sprintf("duplicate patch entry for %q ignored; the file is grouped once", p))
			continue
		}
		seen[p] = struct{}{}
		lower := strings.ToLower(p)
		out = append(out, groupedFile{
			path:      p,
			oldPath:   pf.OldPath,
			status:    deriveStatus(pf),
			added:     len(pf.Added),
			deleted:   pf.Deleted,
			binary:    pf.Binary,
			layer:     classifyLayer(lower, pf.Binary),
			test:      isTestPath(lower),
			sensitive: isSensitivePath(lower),
			migration: isMigrationPath(lower),
		})
	}
	// Deterministic order: lexical by path before layer assignment output.
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out, reasons
}

// displayPath returns the new-side path, falling back to the old-side or
// binary path for deletions and binary files.
func displayPath(pf patch.File) string {
	if pf.Path != "" {
		return pf.Path
	}
	if pf.OldPath != "" {
		return pf.OldPath
	}
	return pf.BinaryPath
}

// deriveStatus derives the change kind from the parsed patch headers.
func deriveStatus(pf patch.File) string {
	switch {
	case pf.Path == "" && pf.OldPath != "":
		return "deleted"
	case pf.OldPath == "" && pf.Path != "":
		return "added"
	case pf.OldPath != pf.Path:
		return "renamed"
	case pf.Binary:
		return "modified"
	default:
		return "modified"
	}
}

// classifyLayer assigns one lower-cased path to exactly one layer id. The
// priority order is part of the contract: tests, data, ui, api, docs/config,
// then runtime for everything else. UI precedes API so frontend routes (e.g.
// apps/web/src/routes/*.tsx) stay in the UI layer.
func classifyLayer(lower string, binary bool) string {
	switch {
	case isTestPath(lower):
		return review.ChangeLayerTests
	case isDataPath(lower):
		return review.ChangeLayerData
	case isUIPath(lower):
		return review.ChangeLayerUI
	case isAPIPath(lower):
		return review.ChangeLayerAPI
	case binary || isDocsConfigPath(lower):
		return review.ChangeLayerDocs
	default:
		return review.ChangeLayerRuntime
	}
}

// isTestPath mirrors the engine's test-file classifier and adds __tests__.
func isTestPath(lower string) bool {
	return strings.HasSuffix(lower, "_test.go") ||
		strings.Contains(lower, ".test.") ||
		strings.Contains(lower, ".spec.") ||
		strings.HasPrefix(lower, "tests/") ||
		strings.Contains(lower, "/__tests__/")
}

// isDataPath reports migration, schema, model and SQL paths.
func isDataPath(lower string) bool {
	return strings.Contains(lower, "migrations/") ||
		strings.HasSuffix(lower, ".sql") ||
		strings.Contains(lower, "/schema/") ||
		strings.Contains(lower, "/schemas/") ||
		strings.Contains(lower, "/models/") ||
		strings.Contains(lower, "/model/")
}

// apiSegments are directory segments that mark API and interface code.
var apiSegments = map[string]bool{
	"api": true, "apis": true, "openapi": true,
	"route": true, "routes": true, "router": true,
	"handler": true, "handlers": true,
	"controller": true, "controllers": true,
	"forge": true, "forges": true,
	"contract": true, "contracts": true,
	"graphql": true, "proto": true, "protos": true, "rpc": true,
	"gateway": true, "gateways": true,
	"serializer": true, "serializers": true,
}

// isAPIPath reports OpenAPI/contract/route/handler/forge interface paths.
func isAPIPath(lower string) bool {
	dir, file := path.Split(lower)
	for _, seg := range strings.Split(strings.Trim(dir, "/"), "/") {
		if apiSegments[seg] {
			return true
		}
	}
	if strings.Contains(file, "openapi") || strings.Contains(file, "swagger") {
		return true
	}
	switch path.Ext(file) {
	case ".proto", ".graphql", ".gql":
		return true
	}
	return false
}

// uiExtensions are frontend file extensions.
var uiExtensions = map[string]bool{
	".tsx": true, ".jsx": true, ".css": true, ".scss": true, ".sass": true,
	".less": true, ".html": true, ".htm": true, ".vue": true, ".svelte": true,
	".astro": true,
}

// isUIPath reports web frontend and asset paths.
func isUIPath(lower string) bool {
	first, _, _ := strings.Cut(lower, "/")
	switch first {
	case "web", "frontend", "ui":
		return true
	}
	if strings.Contains(lower, "/web/") || strings.Contains(lower, "/frontend/") {
		return true
	}
	return uiExtensions[path.Ext(lower)]
}

// docsExtensions are documentation file extensions.
var docsExtensions = map[string]bool{
	".md": true, ".markdown": true, ".rst": true, ".adoc": true,
}

// configExtensions are config and manifest file extensions.
var configExtensions = map[string]bool{
	".toml": true, ".yaml": true, ".yml": true, ".json": true,
	".ini": true, ".cfg": true, ".conf": true, ".properties": true,
	".lock": true, ".xml": true, ".gradle": true,
}

// configBaseNames are dependency, build and CI file base names.
var configBaseNames = map[string]bool{
	"go.mod": true, "go.sum": true, "go.work": true,
	"package.json": true, "package-lock.json": true, "yarn.lock": true,
	"pnpm-lock.yaml": true, "npm-shrinkwrap.json": true,
	"cargo.toml": true, "cargo.lock": true,
	"requirements.txt": true, "pipfile": true, "pipfile.lock": true,
	"poetry.lock": true, "pyproject.toml": true, "setup.py": true, "setup.cfg": true,
	"composer.json": true, "composer.lock": true,
	"gemfile": true, "gemfile.lock": true,
	"pom.xml": true, "build.gradle": true, "build.gradle.kts": true,
	"makefile": true, "dockerfile": true, "justfile": true,
	"rakefile": true, "procfile": true,
	"jenkinsfile": true, ".gitignore": true, ".dockerignore": true,
	".editorconfig": true, ".gitattributes": true,
	"changelog": true, "readme": true, "license": true, "contributing": true,
	"authors": true, "code_of_conduct": true, "security": true,
}

// isDocsConfigPath reports docs, markdown, CI/config, dependency/build and
// non-code asset paths.
func isDocsConfigPath(lower string) bool {
	if docsExtensions[path.Ext(lower)] {
		return true
	}
	first, _, _ := strings.Cut(lower, "/")
	switch first {
	case "docs", "doc", "assets", "static", "public", "images", "img", "fonts", "media":
		return true
	}
	if strings.Contains(lower, ".github/") || strings.Contains(lower, ".gitlab-ci") ||
		strings.Contains(lower, ".circleci/") || strings.Contains(lower, "azure-pipelines") {
		return true
	}
	base := path.Base(lower)
	if configBaseNames[base] {
		return true
	}
	for _, prefix := range []string{"changelog", "readme", "license", "dockerfile"} {
		if strings.HasPrefix(base, prefix) {
			return true
		}
	}
	return configExtensions[path.Ext(lower)]
}

// isSensitivePath mirrors the engine's security-sensitive path classifier.
func isSensitivePath(lower string) bool {
	return strings.Contains(lower, "auth") || strings.Contains(lower, "webhook") ||
		strings.Contains(lower, "security") || strings.Contains(lower, "secret") ||
		strings.Contains(lower, "publish")
}

// isMigrationPath mirrors the engine's migration path classifier.
func isMigrationPath(lower string) bool {
	return strings.Contains(lower, "migrations/") || strings.HasSuffix(lower, ".sql")
}

// isWorkflowPath reports CI workflow paths.
func isWorkflowPath(lower string) bool {
	return strings.Contains(lower, ".github/workflows/") ||
		strings.Contains(lower, ".gitlab-ci") ||
		strings.Contains(lower, ".circleci/") ||
		strings.Contains(lower, "azure-pipelines") ||
		path.Base(lower) == "jenkinsfile"
}

// buildLayers assembles the ordered non-empty layers with per-file entries
// and aggregate counts.
func buildLayers(files []groupedFile, findingCounts map[string]int, stack *review.ChangeStack) []review.ChangeLayer {
	byLayer := make(map[string][]groupedFile, len(layerDefs))
	for _, f := range files {
		byLayer[f.layer] = append(byLayer[f.layer], f)
	}
	layers := make([]review.ChangeLayer, 0, len(layerDefs))
	for i, def := range layerDefs {
		members := byLayer[def.id]
		if len(members) == 0 {
			continue
		}
		layer := review.ChangeLayer{
			ID:    def.id,
			Title: def.title,
			Order: i + 1,
			Files: []review.ChangeLayerFile{},
		}
		for _, f := range members {
			layer.FileCount++
			layer.Added += f.added
			layer.Deleted += f.deleted
			fc := findingCounts[f.path]
			if f.oldPath != "" && f.oldPath != f.path {
				fc += findingCounts[f.oldPath]
			}
			layer.FindingCount += fc
			if len(layer.Files) >= review.MaxChangeLayerFiles {
				layer.Truncated = true
				continue
			}
			layer.Files = append(layer.Files, review.ChangeLayerFile{
				Path:         f.path,
				Status:       f.status,
				Added:        f.added,
				Deleted:      f.deleted,
				FindingCount: fc,
				Test:         f.test,
				Sensitive:    f.sensitive,
				Migration:    f.migration,
				Binary:       f.binary,
			})
		}
		if layer.Truncated {
			addTruncation(stack, fmt.Sprintf("layer %q lists %d of %d files (cap %d)", def.id, len(layer.Files), layer.FileCount, review.MaxChangeLayerFiles))
		}
		layer.Summary = layerSummary(def, layer, members)
		layers = append(layers, layer)
	}
	return layers
}

// layerSummary builds the deterministic per-layer walkthrough text.
func layerSummary(def layerDef, layer review.ChangeLayer, members []groupedFile) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d file(s) (+%d/-%d)", layer.FileCount, layer.Added, layer.Deleted)
	if layer.FindingCount > 0 {
		fmt.Fprintf(&b, ", %d active finding(s)", layer.FindingCount)
	}
	migrations, sensitive, tests, binaries := 0, 0, 0, 0
	for _, f := range members {
		if f.migration {
			migrations++
		}
		if f.sensitive {
			sensitive++
		}
		if f.test {
			tests++
		}
		if f.binary {
			binaries++
		}
	}
	var hints []string
	switch def.id {
	case review.ChangeLayerData:
		hints = append(hints, "verify migration forward-compatibility and rollback safety")
	case review.ChangeLayerAPI:
		hints = append(hints, "check contract and handler changes stay consistent with the OpenAPI operations")
	case review.ChangeLayerUI:
		hints = append(hints, "check rendering, accessibility and client-side handling of changed API paths")
	case review.ChangeLayerRuntime:
		hints = append(hints, "review business logic and error handling first")
	case review.ChangeLayerTests:
		hints = append(hints, "confirm the tests cover the changed behavior")
	case review.ChangeLayerDocs:
		hints = append(hints, "confirm docs, CI and dependency changes match the code changes")
	}
	if migrations > 0 {
		hints = append(hints, fmt.Sprintf("%d migration/SQL file(s)", migrations))
	}
	if sensitive > 0 {
		hints = append(hints, fmt.Sprintf("%d security-sensitive path(s)", sensitive))
	}
	if binaries > 0 {
		hints = append(hints, fmt.Sprintf("%d binary file(s) not line-analyzed", binaries))
	}
	if len(hints) > 0 {
		fmt.Fprintf(&b, ": %s", strings.Join(hints, "; "))
	}
	s := b.String()
	if len(s) > review.MaxChangeLayerSummaryBytes {
		s = s[:review.MaxChangeLayerSummaryBytes]
	}
	return s
}

// migrationImpact reports changed migration and SQL paths.
func migrationImpact(files []groupedFile) review.ChangeMigrationImpact {
	impact := review.ChangeMigrationImpact{Status: review.ChangeAnalysisOK, Paths: []string{}}
	for _, f := range files {
		if f.migration {
			impact.Paths = append(impact.Paths, f.path)
		}
	}
	impact.Count = len(impact.Paths)
	if impact.Count == 0 {
		impact.Reason = "no migration or SQL files changed in this diff"
	}
	return impact
}

// configSecurityImpact reports changed config, CI and security-relevant paths.
func configSecurityImpact(files []groupedFile) review.ChangeConfigSecurityImpact {
	impact := review.ChangeConfigSecurityImpact{
		Status:        review.ChangeAnalysisOK,
		ConfigPaths:   []string{},
		SecurityPaths: []string{},
		WorkflowPaths: []string{},
	}
	for _, f := range files {
		lower := strings.ToLower(f.path)
		if f.sensitive {
			impact.SecurityPaths = append(impact.SecurityPaths, f.path)
		}
		if isWorkflowPath(lower) {
			impact.WorkflowPaths = append(impact.WorkflowPaths, f.path)
		}
		if f.layer == review.ChangeLayerDocs && !docsExtensions[path.Ext(lower)] &&
			!strings.HasPrefix(lower, "docs/") && !strings.HasPrefix(lower, "doc/") {
			// Config, CI, dependency, build and asset files (not plain docs).
			impact.ConfigPaths = append(impact.ConfigPaths, f.path)
		}
	}
	return impact
}

// dependencyKind classifies one path for the blast-radius summary.
func dependencyKind(lower string) string {
	base := path.Base(lower)
	switch {
	case base == "go.mod" || base == "go.work":
		return "go_mod"
	case base == "go.sum":
		return "go_sum"
	case base == "package.json":
		return "npm_manifest"
	case strings.HasSuffix(base, ".lock") || base == "package-lock.json" || base == "npm-shrinkwrap.json":
		return "lockfile"
	case isWorkflowPath(lower):
		return "workflow"
	case strings.HasPrefix(base, "dockerfile") || base == "docker-compose.yml" || base == "docker-compose.yaml":
		return "dockerfile"
	case configBaseNames[base] && !docsExtensions[path.Ext(lower)]:
		return "other_manifest"
	}
	return ""
}

// blastRadius builds the bounded dependency and security blast-radius summary.
func blastRadius(files []groupedFile) review.ChangeBlastRadius {
	impact := review.ChangeBlastRadius{
		Status:          review.ChangeAnalysisOK,
		DependencyFiles: []review.ChangeDependencyFile{},
	}
	securityCount, workflowCount := 0, 0
	for _, f := range files {
		lower := strings.ToLower(f.path)
		if f.sensitive {
			securityCount++
		}
		if isWorkflowPath(lower) {
			workflowCount++
		}
		if kind := dependencyKind(lower); kind != "" {
			impact.DependencyFiles = append(impact.DependencyFiles, review.ChangeDependencyFile{Path: f.path, Kind: kind})
		}
	}
	impact.DependencyFileCount = len(impact.DependencyFiles)
	impact.SecuritySensitiveCount = securityCount
	impact.WorkflowCount = workflowCount

	var parts []string
	if impact.DependencyFileCount > 0 {
		kinds := map[string]int{}
		for _, d := range impact.DependencyFiles {
			kinds[d.Kind]++
		}
		ordered := make([]string, 0, len(kinds))
		for k := range kinds {
			ordered = append(ordered, k)
		}
		sort.Strings(ordered)
		var kindParts []string
		for _, k := range ordered {
			kindParts = append(kindParts, fmt.Sprintf("%d %s", kinds[k], k))
		}
		parts = append(parts, fmt.Sprintf("%d dependency/build/CI file(s) changed (%s); dependency changes can affect the whole build and supply chain", impact.DependencyFileCount, strings.Join(kindParts, ", ")))
	} else {
		parts = append(parts, "no dependency manifests, lockfiles, Dockerfiles or CI workflows changed")
	}
	if securityCount > 0 {
		parts = append(parts, fmt.Sprintf("%d security-sensitive path(s) touched (auth, webhook, security, secret or publish handling)", securityCount))
	}
	if workflowCount > 0 {
		parts = append(parts, fmt.Sprintf("%d CI workflow file(s) changed; check action pinning and secret scoping", workflowCount))
	}
	summary := strings.Join(parts, ". ") + "."
	if len(summary) > review.MaxChangeLayerSummaryBytes {
		summary = summary[:review.MaxChangeLayerSummaryBytes]
	}
	impact.Summary = summary
	return impact
}

// unsupportedLanguages reports code languages seen in the diff that have no
// symbol-level analyzer, grouped by extension with explicit reasons.
func unsupportedLanguages(files []groupedFile) []review.ChangeUnsupported {
	// analyzedExtensions are the languages with symbol-level analysis.
	analyzed := map[string]bool{".go": true}
	counts := map[string]int{}
	for _, f := range files {
		ext := path.Ext(strings.ToLower(f.path))
		if ext == "" || analyzed[ext] {
			continue
		}
		if !isCodeExtension(ext) {
			continue
		}
		counts[ext]++
	}
	if len(counts) == 0 {
		return []review.ChangeUnsupported{}
	}
	exts := make([]string, 0, len(counts))
	for ext := range counts {
		exts = append(exts, ext)
	}
	sort.Strings(exts)
	out := make([]review.ChangeUnsupported, 0, len(exts))
	for _, ext := range exts {
		out = append(out, review.ChangeUnsupported{
			Language: ext,
			Files:    counts[ext],
			Reason:   fmt.Sprintf("no symbol-level analyzer for %s files; they are grouped into review layers but not symbol-analysed", ext),
		})
	}
	return out
}

// codeExtensions are general-purpose code file extensions without a
// symbol-level analyzer in this build.
var codeExtensions = map[string]bool{
	".py": true, ".rs": true, ".java": true, ".kt": true, ".kts": true,
	".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
	".rb": true, ".php": true, ".cs": true, ".swift": true, ".scala": true,
	".sh": true, ".bash": true, ".pl": true, ".lua": true, ".ex": true, ".exs": true,
	".erl": true, ".hs": true, ".ml": true, ".clj": true, ".dart": true,
	".vue": true, ".svelte": true, ".c": true, ".h": true, ".cpp": true, ".hpp": true,
	".cc": true,
}

func isCodeExtension(ext string) bool {
	return codeExtensions[ext]
}

// addTruncation records one explicit cap reason on the stack.
func addTruncation(stack *review.ChangeStack, reason string) {
	if len(reason) > review.MaxChangeReasonBytes {
		reason = reason[:review.MaxChangeReasonBytes]
	}
	stack.Truncated = true
	stack.TruncationReasons = append(stack.TruncationReasons, reason)
}

// boundReasons trims and bounds reason strings.
func boundReasons(reasons []string) []string {
	out := make([]string, 0, len(reasons))
	seen := map[string]struct{}{}
	for _, r := range reasons {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		if len(r) > review.MaxChangeReasonBytes {
			r = r[:review.MaxChangeReasonBytes]
		}
		if _, dup := seen[r]; dup {
			continue
		}
		seen[r] = struct{}{}
		out = append(out, r)
	}
	return out
}

// buildExplain assembles the deterministic grounded explain lines from the
// computed stack. Every line derives strictly from stored snapshot facts.
func buildExplain(stack *review.ChangeStack, files []groupedFile) []review.ChangeExplainLine {
	lines := make([]review.ChangeExplainLine, 0, 16)
	add := func(text string, citations ...review.ChangeCitation) {
		if len(lines) >= review.MaxChangeExplainLines {
			return
		}
		if len(text) > review.MaxChangeExplainLineBytes {
			text = text[:review.MaxChangeExplainLineBytes]
		}
		lines = append(lines, review.ChangeExplainLine{Text: text, Citations: citations})
	}
	citeFiles := func(paths []string, limit int) []review.ChangeCitation {
		var out []review.ChangeCitation
		for _, p := range paths {
			if len(out) >= limit {
				break
			}
			out = append(out, review.ChangeCitation{Path: p})
		}
		return out
	}

	totalAdded, totalDeleted := 0, 0
	for _, f := range files {
		totalAdded += f.added
		totalDeleted += f.deleted
	}
	layerParts := make([]string, 0, len(stack.Layers))
	for _, l := range stack.Layers {
		layerParts = append(layerParts, fmt.Sprintf("%s %d", l.Title, l.FileCount))
	}
	if len(files) == 0 {
		add("No file changes are visible in the captured snapshot, so the change stack is empty.")
	} else {
		add(fmt.Sprintf("The change touches %d file(s) (+%d/-%d) grouped into %d review layer(s): %s.",
			len(files), totalAdded, totalDeleted, len(stack.Layers), strings.Join(layerParts, ", ")))
	}
	for _, l := range stack.Layers {
		paths := make([]string, 0, len(l.Files))
		for _, f := range l.Files {
			paths = append(paths, f.Path)
		}
		add(fmt.Sprintf("Layer %s (order %d): %s.", l.Title, l.Order, l.Summary), citeFiles(paths, 3)...)
	}

	gs := stack.Impact.GoSymbols
	switch gs.Status {
	case review.ChangeAnalysisOK:
		if len(gs.Symbols) == 0 {
			add(fmt.Sprintf("Go symbol impact: %d Go file(s) scanned, no changed declarations detected on added lines.", gs.FilesScanned))
		} else {
			exported := 0
			var cits []review.ChangeCitation
			for _, s := range gs.Symbols {
				if s.Exported {
					exported++
				}
				if len(cits) < 3 {
					cits = append(cits, review.ChangeCitation{Path: s.Path, Line: s.Line})
				}
			}
			add(fmt.Sprintf("Go symbol impact: %d changed declaration(s) across %d file(s) (%d exported), detected from visible new-side hunks.", len(gs.Symbols), gs.FilesScanned, exported), cits...)
		}
	case review.ChangeAnalysisPartial:
		add(fmt.Sprintf("Go symbol impact is partial: %s.", gs.Reason))
	default:
		add(fmt.Sprintf("Go symbol impact not analysed: %s.", gs.Reason))
	}
	if gs.DeletedFilesSkipped > 0 {
		add(fmt.Sprintf("%d deleted Go file(s) have no new-side hunks; removed declarations are not enumerated.", gs.DeletedFilesSkipped))
	}

	api := stack.Impact.APIOperations
	switch api.Status {
	case review.ChangeAnalysisOK:
		if len(api.Operations) == 0 {
			add(fmt.Sprintf("API operation impact: %s.", api.Reason))
		} else {
			added, removed, modified := 0, 0, 0
			var cits []review.ChangeCitation
			for _, op := range api.Operations {
				switch op.Change {
				case "added":
					added++
				case "removed":
					removed++
				case "modified":
					modified++
				}
				if len(cits) < 3 {
					cits = append(cits, review.ChangeCitation{Path: op.SpecFile, Line: op.Line})
				}
			}
			add(fmt.Sprintf("API operation impact: %d operation(s) changed in %d spec file(s) (%d added, %d removed, %d modified), detected from visible diff hunks.",
				len(api.Operations), len(api.SpecFiles), added, removed, modified), cits...)
		}
	case review.ChangeAnalysisPartial:
		add(fmt.Sprintf("API operation impact is partial: %s.", api.Reason))
	default:
		add(fmt.Sprintf("API operation impact not analysed: %s.", api.Reason))
	}

	mig := stack.Impact.Migrations
	if mig.Count > 0 {
		add(fmt.Sprintf("Migrations: %d migration/SQL file(s) changed; verify forward compatibility and rollback safety.", mig.Count), citeFiles(mig.Paths, 3)...)
	} else {
		add("Migrations: no migration or SQL files changed in this diff.")
	}

	cs := stack.Impact.ConfigSecurity
	if len(cs.ConfigPaths) > 0 || len(cs.SecurityPaths) > 0 || len(cs.WorkflowPaths) > 0 {
		add(fmt.Sprintf("Config and security: %d config/CI file(s), %d security-sensitive path(s), %d workflow file(s) changed.",
			len(cs.ConfigPaths), len(cs.SecurityPaths), len(cs.WorkflowPaths)),
			citeFiles(append(append(append([]string{}, cs.ConfigPaths...), cs.SecurityPaths...), cs.WorkflowPaths...), 3)...)
	} else {
		add("Config and security: no config, CI or security-sensitive paths changed in this diff.")
	}

	add("Blast radius: " + stack.Impact.BlastRadius.Summary)

	dd := stack.Impact.DirectDependents
	switch dd.Status {
	case review.ChangeAnalysisOK:
		add(fmt.Sprintf("Direct dependents: local scan of %d file(s) found %d Go dependent file(s) and %d API consumer reference(s).",
			dd.FilesScanned, len(dd.GoDependents), len(dd.APIConsumers)))
	case review.ChangeAnalysisPartial:
		add(fmt.Sprintf("Direct dependents are partial: %s.", dd.Reason))
	default:
		add(fmt.Sprintf("Direct dependents not analysed: %s.", dd.Reason))
	}

	if len(stack.Unsupported) > 0 {
		parts := make([]string, 0, len(stack.Unsupported))
		for _, u := range stack.Unsupported {
			parts = append(parts, fmt.Sprintf("%s (%d file(s))", u.Language, u.Files))
		}
		add(fmt.Sprintf("Symbol-level analysis is not available for: %s; these files are grouped into layers only.", strings.Join(parts, ", ")))
	}

	if !stack.Complete {
		reason := "snapshot or run incomplete"
		if len(stack.IncompleteReasons) > 0 {
			reason = fmt.Sprintf("snapshot or run incomplete: %s", strings.Join(stack.IncompleteReasons, "; "))
		}
		add(fmt.Sprintf("Caveat: %s; this change stack describes only the captured facts and must not be treated as complete.", reason))
	}
	if stack.Truncated {
		add(fmt.Sprintf("Caveat: some sections hit explicit caps: %s.", strings.Join(stack.TruncationReasons, "; ")))
	}
	return lines
}
