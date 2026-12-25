package impact

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// SchemaVersion is the impact report JSON schema version.
const SchemaVersion = 1

const (
	openAPIPath      = "api/openapi.yaml"
	migrationsDir    = "internal/store/migrations"
	maxDependents    = 500
	maxGroupPaths    = 100
	maxGapList       = 100
	goMethodText     = "changed .go files are mapped to packages with `go list -e -json ./...` run on a temporary `git archive` of the ref (GOPROXY=off, GOTOOLCHAIN=local, no network, worktree untouched); dependents are direct and transitive importers in the same graph including test imports; nested modules, vendor, testdata and dot/underscore directories are not listed by go list and are reported unresolved; archive symlinks are not extracted"
	openAPIMethodTip = "operations are compared by normalised YAML block text under each method+path key (blank lines, full-line comments and trailing whitespace ignored); semantic equivalence is not computed"
)

// Ref is one resolved end of a comparison.
type Ref struct {
	Ref string `json:"ref"`
	SHA string `json:"sha"`
}

// FileChange is one analysed file change.
type FileChange struct {
	Status  string `json:"status"`
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
}

// GoPackageChange is one changed Go package.
type GoPackageChange struct {
	ImportPath string       `json:"importPath"`
	Status     string       `json:"status"`
	GraphRef   string       `json:"graphRef"`
	Files      []FileChange `json:"files"`
}

// Dependent is one package that imports a changed package.
type Dependent struct {
	ImportPath string `json:"importPath"`
	Direct     bool   `json:"direct"`
	GraphRef   string `json:"graphRef"`
}

// Unresolved is one changed Go file that could not be mapped to a package.
type Unresolved struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// GoPackagesReport is the Go package section of the report.
type GoPackagesReport struct {
	Status              string            `json:"status"`
	Method              string            `json:"method"`
	Reason              string            `json:"reason,omitempty"`
	Changed             []GoPackageChange `json:"changed"`
	Dependents          []Dependent       `json:"dependents"`
	DependentsTruncated bool              `json:"dependentsTruncated,omitempty"`
	Unresolved          []Unresolved      `json:"unresolved"`
}

// APIOperationsReport is the OpenAPI operation section of the report.
type APIOperationsReport struct {
	Status  string      `json:"status"`
	Method  string      `json:"method"`
	Reason  string      `json:"reason,omitempty"`
	Added   []Operation `json:"added"`
	Removed []Operation `json:"removed"`
	Changed []Operation `json:"changed"`
}

// MigrationChange is one changed migration file.
type MigrationChange struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Order   int    `json:"order"`
	OldName string `json:"oldName,omitempty"`
}

// MigrationsReport is the migration section of the report.
type MigrationsReport struct {
	Changed        []MigrationChange `json:"changed"`
	SequenceOK     bool              `json:"sequenceOk"`
	SequenceReason string            `json:"sequenceReason,omitempty"`
	Gaps           []int             `json:"gaps"`
	Duplicates     []string          `json:"duplicates"`
}

// NotAnalysedGroup groups changed files that no analyser covers.
type NotAnalysedGroup struct {
	Extension string   `json:"extension"`
	Count     int      `json:"count"`
	Paths     []string `json:"paths"`
	Truncated bool     `json:"truncated,omitempty"`
}

// Report is the deterministic impact report. It contains no timestamps and
// every list is sorted, so repeated runs over unchanged refs are
// byte-identical.
type Report struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Repository    string              `json:"repository"`
	Base          Ref                 `json:"base"`
	Head          Ref                 `json:"head"`
	GoPackages    GoPackagesReport    `json:"goPackages"`
	APIOperations APIOperationsReport `json:"apiOperations"`
	Migrations    MigrationsReport    `json:"migrations"`
	NotAnalysed   []NotAnalysedGroup  `json:"notAnalysed"`
}

// Options selects the comparison for Analyze.
type Options struct {
	Repo string // checkout path, default "."
	Base string // required base ref
	Head string // head ref, default HEAD
}

// domain classifies a changed path for analysis routing.
type domain int

const (
	domainOther domain = iota
	domainGo
	domainOpenAPI
	domainMigration
)

func domainOf(p string) domain {
	switch {
	case strings.HasSuffix(p, ".go"):
		return domainGo
	case p == openAPIPath:
		return domainOpenAPI
	case strings.HasPrefix(p, migrationsDir+"/") && strings.HasSuffix(p, ".sql"):
		return domainMigration
	default:
		return domainOther
	}
}

// effectiveEntries expands one raw name-status change into analysed file
// entries. A rename or copy across analysis domains counts as a deletion of
// the old path plus an addition of the new path; a same-domain rename keeps
// its rename status and also marks the old directory when it differs.
func effectiveEntries(fs FileStatus) []FileChange {
	switch fs.Status {
	case "renamed", "copied":
		oldDomain, newDomain := domainOf(fs.OldPath), domainOf(fs.Path)
		if oldDomain != newDomain {
			return []FileChange{
				{Status: "deleted", Path: fs.OldPath},
				{Status: "added", Path: fs.Path},
			}
		}
		entries := []FileChange{{Status: fs.Status, Path: fs.Path, OldPath: fs.OldPath}}
		if dirOf(fs.OldPath) != dirOf(fs.Path) {
			entries = append(entries, FileChange{Status: "deleted", Path: fs.OldPath})
		}
		return entries
	default:
		return []FileChange{{Status: fs.Status, Path: fs.Path}}
	}
}

// Analyze produces the deterministic impact report for base..head in the
// repository at opts.Repo. It runs only read-only Git commands and never
// modifies the worktree or index.
func Analyze(opts Options) (*Report, error) {
	repo := strings.TrimSpace(opts.Repo)
	if repo == "" {
		repo = "."
	}
	abs, err := filepath.Abs(repo)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve repo path: %v", ErrInvalidInput, err)
	}
	g := Git{Dir: abs}
	if err := g.RequireRepository(); err != nil {
		return nil, err
	}
	baseRef := strings.TrimSpace(opts.Base)
	if err := ValidateRef(baseRef); err != nil {
		return nil, err
	}
	headRef := strings.TrimSpace(opts.Head)
	if headRef == "" {
		headRef = "HEAD"
	}
	if err := ValidateRef(headRef); err != nil {
		return nil, err
	}
	baseSHA, err := g.ResolveCommit(baseRef)
	if err != nil {
		return nil, err
	}
	headSHA, err := g.ResolveCommit(headRef)
	if err != nil {
		return nil, err
	}
	raw, err := g.DiffNameStatus(baseSHA, headSHA)
	if err != nil {
		return nil, fmt.Errorf("diff %s..%s: %w", baseSHA, headSHA, err)
	}

	var goEntries, openapiEntries, migrationEntries, otherEntries []FileChange
	for _, fs := range raw {
		for _, e := range effectiveEntries(fs) {
			switch domainOf(e.Path) {
			case domainGo:
				goEntries = append(goEntries, e)
			case domainOpenAPI:
				openapiEntries = append(openapiEntries, e)
			case domainMigration:
				migrationEntries = append(migrationEntries, e)
			default:
				otherEntries = append(otherEntries, e)
			}
		}
	}

	return &Report{
		SchemaVersion: SchemaVersion,
		Repository:    abs,
		Base:          Ref{Ref: baseRef, SHA: baseSHA},
		Head:          Ref{Ref: headRef, SHA: headSHA},
		GoPackages:    analyzeGoPackages(g, baseSHA, headSHA, goEntries),
		APIOperations: analyzeAPIOperations(g, baseSHA, headSHA, openapiEntries),
		Migrations:    analyzeMigrations(g, headSHA, migrationEntries),
		NotAnalysed:   groupNotAnalysed(otherEntries),
	}, nil
}

// analyzeGoPackages maps changed Go files to packages and computes
// dependents. Unavailable analysis is reported explicitly, never guessed.
func analyzeGoPackages(g Git, baseSHA, headSHA string, entries []FileChange) GoPackagesReport {
	rep := GoPackagesReport{
		Status:     "ok",
		Method:     goMethodText,
		Changed:    []GoPackageChange{},
		Dependents: []Dependent{},
		Unresolved: []Unresolved{},
	}
	if len(entries) == 0 {
		rep.Status = "no_go_files_changed"
		return rep
	}
	headGraph, err := buildGraph(g, headSHA)
	if err != nil {
		rep.Status = "go_list_failed"
		if errors.Is(err, ErrGoUnavailable) {
			rep.Status = "go_unavailable"
		}
		rep.Reason = err.Error()
		for _, e := range entries {
			rep.Unresolved = append(rep.Unresolved, Unresolved{
				Path: e.Path, Reason: "package graph unavailable: " + rep.Reason,
			})
		}
		sortUnresolved(rep.Unresolved)
		return rep
	}

	byDir := map[string][]FileChange{}
	for _, e := range entries {
		dir := dirOf(e.Path)
		byDir[dir] = append(byDir[dir], e)
	}
	dirs := make([]string, 0, len(byDir))
	for dir := range byDir {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)

	var baseGraph *packageGraph
	var baseErr error
	baseTried := false
	headChanged := map[string]bool{}
	baseChanged := map[string]bool{}
	type accumulator struct {
		info     *packageInfo
		graphRef string
		files    []FileChange
	}
	accs := map[string]*accumulator{}
	var order []string

	getAcc := func(key string, info *packageInfo, graphRef string) *accumulator {
		acc, ok := accs[key]
		if !ok {
			acc = &accumulator{info: info, graphRef: graphRef, files: []FileChange{}}
			accs[key] = acc
			order = append(order, key)
		}
		return acc
	}

	for _, dir := range dirs {
		files := byDir[dir]
		sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
		if info, ok := headGraph.byDir[dir]; ok {
			acc := getAcc("head:"+info.ImportPath, info, "head")
			acc.files = append(acc.files, files...)
			headChanged[info.ImportPath] = true
			continue
		}
		if !baseTried {
			baseTried = true
			baseGraph, baseErr = buildGraph(g, baseSHA)
		}
		if baseErr != nil {
			for _, e := range files {
				rep.Unresolved = append(rep.Unresolved, Unresolved{
					Path:   e.Path,
					Reason: fmt.Sprintf("no package listed by go list at head for directory %s; base graph unavailable: %v", dir, baseErr),
				})
			}
			continue
		}
		if info, ok := baseGraph.byDir[dir]; ok {
			acc := getAcc("base:"+info.ImportPath, info, "base")
			acc.files = append(acc.files, files...)
			baseChanged[info.ImportPath] = true
			continue
		}
		for _, e := range files {
			rep.Unresolved = append(rep.Unresolved, Unresolved{
				Path:   e.Path,
				Reason: fmt.Sprintf("no package listed by go list at head or base for directory %s (nested module, vendor, testdata or excluded directory)", dir),
			})
		}
	}

	for _, key := range order {
		acc := accs[key]
		status := "modified"
		if acc.graphRef == "base" {
			status = "deleted"
		} else if allAdded(acc.files) && dirHasNoGoAtBase(g, baseSHA, acc.info.Dir) {
			status = "added"
		}
		rep.Changed = append(rep.Changed, GoPackageChange{
			ImportPath: acc.info.ImportPath,
			Status:     status,
			GraphRef:   acc.graphRef,
			Files:      acc.files,
		})
	}
	sort.Slice(rep.Changed, func(i, j int) bool {
		return rep.Changed[i].ImportPath < rep.Changed[j].ImportPath
	})

	if len(headChanged) > 0 {
		deps, trunc := headGraph.dependentsOf(headChanged, maxDependents)
		for _, d := range deps {
			d.GraphRef = "head"
			rep.Dependents = append(rep.Dependents, d)
		}
		rep.DependentsTruncated = rep.DependentsTruncated || trunc
	}
	if len(baseChanged) > 0 && baseGraph != nil {
		deps, trunc := baseGraph.dependentsOf(baseChanged, maxDependents)
		for _, d := range deps {
			d.GraphRef = "base"
			rep.Dependents = append(rep.Dependents, d)
		}
		rep.DependentsTruncated = rep.DependentsTruncated || trunc
	}
	sort.Slice(rep.Dependents, func(i, j int) bool {
		if rep.Dependents[i].ImportPath != rep.Dependents[j].ImportPath {
			return rep.Dependents[i].ImportPath < rep.Dependents[j].ImportPath
		}
		return rep.Dependents[i].GraphRef < rep.Dependents[j].GraphRef
	})
	if len(rep.Dependents) > maxDependents {
		rep.Dependents = rep.Dependents[:maxDependents]
		rep.DependentsTruncated = true
	}
	sortUnresolved(rep.Unresolved)
	return rep
}

func allAdded(files []FileChange) bool {
	for _, f := range files {
		if f.Status != "added" {
			return false
		}
	}
	return len(files) > 0
}

// dirHasNoGoAtBase reports whether the directory contains no .go files at
// base, used to distinguish an added package from a modified one.
func dirHasNoGoAtBase(g Git, baseSHA, dir string) bool {
	if dir == "." {
		// The root directory always exists; check for root-level Go files.
		files, err := g.ListFiles(baseSHA, "")
		if err != nil {
			return false
		}
		for _, f := range files {
			if !strings.Contains(f, "/") && strings.HasSuffix(f, ".go") {
				return false
			}
		}
		return true
	}
	files, err := g.ListFiles(baseSHA, dir)
	if err != nil {
		return false
	}
	for _, f := range files {
		if strings.HasSuffix(f, ".go") {
			return false
		}
	}
	return true
}

func sortUnresolved(u []Unresolved) {
	sort.Slice(u, func(i, j int) bool { return u[i].Path < u[j].Path })
}

// readRefFile returns the file content at ref, whether it exists, and any
// read error.
func readRefFile(g Git, ref, filePath string) ([]byte, bool, error) {
	exists, err := g.PathExists(ref, filePath)
	if err != nil {
		return nil, false, err
	}
	if !exists {
		return nil, false, nil
	}
	data, err := g.ShowFile(ref, filePath)
	if err != nil {
		return nil, true, err
	}
	return data, true, nil
}

// analyzeAPIOperations compares the OpenAPI operation set at base and head.
// A missing or unparseable document at either ref is reported explicitly.
func analyzeAPIOperations(g Git, baseSHA, headSHA string, entries []FileChange) APIOperationsReport {
	rep := APIOperationsReport{
		Status:  "ok",
		Method:  openAPIMethodTip,
		Added:   []Operation{},
		Removed: []Operation{},
		Changed: []Operation{},
	}
	if len(entries) == 0 {
		rep.Status = "not_changed"
		return rep
	}
	baseData, baseExists, err := readRefFile(g, baseSHA, openAPIPath)
	if err != nil {
		rep.Status = "unparseable_at_base"
		rep.Reason = fmt.Sprintf("cannot read %s at base: %v", openAPIPath, err)
		return rep
	}
	if !baseExists {
		rep.Status = "missing_at_base"
		rep.Reason = fmt.Sprintf("%s does not exist at base %s", openAPIPath, baseSHA)
		return rep
	}
	headData, headExists, err := readRefFile(g, headSHA, openAPIPath)
	if err != nil {
		rep.Status = "unparseable_at_head"
		rep.Reason = fmt.Sprintf("cannot read %s at head: %v", openAPIPath, err)
		return rep
	}
	if !headExists {
		rep.Status = "missing_at_head"
		rep.Reason = fmt.Sprintf("%s does not exist at head %s", openAPIPath, headSHA)
		return rep
	}
	baseOps, err := ParseOperations(baseData)
	if err != nil {
		rep.Status = "unparseable_at_base"
		rep.Reason = fmt.Sprintf("cannot parse %s at base: %v", openAPIPath, err)
		return rep
	}
	headOps, err := ParseOperations(headData)
	if err != nil {
		rep.Status = "unparseable_at_head"
		rep.Reason = fmt.Sprintf("cannot parse %s at head: %v", openAPIPath, err)
		return rep
	}
	rep.Added, rep.Removed, rep.Changed = DiffOperations(baseOps, headOps)
	return rep
}

// migrationOrder extracts the leading numeric prefix of a migration file
// name, or 0 when the name has none.
func migrationOrder(name string) int {
	i := 0
	for i < len(name) && name[i] >= '0' && name[i] <= '9' {
		i++
	}
	if i == 0 || i > 9 {
		return 0
	}
	n, err := strconv.Atoi(name[:i])
	if err != nil {
		return 0
	}
	return n
}

// analyzeMigrations lists changed migration files and checks the numeric
// sequence of all migration files present at head for gaps and duplicates.
func analyzeMigrations(g Git, headSHA string, entries []FileChange) MigrationsReport {
	rep := MigrationsReport{
		Changed:    []MigrationChange{},
		Gaps:       []int{},
		Duplicates: []string{},
	}
	for _, e := range entries {
		mc := MigrationChange{
			Name:   path.Base(e.Path),
			Status: e.Status,
			Order:  migrationOrder(path.Base(e.Path)),
		}
		if e.OldPath != "" {
			mc.OldName = path.Base(e.OldPath)
		}
		rep.Changed = append(rep.Changed, mc)
	}
	sort.Slice(rep.Changed, func(i, j int) bool {
		a, b := rep.Changed[i], rep.Changed[j]
		if a.Order != b.Order {
			if a.Order == 0 {
				return false
			}
			if b.Order == 0 {
				return true
			}
			return a.Order < b.Order
		}
		return a.Name < b.Name
	})

	files, err := g.ListFiles(headSHA, migrationsDir)
	if err != nil {
		rep.SequenceReason = fmt.Sprintf("cannot list %s at head: %v", migrationsDir, err)
		return rep
	}
	type item struct {
		order int
		name  string
	}
	var items []item
	for _, f := range files {
		if !strings.HasSuffix(f, ".sql") {
			continue
		}
		name := path.Base(f)
		items = append(items, item{order: migrationOrder(name), name: name})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].order != items[j].order {
			return items[i].order < items[j].order
		}
		return items[i].name < items[j].name
	})
	byOrder := map[int][]string{}
	for _, it := range items {
		if it.order > 0 {
			byOrder[it.order] = append(byOrder[it.order], it.name)
		}
	}
	orders := make([]int, 0, len(byOrder))
	for order := range byOrder {
		orders = append(orders, order)
		if len(byOrder[order]) > 1 {
			rep.Duplicates = append(rep.Duplicates, byOrder[order]...)
		}
	}
	sort.Ints(orders)
	sort.Strings(rep.Duplicates)
	for i := 1; i < len(orders); i++ {
		for missing := orders[i-1] + 1; missing < orders[i]; missing++ {
			if len(rep.Gaps) >= maxGapList {
				break
			}
			rep.Gaps = append(rep.Gaps, missing)
		}
	}
	rep.SequenceOK = len(rep.Gaps) == 0 && len(rep.Duplicates) == 0
	return rep
}

// groupNotAnalysed groups changed files no analyser covers by extension,
// with sorted paths, so unsupported languages are reported explicitly.
func groupNotAnalysed(entries []FileChange) []NotAnalysedGroup {
	byExt := map[string][]string{}
	for _, e := range entries {
		ext := path.Ext(e.Path)
		if ext == "" {
			ext = "(none)"
		}
		byExt[ext] = append(byExt[ext], e.Path)
	}
	exts := make([]string, 0, len(byExt))
	for ext := range byExt {
		exts = append(exts, ext)
	}
	sort.Strings(exts)
	groups := make([]NotAnalysedGroup, 0, len(exts))
	for _, ext := range exts {
		paths := byExt[ext]
		sort.Strings(paths)
		g := NotAnalysedGroup{Extension: ext, Count: len(paths), Paths: paths}
		if len(g.Paths) > maxGroupPaths {
			g.Paths = g.Paths[:maxGroupPaths]
			g.Truncated = true
		}
		groups = append(groups, g)
	}
	return groups
}

// RenderText renders the report as readable deterministic text.
func RenderText(rep *Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "impact: base %s (%s) .. head %s (%s)\n", rep.Base.SHA, rep.Base.Ref, rep.Head.SHA, rep.Head.Ref)
	fmt.Fprintf(&b, "repository: %s\n\n", rep.Repository)

	gp := rep.GoPackages
	fmt.Fprintf(&b, "go packages [%s]:\n", gp.Status)
	fmt.Fprintf(&b, "  method: %s\n", gp.Method)
	if gp.Reason != "" {
		fmt.Fprintf(&b, "  reason: %s\n", gp.Reason)
	}
	if len(gp.Changed) > 0 {
		b.WriteString("  changed:\n")
		for _, c := range gp.Changed {
			fmt.Fprintf(&b, "    %s %s (graph: %s)\n", c.Status, c.ImportPath, c.GraphRef)
			for _, f := range c.Files {
				if f.OldPath != "" {
					fmt.Fprintf(&b, "      %s %s (was %s)\n", f.Status, f.Path, f.OldPath)
				} else {
					fmt.Fprintf(&b, "      %s %s\n", f.Status, f.Path)
				}
			}
		}
	}
	if len(gp.Dependents) > 0 {
		b.WriteString("  dependents:\n")
		for _, d := range gp.Dependents {
			kind := "transitive"
			if d.Direct {
				kind = "direct"
			}
			fmt.Fprintf(&b, "    %s (%s, graph: %s)\n", d.ImportPath, kind, d.GraphRef)
		}
		if gp.DependentsTruncated {
			fmt.Fprintf(&b, "    ... truncated at %d entries\n", maxDependents)
		}
	}
	if len(gp.Unresolved) > 0 {
		b.WriteString("  unresolved:\n")
		for _, u := range gp.Unresolved {
			fmt.Fprintf(&b, "    %s: %s\n", u.Path, u.Reason)
		}
	}
	b.WriteString("\n")

	api := rep.APIOperations
	fmt.Fprintf(&b, "api operations [%s]:\n", api.Status)
	fmt.Fprintf(&b, "  method: %s\n", api.Method)
	if api.Reason != "" {
		fmt.Fprintf(&b, "  reason: %s\n", api.Reason)
	}
	writeOps := func(label string, ops []Operation) {
		if len(ops) == 0 {
			return
		}
		fmt.Fprintf(&b, "  %s:\n", label)
		for _, op := range ops {
			fmt.Fprintf(&b, "    %s %s\n", op.Method, op.Path)
		}
	}
	writeOps("added", api.Added)
	writeOps("removed", api.Removed)
	writeOps("changed", api.Changed)
	b.WriteString("\n")

	m := rep.Migrations
	b.WriteString("migrations:\n")
	if len(m.Changed) > 0 {
		b.WriteString("  changed:\n")
		for _, c := range m.Changed {
			if c.OldName != "" {
				fmt.Fprintf(&b, "    %s %s (was %s, order %d)\n", c.Status, c.Name, c.OldName, c.Order)
			} else {
				fmt.Fprintf(&b, "    %s %s (order %d)\n", c.Status, c.Name, c.Order)
			}
		}
	}
	switch {
	case m.SequenceReason != "":
		fmt.Fprintf(&b, "  sequence: not checked: %s\n", m.SequenceReason)
	case m.SequenceOK:
		b.WriteString("  sequence: ok\n")
	default:
		fmt.Fprintf(&b, "  sequence: problems: gaps=%v duplicates=%v\n", m.Gaps, m.Duplicates)
	}
	b.WriteString("\n")

	b.WriteString("not analysed:\n")
	if len(rep.NotAnalysed) == 0 {
		b.WriteString("  none\n")
	}
	for _, g := range rep.NotAnalysed {
		fmt.Fprintf(&b, "  %s: %d file(s)\n", g.Extension, g.Count)
		for _, p := range g.Paths {
			fmt.Fprintf(&b, "    %s\n", p)
		}
		if g.Truncated {
			fmt.Fprintf(&b, "    ... truncated at %d paths\n", maxGroupPaths)
		}
	}
	return b.String()
}
