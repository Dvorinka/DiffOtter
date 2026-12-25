package verify

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// maxSuggestReadBytes bounds each file read during suggestion.
const maxSuggestReadBytes = 64 * 1024

// Suggestion is one proposed scenario scaffold with its reason and source.
// Suggestions are never executed and never written unless the operator
// explicitly passes --output.
type Suggestion struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Argv       []string `json:"argv"`
	Cwd        string   `json:"cwd,omitempty"`
	Reason     string   `json:"reason"`
	Source     string   `json:"source"`
	Executable string   `json:"executable"`
}

// SuggestReport is the deterministic result of inspecting a repository
// layout for scenario candidates.
type SuggestReport struct {
	SchemaVersion      int          `json:"schemaVersion"`
	RepoRoot           string       `json:"repoRoot"`
	Suggestions        []Suggestion `json:"suggestions"`
	AllowedExecutables []string     `json:"allowedExecutables"`
	Notes              []string     `json:"notes,omitempty"`
	SnapshotID         string       `json:"snapshotId,omitempty"`
	ChangedFiles       []string     `json:"changedFiles,omitempty"`
}

// SuggestOptions controls repository inspection.
type SuggestOptions struct {
	Repo         string
	SnapshotID   string
	Base         string
	Head         string
	ChangedFiles []string
}

// Suggest inspects the local repository layout deterministically (bounded
// reads, no network, no execution) and returns suggested scenario scaffolds
// with explicit allowlist entries and reasons. It never invents commands
// that do not exist in the layout.
func Suggest(opts SuggestOptions) (*SuggestReport, error) {
	repo := strings.TrimSpace(opts.Repo)
	if repo == "" {
		repo = "."
	}
	abs, err := filepath.Abs(repo)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve repo path: %v", ErrInvalidConfig, err)
	}
	g := Git{Dir: abs}
	if err := g.RequireRepository(); err != nil {
		return nil, err
	}
	root, err := g.RepoRoot()
	if err != nil {
		return nil, fmt.Errorf("resolve repository root: %w", err)
	}

	report := &SuggestReport{
		SchemaVersion: SchemaVersion,
		RepoRoot:      root,
		SnapshotID:    opts.SnapshotID,
	}

	type candidate struct {
		id         string
		title      string
		argv       []string
		cwd        string
		reason     string
		source     string
		executable string
	}
	var candidates []candidate
	seen := map[string]bool{}

	add := func(c candidate) {
		key := strings.Join(c.argv, "\x00")
		if seen[key] {
			return
		}
		seen[key] = true
		candidates = append(candidates, c)
	}

	// Justfile recipes.
	if data, ok := readBounded(filepath.Join(root, "justfile")); ok {
		for _, recipe := range parseJustRecipes(data) {
			add(candidate{
				id:         sanitizeID("just-" + recipe),
				title:      fmt.Sprintf("Run just recipe %q", recipe),
				argv:       []string{"just", recipe},
				reason:     "justfile recipe detected in repository root",
				source:     "justfile",
				executable: "just",
			})
		}
	}
	if data, ok := readBounded(filepath.Join(root, "Justfile")); ok {
		for _, recipe := range parseJustRecipes(data) {
			add(candidate{
				id:         sanitizeID("just-" + recipe),
				title:      fmt.Sprintf("Run just recipe %q", recipe),
				argv:       []string{"just", recipe},
				reason:     "Justfile recipe detected in repository root",
				source:     "Justfile",
				executable: "just",
			})
		}
	}

	// Make targets.
	for _, name := range []string{"Makefile", "makefile", "GNUmakefile"} {
		if data, ok := readBounded(filepath.Join(root, name)); ok {
			for _, target := range parseMakeTargets(data) {
				add(candidate{
					id:         sanitizeID("make-" + target),
					title:      fmt.Sprintf("Run make target %q", target),
					argv:       []string{"make", target},
					reason:     fmt.Sprintf("%s target detected in repository root", name),
					source:     name,
					executable: "make",
				})
			}
			break
		}
	}

	// Go module.
	if _, ok := readBounded(filepath.Join(root, "go.mod")); ok {
		add(candidate{
			id:         "go-test",
			title:      "Run Go tests",
			argv:       []string{"go", "test", "./..."},
			reason:     "go.mod detected; go test ./... is the standard local verification",
			source:     "go.mod",
			executable: "go",
		})
		add(candidate{
			id:         "go-vet",
			title:      "Run Go vet",
			argv:       []string{"go", "vet", "./..."},
			reason:     "go.mod detected; go vet ./... is the standard static check",
			source:     "go.mod",
			executable: "go",
		})
		add(candidate{
			id:         "go-build",
			title:      "Build Go packages",
			argv:       []string{"go", "build", "./..."},
			reason:     "go.mod detected; go build ./... verifies compilation",
			source:     "go.mod",
			executable: "go",
		})
	}

	// package.json scripts.
	if data, ok := readBounded(filepath.Join(root, "package.json")); ok {
		for _, script := range parsePackageJSONScripts(data) {
			add(candidate{
				id:         sanitizeID("npm-" + script),
				title:      fmt.Sprintf("Run npm script %q", script),
				argv:       []string{"npm", "run", script},
				reason:     fmt.Sprintf("package.json script %q detected", script),
				source:     "package.json",
				executable: "npm",
			})
		}
	}

	// Python / pytest.
	if _, ok := readBounded(filepath.Join(root, "pyproject.toml")); ok {
		add(candidate{
			id:         "pytest",
			title:      "Run pytest",
			argv:       []string{"python3", "-m", "pytest"},
			reason:     "pyproject.toml detected; pytest is the standard Python test runner",
			source:     "pyproject.toml",
			executable: "python3",
		})
	}
	if _, ok := readBounded(filepath.Join(root, "pytest.ini")); ok {
		add(candidate{
			id:         "pytest",
			title:      "Run pytest",
			argv:       []string{"python3", "-m", "pytest"},
			reason:     "pytest.ini detected; pytest is the standard Python test runner",
			source:     "pytest.ini",
			executable: "python3",
		})
	}
	if _, ok := readBounded(filepath.Join(root, "setup.py")); ok {
		add(candidate{
			id:         "pytest",
			title:      "Run pytest",
			argv:       []string{"python3", "-m", "pytest"},
			reason:     "setup.py detected; pytest is the standard Python test runner",
			source:     "setup.py",
			executable: "python3",
		})
	}

	// Rust / cargo.
	if _, ok := readBounded(filepath.Join(root, "Cargo.toml")); ok {
		add(candidate{
			id:         "cargo-test",
			title:      "Run cargo tests",
			argv:       []string{"cargo", "test"},
			reason:     "Cargo.toml detected; cargo test is the standard Rust verification",
			source:     "Cargo.toml",
			executable: "cargo",
		})
		add(candidate{
			id:         "cargo-clippy",
			title:      "Run cargo clippy",
			argv:       []string{"cargo", "clippy"},
			reason:     "Cargo.toml detected; cargo clippy is the standard Rust linter",
			source:     "Cargo.toml",
			executable: "cargo",
		})
	}

	// Existing local QA scripts.
	qaScripts := []struct {
		path  string
		id    string
		title string
	}{
		{"web/scripts/qa_local_mode.sh", "qa-local", "Run local mode QA script"},
		{"web/scripts/qa_browser.sh", "qa-browser", "Run browser QA script"},
		{"scripts/qa_local_mode.sh", "qa-local", "Run local mode QA script"},
		{"scripts/qa_browser.sh", "qa-browser", "Run browser QA script"},
	}
	for _, qa := range qaScripts {
		if _, err := os.Stat(filepath.Join(root, qa.path)); err == nil {
			add(candidate{
				id:         qa.id,
				title:      qa.title,
				argv:       []string{"bash", qa.path},
				reason:     fmt.Sprintf("existing QA script %s detected", qa.path),
				source:     qa.path,
				executable: "bash",
			})
		}
	}

	// Derive hints from stored snapshot changed files when provided.
	if len(opts.ChangedFiles) > 0 {
		report.ChangedFiles = opts.ChangedFiles
		languages := detectLanguages(opts.ChangedFiles)
		for lang, files := range languages {
			report.Notes = append(report.Notes, fmt.Sprintf("changed files include %d %s file(s); consider a %s scenario", len(files), lang, lang))
		}
		sort.Strings(report.Notes)
	}

	// Build suggestions and the combined allowlist.
	allowedSet := map[string]bool{}
	for _, c := range candidates {
		report.Suggestions = append(report.Suggestions, Suggestion{
			ID:         c.id,
			Title:      c.title,
			Argv:       c.argv,
			Cwd:        c.cwd,
			Reason:     c.reason,
			Source:     c.source,
			Executable: c.executable,
		})
		allowedSet[c.executable] = true
	}
	for exe := range allowedSet {
		report.AllowedExecutables = append(report.AllowedExecutables, exe)
	}
	sort.Strings(report.AllowedExecutables)
	sort.Slice(report.Suggestions, func(i, j int) bool {
		return report.Suggestions[i].ID < report.Suggestions[j].ID
	})
	return report, nil
}

// readBounded reads up to maxSuggestReadBytes of a file. It returns false
// when the file does not exist or cannot be read.
func readBounded(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return "", false
	}
	limit := info.Size()
	if limit > maxSuggestReadBytes {
		limit = maxSuggestReadBytes
	}
	buf := make([]byte, limit)
	n, err := f.Read(buf)
	if err != nil && n == 0 {
		return "", false
	}
	return string(buf[:n]), true
}

// parseJustRecipes extracts recipe names from justfile content.
func parseJustRecipes(data string) []string {
	var recipes []string
	scanner := bufio.NewScanner(strings.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Recipe lines look like: name arg1 arg2: or name:
		if idx := strings.Index(line, ":"); idx > 0 {
			name := strings.TrimSpace(line[:idx])
			// Take the first word as the recipe name.
			if fields := strings.Fields(name); len(fields) > 0 {
				recipe := fields[0]
				if isValidRecipeName(recipe) {
					recipes = append(recipes, recipe)
				}
			}
		}
	}
	return recipes
}

// parseMakeTargets extracts target names from Makefile content.
func parseMakeTargets(data string) []string {
	var targets []string
	scanner := bufio.NewScanner(strings.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// Target lines look like: target: deps or target:
		if idx := strings.Index(line, ":"); idx > 0 {
			name := strings.TrimSpace(line[:idx])
			if name != "" && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "=$\t ") {
				if isValidRecipeName(name) {
					targets = append(targets, name)
				}
			}
		}
	}
	return targets
}

// parsePackageJSONScripts extracts script names from package.json content.
func parsePackageJSONScripts(data string) []string {
	var scripts []string
	var raw struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal([]byte(data), &raw); err != nil {
		return nil
	}
	for name := range raw.Scripts {
		scripts = append(scripts, name)
	}
	sort.Strings(scripts)
	return scripts
}

// isValidRecipeName reports whether a name is a plausible recipe/target name.
func isValidRecipeName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if r < 'a' || r > 'z' {
			if r < 'A' || r > 'Z' {
				if r < '0' || r > '9' {
					if r != '-' && r != '_' && r != '.' {
						return false
					}
				}
			}
		}
	}
	return true
}

// sanitizeID converts an arbitrary name into a valid scenario id.
func sanitizeID(name string) string {
	var b strings.Builder
	for i, r := range strings.ToLower(name) {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_'
		if i == 0 && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			b.WriteByte('x')
		}
		if ok {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	s := b.String()
	if len(s) > 64 {
		s = s[:64]
	}
	if s == "" {
		s = "scenario"
	}
	return s
}

// detectLanguages groups changed file paths by detected language.
func detectLanguages(paths []string) map[string][]string {
	langs := map[string][]string{}
	for _, p := range paths {
		ext := strings.ToLower(filepath.Ext(p))
		switch ext {
		case ".go":
			langs["go"] = append(langs["go"], p)
		case ".py":
			langs["python"] = append(langs["python"], p)
		case ".rs":
			langs["rust"] = append(langs["rust"], p)
		case ".js", ".ts", ".jsx", ".tsx", ".mjs", ".cjs":
			langs["javascript"] = append(langs["javascript"], p)
		case ".java":
			langs["java"] = append(langs["java"], p)
		case ".rb":
			langs["ruby"] = append(langs["ruby"], p)
		case ".php":
			langs["php"] = append(langs["php"], p)
		case ".cs":
			langs["csharp"] = append(langs["csharp"], p)
		}
	}
	return langs
}

// RenderSuggestText renders a human-readable suggestion report.
func RenderSuggestText(r *SuggestReport) string {
	var b strings.Builder
	b.WriteString("DiffOtter verify suggest - scenario scaffolds for human approval\n")
	b.WriteString("These suggestions are NOT executed and NOT written unless --output is passed.\n")
	b.WriteString("Review each suggestion, then create a config file and pass it explicitly via --config.\n\n")
	fmt.Fprintf(&b, "Repository: %s\n", r.RepoRoot)
	if r.SnapshotID != "" {
		fmt.Fprintf(&b, "Snapshot: %s\n", r.SnapshotID)
	}
	if len(r.ChangedFiles) > 0 {
		fmt.Fprintf(&b, "Changed files analysed: %d\n", len(r.ChangedFiles))
	}
	b.WriteString("\n")
	if len(r.Notes) > 0 {
		for _, note := range r.Notes {
			fmt.Fprintf(&b, "note: %s\n", note)
		}
		b.WriteString("\n")
	}
	if len(r.Suggestions) == 0 {
		b.WriteString("No scenario candidates detected in this repository layout.\n")
		return b.String()
	}
	fmt.Fprintf(&b, "Suggested allowedExecutables: %v\n\n", r.AllowedExecutables)
	for _, s := range r.Suggestions {
		fmt.Fprintf(&b, "  id:    %s\n", s.ID)
		fmt.Fprintf(&b, "  title: %s\n", s.Title)
		fmt.Fprintf(&b, "  argv:  %v\n", s.Argv)
		fmt.Fprintf(&b, "  reason: %s\n", s.Reason)
		fmt.Fprintf(&b, "  source: %s\n", s.Source)
		b.WriteString("\n")
	}
	b.WriteString("Next step: copy the suggestions into a JSON config file (schemaVersion 1),\n")
	b.WriteString("review and adjust them, then run: diffotter verify run --scenario <id> --config <path>\n")
	return b.String()
}
